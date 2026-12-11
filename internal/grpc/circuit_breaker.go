package grpc

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/PickStranger/reverse-proxy-agent/internal/metrics"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// CircuitBreaker는 AIClient를 감싸서, AI 서버 연속 장애 시
// 일정 시간 동안 AI 호출을 생략하고 기본값(ALLOW)으로 즉시 응답한다(Fail-Open).
// 목적: AI 분석 서버 장애가 리버스 프록시 및 원 서비스 전체 장애로 전파되는 것을 방지.
type CircuitBreaker struct {
	client    AIClient
	threshold int           // 연속 실패 임계값
	cooldown  time.Duration // open 상태 유지 시간

	mu                  sync.Mutex
	consecutiveFailures int
	openUntil           time.Time // zero면 닫힘
	probing             bool      // 복구 확인 요청이 진행 중
}

func NewCircuitBreaker(client AIClient, threshold int, cooldown time.Duration) *CircuitBreaker {
	return &CircuitBreaker{
		client:    client,
		threshold: threshold,
		cooldown:  cooldown,
	}
}

// Predict는 AI 호출에 실패하면 항상 기본값(ALLOW)을 반환한다.
func (cb *CircuitBreaker) Predict(ctx context.Context, req *PredictInput) (*PredictResult, error) {
	cb.mu.Lock()
	probe := !cb.openUntil.IsZero() && !cb.probing && !time.Now().Before(cb.openUntil)
	skip := !cb.openUntil.IsZero() && !probe
	if probe {
		cb.probing = true
	}
	cb.mu.Unlock()

	if skip {
		metrics.FailOpenTotal.Inc()
		log.Printf("회로차단기 OPEN: AI 호출 생략, 기본 ALLOW 처리 user=%s", req.UserID)
		return &PredictResult{}, nil
	}

	resp, err := cb.client.Predict(ctx, req)

	cb.mu.Lock()
	defer cb.mu.Unlock()
	if probe {
		cb.probing = false
	}

	if err != nil {
		metrics.FailOpenTotal.Inc()
		log.Printf("AI 오류, 기본 ALLOW 처리: user=%s err=%v", req.UserID, err)
		// 서버 장애만 센다. 잘못된 요청까지 세면 공격자가 회로를 열어 탐지를 끌 수 있다.
		if code := status.Code(err); code == codes.Unavailable || code == codes.DeadlineExceeded {
			cb.consecutiveFailures++
			if cb.consecutiveFailures >= cb.threshold {
				cb.openUntil = time.Now().Add(cb.cooldown)
				metrics.CircuitBreakerOpen.Set(1)
				log.Printf("회로차단기 OPEN 전환: 연속 실패 %d회, %v 동안 AI 호출 생략", cb.consecutiveFailures, cb.cooldown)
			}
		}
		return &PredictResult{}, nil
	}

	// 열리기 전에 출발한 요청의 늦은 성공으로는 회로를 닫지 않는다.
	if probe || cb.openUntil.IsZero() {
		if probe {
			log.Printf("회로차단기 CLOSED 복귀: AI 서버 정상 응답 확인")
		}
		cb.consecutiveFailures = 0
		cb.openUntil = time.Time{}
		metrics.CircuitBreakerOpen.Set(0)
	}
	return resp, nil
}

// ConfirmLogin은 판정과 무관하므로 회로 상태와 상관없이 그대로 전달한다.
func (cb *CircuitBreaker) ConfirmLogin(ctx context.Context, eventID int32) error {
	return cb.client.ConfirmLogin(ctx, eventID)
}

// RecentLogins도 판정과 무관하므로 그대로 전달한다.
func (cb *CircuitBreaker) RecentLogins(ctx context.Context, userID string) ([]Login, error) {
	return cb.client.RecentLogins(ctx, userID)
}

// Close는 내부 클라이언트가 Closer를 구현하면 그대로 위임한다.
func (cb *CircuitBreaker) Close() error {
	if closer, ok := cb.client.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}

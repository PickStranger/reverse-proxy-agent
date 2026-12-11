package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	aigrpc "github.com/PickStranger/reverse-proxy-agent/internal/grpc"
	"github.com/PickStranger/reverse-proxy-agent/internal/middleware"
	redisclient "github.com/PickStranger/reverse-proxy-agent/internal/redis"
)

type fingerprintStore interface {
	GetFingerprint(ctx context.Context, sessionToken string, dest interface{}) error
	DeleteFingerprint(ctx context.Context, sessionToken string) error
	AddBlacklist(ctx context.Context, hash string, duration time.Duration) error
}

// analyzeHandler는 SDK가 로그인 성공 후 user_id + session_token을 보내는 엔드포인트다.
func analyzeHandler(store fingerprintStore, ai aigrpc.AIClient, apiKey string, ttl time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Key")), []byte(apiKey)) != 1 {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		// SDK가 먼저 연결을 끊어도 판정과 차단은 끝까지 처리한다.
		ctx := context.WithoutCancel(r.Context())

		var req struct {
			SessionToken string `json:"session_token"`
			UserID       string `json:"user_id"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				http.Error(w, "Request Entity Too Large", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}

		if req.UserID == "" {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}

		var fp middleware.Fingerprint
		if err := store.GetFingerprint(ctx, req.SessionToken, &fp); errors.Is(err, redisclient.ErrFingerprintNotFound) {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		} else if err != nil {
			// Fail-Open: Redis 장애가 로그인을 막지 않게 한다.
			log.Printf("fingerprint 조회 실패, 기본 ALLOW 처리: %v", err)
			writeResult(w, &aigrpc.PredictResult{})
			return
		}

		resp, err := ai.Predict(ctx, &aigrpc.PredictInput{
			UserID:         req.UserID,
			IP:             fp.IP,
			LoginTimestamp: time.Now().Format(time.RFC3339),
			IsSuccess:      true,
			StoreEvent:     true,
		})
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				log.Printf("AI 타임아웃: user=%s", req.UserID)
				http.Error(w, "AI Server Timeout", http.StatusGatewayTimeout) // 504
			} else {
				log.Printf("AI 오류: %v", err)
				http.Error(w, "Internal Server Error", http.StatusInternalServerError) // 500
			}
			return
		}

		_ = store.DeleteFingerprint(ctx, req.SessionToken)

		// risk_score가 정상 범위(0.0~1.0)를 벗어나면 로그로 남겨 AI 팀과 공유할 근거를 확보
		if resp.RiskScore < 0 || resp.RiskScore > 1 {
			log.Printf("경고: risk_score 비정상 범위 감지 score=%.2f user=%s (0.0~1.0 예상)", resp.RiskScore, req.UserID)
		}

		if resp.IsAnomaly {
			if err := store.AddBlacklist(ctx, fp.Hash, ttl); err != nil {
				log.Printf("블랙리스트 저장 실패: %v", err)
			}
			log.Printf("차단됨(AI): score=%.2f user=%s", resp.RiskScore, req.UserID)
		}

		writeResult(w, resp)
	})
}

func writeResult(w http.ResponseWriter, resp *aigrpc.PredictResult) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"risk_score": resp.RiskScore,
		"is_anomaly": resp.IsAnomaly,
		"action":     actionFromResult(resp.IsAnomaly, resp.RiskScore),
	})
}

// actionFromResult는 is_anomaly를 1차 판단 기준으로 삼는다.
// AI 서버의 risk_score가 아직 0.0~1.0 스케일을 보장하지 않는 상태라
// (예: 37.75 같은 비정상 값 관측됨) score 단독으로는 액션을 결정하지 않는다.
// TODO: AI 팀과 risk_score 스케일 정합성 확인 후 score 기반 세분화 로직 복원
func actionFromResult(isAnomaly bool, score float32) string {
	if isAnomaly {
		return "BLOCK"
	}
	// score가 정상 범위(0.0~1.0)일 때만 보조적으로 CHALLENGE 판단
	if score >= 0 && score <= 1 && score >= 0.4 {
		return "CHALLENGE"
	}
	return "ALLOW"
}

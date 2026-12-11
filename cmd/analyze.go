package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/PickStranger/reverse-proxy-agent/internal/clientinfo"
	aigrpc "github.com/PickStranger/reverse-proxy-agent/internal/grpc"
	"github.com/PickStranger/reverse-proxy-agent/internal/metrics"
	"github.com/PickStranger/reverse-proxy-agent/internal/middleware"
	redisclient "github.com/PickStranger/reverse-proxy-agent/internal/redis"
)

type fingerprintStore interface {
	GetFingerprint(ctx context.Context, sessionToken string, dest interface{}) error
	DeleteFingerprint(ctx context.Context, sessionToken string) error
	AddBlacklist(ctx context.Context, hash string, duration time.Duration) error
}

// analyzeHandler는 SDK가 로그인 성공 후 user_id + session_token을 보내는 엔드포인트다.
func analyzeHandler(store fingerprintStore, ai aigrpc.AIClient, country func(ip string) string, apiKey string, ttl time.Duration) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// SDK가 먼저 연결을 끊어도 판정과 차단은 끝까지 처리한다.
		ctx := context.WithoutCancel(r.Context())

		var req struct {
			SessionToken string `json:"session_token"`
			UserID       string `json:"user_id"`
		}
		if !readInternal(w, r, apiKey, &req) {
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
			metrics.FailOpenTotal.Inc()
			writeResult(w, &aigrpc.PredictResult{})
			return
		}

		device := clientinfo.ParseUserAgent(fp.UserAgent)
		resp, err := ai.Predict(ctx, &aigrpc.PredictInput{
			UserID:         req.UserID,
			IP:             fp.IP,
			Country:        country(fp.IP),
			OSName:         device.OS,
			BrowserName:    device.Browser,
			DeviceType:     device.Type,
			LoginTimestamp: time.Now().Format(time.RFC3339),
			IsSuccess:      true,
			StoreEvent:     true,
		})
		if err != nil {
			log.Printf("AI 오류, 기본 ALLOW 처리: %v", err)
			resp = &aigrpc.PredictResult{}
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

// readInternal은 SDK 요청의 메서드, 키, 본문을 검사한다. 실패하면 오류를 응답하고 false를 반환한다.
func readInternal(w http.ResponseWriter, r *http.Request, apiKey string, dest any) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return false
	}
	if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Key")), []byte(apiKey)) != 1 {
		http.Error(w, "Unauthorized", http.StatusUnauthorized)
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(dest); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Request Entity Too Large", http.StatusRequestEntityTooLarge)
			return false
		}
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return false
	}
	return true
}

func writeResult(w http.ResponseWriter, resp *aigrpc.PredictResult) {
	action := actionFromResult(resp.IsAnomaly, resp.RiskScore)
	metrics.RiskDecisionTotal.WithLabelValues(strings.ToLower(action)).Inc()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"risk_score": resp.RiskScore,
		"is_anomaly": resp.IsAnomaly,
		"action":     action,
		"event_id":   resp.EventID, // 0이면 AI가 판정하지 못한 로그인
	})
}

// actionFromResult는 is_anomaly를 1차 기준으로, risk_score(0.0~1.0)를 보조 기준으로 쓴다.
func actionFromResult(isAnomaly bool, score float32) string {
	if isAnomaly {
		return "BLOCK"
	}
	if score >= 0.4 {
		return "CHALLENGE"
	}
	return "ALLOW"
}

package main

import (
	"encoding/json"
	"log"
	"net/http"

	aigrpc "github.com/PickStranger/reverse-proxy-agent/internal/grpc"
)

// loginsHandler는 사용자의 최근 로그인과 판정 이유를 돌려준다. 서비스앱이 본인에게 보여줄 때 쓴다.
func loginsHandler(ai aigrpc.AIClient, apiKey string) http.Handler {
	type login struct {
		Time      string   `json:"time"`
		Country   string   `json:"country"`
		OS        string   `json:"os"`
		Browser   string   `json:"browser"`
		Action    string   `json:"action"`
		RiskScore float32  `json:"risk_score"`
		Reasons   []string `json:"reasons"`
		Confirmed bool     `json:"confirmed"`
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			UserID string `json:"user_id"`
		}
		if !readInternal(w, r, apiKey, &req) {
			return
		}
		if req.UserID == "" {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		found, err := ai.RecentLogins(r.Context(), req.UserID)
		if err != nil {
			log.Printf("로그인 기록 조회 실패: %v", err)
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}
		logins := []login{}
		for _, l := range found {
			logins = append(logins, login{
				l.Time, l.Country, l.OS, l.Browser, actionFromResult(l.IsAnomaly, l.RiskScore),
				l.RiskScore, append([]string{}, l.Reasons...), l.Confirmed,
			})
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"logins": logins})
	})
}

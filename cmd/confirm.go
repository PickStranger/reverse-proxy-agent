package main

import (
	"log"
	"net/http"

	aigrpc "github.com/PickStranger/reverse-proxy-agent/internal/grpc"
)

// confirmHandler는 CHALLENGE를 받은 사용자가 2차 인증을 통과했을 때 SDK가 호출한다.
// 해당 로그인이 평소 패턴으로 학습되어 같은 기기에서 다시 2차 인증을 요구하지 않는다.
func confirmHandler(ai aigrpc.AIClient, apiKey string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			EventID int32 `json:"event_id"`
		}
		if !readInternal(w, r, apiKey, &req) {
			return
		}
		if req.EventID <= 0 {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}
		if err := ai.ConfirmLogin(r.Context(), req.EventID); err != nil {
			log.Printf("본인 확인 기록 실패: event=%d err=%v", req.EventID, err)
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

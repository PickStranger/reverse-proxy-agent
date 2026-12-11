package main

import (
	"context"
	"log"
	"net/http"
	"strings"

	"github.com/PickStranger/reverse-proxy-agent/internal/middleware"
)

type proxyStore interface {
	middleware.FingerprintStore
	IsBlacklisted(ctx context.Context, hash string) (bool, error)
}

// proxyHandler는 블랙리스트를 확인하고 session_token을 붙여 서비스앱으로 전달한다.
func proxyHandler(store proxyStore, proxy http.Handler, whitelist map[string]bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 클라이언트가 위조한 토큰은 어떤 경로로도 백엔드에 전달하지 않는다.
		r.Header.Del("X-Session-Token")
		// Connection에 적힌 헤더는 ReverseProxy가 지우므로, 토큰을 지워 분석을 피하려는 요청을 막는다.
		if strings.Contains(strings.ToLower(strings.Join(r.Header.Values("Connection"), ",")), "x-session-token") {
			http.Error(w, "Bad Request", http.StatusBadRequest)
			return
		}

		fp, sessionToken, err := middleware.ExtractAndStoreFingerprint(r, store)
		if err != nil {
			log.Printf("fingerprint 저장 실패: %v", err)
			proxy.ServeHTTP(w, r)
			return
		}

		r.Header.Set("X-Session-Token", sessionToken)

		if whitelist[fp.IP] {
			log.Printf("화이트리스트 통과: %s", fp.IP)
			proxy.ServeHTTP(w, r)
			return
		}

		blocked, err := store.IsBlacklisted(r.Context(), fp.Hash)
		if err != nil {
			log.Printf("Redis 오류: %v", err)
		}
		if blocked {
			http.Error(w, "403 Forbidden", http.StatusForbidden)
			log.Printf("차단됨(블랙리스트): %s", fp.Hash)
			return
		}

		log.Printf("포워딩: %s", fp.IP)
		proxy.ServeHTTP(w, r)
	})
}

package main

import (
	"net/http"
	"time"

	"golang.org/x/crypto/acme/autocert"
)

// tlsServers는 Let's Encrypt 인증서를 자동으로 발급받는 HTTPS 서버(8443)와
// 인증서 확인 및 HTTPS 이동을 맡는 HTTP 서버(8080)를 만든다.
// 앞에 nginx를 두면 모든 접속자의 IP가 nginx로 보이므로 rev가 직접 HTTPS를 처리한다.
func tlsServers(domain, certDir string, public http.Handler) (https, redirect *http.Server) {
	m := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		HostPolicy: autocert.HostWhitelist(domain),
		Cache:      autocert.DirCache(certDir),
	}
	https = newServer(":8443", public)
	https.TLSConfig = m.TLSConfig()
	return https, newServer(":8080", m.HTTPHandler(nil))
}

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:    addr,
		Handler: handler,
		// 본문·응답 전체 시간은 제한하지 않는다(큰 파일, 스트리밍).
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
}

package main

import (
	"crypto/tls"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"

	"github.com/PickStranger/reverse-proxy-agent/internal/clientinfo"
	"github.com/PickStranger/reverse-proxy-agent/internal/config"
	aigrpc "github.com/PickStranger/reverse-proxy-agent/internal/grpc"
	"github.com/PickStranger/reverse-proxy-agent/internal/middleware"
	redisclient "github.com/PickStranger/reverse-proxy-agent/internal/redis"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

func main() {
	cfg := config.Load()
	if cfg.InternalAPIKey == "" {
		log.Fatal("INTERNAL_API_KEY가 설정되지 않음 (/internal/analyze 인증에 필요)")
	}
	rc := redisclient.NewClient(cfg.RedisAddr)

	// ─── AI 클라이언트 선택: Mock vs 실제 gRPC ─────────────
	aiClient := newAIClient(cfg)
	aiClient = aigrpc.NewCircuitBreaker(aiClient, cfg.CircuitBreakerThreshold, cfg.CircuitBreakerCooldown)
	if closer, ok := aiClient.(interface{ Close() error }); ok {
		defer closer.Close()
	}
	log.Printf("설정: 임계값=%.1f, TTL=%v, AI타임아웃=%v", cfg.BlockThreshold, cfg.BlacklistTTL, cfg.AITimeout)
	log.Printf("화이트리스트: %v", cfg.WhitelistIPs)
	log.Printf("타깃(서비스앱): %s | AI모드: mock=%v grpc=%s", cfg.TargetURL, cfg.UseMockAI, cfg.AIGrpcAddr)

	target, err := url.Parse(cfg.TargetURL)
	if err != nil {
		log.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)

	// ─── 서비스앱 HTTPS 대응 ────────────────────────────────
	if cfg.TargetInsecureSkipVerify {
		proxy.Transport = &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		}
		log.Printf("주의: 타깃 TLS 인증서 검증 비활성화됨 (self-signed 용)")
	}

	if !cfg.PreserveHostHeader {
		baseDirector := proxy.Director
		proxy.Director = func(r *http.Request) {
			baseDirector(r)
			r.Host = target.Host
		}
	}

	// ─── mux 생성 ─────────────────────────────────────────
	mux := http.NewServeMux()

	country := clientinfo.OpenGeo(cfg.GeoIPDB).Country
	guard := &sessionGuard{store: rc, cookie: cfg.SessionCookie, country: country}
	proxy.ModifyResponse = guard.bind
	public := proxyHandler(rc, proxy, cfg.WhitelistIPs, guard)
	mux.Handle("/", public)
	mux.Handle("/internal/analyze", analyzeHandler(rc, aiClient, country, cfg.InternalAPIKey, cfg.BlacklistTTL))
	mux.Handle("/internal/confirm", confirmHandler(aiClient, cfg.InternalAPIKey))
	mux.Handle("/internal/logins", loginsHandler(aiClient, cfg.InternalAPIKey))

	// ─── Prometheus 메트릭 엔드포인트 ───────────────────────
	mux.Handle("/metrics", promhttp.Handler())

	// ─── 메트릭 미들웨어 적용 후 서버 시작 ───────────────────
	handler := middleware.MetricsMiddleware(mux)

	// HTTPS를 켜면 cfg.Port는 내부용(분석 API, 메트릭)이므로 외부에 열지 않는다.
	if cfg.TLSDomain != "" {
		https, redirect := tlsServers(cfg.TLSDomain, cfg.TLSCertDir, middleware.MetricsMiddleware(public))
		go func() { log.Fatal(https.ListenAndServeTLS("", "")) }()
		go func() { log.Fatal(redirect.ListenAndServe()) }()
		log.Printf("HTTPS 시작: https://%s (컨테이너 포트 8443, 8080)", cfg.TLSDomain)
	}

	log.Printf("리버스 프록시 시작 :%s", cfg.Port)
	if err := newServer(":"+cfg.Port, handler).ListenAndServe(); err != nil {
		log.Fatal(err)
	}
}

// newAIClient는 설정에 따라 Mock 또는 실제 gRPC AI 클라이언트를 만든다.
func newAIClient(cfg *config.Config) aigrpc.AIClient {
	if cfg.UseMockAI {
		log.Printf("AI 모드: Mock (USE_MOCK_AI=true)")
		return aigrpc.NewMockAIClient(cfg.BlockThreshold)
	}

	client, err := aigrpc.NewGRPCAIClient(cfg.AIGrpcAddr, cfg.AIGrpcTLS, cfg.AITimeout)
	if err != nil {
		log.Fatalf("AI gRPC 연결 실패: %v", err)
	}
	return client
}

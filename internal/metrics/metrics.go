package metrics

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	// 요청 총 개수 (경로, 메서드, 상태코드별)
	HTTPRequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rev_http_requests_total",
			Help: "Total number of HTTP requests processed by rev",
		},
		[]string{"path", "method", "status"},
	)

	// 요청 처리 지연시간 (히스토그램 → p50/p95/p99 계산 가능)
	HTTPRequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "rev_http_request_duration_seconds",
			Help:    "HTTP request latency in seconds",
			Buckets: prometheus.DefBuckets, // 0.005 ~ 10s 기본 버킷
		},
		[]string{"path", "method"},
	)

	// AI 서버 gRPC 호출 지연시간
	AIRequestDuration = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "rev_ai_grpc_duration_seconds",
			Help:    "gRPC call latency to AI risk analysis server",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"status"}, // success / error / timeout
	)

	// ALLOW/CHALLENGE/BLOCK 판정 카운터
	RiskDecisionTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "rev_risk_decision_total",
			Help: "Total number of ALLOW/CHALLENGE/BLOCK decisions made",
		},
		[]string{"decision"}, // allow / challenge / block
	)

	// 현재 처리 중인 요청 수 (동시성 확인용)
	InFlightRequests = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "rev_in_flight_requests",
			Help: "Number of requests currently being processed",
		},
	)

	// Circuit Breaker 상태 (0=닫힘/정상, 1=열림/AI 호출 생략 중)
	CircuitBreakerOpen = promauto.NewGauge(
		prometheus.GaugeOpts{
			Name: "rev_circuit_breaker_open",
			Help: "1 if AI circuit breaker is open (fail-open mode), 0 otherwise",
		},
	)

	// AI나 Redis 장애로 판정하지 못하고 허용한(Fail-Open) 로그인 수
	FailOpenTotal = promauto.NewCounter(
		prometheus.CounterOpts{
			Name: "rev_ai_failopen_total",
			Help: "Total number of logins allowed without a decision because the AI server or Redis failed",
		},
	)
)

// 다른 기기나 국가에서 같은 세션 쿠키를 써서 막은 요청 수
var SessionHijackTotal = promauto.NewCounter(
	prometheus.CounterOpts{
		Name: "rev_session_hijack_total",
		Help: "Total number of requests blocked because a session cookie was used from another device or country",
	},
)

func init() {
	// 처음부터 0으로 내보내야 Prometheus의 increase()와 rate()가 첫 값도 센다.
	for _, d := range []string{"allow", "challenge", "block"} {
		RiskDecisionTotal.WithLabelValues(d)
	}
	for _, r := range []string{"success", "error", "timeout"} {
		AIRequestDuration.WithLabelValues(r)
	}
}

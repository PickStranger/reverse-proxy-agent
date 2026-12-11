package middleware

import (
	"net/http"
	"strconv"
	"time"

	"github.com/PickStranger/reverse-proxy-agent/internal/metrics"
)

// statusRecorder: 응답 상태코드를 가로채기 위한 wrapper
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap이 있어야 WebSocket과 스트리밍이 원래 ResponseWriter의 기능을 쓸 수 있다.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// 라벨 값을 고정한다. 요청 경로를 그대로 쓰면 시계열이 끝없이 늘어난다.
func pathLabel(path string) string {
	switch path {
	case "/internal/analyze", "/internal/confirm", "/internal/logins", "/metrics":
		return path
	}
	return "proxy"
}

func methodLabel(method string) string {
	switch method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "CONNECT", "OPTIONS", "TRACE":
		return method
	}
	return "OTHER"
}

func MetricsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		metrics.InFlightRequests.Inc()
		defer metrics.InFlightRequests.Dec()

		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: 200}

		next.ServeHTTP(rec, r)

		path, method := pathLabel(r.URL.Path), methodLabel(r.Method)
		duration := time.Since(start).Seconds()
		metrics.HTTPRequestDuration.WithLabelValues(path, method).Observe(duration)
		metrics.HTTPRequestsTotal.WithLabelValues(path, method, strconv.Itoa(rec.status)).Inc()
	})
}

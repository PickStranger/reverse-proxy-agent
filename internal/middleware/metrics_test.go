package middleware

import (
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

func TestMetricsCardinality(t *testing.T) {
	h := MetricsMiddleware(http.NotFoundHandler())
	hit := func(method, path string) {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, path, nil))
	}
	for i := range 1000 {
		hit("GET", fmt.Sprintf("/x%d", i))
	}
	for i := range 100 {
		hit(fmt.Sprintf("M%d", i), "/")
	}
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, f := range families {
		if name := f.GetName(); name == "rev_http_requests_total" || name == "rev_http_request_duration_seconds" {
			seen++
			if n := len(f.GetMetric()); n > 2 {
				t.Errorf("%s 시계열 %d개, want <= 2", name, n)
			}
		}
	}
	if seen != 2 {
		t.Errorf("메트릭 %d종류 확인, want 2", seen)
	}
}

func TestWebSocketUpgrade(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer c.Close()
		fmt.Fprint(c, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	}))
	defer backend.Close()
	u, _ := url.Parse(backend.URL)
	front := httptest.NewServer(MetricsMiddleware(httputil.NewSingleHostReverseProxy(u)))
	defer front.Close()

	c, err := net.Dial("tcp", strings.TrimPrefix(front.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprint(c, "GET / HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n\r\n")
	buf := make([]byte, 12)
	c.Read(buf)
	if string(buf) != "HTTP/1.1 101" {
		t.Errorf("응답 = %q, want 101", buf)
	}
}

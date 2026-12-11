package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// HTTPS 공개 서버에서는 내부 API와 메트릭이 노출되지 않고 백엔드로만 전달되어야 한다.
func TestTLSServers(t *testing.T) {
	public := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("public")) })
	https, redirect := tlsServers("example.com", t.TempDir(), public)

	for _, path := range []string{"/", "/internal/analyze", "/metrics"} {
		w := httptest.NewRecorder()
		https.Handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Body.String() != "public" {
			t.Errorf("%s = %q", path, w.Body)
		}
	}

	w := httptest.NewRecorder()
	redirect.Handler.ServeHTTP(w, httptest.NewRequest("GET", "http://example.com/a?b=c", nil))
	if loc := w.Header().Get("Location"); w.Code != http.StatusFound || loc != "https://example.com/a?b=c" {
		t.Errorf("status=%d location=%q", w.Code, loc)
	}
}

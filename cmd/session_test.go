package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/PickStranger/reverse-proxy-agent/internal/middleware"
	redisclient "github.com/PickStranger/reverse-proxy-agent/internal/redis"
)

// memStore는 핑거프린트를 실제로 기억한다.
type memStore struct {
	fakeStore
	saved    map[string]middleware.Fingerprint
	extended []string
}

func (s *memStore) StoreFingerprint(_ context.Context, key string, data interface{}, _ time.Duration) error {
	s.saved[key] = data.(middleware.Fingerprint)
	return s.err
}

func (s *memStore) GetFingerprint(_ context.Context, key string, dest interface{}) error {
	fp, ok := s.saved[key]
	if !ok {
		return redisclient.ErrFingerprintNotFound
	}
	*dest.(*middleware.Fingerprint) = fp
	return s.err
}

func (s *memStore) ExtendFingerprint(_ context.Context, key string, _ time.Duration) error {
	s.extended = append(s.extended, key)
	return s.err
}

const (
	mac     = "Mozilla/5.0 (Macintosh) Chrome/143.0"
	windows = "Mozilla/5.0 (Windows NT 10.0) Chrome/143.0"
)

type visit struct {
	ip, ua, cookie string
	notPage        bool // 화면이 아닌 요청(아이콘 등)
}

// newSite는 /login에서 SID=s1을 발급하는 백엔드를 rev 뒤에 둔다.
func newSite(t *testing.T, cookieName string) (*memStore, func(path string, v visit) *httptest.ResponseRecorder) {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "s1"})
		}
		fmt.Fprintf(w, "cookie=%s", r.Header.Get("Cookie"))
	}))
	t.Cleanup(backend.Close)
	u, _ := url.Parse(backend.URL)
	store := &memStore{saved: map[string]middleware.Fingerprint{}}
	// 1.x는 한국, 2.x는 일본, 나머지는 모름
	country := func(ip string) string { return map[byte]string{'1': "KR", '2': "JP"}[ip[0]] }
	guard := &sessionGuard{store: store, cookie: cookieName, country: country}
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.ModifyResponse = guard.bind
	h := proxyHandler(store, proxy, nil, guard)
	return store, func(path string, v visit) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = v.ip + ":1234"
		r.Header.Set("User-Agent", v.ua)
		r.Header.Set("Accept", "text/html,*/*")
		if v.notPage {
			r.Header.Set("Accept", "image/*")
		}
		if v.cookie != "" {
			r.Header.Set("Cookie", v.cookie)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
}

func TestSessionHijack(t *testing.T) {
	tests := []struct {
		name    string
		visit   visit
		status  int
		revoked bool // 그 뒤 원래 기기도 다시 로그인해야 하는가
	}{
		{"같은 기기", visit{ip: "1.1.1.1", ua: mac, cookie: "SID=s1"}, 200, false},
		{"IP만 바뀜", visit{ip: "1.9.9.9", ua: mac, cookie: "SID=s1"}, 200, false},
		{"국가를 모름", visit{ip: "9.9.9.9", ua: mac, cookie: "SID=s1"}, 200, false},
		{"다른 기기", visit{ip: "1.1.1.1", ua: windows, cookie: "SID=s1"}, 403, true},
		{"다른 국가", visit{ip: "2.2.2.2", ua: mac, cookie: "SID=s1"}, 403, true},
		{"User-Agent 없음", visit{ip: "1.1.1.1", cookie: "SID=s1"}, 403, true},
		// 브라우저가 아이콘을 받을 때 다른 User-Agent를 쓰기도 해서, 로그인을 끊지는 않는다.
		{"화면이 아닌 요청", visit{ip: "1.1.1.1", ua: "CFNetwork", cookie: "SID=s1", notPage: true}, 403, false},
		{"모르는 세션", visit{ip: "1.1.1.1", ua: windows, cookie: "SID=other"}, 200, false},
		{"다른 쿠키", visit{ip: "1.1.1.1", ua: windows, cookie: "X=s1"}, 200, false},
		{"세션 쿠키 두 개", visit{ip: "1.1.1.1", ua: windows, cookie: "SID=other; SID=s1"}, 400, false},
		{"따옴표로 감쌈", visit{ip: "1.1.1.1", ua: windows, cookie: `SID="s1"`}, 403, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, get := newSite(t, "SID")
			get("/login", visit{ip: "1.1.1.1", ua: mac})
			before := metricValues(t, "rev_session_hijack_total")[""]

			w := get("/", tt.visit)
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d", w.Code, tt.status)
			}
			if w.Code == 403 && strings.Contains(w.Body.String(), "cookie=") {
				t.Error("막은 요청이 백엔드에 도달함")
			}
			cleared := strings.Contains(w.Header().Get("Set-Cookie"), "SID=; Path=/; Max-Age=0")
			if cleared != tt.revoked {
				t.Errorf("쿠키 삭제 = %v, want %v", cleared, tt.revoked)
			}
			if html := strings.Contains(w.Body.String(), "다시 로그인"); html != tt.revoked {
				t.Errorf("안내 화면 = %v, want %v", html, tt.revoked)
			}

			want := 200
			if tt.revoked {
				want = 403
			}
			if w := get("/", visit{ip: "1.1.1.1", ua: mac, cookie: "SID=s1"}); w.Code != want {
				t.Errorf("원래 기기 status = %d, want %d", w.Code, want)
			}
			detected := 0.0
			if tt.status == 403 {
				detected = 1
			}
			if got := metricValues(t, "rev_session_hijack_total")[""] - before; got != detected {
				t.Errorf("탐지 횟수 = %v, want %v", got, detected)
			}

			// 다시 로그인하면 쓸 수 있다.
			get("/login", visit{ip: "1.1.1.1", ua: windows})
			if w := get("/", visit{ip: "1.1.1.1", ua: windows, cookie: "SID=s1"}); w.Code != 200 {
				t.Errorf("다시 로그인한 뒤 status = %d", w.Code)
			}
		})
	}
}

func TestSessionGuardOffOrRedisDown(t *testing.T) {
	stolen := visit{ip: "1.1.1.1", ua: windows, cookie: "SID=s1"}
	_, get := newSite(t, "")
	get("/login", visit{ip: "1.1.1.1", ua: mac})
	if w := get("/", stolen); w.Code != 200 {
		t.Errorf("꺼져 있을 때 status = %d", w.Code)
	}
	store, get := newSite(t, "SID")
	get("/login", visit{ip: "1.1.1.1", ua: mac})
	store.err = context.DeadlineExceeded
	if w := get("/", stolen); w.Code != 200 {
		t.Errorf("Redis 장애 때 status = %d", w.Code)
	}
}

// rev와 백엔드가 쿠키를 다르게 읽으면 검사를 피할 수 있으므로, 백엔드에는 rev가 읽은 쿠키만 보낸다.
func TestBackendSeesOnlyParsedCookies(t *testing.T) {
	_, get := newSite(t, "SID")
	w := get("/", visit{ip: "1.1.1.1", ua: mac, cookie: "SI\x7fD=bad; a=1; SID=x; b=2"})
	if got := w.Body.String(); got != "cookie=a=1; SID=x; b=2" {
		t.Errorf("got %q", got)
	}
}

func TestSessionIDIsHashed(t *testing.T) {
	store, get := newSite(t, "SID")
	get("/login", visit{ip: "1.1.1.1", ua: mac})
	get("/", visit{ip: "1.1.1.1", ua: mac, cookie: "SID=s1"})
	key := fmt.Sprintf("session:%x", sha256.Sum256([]byte("s1")))
	if _, ok := store.saved[key]; !ok || len(store.extended) != 1 || store.extended[0] != key {
		t.Errorf("저장 %v, 연장 %v", store.saved, store.extended)
	}
}

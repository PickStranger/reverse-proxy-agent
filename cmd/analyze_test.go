package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	aigrpc "github.com/PickStranger/reverse-proxy-agent/internal/grpc"
	"github.com/PickStranger/reverse-proxy-agent/internal/middleware"
	redisclient "github.com/PickStranger/reverse-proxy-agent/internal/redis"
)

type fakeStore struct {
	err         error // 모든 호출이 반환할 오류
	blocked     bool
	blacklisted []string
}

func (s *fakeStore) StoreFingerprint(context.Context, string, interface{}, time.Duration) error {
	return s.err
}
func (s *fakeStore) IsBlacklisted(context.Context, string) (bool, error) { return s.blocked, s.err }
func (s *fakeStore) DeleteFingerprint(context.Context, string) error     { return s.err }
func (s *fakeStore) AddBlacklist(_ context.Context, hash string, _ time.Duration) error {
	s.blacklisted = append(s.blacklisted, hash)
	return s.err
}
func (s *fakeStore) GetFingerprint(_ context.Context, token string, dest interface{}) error {
	if s.err != nil {
		return s.err
	}
	if token != "tok" {
		return redisclient.ErrFingerprintNotFound
	}
	*dest.(*middleware.Fingerprint) = middleware.Fingerprint{IP: "1.2.3.4", Hash: "hash", UserAgent: "Mozilla/5.0 (Windows NT 10.0) Chrome/143.0.0.0 Safari/537.36"}
	return nil
}

type fakeAI struct {
	calls      int
	last       *aigrpc.PredictInput
	anomaly    bool
	confirmed  []int32
	confirmErr error
	logins     []aigrpc.Login
	loginsErr  error
	askedUser  string
}

func (a *fakeAI) RecentLogins(_ context.Context, userID string) ([]aigrpc.Login, error) {
	a.askedUser = userID
	return a.logins, a.loginsErr
}

func (a *fakeAI) ConfirmLogin(_ context.Context, id int32) error {
	a.confirmed = append(a.confirmed, id)
	return a.confirmErr
}

func (a *fakeAI) Predict(_ context.Context, in *aigrpc.PredictInput) (*aigrpc.PredictResult, error) {
	a.calls++
	a.last = in
	return &aigrpc.PredictResult{IsAnomaly: a.anomaly, RiskScore: 0.1, EventID: 7}, nil
}

func TestAnalyze(t *testing.T) {
	const good = `{"session_token":"tok","user_id":"u"}`
	tests := []struct {
		name, method, key, body string
		storeErr                error
		anomaly                 bool
		status                  int
		action                  string
		aiCalls, blacklisted    int
	}{
		{name: "키 없음", body: good, status: 401},
		{name: "키 틀림", key: "wrong", body: good, status: 401},
		{name: "GET", method: "GET", key: "secret", status: 405},
		{name: "잘못된 JSON", key: "secret", body: `{`, status: 400},
		{name: "없는 토큰", key: "secret", body: `{"session_token":"x","user_id":"u"}`, status: 401},
		{name: "빈 user_id", key: "secret", body: `{"session_token":"tok"}`, status: 400},
		{name: "큰 본문", key: "secret", body: `{"user_id":"` + strings.Repeat("a", 5000) + `"}`, status: 413},
		{name: "Redis 오류", key: "secret", body: good, storeErr: errors.New("down"), status: 200, action: "ALLOW"},
		{name: "정상", key: "secret", body: good, status: 200, action: "ALLOW", aiCalls: 1},
		{name: "이상", key: "secret", body: good, anomaly: true, status: 200, action: "BLOCK", aiCalls: 1, blacklisted: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store, ai := &fakeStore{err: tt.storeErr}, &fakeAI{anomaly: tt.anomaly}
			method := tt.method
			if method == "" {
				method = "POST"
			}
			req := httptest.NewRequest(method, "/internal/analyze", strings.NewReader(tt.body))
			req.Header.Set("X-Internal-Key", tt.key)
			w := httptest.NewRecorder()
			analyzeHandler(store, ai, func(ip string) string { return "KR:" + ip }, "secret", time.Hour).ServeHTTP(w, req)

			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d", w.Code, tt.status)
			}
			var resp struct {
				Action  string
				EventID int32 `json:"event_id"`
			}
			json.Unmarshal(w.Body.Bytes(), &resp)
			if resp.Action != tt.action {
				t.Errorf("action = %q, want %q", resp.Action, tt.action)
			}
			if wantID := int32(7 * tt.aiCalls); resp.EventID != wantID {
				t.Errorf("event_id = %d, want %d", resp.EventID, wantID)
			}
			if ai.calls != tt.aiCalls || len(store.blacklisted) != tt.blacklisted {
				t.Errorf("AI 호출 %d회, 블랙리스트 %d회", ai.calls, len(store.blacklisted))
			}
			if in := ai.last; in != nil && (in.Country != "KR:1.2.3.4" || in.OSName != "Windows" || in.BrowserName != "Chrome" || in.DeviceType != "desktop") {
				t.Errorf("AI 입력 = %+v", in)
			}
		})
	}
}

func TestProxy(t *testing.T) {
	tests := []struct {
		name       string
		store      fakeStore
		whitelist  map[string]bool
		connection string
		status     int
		newToken   bool // 백엔드가 rev의 새 토큰을 받아야 하는가
	}{
		{name: "정상", status: 200, newToken: true},
		{name: "화이트리스트", store: fakeStore{blocked: true}, whitelist: map[string]bool{"192.0.2.1": true}, status: 200, newToken: true},
		{name: "블랙리스트", store: fakeStore{blocked: true}, status: 403},
		// 토큰이 없으면 SDK가 로그인을 차단하므로 Redis 장애 때도 붙여야 한다.
		{name: "Redis 오류", store: fakeStore{err: errors.New("down")}, status: 200, newToken: true},
		// Connection 헤더에 이름을 넣으면 ReverseProxy가 토큰을 지워 분석을 피할 수 있다.
		{name: "토큰 제거 시도", connection: "X-Session-Token", status: 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got string
			backend := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get("X-Session-Token") })
			req := httptest.NewRequest("GET", "/", nil)
			req.Header.Set("X-Session-Token", "forged")
			req.Header.Set("Connection", tt.connection)
			w := httptest.NewRecorder()
			proxyHandler(&tt.store, backend, tt.whitelist, &sessionGuard{}).ServeHTTP(w, req)

			if w.Code != tt.status {
				t.Errorf("status = %d, want %d", w.Code, tt.status)
			}
			if html := strings.HasPrefix(w.Header().Get("Content-Type"), "text/html"); w.Code == 403 && (!html || !strings.Contains(w.Body.String(), "로그인이 차단되었습니다")) {
				t.Errorf("차단 안내 화면이 아님: %q", w.Body)
			}
			if got == "forged" || (got != "") != tt.newToken {
				t.Errorf("백엔드가 받은 토큰 = %q", got)
			}
		})
	}
}

func TestActionFromResult(t *testing.T) {
	tests := []struct {
		anomaly bool
		score   float32
		want    string
	}{{false, 0.39, "ALLOW"}, {false, 0.4, "CHALLENGE"}, {false, 1, "CHALLENGE"}, {true, 0.1, "BLOCK"}}
	for _, tt := range tests {
		if got := actionFromResult(tt.anomaly, tt.score); got != tt.want {
			t.Errorf("actionFromResult(%v, %v) = %s, want %s", tt.anomaly, tt.score, got, tt.want)
		}
	}
}

func TestConfirm(t *testing.T) {
	tests := []struct {
		name, method, key, body string
		aiErr                   error
		status                  int
		confirmed               int
	}{
		{name: "키 없음", body: `{"event_id":7}`, status: 401},
		{name: "키 틀림", key: "wrong", body: `{"event_id":7}`, status: 401},
		{name: "GET", method: "GET", key: "secret", status: 405},
		{name: "잘못된 JSON", key: "secret", body: `{`, status: 400},
		{name: "event_id 없음", key: "secret", body: `{}`, status: 400},
		{name: "음수", key: "secret", body: `{"event_id":-1}`, status: 400},
		{name: "큰 본문", key: "secret", body: `{"x":"` + strings.Repeat("a", 5000) + `"}`, status: 413},
		{name: "정상", key: "secret", body: `{"event_id":7}`, status: 204, confirmed: 1},
		{name: "AI 오류", key: "secret", body: `{"event_id":7}`, aiErr: errors.New("down"), status: 502, confirmed: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ai := &fakeAI{confirmErr: tt.aiErr}
			method := tt.method
			if method == "" {
				method = "POST"
			}
			req := httptest.NewRequest(method, "/internal/confirm", strings.NewReader(tt.body))
			req.Header.Set("X-Internal-Key", tt.key)
			w := httptest.NewRecorder()
			confirmHandler(ai, "secret").ServeHTTP(w, req)
			if w.Code != tt.status {
				t.Errorf("status = %d, want %d", w.Code, tt.status)
			}
			if len(ai.confirmed) != tt.confirmed || (tt.confirmed == 1 && ai.confirmed[0] != 7) {
				t.Errorf("confirmed = %v", ai.confirmed)
			}
		})
	}
}

func TestLogins(t *testing.T) {
	logins := []aigrpc.Login{
		{Time: "2026-12-11T04:00:00Z", Country: "US", OS: "Linux", Browser: "Chrome", IsAnomaly: true, RiskScore: 0.85, Reasons: []string{"new_country"}},
		{RiskScore: 0.4, Confirmed: true},
	}
	const want = `{"logins":[` +
		`{"time":"2026-12-11T04:00:00Z","country":"US","os":"Linux","browser":"Chrome","action":"BLOCK","risk_score":0.85,"reasons":["new_country"],"confirmed":false},` +
		`{"time":"","country":"","os":"","browser":"","action":"CHALLENGE","risk_score":0.4,"reasons":[],"confirmed":true}]}`
	tests := []struct {
		name, method, key, body string
		logins                  []aigrpc.Login
		aiErr                   error
		status                  int
		want                    string
	}{
		{name: "키 없음", body: `{"user_id":"u"}`, status: 401},
		{name: "GET", method: "GET", key: "secret", status: 405},
		{name: "빈 user_id", key: "secret", body: `{}`, status: 400},
		{name: "AI 오류", key: "secret", body: `{"user_id":"u"}`, aiErr: errors.New("down"), status: 502},
		{name: "기록 없음", key: "secret", body: `{"user_id":"u"}`, status: 200, want: `{"logins":[]}`},
		{name: "정상", key: "secret", body: `{"user_id":"u"}`, logins: logins, status: 200, want: want},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ai := &fakeAI{logins: tt.logins, loginsErr: tt.aiErr}
			method := tt.method
			if method == "" {
				method = "POST"
			}
			req := httptest.NewRequest(method, "/internal/logins", strings.NewReader(tt.body))
			req.Header.Set("X-Internal-Key", tt.key)
			w := httptest.NewRecorder()
			loginsHandler(ai, "secret").ServeHTTP(w, req)
			if w.Code != tt.status {
				t.Fatalf("status = %d, want %d", w.Code, tt.status)
			}
			if got := strings.TrimSpace(w.Body.String()); tt.want != "" && (got != tt.want || ai.askedUser != "u") {
				t.Errorf("user=%q\n got %s\nwant %s", ai.askedUser, got, tt.want)
			}
		})
	}
}

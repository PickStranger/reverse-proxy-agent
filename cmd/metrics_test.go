package main

import (
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

// metricValues는 메트릭의 라벨 값별 현재 값을 반환한다.
func metricValues(t *testing.T, name string) map[string]float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]float64{}
	for _, f := range families {
		if f.GetName() != name {
			continue
		}
		for _, m := range f.GetMetric() {
			label := ""
			for _, l := range m.GetLabel() {
				label += l.GetValue()
			}
			values[label] = m.GetCounter().GetValue()
		}
	}
	return values
}

// Redis 장애로 판정 없이 허용한 로그인도 알림에 잡혀야 한다.
func TestRedisFailOpenIsCounted(t *testing.T) {
	before := metricValues(t, "rev_ai_failopen_total")[""]
	req := httptest.NewRequest("POST", "/internal/analyze", strings.NewReader(`{"session_token":"tok","user_id":"u"}`))
	req.Header.Set("X-Internal-Key", "secret")
	analyzeHandler(&fakeStore{err: errors.New("down")}, &fakeAI{}, func(string) string { return "" }, "secret", time.Hour).ServeHTTP(httptest.NewRecorder(), req)
	if got := metricValues(t, "rev_ai_failopen_total")[""] - before; got != 1 {
		t.Errorf("증가량 = %v, want 1", got)
	}
}

// 첫 판정 전에도 0으로 나와야 한다. 없다가 1로 나타나면 increase()가 첫 판정을 세지 못한다.
func TestMetricsStartAtZero(t *testing.T) {
	for name, labels := range map[string][]string{
		"rev_risk_decision_total":      {"allow", "challenge", "block"},
		"rev_ai_grpc_duration_seconds": {"success", "error", "timeout"},
	} {
		values := metricValues(t, name)
		for _, l := range labels {
			if _, ok := values[l]; !ok {
				t.Errorf("%s: %s 값이 없음", name, l)
			}
		}
	}
}

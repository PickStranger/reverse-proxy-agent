package grpc

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type stubAI struct {
	calls atomic.Int32
	fn    func() (*PredictResult, error)
}

func (s *stubAI) Predict(context.Context, *PredictInput) (*PredictResult, error) {
	s.calls.Add(1)
	return s.fn()
}

func (s *stubAI) ConfirmLogin(context.Context, int32) error             { return nil }
func (s *stubAI) RecentLogins(context.Context, string) ([]Login, error) { return nil, nil }

func fail(code codes.Code) func() (*PredictResult, error) {
	return func() (*PredictResult, error) { return nil, status.Error(code, "x") }
}

func wantAllow(t *testing.T, cb *CircuitBreaker) {
	t.Helper()
	resp, err := cb.Predict(context.Background(), &PredictInput{})
	if err != nil || resp.IsAnomaly || resp.RiskScore != 0 {
		t.Fatalf("resp=%+v err=%v, want ALLOW", resp, err)
	}
}

func TestBreakerOpensOnServerFailure(t *testing.T) {
	for _, code := range []codes.Code{codes.Unavailable, codes.DeadlineExceeded} {
		ai := &stubAI{fn: fail(code)}
		cb := NewCircuitBreaker(ai, 5, time.Minute)
		for range 6 {
			wantAllow(t, cb)
		}
		if n := ai.calls.Load(); n != 5 {
			t.Errorf("%v: AI 호출 %d회, want 5", code, n)
		}
	}
}

func TestBreakerIgnoresRequestErrors(t *testing.T) {
	ai := &stubAI{fn: fail(codes.ResourceExhausted)}
	cb := NewCircuitBreaker(ai, 5, time.Minute)
	for range 6 {
		wantAllow(t, cb)
	}
	if n := ai.calls.Load(); n != 6 {
		t.Errorf("AI 호출 %d회, want 6 (차단기가 열리면 안 됨)", n)
	}
}

func TestBreakerSingleProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ai := &stubAI{fn: fail(codes.Unavailable)}
		cb := NewCircuitBreaker(ai, 1, time.Minute)
		wantAllow(t, cb)
		time.Sleep(time.Minute)

		// 복구 확인 실패 → 다시 열림
		wantAllow(t, cb)
		wantAllow(t, cb)
		if n := ai.calls.Load(); n != 2 {
			t.Fatalf("AI 호출 %d회, want 2", n)
		}
		time.Sleep(time.Minute)

		// 동시 10건 중 1건만 AI로 간다
		ai.calls.Store(0)
		ai.fn = func() (*PredictResult, error) {
			time.Sleep(time.Second)
			return &PredictResult{}, nil
		}
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() { cb.Predict(context.Background(), &PredictInput{}) })
		}
		wg.Wait()
		if n := ai.calls.Load(); n != 1 {
			t.Fatalf("복구 확인 호출 %d회, want 1", n)
		}

		// 성공했으므로 닫힘
		wantAllow(t, cb)
		if n := ai.calls.Load(); n != 2 {
			t.Errorf("닫힌 뒤 호출 %d회, want 2", n)
		}
	})
}

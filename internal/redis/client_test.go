package redis

import (
	"context"
	"net"
	"testing"
	"time"
)

// 연결은 받지만 응답하지 않는 Redis 때문에 요청이 오래 멈추면 안 된다.
func TestHungRedisFailsFast(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()

	start := time.Now()
	_, err = NewClient(lis.Addr().String()).IsBlacklisted(context.Background(), "x")
	if d := time.Since(start); err == nil || d > time.Second {
		t.Errorf("err=%v, 걸린 시간=%v, want 1초 안에 오류", err, d)
	}
}

package grpc

import (
	"context"
	"net"
	"testing"
	"time"

	rbapb "github.com/PickStranger/reverse-proxy-agent/pkg/gen/rba"
	"google.golang.org/grpc"
)

type rbaServer struct {
	rbapb.UnimplementedRBAServiceServer
}

func (rbaServer) Predict(context.Context, *rbapb.PredictRequest) (*rbapb.PredictResponse, error) {
	return &rbapb.PredictResponse{RiskScore: 90}, nil
}

// AI 서버는 0~100, rev는 0~1을 쓴다.
func TestRiskScoreScale(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	rbapb.RegisterRBAServiceServer(srv, rbaServer{})
	go srv.Serve(lis)
	defer srv.Stop()

	c, err := NewGRPCAIClient(lis.Addr().String(), false, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	resp, err := c.Predict(context.Background(), &PredictInput{})
	if err != nil || resp.RiskScore != 0.9 {
		t.Errorf("resp=%+v err=%v, want 0.9", resp, err)
	}
}

package grpc

import (
	"context"
	"net"
	"reflect"
	"testing"
	"time"

	rbapb "github.com/PickStranger/reverse-proxy-agent/pkg/gen/rba"
	"google.golang.org/grpc"
)

type rbaServer struct {
	rbapb.UnimplementedRBAServiceServer
	labeled *rbapb.LabelRequest
}

func (s *rbaServer) LabelEvent(_ context.Context, r *rbapb.LabelRequest) (*rbapb.LabelResponse, error) {
	s.labeled = r
	return &rbapb.LabelResponse{}, nil
}

func (*rbaServer) Predict(context.Context, *rbapb.PredictRequest) (*rbapb.PredictResponse, error) {
	return &rbapb.PredictResponse{RiskScore: 90}, nil
}

func (*rbaServer) ListLogins(_ context.Context, r *rbapb.ListLoginsRequest) (*rbapb.ListLoginsResponse, error) {
	return &rbapb.ListLoginsResponse{Logins: []*rbapb.Login{{
		LoginTimestamp: "2026-12-11T04:00:00Z", Country: r.GetUserId(), OsName: "Linux", BrowserName: "Chrome",
		IsAnomaly: true, RiskScore: 75, Reasons: []string{"new_country"}, Confirmed: true,
	}}}, nil
}

func TestGRPCClient(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := grpc.NewServer()
	rba := &rbaServer{}
	rbapb.RegisterRBAServiceServer(srv, rba)
	go srv.Serve(lis)
	defer srv.Stop()

	c, err := NewGRPCAIClient(lis.Addr().String(), false, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	resp, err := c.Predict(context.Background(), &PredictInput{})
	// AI 서버는 0~100, rev는 0~1을 쓴다.
	if err != nil || resp.RiskScore != 0.9 {
		t.Errorf("resp=%+v err=%v, want 0.9", resp, err)
	}

	if err := c.ConfirmLogin(context.Background(), 7); err != nil {
		t.Fatal(err)
	}
	if r := rba.labeled; r.GetEventId() != 7 || r.GetIsAttack() || r.GetIsAccountTakeover() {
		t.Errorf("label = %+v, want event 7, 공격 아님", r)
	}

	logins, err := c.RecentLogins(context.Background(), "KR")
	want := []Login{{Time: "2026-12-11T04:00:00Z", Country: "KR", OS: "Linux", Browser: "Chrome", IsAnomaly: true, RiskScore: 0.75, Reasons: []string{"new_country"}, Confirmed: true}}
	if err != nil || !reflect.DeepEqual(logins, want) {
		t.Errorf("logins=%+v err=%v", logins, err)
	}
}

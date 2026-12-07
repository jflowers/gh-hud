package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1/ghhudv1connect"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
)

// TestIdleSubscriptionGetsHeartbeats: an idle hub sends nothing but
// heartbeats, each saying how often they come.
func TestIdleSubscriptionGetsHeartbeats(t *testing.T) {
	old := heartbeatEvery
	heartbeatEvery = 50 * time.Millisecond
	t.Cleanup(func() { heartbeatEvery = old })

	fake := &hubtest.Fake{Snaps: make(chan hub.Snapshot, 1)}
	fake.Snaps <- hub.Snapshot{Seq: 1}
	path, h := NewHandler(fake)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	rpc := ghhudv1connect.NewHubServiceClient(srv.Client(), srv.URL)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	st, err := rpc.Subscribe(ctx, connect.NewRequest(&pb.SubscribeRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	var kinds []string
	for len(kinds) < 3 && st.Receive() {
		switch m := st.Msg().GetMsg().(type) {
		case *pb.SubscribeResponse_Snapshot:
			kinds = append(kinds, "snapshot")
		case *pb.SubscribeResponse_Heartbeat:
			if got := m.Heartbeat.GetIntervalMs(); got != 50 {
				t.Errorf("interval_ms = %d, want 50", got)
			}
			kinds = append(kinds, "heartbeat")
		default:
			kinds = append(kinds, "other")
		}
	}
	if want := []string{"snapshot", "heartbeat", "heartbeat"}; len(kinds) != 3 || kinds[0] != want[0] || kinds[1] != want[1] || kinds[2] != want[2] {
		t.Errorf("got %v (err %v), want %v", kinds, st.Err(), want)
	}
}

// silentHub sends a snapshot and a heartbeat, then goes quiet without
// closing: what a client sees when the network between it and the hub
// dies (a router losing power) and no FIN or RST ever arrives.
type silentHub struct {
	ghhudv1connect.UnimplementedHubServiceHandler
	subs atomic.Int32
}

func (h *silentHub) Subscribe(ctx context.Context, _ *connect.Request[pb.SubscribeRequest], st *connect.ServerStream[pb.SubscribeResponse]) error {
	h.subs.Add(1)
	if err := st.Send(&pb.SubscribeResponse{Msg: &pb.SubscribeResponse_Snapshot{Snapshot: &pb.Snapshot{Seq: 1}}}); err != nil {
		return err
	}
	if err := st.Send(&pb.SubscribeResponse{Msg: &pb.SubscribeResponse_Heartbeat{Heartbeat: &pb.Heartbeat{IntervalMs: 50}}}); err != nil {
		return err
	}
	<-ctx.Done()
	return nil
}

// TestClientDropsASilentSubscription: once heartbeats stop, the client
// says it lost the hub and subscribes again instead of waiting forever.
func TestClientDropsASilentSubscription(t *testing.T) {
	sh := &silentHub{}
	path, h := ghhudv1connect.NewHubServiceHandler(sh)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := NewClient(srv.Client(), srv.URL)
	_, events := c.Subscribe(t.Context())
	waitFor(t, "lost notice", func() bool {
		select {
		case e := <-events:
			return e.Text == "lost the hub; reconnecting…"
		default:
			return false
		}
	})
	waitFor(t, "a second subscription", func() bool { return sh.subs.Load() >= 2 })
}

// TestClientKeepsAQuietOldHub: a hub that has never sent a heartbeat (an
// older one) may stay quiet: the client doesn't drop it.
func TestClientKeepsAQuietOldHub(t *testing.T) {
	fake := &hubtest.Fake{Snaps: make(chan hub.Snapshot, 1)}
	fake.Snaps <- hub.Snapshot{Seq: 1}
	old := heartbeatEvery
	heartbeatEvery = time.Hour // no heartbeat within the test
	t.Cleanup(func() { heartbeatEvery = old })
	c, _ := serve(t, sockPath(t), fake)
	snaps, events := c.Subscribe(t.Context())
	<-snaps
	select {
	case e := <-events:
		t.Errorf("event on a quiet hub: %+v", e)
	case <-time.After(300 * time.Millisecond):
	}
}

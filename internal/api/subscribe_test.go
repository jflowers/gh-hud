package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1/ghhudv1connect"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
)

// TestSubscribe_EndsWhenTheHubClosesEitherChannel: a closed channel ends
// the stream cleanly, with nothing sent for the zero value it yields. A
// stopping hub closes both, and select then picks one at random, so each
// case closes one and leaves the other open: both exits run every time.
func TestSubscribe_EndsWhenTheHubClosesEitherChannel(t *testing.T) {
	for _, tc := range []struct {
		name        string
		closeSource func(*hubtest.Fake)
	}{
		{"snapshots", func(f *hubtest.Fake) { close(f.Snaps) }},
		{"events", func(f *hubtest.Fake) { close(f.Events) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := &hubtest.Fake{Snaps: make(chan hub.Snapshot), Events: make(chan hub.Event)}
			tc.closeSource(fake)
			path, h := NewHandler(fake)
			mux := http.NewServeMux()
			mux.Handle(path, h)
			srv := httptest.NewServer(mux)
			t.Cleanup(srv.Close)

			// The deadline only stops a broken server from hanging the test.
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			rpc := ghhudv1connect.NewHubServiceClient(srv.Client(), srv.URL)
			st, err := rpc.Subscribe(ctx, connect.NewRequest(&pb.SubscribeRequest{}))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			if st.Receive() {
				t.Fatalf("received %v after the channel closed, want the stream to end", st.Msg())
			}
			if err := st.Err(); err != nil {
				t.Errorf("stream ended with %v, want a clean end", err)
			}
		})
	}
}

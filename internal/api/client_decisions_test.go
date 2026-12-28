package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"connectrpc.com/connect"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1/ghhudv1connect"
	"github.com/jflowers/gh-hud/internal/dispatch"
)

// decisionsHub serves only the ListDecisions RPC, recording the request
// it fielded and answering from a canned page; the generated
// unimplemented handler covers the rest of the service, the way
// silentHub covers Subscribe in heartbeat_test.go. The server-side
// handler is T022's, so this pins the client half alone: the filter
// crosses as given, and the page comes back built from the wire.
type decisionsHub struct {
	ghhudv1connect.UnimplementedHubServiceHandler

	mu     sync.Mutex
	got    *pb.ListDecisionsRequest
	answer *pb.ListDecisionsResponse
}

// ListDecisions records the request and answers from the canned page.
func (h *decisionsHub) ListDecisions(_ context.Context, req *connect.Request[pb.ListDecisionsRequest]) (*connect.Response[pb.ListDecisionsResponse], error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.got = req.Msg
	return connect.NewResponse(h.answer), nil
}

// sawRequest hands back the request the hub fielded.
func (h *decisionsHub) sawRequest() *pb.ListDecisionsRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.got
}

func TestClientListDecisions_CarriesTheFilterAndBuildsThePage(t *testing.T) {
	h := &decisionsHub{answer: &pb.ListDecisionsResponse{
		Entries:  []*pb.DecisionLogEntry{{Id: "e1", CaseId: "shared_failure|acme/app|ci", Repo: "acme/app"}},
		Total:    7,
		Warnings: []string{"decisions-log: skipping corrupt entry line 2: not json"},
	}}
	path, handler := ghhudv1connect.NewHubServiceHandler(h)
	mux := http.NewServeMux()
	mux.Handle(path, handler)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	c := NewClient(srv.Client(), srv.URL)
	page, err := c.ListDecisions(t.Context(), dispatch.Filter{
		Repo:      "acme/app",
		CaseID:    "shared_failure|acme/app|ci",
		SettledBy: dispatch.SettledByOwner,
		Limit:     50,
		Offset:    10,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := h.sawRequest()
	// The filter crossed as given, bounds and all: the hub's validate
	// is the gate, never a client-side clamp that would mask a refusal.
	if got.GetRepo() != "acme/app" || got.GetCaseId() != "shared_failure|acme/app|ci" ||
		got.GetSettledBy() != dispatch.SettledByOwner || got.GetLimit() != 50 || got.GetOffset() != 10 {
		t.Errorf("the request = %+v, want the filter as given", got)
	}
	if page.Total != 7 {
		t.Errorf("total = %d, want the wire page's 7", page.Total)
	}
	if len(page.Entries) != 1 || page.Entries[0].ID != "e1" || page.Entries[0].Repo != "acme/app" {
		t.Errorf("entries = %+v, want the wire page's one entry", page.Entries)
	}
	if len(page.Warnings) != 1 || page.Warnings[0] != "decisions-log: skipping corrupt entry line 2: not json" {
		t.Errorf("warnings = %q, want the read's carried back", page.Warnings)
	}
}

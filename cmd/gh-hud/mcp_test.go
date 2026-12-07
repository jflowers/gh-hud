package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/model"
)

// mcpClient serves the MCP server over an in-memory transport, reaching
// lh, and returns a client session on it.
func mcpClient(t *testing.T, lh *lazyHub, readOnly bool) *mcp.ClientSession {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := newMCPServer(lh, readOnly).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// mcpOverLAN serves f as a hub on another machine and returns a client of
// an MCP server that reaches it as gh-hud mcp -hub … would.
func mcpOverLAN(t *testing.T, f *hubtest.Fake, readOnly bool) *mcp.ClientSession {
	t.Helper()
	return mcpOverLANFlags(t, lanHub(t, f), readOnly)
}

// mcpOverLANFlags is mcpOverLAN reaching the hub with flags (lanHubInfo's).
func mcpOverLANFlags(t *testing.T, flags []string, readOnly bool) *mcp.ClientSession {
	t.Helper()
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	hf := addHubFlags(fs)
	if err := fs.Parse(flags); err != nil {
		t.Fatal(err)
	}
	*hf.stateDir = t.TempDir()
	return mcpClient(t, &lazyHub{dial: func() (hubCaller, error) { return dialHub(hf) }}, readOnly)
}

// callTool calls name and decodes its structured content into out. It
// returns the tool's error text, if the tool failed.
func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any, out any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String()
	}
	if out != nil {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, out); err != nil {
			t.Fatalf("%s: decoding %s: %v", name, raw, err)
		}
	}
	return ""
}

func toolNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	var names []string
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	return names
}

func TestMCPToolsLeaveApprovalsOut(t *testing.T) {
	f := fakeHub()
	reads := []string{"hud_attention", "hud_cases", "hud_choices", "hud_pane", "hud_rollout", "hud_run", "hud_runs", "hud_status", "hud_transcript", "hud_workspaces"}
	if got := toolNames(t, mcpOverLAN(t, f, true)); !slices.Equal(got, reads) {
		t.Errorf("read-only tools = %v, want %v", got, reads)
	}
	all := toolNames(t, mcpOverLAN(t, f, false))
	for _, want := range append(reads, "hud_dispatch", "hud_queue_add", "hud_queue_remove", "hud_cancel_run", "hud_reinspect_run", "hud_refresh", "hud_rollout_control") {
		if !slices.Contains(all, want) {
			t.Errorf("missing tool %s in %v", want, all)
		}
	}
	for _, n := range all {
		for _, banned := range []string{"approve", "reject", "gate", "merge", "finish"} {
			if strings.Contains(n, banned) {
				t.Errorf("tool %s offers what stays with you", n)
			}
		}
	}
}

func TestMCPStatusAndRuns(t *testing.T) {
	cs := mcpOverLAN(t, fakeHub(), true)
	var st statusView
	if msg := callTool(t, cs, "hud_status", nil, &st); msg != "" {
		t.Fatal(msg)
	}
	if len(st.Agents) != 1 || st.Agents[0].Machine != "lap2" || len(st.Queue) != 1 || st.Epics[0].NeedYou != 1 {
		t.Errorf("hud_status = %+v", st)
	}
	var rs runsOut
	if msg := callTool(t, cs, "hud_runs", map[string]any{"status": "failed"}, &rs); msg != "" {
		t.Fatal(msg)
	}
	if len(rs.Runs) != 1 || rs.Runs[0].ID != "r1" || rs.Runs[0].Reason != "boom" {
		t.Errorf("hud_runs status=failed = %+v", rs)
	}
	var r runView
	if msg := callTool(t, cs, "hud_run", map[string]any{"run": "https://github.com/acme/app/issues/7"}, &r); msg != "" || r.ID != "r2" {
		t.Errorf("hud_run by ref = %+v %s", r, msg)
	}
	if msg := callTool(t, cs, "hud_run", map[string]any{"run": "nope"}, nil); !strings.Contains(msg, "no run nope") {
		t.Errorf("hud_run nope: %q", msg)
	}
}

func TestMCPAttentionRanksAndFilters(t *testing.T) {
	f := fakeHub()
	snap := f.Snap
	snap.Res = &model.FetchResult{User: "me", Items: []model.Item{
		{Kind: model.KindPR, Repo: "acme/app", Num: 5, URL: "https://github.com/acme/app/pull/5", Title: "mine, green", Cats: model.CatMy, CI: model.CIOK},
		{Kind: model.KindPR, Repo: "acme/app", Num: 6, URL: "https://github.com/acme/app/pull/6", Title: "review me, red", Cats: model.CatRQ, CI: model.CIFail, Merge: "⚠️"},
	}, CutShort: []model.SectionCut{{Section: "queue", Shown: 100, Total: 140}}}
	snap.Stages = map[string]dispatch.Stage{"https://github.com/acme/app/pull/6": {Kind: dispatch.StageNext, Reason: "slot free"}}
	f.SetSnap(snap)
	cs := mcpOverLAN(t, f, true)

	var a attentionOut
	if msg := callTool(t, cs, "hud_attention", nil, &a); msg != "" {
		t.Fatal(msg)
	}
	if a.Total != 2 || len(a.Items) != 2 || a.Items[0].Ref != "acme/app#6" {
		t.Fatalf("hud_attention = %+v", a)
	}
	top := a.Items[0]
	if top.CI != "fail" || !top.Conflict || top.Stage != string(dispatch.StageNext) || !slices.Equal(top.Sections, []string{"review"}) {
		t.Errorf("top item = %+v", top)
	}
	if mine := a.Items[1]; mine.LastRun == nil || mine.LastRun.ID != "r1" || mine.LastRun.Status != "failed" {
		t.Errorf("acme/app#5's last run = %+v", mine.LastRun)
	}
	if len(a.CutShort) != 1 || a.CutShort[0] != "queue: 100 of 140 shown" {
		t.Errorf("cut_short = %v", a.CutShort)
	}
	if msg := callTool(t, cs, "hud_attention", map[string]any{"section": "mine", "limit": 5}, &a); msg != "" || a.Total != 1 || a.Items[0].Ref != "acme/app#5" {
		t.Errorf("section=mine = %+v %s", a, msg)
	}
	if msg := callTool(t, cs, "hud_attention", map[string]any{"section": "bogus"}, nil); !strings.Contains(msg, `no section "bogus"`) {
		t.Errorf("section=bogus: %q", msg)
	}
}

func TestMCPDispatchAndQueue(t *testing.T) {
	f := fakeHub()
	cs := mcpOverLAN(t, f, false)
	f.Expires = time.Date(2026, 12, 6, 15, 4, 0, 0, time.UTC)
	var d startingView
	if msg := callTool(t, cs, "hud_dispatch", map[string]any{"ref": "acme/app#8"}, &d); msg != "" {
		t.Fatal(msg)
	}
	if d.Ref != "acme/app#8" || d.Task != "issue" || !d.TryingUntil.Equal(f.Expires) || f.Called("Start issue https://github.com/acme/app/issues/8") != 1 {
		t.Errorf("dispatch = %+v, calls %v", d, f.Calls)
	}
	if msg := callTool(t, cs, "hud_dispatch", map[string]any{"ref": "acme/app#8", "task": "review"}, nil); !strings.Contains(msg, "review can't run on acme/app#8") {
		t.Errorf("dispatch of a task that can't run: %q", msg)
	}
	var q queuedOut
	if msg := callTool(t, cs, "hud_queue_add", map[string]any{"ref": "acme/app#8"}, &q); msg != "" || q.Position != 2 || q.Task != "issue" {
		t.Errorf("queue add = %+v %s", q, msg)
	}
	if msg := callTool(t, cs, "hud_queue_remove", map[string]any{"ref": "acme/app#9", "task": "rebase"}, nil); msg != "" || f.Called("Unqueue rebase acme/app#9") != 1 {
		t.Errorf("queue remove: %s, calls %v", msg, f.Calls)
	}
	if msg := callTool(t, cs, "hud_cancel_run", map[string]any{"run": "acme/app#7"}, nil); msg != "" || f.Called("CancelRun r2") != 1 {
		t.Errorf("cancel: %s, calls %v", msg, f.Calls)
	}
}

func TestMCPTranscriptAndPane(t *testing.T) {
	f := fakeHub()
	cs := mcpOverLAN(t, f, true)
	var tr transcriptOut
	if msg := callTool(t, cs, "hud_transcript", map[string]any{"run": "r1", "last": 5}, &tr); msg != "" {
		t.Fatal(msg)
	}
	if tr.Run.ID != "r1" || len(tr.Tr.Messages) != 1 || f.Called("Transcript r1 5") != 1 {
		t.Errorf("transcript = %+v, calls %v", tr, f.Calls)
	}
	var p textOut
	if msg := callTool(t, cs, "hud_pane", map[string]any{"run": "r2"}, &p); msg != "" || p.Text != "pane text\n" {
		t.Errorf("pane = %+v %s", p, msg)
	}
}

// The server starts without a hub and dials on each call until one answers.
func TestMCPDialsLazily(t *testing.T) {
	f := fakeHub()
	up := false
	dials := 0
	lh := &lazyHub{dial: func() (hubCaller, error) {
		dials++
		if !up {
			return nil, errNoHub
		}
		return fakeCaller{f}, nil
	}}
	cs := mcpClient(t, lh, true)
	if msg := callTool(t, cs, "hud_status", nil, nil); !strings.Contains(msg, "no hub is running") {
		t.Errorf("without a hub: %q", msg)
	}
	up = true
	var st statusView
	if msg := callTool(t, cs, "hud_status", nil, &st); msg != "" || len(st.Agents) != 1 {
		t.Errorf("with a hub: %+v %s", st, msg)
	}
	callTool(t, cs, "hud_status", nil, nil)
	if dials != 2 {
		t.Errorf("dialed %d times, want 2 (the client is kept once it answers)", dials)
	}
}

func TestUnreachable(t *testing.T) {
	for err, want := range map[error]bool{
		errors.New(`unavailable: dial unix hub.sock: connect: connection refused`): true,
		errors.New("no run acme/app#1"):                                            false,
	} {
		if got := unreachable(err); got != want {
			t.Errorf("unreachable(%v) = %v", err, got)
		}
	}
}

// fakeCaller is f as a hubCaller, without a transport in between.
type fakeCaller struct{ *hubtest.Fake }

func (c fakeCaller) Fetch(context.Context) (hub.Snapshot, error) { return c.Snapshot(), nil }

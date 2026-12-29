package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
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
	reads := []string{"hud_attention", "hud_cases", "hud_choices", "hud_decisions", "hud_pane", "hud_rollout", "hud_run", "hud_runs", "hud_status", "hud_transcript", "hud_workspaces"}
	if got := toolNames(t, mcpOverLAN(t, f, true)); !slices.Equal(got, reads) {
		t.Errorf("read-only tools = %v, want %v", got, reads)
	}
	all := toolNames(t, mcpOverLAN(t, f, false))
	for _, want := range append(reads, "hud_dispatch", "hud_queue_add", "hud_queue_remove", "hud_cancel_run", "hud_reinspect_run", "hud_refresh", "hud_rollout_control", "hud_case_action", "hud_cancel_action") {
		if !slices.Contains(all, want) {
			t.Errorf("missing tool %s in %v", want, all)
		}
	}
	for _, n := range all {
		// A release's deployment review is Jay's too (gh-hud#829): no
		// tool cuts, approves or rejects one.
		for _, banned := range []string{"approve", "reject", "gate", "merge", "finish", "release"} {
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

// TestMCPCases_ReturnActionsWithTheDecision holds FR-013's read half:
// hud_cases answers with the decision's actions — kind, label and the
// parameters to run it — in the same call, and a decision without actions
// answers exactly as before (contracts/mcp-tools.md, FR-003, SC-007).
func TestMCPCases_ReturnActionsWithTheDecision(t *testing.T) {
	// One action per parameter-carrying kind, every one well-formed as the
	// hub's own intake would have left it (data-model.md): the ci decision
	// shows what a model sees on the wire for each kind's parameters.
	actions := []dispatch.CaseAction{
		{Kind: dispatch.CaseActionRerunWorkflow, Label: "Re-run ci", Repo: "acme/app",
			RunID: 123456789, PRNumbers: []int64{101, 102}, Check: "ci"},
		{Kind: dispatch.CaseActionRerunCheck, Label: "Re-run ci-linux", Repo: "acme/app",
			JobName: "ci-linux", Check: "ci"},
		{Kind: dispatch.CaseActionPostComment, Label: "Post /ok-to-test", Repo: "acme/app",
			Comment: "/ok-to-test", PRNumbers: []int64{101}},
		{Kind: dispatch.CaseActionNoopPush, Label: "Push empty commit to fix-ci", Repo: "acme/app",
			Branch: "fix-ci", PRNumbers: []int64{101}},
	}
	f := fakeHub()
	snap := f.Snap
	snap.Cases = []dispatch.Case{
		{
			ID: "shared_failure|acme/app|ci", Kind: dispatch.CaseSharedFailure, Repo: "acme/app", Check: "ci",
			CaseFacts: dispatch.CaseFacts{PRs: []int{101, 102}},
			Decision: &dispatch.Decision{
				Case: "shared_failure|acme/app|ci", Kind: dispatch.DecideEscalate,
				Summary: "ci fails on the merge commit",
				Options: []string{"Re-run the workflow", "Re-run the ci-linux check",
					"Post /ok-to-test", "Push an empty commit to fix-ci"},
				Actions: actions,
				By:      "hud-supervisor",
				Facts:   dispatch.CaseFacts{PRs: []int{101, 102}},
				Decided: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC),
			},
		},
		{ // The old shape, options alone: no actions is the same answer as
			// before the feature (FR-003, SC-004).
			ID: "shared_failure|acme/app|lint", Kind: dispatch.CaseSharedFailure, Repo: "acme/app", Check: "lint",
			CaseFacts: dispatch.CaseFacts{PRs: []int{101}},
			Decision: &dispatch.Decision{
				Case: "shared_failure|acme/app|lint", Kind: dispatch.DecideEscalate,
				Summary: "lint fails", Options: []string{"Fix it by hand"},
				By:      "hud-supervisor",
				Facts:   dispatch.CaseFacts{PRs: []int{101}},
				Decided: time.Date(2026, 12, 12, 11, 0, 0, 0, time.UTC),
			},
		},
	}
	f.SetSnap(snap)
	cs := mcpOverLAN(t, f, true)

	var out casesOut
	if msg := callTool(t, cs, "hud_cases", nil, &out); msg != "" {
		t.Fatal(msg)
	}
	if len(out.Cases) != 2 {
		t.Fatalf("hud_cases brought %d cases, want 2: %+v", len(out.Cases), out.Cases)
	}
	d := out.Cases[0].Decision
	if d == nil || len(d.Actions) != len(actions) {
		t.Fatalf("the ci decision's actions = %+v (decision %+v)", d.Actions, d)
	}
	for i, got := range d.Actions {
		w := actions[i]
		if got.Kind != w.Kind || got.Label != w.Label || got.Repo != w.Repo || got.RunID != w.RunID ||
			!slices.Equal(got.PRNumbers, w.PRNumbers) || got.JobName != w.JobName ||
			got.Comment != w.Comment || got.Branch != w.Branch || got.Check != w.Check {
			t.Errorf("action %d = %+v, want %+v", i, got, w)
		}
	}
	if old := out.Cases[1].Decision; old == nil || len(old.Actions) != 0 {
		t.Errorf("the lint decision, options only, = %+v", old)
	}

	// The wire shape a model reads (contracts/mcp-tools.md): every
	// parameter name the contract's example and per-kind tables spell,
	// and no actions key on the old shape.
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"actions":[`,
		`"kind":"rerun_workflow"`, `"run_id":123456789`,
		`"kind":"rerun_check"`, `"job_name":"ci-linux"`,
		`"kind":"post_comment"`, `"comment":"/ok-to-test"`,
		`"kind":"noop_push"`, `"branch":"fix-ci"`,
		`"label":"Re-run ci"`, `"repo":"acme/app"`,
		`"pr_numbers":[101,102]`, `"pr_numbers":[101]`, `"check":"ci"`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("hud_cases JSON lacks %s in:\n%s", want, raw)
		}
	}
	rawOld, err := json.Marshal(out.Cases[1].Decision)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawOld), "actions") {
		t.Errorf("a decision without actions carries an actions key: %s", rawOld)
	}
}

// TestMCPDecisions_ServesThePageAndSendsTheFilterWhole holds FR-012's
// mapping: the eight terms hud_decisions takes are the eight fields of
// the hub's ListDecisions RPC, and they cross whole — match terms,
// parsed bounds, enums, page window — while the page that comes back
// answers as the envelope contracts/mcp.md fixes: entries newest first,
// the total before the page was carved, the warnings the hub's read
// raised (quickstart.md US3).
func TestMCPDecisions_ServesThePageAndSendsTheFilterWhole(t *testing.T) {
	page, _, _ := decisionPageFixture()
	h := &decisionFilterHub{Fake: &hubtest.Fake{Decisions: page}}
	cs := mcpOverLANFlags(t, lanHub(t, h), true)

	var out decisionsView
	args := map[string]any{
		"repo":       "acme/app",
		"case_id":    "shared_failure|acme/app|ci",
		"since":      "2026-01-02",
		"until":      "2026-01-03T04:05:06Z",
		"settled_by": "owner",
		"outcome":    "check_passed",
		"limit":      7,
		"offset":     3,
	}
	if msg := callTool(t, cs, "hud_decisions", args, &out); msg != "" {
		t.Fatal(msg)
	}
	want := dispatch.Filter{
		Repo:      "acme/app",
		CaseID:    "shared_failure|acme/app|ci",
		Since:     ptrTime(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)),
		Until:     ptrTime(time.Date(2026, 1, 3, 4, 5, 6, 0, time.UTC)),
		SettledBy: dispatch.SettledByOwner,
		Outcome:   dispatch.OutcomeCheckPassed,
		Limit:     7,
		Offset:    3,
	}
	if got := h.filter(); !sameFilter(got, want) {
		t.Errorf("filter = %+v, want %+v", got, want)
	}
	// The page answers whole: both fixture entries, the total, and the
	// settlement's shape a model reads.
	if out.Total != 2 || len(out.Entries) != 2 {
		t.Fatalf("page = %d entries (total %d), want the fixture's two and its total", len(out.Entries), out.Total)
	}
	first := out.Entries[0]
	if first.CaseID != "shared_failure|acme/app|lint" || first.SettledBy != dispatch.SettledByOwner ||
		first.Settlement != dispatch.SettlementApproved || first.Outcome != dispatch.OutcomeCheckPassed {
		t.Errorf("entries[0] = %+v, want the lint settlement as the fixture froze it", first)
	}
	if first.Applied == nil || first.Applied.Kind != dispatch.DecideLinkFix || first.Applied.FixPR != 42 {
		t.Errorf("entries[0].applied = %+v, want a link_fix on PR 42", first.Applied)
	}

	// A duration counts back from the call's own now — the CLI's forms
	// (7d, 24h) — and a term left out crosses as the zero the hub
	// resolves: unset is the hub's default page, never a clamp here.
	before := time.Now()
	if msg := callTool(t, cs, "hud_decisions", map[string]any{"since": "7d", "until": "24h"}, &out); msg != "" {
		t.Fatal(msg)
	}
	after := time.Now()
	got := h.filter()
	if got.Since == nil || got.Until == nil {
		t.Fatalf("bounds = %+v, want 7d and 24h parsed back from the call's now", got)
	}
	if got.Since.Before(before.Add(-7*24*time.Hour)) || got.Since.After(after.Add(-7*24*time.Hour)) {
		t.Errorf("since = %v, want seven days back within [%v, %v]", *got.Since,
			before.Add(-7*24*time.Hour), after.Add(-7*24*time.Hour))
	}
	if got.Until.Before(before.Add(-24*time.Hour)) || got.Until.After(after.Add(-24*time.Hour)) {
		t.Errorf("until = %v, want 24h back within [%v, %v]", *got.Until,
			before.Add(-24*time.Hour), after.Add(-24*time.Hour))
	}
	if got.Repo != "" || got.CaseID != "" || got.SettledBy != "" || got.Outcome != "" ||
		got.Limit != 0 || got.Offset != 0 {
		t.Errorf("filter = %+v, want only the bounds set, the rest crossing unset for the hub to resolve", got)
	}
}

// TestMCPDecisions_WireShapeIsTheContractsEnvelope pins the JSON a model
// reads (contracts/mcp.md's Response): the envelope's three keys, and
// entries whose camelCase keys mirror the proto's DecisionLogEntry —
// with no run detail inline: that lives in the transcript (SC-006).
func TestMCPDecisions_WireShapeIsTheContractsEnvelope(t *testing.T) {
	page, _, _ := decisionPageFixture()
	cs := mcpOverLAN(t, &hubtest.Fake{Decisions: page}, true)

	var out decisionsView
	if msg := callTool(t, cs, "hud_decisions", nil, &out); msg != "" {
		t.Fatal(msg)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`"entries":[`, `"total":2`, `"warnings":[]`,
		`"case_id":"shared_failure|acme/app|lint"`,
		`"settled_by":"owner"`, `"settlement":"approved"`,
		`"kind":"link_fix"`, `"fix_pr":42`,
		`"run_ids":["run-2"]`, `"outcome":"check_passed"`,
	} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("hud_decisions JSON lacks %s in:\n%s", want, raw)
		}
	}
	// SC-006 keeps run detail in the transcript: the entry carries the
	// run ids, never the run's own fields.
	for _, banned := range []string{`"Epic":`, `"Pipeline":`, `"Prompt":`, `"PieceVerdict":`} {
		if strings.Contains(string(raw), banned) {
			t.Errorf("hud_decisions JSON carries run detail inline (%s): %s", banned, raw)
		}
	}
}

// TestMCPDecisions_EmptyFilterAnswersAnEmptyEnvelope holds US3 AC4 and
// contracts/mcp.md's response floor: a filter that matches nothing is
// success — entries [] and warnings [], never null — not an error, and
// the ask still reaches the hub's log (the read runs; nothing is
// inferred client-side).
func TestMCPDecisions_EmptyFilterAnswersAnEmptyEnvelope(t *testing.T) {
	f := fakeHub()
	cs := mcpOverLAN(t, f, true)

	var out decisionsView
	if msg := callTool(t, cs, "hud_decisions", map[string]any{"repo": "acme/none"}, &out); msg != "" {
		t.Fatal(msg)
	}
	if out.Entries == nil || len(out.Entries) != 0 {
		t.Errorf("entries = %#v, want [] — contracts/mcp.md's empty answer, never null", out.Entries)
	}
	if out.Warnings == nil || len(out.Warnings) != 0 {
		t.Errorf("warnings = %#v, want []", out.Warnings)
	}
	if out.Total != 0 {
		t.Errorf("total = %d, want 0", out.Total)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"entries":[],"total":0,"warnings":[]}`; string(raw) != want {
		t.Errorf("envelope = %s, want %s", raw, want)
	}
	if got := f.Called("ListDecisions acme/none"); got != 1 {
		t.Errorf("ListDecisions reached the hub %d times, want the one ask", got)
	}
}

// TestMCPDecisions_RejectsBadInputBeforeAnyHubCall holds the input floor
// contracts/mcp.md's schema fixes: the enums and bounds are the hub's own
// (settled_by owner|council|rule, outcome unknown|check_passed, limit
// 1..1000, offset from 0), an argument nobody accepts is refused naming
// it, and a since/until that names no moment is the tool's own error
// before any dial — every failure answered as a tool error, so no
// session spends a hub call discovering one.
func TestMCPDecisions_RejectsBadInputBeforeAnyHubCall(t *testing.T) {
	f := fakeHub()
	cs := mcpOverLAN(t, f, true)

	// Each row names the substrings its tool error must carry: the value
	// the schema refused, or the bound it named. What is deliberately
	// absent from every row's outcome is a success — and the foot of the
	// test holds the proof: not one call reached the hub.
	runs := []struct {
		name string
		args map[string]any
		want []string
	}{
		{"settled_by outside the enum", map[string]any{"settled_by": "boss"},
			[]string{"boss", "owner"}},
		{"outcome outside the enum", map[string]any{"outcome": "fixed"},
			[]string{"fixed", "unknown"}},
		{"limit zero", map[string]any{"limit": 0},
			[]string{"less than 1"}},
		{"limit past the max", map[string]any{"limit": 1001},
			[]string{"1001"}},
		{"offset negative", map[string]any{"offset": -1},
			[]string{"-1"}},
		{"limit not an integer", map[string]any{"limit": "seven"},
			[]string{"integer"}},
		{"since names no moment", map[string]any{"since": "yesterday"},
			[]string{`since "yesterday"`}},
		{"until names no moment", map[string]any{"until": "never"},
			[]string{`until "never"`}},
		// additionalProperties: false (the contract's schema): an
		// argument nobody accepts is refused, naming the property.
		{"an argument nobody accepts", map[string]any{"force": true},
			[]string{"force"}},
	}
	for _, r := range runs {
		t.Run(r.name, func(t *testing.T) {
			msg := callTool(t, cs, "hud_decisions", r.args, nil)
			if msg == "" {
				t.Fatalf("hud_decisions %v answered success, want a tool error", r.args)
			}
			for _, want := range r.want {
				if !strings.Contains(msg, want) {
					t.Errorf("tool error %q lacks %q", msg, want)
				}
			}
		})
	}
	if got := f.Called("ListDecisions"); got != 0 {
		t.Errorf("ListDecisions reached the hub %d times behind a malformed ask, want 0", got)
	}
}

// TestMCPDecisions_SchemaAndAnnotationsMatchTheContract pins what a
// model sees before it ever calls (contracts/mcp.md's Tool Definition):
// eight properties mapping 1:1 onto the RPC's request fields, their
// enums and bounds, no required argument among them, additionalProperties
// refused — and the read-only hint FR-012 fixes, since the log is listed,
// never written.
func TestMCPDecisions_SchemaAndAnnotationsMatchTheContract(t *testing.T) {
	cs := mcpOverLAN(t, fakeHub(), true)
	var found *mcp.Tool
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		if tool.Name == "hud_decisions" {
			found = tool
		}
	}
	if found == nil {
		t.Fatal("hud_decisions missing from the served tools")
	}
	if found.Annotations == nil || !found.Annotations.ReadOnlyHint {
		t.Errorf("hud_decisions annotations = %+v, want the read-only hint", found.Annotations)
	}
	raw, err := json.Marshal(found.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema map[string]any
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if schema["type"] != "object" {
		t.Errorf("input schema type = %v, want object", schema["type"])
	}
	if ap, ok := schema["additionalProperties"]; !ok || ap != false {
		t.Errorf("additionalProperties = %v (present %t), want false", ap, ok)
	}
	props, _ := schema["properties"].(map[string]any)
	names := make([]string, 0, len(props))
	for name := range props {
		names = append(names, name)
	}
	slices.Sort(names)
	wantProps := []string{"case_id", "limit", "offset", "outcome", "repo", "settled_by", "since", "until"}
	if !slices.Equal(names, wantProps) {
		t.Errorf("properties = %v, want %v", names, wantProps)
	}
	if req, ok := schema["required"]; ok {
		t.Errorf("required = %v, want none — every term is optional, the hub defaults the rest", req)
	}
	prop := func(name string) map[string]any { p, _ := props[name].(map[string]any); return p }
	if enum, _ := prop("settled_by")["enum"].([]any); !slices.Equal(enum, []any{"owner", "council", "rule"}) {
		t.Errorf("settled_by enum = %v, want [owner council rule]", prop("settled_by")["enum"])
	}
	if enum, _ := prop("outcome")["enum"].([]any); !slices.Equal(enum, []any{"unknown", "check_passed"}) {
		t.Errorf("outcome enum = %v, want [unknown check_passed]", prop("outcome")["enum"])
	}
	if minimum, _ := prop("limit")["minimum"].(float64); minimum != 1 {
		t.Errorf("limit minimum = %v, want 1", prop("limit")["minimum"])
	}
	if maximum, _ := prop("limit")["maximum"].(float64); maximum != 1000 {
		t.Errorf("limit maximum = %v, want 1000", prop("limit")["maximum"])
	}
	if minimum, _ := prop("offset")["minimum"].(float64); minimum != 0 {
		t.Errorf("offset minimum = %v, want 0", prop("offset")["minimum"])
	}
	if d, _ := prop("since")["description"].(string); !strings.Contains(d, "RFC3339") || !strings.Contains(d, "7d") {
		t.Errorf("since description = %q, want the forms a model needs: RFC3339 and 7d named", d)
	}
}

// TestMCPDecisions_SurfacesTheHubsError holds the failure a model reads:
// a hub that can't serve the read comes back as a tool error carrying
// the hub's reason — never a silent empty page, which would read as a
// log with nothing in it.
func TestMCPDecisions_SurfacesTheHubsError(t *testing.T) {
	f := fakeHub()
	f.Err = errors.New("boom")
	cs := mcpOverLAN(t, f, true)

	if msg := callTool(t, cs, "hud_decisions", map[string]any{"repo": "acme/app"}, nil); msg == "" || !strings.Contains(msg, "boom") {
		t.Errorf("hud_decisions answered %q, want the hub's error surfaced", msg)
	}
}

// caseActionEnvelope is the wire shape both case-action tools answer with
// (contracts/mcp-tools.md): what happened, and the status to branch on.
// A test-local type, not the implementation's, so the test holds the
// contract a model sees rather than the struct that produces it.
type caseActionEnvelope struct {
	Result string `json:"result"`
	Status string `json:"status"`
}

// TestMCPCaseAction_RejectsMalformedInputBeforeAnyLookup holds the input
// floor contracts/mcp-tools.md fixes for both case-action tools:
// case_id and action_index are required, the index is an integer 0-based,
// the case id meets FR-006's bounds (non-empty, at most 512 characters, no
// control characters) — every failure answering as a tool error before any
// lookup (quickstart Scenario 6): the hub's dispatch-side guards are its
// floor; these are the tool's own, so a malformed ask never becomes a hub
// call, and no session spends a lookup discovering one.
func TestMCPCaseAction_RejectsMalformedInputBeforeAnyLookup(t *testing.T) {
	f := fakeHub()
	cs := mcpOverLAN(t, f, false)
	const id = "shared_failure|acme/app|ci"

	// Each row names the substrings its tool error must carry: the field
	// that failed, or the FR-006 cause. What is deliberately absent from
	// every row's outcome is a success — and the foot of the table holds
	// the proof: not one call reached the hub.
	runs := []struct {
		tool string
		args map[string]any
		want []string
	}{
		{"hud_case_action", map[string]any{"action_index": 0},
			[]string{`"case_id"`}},
		{"hud_case_action", map[string]any{"case_id": id},
			[]string{`"action_index"`}},
		{"hud_case_action", map[string]any{"case_id": id, "action_index": "zero"},
			[]string{"integer"}},
		{"hud_case_action", map[string]any{"case_id": id, "action_index": -1},
			[]string{"action_index", "0-based", "-1"}},
		{"hud_case_action", map[string]any{"case_id": "", "action_index": 0},
			[]string{"invalid case id", "empty"}},
		{"hud_case_action", map[string]any{"case_id": strings.Repeat("x", 513), "action_index": 0},
			[]string{"invalid case id", "512"}},
		{"hud_case_action", map[string]any{"case_id": "shared_failure|acme/app\nci", "action_index": 0},
			[]string{"invalid case id", "control characters"}},
		// The cancel tool shares the floor: same required pair, same
		// bounds, since its arguments name the same pair (contracts/
		// mcp-tools.md: input identical to hud_case_action's).
		{"hud_cancel_action", map[string]any{"action_index": 0},
			[]string{`"case_id"`}},
		{"hud_cancel_action", map[string]any{"case_id": "shared_failure|acme/app\nci", "action_index": 0},
			[]string{"invalid case id", "control characters"}},
		{"hud_cancel_action", map[string]any{"case_id": id, "action_index": -1},
			[]string{"action_index", "0-based", "-1"}},
		// additionalProperties: false (the contract's schema): an
		// argument nobody accepts is refused, naming the property.
		{"hud_case_action", map[string]any{"case_id": id, "action_index": 0, "force": true},
			[]string{"force"}},
	}
	for _, r := range runs {
		msg := callTool(t, cs, r.tool, r.args, nil)
		if msg == "" {
			t.Errorf("%s %v: answered %+v, want a tool error", r.tool, r.args, msg)
			continue
		}
		for _, want := range r.want {
			if !strings.Contains(msg, want) {
				t.Errorf("%s %v: tool error %q lacks %q", r.tool, r.args, msg, want)
			}
		}
	}
	for _, call := range []string{"ExecuteCaseAction", "CancelPendingAction"} {
		if got := f.Called(call); got != 0 {
			t.Errorf("%s reached the hub %d times behind a malformed ask, want 0", call, got)
		}
	}
}

// TestMCPCaseAction_RunsAndStopsThroughTheHub holds FR-013's act half:
// both tools delegate to the hub's ExecuteCaseAction / CancelPendingAction
// and answer its result and status whole — ok on an immediate tap,
// pending_undo while the undo window stands for hud_cancel_action to
// close, cancelled the cancel's alone (FR-014) — the hub answering status
// error stays content rather than a tool transport error (FR-017: the
// model reads the sanitized reason out of result), and a hub refusal
// comes back as a tool error naming the case it named (quickstart
// Scenario 6).
func TestMCPCaseAction_RunsAndStopsThroughTheHub(t *testing.T) {
	f := fakeHub()
	cs := mcpOverLAN(t, f, false)
	const id = "shared_failure|acme/app|ci"
	var out caseActionEnvelope

	// An immediate tap: the hub's canned ok reaches the model whole.
	if msg := callTool(t, cs, "hud_case_action", map[string]any{"case_id": id, "action_index": 0}, &out); msg != "" {
		t.Fatal(msg)
	}
	if out.Result != "ran" || out.Status != "ok" {
		t.Errorf("hud_case_action = %+v, want the hub's {ran ok}", out)
	}

	// An undoable tap answers pending_undo, the window standing between
	// the tap and the side effect (FR-010) — content, not an error.
	f.Exec = &dispatch.ExecutionResult{Status: dispatch.ExecutionPendingUndo,
		Result: "noop_push on acme/app runs when its ~5 s undo window closes", CaseID: id, ActionIndex: 1}
	if msg := callTool(t, cs, "hud_case_action", map[string]any{"case_id": id, "action_index": 1}, &out); msg != "" {
		t.Fatal(msg)
	}
	if out.Status != "pending_undo" || !strings.Contains(out.Result, "undo window") {
		t.Errorf("hud_case_action (undo tier) = %+v, want the pending_undo answer passed whole", out)
	}

	// A failed execution stays in the envelope (FR-017), where result
	// carries the sanitized reason; a transport error would lose it.
	f.Exec = &dispatch.ExecutionResult{Status: dispatch.ExecutionError,
		Result: "Re-running run 123456789 on acme/app: GitHub says not found", CaseID: id, ActionIndex: 0}
	if msg := callTool(t, cs, "hud_case_action", map[string]any{"case_id": id, "action_index": 0}, &out); msg != "" {
		t.Fatalf("a status error came back as a tool error: %q", msg)
	}
	if out.Status != "error" || !strings.Contains(out.Result, "not found") {
		t.Errorf("hud_case_action (failed run) = %+v, want the error status with its reason", out)
	}

	// Cancel closes the window and answers cancelled — its status alone
	// (FR-014) — with nothing side-effecting (FR-010's second scenario).
	if msg := callTool(t, cs, "hud_cancel_action", map[string]any{"case_id": id, "action_index": 1}, &out); msg != "" {
		t.Fatal(msg)
	}
	if out.Status != "cancelled" || out.Result != "nothing ran" {
		t.Errorf("hud_cancel_action = %+v, want the hub's cancelled answer", out)
	}

	// A cancel with nothing to cancel is answered inside the result, as
	// the hub answers it: an error status saying why nothing stood to
	// stop, not a transport error (FR-014, contracts/hub-api.md).
	f.Cancel = &dispatch.ExecutionResult{Status: dispatch.ExecutionError,
		Result: "Nothing to cancel: no undo window is open for that case action", CaseID: id, ActionIndex: 0}
	if msg := callTool(t, cs, "hud_cancel_action", map[string]any{"case_id": id, "action_index": 0}, &out); msg != "" {
		t.Fatalf("nothing-to-cancel came back as a tool error: %q", msg)
	}
	if out.Status != "error" || !strings.Contains(out.Result, "Nothing to cancel") {
		t.Errorf("hud_cancel_action (nothing pending) = %+v, want the hub's reason in the envelope", out)
	}

	// Each pair reached the hub exactly as asked: the args the model sent
	// are the args the hub ran, index and id both.
	for call, want := range map[string]int{
		"ExecuteCaseAction " + id + " 0":   2, // the ok tap, then the failed one
		"ExecuteCaseAction " + id + " 1":   1, // the pending_undo tap
		"CancelPendingAction " + id + " 1": 1,
		"CancelPendingAction " + id + " 0": 1,
	} {
		if got := f.Called(call); got != want {
			t.Errorf("%s: hub saw it %d times, want %d", call, got, want)
		}
	}

	// A refusal the hub maps (unknown case, FR-015's NOT_FOUND) is a
	// tool error that names the case, so the model learns which ask
	// found no case (quickstart Scenario 6).
	f.Err = dispatch.ErrUnknownCase
	if msg := callTool(t, cs, "hud_case_action", map[string]any{"case_id": id, "action_index": 0}, nil); msg == "" ||
		!strings.Contains(msg, "unknown case") || !strings.Contains(msg, id) {
		t.Errorf("unknown case refused as %q, want a tool error naming %s", msg, id)
	}
}

// TestMCPCaseToolDescriptions_MentionExecutableActions holds the description
// half of contracts/mcp-tools.md (T046): a model chooses among these tools
// by their descriptions before it ever calls one, so hud_cases's description
// must say its decisions may carry executable actions — kind, label and the
// parameters to run them — and name the pair that runs and stops them; the
// pair's own descriptions must say what they take (case id and index, from
// hud_cases's list) and what the undo window means; and the server's
// instructions must still be a true map of the tools that act, counting the
// pair among them now that they exist.
func TestMCPCaseToolDescriptions_MentionExecutableActions(t *testing.T) {
	cs := mcpOverLAN(t, fakeHub(), false)
	desc := map[string]string{}
	var names []string
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		desc[tool.Name] = tool.Description
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	for _, r := range []struct {
		tool string
		want []string
	}{
		// contracts/mcp-tools.md on hud_cases: the description "MUST be
		// updated to mention that decisions may carry executable actions
		// with kind, label, and execution parameters" — and the pair that
		// executes them.
		{"hud_cases", []string{"executable actions", "kind", "label", "parameters",
			"hud_case_action", "hud_cancel_action"}},
		// The same contract's "Tool description (for model)" for the acting
		// tool: case_id + action_index, the reference to hud_cases as the
		// list, and the hint that tells the model which index is which.
		{"hud_case_action", []string{"executable action", "hud_cases", "kind, label",
			"0-based", "hud_cancel_action"}},
		// The undo affordance, tied to the tool whose pending_undo it closes.
		{"hud_cancel_action", []string{"hud_case_action", "undo window"}},
	} {
		d, ok := desc[r.tool]
		if !ok {
			t.Fatalf("%s missing from the served tools %v", r.tool, names)
		}
		for _, want := range r.want {
			if !strings.Contains(d, want) {
				t.Errorf("%s's description lacks %q:\n%s", r.tool, want, d)
			}
		}
	}
	for _, want := range []string{"case actions", "executable actions", "hud_case_action", "hud_cancel_action"} {
		if !strings.Contains(mcpInstructions, want) {
			t.Errorf("server instructions lack %q", want)
		}
	}
}

// epicEnrollOut is the wire shape hud_epic_enroll answers with
// (mcp-epic-enroll-FR-005): the canonical ref, whether the epic was
// already enrolled, its state, the plan id and the error detail when
// either exists, and a human-readable message. A test-local type, not
// the implementation's, so the test holds the contract a model sees
// rather than the struct that produces it — plan_id and error are
// pointers so a missing plan or error reads as absent, never as "".
type epicEnrollOut struct {
	Ref             string  `json:"ref"`
	AlreadyEnrolled bool    `json:"already_enrolled"`
	State           string  `json:"state"`
	PlanID          *string `json:"plan_id"`
	Error           *string `json:"error"`
	Message         string  `json:"message"`
}

// TestMCP_Enroll_EnrollsANewEpic holds FR-001's URL half and FR-005's
// new-enrollment half: the tool takes an issue URL, forwards the
// canonical owner/repo#N to the hub (the hub never sees the URL), and
// answers the one response shape with the epic's state — reading, no
// plan yet — resolved from the snapshot the enrollment produced.
func TestMCP_Enroll_EnrollsANewEpic(t *testing.T) {
	f := fakeHub()
	snap := f.Snapshot()
	snap.Epics = append(snap.Epics, epic.Epic{Ref: "acme/app#43", State: epic.StateReading})
	f.SetSnap(snap)
	cs := mcpOverLAN(t, f, false)

	var out epicEnrollOut
	if msg := callTool(t, cs, "hud_epic_enroll", map[string]any{"ref": "https://github.com/acme/app/issues/43"}, &out); msg != "" {
		t.Fatal(msg)
	}
	// The hub was asked once, by the canonical ref — never the URL.
	if f.Called("EnrollEpic") != 1 || f.Called("EnrollEpic acme/app#43") != 1 {
		t.Errorf("the hub saw %v, want one EnrollEpic acme/app#43", f.Calls)
	}
	if out.Ref != "acme/app#43" || out.AlreadyEnrolled || out.State != "reading" || out.PlanID != nil || out.Error != nil {
		t.Errorf("hud_epic_enroll = %+v, want acme/app#43, new, reading, no plan, no error", out)
	}
	if strings.TrimSpace(out.Message) == "" {
		t.Errorf("hud_epic_enroll answered no message: %+v", out)
	}
}

// TestMCP_Enroll_RepeatEnrollmentIsAlreadyEnrolled holds FR-002: asking
// for an epic the hub already tracks is success — already_enrolled true,
// the epic's current state and plan id — never a tool error. The hub's
// duplicate refusal ("%s is already enrolled", internal/dispatch/
// epics.go) is what the tool recognizes to say so.
func TestMCP_Enroll_RepeatEnrollmentIsAlreadyEnrolled(t *testing.T) {
	f := fakeHub()
	snap := f.Snapshot()
	snap.Epics = append(snap.Epics, epic.Epic{Ref: "acme/app#42", State: epic.StatePlanned,
		Plan: &epic.Plan{ID: "plan-abc"}})
	f.SetSnap(snap)
	f.Err = errors.New("acme/app#42 is already enrolled")
	cs := mcpOverLAN(t, f, false)

	var out epicEnrollOut
	if msg := callTool(t, cs, "hud_epic_enroll", map[string]any{"ref": "acme/app#42"}, &out); msg != "" {
		t.Fatalf("a repeat enrollment came back as a tool error: %q", msg)
	}
	if !out.AlreadyEnrolled || out.Ref != "acme/app#42" || out.State != "planned" || out.PlanID == nil || *out.PlanID != "plan-abc" || out.Error != nil {
		t.Errorf("hud_epic_enroll = %+v, want already enrolled, planned, plan-abc", out)
	}
	if strings.TrimSpace(out.Message) == "" {
		t.Errorf("hud_epic_enroll answered no message: %+v", out)
	}
	if got := f.Called("EnrollEpic acme/app#42"); got != 1 {
		t.Errorf("the hub saw %d enroll calls, want the one repeat ask: %v", got, f.Calls)
	}
}

// TestMCP_Enroll_RepeatEnrollmentOnAnErroredEpicIsStillSuccess holds
// FR-005's already-enrolled half (its "Already-enrolled success is still
// success" scenario): an epic whose planning previously errored is still
// an enrolled epic, so asking for it again is success — already_enrolled
// true, its current state and the error detail it carries — never a tool
// error, and no plan id to misread as progress. This pins the error
// branch of enrollState (mcp.go), where the epic's own reason wins.
func TestMCP_Enroll_RepeatEnrollmentOnAnErroredEpicIsStillSuccess(t *testing.T) {
	f := fakeHub()
	snap := f.Snapshot()
	snap.Epics = append(snap.Epics, epic.Epic{Ref: "acme/app#44", State: epic.StateError,
		Error: "the epic mentions no issues or PRs"})
	f.SetSnap(snap)
	f.Err = errors.New("acme/app#44 is already enrolled")
	cs := mcpOverLAN(t, f, false)

	var out epicEnrollOut
	if msg := callTool(t, cs, "hud_epic_enroll", map[string]any{"ref": "acme/app#44"}, &out); msg != "" {
		t.Fatalf("a repeat enrollment on an errored epic came back as a tool error: %q", msg)
	}
	if !out.AlreadyEnrolled || out.Ref != "acme/app#44" || out.State != "error" || out.PlanID != nil || out.Error == nil || *out.Error != "the epic mentions no issues or PRs" {
		t.Errorf("hud_epic_enroll = %+v, want already enrolled, error, its detail, no plan", out)
	}
	if strings.TrimSpace(out.Message) == "" {
		t.Errorf("hud_epic_enroll answered no message: %+v", out)
	}
	if got := f.Called("EnrollEpic acme/app#44"); got != 1 {
		t.Errorf("the hub saw %d enroll calls, want the one repeat ask: %v", got, f.Calls)
	}
}

// TestMCP_Enroll_RejectsBadRefsBeforeAnyHubCall holds FR-003: the ref
// must be owner/repo#N or an issue/PR URL epic.ParseRef accepts, inside
// the case-action bounds (non-empty, at most 512 characters, no control
// characters — specs/001-supervisor-case-actions), and every failure
// answers as a tool error before any hub call, naming the defect or
// quoting the value and stating the expected form. The foot of the
// table holds the proof: not one ask reached the hub.
func TestMCP_Enroll_RejectsBadRefsBeforeAnyHubCall(t *testing.T) {
	f := fakeHub()
	cs := mcpOverLAN(t, f, false)

	runs := []struct {
		ref  string
		want []string
	}{
		{"", []string{"empty", "owner/repo#N"}},
		{"not-a-ref", []string{`"not-a-ref"`, "owner/repo#N"}},
		// A URL, but not an issue or PR one: ParseRef refuses a commit
		// URL as clearly as it refuses prose.
		{"https://github.com/acme/app/commit/deadbeef", []string{`"https://github.com/acme/app/commit/deadbeef"`, "owner/repo#N"}},
		// The bounds weigh in before any parsing, so the length is the
		// named defect, not "isn't owner/repo#N".
		{strings.Repeat("a", 513), []string{"512"}},
		{"acme/app#4\n2", []string{"control character"}},
	}
	for _, r := range runs {
		msg := callTool(t, cs, "hud_epic_enroll", map[string]any{"ref": r.ref}, nil)
		if msg == "" {
			t.Errorf("hud_epic_enroll(%q) answered success, want a tool error", r.ref)
			continue
		}
		for _, want := range r.want {
			if !strings.Contains(msg, want) {
				t.Errorf("hud_epic_enroll(%q): tool error %q lacks %q", r.ref, msg, want)
			}
		}
	}
	if got := f.Called("EnrollEpic"); got != 0 {
		t.Errorf("EnrollEpic reached the hub %d times behind a malformed ref, want 0", got)
	}
}

// TestMCP_Enroll_SurfacesTheHubsRefusal holds FR-004's follower half: a
// hub that refuses synchronously — here the follower guard, "another
// gh-hud owns dispatch" (internal/dispatch/coord.go) — comes back as a
// tool error that names the ref and carries the hub's reason; nothing is
// enrolled, and the refusal is never dressed up as success.
func TestMCP_Enroll_SurfacesTheHubsRefusal(t *testing.T) {
	f := fakeHub()
	f.Err = errors.New("another gh-hud owns dispatch")
	cs := mcpOverLAN(t, f, false)

	var out epicEnrollOut
	msg := callTool(t, cs, "hud_epic_enroll", map[string]any{"ref": "acme/app#42"}, &out)
	if msg == "" {
		t.Fatalf("hud_epic_enroll answered %+v, want the hub's refusal as a tool error", out)
	}
	for _, want := range []string{"acme/app#42", "another gh-hud owns dispatch"} {
		if !strings.Contains(msg, want) {
			t.Errorf("tool error %q lacks %q", msg, want)
		}
	}
	if got := f.Called("EnrollEpic acme/app#42"); got != 1 {
		t.Errorf("the hub saw %d enroll calls, want the one refused ask", got)
	}
}

// fetchFailer serves f's commands but fails every snapshot read — the
// leg hud_epic_enroll resolves its answer through once the hub has
// enrolled, so a successful enrollment cannot find the epic's state.
type fetchFailer struct{ *hubtest.Fake }

func (c fetchFailer) Fetch(context.Context) (hub.Snapshot, error) {
	return hub.Snapshot{}, errors.New("hub snapshot unreadable")
}

// TestMCP_Enroll_FailsClosedWhenTheStateCannotBeRead holds FR-005's
// fail-closed half: when the snapshot fetch after a successful
// enrollment fails, the tool answers an error that names the ref and
// says the enrollment succeeded but its state could not be read — never
// a partial success.
func TestMCP_Enroll_FailsClosedWhenTheStateCannotBeRead(t *testing.T) {
	f := fakeHub()
	lh := &lazyHub{dial: func() (hubCaller, error) { return fetchFailer{f}, nil }}
	cs := mcpClient(t, lh, false)

	var out epicEnrollOut
	msg := callTool(t, cs, "hud_epic_enroll", map[string]any{"ref": "acme/app#43"}, &out)
	if msg == "" {
		t.Fatalf("hud_epic_enroll answered %+v, want a tool error", out)
	}
	for _, want := range []string{"acme/app#43", "enroll", "state"} {
		if !strings.Contains(msg, want) {
			t.Errorf("tool error %q lacks %q", msg, want)
		}
	}
	if got := f.Called("EnrollEpic acme/app#43"); got != 1 {
		t.Errorf("the hub saw %d enroll calls, want the one that succeeded", got)
	}
}

// TestMCP_Enroll_ShowsTheEpicInStatus holds FR-007: an epic enrolled
// through the tool is visible in hud_status's epics in the same call the
// already-enrolled ones are — no extra step, no second surface.
func TestMCP_Enroll_ShowsTheEpicInStatus(t *testing.T) {
	f := fakeHub()
	snap := f.Snapshot()
	snap.Epics = append(snap.Epics, epic.Epic{Ref: "acme/app#43", State: epic.StateReading})
	f.SetSnap(snap)
	cs := mcpOverLAN(t, f, false)

	var out epicEnrollOut
	if msg := callTool(t, cs, "hud_epic_enroll", map[string]any{"ref": "acme/app#43"}, &out); msg != "" || out.Ref != "acme/app#43" {
		t.Fatalf("hud_epic_enroll = %+v %s", out, msg)
	}
	var st statusView
	if msg := callTool(t, cs, "hud_status", nil, &st); msg != "" {
		t.Fatal(msg)
	}
	if !slices.ContainsFunc(st.Epics, func(e epicSummary) bool { return e.Ref == "acme/app#43" }) {
		t.Errorf("hud_status epics = %+v, want acme/app#43 among them", st.Epics)
	}
}

// TestMCP_Enroll_ReadOnlyOmitsTheTool holds FR-001's read-only half:
// hud_epic_enroll changes real work, so a server started -read-only must
// not advertise it — while the writable server must.
func TestMCP_Enroll_ReadOnlyOmitsTheTool(t *testing.T) {
	f := fakeHub()
	for _, r := range []struct {
		readOnly bool
		want     bool
	}{{true, false}, {false, true}} {
		got := slices.Contains(toolNames(t, mcpOverLAN(t, f, r.readOnly)), "hud_epic_enroll")
		if got != r.want {
			t.Errorf("readOnly=%v: hud_epic_enroll advertised=%v, want %v", r.readOnly, got, r.want)
		}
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

// hud_status carries each machine's patch state; hud_attention's fleet
// section lists the machines past a patch threshold and where the
// rollout stopped (gh-hud#259).
func TestPatchStateInStatusAndAttention(t *testing.T) {
	read := time.Date(2026, 12, 20, 21, 0, 0, 0, time.UTC)
	f := &fleet.Snapshot{Machines: []fleet.MachineStatus{
		{Name: "lap1", State: fleet.StateCurrent, Patch: fleet.PatchState{OS: "Fedora Linux 44", Pending: 12, Security: 3,
			MacOS: -1, Read: read, Concerns: []string{"3 security updates pending for 9 days"}},
			PatchSummary: "12 pending (3 security)"},
		{Name: "mini1", State: fleet.StateFailed, LastErr: "fleet-apply: FAIL health\nmore"},
		{Name: "lap2", State: fleet.StateCurrent},
	}}
	s := hub.Snapshot{Fleet: f, Usage: []dispatch.MachineUsage{
		{Name: "lap1", Used: 0, Max: 2, OK: true}, {Name: "lap2", Used: 1, Max: 4, OK: true},
	}}
	v := statusOf(s)
	if p := v.Machines[0].Patch; p == nil || p.Summary != "12 pending (3 security)" || p.Security != 3 || p.OS != "Fedora Linux 44" {
		t.Errorf("lap1 patch = %+v", p)
	}
	if v.Machines[1].Patch != nil {
		t.Errorf("lap2, never read, has a patch state: %+v", v.Machines[1].Patch)
	}

	got := fleetAttentionOf(f)
	want := []fleetAttention{
		{Machine: "lap1", Why: []string{"3 security updates pending for 9 days"}},
		{Machine: "mini1", Why: []string{"fleet rollout failed here: fleet-apply: FAIL health …"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fleetAttentionOf = %+v", got)
	}
	f.Machines[1].State, f.Paused = fleet.StateCurrent, true
	if got := fleetAttentionOf(f); len(got) != 2 || got[1].Machine != "fleet" || got[1].Why[0] != "fleet rollout paused" {
		t.Errorf("paused: %+v", got)
	}
	if fleetAttentionOf(nil) != nil {
		t.Error("no fleet: want nil")
	}
}

// TestReleasesAttention: the release runs waiting on Jay's review are
// listed with why, under "releases" and with everything (gh-hud#829).
func TestReleasesAttention(t *testing.T) {
	at := time.Date(2026, 12, 24, 19, 36, 0, 0, time.UTC)
	rs := &releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/tool", Waiting: []releases.Waiting{{
		Repo: "acme/tool", RunID: 42, Tag: "v1.3.0", Actor: "jflowers", TriggeredBy: "mallory", URL: "https://x/runs/42", CreatedAt: at,
		Reason: "re-run by mallory, not jflowers", Environments: []releases.PendingEnv{{ID: 7, Name: "release"}}}}}}}
	want := []releaseAttention{{Repo: "acme/tool", Run: 42, Tag: "v1.3.0", Environments: []string{"release"}, Actor: "jflowers",
		TriggeredBy: "mallory", URL: "https://x/runs/42", Waiting: at, Why: "re-run by mallory, not jflowers"}}
	if got := releasesAttentionOf(rs); !reflect.DeepEqual(got, want) {
		t.Errorf("releasesAttentionOf = %+v", got)
	}
	if releasesAttentionOf(nil) != nil {
		t.Error("no Releases view: want nil")
	}
	f := fakeHub()
	snap := f.Snapshot()
	snap.Releases = rs
	f.SetSnap(snap)
	cs := mcpOverLAN(t, f, true)
	var out attentionOut
	if msg := callTool(t, cs, "hud_attention", map[string]any{"section": "releases"}, &out); msg != "" {
		t.Fatal(msg)
	}
	if len(out.Releases) != 1 || out.Releases[0].Run != 42 || len(out.Items) != 0 {
		t.Errorf("releases section = %+v", out)
	}
}

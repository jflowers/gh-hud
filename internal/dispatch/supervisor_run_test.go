package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

// agentText is an `opencode run --format json` stream whose text is s.
func agentText(s string) []byte {
	line, _ := json.Marshal(map[string]any{"type": "text", "part": map[string]any{"text": s}})
	return append(line, '\n')
}

func answer(dec map[string]any) []byte {
	b, _ := json.Marshal(dec)
	return agentText("Looked at the logs.\n\n```json\n" + string(b) + "\n```")
}

// inSession gives an answer stream the session line an `opencode run
// --format json` stream carries, so agentSession finds it and the
// refused-answer retry continues that session ("with the agent's session
// preserved", contracts/supervisor-prompt.md).
func inSession(out []byte, session string) []byte {
	line, _ := json.Marshal(map[string]any{"type": "session-start", "sessionID": session})
	return append(append(line, '\n'), out...)
}

// fakeSupervisor answers runs in order; each run waits for gate when set.
// A test that wants to wait for a run's filing gives it a filed channel
// (reviewFiled below signals it).
type fakeSupervisor struct {
	mu      sync.Mutex
	answers [][]byte
	specs   []supervisorSpec
	gate    chan struct{}
	// filed is the completion signal a gated test waits on: the
	// dispatcher's reviewFiled hook sends on it once the run goroutine
	// has filed its case's proposal, with the dispatcher's lock held.
	// Unbuffered, so the run parks on the send — still holding the lock
	// — until the test takes it, and the test's next store read lands
	// after the unlock; nil (the default) leaves the hook a no-op.
	filed chan struct{}
}

func (f *fakeSupervisor) run(ctx context.Context, spec supervisorSpec) ([]byte, error) {
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.specs = append(f.specs, spec)
	if len(f.answers) == 0 {
		return nil, nil
	}
	out := f.answers[0]
	f.answers = f.answers[1:]
	return out, nil
}

// reviewFiled is the dispatcher's reviewFiled test hook, wired in
// supervisedDispatcher: the run goroutine calls it once it has filed the
// case's proposal, with the dispatcher's lock held, and it signals the
// test's channel.
func (f *fakeSupervisor) reviewFiled() {
	if f.filed != nil {
		f.filed <- struct{}{}
	}
}

func (f *fakeSupervisor) calls() []supervisorSpec {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]supervisorSpec(nil), f.specs...)
}

// answersLeft is the queued answers no run consumed.
func (f *fakeSupervisor) answersLeft() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.answers)
}

// gatedDriftFake holds the supervisor's own run open until the test
// releases it, so a test can move a case's facts under a run in flight:
// the first run parks before it answers — the case and its facts are
// already captured in the run's arguments — and the parked handshake
// hands the test the moment to strike, with no lock held to strike
// under. Closing release lets every run answer from the queue at once;
// the queued answers agree with each other, so the parallel council
// fan-out can't shuffle which reply lands on which seat. This is the
// gated fakeSupervisor the actOSVCase comment names.
type gatedDriftFake struct {
	answers [][]byte
	// parked is the unbuffered handshake: the first run sends and
	// waits, so the test's receive is the moment the facts may move.
	parked chan struct{}
	// release is what the test closes once the facts have moved; the
	// parked run — and every later one — passes a closed channel at
	// once.
	release chan struct{}
	mu      sync.Mutex
	seen    bool
}

func (f *gatedDriftFake) run(_ context.Context, _ supervisorSpec) ([]byte, error) {
	f.mu.Lock()
	first := !f.seen
	f.seen = true
	f.mu.Unlock()
	if first {
		f.parked <- struct{}{}
		<-f.release
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.answers) == 0 {
		return nil, nil
	}
	out := f.answers[0]
	f.answers = f.answers[1:]
	return out, nil
}

func supervisedDispatcher(t *testing.T, mode string, f *fakeSupervisor) *Dispatcher {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	d.opts.Supervisor = config.SupervisorConfig{Enabled: true, Mode: mode, TimeoutSecs: 30}
	d.graphql = func(context.Context, string, map[string]any) error { return nil }
	d.supervisorRun = f.run
	d.reviewFiled = f.reviewFiled
	return d
}

// settled waits for the run on a case to finish.
func settled(t *testing.T, d *Dispatcher) Proposal {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		running := len(d.supRunning)
		var p []Proposal
		p = append(p, d.proposals...)
		d.mu.Unlock()
		if running == 0 && len(p) > 0 {
			return p[len(p)-1]
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("supervisor run didn't finish")
	return Proposal{}
}

// waiting waits for the case's run to end waiting on the owner (FR-005)
// and returns the case as the plan shows it. The complement of settled:
// a harness failure files no proposal, so the case itself is the record.
// It blocks on the dispatcher's supWaited notification — the run
// records its wait before it sends — so the snapshot below shows the
// recorded wait, never a run mid-flight: no polling, no sleeps. The
// deadline only bounds a failure, so a lost record fails the test
// instead of hanging it.
func waiting(t *testing.T, d *Dispatcher) Case {
	t.Helper()
	select {
	case <-d.supWaited:
	case <-time.After(5 * time.Second):
		t.Fatal("the case never waited")
	}
	cs := d.Cases()
	if len(cs) != 1 || !cs[0].Waiting || cs[0].Supervising {
		t.Fatalf("cases = %+v, want the one case waiting for the owner", cs)
	}
	return cs[0]
}

// itemWaiting waits for one of the item flows — an epic read, a piece
// review, a finding read — to record its wait on a Claude harness failure
// (FR-005) and returns it as SupervisorWaits serves it: the synthesized
// case, keyed on the item's ref, that the hub's runner-unavailable alert
// dedups on. Like waiting(), it blocks on the dispatcher's supWaited
// notification — the wait is recorded before it is sent — so the snapshot
// below shows the recorded wait, never a run mid-flight. Item waits never
// join Cases() (an item is not a case the rules raised), so the two lists
// must not agree here.
func itemWaiting(t *testing.T, d *Dispatcher) Case {
	t.Helper()
	select {
	case <-d.supWaited:
	case <-time.After(5 * time.Second):
		t.Fatal("the item never waited")
	}
	ws := d.SupervisorWaits()
	if len(ws) != 1 {
		t.Fatalf("supervisor waits = %+v, want the one waiting item", ws)
	}
	if cs := d.Cases(); len(cs) != 0 {
		t.Fatalf("cases = %+v, want none: an item wait is not a case", cs)
	}
	return ws[0]
}

const osvCase = "shared_failure|acme/r|OSV"

func osvItems(base string) (a, fix model.Item, items []model.Item) {
	a, b := osvPR(1, base), osvPR(2, base)
	a.Title = "feat: one"
	fix = trainPR(9)
	fix.Title = "fix: override the vulnerable dependency"
	fix.ReviewDecision = "REVIEW_REQUIRED"
	return a, fix, []model.Item{a, b, fix}
}

// actOSVCase runs the supervisor in act mode once over the OSV case
// with a scripted answer, waits for the proposal the run files, and
// hands back PR #1 for stage checks: the opening every ungated
// act-mode scenario shares. A run that must be held open — to move the
// facts under it — builds its own gated fakeSupervisor instead.
func actOSVCase(t *testing.T, ans []byte) (*Dispatcher, Proposal, model.Item) {
	t.Helper()
	f := &fakeSupervisor{answers: [][]byte{ans}}
	d := supervisedDispatcher(t, "act", f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	return d, settled(t, d), a
}

// supervisor-claude-backend-FR-010: an opencode supervisor run's tokens
// are still recorded. Where the stream carries the messages — in the
// same shape a session export holds — they're summed onto the proposal
// with Harness "opencode"; where it carries none, usage stays nil and
// the harness is still named.
func TestSupervisorRun_OpencodeUsageRecorded(t *testing.T) {
	linkFix := func() map[string]any {
		return map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"}
	}
	usageLine := []byte(`{"type":"message","message":{"info":{"role":"assistant","cost":0.5,` +
		`"tokens":{"total":130,"input":100,"output":20,"reasoning":0,"cache":{"read":4,"write":6}}}}}` + "\n")
	for _, tc := range []struct {
		name   string
		stream []byte
		want   *RunUsage
	}{
		{
			name:   "the stream carries its messages",
			stream: append(usageLine, answer(linkFix())...),
			want:   &RunUsage{Input: 100, Output: 20, CacheRead: 4, CacheWrite: 6, Cost: 0.5, Steps: 1, Sessions: 1},
		},
		{
			name:   "the stream carries none",
			stream: answer(linkFix()),
			want:   nil,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeSupervisor{answers: [][]byte{tc.stream}}
			d := supervisedDispatcher(t, "act", f)
			_, _, items := osvItems("m1")
			d.AutoMerge(context.Background(), items)
			p := settled(t, d)

			if p.Harness != HarnessOpencode {
				t.Errorf("harness = %q, want %q", p.Harness, HarnessOpencode)
			}
			got := p.Usage
			if (got == nil) != (tc.want == nil) {
				t.Fatalf("usage = %+v, want %+v", got, tc.want)
			}
			if got != nil && *got != *tc.want {
				t.Errorf("usage = %+v, want %+v", *got, *tc.want)
			}
		})
	}
}

func TestSupervisorRunProposeApprove(t *testing.T) {
	f := &fakeSupervisor{gate: make(chan struct{}),
		answers: [][]byte{answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"})}}
	d := supervisedDispatcher(t, "propose", f)
	a, fix, items := osvItems("m1")

	msgs := d.AutoMerge(context.Background(), items)
	if !strings.Contains(strings.Join(msgs, "\n"), "supervisor: looking at acme/r OSV") {
		t.Errorf("msgs = %v", msgs)
	}
	if st := d.Stage(a, nil); st.Kind != StageWait || st.Reason != "supervisor looking" {
		t.Errorf("while running: %+v", st)
	}
	if cs := d.Cases(); len(cs) != 1 || !cs[0].Supervising {
		t.Errorf("cases = %+v", cs)
	}
	close(f.gate)
	p := settled(t, d)
	if p.Status != ProposalPending || p.Decision.FixPR != 9 || p.Decision.By != supervisorAgentName {
		t.Fatalf("proposal = %+v", p)
	}
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || st.Reason != "approve: fix in #9?" {
		t.Errorf("pending: %+v", st)
	}
	if st := d.Stage(fix, nil); st.Reason == "approve: fix in #9?" {
		t.Errorf("the fix PR waits on its own proposal: %+v", st)
	}
	if cs := d.Cases(); len(cs) != 1 || cs[0].Proposal == nil || cs[0].Decision != nil {
		t.Errorf("cases = %+v", cs)
	}

	// The brief carries the case: its PRs with titles, the other open PRs,
	// and the case id to answer.
	brief := f.calls()[0].Prompt
	for _, want := range []string{"#1 feat: one", "#9 fix: override the vulnerable dependency", "The case id is: " + osvCase, "main fails it too: yes"} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q:\n%s", want, brief)
		}
	}

	notes := d.AutoMerge(context.Background(), items)
	if !strings.Contains(strings.Join(notes, "\n"), "approve or reject") {
		t.Errorf("no note about the proposal: %v", notes)
	}
	if err := d.Approve(p.ID); err != nil {
		t.Fatal(err)
	}
	if st := d.Stage(a, nil); st.Kind != StageWait || st.Reason != "fix in #9" {
		t.Errorf("approved: %+v", st)
	}
	if err := d.Approve(p.ID); err == nil {
		t.Error("approved twice")
	}

	// A decided case gets no more runs.
	d.AutoMerge(context.Background(), items)
	time.Sleep(20 * time.Millisecond)
	if n := len(f.calls()); n != 1 {
		t.Errorf("%d runs, want 1", n)
	}
}

func TestSettleRecordsTheOwnersApproval(t *testing.T) {
	f := &fakeSupervisor{gate: make(chan struct{}),
		answers: [][]byte{answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"})}}
	d := supervisedDispatcher(t, "propose", f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	close(f.gate)
	p := settled(t, d)
	if p.Status != ProposalPending {
		t.Fatalf("proposal = %+v, want pending", p)
	}

	// A pending proposal settles nothing: every state before the verdict
	// stays out of history (FR-007).
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Fatalf("entries = %+v, want none while the proposal waits (FR-007)", entries)
	}

	if err := d.Approve(p.ID); err != nil {
		t.Fatal(err)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the one settlement: %+v", len(entries), entries)
	}
	got := entries[0]
	if got.CaseID != osvCase || got.Kind != CaseSharedFailure || got.Repo != "acme/r" || got.Check != "OSV" {
		t.Errorf("identity = %s %s %s/%s, want %s", got.Kind, got.CaseID, got.Repo, got.Check, osvCase)
	}
	if got.SettledBy != SettledByOwner || got.Settlement != SettlementApproved {
		t.Errorf("settled %s/%s, want %s/%s: the owner's verdict (FR-004, SC-002)",
			got.SettledBy, got.Settlement, SettledByOwner, SettlementApproved)
	}
	if got.Applied == nil || got.Applied.Kind != DecideLinkFix || got.Applied.FixPR != 9 ||
		got.Applied.By != supervisorAgentName+", approved" || got.Applied.Decided.IsZero() {
		t.Errorf("Applied = %+v, want the approved decision (FR-005)", got.Applied)
	}
	if !slices.Equal(got.Facts.PRs, []int{1, 2}) || !got.Facts.equal(got.Applied.Facts) {
		t.Errorf("Facts = %+v against Applied.Facts = %+v, want the case as the run saw it (FR-002)", got.Facts, got.Applied.Facts)
	}
	if got.Proposal == nil || got.Proposal.ID != p.ID || got.Proposal.Kind != DecideLinkFix ||
		got.Proposal.By != supervisorAgentName || got.Proposal.Summary != "#9 bumps the dependency; its OSV run passes" {
		t.Errorf("Proposal = %+v, want the proposal as emitted (FR-003)", got.Proposal)
	}
	if got.Brief != "" || len(got.Opinions) != 0 || len(got.RunIDs) != 0 {
		t.Errorf("settle records no brief, opinions or runs: %+v", got)
	}
	if got.DecidedAt.IsZero() || got.Outcome != "" || got.ObservedAt != nil {
		t.Errorf("DecidedAt = %v, Outcome = %q, ObservedAt = %v, want the settlement stamped and nothing observed (FR-008)",
			got.DecidedAt, got.Outcome, got.ObservedAt)
	}

	// Approving again is not a settlement: the proposal is no longer
	// pending, and history gains nothing.
	if err := d.Approve(p.ID); err == nil {
		t.Error("approved twice")
	}
	if entries = decisionLogEntries(t, d.opts.StateDir); len(entries) != 1 {
		t.Errorf("the log holds %d entries after a second approve, want still one", len(entries))
	}
	// And the decision is in force.
	if st := d.Stage(a, nil); st.Kind != StageWait || st.Reason != "fix in #9" {
		t.Errorf("stage = %+v", st)
	}
}

func TestSettleRecordsTheOwnersRejection(t *testing.T) {
	f := &fakeSupervisor{gate: make(chan struct{}),
		answers: [][]byte{answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"})}}
	d := supervisedDispatcher(t, "propose", f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	close(f.gate)
	p := settled(t, d)

	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Fatalf("entries = %+v, want none while the proposal waits (FR-007)", entries)
	}
	if err := d.Reject(p.ID); err != nil {
		t.Fatal(err)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the one settlement: %+v", len(entries), entries)
	}
	got := entries[0]
	if got.CaseID != osvCase || got.SettledBy != SettledByOwner || got.Settlement != SettlementRejected {
		t.Errorf("settled %s/%s on %s, want %s/%s (FR-004)",
			got.SettledBy, got.Settlement, got.CaseID, SettledByOwner, SettlementRejected)
	}
	if got.Applied != nil {
		t.Errorf("Applied = %+v, want nil: the rejection applied nothing (FR-005)", got.Applied)
	}
	if got.Proposal == nil || got.Proposal.Kind != DecideLinkFix ||
		got.Proposal.Summary != "#9 bumps the dependency; its OSV run passes" {
		t.Errorf("Proposal = %+v, want the proposal as emitted (FR-003)", got.Proposal)
	}
	if cs := d.Cases(); len(cs) != 1 || cs[0].Note != "you rejected the supervisor's answer" {
		t.Errorf("cases = %+v, want the rejection said on the case", cs)
	}
}

func TestSettleRecordsNothingWhenTheApprovalIsRefused(t *testing.T) {
	f := &fakeSupervisor{gate: make(chan struct{}),
		answers: [][]byte{answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"})}}
	d := supervisedDispatcher(t, "propose", f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	close(f.gate)
	p := settled(t, d)

	// The fix PR closes while the proposal waits: the case stays open —
	// #1 and #2 still fail OSV — so the proposal stays pending, but the
	// approval can no longer apply it.
	d.AutoMerge(context.Background(), items[:2])
	if err := d.Approve(p.ID); err == nil {
		t.Error("an approval that no longer fits the case applied")
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Errorf("entries = %+v, want none: a refused approval settles nothing (FR-007)", entries)
	}
	ps := d.Proposals()
	if len(ps) != 1 || ps[0].Status != ProposalRefused || !strings.Contains(ps[0].Note, "isn't an open PR") {
		t.Errorf("proposals = %+v, want the one refused for the closed fix", ps)
	}
}

func TestSettleSettlementSurvivesALogItCannotWrite(t *testing.T) {
	f := &fakeSupervisor{gate: make(chan struct{}),
		answers: [][]byte{answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"})}}
	d := supervisedDispatcher(t, "propose", f)
	_, _, items := osvItems("m1")
	var logs []string
	d.logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	d.AutoMerge(context.Background(), items)
	close(f.gate)
	p := settled(t, d)

	// A directory where the log would land: the append fails.
	if err := os.Mkdir(decisionsLogPath(d.opts.StateDir), 0o755); err != nil {
		t.Fatal(err)
	}
	// The settlement stands even when its record can't land: the log is a
	// record, not a gate, and the failure is said out loud.
	if err := d.Approve(p.ID); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if ps := d.Proposals(); len(ps) != 1 || ps[0].Status != ProposalApproved {
		t.Errorf("proposals = %+v, want the one approved", ps)
	}
	if !slices.ContainsFunc(logs, func(l string) bool { return strings.Contains(l, "didn't reach the decision log") }) {
		t.Errorf("logs = %q, want the append failure said out loud", logs)
	}
}

// Live state drops what history keeps: main moves and the fix closes, so
// pruneDecisions drops the lapsed decision and superviseRuns drops the
// stale proposal, and the supervisor looks again on the new facts — while
// the log keeps the settlement with its original facts (FR-001, spec
// US1 AC2).
func TestSuperviseRunsKeepsTheSettledLogWhenFactsChange(t *testing.T) {
	link9 := answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"})
	link10 := answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 10, "summary": "#10 bumps the dependency; its OSV run passes"})
	f := &fakeSupervisor{answers: [][]byte{link9, link10, link10}}
	d := supervisedDispatcher(t, "propose", f)
	fix10 := trainPR(10)
	fix10.Title = "fix: bump the dependency again"
	fix10.ReviewDecision = "REVIEW_REQUIRED"

	// The owner approves the first proposal: the settlement records the
	// verdict on the facts as they stood (FR-004, FR-005).
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p1 := settled(t, d)
	if err := d.Approve(p1.ID); err != nil {
		t.Fatal(err)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 || entries[0].Facts.BaseOID != "m1" {
		t.Fatalf("entries = %+v, want the owner's approval on base m1", entries)
	}

	// #9 is gone and main has moved: the live decision lapses (its fix
	// is no longer visible), the approved proposal drops with the changed
	// facts, and the supervisor looks again on m2.
	moved := []model.Item{osvPR(1, "m2"), osvPR(2, "m2"), fix10}
	d.AutoMerge(context.Background(), moved)
	p2 := settled(t, d)
	if p2.Status != ProposalPending || p2.Decision.FixPR != 10 || p2.Decision.Facts.BaseOID != "m2" {
		t.Fatalf("proposal = %+v, want a fresh one on the moved facts", p2)
	}
	if entries = decisionLogEntries(t, d.opts.StateDir); len(entries) != 1 {
		t.Errorf("entries = %+v, want the lapse and the drop to leave the one settlement", entries)
	}

	// Main moves again: the pending proposal's facts no longer match the
	// case, so superviseRuns drops it and looks again — and history keeps
	// the earlier record with the original facts (FR-001, spec US1 AC2).
	movedAgain := []model.Item{osvPR(1, "m3"), osvPR(2, "m3"), fix10}
	d.AutoMerge(context.Background(), movedAgain)
	p3 := settled(t, d)
	if p3.ID == p2.ID || p3.Status != ProposalPending || p3.Decision.Facts.BaseOID != "m3" {
		t.Errorf("proposal = %+v, want the stale one dropped and a fresh one pending on m3", p3)
	}
	d.mu.Lock()
	var ids []string
	for _, p := range d.proposals {
		ids = append(ids, p.ID)
	}
	live := len(d.decisions)
	d.mu.Unlock()
	if len(ids) != 1 || ids[0] != p3.ID || live != 0 {
		t.Errorf("proposals = %v, live decisions = %d, want only the fresh proposal and nothing live", ids, live)
	}
	entries = decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 || entries[0].Facts.BaseOID != "m1" ||
		entries[0].SettledBy != SettledByOwner || entries[0].Settlement != SettlementApproved ||
		entries[0].Applied == nil || entries[0].Applied.FixPR != 9 {
		t.Errorf("entries = %+v, want the owner's approval kept with its original facts (FR-001, FR-002)", entries)
	}
	if n := len(f.calls()); n != 3 || f.answersLeft() != 0 {
		t.Errorf("%d runs with %d answers left, want the three scripted runs", n, f.answersLeft())
	}
}

// supervisor-answer-FR-002 (task 2.2) at the run's end of the flow: the
// answer askSupervisor returns carries the clipped summary, so the
// proposal the owner reads and the store acceptDecision keeps agree —
// exactly 300 runes ending in the marker, not the 301 the agent wrote —
// and the run spends its one attempt, since nothing was refused.
func TestSupervisorRunEscalateSummaryClips(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{
		answer(map[string]any{"case": osvCase, "kind": "escalate",
			"summary": strings.Repeat("n", 301), "options": []string{"decide"}})}}
	d := supervisedDispatcher(t, "propose", f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)
	want := strings.Repeat("n", 289) + clippedMarker
	if p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("proposal = %+v, want the over-long escalate applied", p)
	}
	if p.Decision.Summary != want {
		t.Errorf("proposal summary = %q, want %q", p.Decision.Summary, want)
	}
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil || cs[0].Decision.Summary != want {
		t.Errorf("cases = %+v, want the stored decision clipped the same way", cs)
	}
	if n := len(f.calls()); n != 1 {
		t.Errorf("%d supervisor runs, want 1 — the over-long summary was kept, not refused", n)
	}
}

// supervisor-answer-FR-003 (#1030): a run whose two answers were both
// refused files the no-answer escalation with BOTH refusals in the
// proposal's note — why the prose-only answer was refused and why the
// retry's link_fix was — in the joined shape askAgent returns, not just
// the last one.
func TestSupervisorRunRetryThenNoAnswer(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{
		agentText("I think #9 fixes it."),
		answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 77}),
	}}
	d := supervisedDispatcher(t, "act", f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)
	calls := f.calls()
	if len(calls) != 2 || !strings.Contains(calls[1].Prompt, "previous answer was refused") ||
		!strings.Contains(calls[1].Prompt, "no fenced json block") {
		t.Fatalf("calls = %+v", calls)
	}
	if !p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("proposal = %+v", p)
	}
	// supervisor-answer-FR-003 (#1030): both refusals reach the note —
	// why the first answer was refused and why the retry was — in the
	// joined shape askAgent returns, not just the last one.
	wantNote := "refused: the answer has no fenced json block; retry refused: acme/r#77 isn't an open PR gh-hud can see"
	if p.Note != wantNote {
		t.Errorf("note = %q, want %q", p.Note, wantNote)
	}
	// The escalation's summary carries the same join under the fixed
	// prefix — no 200-byte clip between the note and what the case shows.
	if p.Decision.Summary != "the supervisor found no answer: "+wantNote {
		t.Errorf("summary = %q, want %q", p.Decision.Summary, "the supervisor found no answer: "+wantNote)
	}
	// FR-003's contract reads on the persisted artifact: the proposal as
	// proposals.json holds it carries both refusal texts.
	blob, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"refused: the answer has no fenced json block", "retry refused: acme/r#77"} {
		if !strings.Contains(string(blob), want) {
			t.Errorf("the proposal's JSON lacks %q", want)
		}
	}
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, "supervisor: the supervisor found") {
		t.Errorf("stage = %+v", st)
	}
	// T025 (FR-004, FR-007): the no-answer escalation applied at once,
	// so a rule settled it — history keeps what the rule put in force.
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 || entries[0].SettledBy != SettledByRule || entries[0].Settlement != SettlementApplied {
		t.Fatalf("entries = %+v, want the no-answer escalation settled by rule", entries)
	}
	if entries[0].Applied == nil || entries[0].Applied.Kind != DecideEscalate ||
		!strings.Contains(entries[0].Applied.Summary, "the supervisor found no answer") {
		t.Errorf("Applied = %+v, want the no-answer escalation in force (FR-005)", entries[0].Applied)
	}
}

// supervisor-answer-FR-003 (#1030) at the join's worst case: a first
// refusal long enough to fill its refusalNoteBound bytes — here a fenced
// answer naming a case that isn't this one, whose refusal echoes the
// agent's own 250 characters — pushes the second refusal past the 200
// bytes the no-answer summary used to clip to, hiding why the retry
// failed. noAnswerSummary clips to refusalJoinBound instead, which fits
// the whole join, so the proposal's note and summary agree and the
// proposal's JSON — what proposals.json persists — carries both refusal
// texts.
func TestSupervisorRunNoAnswerSummaryKeepsBothRefusals(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{
		answer(map[string]any{"case": strings.Repeat("c", 250), "kind": "escalate", "summary": "s"}),
		agentText("I'd rather wait for the owner."),
	}}
	d := supervisedDispatcher(t, "act", f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)
	if !p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("proposal = %+v", p)
	}
	wantNote := "refused: the proposal names case \"" + strings.Repeat("c", 174) +
		"…; retry refused: the answer has no fenced json block"
	if p.Note != wantNote {
		t.Errorf("note = %q, want %q", p.Note, wantNote)
	}
	if p.Decision.Summary != "the supervisor found no answer: "+wantNote {
		t.Errorf("summary = %q, want the whole join under the prefix", p.Decision.Summary)
	}
	blob, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"refused: the proposal names case", "retry refused: the answer has no fenced json block"} {
		if !strings.Contains(string(blob), want) {
			t.Errorf("the proposal's JSON lacks %q; both refusals must persist", want)
		}
	}
}

func TestSupervisorRunRejectAndRerunOnNewFacts(t *testing.T) {
	link := answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "x"})
	f := &fakeSupervisor{answers: [][]byte{link, link}}
	d := supervisedDispatcher(t, "propose", f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)
	if err := d.Reject(p.ID); err != nil {
		t.Fatal(err)
	}
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || strings.HasPrefix(st.Reason, "approve") {
		t.Errorf("rejected: %+v", st)
	}
	d.AutoMerge(context.Background(), items)
	time.Sleep(20 * time.Millisecond)
	if n := len(f.calls()); n != 1 {
		t.Fatalf("reran with the same facts: %d runs", n)
	}

	// Main moves on and still fails: the case's facts changed, so the
	// supervisor looks again.
	_, _, items = osvItems("m2")
	d.AutoMerge(context.Background(), items)
	p2 := settled(t, d)
	if n := len(f.calls()); n != 2 || p2.ID == p.ID || p2.Status != ProposalPending {
		t.Errorf("runs = %d, proposal = %+v", n, p2)
	}
}

func TestSupervisorRunActAppliesLinkFix(t *testing.T) {
	d, p, a := actOSVCase(t, answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "x"}))
	if p.Status != ProposalApplied {
		t.Fatalf("proposal = %+v", p)
	}
	if st := d.Stage(a, nil); st.Kind != StageWait || st.Reason != "fix in #9" {
		t.Errorf("stage = %+v", st)
	}
}

// T025 (FR-002, FR-004, FR-005, FR-007, SC-003): act mode applies the
// answer without asking, so a rule settled; the durable record says who
// and how, with the decision it put in force, the proposal as emitted,
// and the brief the run was given — the one settlement site that has
// one.
func TestRunCaseRecordsTheRulesApply(t *testing.T) {
	d, p, _ := actOSVCase(t, answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency"}))
	if p.Status != ProposalApplied {
		t.Fatalf("proposal = %+v", p)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the rule's settlement: %+v", len(entries), entries)
	}
	got := entries[0]
	if got.CaseID != osvCase || got.Kind != CaseSharedFailure || got.Repo != "acme/r" || got.Check != "OSV" {
		t.Errorf("identity = %s %s %s/%s, want %s", got.Kind, got.CaseID, got.Repo, got.Check, osvCase)
	}
	if got.SettledBy != SettledByRule || got.Settlement != SettlementApplied {
		t.Errorf("settled %s/%s, want %s/%s: the rule applied it (FR-004, SC-003)",
			got.SettledBy, got.Settlement, SettledByRule, SettlementApplied)
	}
	if got.Applied == nil || got.Applied.Kind != DecideLinkFix || got.Applied.FixPR != 9 ||
		got.Applied.By != supervisorAgentName || got.Applied.Decided.IsZero() {
		t.Errorf("Applied = %+v, want the applied link_fix stamped with its settlement moment (FR-005)", got.Applied)
	}
	if !slices.Equal(got.Facts.PRs, []int{1, 2}) || got.Facts.BaseOID != "m1" || !got.Facts.equal(got.Applied.Facts) {
		t.Errorf("Facts = %+v against Applied.Facts = %+v, want the case as the run saw it (FR-002)", got.Facts, got.Applied.Facts)
	}
	if got.Proposal == nil || got.Proposal.ID != p.ID || got.Proposal.Kind != DecideLinkFix ||
		got.Proposal.By != supervisorAgentName || got.Proposal.Summary != "#9 bumps the dependency" {
		t.Errorf("Proposal = %+v, want the proposal as emitted (FR-003)", got.Proposal)
	}
	if !strings.Contains(got.Brief, "# Case "+osvCase) {
		t.Errorf("Brief = %q, want the brief the run was given (FR-002)", got.Brief)
	}
	if len(got.Opinions) != 0 || len(got.RunIDs) != 0 {
		t.Errorf("a rule settlement frames no opinions or runs: %+v", got)
	}
	if got.DecidedAt.IsZero() || got.Outcome != "" || got.ObservedAt != nil {
		t.Errorf("DecidedAt = %v, Outcome = %q, ObservedAt = %v, want the settlement stamped and nothing observed (FR-008)",
			got.DecidedAt, got.Outcome, got.ObservedAt)
	}
}

// The other half of the rule settlement's discipline: an apply that no
// longer fits the case is refused, and a refused apply settles nothing
// — the case is still open, the intermediate state FR-007 keeps out of
// history.
func TestRunCaseRecordsNothingWhenTheApplyIsRefused(t *testing.T) {
	f := &fakeSupervisor{gate: make(chan struct{}),
		answers: [][]byte{answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency"})}}
	d := supervisedDispatcher(t, "act", f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	// Main moves while the run is held open: when the answer lands it no
	// longer fits the case, so the apply is refused.
	_, _, moved := osvItems("m2")
	d.AutoMerge(context.Background(), moved)
	close(f.gate)
	p := settled(t, d)
	if p.Status != ProposalRefused {
		t.Fatalf("proposal = %+v, want the apply refused on the moved facts", p)
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Errorf("entries = %+v, want none: a refused apply settles nothing (FR-007)", entries)
	}
}

func TestSupervisorOff(t *testing.T) {
	f := &fakeSupervisor{}
	d := supervisedDispatcher(t, "propose", f)
	d.opts.Supervisor.Enabled = false
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	time.Sleep(20 * time.Millisecond)
	if n := len(f.calls()); n != 0 {
		t.Errorf("%d runs with the supervisor off", n)
	}
}

// supervisor-answer-FR-001 (#1030): agentJSON accepts a final message
// that is exactly one JSON object with no fence, keeps the fenced block
// preferred, and still refuses prose around the object.
func TestAgentJSON(t *testing.T) {
	fenced, _ := json.Marshal(map[string]any{"kind": "escalate", "summary": "fenced"})
	bare, _ := json.Marshal(map[string]any{"kind": "escalate", "summary": "bare"})

	t.Run("fenced block preferred", func(t *testing.T) {
		// Both forms in one text: the bare object is there first, and
		// the fence must still win — the fenced form stays preferred.
		out := agentText(string(bare) + "\n```json\n" + string(fenced) + "\n```")
		block, err := agentJSON(out)
		if err != nil {
			t.Fatalf("agentJSON: %v", err)
		}
		if block != string(fenced) {
			t.Errorf("block = %q, want the fenced block %q", block, fenced)
		}
	})

	t.Run("bare object accepted", func(t *testing.T) {
		// The text is one object with whitespace around it (agentJSON
		// appends a newline per text part), so acceptance must trim and
		// return the trimmed object.
		out := agentText("  " + string(bare) + " ")
		block, err := agentJSON(out)
		if err != nil {
			t.Fatalf("agentJSON: %v", err)
		}
		if block != string(bare) {
			t.Errorf("block = %q, want the bare object %q", block, bare)
		}
	})

	t.Run("bare object beats an error event", func(t *testing.T) {
		// The fenced path's precedence: an answer that is there wins;
		// a run error explains only a missing one.
		errLine := []byte(`{"type":"error","error":{"name":"APIError","data":{"message":"stream hiccup"}}}` + "\n")
		out := append(agentText(string(bare)), errLine...)
		block, err := agentJSON(out)
		if err != nil {
			t.Fatalf("agentJSON: %v", err)
		}
		if block != string(bare) {
			t.Errorf("block = %q, want the bare object %q", block, bare)
		}
	})

	t.Run("prose around json refused", func(t *testing.T) {
		out := agentText("Here is the answer:\n\n" + string(bare) + "\n\nHope that helps.")
		_, err := agentJSON(out)
		if err == nil || err.Error() != "the answer has no fenced json block" {
			t.Errorf("err = %v, want %q", err, "the answer has no fenced json block")
		}
	})

	t.Run("error event explains a missing answer", func(t *testing.T) {
		// No fence and no bare object — prose the decoder refuses — so
		// the error event answers for the missing answer: exactly "the
		// run failed: " plus the message.
		errLine := []byte(`{"type":"error","error":{"name":"APIError","data":{"message":"stream hiccup"}}}` + "\n")
		out := append(agentText("I couldn't reach the API."), errLine...)
		_, err := agentJSON(out)
		if err == nil || err.Error() != "the run failed: stream hiccup" {
			t.Errorf("err = %v, want %q", err, "the run failed: stream hiccup")
		}
	})

	t.Run("long error event clips at the 160-byte bound", func(t *testing.T) {
		// The same branch with a message past the bound: clip(msg, 160)
		// keeps the first 159 bytes and marks the cut with an ellipsis.
		errLine := []byte(`{"type":"error","error":{"name":"APIError","data":{"message":"` +
			strings.Repeat("x", 300) + `"}}}` + "\n")
		out := append(agentText("I couldn't reach the API."), errLine...)
		_, err := agentJSON(out)
		want := "the run failed: " + strings.Repeat("x", 159) + "…"
		if err == nil || err.Error() != want {
			t.Errorf("err = %v, want %q", err, want)
		}
	})
}

// supervisor-answer-FR-001 (#1030), task 1.2: isSingleJSONObject is the
// whole contract behind agentJSON's bare-object fallback, pinned here on
// its own. Yes belongs to one JSON object however it is laid out —
// pretty-printed, nested, carrying multi-byte runes, padded with the
// whitespace a stream leaves around it. Everything else refuses: that
// is what keeps the fallback from eating prose, a lone array, or the
// first of two answers.
func TestIsSingleJSONObject(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want bool
	}{
		// Accept: one object, any layout.
		{name: "object", in: `{"kind":"release"}`, want: true},
		{name: "whitespace around object", in: "\n\t {\"kind\":\"release\"} \n", want: true},
		{name: "pretty-printed object", in: "{\n  \"kind\": \"release\",\n  \"tag\": \"v0.8.1\"\n}", want: true},
		{name: "nested object", in: `{"kind":"escalate","facts":{"prs":[1,2]}}`, want: true},
		{name: "multi-byte runes in strings", in: `{"summary":"OSV est instable 🚀 — réexaminer"}`, want: true},

		// Refuse: anything that is not one object.
		{name: "array of objects", in: `[{"kind":"release"}]`, want: false},
		{name: "empty array", in: `[]`, want: false},
		{name: "string primitive", in: `"release"`, want: false},
		{name: "number primitive", in: `42`, want: false},
		{name: "boolean primitive", in: `true`, want: false},
		{name: "null", in: `null`, want: false},
		{name: "two objects", in: `{"a":1}{"b":2}`, want: false},
		{name: "prose before object", in: "Here you go: {\"kind\":\"release\"}", want: false},
		{name: "prose after object", in: "{\"kind\":\"release\"} hope that helps", want: false},
		{name: "empty text", in: "", want: false},
		{name: "whitespace only", in: "  \n\t", want: false},
		{name: "braces without json", in: `{not json}`, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isSingleJSONObject(tc.in); got != tc.want {
				t.Errorf("isSingleJSONObject(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseProposal(t *testing.T) {
	errLine := []byte(`{"type":"error","error":{"name":"APIError","data":{"message":"Unauthorized: missing API key"}}}` + "\n")
	if _, err := parseProposal(errLine); err == nil || !strings.Contains(err.Error(), "missing API key") {
		t.Errorf("error event: %v", err)
	}
	two := append(answer(map[string]any{"case": "c", "kind": "escalate", "summary": "first"}),
		answer(map[string]any{"case": "c", "kind": "escalate", "summary": "last", "by": "me", "facts": map[string]any{"prs": []int{1}}})...)
	dec, err := parseProposal(two)
	if err != nil || dec.Summary != "last" || dec.By != "" || len(dec.Facts.PRs) != 0 {
		t.Errorf("dec = %+v, %v", dec, err)
	}
	if _, err := parseProposal(agentText("```json\n{not json\n```")); err == nil {
		t.Error("bad json parsed")
	}
}

// T033 (contracts/supervisor-prompt.md, "New allowed answer"): the
// third answer format carries a typed `actions` array alongside
// `options`, and parseProposal unmarshals it into Decision.Actions —
// CaseAction's own tags spell the wire's keys (run_id, pr_numbers),
// so what the agent writes is what checkDecision's per-action
// Validate later holds to the data-model bounds.
func TestParseProposal_UnmarshalsActions(t *testing.T) {
	out := answer(map[string]any{
		"case":    osvCase,
		"kind":    "escalate",
		"summary": "OSV is flaky on the merge base",
		"options": []string{"Re-run the failed workflow", "Post /ok-to-test"},
		"actions": []any{
			map[string]any{
				"kind":       "rerun_workflow",
				"label":      "Re-run OSV",
				"repo":       "acme/r",
				"run_id":     123456789,
				"pr_numbers": []int{1, 2},
				"check":      "OSV",
			},
			map[string]any{
				"kind":       "post_comment",
				"label":      "Post /ok-to-test",
				"repo":       "acme/r",
				"pr_numbers": []int{1},
				"comment":    "/ok-to-test",
				"check":      "OSV",
			},
		},
	})
	dec, err := parseProposal(out)
	if err != nil {
		t.Fatalf("parseProposal: %v", err)
	}
	want := []CaseAction{
		{Kind: CaseActionRerunWorkflow, Label: "Re-run OSV", Repo: "acme/r",
			RunID: 123456789, PRNumbers: []int64{1, 2}, Check: "OSV"},
		{Kind: CaseActionPostComment, Label: "Post /ok-to-test", Repo: "acme/r",
			PRNumbers: []int64{1}, Comment: "/ok-to-test", Check: "OSV"},
	}
	if !caseActionsEqual(dec.Actions, want) {
		t.Errorf("actions = %+v, want %+v", dec.Actions, want)
	}
	// The agent only answers; gh-hud and the case own By, Facts and
	// Decided, whatever the agent tried to set them to.
	if dec.By != "" || len(dec.Facts.PRs) != 0 || !dec.Decided.IsZero() {
		t.Errorf("by/facts/decided = %q/%+v/%v", dec.By, dec.Facts, dec.Decided)
	}

	// FR-003's parse leg: an escalate without an actions key answers
	// exactly as it did before the field existed.
	plain, err := parseProposal(answer(map[string]any{"case": osvCase, "kind": "escalate",
		"summary": "no concrete step to run", "options": []string{"wait"}}))
	if err != nil || len(plain.Actions) != 0 {
		t.Errorf("prose-only escalate: dec = %+v, err = %v", plain, err)
	}

	// FR-005's parse leg: an action a decode can't take — run_id that
	// isn't a number — refuses the answer like any other parse failure,
	// naming the field the agent got wrong so the retry can fix it. The
	// shared schema's strict decode catches it (2.2): same refusal, and
	// it names the field before the plain Unmarshal ever runs.
	_, err = parseProposal(answer(map[string]any{"case": osvCase, "kind": "escalate",
		"summary": "s", "options": []string{"re-run"},
		"actions": []any{map[string]any{"kind": "rerun_workflow", "label": "Re-run OSV",
			"repo": "acme/r", "run_id": "not a number"}}}))
	if err == nil || !strings.Contains(err.Error(), "doesn't match the schema") || !strings.Contains(err.Error(), "run_id") {
		t.Errorf("malformed action: err = %v, want a schema refusal naming run_id", err)
	}
}

func TestSupervisorBrief_AppendsActionsGuidance(t *testing.T) {
	c := Case{ID: osvCase, Kind: CaseSharedFailure, Repo: "acme/r", Check: "OSV",
		CaseFacts: CaseFacts{PRs: []int{1, 2}, BaseOID: "m1"}}
	brief := supervisorBrief(c, nil, time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC))
	if !strings.Contains(brief, "## Actions") {
		t.Fatalf("the brief carries no actions guidance:\n%s", brief)
	}
	// The guidance contracts/supervisor-prompt.md ("Brief additions")
	// asks for: typed actions alongside options, the closed kind set,
	// structural operations as prose only, and the case-scope bound.
	for _, want := range []string{
		"`actions` array alongside `options`",
		"rerun_workflow", "rerun_check", "reinspect", "post_comment", "noop_push", "dispatch",
		"stays prose in `options`",
		"validation rejects out-of-scope repos",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief is missing %q", want)
		}
	}
	// The "stays prose in `options`" fragment above can't tell the
	// structural exclusion (US5; the contract's "Brief additions":
	// "anything structural stays prose-only") from any other
	// untypeable-suggestion clause, so the sentence's subject is
	// pinned here too — matched on the whitespace-collapsed brief,
	// because the guidance wraps the sentence across lines.
	joined := strings.Join(strings.Fields(brief), " ")
	if !strings.Contains(joined, "Anything structural (merge, close, branch protection, gate rules) stays prose in `options`") {
		t.Error("the brief no longer excludes structural operations from actions by name")
	}
	// The allowlist the brief shows must be the one validation enforces,
	// so the guidance can never advertise a command the refusal rejects.
	for _, cmd := range safeCommentCommands() {
		if !strings.Contains(brief, cmd) {
			t.Errorf("brief's safe-command allowlist is missing %s", cmd)
		}
	}
	// The section follows the allowed answers, which keep their old
	// prose-only shape, and the case id still ends the brief.
	answers := strings.Index(brief, "## Allowed answers (pick exactly one)")
	if actions := strings.Index(brief, "## Actions"); answers < 0 || actions < answers {
		t.Error("the actions section doesn't follow the allowed answers")
	}
	if !strings.Contains(brief, `"kind": "escalate", "summary": "<what and why>"`) {
		t.Error("the prose-only escalate answer lost its shape")
	}
	if !strings.HasSuffix(brief, "The case id is: "+osvCase+"\n") {
		t.Errorf("the case id line no longer ends the brief: %q", brief[max(0, len(brief)-40):])
	}
}

// escalateWithAction answers the case as an escalate with one action on
// the wire (contracts/supervisor-prompt.md, "New allowed answer"). The
// map is the action as the agent spells it; a nil action answers with no
// actions at all.
func escalateWithAction(action map[string]any) []byte {
	dec := map[string]any{
		"case":    osvCase,
		"kind":    "escalate",
		"summary": "OSV failed on both PRs; the run looks stale",
		"options": []string{"Re-run the failed OSV workflow"},
	}
	if action != nil {
		dec["actions"] = []any{action}
	}
	return answer(dec)
}

// T034 (FR-005, contracts/supervisor-prompt.md "Validation & retry"): an
// answer whose action fails to parse, or fails checkDecision's
// structural validation, is refused and the supervisor retried exactly
// once — the retry prompt is the refused-answer heading with the error,
// in the run's own session — and the corrected answer is accepted with
// its actions intact. A first answer that was already valid takes no
// retry at all: exactly one means zero when nothing was refused.
func TestSupervisorRunRefusedActionRetriedOnce(t *testing.T) {
	rerunWithoutRunID := map[string]any{
		"kind":       "rerun_workflow",
		"label":      "Re-run OSV",
		"repo":       "acme/r",
		"pr_numbers": []int{1},
		"check":      "OSV",
	}
	rerunWithRunID := map[string]any{
		"kind":       "rerun_workflow",
		"label":      "Re-run OSV",
		"repo":       "acme/r",
		"run_id":     123456789,
		"pr_numbers": []int{1},
		"check":      "OSV",
	}
	rerunWithStringRunID := map[string]any{
		"kind":       "rerun_workflow",
		"label":      "Re-run OSV",
		"repo":       "acme/r",
		"run_id":     "not a number",
		"pr_numbers": []int{1},
		"check":      "OSV",
	}
	for _, tc := range []struct {
		name        string
		first       []byte
		wantCalls   int
		wantRefusal []string
	}{
		{
			// The structural leg: run_id decodes as 0 for a kind that
			// needs a positive one, and checkDecision's per-action
			// Validate refuses it.
			name:        "structural validation",
			first:       escalateWithAction(rerunWithoutRunID),
			wantCalls:   2,
			wantRefusal: []string{"action 1: rerun_workflow needs the run_id of the run to re-run"},
		},
		{
			// The parse leg: a run_id that isn't a number fails the
			// shared schema's strict decode, and the refusal names the
			// field.
			name:        "parse",
			first:       escalateWithAction(rerunWithStringRunID),
			wantCalls:   2,
			wantRefusal: []string{"the answer doesn't match the schema", "run_id"},
		},
		{
			name:      "valid first answer",
			first:     escalateWithAction(rerunWithRunID),
			wantCalls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answers := [][]byte{inSession(tc.first, "sess-1")}
			if tc.wantCalls == 2 {
				answers = append(answers, inSession(escalateWithAction(rerunWithRunID), "sess-2"))
			}
			f := &fakeSupervisor{answers: answers}
			d := supervisedDispatcher(t, "act", f)
			_, _, items := osvItems("m1")
			d.AutoMerge(context.Background(), items)
			p := settled(t, d)

			calls := f.calls()
			if len(calls) != tc.wantCalls {
				t.Fatalf("%d runs, want %d", len(calls), tc.wantCalls)
			}
			// The first run's prompt is the brief, which carries the
			// third answer format's guidance (FR-005's prompt half).
			if !strings.Contains(calls[0].Prompt, "## Actions") {
				t.Errorf("the brief the run got lacks the actions guidance:\n%s", calls[0].Prompt)
			}
			if len(tc.wantRefusal) > 0 {
				refusal := calls[1].Prompt
				if !strings.HasPrefix(refusal, "## Your previous answer was refused\n") {
					t.Errorf("retry prompt = %q, want the refused-answer heading first", refusal)
				}
				for _, want := range tc.wantRefusal {
					if !strings.Contains(refusal, want) {
						t.Errorf("retry prompt lacks %q:\n%s", want, refusal)
					}
				}
				if !strings.Contains(refusal, "Answer again: end with exactly one fenced json block") {
					t.Errorf("retry prompt gives no instruction to answer again:\n%s", refusal)
				}
				// The retry continues the run's session, so the prompt
				// is the refusal alone — the brief doesn't ride along.
				if calls[1].Session != "sess-1" {
					t.Errorf("retry session = %q, want sess-1", calls[1].Session)
				}
				if strings.Contains(refusal, "# Case ") {
					t.Error("the retry prompt carries the brief; it should only refuse the answer")
				}
			}
			if p.Status != ProposalApplied || p.NoAnswer {
				t.Fatalf("proposal = %+v", p)
			}
			want := []CaseAction{{Kind: CaseActionRerunWorkflow, Label: "Re-run OSV",
				Repo: "acme/r", RunID: 123456789, PRNumbers: []int64{1}, Check: "OSV"}}
			if !caseActionsEqual(p.Decision.Actions, want) {
				t.Errorf("decision actions = %+v, want %+v", p.Decision.Actions, want)
			}
			// The actions the retry landed on reach the case's live
			// decision — the thing every surface renders.
			d.AutoMerge(context.Background(), items)
			if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil ||
				!caseActionsEqual(cs[0].Decision.Actions, want) {
				t.Errorf("case decision = %+v", cs)
			}
		})
	}
}

// T034 (FR-005): the validation retry is exactly one. Two refused
// answers end the run — a third, valid answer queued behind them never
// runs — and what gh-hud files is the prose-only no-answer escalation:
// the summary, no options, and none of the actions either try carried.
// The proposal's note names both refusals (supervisor-answer-FR-003,
// #1030): the repo the first answer reached for, and the structural
// kind the retry tried.
func TestSupervisorRunRefusedActionTwiceNoAnswer(t *testing.T) {
	outOfScope := escalateWithAction(map[string]any{
		// In every other way well-formed: only the repo is wrong, the
		// out-of-scope guard's repo half (FR-002), which checkDecision
		// owns because the case, not the action, knows its repos.
		"kind":       "rerun_workflow",
		"label":      "Re-run OSV",
		"repo":       "other/r",
		"run_id":     123456789,
		"pr_numbers": []int{1},
		"check":      "OSV",
	})
	mergePR := escalateWithAction(map[string]any{
		// A structural operation, which the closed kind set never lets
		// through (FR-008): refused like any other invalid action, on
		// the retry as on the first try.
		"kind":       "merge_pr",
		"label":      "Merge the train",
		"repo":       "acme/r",
		"pr_numbers": []int{1},
	})
	valid := escalateWithAction(map[string]any{
		"kind":       "rerun_workflow",
		"label":      "Re-run OSV",
		"repo":       "acme/r",
		"run_id":     123456789,
		"pr_numbers": []int{1},
		"check":      "OSV",
	})
	f := &fakeSupervisor{answers: [][]byte{
		inSession(outOfScope, "sess-1"),
		inSession(mergePR, "sess-2"),
		inSession(valid, "sess-3"), // must never run: one retry only
	}}
	d := supervisedDispatcher(t, "act", f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("%d runs, want exactly 2 (one answer, one retry)", len(calls))
	}
	if n := f.answersLeft(); n != 1 {
		t.Errorf("%d answers left, want the valid third answer unconsumed", n)
	}
	if !strings.Contains(calls[1].Prompt, `repo "other/r" isn't the case's repo`) {
		t.Errorf("retry prompt = %q, want it to name the out-of-scope repo", calls[1].Prompt)
	}
	if !p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("proposal = %+v", p)
	}
	if !strings.HasPrefix(p.Decision.Summary, "the supervisor found no answer: ") {
		t.Errorf("summary = %q", p.Decision.Summary)
	}
	// supervisor-answer-FR-003 (#1030): both refusals reach the note —
	// the out-of-scope repo the first answer carried and the untaught
	// kind the retry tried — joined, not just the last one. The retry's
	// refusal comes from the shared schema now (2.2): the kind isn't one
	// the case answer teaches, so the schema's own message names it.
	wantNote := `refused: action 1: repo "other/r" isn't the case's repo; retry refused: the answer doesn't match the schema: action 1's kind "merge_pr" isn't one the case answer teaches`
	if p.Note != wantNote {
		t.Errorf("note = %q, want %q", p.Note, wantNote)
	}
	if len(p.Decision.Actions) != 0 || len(p.Decision.Options) != 0 {
		t.Errorf("no-answer escalate carries actions %+v and options %+v; it is prose-only",
			p.Decision.Actions, p.Decision.Options)
	}
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, "supervisor: the supervisor found") {
		t.Errorf("stage = %+v", st)
	}
	// The escalation reaches the case still carrying no actions.
	d.AutoMerge(context.Background(), items)
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil || len(cs[0].Decision.Actions) != 0 {
		t.Errorf("the case's decision = %+v; the no-answer escalate carries no actions", cs)
	}
}

// supervisor-answer-FR-003 (#1030), the single-refusal scenario: when the
// retry never ran — the context died with the first refusal standing —
// askAgent returns that refusal alone, exactly as it stood, with no
// "retry refused" fragment for a retry that never happened.
func TestAskAgent_SingleRefusalWhenRetryNeverRan(t *testing.T) {
	f := &fakeSupervisor{}
	d := supervisedDispatcher(t, "act", f)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // the run starts under a dead context: one attempt, no retry
	refusal := errors.New("the answer has no fenced json block")
	_, err := d.askAgent(ctx, supKindCase, "acme/r", "t", "brief", "x", true, func([]byte) error { return refusal })
	if err == nil || err.Error() != refusal.Error() {
		t.Errorf("err = %v, want the single refusal %q unchanged", err, refusal)
	}
	if !errors.Is(err, refusal) {
		t.Error("the single refusal must come back as the error itself, not a wrapper")
	}
	if n := len(f.calls()); n != 1 {
		t.Errorf("%d runs, want 1: a dead context buys no retry", n)
	}
}

// supervisor-answer-FR-003 (#1030) with the bound the spec review added:
// each piece of the joined error is clipped to refusalNoteBound bytes —
// a parse refusal can embed long agent output — so the note that lands
// stays bounded while naming both failures, and both refusals stay
// wrapped, so error-chain tooling reaches either cause through the join.
func TestAskAgent_JoinedRefusalsAreBounded(t *testing.T) {
	f := &fakeSupervisor{}
	d := supervisedDispatcher(t, "act", f)
	var n int
	var first, retry error
	_, err := d.askAgent(context.Background(), supKindCase, "acme/r", "t", "brief", "x", true, func([]byte) error {
		n++
		refusal := fmt.Errorf("%d: %s", n, strings.Repeat("a", 600))
		if n == 1 {
			first = refusal
		} else {
			retry = refusal
		}
		return refusal
	})
	if err == nil {
		t.Fatal("askAgent succeeded; want both attempts refused")
	}
	// Each piece is clip(..., refusalNoteBound): the first 199 bytes of
	// the refusal plus the ellipsis that marks the cut.
	want := "refused: 1: " + strings.Repeat("a", 196) + "…; retry refused: 2: " + strings.Repeat("a", 196) + "…"
	if err.Error() != want {
		t.Errorf("err = %q, want %q", err, want)
	}
	// The join wraps both pieces: errors.Is reaches the first answer's
	// refusal and the retry's symmetrically, not just the last one.
	if !errors.Is(err, first) {
		t.Error("errors.Is(join, first refusal) = false; the join must keep the chain to both causes")
	}
	if !errors.Is(err, retry) {
		t.Error("errors.Is(join, retry refusal) = false; the join must keep the chain")
	}
}

// T035 (US3 #3; FR-003; contracts/supervisor-prompt.md, "actions is
// optional"): when the supervisor cannot determine a concrete action,
// the escalation it files MUST stay valid with only free-text options
// and an empty actions list — accepted, not refused for lacking actions,
// and not the no-answer escalation, which is only for a run whose every
// answer was refused. The fallback arrives three ways: an answer that
// never had an actions key, a refused action whose one retry drops them
// for prose (quickstart Scenario 2: "either a corrected emission or a
// no-answer escalation" — a corrected emission may carry none), and an
// agent that spells the empty list out — all one shape, because FR-003
// makes empty and absent equivalent.
func TestSupervisorRun_NoActionFallsBackToEmptyActions(t *testing.T) {
	noRunID := map[string]any{
		"kind":       "rerun_workflow",
		"label":      "Re-run OSV",
		"repo":       "acme/r",
		"pr_numbers": []int{1},
		"check":      "OSV",
	}
	// The empty list on the wire — "actions": [] — with the same
	// summary and options escalateWithAction spells, so every leg
	// answers the case the same way.
	emptyList := answer(map[string]any{
		"case":    osvCase,
		"kind":    "escalate",
		"summary": "OSV failed on both PRs; the run looks stale",
		"options": []string{"Re-run the failed OSV workflow"},
		"actions": []any{},
	})
	for _, tc := range []struct {
		name      string
		answers   [][]byte
		wantCalls int
		refusal   string // the error the retry prompt names, "" when no answer was refused
	}{
		{
			// The answer the brief always allowed: options and no
			// actions key at all.
			name:      "prose-only answer",
			answers:   [][]byte{escalateWithAction(nil)},
			wantCalls: 1,
		},
		{
			// The first answer's action fails validation, and the
			// one retry gives up on a concrete step: prose only.
			name: "refused action falls back to prose",
			answers: [][]byte{
				inSession(escalateWithAction(noRunID), "sess-1"),
				escalateWithAction(nil),
			},
			wantCalls: 2,
			refusal:   "action 1: rerun_workflow needs the run_id of the run to re-run",
		},
		{
			name:      "empty actions array",
			answers:   [][]byte{emptyList},
			wantCalls: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeSupervisor{answers: tc.answers}
			d := supervisedDispatcher(t, "act", f)
			_, _, items := osvItems("m1")
			d.AutoMerge(context.Background(), items)
			p := settled(t, d)

			calls := f.calls()
			if len(calls) != tc.wantCalls {
				t.Fatalf("%d runs, want %d", len(calls), tc.wantCalls)
			}
			if tc.refusal != "" && !strings.Contains(calls[len(calls)-1].Prompt, tc.refusal) {
				t.Errorf("retry prompt = %q, want it to name the refused action", calls[len(calls)-1].Prompt)
			}
			if p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
				t.Fatalf("the fallback is an answer, not a no-answer escalation: %+v", p)
			}
			if p.Decision.Summary != "OSV failed on both PRs; the run looks stale" {
				t.Errorf("summary = %q, want the agent's own summary, not the no-answer one", p.Decision.Summary)
			}
			if !slices.Equal(p.Decision.Options, []string{"Re-run the failed OSV workflow"}) {
				t.Errorf("options = %v, want the free-text options to survive", p.Decision.Options)
			}
			if len(p.Decision.Actions) != 0 {
				t.Errorf("actions = %+v, want an empty actions list", p.Decision.Actions)
			}
			// The escalation reaches the case the same way: options
			// to read, nothing to tap.
			d.AutoMerge(context.Background(), items)
			if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil ||
				len(cs[0].Decision.Actions) != 0 ||
				!slices.Equal(cs[0].Decision.Options, []string{"Re-run the failed OSV workflow"}) {
				t.Errorf("case decision = %+v; the fallback carries options with an empty actions list", cs)
			}
		})
	}
}

// T051 (US5 #1, #2; FR-008; quickstart Scenario 7): the structural-only
// case through the whole run lens — agent JSON in, agentJSON parse,
// FR-005 validation, applyDecisions attach. A supervisor that can only
// suggest structural moves (merge by hand, tighten branch protection)
// answers escalate whose options carry that prose and whose actions
// array is spelled out empty, and the pipeline takes it on the FIRST
// answer: an empty list is the old shape FR-003 keeps valid, so FR-005's
// validation retry never fires — no refusal note goes back, no second
// prompt runs. T035's fallback is the flavor where the supervisor can't
// determine a concrete step; this is the US5 flavor where it can
// suggest, but everything it suggests is structural, so FR-008 keeps
// the suggestions prose. RefusedActionTwiceNoAnswer is the refusal path
// a structural op takes when it rides in actions as a typed kind; this
// is the acceptance path — structural prose in options, no actions
// attempted. T036 pinned checkDecision's acceptance of the shape at the
// inbox; this exercises the run end to end. The decision attaches with
// zero actions and its options verbatim, and the case stays readable:
// options to read, nothing to tap, end to end — the run-side state the
// UI's T054 pin then renders.
func TestSupervisorRun_StructuralOnlyAnswerAcceptedFirstTry(t *testing.T) {
	out := answer(map[string]any{
		"case":    osvCase,
		"kind":    "escalate",
		"summary": "only structural moves can fix this",
		"options": []string{"merge #9 by hand", "tighten branch protection on main"},
		"actions": []any{}, // spelled out empty: nothing structural is typed-runnable
	})
	f := &fakeSupervisor{answers: [][]byte{inSession(out, "sess-1")}}
	d := supervisedDispatcher(t, "act", f)
	a, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	// First-try acceptance: exactly one run, and its one prompt is the
	// brief that invites typed actions while keeping structural moves
	// prose (the guidance T053 pinned) — no refusal note ever went back
	// to the agent, and the one run started a fresh session, not a
	// retry continuation.
	calls := f.calls()
	if len(calls) != 1 {
		t.Fatalf("%d runs, want 1: the structural-only escalate is valid on its face", len(calls))
	}
	for _, want := range []string{"## Actions", "The case id is: " + osvCase} {
		if !strings.Contains(calls[0].Prompt, want) {
			t.Errorf("the brief the run got lacks %q:\n%s", want, calls[0].Prompt)
		}
	}
	if strings.Contains(calls[0].Prompt, "## Your previous answer was refused") {
		t.Errorf("the only prompt carries a refusal; nothing was refused:\n%s", calls[0].Prompt)
	}
	if calls[0].Session != "" {
		t.Errorf("the only run's session = %q, want a fresh run, not a retry continuation", calls[0].Session)
	}

	// The decision attaches as an answer — applied, not the no-answer
	// escalation — with the structural suggestions verbatim in options
	// and nothing in actions (US5 #1: a structural suggestion MUST NOT
	// become an executable action).
	if p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("the structural-only answer was refused or went unanswered: %+v", p)
	}
	if p.Decision.By != supervisorAgentName {
		t.Errorf("by = %q, want %q", p.Decision.By, supervisorAgentName)
	}
	if p.Decision.Summary != "only structural moves can fix this" {
		t.Errorf("summary = %q, want the agent's own, not the no-answer one", p.Decision.Summary)
	}
	wantOptions := []string{"merge #9 by hand", "tighten branch protection on main"}
	if !slices.Equal(p.Decision.Options, wantOptions) {
		t.Errorf("options = %v, want the structural prose verbatim", p.Decision.Options)
	}
	if len(p.Decision.Actions) != 0 {
		t.Errorf("actions = %+v, want none: nothing structural is one tap away", p.Decision.Actions)
	}

	// The inspection surfaces agree on the next pass — which re-checks
	// the attached decision and would drop it if it no longer validated:
	// the case carries the escalate with suggestions to read and
	// nothing to tap (US5 #2), and renders its summary — the run-side
	// state the UI's T054 pin draws.
	d.AutoMerge(context.Background(), items)
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil ||
		cs[0].Decision.Kind != DecideEscalate ||
		len(cs[0].Decision.Actions) != 0 ||
		!slices.Equal(cs[0].Decision.Options, wantOptions) {
		t.Errorf("case decision = %+v; the structural-only escalate must stay attached with zero actions", cs)
	}
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || st.Reason != "supervisor: only structural moves can fix this" {
		t.Errorf("stage = %+v, want the case readable with the summary rendered", st)
	}
}

// T030 (US3 scenario 1; FR-004; quickstart Scenario 2): through the whole
// run path — brief in, answer parsed, decision checked, applied, case
// refreshed — an escalate that names concrete steps lands with both of its
// halves: the human-readable option strings the older answers always had,
// and the typed actions the third answer format adds, each action paired
// with its option (contracts/supervisor-prompt.md, "New allowed answer").
// The answer spells the contract's own two-entry shape — a rerun_workflow
// with its concrete run ID and repository, and a post_comment whose safe
// command survives validation — and a valid first answer takes no retry at
// all (FR-005's "exactly one" means zero when nothing was refused). The
// refused legs and the prose-only fallback are RefusedActionRetriedOnce
// and NoActionFallsBackToEmptyActions; this is the happy path between
// them, where both halves arrive together.
func TestSupervisorRunEscalateCarriesOptionsAndActions(t *testing.T) {
	out := answer(map[string]any{
		"case":    osvCase,
		"kind":    "escalate",
		"summary": "OSV failed on both PRs; the run looks stale",
		"options": []string{"Re-run the failed OSV workflow", "Post /ok-to-test on #2"},
		"actions": []any{
			map[string]any{
				"kind":       "rerun_workflow",
				"label":      "Re-run OSV",
				"repo":       "acme/r",
				"run_id":     123456789,
				"pr_numbers": []int{1, 2},
				"check":      "OSV",
			},
			map[string]any{
				"kind":       "post_comment",
				"label":      "Post /ok-to-test",
				"repo":       "acme/r",
				"pr_numbers": []int{2},
				"comment":    "/ok-to-test",
				"check":      "OSV",
			},
		},
	})
	f := &fakeSupervisor{answers: [][]byte{inSession(out, "sess-1")}}
	d := supervisedDispatcher(t, "act", f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	calls := f.calls()
	if len(calls) != 1 {
		t.Fatalf("%d runs, want 1: a valid third-format answer takes no retry", len(calls))
	}
	// The prompt half of the integration: the run started from a brief
	// that invites typed actions (T032's guidance) for this very case.
	for _, want := range []string{"## Actions", "The case id is: " + osvCase} {
		if !strings.Contains(calls[0].Prompt, want) {
			t.Errorf("the brief the run got lacks %q:\n%s", want, calls[0].Prompt)
		}
	}

	if p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("proposal = %+v", p)
	}
	if p.Decision.By != supervisorAgentName {
		t.Errorf("by = %q, want %q", p.Decision.By, supervisorAgentName)
	}
	if p.Decision.Summary != "OSV failed on both PRs; the run looks stale" {
		t.Errorf("summary = %q, want the agent's own", p.Decision.Summary)
	}
	// Scenario 1's both-halves clause, paired per FR-004: options to read,
	// actions to tap, with the concrete run ID and repository on the rerun
	// and the safe command on the comment.
	wantOptions := []string{"Re-run the failed OSV workflow", "Post /ok-to-test on #2"}
	if !slices.Equal(p.Decision.Options, wantOptions) {
		t.Errorf("options = %v, want %v", p.Decision.Options, wantOptions)
	}
	wantActions := []CaseAction{
		{Kind: CaseActionRerunWorkflow, Label: "Re-run OSV", Repo: "acme/r",
			RunID: 123456789, PRNumbers: []int64{1, 2}, Check: "OSV"},
		{Kind: CaseActionPostComment, Label: "Post /ok-to-test", Repo: "acme/r",
			PRNumbers: []int64{2}, Comment: "/ok-to-test", Check: "OSV"},
	}
	if !caseActionsEqual(p.Decision.Actions, wantActions) {
		t.Errorf("decision actions = %+v, want %+v", p.Decision.Actions, wantActions)
	}
	// What every surface renders: the case's live decision carries both
	// halves together, not only the filed proposal.
	d.AutoMerge(context.Background(), items)
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil ||
		!slices.Equal(cs[0].Decision.Options, wantOptions) ||
		!caseActionsEqual(cs[0].Decision.Actions, wantActions) {
		t.Errorf("case decision = %+v; the options and the actions must reach the case together", cs)
	}
}

// T030 (US3 scenario 2's retry leg; FR-002's comment-command clause): a
// comment action whose leading command is off the safe-command allowlist —
// the one refusal family the run-level tests hadn't taken, though the
// brief's own guidance promises it — is refused like any structural
// failure and takes FR-005's single retry, in the run's session. The
// refusal names the command and the safe ones, so the retried agent can
// fix the command without starting over, and the corrected answer is
// accepted with its options intact.
func TestSupervisorRunRefusedCommentCommandRetriedOnce(t *testing.T) {
	// Everything about the action is well-formed except the command; the
	// label may still say "Merge it", because labels are prose — bounded
	// by length and shell metas, not by the command allowlist — while a
	// line-leading slash command is exactly what FR-002 guards.
	askedMerge := escalateWithAction(map[string]any{
		"kind":       "post_comment",
		"label":      "Merge it",
		"repo":       "acme/r",
		"pr_numbers": []int{1},
		"comment":    "/merge it",
		"check":      "OSV",
	})
	corrected := escalateWithAction(map[string]any{
		"kind":       "post_comment",
		"label":      "Post /ok-to-test",
		"repo":       "acme/r",
		"pr_numbers": []int{1},
		"comment":    "/ok-to-test",
		"check":      "OSV",
	})
	f := &fakeSupervisor{answers: [][]byte{
		inSession(askedMerge, "sess-1"),
		inSession(corrected, "sess-2"),
	}}
	d := supervisedDispatcher(t, "act", f)
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("%d runs, want 2: the refused command, then its one retry", len(calls))
	}
	refusal := calls[1].Prompt
	if !strings.HasPrefix(refusal, "## Your previous answer was refused\n") {
		t.Errorf("retry prompt = %q, want the refused-answer heading first", refusal)
	}
	// checkDecision's one-based wrapper names the refused command, and the
	// safe list it prints comes from the same safeCommentCommands the
	// brief renders its guidance from — the retry can never be told to
	// fix the answer with something validation would refuse again.
	if !strings.Contains(refusal, `action 1: comment's command "/merge" isn't one gh-hud posts`) {
		t.Errorf("retry prompt = %q, want it to name the refused command", refusal)
	}
	for _, cmd := range safeCommentCommands() {
		if !strings.Contains(refusal, cmd) {
			t.Errorf("retry prompt doesn't say %s is safe:\n%s", cmd, refusal)
		}
	}
	// The retry continues the run's session with the refusal alone; the
	// brief doesn't ride along.
	if calls[1].Session != "sess-1" {
		t.Errorf("retry session = %q, want sess-1", calls[1].Session)
	}
	if strings.Contains(refusal, "# Case ") {
		t.Error("the retry prompt carries the brief; it should only refuse the answer")
	}

	if p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("the corrected answer is an answer, not a no-answer escalation: %+v", p)
	}
	want := []CaseAction{{Kind: CaseActionPostComment, Label: "Post /ok-to-test",
		Repo: "acme/r", PRNumbers: []int64{1}, Comment: "/ok-to-test", Check: "OSV"}}
	if !caseActionsEqual(p.Decision.Actions, want) {
		t.Errorf("decision actions = %+v, want the corrected comment action %+v", p.Decision.Actions, want)
	}
	// The answer's prose half survives the retry alongside the corrected
	// action (FR-004): fixed command, same options.
	if !slices.Equal(p.Decision.Options, []string{"Re-run the failed OSV workflow"}) {
		t.Errorf("options = %v, want them to survive the retry", p.Decision.Options)
	}
	d.AutoMerge(context.Background(), items)
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil ||
		!caseActionsEqual(cs[0].Decision.Actions, want) {
		t.Errorf("case decision = %+v; the corrected action must reach the case", cs)
	}
}

func TestSupervisorConfigDir(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{agentText("done")}}
	d := supervisedDispatcher(t, "propose", f)
	d.opts.Supervisor.SecondOpinionModels = []string{"deepseek/deepseek-v4"}
	if _, err := d.askAgent(context.Background(), supKindCase, "acme/r", "t", "brief", "x", true, func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	cfgDir := f.calls()[0].ConfigDir

	agent, err := os.ReadFile(filepath.Join(cfgDir, "agents", supervisorAgentName+".md"))
	if err != nil || !strings.Contains(string(agent), "  second_opinion: allow\n") {
		t.Errorf("agent file lacks second_opinion: allow (%v)", err)
	}

	reviewer, err := os.ReadFile(filepath.Join(cfgDir, "agents", reviewerAgentName+".md"))
	if err != nil || !bytes.Equal(reviewer, reviewerAgentMD) {
		t.Errorf("the reviewers' agent file isn't the embedded one (%v)", err)
	}

	// The plugin reads JSONC: a comment line, then the config.
	aq, err := os.ReadFile(filepath.Join(cfgDir, autoQuestionFile))
	if err != nil {
		t.Fatal(err)
	}
	comment, body, _ := strings.Cut(string(aq), "\n")
	if !strings.HasPrefix(comment, "// Written by gh-hud") {
		t.Errorf("first line = %q", comment)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"secondOpinion": map[string]any{"enabled": true},
		"profiles": map[string]any{supervisorAgentName: map[string]any{
			"guidance": map[string]any{"enabled": false},
			"llm":      map[string]any{"alternateModels": []any{"deepseek/deepseek-v4"}},
		}, reviewerAgentName: map[string]any{
			"guidance": map[string]any{"enabled": false},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("auto-question.jsonc = %v", got)
	}

	// Turning it off rewrites the file; without models the profile only
	// turns guidance off.
	off := false
	d.opts.Supervisor.SecondOpinion = &off
	d.opts.Supervisor.SecondOpinionModels = nil
	f.answers = [][]byte{agentText("done")}
	if _, err := d.askAgent(context.Background(), supKindCase, "acme/r", "t", "brief", "y", true, func([]byte) error { return nil }); err != nil {
		t.Fatal(err)
	}
	aq, _ = os.ReadFile(filepath.Join(cfgDir, autoQuestionFile))
	if _, body, _ = strings.Cut(string(aq), "\n"); strings.TrimSpace(body) != `{
  "profiles": {
    "hud-reviewer": {
      "guidance": {
        "enabled": false
      }
    },
    "hud-supervisor": {
      "guidance": {
        "enabled": false
      }
    }
  },
  "secondOpinion": {
    "enabled": false
  }
}` {
		t.Errorf("off: %s", body)
	}
}

// supervisor-claude-backend-FR-001 (design D2/D11): supervisorHarness is the
// single kind-to-harness resolver — one function turns a kind of supervisor
// run into the harness and model it runs, with the unset-kind default
// (opencode on [supervisor]'s model) spelled once. These rows are FR-001's
// resolution semantics as loaded config leaves them; the wiring tests below
// prove askAgent consults the resolver on real runs.
func TestSupervisorHarness_ResolvesPerKind(t *testing.T) {
	for _, tc := range []struct {
		name    string
		kind    string
		kinds   map[string]config.SupervisorKindConfig
		harness string
		model   string
	}{
		{"no kinds table is today's behavior", supKindCase, nil, config.AgentOpencode, "anthropic/claude-opus-4"},
		{"a kind left unset keeps the default", supKindRelease, map[string]config.SupervisorKindConfig{}, config.AgentOpencode, "anthropic/claude-opus-4"},
		{"a kind configured claude takes its model", supKindCase,
			map[string]config.SupervisorKindConfig{"case": {Agent: config.AgentClaude, Model: "anthropic/claude-sonnet-4"}},
			config.AgentClaude, "anthropic/claude-sonnet-4"},
		{"a kind configured opencode takes its model", supKindReplies,
			map[string]config.SupervisorKindConfig{"replies": {Agent: config.AgentOpencode, Model: "deepseek/deepseek-v4"}},
			config.AgentOpencode, "deepseek/deepseek-v4"},
		{"a kind with no model keeps [supervisor]'s", supKindEpic,
			map[string]config.SupervisorKindConfig{"epic": {Agent: config.AgentClaude}},
			config.AgentClaude, "anthropic/claude-opus-4"},
		{"a hand-set empty agent means opencode", supKindFinding,
			map[string]config.SupervisorKindConfig{"finding": {}},
			config.AgentOpencode, "anthropic/claude-opus-4"},
		{"another kind's entry never leaks in", supKindSummary,
			map[string]config.SupervisorKindConfig{"case": {Agent: config.AgentClaude, Model: "deepseek/deepseek-v4"}},
			config.AgentOpencode, "anthropic/claude-opus-4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A fresh dispatcher per row: each case stands alone, so
			// one row's config can't leak into the next.
			d := newTestDispatcher(t, "refuse")
			d.opts.Supervisor.Model = "anthropic/claude-opus-4"
			d.opts.Supervisor.Kinds = tc.kinds
			harness, model := d.supervisorHarness(tc.kind)
			if harness != tc.harness || model != tc.model {
				t.Errorf("supervisorHarness(%q) = (%q, %q), want (%q, %q)",
					tc.kind, harness, model, tc.harness, tc.model)
			}
		})
	}
}

// The supKind constants and [supervisor.kinds] must name the same seven
// kinds: a constant outside config.SupervisorKinds() would resolve to the
// default forever (load warned its entry away), and a config kind no call
// site passes never applies. This pins the code side of that contract
// (design D11's drift guard); TestLoadSupervisorKinds pins the config side.
func TestSupervisorKindNames_MatchConfig(t *testing.T) {
	for _, k := range []string{supKindCase, supKindRelease, supKindEpic, supKindPiece, supKindFinding, supKindReplies, supKindSummary} {
		if !slices.Contains(config.SupervisorKinds(), k) {
			t.Errorf("supKind %q isn't one of config.SupervisorKinds() %v", k, config.SupervisorKinds())
		}
	}
}

// [supervisor] epic_plan_repos must take exactly the repo shapes
// actionRepo gives a case action's repo: internal/config mirrors that
// regex as its own (dispatch imports config, so config cannot reach
// this one), and this pin — the config side is
// TestLoadSupervisorEpicPlanRepos — keeps the pair from drifting
// apart, the way TestSupervisorKindNames_MatchConfig guards the kind
// names (259-delegate-decisions-by-kind FR-009). A shape only one side
// accepts fails here, never a load that silently never matches; the
// pin is against the pattern alone because the length bound
// validActionRepo adds is the action's, a concern the key doesn't
// share.
func TestEpicPlanRepoShape_MatchActionRepo(t *testing.T) {
	for _, repo := range []string{
		"acme/app", "Acme_Inc/app-1.x", "0-x/a_b.c", // the charset's whole range
		"app", "", "/app", "app/", "acme/app/extra", " acme/app", "acme/app ", "acme/app!",
		strings.Repeat("a", 120) + "/app", // unbounded: no action length cap to share
	} {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte("[supervisor]\nepic_plan_repos = [\""+repo+"\"]\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := config.Load(path)
		if got, want := err == nil, actionRepo.MatchString(repo); got != want {
			t.Errorf("epic_plan_repos %q: config.Load err = %v; actionRepo accepts = %t", repo, err, want)
		}
	}
}

// The resolver is live on the run path, not just in isolation: a case kind
// configured with its own model runs on that model — not [supervisor]'s —
// and the model reaches the opencode spec askAgent builds. Point askAgent
// back at [supervisor]'s model and this fails.
func TestSupervisorRun_PerKindModel(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{answer(map[string]any{"case": osvCase, "kind": "link_fix", "fix_pr": 9, "summary": "#9 bumps the dependency; its OSV run passes"})}}
	d := supervisedDispatcher(t, "propose", f)
	d.opts.Supervisor.Model = "anthropic/claude-opus-4"
	d.opts.Supervisor.Kinds = map[string]config.SupervisorKindConfig{
		supKindCase: {Agent: config.AgentOpencode, Model: "deepseek/deepseek-v4"},
	}
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	settled(t, d)
	calls := f.calls()
	if len(calls) != 1 {
		t.Fatalf("%d runs, want 1", len(calls))
	}
	if calls[0].Model != "deepseek/deepseek-v4" {
		t.Errorf("spec.Model = %q, want the case kind's model", calls[0].Model)
	}
}

// The release path threads its kind through the releaseAsk seam: with no
// test fake standing in, runReleaseCase asks through askAgent, and the
// release kind's model — not [supervisor]'s — reaches the spec. This pins
// supKindRelease at that call site.
func TestRunReleaseCase_KindModel(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{answer(map[string]any{"kind": "release", "tag": "v1.3.0", "summary": "the features are done"})}}
	d, _ := releaseDispatcher(t, dueRepo())
	d.supervisorRun = f.run
	d.opts.Supervisor.Model = "anthropic/claude-opus-4"
	d.opts.Supervisor.Kinds = map[string]config.SupervisorKindConfig{
		supKindRelease: {Agent: config.AgentOpencode, Model: "deepseek/deepseek-v4"},
	}
	c := releaseCases(d)[0]
	d.mu.Lock()
	d.supRunning = map[string]bool{c.ID: true}
	rc := d.train.release[c.ID]
	d.mu.Unlock()
	d.runReleaseCase(c, rc)
	calls := f.calls()
	if len(calls) != 1 {
		t.Fatalf("%d runs, want 1", len(calls))
	}
	if calls[0].Model != "deepseek/deepseek-v4" {
		t.Errorf("spec.Model = %q, want the release kind's model", calls[0].Model)
	}
}

// agentBashCall is the event `opencode run --format json` (1.19.0) writes
// once a tool call finished.
func agentBashCall(tool, command, status, errText string) []byte {
	state := map[string]any{"status": status, "input": map[string]any{"command": command}}
	if errText != "" {
		state["error"] = errText
	}
	line, _ := json.Marshal(map[string]any{"type": "tool_use", "timestamp": 1, "sessionID": "ses_1",
		"part": map[string]any{"type": "tool", "tool": tool, "callID": "call_1", "state": state}})
	return append(line, '\n')
}

// agentBashCommand is a stream whose bash tool ran command c, the part
// opencodeBashCommands harvests (FR-003).
func agentBashCommand(c string) []byte { return agentBashCall("bash", c, "completed", "") }

// supervisor-claude-backend-FR-003: the opencode harvest takes the bash
// commands that ran and only those — text parts, session lines, other
// tools' events and unparseable lines carry no claim, nor does a blank
// command or a call opencode's permission rules denied. A call that failed
// any other way may have run, so it counts.
func TestOpencodeBashCommands(t *testing.T) {
	out := bytes.Join([][]byte{
		agentText("reading the logs"),
		inSession(nil, "s"),
		agentBashCommand("gh pr view 1 -R acme/r"),
		agentBashCommand("   "),
		agentBashCall("edit", "gh pr merge 1 -R acme/r", "completed", ""),
		agentBashCall("bash", "gh api repos/acme/r", "error", opencodeDenied+`. Here are some of the relevant rules [{"permission":"*"}]`),
		agentBashCall("bash", "gh api repos/acme/v2", "error", opencodeV2Denied),
		[]byte(`{"type":"tool_use","part":{"tool":"bash","state":{"status":"error","error":{"message":"aborted"},"input":{"command":"gh auth token"}}}}`),
		agentBashCall("bash", "gh pr merge 2 -R acme/r", "error", "the command timed out"),
		agentBashCall("bash", "gh pr merge 3 -R acme/r", "completed", opencodeDenied),
		[]byte("not json"),
	}, []byte("\n"))
	want := []string{"gh pr view 1 -R acme/r", "gh auth token", "gh pr merge 2 -R acme/r", "gh pr merge 3 -R acme/r"}
	if got := opencodeBashCommands(out); !reflect.DeepEqual(got, want) {
		t.Errorf("opencodeBashCommands = %q, want %q", got, want)
	}
}

// supervisor-claude-backend-FR-003: a run that claims a command outside
// the read-only gh set refuses exactly like a refused answer does — one
// retry, its prompt carrying the refusal and the command, so the agent
// sees both what it may run and what it tried. The answer check passes
// throughout, so the refusal can only come from the claim.
func TestAskAgent_ClaimedCommandOutsideTheSetRefused(t *testing.T) {
	refused := bytes.Join([][]byte{
		agentBashCommand("gh pr merge 1 -R acme/r"),
		agentText("looked at the logs"),
	}, []byte("\n"))
	f := &fakeSupervisor{answers: [][]byte{refused, agentText("clean")}}
	d := supervisedDispatcher(t, "act", f)
	if _, err := d.askAgent(context.Background(), supKindCase, "acme/r", "t", "brief", "x", true, func([]byte) error { return nil }); err != nil {
		t.Fatalf("askAgent: %v", err)
	}
	calls := f.calls()
	if len(calls) != 2 {
		t.Fatalf("%d runs, want 2: the refused claim buys exactly one retry", len(calls))
	}
	if !strings.Contains(calls[1].Prompt, "claimed command refused") || !strings.Contains(calls[1].Prompt, "gh pr merge 1 -R acme/r") {
		t.Errorf("retry prompt = %q, want the claimed-command refusal and the command in it", calls[1].Prompt)
	}
}

// supervisor-claude-backend-FR-003: a run that claims only read-only
// commands — a pr's checks, a run's failed-step log — passes: the guard
// bounds what a run may claim; it never vetoes looking around.
func TestAskAgent_ClaimedReadOnlyCommandsPass(t *testing.T) {
	out := bytes.Join([][]byte{
		agentBashCommand("gh pr checks 12 -R acme/r"),
		agentBashCommand("gh run view 987654321 -R acme/r --log-failed"),
		agentText("done looking"),
	}, []byte("\n"))
	f := &fakeSupervisor{answers: [][]byte{out}}
	d := supervisedDispatcher(t, "act", f)
	if _, err := d.askAgent(context.Background(), supKindCase, "acme/r", "t", "brief", "x", true, func([]byte) error { return nil }); err != nil {
		t.Fatalf("askAgent: %v", err)
	}
	if n := len(f.calls()); n != 1 {
		t.Errorf("%d runs, want 1: in-set claims refuse nothing", n)
	}
}

// TestRunOpencodeSupervisor covers the headless supervisor run's env and
// argv against a fake opencode binary: the config env is dispatched on the
// probed major (v1 keeps the legacy names, v2 uses the replacements, never
// both), the run argv carries the supervisor agent, json format, title and
// the optional model and session, the bot token never reaches the agent, a
// failed probe refuses the run before the agent starts, an unknown major
// refuses before the run starts, and a run past its context deadline
// reports the timeout. Skipped under -short: every case spawns subprocesses.
func TestRunOpencodeSupervisor(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}
	dir := t.TempDir()
	fakeBin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fakeBin, "opencode"), []byte(`#!/bin/sh
case "$1" in
--version)
	printf '%s\n' "$GHHUD_FAKE_OC_VERSION"
	exit "${GHHUD_FAKE_OC_VERSION_RC:-0}"
	;;
run)
	if [ -n "$GHHUD_FAKE_SLEEP" ]; then sleep "$GHHUD_FAKE_SLEEP" >/dev/null 2>&1; fi
	env > "$GHHUD_SUPER_DUMP"
	printf 'ARGV %s\n' "$*" >> "$GHHUD_SUPER_DUMP"
	printf '%s\n' "ok"
	;;
*) echo "fake opencode: unexpected $*" >&2; exit 2 ;;
esac
`), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_HUD_OPENCODE_BIN", filepath.Join(fakeBin, "opencode"))
	// HOME points at the empty temp dir so agentEnvLoad's
	// $HOME/.config/agent-env cannot import the operator's own keys.
	t.Setenv("HOME", dir)
	dump := filepath.Join(dir, "dump")
	t.Setenv("GHHUD_SUPER_DUMP", dump)

	// runSpec runs spec and returns the fake's recorded env plus the error.
	runSpec := func(ctx context.Context, spec supervisorSpec) (string, error) {
		if err := os.Remove(dump); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		_, err := runOpencodeSupervisor(ctx, spec)
		env := ""
		if b, readErr := os.ReadFile(dump); readErr == nil {
			env = string(b)
		}
		return env, err
	}

	t.Run("runs as the agent the spec names", func(t *testing.T) {
		t.Setenv("GHHUD_FAKE_OC_VERSION", "opencode 2.6.7")
		env, err := runSpec(context.Background(), supervisorSpec{Dir: dir, ConfigDir: dir, Agent: reviewerAgentName, Title: "t", Prompt: "hello"})
		if err != nil {
			t.Fatal(err)
		}
		if want := "ARGV run --agent hud-reviewer --format json --title t hello\n"; !strings.Contains(env, want) {
			t.Errorf("run env lacks %q; env:\n%s", want, env)
		}
	})

	t.Run("v2 exports v2 config names and no token", func(t *testing.T) {
		t.Setenv("GHHUD_FAKE_OC_VERSION", "opencode 2.6.7")
		t.Setenv(botTokenVar, "bot-token-value")
		t.Setenv("GH_TOKEN", "gh-token-value")
		cfg := filepath.Join(dir, "cfg")
		spec := supervisorSpec{Dir: dir, ConfigDir: cfg, Model: "m", Title: "t", Prompt: "hello", Session: "s"}
		env, err := runSpec(context.Background(), spec)
		if err != nil {
			t.Fatalf("runOpencodeSupervisor error = %v", err)
		}
		for _, want := range []string{
			"OPENCODE_CONFIG_DIR=" + cfg,
			"OPENCODE_CONFIG_PROJECT_DISABLE=1",
			"HUD_SUPERVISOR_MODEL=m",
			"HUD_SUPERVISOR_TITLE=t",
			"HUD_SUPERVISOR_SESSION=s",
			"ARGV run --agent hud-supervisor --format json --title t --model m --session s hello",
		} {
			if !strings.Contains(env, want) {
				t.Errorf("run env lacks %q; env:\n%s", want, env)
			}
		}
		for _, banned := range []string{
			"OPENCODE_DISABLE_PROJECT_CONFIG",
			botTokenVar + "=bot-token-value",
			"GH_TOKEN=gh-token-value",
		} {
			if strings.Contains(env, banned) {
				t.Errorf("run env carries %q, which must not reach the agent; env:\n%s", banned, env)
			}
		}
	})

	t.Run("v1 keeps the legacy config names", func(t *testing.T) {
		t.Setenv("GHHUD_FAKE_OC_VERSION", "1.14.2")
		spec := supervisorSpec{Dir: dir, ConfigDir: "cfg", Title: "t", Prompt: "hello"}
		env, err := runSpec(context.Background(), spec)
		if err != nil {
			t.Fatalf("runOpencodeSupervisor error = %v", err)
		}
		for _, want := range []string{
			"OPENCODE_CONFIG_DIR=cfg",
			"OPENCODE_DISABLE_PROJECT_CONFIG=1",
			"HUD_SUPERVISOR_MODEL=",
			"ARGV run --agent hud-supervisor --format json --title t hello",
		} {
			if !strings.Contains(env, want) {
				t.Errorf("run env lacks %q; env:\n%s", want, env)
			}
		}
		if strings.Contains(env, "OPENCODE_CONFIG_PROJECT_DISABLE") {
			t.Errorf("v1 run env carries the v2 config name; env:\n%s", env)
		}
	})

	t.Run("probe failure refuses before the run", func(t *testing.T) {
		t.Setenv("GHHUD_FAKE_OC_VERSION", "opencode 2.6.7")
		t.Setenv("GHHUD_FAKE_OC_VERSION_RC", "1")
		spec := supervisorSpec{Dir: dir, ConfigDir: "cfg", Title: "t", Prompt: "hello"}
		env, err := runSpec(context.Background(), spec)
		if err == nil || !strings.HasPrefix(err.Error(), "opencode version probe: ") {
			t.Fatalf("runOpencodeSupervisor error = %v; want the version-probe refusal", err)
		}
		if env != "" {
			t.Errorf("probe-failed refusal ran the agent anyway; env:\n%s", env)
		}
	})

	t.Run("unknown major refuses before the run", func(t *testing.T) {
		t.Setenv("GHHUD_FAKE_OC_VERSION", "opencode 3.0.0")
		spec := supervisorSpec{Dir: dir, ConfigDir: "cfg", Title: "t", Prompt: "hello"}
		env, err := runSpec(context.Background(), spec)
		if err == nil || err.Error() != "opencode major 3: no config export defined" {
			t.Fatalf("runOpencodeSupervisor error = %v; want the exact major-3 refusal", err)
		}
		if env != "" {
			t.Errorf("major-3 refusal ran the agent anyway; env:\n%s", env)
		}
	})

	t.Run("context deadline reports the timeout", func(t *testing.T) {
		t.Setenv("GHHUD_FAKE_OC_VERSION", "opencode 2.6.7")
		t.Setenv("GHHUD_FAKE_SLEEP", "5")
		spec := supervisorSpec{Dir: dir, ConfigDir: "cfg", Title: "t", Prompt: "hello"}
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		_, err := runSpec(ctx, spec)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("runOpencodeSupervisor error = %v; want context.DeadlineExceeded", err)
		}
		if !strings.Contains(err.Error(), "timed out") {
			t.Errorf("timeout error = %v; want the timed-out wrap", err)
		}
	})
}

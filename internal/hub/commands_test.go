package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/slacknotify"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// The rest of Dispatcher for fakeDisp: commands are recorded in calls,
// and the queue lives in memory.

func (d *fakeDisp) record(format string, args ...any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, fmt.Sprintf(format, args...))
}

func (d *fakeDisp) Calls() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.calls)
}

func (d *fakeDisp) Shown(rows []dispatch.PlanRow) []dispatch.PlanRow { return rows }

func (d *fakeDisp) Plan(items []model.Item, _ []dispatch.Run) []dispatch.PlanRow {
	var rows []dispatch.PlanRow
	for i, e := range d.Queue() {
		rows = append(rows, dispatch.PlanRow{Task: e.Task, Queued: i + 1, Item: model.Item{Title: e.Title}})
	}
	for _, it := range items {
		rows = append(rows, dispatch.PlanRow{Item: it})
	}
	return rows
}

func (d *fakeDisp) Cases() []dispatch.Case {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cases
}

func (d *fakeDisp) RunnersDown() []dispatch.RunnerDown {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.runnersDown
}

func (d *fakeDisp) SupervisorWaits() []dispatch.Case {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.supWaits
}

func (d *fakeDisp) CheckoutHistory() []dispatch.CheckoutEvent {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.history)
}

func (d *fakeDisp) SnoozeRelease(repo string, dur time.Duration, _ time.Time) (dispatch.ReleaseSnooze, error) {
	d.mu.Lock()
	d.snoozes = append(d.snoozes, dur)
	d.mu.Unlock()
	return dispatch.ReleaseSnooze{Repo: repo}, nil
}

func (d *fakeDisp) WrapUpRelease(_ context.Context, caseID string) (string, error) {
	d.record("WrapUpRelease %s", caseID)
	return "acme/tool#202", nil
}

func (d *fakeDisp) Epics() []epic.Epic                       { return nil }
func (d *fakeDisp) EpicsWithRuns([]dispatch.Run) []epic.Epic { return nil }

func (d *fakeDisp) EnrollEpic(target string) (string, error) {
	d.record("EnrollEpic %s", target)
	return "acme/r#1", nil
}

func (d *fakeDisp) ApproveEpic(ref, planID string) error {
	d.record("ApproveEpic %s %s", ref, planID)
	return nil
}

func (d *fakeDisp) DropEpic(ref string) error { d.record("DropEpic %s", ref); return nil }

func (d *fakeDisp) RereadEpic(ref string) error { d.record("RereadEpic %s", ref); return nil }
func (d *fakeDisp) FinishEpic(ref, planID string) error {
	d.record("FinishEpic %s %s", ref, planID)
	return nil
}
func (d *fakeDisp) ClearEpicGate(ref, piece string) error {
	d.record("ClearEpicGate %s %s", ref, piece)
	return nil
}

func (d *fakeDisp) ApproveObjectionWindow(id, actor string) error {
	d.record("ApproveObjectionWindow %s %s", id, actor)
	return nil
}

func (d *fakeDisp) ObjectObjectionWindow(id, actor string) error {
	d.record("ObjectObjectionWindow %s %s", id, actor)
	return nil
}

func (d *fakeDisp) PauseDelegation() error {
	d.record("PauseDelegation")
	return nil
}

func (d *fakeDisp) ResumeDelegation() error {
	d.record("ResumeDelegation")
	return nil
}

func (d *fakeDisp) OpenObjectionWindows() []dispatch.ObjectionWindow {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.openWindows
}

func (d *fakeDisp) DelegationPaused() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.paused
}

func (d *fakeDisp) Approve(id string) error { d.record("Approve %s", id); return nil }

func (d *fakeDisp) Reject(id string) error { d.record("Reject %s", id); return nil }

func (d *fakeDisp) ListDecisions(f dispatch.Filter) (dispatch.DecisionLogPage, error) {
	// The ask records only the terms it carries, so the line matches
	// the hubtest Fake's trimmed "ListDecisions <repo> <case id>".
	call := "ListDecisions"
	if f.Repo != "" {
		call += " " + f.Repo
	}
	if f.CaseID != "" {
		call += " " + f.CaseID
	}
	d.record("%s", call)
	return d.decisions, nil
}

func (d *fakeDisp) ExecuteCaseAction(_ context.Context, id string, idx int) (*dispatch.ExecutionResult, error) {
	d.record("ExecuteCaseAction %s %d", id, idx)
	return &dispatch.ExecutionResult{Status: dispatch.ExecutionOK, Result: "ran", CaseID: id, ActionIndex: idx}, nil
}

func (d *fakeDisp) CancelPendingAction(id string, idx int) (*dispatch.ExecutionResult, error) {
	d.record("CancelPendingAction %s %d", id, idx)
	return &dispatch.ExecutionResult{Status: dispatch.ExecutionCancelled, Result: "nothing ran", CaseID: id, ActionIndex: idx}, nil
}

func (d *fakeDisp) Queue() []dispatch.QueueEntry {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.queue)
}

func (d *fakeDisp) MenuChoicesWhy(it model.Item) ([]dispatch.MenuChoice, string) {
	if it.Num == busyNum {
		return nil, busyWhy
	}
	return []dispatch.MenuChoice{{Task: dispatch.TaskCI, Target: "ws:" + it.Ref()}}, ""
}

// Explain says whether the review queue's rules hold, with the runs and
// rules it was given, so tests see what the hub passed.
func (d *fakeDisp) Explain(it model.Item, runs []dispatch.Run, rq []model.Rule) dispatch.Explanation {
	d.record("Explain %s runs=%d", it.Ref(), len(runs))
	return dispatch.Explanation{Tasks: []dispatch.TaskRules{{Task: dispatch.TaskReview, Meets: model.AllMet(rq), Rules: rq}}}
}

func (d *fakeDisp) CommentChoices(it model.Item) []dispatch.CommentChoice {
	return []dispatch.CommentChoice{{Name: "fs-review", Text: "/fs-review", Confirm: "/fs-review"}}
}

func (d *fakeDisp) PostComment(_ context.Context, name string, it model.Item) (dispatch.CommentEvent, error) {
	d.record("PostComment %s %s", name, it.Ref())
	if name != "fs-review" {
		return dispatch.CommentEvent{}, fmt.Errorf("no comment command %q", name)
	}
	return dispatch.CommentEvent{Name: name, Ref: it.Ref(), Text: "/fs-review", URL: "https://github.com/c/1"}, nil
}

func (d *fakeDisp) CommentHistory() []dispatch.CommentEvent { return nil }

func (d *fakeDisp) ItemChoicesWhy(it model.Item) ([]dispatch.MenuChoice, string) {
	if it.Num == busyNum {
		return nil, busyWhy
	}
	return []dispatch.MenuChoice{{Task: dispatch.KindTasks(it.Kind)[0], Target: "ws:" + it.Ref()}}, ""
}

// busyNum is an item fakeDisp says an agent already runs on.
const (
	busyNum = 215
	busyWhy = "an agent is already running on it (issue, lap2:acme@hoopoe)"
)

func (d *fakeDisp) Dispatch(_ context.Context, task dispatch.Task, it model.Item, auto bool) (dispatch.Record, error) {
	d.record("Dispatch %s %s auto=%v", task, it.Ref(), auto)
	return dispatch.Record{Task: task, Ref: it.Ref(), Workspace: "ws"}, nil
}

func (d *fakeDisp) Reinspect(_ context.Context, id string) (dispatch.Run, error) {
	d.record("Reinspect %s", id)
	return dispatch.Run{ID: id}, nil
}

func (d *fakeDisp) PruneBranches(_ context.Context, apply bool) (dispatch.BranchSweep, error) {
	d.record("PruneBranches %v", apply)
	return dispatch.BranchSweep{Kept: 1}, nil
}

func (d *fakeDisp) AutoPruneBranches(context.Context) []string { return nil }

func (d *fakeDisp) SettleTrial(context.Context) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.settles++
}

func (d *fakeDisp) StartCheckoutAction(machine, dir string, a dispatch.CheckoutAction, done func(string, error)) (string, error) {
	d.record("CheckoutAction %s %s %s", machine, dir, a)
	if done != nil {
		done(dir+": done", nil)
	}
	return string(a) + " " + dir, nil
}

func (d *fakeDisp) QueueChoices(model.Item) []dispatch.Task {
	return []dispatch.Task{dispatch.TaskReview}
}

func (d *fakeDisp) Enqueue(task dispatch.Task, it model.Item) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.owner {
		return errors.New("read-only")
	}
	d.queue = append(d.queue, dispatch.QueueEntry{Task: task, Ref: it.Ref(), Title: it.Title})
	return nil
}

func (d *fakeDisp) StartByHand(task dispatch.Task, it model.Item, expires time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.owner {
		return errors.New("read-only")
	}
	d.queue = slices.DeleteFunc(d.queue, func(e dispatch.QueueEntry) bool { return e.Task == task && e.Ref == it.Ref() })
	d.queue = slices.Insert(d.queue, 0, dispatch.QueueEntry{Task: task, Ref: it.Ref(), Title: it.Title, Expires: expires})
	return nil
}

func (d *fakeDisp) TryQueued(ctx context.Context, task dispatch.Task, it model.Item) (dispatch.Record, error) {
	rec, err := d.Dispatch(ctx, task, it, false)
	if err == nil {
		_ = d.Unqueue(task, it.Ref())
	}
	return rec, err
}

func (d *fakeDisp) CancelRun(_ context.Context, id string) error {
	d.record("CancelRun %s", id)
	return nil
}

func (d *fakeDisp) SkipAuto(task dispatch.Task, it model.Item, undo bool) error {
	d.record("SkipAuto %s %s %v", task, it.Ref(), undo)
	return nil
}

func (d *fakeDisp) Unqueue(task dispatch.Task, ref string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.queue, func(e dispatch.QueueEntry) bool { return e.Task == task && e.Ref == ref })
	if i < 0 {
		return errors.New("not queued")
	}
	d.queue = slices.Delete(d.queue, i, i+1)
	return nil
}

func (d *fakeDisp) MoveQueued(task dispatch.Task, ref string, delta int) (int, error) {
	d.record("MoveQueued %s %s %d", task, ref, delta)
	return 0, nil
}

func (d *fakeDisp) Watch(s dispatch.Session) error { d.record("Watch %s", s.ID); return nil }
func (d *fakeDisp) WatchRun(r dispatch.Run) error  { d.record("WatchRun %s", r.ID); return nil }
func (d *fakeDisp) OpenTranscript(r dispatch.Run) error {
	d.record("OpenTranscript %s", r.ID)
	return nil
}

func (d *fakeDisp) PaneText(_ context.Context, s dispatch.Session, lines int) (string, error) {
	d.record("PaneText %s %d", s.ID, lines)
	return "pane of " + s.ID, nil
}

func (d *fakeDisp) RunPaneText(_ context.Context, r dispatch.Run, lines int) (string, error) {
	d.record("RunPaneText %s %d", r.ID, lines)
	return "pane of " + r.ID, nil
}

func (d *fakeDisp) Transcript(_ context.Context, r dispatch.Run) (string, error) {
	d.record("Transcript %s", r.ID)
	return `{"messages":[{"info":{"role":"assistant","time":{"created":1000}},"parts":[{"type":"text","text":"done"}]}]}`, nil
}

// withItems is a hub whose latest refresh holds acme/r#1 (URL u1).
func withItems(t *testing.T, d Dispatcher) *Hub {
	t.Helper()
	opts := Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch}
	if d != nil {
		opts.Dispatcher = d
	}
	h := New(opts)
	h.update(func(s *Snapshot) {
		s.Res = &model.FetchResult{User: "me", Items: []model.Item{
			{Kind: model.KindPR, Repo: "acme/r", Num: 1, Title: "one", URL: "u1"},
		}}
		s.Runs = []dispatch.Run{{ID: "run1", Ref: "acme/r#1"}}
		s.Sessions = []dispatch.Session{{ID: "lap1/s1"}}
	})
	return h
}

func TestCommandsResolveKeys(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	ctx := t.Context()

	if c, _, err := h.MenuChoices(ctx, "u1"); err != nil || len(c) != 1 || c[0].Target != "ws:acme/r#1" {
		t.Errorf("MenuChoices = %v, %v", c, err)
	}
	if rec, err := h.Dispatch(ctx, dispatch.TaskCI, "u1"); err != nil || rec.Ref != "acme/r#1" {
		t.Errorf("Dispatch = %+v, %v", rec, err)
	}
	if _, err := h.Dispatch(ctx, dispatch.TaskCI, "gone"); err == nil {
		t.Error("Dispatch of an item not in the refresh succeeded")
	}
	if _, err := h.Reinspect(ctx, "run1"); err != nil {
		t.Error(err)
	}
	for _, err := range []error{
		h.Watch(ctx, "lap1/s1"), h.WatchRun(ctx, "run1"), h.OpenTranscript(ctx, "run1"),
	} {
		if err != nil {
			t.Error(err)
		}
	}
	if err := h.WatchRun(ctx, "nope"); err == nil {
		t.Error("WatchRun of an unknown run succeeded")
	}
	want := []string{"Dispatch ci acme/r#1 auto=false", "Reinspect run1", "Watch lap1/s1", "WatchRun run1", "OpenTranscript run1"}
	if got := d.Calls(); !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
	// A dispatch asks for an agents refresh, so the new run shows soon.
	select {
	case <-h.agentsReq:
	default:
		t.Error("no agents refresh after dispatch")
	}
}

func TestViewersRouteByRunElseSession(t *testing.T) {
	d := &fakeDisp{}
	h := withItems(t, d) // a follower: viewers still work
	ctx := t.Context()

	if text, err := h.ReadPane(ctx, "run1", "", 0); err != nil || text != "pane of run1" {
		t.Errorf("by run: %q, %v", text, err)
	}
	if text, err := h.ReadPane(ctx, "", "lap1/s1", 30); err != nil || text != "pane of lap1/s1" {
		t.Errorf("by session: %q, %v", text, err)
	}
	if _, err := h.ReadPane(ctx, "", "gone", 30); err == nil {
		t.Error("an unknown session read")
	}
	if _, err := h.ReadPane(ctx, "gone", "", 30); err == nil {
		t.Error("an unknown run read")
	}
	tr, err := h.Transcript(ctx, "run1", 0)
	if err != nil || len(tr.Messages) != 1 || tr.Messages[0].Parts[0].Text != "done" {
		t.Errorf("transcript: %+v, %v", tr, err)
	}
	want := []string{"RunPaneText run1 200", "PaneText lap1/s1 30", "Transcript run1"}
	if got := d.Calls(); !slices.Equal(got, want) {
		t.Errorf("calls = %q, want %q", got, want)
	}
	if _, err := withItems(t, nil).ReadPane(ctx, "run1", "", 0); !errors.Is(err, ErrNoDispatch) {
		t.Errorf("no dispatcher: %v", err)
	}
}

func TestQueueCommandsPublish(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	snaps, _ := h.Subscribe(t.Context())
	<-snaps
	ctx := t.Context()

	if opts, err := h.QueueChoices(ctx, "u1"); err != nil || len(opts) != 1 {
		t.Errorf("QueueChoices = %v, %v", opts, err)
	}
	pos, err := h.Enqueue(ctx, dispatch.TaskReview, "u1")
	if err != nil || pos != 1 {
		t.Fatalf("Enqueue = %d, %v", pos, err)
	}
	s := <-snaps
	if len(s.Queue) != 1 || s.Plan[0].Queued != 1 || s.Plan[0].Item.Title != "one" {
		t.Errorf("after Enqueue: queue %v plan %v", s.Queue, s.Plan)
	}
	if _, err := h.MoveQueued(ctx, dispatch.TaskReview, "acme/r#1", -1); err != nil {
		t.Error(err)
	}
	if err := h.Unqueue(ctx, dispatch.TaskReview, "acme/r#1"); err != nil {
		t.Error(err)
	}
	if s := h.Snapshot(); len(s.Queue) != 0 || len(s.Plan) != 1 {
		t.Errorf("after Unqueue: queue %v plan %v", s.Queue, s.Plan)
	}
}

func TestQueueRefusedForFollower(t *testing.T) {
	h := withItems(t, &fakeDisp{owner: false})
	if _, err := h.Enqueue(t.Context(), dispatch.TaskReview, "u1"); err == nil {
		t.Error("a follower queued a task")
	}
	if n := len(h.Snapshot().Queue); n != 0 {
		t.Errorf("queue = %d entries", n)
	}
}

func TestCommandsWithoutDispatchOrFleet(t *testing.T) {
	h := withItems(t, nil)
	ctx := t.Context()
	if _, err := h.Dispatch(ctx, dispatch.TaskCI, "u1"); !errors.Is(err, ErrNoDispatch) {
		t.Errorf("Dispatch err = %v", err)
	}
	if _, err := h.Enqueue(ctx, dispatch.TaskCI, "u1"); !errors.Is(err, ErrNoDispatch) {
		t.Errorf("Enqueue err = %v", err)
	}
	if err := h.FleetRetry(ctx); !errors.Is(err, ErrNoFleet) {
		t.Errorf("FleetRetry err = %v", err)
	}
	if s := h.Snapshot(); s.Plan != nil || s.Queue != nil {
		t.Errorf("plan/queue without a dispatcher: %v %v", s.Plan, s.Queue)
	}
}

func TestFleetControlsPublishAtOnce(t *testing.T) {
	fl := &fakeFleet{}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Fleet: fl})
	ctx := t.Context()
	if err := h.FleetPause(ctx, true); err != nil {
		t.Fatal(err)
	}
	if s := h.Snapshot(); s.Fleet == nil || !s.Fleet.Paused {
		t.Errorf("pause not in the snapshot: %+v", s.Fleet)
	}
	for _, err := range []error{h.FleetApplyNow(ctx), h.FleetSkipWait(ctx), h.FleetRetry(ctx)} {
		if err != nil {
			t.Error(err)
		}
	}
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if got := strings.Join(fl.ops, " "); got != "pause apply skip retry" {
		t.Errorf("fleet ops = %q", got)
	}
}

// A Dewey reindex pass goes to the fleet only from the dispatch owner,
// which runs the reindexes; without a fleet there's none to ask.
func TestDeweyReindexOnlyOnTheOwner(t *testing.T) {
	ctx := t.Context()
	fl := &fakeFleet{}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Fleet: fl, Dispatcher: &fakeDisp{owner: true}})
	if st, err := h.DeweyReindex(ctx, "lap1", false); err != nil || !slices.Equal(st.Started, []string{"lap1"}) {
		t.Errorf("DeweyReindex = %+v, %v", st, err)
	}
	if got, err := h.DeweyReindexCancel(ctx, ""); err != nil || len(got) != 1 {
		t.Errorf("DeweyReindexCancel = %v, %v", got, err)
	}
	follower := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Fleet: fl, Dispatcher: &fakeDisp{owner: false}})
	if _, err := follower.DeweyReindex(ctx, "lap1", true); !errors.Is(err, errNotOwner) {
		t.Errorf("follower DeweyReindex err = %v", err)
	}
	if _, err := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch}).DeweyReindex(ctx, "", false); !errors.Is(err, ErrNoFleet) {
		t.Errorf("no fleet err = %v", err)
	}
	fl.mu.Lock()
	defer fl.mu.Unlock()
	if got := strings.Join(fl.ops, ","); got != "dewey lap1,dewey cancel " {
		t.Errorf("fleet ops = %q", got)
	}
}

// TestQueueWithRealDispatcher drives the queue through the hub against
// the real dispatcher, so the Plan tab's data path is covered end to end.
func TestQueueWithRealDispatcher(t *testing.T) {
	d, err := dispatch.New(dispatch.Options{
		Root: t.TempDir(), StateDir: t.TempDir(),
		Tasks: map[string]config.TaskConfig{"review": {Command: "/v {num}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d})
	pr := func(n int) model.Item {
		return model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: n,
			Title: fmt.Sprint("pr ", n), URL: fmt.Sprint("u", n), CI: model.CIOK, Merge: " "}
	}
	h.update(func(s *Snapshot) { s.Res = &model.FetchResult{User: "me", Items: []model.Item{pr(1), pr(2)}} })
	ctx := t.Context()
	for _, u := range []string{"u1", "u2"} {
		if _, err := h.Enqueue(ctx, dispatch.TaskReview, u); err != nil {
			t.Fatal(err)
		}
	}
	if i, err := h.MoveQueued(ctx, dispatch.TaskReview, "acme/r#2", -1); err != nil || i != 0 {
		t.Fatalf("MoveQueued = %d, %v", i, err)
	}
	s := h.Snapshot()
	if len(s.Queue) != 2 || s.Queue[0].Ref != "acme/r#2" {
		t.Errorf("queue = %+v", s.Queue)
	}
	if len(s.Plan) < 2 || s.Plan[0].Item.Ref() != "acme/r#2" || s.Plan[0].Queued != 1 {
		t.Errorf("plan = %+v", s.Plan)
	}
}

func TestProposalCommands(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	if err := h.ApproveProposal(t.Context(), "p1"); err != nil {
		t.Fatal(err)
	}
	if err := h.RejectProposal(t.Context(), "p2"); err != nil {
		t.Fatal(err)
	}
	if calls := d.Calls(); !slices.Contains(calls, "Approve p1") || !slices.Contains(calls, "Reject p2") {
		t.Errorf("calls = %v", calls)
	}
}

// T025 (specs/258-durable-decision-log): the hub's proposal commands are
// the owner's verdict, and the dispatcher settles that verdict into the
// durable log — approved with the decision it put in force, rejected with
// nothing — where the hub's own ListDecisions reads it back. The proposals
// are seeded into the dispatcher's state dir the way a supervisor run
// files them, because the supervisor's own hook stays inside dispatch.
func TestProposalCommandsRecordTheOwnersVerdict(t *testing.T) {
	seedProposal := func(t *testing.T, state string, p dispatch.Proposal) {
		t.Helper()
		data, err := json.MarshalIndent([]dispatch.Proposal{p}, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, "proposals.json"), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// osvPR is one of two PRs failing the required OSV check, which main
	// fails too — the shape that opens the shared_failure case. With no
	// base it is the fix PR, green and waiting on review.
	osvPR := func(num int, base string) model.Item {
		it := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: num, Merge: " ",
			CI: model.CIOK, ReviewDecision: "APPROVED", RequiredReviews: 1,
			NodeID: "N" + strings.Repeat("x", num), HeadOID: "h" + strings.Repeat("x", num),
			CreatedAt: time.Date(2026, 11, 1, 0, 0, num, 0, time.UTC)}
		if base == "" {
			return it
		}
		it.CI = model.CIFail
		it.FailingChecks = []string{"OSV"}
		it.ChecksRequired = true
		it.RequiredFails = []string{"OSV"}
		it.BaseFailing = []string{"OSV"}
		it.BaseOID = base
		return it
	}
	const caseID = "shared_failure|acme/r|OSV"
	newDispatcher := func(t *testing.T, state string, automerge bool) *dispatch.Dispatcher {
		opts := dispatch.Options{Root: t.TempDir(), StateDir: state,
			Tasks: map[string]config.TaskConfig{"review": {Command: "/v {num}"}}}
		if automerge {
			opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
		}
		d, err := dispatch.New(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	}

	t.Run("approve", func(t *testing.T) {
		state := t.TempDir()
		seedProposal(t, state, dispatch.Proposal{ID: "p1", Status: dispatch.ProposalPending, Created: time.Now(),
			Decision: dispatch.Decision{Case: caseID, Kind: dispatch.DecideLinkFix, FixPR: 9,
				By: "opencode-supervisor", Summary: "#9 bumps the dependency",
				Facts: dispatch.CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m1"}}})
		d := newDispatcher(t, state, true)
		fix := osvPR(9, "")
		fix.ReviewDecision = "REVIEW_REQUIRED"
		items := []model.Item{osvPR(1, "m1"), osvPR(2, "m1"), fix}
		h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d})
		h.update(func(s *Snapshot) { s.Res = &model.FetchResult{User: "me", Items: items} })
		// The refresh builds the train and opens the case the proposal
		// was filed against; the proposal survives it, its facts match.
		d.AutoMerge(t.Context(), items)
		if err := h.ApproveProposal(t.Context(), "p1"); err != nil {
			t.Fatal(err)
		}
		page, err := h.ListDecisions(t.Context(), dispatch.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != 1 || len(page.Entries) != 1 {
			t.Fatalf("decisions page = %+v, want the one settlement", page)
		}
		got := page.Entries[0]
		if got.SettledBy != dispatch.SettledByOwner || got.Settlement != dispatch.SettlementApproved {
			t.Errorf("settled %s/%s, want %s/%s: the owner's verdict (FR-004, SC-002)",
				got.SettledBy, got.Settlement, dispatch.SettledByOwner, dispatch.SettlementApproved)
		}
		if got.CaseID != caseID || got.Facts.BaseOID != "m1" {
			t.Errorf("case = %s on %s, want the proposal's case and facts", got.CaseID, got.Facts.BaseOID)
		}
		if got.Applied == nil || got.Applied.FixPR != 9 {
			t.Errorf("Applied = %+v, want the link_fix #9 the approval put in force (FR-005)", got.Applied)
		}
		if got.Proposal == nil || got.Proposal.ID != "p1" || got.Proposal.Kind != dispatch.DecideLinkFix {
			t.Errorf("Proposal = %+v, want the proposal as emitted (FR-003)", got.Proposal)
		}
	})

	t.Run("reject", func(t *testing.T) {
		state := t.TempDir()
		seedProposal(t, state, dispatch.Proposal{ID: "p2", Status: dispatch.ProposalPending, Created: time.Now(),
			Decision: dispatch.Decision{Case: caseID, Kind: dispatch.DecideLinkFix, FixPR: 9,
				By: "opencode-supervisor", Summary: "#9 bumps the dependency",
				Facts: dispatch.CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m1"}}})
		d := newDispatcher(t, state, false)
		h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d})
		if err := h.RejectProposal(t.Context(), "p2"); err != nil {
			t.Fatal(err)
		}
		page, err := h.ListDecisions(t.Context(), dispatch.Filter{})
		if err != nil {
			t.Fatal(err)
		}
		if page.Total != 1 || len(page.Entries) != 1 {
			t.Fatalf("decisions page = %+v, want the one settlement", page)
		}
		got := page.Entries[0]
		if got.SettledBy != dispatch.SettledByOwner || got.Settlement != dispatch.SettlementRejected {
			t.Errorf("settled %s/%s, want %s/%s: the owner's verdict (FR-004, SC-002)",
				got.SettledBy, got.Settlement, dispatch.SettledByOwner, dispatch.SettlementRejected)
		}
		if got.Applied != nil {
			t.Errorf("Applied = %+v, want nil: the rejection applied nothing (FR-005)", got.Applied)
		}
		if got.Proposal == nil || got.Proposal.ID != "p2" {
			t.Errorf("Proposal = %+v, want the proposal as emitted (FR-003)", got.Proposal)
		}
	})
}

func TestListDecisions(t *testing.T) {
	// The hub routes the read through its dispatcher and hands the
	// page back as-is — entries, total and the corrupt-line warnings;
	// a hub with no dispatcher says ErrNoDispatch, the refusal every
	// dispatch-backed call shares.
	want := dispatch.DecisionLogPage{
		Entries:  []dispatch.DecisionLogEntry{{ID: "e1", CaseID: "shared_failure|acme/app|ci", Repo: "acme/app"}},
		Total:    1,
		Warnings: []string{"decisions-log: skipping corrupt entry line 2: not json"},
	}
	d := &fakeDisp{owner: false, decisions: want}
	h := withItems(t, d)
	page, err := h.ListDecisions(t.Context(), dispatch.Filter{Repo: "acme/app"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != want.Total || len(page.Entries) != 1 || page.Entries[0].ID != "e1" {
		t.Errorf("page = %+v, want the dispatcher's page whole", page)
	}
	if len(page.Warnings) != 1 || page.Warnings[0] != want.Warnings[0] {
		t.Errorf("warnings = %q, want the read's carried back", page.Warnings)
	}
	if calls := d.Calls(); !slices.Contains(calls, "ListDecisions acme/app") {
		t.Errorf("calls = %v, want the filter handed to the dispatcher", calls)
	}
	if _, err := withItems(t, nil).ListDecisions(t.Context(), dispatch.Filter{}); !errors.Is(err, ErrNoDispatch) {
		t.Errorf("err = %v, want ErrNoDispatch", err)
	}
}

func TestEpicCommands(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	ctx := t.Context()
	if ref, err := h.EnrollEpic(ctx, "https://github.com/acme/r/issues/1"); err != nil || ref != "acme/r#1" {
		t.Fatalf("enroll: %q %v", ref, err)
	}
	for _, err := range []error{h.ApproveEpic(ctx, "acme/r#1", "p1"), h.RereadEpic(ctx, "acme/r#1"), h.ClearEpicGate(ctx, "acme/r#1", "#2"), h.FinishEpic(ctx, "acme/r#1", "p1"), h.DropEpic(ctx, "acme/r#1")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []string{"EnrollEpic https://github.com/acme/r/issues/1", "ApproveEpic acme/r#1 p1", "RereadEpic acme/r#1", "ClearEpicGate acme/r#1 #2", "FinishEpic acme/r#1 p1", "DropEpic acme/r#1"} {
		if !slices.Contains(d.Calls(), c) {
			t.Errorf("no %q in %v", c, d.Calls())
		}
	}
}

// TestWindowExitsNameTheCaller holds the attribution the window acts
// carry (specs/259, FR-012): who the trust boundary vouched for rides
// the context into the dispatcher and lands in the window's Decision
// record — the owner when a listener vouched them, a call from inside
// the hub's own process named for what it is (local) — the same
// verdict the case actions' attribution carries (FR-018).
func TestWindowExitsNameTheCaller(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	const id = "epicPlan|acme/app|1a2b3c4d"
	if err := h.ApproveObjectionWindow(WithCaller(t.Context(), CallerOwner), id); err != nil {
		t.Fatal(err)
	}
	if err := h.ObjectObjectionWindow(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"ApproveObjectionWindow " + id + " owner", "ObjectObjectionWindow " + id + " local"} {
		if !slices.Contains(d.Calls(), c) {
			t.Errorf("no %q in %v", c, d.Calls())
		}
	}
}

// TestPauseDelegationIsThin holds the brake's pull at the hub (specs/259,
// FR-019): the command reaches the dispatcher — naming no actor, the
// record keeping only {paused, at}, the who being the handler's gate —
// and fails with ErrNoDispatch when the hub has no dispatcher, the same
// floor every dispatch act takes.
func TestPauseDelegationIsThin(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	if err := h.PauseDelegation(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls := d.Calls(); !slices.Contains(calls, "PauseDelegation") {
		t.Errorf("calls = %v, want the pull handed to the dispatcher", calls)
	}
	if err := withItems(t, nil).PauseDelegation(t.Context()); !errors.Is(err, ErrNoDispatch) {
		t.Errorf("err = %v, want ErrNoDispatch", err)
	}
}

// TestResumeDelegationIsThin holds the brake's lift at the hub (specs/259,
// FR-021): the command reaches the dispatcher — naming no actor, the
// record keeping only {paused, at}, the who being the handler's gate —
// and fails with ErrNoDispatch when the hub has no dispatcher, the same
// floor every dispatch act takes.
func TestResumeDelegationIsThin(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	if err := h.ResumeDelegation(t.Context()); err != nil {
		t.Fatal(err)
	}
	if calls := d.Calls(); !slices.Contains(calls, "ResumeDelegation") {
		t.Errorf("calls = %v, want the lift handed to the dispatcher", calls)
	}
	if err := withItems(t, nil).ResumeDelegation(t.Context()); !errors.Is(err, ErrNoDispatch) {
		t.Errorf("err = %v, want ErrNoDispatch", err)
	}
}

type fakeToolkit struct {
	ops []string
	ran chan struct{}
}

func (f *fakeToolkit) Snapshot() toolkit.Snapshot {
	return toolkit.Snapshot{Rollouts: []toolkit.Rollout{{ID: "uf@0.22.0", Stage: toolkit.StagePin}}}
}
func (f *fakeToolkit) Run(context.Context) { close(f.ran) }
func (f *fakeToolkit) Start(_ context.Context, tool, version string) (string, error) {
	f.ops = append(f.ops, "start "+tool+" "+version)
	return tool + "@" + version, nil
}
func (f *fakeToolkit) Cancel(id string) error  { f.ops = append(f.ops, "cancel "+id); return nil }
func (f *fakeToolkit) Retry(id string) error   { f.ops = append(f.ops, "retry "+id); return nil }
func (f *fakeToolkit) Dismiss(id string) error { f.ops = append(f.ops, "dismiss "+id); return nil }
func (f *fakeToolkit) Check()                  { f.ops = append(f.ops, "check") }
func (f *fakeToolkit) CheckDrift()             { f.ops = append(f.ops, "drift") }
func (f *fakeToolkit) FixDrift(target string) error {
	f.ops = append(f.ops, "fix "+target)
	return nil
}

func TestToolkitCommands(t *testing.T) {
	ctx := context.Background()
	off := New(Options{})
	if _, err := off.ToolkitRollout(ctx, "uf", ""); !errors.Is(err, ErrNoToolkit) {
		t.Errorf("rollout without a toolkit: %v", err)
	}
	if err := off.ToolkitControl(ctx, ToolkitCheck, ""); !errors.Is(err, ErrNoToolkit) {
		t.Errorf("control without a toolkit: %v", err)
	}
	if off.Snapshot().Toolkit != nil {
		t.Error("toolkit snapshot without a toolkit")
	}

	tk := &fakeToolkit{ran: make(chan struct{})}
	h := New(Options{Toolkit: tk, Fetch: func(context.Context) *model.FetchResult { return &model.FetchResult{} }})
	if s := h.Snapshot().Toolkit; s == nil || len(s.Rollouts) != 1 {
		t.Fatalf("snapshot %+v", s)
	}
	if id, err := h.ToolkitRollout(ctx, "uf", "0.22.0"); err != nil || id != "uf@0.22.0" {
		t.Errorf("rollout %q %v", id, err)
	}
	for _, a := range []ToolkitAction{ToolkitCancel, ToolkitRetry, ToolkitDismiss, ToolkitCheck, ToolkitDrift} {
		if err := h.ToolkitControl(ctx, a, "uf@0.22.0"); err != nil {
			t.Error(err)
		}
	}
	if err := h.ToolkitFixDrift(ctx, "acme/app"); err != nil {
		t.Error(err)
	}
	if err := off.ToolkitFixDrift(ctx, "acme/app"); !errors.Is(err, ErrNoToolkit) {
		t.Errorf("fix without a toolkit: %v", err)
	}
	if err := h.ToolkitControl(ctx, "bogus", ""); err == nil {
		t.Error("bogus action accepted")
	}
	want := []string{"start uf 0.22.0", "cancel uf@0.22.0", "retry uf@0.22.0", "dismiss uf@0.22.0", "check", "drift", "fix acme/app"}
	if !slices.Equal(tk.ops, want) {
		t.Errorf("ops %v", tk.ops)
	}
	// The hub runs the coordinator when it owns dispatch (no dispatcher here).
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go h.Run(runCtx)
	select {
	case <-tk.ran:
	case <-time.After(5 * time.Second):
		t.Error("the hub didn't run the toolkit")
	}
}

func TestItemChoicesNamesAnyItem(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	ctx := t.Context()
	var looked []string
	h.opts.Lookup = func(_ context.Context, ref string) (model.Item, error) {
		looked = append(looked, ref)
		if ref == "acme/r#9" {
			return model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: 9, URL: "https://github.com/acme/r/issues/9"}, nil
		}
		return model.Item{}, errors.New("not found")
	}
	// In the refresh: found by ref, whatever the URL's form, no lookup.
	it, cs, _, err := h.ItemChoices(ctx, "https://github.com/acme/r/pull/1/files")
	if err != nil || it.URL != "u1" || len(cs) != 1 || cs[0].Task != dispatch.TaskRebase || len(looked) != 0 {
		t.Errorf("ItemChoices(refreshed) = %+v, %v, %v; looked %v", it, cs, err, looked)
	}
	// Outside it: looked up.
	it, cs, _, err = h.ItemChoices(ctx, "acme/r#9")
	if err != nil || it.Num != 9 || len(cs) != 1 || cs[0].Task != dispatch.TaskIssue {
		t.Errorf("ItemChoices(looked up) = %+v, %v, %v", it, cs, err)
	}
	if _, _, _, err := h.ItemChoices(ctx, "not a url"); err == nil {
		t.Error("ItemChoices of garbage succeeded")
	}
	// Dispatch takes the looked-up item's URL, and refuses a task that
	// doesn't fit its kind.
	if rec, err := h.Dispatch(ctx, dispatch.TaskIssue, "https://github.com/acme/r/issues/9"); err != nil || rec.Ref != "acme/r#9" {
		t.Errorf("Dispatch(looked up) = %+v, %v", rec, err)
	}
	if _, err := h.Dispatch(ctx, dispatch.TaskReview, "https://github.com/acme/r/issues/9"); err == nil || !strings.Contains(err.Error(), "an issue") {
		t.Errorf("Dispatch(review on an issue) = %v", err)
	}
	if _, err := h.Dispatch(ctx, dispatch.TaskIssue, "u1"); err == nil {
		t.Error("Dispatch(issue on a PR) succeeded")
	}
}

// A PR the refresh has only as a notification is read from GitHub, so a
// start by hand records the PR's real state (fullsend-ai/fullsend#9265:
// an empty start made an earlier approval look new, and the run was
// cancelled as moot).
func TestNamedLooksUpNotificationOnlyRows(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	url := "https://github.com/acme/r/pull/7"
	h.update(func(s *Snapshot) {
		s.Res.Items = append(s.Res.Items, model.Item{
			Kind: model.KindPR, Cats: model.CatNT, Repo: "acme/r", Num: 7, URL: url, Reasons: []string{"review requested"},
		})
	})
	var looked []string
	h.opts.Lookup = func(_ context.Context, ref string) (model.Item, error) {
		looked = append(looked, ref)
		return model.Item{Kind: model.KindPR, Cats: model.CatRQ, Repo: "acme/r", Num: 7, URL: url, HeadOID: "abc", OtherAppr: true}, nil
	}
	for _, name := range []string{"acme/r#7", url} {
		looked = nil
		it, err := h.named(t.Context(), name)
		if err != nil || it.HeadOID != "abc" || !it.OtherAppr || len(looked) != 1 {
			t.Errorf("named(%s) = %+v, %v; looked %v", name, it, err, looked)
		}
		if it.Cats&model.CatNT == 0 || !slices.Contains(it.Reasons, "review requested") {
			t.Errorf("named(%s) lost the notification: cats %v, reasons %v", name, it.Cats, it.Reasons)
		}
	}
	looked = nil
	if it, err := h.find(t.Context(), url); err != nil || it.HeadOID != "abc" || len(looked) != 1 {
		t.Errorf("find = %+v, %v; looked %v", it, err, looked)
	}
	// With no way to ask GitHub, the notification row is better than nothing.
	h.opts.Lookup = nil
	if it, err := h.named(t.Context(), "acme/r#7"); err != nil || it.Num != 7 || it.HeadOID != "" {
		t.Errorf("named without lookup = %+v, %v", it, err)
	}
}

// ExplainItem finds the item as ItemChoices does and hands the dispatcher
// the hub's runs and the review queue's rules, worked out with the
// refresh's login: acme/r#1 is someone else's PR nobody has acted on.
func TestExplainItem(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	h.Config().QueueWindowHours = 48
	h.update(func(s *Snapshot) {
		s.Res.Items[0].Author = "ella"
		s.Res.Items[0].CI = model.CIOK
		s.Res.Items[0].Merge = " "
		s.Res.Items[0].UpdatedAt = time.Now().Add(-time.Hour)
	})
	it, ex, err := h.ExplainItem(t.Context(), "acme/r#1")
	if err != nil || it.URL != "u1" || len(ex.Tasks) != 1 {
		t.Fatalf("ExplainItem = %+v, %+v, %v", it, ex, err)
	}
	var failed []string
	for _, r := range ex.Tasks[0].Rules {
		if !r.Met {
			failed = append(failed, r.Text)
		}
	}
	// Nobody has acted, so waiting_on isn't set in this item: only the
	// author rule fails, and the login was known.
	if want := []string{"Its author acted last, or it has new commits since your change request"}; !slices.Equal(failed, want) {
		t.Errorf("failed rules = %q, want %q", failed, want)
	}
	if !slices.Contains(d.Calls(), "Explain acme/r#1 runs=1") {
		t.Errorf("calls = %q", d.Calls())
	}
	if _, _, err := h.ExplainItem(t.Context(), "not a ref"); err == nil {
		t.Error("ExplainItem of garbage succeeded")
	}
}

// An epic piece needn't be assigned to you or mention you, so it may not
// be in the refresh: its row's menu, queue choices and enqueue look it up
// on GitHub (#114).
func TestRowCommandsFindItemsOutsideTheRefresh(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	ctx := t.Context()
	const piece = "https://github.com/acme/r/issues/1029"
	var looked []string
	h.opts.Lookup = func(_ context.Context, ref string) (model.Item, error) {
		looked = append(looked, ref)
		if ref == "acme/r#1029" {
			return model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: 1029, Title: "piece", URL: piece}, nil
		}
		return model.Item{}, errors.New("not found")
	}
	if cs, _, err := h.MenuChoices(ctx, piece); err != nil || len(cs) != 1 || cs[0].Target != "ws:acme/r#1029" {
		t.Errorf("MenuChoices(piece) = %v, %v", cs, err)
	}
	if ts, err := h.QueueChoices(ctx, piece); err != nil || len(ts) != 1 {
		t.Errorf("QueueChoices(piece) = %v, %v", ts, err)
	}
	if n, err := h.Enqueue(ctx, dispatch.TaskIssue, piece); err != nil || n != 1 || d.queue[0].Ref != "acme/r#1029" {
		t.Errorf("Enqueue(piece) = %d, %v; queue %+v", n, err, d.queue)
	}
	if want := []string{"acme/r#1029", "acme/r#1029", "acme/r#1029"}; !slices.Equal(looked, want) {
		t.Errorf("looked up %v, want %v", looked, want)
	}
	// A refreshed item is never looked up.
	if _, _, err := h.MenuChoices(ctx, "u1"); err != nil || len(looked) != 3 {
		t.Errorf("MenuChoices(u1) = %v; looked %v", err, looked)
	}
	// Neither in the refresh nor on GitHub: the lookup's error.
	if _, _, err := h.MenuChoices(ctx, "https://github.com/acme/r/issues/404"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("MenuChoices(missing) = %v", err)
	}
}

// When nothing can start, the hub passes on dispatch's reason (#114).
func TestChoicesSayWhyNothingCanStart(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	ctx := t.Context()
	h.opts.Lookup = func(_ context.Context, ref string) (model.Item, error) {
		return model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: busyNum, URL: "https://github.com/acme/r/issues/215"}, nil
	}
	if cs, why, err := h.MenuChoices(ctx, "https://github.com/acme/r/issues/215"); err != nil || len(cs) != 0 || why != busyWhy {
		t.Errorf("MenuChoices(busy) = %v, %q, %v", cs, why, err)
	}
	if _, cs, why, err := h.ItemChoices(ctx, "acme/r#215"); err != nil || len(cs) != 0 || why != busyWhy {
		t.Errorf("ItemChoices(busy) = %v, %q, %v", cs, why, err)
	}
	if _, why, _ := h.MenuChoices(ctx, "u1"); why != "" {
		t.Errorf("MenuChoices(u1) why = %q, want none", why)
	}
}

// A checkout action needs a fleet checkout of the last Workspaces read;
// its outcome comes back as a notice.
func TestCheckoutAction(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	h.update(func(s *Snapshot) {
		s.Workspaces = []dispatch.CheckoutHealth{
			{Machine: "lap1", Dir: "/w/acme@lap1/r"},
			{Machine: "lap1", Dir: "/w/other/r", Unmanaged: true},
		}
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, events := h.Subscribe(ctx)

	started, err := h.CheckoutAction(ctx, "lap1", "/w/acme@lap1/r", dispatch.CheckoutPull)
	if err != nil || started != "pull /w/acme@lap1/r" {
		t.Fatalf("CheckoutAction = %q, %v", started, err)
	}
	select {
	case e := <-events:
		if e.Kind != EventNotice || e.Text != "/w/acme@lap1/r: done" {
			t.Errorf("event = %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Error("no notice")
	}
	for _, c := range []struct{ machine, dir string }{
		{"lap1", "/w/other/r"},     // not the fleet's
		{"lap2", "/w/acme@lap1/r"}, // wrong machine
		{"lap1", "/w/nowhere"},     // not read
	} {
		if _, err := h.CheckoutAction(ctx, c.machine, c.dir, dispatch.CheckoutPull); err == nil {
			t.Errorf("%s:%s: started", c.machine, c.dir)
		}
	}
	if got := strings.Join(d.calls, ","); got != "CheckoutAction lap1 /w/acme@lap1/r pull" {
		t.Errorf("calls = %q", got)
	}
}

// A toolkit off for want of a manifest turns on once LateToolkit has one.
func TestLateToolkitTurnsOn(t *testing.T) {
	tk := &fakeToolkit{ran: make(chan struct{})}
	var ready bool
	h := New(Options{
		Fetch: func(context.Context) *model.FetchResult { return nil },
		LateToolkit: func(*config.Config) Toolkit {
			if !ready {
				return nil
			}
			return tk
		},
	})
	ctx := t.Context()
	if _, err := h.ToolkitRollout(ctx, "uf", "0.22.0"); !errors.Is(err, ErrNoToolkit) {
		t.Fatalf("before the manifest: %v, want ErrNoToolkit", err)
	}
	h.lateToolkit(ctx)
	if h.toolkit() != nil {
		t.Fatal("toolkit on without a manifest")
	}
	ready = true
	h.lateToolkit(ctx)
	select {
	case <-tk.ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the late toolkit never ran")
	}
	if _, err := h.ToolkitRollout(ctx, "uf", "0.22.0"); err != nil {
		t.Errorf("after: %v", err)
	}
	if h.Snapshot().Toolkit == nil {
		t.Error("snapshot has no toolkit")
	}
}

// PostComment finds the item by URL and hands it to the dispatcher; a
// refusal comes back as the error.
func TestPostComment(t *testing.T) {
	d := &fakeDisp{owner: true}
	h := withItems(t, d)
	ctx := t.Context()
	if ev, err := h.PostComment(ctx, "fs-review", "u1"); err != nil || ev.Ref != "acme/r#1" || ev.Text != "/fs-review" {
		t.Errorf("PostComment = %+v, %v", ev, err)
	}
	if _, err := h.PostComment(ctx, "fs-nope", "u1"); err == nil {
		t.Error("an unknown command posted")
	}
	if _, err := h.PostComment(ctx, "fs-review", "gone"); err == nil {
		t.Error("a comment on an item not in the refresh posted")
	}
	if got := strings.Join(d.Calls(), "\n"); !strings.Contains(got, "PostComment fs-review acme/r#1") || strings.Contains(got, "gone") {
		t.Errorf("calls:\n%s", got)
	}
	if _, cs, err := h.CommentChoices(ctx, "acme/r#1"); err != nil || len(cs) != 1 {
		t.Errorf("CommentChoices = %v, %v", cs, err)
	}
}

type fakeNudger struct {
	refs []string
	res  slacknotify.Result
	err  error
}

func (f *fakeNudger) Status(_ context.Context, ref string) (slacknotify.Status, error) {
	f.refs = append(f.refs, "status "+ref)
	return slacknotify.Status{Ref: ref}, f.err
}

func (f *fakeNudger) Nudge(_ context.Context, ref string) (slacknotify.Result, error) {
	f.refs = append(f.refs, "nudge "+ref)
	return f.res, f.err
}

func TestNudge(t *testing.T) {
	ctx := t.Context()
	off := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch})
	if off.Snapshot().Nudge {
		t.Error("no Nudger: off")
	}
	if _, err := off.Nudge(ctx, "o/r#7"); !errors.Is(err, slacknotify.ErrOff) {
		t.Errorf("off: %v", err)
	}

	n := &fakeNudger{res: slacknotify.Result{Ref: "o/r#7", State: slacknotify.Sent, Routes: []string{"webhook:x"}}}
	cfg := testCfg()
	cfg.SlackNotify = config.SlackNotifyConfig{Machine: "mini1"}
	h := New(Options{Config: cfg, Fetch: (&fakeFetcher{}).fetch, Nudger: func(c *config.Config) Nudger {
		if c.SlackNotify.Machine == "" {
			return nil
		}
		return n
	}})
	if !h.Snapshot().Nudge {
		t.Error("[slack_notify] set: on")
	}
	_, events := h.Subscribe(ctx)
	if _, err := h.NudgeStatus(ctx, "https://github.com/o/r/pull/7"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Nudge(ctx, "nonsense"); !errors.Is(err, model.ErrBadRef) {
		t.Errorf("bad ref: %v", err)
	}
	if r, err := h.Nudge(ctx, "o/r#7"); err != nil || r.State != slacknotify.Sent {
		t.Fatalf("Nudge = %+v, %v", r, err)
	}
	if got := strings.Join(n.refs, ","); got != "status o/r#7,nudge o/r#7" {
		t.Errorf("calls = %q", got)
	}
	select {
	case e := <-events:
		if e.Kind != EventNotice || e.Text != "nudged the maintainers about o/r#7 (webhook:x)" {
			t.Errorf("event = %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Error("no notice")
	}

	// A reload that turns it off says so in the snapshot.
	next := testCfg()
	h.ApplyConfig(next)
	if h.Snapshot().Nudge {
		t.Error("reloaded without [slack_notify]: off")
	}
}

package dispatch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

func TestReserveRefAndCheckout(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	m := d.localMachine()
	release, err := d.reserve(TaskFeedback, "acme/r#1", m, "/w/a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.reserve(TaskReview, "acme/r#1", m, "/w/b"); err == nil || !strings.Contains(err.Error(), "already being dispatched (feedback acme/r#1)") {
		t.Errorf("same PR, other checkout: %v", err)
	}
	if _, err := d.reserve(TaskReview, "acme/r#2", m, "/w/a"); err == nil || !strings.Contains(err.Error(), "checkout a") {
		t.Errorf("same checkout, other PR: %v", err)
	}
	other, err := d.reserve(TaskReview, "acme/r#2", Machine{Name: "lap1"}, "/w/a")
	if err != nil {
		t.Errorf("same path on another machine: %v", err)
	} else {
		other()
	}
	if !d.reserved("acme/r#1") {
		t.Error("reserved() missed the claim")
	}
	release()
	if d.reserved("acme/r#1") {
		t.Error("claim outlived release")
	}
	again, err := d.reserve(TaskReview, "acme/r#1", m, "/w/a")
	if err != nil {
		t.Fatalf("after release: %v", err)
	}
	again()
}

func TestOneOwnerPerStateDir(t *testing.T) {
	dir := t.TempDir()
	owner, err := New(Options{Root: t.TempDir(), StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	follower, err := New(Options{Root: t.TempDir(), StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := owner.Owner(); !ok {
		t.Fatal("first dispatcher does not own dispatch")
	}
	ok, pid := follower.Owner()
	if ok || pid == "" {
		t.Fatalf("second dispatcher: owner=%v pid=%q", ok, pid)
	}
	_, err = follower.Dispatch(context.Background(), TaskCI, model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 1}, false)
	if !errors.Is(err, errFollower) {
		t.Errorf("follower dispatch: %v", err)
	}

	// The follower sees what the owner records, and never writes state.
	owner.mu.Lock()
	owner.records = append(owner.records, Record{Task: TaskCI, Ref: "acme/r#1", StartedAt: time.Now()})
	_ = owner.saveStateLocked()
	owner.mu.Unlock()
	time.Sleep(10 * time.Millisecond) // distinct mtime on coarse filesystems
	if recs := follower.snapshot(); len(recs) != 1 {
		t.Fatalf("follower records = %d, want 1", len(recs))
	}
	follower.mu.Lock()
	follower.records = nil
	_ = follower.saveStateLocked()
	follower.mu.Unlock()
	if recs := owner.snapshot(); len(recs) != 1 {
		t.Fatalf("follower overwrote state: owner has %d records", len(recs))
	}

	// The follower takes over once the owner exits.
	owner.Close()
	if ok, _ := follower.Owner(); !ok {
		t.Fatal("follower did not take over")
	}
	if recs := follower.snapshot(); len(recs) != 1 {
		t.Errorf("new owner records = %d, want 1", len(recs))
	}
	follower.Close()
}

func TestAutoDispatchSingleFlight(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = map[string]config.TaskConfig{"rebase": {Command: "/uf.rebase-pr {num}", Auto: true}}
	d.opts.Machines = []Machine{{Name: "lap1", Enabled: true, Max: 1}}
	it := model.Item{Kind: model.KindPR, Merge: "⚠️", Repo: "acme/r", Num: 7, UpdatedAt: time.Now()}
	done := 0
	d.records = []Record{{Task: TaskRebase, Ref: it.Ref(), StartedAt: time.Now().Add(-time.Hour),
		Fingerprint: fingerprint(TaskRebase, it), ExitCode: &done}}
	d.autoMu.Lock()
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); got != nil {
		t.Errorf("overlapping pass ran: %v", got)
	}
	d.autoMu.Unlock()
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); len(got) != 1 {
		t.Errorf("pass after the first ended: %v", got)
	}
}

func TestStageOf(t *testing.T) {
	now := time.Now()
	tasks := map[string]config.TaskConfig{
		"rebase":   {Command: "/r {num}", Auto: true},
		"ci":       {Command: "/c {num}", Auto: true},
		"feedback": {Command: "/f {num}", Auto: true},
		"review":   {Command: "/v {num}", Auto: true},
	}
	am := config.AutoMergeConfig{Enabled: true, Orgs: []string{"acme"}}
	pr := func(mod func(*model.Item)) model.Item {
		it := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 1, UpdatedAt: now.Add(-time.Hour), Merge: " "}
		if mod != nil {
			mod(&it)
		}
		return it
	}
	run := func(task Task, it model.Item, status RunStatus, age time.Duration, sameState bool) Run {
		fp := "older"
		if sameState {
			fp = fingerprint(task, it)
		}
		return Run{Task: task, Ref: it.Ref(), Status: status, StartedAt: now.Add(-age), Fingerprint: fp}
	}
	conflictFailingQueued := pr(func(i *model.Item) {
		i.Merge, i.CI, i.Cats = "⚠️", model.CIFail, model.CatMy|model.CatQueue
		i.Thread = 1
	})
	answered := pr(func(i *model.Item) { i.Review, i.Cats = "❌", model.CatMy|model.CatQueue })
	askedPR := pr(func(i *model.Item) {
		i.Repo, i.Cats = "fullsend-ai/agents", model.CatQueue
		i.ReviewAsk = &model.ReviewAsk{By: "maint", Role: "maintain", At: now.Add(-time.Hour)}
	})
	cases := []struct {
		name string
		it   model.Item
		runs []Run
		want Stage
	}{
		{"nothing to do", pr(nil), nil, Stage{}},
		{"most urgent step only", conflictFailingQueued, nil, Stage{Kind: StageNext, Task: TaskRebase}},
		{"an agent on the PR holds it", conflictFailingQueued,
			[]Run{run(TaskReview, conflictFailingQueued, RunRunning, time.Minute, false)},
			Stage{Kind: StageRunning, Task: TaskReview}},
		{"a run not yet finished holds the PR", conflictFailingQueued,
			[]Run{run(TaskRebase, conflictFailingQueued, RunUnknown, time.Hour, true)},
			Stage{Kind: StageRunning, Task: TaskRebase}},
		{"a stuck step holds later ones", conflictFailingQueued,
			[]Run{run(TaskRebase, conflictFailingQueued, RunFailed, time.Hour, true)},
			Stage{Kind: StageNeedsYou, Task: TaskRebase, Reason: "last run failed"}},
		{"a run that handed a decision to a person says so", conflictFailingQueued,
			[]Run{func() Run {
				r := run(TaskRebase, conflictFailingQueued, RunFailed, time.Hour, true)
				r.HumanNeeded = true
				return r
			}()},
			Stage{Kind: StageNeedsYou, Task: TaskRebase, Reason: "a person must decide (see the agent's comment)"}},
		{"a finished run with no outcome stops the PR", conflictFailingQueued,
			[]Run{func() Run {
				r := run(TaskRebase, conflictFailingQueued, RunUnknown, time.Hour, true)
				end := now.Add(-time.Minute)
				r.FinishedAt = &end
				return r
			}()},
			Stage{Kind: StageNeedsYou, Task: TaskRebase, Reason: "last run unclear"}},
		{"a failed run on an older state retries", conflictFailingQueued,
			[]Run{run(TaskRebase, conflictFailingQueued, RunFailed, time.Hour, false)},
			Stage{Kind: StageNext, Task: TaskRebase}},
		{"cooldown", conflictFailingQueued,
			[]Run{run(TaskRebase, conflictFailingQueued, RunOK, time.Minute, false)},
			Stage{Kind: StageWait, Task: TaskRebase, Reason: "cooldown"}},
		{"rounds used up", answered,
			[]Run{run(TaskReview, answered, RunOK, 2*time.Hour, false), run(TaskReview, answered, RunOK, 3*time.Hour, false), run(TaskReview, answered, RunOK, 4*time.Hour, false)},
			Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: "3/3 rounds"}},
		// #335: a re-review missed its PR number and posted nothing. It
		// isn't a round, so two real reviews leave room for another.
		{"a review that posted nothing isn't a round", answered,
			[]Run{func() Run {
				r := run(TaskReview, answered, RunFailed, 2*time.Hour, false)
				r.Reason = noReviewReason
				return r
			}(), run(TaskReview, answered, RunOK, 3*time.Hour, false), run(TaskReview, answered, RunOK, 4*time.Hour, false)},
			Stage{Kind: StageNext, Task: TaskReview}},
		{"a review that posted nothing on this state still stops it", answered,
			[]Run{func() Run {
				r := run(TaskReview, answered, RunFailed, 2*time.Hour, true)
				r.Reason = noReviewReason
				return r
			}(), run(TaskReview, answered, RunOK, 3*time.Hour, false)},
			Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: "last run failed"}},
		{"a review someone asked for has no round limit", askedPR,
			[]Run{run(TaskReview, askedPR, RunOK, 2*time.Hour, false), run(TaskReview, askedPR, RunOK, 3*time.Hour, false), run(TaskReview, askedPR, RunOK, 4*time.Hour, false)},
			Stage{Kind: StageNext, Task: TaskReview}},
		{"answered changes-requested goes to review, not feedback", answered, nil,
			Stage{Kind: StageNext, Task: TaskReview}},
		{"reviewer acted after you: feedback first",
			pr(func(i *model.Item) { i.Review, i.WaitingOn, i.Cats = "❌", "me", model.CatMy|model.CatQueue }), nil,
			Stage{Kind: StageNext, Task: TaskFeedback}},
		{"auto-merge armed", pr(func(i *model.Item) { i.AutoMergeOn = true }), nil, Stage{Kind: StageMerge}},
		{"armed, waiting on required checks", pr(func(i *model.Item) {
			i.AutoMergeOn, i.MergeState, i.CI = true, "BLOCKED", model.CIPending
		}), nil, Stage{Kind: StageMerge}},
		{"armed but needs approval: waits", pr(func(i *model.Item) {
			i.AutoMergeOn, i.MergeState, i.ReviewDecision = true, "BLOCKED", "REVIEW_REQUIRED"
		}), nil, Stage{Kind: StageWait, Reason: "needs approval"}},
		{"armed, changes requested and answered: waits", pr(func(i *model.Item) {
			i.AutoMergeOn, i.MergeState, i.ReviewDecision, i.Review = true, "BLOCKED", "CHANGES_REQUESTED", "❌"
		}), nil, Stage{Kind: StageWait, Reason: "changes requested"}},
		{"armed, blocked otherwise: waits", pr(func(i *model.Item) {
			i.AutoMergeOn, i.MergeState, i.CI = true, "BLOCKED", model.CIOK
		}), nil, Stage{Kind: StageWait, Reason: "blocked by the branch rules"}},
		{"open bot threads: feedback", pr(func(i *model.Item) {
			i.AutoMergeOn, i.BotThread, i.BotThreadOpen = true, 3, 2
		}), nil, Stage{Kind: StageNext, Task: TaskFeedback}},
		{"bot threads all answered: merging", pr(func(i *model.Item) {
			i.AutoMergeOn, i.BotThread = true, 3
		}), nil, Stage{Kind: StageMerge}},
		{"bot asked for changes: feedback", pr(func(i *model.Item) {
			i.BotChanges = true
		}), nil, Stage{Kind: StageNext, Task: TaskFeedback}},
		{"chore with bot threads: no step", pr(func(i *model.Item) {
			i.Title, i.BotThreadOpen = "chore: tidy", 2
		}), nil, Stage{}},
		{"in the merge queue: nothing else starts", pr(func(i *model.Item) {
			i.InMergeQueue, i.QueuePosition, i.MergeQueue, i.Merge = true, 2, true, "⚠️"
		}), nil, Stage{Kind: StageMerge, Reason: "queued (position 2)"}},
		{"left the merge queue, nothing to fix: you", pr(func(i *model.Item) {
			i.MergeQueue, i.QueueLeft = true, "failed_checks"
		}), nil, Stage{Kind: StageNeedsYou, Reason: "left the merge queue: failed checks"}},
		{"left the merge queue with a conflict: rebase", pr(func(i *model.Item) {
			i.MergeQueue, i.QueueLeft, i.Merge = true, "merge_conflict", "⚠️"
		}), nil, Stage{Kind: StageNext, Task: TaskRebase}},
		{"chore: not automated", pr(func(i *model.Item) { i.Merge, i.Title = "⚠️", "chore: bump" }), nil, Stage{}},
	}
	for _, c := range cases {
		if got := stageOf(c.it, c.runs, tasks, am, nil, now); got != c.want {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}

	// A task that isn't automated is skipped, not held on.
	manualCI := map[string]config.TaskConfig{"ci": {Command: "/c {num}"}, "review": {Command: "/v {num}", Auto: true}}
	failingQueued := pr(func(i *model.Item) { i.CI, i.Cats = model.CIFail, model.CatMy|model.CatQueue })
	if got := stageOf(failingQueued, nil, manualCI, am, nil, now); got != (Stage{Kind: StageNext, Task: TaskReview}) {
		t.Errorf("manual ci: got %+v", got)
	}
}

func TestAutoMergeWaitsForPipeline(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	d.opts.Tasks = map[string]config.TaskConfig{"feedback": {Command: "/f {num}", Auto: true}}
	var calls int
	d.graphql = func(context.Context, string, map[string]any) error { calls++; return nil }
	it := model.Item{
		Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 3, NodeID: "N", HeadOID: "abc",
		AutoMergeAllowed: true, RequiredReviews: 1, Merge: " ", UpdatedAt: time.Now(),
	}
	it.ThreadOpen = 1
	if msgs := d.AutoMerge(context.Background(), []model.Item{it}); len(msgs) != 0 || calls != 0 {
		t.Fatalf("armed with feedback still due: msgs=%v calls=%d", msgs, calls)
	}
	it.ThreadOpen = 0
	if msgs := d.AutoMerge(context.Background(), []model.Item{it}); len(msgs) != 1 || calls != 1 {
		t.Errorf("feedback done: msgs=%v calls=%d", msgs, calls)
	}
}

// Feedback waits once every open thread's last comment is mine: a run that
// answered the review doesn't start another to answer its own replies.
func TestFeedbackSkipsAnsweredThreads(t *testing.T) {
	it := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 5, Review: "❌", Thread: 4, WaitingOn: "them"}
	if got := pipelineTasks(it, queueTasks()); len(got) != 0 {
		t.Errorf("answered: %v", got)
	}
	it.ThreadOpen = 1
	if got := pipelineTasks(it, queueTasks()); len(got) != 1 || got[0] != TaskFeedback {
		t.Errorf("one to answer: %v", got)
	}
	it.ThreadOpen, it.WaitingOn = 0, "me"
	if got := pipelineTasks(it, queueTasks()); len(got) != 1 || got[0] != TaskFeedback {
		t.Errorf("reviewer acted after me: %v", got)
	}
}

func TestSlotFree_CountsStartsAhead(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	m := Machine{Name: "lap1", Max: 2}
	running := Record{Ref: "acme/r#9", Machine: "lap1", PID: os.Getpid()}
	recs := []Record{running}

	var releases []func()
	for i, ref := range []string{"acme/r#1", "acme/r#2", "acme/r#3"} {
		release, err := d.reserve(TaskReview, ref, m, fmt.Sprintf("/w/%d", i))
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}

	// One running, none ahead: the first start gets the last slot.
	if err := slotFree(m, d.startsAhead("lap1", "acme/r#1"), recs, nil); err != nil {
		t.Errorf("first start: %v", err)
	}
	// The second counts the first, still in preflight.
	err := slotFree(m, d.startsAhead("lap1", "acme/r#2"), recs, nil)
	if err == nil || err.Error() != "max_concurrent reached on lap1 (1 agents running, 1 starting, 2 slots)" {
		t.Errorf("second start = %v", err)
	}

	// The first is on record before its claim goes: counted once, as running.
	recs = append(recs, Record{Ref: "acme/r#1", Machine: "lap1", PID: os.Getpid()})
	err = slotFree(m, d.startsAhead("lap1", "acme/r#2"), recs, nil)
	if err == nil || err.Error() != "max_concurrent reached on lap1 (2 agents running)" {
		t.Errorf("second start, first on record = %v", err)
	}

	// The first's claim goes and the other run ends: the second fits.
	releases[0]()
	recs = recs[1:]
	if err := slotFree(m, d.startsAhead("lap1", "acme/r#2"), recs, nil); err != nil {
		t.Errorf("second start after a slot freed: %v", err)
	}
	// Another machine's starts never count here.
	if err := slotFree(Machine{Name: "lap2", Max: 1}, d.startsAhead("lap2", "acme/r#3"), nil, nil); err != nil {
		t.Errorf("start on another machine: %v", err)
	}
	releases[1]()
	releases[2]()
	if len(d.starting) != 0 {
		t.Errorf("starts outlived release: %v", d.starting)
	}
}

func TestSlotFree_RacingStartsTakeOneSlot(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	m := Machine{Name: "lap1", Max: 1}
	const n = 8
	var reserved, checked, done sync.WaitGroup
	reserved.Add(n)
	checked.Add(n)
	var mu sync.Mutex
	var took []string
	refused := map[string]int{}
	errs := make([]error, n)
	for i := range n {
		done.Go(func() {
			ref := fmt.Sprintf("acme/r#%d", i)
			release, err := d.reserve(TaskReview, ref, m, fmt.Sprintf("/w/%d", i))
			reserved.Done()
			if err != nil {
				errs[i] = err
				checked.Done()
				return
			}
			// Every start is in preflight at once, as when the hub tries a
			// batch of starts by hand together, and none is on record yet:
			// each holds its claim until all have checked.
			reserved.Wait()
			err = slotFree(m, d.startsAhead("lap1", ref), nil, nil)
			mu.Lock()
			if err == nil {
				took = append(took, ref)
			} else {
				refused[err.Error()]++
			}
			mu.Unlock()
			checked.Done()
			checked.Wait()
			release()
		})
	}
	done.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("reserve %d: %v", i, err)
		}
	}
	if len(took) != 1 {
		t.Errorf("%d starts took the one slot: %v", len(took), took)
	}
	// Each of the others counts exactly the starts that reserved before it.
	want := map[string]int{}
	for ahead := 1; ahead < n; ahead++ {
		want[fmt.Sprintf("max_concurrent reached on lap1 (0 agents running, %d starting, 1 slots)", ahead)] = 1
	}
	if !maps.Equal(refused, want) {
		t.Errorf("refusals = %v, want %v", refused, want)
	}
}

// A start releases its claim once it is on record, but herdr may not list
// its agent yet (#463). It holds its slot meanwhile, for registerGrace.
func TestSlotFree_CountsRegisteringAgents(t *testing.T) {
	for _, mode := range []string{"", modeTUI} {
		t.Run("mode="+mode, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			m := Machine{Name: "lap1", Max: 1}
			release, err := d.reserve(TaskReview, "acme/r#1", m, "/w/1")
			if err != nil {
				t.Fatal(err)
			}
			rec := Record{Ref: "acme/r#1", Machine: "lap1", Runner: "herdr", Mode: mode, PaneID: "w1:p1", StartedAt: time.Now()}
			release()

			check := func() error {
				return slotFree(m, d.startsAhead("lap1", "acme/r#2"), []Record{rec}, nil)
			}
			if err := check(); err == nil || err.Error() != "max_concurrent reached on lap1 (1 agents running)" {
				t.Errorf("agent not listed yet: %v", err)
			}
			rec.StartedAt = time.Now().Add(-registerGrace - time.Second)
			if err := check(); err != nil {
				t.Errorf("agent still not listed after registerGrace: %v", err)
			}
			rec.StartedAt = time.Now()
			rec.FinishedAt = &rec.StartedAt
			if err := check(); err != nil {
				t.Errorf("run already finished: %v", err)
			}
		})
	}
}

// The slot check guards dispatches only when dispatchCore wires it in
// after its own reserve. This drives the production path, so deleting
// that call, or moving it above the reserve, stops counting the start
// ahead and the refusal this asserts stops happening.
func TestDispatchIn_RefusesWhenStartsFillSlots(t *testing.T) {
	_, work := setupClone(t)
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = map[string]config.TaskConfig{"rebase": {Command: "/uf.rebase-pr {num}"}}
	// One agent live on the hub — the local runner is live while the pid
	// runs — and one start reserved but not yet on record.
	d.records = []Record{{Ref: "acme/r#9", Dir: "/w/run", PID: os.Getpid()}}
	release, err := d.reserve(TaskRebase, "acme/r#8", testLocalMachine, "/w/start")
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 150, HeadBranch: "pr-head"}
	co := ghws.Checkout{Dir: work, Workspace: "acme@luna", Repo: "acme/r", Instance: true}
	_, err = d.DispatchIn(context.Background(), TaskRebase, it, testLocalMachine, co, false)
	if err == nil || err.Error() != "max_concurrent reached on hub (1 agents running, 1 starting, 2 slots)" {
		t.Fatalf("err = %v, want the starting-count refusal", err)
	}
}

// Listing herdr's agents takes seconds. A start that goes on record and
// releases its claim meanwhile must still count: dispatchCore reads the
// records after that call, not before.
func TestDispatchIn_CountsStartRecordedDuringAgentList(t *testing.T) {
	_, work := setupClone(t)
	d := newTestDispatcher(t, "refuse")
	d.opts.Runner = "herdr"
	d.opts.Tasks = map[string]config.TaskConfig{"rebase": {Command: "/uf.rebase-pr {num}"}}
	m := testLocalMachine
	m.Max = 1
	release, err := d.reserve(TaskRebase, "acme/r#8", m, "/w/start")
	if err != nil {
		t.Fatal(err)
	}

	// This herdr says it was asked, then answers once told to.
	dir := t.TempDir()
	asked, answer := filepath.Join(dir, "asked"), filepath.Join(dir, "answer")
	script := "#!/bin/sh\ntouch '" + asked + "'\ni=0; while [ ! -e '" + answer + "' ] && [ $i -lt 500 ]; do i=$((i+1)); sleep 0.02; done\n" +
		`echo '{"id":"1","result":{"agents":[]}}'` + "\n"
	fakeHerdr(t)
	if err := os.WriteFile(herdrBinary(), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	var other sync.WaitGroup
	other.Go(func() {
		for range 500 {
			if _, err := os.Stat(asked); err == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		d.mu.Lock()
		d.records = append(d.records, Record{Ref: "acme/r#8", Dir: "/w/start", Runner: "herdr", PaneID: "w1:p1", StartedAt: time.Now()})
		d.mu.Unlock()
		release()
		if err := os.WriteFile(answer, nil, 0o644); err != nil {
			t.Error(err)
		}
	})

	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 150, HeadBranch: "pr-head"}
	co := ghws.Checkout{Dir: work, Workspace: "acme@luna", Repo: "acme/r", Instance: true}
	_, err = d.DispatchIn(context.Background(), TaskRebase, it, m, co, false)
	other.Wait()
	if err == nil || err.Error() != "max_concurrent reached on hub (1 agents running)" {
		t.Fatalf("err = %v, want the slot refusal", err)
	}
}

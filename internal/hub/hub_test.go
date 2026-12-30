package hub

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/notify"
	"github.com/jflowers/gh-hud/internal/releases"
)

// waitFor polls cond until it holds or the test times out.
// autoBusy reports whether an auto pass is running.
func (h *Hub) autoBusy() bool {
	h.autoMu.Lock()
	defer h.autoMu.Unlock()
	return h.autoRunning
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

type fakeFetcher struct {
	calls atomic.Int32
	gate  chan struct{} // when set, each fetch waits for a receive
	res   func(n int32) *model.FetchResult
}

func (f *fakeFetcher) fetch(ctx context.Context) *model.FetchResult {
	n := f.calls.Add(1)
	if f.gate != nil {
		select {
		case <-f.gate:
		case <-ctx.Done():
		}
	}
	if f.res != nil {
		return f.res(n)
	}
	return &model.FetchResult{User: "me", Items: []model.Item{{Kind: model.KindPR, Repo: "acme/r", Num: 1, URL: "u1"}}}
}

type fakeDisp struct {
	mu          sync.Mutex
	owner       bool
	sessions    []dispatch.Session
	sessionsErr error
	runs        []dispatch.Run
	history     []dispatch.CheckoutEvent
	runnersDown []dispatch.RunnerDown
	cases       []dispatch.Case            // what Cases() serves (the train's open cases)
	supWaits    []dispatch.Case            // what SupervisorWaits serves (a Claude failure's item waits)
	openWindows []dispatch.ObjectionWindow // what OpenObjectionWindows serves (specs/259's open holds)
	paused      bool                       // what DelegationPaused serves (specs/259's brake)
	snoozes     []time.Duration            // the durations SnoozeRelease was handed
	autoMerges  int
	autoDispat  int
	autoGate    chan struct{}
	autoMsgs    []string
	diagRecs    int                  // RecordRefreshDiagnostics calls
	diagErrs    []model.SectionError // what the last call carried
	diagCuts    []model.SectionCut
	obsCalls    int          // ObserveDecisionOutcomes calls
	obsItems    []model.Item // what the last call carried
	obsAt       []time.Time  // the clock each call was handed
	obsMsgs     []string     // what the calls answer
	obsErr      error        // what the calls answer instead, as a failure
	evalCalls   int          // EvaluateObjectionWindows calls
	evalMsgs    []string     // what the calls answer
	wsReads     int
	upkeeps     int
	settles     int      // SettleTrial calls
	calls       []string // commands, as "Dispatch ci acme/r#1"
	queue       []dispatch.QueueEntry
	opts        []dispatch.Options       // SetOptions calls
	restart     []string                 // what SetOptions returns
	decisions   dispatch.DecisionLogPage // what ListDecisions serves (the settled history)
}

func (d *fakeDisp) SetOptions(o dispatch.Options) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.opts = append(d.opts, o)
	return d.restart
}

func (d *fakeDisp) Sessions(context.Context) ([]dispatch.Session, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sessions, d.sessionsErr
}

func (d *fakeDisp) Runs(context.Context) []dispatch.Run {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.runs
}

func (d *fakeDisp) MachineUsage(context.Context) []dispatch.MachineUsage { return nil }

func (d *fakeDisp) Owner() (bool, string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.owner, "4242"
}

func (d *fakeDisp) Workspaces(context.Context) []dispatch.CheckoutHealth {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.wsReads++
	return []dispatch.CheckoutHealth{{}}
}

func (d *fakeDisp) StartUpkeep([]dispatch.CheckoutHealth) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.upkeeps++
}

func (d *fakeDisp) AutoMerge(context.Context, []model.Item) []string {
	d.mu.Lock()
	d.autoMerges++
	gate := d.autoGate
	d.mu.Unlock()
	if gate != nil {
		<-gate
	}
	return nil
}

func (d *fakeDisp) RecordRefreshDiagnostics(errs []model.SectionError, cutShort []model.SectionCut) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.diagRecs++
	d.diagErrs = errs
	d.diagCuts = cutShort
}

func (d *fakeDisp) ObserveDecisionOutcomes(items []model.Item, now time.Time) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.obsCalls++
	d.obsItems = items
	d.obsAt = append(d.obsAt, now)
	return d.obsMsgs, d.obsErr
}

func (d *fakeDisp) EvaluateObjectionWindows() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.evalCalls++
	return d.evalMsgs
}

func (d *fakeDisp) AutoDispatch(context.Context, []model.Item) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.autoDispat++
	return d.autoMsgs
}

// Stage says "running" for any item with a run on its ref.
func (d *fakeDisp) Stage(it model.Item, runs []dispatch.Run) dispatch.Stage {
	for _, r := range runs {
		if r.Ref == it.Ref() {
			return dispatch.Stage{Kind: dispatch.StageRunning}
		}
	}
	return dispatch.Stage{}
}

func (d *fakeDisp) get(f func(d *fakeDisp) int) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return f(d)
}

// observed reports what ObserveDecisionOutcomes was handed, under the
// lock the recording takes.
func (d *fakeDisp) observed() (calls int, items []model.Item, at []time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.obsCalls, d.obsItems, d.obsAt
}

type fakeFleet struct {
	runs   atomic.Int32
	paused atomic.Bool
	mu     sync.Mutex
	ops    []string
}

func (f *fakeFleet) Snapshot() fleet.Snapshot { return fleet.Snapshot{Paused: f.paused.Load()} }
func (f *fakeFleet) Run(ctx context.Context) {
	f.runs.Add(1)
	<-ctx.Done()
}
func (f *fakeFleet) SetPaused(p bool) { f.paused.Store(p); f.op("pause") }
func (f *fakeFleet) ApplyNow()        { f.op("apply") }
func (f *fakeFleet) SkipWait()        { f.op("skip") }
func (f *fakeFleet) Retry()           { f.op("retry") }
func (f *fakeFleet) RetryHeld()       { f.op("retry-held") }
func (f *fakeFleet) StartDeweyReindex(machine string, force bool) (fleet.PassStart, error) {
	if force {
		machine = "-force " + machine
	}
	f.op("dewey " + machine)
	return fleet.PassStart{Started: []string{machine}}, nil
}
func (f *fakeFleet) CancelDeweyReindex(machine string) ([]string, error) {
	f.op("dewey cancel " + machine)
	return []string{machine}, nil
}
func (f *fakeFleet) op(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ops = append(f.ops, s)
}

func testCfg() *config.Config {
	return &config.Config{RefreshSecs: 3600, Notify: true, BlockedNotifySecs: 600}
}

func start(t *testing.T, opts Options) (*Hub, context.CancelFunc) {
	t.Helper()
	if opts.Config == nil {
		opts.Config = testCfg()
	}
	if opts.PublishEvery == 0 {
		opts.PublishEvery = time.Hour // tests publish through updates
	}
	h := New(opts)
	ctx, cancel := context.WithCancel(context.Background())
	go h.Run(ctx)
	t.Cleanup(cancel)
	return h, cancel
}

func TestFetchesAtStartAndOnRefresh(t *testing.T) {
	f := &fakeFetcher{}
	h, _ := start(t, Options{Fetch: f.fetch})
	waitFor(t, "first fetch", func() bool { return h.Snapshot().Res != nil })
	s := h.Snapshot()
	if s.Fetching || s.FetchedAt.IsZero() || s.Res.User != "me" {
		t.Errorf("after fetch: Fetching=%v FetchedAt=%v User=%q", s.Fetching, s.FetchedAt, s.Res.User)
	}
	if s.Dispatch || s.Stages != nil {
		t.Errorf("no dispatcher, yet Dispatch=%v Stages=%v", s.Dispatch, s.Stages)
	}
	_ = h.Refresh(context.Background())
	waitFor(t, "refresh fetch", func() bool { return f.calls.Load() == 2 })
}

func TestRefreshesDuringAFetchCoalesce(t *testing.T) {
	f := &fakeFetcher{gate: make(chan struct{})}
	h, _ := start(t, Options{Fetch: f.fetch})
	waitFor(t, "fetch in flight", func() bool { return h.Snapshot().Fetching })
	for range 5 {
		_ = h.Refresh(context.Background())
	}
	f.gate <- struct{}{} // finish the first fetch
	f.gate <- struct{}{} // and the one rerun the five refreshes asked for
	waitFor(t, "rerun done", func() bool { return f.calls.Load() == 2 && !h.Snapshot().Fetching })
	time.Sleep(50 * time.Millisecond)
	if n := f.calls.Load(); n != 2 {
		t.Errorf("fetches = %d, want 2 (five refreshes collapse into one)", n)
	}
}

func TestFetchErrFromUserSection(t *testing.T) {
	f := &fakeFetcher{res: func(int32) *model.FetchResult {
		return &model.FetchResult{Errors: []model.SectionError{{Section: "user", Err: errors.New("gh: not logged in")}}}
	}}
	h, _ := start(t, Options{Fetch: f.fetch})
	waitFor(t, "fetch", func() bool { return h.Snapshot().Res != nil })
	if got := h.Snapshot().FetchErr; got != "gh: not logged in" {
		t.Errorf("FetchErr = %q", got)
	}
}

func TestAutoPassOncePerFetchAndNotices(t *testing.T) {
	f := &fakeFetcher{}
	d := &fakeDisp{owner: true, autoMsgs: []string{"dispatched ci acme/r#1", "merged acme/r#2"}}
	h, _ := start(t, Options{Fetch: f.fetch, Dispatcher: d})
	_, events := h.Subscribe(t.Context())
	// Let the first pass finish: a fetch landing mid-pass skips its pass.
	waitFor(t, "first auto pass", func() bool { return d.get(func(d *fakeDisp) int { return d.autoDispat }) == 1 && !h.autoBusy() })
	_ = h.Refresh(context.Background())
	waitFor(t, "two auto passes", func() bool { return d.get(func(d *fakeDisp) int { return d.autoDispat }) == 2 })
	select {
	case e := <-events:
		if e.Kind != EventNotice || e.Text != "dispatched ci acme/r#1 · merged acme/r#2" {
			t.Errorf("event = %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notice event")
	}
}

// Every auto pass offers the ripwire trial's landing pass its turn (the
// dispatcher paces it).
func TestAutoPassSettlesTrial(t *testing.T) {
	f := &fakeFetcher{}
	d := &fakeDisp{owner: true}
	h, _ := start(t, Options{Fetch: f.fetch, Dispatcher: d})
	waitFor(t, "first settle", func() bool { return d.get(func(d *fakeDisp) int { return d.settles }) == 1 && !h.autoBusy() })
	_ = h.Refresh(context.Background())
	waitFor(t, "second settle", func() bool { return d.get(func(d *fakeDisp) int { return d.settles }) == 2 })
}

func TestAutoPassSkippedWithoutUser(t *testing.T) {
	f := &fakeFetcher{res: func(int32) *model.FetchResult { return &model.FetchResult{} }}
	d := &fakeDisp{owner: true}
	h, _ := start(t, Options{Fetch: f.fetch, Dispatcher: d})
	waitFor(t, "fetch", func() bool { return h.Snapshot().Res != nil })
	time.Sleep(50 * time.Millisecond)
	if n := d.get(func(d *fakeDisp) int { return d.autoMerges }); n != 0 {
		t.Errorf("auto passes = %d without a user, want 0", n)
	}
}

func TestAutoPassSkipsWhileOneRuns(t *testing.T) {
	f := &fakeFetcher{}
	d := &fakeDisp{owner: true, autoGate: make(chan struct{})}
	h, _ := start(t, Options{Fetch: f.fetch, Dispatcher: d})
	waitFor(t, "first pass running", func() bool { return d.get(func(d *fakeDisp) int { return d.autoMerges }) == 1 })
	_ = h.Refresh(context.Background())
	waitFor(t, "second fetch", func() bool { return f.calls.Load() == 2 })
	time.Sleep(50 * time.Millisecond)
	close(d.autoGate)
	waitFor(t, "first pass done", func() bool { return d.get(func(d *fakeDisp) int { return d.autoDispat }) == 1 })
	if n := d.get(func(d *fakeDisp) int { return d.autoMerges }); n != 1 {
		t.Errorf("auto passes = %d, want 1 (the second fetch's pass is skipped)", n)
	}
}

// approvedPR is one of my PRs in acme/r, approved and green — the shape the
// dispatch package's queue tests build with their trainPR, restated here
// because that helper lives in their test files. No auto task has anything
// to do on it, so a queued entry for it is a pass's only business.
func approvedPR(num int) model.Item {
	return model.Item{
		Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: num, Merge: " ",
		CI: model.CIOK, ReviewDecision: "APPROVED", RequiredReviews: 1,
		NodeID: "N" + strings.Repeat("x", num), HeadOID: "h" + strings.Repeat("x", num),
		CreatedAt: time.Date(2026, 11, 1, 0, 0, num, 0, time.UTC),
	}
}

// TestQueuedMissing_EndToEnd runs the whole chain across the hub/dispatcher
// seam (task 4.3, FR-003/FR-004/FR-005): a real dispatcher behind the hub,
// one fetch whose assigned-prs section failed, and a queued review that
// fetch didn't carry. The pass after that fetch logs exactly one missing
// line carrying that failure as its cause — the fetch's Errors reaching the
// pass through RecordRefreshDiagnostics, end to end — the next two passes
// without the item add nothing, and the pass that carries the item again
// logs exactly one back-in line. The hub itself logs exactly one
// line for the failed fetch and one when the section recovers; no line
// repeats.
func TestQueuedMissing_EndToEnd(t *testing.T) {
	// A real dispatcher, as in production: fresh state dirs, so this one
	// owns dispatch; the review task configured; an empty local index, so
	// the back-in pass's start finds no checkout and the entry stays
	// queued — its refusal is a notice, not a log line. The dispatcher's
	// log destination is the test's own logLines capture, injected
	// through dispatch.Options.Logf: no process-wide standard logger to
	// swap and restore, and nothing another test can leak.
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dispLog := &logLines{}
	d, err := dispatch.New(dispatch.Options{
		Root:       t.TempDir(),
		StateDir:   t.TempDir(),
		Tasks:      map[string]config.TaskConfig{"review": {Command: "/v {num}", Auto: true}},
		LocalIndex: ix,
		Logf:       dispLog.logf,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	queued, other := approvedPR(1), approvedPR(2)
	absent := []model.Item{other}
	present := []model.Item{other, queued}
	if err := d.Enqueue(dispatch.TaskReview, queued); err != nil {
		t.Fatal(err)
	}

	// Fetch 1 is incomplete and misses the queued PR; fetches 2 and 3 are
	// clean but still miss it; fetch 4 carries it. None carries a User, so
	// fetch spawns no pass of its own: the test drives each pass right
	// after its fetch, the way the hub would, and the two stay one
	// synchronous step.
	f := &fakeFetcher{res: func(n int32) *model.FetchResult {
		switch n {
		case 1:
			return &model.FetchResult{
				Errors: []model.SectionError{{Section: "assigned-prs", Err: errors.New("rate limited")}},
				Items:  absent,
			}
		case 2, 3:
			return &model.FetchResult{Items: absent}
		default:
			return &model.FetchResult{Items: present}
		}
	}}
	h, hubLog := fetchHub(t, f, d)
	ctx := t.Context()

	// Fetch 1 and its pass: one hub line for the failed section, one
	// missing line with that failure as its cause.
	h.fetch(ctx)
	h.autoPass(ctx, absent)
	hubWant := []string{`refresh section "assigned-prs" failed: rate limited`}
	if got := hubLog.logged(); !slices.Equal(got, hubWant) {
		t.Fatalf("hub log after the failed fetch = %q, want %q", got, hubWant)
	}
	missing := "queued review acme/r#1 missing: not in the latest refresh (refresh: assigned-prs failed)"
	if got := dispLog.logged(); !slices.Equal(got, []string{missing}) {
		t.Fatalf("first pass logged %q, want exactly one line %q", got, missing)
	}

	// Fetches 2 and 3 with their passes: the entry is still missing, but
	// the edge has fired — the dispatcher's log still holds exactly the one
	// line from the first pass. The hub says once that the section
	// recovered.
	hubWant = append(hubWant, `refresh section "assigned-prs" no longer failing`)
	for range 2 {
		h.fetch(ctx)
		h.autoPass(ctx, absent)
	}
	if got := hubLog.logged(); !slices.Equal(got, hubWant) {
		t.Errorf("hub log after the clean fetches = %q, want %q", got, hubWant)
	}
	if got := dispLog.logged(); !slices.Equal(got, []string{missing}) {
		t.Errorf("dispatcher log after the quiet passes = %q, want it still %q", got, missing)
	}

	// Fetch 4 and its pass: the queued PR is back — one back-in line, and
	// the hub log gains nothing.
	h.fetch(ctx)
	h.autoPass(ctx, present)
	if got := hubLog.logged(); !slices.Equal(got, hubWant) {
		t.Errorf("hub log at the end = %q, want it still %q", got, hubWant)
	}
	backIn := "queued review acme/r#1 back in refresh"
	if got := dispLog.logged(); !slices.Equal(got, []string{missing, backIn}) {
		t.Fatalf("dispatcher log at the end = %q, want %q", got, []string{missing, backIn})
	}
	// The back-in pass tried the start and found no checkout, so the entry
	// is still the one queued review, waiting for its turn.
	q := d.Queue()
	if len(q) != 1 || q[0].Task != dispatch.TaskReview || q[0].Ref != "acme/r#1" {
		t.Errorf("queue after the back-in pass = %+v, want the one queued review acme/r#1", q)
	}
}

func TestAgentsAlertOnlyWhenOwner(t *testing.T) {
	for _, owner := range []bool{true, false} {
		var mu sync.Mutex
		var got []string
		n := notify.Func(func(_, body string) { mu.Lock(); got = append(got, body); mu.Unlock() })
		d := &fakeDisp{owner: owner, runs: []dispatch.Run{{ID: "a", Status: dispatch.RunRunning}}}
		f := &fakeFetcher{}
		h, _ := start(t, Options{Fetch: f.fetch, Dispatcher: d, Notifier: n})
		waitFor(t, "agents seed", func() bool { return !h.Snapshot().AgentsAt.IsZero() })

		d.mu.Lock()
		d.runs = []dispatch.Run{{ID: "a", Task: dispatch.TaskCI, Ref: "acme/r#1", Workspace: "r", Status: dispatch.RunOK}}
		d.mu.Unlock()
		alerts := func() int { mu.Lock(); defer mu.Unlock(); return len(got) }
		at := h.Snapshot().AgentsAt
		_ = h.RefreshAgents(context.Background())
		waitFor(t, "agents refresh", func() bool { return h.Snapshot().AgentsAt.After(at) })

		if owner {
			// The alert is posted just after the snapshot updates.
			waitFor(t, "owner alert", func() bool { return alerts() == 1 })
		} else {
			time.Sleep(50 * time.Millisecond)
		}
		s := h.Snapshot()
		if owner && (alerts() != 1 || s.Follower != "") {
			t.Errorf("owner: alerts=%d follower=%q, want 1 and \"\"", alerts(), s.Follower)
		}
		if !owner && (alerts() != 0 || s.Follower != "4242") {
			t.Errorf("follower: alerts=%d follower=%q, want 0 and 4242", alerts(), s.Follower)
		}
	}
}

// A run that ends has changed its PR, so the owner fetches now rather
// than at the next refresh; a follower, a run still going, and runs that
// had ended before the hub started don't.
func TestRunEndingFetchesNow(t *testing.T) {
	for _, owner := range []bool{true, false} {
		d := &fakeDisp{owner: owner, runs: []dispatch.Run{
			{ID: "old", Status: dispatch.RunOK},
			{ID: "a", Status: dispatch.RunRunning},
		}}
		f := &fakeFetcher{}
		h, _ := start(t, Options{Fetch: f.fetch, Dispatcher: d})
		waitFor(t, "agents seed", func() bool { return !h.Snapshot().AgentsAt.IsZero() })
		waitFor(t, "first fetch", func() bool { return h.Snapshot().Res != nil })
		time.Sleep(50 * time.Millisecond)
		base := f.calls.Load()

		// Still running: no fetch.
		at := h.Snapshot().AgentsAt
		_ = h.RefreshAgents(context.Background())
		waitFor(t, "agents refresh", func() bool { return h.Snapshot().AgentsAt.After(at) })
		time.Sleep(50 * time.Millisecond)
		if n := f.calls.Load(); n != base {
			t.Errorf("owner=%v: fetches = %d with no run ended, want %d", owner, n, base)
		}

		d.mu.Lock()
		d.runs = []dispatch.Run{{ID: "old", Status: dispatch.RunOK}, {ID: "a", Status: dispatch.RunOK}}
		d.mu.Unlock()
		at = h.Snapshot().AgentsAt
		_ = h.RefreshAgents(context.Background())
		waitFor(t, "agents refresh", func() bool { return h.Snapshot().AgentsAt.After(at) })
		if owner {
			waitFor(t, "fetch after the run ended", func() bool { return f.calls.Load() > base })
		} else {
			time.Sleep(50 * time.Millisecond)
			if n := f.calls.Load(); n != base {
				t.Errorf("follower: fetches = %d after a run ended, want %d", n, base)
			}
		}
	}
}

func TestAgentsErrorKeepsLastData(t *testing.T) {
	d := &fakeDisp{owner: true, sessions: []dispatch.Session{{ID: "s1"}}}
	h, _ := start(t, Options{Fetch: (&fakeFetcher{}).fetch, Dispatcher: d})
	waitFor(t, "agents", func() bool { return len(h.Snapshot().Sessions) == 1 })
	d.mu.Lock()
	d.sessions, d.sessionsErr = nil, errors.New("herdr down")
	d.mu.Unlock()
	_ = h.RefreshAgents(context.Background())
	time.Sleep(100 * time.Millisecond)
	if n := len(h.Snapshot().Sessions); n != 1 {
		t.Errorf("sessions = %d after a failed scan, want the previous 1", n)
	}
}

func TestStagesFollowRuns(t *testing.T) {
	d := &fakeDisp{owner: true}
	h, _ := start(t, Options{Fetch: (&fakeFetcher{}).fetch, Dispatcher: d})
	waitFor(t, "stages", func() bool { return h.Snapshot().Stages != nil })
	if st := h.Snapshot().Stages["u1"]; st.Kind != dispatch.StageNone {
		t.Errorf("stage before any run = %q", st.Kind)
	}
	d.mu.Lock()
	d.runs = []dispatch.Run{{ID: "r", Ref: "acme/r#1", Status: dispatch.RunRunning}}
	d.mu.Unlock()
	_ = h.RefreshAgents(context.Background())
	waitFor(t, "running stage", func() bool { return h.Snapshot().Stages["u1"].Kind == dispatch.StageRunning })
}

// escalatedCase is US1's case (#322): escalated, decided, and carrying
// two executable actions beside the options that say the same thing in
// prose (FR-004) — the shape a surface needs to offer a tap.
func escalatedCase() dispatch.Case {
	return dispatch.Case{
		ID:        "shared_failure|acme/r|ci",
		Kind:      dispatch.CaseSharedFailure,
		Repo:      "acme/r",
		Check:     "ci",
		CaseFacts: dispatch.CaseFacts{PRs: []int{1, 2}},
		Decision: &dispatch.Decision{
			Case:    "shared_failure|acme/r|ci",
			Kind:    dispatch.DecideEscalate,
			Summary: "ci fails the same way on main and both PRs",
			Options: []string{"Re-run ci run 42", "Post /ok-to-test on #1"},
			Actions: []dispatch.CaseAction{
				{Kind: dispatch.CaseActionRerunWorkflow, Label: "Re-run ci (linux)", Repo: "acme/r", RunID: 42, Check: "ci"},
				{Kind: dispatch.CaseActionPostComment, Label: "Post /ok-to-test", Repo: "acme/r", PRNumbers: []int64{1}, Comment: "/ok-to-test"},
			},
			By: "hud-supervisor",
		},
	}
}

// TestSnapshotCasesCarryDecisionActions (#322, T017): a publish folds the
// dispatcher's cases into the snapshot whole — the decision's summary and
// options, and the executable actions it pairs them with — which is what
// GetSnapshot hands its callers; nothing between Cases() and the wire
// drops them.
func TestSnapshotCasesCarryDecisionActions(t *testing.T) {
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Dispatcher: &fakeDisp{owner: true, cases: []dispatch.Case{escalatedCase()}}})
	h.publish()
	cases := h.Snapshot().Cases
	if len(cases) != 1 {
		t.Fatalf("cases = %d, want 1", len(cases))
	}
	dec := cases[0].Decision
	if dec == nil || dec.Kind != dispatch.DecideEscalate {
		t.Fatalf("case decision = %+v, want the escalate", dec)
	}
	if len(dec.Actions) != 2 {
		t.Fatalf("decision actions = %d, want 2", len(dec.Actions))
	}
	if a := dec.Actions[0]; a.Kind != dispatch.CaseActionRerunWorkflow || a.Label != "Re-run ci (linux)" ||
		a.Repo != "acme/r" || a.RunID != 42 || a.Check != "ci" {
		t.Errorf("action 1 = %+v, want the ci re-run with its run id", a)
	}
	if a := dec.Actions[1]; a.Kind != dispatch.CaseActionPostComment || a.Label != "Post /ok-to-test" ||
		a.Repo != "acme/r" || !slices.Equal(a.PRNumbers, []int64{1}) || a.Comment != "/ok-to-test" {
		t.Errorf("action 2 = %+v, want the /ok-to-test comment on #1", a)
	}
	// The prose stays beside the actions, so a client that can't tap yet
	// can still read (FR-004).
	if len(dec.Options) != 2 || dec.Options[0] != "Re-run ci run 42" || dec.Options[1] != "Post /ok-to-test on #1" {
		t.Errorf("options = %q, want the actions' prose alongside", dec.Options)
	}
}

// TestSubscribeDeliversCaseDecisionActions (#322, T017): the subscription
// — what the phone and Mac apps watch — carries the actions too. An
// action only GetSnapshot showed would be invisible to every streaming
// client.
func TestSubscribeDeliversCaseDecisionActions(t *testing.T) {
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Dispatcher: &fakeDisp{owner: true, cases: []dispatch.Case{escalatedCase()}}})
	snaps, _ := h.Subscribe(t.Context())
	<-snaps // the initial snapshot, before any publish
	h.publish()
	s := <-snaps
	if len(s.Cases) != 1 {
		t.Fatalf("subscriber's cases = %d, want 1", len(s.Cases))
	}
	dec := s.Cases[0].Decision
	if dec == nil || len(dec.Actions) != 2 {
		t.Fatalf("subscriber's decision = %+v, want the escalate with its 2 actions", dec)
	}
	if a := dec.Actions[0]; a.Kind != dispatch.CaseActionRerunWorkflow || a.RunID != 42 {
		t.Errorf("subscriber's action 1 = %+v", a)
	}
	if a := dec.Actions[1]; a.Kind != dispatch.CaseActionPostComment || a.Comment != "/ok-to-test" {
		t.Errorf("subscriber's action 2 = %+v", a)
	}
}

// TestSnapshotCarriesOpenObjectionWindows (specs/259, T033): the open
// holds ride the snapshot at every publish — GetSnapshot and Subscribe
// both, because the apps are streaming clients — so `gh-hud supervisor
// windows` and any client read them without another ask. The hub passes
// the dispatcher's answer through; which windows ride (open, oldest
// first) is the dispatcher's own contract.
func TestSnapshotCarriesOpenObjectionWindows(t *testing.T) {
	w := dispatch.ObjectionWindow{
		ID: "epicPlan|acme/app|1a2b3c4d", EpicRef: "acme/app#104", Repo: "acme/app", PlanHash: "1a2b3c4d",
		OpenedAt: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC), CountedDuration: 4 * time.Hour,
		State: dispatch.WindowStateOpen, TZFallbackUTC: true,
	}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Dispatcher: &fakeDisp{owner: true, openWindows: []dispatch.ObjectionWindow{w}}})
	if s := h.Snapshot(); s.ObjectionWindows != nil {
		t.Fatalf("windows before publish = %+v, want none", s.ObjectionWindows)
	}
	snaps, _ := h.Subscribe(t.Context())
	<-snaps // the initial snapshot, before any publish
	h.publish()
	got := h.Snapshot().ObjectionWindows
	if len(got) != 1 || got[0] != w {
		t.Errorf("windows = %+v, want the one open hold whole", got)
	}
	if s := <-snaps; len(s.ObjectionWindows) != 1 || s.ObjectionWindows[0].ID != w.ID {
		t.Errorf("subscriber's windows = %+v, want the hold streaming clients see", s.ObjectionWindows)
	}
	// A hub without a dispatcher never carries one.
	if s := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch}).Snapshot(); s.ObjectionWindows != nil {
		t.Errorf("windows without a dispatcher = %+v, want none", s.ObjectionWindows)
	}
}

// TestSnapshotCarriesTheDelegationPause (specs/259, T046): the brake
// rides the snapshot at every publish — GetSnapshot and Subscribe both,
// because the apps are streaming clients — so any client can say the
// brake holds wherever it shows delegation, without another ask
// (FR-024). The hub passes the dispatcher's answer through; whether the
// flag it reports is the brake's own truth is the dispatcher's
// contract, pinned where the pull and the lift are.
func TestSnapshotCarriesTheDelegationPause(t *testing.T) {
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Dispatcher: &fakeDisp{owner: true, paused: true}})
	if s := h.Snapshot(); s.DelegationPaused {
		t.Fatalf("pause before publish = %t, want the zero snapshot", s.DelegationPaused)
	}
	snaps, _ := h.Subscribe(t.Context())
	<-snaps // the initial snapshot, before any publish
	h.publish()
	if !h.Snapshot().DelegationPaused {
		t.Errorf("pause = false, want the brake the dispatcher holds")
	}
	if s := <-snaps; !s.DelegationPaused {
		t.Errorf("subscriber's pause = %t, want the brake streaming clients see", s.DelegationPaused)
	}
	// A hub without a dispatcher has no brake to hold.
	if s := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch}).Snapshot(); s.DelegationPaused {
		t.Errorf("pause without a dispatcher = %t, want false", s.DelegationPaused)
	}
}

// optionsOnlyCases are the pre-#322 shapes FR-003 keeps alive: an escalate
// whose actions field is absent — every decision written before the
// feature — an escalate that names an explicitly empty list, the no-action
// answer a supervisor emits when it can only suggest in prose (spec US3,
// data-model.md Decision.actions), and a case no decision has answered
// yet. All three rendered before #322 existed and must keep rendering the
// same (SC-004).
func optionsOnlyCases() []dispatch.Case {
	return []dispatch.Case{
		{ID: "shared_failure|acme/r|ci", Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "ci",
			CaseFacts: dispatch.CaseFacts{PRs: []int{2}},
			Decision: &dispatch.Decision{Case: "shared_failure|acme/r|ci", Kind: dispatch.DecideEscalate,
				Summary: "needs a hand", Options: []string{"Re-run ci"}, By: "hud-supervisor"}},
		{ID: "shared_failure|acme/r|build", Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "build",
			CaseFacts: dispatch.CaseFacts{PRs: []int{2}},
			Decision: &dispatch.Decision{Case: "shared_failure|acme/r|build", Kind: dispatch.DecideEscalate,
				Summary: "can't tell a re-run from a flake yet",
				Options: []string{"Re-run build", "Wait for the next push"},
				Actions: []dispatch.CaseAction{}, By: "hud-supervisor"}},
		{ID: "shared_failure|acme/r|lint", Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "lint"},
	}
}

// checkOptionsOnlyCases pins what a surface renders from the
// backward-compatible shapes, whichever path delivered them (FR-003,
// SC-004): zero actions — the card it always drew, never an empty action
// row — beside the summary and options standing exactly as written.
func checkOptionsOnlyCases(t *testing.T, cases []dispatch.Case) {
	t.Helper()
	if len(cases) != 3 {
		t.Fatalf("cases = %d, want 3 — one of each old shape", len(cases))
	}
	for _, want := range []struct {
		shape   string
		dec     *dispatch.Decision
		summary string
		options []string
	}{
		{"a field-absent escalate", cases[0].Decision, "needs a hand", []string{"Re-run ci"}},
		{"an empty-list escalate", cases[1].Decision, "can't tell a re-run from a flake yet",
			[]string{"Re-run build", "Wait for the next push"}},
	} {
		if want.dec == nil || want.dec.Kind != dispatch.DecideEscalate || want.dec.By != "hud-supervisor" {
			t.Errorf("%s arrived as %+v, want the escalate as written", want.shape, want.dec)
			continue
		}
		if len(want.dec.Actions) != 0 {
			t.Errorf("%s carries %d actions, want 0: absent and empty both read as none (FR-003)",
				want.shape, len(want.dec.Actions))
		}
		if want.dec.Summary != want.summary || !slices.Equal(want.dec.Options, want.options) {
			t.Errorf("%s = %+v, want its summary and options untouched", want.shape, want.dec)
		}
	}
	if cases[2].Decision != nil {
		t.Errorf("an undecided case carries decision %+v, want none", cases[2].Decision)
	}
}

// TestSnapshotCasesWithoutActionsStayBackwardCompatible (#322, T019,
// FR-003): the old shapes flow unhurt through the snapshot the hub hands
// GetSnapshot's callers — a decision's actions absent, explicitly empty,
// or the case still waiting on one — so a client that knows nothing of
// actions renders what it always did, with nothing invented in between.
func TestSnapshotCasesWithoutActionsStayBackwardCompatible(t *testing.T) {
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Dispatcher: &fakeDisp{owner: true, cases: optionsOnlyCases()}})
	h.publish()
	checkOptionsOnlyCases(t, h.Snapshot().Cases)
}

// TestSubscribeDeliversCasesWithoutActions (#322, T019, FR-003): the
// subscription — what the phone, the Mac app and an attached TUI watch —
// carries the backward-compatible shapes unchanged too. A case only
// GetSnapshot served right would still draw wrong on every networked
// surface.
func TestSubscribeDeliversCasesWithoutActions(t *testing.T) {
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Dispatcher: &fakeDisp{owner: true, cases: optionsOnlyCases()}})
	snaps, _ := h.Subscribe(t.Context())
	<-snaps // the initial snapshot, before any publish
	h.publish()
	checkOptionsOnlyCases(t, (<-snaps).Cases)
}

func TestWorkspacesLoadingThenLoaded(t *testing.T) {
	d := &fakeDisp{owner: true}
	h, _ := start(t, Options{Fetch: (&fakeFetcher{}).fetch, Dispatcher: d})
	waitFor(t, "workspaces", func() bool { s := h.Snapshot(); return len(s.Workspaces) == 1 && !s.WorkspacesLoading })
	_ = h.RefreshWorkspaces(context.Background())
	waitFor(t, "second read", func() bool { return d.get(func(d *fakeDisp) int { return d.wsReads }) == 2 })
}

// The owner starts the upkeep of idle checkouts after each Workspaces
// read; a follower never does (#159).
func TestWorkspacesStartUpkeepOnlyForOwner(t *testing.T) {
	d := &fakeDisp{owner: true}
	start(t, Options{Fetch: (&fakeFetcher{}).fetch, Dispatcher: d})
	waitFor(t, "upkeep", func() bool { return d.get(func(d *fakeDisp) int { return d.upkeeps }) >= 1 })

	f := &fakeDisp{}
	h, _ := start(t, Options{Fetch: (&fakeFetcher{}).fetch, Dispatcher: f})
	waitFor(t, "workspaces", func() bool { return len(h.Snapshot().Workspaces) == 1 })
	if n := f.get(func(d *fakeDisp) int { return d.upkeeps }); n != 0 {
		t.Errorf("a follower started upkeep %d time(s)", n)
	}
}

func TestFleetRunsOnlyForOwner(t *testing.T) {
	for _, owner := range []bool{true, false} {
		fl := &fakeFleet{}
		fl.paused.Store(true)
		h, cancel := start(t, Options{Fetch: (&fakeFetcher{}).fetch, Dispatcher: &fakeDisp{owner: owner}, Fleet: fl})
		waitFor(t, "fetch", func() bool { return h.Snapshot().Res != nil })
		if s := h.Snapshot(); s.Fleet == nil || !s.Fleet.Paused {
			t.Errorf("fleet snapshot = %+v", s.Fleet)
		}
		time.Sleep(20 * time.Millisecond)
		want := int32(0)
		if owner {
			want = 1
		}
		if n := fl.runs.Load(); n != want {
			t.Errorf("owner=%v: fleet runs = %d, want %d", owner, n, want)
		}
		cancel()
	}
}

func TestSlowSubscriberGetsNewest(t *testing.T) {
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch})
	snaps, _ := h.Subscribe(t.Context())
	<-snaps // the initial snapshot
	for range 10 {
		h.publish()
	}
	got := <-snaps
	if got.Seq != h.Snapshot().Seq {
		t.Errorf("slow reader got seq %d, want newest %d", got.Seq, h.Snapshot().Seq)
	}
	select {
	case s := <-snaps:
		t.Errorf("stale snapshot %d still queued", s.Seq)
	default:
	}
}

func TestSubscriptionEndsWithContext(t *testing.T) {
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch})
	ctx, cancel := context.WithCancel(context.Background())
	snaps, events := h.Subscribe(ctx)
	cancel()
	waitFor(t, "close", func() bool {
		select {
		case _, ok := <-snaps:
			return !ok
		default:
			return false
		}
	})
	if _, ok := <-events; ok {
		t.Error("events not closed")
	}
	h.publish() // must not panic on a closed subscriber
}

func TestMuteNotifier(t *testing.T) {
	var posted atomic.Int32
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Notifier: notify.Func(func(_, _ string) { posted.Add(1) })})
	_, events := h.Subscribe(t.Context())
	alert := []Alert{{Type: AlertReady, Ref: "acme/r#1", Text: "ready"}}

	h.post(alert)
	release := h.MuteNotifier()
	h.post(alert) // a native client shows it: the hub doesn't
	release()
	release() // releasing twice is harmless
	h.post(alert)
	if n := posted.Load(); n != 2 {
		t.Errorf("notifier posted %d, want 2", n)
	}
	for i := range 3 {
		if e := <-events; e.Kind != EventAlert {
			t.Errorf("event %d = %+v, want an alert", i, e)
		}
	}
}

// The toolkit's progress is an alert like any other: subscribers get it,
// and a native client's mute keeps the hub from posting it too.
func TestToolkitNotifyIsAnAlert(t *testing.T) {
	var posted []string
	var mu sync.Mutex
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Notifier: notify.Func(func(title, body string) {
			mu.Lock()
			defer mu.Unlock()
			posted = append(posted, title+"|"+body)
		})})
	_, events := h.Subscribe(t.Context())

	h.ToolkitNotify("toolkit: gh-hud@0.3.65", "pin merged; the fleet rolls it out")
	release := h.MuteNotifier()
	h.ToolkitNotify("toolkit: scaffold drift", "acme/r no longer match the pins")
	release()

	mu.Lock()
	want := []string{AlertTitle + "|gh-hud@0.3.65: pin merged; the fleet rolls it out"}
	if !reflect.DeepEqual(posted, want) {
		t.Errorf("posted %q, want %q", posted, want)
	}
	mu.Unlock()
	for _, text := range []string{"gh-hud@0.3.65: pin merged; the fleet rolls it out", "scaffold drift: acme/r no longer match the pins"} {
		e := <-events
		if e.Kind != EventAlert || e.Alert.Type != AlertToolkit || e.Alert.Text != text {
			t.Errorf("event = %+v (%+v), want a toolkit alert %q", e, e.Alert, text)
		}
	}
}

// The objection window's opening is an alert like any other (259
// FR-011): the dispatcher hands the window over as it registers it, and
// the line the owner gets names the epic, the plan, and both supervisor
// commands with the window's own ID as their handle — the exact text
// pinned, down to the counted duration each window carries — while a
// native client's mute keeps the hub from posting it too.
func TestObjectionWindowNotifyIsAnAlert(t *testing.T) {
	fourHours := "An objection window opened on acme/epic#7's plan 1a2b3c4d (acme/app): approve with gh-hud supervisor approve epicPlan|acme/app|1a2b3c4d, object with gh-hud supervisor object epicPlan|acme/app|1a2b3c4d; unopposed it applies after 4h of 08:00-20:00 counted time"
	ninetyMinutes := "An objection window opened on acme/epic#2's plan abcd0123 (acme/r): approve with gh-hud supervisor approve epicPlan|acme/r|abcd0123, object with gh-hud supervisor object epicPlan|acme/r|abcd0123; unopposed it applies after 1h30m of 08:00-20:00 counted time"
	var posted []string
	var mu sync.Mutex
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch,
		Notifier: notify.Func(func(title, body string) {
			mu.Lock()
			defer mu.Unlock()
			posted = append(posted, title+"|"+body)
		})})
	_, events := h.Subscribe(t.Context())

	h.ObjectionWindowNotify(dispatch.ObjectionWindow{
		ID:              "epicPlan|acme/app|1a2b3c4d",
		EpicRef:         "acme/epic#7",
		Repo:            "acme/app",
		PlanHash:        "1a2b3c4d",
		OpenedAt:        time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC),
		CountedDuration: 4 * time.Hour,
		State:           dispatch.WindowStateOpen,
	})
	release := h.MuteNotifier()
	h.ObjectionWindowNotify(dispatch.ObjectionWindow{
		ID:              "epicPlan|acme/r|abcd0123",
		EpicRef:         "acme/epic#2",
		Repo:            "acme/r",
		PlanHash:        "abcd0123",
		OpenedAt:        time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC),
		CountedDuration: 90 * time.Minute,
		State:           dispatch.WindowStateOpen,
	})
	release()

	mu.Lock()
	want := []string{AlertTitle + "|" + fourHours}
	if !reflect.DeepEqual(posted, want) {
		t.Errorf("posted %q, want %q", posted, want)
	}
	mu.Unlock()
	for _, tc := range []struct{ ref, text string }{
		{"acme/epic#7", fourHours},
		{"acme/epic#2", ninetyMinutes},
	} {
		e := <-events
		if e.Kind != EventAlert || e.Alert.Type != AlertObjectionWindow || e.Alert.Ref != tc.ref || e.Alert.Text != tc.text {
			t.Errorf("event = %+v (%+v), want an objection-window alert on %s: %q", e, e.Alert, tc.ref, tc.text)
		}
	}
}

// supervisor-claude-backend-FR-006: the epic, piece and finding items a
// Claude failure left waiting ride with a publish's alerts only. The hub
// owns dispatch, so ownedAlerts sees the synthesized waits and alerts
// each (item, kind, code) key once an hour — a different code is news —
// while the snapshot's Cases (the TUI's list) never grows them.
func TestPublishAlertsSupervisorItemWaits(t *testing.T) {
	now := time.Now()
	d := &fakeDisp{owner: true, supWaits: []dispatch.Case{{
		ID: "acme/app#100", Kind: dispatch.CaseSupervisorWait, Repo: "acme/app", PR: 100,
		Waiting: true, WaitKind: "epic", WaitCode: "logged-out",
		WaitReason: "claude isn't logged in: the run failed: Please /login to continue",
	}}}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d,
		Now: func() time.Time { return now }})
	_, events := h.Subscribe(t.Context())

	h.publish()
	e := <-events
	if e.Kind != EventAlert || e.Alert == nil || e.Alert.Type != AlertRunnerUnavailable {
		t.Fatalf("event = %+v (%+v), want a runner-unavailable alert", e, e.Alert)
	}
	want := "the supervisor can't run acme/app#100: claude isn't logged in: the run failed: Please /login to continue"
	if e.Alert.Ref != "acme/app#100" || e.Alert.Text != want {
		t.Errorf("alert = %+v, want acme/app#100 with %q", e.Alert, want)
	}
	if cs := h.Snapshot().Cases; len(cs) != 0 {
		t.Errorf("snapshot cases = %+v, want none: an item wait is not a case", cs)
	}

	// The same key inside the hour is silent.
	h.publish()
	select {
	case e := <-events:
		t.Fatalf("event = %+v, want none inside the dedup hour", e)
	default:
	}

	// A different code is a different key: it alerts.
	d.mu.Lock()
	w := d.supWaits[0]
	w.WaitCode, w.WaitReason = "rate-limited", "claude is rate-limited: the run failed: usage limit reached"
	d.supWaits[0] = w
	d.mu.Unlock()
	h.publish()
	e = <-events
	if e.Alert == nil || e.Alert.Type != AlertRunnerUnavailable || e.Alert.Ref != "acme/app#100" ||
		e.Alert.Text != "the supervisor can't run acme/app#100: claude is rate-limited: the run failed: usage limit reached" {
		t.Errorf("alert = %+v, want the rate limit's own key to alert", e.Alert)
	}

	// An hour past the last alert, the key is news again — exactly once.
	now = now.Add(61 * time.Minute)
	h.publish()
	e = <-events
	if e.Alert == nil || e.Alert.Type != AlertRunnerUnavailable || e.Alert.Ref != "acme/app#100" {
		t.Errorf("alert = %+v, want the aged key to alert again", e.Alert)
	}
	select {
	case e := <-events:
		t.Fatalf("event = %+v, want exactly one re-alert", e)
	default:
	}
}

func TestSnapshotCarriesConfigWarnings(t *testing.T) {
	cfg := config.Default()
	cfg.Warnings = []string{"config: unknown key x"}
	h := New(Options{Config: cfg, Fetch: func(context.Context) *model.FetchResult { return nil }})
	if got := h.Snapshot().ConfigWarnings; len(got) != 1 || got[0] != "config: unknown key x" {
		t.Errorf("ConfigWarnings = %q", got)
	}
}

type fakeReleases struct {
	runs, checks atomic.Int32
	snap         releases.Snapshot
}

func (f *fakeReleases) Snapshot() releases.Snapshot { return f.snap }
func (f *fakeReleases) Run(ctx context.Context)     { f.runs.Add(1); <-ctx.Done() }
func (f *fakeReleases) Check()                      { f.checks.Add(1) }

// TestReleasesInSnapshotAndRefresh: the Releases view's state is in every
// snapshot, its watcher runs on any hub (it only reads), and Refresh asks
// it to read again.
func TestReleasesInSnapshotAndRefresh(t *testing.T) {
	rel := &fakeReleases{snap: releases.Snapshot{Manifest: "jflowers/ship/repos.yaml", Repos: []releases.Repo{{Repo: "a/b", Latest: "v1.0.0"}}}}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Releases: rel, PublishEvery: time.Millisecond})
	if s := h.Snapshot(); s.Releases == nil || s.Releases.Repos[0].Latest != "v1.0.0" {
		t.Fatalf("snapshot releases = %+v", s.Releases)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go h.Run(ctx)
	waitFor(t, "the watcher to run", func() bool { return rel.runs.Load() == 1 })
	if err := h.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	if rel.checks.Load() != 1 {
		t.Errorf("Refresh checked releases %d times, want once", rel.checks.Load())
	}
	waitFor(t, "a publish with releases", func() bool { s := h.Snapshot(); return s.Seq > 0 && s.Releases != nil })

	if New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch}).Snapshot().Releases != nil {
		t.Error("releases set with the view off")
	}
}

// The hub that owns dispatch alerts on the dispatcher's steps whose runner
// can't run.
func TestOwnedAlertsTakeRunnersDown(t *testing.T) {
	d := &fakeDisp{owner: true, runnersDown: []dispatch.RunnerDown{{Ref: "acme/r#7", Step: "ci", Runner: "claude", Why: "logged out"}}}
	h := New(Options{Config: testCfg(), Fetch: (&fakeFetcher{}).fetch, Dispatcher: d})
	got := h.ownedAlerts(nil, nil, nil)
	if len(got) != 1 || got[0].Type != AlertRunnerUnavailable || got[0].Ref != "acme/r#7" {
		t.Errorf("alerts = %+v, want the runner-unavailable one", got)
	}
}

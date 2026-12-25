package dispatch

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

func queueTasks() map[string]config.TaskConfig {
	return map[string]config.TaskConfig{
		"rebase":   {Command: "/r {num}", Auto: true},
		"ci":       {Command: "/c {num}", Auto: true},
		"feedback": {Command: "/f {num}", Auto: true},
		"review":   {Command: "/v {num}", Auto: true},
	}
}

func queueKeys(q []QueueEntry) string {
	var out []string
	for _, e := range q {
		out = append(out, e.key())
	}
	return strings.Join(out, " ")
}

func TestQueueEditing(t *testing.T) {
	dir := t.TempDir()
	d, err := New(Options{Root: t.TempDir(), StateDir: dir, Tasks: queueTasks()})
	if err != nil {
		t.Fatal(err)
	}
	a := trainPR(1)
	a.Merge = "⚠️"
	b := trainPR(2)
	c := trainPR(3)
	for _, e := range []struct {
		task Task
		it   model.Item
	}{{TaskRebase, a}, {TaskReview, b}, {TaskReview, c}} {
		if err := d.Enqueue(e.task, e.it); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Enqueue(TaskReview, b); err == nil {
		t.Error("queued the same task twice")
	}
	if err := d.Enqueue(TaskIssue, b); err == nil {
		t.Error("queued a task that doesn't apply to a PR")
	}
	if i, err := d.MoveQueued(TaskReview, c.Ref(), -5); err != nil || i != 0 {
		t.Errorf("move to top: %d %v", i, err)
	}
	if err := d.Unqueue(TaskRebase, a.Ref()); err != nil {
		t.Fatal(err)
	}
	if got := queueKeys(d.Queue()); got != "review|acme/r#3 review|acme/r#2" {
		t.Errorf("queue = %s", got)
	}

	// A second gh-hud on the same state dir sees it, read-only.
	f, err := New(Options{Root: t.TempDir(), StateDir: dir, Tasks: queueTasks()})
	if err != nil {
		t.Fatal(err)
	}
	if got := queueKeys(f.Queue()); got != "review|acme/r#3 review|acme/r#2" {
		t.Errorf("follower queue = %s", got)
	}
	if err := f.Enqueue(TaskRebase, a); err == nil {
		t.Error("follower edited the queue")
	}
	d.Close()
	f.Close()
}

func TestPlanOrder(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Orgs: []string{"acme"}}
	conflict := trainPR(1)
	conflict.Merge = "⚠️"
	failing := trainPR(2)
	failing.CI = model.CIFail
	review := trainPR(3)
	review.Cats |= model.CatQueue
	review.ReviewDecision = "REVIEW_REQUIRED"
	merging := trainPR(4)
	merging.AutoMergeOn = true
	items := []model.Item{merging, review, failing, conflict}
	d.updateTrain(items)

	if err := d.Enqueue(TaskReview, review); err != nil {
		t.Fatal(err)
	}
	// Queued even though auto would rebase first; auto skips a queued PR.
	if err := d.Enqueue(TaskReview, conflict); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range d.Plan(items, nil) {
		tag := string(r.Stage.Kind)
		if r.Queued > 0 {
			tag = "queued"
		}
		got = append(got, tag+":"+string(r.Task)+":"+r.Item.Ref())
	}
	want := "queued:review:acme/r#3 queued:review:acme/r#1 next:ci:acme/r#2 merge::acme/r#4"
	if strings.Join(got, " ") != want {
		t.Errorf("plan =\n  %s\nwant\n  %s", strings.Join(got, " "), want)
	}
}

func TestAutoDispatchStartsQueueFirst(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix
	queued := trainPR(1)
	queued.UpdatedAt = time.Now()
	auto := trainPR(2)
	auto.Merge = "⚠️"
	if err := d.Enqueue(TaskReview, queued); err != nil {
		t.Fatal(err)
	}
	// No checkout anywhere: the queued task is tried first and stays queued
	// with its reason, announced once.
	msgs := d.AutoDispatch(context.Background(), []model.Item{auto, queued})
	if len(msgs) == 0 || !strings.HasPrefix(msgs[0], "queued review acme/r#1 didn't start") {
		t.Fatalf("msgs = %v", msgs)
	}
	if q := d.Queue(); len(q) != 1 || q[0].LastErr == "" {
		t.Errorf("queue after refusal = %+v", q)
	}
	for _, m := range d.AutoDispatch(context.Background(), []model.Item{auto, queued}) {
		if strings.HasPrefix(m, "queued") {
			t.Errorf("refusal repeated: %s", m)
		}
	}
}

// newAutoPassDispatcher returns a dispatcher whose AutoDispatch passes run:
// tasks configured, an empty local index, so the pass executes in full but
// no queued entry can start (every start is refused, as in
// TestAutoDispatchStartsQueueFirst).
func newAutoPassDispatcher(t *testing.T) *Dispatcher {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix
	return d
}

// A queued entry whose ref the latest refresh didn't carry logs exactly one
// line, on the transition into missing (FR-003, scenario "First pass without
// the item"): the exact line, and still one line after a second pass — the
// edge fires once, not once per pass.
func TestAutoDispatch_QueuedMissingLogsOnce(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	// The refresh carried another PR, but not the queued one.
	missing := []model.Item{trainPR(2)}
	d.AutoDispatch(context.Background(), missing)
	want := "queued review acme/r#1 missing: not in the latest refresh"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("first pass logged %q, want exactly one line %q", logs, want)
	}
	d.AutoDispatch(context.Background(), missing)
	if len(logs) != 1 {
		t.Errorf("second pass left %d lines %q, want the one line once", len(logs), logs)
	}
}

// Two queued entries, only the absent one logs (FR-003, scenario "Two queued
// entries, one missing"): the refresh carried review acme/r#1 but not issue
// acme/r#2, so exactly one missing line appears — for #2, never for #1.
func TestAutoDispatch_QueuedMissingOnlyMissingEntry(t *testing.T) {
	d := newAutoPassDispatcher(t)
	d.opts.Tasks["issue"] = config.TaskConfig{Command: "/i {num}"}
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	present := trainPR(1)
	present.UpdatedAt = time.Now()
	absent := model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: 2, Cats: model.CatMy}
	if err := d.Enqueue(TaskReview, present); err != nil {
		t.Fatal(err)
	}
	if err := d.Enqueue(TaskIssue, absent); err != nil {
		t.Fatal(err)
	}
	// The refresh carries #1 but not #2.
	refresh := []model.Item{present}
	d.AutoDispatch(context.Background(), refresh)
	want := "queued issue acme/r#2 missing: not in the latest refresh"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("first pass logged %q, want exactly one line %q", logs, want)
	}
	n := len(logs)
	d.AutoDispatch(context.Background(), refresh)
	if len(logs) != n {
		t.Errorf("second pass added %d lines %q, want none", len(logs)-n, logs[n:])
	}
}

// A start you asked for (StartByHand, Expires set) whose ref the latest
// refresh didn't carry logs the same missing line, once (FR-003, design
// D4): the owner explicitly asked to start it, so silence is confusing.
// The pass still leaves the start to the hub — the Expires arm skips
// startQueued, so the queueRefused log never fires either; the missing
// edge and the once-per-reason refusal are distinct mechanisms — and the
// second pass over the still-missing entry adds no line: one line in all.
func TestAutoDispatch_QueuedMissing_HandStarted(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	expires := time.Now().Add(time.Hour)
	// The entry a hand start creates: front of the queue, Expires set.
	if err := d.StartByHand(TaskReview, trainPR(1), expires); err != nil {
		t.Fatal(err)
	}
	if q := d.Queue(); len(q) != 1 || !q[0].Expires.Equal(expires) {
		t.Fatalf("hand start left %+v, want one entry expiring at %v", q, expires)
	}
	// The refresh carried another PR, but not the hand-started one.
	missing := []model.Item{trainPR(2)}
	d.AutoDispatch(context.Background(), missing)
	want := "queued review acme/r#1 missing: not in the latest refresh"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("first pass logged %q, want exactly one line %q", logs, want)
	}
	d.AutoDispatch(context.Background(), missing)
	if len(logs) != 1 {
		t.Errorf("second pass left %d lines %q, want the one line once", len(logs), logs)
	}
	// The pass left the start to the hub: still queued with its expiry and
	// no refusal reason, so startQueued never ran and queueRefused had
	// nothing to record (design D4: the two mechanisms don't interfere).
	if q := d.Queue(); len(q) != 1 || !q[0].Expires.Equal(expires) || q[0].LastErr != "" {
		t.Errorf("queue after two passes = %+v, want the hand start untried", q)
	}
}

// A queued entry that was missing and comes back logs exactly one
// back-in line, on the first pass that sees it again (FR-004, scenario
// "Missing item comes back"), and the edge deletes the key, so a later
// pass over the still-queued entry adds nothing. The start still fails
// (no checkout), so the entry stays queued through the third pass.
func TestAutoDispatch_QueuedMissing_BackInRefresh(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	// The refresh carried another PR, but not the queued one.
	d.AutoDispatch(context.Background(), []model.Item{trainPR(2)})
	wantMissing := "queued review acme/r#1 missing: not in the latest refresh"
	if len(logs) != 1 || logs[0] != wantMissing {
		t.Fatalf("first pass logged %q, want exactly one line %q", logs, wantMissing)
	}
	// The item comes back: exactly one back-in line, nothing else.
	d.AutoDispatch(context.Background(), []model.Item{trainPR(1)})
	wantBack := "queued review acme/r#1 back in refresh"
	if len(logs) != 2 || logs[1] != wantBack {
		t.Fatalf("second pass logged %q, want exactly one back-in line %q", logs[1:], wantBack)
	}
	// The edge deleted the key: a later pass over the present entry adds
	// nothing.
	d.AutoDispatch(context.Background(), []model.Item{trainPR(1)})
	if len(logs) != 2 {
		t.Errorf("third pass added %d lines %q, want none", len(logs)-2, logs[2:])
	}
}

// The back-in line is one transition, and the start that follows is not a
// second one (FR-004): the back-in edge already deleted the key, so when
// the entry then leaves the queue through queueStarted — startQueued's
// success in a pass, or TryQueued's after a hand try — the removal check
// finds nothing and emits no line.
func TestAutoDispatch_QueuedMissing_BackThenStartsSilent(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	d.AutoDispatch(context.Background(), []model.Item{trainPR(2)}) // missing
	d.AutoDispatch(context.Background(), []model.Item{trainPR(1)}) // back in
	want := []string{
		"queued review acme/r#1 missing: not in the latest refresh",
		"queued review acme/r#1 back in refresh",
	}
	if !slices.Equal(logs, want) {
		t.Fatalf("two passes logged %q, want %q", logs, want)
	}
	// The entry starts and leaves the queue: no third line.
	d.queueStarted(QueueEntry{Task: TaskReview, Ref: "acme/r#1"})
	if len(logs) != 2 {
		t.Errorf("start after back-in logged %q, want no new line", logs[2:])
	}
	if q := d.Queue(); len(q) != 0 {
		t.Errorf("queue after start = %s, want empty", queueKeys(q))
	}
}

// A missing entry that leaves the queue by starting logs the removal line
// once (FR-004): queueStarted is the funnel every start-through-the-queue
// path drops an entry through — startQueued's success in an auto pass,
// TryQueued's success after a hand try (queue.go) — so the removal check
// sits there, and the line names what the site knows: the task started.
func TestQueueStarted_MissingEntryLogsLeftOnce(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	// The missing transition puts the key in the map.
	d.AutoDispatch(context.Background(), []model.Item{trainPR(2)})
	// The start drops the entry: exactly one removal line after the
	// missing one.
	d.queueStarted(QueueEntry{Task: TaskReview, Ref: "acme/r#1"})
	want := "queued review acme/r#1 left the queue: started"
	if len(logs) != 2 || logs[1] != want {
		t.Fatalf("start after missing logged %q, want exactly one line %q", logs[1:], want)
	}
	if q := d.Queue(); len(q) != 0 {
		t.Errorf("queue after start = %s, want empty", queueKeys(q))
	}
}

// A missing entry the owner unqueues logs the removal line once (FR-004,
// scenario "Missing entry unqueued"): Unqueue is also the hand-start
// expiry route — Hub.giveUp drops a start whose hour ran out through it
// (internal/hub/start.go) — and the site says only what it knows,
// "unqueued", since it cannot tell an owner's request from an expiry.
func TestUnqueue_MissingEntryLogsLeftOnce(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	// The missing transition puts the key in the map.
	d.AutoDispatch(context.Background(), []model.Item{trainPR(2)})
	if err := d.Unqueue(TaskReview, "acme/r#1"); err != nil {
		t.Fatal(err)
	}
	want := "queued review acme/r#1 left the queue: unqueued"
	if len(logs) != 2 || logs[1] != want {
		t.Fatalf("unqueue after missing logged %q, want exactly one line %q", logs[1:], want)
	}
	// The entry is gone: a second unqueue refuses and logs nothing.
	if err := d.Unqueue(TaskReview, "acme/r#1"); err == nil {
		t.Error("unqueued an entry that isn't queued")
	}
	if len(logs) != 2 {
		t.Errorf("second unqueue added %d lines %q, want none", len(logs)-2, logs[2:])
	}
}

// Entries never logged missing stay silent on the way out (FR-004,
// scenario "Item never missing stays silent"): a present entry's pass
// logs no back-in line, and unqueue or start logs no removal line — the
// removal lines are edge-gated on having been missing.
func TestQueueRemoval_NeverMissingStaysSilent(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	a, b := trainPR(1), trainPR(2)
	if err := d.Enqueue(TaskReview, a); err != nil {
		t.Fatal(err)
	}
	if err := d.Enqueue(TaskReview, b); err != nil {
		t.Fatal(err)
	}
	// Both refs were always in the refresh: no missing line, no back-in
	// line, on this pass or a later one.
	d.AutoDispatch(context.Background(), []model.Item{a, b})
	d.AutoDispatch(context.Background(), []model.Item{a, b})
	if len(logs) != 0 {
		t.Fatalf("passes over present entries logged %q, want nothing", logs)
	}
	// One leaves by unqueue, one by start: neither logs.
	if err := d.Unqueue(TaskReview, a.Ref()); err != nil {
		t.Fatal(err)
	}
	d.queueStarted(QueueEntry{Task: TaskReview, Ref: b.Ref()})
	if len(logs) != 0 {
		t.Errorf("removals of never-missing entries logged %q, want nothing", logs)
	}
	if q := d.Queue(); len(q) != 0 {
		t.Errorf("queue after removals = %s, want empty", queueKeys(q))
	}
}

// A hostile task in queue state reaches the missing line sanitized and
// single-line (FR-001, FR-003: defense in depth beyond the menu-validated
// task). Enqueue would never accept this entry — it is seeded straight
// into the queue, because state on disk is external to the process that
// reads it — carrying an embedded newline, a carriage return, an ANSI
// escape, and a >512-byte run: the controls become spaces and the run is
// cut at model.LogSafeText's 512-byte cap with its visible marker, so
// the one line the pass emits can forge neither a second line nor its
// own length.
func TestAutoDispatch_QueuedMissing_HostileTaskSanitized(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	// "re view  " is 9 bytes once \n, \r and ESC have each become a
	// space, so the cap leaves room for 512-9 t's.
	task := Task("re\nview\r\x1b" + strings.Repeat("t", 600))
	d.mu.Lock()
	d.queue = []QueueEntry{{Task: task, Ref: "acme/r#1", Added: time.Now()}}
	d.mu.Unlock()
	// The refresh carried another PR, but not the hostile entry's.
	d.AutoDispatch(context.Background(), []model.Item{trainPR(2)})
	want := "queued re view  " + strings.Repeat("t", 512-9) + "…[truncated] acme/r#1 missing: not in the latest refresh"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("first pass logged %q, want exactly one sanitized line %q", logs, want)
	}
}

// A hostile ref in queue state reaches the left line sanitized and
// single-line (FR-001, FR-004) — the same defense in depth on the removal
// edge. The entry is seeded straight into the queue and the
// missing-logged map together: a pass cannot put a hostile ref on record
// (it re-keys by the reconstructed owner/repo#N), but state on disk can,
// and Unqueue is the funnel every hand-start expiry drops through
// (internal/hub/start.go).
func TestUnqueue_HostileRefSanitizedAndTruncated(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	// "acme/r#1" plus three spaces (the \n, \r and ESC) is 11 bytes, so
	// the cap leaves room for 512-11 f's.
	ref := "acme/r#1\n\r\x1b" + strings.Repeat("f", 600)
	e := QueueEntry{Task: TaskReview, Ref: ref, Added: time.Now()}
	d.mu.Lock()
	d.queue = []QueueEntry{e}
	d.queueMissingLogged = map[string]bool{e.key(): true}
	d.mu.Unlock()
	if err := d.Unqueue(TaskReview, ref); err != nil {
		t.Fatal(err)
	}
	want := "queued review acme/r#1   " + strings.Repeat("f", 512-11) + "…[truncated] left the queue: unqueued"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("unqueue logged %q, want exactly one sanitized line %q", logs, want)
	}
}

func TestAutoMergeWaitsForQueue(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	var calls int
	d.graphql = func(context.Context, string, map[string]any) error { calls++; return nil }
	it := trainPR(5)
	it.AutoMergeAllowed = true
	if err := d.Enqueue(TaskReview, it); err != nil {
		t.Fatal(err)
	}
	if msgs := d.AutoMerge(context.Background(), []model.Item{it}); calls != 0 {
		t.Errorf("merged with a task queued: %v", msgs)
	}
	_ = d.Unqueue(TaskReview, it.Ref())
	if d.AutoMerge(context.Background(), []model.Item{it}); calls != 1 {
		t.Errorf("calls = %d after unqueue", calls)
	}
}

func TestCheckRules(t *testing.T) {
	osv := "OSV-Scanner (plugin transitive)"
	pr := func(num int, fails []string, required []string, base []string) model.Item {
		it := trainPR(num)
		it.CI = model.CIFail
		it.FailingChecks = fails
		it.ChecksRequired = true
		it.RequiredFails = required
		it.BaseFailing = base
		return it
	}
	// Only a non-required check fails: no ci agent.
	if ciMatters(pr(1, []string{osv}, nil, nil)) {
		t.Error("non-required failure started ci")
	}
	if !ciMatters(pr(1, []string{osv, "Build"}, []string{"Build"}, nil)) {
		t.Error("required failure didn't start ci")
	}
	loose := pr(1, []string{osv}, nil, nil)
	loose.ChecksRequired = false
	if !ciMatters(loose) {
		t.Error("nothing required: any failure should count")
	}

	// Required "Build" failing on main and on three PRs: shared.
	a := pr(1, []string{"Build"}, []string{"Build"}, []string{"Build"})
	b := pr(2, []string{"Build"}, []string{"Build"}, []string{"Build"})
	own := pr(3, []string{"Build", "Unit"}, []string{"Build", "Unit"}, []string{"Build"})
	tp := buildTrain([]model.Item{a, b, own}, nil)
	g, ok := tp.sharedOnly(a)
	if !ok || g.reason() != "shared: Build (main too)" {
		t.Errorf("shared on main: %v %+v", ok, g)
	}
	if _, ok := tp.sharedOnly(own); ok {
		t.Error("a PR with its own failure was held")
	}

	// Two PRs failing a check main passes: still shared.
	c := pr(4, []string{"Lint"}, []string{"Lint"}, nil)
	e := pr(5, []string{"Lint"}, []string{"Lint"}, nil)
	tp = buildTrain([]model.Item{c, e}, nil)
	if g, ok := tp.sharedOnly(c); !ok || g.reason() != "shared: Lint (2 PRs)" {
		t.Errorf("shared across PRs: %v %+v", ok, g)
	}
	// One PR alone: its own.
	tp = buildTrain([]model.Item{c}, nil)
	if _, ok := tp.sharedOnly(c); ok {
		t.Error("a lone failure was called shared")
	}

	// The stage says so, before rounds or cooldown.
	tp = buildTrain([]model.Item{a, b}, nil)
	st := stageOf(a, nil, queueTasks(), config.AutoMergeConfig{}, tp, time.Now())
	if st.Kind != StageNeedsYou || st.Task != TaskCI || !strings.HasPrefix(st.Reason, "shared: Build") {
		t.Errorf("stage = %+v", st)
	}
}

func TestRearmWhenMainFixed(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	var updated []string
	var refuse error
	d.graphql = func(_ context.Context, q string, v map[string]any) error {
		if strings.Contains(q, "updatePullRequestBranch") {
			updated = append(updated, v["id"].(string))
			return refuse
		}
		return nil
	}
	pr := func(num int, base string, baseFailing, basePassing []string) model.Item {
		it := trainPR(num)
		it.CI = model.CIFail
		it.FailingChecks = []string{"Build"}
		it.ChecksRequired = true
		it.RequiredFails = []string{"Build"}
		it.BaseOID, it.BaseFailing, it.BasePassing = base, baseFailing, basePassing
		return it
	}
	// Main fails Build: the PR stops at "needs you", nothing is updated.
	broken := []model.Item{pr(1, "m1", []string{"Build"}, nil)}
	d.AutoMerge(context.Background(), broken)
	if st := d.Stage(broken[0], nil); st.Kind != StageNeedsYou || len(updated) != 0 {
		t.Fatalf("main broken: stage %+v, updated %v", st, updated)
	}

	// Main is fixed. The lone PR still fails on its old run: it waits for
	// an update, which runs once.
	fixed := []model.Item{pr(1, "m2", nil, []string{"Build"})}
	d.updateTrain(fixed)
	if st := d.Stage(fixed[0], nil); st.Kind != StageWait || st.Reason != "update: main fixed Build" {
		t.Fatalf("main fixed: stage %+v", st)
	}
	msgs := d.AutoMerge(context.Background(), fixed)
	if len(updated) != 1 || len(msgs) == 0 || !strings.Contains(msgs[len(msgs)-1], "updated acme/r#1 with main") {
		t.Fatalf("update: %v %v", updated, msgs)
	}
	// Until the new commit shows up, it keeps waiting: no ci agent.
	d.AutoMerge(context.Background(), fixed)
	if st := d.Stage(fixed[0], nil); st.Kind != StageWait || len(updated) != 1 {
		t.Errorf("after update: stage %+v, updated %v", st, updated)
	}

	// A PR that already has the fix: GitHub says so, and it goes to ci.
	refuse = errors.New("There are no new commits on the base branch.") //nolint:revive // GitHub's exact message
	own := pr(2, "m2", nil, []string{"Build"})
	own.Num = 2
	d2 := newTestDispatcher(t, "refuse")
	d2.opts = d.opts
	d2.graphql = d.graphql
	d2.baseBroke = map[string]map[string]bool{"acme/r": {"Build": true}}
	if msgs := d2.AutoMerge(context.Background(), []model.Item{own}); len(msgs) != 0 {
		t.Errorf("no-new-commits announced: %v", msgs)
	}
	d2.updateTrain([]model.Item{own})
	if st := d2.Stage(own, nil); st.Kind != StageNext || st.Task != TaskCI {
		t.Errorf("already fixed: stage %+v", st)
	}

	// Without the memory (a restart), two PRs failing a check main passes
	// are still updated; one PR alone is its own failure.
	d3 := newTestDispatcher(t, "refuse")
	d3.opts = d.opts
	d3.updateTrain([]model.Item{pr(3, "m2", nil, []string{"Build"})})
	if r := d3.trainSnapshot().rearm; len(r) != 0 {
		t.Errorf("lone PR rearmed: %v", r)
	}
	d3.updateTrain([]model.Item{pr(3, "m2", nil, []string{"Build"}), pr(4, "m2", nil, []string{"Build"})})
	if r := d3.trainSnapshot().rearm; len(r) != 2 {
		t.Errorf("shared PRs not rearmed: %v", r)
	}
}

func TestStartByHandGoesFirstAndIsTheHubs(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix
	a, b := trainPR(1), trainPR(2)
	for _, it := range []model.Item{a, b} {
		if err := d.Enqueue(TaskReview, it); err != nil {
			t.Fatal(err)
		}
	}
	expires := time.Now().Add(time.Hour).Round(time.Second)
	// Already queued: it moves to the front and takes the expiry.
	if err := d.StartByHand(TaskReview, b, expires); err != nil {
		t.Fatal(err)
	}
	q := d.Queue()
	if got := queueKeys(q); got != "review|acme/r#2 review|acme/r#1" {
		t.Fatalf("queue = %s", got)
	}
	if !q[0].Expires.Equal(expires) || !q[1].Expires.IsZero() {
		t.Errorf("expiries = %v, %v", q[0].Expires, q[1].Expires)
	}
	if err := d.StartByHand(TaskIssue, a, expires); err == nil {
		t.Error("started a task that doesn't apply to a PR")
	}

	// An auto pass leaves the start by hand to the hub.
	for _, m := range d.AutoDispatch(context.Background(), []model.Item{a, b}) {
		if strings.Contains(m, "acme/r#2") {
			t.Errorf("auto pass tried the start by hand: %s", m)
		}
	}
	// The hub's try: no checkout, so it stays queued with the reason.
	if _, err := d.TryQueued(context.Background(), TaskReview, b); err == nil {
		t.Fatal("started with no checkout")
	}
	q = d.Queue()
	if q[0].Ref != "acme/r#2" || q[0].LastErr == "" {
		t.Errorf("after a refused try: %+v", q[0])
	}
	row := d.Plan([]model.Item{a, b}, nil)[0]
	if want := q[0].LastErr + " · trying until " + expires.Local().Format("15:04"); row.Note != want || !row.Expires.Equal(expires) {
		t.Errorf("plan row note = %q, expires %v; want %q", row.Note, row.Expires, want)
	}
}

// A start by hand takes any task that fits the item's kind, not only what
// its state calls for: someone else's PR outside the review queue (another
// reviewer acted after its author) can still be reviewed by hand
// (fullsend-ai/fullsend#9936 was refused "review doesn't apply"). The
// queue still takes only what the state calls for.
func TestStartByHandTakesWhatItemChoicesOffers(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.LocalIndex = ghws.NewIndex([]ghws.Checkout{{Workspace: "acme", Repo: "acme/r", Dir: t.TempDir()}})
	theirs := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 7, Author: "someone", Merge: " ", CI: model.CIPending}
	if slices.Contains(MenuTasks(theirs), TaskReview) {
		t.Fatalf("MenuTasks(%v) has review; the test needs a PR whose state doesn't call for one", MenuTasks(theirs))
	}
	offered := false
	for _, c := range d.ItemChoices(theirs) {
		if err := d.StartByHand(c.Task, theirs, time.Now().Add(time.Hour)); err != nil {
			t.Errorf("ItemChoices offers %s but StartByHand refuses it: %v", c.Task, err)
		}
		offered = offered || c.Task == TaskReview
	}
	if !offered {
		t.Error("ItemChoices doesn't offer review on someone else's PR")
	}
	if err := d.Enqueue(TaskReview, model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 8, Author: "someone", Merge: " ", CI: model.CIPending}); err == nil {
		t.Error("Enqueue took a review the PR's state doesn't call for")
	}
}

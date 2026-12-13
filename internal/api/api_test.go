package api

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/slacknotify"
)

// sockPath is a socket path short enough for macOS (104 bytes).
func sockPath(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "ghh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, SocketName)
}

// serve runs b on a fresh socket until the test ends (or stop is
// called) and returns a client for it. No opts means no caller is
// vouched: the listeners that do vouch pass their ServeOption here.
func serve(t *testing.T, path string, b hub.Backend, opts ...ServeOption) (c *Client, stop func()) {
	t.Helper()
	l, err := ListenUnix(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, l, b, opts...) }()
	stop = func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	}
	t.Cleanup(func() {
		if ctx.Err() == nil {
			stop()
		}
	})
	return DialUnix(path), stop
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

func TestCommandsOverSocket(t *testing.T) {
	fake := &hubtest.Fake{
		Snap:      hub.Snapshot{Seq: 7, Dispatch: true, Follower: "42"},
		Menu:      []dispatch.MenuChoice{{Task: dispatch.TaskCI, Cmd: "/ci", Target: "lap1:r@oak"}},
		QueueOpts: []dispatch.Task{dispatch.TaskReview},
		Record:    dispatch.Record{Task: dispatch.TaskCI, Ref: "a/r#1", Workspace: "r@oak", Machine: "lap1", Runner: "herdr"},
		Run:       dispatch.Run{ID: "run1", Status: dispatch.RunOK},
		Pos:       2,
		Sweep: dispatch.BranchSweep{
			Local:  []dispatch.BranchPrune{{Machine: "lap1", Workspace: "r@oak", Repo: "a/r", Branch: "fix/x", PR: "a/r#3", State: "merged", Action: "would prune"}},
			Remote: []dispatch.BranchPrune{{Repo: "me/r", Branch: "fix/x", PR: "a/r#3", State: "merged", Action: "kept: pushed to after the PR"}},
			Kept:   4,
			Errors: []string{"lap2: unreachable"},
		},
	}
	c, _ := serve(t, sockPath(t), fake)
	ctx := t.Context()

	if s := c.Snapshot(); s.Seq != 7 || !s.Dispatch || s.Follower != "42" {
		t.Errorf("Snapshot = %+v", s)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(c.Refresh(ctx))
	must(c.RefreshAgents(ctx))
	must(c.RefreshWorkspaces(ctx))
	menu, why, err := c.MenuChoices(ctx, "u1")
	must(err)
	if !slices.Equal(menu, fake.Menu) || why != fake.Why {
		t.Errorf("menu = %v, %q", menu, why)
	}
	rec, err := c.Dispatch(ctx, dispatch.TaskCI, "u1")
	must(err)
	if rec.Workspace != "r@oak" || rec.Machine != "lap1" || rec.Runner != "herdr" {
		t.Errorf("record = %+v", rec)
	}
	fake.Expires = time.Date(2026, 12, 6, 15, 4, 0, 0, time.UTC)
	if exp, err := c.Start(ctx, dispatch.TaskReview, "u1"); err != nil || !exp.Equal(fake.Expires) {
		t.Errorf("Start = %v, %v", exp, err)
	}
	run, err := c.Reinspect(ctx, "run1")
	must(err)
	if run.ID != "run1" || run.Status != dispatch.RunOK {
		t.Errorf("run = %+v", run)
	}
	sweep, err := c.PruneBranches(ctx, false)
	must(err)
	if !reflect.DeepEqual(sweep, fake.Sweep) {
		t.Errorf("sweep = %+v", sweep)
	}
	tasks, err := c.QueueChoices(ctx, "u1")
	must(err)
	if !slices.Equal(tasks, fake.QueueOpts) {
		t.Errorf("queue choices = %v", tasks)
	}
	if pos, err := c.Enqueue(ctx, dispatch.TaskReview, "u1"); err != nil || pos != 2 {
		t.Errorf("Enqueue = %d, %v", pos, err)
	}
	must(c.Unqueue(ctx, dispatch.TaskReview, "a/r#1"))
	if i, err := c.MoveQueued(ctx, dispatch.TaskReview, "a/r#1", -1); err != nil || i != 2 {
		t.Errorf("MoveQueued = %d, %v", i, err)
	}
	must(c.Watch(ctx, "lap1/s1"))
	must(c.WatchRun(ctx, "run1"))
	must(c.OpenTranscript(ctx, "run1"))
	must(c.FleetPause(ctx, true))
	must(c.FleetPause(ctx, false))
	must(c.FleetApplyNow(ctx))
	must(c.FleetSkipWait(ctx))
	must(c.FleetRetry(ctx))
	fake.Pass = fleet.PassStart{Started: []string{"lap2", "hub"}, Refused: []string{"lap1: busy"}}
	if st, err := c.DeweyReindex(ctx, "", false); err != nil || !reflect.DeepEqual(st, fake.Pass) {
		t.Errorf("DeweyReindex all = %+v, %v", st, err)
	}
	must2 := func(_ any, err error) { must(err) }
	must2(c.DeweyReindex(ctx, "lap1", false))
	must2(c.DeweyReindex(ctx, "lap1", true))
	if got, err := c.DeweyReindexCancel(ctx, "lap1"); err != nil || !slices.Equal(got, []string{"lap2", "hub"}) {
		t.Errorf("DeweyReindexCancel = %v, %v", got, err)
	}
	if id, err := c.ToolkitRollout(ctx, "uf", "0.22.0"); err != nil || id != "uf@0.22.0" {
		t.Errorf("ToolkitRollout = %q, %v", id, err)
	}
	for _, a := range []hub.ToolkitAction{hub.ToolkitCancel, hub.ToolkitRetry, hub.ToolkitDismiss, hub.ToolkitCheck, hub.ToolkitDrift} {
		must(c.ToolkitControl(ctx, a, "uf@0.22.0"))
	}
	must(c.ToolkitFixDrift(ctx, "acme/app"))
	if msg, err := c.RestartHub(ctx, true); err != nil || msg != "restarting" {
		t.Errorf("RestartHub = %q, %v", msg, err)
	}

	want := []string{
		"Refresh", "RefreshAgents", "RefreshWorkspaces",
		"MenuChoices u1", "Dispatch ci u1", "Start review u1", "Reinspect run1", "PruneBranches false", "QueueChoices u1",
		"Enqueue review u1", "Unqueue review a/r#1", "MoveQueued review a/r#1 -1",
		"Watch lap1/s1", "WatchRun run1", "OpenTranscript run1",
		"FleetPause true", "FleetPause false", "FleetApplyNow", "FleetSkipWait", "FleetRetry",
		"DeweyReindex", "DeweyReindex lap1", "DeweyReindex -force lap1", "DeweyReindexCancel lap1",
		"ToolkitRollout uf 0.22.0", "ToolkitControl cancel uf@0.22.0", "ToolkitControl retry uf@0.22.0",
		"ToolkitControl dismiss uf@0.22.0", "ToolkitControl check uf@0.22.0", "ToolkitControl drift uf@0.22.0",
		"ToolkitFixDrift acme/app", "RestartHub true",
	}
	if !slices.Equal(fake.Calls, want) {
		t.Errorf("calls =\n%q\nwant\n%q", fake.Calls, want)
	}
}

// An empty menu carries the hub's reason, for both lookups (#114).
func TestChoicesCarryWhyNothingCanStart(t *testing.T) {
	const why = "an agent is already running on it (issue, lap2:acme@hoopoe)"
	fake := &hubtest.Fake{Why: why, Item: model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: 215, URL: "u215"}}
	c, _ := serve(t, sockPath(t), fake)
	ctx := t.Context()
	if cs, got, err := c.MenuChoices(ctx, "u215"); err != nil || len(cs) != 0 || got != why {
		t.Errorf("MenuChoices = %v, %q, %v", cs, got, err)
	}
	if it, cs, got, err := c.ItemChoices(ctx, "acme/r#215"); err != nil || it.Num != 215 || len(cs) != 0 || got != why {
		t.Errorf("ItemChoices = %+v, %v, %q, %v", it, cs, got, err)
	}
}

// ExplainItem carries every task's rules, auto rules and placement, the
// stage, the blockers and the comment commands' rules across the wire.
func TestExplainItemRoundTrips(t *testing.T) {
	want := dispatch.Explanation{
		Tasks: []dispatch.TaskRules{{
			Task: dispatch.TaskReview, Meets: false,
			Rules:    []model.Rule{{Text: "Not a draft", Met: true}, {Text: "Its author acted last", Detail: "last: wayne"}},
			Auto:     []model.Rule{{Text: "auto = true", Met: true}},
			Cmd:      "/uf.review-pr {num}",
			NoTarget: "every checkout of acme/r is busy (2 on mini2)",
		}, {Task: dispatch.TaskCI, Meets: true, Rules: []model.Rule{{Text: "A check failed", Met: true}}, Target: "mini2:acme@x"}},
		Stage:    dispatch.Stage{Kind: dispatch.StageNeedsYou, Task: dispatch.TaskReview, Reason: "2/2 rounds"},
		Blockers: []string{"an agent is already running on it (ci, lap1:acme@y)"},
		Comments: []dispatch.CommentRules{{Name: "fs-review", Text: "/fs-review", Suggested: false,
			Rules: []model.Rule{{Text: "[comments.fs-review] orgs/repos cover acme/r", Met: true}, {Text: "fullsend waits", Detail: ""}}}},
	}
	fake := &hubtest.Fake{Item: model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 9, URL: "u9"}, Explained: want}
	c, _ := serve(t, sockPath(t), fake)
	it, got, err := c.ExplainItem(t.Context(), "acme/r#9")
	if err != nil || it.Num != 9 || !reflect.DeepEqual(got, want) {
		t.Errorf("ExplainItem = %+v, %+v, %v\nwant %+v", it, got, err, want)
	}
}

func TestErrorsKeepTheirMeaning(t *testing.T) {
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake)
	ctx := t.Context()

	fake.Err = hub.ErrNoDispatch
	if _, err := c.Dispatch(ctx, dispatch.TaskCI, "u1"); !errors.Is(err, hub.ErrNoDispatch) {
		t.Errorf("Dispatch err = %v, want ErrNoDispatch", err)
	}
	fake.Err = hub.ErrNoFleet
	if err := c.FleetRetry(ctx); !errors.Is(err, hub.ErrNoFleet) {
		t.Errorf("FleetRetry err = %v, want ErrNoFleet", err)
	}
	fake.Err = hub.ErrNoToolkit
	if _, err := c.ToolkitRollout(ctx, "uf", ""); !errors.Is(err, hub.ErrNoToolkit) {
		t.Errorf("ToolkitRollout err = %v, want ErrNoToolkit", err)
	}
	// Other errors arrive as the hub's own message, ready to show.
	fake.Err = errors.New("gh-hud pid 42 owns dispatch (read-only here)")
	if _, err := c.Enqueue(ctx, dispatch.TaskCI, "u1"); err == nil || err.Error() != fake.Err.Error() {
		t.Errorf("Enqueue err = %v", err)
	}
}

func TestSubscribeSkipsUnchangedSnapshots(t *testing.T) {
	fake := &hubtest.Fake{Snaps: make(chan hub.Snapshot, 1), Events: make(chan hub.Event, 1)}
	res := &model.FetchResult{User: "me", Items: []model.Item{{Kind: model.KindPR, URL: "u1", Title: "one"}}}
	c, _ := serve(t, sockPath(t), fake)
	snaps, events := c.Subscribe(t.Context())
	next := func(what string) hub.Snapshot {
		t.Helper()
		select {
		case s := <-snaps:
			return s
		case <-time.After(5 * time.Second):
			t.Fatalf("no snapshot: %s", what)
		}
		return hub.Snapshot{}
	}

	fake.Snaps <- hub.Snapshot{Seq: 1, Res: res}
	first := next("first")
	if first.Res.Items[0].Title != "one" {
		t.Errorf("first = %+v", first)
	}
	fake.Snaps <- hub.Snapshot{Seq: 2, Res: res} // only Seq changed: not sent
	select {
	case s := <-snaps:
		t.Errorf("unchanged snapshot sent: %+v", s)
	case <-time.After(100 * time.Millisecond):
	}
	fake.Snaps <- hub.Snapshot{Seq: 3, Res: res, Fetching: true}
	if s := next("changed"); !s.Fetching || s.Seq <= first.Seq {
		t.Errorf("changed = %+v (first seq %d)", s, first.Seq)
	}

	fake.Events <- hub.Event{Kind: hub.EventNotice, Text: "merged a/r#2"}
	select {
	case e := <-events:
		if e.Kind != hub.EventNotice || e.Text != "merged a/r#2" {
			t.Errorf("event = %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Error("no event")
	}
}

// TestSubscribeSurvivesAHubRestart restarts the hub on the same socket
// with its sequence back at 1: the client reconnects, says so, and keeps
// its own sequence increasing.
func TestSubscribeSurvivesAHubRestart(t *testing.T) {
	path := sockPath(t)
	first := &hubtest.Fake{Snaps: make(chan hub.Snapshot, 1)}
	first.Snaps <- hub.Snapshot{Seq: 50, Follower: "first"}
	c, stop := serve(t, path, first)

	snaps, events := c.Subscribe(t.Context())
	before := <-snaps
	stop()
	waitFor(t, "lost notice", func() bool {
		select {
		case e := <-events:
			return e.Text == "lost the hub; reconnecting…"
		default:
			return false
		}
	})

	second := &hubtest.Fake{Snaps: make(chan hub.Snapshot, 1)}
	second.Snaps <- hub.Snapshot{Seq: 1, Follower: "second"}
	serve(t, path, second) // the old socket file is stale and replaced
	var after hub.Snapshot
	select {
	case after = <-snaps:
	case <-time.After(10 * time.Second):
		t.Fatal("no snapshot after restart")
	}
	if after.Follower != "second" || after.Seq <= before.Seq {
		t.Errorf("after restart: %+v (before seq %d)", after, before.Seq)
	}
	waitFor(t, "reconnected notice", func() bool {
		select {
		case e := <-events:
			return e.Text == "reconnected to the hub"
		default:
			return false
		}
	})
}

func TestListenRefusesALiveHub(t *testing.T) {
	path := sockPath(t)
	serve(t, path, &hubtest.Fake{})
	if _, err := ListenUnix(path); !errors.Is(err, ErrHubRunning) {
		t.Errorf("second listen err = %v, want ErrHubRunning", err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if perm := fi.Mode().Perm(); perm != 0o600 {
		t.Errorf("socket mode = %o, want 600", perm)
	}
}

// TestEmptyFirstSnapshotIsSent guards against the dedupe swallowing a
// new hub's first, empty snapshot, which left subscribers waiting.
func TestEmptyFirstSnapshotIsSent(t *testing.T) {
	fake := &hubtest.Fake{Snaps: make(chan hub.Snapshot, 1)}
	fake.Snaps <- hub.Snapshot{}
	c, _ := serve(t, sockPath(t), fake)
	snaps, _ := c.Subscribe(t.Context())
	select {
	case <-snaps:
	case <-time.After(5 * time.Second):
		t.Fatal("empty first snapshot not sent")
	}
}

func TestListenRejectsALongPath(t *testing.T) {
	long := filepath.Join(t.TempDir(), strings.Repeat("d", 100), SocketName)
	if _, err := ListenUnix(long); err == nil || !strings.Contains(err.Error(), "shorter --state-dir") {
		t.Errorf("err = %v", err)
	}
}

func TestNoHubAnswers(t *testing.T) {
	c := DialUnix(sockPath(t))
	if _, err := c.Fetch(t.Context()); err == nil {
		t.Error("Fetch succeeded with no hub")
	}
	if s := c.Snapshot(); s.Seq != 0 {
		t.Errorf("Snapshot with no hub = %+v", s)
	}
}

// TestRealHubEndToEnd serves a real hub (no dispatcher) and drives it
// through the client: the first fetch arrives by subscription, and a
// refresh asked over the socket fetches again.
func TestRealHubEndToEnd(t *testing.T) {
	fetches := make(chan struct{}, 8)
	h := hub.New(hub.Options{
		Config: &config.Config{RefreshSecs: 3600},
		Fetch: func(context.Context) *model.FetchResult {
			fetches <- struct{}{}
			return &model.FetchResult{User: "me", Items: []model.Item{{Kind: model.KindPR, Repo: "a/r", Num: 1, URL: "u1"}}}
		},
	})
	ctx := t.Context()
	go h.Run(ctx)
	c, _ := serve(t, sockPath(t), h)

	snaps, _ := c.Subscribe(ctx)
	waitFor(t, "first fetch", func() bool {
		select {
		case s := <-snaps:
			return s.Res != nil && len(s.Res.Items) == 1 && s.Res.Items[0].Ref() == "a/r#1"
		default:
			return false
		}
	})
	<-fetches
	if err := c.Refresh(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-fetches:
	case <-time.After(5 * time.Second):
		t.Fatal("refresh over the socket did not fetch")
	}
	if _, err := c.Dispatch(ctx, dispatch.TaskCI, "u1"); !errors.Is(err, hub.ErrNoDispatch) {
		t.Errorf("Dispatch without a dispatcher: %v", err)
	}
}

func TestViewersSendTheContent(t *testing.T) {
	when := time.Date(2026, 11, 15, 12, 0, 0, 0, time.UTC)
	fake := &hubtest.Fake{
		Pane: "$ go test ./...\nok\n",
		Talk: hub.Transcript{Omitted: 3, Messages: []hub.TranscriptMessage{{
			Role:    "assistant",
			Created: when,
			Parts:   []hub.TranscriptPart{{Text: "Running the tests."}, {Tool: "bash", Text: "go test ./...", Failed: true}},
		}}},
	}
	c, stop := serve(t, sockPath(t), fake)
	defer stop()
	ctx := t.Context()

	text, err := c.ReadPane(ctx, "run1", "", 50)
	if err != nil || text != fake.Pane {
		t.Errorf("ReadPane = %q, %v", text, err)
	}
	got, err := c.Transcript(ctx, "run1", 20)
	if err != nil || !reflect.DeepEqual(got, fake.Talk) {
		t.Errorf("Transcript =\n%+v, %v\nwant\n%+v", got, err, fake.Talk)
	}
	if want := []string{"ReadPane run1  50", "Transcript run1 20"}; !slices.Equal(fake.Calls, want) {
		t.Errorf("calls = %q, want %q", fake.Calls, want)
	}

	// The dispatcher's reasons arrive as they are.
	fake.Err = errors.New("run finished and its pane is closed")
	if _, err := c.ReadPane(ctx, "run1", "", 50); err == nil || !strings.Contains(err.Error(), "run finished and its pane is closed") {
		t.Errorf("a closed pane: %v", err)
	}
}

// A nudge's status and outcome cross the wire whole; nudging off is
// FAILED_PRECONDITION, and the snapshot says whether it's on.
func TestNudgeRoundTrips(t *testing.T) {
	last := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	next := last.Add(24 * time.Hour)
	fake := &hubtest.Fake{
		Snap: hub.Snapshot{Seq: 1, Nudge: true},
		NudgeSt: slacknotify.Status{Ref: "o/r#7", Routes: []string{"webhook:fullsend"}, LastNudged: &last,
			LastRoutes: []string{"webhook:fullsend"}, LastByHand: true, Nudges: 3, HistoryDays: 30,
			Requested: true, Queued: true, QueuedError: "503", NextReminder: &next, RemindAfter: "24h0m0s"},
		Nudged: slacknotify.Result{Ref: "o/r#7", State: slacknotify.Sent, SentAt: &last, Routes: []string{"webhook:fullsend"}},
	}
	c, _ := serve(t, sockPath(t), fake)
	ctx := t.Context()
	if !c.Snapshot().Nudge {
		t.Error("snapshot lost nudge")
	}
	st, err := c.NudgeStatus(ctx, "https://github.com/o/r/pull/7")
	if err != nil || !reflect.DeepEqual(st, fake.NudgeSt) {
		t.Errorf("NudgeStatus = %+v, %v", st, err)
	}
	r, err := c.Nudge(ctx, "o/r#7")
	if err != nil || !reflect.DeepEqual(r, fake.Nudged) {
		t.Errorf("Nudge = %+v, %v", r, err)
	}
	fake.Err = slacknotify.ErrOff
	if _, err := c.Nudge(ctx, "o/r#7"); err == nil || !strings.Contains(err.Error(), "[slack_notify]") {
		t.Errorf("off: %v", err)
	}
}

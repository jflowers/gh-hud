package hub

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/notify"
	"github.com/jflowers/gh-hud/internal/releases"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

func texts(alerts []Alert) []string {
	var out []string
	for _, a := range alerts {
		out = append(out, a.Text)
	}
	return out
}

func on() *config.Config { return &config.Config{Notify: true, BlockedNotifySecs: 600} }

func readyPR(num int) model.Item {
	return model.Item{Kind: model.KindPR, Cats: model.CatMy | model.CatReady, Repo: "acme/r", Num: num}
}

func TestRunsSeedsThenAlerts(t *testing.T) {
	a := NewAlerter(on())
	done := time.Now()
	if got := a.Runs([]dispatch.Run{{ID: "old", Status: dispatch.RunOK, FinishedAt: &done}}); got != nil {
		t.Fatalf("first refresh must only seed, got %q", texts(got))
	}
	got := a.Runs([]dispatch.Run{
		{ID: "new", Task: dispatch.TaskFeedback, Ref: "acme/r#5", Machine: "lap1", Workspace: "acme@oak", Status: dispatch.RunFailed, Reason: "UnknownError", FinishedAt: &done},
		{ID: "live", Status: dispatch.RunRunning},
		{ID: "old", Status: dispatch.RunOK, FinishedAt: &done},
	})
	want := []string{"✗ feedback acme/r#5 failed on lap1:acme@oak: UnknownError"}
	if !reflect.DeepEqual(texts(got), want) {
		t.Errorf("alerts = %q, want %q", texts(got), want)
	}
	if got[0].Type != AlertRunFinished || got[0].Run == nil || got[0].Run.ID != "new" {
		t.Errorf("alert = %+v", got[0])
	}
}

func TestToolkitSeedsThenAlerts(t *testing.T) {
	a := NewAlerter(on())
	snap := func(rs ...toolkit.Rollout) toolkit.Snapshot { return toolkit.Snapshot{Rollouts: rs} }
	old := toolkit.Rollout{ID: "uf@0.22.0", Tool: "uf", Version: "0.22.0", From: "0.21.0", Stage: toolkit.StageProposed}
	if got := a.Toolkit(snap(old)); got != nil {
		t.Fatalf("first look must only seed, got %q", texts(got))
	}
	aq := toolkit.Rollout{ID: "aq@0.5.0", Tool: "aq", Version: "0.5.0", From: "0.4.2", Stage: toolkit.StageProposed}
	running := toolkit.Rollout{ID: "gaze@2.4.0", Tool: "gaze", Stage: toolkit.StagePin}
	got := a.Toolkit(snap(aq, running, old))
	want := []string{"aq 0.5.0 released (the fleet runs 0.4.2): its rollout waits for your go-ahead"}
	if !reflect.DeepEqual(texts(got), want) {
		t.Errorf("alerts = %q, want %q", texts(got), want)
	}
	if got[0].Type != AlertToolRelease || got[0].Ref != "aq@0.5.0" {
		t.Errorf("alert = %+v", got[0])
	}
	if got := a.Toolkit(snap(aq, running, old)); got != nil {
		t.Errorf("alerted twice: %q", texts(got))
	}
}

func TestToolkitTargetsAlertOnceEach(t *testing.T) {
	a := NewAlerter(on())
	snap := func(rs ...toolkit.Rollout) toolkit.Snapshot { return toolkit.Snapshot{Rollouts: rs} }
	held := toolkit.TargetRun{Target: "acme/agents", Status: toolkit.StatusHeld, Held: true, Branch: "origin/chore/toolkit-gaze-2.4.0"}
	refused := toolkit.TargetRun{Target: "acme/app", Status: toolkit.StatusRefused, Detail: "would downgrade: gaze"}
	fine := toolkit.TargetRun{Target: "acme/lib", Status: toolkit.StatusOpened, URL: "https://github.com/acme/lib/pull/2", PRState: toolkit.PROpen}
	r := toolkit.Rollout{ID: "gaze@2.4.0", Tool: "gaze", Version: "2.4.0", Stage: toolkit.StageTrack, Targets: []toolkit.TargetRun{held, fine}}
	if got := a.Toolkit(snap(r)); got != nil {
		t.Fatalf("first look must only seed, got %q", texts(got))
	}
	r.Targets = append(r.Targets, refused)
	got := a.Toolkit(snap(r))
	if want := []string{"gaze 2.4.0 on acme/app refused: would downgrade: gaze"}; !reflect.DeepEqual(texts(got), want) {
		t.Fatalf("alerts = %q, want %q", texts(got), want)
	}
	if got[0].Type != AlertToolkitTarget || got[0].Ref != "gaze@2.4.0" {
		t.Errorf("alert = %+v", got[0])
	}
	// The held branch gets a PR: news again, pointing at the PR.
	r.Targets[0].URL, r.Targets[0].PRState = "https://github.com/acme/agents/pull/3", toolkit.PROpen
	got = a.Toolkit(snap(r))
	if want := []string{"gaze 2.4.0 on acme/agents is held for a look: merge its PR once it looks right"}; !reflect.DeepEqual(texts(got), want) {
		t.Fatalf("alerts = %q, want %q", texts(got), want)
	}
	if got[0].Ref != "acme/agents#3" {
		t.Errorf("ref = %q", got[0].Ref)
	}
	if got := a.Toolkit(snap(r)); got != nil {
		t.Errorf("alerted twice: %q", texts(got))
	}
	r.Stage = toolkit.StageCancelled
	r.Targets = append(r.Targets, toolkit.TargetRun{Target: "acme/x", Status: toolkit.StatusFailed})
	if got := a.Toolkit(snap(r)); got != nil {
		t.Errorf("alerted on a cancelled rollout: %q", texts(got))
	}
}

func TestRunsTextVariants(t *testing.T) {
	long := strings.Repeat("x", 100)
	cases := []struct {
		run  dispatch.Run
		want string
	}{
		{dispatch.Run{Task: dispatch.TaskCI, Ref: "a/b#1", Workspace: "b", Status: dispatch.RunOK},
			"✓ ci a/b#1 succeeded on hub:b"},
		{dispatch.Run{Task: dispatch.TaskCI, Ref: "a/b#1", Workspace: "b", Status: dispatch.RunLeftWork, Left: []string{"dirty a.go", "unpushed 0ff46d8"}},
			"! ci a/b#1 left work behind on hub:b: 2 item(s) — press i on the row"},
		{dispatch.Run{Task: dispatch.TaskCI, Ref: "a/b#1", Workspace: "b", Status: dispatch.RunUnknown, Reason: long},
			"? ci a/b#1 outcome unknown on hub:b: " + strings.Repeat("x", 79) + "…"},
	}
	for _, c := range cases {
		if got := finishedText(c.run); got != c.want {
			t.Errorf("finishedText = %q, want %q", got, c.want)
		}
	}
}

func TestRunsTracksSeenWithAlertsOff(t *testing.T) {
	a := NewAlerter(&config.Config{})
	a.Runs(nil)
	if got := a.Runs([]dispatch.Run{{ID: "x", Status: dispatch.RunOK}}); got != nil {
		t.Fatalf("notify off must not alert, got %q", texts(got))
	}
	if !a.finished["x"] {
		t.Error("seen set not kept current with notify off")
	}
}

func TestItemsSeedsThenAlertsOncePerRef(t *testing.T) {
	a := NewAlerter(on())
	if got := a.Items("me", []model.Item{readyPR(1)}); got != nil {
		t.Fatalf("first fetch must only seed, got %q", texts(got))
	}
	items := []model.Item{readyPR(1), readyPR(2), readyPR(2), {Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 3}}
	want := []string{"acme/r#2 ready for maintainer review"}
	if got := a.Items("me", items); !reflect.DeepEqual(texts(got), want) {
		t.Errorf("alerts = %q, want %q", texts(got), want)
	}
	if got := a.Items("me", items); got != nil {
		t.Errorf("repeat fetch alerted again: %q", texts(got))
	}
}

func TestItemsIgnoresFailedFetch(t *testing.T) {
	a := NewAlerter(on())
	a.Items("me", nil)
	a.Items("", []model.Item{readyPR(1)}) // fetch without a user: no change
	if got := a.Items("me", []model.Item{readyPR(1)}); len(got) != 1 {
		t.Errorf("alerts = %q, want one", texts(got))
	}
}

func TestSessionsAlertsOncePerBlock(t *testing.T) {
	a := NewAlerter(on())
	now := time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)
	s := dispatch.Session{ID: "s1", Task: "feedback", Ref: "acme/r#5", Machine: "lap1", PaneID: "p3", Blocked: true, BlockedSince: now.Add(-5 * time.Minute)}

	if got := a.Sessions([]dispatch.Session{s}, now); got != nil {
		t.Fatalf("short block alerted: %q", texts(got))
	}
	got := a.Sessions([]dispatch.Session{s}, now.Add(6*time.Minute))
	want := []string{"feedback acme/r#5 needs input (blocked 11m0s on lap1, pane p3)"}
	if !reflect.DeepEqual(texts(got), want) {
		t.Fatalf("alerts = %q, want %q", texts(got), want)
	}
	if got := a.Sessions([]dispatch.Session{s}, now.Add(20*time.Minute)); got != nil {
		t.Errorf("same block alerted twice: %q", texts(got))
	}
	// Unblocked, then blocked again: a new block alerts again.
	a.Sessions(nil, now.Add(21*time.Minute))
	s.BlockedSince = now.Add(21 * time.Minute)
	if got := a.Sessions([]dispatch.Session{s}, now.Add(40*time.Minute)); len(got) != 1 {
		t.Errorf("new block alerts = %q, want one", texts(got))
	}
}

func TestSessionsSkipsUndispatchedAndDisabled(t *testing.T) {
	now := time.Now()
	old := now.Add(-time.Hour)
	undispatched := dispatch.Session{ID: "s", Blocked: true, BlockedSince: old}
	if got := NewAlerter(on()).Sessions([]dispatch.Session{undispatched}, now); got != nil {
		t.Errorf("undispatched session alerted: %q", texts(got))
	}
	cfg := on()
	cfg.BlockedNotifySecs = 0
	dispatched := dispatch.Session{ID: "s", Task: "ci", Blocked: true, BlockedSince: old}
	if got := NewAlerter(cfg).Sessions([]dispatch.Session{dispatched}, now); got != nil {
		t.Errorf("blocked_notify_secs = 0 still alerted: %q", texts(got))
	}
}

func TestPost(t *testing.T) {
	var got []string
	n := notify.Func(func(title, body string) { got = append(got, title+": "+body) })
	Post(n, []Alert{{Text: "one"}, {Text: "two"}})
	Post(nil, []Alert{{Text: "dropped"}})
	if want := []string{"gh-hud: one", "gh-hud: two"}; !reflect.DeepEqual(got, want) {
		t.Errorf("posted = %q, want %q", got, want)
	}
}

// A failed automatic Dewey reindex alerts once; one that ended before the
// hub started, a success, or a skip doesn't.
func TestWorkspacesAlertsReindexFailureOnce(t *testing.T) {
	start := time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)
	row := func(machine string, r *dispatch.ReindexResult) dispatch.CheckoutHealth {
		return dispatch.CheckoutHealth{Machine: machine, Workspace: "acme@oak", Dir: "/w/" + machine, LastReindex: r}
	}
	failed := &dispatch.ReindexResult{At: start.Add(time.Minute), Err: "dewey reindex: no embedder"}
	ws := []dispatch.CheckoutHealth{
		row("lap1", failed),
		row("", &dispatch.ReindexResult{At: start.Add(-time.Hour), Err: "old"}),
		row("lap2", &dispatch.ReindexResult{At: start.Add(time.Minute)}),
		row("lap3", &dispatch.ReindexResult{At: start.Add(time.Minute), Skipped: "dewey.lock held"}),
		row("lap4", nil),
	}
	a := NewAlerter(on())
	got := a.Workspaces(ws, start)
	if len(got) != 1 || got[0].Type != AlertReindexFailed || got[0].Ref != "lap1:acme@oak" ||
		got[0].Text != "Dewey reindex failed in lap1:acme@oak: dewey reindex: no embedder" {
		t.Fatalf("alerts = %+v", got)
	}
	if got := a.Workspaces(ws, start); len(got) != 0 {
		t.Errorf("repeated: %+v", got)
	}
	again := *failed
	again.At = start.Add(time.Hour) // the next teardown's reindex failed too
	if got := a.Workspaces([]dispatch.CheckoutHealth{row("lap1", &again)}, start); len(got) != 1 {
		t.Errorf("a later failure: %+v", got)
	}
	if got := NewAlerter(&config.Config{}).Workspaces(ws, start); len(got) != 0 {
		t.Errorf("notify off: %+v", got)
	}
}

// A failed upkeep alerts once per checkout and error: the hourly retry
// failing the same way isn't news, a success re-arms it, and a different
// error is news.
func TestWorkspacesAlertUpkeepFailures(t *testing.T) {
	start := time.Now()
	row := func(u *dispatch.UpkeepResult) dispatch.CheckoutHealth {
		return dispatch.CheckoutHealth{Machine: "lap2", Workspace: "uf@hoopoe", Repo: "unbound-force/dewey", Dir: "/w/uf@hoopoe/dewey", LastUpkeep: u}
	}
	fail := func(after time.Duration, err string) *dispatch.UpkeepResult {
		return &dispatch.UpkeepResult{At: start.Add(after), Err: err}
	}
	a := NewAlerter(&config.Config{Notify: true})
	got := a.Workspaces([]dispatch.CheckoutHealth{row(fail(time.Minute, "back up: push wip/hoopoe/x to origin: denied"))}, start)
	if len(got) != 1 || got[0].Type != AlertUpkeepFailed || got[0].Ref != "lap2:uf@hoopoe/dewey" ||
		got[0].Text != "Upkeep failed in lap2:uf@hoopoe/dewey: back up: push wip/hoopoe/x to origin: denied" {
		t.Fatalf("alerts = %+v", got)
	}
	if got := a.Workspaces([]dispatch.CheckoutHealth{row(fail(time.Hour, "back up: push wip/hoopoe/x to origin: denied"))}, start); len(got) != 0 {
		t.Errorf("the hourly retry failing the same way: %+v", got)
	}
	if got := a.Workspaces([]dispatch.CheckoutHealth{row(fail(2*time.Hour, "fetch upstream: no route"))}, start); len(got) != 1 {
		t.Errorf("a different failure: %+v", got)
	}
	_ = a.Workspaces([]dispatch.CheckoutHealth{row(&dispatch.UpkeepResult{At: start.Add(3 * time.Hour)})}, start)
	if got := a.Workspaces([]dispatch.CheckoutHealth{row(fail(4*time.Hour, "fetch upstream: no route"))}, start); len(got) != 1 {
		t.Errorf("failing again after a success: %+v", got)
	}
	if got := a.Workspaces([]dispatch.CheckoutHealth{row(fail(-time.Minute, "before the hub started"))}, start); len(got) != 0 {
		t.Errorf("a failure from before the hub started: %+v", got)
	}
}

// A worker's removal of what isn't the fleet's that kept work alerts once,
// naming the machine.
func TestWorkspacesAlertUnmanagedKept(t *testing.T) {
	start := time.Now()
	u := &dispatch.UpkeepResult{At: start.Add(time.Minute), Err: "kept, work found nowhere else: jflowers/x (jflowers/x: 1 uncommitted, 0 on no remote)"}
	row := dispatch.CheckoutHealth{Machine: "lap1", Workspace: "unmanaged", Dir: "~/Projects/github", Unmanaged: true, LastUpkeep: u}
	a := NewAlerter(&config.Config{Notify: true})
	got := a.Workspaces([]dispatch.CheckoutHealth{row}, start)
	if len(got) != 1 || got[0].Type != AlertUpkeepFailed || got[0].Ref != "lap1:~/Projects/github" ||
		got[0].Text != "Removing what isn't the fleet's on lap1: "+u.Err {
		t.Fatalf("alerts = %+v", got)
	}
	if got := a.Workspaces([]dispatch.CheckoutHealth{row}, start); len(got) != 0 {
		t.Errorf("again: %+v", got)
	}
}

// A machine's overlay sync that failed alerts once, naming the machine.
func TestWorkspacesAlertOverlaysFailed(t *testing.T) {
	start := time.Now()
	u := &dispatch.UpkeepResult{At: start.Add(time.Minute), Err: "no ghws root"}
	row := dispatch.CheckoutHealth{Machine: "lap1", Workspace: "overlays", Dir: "~/Projects/github/*/.uf/*", Unmanaged: true, LastUpkeep: u}
	a := NewAlerter(&config.Config{Notify: true})
	got := a.Workspaces([]dispatch.CheckoutHealth{row}, start)
	if len(got) != 1 || got[0].Ref != "lap1:~/Projects/github/*/.uf/*" || got[0].Text != "Overlay sync failed on lap1: no ghws root" {
		t.Fatalf("alerts = %+v", got)
	}
}

func TestReleaseDueAlertsOncePerAnswer(t *testing.T) {
	a := NewAlerter(on())
	answered := func(at time.Time, summary string) dispatch.Case {
		return dispatch.Case{ID: "release_due|acme/tool|v1.2.0", Kind: dispatch.CaseReleaseDue, Repo: "acme/tool",
			Decision: &dispatch.Decision{Kind: dispatch.DecideEscalate, Summary: summary, Decided: at}}
	}
	t0 := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	if got := a.ReleaseDue([]dispatch.Case{answered(t0, "old")}); got != nil {
		t.Fatalf("the first call only seeds, got %q", texts(got))
	}
	open := dispatch.Case{ID: "release_due|acme/lib|v0.3.0", Kind: dispatch.CaseReleaseDue, Repo: "acme/lib"}
	other := dispatch.Case{ID: "shared_failure|acme/tool|ci", Kind: dispatch.CaseSharedFailure, Decision: &dispatch.Decision{Summary: "x"}}
	if got := a.ReleaseDue([]dispatch.Case{answered(t0, "old"), open, other}); got != nil {
		t.Errorf("nothing new: %q", texts(got))
	}
	want := []string{"A release of acme/tool is due: Release v1.3.0 now: done"}
	got := a.ReleaseDue([]dispatch.Case{answered(t0.Add(time.Hour), "Release v1.3.0 now:\n  done")})
	if !reflect.DeepEqual(texts(got), want) || got[0].Type != AlertReleaseDue || got[0].Ref != "acme/tool" {
		t.Errorf("a new answer: %+v", got)
	}
	if got := a.ReleaseDue([]dispatch.Case{answered(t0.Add(time.Hour), "Release v1.3.0 now: done")}); got != nil {
		t.Errorf("alerted twice: %q", texts(got))
	}
	if r := []rune(clipText(strings.Repeat("é", 200), 10)); len(r) != 10 || r[9] != '…' {
		t.Errorf("clipText = %q", string(r))
	}
}

func TestReleaseDueQuietWithAlertsOff(t *testing.T) {
	a := NewAlerter(&config.Config{})
	a.ReleaseDue(nil)
	c := dispatch.Case{ID: "release_due|acme/tool|v1.2.0", Kind: dispatch.CaseReleaseDue, Repo: "acme/tool", Decision: &dispatch.Decision{Summary: "s"}}
	if got := a.ReleaseDue([]dispatch.Case{c}); got != nil {
		t.Errorf("notify off: %q", texts(got))
	}
}

func TestReleasesWaitingAlertsOncePerAttempt(t *testing.T) {
	a := NewAlerter(on())
	snap := func(ws ...releases.Waiting) releases.Snapshot {
		return releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/tool", Waiting: ws}}}
	}
	old := releases.Waiting{Repo: "acme/tool", RunID: 1, Attempt: 1, Tag: "v1.0.0", Actor: "jflowers", Reason: "x",
		Environments: []releases.PendingEnv{{ID: 7, Name: "release"}}}
	if got := a.ReleasesWaiting(snap(old)); got != nil {
		t.Fatalf("the first call only seeds, got %q", texts(got))
	}
	fresh := releases.Waiting{Repo: "acme/tool", RunID: 2, Attempt: 1, Tag: "v1.1.0", Actor: "mallory", Reason: "not cut by gh-hud",
		Environments: []releases.PendingEnv{{ID: 7, Name: "release"}}}
	got := a.ReleasesWaiting(snap(old, fresh))
	want := []string{"acme/tool v1.1.0 waits on your review (release), started by mallory: not cut by gh-hud"}
	if !reflect.DeepEqual(texts(got), want) || got[0].Type != AlertReleaseWaiting || got[0].Ref != "acme/tool" {
		t.Errorf("a new run: %+v", got)
	}
	if got := a.ReleasesWaiting(snap(old, fresh)); got != nil {
		t.Errorf("alerted twice: %q", texts(got))
	}
	rerun := fresh
	rerun.Attempt = 2
	if got := a.ReleasesWaiting(snap(rerun)); len(got) != 1 {
		t.Errorf("a re-run waits again: %q", texts(got))
	}
}

// TestAlerter_ReleasesWaiting: each call alerts only the attempts that
// started waiting since the last, and remembers exactly what waits now.
func TestAlerter_ReleasesWaiting(t *testing.T) {
	snap := func(ws ...releases.Waiting) releases.Snapshot {
		return releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/tool", Waiting: ws}}}
	}
	old := releases.Waiting{Repo: "acme/tool", RunID: 1, Attempt: 1, Tag: "v1.0.0", Actor: "jflowers", Reason: "x",
		Environments: []releases.PendingEnv{{ID: 7, Name: "release"}}}
	fresh := releases.Waiting{Repo: "acme/tool", RunID: 2, Attempt: 1, Actor: "mallory", Reason: "not cut by gh-hud",
		Environments: []releases.PendingEnv{{ID: 7, Name: "release"}}}
	cases := []struct {
		name         string
		cfg          *config.Config
		seed         []releases.Snapshot // the calls before; none: this call is the first
		next         releases.Snapshot
		wantText     string // "": no alert
		wantRemember []string
	}{
		{"the first call only seeds", on(), nil, snap(old), "", []string{"acme/tool|1|1"}},
		{"a new run alerts", on(), []releases.Snapshot{snap(old)}, snap(old, fresh),
			"acme/tool waits on your review (release), started by mallory: not cut by gh-hud", []string{"acme/tool|1|1", "acme/tool|2|1"}},
		{"a run that stopped waiting is forgotten", on(), []releases.Snapshot{snap(old, fresh)}, snap(fresh), "", []string{"acme/tool|2|1"}},
		{"alerts off remembers but stays quiet", &config.Config{}, []releases.Snapshot{snap(old)}, snap(old, fresh), "", []string{"acme/tool|1|1", "acme/tool|2|1"}},
	}
	for _, c := range cases {
		a := NewAlerter(c.cfg)
		for _, s := range c.seed {
			// Every seed here is the first call, which only seeds.
			if got := a.ReleasesWaiting(s); got != nil {
				t.Fatalf("%s: seeding alerted %q", c.name, texts(got))
			}
		}
		t.Run(c.name, func(t *testing.T) {
			got := a.ReleasesWaiting(c.next)
			switch {
			case c.wantText == "" && got != nil:
				t.Errorf("alerts = %q, want none", texts(got))
			case c.wantText != "" && (len(got) != 1 || got[0].Text != c.wantText || got[0].Type != AlertReleaseWaiting || got[0].Ref != "acme/tool"):
				t.Errorf("alerts = %+v, want one: %q", got, c.wantText)
			}
			if len(a.waiting) != len(c.wantRemember) {
				t.Errorf("remembered %v, want %v", a.waiting, c.wantRemember)
			}
			for _, k := range c.wantRemember {
				if !a.waiting[k] {
					t.Errorf("remembered %v, want %s among them", a.waiting, k)
				}
			}
		})
	}
}

// A pipeline step whose runner can't run alerts once per item, step and
// reason: again when the reason changes, and again if it comes back after
// clearing.
func TestRunnersDownAlertsOncePerReason(t *testing.T) {
	a := NewAlerter(on())
	down := dispatch.RunnerDown{Ref: "acme/r#7", Step: "issue", Runner: "claude", Why: "hub: claude is not logged in"}
	got := a.RunnersDown([]dispatch.RunnerDown{down})
	want := []string{"acme/r#7: the issue step didn't start: claude can't run: hub: claude is not logged in"}
	if !reflect.DeepEqual(texts(got), want) || got[0].Type != AlertRunnerUnavailable || got[0].Ref != "acme/r#7" {
		t.Fatalf("first = %+v", got)
	}
	if got := a.RunnersDown([]dispatch.RunnerDown{down}); got != nil {
		t.Errorf("same reason alerted again: %q", texts(got))
	}
	moved := down
	moved.Why = "hub: claude is not installed"
	if got := a.RunnersDown([]dispatch.RunnerDown{moved}); len(got) != 1 {
		t.Errorf("a new reason = %q, want one alert", texts(got))
	}
	a.RunnersDown(nil)
	if got := a.RunnersDown([]dispatch.RunnerDown{moved}); len(got) != 1 {
		t.Errorf("back after clearing = %q, want one alert", texts(got))
	}
	quiet := NewAlerter(&config.Config{})
	if got := quiet.RunnersDown([]dispatch.RunnerDown{down}); got != nil {
		t.Errorf("alerts off: %q", texts(got))
	}
}

// A pipeline choice that failed names no runner: the alert says the
// pipeline can't be chosen instead of quoting an empty one.
func TestRunnersDownAlert_ChoiceFailureNamesNoRunner(t *testing.T) {
	a := NewAlerter(on())
	down := dispatch.RunnerDown{Ref: "acme/app#2", Step: "issue", Why: "epic labels not confirmed"}
	got := a.RunnersDown([]dispatch.RunnerDown{down})
	want := []string{"acme/app#2: the issue step didn't start: its pipeline can't be chosen: epic labels not confirmed"}
	if !reflect.DeepEqual(texts(got), want) {
		t.Fatalf("alert = %q, want %q", texts(got), want)
	}
}

// TestRunnerUnavailableAlertsOncePerKey pins supervisor-claude-backend-
// FR-006: a case whose kind can't run alerts once, the key is
// (item, kind, code) — never the raw detail — so a retried failure with
// the same shape stays quiet within the hour while a different code is
// news, and an hour after the last alert the still-broken runner says
// so again.
func TestRunnerUnavailableAlertsOncePerKey(t *testing.T) {
	a := NewAlerter(on())
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	loggedOut := dispatch.Case{ID: "shared_failure|acme/r|OSV", Kind: dispatch.CaseSharedFailure,
		Repo: "acme/r", Check: "OSV", Waiting: true, WaitCode: "logged-out", WaitKind: "case",
		WaitReason: "claude isn't logged in: please /login"}

	// The first sighting alerts: waits live in the dispatcher's memory,
	// so a wait the first pass sees began after gh-hud started.
	got := a.RunnerUnavailable([]dispatch.Case{loggedOut}, t0)
	if len(got) != 1 || got[0].Type != AlertRunnerUnavailable || got[0].Ref != "acme/r OSV" {
		t.Fatalf("alerts = %+v, want one runner-unavailable on acme/r OSV", got)
	}
	if want := "the supervisor can't run acme/r OSV: claude isn't logged in: please /login"; got[0].Text != want {
		t.Errorf("text = %q, want %q", got[0].Text, want)
	}
	if last, ok := a.runnerFails["shared_failure|acme/r|OSV|case|logged-out"]; !ok || last != t0 {
		t.Errorf("runnerFails key = %v, ok = %v; want the first sighting at %v", last, ok, t0)
	}
	// The whole map after the first sighting: exactly one failure seen,
	// written at the first pass's time — nothing else tracked.
	if want := map[string]time.Time{"shared_failure|acme/r|OSV|case|logged-out": t0}; !reflect.DeepEqual(a.runnerFails, want) {
		t.Errorf("runnerFails = %v, want exactly %v", a.runnerFails, want)
	}

	// FR-006's scenario: the supervisor retries while still logged out
	// — a fresh wait, same key — and no second alert is raised.
	loggedOut.WaitReason = "claude isn't logged in: still down, retrying"
	if got := a.RunnerUnavailable([]dispatch.Case{loggedOut}, t0.Add(5*time.Minute)); got != nil {
		t.Errorf("re-alerted within the hour: %q", texts(got))
	}
	if last := a.runnerFails["shared_failure|acme/r|OSV|case|logged-out"]; last != t0 {
		t.Errorf("the retried failure rewrote the key: %v, want %v", last, t0)
	}

	// A different code is a separate key: news.
	rateLimited := loggedOut
	rateLimited.WaitCode, rateLimited.WaitReason = "rate-limited", "claude is rate-limited: usage limit reached"
	got = a.RunnerUnavailable([]dispatch.Case{rateLimited}, t0.Add(6*time.Minute))
	if len(got) != 1 || got[0].Type != AlertRunnerUnavailable {
		t.Fatalf("alerts = %+v, want the rate-limited key to alert separately", got)
	}

	// An hour after the last alert for a key, the still-broken runner
	// says so again.
	if got := a.RunnerUnavailable([]dispatch.Case{loggedOut}, t0.Add(61*time.Minute)); len(got) != 1 {
		t.Errorf("alerts after the hour = %q, want one", texts(got))
	}

	// A case that stopped waiting alerts nothing.
	healed := loggedOut
	healed.Waiting, healed.WaitReason = false, ""
	if got := a.RunnerUnavailable([]dispatch.Case{healed}, t0.Add(90*time.Minute)); got != nil {
		t.Errorf("healed case alerted: %q", texts(got))
	}

	// The seen set stays current as the window passes: the logged-out
	// key — last written by the 61-minute alert, 29 minutes ago —
	// survives, while the rate-limited key aged out of the prune sweep,
	// so the map holds only the failures of the last hour.
	if last := a.runnerFails["shared_failure|acme/r|OSV|case|logged-out"]; last != t0.Add(61*time.Minute) {
		t.Errorf("logged-out key = %v, want the 61-minute alert time %v", last, t0.Add(61*time.Minute))
	}
	if _, ok := a.runnerFails["shared_failure|acme/r|OSV|case|rate-limited"]; ok {
		t.Error("the rate-limited key outlived the hour it was allowed to silence")
	}
}

// The dedup window is also each key's life: a pass after the hour
// prunes the aged key, so a closed case's entry doesn't outlive its
// episode — the map holds live episodes only, never every case that
// ever waited.
func TestRunnerUnavailablePrunesAgedKeys(t *testing.T) {
	a := NewAlerter(on())
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	waiting := dispatch.Case{ID: "shared_failure|acme/r|OSV", Waiting: true, WaitCode: "oom", WaitKind: "case"}
	if got := a.RunnerUnavailable([]dispatch.Case{waiting}, t0); len(got) != 1 {
		t.Fatalf("alerts = %+v, want the first sighting to alert", got)
	}
	// The case closed; an hour passes with nothing waiting.
	a.RunnerUnavailable(nil, t0.Add(time.Hour))
	if len(a.runnerFails) != 0 {
		t.Errorf("runnerFails = %v, want the aged key pruned", a.runnerFails)
	}
	// The pruned map is empty as a whole, not just missing the key: the
	// sweep holds live episodes only.
	if !reflect.DeepEqual(a.runnerFails, map[string]time.Time{}) {
		t.Errorf("runnerFails = %v, want the empty map after the prune", a.runnerFails)
	}
}

// TestNoteRunnerFail_DedupWindow pins the seen-set primitive FR-006's
// alert pass leans on: the first sighting of a key is news, a sighting
// inside the hour is old news, and the hour's passing makes it news
// again. The map tracks every sighting either way.
func TestNoteRunnerFail_DedupWindow(t *testing.T) {
	a := NewAlerter(on())
	t0 := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	key := "shared_failure|acme/r|OSV|case|logged-out"

	if !a.noteRunnerFail(key, t0) {
		t.Fatal("the first sighting of a key must be news")
	}
	if want := map[string]time.Time{key: t0}; !reflect.DeepEqual(a.runnerFails, want) {
		t.Errorf("runnerFails = %v, want exactly %v", a.runnerFails, want)
	}
	if a.noteRunnerFail(key, t0.Add(5*time.Minute)) {
		t.Error("a sighting inside the hour is old news")
	}
	if last := a.runnerFails[key]; last != t0 {
		t.Errorf("the old-news sighting rewrote the key: %v, want %v", last, t0)
	}
	if !a.noteRunnerFail(key, t0.Add(61*time.Minute)) {
		t.Error("after the hour the key is news again")
	}
	if last := a.runnerFails[key]; last != t0.Add(61*time.Minute) {
		t.Errorf("runnerFails key = %v, want the fresh sighting at %v", last, t0.Add(61*time.Minute))
	}
}

// The seen set stays current with alerts off, so turning them on can't
// replay the hour that already passed.
func TestRunnerUnavailableTracksSeenWithAlertsOff(t *testing.T) {
	a := NewAlerter(&config.Config{})
	t0 := time.Now()
	waiting := dispatch.Case{ID: "shared_failure|acme/r|OSV", Waiting: true, WaitCode: "oom", WaitKind: "case"}
	if got := a.RunnerUnavailable([]dispatch.Case{waiting}, t0); got != nil {
		t.Fatalf("notify off: %q", texts(got))
	}
	a.SetConfig(on())
	if got := a.RunnerUnavailable([]dispatch.Case{waiting}, t0.Add(time.Minute)); got != nil {
		t.Errorf("turning alerts on replayed the seen failure: %q", texts(got))
	}

	// The body clips the reason to the 200 chars FR-006 names, on one
	// line.
	long := dispatch.Case{ID: "shared_failure|acme/b|ci", Repo: "acme/b", Check: "ci", Waiting: true,
		WaitCode: "generic-exec", WaitKind: "case", WaitReason: strings.Repeat("x", 500) + "\nnext line"}
	got := a.RunnerUnavailable([]dispatch.Case{long}, t0.Add(2*time.Minute))
	if len(got) != 1 {
		t.Fatalf("alerts = %q", texts(got))
	}
	if r := []rune(got[0].Text); len(r) > 200+len("the supervisor can't run acme/b ci: ") || strings.Contains(got[0].Text, "\n") {
		t.Errorf("text %d runes and multiline: %q", len(r), got[0].Text)
	}
	if !strings.HasSuffix(got[0].Text, "…") {
		t.Errorf("text = %q, want the clip's ellipsis", got[0].Text)
	}
}

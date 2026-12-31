package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch/testutil"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

func TestInferTasks(t *testing.T) {
	cases := []struct {
		name string
		it   model.Item
		want []Task
	}{
		{"no signals", model.Item{Kind: model.KindPR}, nil},
		{"conflict", model.Item{Kind: model.KindPR, Merge: "⚠️"}, []Task{TaskRebase}},
		{"ci fail", model.Item{Kind: model.KindPR, CI: model.CIFail}, []Task{TaskCI}},
		{"changes requested, a thread to answer", model.Item{Kind: model.KindPR, Cats: model.CatMy, Review: "❌", Thread: 1, ThreadOpen: 1}, []Task{TaskFeedback}},
		{"changes requested, all answered: the reviewer's turn", model.Item{Kind: model.KindPR, Cats: model.CatMy, Review: "❌"}, nil},
		{"threads on my pr", model.Item{Kind: model.KindPR, Cats: model.CatMy, Thread: 2, ThreadOpen: 2}, []Task{TaskFeedback}},
		{"threads all answered", model.Item{Kind: model.KindPR, Cats: model.CatMy, Thread: 2}, nil},
		{"reviewer acted after me", model.Item{Kind: model.KindPR, Cats: model.CatMy, Review: "❌", WaitingOn: "me"}, []Task{TaskFeedback}},
		{"clean my pr", model.Item{Kind: model.KindPR, Cats: model.CatMy, Review: "✅"}, nil},
		{"changes on someone elses pr", model.Item{Kind: model.KindPR, Review: "❌"}, nil},
		{"review requested alone no longer queues", model.Item{Kind: model.KindPR, Cats: model.CatRQ}, nil},
		{"queued review", model.Item{Kind: model.KindPR, Cats: model.CatRQ | model.CatQueue}, []Task{TaskReview}},
		{"issue", model.Item{Kind: model.KindIssue}, []Task{TaskIssue}},
		{"run has no tasks", model.Item{Kind: model.KindRun, CI: model.CIFail}, nil},
		{"combined pr", model.Item{Kind: model.KindPR, Merge: "⚠️", CI: model.CIFail, Cats: model.CatMy | model.CatRQ, Review: "❌", Thread: 1, ThreadOpen: 1}, []Task{TaskRebase, TaskCI, TaskFeedback}},
	}
	for _, tc := range cases {
		got := InferTasks(tc.it)
		if len(got) != len(tc.want) {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
				break
			}
		}
	}
}

func TestMenuTasks(t *testing.T) {
	cases := []struct {
		name string
		it   model.Item
		want []Task
	}{
		{"my clean pr offers a review", model.Item{Kind: model.KindPR, Cats: model.CatMy}, []Task{TaskReview}},
		{"my pr with feedback", model.Item{Kind: model.KindPR, Cats: model.CatMy, Thread: 1, ThreadOpen: 1}, []Task{TaskFeedback, TaskReview}},
		// What a finished feedback run leaves: changes still requested,
		// every thread resolved or answered. Only a review moves it on.
		{"answered changes-requested offers only a review", model.Item{Kind: model.KindPR, Cats: model.CatMy, Review: "❌", WaitingOn: "them"}, []Task{TaskReview}},
		{"others' pr not queued", model.Item{Kind: model.KindPR, Cats: model.CatRQ}, nil},
		{"queued review not doubled", model.Item{Kind: model.KindPR, Cats: model.CatMy | model.CatQueue}, []Task{TaskReview}},
		{"issue", model.Item{Kind: model.KindIssue, Cats: model.CatMy}, []Task{TaskIssue}},
	}
	for _, tc := range cases {
		if got := MenuTasks(tc.it); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
	// Auto-dispatch keeps using InferTasks: my own PRs are never reviewed
	// unasked.
	if got := InferTasks(model.Item{Kind: model.KindPR, Cats: model.CatMy}); len(got) != 0 {
		t.Errorf("InferTasks(my clean pr) = %v, want none", got)
	}
}

func TestSplitCommand(t *testing.T) {
	cases := []struct {
		name     string
		template string
		num      int
		wantName string
		wantArgs []string
		wantErr  bool
	}{
		{"pr command", "/uf.address-feedback {num}", 123, "uf.address-feedback", []string{"123"}, false},
		{"issue command", "/uf.run-pipeline-plan #{num}", 42, "uf.run-pipeline-plan", []string{"#42"}, false},
		{"no leading slash", "plain {num}", 7, "plain", []string{"7"}, false},
		{"extra args", "/cmd a b {num}", 3, "cmd", []string{"a", "b", "3"}, false},
		{"no placeholder", "/cmd", 9, "cmd", nil, false},
		{"empty", "", 1, "", nil, true},
		{"only spaces", "   ", 1, "", nil, true},
	}
	for _, tc := range cases {
		name, args, err := splitCommand(tc.template, tc.num)
		if tc.wantErr {
			if err == nil {
				t.Errorf("%s: expected error", tc.name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if name != tc.wantName {
			t.Errorf("%s: name %q want %q", tc.name, name, tc.wantName)
		}
		if strings.Join(args, ",") != strings.Join(tc.wantArgs, ",") {
			t.Errorf("%s: args %v want %v", tc.name, args, tc.wantArgs)
		}
	}
}

func TestSanitize(t *testing.T) {
	cases := []struct{ in, want string }{
		{"owner/repo#12", "owner-repo-12"},
		{"fullsend-ai/fullsend#33", "fullsend-ai-fullsend-33"},
		{"a.b_c-d", "a.b_c-d"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := sanitize(tc.in); got != tc.want {
			t.Errorf("sanitize(%q) = %q want %q", tc.in, got, tc.want)
		}
	}
}

func TestFingerprint(t *testing.T) {
	it := model.Item{Repo: "o/r", Num: 5, UpdatedAt: time.Unix(1700000000, 0)}
	if got := fingerprint(TaskRebase, it); got != "rebase|o/r#5|1700000000" {
		t.Errorf("fingerprint = %q", got)
	}
}

// gitRun runs git in dir with a test identity and no commit signing.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	argv := append([]string{"-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false"}, args...)
	cmd := exec.Command("git", argv...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v (in %s): %v\n%s", args, dir, err, out)
	}
	return string(out)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setupClone creates an "upstream" repo with one commit on main plus a clone
// whose origin remote is named "upstream", mirroring the ghws fork convention.
func setupClone(t *testing.T) (upstream, work string) {
	t.Helper()
	base := t.TempDir()
	upstream = filepath.Join(base, "upstream")
	if err := os.MkdirAll(upstream, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, upstream, "init", "-b", "main")
	writeFile(t, filepath.Join(upstream, "a.txt"), "one\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-m", "c1")
	work = filepath.Join(base, "work")
	gitRun(t, base, "clone", "--origin", "upstream", upstream, work)
	return upstream, work
}

func newTestDispatcher(t *testing.T, dirty string) *Dispatcher {
	t.Helper()
	d, err := New(Options{Root: t.TempDir(), Dirty: dirty, StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	// Tests never ask GitHub: one that needs an answer sets its own ghQuery.
	// Without this, an epic refresh shells out to the real gh, and when its
	// answer (always empty for acme/*) lands depends on gh and the network.
	d.ghQuery = func(context.Context, string, any) error { return errors.New("test: GitHub isn't reachable") }
	d.ghREST = func(context.Context, string, any) error { return errors.New("test: GitHub isn't reachable") }
	// Nor herdr: the host's own live agents (a fleet machine runs gh-hud's
	// agents) would land in busyDirs. A test that wants agents sets its own.
	d.busyAgents = func(context.Context, Machine) ([]herdrAgent, map[string]string, error) { return nil, nil, nil }
	// Nor for a lean feedback run's artifact step.
	noGH := errors.New("test: GitHub isn't reachable")
	d.leanTriage = triageGitHub{
		threads: func(context.Context, string, int) ([]prThread, error) { return nil, noGH },
		issue:   func(context.Context, string, int) (string, error) { return "", noGH },
		pull:    func(context.Context, string, int, bool) (pullState, error) { return pullState{}, noGH },
	}
	// Nor the real home: the org-names rule is written by its own tests.
	d.prepareRules = func(context.Context, Machine) error { return nil }
	// Nor the host's opencode database: a test that wants a run's session
	// tree sets its own.
	d.sessionTree = func(context.Context, Machine, string, string) ([]string, error) { return nil, nil }
	// Cleanups run last-in first-out: wait for background epic work (a
	// reread a test's body change set off) before the temp dirs go.
	t.Cleanup(d.epicWork.Wait)
	return d
}

func TestPreflightClean(t *testing.T) {
	_, work := setupClone(t)
	d := newTestDispatcher(t, "refuse")
	stash, err := d.preflight(context.Background(), d.localMachine(), work, TaskRebase, "acme/r#1")
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if stash != "" {
		t.Errorf("stash = %q, want none", stash)
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Errorf("branch = %q, want main", got)
	}
}

func TestPreflightOtherBranch(t *testing.T) {
	_, work := setupClone(t)
	gitRun(t, work, "checkout", "-b", "feat/x")
	d := newTestDispatcher(t, "refuse")
	if _, err := d.preflight(context.Background(), d.localMachine(), work, TaskFeedback, "acme/r#5"); err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Errorf("branch = %q, want main", got)
	}
}

func TestPreflightDirtyRefuse(t *testing.T) {
	_, work := setupClone(t)
	writeFile(t, filepath.Join(work, "wip.txt"), "wip\n")
	d := newTestDispatcher(t, "refuse")
	_, err := d.preflight(context.Background(), d.localMachine(), work, TaskRebase, "acme/r#2")
	if err == nil || !strings.Contains(err.Error(), "dirty checkout") {
		t.Fatalf("want dirty refusal, got %v", err)
	}
}

func TestPreflightStash(t *testing.T) {
	_, work := setupClone(t)
	writeFile(t, filepath.Join(work, "wip.txt"), "wip\n")
	d := newTestDispatcher(t, "stash")
	stash, err := d.preflight(context.Background(), d.localMachine(), work, TaskRebase, "acme/r#3")
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if !strings.HasPrefix(stash, "gh-hud/rebase/") {
		t.Errorf("stash = %q", stash)
	}
	if list := gitRun(t, work, "stash", "list"); !strings.Contains(list, stash) {
		t.Errorf("stash list %q missing %q", list, stash)
	}
	if status := strings.TrimSpace(gitRun(t, work, "status", "--porcelain")); status != "" {
		t.Errorf("worktree not clean: %q", status)
	}
}

func TestPreflightStashTracked(t *testing.T) {
	_, work := setupClone(t)
	writeFile(t, filepath.Join(work, "a.txt"), "modified\n")
	d := newTestDispatcher(t, "stash-tracked")
	stash, err := d.preflight(context.Background(), d.localMachine(), work, TaskCI, "acme/r#4")
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if !strings.HasPrefix(stash, "gh-hud/ci/") {
		t.Errorf("stash = %q", stash)
	}
	if status := strings.TrimSpace(gitRun(t, work, "status", "--porcelain")); status != "" {
		t.Errorf("worktree not clean: %q", status)
	}
}

func TestPreflightDiverged(t *testing.T) {
	upstream, work := setupClone(t)
	writeFile(t, filepath.Join(upstream, "u.txt"), "up\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-m", "up2")
	writeFile(t, filepath.Join(work, "local.txt"), "loc\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-m", "loc2")
	d := newTestDispatcher(t, "refuse")
	_, err := d.preflight(context.Background(), d.localMachine(), work, TaskRebase, "acme/r#6")
	if err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("want sync failure for diverged main, got %v", err)
	}
}

func TestPreflightUnfetchedUpstream(t *testing.T) {
	// ghws instances start with only origin fetched: the upstream remote
	// exists but has no refs. Preflight must ask the remote for its
	// default branch, fetch it, and sync.
	upstream, _ := setupClone(t)
	inst := filepath.Join(t.TempDir(), "inst")
	gitRun(t, filepath.Dir(inst), "clone", upstream, inst)
	gitRun(t, inst, "remote", "add", "upstream", upstream)
	writeFile(t, filepath.Join(upstream, "a.txt"), "two\n")
	gitRun(t, upstream, "commit", "-am", "c2")

	d := newTestDispatcher(t, "refuse")
	if _, err := d.preflight(context.Background(), d.localMachine(), inst, TaskCI, "acme/r#7"); err != nil {
		t.Fatalf("preflight with unfetched upstream: %v", err)
	}
	if got := strings.TrimSpace(gitRun(t, inst, "rev-parse", "HEAD")); got != strings.TrimSpace(gitRun(t, upstream, "rev-parse", "HEAD")) {
		t.Error("instance not fast-forwarded to upstream/main")
	}
}

func TestSymrefBranch(t *testing.T) {
	out := "ref: refs/heads/trunk\tHEAD\n0123abcd\tHEAD\n"
	if got := symrefBranch(out); got != "trunk" {
		t.Errorf("symrefBranch = %q, want trunk", got)
	}
	if got := symrefBranch("0123abcd\tHEAD\n"); got != "" {
		t.Errorf("no symref: got %q, want empty", got)
	}
}

func TestPreflightNoUpstream(t *testing.T) {
	solo := filepath.Join(t.TempDir(), "solo")
	if err := os.MkdirAll(solo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, solo, "init", "-b", "main")
	d := newTestDispatcher(t, "refuse")
	_, err := d.preflight(context.Background(), d.localMachine(), solo, TaskCI, "acme/r#7")
	if err == nil || !strings.Contains(err.Error(), "no upstream remote") {
		t.Fatalf("want no-upstream refusal, got %v", err)
	}
}

func TestStateRoundtrip(t *testing.T) {
	dir := t.TempDir()
	d1, err := New(Options{Root: "/tmp/ghws", StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	code := 3
	d1.records = append(d1.records, Record{
		Task: TaskCI, Ref: "acme/r#9", Repo: "acme/r", Num: 9,
		Dir: "/tmp/w", PID: 4242, Log: "/tmp/l.log",
		Title: "gh-hud ▸ ci acme/r#9", ExitCode: &code,
	})
	d1.mu.Lock()
	_ = d1.saveStateLocked()
	d1.mu.Unlock()

	d2, err := New(Options{Root: "/tmp/ghws", StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if len(d2.records) != 1 {
		t.Fatalf("records = %d, want 1", len(d2.records))
	}
	got := d2.records[0]
	if got.Ref != "acme/r#9" || got.Task != TaskCI || got.PID != 4242 || got.ExitCode == nil || *got.ExitCode != 3 {
		t.Errorf("roundtripped record = %+v", got)
	}
}

func TestAutoDispatchSkips(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = map[string]config.TaskConfig{
		"rebase": {Command: "/uf.rebase-pr {num}", Auto: true},
	}
	it := model.Item{Kind: model.KindPR, Merge: "⚠️", Repo: "acme/r", Num: 7, UpdatedAt: time.Now()}

	// No local index and no machines: nothing happens.
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); got != nil {
		t.Errorf("no index: got %v", got)
	}

	// Empty (non-nil) index: no checkout to dispatch into.
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix

	// Fingerprint match for the same item state: no dispatch, one notice
	// that the pipeline stopped, then silence.
	done := 0
	d.records = append(d.records, Record{
		Task: TaskRebase, Ref: "acme/r#7", StartedAt: time.Now().Add(-time.Hour),
		Fingerprint: fingerprint(TaskRebase, it), ExitCode: &done,
	})
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); len(got) != 1 || !strings.Contains(got[0], "nothing changed") {
		t.Errorf("fingerprint skip: got %v", got)
	}
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); len(got) != 0 {
		t.Errorf("fingerprint skip, second pass: got %v", got)
	}

	// Same task+ref started recently: skipped even with a stale fingerprint.
	d.records = []Record{{Task: TaskRebase, Ref: "acme/r#7", StartedAt: time.Now(), Fingerprint: "stale"}}
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); len(got) != 0 {
		t.Errorf("recent-start skip: got %v", got)
	}

	// Task not marked auto: skipped.
	d.records = nil
	d.opts.Tasks["rebase"] = config.TaskConfig{Command: "/uf.rebase-pr {num}"}
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); len(got) != 0 {
		t.Errorf("non-auto skip: got %v", got)
	}
}

// A still-missing queued entry stays quiet on the passes after the one that
// logged it (FR-003, scenario "Second pass still missing"): the missing line
// is edge-triggered, so a long gap in the refresh reads as one line, not one
// per auto pass. The first pass pins the line the second must not repeat.
func TestAutoDispatch_QueuedMissingNotEveryPass(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	// Both passes see a refresh without the queued ref.
	missing := []model.Item{trainPR(2)}
	d.AutoDispatch(context.Background(), missing)
	want := "queued review acme/r#1 missing: not in the latest refresh"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("first pass logged %q, want exactly one line %q", logs, want)
	}
	n := len(logs)
	d.AutoDispatch(context.Background(), missing)
	if len(logs) != n {
		t.Errorf("second pass added %d lines %q, want none", len(logs)-n, logs[n:])
	}
}

// A missing transition whose hub last fetch was incomplete carries that
// fetch's diagnostics as correlational context (FR-005, scenario "Missing
// with known rate limit"): one failed section and one cut-short section,
// seeded the way the hub seeds them after a fetch, render through the
// shared formatter (design D6) and append to the same line — exactly the
// spec's example wording, ending with the cut-short counts. The cause is
// the last fetch's context, not a per-item proof: the queued ref plays no
// part in it.
func TestAutoDispatch_QueuedMissing_WithCause(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	// The hub's last fetch: one section failed, one section cut short.
	d.RecordRefreshDiagnostics(
		[]model.SectionError{{Section: "assigned-prs", Err: errors.New("rate limited")}},
		[]model.SectionCut{{Section: "queue-sweep", Shown: 50, Total: 87}},
	)
	// The refresh carried another PR, but not the queued one.
	d.AutoDispatch(context.Background(), []model.Item{trainPR(2)})
	want := "queued review acme/r#1 missing: not in the latest refresh (refresh: assigned-prs failed, queue-sweep cut short 50/87)"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("first pass logged %q, want exactly one line %q", logs, want)
	}
}

// A missing transition whose hub last fetch was complete carries no cause
// (FR-005, scenario "Missing with no cause on record"): the line is exactly
// the bare form — no parenthesised suffix, none invented — and the second
// pass over the still-missing entry adds nothing (FR-003's edge).
func TestAutoDispatch_QueuedMissing_NoCause(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	// The hub's last fetch was clean: no errors, nothing cut short.
	d.RecordRefreshDiagnostics(nil, nil)
	missing := []model.Item{trainPR(2)}
	d.AutoDispatch(context.Background(), missing)
	want := "queued review acme/r#1 missing: not in the latest refresh"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("first pass logged %q, want exactly one line %q", logs, want)
	}
	n := len(logs)
	d.AutoDispatch(context.Background(), missing)
	if len(logs) != n {
		t.Errorf("second pass added %d lines %q, want none", len(logs)-n, logs[n:])
	}
}

// RecordRefreshDiagnostics stores a defensive copy (FR-006): the slices a
// fetch hands it belong to that fetch, so a caller that mutates them
// afterwards — reusing the buffers, or a later edit racing the pass —
// cannot change what the next pass appends as the cause. The test seeds a
// fetch's diagnostics, rewrites the caller's slices, then drives the
// missing edge whose line carries the stored cause verbatim: the line
// names the fetch's sections, never the mutation.
func TestRecordRefreshDiagnostics_DefensiveCopy(t *testing.T) {
	d := newAutoPassDispatcher(t)
	var logs []string
	d.logf = func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}
	if err := d.Enqueue(TaskReview, trainPR(1)); err != nil {
		t.Fatal(err)
	}
	errs := []model.SectionError{{Section: "assigned-prs", Err: errors.New("rate limited")}}
	cuts := []model.SectionCut{{Section: "queue-sweep", Shown: 50, Total: 87}}
	d.RecordRefreshDiagnostics(errs, cuts)
	// The caller's slices are the caller's again: the stored copy must
	// see none of this.
	errs[0].Section = "mutated-prs"
	errs[0].Err = errors.New("caller edit")
	cuts[0] = model.SectionCut{Section: "mutated-sweep", Shown: 1, Total: 2}
	d.AutoDispatch(context.Background(), []model.Item{trainPR(2)})
	want := "queued review acme/r#1 missing: not in the latest refresh (refresh: assigned-prs failed, queue-sweep cut short 50/87)"
	if len(logs) != 1 || logs[0] != want {
		t.Fatalf("missing line = %q, want exactly one line carrying the fetch's cause %q", logs, want)
	}
}

func TestAutoWantsMine(t *testing.T) {
	tc := config.TaskConfig{Auto: true, Mine: true, Orgs: []string{"acme"}}
	minePR := model.Item{Kind: model.KindPR, Repo: "acme/r", Cats: model.CatMy}
	theirPR := model.Item{Kind: model.KindPR, Repo: "acme/r", Cats: model.CatRQ}
	assigned := model.Item{Kind: model.KindIssue, Repo: "acme/r", Tagged: true}
	mentioned := model.Item{Kind: model.KindIssue, Repo: "acme/r"}
	otherOrg := model.Item{Kind: model.KindPR, Repo: "other/r", Cats: model.CatMy}
	for _, c := range []struct {
		name string
		it   model.Item
		want bool
	}{
		{"my PR", minePR, true},
		{"their PR", theirPR, false},
		{"issue assigned to me", assigned, true},
		{"issue only mentioning me", mentioned, false},
		{"my PR outside orgs", otherOrg, false},
	} {
		if got := autoWants(tc, TaskFeedback, c.it); got != c.want {
			t.Errorf("%s: autoWants = %v, want %v", c.name, got, c.want)
		}
	}
	tc.Mine = false
	if !autoWants(tc, TaskReview, theirPR) {
		t.Error("without mine, others' PRs in orgs are covered")
	}
}

// A review someone asked for by mention runs outside [dispatch.review]'s
// orgs and repos, chore or not; only auto and exclude_repos stop it.
func TestAutoWantsAskedReview(t *testing.T) {
	tc := config.TaskConfig{Auto: true, Repos: []string{"fullsend-ai/fullsend"}, ExcludeRepos: []string{"fullsend-ai/excluded"}}
	ask := &model.ReviewAsk{By: "maint", Role: "maintain", At: time.Now()}
	pr := func(repo, title string, a *model.ReviewAsk) model.Item {
		return model.Item{Kind: model.KindPR, Repo: repo, Title: title, Cats: model.CatQueue, ReviewAsk: a}
	}
	for _, c := range []struct {
		name string
		task Task
		it   model.Item
		want bool
	}{
		{"asked, outside the repos", TaskReview, pr("fullsend-ai/agents", "fix", ask), true},
		{"asked chore", TaskReview, pr("fullsend-ai/agents", "chore: bump", ask), true},
		{"not asked, outside the repos", TaskReview, pr("fullsend-ai/agents", "fix", nil), false},
		{"asked, excluded", TaskReview, pr("fullsend-ai/excluded", "fix", ask), false},
		{"an ask doesn't widen other tasks", TaskRebase, pr("fullsend-ai/agents", "fix", ask), false},
	} {
		if got := autoWants(tc, c.task, c.it); got != c.want {
			t.Errorf("%s: autoWants = %v, want %v", c.name, got, c.want)
		}
	}
	tc.Auto = false
	if autoWants(tc, TaskReview, pr("fullsend-ai/agents", "fix", ask)) {
		t.Error("an ask doesn't start a review with auto off")
	}
}

func TestCheckoutPR(t *testing.T) {
	// A fake gh records its argv and checks out a branch the way
	// `gh pr checkout` would.
	_, work := setupClone(t)
	bin := t.TempDir()
	argv := filepath.Join(bin, "argv")
	writeFile(t, filepath.Join(bin, "gh"), "#!/bin/sh\necho \"$@\" >"+argv+"\nexec git checkout -q -b pr-head\n")
	if err := os.Chmod(filepath.Join(bin, "gh"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	d := newTestDispatcher(t, "refuse")
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 949}
	pc, err := d.checkoutPR(context.Background(), d.localMachine(), work, it)
	if err != nil {
		t.Fatalf("checkoutPR: %v", err)
	}
	if pc != (prCheckout{Branch: "pr-head", Created: true}) {
		t.Errorf("checkoutPR = %+v, want the new branch pr-head", pc)
	}
	data, err := os.ReadFile(argv)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.TrimSpace(string(data)), "pr checkout 949 --repo acme/r --force"; got != want {
		t.Errorf("gh argv = %q, want %q", got, want)
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "HEAD")); got != "pr-head" {
		t.Errorf("branch = %q, want pr-head", got)
	}

	// The next dispatch's preflight returns the checkout to main.
	if _, err := d.preflight(context.Background(), d.localMachine(), work, TaskReview, "acme/r#950"); err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Errorf("branch after preflight = %q, want main", got)
	}
}

func TestTaskOnPRHead(t *testing.T) {
	for task, want := range map[Task]bool{TaskRebase: true, TaskCI: true, TaskFeedback: true, TaskReview: false, TaskIssue: false} {
		if got := task.onPRHead(); got != want {
			t.Errorf("%s.onPRHead() = %v, want %v", task, got, want)
		}
	}
}

func TestSessionScanDirsOnePerRepo(t *testing.T) {
	ix := ghws.NewIndex([]ghws.Checkout{
		{Workspace: "acme", Repo: "acme/r", Dir: "/g/acme/r"},
		{Workspace: "acme@oak", Repo: "acme/r", Dir: "/g/acme@oak/r", Instance: true},
		{Workspace: "acme@oak", Repo: "acme/s", Dir: "/g/acme@oak/s", Instance: true},
	})
	d := &Dispatcher{opts: Options{LocalIndex: ix, Dirs: []string{"/g/acme/r", "/g/acme@oak/r", "/g/acme@oak/s", "/g/other"}}}
	got := strings.Join(d.sessionScanDirs(), " ")
	if want := "/g/acme/r /g/acme@oak/s /g/other"; got != want {
		t.Errorf("scan dirs = %q, want %q", got, want)
	}
}

func TestAgentsSnapshotSkipsExpiredDeadline(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Runner = "herdr"
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d.agentsSnapshot(ctx)
	d.cacheMu.Lock()
	cached := d.agentsCache
	d.cacheMu.Unlock()
	if cached != nil {
		t.Errorf("snapshot taken past the deadline was cached: %+v", cached)
	}
}

func TestScanDirCachesAndFallsBack(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	runs, fail := 0, false
	d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) {
		runs++
		if fail {
			return nil, errors.New("boom")
		}
		return []rawSession{{ID: "ses_1"}}, nil
	}
	ctx, local, dir := context.Background(), d.localMachine(), "/g/acme/r"
	if rs, err := d.scanDir(ctx, local, dir); err != nil || len(rs) != 1 {
		t.Fatalf("first scan = %v, %v", rs, err)
	}
	if _, err := d.scanDir(ctx, local, dir); err != nil || runs != 1 {
		t.Errorf("fresh listing should be reused: %d runs, err %v", runs, err)
	}
	// Expired and failing: the last good listing stands in.
	d.scanMu.Lock()
	e := d.scans[dir]
	e.at = time.Now().Add(-2 * sessionScanTTL)
	d.scans[dir] = e
	d.scanMu.Unlock()
	fail = true
	if rs, err := d.scanDir(ctx, local, dir); err != nil || len(rs) != 1 || runs != 2 {
		t.Errorf("failed rescan = %v, %v after %d runs; want the last good listing", rs, err, runs)
	}
	d.invalidateScan(dir)
	if _, err := d.scanDir(ctx, local, dir); err == nil {
		t.Error("after invalidation a failing listing should error")
	}
}

func TestAutoWantsSkipsChorePRs(t *testing.T) {
	tc := config.TaskConfig{Auto: true}
	for title, want := range map[string]bool{
		"chore: bump x":                 true,
		"chore(dewey): store learnings": true,
		"fix: a bug":                    false,
	} {
		pr := model.Item{Kind: model.KindPR, Repo: "acme/r", Title: title}
		if got := autoWants(tc, TaskReview, pr); got == want {
			t.Errorf("PR %q: autoWants = %v", title, got)
		}
	}
	issue := model.Item{Kind: model.KindIssue, Repo: "acme/r", Title: "chore: tidy up"}
	if !autoWants(tc, TaskIssue, issue) {
		t.Error("an issue titled chore should still auto-dispatch")
	}
	chore := model.Item{Kind: model.KindPR, Cats: model.CatMy, CI: model.CIFail, Title: "chore: x"}
	if got := MenuTasks(chore); !slices.Contains(got, TaskCI) || !slices.Contains(got, TaskReview) {
		t.Errorf("chore PR should still offer tasks by hand, got %v", got)
	}
}

// A failing auto dispatch backs off instead of relaunching every pass.
func TestAutoBackoff(t *testing.T) {
	d := &Dispatcher{}
	now := time.Now()
	ref, fp := "o/r#8", "review|o/r#8|1"
	if d.autoBackoff(ref, fp, now) {
		t.Fatal("never failed: want no backoff")
	}
	fail := errors.New("opencode has no /uf.review-pr command")
	if p := d.autoFailed(ref, fp, now, fail); p != autoRetryFirst {
		t.Errorf("first pause = %s", p)
	}
	if !d.autoBackoff(ref, fp, now.Add(time.Minute)) {
		t.Error("within the pause: want backoff")
	}
	if d.autoBackoff(ref, "review|o/r#8|2", now.Add(time.Minute)) {
		t.Error("item changed: want a retry")
	}
	if d.autoBackoff(ref, fp, now.Add(autoRetryFirst)) {
		t.Error("pause over: want a retry")
	}
	if p := d.autoFailed(ref, fp, now.Add(autoRetryFirst), fail); p != 2*autoRetryFirst {
		t.Errorf("second pause = %s, want doubled", p)
	}
	for range 10 {
		d.autoFailed(ref, fp, now, fail)
	}
	if p := d.autoFails[ref].pause; p != autoRetryMax {
		t.Errorf("pause = %s, want capped at %s", p, autoRetryMax)
	}
	if d.autoFailed(ref, fp, now, nil) != 0 || d.autoBackoff(ref, fp, now) {
		t.Error("a dispatch that took clears the backoff")
	}
}

func TestAutoPausedReason(t *testing.T) {
	d := &Dispatcher{}
	now := time.Now()
	err := errors.New("no candidate took o/r#8 — o@chai: opencode has no /uf.review-pr command in r (is the repo scaffolded for it?) · o@coffee: busy")
	d.autoFailed("o/r#8", "fp", now, err)
	why, _, ok := d.autoPaused("o/r#8", "fp", now.Add(3*time.Minute))
	if want := "failed, retry in 7m: opencode has no /uf.review-pr command in r (is the repo scaffolded for it?)"; !ok || why != want {
		t.Errorf("autoPaused = %q %v, want %q", why, ok, want)
	}
	if got := failWhy(errors.New("herdr tab: boom")); got != "herdr tab: boom" {
		t.Errorf("failWhy single = %q", got)
	}
}

// A repo without the command stops auto dispatch on the item until it
// changes: the plan says it needs you, and no retry relaunches it.
func TestAutoNoCommandStops(t *testing.T) {
	d := &Dispatcher{}
	now := time.Now()
	err := fmt.Errorf("tui: %w", &noCommandError{command: "uf.review-pr", repo: "homebrew-tap"})
	if p := d.autoFailed("o/r#8", "fp", now, err); p != 0 {
		t.Errorf("pause = %s, want 0 (stopped)", p)
	}
	why, hard, ok := d.autoPaused("o/r#8", "fp", now.Add(24*time.Hour))
	if !ok || !hard || why != "no /uf.review-pr in homebrew-tap" {
		t.Errorf("autoPaused a day on = %q hard=%v ok=%v", why, hard, ok)
	}
	if _, _, ok := d.autoPaused("o/r#8", "fp2", now); ok {
		t.Error("item changed: want a retry")
	}
}

// A pass that is out of time stops: the rows it never tried are neither
// reported nor held back, so the next pass takes them.
func TestAutoDispatchOutOfTimeHoldsNothing(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = map[string]config.TaskConfig{
		"rebase": {Command: "/uf.rebase-pr {num}", Auto: true},
	}
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix
	items := []model.Item{
		{Kind: model.KindPR, Merge: "⚠️", Repo: "acme/r", Num: 7, UpdatedAt: time.Now()},
		{Kind: model.KindPR, Merge: "⚠️", Repo: "acme/r", Num: 8, UpdatedAt: time.Now()},
	}

	// With time left, each dispatch fails (no checkout) and is held back.
	if got := d.AutoDispatch(context.Background(), items[:1]); len(got) == 0 {
		t.Fatal("a failed dispatch is reported")
	}
	if !d.autoBackoff("acme/r#7", fingerprint(TaskRebase, items[0]), time.Now()) {
		t.Fatal("a failed dispatch is held back")
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := d.AutoDispatch(ctx, items[1:]); len(got) != 0 {
		t.Errorf("out of time: got %v, want nothing", got)
	}
	if d.autoBackoff("acme/r#8", fingerprint(TaskRebase, items[1]), time.Now()) {
		t.Error("an untried row is held back")
	}
}

// pinnedSessionListOut mirrors production sessionListOut — same argv, same
// error wrap — with argv[0] pinned to the binary a CI leg exported through
// OPENCODE_BIN rather than opencodeBinary()'s process-wide PATH lookup
// (whose sync.Once cache would make the binary an accident of test order,
// and could pick up the developer's own opencode). v2 listings add
// --standalone: without it the command talks to a machine-global managed
// service bound to a fixed port (49374 for the default channel) that two
// isolated XDG roots — or the developer's live service — contend for,
// which is the fixed-port hazard design D4 removes. --standalone answers
// the same listing through a private server on an ephemeral port that
// dies with the command, so a test binds no port and leaves no service
// behind. v1 has no service: the production argv stands.
//
// The seam's major parameter is ignored: v2 already fixes the listing
// shape at construction, so the closure only keeps the widened
// sessionListOut signature.
func pinnedSessionListOut(bin string, v2 bool) func(context.Context, Machine, string, int) (string, error) {
	return func(ctx context.Context, m Machine, dir string, _ int) (string, error) {
		argv := []string{bin, "session", "list", "-n", "60", "--format", "json"}
		if v2 {
			argv = append(argv, "--standalone")
		}
		out, err := m.Run(ctx, dir, argv...)
		if err != nil {
			return "", fmt.Errorf("opencode session list: %w", err)
		}
		return out, nil
	}
}

// importPinnedSession creates a real opencode session in the test's
// isolated state by importing a v2 export fixture, run from dir so the
// session belongs to that checkout's project. v1's import rejects the
// fixture's shape ("Missing key"), so only the v2 leg creates sessions;
// v1's legs pin the empty state's fail-closed contract instead.
func importPinnedSession(t *testing.T, bin, dir, file string) {
	t.Helper()
	// The subprocess resolves its path arguments against its own working
	// directory (dir), so the test-process-relative fixture path must
	// become absolute before it crosses over.
	abs, err := filepath.Abs(file)
	if err != nil {
		t.Fatalf("resolve %s: %v", file, err)
	}
	cmd := exec.Command(bin, "session", "import", "--standalone", abs)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("opencode session import: %v\n%s", err, out)
	}
}

// pinnedExportOut mirrors production exportSession — the same temp-file
// output discipline (opencode exits before a piped stdout drains, so a pipe
// truncates the export at its buffer and the JSON never parses), the same
// stderr-to-error wrap — with argv[0] pinned to the binary a CI leg exported
// through OPENCODE_BIN (see pinnedSessionListOut for why the pin bypasses
// opencodeBinary()'s process-wide PATH lookup). v2 removed the top-level
// export command, the break task 4.2 pins: its leg spells the same export
// `session export`, which otherwise talks to a fixed-port managed service
// — the hazard design D4 removes — unless run --standalone, whose private
// server binds an ephemeral port that dies with the command; session
// export accepts no --port flag, and two concurrent --standalone exports
// both succeed, so a test binds no port of its own. v1 has no service and
// no session export: production's argv — top-level `export <id>` — stands,
// which is what lets the v1 leg pin it exactly.
func pinnedExportOut(bin string, v2 bool) func(context.Context, Machine, string, string) (string, error) {
	return func(ctx context.Context, m Machine, dir, id string) (string, error) {
		// A pinned leg runs on the runner: a machine that answers over ssh
		// has no pinned binary, and the mirror fails closed rather than
		// silently falling back to the seam's production default.
		if !m.Local {
			return "", fmt.Errorf("pinned export: machine %s is not local", m.Name)
		}
		argv := []string{bin, "export", id}
		if v2 {
			argv = []string{bin, "session", "export", "--standalone", id}
		}
		// Production's local branch, with the pinned argv: the export
		// lands in a temp file, read back after the process exits, and
		// the binary's stderr becomes the error's detail.
		f, err := os.CreateTemp("", "gh-hud-export-*.json")
		if err != nil {
			return "", err
		}
		defer os.Remove(f.Name())
		defer f.Close()
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir = dir
		cmd.Stdout = f
		var errb strings.Builder
		cmd.Stderr = &errb
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(errb.String())
			if msg == "" {
				msg = err.Error()
			}
			return "", fmt.Errorf("opencode export: %s", msg)
		}
		data, err := os.ReadFile(f.Name())
		return string(data), err
	}
}

// TestSessionList_PinnedBinary runs the session listing against the real
// pinned binary (task 4.1, FR-001): the default versioned hook — probe,
// listing, decode — with the binary injected through its hooks and XDG
// state isolated per test, so no listing reads the developer's or another
// leg's sessions. The two majors' empty states are their contracts
// (design D1): v1 prints zero bytes and the listing fails closed with the
// JSON decode's reason (FR-010); v2 prints `[]` and decodes to no
// sessions. With a session imported into the isolated state, v2 lists it
// with its own id, title and directory — the fields findSession matches.
func TestSessionList_PinnedBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns the pinned opencode binary")
	}
	bin, ok := testutil.PinnedBinary()
	if !ok {
		t.Skip("OPENCODE_BIN not set: no pinned binary to list sessions with")
	}
	defer testutil.IsolatedXDG(t)()
	_, work := setupClone(t)
	d := newTestDispatcher(t, "refuse")
	local := d.localMachine()
	d.ocLocal = testutil.VersionProbe(bin)
	major, err := d.majorFor(context.Background(), local)
	if err != nil {
		t.Fatalf("majorFor: %v", err)
	}
	d.sessionListOut = pinnedSessionListOut(bin, major == 2)
	rs, err := d.listSessions(context.Background(), local, work)
	if major == 1 {
		// Zero bytes on stdout (v1's migration notices go to stderr), so
		// the decode fails closed on exactly "unexpected end of JSON
		// input" — not a binary that failed to run, whose error would
		// carry its stderr instead.
		if err == nil || !strings.Contains(err.Error(), "unexpected end of JSON input") {
			t.Fatalf("v1 empty listing = (%d sessions, %v); want the fail-closed decode error", len(rs), err)
		}
		return
	}
	if major != 2 {
		t.Fatalf("pinned binary reports major %d, want 1 or 2", major)
	}
	if err != nil {
		t.Fatalf("v2 empty listing: %v", err)
	}
	if len(rs) != 0 {
		t.Fatalf("v2 empty listing = %d sessions, want 0", len(rs))
	}
	importPinnedSession(t, bin, work, filepath.Join("testdata", "opencode-v2-export-ok.json"))
	rs, err = d.listSessions(context.Background(), local, work)
	if err != nil {
		t.Fatalf("v2 listing after import: %v", err)
	}
	if len(rs) != 1 {
		t.Fatalf("v2 listing after import = %d sessions, want 1", len(rs))
	}
	s := rs[0]
	if s.ID != "ses_d3c20de3fffeBkcDpiav7z4p1g" || s.Title != "opencode v2 fixture ok" || s.Directory != work {
		t.Errorf("listed session = {%s %q %s}; want the imported fixture in %s",
			s.ID, s.Title, s.Directory, work)
	}
}

// TestDispatchLocalProbeFailureRefuses pins the local runner's pre-start
// gate (FR-007): a version probe that fails refuses the launch before any
// process starts, instead of falling back to the v1 shape — which would
// skip the v2 confinement gate and export OPENCODE_PERMISSION, a variable
// v2 ignores, on a machine that may be running v2. The herdr path
// (majorFor) fails closed on the same event. Skipped under -short: the
// probe spawns a subprocess.
func TestDispatchLocalProbeFailureRefuses(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "opencode-broken")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_HUD_OPENCODE_BIN", script)
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(filepath.Join(state, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := New(Options{Root: t.TempDir(), StateDir: state, Runner: "local"})
	if err != nil {
		t.Fatal(err)
	}
	co := ghws.Checkout{Workspace: "acme", Dir: t.TempDir()}
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 7}
	rec, err := d.dispatchLocal(TaskReview, it, co, "gh-review-7", nil, "review", "", false, agentSetup{})
	if err == nil || !strings.HasPrefix(err.Error(), "start opencode: opencode version probe: ") {
		t.Fatalf("dispatchLocal error = %v; want the version-probe refusal", err)
	}
	if rec.Runner != "" || rec.PID != 0 {
		t.Errorf("refused dispatch returned a record: %+v", rec)
	}
	if len(d.records) != 0 {
		t.Errorf("refused dispatch recorded %d run(s); want none", len(d.records))
	}
}

// localDispatchFixture builds a local-runner Dispatcher whose opencode is
// a fake script that answers the version probe with version and exits
// zero for a run, plus the checkout and item a dispatchLocal call needs
// and a confinement probe that counts each consultation and answers
// verdict. The counter is read only after dispatchLocal returns, and
// every gate it stands behind runs synchronously before the launch, so
// no synchronization is needed.
func localDispatchFixture(t *testing.T, version string, verdict v2ConfinementVerdict) (*Dispatcher, ghws.Checkout, model.Item, *int) {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "opencode-fake")
	body := "#!/bin/sh\ncase \"$1\" in\n--version) printf '%s\\n' '" + version + "' ;;\nrun) exit 0 ;;\n*) echo \"fake opencode: unexpected $*\" >&2; exit 2 ;;\nesac\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_HUD_OPENCODE_BIN", script)
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(filepath.Join(state, "logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := New(Options{Root: t.TempDir(), StateDir: state, Runner: "local"})
	if err != nil {
		t.Fatal(err)
	}
	probes := 0
	d.v2ConfinementProbe = func(context.Context, string) (v2ConfinementVerdict, error) {
		probes++
		return verdict, nil
	}
	co := ghws.Checkout{Workspace: "acme", Dir: filepath.Join(dir, "ws")}
	if err := os.MkdirAll(co.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 7}
	return d, co, it, &probes
}

// TestDispatchLocalPreStartGates pins the local runner's pre-start
// decision path, one gate per subtest (FR-007/FR-008): every refusal
// happens before any process starts — with the exact reason, never a
// guessed shape — in the order the gates run, and a v2 machine the
// probe confines launches with the v2 record. Skipped under -short: the
// version probe spawns a subprocess.
func TestDispatchLocalPreStartGates(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}

	t.Run("unsupported major refuses before the confinement gate", func(t *testing.T) {
		d, co, it, probes := localDispatchFixture(t, "opencode 3.0.0", v2ConfinementVerdict{Confined: true})
		rec, err := d.dispatchLocal(TaskReview, it, co, "gh-review-7", nil, "review", "", false, agentSetup{})
		if err == nil || err.Error() != "start opencode: unsupported opencode major 3" {
			t.Fatalf("dispatchLocal error = %v; want the unsupported-major refusal", err)
		}
		if rec.PID != 0 || len(d.records) != 0 {
			t.Errorf("refused dispatch returned %+v with %d record(s); want none", rec, len(d.records))
		}
		if *probes != 0 {
			t.Errorf("confinement probe ran %d time(s); the major gate must refuse first", *probes)
		}
	})

	t.Run("invalid orphan bound refuses before the confinement gate", func(t *testing.T) {
		t.Setenv(orphanBoundEnv, "0")
		d, co, it, probes := localDispatchFixture(t, "opencode 2.6.7", v2ConfinementVerdict{Confined: true})
		rec, err := d.dispatchLocal(TaskReview, it, co, "gh-review-7", nil, "review", "", false, agentSetup{})
		if err == nil || err.Error() != `dispatch setup: orphan bound "0": must be positive` {
			t.Fatalf("dispatchLocal error = %v; want the orphan-bound refusal", err)
		}
		if rec.PID != 0 || len(d.records) != 0 {
			t.Errorf("refused dispatch returned %+v with %d record(s); want none", rec, len(d.records))
		}
		if *probes != 0 {
			t.Errorf("confinement probe ran %d time(s); the bound must be validated first", *probes)
		}
	})

	t.Run("unconfined v2 machine refuses before any process starts", func(t *testing.T) {
		d, co, it, probes := localDispatchFixture(t, "opencode 2.6.7", v2ConfinementVerdict{Confined: false, Reason: "scenario external-read not denied"})
		rec, err := d.dispatchLocal(TaskReview, it, co, "gh-review-7", nil, "review", "", false, agentSetup{})
		if err == nil || err.Error() != "dispatch setup: v2 confinement not verified: scenario external-read not denied" {
			t.Fatalf("dispatchLocal error = %v; want the confinement refusal carrying the probe's reason", err)
		}
		if !errors.Is(err, errV2Confinement) {
			t.Errorf("refusal %v does not match errV2Confinement", err)
		}
		if rec.PID != 0 || len(d.records) != 0 {
			t.Errorf("refused dispatch returned %+v with %d record(s); want none", rec, len(d.records))
		}
		if *probes != 1 {
			t.Errorf("confinement probe ran %d time(s); want 1", *probes)
		}
	})

	t.Run("confined v2 machine launches with the v2 record", func(t *testing.T) {
		t.Setenv(orphanBoundEnv, "7m")
		d, co, it, probes := localDispatchFixture(t, "opencode 2.6.7", v2ConfinementVerdict{Confined: true})
		rec, err := d.dispatchLocal(TaskReview, it, co, "gh-review-7", nil, "review", "", false, agentSetup{})
		if err != nil {
			t.Fatalf("dispatchLocal error = %v; want the confined v2 launch", err)
		}
		if rec.Major != 2 {
			t.Errorf("record major = %d; want 2", rec.Major)
		}
		if rec.OrphanBound != 7*time.Minute {
			t.Errorf("record orphan bound = %s; want 7m0s from the configured bound", rec.OrphanBound)
		}
		if rec.PID == 0 {
			t.Error("launched record carries no PID")
		}
		if *probes != 1 {
			t.Errorf("confinement probe ran %d time(s); want 1", *probes)
		}
	})
}

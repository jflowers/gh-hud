package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// launchFailFixture is a checkout whose repo pins its toolchain, with a
// fake gh that checks the PR out on pr-head (new, or the existing branch)
// and a fake mise whose install fails: a PR dispatch there gets past
// preflight and the PR checkout, then fails before anything launches.
func launchFailFixture(t *testing.T) (d *Dispatcher, work string) {
	t.Helper()
	upstream, work := setupClone(t)
	writeFile(t, filepath.Join(upstream, "mise.toml"), "[tools]\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "pin tools")
	gitRun(t, work, "pull", "-q")

	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "gh"), "#!/bin/sh\ngit checkout -q pr-head 2>/dev/null || exec git checkout -q -b pr-head\n")
	writeFile(t, filepath.Join(bin, "mise"), "#!/bin/sh\necho 'mise: install failed' >&2\nexit 1\n")
	for _, f := range []string{"gh", "mise"} {
		if err := os.Chmod(filepath.Join(bin, f), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	d = newTestDispatcher(t, "refuse")
	d.opts.Tasks = map[string]config.TaskConfig{"rebase": {Command: "/uf.rebase-pr {num}"}}
	return d, work
}

// A dispatch that fails after checking the PR out puts the checkout back
// on its default branch, deletes the branch it created, and leaves a
// launch event in the checkout history, its only trace.
func TestLaunchFailureUndoesPRCheckout(t *testing.T) {
	d, work := launchFailFixture(t)
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 150, HeadBranch: "pr-head"}
	co := ghws.Checkout{Dir: work, Workspace: "acme@luna", Repo: "acme/r", Instance: true}

	_, err := d.DispatchIn(context.Background(), TaskRebase, it, testLocalMachine, co, false)
	if err == nil || !strings.Contains(err.Error(), "install repo toolchain") {
		t.Fatalf("err = %v, want the toolchain failure", err)
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Errorf("branch = %q, want main", got)
	}
	if out := strings.TrimSpace(gitRun(t, work, "branch", "--list", "pr-head")); out != "" {
		t.Errorf("pr-head still there: %q", out)
	}
	if n := len(d.snapshot()); n != 0 {
		t.Errorf("%d run record(s), want none", n)
	}

	h := d.CheckoutHistory()
	if len(h) != 1 {
		t.Fatalf("history = %+v, want one launch event", h)
	}
	e := h[0]
	if e.Kind != EventLaunch || e.Machine != testLocalMachine.key() || e.Dir != work || e.Workspace != "acme@luna" || e.Repo != "acme/r" {
		t.Errorf("event = %+v", e)
	}
	if want := "rebase acme/r#150 didn't start (toolchain)"; e.Outcome != want {
		t.Errorf("outcome = %q, want %q", e.Outcome, want)
	}
	if !strings.Contains(e.Err, "mise: install failed") {
		t.Errorf("error = %q, want mise's message", e.Err)
	}
	if got := strings.Join(e.Did, "; "); got != "back to main; deleted branch pr-head" {
		t.Errorf("did = %q", got)
	}
	if len(e.Left) != 0 {
		t.Errorf("left = %q, want nothing", e.Left)
	}
	if e.Started.IsZero() || e.Ended.Before(e.Started) {
		t.Errorf("times = %v → %v", e.Started, e.Ended)
	}
}

// A branch that was there before the dispatch (an earlier run's, fully
// pushed) is the checkout's, not the dispatch's: the undo only switches
// back.
func TestLaunchFailureKeepsExistingBranch(t *testing.T) {
	d, work := launchFailFixture(t)
	gitRun(t, work, "branch", "pr-head")
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 150, HeadBranch: "pr-head"}
	co := ghws.Checkout{Dir: work, Workspace: "acme@luna", Repo: "acme/r", Instance: true}

	if _, err := d.DispatchIn(context.Background(), TaskRebase, it, testLocalMachine, co, false); err == nil {
		t.Fatal("dispatch succeeded, want the toolchain failure")
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Errorf("branch = %q, want main", got)
	}
	if out := strings.TrimSpace(gitRun(t, work, "branch", "--list", "pr-head")); out == "" {
		t.Error("the existing pr-head was deleted")
	}
	h := d.CheckoutHistory()
	if len(h) != 1 || strings.Join(h[0].Did, "; ") != "back to main" {
		t.Errorf("history = %+v, want one event that only switched back", h)
	}
}

// A refusal before preflight touches nothing, so it isn't news: no event.
func TestRefusalBeforePreflightRecordsNothing(t *testing.T) {
	d, work := launchFailFixture(t)
	writeFile(t, filepath.Join(work, "dirty.txt"), "wip\n")
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 150, HeadBranch: "pr-head"}
	co := ghws.Checkout{Dir: work, Workspace: "acme@luna", Repo: "acme/r", Instance: true}

	if _, err := d.DispatchIn(context.Background(), TaskRebase, it, testLocalMachine, co, false); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("err = %v, want the dirty refusal", err)
	}
	if h := d.CheckoutHistory(); len(h) != 0 {
		t.Errorf("history = %+v, want none", h)
	}
}

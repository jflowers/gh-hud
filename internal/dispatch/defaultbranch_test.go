package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
)

// renameUpstream renames upstream's main to to, as GitHub does, and
// commits renamed.txt on it: a checkout that has the file followed.
func renameUpstream(t *testing.T, upstream, to string) {
	t.Helper()
	gitRun(t, upstream, "branch", "-m", "main", to)
	writeFile(t, filepath.Join(upstream, "renamed.txt"), "after the rename\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "after the rename")
}

func localBranches(t *testing.T, dir string) []string {
	t.Helper()
	return strings.Fields(gitRun(t, dir, "for-each-ref", "--format=%(refname:short)", "refs/heads"))
}

func currentBranch(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(gitRun(t, dir, "branch", "--show-current"))
}

// A dispatch into a checkout from before the rename used to fail on
// "couldn't find remote ref".
func TestPreflight_FollowsDefaultBranchRename(t *testing.T) {
	upstream, work := setupClone(t)
	renameUpstream(t, upstream, "trunk")
	d := newTestDispatcher(t, "refuse")
	if _, err := d.preflight(context.Background(), d.localMachine(), work, TaskRebase, "acme/r#1"); err != nil {
		t.Fatal(err)
	}
	if got := currentBranch(t, work); got != "trunk" {
		t.Errorf("on %q, want trunk", got)
	}
	if got := localBranches(t, work); !slices.Equal(got, []string{"trunk"}) {
		t.Errorf("local branches = %q, want only trunk", got)
	}
	if !fileExists(filepath.Join(work, "renamed.txt")) {
		t.Error("not fast-forwarded to the renamed branch")
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "trunk@{u}")); got != "upstream/trunk" {
		t.Errorf("trunk tracks %q", got)
	}
}

// Any other fetch failure is reported as it is, and changes nothing.
func TestPreflight_UnreachableUpstreamIsNoRename(t *testing.T) {
	upstream, work := setupClone(t)
	if err := os.Rename(upstream, upstream+".gone"); err != nil {
		t.Fatal(err)
	}
	d := newTestDispatcher(t, "refuse")
	_, err := d.preflight(context.Background(), d.localMachine(), work, TaskRebase, "acme/r#1")
	if err == nil || !strings.Contains(err.Error(), "does not appear to be a git repository") {
		t.Errorf("err = %v, want git's own", err)
	}
	if got := localBranches(t, work); !slices.Equal(got, []string{"main"}) {
		t.Errorf("local branches = %q", got)
	}
}

func TestUpkeep_FollowsDefaultBranchRename(t *testing.T) {
	upkeep := func(t *testing.T, d *Dispatcher, work string) UpkeepResult {
		t.Helper()
		u, err := d.upkeepCheckout(context.Background(), d.localMachine(), work)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}

	t.Run("clean", func(t *testing.T) {
		d, upstream, work := upkeepTest(t, config.UpkeepAuto)
		renameUpstream(t, upstream, "trunk")
		u := upkeep(t, d, work)
		if u.Default != "trunk" || !slices.Equal(u.Did, []string{"rename main to trunk", "fast-forward trunk by 2"}) || len(u.Left) != 0 {
			t.Errorf("upkeep = %+v", u)
		}
		if got := localBranches(t, work); !slices.Equal(got, []string{"trunk"}) || !fileExists(filepath.Join(work, "renamed.txt")) {
			t.Errorf("local branches = %q, or not fast-forwarded", got)
		}
		if u := upkeep(t, d, work); u.String() != "up to date" {
			t.Errorf("second upkeep = %q", u)
		}
	})

	// The saved HEAD was already repaired by hand; the local branch wasn't.
	t.Run("saved HEAD already right", func(t *testing.T) {
		d, upstream, work := upkeepTest(t, config.UpkeepAuto)
		renameUpstream(t, upstream, "master")
		upkeep(t, d, work)
		gitRun(t, upstream, "branch", "-m", "master", "main")
		gitRun(t, work, "fetch", "-q", "upstream")
		gitRun(t, work, "remote", "set-head", "upstream", "-a")
		if u := upkeep(t, d, work); !slices.Equal(u.Did, []string{"rename master to main"}) {
			t.Errorf("did = %q", u.Did)
		}
		if got := localBranches(t, work); !slices.Equal(got, []string{"main"}) {
			t.Errorf("local branches = %q", got)
		}
	})

	t.Run("work in it", func(t *testing.T) {
		d, upstream, work := upkeepTest(t, config.UpkeepAuto)
		writeFile(t, filepath.Join(work, "mine.txt"), "committed\n")
		gitRun(t, work, "add", ".")
		gitRun(t, work, "commit", "-q", "-m", "mine")
		mine := gitRun(t, work, "rev-parse", "HEAD")
		writeFile(t, filepath.Join(work, "a.txt"), "uncommitted\n")
		renameUpstream(t, upstream, "trunk")
		u := upkeep(t, d, work)
		if !slices.Equal(u.Did, []string{"rename main to trunk"}) || !slices.Contains(u.Left, "trunk diverged (+1 -2)") {
			t.Errorf("upkeep = %+v", u)
		}
		if got := gitRun(t, work, "rev-parse", "trunk"); got != mine {
			t.Errorf("trunk = %s, want the local commit %s", got, mine)
		}
		if b, err := os.ReadFile(filepath.Join(work, "a.txt")); err != nil || string(b) != "uncommitted\n" {
			t.Errorf("a.txt = %q, %v", b, err)
		}
	})

	t.Run("report", func(t *testing.T) {
		d, upstream, work := upkeepTest(t, config.UpkeepReport)
		renameUpstream(t, upstream, "trunk")
		if u := upkeep(t, d, work); u.String() != "would rename main to trunk" {
			t.Errorf("upkeep = %q", u)
		}
		if got := localBranches(t, work); !slices.Equal(got, []string{"main"}) || currentBranch(t, work) != "main" {
			t.Errorf("report changed the branches: %q", got)
		}
	})

	// Another branch became the default and the old one lives on: the
	// local one still matches a branch upstream has.
	t.Run("old branch still upstream", func(t *testing.T) {
		d, upstream, work := upkeepTest(t, config.UpkeepAuto)
		gitRun(t, upstream, "checkout", "-q", "-b", "trunk")
		if u := upkeep(t, d, work); len(u.Did) != 0 || !slices.Equal(u.Left, []string{"no local trunk branch"}) {
			t.Errorf("upkeep = %+v", u)
		}
		if got := localBranches(t, work); !slices.Equal(got, []string{"main"}) {
			t.Errorf("local branches = %q", got)
		}
	})
}

// An overlay from before a rename says so, rather than reading as current.
func TestOverlaysScript_ReportsDefaultBranchRename(t *testing.T) {
	upstream, work := setupClone(t)
	root := t.TempDir()
	overlay := filepath.Join(root, "acme@luna", ".uf", "notes")
	if err := os.MkdirAll(filepath.Dir(overlay), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(work, overlay); err != nil {
		t.Fatal(err)
	}
	renameUpstream(t, upstream, "trunk")
	out, err := testLocalMachine.shell(context.Background(), overlaysScript(root, nil, false, ""))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := parseOverlays(out, false)
	if !slices.Equal(u.Left, []string{"acme@luna/.uf/notes: on main, not trunk"}) {
		t.Errorf("left = %q (%q)", u.Left, out)
	}
}

package dispatch

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
)

// The Workspaces read has a row per overlay, read against its own
// upstream, never ready, busy when a busy checkout links to it.
func TestWorkspacesOverlayRows(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepAuto)
	rows := map[string]CheckoutHealth{}
	for _, h := range d.Workspaces(context.Background()) {
		if h.Overlay {
			rows[h.Workspace+"/"+h.Repo] = h
		}
	}
	if len(rows) != 7 {
		t.Fatalf("overlay rows = %v", rows)
	}
	a := rows["acme/.uf/agents"]
	if a.Dir != root+"/acme/.uf/agents" || a.Branch != "main" || a.Default != "main" || a.NoUpstream ||
		a.Problem() != problemOverlay || a.Ready() || upkeepDue(a, a.ActionStarted.Add(1e18)) {
		t.Errorf("agents = %+v (%q)", a, a.Problem())
	}
	for key, want := range map[string]string{
		"acme/.uf/dirty":    "1 uncommitted",
		"acme/.uf/feature":  "on feature",
		"acme@fox/.uf/busy": "running rebase acme/r#1",
		"acme/.uf/ahead":    problemOverlay,
	} {
		if got := rows[key].Problem(); got != want {
			t.Errorf("%s: %q, want %q", key, got, want)
		}
	}
	if rows["acme/.uf/ahead"].LocalOnlyCommits() != 1 || rows["acme/.uf/ahead"].Ahead != 1 {
		t.Errorf("ahead = %+v", rows["acme/.uf/ahead"])
	}
}

func TestOverlayRel(t *testing.T) {
	m := Machine{GhwsRoot: "~/g/"}
	for dir, want := range map[string]string{
		"~/g/acme/.uf/agents":     "acme/.uf/agents",
		"~/g/acme@fox/.uf/agents": "acme@fox/.uf/agents",
		"~/g/acme/r":              "",
		"~/g/acme/.uf/agents/x":   "",
		"~/h/acme/.uf/agents":     "",
		"~/g/../.uf/x":            "",
	} {
		if got := overlayRel(m, dir); got != want {
			t.Errorf("overlayRel(%q) = %q, want %q", dir, got, want)
		}
	}
}

// Pull fast-forwards the one overlay, and leaves one a run uses.
func TestOverlayPull(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepReport)
	agents := root + "/acme/.uf/agents"
	line, err := runAction(t, d, agents, CheckoutPull)
	if err != nil || !strings.HasSuffix(line, "acme/.uf/agents on "+machineLabel(d.localMachine())+": fast-forward main by 1") {
		t.Fatalf("pull = %q, %v", line, err)
	}
	if !fileExists(filepath.Join(agents, "b.txt")) || fileExists(filepath.Join(root, "acme@fox/.uf/agents/b.txt")) {
		t.Error("pull moved the wrong overlays")
	}
	if u, ok := d.lastUpkeeps()[deweyBaseKey("", agents)]; !ok || u.String() != "fast-forward main by 1" {
		t.Errorf("last upkeep = %+v", u)
	}
	if line, _ := runAction(t, d, root+"/acme@fox/.uf/busy", CheckoutPull); !strings.HasSuffix(line, "left: in use by a run") {
		t.Errorf("busy pull = %q", line)
	}
	if _, err := d.StartCheckoutAction("", agents, CheckoutReindex, nil); err == nil {
		t.Error("reindexed an overlay")
	}
}

// Discard throws an overlay's changes away, but not one a run uses.
func TestOverlayDiscard(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepReport)
	dirty := root + "/acme/.uf/dirty"
	writeLearning(t, dirty, "keep.md")
	line, err := runAction(t, d, dirty, CheckoutDiscard)
	if err != nil || !strings.HasSuffix(line, ": discard 1 uncommitted file(s)") {
		t.Fatalf("discard = %q, %v", line, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dirty, "a.txt")); string(b) != "one\n" {
		t.Errorf("a.txt = %q", b)
	}
	if !fileExists(filepath.Join(dirty, ".uf/dewey/learnings/keep.md")) {
		t.Error("the learning went")
	}
	if line, _ := runAction(t, d, dirty, CheckoutDiscard); !strings.HasSuffix(line, ": nothing to discard") {
		t.Errorf("second discard = %q", line)
	}
	busy := root + "/acme@fox/.uf/busy"
	writeFile(t, filepath.Join(busy, "a.txt"), "theirs\n")
	if _, err := runAction(t, d, busy, CheckoutDiscard); !errors.Is(err, errOverlayInUse) {
		t.Errorf("busy discard: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(busy, "a.txt")); string(b) != "theirs\n" {
		t.Error("discarded in an overlay a run uses")
	}
}

// Save pushes an overlay's leftover work (changes and commits no remote
// has) to a wip branch of origin with a draft PR, and puts it back on
// main at origin's tip; untracked learnings stay.
func TestOverlaySave(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepReport)
	argv := fakeGH(t)
	ahead := root + "/acme/.uf/ahead"
	writeFile(t, filepath.Join(ahead, "a.txt"), "edited\n")
	writeLearning(t, ahead, "keep.md")
	upstream := strings.TrimSpace(gitRun(t, ahead, "remote", "get-url", "origin"))

	line, err := runAction(t, d, ahead, CheckoutSave)
	if err != nil || !strings.Contains(line, "draft PR https://github.com/acme/r/pull/7") ||
		!strings.Contains(line, "put the overlay back on main") {
		t.Fatalf("save = %q, %v", line, err)
	}
	wip := strings.TrimSpace(gitRun(t, upstream, "for-each-ref", "--format=%(refname:short)", "refs/heads/wip/"))
	if !strings.HasPrefix(wip, "wip/acme/ahead-saved-") {
		t.Fatalf("upstream wip branches = %q", wip)
	}
	if got := gitRun(t, upstream, "show", wip+":a.txt"); got != "edited\n" {
		t.Errorf("saved a.txt = %q", got)
	}
	if got := gitRun(t, upstream, "show", wip+":mine.txt"); got != "mine\n" {
		t.Errorf("the unpushed commit wasn't saved: %q", got)
	}
	if err := exec.Command("git", "-C", upstream, "cat-file", "-e", wip+":.uf/dewey/learnings/keep.md").Run(); err == nil {
		t.Error("the learning was saved")
	}
	call := string(mustRead(t, argv))
	if !strings.Contains(call, "pr create --draft") || !strings.Contains(call, "--base main") || !strings.Contains(call, ":"+wip) {
		t.Errorf("gh call = %q", call)
	}
	if head, tip := gitRun(t, ahead, "rev-parse", "HEAD"), gitRun(t, ahead, "rev-parse", "origin/main"); head != tip {
		t.Errorf("overlay at %s, origin/main at %s", head, tip)
	}
	if st := porcelain(t, ahead); strings.Contains(st, "a.txt") || !fileExists(filepath.Join(ahead, ".uf/dewey/learnings/keep.md")) {
		t.Errorf("overlay after save: %q", st)
	}
	if line, err := runAction(t, d, ahead, CheckoutSave); err != nil || !strings.HasSuffix(line, ": nothing to save") {
		t.Errorf("second save = %q, %v", line, err)
	}
}

// Learnings opens the overlay's own learnings PR.
func TestOverlayLearnings(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepReport)
	argv := fakeGH(t)
	setPRState(t, argv, "")
	agents := root + "/acme/.uf/agents"
	writeLearning(t, agents, "x-1.md")
	if _, err := runAction(t, d, agents, CheckoutLearnings); err == nil {
		t.Error("learnings_pr off, but it ran")
	}
	d.opts.LearningsPR = true
	line, err := runAction(t, d, agents, CheckoutLearnings)
	if err != nil || !strings.Contains(line, "learnings PR https://github.com/acme/r/pull/7 (1 file(s))") {
		t.Fatalf("learnings = %q, %v", line, err)
	}
	if fileExists(filepath.Join(agents, ".uf/dewey/learnings/x-1.md")) {
		t.Error("the pushed learning is still untracked")
	}
}

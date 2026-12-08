package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// overlaysTest lays out a ghws root (the hub's) with one overlay of each
// kind, all cloned from an upstream that then moves on by one commit,
// and returns the dispatcher and the root.
//
//	acme/.uf/agents          clean on main: fast-forwards
//	acme@fox/.uf/agents      clean on main, in an instance: fast-forwards
//	acme/.uf/cache           only Dewey's cache changed: restored, fast-forwards
//	acme/.uf/dirty           a real change: left
//	acme/.uf/feature         on another branch: left
//	acme/.uf/ahead           a commit upstream doesn't have: left
//	acme@fox/.uf/busy        a checkout being dispatched links to it: left
//	acme/.uf/notes           not a repo of its own: not an overlay
func overlaysTest(t *testing.T, mode string) (*Dispatcher, string) {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	d.opts.Upkeep = mode
	root := t.TempDir()
	d.opts.Root = root

	upstream := filepath.Join(t.TempDir(), "upstream")
	mkdirs(t, filepath.Join(upstream, ".uf/dewey/cache"))
	gitRun(t, upstream, "init", "-q", "-b", "main")
	writeFile(t, filepath.Join(upstream, "a.txt"), "one\n")
	writeFile(t, filepath.Join(upstream, ".uf/dewey/cache/idx"), "v1\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "c1")
	gitRun(t, upstream, "branch", "feature")

	clone := func(rel string) string {
		dir := filepath.Join(root, rel)
		mkdirs(t, filepath.Dir(dir))
		gitRun(t, root, "clone", "-q", upstream, dir)
		return dir
	}
	clone("acme/.uf/agents")
	clone("acme@fox/.uf/agents")
	writeFile(t, filepath.Join(clone("acme/.uf/cache"), ".uf/dewey/cache/idx"), "churn\n")
	writeFile(t, filepath.Join(clone("acme/.uf/dirty"), "a.txt"), "mine\n")
	gitRun(t, clone("acme/.uf/feature"), "checkout", "-q", "feature")
	ahead := clone("acme/.uf/ahead")
	writeFile(t, filepath.Join(ahead, "mine.txt"), "mine\n")
	gitRun(t, ahead, "add", ".")
	gitRun(t, ahead, "commit", "-q", "-m", "mine")
	busy := clone("acme@fox/.uf/busy")
	mkdirs(t, filepath.Join(root, "acme/.uf/notes"))

	// A checkout that links to the busy overlay, being dispatched.
	co := filepath.Join(root, "acme@fox", "r")
	gitRun(t, root, "clone", "-q", upstream, co)
	if err := os.Symlink(filepath.Join(busy, "a.txt"), filepath.Join(co, "linked.txt")); err != nil {
		t.Fatal(err)
	}
	d.claims = map[string]string{"dir||" + co: "rebase acme/r#1"}

	writeFile(t, filepath.Join(upstream, "b.txt"), "two\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "c2")
	return d, root
}

func TestSyncAllOverlays(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepAuto)
	u, err := d.syncAllOverlays(context.Background(), d.localMachine())
	if err != nil {
		t.Fatal(err)
	}
	wantDid := []string{
		"fast-forward acme/.uf/agents by 1",
		"restore Dewey's cache in acme/.uf/cache",
		"fast-forward acme/.uf/cache by 1",
		"fast-forward acme@fox/.uf/agents by 1",
	}
	wantLeft := []string{
		"acme/.uf/ahead: 1 unpushed commit(s)",
		"acme/.uf/dirty: 1 uncommitted",
		"acme/.uf/feature: on feature, not main",
		"acme@fox/.uf/busy: in use by a run",
	}
	// The shell's glob orders workspaces by locale; within one, in order.
	if !sameSet(u.Did, wantDid) || !sameSet(u.Left, wantLeft) || u.Err != "" || u.Report ||
		slices.Index(u.Did, wantDid[1]) > slices.Index(u.Did, wantDid[2]) {
		t.Errorf("did %q\nleft %q\nerr %q", u.Did, u.Left, u.Err)
	}
	for _, rel := range []string{"acme/.uf/agents", "acme@fox/.uf/agents", "acme/.uf/cache"} {
		if !fileExists(filepath.Join(root, rel, "b.txt")) {
			t.Errorf("%s not fast-forwarded", rel)
		}
	}
	if got := strings.TrimSpace(gitRun(t, filepath.Join(root, "acme/.uf/cache"), "status", "--porcelain")); got != "" {
		t.Errorf("cache churn left: %q", got)
	}
	for _, rel := range []string{"acme/.uf/ahead", "acme/.uf/dirty", "acme/.uf/feature", "acme@fox/.uf/busy"} {
		if fileExists(filepath.Join(root, rel, "b.txt")) {
			t.Errorf("%s moved", rel)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(root, "acme/.uf/dirty/a.txt")); string(b) != "mine\n" {
		t.Errorf("dirty overlay's change gone: %q", b)
	}

	// Each overlay's row carries what the pass did there; the machine's
	// overlays row shows only while it runs or when it failed.
	if rows := d.overlayRows([]Machine{d.localMachine()}, d.upkeepingDirs(), d.lastUpkeeps()); len(rows) != 0 {
		t.Fatalf("overlays row after a pass that didn't fail: %+v", rows)
	}
	ups := d.lastUpkeeps()
	for rel, want := range map[string]string{
		"acme/.uf/agents":     "fast-forward main by 1",
		"acme/.uf/cache":      "restore Dewey's cache; fast-forward main by 1",
		"acme/.uf/dirty":      "left: 1 uncommitted; work no gh-hud run left: not backed up",
		"acme@fox/.uf/busy":   "left: in use by a run",
		"acme/.uf/feature":    "left: on feature, not main",
		"acme@fox/.uf/agents": "fast-forward main by 1",
	} {
		if u, ok := ups[deweyBaseKey("", root+"/"+rel)]; !ok || u.String() != want || u.At.IsZero() {
			t.Errorf("%s: last upkeep %q (%v), want %q", rel, u, ok, want)
		}
	}

	// Again: only what it leaves.
	u, _ = d.syncAllOverlays(context.Background(), d.localMachine())
	if len(u.Did) != 0 || !sameSet(u.Left, wantLeft) {
		t.Errorf("second sync = %q", u)
	}
}

// Report fetches and says what it would do, and moves nothing.
func TestSyncAllOverlaysReport(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepReport)
	u, err := d.syncAllOverlays(context.Background(), d.localMachine())
	if err != nil {
		t.Fatal(err)
	}
	if !u.Report || !slices.Contains(u.Did, "fast-forward acme/.uf/agents by 1") {
		t.Errorf("report = %q", u)
	}
	if !strings.HasPrefix(u.String(), "would ") {
		t.Errorf("report reads %q", u)
	}
	if fileExists(filepath.Join(root, "acme/.uf/agents/b.txt")) {
		t.Error("report mode fast-forwarded")
	}
	if got := strings.TrimSpace(gitRun(t, filepath.Join(root, "acme/.uf/cache"), "status", "--porcelain")); got == "" {
		t.Error("report mode restored the cache")
	}
	d.opts.Upkeep = config.UpkeepOff
	if _, err := d.syncAllOverlays(context.Background(), d.localMachine()); !errors.Is(err, errUpkeepSkipped) {
		t.Errorf("off: %v, want skipped", err)
	}
}

// The upkeep sweep syncs the overlays with no checkout due, once per
// upkeepEvery, and the Workspaces read carries the row.
func TestStartUpkeepSyncsOverlays(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepAuto)
	m := d.localMachine()
	if !d.overlaysDue(m, time.Now()) {
		t.Fatal("not due before the first sync")
	}
	d.StartUpkeep(nil)
	d.upkeepWork.Wait()
	if !fileExists(filepath.Join(root, "acme/.uf/agents/b.txt")) {
		t.Fatal("the sweep didn't fast-forward")
	}
	if d.overlaysDue(m, time.Now()) {
		t.Error("due again right after")
	}
	if !d.overlaysDue(m, time.Now().Add(upkeepEvery)) {
		t.Error("not due an upkeepEvery later")
	}
	var found int
	for _, h := range d.Workspaces(context.Background()) {
		if h.IsOverlays() {
			t.Errorf("an overlays row after a pass that didn't fail: %+v", h)
		}
		if h.Overlay && h.LastUpkeep != nil {
			found++
		}
	}
	if found != 7 {
		t.Errorf("%d overlay rows with a last upkeep, want 7", found)
	}
}

// A root with no overlays records nothing (no row) but isn't due again
// until upkeepEvery passes.
func TestSyncAllOverlaysNone(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Upkeep = config.UpkeepAuto
	m := d.localMachine()
	if _, err := d.syncAllOverlays(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if rows := d.overlayRows([]Machine{m}, d.upkeepingDirs(), d.lastUpkeeps()); len(rows) != 0 {
		t.Errorf("rows = %+v", rows)
	}
	if d.overlaysDue(m, time.Now()) {
		t.Error("due again right after")
	}
}

// sameSet reports whether a and b hold the same strings in any order.
func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func TestParseOverlays(t *testing.T) {
	u, each := parseOverlays("noise\nOV at\ta/.uf/x\nOV did\ta/.uf/x\tfast-forward a/.uf/x by 2\tfast-forward main by 2\n"+
		"OV at\tb/.uf/y\nOV left\tb/.uf/y\ton wip, not main\nOV at\tc/.uf/z\n", false)
	if len(each) != 3 || !slices.Equal(u.Did, []string{"fast-forward a/.uf/x by 2"}) || !slices.Equal(u.Left, []string{"b/.uf/y: on wip, not main"}) {
		t.Errorf("parse = %+v %v", u, each)
	}
	if each["a/.uf/x"].String() != "fast-forward main by 2" || each["b/.uf/y"].String() != "left: on wip, not main" ||
		each["c/.uf/z"].String() != "up to date" {
		t.Errorf("each = %+v", each)
	}
	if u, _ := parseOverlays("OV err no ghws root\n", true); u.Err != "no ghws root" || !u.Failed() {
		t.Errorf("err = %+v", u)
	}
}

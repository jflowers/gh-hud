package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// overlayRun is a finished issue run in root's acme workspace that left
// left, ended ago.
func overlayRun(d *Dispatcher, root string, ago time.Duration, left ...string) Record {
	end := time.Now().Add(-ago)
	return Record{Task: TaskIssue, Ref: "acme/r#8", Num: 8, Machine: d.localMachine().key(), Workspace: "acme",
		Dir: root + "/acme/r", Left: left, StartedAt: end.Add(-time.Hour), FinishedAt: &end}
}

// The overlay sweep saves the work a finished run left only in an overlay
// to a wip branch with a draft PR, puts the overlay back on main at its
// remote's tip, and placement stops passing the workspace by. Work no
// run left stays.
func TestSyncAllOverlaysSavesRunWork(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepAuto)
	argv := fakeGH(t)
	dirty := root + "/acme/.uf/dirty"
	upstream := strings.TrimSpace(gitRun(t, dirty, "remote", "get-url", "origin"))
	run := overlayRun(d, root, time.Hour, "overlay .uf/dirty: uncommitted  M a.txt")
	d.records = []Record{run}
	d.noteOverlayRefused("", "acme", "overlay .uf/dirty: uncommitted changes")

	u, err := d.syncAllOverlays(context.Background(), d.localMachine())
	if err != nil {
		t.Fatal(err)
	}
	wip := "wip/acme/dirty-issue-8-" + run.StartedAt.UTC().Format("20060102T1504")
	if !slices.Contains(u.Did, "save acme/.uf/dirty's work (acme/r#8) to origin/"+wip) ||
		slices.Contains(u.Left, "acme/.uf/dirty: 1 uncommitted") || !slices.Contains(u.Left, "acme/.uf/ahead: 1 unpushed commit(s)") {
		t.Errorf("pass did %q\nleft %q", u.Did, u.Left)
	}
	if got := gitRun(t, upstream, "show", wip+":a.txt"); got != "mine\n" {
		t.Errorf("saved a.txt = %q", got)
	}
	if st := porcelain(t, dirty); st != "" {
		t.Errorf("overlay after save: %q", st)
	}
	if !fileExists(filepath.Join(dirty, "b.txt")) {
		t.Error("overlay not put back at its remote's tip")
	}
	call := string(mustRead(t, argv))
	if !strings.Contains(call, "pr create --draft") || !strings.Contains(call, "acme/r#8") {
		t.Errorf("gh call = %q", call)
	}
	if got := d.overlayWorkSnapshot()[""]["acme"]; got != "" {
		t.Errorf("placement still passes acme by: %q", got)
	}

	ups := d.lastUpkeeps()
	if o := ups[deweyBaseKey("", dirty)]; !strings.Contains(o.String(), "draft PR https://github.com/acme/r/pull/7") {
		t.Errorf("overlay's last upkeep = %q", o)
	}
	// The ahead overlay's commit is no run's (the newest run in acme
	// doesn't name it): left.
	if o := ups[deweyBaseKey("", root+"/acme/.uf/ahead")]; !slices.Contains(o.Left, "work no gh-hud run left: not backed up") {
		t.Errorf("ahead overlay's last upkeep = %q", o)
	}
}

// A run that also left work in its checkout waits for a retry before its
// overlay work is saved, as the checkout's backup does; report says what
// it would save and changes nothing.
func TestSyncAllOverlaysBackupWaitsAndReports(t *testing.T) {
	d, root := overlaysTest(t, config.UpkeepAuto)
	fakeGH(t)
	dirty := root + "/acme/.uf/dirty"
	d.records = []Record{overlayRun(d, root, time.Hour, "uncommitted  M x.go", "overlay .uf/dirty: uncommitted  M a.txt")}
	u, err := d.syncAllOverlays(context.Background(), d.localMachine())
	if err != nil {
		t.Fatal(err)
	}
	o := d.lastUpkeeps()[deweyBaseKey("", dirty)]
	if !slices.ContainsFunc(o.Left, func(l string) bool { return strings.HasPrefix(l, "acme/r#8's work waits for a retry until ") }) ||
		slices.ContainsFunc(u.Did, func(l string) bool { return strings.HasPrefix(l, "save ") }) {
		t.Errorf("waiting run: overlay %q, pass %q", o, u)
	}

	d, root = overlaysTest(t, config.UpkeepReport)
	dirty = root + "/acme/.uf/dirty"
	d.records = []Record{overlayRun(d, root, upkeepGrace+time.Hour, "uncommitted  M x.go", "overlay .uf/dirty: uncommitted  M a.txt")}
	u, err = d.syncAllOverlays(context.Background(), d.localMachine())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(u.Did, func(l string) bool {
		return strings.HasPrefix(l, "save acme/.uf/dirty's work to origin/wip/acme/dirty-issue-8-")
	}) {
		t.Errorf("report = %q", u)
	}
	if b, _ := os.ReadFile(filepath.Join(dirty, "a.txt")); string(b) != "mine\n" {
		t.Error("report mode saved the work away")
	}
}

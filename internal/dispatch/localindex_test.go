package dispatch

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/ghws"
)

// The hub's own index is rescanned like a worker's: a checkout ghws adds
// after start (a repo newly listed in the org's .ghws.toml) shows up once
// the index is remoteIndexTTL old, cut down to the fleet's orgs, and a
// failed rescan keeps the last good index.
func TestLocalIndexRediscover(t *testing.T) {
	start := ghws.NewIndex([]ghws.Checkout{
		{Workspace: "acme@a", Repo: "acme/r", Dir: "/hub/acme@a/r", Instance: true},
	})
	later := ghws.NewIndex([]ghws.Checkout{
		{Workspace: "acme@a", Repo: "acme/r", Dir: "/hub/acme@a/r", Instance: true},
		{Workspace: "acme@a", Repo: "acme/new", Dir: "/hub/acme@a/new", Instance: true},
		{Workspace: "other@b", Repo: "other/s", Dir: "/hub/other@b/s", Instance: true},
	})
	var next *ghws.Index
	var nextErr error
	calls := 0
	d, err := New(Options{
		Root: t.TempDir(), StateDir: t.TempDir(), Orgs: []string{"acme"},
		LocalIndex: start,
		Dirs:       []string{"/hub/acme@a/r"},
		Rediscover: func() (*ghws.Index, error) { calls++; return next, nextErr },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.epicWork.Wait)
	dirs := func(ix *ghws.Index) []string {
		var out []string
		for _, co := range ix.Checkouts() {
			out = append(out, co.Dir)
		}
		slices.Sort(out)
		return out
	}
	expire := func() {
		d.localMu.Lock()
		d.local.at = time.Now().Add(-remoteIndexTTL - time.Second)
		d.localMu.Unlock()
	}

	// Fresh: the start's index, no rescan.
	next = later
	if got := dirs(d.localIndex()); !slices.Equal(got, []string{"/hub/acme@a/r"}) || calls != 0 {
		t.Errorf("fresh index = %v (%d rescans), want the start's and none", got, calls)
	}

	// Stale: rescanned, fleet orgs only, and its sessions are listed.
	expire()
	want := []string{"/hub/acme@a/new", "/hub/acme@a/r"}
	if got := dirs(d.localIndex()); !slices.Equal(got, want) || calls != 1 {
		t.Errorf("rescanned index = %v (%d rescans), want %v and one", got, calls, want)
	}
	if got := d.sessionScanDirs(); !slices.Contains(got, "/hub/acme@a/new") {
		t.Errorf("session dirs = %v, want the new checkout listed", got)
	}
	if got := d.localIndex(); calls != 1 || got == nil {
		t.Errorf("second read rescanned (%d rescans), want the cached index", calls)
	}

	// A failed rescan keeps the last good index.
	expire()
	next, nextErr = nil, errors.New("ghws root: gone")
	if got := dirs(d.localIndex()); !slices.Equal(got, want) || calls != 2 {
		t.Errorf("after a failed rescan = %v (%d rescans), want %v kept", got, calls, want)
	}

	// The hook carries over a config reload, like the index it refreshes.
	o := d.o()
	o.Rediscover = nil
	d.SetOptions(o)
	if d.o().Rediscover == nil {
		t.Error("SetOptions dropped Rediscover")
	}
}

// Without Rediscover (tests, a hub with no ghws root) the start's index
// and dirs stand for the dispatcher's life.
func TestLocalIndexStatic(t *testing.T) {
	start := ghws.NewIndex([]ghws.Checkout{
		{Workspace: "acme@a", Repo: "acme/r", Dir: "/hub/acme@a/r", Instance: true},
	})
	d, err := New(Options{
		Root: t.TempDir(), StateDir: t.TempDir(), Orgs: []string{"acme"},
		LocalIndex: start, Dirs: []string{"/hub/acme@a/r"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.epicWork.Wait)
	d.local.at = time.Now().Add(-time.Hour)
	if cos := d.localIndex().Checkouts(); len(cos) != 1 {
		t.Errorf("static index = %v, want the start's", cos)
	}
	if got := d.sessionScanDirs(); !slices.Equal(got, []string{"/hub/acme@a/r"}) {
		t.Errorf("static session dirs = %v", got)
	}
}

package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
)

// gh-hud supervisor: the usage floor. The three acts this command ships
// are the only ones it runs; anything else — including the pause and
// resume acts later tasks add — is the usage, exit 2, until they land.
// The checks run before the dial, so no hub needs to answer.
func TestRunSupervisorUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := runSupervisor(nil, &out, &errb); code != 2 || !strings.Contains(errb.String(), "gh-hud supervisor approve") {
		t.Errorf("no acts: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"pause"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "gh-hud supervisor object") {
		t.Errorf("an act that hasn't landed: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"approve"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "want one window id") {
		t.Errorf("approve without an id: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"windows", "epicPlan|acme/app|1a2b3c4d"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "takes no arguments") {
		t.Errorf("windows with an argument: code %d, stderr %s", code, errb.String())
	}
}

// serveHub stands a hubtest.Fake on a temp dir's socket — the hub the
// command's own -state-dir flag then reaches — and answers its cancel.
func serveTestHub(t *testing.T, snap hub.Snapshot) string {
	t.Helper()
	dir := shortDir(t)
	l, err := api.ListenUnix(filepath.Join(dir, api.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = api.Serve(ctx, l, &hubtest.Fake{Snap: snap}) }()
	return dir
}

// TestRunSupervisorWindowsListsTheOpenHolds runs the whole read end to
// end (specs/259, T033): a hub on a temp dir's socket serves a snapshot
// with two open holds — through the API's own conversion, so the wire
// shape is what a real hub sends — and the command answers one line per
// hold, oldest first, with the id approve and object take, the epic,
// when it opened and how long it runs. The UTC fallback rides only
// where the window recorded it, and the times are built in time.Local
// so the rendered clock never depends on the machine running the test
// (constitution VI).
func TestRunSupervisorWindowsListsTheOpenHolds(t *testing.T) {
	older := dispatch.ObjectionWindow{
		ID: "epicPlan|acme/app|1a2b3c4d", EpicRef: "acme/app#7", Repo: "acme/app", PlanHash: "1a2b3c4d",
		OpenedAt:        time.Date(2026, 12, 30, 9, 0, 0, 0, time.Local),
		CountedDuration: 4 * time.Hour,
		State:           dispatch.WindowStateOpen,
	}
	newer := older
	newer.ID, newer.EpicRef, newer.Repo, newer.PlanHash = "epicPlan|acme/lib|2b3c4d5e", "acme/lib#4", "acme/lib", "2b3c4d5e"
	newer.OpenedAt = older.OpenedAt.Add(time.Hour)
	newer.CountedDuration = 90 * time.Minute
	newer.TZFallbackUTC = true
	dir := serveTestHub(t, hub.Snapshot{ObjectionWindows: []dispatch.ObjectionWindow{older, newer}})
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "windows"}, &out, &errb); code != 0 {
		t.Fatalf("windows: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
	want := "epicPlan|acme/app|1a2b3c4d  acme/app#7  opened 2026-12-30 09:00, runs 4h counted\n" +
		"epicPlan|acme/lib|2b3c4d5e  acme/lib#4  opened 2026-12-30 10:00, runs 1h30m counted [UTC fallback]\n"
	if got := out.String(); got != want {
		t.Errorf("windows output:\n%s\nwant:\n%s", got, want)
	}
	if errb.Len() != 0 {
		t.Errorf("stderr = %s, want quiet", errb.String())
	}
}

// TestRunSupervisorWindowsEmptyIsQuiet: no open holds is success — "no
// open windows" on stderr, a quiet stdout and exit 0 — the shape a
// script piping the list reads on, the one `gh-hud decisions` set for
// its empty page (specs/258).
func TestRunSupervisorWindowsEmptyIsQuiet(t *testing.T) {
	dir := serveTestHub(t, hub.Snapshot{})
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "windows"}, &out, &errb); code != 0 || out.Len() != 0 ||
		!strings.Contains(errb.String(), "no open windows") {
		t.Errorf("empty windows: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
}

// TestRunSupervisorWindowsUnreachableHub: a socket nobody answers on —
// a hub that died — is an error that says so, exit 1; the read never
// invents a list. The socket file is left behind on close, the state a
// crashed hub would leave.
func TestRunSupervisorWindowsUnreachableHub(t *testing.T) {
	dir := shortDir(t)
	sock := filepath.Join(dir, api.SocketName)
	l, err := api.ListenUnix(sock)
	if err != nil {
		t.Fatal(err)
	}
	if ul, ok := l.(interface{ SetUnlinkOnClose(bool) }); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = l.Close()
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "windows"}, &out, &errb); code != 1 ||
		!strings.Contains(errb.String(), "no hub is running here") {
		t.Errorf("dead hub: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
}

// errFetcher answers every Fetch with a failure — a hub that vanished
// between the dial and the read.
type errFetcher struct{}

func (errFetcher) Fetch(context.Context) (hub.Snapshot, error) {
	return hub.Snapshot{}, errors.New("hub went away")
}

// TestSupervisorWindowsFetchFailure: the read is fail-loud — a fetch
// that errors says so on stderr, exit 1, never a list from a stale
// cache.
func TestSupervisorWindowsFetchFailure(t *testing.T) {
	var out, errb bytes.Buffer
	if code := supervisorWindows(context.Background(), errFetcher{}, &out, &errb); code != 1 ||
		!strings.Contains(errb.String(), "gh-hud supervisor windows: hub went away") {
		t.Errorf("failed fetch: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
}

// TestWindowCount_MatchesTheNotificationsWords pins the duration words
// the CLI prints — the same ones the window-opened notification teaches
// (hub.objectionWindowCount), so one window never reads two ways: whole
// hours as "4h", never Go's "4h0m0s", and a mixed one as "1h30m".
func TestWindowCount_MatchesTheNotificationsWords(t *testing.T) {
	for _, tc := range []struct {
		name string
		d    time.Duration
		want string
	}{
		{"the default 4h window", 4 * time.Hour, "4h"},
		{"a half-hour over four", 2*time.Hour + 30*time.Minute, "2h30m"},
		{"ninety minutes", 90 * time.Minute, "1h30m"},
		{"a sub-minute remainder rounds to the minute", 90*time.Minute + 500*time.Millisecond, "1h30m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := windowCount(tc.d); got != tc.want {
				t.Errorf("windowCount(%s) = %q, want %q", tc.d, got, tc.want)
			}
		})
	}
}

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
)

// gh-hud supervisor: the usage floor. The five acts this command ships
// are the only ones it runs; anything else is the usage, exit 2. The
// checks run before the dial, so no hub needs to answer.
func TestRunSupervisorUsage(t *testing.T) {
	var out, errb bytes.Buffer
	if code := runSupervisor(nil, &out, &errb); code != 2 || !strings.Contains(errb.String(), "gh-hud supervisor approve") {
		t.Errorf("no acts: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"stop"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "gh-hud supervisor object") {
		t.Errorf("an act this command doesn't run: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"approve"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "want one window id") {
		t.Errorf("approve without an id: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"windows", "epicPlan|acme/app|1a2b3c4d"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "takes no arguments") {
		t.Errorf("windows with an argument: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"pause", "epicPlan|acme/app|1a2b3c4d"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "takes no arguments") {
		t.Errorf("pause with an argument: code %d, stderr %s", code, errb.String())
	}
	errb.Reset()
	if code := runSupervisor([]string{"resume", "epicPlan|acme/app|1a2b3c4d"}, &out, &errb); code != 2 || !strings.Contains(errb.String(), "takes no arguments") {
		t.Errorf("resume with an argument: code %d, stderr %s", code, errb.String())
	}
}

// serveHub stands a hubtest.Fake on a temp dir's socket — the hub the
// command's own -state-dir flag then reaches — and answers its cancel.
// The socket vouches the owner the real one does (main.go's
// WithOwnerCaller), so owner-only acts run; reads never ask. The fake
// comes back too, so a test can assert the act that reached it.
func serveTestHub(t *testing.T, snap hub.Snapshot) (string, *hubtest.Fake) {
	t.Helper()
	dir := shortDir(t)
	l, err := api.ListenUnix(filepath.Join(dir, api.SocketName))
	if err != nil {
		t.Fatal(err)
	}
	fake := &hubtest.Fake{Snap: snap}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = api.Serve(ctx, l, fake, api.WithOwnerCaller()) }()
	return dir, fake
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
	dir, _ := serveTestHub(t, hub.Snapshot{ObjectionWindows: []dispatch.ObjectionWindow{older, newer}})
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
	dir, _ := serveTestHub(t, hub.Snapshot{})
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "windows"}, &out, &errb); code != 0 || out.Len() != 0 ||
		!strings.Contains(errb.String(), "no open windows") {
		t.Errorf("empty windows: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
}

// TestRunSupervisorResumeLiftsTheBrake runs the lift end to end
// (specs/259, FR-021): a hub on a temp dir's socket answers, the command
// reaches its backend — the fake records the one act — and the line it
// prints carries the boundedness the FR promises: only the kinds in
// delegate come back, never the whole delegation the pause stopped.
func TestRunSupervisorResumeLiftsTheBrake(t *testing.T) {
	dir, fake := serveTestHub(t, hub.Snapshot{})
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "resume"}, &out, &errb); code != 0 {
		t.Fatalf("resume: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
	if fake.Called("ResumeDelegation") != 1 {
		t.Errorf("backend calls = %v, want the lift", fake.Calls)
	}
	if got, want := out.String(), "delegation resumed: only the kinds in delegate run again\n"; got != want {
		t.Errorf("resume output = %q, want %q", got, want)
	}
	if errb.Len() != 0 {
		t.Errorf("stderr = %s, want quiet", errb.String())
	}
}

// TestRunSupervisorPauseStopsEverything runs the pull end to end
// (specs/259, FR-019): a hub on a temp dir's socket answers, the command
// reaches its backend — the fake records the one act — and the line it
// prints carries what the FR promises: every delegated kind waits for
// the owner until the resume lifts the brake.
func TestRunSupervisorPauseStopsEverything(t *testing.T) {
	dir, fake := serveTestHub(t, hub.Snapshot{})
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "pause"}, &out, &errb); code != 0 {
		t.Fatalf("pause: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
	if fake.Called("PauseDelegation") != 1 {
		t.Errorf("backend calls = %v, want the pull", fake.Calls)
	}
	if got, want := out.String(), "delegation paused: every delegated kind waits for you until you resume\n"; got != want {
		t.Errorf("pause output = %q, want %q", got, want)
	}
	if errb.Len() != 0 {
		t.Errorf("stderr = %s, want quiet", errb.String())
	}
}

// TestRunSupervisorApproveAppliesThePlan runs the settle end to end
// (specs/259, FR-012): a hub on a temp dir's socket answers, the command
// reaches its backend — the fake records the apply on that exact window
// — and the line it prints names the window and what became of it: the
// plan applied, now.
func TestRunSupervisorApproveAppliesThePlan(t *testing.T) {
	dir, fake := serveTestHub(t, hub.Snapshot{})
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "approve", "epicPlan|acme/app|1a2b3c4d"}, &out, &errb); code != 0 {
		t.Fatalf("approve: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
	if len(fake.Calls) != 1 || fake.Calls[0] != "ApproveObjectionWindow epicPlan|acme/app|1a2b3c4d" {
		t.Errorf("backend calls = %v, want the apply on that window", fake.Calls)
	}
	if got, want := out.String(), "epicPlan|acme/app|1a2b3c4d: plan applied\n"; got != want {
		t.Errorf("approve output = %q, want %q", got, want)
	}
	if errb.Len() != 0 {
		t.Errorf("stderr = %s, want quiet", errb.String())
	}
}

// TestRunSupervisorObjectClosesWithoutApplying is the settle's other
// half (FR-012): the window closes, nothing applies, and the line it
// prints says exactly that — the owner's objection stands without
// their needing to hold the window open.
func TestRunSupervisorObjectClosesWithoutApplying(t *testing.T) {
	dir, fake := serveTestHub(t, hub.Snapshot{})
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "object", "epicPlan|acme/lib|2b3c4d5e"}, &out, &errb); code != 0 {
		t.Fatalf("object: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
	if len(fake.Calls) != 1 || fake.Calls[0] != "ObjectObjectionWindow epicPlan|acme/lib|2b3c4d5e" {
		t.Errorf("backend calls = %v, want the close on that window", fake.Calls)
	}
	if got, want := out.String(), "epicPlan|acme/lib|2b3c4d5e: closed without applying\n"; got != want {
		t.Errorf("object output = %q, want %q", got, want)
	}
	if errb.Len() != 0 {
		t.Errorf("stderr = %s, want quiet", errb.String())
	}
}

// TestRunSupervisorSettleUnreachableHub: the settle's own dial — a
// socket nobody answers on, the state a crashed hub would leave — is an
// error that says so, exit 1; nothing settles against a dead hub.
func TestRunSupervisorSettleUnreachableHub(t *testing.T) {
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
	if code := runSupervisor([]string{"-state-dir", dir, "approve", "epicPlan|acme/app|1a2b3c4d"}, &out, &errb); code != 1 ||
		!strings.Contains(errb.String(), "no hub is running here") {
		t.Errorf("dead hub: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
}

// TestRunSupervisorSettleFailure: the settle is fail-loud — an act the
// hub refuses says so on stderr naming the act, exit 1, never the
// settled line (the same shape the read's fetch failure sets).
func TestRunSupervisorSettleFailure(t *testing.T) {
	dir, fake := serveTestHub(t, hub.Snapshot{})
	fake.Err = errors.New("window already settled")
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"-state-dir", dir, "approve", "epicPlan|acme/app|1a2b3c4d"}, &out, &errb); code != 1 ||
		!strings.Contains(errb.String(), "gh-hud supervisor approve: window already settled") {
		t.Errorf("failed settle: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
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

// errResumer answers the lift with a failure — a hub that vanished
// between the dial and the act.
type errResumer struct{}

func (errResumer) ResumeDelegation(context.Context) error {
	return errors.New("hub went away")
}

// TestSupervisorResumeFailure: the lift is fail-loud — an act that
// errors says so on stderr, exit 1, never the resumed line.
func TestSupervisorResumeFailure(t *testing.T) {
	var out, errb bytes.Buffer
	if code := supervisorResume(context.Background(), errResumer{}, &out, &errb); code != 1 ||
		!strings.Contains(errb.String(), "gh-hud supervisor resume: hub went away") {
		t.Errorf("failed lift: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
	}
}

// errPauser answers the pull with a failure — a hub that vanished
// between the dial and the act.
type errPauser struct{}

func (errPauser) PauseDelegation(context.Context) error {
	return errors.New("hub went away")
}

// TestSupervisorPauseFailure: the pull is fail-loud — an act that
// errors says so on stderr, exit 1, never the paused line.
func TestSupervisorPauseFailure(t *testing.T) {
	var out, errb bytes.Buffer
	if code := supervisorPause(context.Background(), errPauser{}, &out, &errb); code != 1 ||
		!strings.Contains(errb.String(), "gh-hud supervisor pause: hub went away") {
		t.Errorf("failed pull: code %d, stdout %s, stderr %s", code, out.String(), errb.String())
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

// check-command is the hook the hub's Claude runs put in front of a shell
// command: the call on stdin, the ruling on stdout, no hub needed.
func TestRunSupervisorCheckCommand(t *testing.T) {
	in, err := os.CreateTemp(t.TempDir(), "call")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := in.WriteString(`{"tool_input":{"command":"gh pr merge 1 -R acme/app"}}`); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	old := os.Stdin
	os.Stdin = in
	t.Cleanup(func() { os.Stdin = old; _ = in.Close() })
	var out, errb bytes.Buffer
	if code := runSupervisor([]string{"check-command"}, &out, &errb); code != 0 || !strings.Contains(out.String(), `"permissionDecision":"deny"`) {
		t.Errorf("code %d, stdout %s, stderr %s; want a deny", code, out.String(), errb.String())
	}
}

package dispatch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/lean"
	"github.com/jflowers/gh-hud/internal/model"
)

// fakeLeanHerdr is a herdr whose panes run what they're given here, in a
// process group of their own as a pane's shell has it, and that sees no
// agent unless LEAN_HERDR_STATUS gives the one in w1:p1 a status. Its calls
// go to the returned file. Every pane run holds the write end of the
// returned hold open, so the hold reads EOF once nothing a pane started is
// left: see panesGone.
func fakeLeanHerdr(t *testing.T) (calls string, hold *os.File) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls")
	bin := filepath.Join(dir, "herdr")
	fifo := filepath.Join(dir, "panes")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	// Non-blocking, so the open doesn't wait for a writer, and so the
	// pane's open for writing finds a reader and doesn't wait either.
	fd, err := syscall.Open(fifo, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	// Reads block from here on, on every system: Go can't poll a FIFO on
	// macOS, so a deadline isn't to be had there.
	if err := syscall.SetNonblock(fd, false); err != nil {
		t.Fatal(err)
	}
	hold = os.NewFile(uintptr(fd), fifo)
	t.Cleanup(func() { _ = hold.Close() })
	script := `#!/bin/sh
echo "$*" >>` + shellQuote(calls) + `
[ "$1" = --machine ] && shift 2
fail=${LEAN_HERDR_FAIL:-}
case "$1 $2" in
"status server") [ "$fail" = server ] && { echo boom >&2; exit 1; }; echo running ;;
"machine status") echo '[{"label":"fakew","status":"reachable"}]' ;;
"workspace list") [ "$fail" = workspace ] && { echo boom >&2; exit 1; }; echo '{"result":{"workspaces":[]}}' ;;
"workspace create") [ "$fail" = workspace ] && { echo boom >&2; exit 1; }; echo '{"result":{"workspace":{"workspace_id":"w1"}}}' ;;
"tab create") [ "$fail" = tab ] && { echo boom >&2; exit 1; }; echo '{"result":{"root_pane":{"pane_id":"w1:p1"}}}' ;;
"agent list")
  agents=
  [ -z "$LEAN_HERDR_STATUS" ] || agents='{"agent":"claude","agent_status":"'$LEAN_HERDR_STATUS'","pane_id":"w1:p1","workspace_id":"w1"}'
  echo '{"result":{"agents":['"$agents"']}}' ;;
"pane wait-output") [ "$fail" = wait ] && { echo boom >&2; exit 1; }; echo '{"result":{"matched_line":"ghhud-1-ready"}}' ;;
"pane run")
  # A real pane runs the command detached, in its own process group,
  # and pane run returns at once. exec makes the backgrounded shell
  # become the run instead of waiting on it with the caller's stdio
  # still open (what a plain eval would do); setsid gives the run its
  # own process group. Where setsid is missing (macOS), set -m makes
  # bash put the job in its own process group.
  case "$4" in
  "sh "*)
    [ "$fail" = run ] && { echo '{"error":{"code":"pane_not_found","message":"pane w1:p1 not found"},"id":"cli:request"}' >&2; exit 1; }
    [ -n "$LEAN_PANE_IGNORES" ] || {
    # fd 9 is the hold: opened here, before the run is backgrounded, so
    # it's open before pane run returns, and every process of the run
    # inherits it.
    exec 9>` + shellQuote(fifo) + `
    if command -v setsid >/dev/null 2>&1; then
      eval "exec setsid $4 >/dev/null 2>&1 </dev/null" &
    else
      set -m; eval "exec $4 >/dev/null 2>&1 </dev/null" &
    fi
  } ;;
  esac ;; # like the real one, a pane run that worked prints nothing
*) echo '{"result":{}}' ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls, hold
}

// panesGone kills the process group of every run of d that hasn't finished,
// then waits until nothing a fake pane started holds hold open: until then
// a launcher can still be writing its exit file under HOME, and removing
// HOME's TempDir fails with "directory not empty" (#1177). A finished run's
// group isn't signalled: it's over, and its pgid may belong to someone else
// by now.
func panesGone(t *testing.T, d *Dispatcher, hold *os.File) {
	t.Helper()
	for _, r := range d.snapshot() {
		if r.Runner == "herdr" && r.PID > 1 && !finished(r) {
			_ = syscall.Kill(-r.PID, syscall.SIGKILL)
		}
	}
	gone := make(chan error, 1)
	go func() {
		_, err := io.Copy(io.Discard, hold)
		gone <- err
	}()
	select {
	case err := <-gone:
		if err != nil {
			t.Errorf("reading the hold: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Error("a pane run outlived its test: the hold is still open after 30s")
	}
}

// remoteLean is a dispatcher with a worker, fakew, whose ssh and herdr run
// here, where [agents.claude] runs, and a fake claude on PATH that runs
// script.
func remoteLean(t *testing.T, script string) (*Dispatcher, Machine, ghws.Checkout, string) {
	t.Helper()
	fakeSSH(t)
	calls, hold := fakeLeanHerdr(t)
	t.Setenv("HOME", t.TempDir())
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, "claude"), "#!/bin/sh\n"+script)
	if err := os.Chmod(filepath.Join(bin, "claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// ssh runs a login shell, whose profile may put a real claude first.
	writeFile(t, filepath.Join(os.Getenv("HOME"), ".bash_profile"), "PATH="+shellQuote(bin)+":$PATH\n")
	upstream, _ := setupClone(t)
	root := t.TempDir()
	dir := ghwsCheckout(t, root, "acme@a", upstream, "r")
	w := Machine{Name: "fakew", SSH: "fakew", Max: 1, GhwsRoot: root, Enabled: true}
	d := newTestDispatcher(t, "refuse")
	d.opts.Runner = "herdr"
	d.opts.Machines = []Machine{w}
	d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Repos: []string{"acme/r"}, PermissionMode: "auto", Machines: []string{"fakew"}}}
	d.leanPull = func(context.Context, string, int) (lean.Pull, string, error) {
		p := lean.Pull{State: "open", UpdatedAt: time.Now()}
		p.User.Login = "me"
		return p, "me", nil
	}
	// No opencode here: a listing hook keeps the busy check and Sessions
	// from shelling out to a real opencode that isn't installed.
	d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) { return nil, nil }
	d.leanProbeEvery = 0
	// Registered after HOME's TempDir, so it runs before that is removed.
	t.Cleanup(func() { panesGone(t, d, hold) })
	return d, w, ghws.Checkout{Dir: dir, Workspace: "acme@a", Repo: "acme/r", Instance: true}, calls
}

// reapUntilFinished runs the reaper until the only record is finished.
func reapUntilFinished(t *testing.T, d *Dispatcher) Record {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		d.mu.Lock()
		d.reapLeanLocked(time.Now())
		d.mu.Unlock()
		if recs := d.snapshot(); len(recs) == 1 && finished(recs[0]) {
			return recs[0]
		}
	}
	t.Fatal("the run never finished")
	return Record{}
}

func TestLeanRemote_RunsInAPaneAndFinishes(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, calls := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
printf '%s\n' '`+leanDone+`'
`)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Machine != "fakew" || rec.Runner != "herdr" || rec.PaneID != "w1:p1" || rec.PID <= 0 || rec.Agent != "claude" {
		t.Errorf("record = machine %q runner %q pane %q pgid %d agent %q", rec.Machine, rec.Runner, rec.PaneID, rec.PID, rec.Agent)
	}
	if want := filepath.Join(os.Getenv("HOME"), ".local/state/gh-hud/lean") + "/"; !strings.HasPrefix(rec.Log, want) {
		t.Errorf("log = %q, want it under %s", rec.Log, want)
	}
	if !recordLive(rec, nil) {
		t.Error("a running remote lean run isn't live without a herdr agent")
	}
	got := reapUntilFinished(t, d)
	if got.ExitCode == nil || *got.ExitCode != 0 || !strings.HasPrefix(got.Summary, "Opened it.") {
		t.Errorf("outcome = %v %q %q, want ok", got.ExitCode, got.Summary, got.FailReason)
	}
	tr, err := d.Transcript(context.Background(), Run{SessionID: got.SessionID, Agent: "claude", Machine: "fakew", Log: got.Log})
	if err != nil || !strings.HasPrefix(tr, `{"messages":`) {
		t.Errorf("transcript = %.80q, %v", tr, err)
	}
	b, _ := os.ReadFile(calls)
	for _, want := range []string{"--machine fakew pane run w1:p1 sh '" + rec.Log + ".sh'", "--machine fakew pane close w1:p1"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("herdr calls lack %q:\n%s", want, b)
		}
	}
}

func TestLeanRemote_NotLoggedIn(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, `echo '{"loggedIn":false}'; exit 1`)
	_, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err == nil || !strings.Contains(err.Error(), "claude isn't logged in on fakew") {
		t.Fatalf("Dispatch = %v, want the login refusal naming fakew", err)
	}
}

func TestLeanRemote_Cancel(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
echo started; sleep 60
`)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	// Dirty the checkout the way an interrupted agent leaves it: a stray
	// file and a tracked modification. The discard after the cancel must
	// clean both.
	writeFile(t, filepath.Join(co.Dir, "stray.txt"), "stray\n")
	writeFile(t, filepath.Join(co.Dir, "a.txt"), "modified\n")
	if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
		t.Fatal(err)
	}
	var got Record
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if recs := d.snapshot(); len(recs) == 1 && finished(recs[0]) {
			got = recs[0]
			break
		}
	}
	if !got.Cancelled || got.FinishedAt == nil {
		t.Fatalf("after cancel: cancelled %v finished %v", got.Cancelled, got.FinishedAt)
	}
	if got.FailReason != cancelReason {
		t.Errorf("reason = %q, want %q", got.FailReason, cancelReason)
	}
	if !got.Cleaned {
		t.Error("the checkout wasn't cleaned after the cancel")
	}
	if out := gitRun(t, co.Dir, "status", "--porcelain"); strings.TrimSpace(out) != "" {
		t.Errorf("the checkout is dirty after the cancel's discard:\n%s", out)
	}
	if st, err := leanState(context.Background(), w, got, lean.Look); err != nil || st == lean.ProbeLive {
		t.Errorf("after cancel the run is %q (%v), want it gone", st, err)
	}
}

func TestLeanRemote_StopsRunsPastFourHours(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
sleep 60
`)
	if _, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false); err != nil {
		t.Fatal(err)
	}
	aged := time.Now().Add(-d.leanMaxRun() - time.Minute)
	d.mu.Lock()
	d.records[0].StartedAt = aged
	d.mu.Unlock()
	got := reapUntilFinished(t, d)
	if got.ExitCode == nil || *got.ExitCode != 1 || !strings.Contains(got.FailReason, "stopped after 4h0m0s") {
		t.Errorf("outcome = %v %q, want stopped after 4h", got.ExitCode, got.FailReason)
	}
}

// termProof is a fake claude that ignores SIGTERM, as an agent that
// traps it and never finishes does; sleep inherits the ignore.
const termProof = `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
trap '' TERM; echo started; sleep 60
`

// startedRemote waits until rec's fake claude has logged that it started,
// so a stop lands after its trap is set.
func startedRemote(t *testing.T, rec Record) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, _ := os.ReadFile(rec.Log); strings.Contains(string(b), "started") {
			return
		}
	}
	t.Fatal("the fake claude never started")
}

// remoteGone fails t unless rec's process group on w is empty soon after
// its record finished: SIGKILL's victims can take a moment to be reaped.
func remoteGone(t *testing.T, w Machine, rec Record) {
	t.Helper()
	st := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var err error
		if st, err = leanState(context.Background(), w, rec, lean.Look); err == nil && st != lean.ProbeLive {
			return
		}
	}
	t.Errorf("after the run finished it is still %q on %s, want it gone", st, w.Name)
}

// A cancelled run that ignores SIGTERM gets SIGKILL once the grace is
// over, so the hub doesn't mark it finished while it runs on.
func TestLeanRemote_CancelKillsARunThatIgnoresTerm(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, termProof)
	d.leanKillGrace = 200 * time.Millisecond
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	startedRemote(t, rec)
	if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
		t.Fatal(err)
	}
	var got Record
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if recs := d.snapshot(); len(recs) == 1 && finished(recs[0]) {
			got = recs[0]
			break
		}
	}
	if !got.Cancelled || got.FailReason != cancelReason {
		t.Fatalf("after cancel: cancelled %v reason %q, want %q", got.Cancelled, got.FailReason, cancelReason)
	}
	remoteGone(t, w, got)
}

// A run past its cap that ignores SIGTERM gets SIGKILL once the first
// SIGTERM is leanKillGrace old, and finishes as stopped.
func TestLeanRemote_KillsRunsPastMaxRunThatIgnoreTerm(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, termProof)
	d.leanKillGrace = 200 * time.Millisecond
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	startedRemote(t, rec)
	d.mu.Lock()
	d.records[0].StartedAt = time.Now().Add(-d.leanMaxRun() - time.Minute)
	d.mu.Unlock()
	got := reapUntilFinished(t, d)
	if got.ExitCode == nil || *got.ExitCode != 1 || got.FailReason != "stopped after 4h0m0s" {
		t.Errorf("outcome = %v %q, want stopped after 4h0m0s", got.ExitCode, got.FailReason)
	}
	remoteGone(t, w, got)
	d.mu.Lock()
	left := len(d.leanTermed)
	d.mu.Unlock()
	if left != 0 {
		t.Errorf("leanTermed keeps %d entries after the run finished, want none", left)
	}
}

func TestLeanStopLocked(t *testing.T) {
	now := time.Now()
	t.Run("under the cap it only looks", func(t *testing.T) {
		d := &Dispatcher{leanKillGrace: time.Minute}
		if got := d.leanStopLocked("r", now, false); got != lean.Look {
			t.Errorf("stop = %v, want Look", got)
		}
		if len(d.leanTermed) != 0 {
			t.Errorf("leanTermed = %v, want nothing noted", d.leanTermed)
		}
	})
	t.Run("over the cap SIGTERM comes first, then SIGKILL after the grace", func(t *testing.T) {
		d := &Dispatcher{leanKillGrace: time.Minute}
		for _, tc := range []struct {
			at   time.Time
			want lean.Stop
		}{
			{now, lean.Term},
			{now.Add(59 * time.Second), lean.Term},
			{now.Add(time.Minute), lean.Kill},
			{now.Add(2 * time.Minute), lean.Kill},
		} {
			if got := d.leanStopLocked("r", tc.at, true); got != tc.want {
				t.Errorf("at +%s: stop = %v, want %v", tc.at.Sub(now), got, tc.want)
			}
		}
		if got := d.leanStopLocked("other", now.Add(2*time.Minute), true); got != lean.Term {
			t.Errorf("another run's first stop = %v, want Term", got)
		}
	})
	t.Run("a zero-value dispatcher waits cancelGone", func(t *testing.T) {
		d := &Dispatcher{}
		d.leanStopLocked("r", now, true)
		if got := d.leanStopLocked("r", now.Add(cancelGone-time.Second), true); got != lean.Term {
			t.Errorf("inside cancelGone: stop = %v, want Term", got)
		}
		if got := d.leanStopLocked("r", now.Add(cancelGone), true); got != lean.Kill {
			t.Errorf("at cancelGone: stop = %v, want Kill", got)
		}
	})
}

func TestLeanRemote_LauncherNeverStarts(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, calls := remoteLean(t, `echo '{"loggedIn":true}'`)
	t.Setenv("LEAN_PANE_IGNORES", "1")
	d.leanStartWait = time.Second
	_, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err == nil || !strings.Contains(err.Error(), "the launcher on fakew didn't start") {
		t.Fatalf("Dispatch = %v, want the launcher refusal", err)
	}
	if recs := d.snapshot(); len(recs) != 0 {
		t.Errorf("left %d records, want none", len(recs))
	}
	if b, _ := os.ReadFile(calls); !strings.Contains(string(b), "pane close w1:p1") {
		t.Errorf("the pane was left open:\n%s", b)
	}
	if files, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".local", "state", "gh-hud", "lean", "*")); len(files) != 0 {
		t.Errorf("left %d files on the worker, want none: %v", len(files), files)
	}
}

// Every leg of a remote lean launch that can fail before the record is
// kept must refuse the dispatch, leave no record, and close the pane when
// one exists.
func TestLeanRemote_LaunchFailures(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	ok := `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
printf '%s\n' '` + leanDone + `'
`
	for _, tc := range []struct {
		name, knob, sshKnob, want string
		closedPane                bool
	}{
		{name: "herdr server", knob: "server", want: "machine unreachable: herdr --machine fakew status server"},
		{name: "ssh write", sshKnob: "write", want: "write the launcher on fakew"},
		{name: "herdr workspace", knob: "workspace", want: "herdr workspace:"},
		{name: "herdr tab", knob: "tab", want: "herdr tab:"},
		{name: "pane ready", knob: "wait", want: "herdr pane ready:", closedPane: true},
		{name: "pane run", knob: "run", want: "start claude in herdr pane w1:p1: pane_not_found", closedPane: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, w, co, calls := remoteLean(t, ok)
			t.Setenv("LEAN_HERDR_FAIL", tc.knob)
			t.Setenv("GH_HUD_TEST_SSH_FAIL", tc.sshKnob)
			_, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Dispatch = %v, want it refusing with %q", err, tc.want)
			}
			if recs := d.snapshot(); len(recs) != 0 {
				t.Errorf("left %d records, want none", len(recs))
			}
			b, _ := os.ReadFile(calls)
			if tc.closedPane && !strings.Contains(string(b), "pane close w1:p1") {
				t.Errorf("the pane was left open:\n%s", b)
			}
			if !tc.closedPane && strings.Contains(string(b), "pane close") {
				t.Errorf("a pane was closed before one existed:\n%s", b)
			}
			if files, _ := filepath.Glob(filepath.Join(os.Getenv("HOME"), ".local", "state", "gh-hud", "lean", "*")); len(files) != 0 {
				t.Errorf("left %d files on the worker, want none: %v", len(files), files)
			}
		})
	}
}

// A dispatch through the candidate loop, not DispatchIn, must land the run
// on the machine [agents.claude] names: machineBlock reads the live agents
// config through cachedViewBase.
func TestLeanRemote_PlacedByDispatch(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, _, _, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
printf '%s\n' '`+leanDone+`'
`)
	rec, err := d.Dispatch(context.Background(), leanTask, leanItem(), false)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Machine != "fakew" || rec.PaneID != "w1:p1" || rec.Agent != "claude" {
		t.Errorf("record = machine %q pane %q agent %q, want fakew's pane with claude", rec.Machine, rec.PaneID, rec.Agent)
	}
	if got := reapUntilFinished(t, d); got.ExitCode == nil || *got.ExitCode != 0 {
		t.Errorf("outcome = %v %q, want ok", got.ExitCode, got.FailReason)
	}
	// With claude taken off fakew, the candidate loop must refuse instead of
	// placing the run anyway.
	cfg := d.opts.Agents["claude"]
	cfg.Machines = []string{"other"}
	d.opts.Agents["claude"] = cfg
	it := model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: 8, URL: "https://github.com/acme/r/issues/8"}
	_, err = d.Dispatch(context.Background(), leanTask, it, false)
	if err == nil || !strings.Contains(err.Error(), "doesn't run claude") {
		t.Fatalf("Dispatch = %v, want a refusal naming claude's machines", err)
	}
}

// A probe whose ssh fails must leave the run for the next probe, not finish
// a live run as dead.
func TestLeanRemote_ProbeFailsRunStays(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
echo started; sleep 60
`)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_HUD_TEST_SSH_FAIL", "1")
	d.mu.Lock()
	d.reapLeanLocked(time.Now())
	d.mu.Unlock()
	probed := false
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		d.mu.Lock()
		probing := len(d.leanProbing)
		d.mu.Unlock()
		if probing == 0 {
			probed = true
			break
		}
	}
	if !probed {
		t.Fatal("the probe never ran")
	}
	if recs := d.snapshot(); len(recs) != 1 || finished(recs[0]) {
		t.Fatalf("after a failed probe: %d records, want the live one untouched", len(recs))
	}
	t.Setenv("GH_HUD_TEST_SSH_FAIL", "")
	if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if recs := d.snapshot(); len(recs) == 1 && finished(recs[0]) && recs[0].Cancelled {
			return
		}
	}
	t.Fatal("the run never finished after cancel")
}

// When the stop itself fails, CancelRun must put the run back: the record
// is uncancelled and the error names the machine.
func TestLeanRemote_CancelStopFails(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
echo started; sleep 60
`)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_HUD_TEST_SSH_FAIL", "1")
	if err := d.CancelRun(context.Background(), runID(rec)); err == nil || !strings.Contains(err.Error(), "stop claude on fakew") {
		t.Fatalf("CancelRun = %v, want the stop failure naming fakew", err)
	}
	recs := d.snapshot()
	if len(recs) != 1 || recs[0].Cancelled || finished(recs[0]) {
		t.Fatalf("after the rollback: %d records, cancelled %v, want the run back as it was", len(recs), recs[0].Cancelled)
	}
	t.Setenv("GH_HUD_TEST_SSH_FAIL", "")
	if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if recs = d.snapshot(); len(recs) == 1 && finished(recs[0]) && recs[0].Cancelled {
			return
		}
	}
	t.Fatal("the run never finished after cancel")
}

// Sessions lists a live remote lean run as running even when herdr knows no
// agent for its pane.
func TestLeanRemote_SessionsShowsRunning(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
echo started; sleep 60
`)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := d.Sessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for i := range sessions {
		s := &sessions[i]
		if s.Machine != "fakew" || s.PaneID != rec.PaneID {
			continue
		}
		found = true
		if !s.Running {
			t.Errorf("session %q isn't running", s.ID)
		}
	}
	if !found {
		t.Fatalf("Sessions didn't list the run in pane %s", rec.PaneID)
	}
	if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if recs := d.snapshot(); len(recs) == 1 && finished(recs[0]) {
			return
		}
	}
	t.Fatal("the run never finished after cancel")
}

// herdr guesses a headless agent's status from its pane, which shows only a
// log: "idle" while it works, and "blocked" could come of any line. A live
// lean run is working whatever herdr says, or if it doesn't list the pane.
func TestLeanRemote_StatusIgnoresHerdrsGuess(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
echo started; sleep 60
`)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
			t.Error(err)
		}
		for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if recs := d.snapshot(); len(recs) == 1 && finished(recs[0]) {
				return
			}
		}
		t.Error("the run never finished after cancel")
	})
	for _, status := range []string{"", "unknown", "idle", "done", "blocked", "working"} {
		t.Run("herdr says "+status, func(t *testing.T) {
			t.Setenv("LEAN_HERDR_STATUS", status)
			d.invalidateAgents()
			sessions, err := d.Sessions(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for i := range sessions {
				s := &sessions[i]
				if s.Machine != "fakew" || s.PaneID != rec.PaneID {
					continue
				}
				n++
				if !s.Running || s.State != "working" || s.Blocked {
					t.Errorf("session running=%v state=%q blocked=%v, want working", s.Running, s.State, s.Blocked)
				}
			}
			if n != 1 {
				t.Errorf("the run is listed %d times, want once", n)
			}
			runs := d.Runs(context.Background())
			if len(runs) != 1 || runs[0].Status != RunRunning {
				t.Errorf("Runs = %+v, want one running", runs)
			}
		})
	}
}

// gateGauges watches for the identity gate's traces: every line the
// dispatcher logged, and every signal the reaper's killLeanGroup seam
// sent. A remote run is stopped by its probe over the machine's ssh seam
// and CancelRun signals through the raw syscall, so in the cases below
// either trace means the gate reached where FR-005/FR-006 keep it out.
// The mutex is for the probe and finish goroutines a live run spawns.
type gateGauges struct {
	mu    sync.Mutex
	logs  bytes.Buffer
	kills []killCall
}

// watchGateSeams captures d's log lines through the logger seam and swaps
// the reaper's kill seam for the life of the test, restoring it on
// cleanup.
func watchGateSeams(t *testing.T, d *Dispatcher) *gateGauges {
	t.Helper()
	g := &gateGauges{}
	d.logf = func(format string, args ...any) {
		g.mu.Lock()
		defer g.mu.Unlock()
		fmt.Fprintf(&g.logs, format, args...)
	}
	orig := killLeanGroup
	killLeanGroup = func(pgid int, sig syscall.Signal) error {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.kills = append(g.kills, killCall{pgid: pgid, sig: sig})
		return nil
	}
	t.Cleanup(func() { killLeanGroup = orig })
	return g
}

// assertUngated fails when the gate left either trace: the suppressed-kill
// log line (whatever its reason) or a signal from the reaper's seam.
func (g *gateGauges) assertUngated(t *testing.T) {
	t.Helper()
	g.mu.Lock()
	defer g.mu.Unlock()
	if got := g.logs.String(); strings.Contains(got, "dispatch: lean reap suppressed kill:") {
		t.Errorf("logged %q, want no suppressed kill: the identity gate must not reach this run", got)
	}
	if len(g.kills) != 0 {
		t.Errorf("killLeanGroup = %v, want no signal: the reaper's gated seam must not fire for this run", g.kills)
	}
}

// A remote run past the cap from before this hub started — the exact
// record shape the identity gate suppresses a local kill for — stays on
// the probe path (FR-006): the reaper dispatches a probe (recorded in
// leanProbed at the reap's own now, run over the machine's ssh seam),
// never logs a suppression and never signals, and the run ends with the
// probe's cap stop, not the gate's identity error.
func TestLeanRemote_PreIncarnationPastCapStillProbed(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, w, co, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
echo started; sleep 60
`)
	g := watchGateSeams(t, d)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Machine != "fakew" || rec.PID <= 1 {
		t.Fatalf("record = machine %q pid %d, want fakew's pane run with a pgid above 1", rec.Machine, rec.PID)
	}
	// Age the run past the cap and start this hub after it: the
	// pre-incarnation, past-cap shape the gate guards. Remote, the reaper
	// must still send it to the probe.
	now := time.Now()
	aged := now.Add(-d.leanMaxRun() - time.Minute)
	d.mu.Lock()
	d.records[0].StartedAt = aged
	id := runID(d.records[0])
	d.hubStartTime = aged.Add(time.Minute)
	d.reapLeanLocked(now)
	probedAt, probed := d.leanProbed[id]
	d.mu.Unlock()
	if !probed {
		t.Fatal("the reap never dispatched a probe: a remote record in the gate's shape must still go to the probe path")
	}
	if !probedAt.Equal(now) {
		t.Fatalf("the probe was dispatched at %v, want exactly %v", probedAt, now)
	}
	got := reapUntilFinished(t, d)
	if got.ExitCode == nil || *got.ExitCode != 1 || !strings.Contains(got.FailReason, "stopped after 4h0m0s") {
		t.Errorf("outcome = %v %q, want the probe's cap stop", got.ExitCode, got.FailReason)
	}
	if got.FinishError != "" {
		t.Errorf("FinishError = %q, want empty: a remote run must not finish as identity-unverified", got.FinishError)
	}
	g.assertUngated(t)
}

// An explicit cancel of a local run ignores the identity gate (FR-005):
// the same pre-incarnation, past-cap record with no stored identity
// (FR-003) that the reaper must not signal still gets its SIGTERM, sent
// by cancelRun's own syscall.Kill(-pid) — that path has no seam to swap,
// so the exact signal and target are asserted against a live process
// group. Cancel keeps its own PID sanity: a record with an out-of-range
// pid is refused, uncancelled and unsignaled.
func TestCancelRun_SignalsLocalRunsRegardlessOfIdentity(t *testing.T) {
	t.Run("pre_incarnation_past_cap_zero_identity_still_signaled", func(t *testing.T) {
		if testing.Short() {
			t.Skip("spawns a live child")
		}
		d := newTestDispatcher(t, "refuse")
		g := watchGateSeams(t, d)
		// A live child in its own process group whose leader and
		// same-group subshell both trap TERM: the two trap files prove the
		// exact signal (SIGTERM) hit the exact target (the whole group
		// -pid), which is what cancelRun must send.
		dir := t.TempDir()
		termed, subtermed, ready := filepath.Join(dir, "termed"), filepath.Join(dir, "subtermed"), filepath.Join(dir, "ready")
		script := "trap 'echo termed >" + termed + "; exit 143' TERM\n" +
			"sh -c 'trap \"echo sub >" + subtermed + "; exit 143\" TERM; echo up >" + ready + "\nwhile :; do sleep 0.1; done' &\n" +
			"while :; do sleep 0.1; done"
		pid, err := syscall.ForkExec("/bin/sh", []string{"sh", "-c", script}, &syscall.ProcAttr{Sys: &syscall.SysProcAttr{Setpgid: true}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if _, err := os.Stat(ready); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("the child never started")
			}
		}
		aged := time.Now().Add(-d.leanMaxRun() - time.Minute)
		rec := Record{Task: TaskIssue, Agent: "claude", Ref: "acme/r#7", Repo: "acme/r", Num: 7, PID: pid, Runner: "local", StartedAt: aged}
		d.mu.Lock()
		d.records = []Record{rec}
		d.hubStartTime = aged.Add(time.Minute)
		d.mu.Unlock()
		if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
			t.Fatalf("CancelRun = %v, want nil: an explicit cancel signals without an identity check", err)
		}
		for _, f := range []struct{ path, who string }{
			{termed, "the group leader"},
			{subtermed, "a same-group subshell"},
		} {
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
				if _, err := os.Stat(f.path); err == nil {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("%s never saw the TERM: the cancel's signal missed the process group", f.who)
				}
			}
		}
		recs := d.snapshot()
		if len(recs) != 1 {
			t.Fatalf("records = %d, want the one cancelled run", len(recs))
		}
		if !recs[0].Cancelled {
			t.Error("the record wasn't marked cancelled")
		}
		if finished(recs[0]) {
			t.Error("the record finished, want it live and cancelled: a local cancel only signals; the agent's exit finishes the run")
		}
		g.assertUngated(t)
	})

	t.Run("pid_sanity_refuses_out_of_range_pids", func(t *testing.T) {
		// cancelRun shares the verification path's pid bounds (FR-002): a
		// pid outside 1 < pid <= maxPID is state corruption, never
		// something to signal — Kill(-1) would TERM every process the
		// test can reach, and a pid above the kernel's space cannot exist.
		// The refusal lands before the Kill, so pinning both edges is safe.
		for _, pid := range []int{0, -3, 1, maxPID + 1} {
			t.Run(fmt.Sprintf("pid_%d", pid), func(t *testing.T) {
				d := newTestDispatcher(t, "refuse")
				g := watchGateSeams(t, d)
				aged := time.Now().Add(-d.leanMaxRun() - time.Minute)
				rec := Record{Task: TaskIssue, Agent: "claude", Ref: "acme/r#7", Repo: "acme/r", Num: 7, PID: pid, Runner: "local", StartedAt: aged}
				d.mu.Lock()
				d.records = []Record{rec}
				d.hubStartTime = aged.Add(time.Minute)
				d.mu.Unlock()
				err := d.CancelRun(context.Background(), runID(rec))
				want := fmt.Sprintf("stop pid %d: pid must be > 1 and <= %d", pid, maxPID)
				if err == nil || err.Error() != want {
					t.Fatalf("CancelRun = %v, want %q: FR-005 exempts cancel from the identity gate, not PID sanity", err, want)
				}
				recs := d.snapshot()
				if len(recs) != 1 {
					t.Fatalf("after the refusal: %d records, want the one run back", len(recs))
				}
				if recs[0].Cancelled {
					t.Error("the record stayed cancelled, want it back as it was")
				}
				g.assertUngated(t)
			})
		}
	})
}

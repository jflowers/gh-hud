package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// herdrFakeScript writes a fake herdr CLI into dir/bin and puts it first on
// PATH. Every invocation appends its argv to $GHHUD_TEST_HERDR_LOG, then is
// answered by command shape: the workspace/agent/tab/pane verbs a dispatch
// drives, plus `status server` answering "down" so a remote machine reads
// unreachable. Failure arms are keyed on GHHUD_TEST_HERDR_FAIL (workspace,
// tab, wait, agent, panerun, agents); GHHUD_TEST_BUSY_CWD seeds the
// busy-agent answer, and GHHUD_TEST_PANE_TEXT is what `pane read` returns.
func herdrFakeScript(t *testing.T, dir string) {
	t.Helper()
	fakeBin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBin, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(fakeBin, "herdr")
	body := `#!/bin/sh
echo "$@" >> "$GHHUD_TEST_HERDR_LOG"
case "$*" in
*"workspace list"*) printf '{"result":{"workspaces":[]}}\n' ;;
*"agent list"*)
	if [ "$GHHUD_TEST_HERDR_FAIL" = agents ]; then
		printf '{"error":{"code":"boom","message":"no agents"}}\n'
	elif [ -n "$GHHUD_TEST_BUSY_CWD" ]; then
		printf '{"result":{"agents":[{"name":"other","agent_status":"working","pane_id":"w9:p9","workspace_id":"ws-9","cwd":"%s","terminal_title":"OC | busy"}]}}\n' "$GHHUD_TEST_BUSY_CWD"
	else
		printf '{"result":{"agents":[]}}\n'
	fi ;;
*"workspace create"*)
	if [ "$GHHUD_TEST_HERDR_FAIL" = workspace ]; then
		printf '{"error":{"code":"boom","message":"no workspace"}}\n'
	else
		printf '{"result":{"workspace":{"workspace_id":"ws-1"}}}\n'
	fi ;;
*"tab create"*)
	if [ "$GHHUD_TEST_HERDR_FAIL" = tab ]; then
		printf '{"error":{"code":"boom","message":"no tab"}}\n'
	else
		printf '{"result":{"root_pane":{"pane_id":"w1:p1"}}}\n'
	fi ;;
*"pane wait-output"*)
	if [ "$GHHUD_TEST_HERDR_FAIL" = wait ]; then
		printf '{"error":{"code":"boom","message":"no marker"}}\n'
	else
		printf '{"result":{"matched_line":"ghhud-123-ready"}}\n'
	fi ;;
*"agent start"*)
	if [ "$GHHUD_TEST_HERDR_FAIL" = agent ]; then
		printf '{"error":{"code":"boom","message":"registration timed out"}}\n'
	else
		printf '{"result":{}}\n'
	fi ;;
*"pane run"*)
	if [ "$GHHUD_TEST_HERDR_FAIL" = panerun ]; then
		printf '{"error":{"code":"boom","message":"pane rejected"}}\n'
	else
		printf '{"result":{}}\n'
	fi ;;
*"pane read"*) printf '%s\n' "$GHHUD_TEST_PANE_TEXT" ;;
*"pane close"*) printf '{"result":{}}\n' ;;
*"status server"*) echo down >&2; exit 3 ;;
*) echo "fake herdr: unexpected $*" >&2; exit 3 ;;
esac
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// ocVersionScript writes a fake `opencode` that prints version and points
// GH_HUD_OPENCODE_BIN at it; opencodeBinary reads that env before its
// cache, so each subtest probes its own version.
func ocVersionScript(t *testing.T, dir, version string) {
	t.Helper()
	script := filepath.Join(dir, "opencode-fake")
	body := "#!/bin/sh\nprintf '%s\\n' '" + version + "'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GH_HUD_OPENCODE_BIN", script)
}

// herdrDispatchFixture builds a herdr-mode Dispatcher whose herdr CLI and
// opencode are the fakes, a counting confinement probe that always
// confines, and the machine, checkout, item and log path a dispatchHerdr
// call needs. mode lands on the Machine, which outranks Options.Mode.
func herdrDispatchFixture(t *testing.T, ocVersion, mode string) (*Dispatcher, Machine, ghws.Checkout, model.Item, string, *int) {
	t.Helper()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "herdr.log")
	if err := os.WriteFile(logPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GHHUD_TEST_HERDR_LOG", logPath)
	herdrFakeScript(t, dir)
	ocVersionScript(t, dir, ocVersion)
	d, err := New(Options{Root: t.TempDir(), StateDir: filepath.Join(dir, "state"), Runner: "herdr"})
	if err != nil {
		t.Fatal(err)
	}
	confinements := 0
	d.v2ConfinementProbe = func(context.Context, string) (v2ConfinementVerdict, error) {
		confinements++
		return v2ConfinementVerdict{Confined: true}, nil
	}
	m := Machine{Name: "hub", Local: true, Mode: mode}
	co := ghws.Checkout{Workspace: "ghhud-test", Dir: filepath.Join(dir, "ws")}
	// The v2 pre-start gate scans the checkout for symlink escapes before any
	// pane exists, and a checkout that cannot be scanned refuses the dispatch
	// (FR-001) — so the fixture's checkout dir must exist in every mode, not
	// just TUI: production always dispatches into an existing checkout, and
	// the headless v2 subtests exercise that gate too.
	if err := os.MkdirAll(co.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	it := model.Item{Kind: model.KindPR, Repo: "acme/herdr", Num: 3}
	return d, m, co, it, logPath, &confinements
}

// herdrLog returns the fake herdr's invocation log, one argv per line.
func herdrLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestDispatchHerdrLaunch covers dispatchHerdr's launch steps against a
// fake herdr CLI: the v2 and v1 happy paths, the refusals that happen
// before a pane exists (busy checkout, unreachable remote, unsupported
// major, herdr's own list failures), and the failures after a tab was
// opened, which must close the pane they made — except an agent-start
// registration timeout, where a verifiably running agent keeps the
// dispatch. Skipped under -short: every case spawns subprocesses.
func TestDispatchHerdrLaunch(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns subprocesses")
	}
	dispatch := func(d *Dispatcher, it model.Item, m Machine, co ghws.Checkout) (Record, error) {
		return d.dispatchHerdr(context.Background(), TaskReview, it, m, co, "ghhud-test", nil, "test dispatch", "", false, agentSetup{})
	}

	t.Run("v2 headless dispatch records the pane", func(t *testing.T) {
		d, m, co, it, logPath, confinements := herdrDispatchFixture(t, "opencode 2.6.7", "")
		rec, err := dispatch(d, it, m, co)
		if err != nil {
			t.Fatalf("dispatchHerdr error = %v", err)
		}
		if rec.Runner != "herdr" || rec.PaneID != "w1:p1" || rec.WSID != "ws-1" {
			t.Errorf("record runner %q pane %q ws %q; want herdr, w1:p1, ws-1", rec.Runner, rec.PaneID, rec.WSID)
		}
		if want := herdrAgentName(TaskReview, 3); rec.AgentName != want {
			t.Errorf("record agent name = %q; want %q", rec.AgentName, want)
		}
		if rec.Mode == modeTUI || rec.SessionID != "" {
			t.Errorf("headless record has mode %q session %q; want no TUI session", rec.Mode, rec.SessionID)
		}
		if *confinements != 1 {
			t.Errorf("confinement probe ran %d times; want 1 (v2 pre-start gate)", *confinements)
		}
		log := herdrLog(t, logPath)
		for _, want := range []string{"workspace list", "agent list", "workspace create", "tab create", "pane run", "pane wait-output", "agent start", "--standalone"} {
			if !strings.Contains(log, want) {
				t.Errorf("herdr log lacks %q:\n%s", want, log)
			}
		}
		if strings.Contains(log, "pane close") {
			t.Errorf("herdr log closes the pane on a successful launch:\n%s", log)
		}
		if strings.Contains(log, "OPENCODE_SERVER_PASSWORD") {
			t.Errorf("headless log exports a server password:\n%s", log)
		}
	})

	t.Run("v1 headless dispatch keeps the legacy argv", func(t *testing.T) {
		d, m, co, it, logPath, confinements := herdrDispatchFixture(t, "1.14.2", "")
		if _, err := dispatch(d, it, m, co); err != nil {
			t.Fatalf("dispatchHerdr error = %v", err)
		}
		if *confinements != 0 {
			t.Errorf("v1 dispatch probed confinement %d times; want 0 (v1 has no pre-start gate)", *confinements)
		}
		log := herdrLog(t, logPath)
		if !strings.Contains(log, "--command") {
			t.Errorf("v1 herdr log lacks the --command argv:\n%s", log)
		}
		if strings.Contains(log, "--standalone") {
			t.Errorf("v1 herdr log uses the v2 --standalone argv:\n%s", log)
		}
	})

	t.Run("v2 upgrade mid-run is not steered by the version cache", func(t *testing.T) {
		// Review round 7's MEDIUM finding: a fresh cached v1 must not
		// steer a launch on a machine whose opencode just became v2.
		// The launch probes fresh (majorAtLaunch), so the very next
		// dispatch builds the v2 pane line and runs the confinement
		// gate — not the first one after the TTL expires.
		d, m, co, it, logPath, confinements := herdrDispatchFixture(t, "opencode 2.6.7", "")
		seedFreshVersion(d, m, "1.14.2")
		rec, err := dispatch(d, it, m, co)
		if err != nil {
			t.Fatalf("dispatchHerdr error = %v", err)
		}
		if rec.Major != 2 {
			t.Errorf("record major = %d; want 2 — the launch must probe, not serve the cached v1", rec.Major)
		}
		if *confinements != 1 {
			t.Errorf("confinement probe ran %d times; want 1 (the fresh v2 major gates the launch)", *confinements)
		}
		log := herdrLog(t, logPath)
		if !strings.Contains(log, "--standalone") {
			t.Errorf("herdr log lacks the v2 --standalone argv:\n%s", log)
		}
		if strings.Contains(log, "--command") {
			t.Errorf("herdr log uses the v1 --command argv against a v2 binary:\n%s", log)
		}
	})

	t.Run("busy checkout refuses before a tab exists", func(t *testing.T) {
		d, m, co, it, logPath, confinements := herdrDispatchFixture(t, "opencode 2.6.7", "")
		t.Setenv("GHHUD_TEST_BUSY_CWD", co.Dir)
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "busy: herdr agent active in "+co.Workspace) {
			t.Fatalf("dispatchHerdr error = %v; want the busy refusal naming %s", err, co.Workspace)
		}
		log := herdrLog(t, logPath)
		if strings.Contains(log, "tab create") {
			t.Errorf("busy refusal still created a tab:\n%s", log)
		}
		if *confinements != 0 {
			t.Errorf("busy dispatch probed confinement %d times; want 0", *confinements)
		}
	})

	t.Run("agent list failure refuses the dispatch", func(t *testing.T) {
		d, m, co, it, _, _ := herdrDispatchFixture(t, "opencode 2.6.7", "")
		t.Setenv("GHHUD_TEST_HERDR_FAIL", "agents")
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "no agents") {
			t.Fatalf("dispatchHerdr error = %v; want the agent-list failure carried through", err)
		}
	})

	t.Run("unreachable remote reports the machine", func(t *testing.T) {
		d, _, co, it, logPath, _ := herdrDispatchFixture(t, "opencode 2.6.7", "")
		m := Machine{Name: "lap1", Local: false}
		_, err := dispatch(d, it, m, co)
		if !errors.Is(err, errMachineUnreachable) {
			t.Fatalf("dispatchHerdr error = %v; want errMachineUnreachable", err)
		}
		log := herdrLog(t, logPath)
		if !strings.Contains(log, "--machine lap1 status server") {
			t.Errorf("herdr log lacks the remote status probe:\n%s", log)
		}
		for _, made := range []string{"workspace list", "tab create"} {
			if strings.Contains(log, made) {
				t.Errorf("unreachable remote still ran %q:\n%s", made, log)
			}
		}
	})

	t.Run("unsupported major refuses before a tab exists", func(t *testing.T) {
		d, m, co, it, logPath, confinements := herdrDispatchFixture(t, "opencode 3.0.0", "")
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "start opencode: unsupported opencode major 3") {
			t.Fatalf("dispatchHerdr error = %v; want the unsupported-major refusal", err)
		}
		log := herdrLog(t, logPath)
		if strings.Contains(log, "tab create") {
			t.Errorf("major-3 refusal still created a tab:\n%s", log)
		}
		if *confinements != 0 {
			t.Errorf("major-3 dispatch probed confinement %d times; want 0", *confinements)
		}
	})

	t.Run("workspace create failure cleans nothing", func(t *testing.T) {
		d, m, co, it, logPath, _ := herdrDispatchFixture(t, "opencode 2.6.7", "")
		t.Setenv("GHHUD_TEST_HERDR_FAIL", "workspace")
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "herdr workspace:") {
			t.Fatalf("dispatchHerdr error = %v; want the workspace failure wrapped", err)
		}
		log := herdrLog(t, logPath)
		if strings.Contains(log, "tab create") || strings.Contains(log, "pane close") {
			t.Errorf("workspace failure still made or cleaned a pane:\n%s", log)
		}
	})

	t.Run("tab create failure cleans nothing", func(t *testing.T) {
		d, m, co, it, logPath, _ := herdrDispatchFixture(t, "opencode 2.6.7", "")
		t.Setenv("GHHUD_TEST_HERDR_FAIL", "tab")
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "herdr tab:") {
			t.Fatalf("dispatchHerdr error = %v; want the tab failure wrapped", err)
		}
		log := herdrLog(t, logPath)
		if !strings.Contains(log, "workspace create") {
			t.Errorf("tab failure log lacks the workspace it did open:\n%s", log)
		}
		if strings.Contains(log, "pane close") {
			t.Errorf("tab failure still closed a pane:\n%s", log)
		}
	})

	t.Run("pane ready failure closes the pane", func(t *testing.T) {
		d, m, co, it, logPath, _ := herdrDispatchFixture(t, "opencode 2.6.7", "")
		t.Setenv("GHHUD_TEST_HERDR_FAIL", "wait")
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "herdr pane ready:") {
			t.Fatalf("dispatchHerdr error = %v; want the pane-ready failure wrapped", err)
		}
		log := herdrLog(t, logPath)
		if !strings.Contains(log, "pane close") {
			t.Errorf("pane-ready failure left the pane open:\n%s", log)
		}
	})

	t.Run("agent start failure closes the pane", func(t *testing.T) {
		d, m, co, it, logPath, _ := herdrDispatchFixture(t, "opencode 2.6.7", "")
		t.Setenv("GHHUD_TEST_HERDR_FAIL", "agent")
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "herdr agent start:") {
			t.Fatalf("dispatchHerdr error = %v; want the agent-start failure wrapped", err)
		}
		log := herdrLog(t, logPath)
		if !strings.Contains(log, "pane close") {
			t.Errorf("agent-start failure left the pane open:\n%s", log)
		}
		if !strings.Contains(log, "pane read") {
			t.Errorf("agent-start failure never verified the pane (recovery check):\n%s", log)
		}
	})

	t.Run("agent start timeout recovers when the command ran", func(t *testing.T) {
		d, m, co, it, logPath, _ := herdrDispatchFixture(t, "opencode 2.6.7", "")
		t.Setenv("GHHUD_TEST_HERDR_FAIL", "agent")
		t.Setenv("GHHUD_TEST_PANE_TEXT", "opencode run")
		rec, err := dispatch(d, it, m, co)
		if err != nil {
			t.Fatalf("dispatchHerdr error = %v; want the registration timeout recovered", err)
		}
		if rec.PaneID != "w1:p1" {
			t.Errorf("recovered record pane = %q; want w1:p1", rec.PaneID)
		}
		log := herdrLog(t, logPath)
		if !strings.Contains(log, "pane read") {
			t.Errorf("recovery never read the pane:\n%s", log)
		}
		if strings.Contains(log, "pane close") {
			t.Errorf("recovery closed a working pane:\n%s", log)
		}
	})

	t.Run("password export failure closes the pane", func(t *testing.T) {
		d, m, co, it, logPath, _ := herdrDispatchFixture(t, "opencode 2.6.7", modeTUI)
		t.Setenv("GHHUD_TEST_HERDR_FAIL", "panerun")
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "herdr pane password:") {
			t.Fatalf("dispatchHerdr error = %v; want the password-export failure wrapped", err)
		}
		log := herdrLog(t, logPath)
		if !strings.Contains(log, "export OPENCODE_SERVER_PASSWORD=") {
			t.Errorf("password-export failure never attempted the export:\n%s", log)
		}
		if !strings.Contains(log, "pane close") {
			t.Errorf("password-export failure left the pane open:\n%s", log)
		}
	})

	t.Run("v2 TUI server that never answers closes the pane", func(t *testing.T) {
		d, m, co, it, logPath, confinements := herdrDispatchFixture(t, "opencode 2.6.7", modeTUI)
		// The dead port must refuse inside a shortened readiness bound;
		// the timing rides the dispatcher (tuiWaits), not shared vars.
		d.timing = tuiTiming{readySecs: 1}
		_, err := dispatch(d, it, m, co)
		if err == nil || !strings.Contains(err.Error(), "tui server on port") {
			t.Fatalf("dispatchHerdr error = %v; want the dead-port TUI failure", err)
		}
		if *confinements != 1 {
			t.Errorf("confinement probe ran %d times; want 1", *confinements)
		}
		log := herdrLog(t, logPath)
		for _, want := range []string{"export OPENCODE_SERVER_PASSWORD=", "serve --hostname 127.0.0.1", "pane close"} {
			if !strings.Contains(log, want) {
				t.Errorf("TUI failure log lacks %q:\n%s", want, log)
			}
		}
	})
}

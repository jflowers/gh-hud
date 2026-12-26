package lean

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// launch writes a launcher for args the way a worker gets it and starts it
// in its own process group, as a herdr pane's shell does. It returns the
// log's path and the running launcher.
func launch(t *testing.T, args ...string) (string, *exec.Cmd) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "x")
	t.Setenv("CLAUDE_CONFIG_DIR", "kept")
	dir := t.TempDir()
	out, err := LocalShell(context.Background(), WriteScript("run.jsonl.sh", Launcher(dir, args, "BOT_TOKEN")))
	if err != nil {
		t.Fatal(err)
	}
	script := strings.TrimSpace(out)
	if want := filepath.Join(os.Getenv("HOME"), ".local/state/gh-hud/lean/run.jsonl.sh"); script != want {
		t.Fatalf("WriteScript printed %q, want %q", script, want)
	}
	if st, err := os.Stat(script); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("launcher: %v, %v; want mode 600", st, err)
	}
	cmd := exec.Command("sh", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); _ = cmd.Wait() })
	return strings.TrimSuffix(script, ".sh"), cmd
}

// probe runs ProbeScript for the run logging to log.
func probe(t *testing.T, log string, stop Stop) string {
	t.Helper()
	return probeWith(t, "sh", log, stop)
}

// probeWith runs ProbeScript through shell (sh on the host, or dash to
// prove the script works where kill rejects "--" forms).
func probeWith(t *testing.T, shell, log string, stop Stop) string {
	t.Helper()
	var pgid int
	for range 100 {
		if b, err := os.ReadFile(PgidFile(log)); err == nil {
			pgid, _ = strconv.Atoi(strings.TrimSpace(string(b)))
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if pgid == 0 {
		t.Fatal("the launcher wrote no process group")
	}
	out, err := exec.Command(shell, "-c", ProbeScript(log, pgid, stop)).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// probeUntil polls ProbeScript until it reports want: the launcher's tail
// can outlive the run by a few milliseconds after a fast exit.
func probeUntil(t *testing.T, shell, log, want string) string {
	t.Helper()
	got := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if got = probeWith(t, shell, log, Look); got == want {
			return got
		}
	}
	return got
}

func TestProbeScript_KillForms(t *testing.T) {
	// dash rejects `kill -- -PGID`, so the script must keep the forms
	// without "--". Lock them so nobody reintroduces it — and lock the
	// pgid guard so a corrupt pgid file can never signal init's group.
	term, kill := `[ "$pg" -gt 1 ] && kill -TERM -"$pg" 2>/dev/null`, `[ "$pg" -gt 1 ] && kill -KILL -"$pg" 2>/dev/null`
	for _, tc := range []struct {
		stop       Stop
		term, kill bool
	}{{Look, false, false}, {Term, true, false}, {Kill, false, true}} {
		script := ProbeScript("/tmp/run.jsonl", 999999, tc.stop)
		if strings.Contains(script, "--") {
			t.Errorf("stop=%v: ProbeScript contains \"--\":\n%s", tc.stop, script)
		}
		for _, want := range []string{`[ "$pg" -gt 1 ]`, `kill -0 -"$pg" 2>/dev/null`, `[ -f "$log.exit" ]`} {
			if !strings.Contains(script, want) {
				t.Errorf("stop=%v: ProbeScript lacks %q:\n%s", tc.stop, want, script)
			}
		}
		if got := strings.Contains(script, term); got != tc.term {
			t.Errorf("stop=%v: kill -TERM present = %v, want %v:\n%s", tc.stop, got, tc.term, script)
		}
		if got := strings.Contains(script, kill); got != tc.kill {
			t.Errorf("stop=%v: kill -KILL present = %v, want %v:\n%s", tc.stop, got, tc.kill, script)
		}
	}
}

// A run that ignores SIGTERM outlives a Term probe; a Kill probe ends its
// whole group, launcher included, so it reads as gone with no exit status.
func TestProbe_KillEndsARunThatIgnoresTerm(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	writeClaude(t, `trap '' TERM; echo started; sleep 30`)
	log, cmd := launch(t, "-p", "x")
	started(t, log)
	b, err := os.ReadFile(PgidFile(log))
	if err != nil {
		t.Fatal(err)
	}
	pg, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if got := probe(t, log, Term); got != ProbeLive {
		t.Fatalf("after SIGTERM, probe = %q, want %q: the fake claude ignores it", got, ProbeLive)
	}
	probe(t, log, Kill)
	_ = cmd.Wait()
	groupGone(t, pg)
	if got := probeUntil(t, "sh", log, ProbeGone); got != ProbeGone {
		t.Errorf("after SIGKILL, probe = %q, want %q", got, ProbeGone)
	}
	if _, err := os.Stat(ExitFile(log)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("exit file stat = %v, want none: SIGKILL leaves no status", err)
	}
}

func TestProbe_Dash(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	dash, err := exec.LookPath("dash")
	if err != nil {
		t.Skip("dash isn't installed")
	}
	writeClaude(t, `echo started; sleep 30`)
	log, cmd := launch(t, "-p", "x")
	started(t, log)
	if got := probeWith(t, dash, log, Look); got != ProbeLive {
		t.Fatalf("dash probe = %q, want %q", got, ProbeLive)
	}
	probeWith(t, dash, log, Term)
	_ = cmd.Wait()
	if got := probeUntil(t, dash, log, ProbeExited); got != ProbeExited {
		t.Errorf("after stop, dash probe = %q, want %q", got, ProbeExited)
	}
	b, _ := os.ReadFile(ExitFile(log))
	if rc := strings.TrimSpace(string(b)); rc != "143" {
		t.Errorf("exit file = %q, want 143 (SIGTERM)", rc)
	}
}

func TestUnsetEnv_HostileToken(t *testing.T) {
	// Drop tokens come from the config. A hostile one must not splice
	// new case arms or commands into the script.
	t.Setenv("ANTHROPIC_API_KEY", "x")
	t.Setenv("CLAUDE_CONFIG_DIR", "kept")
	t.Setenv("BOT_TOKEN", "secret")
	t.Setenv("KEEP_TOKEN", "v")
	t.Setenv("EVIL", "here")
	script := unsetEnv([]string{"BOT_TOKEN", "KEEP_*", `EVIL') ;; *) echo pwned`}) +
		`echo "key:${ANTHROPIC_API_KEY-unset} dir:${CLAUDE_CONFIG_DIR:-unset} keep:${KEEP_TOKEN:-unset} bot:${BOT_TOKEN:-unset} evil:${EVIL:-unset}"`
	out, err := LocalShell(context.Background(), script)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "pwned") {
		t.Errorf("the hostile token ran: %q", out)
	}
	for _, want := range []string{"key:unset", "keep:unset", "bot:unset", "dir:kept", "evil:here"} {
		if !strings.Contains(out, want) {
			t.Errorf("out = %q, want %q in it", out, want)
		}
	}
}

func TestUnsetEnv_KeepsTheLogin(t *testing.T) {
	// A worker logs in with a `claude setup-token` token in
	// CLAUDE_CODE_OAUTH_TOKEN. The scrub drops every other CLAUDE* and
	// ANTHROPIC_* variable, and even a drop token that matches the login's
	// name must not take it: losing it leaves every run logged out.
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "login")
	t.Setenv("CLAUDE_CONFIG_DIR", "kept")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "x")
	t.Setenv("ANTHROPIC_API_KEY", "x")
	for _, drop := range [][]string{nil, {"*_TOKEN", "CLAUDE_*"}} {
		script := unsetEnv(drop) +
			`echo "login:${CLAUDE_CODE_OAUTH_TOKEN:-unset} dir:${CLAUDE_CONFIG_DIR:-unset} entry:${CLAUDE_CODE_ENTRYPOINT:-unset} key:${ANTHROPIC_API_KEY:-unset}"`
		out, err := LocalShell(context.Background(), script)
		if err != nil {
			t.Fatal(err)
		}
		if want := "login:login dir:kept entry:unset key:unset"; strings.TrimSpace(out) != want {
			t.Errorf("drop %q: out = %q, want %q", drop, strings.TrimSpace(out), want)
		}
	}
}

func TestStatusScript_SeesTheLogin(t *testing.T) {
	// The readiness check must ask claude with the login the run will use.
	writeClaude(t, `echo "{\"loggedIn\": $( [ -n "$CLAUDE_CODE_OAUTH_TOKEN" ] && echo true || echo false )}"`)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "login")
	if err := Ready(context.Background(), "fakew", LocalShell, "BOT_TOKEN"); err != nil {
		t.Errorf("Ready with the token set = %v, want nil", err)
	}
}

func TestWriteScript_PrivateAndExclusive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	lean := filepath.Join(os.Getenv("HOME"), ".local/state/gh-hud/lean")
	if _, err := LocalShell(context.Background(), WriteScript("run.jsonl.sh", "body")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(lean); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("dir: %v, %v; want mode 700", st, err)
	}
	// A symlink where the script would land must be refused, like the
	// local runner's O_EXCL.
	target := filepath.Join(t.TempDir(), "evil")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(lean, "run2.jsonl.sh")); err != nil {
		t.Fatal(err)
	}
	if _, err := LocalShell(context.Background(), WriteScript("run2.jsonl.sh", "body")); err == nil {
		t.Error("WriteScript followed a symlink, want a refusal")
	}
	if b, _ := os.ReadFile(target); len(b) != 0 {
		t.Errorf("the symlink target was written: %q", b)
	}
}

// TestWriteScript_RefusesASymlink proves a symlink where the script would
// land is refused by WriteScript's own check, not left to set -C: POSIX
// lets noclobber follow the link, so a dangling one could otherwise have
// the write create its target outside RemoteDir.
func TestWriteScript_RefusesASymlink(t *testing.T) {
	for _, tc := range []struct {
		name     string
		dangling bool
	}{
		{"dangling", true},
		{"to an existing file", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			lean := filepath.Join(os.Getenv("HOME"), ".local/state/gh-hud/lean")
			if err := os.MkdirAll(lean, 0o700); err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "evil")
			if !tc.dangling {
				if err := os.WriteFile(target, nil, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			link := filepath.Join(lean, "run.jsonl.sh")
			if err := os.Symlink(target, link); err != nil {
				t.Fatal(err)
			}
			out, err := LocalShell(context.Background(), WriteScript("run.jsonl.sh", "body"))
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 {
				t.Fatalf("WriteScript through a symlink = %q, %v; want exit status 1", out, err)
			}
			if want := link + ": " + SymlinkRefusal + "\n"; string(exit.Stderr) != want {
				t.Errorf("stderr = %q, want %q", exit.Stderr, want)
			}
			if out != "" {
				t.Errorf("WriteScript printed %q, want no path", out)
			}
			b, rerr := os.ReadFile(target)
			switch {
			case tc.dangling && !errors.Is(rerr, os.ErrNotExist):
				t.Errorf("the dangling link's target was created: %q, %v", b, rerr)
			case !tc.dangling && (rerr != nil || len(b) != 0):
				t.Errorf("the link's target = %q, %v; want it empty", b, rerr)
			}
			if got, err := os.Readlink(link); err != nil || got != target {
				t.Errorf("the link = %q, %v; want it left pointing at %q", got, err, target)
			}
		})
	}
}

func TestLauncher_RefusesAStolenLog(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	// The log's path is predictable, so a symlink planted there must not
	// be followed: the launcher refuses instead of reporting a process
	// group that isn't ours.
	writeClaude(t, `echo started; sleep 30`)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ANTHROPIC_API_KEY", "x")
	t.Setenv("CLAUDE_CONFIG_DIR", "kept")
	dir := t.TempDir()
	out, err := LocalShell(context.Background(), WriteScript("run.jsonl.sh", Launcher(dir, []string{"-p", "x"}, "BOT_TOKEN")))
	if err != nil {
		t.Fatal(err)
	}
	script := strings.TrimSpace(out)
	log := strings.TrimSuffix(script, ".sh")
	evil := filepath.Join(t.TempDir(), "evil")
	if err := os.WriteFile(evil, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(evil, log); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); _ = cmd.Wait() })
	_ = cmd.Wait()
	if b, err := os.ReadFile(ExitFile(log)); err != nil || strings.TrimSpace(string(b)) != "1" {
		t.Errorf("exit file = %q, %v; want 1 (refused)", b, err)
	}
	if _, err := os.Stat(PgidFile(log)); !os.IsNotExist(err) {
		t.Errorf("pgid file exists after a refused launch: %v", err)
	}
	if b, _ := os.ReadFile(evil); len(b) != 0 {
		t.Errorf("the stolen log was written: %q", b)
	}
}

func TestLauncher_Finishes(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	writeClaude(t, `pwd; echo "args:$*"; echo "key:${ANTHROPIC_API_KEY-unset} dir:$CLAUDE_CONFIG_DIR bot:${BOT_TOKEN-unset} login:${CLAUDE_CODE_OAUTH_TOKEN-unset}"; exit 3`)
	t.Setenv("BOT_TOKEN", "secret")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "login")
	log, cmd := launch(t, "-p", "it's a prompt")
	if err := cmd.Wait(); err == nil {
		t.Error("the launcher exited 0, want claude's 3")
	}
	if got := probeUntil(t, "sh", log, ProbeExited); got != ProbeExited {
		t.Errorf("probe = %q, want %q", got, ProbeExited)
	}
	if st, err := os.Stat(log); err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("log: %v, %v; want mode 600", st, err)
	}
	b, _ := os.ReadFile(log)
	for _, want := range []string{"args:-p it's a prompt", "key:unset dir:kept bot:unset login:login"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("log = %q, want %q in it", b, want)
		}
	}
	if b, _ := os.ReadFile(ExitFile(log)); strings.TrimSpace(string(b)) != "3" {
		t.Errorf("exit file = %q, want 3", b)
	}
}

// A claude that ends at once can be gone before the launcher starts the
// tail that shows the log, so the stop reaches a tail just forked. On macOS
// a TERM there is lost to the trap the child still has; a tail that ran on
// kept the group, and so the run, live for ever. The launcher is held up
// before it forks tail, as on a busy machine; most tries lost the TERM.
func TestLauncher_EndsItsTailWhenClaudeEndsAtOnce(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns live children")
	}
	writeClaude(t, "exit 0")
	dir := t.TempDir()
	const fork = "\ntail -n +1 -f "
	body := Launcher(dir, []string{"-p", "x"})
	if strings.Count(body, fork) != 1 {
		t.Fatalf("the launcher doesn't start one tail:\n%s", body)
	}
	body = strings.Replace(body, fork, "\nsleep 0.05"+fork, 1)
	for i := range 10 {
		script := filepath.Join(dir, strconv.Itoa(i)+".jsonl.sh")
		if err := os.WriteFile(script, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("sh", script)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		var shown strings.Builder
		cmd.Stderr = &shown
		cmd.WaitDelay = time.Second // a tail that ran on holds the pipe
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		err := cmd.Wait()
		groupGone(t, cmd.Process.Pid)
		if err != nil {
			t.Errorf("launcher %d: %v", i, err)
		}
		if shown.Len() != 0 {
			t.Errorf("launcher %d put %q in the pane, want nothing on stderr", i, shown.String())
		}
		if t.Failed() {
			return // each further try could take groupGone's full wait
		}
	}
}

func TestLauncher_Stop(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	writeClaude(t, `echo started; sleep 30`)
	log, cmd := launch(t, "-p", "x")
	started(t, log)
	if got := probe(t, log, Look); got != ProbeLive {
		t.Fatalf("probe = %q, want %q", got, ProbeLive)
	}
	probe(t, log, Term)
	_ = cmd.Wait()
	if got := probeUntil(t, "sh", log, ProbeExited); got != ProbeExited {
		t.Errorf("after stop, probe = %q, want %q", got, ProbeExited)
	}
	b, _ := os.ReadFile(ExitFile(log))
	if rc := strings.TrimSpace(string(b)); rc != "143" {
		t.Errorf("exit file = %q, want 143 (SIGTERM)", rc)
	}
}

func TestLauncher_StopBeforeClaudeStarts(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	// The hub can stop a run as soon as the pgid file is there, which is
	// before claude is started. That stop must end the run, not leave
	// claude running after the hub gave it up. An mv that sends the stop
	// the moment it puts the pgid file in place lands it at the earliest
	// moment the hub could. claude is sleep: a native program, as the
	// real one is.
	realMV, err := exec.LookPath("mv")
	if err != nil {
		t.Skip("mv isn't installed")
	}
	nativeClaude(t)
	bin := t.TempDir()
	hook := "#!/bin/sh\n" + Quote(realMV) + ` "$@" || exit
case "$2" in *.pgid) kill -TERM $PPID ;; esac
`
	if err := os.WriteFile(filepath.Join(bin, "mv"), []byte(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	log, cmd := launch(t, "30")
	waited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(waited) }()
	select {
	case <-waited:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-waited
		t.Fatal("the launcher outlived an early stop: claude ran on")
	}
	groupGone(t, cmd.Process.Pid)
	// No exit status means the launcher stopped before claude was forked;
	// otherwise it must be the stop's.
	if b, err := os.ReadFile(ExitFile(log)); err == nil && strings.TrimSpace(string(b)) != "143" {
		t.Errorf("exit file = %q, want 143 (SIGTERM) or none", b)
	}
	if got := probe(t, log, Look); got == ProbeLive {
		t.Errorf("probe = %q after an early stop, want it over", got)
	}
}

// nativeClaude makes claude on PATH this test binary, which TestMain
// runs as a sleep under that name. A script standing in for claude can
// drop a TERM that lands while its shell starts up; a native program,
// like the real claude, can't. A link to sleep isn't enough: where sleep
// is part of a multicall coreutils, as on Ubuntu 26.04, it won't run
// under another name.
func nativeClaude(t *testing.T) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Skip("can't find the test binary:", err)
	}
	dir := t.TempDir()
	if err := os.Symlink(self, filepath.Join(dir, "claude")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// started waits until the run logging to log has printed "started": the
// fake claude is running and past its shell's start-up, so a stop now
// is one it gets.
func started(t *testing.T, log string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, _ := os.ReadFile(log); strings.Contains(string(b), "started") {
			return
		}
	}
	t.Fatal("the fake claude never started")
}

// groupGone fails t unless process group pg is empty within two seconds:
// a stopped run must leave nothing running.
func groupGone(t *testing.T, pg int) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if syscall.Kill(-pg, 0) != nil {
			return
		}
	}
	_ = syscall.Kill(-pg, syscall.SIGKILL)
	t.Errorf("process group %d still has members after the stop", pg)
}

func TestLauncher_Missing(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	t.Setenv("PATH", "/usr/bin:/bin")
	log, cmd := launch(t, "-p", "x")
	_ = cmd.Wait()
	if b, _ := os.ReadFile(ExitFile(log)); strings.TrimSpace(string(b)) != "127" {
		t.Errorf("exit file = %q, want 127", b)
	}
}

func TestProbe_Gone(t *testing.T) {
	log := filepath.Join(t.TempDir(), "run.jsonl")
	// A process group nobody is in. A fixed id such as 999999 can belong
	// to a live group on a busy machine, so make one: a child that leads
	// its own group, exits and is reaped leaves that group empty.
	child := exec.Command("sh", "-c", "exit 0")
	child.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := child.Run(); err != nil {
		t.Fatal(err)
	}
	pgid := child.Process.Pid
	if err := syscall.Kill(-pgid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("kill -0 -%d = %v, want ESRCH: the group must be empty", pgid, err)
	}
	out, err := LocalShell(context.Background(), ProbeScript(log, pgid, Look))
	if err != nil || strings.TrimSpace(out) != ProbeGone {
		t.Errorf("probe = %q, %v; want %q", out, err, ProbeGone)
	}
}

func TestProbe_GuardRejectsInitGroup(t *testing.T) {
	log := filepath.Join(t.TempDir(), "run.jsonl")
	// A corrupt or planted pgid file can read as 1 — init's group. The
	// probe must not signal it (a kill of group 1 hits every process the
	// user owns) and must answer gone while no exit file exists. Without
	// the guard, kill -0 -1 sees live processes and answers live.
	out, err := LocalShell(context.Background(), ProbeScript(log, 1, Term))
	if err != nil || strings.TrimSpace(out) != ProbeGone {
		t.Errorf("probe = %q, %v; want %q", out, err, ProbeGone)
	}
}

func TestQuote(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain", `'plain'`},
		{"a b", `'a b'`},
		{"a'b", `'a'\''b'`},
		{"EVIL') ;; *) echo pwned", `'EVIL'\'') ;; *) echo pwned'`},
	} {
		if got := Quote(tc.in); got != tc.want {
			t.Errorf("Quote(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCaseTokenSafe(t *testing.T) {
	for _, tc := range []struct {
		in   string
		safe bool
	}{
		{"plain", true}, {"a*b", true}, {"a?b", true}, {"a-b", true}, {"a9", true},
		{"", false}, {"1a", false}, {"-a", false}, {"a b", false},
		{"a'b", false}, {"a;b", false}, {")x", false},
	} {
		if got := caseTokenSafe(tc.in); got != tc.safe {
			t.Errorf("caseTokenSafe(%q) = %v, want %v", tc.in, got, tc.safe)
		}
	}
}

func TestCasePattern(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"plain", "plain"},
		{"a*b", "a*b"},
		{"a?b", "a?b"},
		{"a-b", "a-b"},
		{"", ""},
		{"1a", "'1''a'"},
		{"-a", "'-''a'"},
		{"a b", "'a'' ''b'"},
		{"a'b", `'a'"'"'b'`},
	} {
		if got := casePattern(tc.in); got != tc.want {
			t.Errorf("casePattern(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
	// The hostile token must stay inert in a case arm: its ')' must not
	// splice a new arm, and its bare '*' must match nothing benign.
	hostile := "EVIL') ;; *) echo pwned"
	script := `for v in X EVIL; do case $v in ` + casePattern(hostile) + `) echo matched ;; X) echo ok ;; esac; done`
	out, err := LocalShell(context.Background(), script)
	if err != nil || strings.TrimSpace(out) != "ok" {
		t.Errorf("case with hostile pattern = %q, %v; want only ok", out, err)
	}
}

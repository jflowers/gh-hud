package lean

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestScript_StopLetsTrappedAgentFinish(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns live children")
	}
	// An agent that traps TERM to finish up before it exits is what
	// TestLean_CancelWaitsForAgent stands in for: one sleep, then
	// done. A nudge that re-sends TERM every second resonates with
	// that trap — each TERM lands mid-sleep, the shell restarts the
	// trap from the top, and the agent never gets a quiet window to
	// finish — so the stop's re-sends must space out. The whole stop,
	// from the group's TERM to the launcher's exit, is done in a few
	// seconds.
	dir := t.TempDir()
	agent := filepath.Join(dir, "agent")
	const agentScript = `#!/bin/sh
trap 'sleep 1; echo late >late.txt; exit 1' TERM
echo up >started.txt
while :; do sleep 0.1; done
`
	if err := os.WriteFile(agent, []byte(agentScript), 0o755); err != nil {
		t.Fatal(err)
	}
	exit := filepath.Join(dir, "run.exit")
	cmd := exec.Command("sh", "-c", Script, "sh", exit, agent) //nolint:gosec // G204: the test's own stand-in agent
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pg := cmd.Process.Pid
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(dir, "started.txt")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = syscall.Kill(-pg, syscall.SIGKILL)
			t.Fatal("the agent never started")
		}
	}
	_ = syscall.Kill(-pg, syscall.SIGTERM)
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		_ = syscall.Kill(-pg, syscall.SIGKILL)
		<-done
		t.Fatal("the stop never finished: the agent outlived the launcher")
	}
	b, err := os.ReadFile(exit)
	if err != nil {
		t.Fatalf("exit status: %v", err)
	}
	if got := strings.TrimSpace(string(b)); got != "1" {
		t.Errorf("exit status %q, want 1", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "late.txt")); err != nil {
		t.Errorf("late.txt: %v; the agent was stopped before it finished", err)
	}
}

func TestScript_StopRightAfterStart(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns live children")
	}
	// The hub keeps a local run's pid the moment sh starts, so a cancel
	// can stop it before claude is running. A stop in that gap must still
	// stop claude, not leave it to run the whole job after the hub has
	// given the run up. The gap is a few hundred microseconds with nothing
	// to hook, so many runs are stopped at spread-out moments around it.
	// The agent is sleep: a native program, as claude is.
	bin, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep isn't installed")
	}
	dir := t.TempDir()
	const runs = 60
	var wg sync.WaitGroup
	errs := make(chan string, runs)
	for i := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			exit := filepath.Join(dir, fmt.Sprint(i, ".exit"))
			cmd := exec.Command("sh", "-c", Script, "sh", exit, bin, "30") //nolint:gosec // G204: the test's own stand-in agent
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
			if err := cmd.Start(); err != nil {
				errs <- err.Error()
				return
			}
			pg := cmd.Process.Pid
			done := make(chan struct{})
			go func() { _ = cmd.Wait(); close(done) }()
			time.Sleep(time.Duration(i) * 100 * time.Microsecond)
			_ = syscall.Kill(-pg, syscall.SIGTERM)
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				_ = syscall.Kill(-pg, syscall.SIGKILL)
				<-done
				errs <- fmt.Sprintf("run %d (stopped after %dµs): claude ran on", i, i*100)
				return
			}
			for deadline := time.Now().Add(2 * time.Second); syscall.Kill(-pg, 0) == nil; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(deadline) {
					ps, _ := exec.Command("ps", "-o", "pid,ppid,stat,command", "-g", fmt.Sprint(pg)).CombinedOutput()
					b, _ := os.ReadFile(exit)
					_ = syscall.Kill(-pg, syscall.SIGKILL)
					errs <- fmt.Sprintf("run %d: the group outlived sh (exit %q)\n%s", i, b, ps)
					return
				}
			}
			// No exit status means sh was stopped before its trap, before
			// anything was started. Otherwise it must be the stop's.
			if b, err := os.ReadFile(exit); err == nil && strings.TrimSpace(string(b)) != "143" {
				errs <- fmt.Sprintf("run %d: exit status %q, want 143", i, strings.TrimSpace(string(b)))
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

// stoppedRun runs body as a launcher's sh -c in its own process group and
// waits for it. A launcher that lost its stop runs its 30s agent to the
// end, so it is killed, and reported, long before that.
func stoppedRun(t *testing.T, body string, args ...string) {
	t.Helper()
	cmd := exec.Command("sh", append([]string{"-c", body, "sh"}, args...)...) //nolint:gosec // G204: the test's own launcher
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { _ = cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		t.Fatal("the stop was lost: the agent ran on")
	}
}

func TestScript_StopWhileTheTrapIsSet(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns live children")
	}
	bin, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep isn't installed")
	}
	// bash 3.2 ignores TERM for a moment as it installs a TERM trap. Here
	// the launcher ignores it by itself and the whole group is stopped
	// right then, so the stop always lands in that moment.
	if strings.Count(Script, stopTrap) != 1 {
		t.Fatalf("the launcher doesn't set its trap once:\n%s", Script)
	}
	body := strings.Replace(Script, stopTrap, "trap '' TERM; kill -TERM 0\n"+stopTrap, 1)
	exit := filepath.Join(t.TempDir(), "run.exit")
	stoppedRun(t, body, exit, bin, "30")
	if b, err := os.ReadFile(exit); err != nil || string(b) != "143\n" {
		t.Errorf("exit file = %q, %v; want 143 (SIGTERM)", b, err)
	}
}

// A stop just before the launcher blocks in wait runs its trap only once
// the agent has ended (bash 3.2), so by then the group's own TERM has to
// end the agent. The launcher's wait is replaced by one that first sends
// TERM to the agent alone, and the agent's process swallows TERM for its
// first second, as it does for an instant while it still has the
// launcher's trap. A launcher that doesn't wait for it loses the stop.
func TestStop_AgentTakesTERMOnceTheLauncherWaits(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns live children")
	}
	const lateStop = `wait() {
	if [ "$1" = "$pid" ] && [ -z "$sent" ]; then sent=1; sleep 0.3; kill -TERM "$pid"; fi
	command wait "$@"
}
`
	slowStart := func(t *testing.T, launcher string) string {
		t.Helper()
		const fn = "agent_() { "
		if strings.Count(launcher, fn) != 1 {
			t.Fatalf("the launcher doesn't define agent_ once:\n%s", launcher)
		}
		return lateStop + strings.Replace(launcher, fn, fn+"trap '' TERM; sleep 1; ", 1)
	}
	t.Run("local", func(t *testing.T) {
		// sleep, unlike nativeClaude's Go, keeps ignoring a TERM it was
		// started with ignored, so agent_ has to reset it.
		bin, err := exec.LookPath("sleep")
		if err != nil {
			t.Skip("sleep isn't installed")
		}
		exit := filepath.Join(t.TempDir(), "run.exit")
		stoppedRun(t, slowStart(t, Script), exit, bin, "30")
		if b, err := os.ReadFile(exit); err != nil || string(b) != "143\n" {
			t.Errorf("exit file = %q, %v; want 143 (SIGTERM)", b, err)
		}
	})
	t.Run("worker", func(t *testing.T) {
		nativeClaude(t)
		dir := t.TempDir()
		script := filepath.Join(dir, "run.jsonl.sh")
		if err := os.WriteFile(script, []byte(slowStart(t, Launcher(dir, []string{"30"}))), 0o600); err != nil {
			t.Fatal(err)
		}
		stoppedRun(t, `exec sh "$1"`, script)
		exit := ExitFile(filepath.Join(dir, "run.jsonl"))
		if b, err := os.ReadFile(exit); err != nil || string(b) != "143\n" {
			t.Errorf("exit file = %q, %v; want 143 (SIGTERM)", b, err)
		}
	})
}

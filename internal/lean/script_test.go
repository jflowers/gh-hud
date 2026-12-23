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

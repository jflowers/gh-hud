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

package lean

import (
	"context"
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
func probe(t *testing.T, log string, stop bool) string {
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
	out, err := LocalShell(context.Background(), ProbeScript(log, pgid, stop))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func TestLauncher_Finishes(t *testing.T) {
	writeClaude(t, `pwd; echo "args:$*"; echo "key:${ANTHROPIC_API_KEY-unset} dir:$CLAUDE_CONFIG_DIR bot:${BOT_TOKEN-unset}"; exit 3`)
	t.Setenv("BOT_TOKEN", "secret")
	log, cmd := launch(t, "-p", "it's a prompt")
	if err := cmd.Wait(); err == nil {
		t.Error("the launcher exited 0, want claude's 3")
	}
	if got := probe(t, log, false); got != ProbeExited {
		t.Errorf("probe = %q, want %q", got, ProbeExited)
	}
	b, _ := os.ReadFile(log)
	for _, want := range []string{"args:-p it's a prompt", "key:unset dir:kept bot:unset"} {
		if !strings.Contains(string(b), want) {
			t.Errorf("log = %q, want %q in it", b, want)
		}
	}
	if b, _ := os.ReadFile(ExitFile(log)); strings.TrimSpace(string(b)) != "3" {
		t.Errorf("exit file = %q, want 3", b)
	}
}

func TestLauncher_Stop(t *testing.T) {
	writeClaude(t, `echo started; sleep 30`)
	log, cmd := launch(t, "-p", "x")
	if got := probe(t, log, false); got != ProbeLive {
		t.Fatalf("probe = %q, want %q", got, ProbeLive)
	}
	probe(t, log, true)
	_ = cmd.Wait()
	if got := probe(t, log, false); got != ProbeExited {
		t.Errorf("after stop, probe = %q, want %q", got, ProbeExited)
	}
	b, _ := os.ReadFile(ExitFile(log))
	if rc := strings.TrimSpace(string(b)); rc != "143" {
		t.Errorf("exit file = %q, want 143 (SIGTERM)", rc)
	}
}

func TestLauncher_Missing(t *testing.T) {
	t.Setenv("PATH", "/usr/bin:/bin")
	log, cmd := launch(t, "-p", "x")
	_ = cmd.Wait()
	if b, _ := os.ReadFile(ExitFile(log)); strings.TrimSpace(string(b)) != "127" {
		t.Errorf("exit file = %q, want 127", b)
	}
}

func TestProbe_Gone(t *testing.T) {
	log := filepath.Join(t.TempDir(), "run.jsonl")
	// A process group nobody is in: this test's own pid isn't a group.
	out, err := LocalShell(context.Background(), ProbeScript(log, 999999, false))
	if err != nil || strings.TrimSpace(out) != ProbeGone {
		t.Errorf("probe = %q, %v; want %q", out, err, ProbeGone)
	}
}

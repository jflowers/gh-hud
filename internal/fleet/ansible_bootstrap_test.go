package fleet

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The bootstrap runs on the hub as `bash -c ansibleBootstrap …`
// (ansible.go). These tests run the real script — not a fake — against
// temp git repos, so its arms behave in tests exactly as they do in a
// rollout.

// gitRun runs git in dir and fails the test on any error.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out.String())
	}
	return strings.TrimSpace(out.String())
}

// newDotfilesRepo commits files (path → body) on main and returns the
// repo's path and the commit's SHA: the "origin" the bootstrap fetches
// from.
func newDotfilesRepo(t *testing.T, files map[string]string) (dir, sha string) {
	t.Helper()
	dir = t.TempDir()
	gitRun(t, dir, "init", "-b", "main")
	gitRun(t, dir, "config", "user.email", "fleet@test.example")
	gitRun(t, dir, "config", "user.name", "fleet test")
	for path, body := range files {
		p := filepath.Join(dir, path)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "commit", "-m", "dotfiles")
	return dir, gitRun(t, dir, "rev-parse", "HEAD")
}

// newClone makes an empty repo whose origin is the given path: the "$src"
// the bootstrap fetches into.
func newClone(t *testing.T, origin string) string {
	t.Helper()
	src := t.TempDir()
	gitRun(t, src, "init", "-b", "main")
	gitRun(t, src, "remote", "add", "origin", origin)
	return src
}

// runBootstrap runs the script the way doAnsible does (bash -c with the
// argv after the script), with TMPDIR and HOME under the test's control.
func runBootstrap(t *testing.T, sha, machine, src, hub, tmp, home string, extraEnv ...string) (string, error) {
	t.Helper()
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", ansibleBootstrap, "fleet-ansible", sha, machine, src, hub)
	cmd.Env = append(os.Environ(), extraEnv...)
	cmd.Env = append(cmd.Env, "TMPDIR="+tmp, "HOME="+home)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}

// assertTmpClean asserts the bootstrap's traps removed its export dir.
func assertTmpClean(t *testing.T, tmp string) {
	t.Helper()
	entries, err := os.ReadDir(tmp)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("bootstrap left %v in TMPDIR, want the traps to clean up", entries)
	}
}

// A fetch that can't bring the target into the clone fails the machine
// with a FAIL verdict and a nonzero exit.
func TestAnsibleBootstrap_FetchFailureFails(t *testing.T) {
	src := newClone(t, t.TempDir())
	missing := strings.Repeat("f", 40)
	out, err := runBootstrap(t, missing, "lap9", src, "0", t.TempDir(), t.TempDir())
	if err == nil {
		t.Fatalf("bootstrap exited 0, want failure:\n%s", out)
	}
	want := "fleet-ansible: FAIL lap9: git fetch of " + missing + " into " + src + " failed"
	if !strings.Contains(out, want) {
		t.Errorf("output %q, want %q", out, want)
	}
}

// A target without ansible/fleet-ansible runs nothing and says so with an
// ok verdict: the silent skip arm.
func TestAnsibleBootstrap_NoFleetAnsibleSkips(t *testing.T) {
	origin, sha := newDotfilesRepo(t, map[string]string{"docs/notes.md": "notes"})
	src := newClone(t, origin)
	tmp := t.TempDir()
	out, err := runBootstrap(t, sha, "lap9", src, "0", tmp, t.TempDir())
	if err != nil {
		t.Fatalf("bootstrap failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "fleet-ansible: ok lap9: no ansible/fleet-ansible at this commit") {
		t.Errorf("output %q, want the no-fleet-ansible verdict", out)
	}
	assertTmpClean(t, tmp)
}

// The exported script runs with --local on the hub and without it
// elsewhere, and its output is the bootstrap's.
func TestAnsibleBootstrap_RunsTheExportedScript(t *testing.T) {
	for _, tc := range []struct {
		hub, machine, wantArgs string
	}{
		{"1", "lap9", "lap9\n--local\n"},
		{"0", "hub9", "hub9\n"},
	} {
		marker := filepath.Join(t.TempDir(), "fleet-ansible-args")
		origin, sha := newDotfilesRepo(t, map[string]string{
			"ansible/fleet-ansible": "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$FLEET_ARGS\"\necho \"fleet-ansible: ok $1\"\n",
		})
		src := newClone(t, origin)
		tmp := t.TempDir()
		out, err := runBootstrap(t, sha, tc.machine, src, tc.hub, tmp, t.TempDir(), "FLEET_ARGS="+marker)
		if err != nil {
			t.Fatalf("hub=%s: bootstrap failed: %v\n%s", tc.hub, err, out)
		}
		if !strings.Contains(out, "fleet-ansible: ok "+tc.machine) {
			t.Errorf("hub=%s: output %q, want the script's verdict", tc.hub, out)
		}
		got, err := os.ReadFile(marker)
		if err != nil {
			t.Fatalf("hub=%s: fleet-ansible args marker: %v", tc.hub, err)
		}
		if string(got) != tc.wantArgs {
			t.Errorf("hub=%s: fleet-ansible args = %q, want %q", tc.hub, got, tc.wantArgs)
		}
		assertTmpClean(t, tmp)
	}
}

// fleet-ansible's exit code is the bootstrap's: a failed run must not be
// reported ok (set -e).
func TestAnsibleBootstrap_NonzeroExitPropagates(t *testing.T) {
	origin, sha := newDotfilesRepo(t, map[string]string{
		"ansible/fleet-ansible": "#!/bin/sh\necho \"fleet-ansible: FAIL lap9 boom\"\nexit 3\n",
	})
	src := newClone(t, origin)
	tmp := t.TempDir()
	out, err := runBootstrap(t, sha, "lap9", src, "0", tmp, t.TempDir())
	if err == nil {
		t.Fatalf("bootstrap exited 0, want failure:\n%s", out)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 3 {
		t.Errorf("exit error = %v, want exit code 3", err)
	}
	if !strings.Contains(out, "fleet-ansible: FAIL lap9 boom") {
		t.Errorf("output %q, want the script's FAIL verdict", out)
	}
	assertTmpClean(t, tmp)
}

// An export that can't write ansible/ into the temp dir fails the
// machine (pipefail keeps the pipeline's failure from hiding): this
// ansible/ carries a path no filesystem accepts, committed straight
// into the index because it can't exist on disk either.
func TestAnsibleBootstrap_ExportFailureFails(t *testing.T) {
	origin := t.TempDir()
	gitRun(t, origin, "init", "-b", "main")
	gitRun(t, origin, "config", "user.email", "fleet@test.example")
	gitRun(t, origin, "config", "user.name", "fleet test")
	if err := os.MkdirAll(filepath.Join(origin, "ansible"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(origin, "ansible", "fleet-ansible"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, origin, "add", "ansible/fleet-ansible")
	blobCmd := exec.Command("git", "hash-object", "-w", "--stdin")
	blobCmd.Dir = origin
	blobCmd.Stdin = strings.NewReader("x")
	blobOut, err := blobCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	gitRun(t, origin, "update-index", "--add", "--cacheinfo",
		"100644,"+strings.TrimSpace(string(blobOut))+",ansible/"+strings.Repeat("x", 300))
	gitRun(t, origin, "commit", "-m", "dotfiles")
	sha := gitRun(t, origin, "rev-parse", "HEAD")
	src := newClone(t, origin)
	out, err := runBootstrap(t, sha, "lap9", src, "0", t.TempDir(), t.TempDir())
	if err == nil {
		t.Fatalf("bootstrap exited 0, want failure:\n%s", out)
	}
	if !strings.Contains(out, "fleet-ansible: FAIL lap9: can't export ansible/ at "+sha) {
		t.Errorf("output %q, want the export-failure verdict", out)
	}
}

// gh-hud kills a timed-out run with SIGTERM to the process group; the
// trap must still remove the export dir, though a signalled bash skips
// the EXIT trap.
func TestAnsibleBootstrap_TermCleansUp(t *testing.T) {
	started := filepath.Join(t.TempDir(), "started")
	origin, sha := newDotfilesRepo(t, map[string]string{
		"ansible/fleet-ansible": "#!/bin/sh\n: > \"$FLEET_STARTED\"\nsleep 30\n",
	})
	src := newClone(t, origin)
	tmp := t.TempDir()
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", ansibleBootstrap, "fleet-ansible", sha, "lap9", src, "0")
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "HOME="+t.TempDir(), "FLEET_STARTED="+started)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Wait until the script is running (its marker lands after the traps
	// are installed), then signal the group like gh-hud does.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			t.Fatal("fleet-ansible never started")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	// Exit status is timing-dependent (143 when the trap runs); the
	// contract under test is the cleanup below.
	_ = cmd.Wait()
	assertTmpClean(t, tmp)
}

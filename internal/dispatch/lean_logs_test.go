package dispatch

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/lean"
)

// seedLeanLogs writes n lean logs to dir, oldest first, each with its
// exit-status file, and returns their paths.
func seedLeanLogs(t *testing.T, dir string, n int) []string {
	t.Helper()
	logs := make([]string, n)
	for i := range logs {
		logs[i] = filepath.Join(dir, fmt.Sprintf("%d-issue@claude-acme_r_%d.jsonl", int64(1_700_000_000_000_000_000)+int64(i), i))
		writeFile(t, logs[i], leanDone)
		writeFile(t, lean.ExitFile(logs[i]), "0")
	}
	return logs
}

// dirNames lists dir's file names.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// pruneLeanLogs keeps the newest leanKeepLogs lean logs with their exit
// files, and a live run's log however old; it leaves opencode's logs
// alone (#671).
func TestPruneLeanLogs(t *testing.T) {
	t.Run("over the limit", func(t *testing.T) {
		dir := t.TempDir()
		logs := seedLeanLogs(t, dir, leanKeepLogs+5)
		writeFile(t, lean.ExitFile(logs[1])+".tmp", "0")
		opencode := filepath.Join(dir, "1-issue-acme_r_1.log")
		writeFile(t, opencode, "opencode")
		pruneLeanLogs(dir, map[string]bool{logs[0]: true})
		var want []string
		for i, log := range logs {
			if i == 0 || i >= 5 {
				want = append(want, filepath.Base(log), filepath.Base(lean.ExitFile(log)))
			}
		}
		want = append(want, filepath.Base(opencode))
		got := dirNames(t, dir)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("left %v, want %v", got, want)
		}
	})
	t.Run("at the limit", func(t *testing.T) {
		dir := t.TempDir()
		seedLeanLogs(t, dir, leanKeepLogs)
		pruneLeanLogs(dir, nil)
		if got := len(dirNames(t, dir)); got != 2*leanKeepLogs {
			t.Errorf("left %d files, want all %d", got, 2*leanKeepLogs)
		}
	})
}

// A live log is a lean run's that hasn't finished: not a finished run's,
// not an opencode run's.
func TestLiveLeanLogs(t *testing.T) {
	now := time.Now()
	d := &Dispatcher{records: []Record{
		{Agent: "claude", Log: "/l/running.jsonl"},
		{Agent: "claude", Log: "/l/done.jsonl", FinishedAt: &now},
		{Log: "/l/opencode.log"},
	}}
	got := d.liveLeanLogsLocked()
	if len(got) != 1 || !got["/l/running.jsonl"] {
		t.Errorf("live = %v, want only running.jsonl", got)
	}
}

// Dispatching a lean run prunes the hub's old lean logs.
func TestLean_DispatchPrunesOldLogs(t *testing.T) {
	d, co := leanDispatcher(t, `printf '%s\n' '`+leanDone+`'
`)
	logs := seedLeanLogs(t, filepath.Join(d.o().StateDir, "logs"), leanKeepLogs)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), d.localMachine(), co, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{logs[0], lean.ExitFile(logs[0])} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s: %v, want it pruned", filepath.Base(p), err)
		}
	}
	if _, err := os.Stat(logs[1]); err != nil {
		t.Errorf("the second-oldest log: %v, want it kept", err)
	}
	if _, err := os.Stat(rec.Log); err != nil {
		t.Errorf("the new run's log: %v", err)
	}
	waitRun(t, d)
}

// leanStream copies a worker's file over ssh as it reads it, and fails
// for one that isn't there.
func TestLeanStream_Remote(t *testing.T) {
	if testing.Short() {
		t.Skip("runs ssh")
	}
	fakeSSH(t)
	t.Setenv("HOME", t.TempDir())
	m := Machine{Name: "fakew", SSH: "fakew"}
	log := filepath.Join(t.TempDir(), "run.jsonl")
	writeFile(t, log, leanDone+"\n")
	var b bytes.Buffer
	if err := leanStream(context.Background(), m, log, &b); err != nil || b.String() != leanDone+"\n" {
		t.Errorf("leanStream = %q, %v; want the log", b.String(), err)
	}
	err := leanStream(context.Background(), m, log+".missing", &bytes.Buffer{})
	if want := "ssh fakew: cat: " + log + ".missing: No such file or directory"; err == nil || err.Error() != want {
		t.Errorf("streaming a missing file: %v, want %q", err, want)
	}
}

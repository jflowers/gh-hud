package selfrestart

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fixture is a running "gh-hud" in a temp dir that PATH points at.
func fixture(t *testing.T) (bin string, w *Watch) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin = filepath.Join(dir, "gh-hud")
	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	fi, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	return bin, &Watch{exe: bin, size: fi.Size(), modTime: fi.ModTime(), ok: true}
}

func waitAsync(ctx context.Context, o Options) <-chan string {
	ch := make(chan string, 1)
	go func() { ch <- Wait(ctx, o) }()
	return ch
}

func TestWaitRestartsOnceSettledAndRunning(t *testing.T) {
	bin, w := fixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var verified atomic.Int32
	got := waitAsync(ctx, Options{
		Watch:  w,
		Every:  10 * time.Millisecond,
		Settle: 100 * time.Millisecond,
		Verify: func(context.Context, string) error { verified.Add(1); return nil },
	})

	time.Sleep(50 * time.Millisecond)
	select {
	case p := <-got:
		t.Fatalf("restarted into %q with the binary unchanged", p)
	default:
	}
	if err := os.WriteFile(bin, []byte("v2-longer"), 0o755); err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-got:
		if p != bin {
			t.Errorf("Wait = %q, want %q", p, bin)
		}
		if verified.Load() != 1 {
			t.Errorf("verified %d times, want 1", verified.Load())
		}
	case <-ctx.Done():
		t.Fatal("no restart after the binary was replaced")
	}
}

// stepper runs Wait one check at a time on a fake clock: advance moves the
// clock, check runs one check and waits for it to finish, reporting whether
// Wait returned, and what. Real sleeps and wall-clock assertions flake on a
// loaded CI runner under -race.
func stepper(t *testing.T, o Options) (advance func(time.Duration), check func() (string, bool)) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	t.Cleanup(cancel)
	var mu sync.Mutex
	now := time.Unix(1_700_000_000, 0)
	ticks := make(chan time.Time)
	checked := make(chan struct{})
	o.Now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	o.ticks = ticks
	o.checked = func() { checked <- struct{}{} }
	got := waitAsync(ctx, o)
	advance = func(d time.Duration) { mu.Lock(); now = now.Add(d); mu.Unlock() }
	check = func() (string, bool) {
		t.Helper()
		select {
		case ticks <- time.Time{}:
		case <-ctx.Done():
			t.Fatal("Wait stopped taking checks")
		}
		select {
		case <-checked:
			return "", false
		case p := <-got:
			return p, true
		case <-ctx.Done():
			t.Fatal("Wait's check never finished")
		}
		return "", false
	}
	return advance, check
}

func TestWaitWaitsForTheBinaryToSettle(t *testing.T) {
	bin, w := fixture(t)
	advance, check := stepper(t, Options{
		Watch:  w,
		Settle: 300 * time.Millisecond,
		Verify: func(context.Context, string) error { return nil },
	})

	// A build still writing: the binary keeps changing, a check every 100ms.
	for i := 0; i < 5; i++ {
		if i > 0 {
			advance(100 * time.Millisecond)
		}
		if err := os.WriteFile(bin, []byte("v2-partial"[:3+i]), 0o755); err != nil {
			t.Fatal(err)
		}
		if p, done := check(); done {
			t.Fatalf("restarted into %q %d writes in, while the binary was still changing", p, i+1)
		}
	}
	// Unchanged since the last write, but not yet for the settle time.
	advance(299 * time.Millisecond)
	if p, done := check(); done {
		t.Fatalf("restarted into %q 299ms after the last write, want the 300ms settle time", p)
	}
	advance(time.Millisecond)
	if p, done := check(); !done || p != bin {
		t.Fatalf("Wait = %q, %v once the binary settled; want %q", p, done, bin)
	}
}

func TestWaitSkipsABinaryThatFailsUntilItChanges(t *testing.T) {
	bin, w := fixture(t)
	var calls atomic.Int32
	var good atomic.Bool
	advance, check := stepper(t, Options{
		Watch:  w,
		Settle: 30 * time.Millisecond,
		Verify: func(context.Context, string) error {
			calls.Add(1)
			if good.Load() {
				return nil
			}
			return errors.New("exec format error")
		},
	})
	if err := os.WriteFile(bin, []byte("broken"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, done := check(); done || calls.Load() != 0 {
		t.Fatalf("on first sight: done %v, verified %d times; want neither before the settle time", done, calls.Load())
	}
	// Settled: verified once, fails, and stays skipped while unchanged.
	for i := 0; i < 5; i++ {
		advance(30 * time.Millisecond)
		if p, done := check(); done {
			t.Fatalf("restarted into a binary that fails: %q", p)
		}
	}
	if n := calls.Load(); n != 1 {
		t.Errorf("verified the broken binary %d times, want once", n)
	}

	good.Store(true)
	if err := os.WriteFile(bin, []byte("fixed-build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, done := check(); done {
		t.Fatal("restarted into the fixed binary before it settled")
	}
	advance(30 * time.Millisecond)
	if p, done := check(); !done || p != bin {
		t.Fatalf("Wait = %q, %v once the fixed binary settled; want %q", p, done, bin)
	}
	if n := calls.Load(); n != 2 {
		t.Errorf("verified %d times in all, want 2", n)
	}
}

func TestWaitStopsWithTheContext(t *testing.T) {
	_, w := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	got := waitAsync(ctx, Options{Watch: w, Every: 10 * time.Millisecond})
	cancel()
	select {
	case p := <-got:
		if p != "" {
			t.Errorf("Wait = %q after cancel, want empty", p)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait kept running after its context ended")
	}
}

func TestRunsVersion(t *testing.T) {
	dir := t.TempDir()
	ok := filepath.Join(dir, "ok")
	if err := os.WriteFile(ok, []byte("#!/bin/sh\n[ \"$1\" = -version ] && echo gh-hud dev\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runsVersion(context.Background(), ok); err != nil {
		t.Errorf("runsVersion(ok) = %v", err)
	}
	bad := filepath.Join(dir, "bad")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\necho boom; exit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runsVersion(context.Background(), bad); err == nil {
		t.Error("runsVersion(bad) = nil, want an error")
	}
}

// versionDir makes dir/<v>/gh-hud and points dir/gh-hud on PATH at it, the
// way mise lays out installs.
func versionDir(t *testing.T, dir, v string) string {
	t.Helper()
	bin := filepath.Join(dir, v, "gh-hud")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte(v), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "bin", "gh-hud")
	_ = os.MkdirAll(filepath.Dir(link), 0o755)
	_ = os.Remove(link)
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestRecheckFollowsARolloutThatLandedWhileWaiting(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(dir, "bin"))
	running := versionDir(t, dir, "0.3.20")
	fi, _ := os.Stat(running)
	w := &Watch{exe: running, size: fi.Size(), modTime: fi.ModTime(), ok: true}
	ok := func(context.Context, string) error { return nil }

	// Wait chose 0.3.21; still there at exec time: keep it.
	chosen := versionDir(t, dir, "0.3.21")
	if got := Recheck(context.Background(), Options{Watch: w, Verify: ok}, chosen); got != chosen {
		t.Errorf("Recheck = %q, want %q", got, chosen)
	}

	// 0.3.22 rolled out and 0.3.21 was pruned before the hub went idle.
	newer := versionDir(t, dir, "0.3.22")
	if err := os.RemoveAll(filepath.Dir(chosen)); err != nil {
		t.Fatal(err)
	}
	if got := Recheck(context.Background(), Options{Watch: w, Verify: ok}, chosen); got != newer {
		t.Errorf("Recheck = %q, want %q", got, newer)
	}

	// The newer one does not run: keep serving.
	bad := func(context.Context, string) error { return errors.New("exec format error") }
	if got := Recheck(context.Background(), Options{Watch: w, Verify: bad}, chosen); got != "" {
		t.Errorf("Recheck with a broken binary = %q, want empty", got)
	}

	// Rolled back to the running one: nothing to restart into.
	link := filepath.Join(dir, "bin", "gh-hud")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(running, link); err != nil {
		t.Fatal(err)
	}
	if got := Recheck(context.Background(), Options{Watch: w, Verify: ok}, chosen); got != "" {
		t.Errorf("Recheck after a rollback = %q, want empty", got)
	}
}

func TestFallbacks(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", filepath.Join(dir, "bin"))
	running := versionDir(t, dir, "0.3.20")
	w := &Watch{exe: running, ok: true}
	newer := versionDir(t, dir, "0.3.22")

	got := w.Fallbacks(filepath.Join(dir, "0.3.21", "gh-hud"))
	if len(got) != 2 || got[0] != newer || got[1] != running {
		t.Errorf("Fallbacks = %q, want [%s %s]", got, newer, running)
	}
	// The failed one and missing ones are left out.
	if err := os.RemoveAll(filepath.Dir(running)); err != nil {
		t.Fatal(err)
	}
	if got := w.Fallbacks(newer); len(got) != 0 {
		t.Errorf("Fallbacks = %q, want none", got)
	}
}

func TestTargetIsTheRunningBinaryUnlessReplaced(t *testing.T) {
	bin, w := fixture(t)
	ok := func(context.Context, string) error { return nil }
	if got, err := w.Target(t.Context(), ok); err != nil || got != bin {
		t.Errorf("Target = %q, %v; want %s", got, err, bin)
	}
	// None runs: an error, so the hub keeps serving.
	bad := func(context.Context, string) error { return errors.New("exit 1") }
	if got, err := w.Target(t.Context(), bad); err == nil || got != "" {
		t.Errorf("Target with nothing running = %q, %v; want an error", got, err)
	}
}

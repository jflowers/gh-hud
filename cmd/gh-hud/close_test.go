package main

import (
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
)

// Quitting with nothing launching releases the lock without the wait.
func TestCloseDispatch_ReleasesTheLock(t *testing.T) {
	dir := t.TempDir()
	d, err := dispatch.New(dispatch.Options{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	closeDispatch(d, time.Minute)
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("closing took %s with nothing launching", took)
	}
	next, err := dispatch.New(dispatch.Options{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if own, pid := next.Owner(); !own {
		t.Errorf("the next gh-hud doesn't own dispatch (pid %s does)", pid)
	}
}

package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A quit during a launch waits until the agent is on record, so the next
// gh-hud knows of it and doesn't send another.
func TestDrain_WaitsForLaunchToBeRecorded(t *testing.T) {
	d, co := leanDispatcher(t, "exit 0\n")
	entered, gate := make(chan struct{}), make(chan struct{})
	d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) {
		close(entered)
		<-gate
		return nil, nil
	}
	launched := make(chan error, 1)
	go func() {
		_, err := d.DispatchIn(context.Background(), leanTask, leanItem(), d.localMachine(), co, false)
		launched <- err
	}()
	<-entered

	// Out of time: it names the launch rather than hang.
	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if got, want := d.Drain(short), []string{"acme/r#7"}; !slices.Equal(got, want) {
		t.Fatalf("Drain past its deadline = %q, want %q", got, want)
	}

	drained := make(chan []string, 1)
	go func() { drained <- d.Drain(context.Background()) }()
	select {
	case got := <-drained:
		t.Fatalf("Drain returned %q with a launch in progress", got)
	case <-time.After(100 * time.Millisecond):
	}
	close(gate)
	if got := <-drained; got != nil {
		t.Errorf("Drain = %q, want nothing left", got)
	}
	d.Close()
	if err := <-launched; err != nil {
		t.Fatalf("launch: %v", err)
	}

	next, err := New(Options{StateDir: d.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	recs := next.snapshot()
	if len(recs) != 1 || recs[0].Ref != "acme/r#7" {
		t.Errorf("the next gh-hud's records = %+v, want the launch of acme/r#7", recs)
	}
}

func TestDrain_RefusesNewLaunches(t *testing.T) {
	d, co := leanDispatcher(t, "exit 0\n")
	if got := d.Drain(context.Background()); got != nil {
		t.Fatalf("Drain = %q with nothing launching", got)
	}
	_, err := d.DispatchIn(context.Background(), leanTask, leanItem(), d.localMachine(), co, false)
	if !errors.Is(err, errClosing) {
		t.Errorf("launch while stopping: err = %v, want %v", err, errClosing)
	}
	if recs := d.snapshot(); len(recs) != 0 {
		t.Errorf("records = %+v, want none", recs)
	}
}

// Upkeep and reindexes hold a checkout for up to hours and start no
// agent: a quit doesn't wait for them.
func TestDrain_IgnoresClaimsThatLaunchNothing(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.claims = map[string]string{"dir||/x": busyReindexing, "dir||/y": busyUpkeep}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got := d.Drain(ctx); got != nil || ctx.Err() != nil {
		t.Errorf("Drain = %q (%v), want an immediate nil", got, ctx.Err())
	}
}

// A loop that outlives Close must not take the lock from the next gh-hud.
func TestClose_NeverTakesTheLockBack(t *testing.T) {
	dir := t.TempDir()
	d, err := New(Options{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d.owns() {
		t.Error("a closed dispatcher took the lock back")
	}
	next, err := New(Options{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if !next.owns() {
		t.Error("the next dispatcher doesn't own dispatch")
	}
}

// state.json is replaced, never rewritten in place, so a quit part way
// through a save leaves the last whole one.
func TestSaveState_ReplacesTheFile(t *testing.T) {
	d, err := New(Options{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	path := filepath.Join(d.o().StateDir, "state.json")
	save := func(ref string) os.FileInfo {
		t.Helper()
		d.mu.Lock()
		d.records = append(d.records, Record{Task: TaskCI, Ref: ref})
		d.saveStateLocked()
		d.mu.Unlock()
		fi, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	if first, second := save("acme/r#1"), save("acme/r#2"); os.SameFile(first, second) {
		t.Error("state.json was rewritten in place")
	}
}

func TestLoadState_KeepsAFileThatDoesNotParse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	const torn = `[{"task":"ci","ref":"acme/r#1"`
	if err := os.WriteFile(path, []byte(torn), 0o600); err != nil {
		t.Fatal(err)
	}
	var logged []string
	d := &Dispatcher{opts: Options{StateDir: dir}, logf: func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
	}}
	d.loadState()
	if got, err := os.ReadFile(path + ".bad"); err != nil || string(got) != torn {
		t.Errorf("state.json.bad = %q (%v), want the torn file", got, err)
	}
	if len(logged) != 1 || !strings.Contains(logged[0], "state.json doesn't parse") {
		t.Errorf("logged %q, want one line saying state.json doesn't parse", logged)
	}
}

package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseOrphanBound(t *testing.T) {
	t.Run("unset or empty uses the default", func(t *testing.T) {
		for _, v := range []string{"", "   "} {
			b, err := parseOrphanBound(v)
			if err != nil || b != defaultOrphanBound {
				t.Errorf("parseOrphanBound(%q) = %v, %v; want the default %s", v, b, err, defaultOrphanBound)
			}
		}
	})
	t.Run("valid values parse", func(t *testing.T) {
		for v, want := range map[string]time.Duration{
			"45m":   45 * time.Minute,
			"1h30m": 90 * time.Minute,
			"30s":   30 * time.Second,
			"24h":   maxOrphanBound, // the cap itself is allowed
		} {
			b, err := parseOrphanBound(v)
			if err != nil || b != want {
				t.Errorf("parseOrphanBound(%q) = %v, %v; want %s", v, b, err, want)
			}
		}
	})
	t.Run("zero and negative refuse naming the value", func(t *testing.T) {
		for _, v := range []string{"0s", "0", "-5m", "-1ns"} {
			b, err := parseOrphanBound(v)
			if err == nil || b != 0 || !strings.Contains(err.Error(), v) {
				t.Errorf("parseOrphanBound(%q) = %v, %v; want a refusal naming %q", v, b, err, v)
			}
		}
	})
	t.Run("over the cap refuses naming the value and the cap", func(t *testing.T) {
		for _, v := range []string{"25h", "86400h"} {
			b, err := parseOrphanBound(v)
			if err == nil || b != 0 || !strings.Contains(err.Error(), v) || !strings.Contains(err.Error(), "24h") {
				t.Errorf("parseOrphanBound(%q) = %v, %v; want a refusal naming %q and the cap", v, b, err, v)
			}
		}
	})
	t.Run("non-numeric and overflow values refuse", func(t *testing.T) {
		for _, v := range []string{"garbage", "1.5x", "9999999999999999999h"} {
			if b, err := parseOrphanBound(v); err == nil || b != 0 {
				t.Errorf("parseOrphanBound(%q) = %v, %v; want a refusal", v, b, err)
			}
		}
	})
	t.Run("environment wiring: unset uses the default, invalid refuses", func(t *testing.T) {
		if b, err := orphanBoundFromEnv(func(string) string { return "" }); err != nil || b != defaultOrphanBound {
			t.Errorf("orphanBoundFromEnv(unset) = %v, %v; want the default", b, err)
		}
		if b, err := orphanBoundFromEnv(func(string) string { return "45m" }); err != nil || b != 45*time.Minute {
			t.Errorf("orphanBoundFromEnv(45m) = %v, %v; want 45m", b, err)
		}
		if b, err := orphanBoundFromEnv(func(string) string { return "-1s" }); err == nil || b != 0 {
			t.Errorf("orphanBoundFromEnv(-1s) = %v, %v; want a refusal", b, err)
		}
	})
}

// v2FinishFixture is one v2 herdr record whose pane has gone idle, with
// a transcript seam so a finisher that runs reads an outcome
// hermetically. The liveness seam is per-subtest. It returns the
// dispatcher and an idle snapshot for its pane.
func v2FinishFixture(t *testing.T) (*Dispatcher, map[string]agentSnapshot) {
	t.Helper()
	d, err := New(Options{Root: "/tmp/ghws", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	d.export = func(context.Context, Machine, string, string) (string, error) {
		return `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[{"type":"text","text":"all done"}]}]}`, nil
	}
	_, work := setupClone(t)
	old := time.Now().UTC().Add(-5 * time.Minute)
	d.records = []Record{{
		Runner: "herdr", Machine: "lap1", PaneID: "w1:p1", StartedAt: old,
		SessionID: "ses_1", Dir: work, Major: 2, OrphanBound: time.Minute,
	}}
	// The pane reports idle: no agent occupies it, and the run's start
	// is past every grace period.
	idle := map[string]agentSnapshot{"lap1": {ok: true, agents: []herdrAgent{}}}
	return d, idle
}

// waitGateSettled blocks until no liveness read is in flight for the
// fixture's pane. It synchronizes on the dispatcher's gate signal —
// the production code signals when a read settles — with a deadline
// only as a failure bound.
func waitGateSettled(t *testing.T, d *Dispatcher) {
	t.Helper()
	k := paneKey("lap1", "w1:p1")
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for {
		d.mu.Lock()
		busy := d.subagentBusy[k]
		d.mu.Unlock()
		if !busy {
			return
		}
		select {
		case <-d.gateSignal:
		case <-deadline.C:
			t.Fatal("subagent liveness read never settled")
		}
	}
}

// waitFinished blocks until the fixture's record finishes, returning
// it. Like waitGateSettled it waits on the gate signal, deadline-bound.
func waitFinished(t *testing.T, d *Dispatcher) Record {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	for {
		recs := d.snapshot()
		if finished(recs[0]) {
			return recs[0]
		}
		select {
		case <-d.gateSignal:
		case <-deadline.C:
			t.Fatal("run never finished")
		}
	}
}

func TestV2RunFinishesWithSubagents(t *testing.T) {
	t.Run("idle pane stays live while its subagent runs", func(t *testing.T) {
		d, idle := v2FinishFixture(t)
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return true, nil
		}
		for i := 0; i < 2; i++ {
			d.observeAgents(idle)
			<-reads
			waitGateSettled(t, d)
		}
		recs := d.snapshot()
		if finished(recs[0]) {
			t.Error("run finished while its subagent still runs; an idle pane must not finish a v2 run (FR-008)")
		}
		// A reporting subagent resets the bound's clock: no sighting is
		// pending against the pane.
		d.mu.Lock()
		_, clocked := d.subagentSince[paneKey("lap1", "w1:p1")]
		d.mu.Unlock()
		if clocked {
			t.Error("healthy subagent left the orphan clock running")
		}
	})

	t.Run("run finishes after its subagents are terminal", func(t *testing.T) {
		d, idle := v2FinishFixture(t)
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return false, nil
		}
		d.observeAgents(idle)
		<-reads
		rec := waitFinished(t, d)
		if rec.Summary != "all done" {
			t.Errorf("summary = %q, want the transcript's own words (work preserved)", rec.Summary)
		}
	})

	t.Run("hung subagent is orphaned once the bound elapses", func(t *testing.T) {
		d, idle := v2FinishFixture(t)
		d.mu.Lock()
		d.records[0].OrphanBound = 20 * time.Millisecond
		d.mu.Unlock()
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return false, errors.New("server unreachable")
		}
		interrupted := make(chan string, 5)
		d.interruptV2 = func(_ context.Context, _ Machine, _, id string) error {
			interrupted <- id
			return nil
		}
		d.observeAgents(idle)
		<-reads
		waitGateSettled(t, d)
		// The first unreadable read started the clock; rewind it past
		// the bound so the next snapshot's read sees the orphan
		// elapsed — deterministically, without sleeping the bound away.
		d.mu.Lock()
		d.subagentSince[paneKey("lap1", "w1:p1")] = time.Now().Add(-time.Hour)
		d.mu.Unlock()
		d.observeAgents(idle)
		<-reads
		select {
		case id := <-interrupted:
			if id != "ses_1" {
				t.Errorf("interrupted %q, want the run's session", id)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the orphaned subagent was never cancelled")
		}
		rec := waitFinished(t, d)
		// The primary agent's recorded work is preserved: the run
		// finished with its transcript, not as a cancelled discard.
		if rec.Cancelled {
			t.Error("run recorded as cancelled; the orphan bound must not discard the primary agent's work")
		}
		if rec.Summary != "all done" {
			t.Errorf("summary = %q, want the transcript's own words (work preserved)", rec.Summary)
		}
	})

	t.Run("gate state is deleted when the run finishes", func(t *testing.T) {
		// The old code flipped subagentBusy back to false and left the
		// key behind — one permanent entry per dispatch on a hub that
		// runs all day (round-10). A finished run must leave both
		// maps empty: the busy mark and the orphan clock never
		// outlive their run.
		d, idle := v2FinishFixture(t)
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return false, nil
		}
		d.observeAgents(idle)
		<-reads
		waitFinished(t, d)
		d.mu.Lock()
		busy, since := len(d.subagentBusy), len(d.subagentSince)
		d.mu.Unlock()
		if busy != 0 || since != 0 {
			t.Errorf("subagent gate maps hold %d busy and %d since entries after the run finished; want both cleared — entries must not outlive their run", busy, since)
		}
	})

	t.Run("a run finished by another path drops its gate state", func(t *testing.T) {
		// A gated run can finish by a path the gate never sees — the
		// TUI finisher, the re-read applier, uncancel. Its busy mark
		// and orphan clock must go with it: every tuiBusy
		// delete-on-finish site clears the gate state too (round-10),
		// or a hub that runs all day accumulates one key per dispatch.
		d, _ := v2FinishFixture(t)
		k := paneKey("lap1", "w1:p1")
		d.mu.Lock()
		// Seed the way the gate does (observeAgents lazily creates the
		// maps): a busy read in flight and an orphan clock running.
		if d.subagentBusy == nil {
			d.subagentBusy = map[string]bool{}
		}
		if d.subagentSince == nil {
			d.subagentSince = map[string]time.Time{}
		}
		d.subagentBusy[k] = true
		d.subagentSince[k] = time.Now()
		d.mu.Unlock()
		d.finishRecord(d.snapshot()[0], nil, false)
		waitFinished(t, d)
		d.mu.Lock()
		_, busy := d.subagentBusy[k]
		_, since := d.subagentSince[k]
		d.mu.Unlock()
		if busy || since {
			t.Errorf("gate state survived a finish by another path (busy=%v since=%v); entries must not outlive their run", busy, since)
		}
	})

	t.Run("v1 run never consults subagents", func(t *testing.T) {
		d, idle := v2FinishFixture(t)
		d.mu.Lock()
		d.records[0].Major = 0 // predates the field: reads as v1
		d.mu.Unlock()
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			t.Error("v1 completion must not read subagent liveness (FR-009)")
			return false, nil
		}
		d.observeAgents(idle)
		rec := waitFinished(t, d)
		if rec.Summary != "all done" {
			t.Errorf("summary = %q, want the transcript's own words", rec.Summary)
		}
	})

	t.Run("TUI pane gates the same way", func(t *testing.T) {
		d, _ := v2FinishFixture(t)
		d.mu.Lock()
		d.records[0].Mode = modeTUI
		d.records[0].Worked = true
		d.mu.Unlock()
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return true, nil
		}
		// The TUI's agent reports done: the pane would finish, but the
		// subagent still runs.
		done := map[string]agentSnapshot{"lap1": {ok: true, agents: []herdrAgent{{PaneID: "w1:p1", Status: "done"}}}}
		for i := 0; i < 2; i++ {
			d.observeAgents(done)
			<-reads
			waitGateSettled(t, d)
		}
		recs := d.snapshot()
		if finished(recs[0]) {
			t.Error("TUI run finished while its subagent still runs (FR-008)")
		}
	})

	t.Run("unreadable session lookup holds to the bound, not an early reap", func(t *testing.T) {
		// A headless run reaches the gate with no session id, so the
		// gate resolves one from the listing; a listing that cannot be
		// read must hold the run to its orphan bound exactly like a
		// liveness read that cannot (FR-008) — never reap early on the
		// leg the bound exists to absorb.
		d, idle := v2FinishFixture(t)
		d.mu.Lock()
		d.records[0].SessionID = "" // headless: the gate resolves the session
		// An hour, not the fixture's minute: the bound must never
		// elapse on its own between the test's passes — expiry happens
		// only through the rewind below, deterministically.
		d.records[0].OrphanBound = time.Hour
		d.mu.Unlock()
		looks := make(chan struct{}, 10)
		waitLooks := func() {
			select {
			case <-looks:
			case <-time.After(20 * time.Second):
				t.Fatal("the session listing never ran")
			}
		}
		d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) {
			looks <- struct{}{}
			return nil, errors.New("session listing unreachable")
		}
		d.interruptV2 = func(context.Context, Machine, string, string) error {
			t.Error("interrupt attempted with no resolved session id")
			return nil
		}
		d.observeAgents(idle)
		waitLooks()
		waitGateSettled(t, d)
		// A second fully-synchronized pass: an early reap's finisher
		// would have landed within it — so a finished record here is
		// deterministically the fail-open reap, not a race.
		d.observeAgents(idle)
		waitLooks()
		waitGateSettled(t, d)
		recs := d.snapshot()
		if finished(recs[0]) {
			t.Fatal("run reaped on an unreadable session lookup; the orphan bound must hold it (FR-008)")
		}
		// The clock runs from the first unreadable sighting; rewind it
		// past the bound so the next snapshot's read sees the orphan
		// elapsed — deterministically, without sleeping the bound away.
		d.mu.Lock()
		d.subagentSince[paneKey("lap1", "w1:p1")] = time.Now().Add(-time.Hour)
		d.mu.Unlock()
		d.observeAgents(idle)
		waitLooks()
		rec := waitFinished(t, d)
		if rec.Cancelled {
			t.Error("run recorded as cancelled; the expiry reap must preserve the primary agent's work")
		}
	})
	t.Run("a genuine no-session reap is unchanged", func(t *testing.T) {
		// The control: a listing that reads clean and finds no match is
		// a genuine no-session — terminal, reaped immediately, with the
		// transcript's own words.
		d, idle := v2FinishFixture(t)
		d.mu.Lock()
		d.records[0].SessionID = "" // headless: the gate resolves the session
		d.mu.Unlock()
		looks := make(chan struct{}, 10)
		waitLooks := func() {
			select {
			case <-looks:
			case <-time.After(20 * time.Second):
				t.Fatal("the session listing never ran")
			}
		}
		d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) {
			looks <- struct{}{}
			return nil, nil // the listing reads fine and holds no match
		}
		d.observeAgents(idle)
		waitLooks()
		rec := waitFinished(t, d)
		// A genuine no-session records the miss the finisher sees —
		// readOutcome names it — with the work preserved, not cancelled.
		if rec.Cancelled {
			t.Error("run recorded as cancelled; a genuine no-session reap preserves the run's state")
		}
		if rec.FinishError != "no opencode session found for the dispatch" {
			t.Errorf("finish error = %q, want the no-session miss the finisher records", rec.FinishError)
		}
	})
	t.Run("hung interrupt cannot wedge the reap", func(t *testing.T) {
		// The bound is shortened so the test proves the wiring without
		// waiting the production 30s: what matters is that the interrupt
		// gets a deadline and the reap proceeds once it fires.
		old := v2GateSubprocessBound
		v2GateSubprocessBound = 50 * time.Millisecond
		t.Cleanup(func() { v2GateSubprocessBound = old })
		d, idle := v2FinishFixture(t)
		d.mu.Lock()
		d.records[0].OrphanBound = 20 * time.Millisecond
		d.mu.Unlock()
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return false, errors.New("server unreachable")
		}
		gotDeadline := make(chan time.Duration, 1)
		bounded := make(chan error, 1)
		d.interruptV2 = func(ctx context.Context, _ Machine, _, _ string) error {
			dl, _ := ctx.Deadline()
			gotDeadline <- time.Until(dl)
			<-ctx.Done() // hang until the bound cancels us
			bounded <- ctx.Err()
			return ctx.Err()
		}
		d.observeAgents(idle)
		<-reads
		waitGateSettled(t, d)
		// The first unreadable read started the clock; rewind it past
		// the bound so the next snapshot's read sees the orphan
		// elapsed — deterministically, without sleeping the bound away.
		d.mu.Lock()
		d.subagentSince[paneKey("lap1", "w1:p1")] = time.Now().Add(-time.Hour)
		d.mu.Unlock()
		d.observeAgents(idle)
		<-reads
		select {
		case rem := <-gotDeadline:
			if rem <= 0 || rem > v2GateSubprocessBound {
				t.Errorf("interrupt deadline = %s; want the gate's subprocess bound", rem)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the interrupt was never given a deadline")
		}
		select {
		case err := <-bounded:
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("interrupt error = %v; want the bound's deadline to cancel it", err)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("the hung interrupt was never bounded")
		}
		// The reap must complete despite the hung interrupt: the run
		// finishes instead of wedging on the busy mark until restart.
		rec := waitFinished(t, d)
		if rec.Cancelled {
			t.Error("run recorded as cancelled; the reap must preserve the primary agent's work")
		}
		if rec.Summary != "all done" {
			t.Errorf("summary = %q, want the transcript's own words (work preserved)", rec.Summary)
		}
	})
}

func TestV2DescendantsAndPrompts(t *testing.T) {
	t.Run("descendants at any depth, cycles are safe", func(t *testing.T) {
		listing := `{"data":[
			{"id":"ses_a","parentID":"ses_root"},
			{"id":"ses_b","parentID":"ses_a"},
			{"id":"ses_c","parentID":"ses_b"},
			{"id":"ses_other","parentID":"ses_none"},
			{"id":"ses_loop","parentID":"ses_c"}
		]}`
		// A malformed cycle: c → loop, loop → c would only appear if
		// the listing said so; the walker's seen set bounds it.
		got, err := v2Descendants(listing, "ses_root")
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"ses_a", "ses_b", "ses_c", "ses_loop"}
		if len(got) != len(want) {
			t.Fatalf("descendants = %v, want %v", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("descendants = %v, want %v", got, want)
			}
		}
	})
	t.Run("bare array listing reads too", func(t *testing.T) {
		got, err := v2Descendants(`[{"id":"ses_a","parentID":"ses_root"}]`, "ses_root")
		if err != nil || len(got) != 1 || got[0] != "ses_a" {
			t.Fatalf("v2Descendants(bare) = %v, %v", got, err)
		}
	})
	t.Run("no listing is no descendants", func(t *testing.T) {
		got, err := v2Descendants("", "ses_root")
		if err != nil || got != nil {
			t.Fatalf("v2Descendants(empty) = %v, %v", got, err)
		}
	})
	t.Run("garbage listing refuses", func(t *testing.T) {
		if _, err := v2Descendants("not json", "ses_root"); err == nil {
			t.Fatal("v2Descendants(garbage) = nil error, want a refusal")
		}
	})
	t.Run("prompt states: running is active, rest points are not", func(t *testing.T) {
		for listing, want := range map[string]bool{
			``:                            false,
			`{"data":[]}`:                 false,
			`{"data":[{"state":"idle"}]}`: false,
			`{"data":[{"state":"completed"},{"state":"idle"}]}`: false,
			`{"data":[{"state":"running"}]}`:                    true,
			`{"data":[{"state":"pending"},{"state":"idle"}]}`:   true,
			`[{"state":"running"}]`:                             true,
		} {
			got, err := v2PromptsActive(listing)
			if err != nil || got != want {
				t.Errorf("v2PromptsActive(%q) = %v, %v; want %v", listing, got, err, want)
			}
		}
	})
	t.Run("garbage prompt listing refuses, not a clean inactive", func(t *testing.T) {
		if active, err := v2PromptsActive("not json"); err == nil || active {
			t.Fatal("v2PromptsActive(garbage) = clean result, want a fail-closed error")
		}
	})
}

// fakeV2API is the injected runner for the v2 session-API cores: it
// records every argv it was given and answers each API path from the
// test's fixtures, so the liveness and interrupt contracts are testable
// without a server and without a real opencode.
type fakeV2API struct {
	calls [][]string
	out   map[string]string
	errs  map[string]error
}

func (f *fakeV2API) run(_ context.Context, _ string, argv ...string) (string, error) {
	f.calls = append(f.calls, argv)
	path := argv[4]
	if err, ok := f.errs[path]; ok {
		return "", err
	}
	if out, ok := f.out[path]; ok {
		return out, nil
	}
	return "", errors.New("unexpected api path " + path)
}

// TestV2SessionLiveness is the subagent-liveness contract (FR-008):
// a descendant with a prompt in flight keeps the run live, every
// descendant at rest finishes it, and every unreadable observation is
// an error — never a clean "inactive" — so the run stays live until its
// orphan bound decides. Session ids are validated before they reach an
// API path (FR-007).
func TestV2SessionLiveness(t *testing.T) {
	t.Run("active descendant keeps the run live", func(t *testing.T) {
		api := &fakeV2API{out: map[string]string{
			"/api/session":                  `{"data":[{"id":"ses_run","parentID":""},{"id":"ses_child","parentID":"ses_run"}]}`,
			"/api/session/ses_child/prompt": `{"data":[{"state":"running"}]}`,
		}}
		active, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "ses_run")
		if err != nil {
			t.Fatalf("v2SessionLiveness: %v", err)
		}
		if !active {
			t.Error("active = false; a subagent with a running prompt must keep the run live")
		}
		want := [][]string{
			{"opencode", "--standalone", "api", "GET", "/api/session"},
			{"opencode", "--standalone", "api", "GET", "/api/session/ses_child/prompt"},
		}
		if len(api.calls) != len(want) {
			t.Fatalf("calls = %v; want %v", api.calls, want)
		}
		for i, c := range want {
			if !equalStrings(api.calls[i], c) {
				t.Errorf("call %d = %v; want %v", i, api.calls[i], c)
			}
		}
	})
	t.Run("every descendant at rest finishes the run", func(t *testing.T) {
		api := &fakeV2API{out: map[string]string{
			"/api/session":                  `{"data":[{"id":"ses_child","parentID":"ses_run"},{"id":"ses_grand","parentID":"ses_child"}]}`,
			"/api/session/ses_child/prompt": `{"data":[{"state":"idle"}]}`,
			"/api/session/ses_grand/prompt": `{"data":[{"state":"completed"}]}`,
		}}
		active, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "ses_run")
		if err != nil {
			t.Fatalf("v2SessionLiveness: %v", err)
		}
		if active {
			t.Error("active = true; every descendant at rest must finish the run")
		}
	})
	t.Run("no descendants finish the run without a prompt read", func(t *testing.T) {
		api := &fakeV2API{out: map[string]string{
			"/api/session": `{"data":[{"id":"ses_run","parentID":""}]}`,
		}}
		active, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "ses_run")
		if err != nil {
			t.Fatalf("v2SessionLiveness: %v", err)
		}
		if active {
			t.Error("active = true; a run with no subagents must finish")
		}
		if len(api.calls) != 1 {
			t.Errorf("calls = %v; only the session listing was needed", api.calls)
		}
	})
	t.Run("invalid run session id refuses without any call", func(t *testing.T) {
		api := &fakeV2API{}
		_, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "not-a-session")
		if err == nil {
			t.Fatal("v2SessionLiveness accepted an invalid session id; want a refusal (FR-007)")
		}
		if !strings.Contains(err.Error(), "bad session id") {
			t.Errorf("refusal = %q; want it to name the bad id", err)
		}
		if len(api.calls) != 0 {
			t.Errorf("calls = %v; an invalid id must not reach an API path", api.calls)
		}
	})
	t.Run("invalid descendant id refuses", func(t *testing.T) {
		api := &fakeV2API{out: map[string]string{
			"/api/session": `{"data":[{"id":"bad!","parentID":"ses_run"}]}`,
		}}
		_, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "ses_run")
		if err == nil {
			t.Fatal("v2SessionLiveness accepted an invalid descendant id; want a refusal (FR-007)")
		}
		if !strings.Contains(err.Error(), "bad subagent session id") {
			t.Errorf("refusal = %q; want it to name the bad descendant id", err)
		}
	})
	t.Run("failed session listing refuses", func(t *testing.T) {
		api := &fakeV2API{errs: map[string]error{
			"/api/session": errors.New("server unreachable"),
		}}
		_, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "ses_run")
		if err == nil || !strings.Contains(err.Error(), "list sessions") {
			t.Errorf("err = %v; want a list-sessions refusal", err)
		}
	})
	t.Run("unparseable session listing refuses", func(t *testing.T) {
		api := &fakeV2API{out: map[string]string{
			"/api/session": `{"data":`,
		}}
		_, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "ses_run")
		if err == nil || !strings.Contains(err.Error(), "list sessions") {
			t.Errorf("err = %v; want a list-sessions refusal", err)
		}
	})
	t.Run("failed prompt listing refuses", func(t *testing.T) {
		api := &fakeV2API{
			out:  map[string]string{"/api/session": `{"data":[{"id":"ses_child","parentID":"ses_run"}]}`},
			errs: map[string]error{"/api/session/ses_child/prompt": errors.New("server unreachable")},
		}
		_, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "ses_run")
		if err == nil || !strings.Contains(err.Error(), "subagent prompts") {
			t.Errorf("err = %v; want a subagent-prompts refusal", err)
		}
	})
	t.Run("unparseable prompt listing refuses", func(t *testing.T) {
		api := &fakeV2API{out: map[string]string{
			"/api/session":                  `{"data":[{"id":"ses_child","parentID":"ses_run"}]}`,
			"/api/session/ses_child/prompt": `not json`,
		}}
		_, err := v2SessionLiveness(context.Background(), api.run, "opencode", "/work", "ses_run")
		if err == nil || !strings.Contains(err.Error(), "subagent prompts") {
			t.Errorf("err = %v; want a subagent-prompts refusal, never a clean inactive (FR-008)", err)
		}
	})
}

// TestV2InterruptSession is the cancellation contract: the interrupt
// POSTs the server's endpoint for exactly the validated session id, and
// both an invalid id and a failed POST refuse.
func TestV2InterruptSession(t *testing.T) {
	t.Run("posts the interrupt for the session", func(t *testing.T) {
		api := &fakeV2API{out: map[string]string{"/api/session/ses_1/interrupt": "{}"}}
		if err := v2InterruptSession(context.Background(), api.run, "opencode", "/work", "ses_1"); err != nil {
			t.Fatalf("v2InterruptSession: %v", err)
		}
		want := []string{"opencode", "--standalone", "api", "POST", "/api/session/ses_1/interrupt"}
		if len(api.calls) != 1 || !equalStrings(api.calls[0], want) {
			t.Errorf("calls = %v; want %v", api.calls, want)
		}
	})
	t.Run("invalid session id refuses without a call", func(t *testing.T) {
		api := &fakeV2API{}
		err := v2InterruptSession(context.Background(), api.run, "opencode", "/work", "nope!")
		if err == nil {
			t.Fatal("v2InterruptSession accepted an invalid session id; want a refusal (FR-007)")
		}
		if !strings.Contains(err.Error(), "bad session id") {
			t.Errorf("refusal = %q; want it to name the bad id", err)
		}
		if len(api.calls) != 0 {
			t.Errorf("calls = %v; an invalid id must not reach an API path", api.calls)
		}
	})
	t.Run("failed POST refuses", func(t *testing.T) {
		api := &fakeV2API{errs: map[string]error{
			"/api/session/ses_1/interrupt": errors.New("server unreachable"),
		}}
		err := v2InterruptSession(context.Background(), api.run, "opencode", "/work", "ses_1")
		if err == nil || !strings.Contains(err.Error(), "interrupt subagent") {
			t.Errorf("err = %v; want an interrupt refusal", err)
		}
	})
}

// TestV2SessionAPIWrappers runs subagentsActiveV2 and
// interruptV2Session against a local machine whose opencode is a stub
// script, so the bin-selection, the --standalone flag and Machine.Run
// wiring is covered end to end (the cores above cover the contracts
// hermetically).
func TestV2SessionAPIWrappers(t *testing.T) {
	if testing.Short() {
		t.Skip("runs a subprocess opencode stub; skipped in -short mode")
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "opencode-stub")
	script := `#!/bin/sh
case "$4" in
  /api/session) printf '%s' '{"data":[{"id":"ses_child","parentID":"ses_run"}]}' ;;
  /api/session/ses_child/prompt) printf '%s' '{"data":[{"state":"running"}]}' ;;
  /api/session/ses_1/interrupt) exit 0 ;;
  *) echo "unexpected api path $4" >&2; exit 9 ;;
esac
`
	if err := os.WriteFile(stub, []byte(script), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	t.Setenv("GH_HUD_OPENCODE_BIN", stub)
	m := Machine{Local: true}

	t.Run("subagentsActiveV2 reads liveness through the machine", func(t *testing.T) {
		active, err := subagentsActiveV2(context.Background(), m, dir, "ses_run")
		if err != nil {
			t.Fatalf("subagentsActiveV2: %v", err)
		}
		if !active {
			t.Error("active = false; the stub reports the subagent running")
		}
	})
	t.Run("interruptV2Session posts through the machine", func(t *testing.T) {
		if err := interruptV2Session(context.Background(), m, dir, "ses_1"); err != nil {
			t.Fatalf("interruptV2Session: %v", err)
		}
	})
}

// TestV2SubagentGateLogs pins the gate's owner-visible trace
// (constitution III: a wait is visible with its reason): a hold names
// the gate, a failed read names the failure and the bound that will
// decide it, and the expiry names the interrupt-and-reap it triggered —
// including a failed interrupt. Without these lines a run held for its
// full bound looks exactly like a stuck pane.
func TestV2SubagentGateLogs(t *testing.T) {
	newLogged := func(t *testing.T) (*Dispatcher, map[string]agentSnapshot, func() []string) {
		t.Helper()
		var mu sync.Mutex
		var lines []string
		d, idle := v2FinishFixture(t)
		d.logf = func(format string, args ...any) {
			mu.Lock()
			defer mu.Unlock()
			lines = append(lines, fmt.Sprintf(format, args...))
		}
		return d, idle, func() []string {
			mu.Lock()
			defer mu.Unlock()
			return append([]string(nil), lines...)
		}
	}
	assertLogged := func(t *testing.T, lines func() []string, want ...string) {
		t.Helper()
		got := lines()
		for _, w := range want {
			ok := false
			for _, l := range got {
				if strings.Contains(l, w) {
					ok = true
					break
				}
			}
			if !ok {
				t.Errorf("logged %q; missing %q", got, w)
			}
		}
	}
	t.Run("active hold names the gate", func(t *testing.T) {
		d, idle, lines := newLogged(t)
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return true, nil
		}
		d.observeAgents(idle)
		<-reads
		waitGateSettled(t, d)
		assertLogged(t, lines,
			"v2 subagent gate holding "+paneKey("lap1", "w1:p1")+": a subagent session is still working")
	})
	t.Run("unreadable read names the failure and the bound", func(t *testing.T) {
		d, idle, lines := newLogged(t)
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return false, errors.New("server unreachable")
		}
		d.observeAgents(idle)
		<-reads
		waitGateSettled(t, d)
		// The fixture's record carries a 1-minute orphan bound, so the
		// line names it and the failure that started the clock.
		assertLogged(t, lines,
			"v2 subagent gate holding "+paneKey("lap1", "w1:p1")+": liveness read failed: server unreachable",
			"holding until the orphan bound (1m0s) elapses")
	})
	t.Run("expiry names the interrupt-and-reap, and a failed interrupt is named", func(t *testing.T) {
		d, idle, lines := newLogged(t)
		d.mu.Lock()
		d.records[0].OrphanBound = 20 * time.Millisecond
		d.mu.Unlock()
		reads := make(chan struct{}, 10)
		d.subagentsActive = func(context.Context, Machine, string, string) (bool, error) {
			reads <- struct{}{}
			return false, errors.New("server unreachable")
		}
		d.interruptV2 = func(context.Context, Machine, string, string) error {
			return errors.New("interrupt refused")
		}
		d.observeAgents(idle)
		<-reads
		waitGateSettled(t, d)
		// The first unreadable read started the clock; rewind it past
		// the bound so the next snapshot's read sees the orphan
		// elapsed — deterministically, without sleeping the bound away.
		d.mu.Lock()
		d.subagentSince[paneKey("lap1", "w1:p1")] = time.Now().Add(-time.Hour)
		d.mu.Unlock()
		d.observeAgents(idle)
		<-reads
		waitFinished(t, d)
		assertLogged(t, lines,
			"orphan bound elapsed; interrupting the subagent session and reaping",
			"subagent interrupt failed: interrupt refused")
	})
}

// equalStrings reports whether two string slices are equal.
func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

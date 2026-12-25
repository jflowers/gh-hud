package dispatch

import (
	"context"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// reachStub is a fake `herdr machine status`: it answers with reach and
// counts the calls.
type reachStub struct {
	mu    sync.Mutex
	reach map[string]bool
	calls int
}

func (s *reachStub) set(reach map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reach = reach
}

func (s *reachStub) probe(context.Context) (map[string]bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return maps.Clone(s.reach), true
}

// newReachDispatcher is a fresh hub with no slots of its own and one remote,
// lap1, holding a checkout of acme/r. Nothing in it shells out: agents,
// the opencode probe and reachability are all stubbed.
func newReachDispatcher(t *testing.T, stub *reachStub) *Dispatcher {
	t.Helper()
	d, err := New(Options{
		Root: t.TempDir(), StateDir: t.TempDir(), Runner: "herdr",
		Machines: []Machine{{Name: "lap1", Max: 1, Enabled: true}},
		Tasks:    map[string]config.TaskConfig{"issue": {Command: "/x {num}"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	d.reachProbe = stub.probe
	d.ocLocal = func(context.Context) (string, error) { return "", nil }
	d.cacheMu.Lock()
	d.agentsCache = map[string]agentSnapshot{"": {ok: true}, "lap1": {ok: true}}
	d.agentsAt = time.Now().Add(time.Hour) // stays fresh for the whole test
	d.indexCache["lap1"] = indexEntry{
		ix: ghws.NewIndex([]ghws.Checkout{{Workspace: "acme", Repo: "acme/r", Dir: "/ghws/acme/r"}}),
		at: time.Now().Add(time.Hour),
	}
	d.cacheMu.Unlock()
	return d
}

var reachIssue = model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: 7}

// #899: after a restart nothing had probed reachability yet, and choices
// read every remote as unreachable until some Dispatch filled the cache.
func TestChoicesOfferRemotesBeforeAnyProbe(t *testing.T) {
	stub := &reachStub{reach: map[string]bool{"lap1": true}}
	d := newReachDispatcher(t, stub)

	cs, why := d.ItemChoicesWhy(reachIssue)
	if len(cs) != 1 || cs[0].Target != "lap1:acme" || why != "" {
		t.Fatalf("cold cache: choices = %+v, why %q; want one on lap1:acme", cs, why)
	}
	if stub.calls != 0 {
		t.Errorf("choices probed herdr %d times, want none (it does no I/O)", stub.calls)
	}
}

// The agents poll (MachineUsage) refreshes reachability, so a machine
// that was down is reported so, and is offered again once it comes back,
// with no dispatch attempt in between.
func TestAgentsPollRefreshesReachability(t *testing.T) {
	stub := &reachStub{reach: map[string]bool{"lap1": false}}
	d := newReachDispatcher(t, stub)
	ctx := context.Background()

	d.MachineUsage(ctx)
	if stub.calls != 1 {
		t.Fatalf("MachineUsage probed herdr %d times, want 1", stub.calls)
	}
	// The hub has slots but no checkout, so lap1 is the only target.
	cs, why := d.ItemChoicesWhy(reachIssue)
	if want := "no checkout of acme/r on hub"; len(cs) != 0 || why != want {
		t.Fatalf("lap1 down: choices = %+v, why %q; want none, %q", cs, why, want)
	}
	if b := machineBlock(d.cachedView(), TaskIssue, reachIssue, d.machineFor("lap1")); b != "unreachable" {
		t.Errorf("lap1 down: machineBlock = %q, want unreachable", b)
	}

	stub.set(map[string]bool{"lap1": true})
	d.cacheMu.Lock()
	d.reachAt = time.Now().Add(-reachCacheTTL) // the next poll is due
	d.cacheMu.Unlock()
	d.MachineUsage(ctx)
	if stub.calls != 2 {
		t.Fatalf("second MachineUsage: %d probes, want 2", stub.calls)
	}
	if cs, why := d.ItemChoicesWhy(reachIssue); len(cs) != 1 || cs[0].Target != "lap1:acme" || why != "" {
		t.Errorf("lap1 back: choices = %+v, why %q; want one on lap1:acme", cs, why)
	}
}

// A probe the caller's deadline cut short says nothing about the
// machines: it must not be cached as "every machine unreachable".
func TestReachabilityKeepsNoCutShortProbe(t *testing.T) {
	stub := &reachStub{}
	d := newReachDispatcher(t, stub)
	d.reachProbe = func(context.Context) (map[string]bool, bool) { return map[string]bool{}, false }

	d.MachineUsage(context.Background())
	d.cacheMu.Lock()
	cached := d.reachCache
	d.cacheMu.Unlock()
	if cached != nil {
		t.Fatalf("reachCache = %v after a cut-short probe, want nil (not probed)", cached)
	}
	if cs, why := d.ItemChoicesWhy(reachIssue); len(cs) != 1 || why != "" {
		t.Errorf("choices = %+v, why %q; want lap1 still offered", cs, why)
	}
}

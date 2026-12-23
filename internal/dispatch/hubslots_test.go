package dispatch

import (
	"context"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// max_concurrent = 0 on the hub: it keeps its 0 slots through
// normalizeOptions, placement never picks it, and a dispatch aimed at it
// says why.

func TestNormalizeOptionsNoHubSlots(t *testing.T) {
	o := Options{StateDir: t.TempDir(), NoHubSlots: true, MaxConcurrent: 3}
	if err := normalizeOptions(&o); err != nil {
		t.Fatal(err)
	}
	if o.MaxConcurrent != 0 {
		t.Errorf("NoHubSlots: MaxConcurrent = %d, want 0", o.MaxConcurrent)
	}
	o = Options{StateDir: t.TempDir()}
	if err := normalizeOptions(&o); err != nil {
		t.Fatal(err)
	}
	if o.MaxConcurrent != 2 {
		t.Errorf("unset: MaxConcurrent = %d, want 2", o.MaxConcurrent)
	}
}

func TestPickMachinesHubNoSlots(t *testing.T) {
	v := testView()
	v.local = localM(0)
	it := model.Item{Repo: "acme/r", Num: 1}
	if got := machineNames(pickMachines(v, TaskReview, it)); !equalNames(got, "lap1", "lap2") {
		t.Errorf("hub with no slots = %v, want only the workers", got)
	}
	if got := machineBlock(v, TaskReview, it, v.local); got != "no slots (max_concurrent = 0)" {
		t.Errorf("machineBlock = %q", got)
	}
	// Workers full: nothing takes it, and the hub still isn't one.
	v.live["lap1"], v.live["lap2"] = 2, 4
	if got := pickMachines(v, TaskReview, it); len(got) != 0 {
		t.Errorf("workers full = %v, want none", machineNames(got))
	}
}

func TestSlotFreeHubNoSlots(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	err := slotFree(localM(0), d.startsAhead(localM(0).key(), "acme/r#1"), nil, nil)
	if err == nil || err.Error() != "hub takes no dispatch (max_concurrent = 0)" {
		t.Errorf("slotFree = %v", err)
	}
}

// New must keep the zero: with NoHubSlots the clamp leaves MaxConcurrent at
// 0, and the hub machine the dispatcher builds carries it.
func TestNew_NoHubSlotsKeepsHubMaxAtZero(t *testing.T) {
	d, err := New(Options{Root: t.TempDir(), StateDir: t.TempDir(), MaxConcurrent: 0, NoHubSlots: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.epicWork.Wait)
	if hub := d.localMachine(); hub.Max != 0 {
		t.Errorf("hub.Max = %d, want 0", hub.Max)
	}

	d, err = New(Options{Root: t.TempDir(), StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.epicWork.Wait)
	if hub := d.localMachine(); hub.Max != 2 {
		t.Errorf("unset options: hub.Max = %d, want the clamp to 2", hub.Max)
	}
}

// The refusal travels the production path: DispatchIn → dispatchCore →
// slotFree refuses a dispatch aimed at the 0-slot hub.
func TestDispatchIn_RefusesHubZeroSlots(t *testing.T) {
	_, work := setupClone(t)
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = map[string]config.TaskConfig{"rebase": {Command: "/uf.rebase-pr {num}"}}
	d.opts.MaxConcurrent = 0
	d.opts.NoHubSlots = true
	hub := d.localMachine()
	if hub.Max != 0 {
		t.Fatalf("hub.Max = %d, want 0", hub.Max)
	}
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 150, HeadBranch: "pr-head"}
	co := ghws.Checkout{Dir: work, Workspace: "acme@luna", Repo: "acme/r", Instance: true}
	_, err := d.DispatchIn(context.Background(), TaskRebase, it, hub, co, false)
	if err == nil || err.Error() != "hub takes no dispatch (max_concurrent = 0)" {
		t.Fatalf("err = %v, want the zero-slot refusal", err)
	}
}

package dispatch

import (
	"testing"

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
	err := d.slotFree(localM(0), "acme/r#1", nil, nil)
	if err == nil || err.Error() != "hub takes no dispatch (max_concurrent = 0)" {
		t.Errorf("slotFree = %v", err)
	}
}

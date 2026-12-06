package dispatch

import (
	"context"
	"testing"
)

func TestMachineUsageRoles(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Runner = "local"
	d.ocLocal = func(context.Context) (string, error) { return "opencode 1.19.0\n", nil }
	d.opts.Machines = []Machine{
		// An agent machine taken out of dispatch.
		{Name: "lap2", SSH: "lap2", Max: 4, Enabled: false},
		// A services box: in the fleet, never in dispatch.
		{Name: "mini1", SSH: "mini1", Max: 2, Enabled: false, NoAgents: true},
	}
	u := d.MachineUsage(context.Background())
	if len(u) != 3 {
		t.Fatalf("usage = %+v, want local, lap2 and mini1", u)
	}
	if got := u[0]; got.Role != RoleAgents || got.Off || !got.OK {
		t.Errorf("local = %+v, want an agent machine in dispatch", got)
	}
	if got := u[1]; got.Role != RoleAgents || !got.Off || got.OK || got.Max != 4 || got.Services() {
		t.Errorf("lap2 = %+v, want an agent machine that's off", got)
	}
	if got := u[2]; !got.Services() || got.Off || got.OK || got.Max != 0 {
		t.Errorf("mini1 = %+v, want a services box with no slots", got)
	}
}

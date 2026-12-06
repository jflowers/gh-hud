package dispatch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

type herdrCalls struct {
	status string
	err    error
	addErr map[string]error
	calls  []string
}

func (h *herdrCalls) run(_ context.Context, args ...string) (string, error) {
	h.calls = append(h.calls, strings.Join(args, " "))
	if args[1] == "status" {
		return h.status, h.err
	}
	return "", h.addErr[args[len(args)-1]]
}

func TestRegisterMachinesAddsWhatHerdrLacks(t *testing.T) {
	h := &herdrCalls{status: `[{"label":"mini1","status":"reachable"}]`, addErr: map[string]error{"lap9": errors.New("ssh: no route")}}
	ms := []Machine{
		{Name: "mini1", SSH: "mini1", Enabled: true},
		{Name: "mini2", SSH: "mini2.lan", Enabled: true},
		{Name: "lap9", SSH: "lap9", Enabled: true},
		{Name: "off", SSH: "off", Enabled: false},
		{Name: "noagents", SSH: "na", NoAgents: true},
	}
	added, failed, err := RegisterMachines(t.Context(), ms, h.run)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(added, []string{"mini2"}) {
		t.Errorf("added %v", added)
	}
	if len(failed) != 1 || failed["lap9"] == nil {
		t.Errorf("failed %v", failed)
	}
	want := []string{"machine status --json", "machine add mini2.lan --label mini2", "machine add lap9 --label lap9"}
	if !slices.Equal(h.calls, want) {
		t.Errorf("calls %q, want %q", h.calls, want)
	}
}

// A status that doesn't parse adds nothing: it isn't an empty list.
func TestRegisterMachinesNeedsHerdrsList(t *testing.T) {
	h := &herdrCalls{status: "", err: errors.New("herdr server not running")}
	added, _, err := RegisterMachines(t.Context(), []Machine{{Name: "mini2", SSH: "mini2", Enabled: true}}, h.run)
	if err == nil || len(added) != 0 || len(h.calls) != 1 {
		t.Errorf("added %v, err %v, calls %q", added, err, h.calls)
	}
	// One machine in error still lists them all: herdr exits 1.
	h = &herdrCalls{status: `[{"label":"mini2","status":"error"}]`, err: errors.New("exit status 1")}
	if added, _, err := RegisterMachines(t.Context(), []Machine{{Name: "mini2", SSH: "mini2", Enabled: true}}, h.run); err != nil || len(added) != 0 {
		t.Errorf("added %v, err %v", added, err)
	}
}

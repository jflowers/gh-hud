package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// rolloutHub is fakeHub mid-rollout: hub done, lap1 draining, lap2
// patching with its patch metrics read; and a toolkit release whose
// pin merged with one repo held.
func rolloutHub() *hubtest.Fake {
	f := fakeHub()
	snap := f.Snap
	snap.Fleet = &fleet.Snapshot{Target: "abcdef1234567", TargetShort: "abcdef1", CI: fleet.CIGreen, Active: true,
		Banner: "rolling out abcdef1",
		Rolling: fleet.Rolling{Target: "abcdef1234567", Base: "0123456789abc", Summary: "Moves opencode to 1.2.3.",
			Commits: []fleet.Commit{{SHA: "fedcba9876543", Message: "mise: bump opencode to 1.2.3\n\nbody"}}},
		Machines: []fleet.MachineStatus{
			{Name: "hub", State: fleet.StateCurrent, Reachable: true, Applied: "abcdef1234567", AppliedShort: "abcdef1"},
			{Name: "lap1", State: fleet.StateDraining, Reachable: true, Applied: "0123456789abc", AppliedShort: "0123456",
				Waited: 90 * time.Second, DrainWhy: "1 agent running"},
			{Name: "lap2", State: fleet.StatePatching, Reachable: true, Applied: "0123456789abc", AppliedShort: "0123456",
				Ansible:      "lap2 site.yml ok; patch: ok lap2 epoch 2026-12-20",
				PatchSummary: "12 pending (3 security) · reboot",
				Patch: fleet.PatchState{Pending: 12, Security: 3, Reboot: true, Read: time.Unix(1797800800, 0),
					Concerns: []string{"reboot pending for 3 days"}}},
		}}
	snap.Toolkit = &toolkit.Snapshot{Rollouts: []toolkit.Rollout{{
		ID: "dewey@1.4.0", Tool: "dewey", Version: "1.4.0", From: "1.3.2", Stage: toolkit.StageTrack,
		PinPR: "https://github.com/acme/dotfiles/pull/3", PinState: toolkit.PRMerged,
		Targets: []toolkit.TargetRun{
			{Target: "acme/app", Status: toolkit.StatusPushed},
			{Target: "acme/web", Status: toolkit.StatusOpened, Held: true, PRState: toolkit.PROpen},
		},
	}}}
	f.SetSnap(snap)
	return f
}

func TestMCPRolloutProgress(t *testing.T) {
	cs := mcpOverLAN(t, rolloutHub(), true)
	var v rolloutView
	if msg := callTool(t, cs, "hud_rollout", nil, &v); msg != "" {
		t.Fatal(msg)
	}
	fl := v.Fleet
	if fl == nil || fl.State != "rolling" || fl.Current != 1 || fl.Total != 3 || fl.Target != "abcdef1" {
		t.Fatalf("fleet = %+v", fl)
	}
	if m := fl.Machines[1]; m.Name != "lap1" || m.State != "draining" || m.Waited != "1m30s" || m.DrainWhy != "1 agent running" {
		t.Errorf("lap1 = %+v", m)
	}
	if m := fl.Machines[2]; m.Name != "lap2" || m.Patch != "12 pending (3 security) · reboot" ||
		!slices.Equal(m.PatchConcerns, []string{"reboot pending for 3 days"}) {
		t.Errorf("lap2 patch = %+v", m)
	}
	if r := fl.Rolling; r == nil || r.Range != "1 commit from 0123456" || r.Summary != "Moves opencode to 1.2.3." ||
		!slices.Equal(r.Commits, []string{"fedcba9 mise: bump opencode to 1.2.3"}) {
		t.Errorf("rolling = %+v", fl.Rolling)
	}
	if len(v.Toolkit) != 1 {
		t.Fatalf("toolkit = %+v", v.Toolkit)
	}
	tk := v.Toolkit[0]
	if tk.ID != "dewey@1.4.0" || !tk.Active || !slices.Equal(tk.Targets, []string{"acme/web: held"}) || !strings.Contains(tk.Summary, "repos 1/2 landed") {
		t.Errorf("toolkit rollout = %+v", tk)
	}
}

func TestFleetRolloutState(t *testing.T) {
	cur := fleet.MachineStatus{Name: "a", State: fleet.StateCurrent}
	pend := fleet.MachineStatus{Name: "b", State: fleet.StatePending}
	for want, s := range map[string]fleet.Snapshot{
		"done":    {Machines: []fleet.MachineStatus{cur}},
		"waiting": {CI: fleet.CIPending, Machines: []fleet.MachineStatus{cur, pend}},
		"paused":  {Paused: true, Machines: []fleet.MachineStatus{cur, pend}},
		"blocked": {Blocked: true, Machines: []fleet.MachineStatus{cur, pend}},
		"failed":  {Paused: true, Failed: "b", Machines: []fleet.MachineStatus{cur, {Name: "b", State: fleet.StateFailed}}},
	} {
		if got := fleetRolloutOf(s).State; got != want {
			t.Errorf("%+v: state %q, want %q", s, got, want)
		}
	}
}

func TestMCPRolloutControl(t *testing.T) {
	f := rolloutHub()
	// The agent token drives rollouts, as it does from another machine.
	flags, info := lanHubInfo(t, f, api.WithAgentToken(nil))
	flags[len(flags)-1] = info.AgentTokenFile
	cs := mcpOverLANFlags(t, flags, false)

	for _, c := range []struct {
		args   map[string]any
		call   string
		notYet []string // calls this action must not have made
	}{
		{map[string]any{"action": "pause"}, "FleetPause true", nil},
		{map[string]any{"action": "resume"}, "FleetPause false", nil},
		{map[string]any{"action": "apply-now"}, "FleetApplyNow", nil},
		{map[string]any{"action": "skip-wait"}, "FleetSkipWait", nil},
		// The fleet retry is failures only: it must not let held
		// machines through — that is retry-held's own call below, the
		// confirmation the fleet view's second r press is.
		{map[string]any{"action": "retry"}, "FleetRetry", []string{"FleetRetryHeld"}},
		{map[string]any{"action": "retry", "id": "dewey@1.4.0"}, "ToolkitControl " + string(hub.ToolkitRetry) + " dewey@1.4.0", nil},
		{map[string]any{"action": "retry-held"}, "FleetRetryHeld", nil},
		{map[string]any{"action": "cancel", "id": "dewey@1.4.0"}, "ToolkitControl " + string(hub.ToolkitCancel) + " dewey@1.4.0", nil},
	} {
		var d doneOut
		if msg := callTool(t, cs, "hud_rollout_control", c.args, &d); msg != "" || d.Done == "" {
			t.Errorf("%v: %q %+v", c.args, msg, d)
		}
		if f.Called(c.call) != 1 {
			t.Errorf("%v: calls %v, want %q once", c.args, f.Calls, c.call)
		}
		for _, notYet := range c.notYet {
			if f.Called(notYet) != 0 {
				t.Errorf("%v: calls %v, %q must not run yet", c.args, f.Calls, notYet)
			}
		}
	}
	for args, want := range map[string]map[string]any{
		"takes no rollout ID":               {"action": "pause", "id": "dewey@1.4.0"},
		"retry-held is the fleet rollout's": {"action": "retry-held", "id": "dewey@1.4.0"},
		"cancel needs a toolkit":            {"action": "cancel"},
		`unknown action "approve"`:          {"action": "approve", "id": "dewey@1.4.0"},
	} {
		if msg := callTool(t, cs, "hud_rollout_control", want, nil); !strings.Contains(msg, args) {
			t.Errorf("%v: %q, want %q", want, msg, args)
		}
	}
}

// errRollout fails every call, to check each control surfaces its error
// instead of a done message.
type errRollout struct{ err error }

func (e errRollout) FleetPause(ctx context.Context, pause bool) error { return e.err }
func (e errRollout) FleetApplyNow(ctx context.Context) error          { return e.err }
func (e errRollout) FleetSkipWait(ctx context.Context) error          { return e.err }
func (e errRollout) FleetRetry(ctx context.Context) error             { return e.err }
func (e errRollout) FleetRetryHeld(ctx context.Context) error         { return e.err }
func (e errRollout) ToolkitControl(ctx context.Context, action hub.ToolkitAction, id string) error {
	return e.err
}

// A fleet or toolkit control that fails returns its error, with no done
// message: the caller sees what failed, and a failed retry leaves the
// held machines held.
func TestRolloutControlErrors(t *testing.T) {
	boom := errors.New("boom")
	failing := errRollout{err: boom}
	for _, action := range []string{"pause", "resume", "apply-now", "skip-wait", "retry", "retry-held"} {
		msg, err := rolloutControl(context.Background(), failing, action, "")
		if !errors.Is(err, boom) || msg != "" {
			t.Errorf("%s: %q %v, want %v and no message", action, msg, err, boom)
		}
	}
	for _, tc := range []struct{ action, id string }{
		{"retry", "dewey@1.4.0"}, {"cancel", "dewey@1.4.0"},
	} {
		msg, err := rolloutControl(context.Background(), failing, tc.action, tc.id)
		if !errors.Is(err, boom) || msg != "" {
			t.Errorf("%s %s: %q %v, want %v and no message", tc.action, tc.id, msg, err, boom)
		}
	}
}

func TestRolloutCLI(t *testing.T) {
	f := rolloutHub()
	flags := lanHub(t, f)
	code, out, errOut := ctl(t, "rollout", flags...)
	if code != 0 {
		t.Fatalf("rollout: %d %s", code, errOut)
	}
	for _, want := range []string{"fleet  rolling  1/3 on abcdef1", "lap1", "draining 1m30s: 1 agent running",
		"patching", "ansible: lap2 site.yml ok; patch: ok lap2 epoch 2026-12-20",
		"patch: 12 pending (3 security) · reboot — reboot pending for 3 days",
		"dewey@1.4.0  [track]", "acme/web: held"} {
		if !strings.Contains(out, want) {
			t.Errorf("rollout output lacks %q:\n%s", want, out)
		}
	}
	if code, _, errOut := ctl(t, "rollout", append([]string{"pause"}, flags...)...); code != 0 || f.Called("FleetPause true") != 1 {
		t.Errorf("rollout pause: %d %s %v", code, errOut, f.Calls)
	}
	// The held release is its own command from the CLI too: retry leaves
	// the held machines held, retry-held lets their change through.
	if code, _, errOut := ctl(t, "rollout", append([]string{"retry"}, flags...)...); code != 0 || f.Called("FleetRetry") != 1 || f.Called("FleetRetryHeld") != 0 {
		t.Errorf("rollout retry: %d %s %v", code, errOut, f.Calls)
	}
	if code, _, errOut := ctl(t, "rollout", append([]string{"retry-held"}, flags...)...); code != 0 || f.Called("FleetRetryHeld") != 1 {
		t.Errorf("rollout retry-held: %d %s %v", code, errOut, f.Calls)
	}
	if code, _, errOut := ctl(t, "rollout", append([]string{"cancel", "dewey@1.4.0"}, flags...)...); code != 0 || f.Called("ToolkitControl cancel dewey@1.4.0") != 1 {
		t.Errorf("rollout cancel: %d %s %v", code, errOut, f.Calls)
	}
	// A typo fails before dialing.
	if code, _, _ := ctl(t, "rollout", "frob"); code != 2 {
		t.Errorf("rollout frob: code %d, want 2", code)
	}
}

// The hub keeps every toolkit rollout it ever ran; the view keeps those
// worth a look and the newest few finished, unless all is set.
func TestRolloutTrimsFinishedToolkitRollouts(t *testing.T) {
	done := func(id string) toolkit.Rollout {
		return toolkit.Rollout{ID: id, Stage: toolkit.StageDone, Applied: true,
			Targets: []toolkit.TargetRun{{Target: "acme/app", Status: toolkit.StatusCurrent}}}
	}
	rs := []toolkit.Rollout{
		{ID: "gh-hud@0.4.0", Stage: toolkit.StageTrack},
		done("gh-hud@0.3.9"),
		{ID: "dewey@2.0.0", Stage: toolkit.StageCancelled, // a repo still open: worth a look
			Targets: []toolkit.TargetRun{{Target: "acme/web", Status: toolkit.StatusOpened, PRState: toolkit.PROpen}}},
		done("gh-hud@0.3.8"), done("gh-hud@0.3.7"), done("gh-hud@0.3.6"), done("gh-hud@0.3.5"),
		{ID: "gaze@1.0.0", Stage: toolkit.StageFailed, Error: "boom"},
		{ID: "uf@1.0.0", Stage: toolkit.StageProposed},
	}
	snap := hub.Snapshot{Toolkit: &toolkit.Snapshot{Rollouts: rs}}

	v := rolloutOf(snap, false)
	var ids []string
	for _, r := range v.Toolkit {
		ids = append(ids, r.ID)
	}
	want := []string{"gh-hud@0.4.0", "gh-hud@0.3.9", "dewey@2.0.0", "gh-hud@0.3.8", "gh-hud@0.3.7", "gaze@1.0.0", "uf@1.0.0"}
	if !slices.Equal(ids, want) || v.Older != 2 {
		t.Errorf("toolkit = %v, older %d; want %v, older 2", ids, v.Older, want)
	}
	var b strings.Builder
	printRollout(&b, v)
	if !strings.Contains(b.String(), "… 2 older finished (-all shows them)") {
		t.Errorf("printed:\n%s", b.String())
	}
	if all := rolloutOf(snap, true); len(all.Toolkit) != len(rs) || all.Older != 0 {
		t.Errorf("all: %d rollouts, older %d", len(all.Toolkit), all.Older)
	}
}

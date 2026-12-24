package fleet

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// fleet.json persists the minimum needed to resume sanely after a gh-hud
// restart: the last target, the pause flag, and every machine held in a
// drain-ish state (draining, failed or held) with its last error. Machines
// not listed start pending; the first poll marks machines already at
// target current.

// persistedMachine is one held machine, or one whose Dewey binary from
// before its apply must outlive a restart (dewey.go).
type persistedMachine struct {
	State       State  `json:"state,omitempty"`
	Error       string `json:"error,omitempty"`
	DeweyBefore string `json:"dewey_before,omitempty"`
	// NoDrain is a held machine applying a pin-only range (pinonly.go).
	NoDrain bool `json:"no_drain,omitempty"`
	// AnsibleWhy is why a held machine runs fleet-ansible (ansible.go).
	AnsibleWhy string `json:"ansible_why,omitempty"`
	// PatchSince is when each patch condition was first seen
	// (patchstate.go), so a restart keeps the thresholds' clocks.
	PatchSince map[string]time.Time `json:"patch_since,omitempty"`
	// Held, HoldOK and HoldNotified are its static IP hold (staticip.go).
	Held         string `json:"held,omitempty"`
	HoldOK       string `json:"hold_ok,omitempty"`
	HoldNotified string `json:"hold_notified,omitempty"`
}

// persistedState is the fleet.json shape.
type persistedState struct {
	Target   string                      `json:"target,omitempty"`
	Paused   bool                        `json:"paused,omitempty"`
	Machines map[string]persistedMachine `json:"machines,omitempty"`
	// Rolling is what the rollout to Target rolls out (summary.go).
	Rolling *persistedRolling `json:"rolling,omitempty"`
	// Done is the rollout's completion record (done.go).
	Done *rolloutRecord `json:"done,omitempty"`
}

// persistedRolling is Rolling in fleet.json. A summary still running
// when the hub stopped isn't kept: the commits stand in for it.
type persistedRolling struct {
	Target  string   `json:"target"`
	Base    string   `json:"base"`
	Commits []Commit `json:"commits,omitempty"`
	More    int      `json:"more,omitempty"`
	Files   []string `json:"files,omitempty"`
	Summary string   `json:"summary,omitempty"`
	Error   string   `json:"error,omitempty"`
}

func (c *Coordinator) statePath() string {
	return filepath.Join(c.opts.StateDir, "fleet.json")
}

// loadPersisted restores target, pause flag, and held machines.
func (c *Coordinator) loadPersisted() {
	data, err := os.ReadFile(c.statePath())
	if err != nil {
		return
	}
	var p persistedState
	if json.Unmarshal(data, &p) != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.target = p.Target
	c.paused = p.Paused
	if d := p.Done; d != nil && d.Target == p.Target {
		c.done = *d
	}
	if r := p.Rolling; r != nil && r.Target == p.Target {
		c.rolling = Rolling{Target: r.Target, Base: r.Base, Commits: r.Commits, More: r.More,
			Files: r.Files, Summary: r.Summary, Error: r.Error}
	}
	for _, ms := range c.machines {
		pm, ok := p.Machines[ms.Name]
		if !ok && ms.Name == config.HubMachine {
			pm, ok = p.Machines[config.LegacyHubMachine]
		}
		if !ok {
			continue
		}
		c.restoreMachineLocked(ms, pm)
	}
}

// restoreMachineLocked moves a machine's persisted row back into its
// in-memory state after a restart (call with c.mu held): a machine
// caught mid-drain resumes draining, failed stays failed, held keeps
// its hold.
func (c *Coordinator) restoreMachineLocked(ms *machineState, pm persistedMachine) {
	ms.DeweyBefore = pm.DeweyBefore
	if len(pm.PatchSince) > 0 {
		ms.PatchSince = pm.PatchSince
	}
	switch pm.State {
	case StateDraining, StatePatching, StateApplying, StateVerifying:
		ms.State = StateDraining
		ms.DrainStart = c.opts.Clock.Now()
		ms.LastErr = pm.Error
		ms.NoDrain = pm.NoDrain
		ms.AnsibleWhy = pm.AnsibleWhy
	case StateFailed:
		ms.State = StateFailed
		ms.LastErr = pm.Error
	case StateHeld:
		ms.State = StateHeld
		ms.LastErr = pm.Error
	}
	ms.Held, ms.HoldOK, ms.HoldNotified = pm.Held, pm.HoldOK, pm.HoldNotified
}

// persistMachineKept says whether the machine earns a row in fleet.json:
// it's held in a drain-ish state, keeps a Dewey binary alive past its
// apply, or carries patch thresholds or a hold's record.
func persistMachineKept(pm persistedMachine) bool {
	return pm.State != "" || pm.DeweyBefore != "" || pm.PatchSince != nil || pm.HoldOK != "" || pm.HoldNotified != ""
}

// persistLocked writes fleet.json (call with c.mu held).
func (c *Coordinator) persistLocked() {
	p := persistedState{Target: c.target, Paused: c.paused, Machines: map[string]persistedMachine{}}
	if r := c.rolling; r.Target != "" && r.Target == c.target {
		p.Rolling = &persistedRolling{Target: r.Target, Base: r.Base, Commits: r.Commits, More: r.More,
			Files: r.Files, Summary: r.Summary, Error: r.Error}
	}
	if d := c.done; d.Target != "" && d.Target == c.target {
		p.Done = &d
	}
	for _, ms := range c.machines {
		var pm persistedMachine
		switch ms.State {
		case StateDraining, StatePatching, StateApplying, StateVerifying:
			pm = persistedMachine{State: StateDraining, Error: ms.LastErr, DeweyBefore: ms.DeweyBefore,
				NoDrain: ms.NoDrain, AnsibleWhy: ms.AnsibleWhy}
		case StateFailed, StateHeld:
			pm = persistedMachine{State: ms.State, Error: ms.LastErr, DeweyBefore: ms.DeweyBefore}
		default:
			pm = persistedMachine{DeweyBefore: ms.DeweyBefore}
		}
		if len(ms.PatchSince) > 0 {
			pm.PatchSince = ms.PatchSince
		}
		pm.Held, pm.HoldOK, pm.HoldNotified = ms.Held, ms.HoldOK, ms.HoldNotified
		if persistMachineKept(pm) {
			p.Machines[ms.Name] = pm
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	// Through a rename: a quit part way through a write in place would
	// leave a file that doesn't parse, and the rollout forgotten.
	tmp := c.statePath() + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, c.statePath())
	}
}

package fleet

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/jflowers/gh-hud/internal/config"
)

// fleet.json persists the minimum needed to resume sanely after a gh-hud
// restart: the last target, the pause flag, and every machine held in a
// drain-ish state (draining or failed) with its last error. Machines not
// listed start pending; the first poll marks machines already at target
// current.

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
}

// persistedState is the fleet.json shape.
type persistedState struct {
	Target   string                      `json:"target,omitempty"`
	Paused   bool                        `json:"paused,omitempty"`
	Machines map[string]persistedMachine `json:"machines,omitempty"`
	// Rolling is what the rollout to Target rolls out (summary.go).
	Rolling *persistedRolling `json:"rolling,omitempty"`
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
		ms.DeweyBefore = pm.DeweyBefore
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
		}
	}
}

// persistLocked writes fleet.json (call with c.mu held).
func (c *Coordinator) persistLocked() {
	p := persistedState{Target: c.target, Paused: c.paused, Machines: map[string]persistedMachine{}}
	if r := c.rolling; r.Target != "" && r.Target == c.target {
		p.Rolling = &persistedRolling{Target: r.Target, Base: r.Base, Commits: r.Commits, More: r.More,
			Files: r.Files, Summary: r.Summary, Error: r.Error}
	}
	for _, ms := range c.machines {
		switch ms.State {
		case StateDraining, StatePatching, StateApplying, StateVerifying:
			p.Machines[ms.Name] = persistedMachine{State: StateDraining, Error: ms.LastErr, DeweyBefore: ms.DeweyBefore,
				NoDrain: ms.NoDrain, AnsibleWhy: ms.AnsibleWhy}
		case StateFailed:
			p.Machines[ms.Name] = persistedMachine{State: ms.State, Error: ms.LastErr, DeweyBefore: ms.DeweyBefore}
		default:
			if ms.DeweyBefore != "" {
				p.Machines[ms.Name] = persistedMachine{DeweyBefore: ms.DeweyBefore}
			}
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	_ = os.WriteFile(c.statePath(), data, 0o600)
}

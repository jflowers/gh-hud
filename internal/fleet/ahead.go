package fleet

// Going ahead of a busy machine. The rollout applies to one machine at a
// time, in [fleet] order, but a machine waiting for its agents needn't hold
// up the ones after it that could apply now: idle ones, and ones whose
// range needs no drain. They go ahead, one at a time.
//
//   - Only the first busy machine waits drained. A busy machine behind it
//     stays pending and keeps taking agents, so a rollout never empties
//     more than one busy machine at once.
//   - Nothing goes ahead until some machine is current: the first in the
//     order is the canary, and tries a commit before the rest.
//   - The hub never goes ahead: its apply can restart gh-hud.
//   - A failed machine still stops everything after it.
//   - Skipping the drain wait means the waiting machine, not these.
//
// A machine is probed for this once per target; the answer waits in
// machineState.ahead, so the drain ticker costs no GitHub calls.

import "context"

// rollAhead rolls out one machine that can go now while waiting drains. It
// reports whether one did.
func (c *Coordinator) rollAhead(ctx context.Context, waiting string) bool {
	for _, name := range c.aheadOf(waiting) {
		if ctx.Err() != nil || !c.gateOpen() {
			return false // paused, or one just failed
		}
		if c.goAhead(ctx, name) {
			return true
		}
	}
	return false
}

// aheadOf lists the machines after waiting that may go ahead of it.
func (c *Coordinator) aheadOf(waiting string) []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	var names []string
	proven, past := false, false
	for _, ms := range c.machines {
		proven = proven || ms.State == StateCurrent
		if ms.Name == waiting {
			if ms.State != StateDraining {
				return nil
			}
			past = true
			continue
		}
		if !past || c.isLocal[ms.Name] {
			continue
		}
		if ms.State == StateFailed {
			break
		}
		// Draining behind another: a restart caught it mid-apply.
		if ms.State == StatePending || ms.State == StateDraining {
			names = append(names, ms.Name)
		}
	}
	if !proven {
		return nil
	}
	return names
}

// goAhead rolls the machine out if it can apply now, and reports whether
// it did. A busy one is left pending.
func (c *Coordinator) goAhead(ctx context.Context, name string) bool {
	c.mu.Lock()
	ms := c.machineLocked(name)
	if ms == nil {
		c.mu.Unlock()
		return false
	}
	resumed, probed := ms.State == StateDraining, ms.ahead
	c.mu.Unlock()
	if resumed {
		return !c.doDrain(ctx, name, true)
	}
	if probed == nil {
		p := c.probe(ctx, name)
		c.mu.Lock()
		ms = c.machineLocked(name)
		if ms == nil || !c.settleProbeLocked(ms, p) {
			c.mu.Unlock()
			return false
		}
		ms.ahead = &p
		probed = &p
		c.mu.Unlock()
	}
	if !probed.noDrain() && !c.idle(ctx, name) {
		return false
	}
	c.mu.Lock()
	ms = c.machineLocked(name)
	if ms == nil || ms.State != StatePending {
		c.mu.Unlock()
		return false
	}
	c.startDrainLocked(ms, *probed)
	c.mu.Unlock()
	// Out of placement now, so doDrain's own check is the one that counts.
	if !c.doDrain(ctx, name, true) {
		return true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if ms = c.machineLocked(name); ms != nil && ms.State == StateDraining {
		// An agent started in between: back in line, and in placement.
		ms.State = StatePending
		ms.NoDrain, ms.DrainWhy, ms.AnsibleWhy = false, "", ""
		ms.ahead = probed
		c.syncDrainLocked()
		c.persistLocked()
	}
	return false
}

// idle reports whether the machine is known to have no live agents.
func (c *Coordinator) idle(ctx context.Context, name string) bool {
	if c.opts.Scheduler == nil {
		return false
	}
	records, agents, ok := c.opts.Scheduler.LiveOn(ctx, name)
	return ok && records == 0 && agents == 0
}

// drainingLocked reports whether any machine waits for its agents.
func (c *Coordinator) drainingLocked() bool {
	for _, ms := range c.machines {
		if ms.State == StateDraining {
			return true
		}
	}
	return false
}

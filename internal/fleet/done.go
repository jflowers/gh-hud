package fleet

import (
	"fmt"
	"strings"
	"time"
)

// A rollout says when it's over (jflowers/gh-hud#257): failures, blocks and
// long drains already notify, so without this a quiet rollout reads the
// same as one that never ran. The notice goes out once a round ends:
//
//   - every machine current: "fleet rollout done", once per target;
//   - the rest current but some unreachable (skipped this round): a notice
//     naming them, once per target; when they later come back and take
//     the target, the full notice follows.
//
// Only a rollout that applied to at least one machine notifies, so a hub
// restart that finds the fleet already at target, or a target every
// machine already had, says nothing.

// rolloutRecord is what the completion notice needs to know about the
// rollout to Target. It is kept in fleet.json (state.go).
type rolloutRecord struct {
	Target  string    `json:"target"`
	Started time.Time `json:"started,omitempty"`
	// Applied lists the machines that applied and verified Target in this
	// rollout, in the order they did.
	Applied []string `json:"applied,omitempty"`
	// NotifiedDone and NotifiedPartial say which notices went out.
	NotifiedDone    bool `json:"notified_done,omitempty"`
	NotifiedPartial bool `json:"notified_partial,omitempty"`
}

// appliedLocked records that name verified target.
func (r *rolloutRecord) appliedLocked(target, name string) {
	if r.Target != target {
		// A rollout started before this record existed (an older gh-hud,
		// or fleet.json lost): start one now, with no start time.
		*r = rolloutRecord{Target: target}
	}
	for _, n := range r.Applied {
		if n == name {
			return
		}
	}
	r.Applied = append(r.Applied, name)
}

// notifyRoundLocked sends the completion notice the round that just ended
// calls for, if any. Call it when no machine has work left this round.
func (c *Coordinator) notifyRoundLocked() {
	d := &c.done
	if c.target == "" || d.Target != c.target || len(d.Applied) == 0 {
		return
	}
	current, skipped := 0, []string{}
	for _, ms := range c.machines {
		switch ms.State {
		case StateCurrent:
			current++
		case StateSkipped, StateUnreachable:
			skipped = append(skipped, ms.Name)
		default:
			return // still in progress, failed or paused: not over
		}
	}
	switch {
	case len(skipped) == 0 && !d.NotifiedDone:
		d.NotifiedDone = true
		d.NotifiedPartial = true // nothing left to say partially
		c.persistLocked()
		c.notifyLocked("fleet rollout done: "+shortSHA(c.target), c.doneBodyLocked(current, nil))
	case len(skipped) > 0 && !d.NotifiedPartial:
		d.NotifiedPartial = true
		c.persistLocked()
		c.notifyLocked(fmt.Sprintf("fleet rollout done: %s (%d skipped)", shortSHA(c.target), len(skipped)),
			c.doneBodyLocked(current, skipped))
	}
}

// doneBodyLocked is the notice's body: what was rolled out, where, how
// long it took, and what was skipped.
func (c *Coordinator) doneBodyLocked(current int, skipped []string) string {
	d := c.done
	var b strings.Builder
	fmt.Fprintf(&b, "%d/%d machines current", current, len(c.machines))
	if !d.Started.IsZero() {
		if took := c.opts.Clock.Now().Sub(d.Started); took > 0 {
			fmt.Fprintf(&b, " after %s", shortDur(took))
		}
	}
	fmt.Fprintf(&b, "; applied on %s", strings.Join(d.Applied, ", "))
	if r := c.rolling; r.Target == c.target {
		if n := len(r.Commits) + r.More; n == 1 {
			b.WriteString(" (1 commit)")
		} else if n > 1 {
			fmt.Fprintf(&b, " (%d commits)", n)
		}
	}
	b.WriteString(".")
	if len(skipped) > 0 {
		fmt.Fprintf(&b, " Skipped, unreachable: %s; they get it once they're back.", strings.Join(skipped, ", "))
	}
	return b.String()
}

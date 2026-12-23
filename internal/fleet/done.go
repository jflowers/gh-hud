package fleet

import (
	"context"
	"encoding/json"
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
		title, body := "fleet rollout done: "+shortSHA(c.target), c.doneBodyLocked(current, nil)
		c.notifyLocked(title, body)
		c.announceLocked("done", title, body)
	case len(skipped) > 0 && !d.NotifiedPartial:
		d.NotifiedPartial = true
		c.persistLocked()
		title := fmt.Sprintf("fleet rollout done: %s (%d skipped)", shortSHA(c.target), len(skipped))
		body := c.doneBodyLocked(current, skipped)
		c.notifyLocked(title, body)
		c.announceLocked("partial", title, body)
	}
}

// Alertmanager carries the notice to Slack ([fleet] alertmanager): the
// fleet's alerts already reach Slack through it, so the notice needs no
// webhook or secret of its own. It is an info alert that ends after
// announceFor; the dotfiles routing sends info alerts once, with no
// resolved message.
const (
	announceAlert   = "FleetRolloutDone"
	announceFor     = 10 * time.Minute
	announceTimeout = 30 * time.Second
	alertmanagerAPI = "http://127.0.0.1:9093/api/v2/alerts"
)

// announceLocked posts the notice to Alertmanager on its own goroutine
// (the post goes over ssh; c.mu stays free). A failed post notifies
// through herdr, once per notice.
func (c *Coordinator) announceLocked(kind, title, body string) {
	machine := c.opts.Config.Alertmanager
	if machine == "" {
		return
	}
	now := c.opts.Clock.Now().UTC()
	alert := []map[string]any{{
		"labels": map[string]string{
			"alertname": announceAlert,
			"severity":  "info",
			"target":    shortSHA(c.target),
			"kind":      kind,
		},
		"annotations": map[string]string{"title": title, "summary": body},
		"startsAt":    now.Format(time.RFC3339),
		"endsAt":      now.Add(announceFor).Format(time.RFC3339),
	}}
	payload, err := json.Marshal(alert)
	if err != nil {
		return
	}
	c.announceWork.Add(1)
	go func() {
		defer c.announceWork.Done()
		ctx, cancel := context.WithTimeout(context.Background(), announceTimeout)
		defer cancel()
		_, errOut, err := c.opts.Runner.Run(ctx, machine, "curl", "-fsS", "--max-time", "20",
			"-H", "Content-Type: application/json", "--data-binary", string(payload), alertmanagerAPI)
		if err != nil {
			c.mu.Lock()
			c.notifyLocked("fleet: Slack notice failed", fmt.Sprintf("posting to Alertmanager on %s: %s", machine,
				firstNonEmpty(strings.TrimSpace(errOut), err.Error())))
			c.mu.Unlock()
		}
	}()
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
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

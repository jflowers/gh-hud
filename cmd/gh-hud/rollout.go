package main

// gh-hud rollout, and the MCP tools hud_rollout and hud_rollout_control:
// how far the fleet rollout (the F pane) and the toolkit rollouts (the T
// pane) have got, and the same controls those panes offer, so a shell or
// an agent can follow a release out and step in when it stalls.
//
// Starting a toolkit rollout and dismissing a proposal stay in the panes:
// a proposal waits for your go-ahead, and saying no to it is yours too.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// rolloutCaller is what the rollout controls call on the hub.
type rolloutCaller interface {
	FleetPause(ctx context.Context, paused bool) error
	FleetApplyNow(ctx context.Context) error
	FleetSkipWait(ctx context.Context) error
	FleetRetry(ctx context.Context) error
	FleetRetryHeld(ctx context.Context) error
	ToolkitControl(ctx context.Context, action hub.ToolkitAction, id string) error
}

// rolloutActions are the controls, as gh-hud rollout and
// hud_rollout_control name them.
var rolloutActions = []string{"pause", "resume", "apply-now", "skip-wait", "retry", "retry-held", "cancel"}

// fleetActions are the controls that steer the fleet rollout alone and
// take no rollout ID: rolloutActions minus retry and cancel, which name
// a toolkit rollout.
var fleetActions = []string{"pause", "resume", "apply-now", "skip-wait", "retry-held"}

// rolloutControl runs action. id names a toolkit rollout (tool@version):
// retry and cancel take one; the others are the fleet's and take none.
func rolloutControl(ctx context.Context, c rolloutCaller, action, id string) (string, error) {
	if slices.Contains(fleetActions, action) {
		if id != "" {
			return "", fmt.Errorf("%s is the fleet rollout's: it takes no rollout ID", action)
		}
		return fleetRolloutAction(ctx, c, action)
	}
	switch action {
	case "retry":
		if id == "" {
			if err := c.FleetRetry(ctx); err != nil {
				return "", err
			}
			return "failed fleet machines set back to pending; rollout resumed", nil
		}
		if err := c.ToolkitControl(ctx, hub.ToolkitRetry, id); err != nil {
			return "", err
		}
		return "toolkit rollout " + id + " retrying", nil
	case "cancel":
		if id == "" {
			return "", errors.New("cancel needs a toolkit rollout ID (tool@version); the fleet rollout pauses instead")
		}
		if err := c.ToolkitControl(ctx, hub.ToolkitCancel, id); err != nil {
			return "", err
		}
		return "toolkit rollout " + id + " cancelled", nil
	}
	return "", fmt.Errorf("unknown action %q: want one of %s", action, strings.Join(rolloutActions, ", "))
}

// fleetRolloutAction runs one of the fleet's own controls
// (fleetActions): one hub call and the message that says what it did.
func fleetRolloutAction(ctx context.Context, c rolloutCaller, action string) (string, error) {
	switch action {
	case "pause", "resume":
		if err := c.FleetPause(ctx, action == "pause"); err != nil {
			return "", err
		}
		if action == "pause" {
			return "fleet rollout paused: no machine starts its next step until resumed", nil
		}
		return "fleet rollout resumed", nil
	case "apply-now":
		if err := c.FleetApplyNow(ctx); err != nil {
			return "", err
		}
		return "fleet rollout checking for its next step now", nil
	case "skip-wait":
		if err := c.FleetSkipWait(ctx); err != nil {
			return "", err
		}
		return "the draining machine stops waiting for its agents and applies", nil
	case "retry-held":
		// The person moved the held machines by hand; this call is the
		// confirmation that lets their change through, as the fleet
		// view's second r press is. It is its own command, so a retry
		// of the failed machines can't release a hold unconfirmed.
		if err := c.FleetRetryHeld(ctx); err != nil {
			return "", err
		}
		return "held machines set back to pending; their changes apply on the next poll", nil
	}
	// Not reached: rolloutControl only calls this for fleetActions.
	return "", fmt.Errorf("unknown action %q: want one of %s", action, strings.Join(rolloutActions, ", "))
}

// --- views ---

type rolloutView struct {
	FetchedAt time.Time            `json:"fetched_at"`
	Fleet     *fleetRolloutView    `json:"fleet,omitempty"`   // absent when the fleet is off
	Toolkit   []toolkitRolloutView `json:"toolkit,omitempty"` // newest first
	// Older is how many finished toolkit rollouts were left out (all
	// shows them).
	Older int `json:"older_finished,omitempty"`
	// Off says what's off on this hub ("fleet", "toolkit").
	Off []string `json:"off,omitempty"`
}

type fleetRolloutView struct {
	Target string `json:"target,omitempty"` // the commit the fleet rolls out
	// State is the rollout in a word: rolling, paused, blocked (CI gate),
	// failed, waiting (on CI) or done.
	State     string `json:"state"`
	CI        string `json:"ci,omitempty"`
	CIDetail  string `json:"ci_detail,omitempty"`
	Current   int    `json:"current"` // machines on the target
	Total     int    `json:"total"`
	Failed    string `json:"failed,omitempty"` // the first failed machine
	Banner    string `json:"banner,omitempty"`
	LastError string `json:"last_error,omitempty"`
	// Rolling is what the rollout rolls out; unset before its range is read.
	Rolling  *fleetRollingView  `json:"rolling,omitempty"`
	Machines []fleetMachineView `json:"machines"`
}

// fleetRollingView is the rollout's commit range and what it changes.
type fleetRollingView struct {
	Range   string   `json:"range"`             // "3 commits from 1a2b3c4"
	Summary string   `json:"summary,omitempty"` // an agent's few sentences
	Pending bool     `json:"summarizing,omitempty"`
	Error   string   `json:"summary_error,omitempty"`
	Commits []string `json:"commits,omitempty"` // "1a2b3c4 subject", oldest first
	Files   []string `json:"files,omitempty"`
}

type fleetMachineView struct {
	Name      string `json:"name"`
	State     string `json:"state"` // current, pending, draining, patching, applying, verifying, reindexing N/M, failed, unreachable, skipped
	Applied   string `json:"applied,omitempty"`
	Reachable bool   `json:"reachable"`
	Waited    string `json:"draining_for,omitempty"`
	DrainWhy  string `json:"drain_reason,omitempty"`
	Ansible   string `json:"ansible,omitempty"` // last fleet-ansible verdict
	Error     string `json:"error,omitempty"`
	// Patch is the machine's patch state in a few words, and the patch
	// thresholds it's past (gh-hud#259).
	Patch         string   `json:"patch,omitempty"`
	PatchConcerns []string `json:"patch_concerns,omitempty"`
}

type toolkitRolloutView struct {
	ID       string    `json:"id"`
	Stage    string    `json:"stage"` // proposed, pin, scaffold, track, done, failed, cancelled
	Active   bool      `json:"active"`
	From     string    `json:"from,omitempty"`
	Summary  string    `json:"summary"`
	PinPR    string    `json:"pin_pr,omitempty"`
	PinState string    `json:"pin_state,omitempty"`
	Applied  bool      `json:"applied_here"`
	Targets  []string  `json:"targets_needing_you,omitempty"`
	Error    string    `json:"error,omitempty"`
	Updated  time.Time `json:"updated"`
}

// recentFinished is how many finished toolkit rollouts the view keeps
// besides those still worth a look.
const recentFinished = 3

// rolloutOf is the rollouts' view. Without all, it keeps of the toolkit
// rollouts only those worth a look (toolkitLive) and the newest few
// finished ones: the hub keeps every release it ever rolled out.
func rolloutOf(s hub.Snapshot, all bool) rolloutView {
	v := rolloutView{FetchedAt: s.FetchedAt}
	if s.Fleet == nil {
		v.Off = append(v.Off, "fleet")
	} else {
		v.Fleet = fleetRolloutOf(*s.Fleet)
	}
	if s.Toolkit == nil {
		v.Off = append(v.Off, "toolkit")
	} else {
		finished := 0
		for _, r := range s.Toolkit.Rollouts {
			if !all && !toolkitLive(r) {
				if finished++; finished > recentFinished {
					v.Older++
					continue
				}
			}
			v.Toolkit = append(v.Toolkit, toolkitRolloutOf(r))
		}
	}
	return v
}

func fleetRolloutOf(f fleet.Snapshot) *fleetRolloutView {
	v := &fleetRolloutView{Target: f.TargetShort, CI: string(f.CI), CIDetail: f.CIDetail, Failed: f.Failed,
		Banner: f.Banner, LastError: f.LastError, Total: len(f.Machines), Machines: []fleetMachineView{}}
	if r := f.Rolling; r.Target != "" {
		rv := &fleetRollingView{Range: r.Headline(), Summary: r.Summary, Pending: r.Pending, Error: r.Error, Files: r.Files}
		for _, k := range r.Commits {
			rv.Commits = append(rv.Commits, fleet.ShortSHA(k.SHA)+" "+k.Subject())
		}
		v.Rolling = rv
	}
	for _, m := range f.Machines {
		if m.State == fleet.StateCurrent || m.State == fleet.StateReindexing {
			v.Current++
		}
		mv := fleetMachineView{Name: m.Name, State: m.StateText(), Applied: m.AppliedShort, Reachable: m.Reachable,
			DrainWhy: m.DrainWhy, Ansible: m.Ansible, Error: m.LastErr,
			Patch: m.PatchSummary, PatchConcerns: m.Patch.Concerns}
		if m.Waited > 0 {
			mv.Waited = m.Waited.Round(time.Second).String()
		}
		v.Machines = append(v.Machines, mv)
	}
	switch {
	case f.Failed != "":
		v.State = "failed"
	case f.Paused:
		v.State = "paused"
	case f.Blocked:
		v.State = "blocked"
	case f.Active:
		v.State = "rolling"
	case v.Current < v.Total:
		v.State = "waiting"
	default:
		v.State = "done"
	}
	return v
}

// toolkitLive reports whether a toolkit rollout is worth a look: running,
// proposed, failed, or ended with a target still open or waiting on you.
func toolkitLive(r toolkit.Rollout) bool {
	if r.Stage != toolkit.StageDone && r.Stage != toolkit.StageCancelled {
		return true
	}
	for _, t := range r.Targets {
		if !t.Settled() || t.NeedsYou() != "" {
			return true
		}
	}
	return false
}

func toolkitRolloutOf(r toolkit.Rollout) toolkitRolloutView {
	v := toolkitRolloutView{ID: r.ID, Stage: string(r.Stage), Active: r.Stage.Active(), From: r.From, Summary: r.Summary(),
		PinPR: r.PinPR, PinState: r.PinState, Applied: r.Applied, Error: r.Error, Updated: r.Updated}
	for _, t := range r.Targets {
		if why := t.NeedsYou(); why != "" {
			v.Targets = append(v.Targets, t.Target+": "+why)
		}
	}
	return v
}

func printRollout(w io.Writer, v rolloutView) {
	if f := v.Fleet; f != nil {
		fmt.Fprintf(w, "fleet  %s  %d/%d on %s", f.State, f.Current, f.Total, orDash(f.Target))
		if f.CI != "" {
			fmt.Fprintf(w, "  ci %s", f.CI)
		}
		fmt.Fprintln(w)
		if r := f.Rolling; r != nil {
			fmt.Fprintf(w, "  %s", r.Range)
			switch {
			case r.Summary != "":
				fmt.Fprintf(w, ": %s\n", r.Summary)
			case r.Pending:
				fmt.Fprintln(w, " (summarizing)")
			default:
				fmt.Fprintln(w)
			}
			if r.Summary == "" {
				for _, k := range r.Commits {
					fmt.Fprintf(w, "    %s\n", k)
				}
			}
		}
		if f.Banner != "" {
			fmt.Fprintf(w, "  %s\n", f.Banner)
		}
		tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
		for _, m := range f.Machines {
			note := m.Error
			if note == "" && m.State == string(fleet.StateDraining) {
				note = strings.TrimSpace("draining " + m.Waited)
				if m.DrainWhy != "" {
					note += ": " + m.DrainWhy
				}
			}
			if note == "" && m.Ansible != "" {
				note = "ansible: " + m.Ansible
			}
			if !m.Reachable && m.State != string(fleet.StateUnreachable) {
				note = strings.TrimSpace("unreachable " + note)
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\t%s\n", m.Name, m.State, orDash(m.Applied), firstLine(note))
			if m.Patch != "" || len(m.PatchConcerns) > 0 {
				p := "patch: " + m.Patch
				if len(m.PatchConcerns) > 0 {
					p += " — " + strings.Join(m.PatchConcerns, "; ")
				}
				fmt.Fprintf(tw, "  \t\t\t%s\n", p)
			}
		}
		_ = tw.Flush()
		if f.LastError != "" {
			fmt.Fprintf(w, "  last error: %s\n", firstLine(f.LastError))
		}
	}
	if len(v.Toolkit) > 0 {
		if v.Fleet != nil {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "toolkit (%d)\n", len(v.Toolkit))
		for _, r := range v.Toolkit {
			fmt.Fprintf(w, "  %s  [%s]  %s\n", r.ID, r.Stage, r.Summary)
			for _, t := range r.Targets {
				fmt.Fprintf(w, "      %s\n", t)
			}
		}
	}
	if v.Older > 0 {
		fmt.Fprintf(w, "  … %d older finished (-all shows them)\n", v.Older)
	}
	if len(v.Toolkit) == 0 && v.Older == 0 && !slices.Contains(v.Off, "toolkit") {
		fmt.Fprintln(w, "\nno toolkit rollouts")
	}
	for _, off := range v.Off {
		fmt.Fprintf(w, "the hub runs no %s\n", off)
	}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i] + " …"
	}
	return s
}

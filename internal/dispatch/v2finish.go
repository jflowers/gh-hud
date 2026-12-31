package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// v2 run completion (FR-008): a run counts as finished only when its
// subagents are finished too. An idle pane is not a finish signal — a
// background subagent can outlive it (herdrdev/herdr#4511) — so the
// finisher asks OpenCode's own session state before reaping, and a
// liveness read that cannot be made costs the run only until its
// orphan bound elapses.

const (
	// defaultOrphanBound is the bound a v2 run uses when none is
	// configured (FR-008): 30 minutes.
	defaultOrphanBound = 30 * time.Minute
	// maxOrphanBound caps a configured bound: 24 hours. A value above
	// it refuses the dispatch, so a typo cannot pin a run for days.
	maxOrphanBound = 24 * time.Hour
	// orphanBoundEnv names the bound's configuration (Go duration
	// syntax, e.g. "45m"). Read at dispatch setup, before the run
	// starts.
	orphanBoundEnv = "GH_HUD_DISPATCH_ORPHAN_BOUND"
)

// v2GateSubprocessBound bounds every subprocess call the subagent gate
// makes — the liveness read and the orphan-bound interrupt alike (the
// read must answer, and the interrupt gates the reap: reapGatedRun runs
// it before finishRecord, which is what clears the busy mark, so a hung
// call must not wedge the busy mark and hold the checkout open until
// the hub restarts). A var so tests can shorten it.
var v2GateSubprocessBound = 30 * time.Second

// parseOrphanBound validates an orphan bound value before it reaches a
// run (FR-008): an unset or empty value uses the default, a zero,
// negative or over-cap value refuses naming the value, and an
// unparseable value — non-numeric, or too large for a duration —
// refuses too. The refusal is FR-007-redacted by construction: it names
// only the configured value.
func parseOrphanBound(v string) (time.Duration, error) {
	if strings.TrimSpace(v) == "" {
		return defaultOrphanBound, nil
	}
	b, err := time.ParseDuration(v)
	if err != nil {
		return 0, fmt.Errorf("orphan bound %q: %w", v, err)
	}
	if b <= 0 {
		return 0, fmt.Errorf("orphan bound %q: must be positive", v)
	}
	if b > maxOrphanBound {
		return 0, fmt.Errorf("orphan bound %q: above the %s cap", v, maxOrphanBound)
	}
	return b, nil
}

// orphanBoundFromEnv reads the configured bound. Unset (or empty) uses
// the default; anything invalid refuses the dispatch.
func orphanBoundFromEnv(getenv func(string) string) (time.Duration, error) {
	return parseOrphanBound(getenv(orphanBoundEnv))
}

// orphanBoundForMajor is the bound a dispatch carries into its record
// (FR-008): only v2 reads it — a v1 dispatch's setup is unchanged
// (FR-009) — and an invalid configured value refuses the dispatch naming
// the value, before the run starts. Both runners validate through it;
// herdr dispatches too, whose records now carry it.
func orphanBoundForMajor(major int) (time.Duration, error) {
	if major != 2 {
		return 0, nil
	}
	return orphanBoundFromEnv(os.Getenv)
}

// recMajor is the opencode major a record's run launched as. Records
// that predate the field read as v1: their completion semantics never
// changed (FR-009).
func recMajor(r Record) int {
	if r.Major <= 0 || r.Major > 2 {
		return 1
	}
	return r.Major
}

// orphanBoundOrDefault is the bound a run's subagent gate uses; a
// record without one (v1, or predating the field) uses the default.
func (r Record) orphanBoundOrDefault() time.Duration {
	if r.OrphanBound <= 0 || r.OrphanBound > maxOrphanBound {
		return defaultOrphanBound
	}
	return r.OrphanBound
}

// v2SessionRow is one row of v2's session listing: parentID ties a
// subagent to the run that spawned it.
type v2SessionRow struct {
	ID       string `json:"id"`
	ParentID string `json:"parentID"`
}

// parseV2Sessions decodes a v2 session listing — {"data":[…]} from the
// API object shape, or a bare array — tolerating either so a shape
// change on either side still reads. No listing prints as an empty
// slice, not an error.
func parseV2Sessions(listing string) ([]v2SessionRow, error) {
	trimmed := strings.TrimSpace(listing)
	if trimmed == "" {
		return nil, nil
	}
	var wrapped struct {
		Data []v2SessionRow `json:"data"`
	}
	if err := json.Unmarshal([]byte(trimmed), &wrapped); err == nil && wrapped.Data != nil {
		return wrapped.Data, nil
	}
	var rows []v2SessionRow
	if err := json.Unmarshal([]byte(trimmed), &rows); err != nil {
		return nil, fmt.Errorf("parse sessions: %w", err)
	}
	return rows, nil
}

// v2Descendants lists every session under id, at any depth, from a v2
// session listing: subagents, and their subagents, that a pane's idle
// state says nothing about (#4511).
func v2Descendants(listing, id string) ([]string, error) {
	rows, err := parseV2Sessions(listing)
	if err != nil {
		return nil, err
	}
	children := map[string][]string{}
	for _, r := range rows {
		if r.ParentID != "" {
			children[r.ParentID] = append(children[r.ParentID], r.ID)
		}
	}
	var out []string
	seen := map[string]bool{}
	var walk func(pid string)
	walk = func(pid string) {
		for _, c := range children[pid] {
			if seen[c] {
				continue // a malformed cycle must not spin forever
			}
			seen[c] = true
			out = append(out, c)
			walk(c)
		}
	}
	walk(id)
	return out, nil
}

// v2PromptRow is one prompt row of a session's prompt listing; its
// state says whether that session still has work in flight.
type v2PromptRow struct {
	State string `json:"state"`
}

// v2PromptsActive reports whether a session still has work: any prompt
// in a state that is not a rest point. Rest points are the states the
// v2 server reports as stopped — idle, completed, failed, cancelled,
// error — everything else (running, pending, …) is work in flight. An
// empty or absent listing is a session that never ran or has finished:
// not active. An unparseable listing is an error, never a clean
// "inactive", so the caller holds the run live until its orphan bound
// decides (FR-008, fail-closed).
func v2PromptsActive(promptListing string) (bool, error) {
	trimmed := strings.TrimSpace(promptListing)
	if trimmed == "" {
		return false, nil
	}
	var wrapped struct {
		Data []v2PromptRow `json:"data"`
	}
	var rows []v2PromptRow
	if err := json.Unmarshal([]byte(trimmed), &wrapped); err == nil && wrapped.Data != nil {
		rows = wrapped.Data
	} else if err := json.Unmarshal([]byte(trimmed), &rows); err != nil {
		return false, fmt.Errorf("parse prompts: %w", err)
	}
	for _, p := range rows {
		switch strings.ToLower(p.State) {
		case "", "idle", "completed", "failed", "cancelled", "error":
			continue // at rest
		}
		return true, nil
	}
	return false, nil
}

// subagentsActiveV2 reads subagent liveness from OpenCode's own session
// state (FR-008): the sessions under the run's session id, then each
// descendant's prompt state, through `opencode --standalone api`. The
// flag is measured against the pinned binary: without it the api command
// starts and waits on the shared background service — a lasting side
// effect a dispatch machine must not grow — while --standalone spins an
// ephemeral private server (measured at ~0.3s, nothing left behind), the
// same discipline sessionListOut and v2ExportChildSession follow. An
// unreadable listing is an error — never a clean "inactive" — so a run
// stays live until its orphan bound decides. Session ids are validated
// before they reach a command or an API path (FR-007).
func subagentsActiveV2(ctx context.Context, m Machine, dir, id string) (bool, error) {
	bin := "opencode"
	if m.Local {
		bin = opencodeBinary()
	}
	return v2SessionLiveness(ctx, m.Run, bin, dir, id)
}

// v2SessionLiveness is subagentsActiveV2's core against an injected
// runner, so the gate's contract is testable without a server: list the
// sessions, walk the run's descendants, and report whether any of them
// still has a prompt in flight. Fail-closed: an unreadable listing is
// an error, never a clean "inactive" (FR-008).
func v2SessionLiveness(ctx context.Context, run func(context.Context, string, ...string) (string, error), bin, dir, id string) (bool, error) {
	if err := validateSessionID("session", id); err != nil {
		return false, fmt.Errorf("subagents: %w", err)
	}
	out, err := run(ctx, dir, bin, "--standalone", "api", "GET", "/api/session")
	if err != nil {
		return false, fmt.Errorf("list sessions: %w", err)
	}
	ids, err := v2Descendants(out, id)
	if err != nil {
		return false, fmt.Errorf("list sessions: %w", err)
	}
	for _, sid := range ids {
		if err := validateSessionID("subagent session", sid); err != nil {
			return false, fmt.Errorf("subagents: %w", err)
		}
		out, err := run(ctx, dir, bin, "--standalone", "api", "GET", "/api/session/"+sid+"/prompt")
		if err != nil {
			return false, fmt.Errorf("subagent prompts: %w", err)
		}
		active, err := v2PromptsActive(out)
		if err != nil {
			return false, fmt.Errorf("subagent prompts: %w", err)
		}
		if active {
			return true, nil
		}
	}
	return false, nil
}

// interruptV2Session tells the v2 server to stop a session: the
// cancellation a hung subagent's session gets when its run's orphan
// bound elapses (FR-008). Best effort — the run finishes with its
// primary agent's recorded work whether or not the interrupt lands.
func interruptV2Session(ctx context.Context, m Machine, dir, id string) error {
	bin := "opencode"
	if m.Local {
		bin = opencodeBinary()
	}
	return v2InterruptSession(ctx, m.Run, bin, dir, id)
}

// v2InterruptSession is interruptV2Session's core against an injected
// runner: validate the id (FR-007), then POST the server's interrupt
// endpoint for it. Standalone like the liveness reads, so a hung
// cancellation call needs no background service either.
func v2InterruptSession(ctx context.Context, run func(context.Context, string, ...string) (string, error), bin, dir, id string) error {
	if err := validateSessionID("session", id); err != nil {
		return fmt.Errorf("interrupt subagent: %w", err)
	}
	if _, err := run(ctx, dir, bin, "--standalone", "api", "POST", "/api/session/"+id+"/interrupt"); err != nil {
		return fmt.Errorf("interrupt subagent: %w", err)
	}
	return nil
}

// gateSubagents holds a v2 run open while any subagent session under it
// may still be working (FR-008, herdrdev/herdr#4511): an idle pane is
// not a finish signal. Called from observeAgents with mu held; it
// returns true when the run must stay live. The liveness read is I/O,
// so it runs off the lock and reports back under it — every state
// change (the reap decision, the busy marks, the bound's clock) happens
// under the same lock as the reap, so a pane that closes between the
// liveness read and the reap is finished as a terminal outcome, never
// as an orphan-bound expiry.
//
// The clock (subagentSince) runs only while liveness is unreadable: a
// reporting subagent — healthy or not — resets it on every successful
// read, so the bound never cuts short work that is still answering.
// signalGate broadcasts that a gate or finish state change happened: a
// liveness read settled, or a gated run's finisher completed. Tests
// synchronize on the channel (check-then-select) instead of polling
// with sleeps. The send never blocks — the channel is buffered to one,
// and a dropped extra signal is harmless because the waiter re-checks
// state before waiting again. Nil-safe for Dispatchers built outside
// New: the signal is a synchronization convenience, never a correctness
// path.
func (d *Dispatcher) signalGate() {
	if d.gateSignal == nil {
		return
	}
	select {
	case d.gateSignal <- struct{}{}:
	default:
	}
}

func (d *Dispatcher) gateSubagents(r Record, k string, closePane bool) bool {
	if recMajor(r) < 2 || d.subagentsActive == nil {
		return false // v1 keeps its pane-idle completion (FR-009)
	}
	if d.subagentBusy[k] {
		return true // a read is in flight; the next snapshot decides
	}
	if d.subagentSince == nil {
		d.subagentSince = map[string]time.Time{}
		d.subagentBusy = map[string]bool{}
	}
	if _, ok := d.subagentSince[k]; !ok {
		d.subagentSince[k] = time.Now()
	}
	orphaned := time.Since(d.subagentSince[k]) >= r.orphanBoundOrDefault()
	d.subagentBusy[k] = true
	go d.gateSubagentRead(r, k, closePane, orphaned)
	return true
}

// clearSubagentGate deletes a run's subagent-gate state, the same
// delete-on-finish discipline tuiBusy has at the same sites: a run
// finished or cancelled by a path the gate never sees — the TUI
// finisher, the re-read applier, uncancel — must not leak its busy
// mark or its orphan clock, or a hub that runs all day accumulates one
// key per dispatch (round-10). delete on a nil map is a no-op, so a
// zero-value Dispatcher is safe. d.mu must be held.
func (d *Dispatcher) clearSubagentGate(k string) {
	delete(d.subagentBusy, k)
	delete(d.subagentSince, k)
}

// gateSubagentRead is the liveness read gateSubagents defers to: it runs
// off the lock, then applies the outcome under it — every state change
// (the reap decision, the busy marks, the bound's clock) happens under
// the same lock as the reap, so a pane that closes between the liveness
// read and the reap is finished as a terminal outcome, never as an
// orphan-bound expiry. A session lookup that cannot be read is
// unreadable like a liveness read that cannot (FR-008): it holds the
// run to its bound, and only a lookup that reads clean and finds
// nothing is a genuine no-session terminal.
//
// The clock (subagentSince) runs only while liveness is unreadable: a
// reporting subagent — healthy or not — resets it on every successful
// read, so the bound never cuts short work that is still answering.
//
// Every non-terminal outcome is logged (constitution III: a wait is
// visible with its reason) — a hold with working subagents, a failed
// read held to the bound, the bound's expiry, and a failed interrupt —
// so an operator watching a held run can tell the gate from a stuck
// pane. The lines carry the run key, the step, and the read's error;
// the refusal path stays FR-007-redacted separately.
func (d *Dispatcher) gateSubagentRead(r Record, k string, closePane, orphaned bool) {
	ctx, cancel := context.WithTimeout(d.bgCtx(), v2GateSubprocessBound)
	defer cancel()
	m := d.machineFor(r.Machine)
	id := r.SessionID
	lookupMiss := ""
	if id == "" {
		id, lookupMiss, _ = d.sessionIDFor(ctx, m, r, r.Agent != "")
	}
	var active bool
	var err error
	if id != "" {
		active, err = d.subagentsActive(ctx, m, r.Dir, id)
	} else if lookupMiss != "" {
		// The session listing could not be read: unreadable, not
		// absent (FR-008). finishRecord records the same miss as a
		// fail-closed outcome; the gate must not reap early on the
		// very leg the orphan bound exists to absorb — only a lookup
		// that reads clean and finds nothing is a genuine no-session.
		err = fmt.Errorf("resolve session: %s", lookupMiss)
	}
	terminal := (id == "" && lookupMiss == "") || (err == nil && !active)
	d.mu.Lock()
	defer d.mu.Unlock()
	// Delete, not flip-to-false: a flipped key stays in the map
	// forever, and a hub that runs all day accumulates one entry per
	// dispatch (round-10). The orphan clock below is deleted only on
	// the three settled outcomes — in the unreadable case it must keep
	// running, which is the bound's whole point.
	delete(d.subagentBusy, k)
	switch {
	case terminal:
		// Subagents finished (or there is no session to gate on): the
		// run can be reaped. The reap itself reads the pane fresh and
		// records a terminal outcome.
		delete(d.subagentSince, k)
		d.reapGatedRun(r, k, closePane, nil)
	case err == nil:
		// A reporting subagent: healthy, so the clock resets. The hold
		// is logged so the gate is visible as the reason the run is
		// still live (constitution III).
		delete(d.subagentSince, k)
		d.logger()("dispatch: v2 subagent gate holding %s: a subagent session is still working", k)
	case orphaned:
		// The bound elapsed on unreadable liveness: the subagent is
		// orphaned-terminal. Cancellation is propagated (best effort)
		// and the reap keeps the primary agent's recorded work (FR-008).
		delete(d.subagentSince, k)
		d.logger()("dispatch: v2 subagent gate: %s orphan bound elapsed; interrupting the subagent session and reaping", k)
		d.reapGatedRun(r, k, closePane, func() {
			if d.interruptV2 != nil && id != "" {
				// Bounded by the gate's subprocess bound: the interrupt
				// gates this reap — finishRecord, which clears the busy
				// mark, runs only after it returns — so a hung
				// cancellation call must not wedge the busy mark and
				// hold the checkout open until the hub restarts.
				ictx, icancel := context.WithTimeout(d.bgCtx(), v2GateSubprocessBound)
				defer icancel()
				if ierr := d.interruptV2(ictx, m, r.Dir, id); ierr != nil {
					d.logger()("dispatch: v2 subagent gate: %s subagent interrupt failed: %v", k, ierr)
				}
			}
		})
	default:
		// Unreadable, within the bound: stay live. The clock keeps
		// running from the first unreadable sighting, and the hold is
		// logged with its reason and its deadline.
		d.logger()("dispatch: v2 subagent gate holding %s: liveness read failed: %v; holding until the orphan bound (%s) elapses", k, err, r.orphanBoundOrDefault())
	}
	d.signalGate()
}

// reapGatedRun finishes a gated run exactly once, guarded by tuiBusy so
// observeAgents and resolveTUISession never finish the same record
// twice. d.mu must be held. interrupt, when non-nil, runs inside the
// reap goroutine before the finish, bounded by v2GateSubprocessBound —
// the interrupt delays the reap by at most that bound instead of
// wedging the busy mark until the hub restarts.
func (d *Dispatcher) reapGatedRun(r Record, k string, closePane bool, interrupt func()) {
	if d.tuiBusy[k] {
		return
	}
	d.tuiBusy[k] = true
	go func() {
		if interrupt != nil {
			interrupt()
		}
		d.finishRecord(r, nil, closePane)
		d.signalGate()
	}()
}

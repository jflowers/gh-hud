package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/jflowers/gh-hud/internal/atomicfile"
)

// Delegation state: the durable half of delegation (issue #1035,
// specs/259-delegate-decisions-by-kind) — the per-repo daily counters,
// the per-case last-applied stamps, the open objection windows and the
// pause flag, all kept in the hub's state directory so a restart loses
// none of them (FR-023, SC-012). The guard logic that decides with this
// state lives in delegation.go; this file owns its shape on disk. Every
// rewrite goes through atomicfile — temp file then rename, mode 0600 —
// under the dispatch mutex, so a crash never leaves a torn file behind,
// and a restart never clears a pause: pause holds until the owner
// explicitly resumes.

// The storage layout FR-023 gives delegation state: four files in the
// hub's state directory, one per kind of state, each rewritten whole
// through atomicfile.Write under d.mu when the hub owns dispatch.
// Splitting them from cases.json and decisions.json keeps the 258
// decision log append-only and lets each guard reload only its own
// ledger — and keeps each file's name stable, because renaming one
// would orphan every operator's existing state on upgrade (SC-012).
const (
	// delegationCountersName holds map[repo]DailyCounter — the applies
	// each repo has already spent on the current local day, the ledger
	// the five-per-day cap reads (FR-015, FR-017).
	delegationCountersName = "delegation_counters.json"

	// delegationCasesName holds map[caseID]Fingerprint — the facts each
	// case last applied under, so the same facts cannot apply twice
	// until they change (FR-016, FR-018).
	delegationCasesName = "delegation_cases.json"

	// delegationPauseName holds {paused, at} — the emergency brake and
	// the moment it was pulled; a restart must not clear it (FR-019,
	// FR-020).
	delegationPauseName = "delegation_pause.json"

	// delegationWindowsName holds []ObjectionWindow — every open hold a
	// delegated epic_plan waits behind before it may apply
	// (FR-010..013).
	delegationWindowsName = "delegation_windows.json"
)

// delegationCountersPath is where the daily-cap ledger lives:
// stateDir/delegation_counters.json. Like every path helper in this
// file it is a pure join of the state dir and the constant — the dir
// arrives as an argument, not off the Dispatcher, so a test can ask
// where the file is without building one — and it never creates the
// file: that is the first write's job, through atomicfile under d.mu
// (FR-023).
func delegationCountersPath(stateDir string) string {
	return filepath.Join(stateDir, delegationCountersName)
}

// delegationCasesPath is where the per-case last-applied facts live:
// stateDir/delegation_cases.json.
func delegationCasesPath(stateDir string) string {
	return filepath.Join(stateDir, delegationCasesName)
}

// delegationPausePath is where the emergency brake lives:
// stateDir/delegation_pause.json.
func delegationPausePath(stateDir string) string {
	return filepath.Join(stateDir, delegationPauseName)
}

// delegationWindowsPath is where the open objection windows live:
// stateDir/delegation_windows.json.
func delegationWindowsPath(stateDir string) string {
	return filepath.Join(stateDir, delegationWindowsName)
}

// ---------------------------------------------------------------------------
// the ledgers behind the caps
//

// delegationZone is the zone the delegation day key counts in: the zone
// windowZone resolves (objection_window.go) — the owner's local zone,
// with R-07's UTC fallback shared with the window count — dropping the
// fallback flag: only a window records the zone it counted in
// (ObjectionWindow.tzFallbackUTC); the day key keeps none of its own.
func (d *Dispatcher) delegationZone() *time.Location {
	loc, _ := d.windowZone()
	return loc
}

// loadDelegationStateLocked is the boot pass over the delegated state:
// the daily counters, the per-case stamps, the pause flag and the objection
// windows a restart must not lose (FR-023, SC-012) come back before any pass
// can act, so a hub that restarts mid-day keeps spending the same daily
// budget, a case whose facts already applied once cannot apply again, a hub
// that stopped paused starts paused — a restart never clears the brake
// (FR-019, spec Assumptions) — and a window that was open when the hub
// stopped is open when it starts — its count continues from OpenedAt against
// the Clock, and its exits answer exactly as they did. A file that isn't
// there is a first run — the state starts empty — and one that doesn't parse
// keeps the hub running on fresh in-memory state with the warning saying so:
// a torn file must not block the hub's whole auto pass, and the loss is
// bounded — the caps enforce from Phase 6, the day rolls over, and a lost
// window fails closed, its plan waiting for the owner (the decision log's
// skip-corrupt-visible stance). The pause file takes the one stance the
// ledgers don't, because its loss is the one loss nothing bounds: a pause
// that cannot be read, or that doesn't plainly say paused:false, holds the
// brake rather than lifting it — an unreadable pause read as clear is a
// restart clearing the brake, exactly what the emergency brake exists to
// prevent — until the owner's explicit resume (FR-021) rewrites the record.
// Loading only reads, so a follower runs it too; New is the only caller,
// before the dispatcher is shared.
func (d *Dispatcher) loadDelegationStateLocked() {
	if data, err := os.ReadFile(delegationCountersPath(d.o().StateDir)); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.logger()("dispatch: %s couldn't be read, so the daily cap counts from zero: %v", delegationCountersName, err)
		}
	} else {
		var counters map[string]DailyCounter
		if err := json.Unmarshal(data, &counters); err != nil {
			d.logger()("dispatch: %s doesn't parse, so the daily cap counts from zero: %v", delegationCountersName, err)
		} else {
			d.delegation.daily = counters
		}
	}
	if data, err := os.ReadFile(delegationCasesPath(d.o().StateDir)); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.logger()("dispatch: %s couldn't be read, so every case may apply once more: %v", delegationCasesName, err)
		}
	} else {
		var stamps map[string]Fingerprint
		if err := json.Unmarshal(data, &stamps); err != nil {
			d.logger()("dispatch: %s doesn't parse, so every case may apply once more: %v", delegationCasesName, err)
		} else {
			d.delegation.stamps = stamps
		}
	}
	if data, err := os.ReadFile(delegationPausePath(d.o().StateDir)); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.delegation.paused = true
			d.logger()("dispatch: %s couldn't be read, so delegation stays paused: %v", delegationPauseName, err)
		}
	} else if pause, err := parseDelegationPause(data); err != nil {
		d.delegation.paused = true
		d.logger()("dispatch: %s doesn't parse, so delegation stays paused until the owner resumes: %v", delegationPauseName, err)
	} else {
		d.delegation.paused = pause.Paused
		d.delegation.pausedAt = pause.At
	}
	if data, err := os.ReadFile(delegationWindowsPath(d.o().StateDir)); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			d.logger()("dispatch: %s couldn't be read, so the objection windows start from none: %v", delegationWindowsName, err)
		}
	} else {
		var windows []ObjectionWindow
		if err := json.Unmarshal(data, &windows); err != nil {
			d.logger()("dispatch: %s doesn't parse, so the objection windows start from none: %v", delegationWindowsName, err)
		} else {
			d.delegation.windows = windows
		}
	}
}

// ---------------------------------------------------------------------------
// the emergency brake's durable half (FR-019, FR-023, SC-012)
//

// delegationPauseRecord is delegation_pause.json's whole shape (data-model.md
// Storage Layout, FR-023): {paused, at} — the emergency brake and the moment
// it was pulled. Paused is ApplyGuard's flag (FR-019, FR-020): while true
// every delegated kind behaves as non-delegated, and only the owner's
// explicit resume (FR-021) — which writes this same record with
// paused:false — lifts it. At is when the brake was pulled, read off the
// injected Clock (constitution VI) and kept through a restart, so the record
// a hub boots from is the record the pull wrote (SC-012). The field names are
// the durable contract: an operator reading the file, or a later hub loading
// it, sees exactly the words the data model fixed.
type delegationPauseRecord struct {
	// Paused is the ApplyGuard's emergency brake: true while every
	// delegated kind must behave as non-delegated (FR-019).
	Paused bool `json:"paused"`
	// At is when the brake was pulled — or, once resume writes it, when it
	// was lifted — stamped off the injected Clock.
	At time.Time `json:"at"`
}

// parseDelegationPause reads the brake's record with the strictness its
// fail-closed stance needs: the load holds the brake on anything it cannot
// read (FR-019, spec Assumptions), so the parse must refuse a record that
// never says paused at all — {} or an at with no paused beside it — rather
// than letting the field's zero value read as an unpaused hub. A record that
// names paused plainly and parses whole is the record: the flag governs, and
// anything else — a name it lacks, bytes that don't parse, an at that
// doesn't — is a held brake, never a lifted one. Pure on purpose: the
// discipline is what the table test pins, and the load seam stays a
// read-and-assign like its siblings.
func parseDelegationPause(data []byte) (delegationPauseRecord, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return delegationPauseRecord{}, fmt.Errorf("the record doesn't parse: %w", err)
	}
	if _, ok := raw["paused"]; !ok {
		return delegationPauseRecord{}, errors.New("the record doesn't say paused")
	}
	var pause delegationPauseRecord
	if err := json.Unmarshal(data, &pause); err != nil {
		return delegationPauseRecord{}, fmt.Errorf("the record doesn't parse: %w", err)
	}
	return pause, nil
}

// PauseDelegation is FR-019's emergency brake: the owner act that stops all
// delegation at once. The flag it sets makes every delegated kind behave as
// non-delegated — delegatedPauseRefusal (delegation.go) refuses every
// delegated apply before any other guard leg runs, so council agreement
// applies nothing (FR-020) and every case waits for the owner — and it is
// durable: written whole to delegation_pause.json as {paused: true, at: the
// moment the brake was pulled, read off the injected Clock (constitution
// VI)} through atomicfile — temp file then rename, mode 0600 — under d.mu
// (FR-023), and loaded back at New (loadDelegationStateLocked), so a restart
// never clears it: only the owner's explicit resume (FR-021) lifts a brake a
// pull set (spec Assumptions). Pulling an already-paused delegation re-pulls
// the brake — the flag stays true and at moves to the newest pull, the same
// record a fresh pull writes. The flag is set before the write and never
// undone by its failure — the brake must hold for the running hub whatever
// the disk did — so the returned error frames the persist's failure, its
// cause kept: it says the brake holds in this hub and a restart loses it,
// not that the pause failed. A follower answers errFollower and writes
// nothing: its process cannot apply a delegation, and a file it wrote would
// be one the owner overwrites. The supervisor pause command reaches this
// through the hub.
func (d *Dispatcher) PauseDelegation() error {
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.delegation.paused = true
	d.delegation.pausedAt = d.windowClock().Now()
	if err := d.saveDelegationPauseLocked(); err != nil {
		return fmt.Errorf("the brake holds in this hub; a restart loses it: %w", err)
	}
	return nil
}

// ResumeDelegation is FR-021's lift of the emergency brake: the owner act
// that ends the pause PauseDelegation set — the only thing that does. The
// flag it clears restores nothing by name: IsDelegable is pause-blind and
// reads the live config, so a resume re-enables exactly the kinds currently
// listed in delegate (FR-021) — a kind removed from the list while paused
// stays off, and one added comes on, without the resume knowing either.
// The lift is durable through the same record the pull wrote —
// {paused: false, at: the moment of the lift, read off the injected Clock}
// whole through atomicfile under d.mu (FR-023) — and loaded back at New
// (loadDelegationStateLocked), so the restart that must not clear a pause
// (FR-019) must not lose a resume either: a hub that stopped resumed
// starts resumed. At is also the lift instant syncWindowFreezeLocked reads
// to thaw a frozen window (FR-020): the window's count resumes from the
// lift, not from the instant it froze. Resuming an already-running
// delegation re-lifts the brake's absence — the flag stays false and at
// moves to the newest lift, the same record a fresh resume writes. The
// flag is cleared before the write and never re-set by its failure — the
// running hub runs resumed whatever the disk did — so the returned error
// frames the persist's failure, its cause kept: it says delegation runs
// in this hub and a restart boots it paused again, not that the resume
// failed. A follower answers errFollower and writes nothing: its process
// cannot resume a delegation it cannot apply, and a file it wrote would
// be one the owner overwrites. The supervisor resume command reaches this
// through the hub.
func (d *Dispatcher) ResumeDelegation() error {
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.delegation.paused = false
	d.delegation.pausedAt = d.windowClock().Now()
	if err := d.saveDelegationPauseLocked(); err != nil {
		return fmt.Errorf("delegation runs in this hub; a restart boots it paused again: %w", err)
	}
	return nil
}

// recordDelegatedApplyLocked is the persist half of every delegated
// apply (T023, 259-US2): the repo's DailyCounter ticks and the case's
// last-applied Fingerprint is stamped — in memory under d.mu, the same
// lock the apply settled under, and whole through atomicfile so a crash
// lands either file or neither (FR-023, SC-012). A new local day starts
// the count at one again (FR-017); the stamp is the facts' fingerprint
// — the one identity both the re-check and the caps compare
// (FR-016) — folded by CaseFacts.fingerprint itself, never re-derived
// here, so the file and the guard cannot drift apart. The daily cap
// reads the counter through delegatedDailyCapRefusal (FR-015); the
// once-per-case cap reads the stamps through delegatedCaseCapRefusal
// (FR-016, FR-018). This records what they enforce against. A follower
// returns nil without writing
// (coord.go): its tick never reaches a file the owner would overwrite.
// The returned error is the persist alone, its cause kept: the apply
// already happened, so the caller logs the warning and the in-memory
// ledgers still bound the running hub (SC-012) — only the restart
// loses what the file never got. Caller holds d.mu.
func (d *Dispatcher) recordDelegatedApplyLocked(repo, caseID string, facts CaseFacts, now time.Time) error {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return nil
	}
	day := delegationDayKey(now, d.delegationZone())
	if d.delegation.daily == nil {
		d.delegation.daily = map[string]DailyCounter{}
	}
	counter := d.delegation.daily[repo]
	if counter.Day != day {
		// A day the counter isn't counting for — yesterday's, or a
		// first apply with no counter yet — starts the count at zero
		// again (FR-017); the tick below makes it one.
		counter = DailyCounter{Day: day}
	}
	counter.Count++
	d.delegation.daily[repo] = counter
	if d.delegation.stamps == nil {
		d.delegation.stamps = map[string]Fingerprint{}
	}
	d.delegation.stamps[caseID] = facts.fingerprint()
	return errors.Join(
		d.saveDelegationCountersLocked(),
		d.saveDelegationStampsLocked(),
	)
}

// saveDelegationCountersLocked rewrites the daily-cap ledger whole
// through atomicfile — temp file then rename, mode 0600 (FR-023). The
// write's failure is the returned error's cause, named after the file,
// never swallowed the way writeAtomic swallows: this is a new
// state-file call site, and an operator must learn why a restart would
// lose the count (SC-012). Caller holds d.mu.
func (d *Dispatcher) saveDelegationCountersLocked() error {
	data, err := json.MarshalIndent(d.delegation.daily, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", delegationCountersName, err)
	}
	if err := atomicfile.Write(delegationCountersPath(d.o().StateDir), data); err != nil {
		return fmt.Errorf("write %s: %w", delegationCountersName, err)
	}
	return nil
}

// saveDelegationStampsLocked rewrites the per-case last-applied ledger
// whole through atomicfile (FR-023), cause preserved like the counters
// above. Caller holds d.mu.
func (d *Dispatcher) saveDelegationStampsLocked() error {
	data, err := json.MarshalIndent(d.delegation.stamps, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", delegationCasesName, err)
	}
	if err := atomicfile.Write(delegationCasesPath(d.o().StateDir), data); err != nil {
		return fmt.Errorf("write %s: %w", delegationCasesName, err)
	}
	return nil
}

// saveDelegationPauseLocked rewrites the brake's record whole through
// atomicfile — temp file then rename, mode 0600 (FR-023) — cause preserved
// like the ledgers above. The caller never undoes the flag on failure: the
// returned error reports the file alone, and the brake the memory holds
// governs the running hub until a restart loses what the file never got
// (SC-012). What still holds in the running hub — the half an operator
// reading the error needs — is the acts' own framing, and the pull and the
// lift say different things about live state, so each wraps this error at
// its return rather than the seam saying it for both. Caller holds d.mu.
func (d *Dispatcher) saveDelegationPauseLocked() error {
	rec := delegationPauseRecord{Paused: d.delegation.paused, At: d.delegation.pausedAt}
	data, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", delegationPauseName, err)
	}
	if err := atomicfile.Write(delegationPausePath(d.o().StateDir), data); err != nil {
		return fmt.Errorf("write %s: %w", delegationPauseName, err)
	}
	return nil
}

// saveDelegationWindowsLocked rewrites the window registry whole through
// atomicfile (FR-023), cause preserved like the ledgers above. Caller
// holds d.mu.
func (d *Dispatcher) saveDelegationWindowsLocked() error {
	data, err := json.MarshalIndent(d.delegation.windows, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal %s: %w", delegationWindowsName, err)
	}
	if err := atomicfile.Write(delegationWindowsPath(d.o().StateDir), data); err != nil {
		return fmt.Errorf("write %s: %w", delegationWindowsName, err)
	}
	return nil
}

// persistObjectionWindowsLocked is the windows' persist half of FR-023
// (T032): every way the registry can move — a window opening, the
// owner's approve or object, a tick's elapse — rewrites
// delegation_windows.json whole through atomicfile, under the same d.mu
// the mutation took, so a restart loses none of them (SC-012). The
// ownership guard is the record's (recordDelegatedApplyLocked): only
// the gh-hud holding the dispatch lock writes, so a follower — and a
// hand-built test dispatcher, which holds no lock — returns without
// touching a file the owner would overwrite. A failed write is a
// warning naming the file with its cause, never an undo: the mutation
// already happened, the in-memory registry still governs the running
// hub, and only the restart loses what the file never got — the same
// stance a failed settlement append takes
// (recordWindowSettlementLocked), because an error returned here would
// tell the owner an acted-on window failed. Caller holds d.mu.
func (d *Dispatcher) persistObjectionWindowsLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return // a follower never writes the owner's state
	}
	if err := d.saveDelegationWindowsLocked(); err != nil {
		d.logger()("dispatch: the objection windows didn't reach %s: %v; this hub's registry still governs, and only a restart loses what the file never got", delegationWindowsName, err)
	}
}

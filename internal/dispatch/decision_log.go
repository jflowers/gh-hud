package dispatch

// The durable decision log (issue #1032, specs/258-durable-decision-log):
// the settled history that survives case close, fact changes and restarts.
// cases.json holds what is open now and decisions.json what is applied now;
// decisions-log.jsonl holds what was settled — one immutable entry per
// settlement, kept for the 180-day retention window and never touched by
// pruneDecisions or superviseRuns (FR-001). A reopened case settles into a
// new entry; the old one keeps what it recorded.
//
// This file holds the entry's shape, how one is minted, the bounds
// every entry must pass before it reaches the file, the sanitizer that
// keeps the untrusted text an entry may carry safe to keep (FR-010),
// the storage anchor —
// the log's name, its place in the state dir, the permission it is
// created with — the settlement capture — the hook that assembles an
// entry from what one settlement knows, who settled and how and what
// was applied, and lands it through the append (FR-007) — and the
// three paths that move entries through it: the
// write path — the append that settles an entry into the file, stamped
// with the settlement moment and guarded so a backward clock never
// inverts the log's order; the tail repair that trims a torn line
// before the next settlement can fuse with it; the retry that carries a
// settlement whose write failed transiently to the pass that lands it;
// and the atomic rewrite that compacts the log —
// the observe path — the refresh hook that fills an entry's outcome in
// from the base evidence the fetch already holds, never guessing what
// it cannot see (FR-008) — and the read path — the bounded scan that
// brings the log back, skipping
// the corrupt lines a crash or a bad hand-edit leaves behind (FR-015),
// and the list the scan serves: one Filter answered newest first,
// inside the 180-day window on decided_at, every term conjunctive
// (FR-009, FR-011). The bounds live here so every writer and reader
// shares one gate, and the sanitizer beside them — control characters
// out, tokens redacted, then the clip — so no writer invents its own.

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jflowers/gh-hud/internal/atomicfile"
	"github.com/jflowers/gh-hud/internal/model"
)

// The log's storage anchor: its file name, its place in the state dir,
// and the permission it is created with. Every path that touches the
// log — the append that settles an entry, the rewrites that update or
// compact it, the read that lists it — builds on these instead of
// spelling them out, so the file every path opens is the same one,
// created the same way (FR-013).
const (
	// decisionsLogName is the log's file name in the state dir, in the
	// per-file naming convention casesName and decisionsName set. The
	// name is research.md Decision 1's: JSON Lines — one entry per
	// line, newest last on disk — additive beside the live state
	// files, where a crash can truncate the line it was writing and
	// nothing before it, which a single-json-array file rewritten on
	// every append cannot promise.
	decisionsLogName = "decisions-log.jsonl"

	// decisionsLogMode is the permission the log is created with:
	// FR-013's 0600, reused from atomicfile.Mode — the exported
	// constant the state dir's atomic writes already take — rather
	// than re-declared here, so the log can never drift from the
	// discipline every other state file follows. The append that
	// creates the file opens it with this; every rewrite goes through
	// atomicfile.Write, which writes its temp file with the same
	// constant.
	decisionsLogMode = atomicfile.Mode
)

// decisionsLogPath is where a hub's durable decision log lives:
// stateDir/decisions-log.jsonl (FR-013), beside cases.json,
// decisions.json and state.json in the state dir the dispatcher
// already owns. The state dir arrives as an argument, not off the
// Dispatcher, so the helper is a pure join — a test can ask where the
// file is without building a dispatcher first. It never creates the
// file: that is the first append's job, in decisionsLogMode.
func decisionsLogPath(stateDir string) string {
	return filepath.Join(stateDir, decisionsLogName)
}

// errBadDecisionLogEntry marks an entry that fails the bounds
// data-model.md fixes for it. The log is append-only and outlives the
// case it records, so a malformed entry is refused before it reaches the
// file: nothing that runs later — not a prune, not a compaction — would
// be able to remove it.
var errBadDecisionLogEntry = errors.New("invalid decision log entry")

// DecisionLogEntry is the immutable record of one settled case. Its
// identity fields name the case; Facts holds what the case looked like
// at the moment it was settled, so later fact changes leave the entry
// alone (FR-002). ID is a fresh uuid v4 minted at settlement: the
// proposal id is a hash that isn't stable across restarts, so it can't
// identify an entry, and a reopened case links its settlements by
// CaseID, never by reusing an id.
type DecisionLogEntry struct {
	// ID uniquely identifies this entry: a uuid v4 minted at settlement.
	ID string `json:"id"`
	// CaseID is exactly Case.ID — kind|repo|check — of the settled case.
	CaseID string `json:"case_id"`
	// Kind, Repo and Check copy the case's identity so the log can be
	// filtered by repo or check without parsing CaseID apart.
	Kind  CaseKind `json:"kind"`
	Repo  string   `json:"repo"`
	Check string   `json:"check"`
	// Facts is the case as observed at decision time (FR-002): its PRs,
	// whether the failure sat on base, base's commit, and the stamp a
	// review_reply case was decided under. The PRs slice is a private
	// copy; later case updates can't reach into a settled entry.
	Facts CaseFacts `json:"facts"`
	// Brief is the supervisor's case summary at settlement — what a
	// human reading the log later reads first. It is built from GitHub
	// text, so it is untrusted: clipped to maxBriefText runes and run
	// through the entry's sanitizer before it reaches the file (FR-010).
	Brief string `json:"brief,omitempty"`
	// Proposal is the proposal as the supervisor emitted it, frozen
	// into the settled entry (FR-003) and sanitized with the rest of
	// the entry's text before it reaches the file (FR-010). Nil is the
	// entry that settled without a proposal to record.
	Proposal *ProposalSnapshot `json:"proposal,omitempty"`
	// Opinions are the council's judgments on the case, each frozen as
	// emitted (FR-003) and sanitized with the rest of the entry's text
	// before it reaches the file (FR-010). Empty is the entry that
	// recorded none.
	Opinions []Opinion `json:"opinions,omitempty"`
	// SettledBy records who settled the case — owner, council or rule
	// (FR-004) — the value the filter's settled_by term selects on.
	// Nothing fills it in but the settlement capture at the moment the
	// case settles; empty is an entry that settled without one recorded,
	// which no settled-by filter matches. validate holds the value set
	// for what is present, so a hand-edited line carrying a settler the
	// set doesn't know reads as corrupt, never as history.
	SettledBy string `json:"settled_by,omitempty"`
	// Settlement is how the case settled — approved, rejected,
	// different_choice or applied (FR-004, FR-007) — the owner's
	// verdict on the proposal, or the applied that settled the case
	// without asking for one. Nothing fills it in but the settlement
	// capture at the moment the case settles; empty is an entry that
	// settled without a verdict recorded. validate holds the value set
	// for what is present, so a hand-edited line carrying a settlement
	// the set doesn't know reads as corrupt, never as history.
	Settlement string `json:"settlement,omitempty"`
	// Applied is the Decision that was applied, when one was (FR-005):
	// what an approval accepted, what a different choice chose, or what
	// a rule or the council applied outright. Nil is the explicit
	// record that nothing was — a rejected proposal, which the gate
	// holds nil (US2 AC2); a different_choice never carries nil, its
	// settlement naming the different decision the owner put in force,
	// so the gate requires it present (US2 AC3). The copy the entry
	// holds is its own (cloneDecision): the
	// live decision keeps moving after the settlement, and a settled
	// entry must not alias it. Its text — the summary and the options —
	// is untrusted, built from GitHub text the way the brief is, so it
	// is sanitized with the rest of the entry's text before it reaches
	// the file (FR-010).
	Applied *Decision `json:"applied,omitempty"`
	// RunIDs link the runs behind the decision by id only (FR-006):
	// everything a run's Record carries — Epic, Pipeline, PipelineReason,
	// Prompt, PieceVerdict — stays on the run, and a reader joins these ids
	// against Snapshot.runs when it wants the rest (data-model RunLink).
	// Each id must be ID-like — present and free of whitespace, the
	// shape runID mints — and is never existence-checked at write time:
	// a run's retention is independent of the decision's, so a link
	// whose run has expired is still a valid link, rendered as expired
	// rather than refused (spec edge case). Empty is the entry settled
	// without runs to name.
	RunIDs []string `json:"run_ids,omitempty"`
	// DecidedAt is the settlement moment, and the retention authority:
	// the 180-day window (FR-009) and every since/until bound (FR-011)
	// measure it, never ObservedAt (spec Assumptions). data-model.md
	// fixes its form — RFC3339Nano, UTC — so the mint stamps
	// time.Now().UTC(), validate refuses a stamp that isn't UTC or
	// wouldn't survive that form, and the append path guards it
	// monotonically (monotonicDecidedAt) so a settlement never sorts
	// before the history it extends, whatever the clock did.
	DecidedAt time.Time `json:"decided_at"`
	// Outcome is what came of the decision, and it is never guessed
	// (FR-008): absent — the empty string, omitted from the line — or
	// OutcomeUnknown until gh-hud observes one (OutcomeCheckPassed when
	// the base check passes), with the set open to future observed
	// reasons. Absent and unknown mean the same thing; nothing but the
	// outcome observation hook fills this in.
	Outcome string `json:"outcome,omitempty"`
	// ObservedAt is when the outcome became visible. It stays nil —
	// omitted from the line — while the outcome is unknown, a pairing
	// validate holds: an observation time without an observed outcome
	// would be a fabricated observation, the thing FR-008 forbids.
	ObservedAt *time.Time `json:"observed_at,omitempty"`
}

// newDecisionLogEntry mints the entry for a case at the moment it
// settles: a fresh id, the case's identity, its facts as they stand —
// settlement is the "observed at decision time" of data-model.md — and
// the settlement moment itself, DecidedAt, stamped time.Now().UTC() in
// the RFC3339Nano UTC form data-model.md fixes (the .UTC() also drops
// the clock's monotonic reading, so the stamp is the wall moment the
// line on disk will carry). Nothing is observed at settlement, so
// Outcome and ObservedAt start absent — an outcome is never guessed
// (FR-008). The entry is not validated here; validate is the gate the
// write path runs, after the settlement capture has filled in the
// verdict and everything else the settlement knows.
func newDecisionLogEntry(c Case) DecisionLogEntry {
	facts := c.CaseFacts
	// The entry must not alias the live case's PRs: cases keep moving
	// after a settlement, and the entry is immutable from here on
	// (sharedFacts clones for the same reason).
	facts.PRs = slices.Clone(facts.PRs)
	return DecisionLogEntry{
		ID:        uuid.NewString(),
		CaseID:    c.ID,
		Kind:      c.Kind,
		Repo:      c.Repo,
		Check:     c.Check,
		Facts:     facts,
		DecidedAt: time.Now().UTC(),
	}
}

// validate holds the bounds data-model.md fixes for an entry: its
// identity, mirroring the ExecuteCaseAction contract, and its moment
// and outcome. The id must be present (it is minted, never
// caller-supplied), kind, repo and check must each be there — they are
// what filters match on — and the case id must both pass the bounds
// every surface shares (CheckCaseID: non-empty, at most maxCaseID
// runes, no control characters, a newline being one) and agree with the
// kind|repo|check copy, so the composite and the fields it was derived
// from can never drift apart. decided_at must be a stamped moment — not
// zero, in UTC, and representable as the RFC3339Nano form the line
// carries — and observed_at must be nil while the outcome is unknown,
// so a half-observed entry never reads as history. The untrusted text
// must sit inside its bounds too: the brief within maxBriefText runes,
// the proposal's snapshot inside its own, each opinion inside its own.
// settled_by and settlement, where the settlement capture recorded
// them, must be values their sets carry, and the two must pair as
// FR-004 fixes — an owner settles by a verdict against the proposal,
// a rule or the council by applying — while the owner's verdicts
// carry shapes of their own: a different_choice holds both sides of
// its choice, the proposal it was different from (FR-003) and the
// different decision applied (FR-005, US2 AC3), and a rejection holds
// no applied at all — nil, the explicit record that nothing was
// (FR-005, US2 AC2). Every run id must be
// ID-like — present and free of whitespace — never existence-checked,
// a run's retention being independent of the decision's.
// The write path sanitizes into these bounds before it validates, so a
// refusal here is the read path's — a hand-edited line past a bound
// reads as corrupt, never as history — and the errors carry counts,
// never the text, for the same reason the snapshot's and the opinion's
// own validates do.
func (e DecisionLogEntry) validate() error {
	if err := e.validateIdentity(); err != nil {
		return err
	}
	if err := e.validateTexts(); err != nil {
		return err
	}
	if err := e.validateVerdict(); err != nil {
		return err
	}
	// run_ids are links, IDs only (FR-006): each must be ID-like —
	// present and free of whitespace — and is never existence-checked,
	// so a run the snapshot no longer holds stays a valid link. The
	// errors carry the position, never the id: a value the bounds
	// refused may hold anything, and an audit line is no place to find
	// out what.
	for i, id := range e.RunIDs {
		if id == "" {
			return fmt.Errorf("%w: run id %d is empty", errBadDecisionLogEntry, i+1)
		}
		if strings.ContainsFunc(id, unicode.IsSpace) {
			return fmt.Errorf("%w: run id %d contains whitespace", errBadDecisionLogEntry, i+1)
		}
	}
	return e.validateMoment()
}

// validateIdentity is validate's identity leg: the id must be present —
// it is minted, never caller-supplied — kind, repo and check must each
// be there (they are what filters match on), and the case id must both
// pass the bounds every surface shares (CheckCaseID: non-empty, at most
// maxCaseID runes, no control characters, a newline being one) and agree
// with the kind|repo|check copy, so the composite and the fields it was
// derived from can never drift apart.
func (e DecisionLogEntry) validateIdentity() error {
	if e.ID == "" {
		return fmt.Errorf("%w: id is empty", errBadDecisionLogEntry)
	}
	if e.Kind == "" {
		return fmt.Errorf("%w: kind is empty (case id: %s)", errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	if e.Repo == "" {
		return fmt.Errorf("%w: repo is empty (case id: %s)", errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	if e.Check == "" {
		return fmt.Errorf("%w: check is empty (case id: %s)", errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	if err := CheckCaseID(e.CaseID); err != nil {
		return fmt.Errorf("%w: %w", errBadDecisionLogEntry, err)
	}
	if want := caseID(e.Kind, e.Repo, e.Check); e.CaseID != want {
		return fmt.Errorf("%w: case id %s doesn't match kind|repo|check (%s)",
			errBadDecisionLogEntry, AuditEcho(e.CaseID), AuditEcho(want))
	}
	return nil
}

// validateTexts is validate's untrusted-text leg: the brief within
// maxBriefText runes, the proposal's snapshot inside its own bounds,
// each opinion inside its own — the bounds data-model.md fixes for
// wherever an entry enters. The errors carry counts, never the text,
// for the same reason the snapshot's and the opinion's own validates
// do.
func (e DecisionLogEntry) validateTexts() error {
	if n := utf8.RuneCountInString(e.Brief); n > maxBriefText {
		return fmt.Errorf("%w: brief is %d characters long; the bound is %d",
			errBadDecisionLogEntry, n, maxBriefText)
	}
	if e.Proposal != nil {
		if err := e.Proposal.validate(); err != nil {
			return fmt.Errorf("%w: proposal: %w", errBadDecisionLogEntry, err)
		}
	}
	for i := range e.Opinions {
		if err := e.Opinions[i].validate(); err != nil {
			return fmt.Errorf("%w: opinion %d: %w", errBadDecisionLogEntry, i+1, err)
		}
	}
	return nil
}

// validateMoment is validate's moment-and-outcome leg: decided_at must
// be a stamped moment — not zero, in UTC, and representable as the
// RFC3339Nano form the line carries — and observed_at must be nil while
// the outcome is unknown, so a half-observed entry never reads as
// history.
func (e DecisionLogEntry) validateMoment() error {
	if e.DecidedAt.IsZero() {
		return fmt.Errorf("%w: decided_at is zero (case id: %s)", errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	// The exact zone, not a zero offset: a "+00:00" hand-edit and a UTC
	// stamp tell the same instant but not the same form, and the line on
	// disk carries the form (time.Time{} reports UTC, so the zero check
	// above must come first).
	if e.DecidedAt.Location() != time.UTC {
		return fmt.Errorf("%w: decided_at is not UTC (case id: %s)", errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	// RFC3339Nano is the line's form, so the stamp must survive it
	// whole: a year outside [0,9999] formats but never parses back, and
	// json.Marshal would refuse it later with far less context.
	if stamped, err := time.Parse(time.RFC3339Nano, e.DecidedAt.Format(time.RFC3339Nano)); err != nil || !stamped.Equal(e.DecidedAt) {
		return fmt.Errorf("%w: decided_at is not representable as RFC3339Nano (case id: %s)",
			errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	// data-model.md: "observed_at nil when outcome unknown" — absent and
	// OutcomeUnknown are the same never-guessed state (FR-008), so an
	// observation time on either means a fabricated observation.
	if e.ObservedAt != nil && (e.Outcome == "" || e.Outcome == OutcomeUnknown) {
		return fmt.Errorf("%w: observed_at is set while the outcome is unknown (case id: %s)",
			errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	return nil
}

// validateVerdict is validate's verdict leg: the value sets settled_by
// and settlement must carry a value from, where the settlement capture
// recorded them; FR-004's pairing across the two — the owner settles by
// a verdict against the proposal, a rule or the council by applying —
// and the shapes the owner's verdicts carry: US2 AC3's override, a
// different_choice that must hold both sides of the choice it records,
// the proposal the verdict was different from (FR-003) and the
// different decision it put in force (FR-005), and US2 AC2's
// rejection, which applied nothing and must hold exactly that
// (FR-005). The write path sanitizes into these bounds before it
// validates, so a refusal here is the read path's too: a hand-edited
// line past any of them reads as corrupt, never as history.
func (e DecisionLogEntry) validateVerdict() error {
	// settled_by, when the capture recorded one, must be a value the
	// set carries: the same owner|council|rule the filters select on,
	// so a hand-edited line can't invent a fourth settler. The error
	// echoes through AuditEcho, never raw — a rejected value may hold
	// anything, and an audit line is no place to find out what.
	switch e.SettledBy {
	case "", SettledByOwner, SettledByCouncil, SettledByRule:
	default:
		return fmt.Errorf("%w: settled_by %s is not %s, %s or %s",
			errBadDecisionLogEntry, AuditEcho(e.SettledBy), SettledByOwner, SettledByCouncil, SettledByRule)
	}
	// settlement, when the capture recorded one, must be a value the
	// set carries: the same approved, rejected, different_choice and
	// applied FR-004 and FR-007 name, so a hand-edited line can't
	// invent a fifth way to settle. The error echoes through AuditEcho,
	// never raw, for the same reason the settled_by refusal does.
	switch e.Settlement {
	case "", SettlementApproved, SettlementRejected, SettlementDifferentChoice, SettlementApplied:
	default:
		return fmt.Errorf("%w: settlement %s is not %s, %s, %s or %s",
			errBadDecisionLogEntry, AuditEcho(e.Settlement),
			SettlementApproved, SettlementRejected, SettlementDifferentChoice, SettlementApplied)
	}
	// FR-004 pairs who settled with how. The owner's settlement is a
	// verdict against the proposal — approved, rejected, or the
	// different_choice override — while a rule or the council settles
	// by applying, with no owner verdict to record. That pairing is the
	// owner's distinct identity in the log (Constitution I: the owner's
	// act and automation's act are different acts, and the record must
	// never blur them), so a pair that crosses — an owner's verdict
	// riding a rule's settlement, a rule claiming the owner's verdict —
	// is a conflation this gate refuses: on the write path it never
	// reaches the file, and on the read path it reads as corrupt, never
	// as history. Either field alone still passes — the mint stamps
	// neither, and the settlement capture fills both in before anything
	// reaches the file.
	if e.SettledBy != "" && e.Settlement != "" {
		switch e.SettledBy {
		case SettledByOwner:
			switch e.Settlement {
			case SettlementApproved, SettlementRejected, SettlementDifferentChoice:
			default:
				return fmt.Errorf("%w: an owner settles by %s, %s or %s, never %s (case id: %s)",
					errBadDecisionLogEntry,
					SettlementApproved, SettlementRejected, SettlementDifferentChoice, SettlementApplied,
					AuditEcho(e.CaseID))
			}
		case SettledByCouncil, SettledByRule:
			if e.Settlement != SettlementApplied {
				return fmt.Errorf("%w: %s settles by %s, never %s, %s or %s (case id: %s)",
					errBadDecisionLogEntry, e.SettledBy, SettlementApplied,
					SettlementApproved, SettlementRejected, SettlementDifferentChoice,
					AuditEcho(e.CaseID))
			}
		}
	}
	if err := e.validateRejected(); err != nil {
		return err
	}
	return e.validateDifferentChoice()
}

// validateRejected is validateVerdict's rejected-shape leg: US2 AC2
// fixes what a rejection carries. Rejecting is the verdict that puts
// no decision in force, so the entry's Applied is nil — the explicit
// record that nothing was applied (FR-005) — and a rejected entry
// carrying an applied decision is a contradiction the gate refuses:
// on the write path it never reaches the file, and on the read path
// it reads as corrupt, never as history, the same refusal a crossed
// pairing meets. Like the different-choice shape, the shape fires on
// the settlement value alone — it is what the verdict means, not who
// recorded it — so an entry whose settler is absent still passes with
// the shape intact, the either-field-alone convention the pairing
// holds.
func (e DecisionLogEntry) validateRejected() error {
	if e.Settlement != SettlementRejected {
		return nil
	}
	if e.Applied != nil {
		return fmt.Errorf("%w: a rejection that applied something (case id: %s)",
			errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	return nil
}

// validateDifferentChoice is validateVerdict's override-shape leg: US2
// AC3 fixes what the owner's override must carry. A different_choice is
// a verdict against a proposal, so the entry must hold both sides of
// the choice — the proposal as emitted, the thing the owner's verdict
// was different from (FR-003), and the different decision that verdict
// put in force (FR-005). An entry missing either side is a
// half-recorded override, and the gate refuses it the way it refuses a
// crossed pairing: on the write path it never reaches the file, and on
// the read path it reads as corrupt, never as history. The shape fires
// on the settlement value alone — it is what the override means, not
// who settled it — so an entry whose settler is absent still passes
// with the shape intact, the either-field-alone convention the pairing
// holds.
func (e DecisionLogEntry) validateDifferentChoice() error {
	if e.Settlement != SettlementDifferentChoice {
		return nil
	}
	if e.Proposal == nil {
		return fmt.Errorf("%w: a different choice without the proposal it was different from (case id: %s)",
			errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	if e.Applied == nil {
		return fmt.Errorf("%w: a different choice that applied nothing (case id: %s)",
			errBadDecisionLogEntry, AuditEcho(e.CaseID))
	}
	return nil
}

// The bounds data-model.md fixes for a proposal snapshot's fields. The
// emission edges already refuse a longer summary or more options
// (fullsend_threads.go's answer checks), but the log cannot refuse what
// was emitted — it must record it, bounded — so the mint clips to these
// and validate holds them, for whatever wrote the proposal: an agent's
// answer now, a hand-edited file later.
const (
	// maxProposalSummary is the longest summary a snapshot keeps. Counted
	// in runes because data-model.md's bound is characters, and a byte
	// count would overcount multibyte text the same way it would a case
	// id (maxCaseID).
	maxProposalSummary = 300
	// maxProposalOptions is how many options a snapshot keeps: the first
	// maxProposalOptions of what was emitted.
	maxProposalOptions = 5
)

// ProposalSnapshot is the proposal as the supervisor emitted it, frozen
// into a settled entry (FR-003: each entry records the proposal as
// emitted — its summary and options, and its actions where present).
// Kind (which kind of answer it was) and By (which agent gave it) ride
// under that same "as emitted" clause: the accepted spec-review advisory
// treats them as FR-003's elaboration, since a record of the proposal
// that lost its kind or its author wouldn't show what was emitted. The
// kinds data-model.md names — escalate, link_fix, answer, command — are
// today's; Kind is copied by value, so a kind added later records
// without a change here. The snapshot is the offer, not the outcome:
// what was applied is the entry's applied field (FR-005), and the
// proposal's status, note and run log stay on the live proposal.
type ProposalSnapshot struct {
	// ID is the proposal's id when it had one: a proposalID hash, which
	// data-model.md warns is not stable across restarts. It names the
	// proposal inside the entry, never the entry itself — a settled
	// entry carries its own minted ID.
	ID string `json:"id,omitempty"`
	// Summary is the proposal's summary, clipped to maxProposalSummary
	// runes at mint and sanitized with the rest of the entry's text
	// before it reaches the file (FR-010).
	Summary string `json:"summary,omitempty"`
	// Options are the choices the proposal offered, at most
	// maxProposalOptions of them, sanitized with the summary.
	Options []string `json:"options,omitempty"`
	// Actions are the executable steps an escalate offered: a direct
	// copy that keeps CaseAction's wire tags (data-model.md). Empty is
	// the old options-only shape, which stays valid.
	Actions []CaseAction `json:"actions,omitempty"`
	// Kind is the decision's kind, as emitted.
	Kind DecisionKind `json:"kind"`
	// By is the agent that emitted the proposal: the supervisor agent's
	// name, or gh-hud for a gate proposal.
	By string `json:"by,omitempty"`
}

// newProposalSnapshot freezes a proposal as it stands at settlement: id,
// kind and author copied by value, the summary clipped into its bound,
// and options and actions copied into slices the snapshot owns — the
// live proposal keeps moving until the write lands, and a settled entry
// must not alias it (newDecisionLogEntry clones the case's PRs for the
// same reason). Sanitizing is not the mint's to do: the write path runs
// every untrusted field through the same sanitizer before an entry
// reaches the file (FR-010).
func newProposalSnapshot(p Proposal) ProposalSnapshot {
	options := p.Decision.Options
	if len(options) > maxProposalOptions {
		options = options[:maxProposalOptions]
	}
	var actions []CaseAction
	if len(p.Decision.Actions) > 0 {
		actions = make([]CaseAction, len(p.Decision.Actions))
		for i, a := range p.Decision.Actions {
			// PRNumbers is CaseAction's only slice field; the rest
			// copy by value, wire tags and all.
			a.PRNumbers = slices.Clone(a.PRNumbers)
			actions[i] = a
		}
	}
	return ProposalSnapshot{
		ID:      p.ID,
		Summary: clipRunes(p.Decision.Summary, maxProposalSummary),
		Options: slices.Clone(options),
		Actions: actions,
		Kind:    p.Decision.Kind,
		By:      p.Decision.By,
	}
}

// validate holds the bounds data-model.md fixes for a snapshot: the
// summary inside maxProposalSummary runes and at most maxProposalOptions
// options. It wraps errBadDecisionLogEntry because a snapshot past its
// bounds makes the entry carrying it invalid too, and its errors carry
// counts, never the text — a summary past its bound may hold anything,
// and an audit line is no place to find out what.
func (s ProposalSnapshot) validate() error {
	if n := utf8.RuneCountInString(s.Summary); n > maxProposalSummary {
		return fmt.Errorf("%w: proposal summary is %d characters long; the bound is %d",
			errBadDecisionLogEntry, n, maxProposalSummary)
	}
	if len(s.Options) > maxProposalOptions {
		return fmt.Errorf("%w: proposal has %d options; the bound is %d",
			errBadDecisionLogEntry, len(s.Options), maxProposalOptions)
	}
	return nil
}

// maxOpinionText is the longest opinion text an entry keeps, counted in
// runes for the same reason as maxProposalSummary: data-model.md's bound
// is characters, and a byte count would overcount multibyte text. The
// size keeps one log line's append a single bounded write (research.md
// Decision 1) and mirrors the transcript clip of 8000 — it is not a
// judgement about how much a council member may say, only about how
// much of it the log keeps.
const maxOpinionText = 8000

// maxBriefText is the longest brief an entry keeps, counted in runes
// for the same reason as maxOpinionText: data-model.md's bound is
// characters, and a byte count would overcount multibyte text. Like the
// opinion bound it mirrors the transcript clip of 8000 —
// hub/transcript.go's maxPartText — a brief and an opinion are both
// prose an agent wrote about a case, and the log keeps the same window
// of each. data-model.md fixes no number for the brief; this is that
// mirror, not a judgement about how much of a supervisor's brief
// deserves keeping.
const maxBriefText = 8000

// Opinion is one council member's judgment on a case, frozen into a
// settled entry (FR-003: for a council case, each opinion with its
// model identifier). It is stored as part of the entry, never
// separately — the opinion the council gave at settlement is what the
// log keeps, even after the case it answered has closed.
type Opinion struct {
	// Model identifies who gave the opinion: the model id (e.g.
	// provider/model) the council member ran as.
	Model string `json:"model"`
	// Text is the opinion itself, clipped to maxOpinionText runes at
	// mint and sanitized with the rest of the entry's text before it
	// reaches the file (FR-010).
	Text string `json:"text"`
	// CreatedAt is when the opinion was emitted.
	CreatedAt time.Time `json:"created_at"`
}

// newOpinion freezes an opinion as it was emitted: model and timestamp
// copied by value, the text clipped into its bound. Sanitizing is not
// the mint's to do, for the same reason as newProposalSnapshot: the
// write path runs every untrusted field through the same sanitizer
// before an entry reaches the file (FR-010).
func newOpinion(model, text string, createdAt time.Time) Opinion {
	return Opinion{
		Model:     model,
		Text:      clipRunes(text, maxOpinionText),
		CreatedAt: createdAt,
	}
}

// validate holds the bound data-model.md fixes for an opinion's text:
// inside maxOpinionText runes. It wraps errBadDecisionLogEntry because
// an opinion past its bound makes the entry carrying it invalid too,
// and its errors carry counts, never the text — an opinion past its
// bound may hold anything, and an audit line is no place to find out
// what.
func (o Opinion) validate() error {
	if n := utf8.RuneCountInString(o.Text); n > maxOpinionText {
		return fmt.Errorf("%w: opinion text is %d characters long; the bound is %d",
			errBadDecisionLogEntry, n, maxOpinionText)
	}
	return nil
}

// ErrBadFilter is when a decision log query misses the bounds
// data-model.md fixes for it: a settled_by or outcome its value set
// doesn't carry, a limit outside 1..1000, a negative offset. Every
// reader — the hub RPC, the CLI, the MCP tool — funnels through one
// Filter, and an api handler maps this sentinel to an
// invalid-argument error the way ErrBadCaseID's readers do. A repo or
// case_id that cannot match anything, even a malformed one, is not
// this error: it selects the empty set with no error at all
// (research.md Decision 7, Principle III).
var ErrBadFilter = errors.New("invalid decision log filter")

// The values an entry's settled_by, settlement and outcome may carry —
// the sets data-model.md fixes for them, the last two also the values
// a filter's settled_by and outcome terms select on. They are untyped
// strings so one set names the value everywhere it appears: the entry
// fields that record who settled, how it settled and what came of it
// (FR-004, FR-007, FR-008), the filters that select on them, and the
// enum lists the hub API and MCP tool publish.
const (
	SettledByOwner   = "owner"
	SettledByCouncil = "council"
	SettledByRule    = "rule"

	SettlementApproved        = "approved"
	SettlementRejected        = "rejected"
	SettlementDifferentChoice = "different_choice"
	SettlementApplied         = "applied"

	OutcomeUnknown     = "unknown"
	OutcomeCheckPassed = "check_passed"
)

// The bounds data-model.md fixes for one page of the log, and for how
// long the log keeps an entry at all.
const (
	// defaultListLimit is the page a limit left at zero resolves to:
	// zero is proto3's unset and the CLI flag's absent, so a reader
	// that never mentions a limit still asks for a bounded page, never
	// an unbounded one.
	defaultListLimit = 100
	// maxListLimit is the largest page one list may return: big enough
	// to walk a day of settlements, small enough that one answer stays
	// a bounded payload even over the 10k entries SC-004 sizes.
	maxListLimit = 1000
	// decisionRetention is how long the log keeps an entry after its
	// decided time, inclusive at the boundary (FR-009): 180 days past
	// decided_at, never extended by observed_at (spec Assumptions).
	decisionRetention = 180 * 24 * time.Hour

	// decisionCompactionThreshold is how many entries past the
	// retention window a write tolerates before it rewrites the log
	// without them: research.md Decision 5's eager bound, the number
	// that keeps storage from growing without bound over repeated runs
	// (SC-008) without a daily sweeper. The list's lazy floor already
	// keeps those entries out of every read (FR-009), so compaction is
	// a storage bound, never a correctness one: a write that finds no
	// more than this many past the window leaves the file alone, and
	// the log stays additive until the overflow is real.
	decisionCompactionThreshold = 100
)

// Filter is the query object every list of the log answers to. The
// hub's RPC, the CLI command and the MCP tool all reduce to it
// (FR-011, FR-012), so one set of bounds governs every reader. Its
// match terms select entries; Since and Until bound decided_at;
// Limit and Offset page the result. The zero Filter is a valid query
// — no match terms, the default window, the default page — which is
// data-model.md's "empty Filter returns newest-first within window".
type Filter struct {
	// Repo matches entries whose repo is exactly this owner/name;
	// empty matches every repo.
	Repo string
	// CaseID matches entries whose case id is exactly this
	// kind|repo|check. It applies conjunctively with Repo: a case id
	// whose repo disagrees with Repo selects the empty set, with no
	// error (research.md Decision 7).
	CaseID string
	// Since and Until bound decided_at inclusively. Nil takes that
	// side's default from the 180-day window; window resolves both.
	Since, Until *time.Time
	// SettledBy selects entries by who settled them: owner, council or
	// rule. Empty matches all three.
	SettledBy string
	// Outcome selects entries by what came of them: unknown or
	// check_passed. Empty matches every outcome.
	Outcome string
	// Limit is how many entries one page carries, 1..1000. Zero means
	// the default page, defaultListLimit.
	Limit int
	// Offset skips this many entries into the filtered, newest-first
	// list before the page begins. Negative never passes validate.
	Offset int
}

// validate holds the bounds data-model.md fixes for a query:
// settled_by and outcome must be values their fields can carry — empty
// is the match-all form, not a miss — limit must sit inside 1..1000,
// zero excepted because it is the default page, not a bad ask, and
// offset must not be negative. Errors echo a rejected value through
// AuditEcho, never raw: a value the bounds refused may hold anything,
// and an error line is no place to find out what.
func (f Filter) validate() error {
	switch f.SettledBy {
	case "", SettledByOwner, SettledByCouncil, SettledByRule:
	default:
		return fmt.Errorf("%w: settled_by %s is not %s, %s or %s",
			ErrBadFilter, AuditEcho(f.SettledBy), SettledByOwner, SettledByCouncil, SettledByRule)
	}
	switch f.Outcome {
	case "", OutcomeUnknown, OutcomeCheckPassed:
	default:
		return fmt.Errorf("%w: outcome %s is not %s or %s",
			ErrBadFilter, AuditEcho(f.Outcome), OutcomeUnknown, OutcomeCheckPassed)
	}
	if f.Limit < 0 || f.Limit > maxListLimit {
		return fmt.Errorf("%w: limit %d is outside 1..%d (0 means the default %d)",
			ErrBadFilter, f.Limit, maxListLimit, defaultListLimit)
	}
	if f.Offset < 0 {
		return fmt.Errorf("%w: offset %d is negative", ErrBadFilter, f.Offset)
	}
	return nil
}

// window resolves the inclusive bounds a read at now applies to
// decided_at. A nil Since or Until takes that side's default from the
// 180-day window — now-180d and now (data-model.md Filter rules). The
// lower bound never reaches past the retention floor, even when Since
// asks for more: entries older than 180 days MUST NOT be returned on
// any path (FR-009), so a reader comparing decided_at against these
// bounds alone cannot leak past retention. An explicit Until is kept
// as given, even one before Since — the bounds apply conjunctively,
// and an inverted window simply matches nothing.
func (f Filter) window(now time.Time) (since, until time.Time) {
	since = now.Add(-decisionRetention)
	if f.Since != nil && f.Since.After(since) {
		since = *f.Since
	}
	until = now
	if f.Until != nil {
		until = *f.Until
	}
	return since, until
}

// listLimit is the filter's page size with its default applied: zero —
// proto3's unset, the CLI flag's absent — resolves to defaultListLimit;
// anything else passes through as given, already bounded to
// 1..maxListLimit by validate.
func (f Filter) listLimit() int {
	if f.Limit == 0 {
		return defaultListLimit
	}
	return f.Limit
}

// clipRunes cuts s to n runes, marking the cut with an ellipsis, so text
// kept in an entry — a proposal's summary, an opinion's text — stays
// inside its bound even when what was emitted ran past it. The clip the
// rest of dispatch uses is byte-based and folds whitespace; this one
// counts runes, because a byte cut would split a multibyte rune and
// write invalid UTF-8 — maxCaseID's bound counts characters for the same
// reason — and leaves whitespace to the sanitizer (FR-010). The marker
// lands inside the bound, so a clipped string is exactly n runes and the
// mint's clip agrees with validate's bound.
func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// controlCharToSpace maps every control character — the C0 range and
// DEL, a newline, a NUL, an ANSI escape among them — to the space a
// sanitized field carries in its place, leaving everything else
// untouched. It is the mapping internal/releases/plan.go's sanitizeLog
// and internal/hub/release.go's logSafe share — and model.LogSafeText's
// logUnsafeRune starts from — restated here the way LogSafeText itself
// restates the hub's (model cannot import hub; this spec's scope is
// internal/dispatch alone): no package exports the mapping, and every
// holder bakes a different bound around it.
func controlCharToSpace(r rune) rune {
	if r < 0x20 || r == 0x7f {
		return ' '
	}
	return r
}

// The token half of FR-010. A bound alone proved too porous: a token
// that rides in wholly inside a field's clip — a 40-character PAT in an
// 8000-rune brief — reached the file whole, and the walk logger's
// fixture only proves the bound keeps out what it cuts. research.md
// Decision 3 rejected minting a regex here — a pattern this file owns
// would have to keep step with the shapes GitHub mints — and the
// scanner below honors that rejection while still redacting: it walks
// the documented credential prefixes (the classic PAT's ghp_ family and
// the fine-grained token's github_pat_) and takes everything from a
// prefix through the run of characters those shapes are documented to
// carry — letters, digits, underscore. No pattern to drift, no match
// beyond the shapes the prefixes already name.
var gitHubTokenPrefixes = []string{
	"ghp_", "gho_", "ghu_", "ghs_", "ghr_", "github_pat_",
}

// redactionMarker replaces a redacted token in a sanitized field. It is
// printable ASCII inside every field's bound, and it carries no "gh",
// so a redacted field never looks like a token and re-sanitizing one —
// the rewrite and observe paths sanitize what they read back — leaves
// the marker alone.
const redactionMarker = "[REDACTED]"

// redactGitHubTokens replaces every GitHub credential token in s — a
// prefix gitHubTokenPrefixes names, plus the characters a token may
// hold — with redactionMarker. Prose is untouched: a prefix with no
// token characters after it ("see the ghp_ docs") is a word, not a
// credential, and stays as written. Text without a "gh" in it takes the
// fast path and is returned as-is, so the common brief — plain prose,
// no tokens — never pays for a scan. Bytes are walked rune by rune so
// the redaction never splits a multibyte character a token hides
// behind.
func redactGitHubTokens(s string) string {
	if !strings.Contains(s, "gh") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if n := gitHubTokenAt(s[i:]); n > 0 {
			b.WriteString(redactionMarker)
			i += n
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

// gitHubTokenAt reports how many bytes of s one GitHub credential token
// occupies — the prefix plus at least one character a token may hold —
// or 0 when s begins with something else. A bare prefix returns 0: that
// is prose naming the shape, not a token wearing it.
func gitHubTokenAt(s string) int {
	for _, prefix := range gitHubTokenPrefixes {
		if !strings.HasPrefix(s, prefix) {
			continue
		}
		n := len(prefix)
		for n < len(s) && isGitHubTokenByte(s[n]) {
			n++
		}
		if n > len(prefix) {
			return n
		}
	}
	return 0
}

// isGitHubTokenByte reports whether c may ride inside a GitHub
// credential token: the letters, digits and underscore the documented
// shapes are made of. Everything else — a space, a punctuation mark, a
// byte of a multibyte character — ends the token there.
func isGitHubTokenByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

// sanitizeDecisionText is FR-010's redactor for the text an entry may
// carry from somewhere untrusted — the brief, a proposal's summary and
// options, an opinion's text, an applied decision's summary and
// options. Three gates run, and their order is the fix: control
// characters become spaces first, so a token cannot be broken across
// one and slip past the scan; the tokens redactGitHubTokens finds become
// redactionMarker second, so a token wholly inside a field's bound never
// reaches the file; the clip cuts the field to its bound last — the
// transcript clip hub/transcript.go applies to every part, restated here
// as clipRunes so each field keeps its own bound: a brief rides
// maxBriefText, a summary or an option maxProposalSummary, an opinion
// maxOpinionText. Clipping last means a token past the bound is cut away
// and a token inside it is redacted: neither reaches the disk raw
// (SC-005).
func sanitizeDecisionText(s string, n int) string {
	return clipRunes(redactGitHubTokens(strings.Map(controlCharToSpace, s)), n)
}

// The settlement capture: how one settlement becomes one entry. FR-007
// fixes the moment — approved, rejected, applied by rule or council, or
// the owner's different choice, never an intermediate supervisor retry
// — and the capture is the one writer of entries: the wiring at each
// settlement site hands it what that settlement knows, and what it
// builds is the whole record, gated and Synced to disk before the call
// returns (FR-013). A settlement must record who settled and how; the
// capture refuses one without either before anything is minted, fail
// closed — an entry that reached the file without its verdict could
// never be told apart from history a hand-edit forged. The two must
// also pair as FR-004 fixes — the owner settles by a verdict against
// the proposal, a rule or the council by applying — and the owner's
// verdicts carry shapes of their own: a different_choice records the
// proposal it was different from and the different decision the owner
// applied (FR-003, FR-005, US2 AC3), and a rejection records nothing
// applied — its Applied nil (FR-005, US2 AC2). The shared gate holds
// pairing and shape the same way, so a crossed settlement, a
// half-recorded override or a rejection claiming an applied decision
// never reaches the file either. Everything it
// freezes is copied — the case's facts, the proposal, the opinions,
// the applied decision, the run ids — because the live case, proposal
// and decision keep moving after the settlement, and a settled entry
// must not alias any of them (FR-002's immutability, the reason
// newDecisionLogEntry clones the case's PRs). The untrusted text — the
// brief, the proposal's and the applied decision's summaries and
// options, each opinion — passes raw into the entry and is sanitized at
// the write path's one gate (FR-010), the order every mint in this file
// takes.

// DecisionSettlement is what one settlement knows at the moment it
// settles — the capture's one argument. Each field names where the
// entry it freezes comes from; every one of them is optional as the
// settlement found it, except the verdict, which the capture refuses
// to settle without.
type DecisionSettlement struct {
	// Case is the case at the moment it settles: the identity and the
	// facts the entry freezes (FR-002), so later fact changes leave
	// the entry alone.
	Case Case
	// Brief is what the supervisor or council was given about the
	// case (FR-002). It arrives raw; the write path sanitizes it into
	// its bound (FR-010).
	Brief string
	// Proposal is the proposal the case settled on, as emitted
	// (FR-003). Nil is the entry for a settlement no proposal framed.
	Proposal *Proposal
	// Opinions are the council's judgments on the case, each with its
	// model identifier (FR-003). Empty is the entry that recorded
	// none.
	Opinions []Opinion
	// SettledBy records who settled: owner, council or rule (FR-004).
	SettledBy string
	// Settlement records how: approved, rejected, different_choice or
	// applied (FR-004, FR-007).
	Settlement string
	// Applied is the Decision that was applied, when one was
	// (FR-005). Nil records that nothing was — a rejected proposal.
	Applied *Decision
	// RunIDs are the runs behind the settlement, by id only (FR-006):
	// everything a run's Record carries — Epic, Pipeline, PipelineReason,
	// Prompt, PieceVerdict — stays on the run, and a reader joins these ids
	// against Snapshot.runs when it wants the rest (data-model
	// RunLink). The ids are never existence-checked at write time: a
	// run's retention is independent of the decision's.
	RunIDs []string
}

// RecordDecision settles one case into the durable log: the settlement
// hook FR-007 fixes, the one call every settlement — owner, council or
// rule — lands through. It takes the dispatcher's mutex itself, so a
// settlement site that does not hold it records by calling this; the
// sites that already hold it call the locked variant below. The return
// is nil for a follower, which never writes the owner's state — and
// whose settlement sites never run (settle refuses a follower first).
func (d *Dispatcher) RecordDecision(s DecisionSettlement) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.recordDecisionLocked(s)
}

// recordDecisionLocked builds the entry one settlement leaves behind —
// who settled, how, what was applied, the runs behind it, the case as
// it stood, and the brief, proposal and opinions as emitted — and
// settles it into the log through the append, so it is on disk, Synced,
// before the call returns (FR-013). The who and the how must pair as
// FR-004 fixes — an owner's verdict never rides a rule's or council's
// applied — and the shared gate refuses a crossed one before anything
// is written, the same refusal a hand-edited line meets on the read.
// d.mu is held.
func (d *Dispatcher) recordDecisionLocked(s DecisionSettlement) error {
	if s.SettledBy == "" || s.Settlement == "" {
		return fmt.Errorf("%w: a settlement must record who settled and how (case id: %s)",
			errBadDecisionLogEntry, AuditEcho(s.Case.ID))
	}
	e := newDecisionLogEntry(s.Case)
	e.Brief = s.Brief
	if s.Proposal != nil {
		snapshot := newProposalSnapshot(*s.Proposal)
		e.Proposal = &snapshot
	}
	e.Opinions = slices.Clone(s.Opinions)
	e.SettledBy = s.SettledBy
	e.Settlement = s.Settlement
	if s.Applied != nil {
		applied := cloneDecision(*s.Applied)
		e.Applied = &applied
	}
	e.RunIDs = slices.Clone(s.RunIDs)
	return d.appendDecisionLogLocked(e)
}

// cloneDecision copies a decision the entry can own: every slice a
// Decision carries — its options, its actions (each action's PR numbers
// included), its drafted replies and its facts' PRs — is rebuilt, the
// same discipline newProposalSnapshot gives a proposal's actions and
// newDecisionLogEntry the case's PRs. The live decision keeps moving
// after a settlement; the entry's copy must not move with it.
func cloneDecision(dec Decision) Decision {
	dec.Facts.PRs = slices.Clone(dec.Facts.PRs)
	dec.Options = slices.Clone(dec.Options)
	dec.Replies = slices.Clone(dec.Replies)
	if len(dec.Actions) > 0 {
		actions := make([]CaseAction, len(dec.Actions))
		for i, a := range dec.Actions {
			a.PRNumbers = slices.Clone(a.PRNumbers)
			actions[i] = a
		}
		dec.Actions = actions
	}
	return dec
}

// The write path: how a gated entry reaches the file, and how the file is
// rebuilt. research.md Decision 2 fixes the discipline. An append is one
// os.OpenFile(O_CREATE|O_APPEND|O_WRONLY) write of the entry as a JSON
// line and a Sync, under the dispatcher mutex the spec assumes serializes
// every write: a crash can tear the line being written — the reader
// discards that tail — but never an entry before it, and O_APPEND keeps a
// late write from landing anywhere but the end. A rewrite — an outcome
// update, a retention prune, a corruption compaction — rebuilds the whole
// file through atomicfile.Write's temp-and-rename, so a reader sees the
// old log or the new one, never half of either, and a rewrite that fails
// leaves the old bytes in place. Both are owner-gated like every save the
// dispatcher has: a follower never writes the owner's state (FR-013).

// sanitized returns the entry as the file may keep it: every field that
// may carry untrusted text — the brief, the proposal's summary and
// options, the applied decision's summary and options, each opinion's
// text — goes through sanitizeDecisionText into
// its bound, and a proposal carrying more than maxProposalOptions
// options keeps the first of them. The applied decision's options are
// clipped but never counted away: their count is the emission edge's to
// hold (checkDecision refuses a sixth), the same edge that keeps its
// summary inside the bound clipped to here. The identity fields are
// untouched:
// FR-010 names the text fields, and a bad identity is the gate's to
// refuse, never the sanitizer's to rewrite. The receiver is not
// mutated — the caller keeps the entry exactly as it was emitted, so
// every slice the copy would otherwise alias is rebuilt — and
// decisionLogLine runs this before validate, so the write path records
// what was emitted, bounded, rather than refusing it (FR-001: the log
// cannot refuse what was emitted — it must record it, bounded). The
// read path validates without sanitizing, so a hand-edited line past a
// bound reads as corrupt, never as silently rewritten history.
func (e DecisionLogEntry) sanitized() DecisionLogEntry {
	e.Brief = sanitizeDecisionText(e.Brief, maxBriefText)
	if e.Proposal != nil {
		p := *e.Proposal
		p.Summary = sanitizeDecisionText(p.Summary, maxProposalSummary)
		if len(p.Options) > maxProposalOptions {
			p.Options = p.Options[:maxProposalOptions]
		}
		if len(p.Options) > 0 {
			options := make([]string, len(p.Options))
			for i, opt := range p.Options {
				options[i] = sanitizeDecisionText(opt, maxProposalSummary)
			}
			p.Options = options
		}
		e.Proposal = &p
	}
	e.Applied = sanitizeAppliedDecision(e.Applied)
	if len(e.Opinions) > 0 {
		opinions := make([]Opinion, len(e.Opinions))
		for i, o := range e.Opinions {
			o.Text = sanitizeDecisionText(o.Text, maxOpinionText)
			opinions[i] = o
		}
		e.Opinions = opinions
	}
	return e
}

// sanitizeAppliedDecision returns the applied decision as the file may
// keep it: its summary and options — the untrusted text data-model.md
// says applied carries — go through sanitizeDecisionText into the
// proposal's bounds, the same window the proposal's own summary and
// options take (checkDecision refuses a longer summary or a wider
// option set at the emission edge, so the clip loses nothing it
// accepted). Nil, nothing applied, stays nil. The receiver is not
// mutated: the caller keeps the decision exactly as it was accepted,
// and the copy's slices are rebuilt — the same discipline sanitized
// gives the proposal's options.
func sanitizeAppliedDecision(a *Decision) *Decision {
	if a == nil {
		return nil
	}
	d := *a
	d.Summary = sanitizeDecisionText(d.Summary, maxProposalSummary)
	if len(d.Options) > 0 {
		options := make([]string, len(d.Options))
		for i, opt := range d.Options {
			options[i] = sanitizeDecisionText(opt, maxProposalSummary)
		}
		d.Options = options
	}
	return &d
}

// decisionLogLine is the one way an entry becomes log bytes: it runs the
// entry through the gate every writer shares — sanitize, then validate,
// the bounds data-model.md fixes — and marshals what survives into the
// file's line shape, the JSON object and the newline that ends it. The
// append and the rewrite both go through it, so the file only ever gains
// whole, valid lines, and a refusal happens before any file is touched.
// The validate error arrives bare — it already names the entry — and a
// marshal failure names the case it couldn't flatten; the write path
// adds the operation around both.
func decisionLogLine(e DecisionLogEntry) ([]byte, error) {
	e = e.sanitized()
	if err := e.validate(); err != nil {
		return nil, err
	}
	line, err := json.Marshal(e)
	if err != nil {
		return nil, fmt.Errorf("marshal entry for case %s: %w", AuditEcho(e.CaseID), err)
	}
	return append(line, '\n'), nil
}

// monotonicDecidedAt is the guard data-model.md fixes for decided_at
// when the hub's clock moves backward between two writes (spec edge
// case). The log is ordered by when its entries settled — newest last
// on disk, newest first in every read — and retention (FR-009) and the
// since/until bounds (FR-011) all trust that order, so a settlement
// stamped before the last entry's would invert it. When the stamp to
// store sits before the newest entry's decided_at, the guard moves it
// to that entry's decided_at plus one nanosecond — the smallest step
// that keeps the log strictly moving forward. A stamp equal to the last
// entry's is kept: the order doesn't invert, and the guard fires only
// on strictly-before. A zero stamp passes through untouched: the mint
// always stamps, so zero is a missing stamp — a bug for validate to
// refuse — never a moment for the guard to manufacture. Only appends
// run this; a rewrite re-settles nothing, and moving a settled entry's
// moment would rewrite history.
func monotonicDecidedAt(decided, lastDecided time.Time) time.Time {
	if decided.IsZero() || !decided.Before(lastDecided) {
		return decided
	}
	return lastDecided.Add(time.Nanosecond)
}

// retainedDecisions is the retention seam the write path compacts
// through: the entries the 180-day window keeps at now, in the order
// given, and how many it does not. The floor is the same inclusive one
// every list applies — an entry decided exactly now-180d is kept, one
// decided a nanosecond before it is not (FR-009) — and it measures
// decided_at alone: observed_at never extends retention (research.md
// Decision 5), so an outcome freshly marked changes nothing here. The
// arithmetic stands apart from any file so the boundary is pinned
// exactly, the same way the guard's does.
func retainedDecisions(entries []DecisionLogEntry, now time.Time) (retained []DecisionLogEntry, expired int) {
	since := now.Add(-decisionRetention)
	retained = make([]DecisionLogEntry, 0, len(entries))
	for _, e := range entries {
		if e.DecidedAt.Before(since) {
			expired++
			continue
		}
		retained = append(retained, e)
	}
	return retained, expired
}

// compactDecisionLogLocked is the eager half of retention (research.md
// Decision 5): a write that read more than decisionCompactionThreshold
// entries past the 180-day window rewrites the log without them,
// through the same atomic path every rewrite takes, so storage does not
// grow without bound over repeated runs (SC-008). Only the append runs
// it — the one write that settles new history — never the observe path,
// whose rewrite must hold every entry the read returned, expired ones
// included: an outcome update is not a retention decision, and a marked
// outcome never extends what the window keeps. A compaction that cannot
// happen is a warning through the seam, never a failed settlement:
// FR-009 says expired entries MAY be deleted, so the append proceeds on
// the old bytes — settlement outranks hygiene — and the next write
// compacts again. d.mu is held.
func (d *Dispatcher) compactDecisionLogLocked(entries []DecisionLogEntry) {
	retained, expired := retainedDecisions(entries, time.Now())
	if expired <= decisionCompactionThreshold {
		return
	}
	if err := d.rewriteDecisionLogLocked(retained); err != nil {
		d.logger()("dispatch: the decision log couldn't be compacted: %v", err)
	}
}

// appendDecisionLogLocked settles one entry into the log. The buffered
// settlements from earlier failed appends retry first, so a transient
// failure costs a delay, not the history; then the entry lands through
// writeDecisionLogLocked, the one writer every settle path shares. An
// error that is not errBadDecisionLogEntry — a full disk, a blocked
// state dir, anything that may clear — buffers the entry for that retry,
// bounded by maxPendingDecisionLogs; a bounds refusal is permanent and
// never buffers, because the bounds do not change by retrying. The
// return is nil for a follower, which never writes the owner's state —
// and never buffers either, because a follower's write returns nil
// before it can fail. d.mu is held.
func (d *Dispatcher) appendDecisionLogLocked(e DecisionLogEntry) error {
	d.retryPendingDecisionLogsLocked()
	err := d.writeDecisionLogLocked(e)
	if err != nil && !errors.Is(err, errBadDecisionLogEntry) {
		d.bufferPendingDecisionLogLocked(e)
	}
	return err
}

// writeDecisionLogLocked is the write half of the append: the entry
// becomes a JSON line and is appended to decisions-log.jsonl through
// os.OpenFile with O_CREATE|O_APPEND|O_WRONLY in decisionsLogMode, then
// Synced, so the settlement is on disk before the call returns — a
// restart, or a crash, finds it there (FR-013, research.md Decision 2).
// O_APPEND is what makes the write one whole line at the end of the file;
// Sync is what makes it durable. One read of the log opens the write and
// serves both halves that must see the history as a reader would:
// retention's eager half — compactDecisionLogLocked rewrites the file
// without the entries past the window once they outnumber the threshold —
// and the monotonic clock guard, which measures the entry's DecidedAt
// against the newest entry the log already holds, read under the same
// d.mu this write holds so no other write can interleave. A stamp that
// sits before it, the shape a hub whose clock moved backward is in,
// settles at that entry's decided_at plus one nanosecond, so the log's
// ordering never inverts. Before the file is opened for append,
// repairTornTailLocked trims a torn line an earlier crash left behind,
// so this settlement cannot fuse into it and lose both. The return is
// nil for a follower, which never writes the owner's state. d.mu is
// held.
func (d *Dispatcher) writeDecisionLogLocked(e DecisionLogEntry) error {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return nil // a follower never writes the owner's state
	}
	read, err := d.readDecisionLogLocked()
	if err != nil {
		return fmt.Errorf("append decision log: %w", err)
	}
	d.compactDecisionLogLocked(read.entries)
	var last time.Time
	if n := len(read.entries); n > 0 {
		last = read.entries[n-1].DecidedAt
	}
	e.DecidedAt = monotonicDecidedAt(e.DecidedAt, last)
	line, err := decisionLogLine(e)
	if err != nil {
		return fmt.Errorf("append decision log: %w", err)
	}
	if err := d.repairTornTailLocked(); err != nil {
		return fmt.Errorf("append decision log: %w", err)
	}
	f, err := os.OpenFile(decisionsLogPath(d.o().StateDir), os.O_CREATE|os.O_APPEND|os.O_WRONLY, decisionsLogMode)
	if err != nil {
		return fmt.Errorf("append decision log: %w", err)
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return fmt.Errorf("append decision log: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("append decision log: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("append decision log: %w", err)
	}
	return nil
}

// repairTornTailLocked trims the torn tail a crash may have left in the
// log — a final line with no terminating newline, the bytes of a
// settlement whose write never finished (FR-015). The write path calls
// it before every append: O_APPEND cannot help but land after those
// bytes, and a fresh line fused onto a torn one would bury both — the
// scan skips the pair, and the log loses the settlement it was trying
// to record along with the new one. A file that ends in a newline is
// whole; a missing file is a fresh state dir; an empty or non-regular
// file has no tail to repair. The trim is Synced before the file closes,
// so the repair survives the crash that may follow it. d.mu is held.
func (d *Dispatcher) repairTornTailLocked() error {
	path := decisionsLogPath(d.o().StateDir)
	f, err := os.OpenFile(path, os.O_RDWR, decisionsLogMode)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // a fresh state dir has no tail to repair
		}
		return fmt.Errorf("repair decision log: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return fmt.Errorf("repair decision log: %w", err)
	}
	if !st.Mode().IsRegular() || st.Size() == 0 {
		return nil
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, st.Size()-1); err != nil {
		return fmt.Errorf("repair decision log: %w", err)
	}
	if last[0] == '\n' {
		return nil // the file ends whole; nothing to repair
	}
	end, err := lastNewlineOffset(f, st.Size())
	if err != nil {
		return fmt.Errorf("repair decision log: %w", err)
	}
	// end is the offset of the last newline, or -1 when the whole file
	// is one torn line; keeping through end+1 keeps the newline in the
	// first case and empties the file in the second.
	if err := f.Truncate(end + 1); err != nil {
		return fmt.Errorf("repair decision log: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("repair decision log: %w", err)
	}
	d.logger()("dispatch: repaired a torn tail in the decision log")
	return nil
}

// lastNewlineOffset reports the offset of the last '\n' in the size
// bytes of f, or -1 when there is none. It reads backwards in fixed
// chunks so a torn tail at the end of a large log costs one chunk, not
// the whole file, and never allocates more than one chunk: the torn
// line a crash leaves is the bytes of one settlement, bounded by the
// line cap the write path already keeps.
func lastNewlineOffset(f *os.File, size int64) (int64, error) {
	const chunk = 32 << 10
	buf := make([]byte, chunk)
	for end := size; end > 0; {
		start := end - chunk
		if start < 0 {
			start = 0
		}
		if _, err := f.ReadAt(buf[:end-start], start); err != nil {
			return 0, fmt.Errorf("scan for the last newline: %w", err)
		}
		for i := end - start - 1; i >= 0; i-- {
			if buf[i] == '\n' {
				return start + i, nil
			}
		}
		end = start
	}
	return -1, nil
}

// maxPendingDecisionLogs bounds the settlements buffered for retry: the
// transient failures the buffer exists for clear in a pass or two, and a
// buffer that grew without bound would only move the memory problem the
// read path's cap already keeps out of the hub. When one more settlement
// arrives past the bound, the oldest is dropped — with a warning naming
// its case, so the loss is said out loud rather than silently aged away.
const maxPendingDecisionLogs = 128

// bufferPendingDecisionLogLocked holds a settlement whose write failed
// transiently, for the retry the next append or supervisor pass runs.
// The entry is buffered as it arrived, its original DecidedAt intact:
// the monotonic guard stamps it against the log's newest moment when
// the retry lands, exactly as a fresh append is stamped. d.mu is held.
func (d *Dispatcher) bufferPendingDecisionLogLocked(e DecisionLogEntry) {
	if len(d.pendingDecisionLogs) >= maxPendingDecisionLogs {
		dropped := d.pendingDecisionLogs[0]
		d.pendingDecisionLogs = d.pendingDecisionLogs[1:]
		d.logger()("dispatch: dropping the oldest buffered decision log entry, case %s: %d more are pending",
			AuditEcho(dropped.CaseID), len(d.pendingDecisionLogs))
	}
	d.pendingDecisionLogs = append(d.pendingDecisionLogs, e)
}

// retryPendingDecisionLogsLocked retries the buffered settlements in the
// order they were buffered — the log's own order, oldest first. It runs
// at the top of every append and once per supervisor pass
// (superviseRuns), so a transient failure costs a delay, not the
// history: the settlement lands on the first pass that finds the log
// writable again. Each retry takes the full write path — compaction, the
// monotonic guard, the tail repair — and one that lands is logged; one
// the bounds refuse is permanent, dropped with a warning rather than
// retried forever; one that fails transiently again stays buffered. A
// follower never buffers anything to retry: its writes return nil before
// an error can be made. d.mu is held.
func (d *Dispatcher) retryPendingDecisionLogsLocked() {
	if len(d.pendingDecisionLogs) == 0 {
		return
	}
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return // a follower never writes the owner's state
	}
	kept := make([]DecisionLogEntry, 0, len(d.pendingDecisionLogs))
	for _, e := range d.pendingDecisionLogs {
		switch err := d.writeDecisionLogLocked(e); {
		case err == nil:
			d.logger()("dispatch: landed a decision log entry that had been waiting to retry, case %s", AuditEcho(e.CaseID))
		case errors.Is(err, errBadDecisionLogEntry):
			d.logger()("dispatch: dropping a buffered decision log entry the bounds refuse, case %s: %v", AuditEcho(e.CaseID), err)
		default:
			kept = append(kept, e)
		}
	}
	d.pendingDecisionLogs = kept
}

// rewriteDecisionLogLocked replaces the log's bytes with entries, one
// JSON line each in the order given — the log's disk order, oldest first,
// newest last — through atomicfile.Write's temp-and-rename (research.md
// Decision 2). It is how an outcome is updated, how expired entries are
// pruned, and how corrupt lines are compacted away: every rewrite
// rebuilds the file from whole entries, so a reader mid-rewrite sees the
// old log or the new one, and a failed rewrite leaves the old bytes in
// place. Every entry passes the shared gate first — the file never gains
// a line the bounds would refuse — and an empty list writes an empty
// file, retention's end state, not a missing one. The return is nil for a
// follower, which never writes the owner's state. d.mu is held.
func (d *Dispatcher) rewriteDecisionLogLocked(entries []DecisionLogEntry) error {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return nil // a follower never writes the owner's state
	}
	var buf bytes.Buffer
	for _, e := range entries {
		line, err := decisionLogLine(e)
		if err != nil {
			return fmt.Errorf("rewrite decision log: %w", err)
		}
		buf.Write(line)
	}
	if err := atomicfile.Write(decisionsLogPath(d.o().StateDir), buf.Bytes()); err != nil {
		return fmt.Errorf("rewrite decision log: %w", err)
	}
	return nil
}

// The read path: how the log comes back. FR-015 fixes what a scan does
// with a file a crash or a hand-edit left imperfect — a torn tail, a
// corrupt middle line, an entry past the bounds: the bad line is
// skipped, nothing around it is lost, and the skip is visible — a
// warning per line, through the logger every operational line in this
// package takes, and back in the read for the surfaces that report it
// (the hub RPC's warnings field). The scan is bounded the way every
// reader of a file a hand may have edited must be: it reads at most
// maxDecisionLogBytes — the log's newest bytes — and a file larger than
// that keeps its newest history and loses its oldest to a warning,
// never the hub to an unbounded read. The next write preserves what the
// scan returned: an append lands after it, and a rewrite built from the
// scan compacts the bad lines away. Nothing here writes — a follower,
// which reads the owner's log without ever writing it, depends on that
// (FR-013).

// The scan's bounds. data-model.md's Storage Mapping prices the log at
// 10,000 entries under 40MB; the scan reads comfortably past that
// before it stops, so the priced case never touches the cap, and a file
// far past it degrades the way FR-015 degrades a corrupt line — the
// newest bytes are read, the rest are skipped with a warning — instead
// of the way an unbounded read degrades, which is an out-of-memory kill
// of the hub that owns the log. The line cap is far lower: every writer
// bounds each entry's fields, so a line past the cap is corruption or a
// hand-edit, skipped whole — warned, like any corrupt line — rather
// than buffered whole.
const (
	// maxDecisionLogBytes is the most of the log one scan reads: its
	// newest bytes.
	maxDecisionLogBytes = 64 << 20
	// maxDecisionLogLine is the longest line one scan buffers before it
	// declares the line too long and skips it.
	maxDecisionLogLine = 16 << 20
)

// decisionLogRead is what one scan of the log brings back: the entries
// whose lines parsed and passed the shared bounds gate, in the file's
// order — oldest first, newest last, the order the rewrite expects back
// — and one warning per line skipped and per window trimmed, the same
// text the scan logged: the corrupt and too-long lines, and the bytes
// past maxDecisionLogBytes the scan did not read. len(warnings) is the
// skip count research.md Decision 6 keeps.
type decisionLogRead struct {
	// entries are the whole entries the log holds, in disk order.
	entries []DecisionLogEntry
	// warnings is one rendered warning per corrupt or too-long line
	// skipped, and one for a window the scan trimmed, in line order.
	warnings []string
}

// readDecisionLogLocked reads the log, one entry per line in the file's
// order, with the corruption handling FR-015 fixes. A line that doesn't
// parse as an entry, or parses into one the shared bounds refuse, is
// skipped: a warning names the line and why through the logger
// (dispatch.go's Logf seam, the one every operational line in this
// package takes), the read carries the same warning back, and the
// entries around the bad line come back whole — never a quarantine that
// trades the whole file for one bad line. The newline that ends every
// written line is a terminator, not a line of its own: a file ending in
// one is fully read, while a torn tail — a crash mid-append — ends
// without one and is skipped like any other corrupt line. A file past
// maxDecisionLogBytes is read from its newest maxDecisionLogBytes: the
// window is seeked past the partial line it cuts in half, one warning
// names what the scan did not read, and the line numbers the other
// warnings carry count from the window's first line. A missing log is a
// fresh state dir, not a failure: no entries, no warnings. Any other
// read failure comes back as an error, fail closed: a hub that cannot
// read its history must say so, never report an empty one. Nothing is
// written and no ownership is asked: the follower serves this read
// (FR-013). d.mu is held.
func (d *Dispatcher) readDecisionLogLocked() (decisionLogRead, error) {
	f, err := os.Open(decisionsLogPath(d.o().StateDir))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return decisionLogRead{}, nil
		}
		return decisionLogRead{}, fmt.Errorf("read decision log: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return decisionLogRead{}, fmt.Errorf("read decision log: %w", err)
	}
	if st.Size() <= maxDecisionLogBytes {
		return d.scanDecisionLog(bufio.NewReaderSize(f, 64<<10))
	}
	// FR-015's degradation for a file past the scan's bound: read the
	// newest bytes, skip the rest, and say so once — through the seam
	// and back in the read, the same way a corrupt line is said. The
	// window is seeked past the partial line it cuts in half, so the
	// scan starts on a whole line, and the line numbers the warnings
	// carry count from that line.
	warn := fmt.Sprintf("decisions-log: the file is %d bytes, past the %d a scan reads; reading its newest bytes, skipping the rest", st.Size(), maxDecisionLogBytes)
	d.logger()("%s", warn)
	if _, err := f.Seek(st.Size()-maxDecisionLogBytes, io.SeekStart); err != nil {
		return decisionLogRead{}, fmt.Errorf("read decision log: %w", err)
	}
	br := bufio.NewReaderSize(f, 64<<10)
	skipPartialLine(br)
	read, err := d.scanDecisionLog(br)
	if err != nil {
		return decisionLogRead{}, err
	}
	read.warnings = append([]string{warn}, read.warnings...)
	return read, nil
}

// scanDecisionLog reads the log's lines from br — the whole file, or
// the newest window a capped read seeked to — and returns what one scan
// brings back: the entries whose lines parse and pass the shared bounds
// gate, one warning per line skipped, in line order. It is the loop body
// of readDecisionLogLocked, split out so the capped and the uncapped
// read share one scan: corruption is handled the same wherever the
// window starts. Read errors other than the EOF that ends a clean scan
// fail the whole read, fail closed like every read failure. d.mu is
// held.
func (d *Dispatcher) scanDecisionLog(br *bufio.Reader) (decisionLogRead, error) {
	var read decisionLogRead
	err := scanDecisionLogLines(br, func(line []byte, lineNo int) {
		if line == nil {
			warn := fmt.Sprintf("decisions-log: skipping line %d: longer than the %d bytes one entry can take", lineNo, maxDecisionLogLine)
			d.logger()("%s", warn)
			read.warnings = append(read.warnings, warn)
			return
		}
		var e DecisionLogEntry
		err := json.Unmarshal(line, &e)
		if err == nil {
			err = e.validate()
		}
		if err != nil {
			// research.md Decision 6's visible warning, rendered once:
			// the line number and the reason it was skipped, logged
			// through the seam and carried back for the read surfaces
			// that report it.
			warn := fmt.Sprintf("decisions-log: skipping corrupt entry line %d: %v", lineNo, err)
			d.logger()("%s", warn)
			read.warnings = append(read.warnings, warn)
			return
		}
		read.entries = append(read.entries, e)
	})
	if err != nil {
		return decisionLogRead{}, fmt.Errorf("read decision log: %w", err)
	}
	return read, nil
}

// scanDecisionLogLines reads newline-terminated lines from br and hands
// each to fn with its 1-based line number, counting from the first line
// the reader is positioned at. A line is delivered without its
// terminating newline, and the bytes past the last newline — a torn tail
// a crash left — are delivered like any other line, so the caller can
// skip them with a warning. A line longer than maxDecisionLogLine is
// delivered as nil: the caller warns and moves on rather than buffering
// a corrupt line whole. The line fn is handed may alias the reader's
// buffer — it is valid until fn returns — and json.Unmarshal copies
// whatever it keeps. Read failures other than the EOF that ends every
// file come back as the error; EOF itself is a clean end.
func scanDecisionLogLines(br *bufio.Reader, fn func(line []byte, lineNo int)) error {
	var (
		lineNo  int
		tooLong bool
		carry   []byte // the bytes of a line that outgrew the reader's buffer
	)
	for {
		chunk, err := br.ReadSlice('\n')
		switch {
		case err == nil:
			// The chunk ends in '\n': a complete line.
			lineNo++
			if tooLong {
				tooLong, carry = false, nil
				fn(nil, lineNo)
				continue
			}
			line := cappedLine(carry, chunk[:len(chunk)-1])
			carry = nil
			if line == nil {
				fn(nil, lineNo)
				continue
			}
			fn(line, lineNo)
		case errors.Is(err, bufio.ErrBufferFull):
			// The line outgrew the reader's buffer. Accumulate it up to
			// the line cap; past that, discard until its newline.
			carry, tooLong = carryOverlong(carry, chunk, tooLong)
		case errors.Is(err, io.EOF):
			// A clean end when nothing is pending; the bytes past the
			// last newline are a final torn line otherwise.
			line, clean := finalLine(carry, chunk, tooLong)
			if clean {
				return nil
			}
			lineNo++
			fn(line, lineNo)
			return nil
		default:
			return err
		}
	}
}

// finalLine decides what the log's last bytes deliver: nothing at all
// when the file ended clean (clean), and otherwise the capped final
// line — nil when that line was discarded as overlong (tooLong) or
// overran the cap on its own.
func finalLine(carry []byte, chunk []byte, tooLong bool) (line []byte, clean bool) {
	if len(chunk) == 0 && carry == nil && !tooLong {
		return nil, true
	}
	if tooLong {
		return nil, false
	}
	return cappedLine(carry, chunk), false
}

// carryOverlong accumulates the bytes of a line that outgrew the
// reader's buffer, up to the line cap; past that it turns the line over
// (tooLong) and drops what it carried, so the rest is discarded until
// the line's newline.
func carryOverlong(carry []byte, chunk []byte, tooLong bool) ([]byte, bool) {
	if tooLong {
		return carry, tooLong
	}
	carry = append(carry, chunk...)
	if len(carry) > maxDecisionLogLine {
		return nil, true
	}
	return carry, false
}

// cappedLine joins the bytes a long line accumulated in carry with its
// final chunk — the piece its newline or the file's end delivered —
// answering nil when the joined line passes maxDecisionLogLine. A line
// can cross the cap between the reader's buffer-full reads — its tail
// fits one buffer, so the accumulating branch never sees it pass — and
// the join is where that band ends: the caller warns and moves on, and
// a corrupt line is never buffered whole past the cap. The answer may
// alias carry or the reader's buffer, valid until the caller's next
// read.
func cappedLine(carry []byte, chunk []byte) []byte {
	line := chunk
	if carry != nil {
		carry = append(carry, chunk...)
		line = carry
	}
	if len(line) > maxDecisionLogLine {
		return nil
	}
	return line
}

// skipPartialLine discards the bytes before the reader's next newline —
// the front of the window a capped read seeked into, which cuts one line
// in half. It reads through the fixed reader buffer, so a partial line of
// any length is skipped without being held, and it stops at the first
// newline or the end of the file. Its errors are ignored: the scan that
// follows re-reads the same file and reports anything real.
func skipPartialLine(br *bufio.Reader) {
	for {
		_, err := br.ReadSlice('\n')
		if err == nil || errors.Is(err, io.EOF) || !errors.Is(err, bufio.ErrBufferFull) {
			return
		}
	}
}

// loadDecisionLogLocked is the boot pass over the durable log: one read
// through the same scan every reader takes, so the corruption it skips
// is said out loud at startup — once, through the seam, with the line
// and the reason (research.md Decision 6) — instead of waiting for the
// first list to surface it. Nothing is held: the list and the monotonic
// guard read the file again on every call, so a restart or a follower
// can never serve a copy a later append missed, and the 180-day window
// stays a property of the read path — there is no loaded copy for it to
// drift from (FR-009, FR-013, spec US1 AC3). A read that cannot happen
// is logged, never fatal — the log is a record, not a gate, and the
// append path fails closed on its own when it can't see the last
// moment. New calls it before the dispatcher is shared; d.mu need not
// be held.
func (d *Dispatcher) loadDecisionLogLocked() {
	read, err := d.readDecisionLogLocked()
	if err != nil {
		d.logger()("dispatch: the decision log couldn't be read at startup: %v", err)
		return
	}
	for _, warn := range read.warnings {
		d.logger()("%s", warn)
	}
}

// The observe path: how an outcome reaches an entry (FR-008). The hub
// calls the hook below once per refresh, right after the fetch returns
// and before the auto pass runs, handing it the items that fetch
// brought back — the base state the refresh already holds, so an
// observation costs no new GitHub calls (research.md Decision 4). An
// entry's outcome is marked only from evidence, and the evidence is
// narrow: the entry's kind must be a shared failure, the only kind
// whose Check is a name the base branch's failing checks can hold; the
// failure must have sat on the base branch at decision time
// (Facts.OnBase), on a commit the entry knows (Facts.BaseOID); and the
// refresh must show that branch moved past that commit with the check
// no longer failing on its latest one. Anything short of that leaves
// the outcome unknown — never a guess (FR-008, US4 AC3) — and an entry
// whose outcome is recorded keeps it: a reopened case settles into a
// new entry (US4 AC2), and the old one keeps what it observed. The
// matches are rewritten through the atomic path, so an outcome updates
// the entry where it lies instead of appending a second line under the
// same id, and a crash mid-rewrite leaves the old bytes whole.

// ObserveDecisionOutcomes marks every entry the refresh can now see an
// outcome for, and answers one line per entry marked, for the hub's
// log. It takes the dispatcher's mutex itself, the way RecordDecision
// does: the hub's fetch is its one caller, and it holds nothing. now is
// the moment the observation is stamped with — the hub's clock, landed
// in UTC, the form every timestamp the file carries takes. A read that
// cannot happen fails closed, the error surfaced and nothing marked,
// and a rewrite that fails leaves the old bytes in place, so the next
// refresh observes again. The return is nil, nil for a follower, which
// never writes the owner's state (FR-013).
func (d *Dispatcher) ObserveDecisionOutcomes(items []model.Item, now time.Time) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return nil, nil // a follower never writes the owner's state
	}
	read, err := d.readDecisionLogLocked()
	if err != nil {
		return nil, fmt.Errorf("observe decision outcomes: %w", err)
	}
	// The base state the refresh holds, one item per repo: every PR of a
	// repo carries its default branch's latest commit and the checks
	// failing there, stamped from one query (model.FetchBaseChecks), so
	// the first item that has one is the repo's answer. A repo with no
	// PR in the refresh — or one whose base fetch failed, leaving the
	// commit empty — is a repo this refresh says nothing about, and no
	// entry of it is marked.
	base := map[string]model.Item{}
	for _, it := range items {
		if it.Kind != model.KindPR || it.BaseOID == "" {
			continue
		}
		if _, ok := base[it.Repo]; !ok {
			base[it.Repo] = it
		}
	}
	observedAt := now.UTC()
	var msgs []string
	for i := range read.entries {
		e := &read.entries[i]
		if observeOutcome(e, base, observedAt) {
			msgs = append(msgs, fmt.Sprintf("decision %s observed %s", e.CaseID, OutcomeCheckPassed))
		}
	}
	if len(msgs) == 0 {
		return nil, nil
	}
	if err := d.rewriteDecisionLogLocked(read.entries); err != nil {
		return nil, fmt.Errorf("observe decision outcomes: %w", err)
	}
	return msgs, nil
}

// observeOutcome marks one entry's outcome from the base state the
// refresh holds, answering whether it marked, so the caller collects one
// line per entry marked. The checks are FR-008's narrow evidence, in
// order: an outcome already recorded stays, the entry must be a shared
// failure that sat on the base at a commit the entry knows, and the
// refresh must show the branch moved past that commit with the check no
// longer failing on its latest one. Anything short of the evidence
// leaves the entry's unknown as it was — never a guess.
func observeOutcome(e *DecisionLogEntry, base map[string]model.Item, observedAt time.Time) bool {
	// An outcome already recorded stays: re-observing would restamp
	// the entry a reopened case must keep as it was (US4 AC2).
	if e.Outcome != "" && e.Outcome != OutcomeUnknown {
		return false
	}
	// Only a shared failure's check is a name the base's failing
	// checks can hold; the other kinds carry a PR number or a tag
	// in Check, whose absence from the base says nothing. And the
	// failure must have sat on the base at decision time, on a
	// commit the entry knows — a check that wasn't failing there
	// can't be observed passing there, and marking it passed anyway
	// would be the guess FR-008 forbids.
	if e.Kind != CaseSharedFailure || !e.Facts.OnBase || e.Facts.BaseOID == "" {
		return false
	}
	it, ok := base[e.Repo]
	if !ok || it.BaseOID == e.Facts.BaseOID || slices.Contains(it.BaseFailing, e.Check) {
		// No item of the repo, a base that hasn't moved past the
		// decision's commit, or a check still failing there: no
		// evidence, no outcome.
		return false
	}
	at := observedAt
	e.Outcome = OutcomeCheckPassed
	e.ObservedAt = &at
	return true
}

// The list path: how a Filter is answered. FR-011's readers — the hub
// RPC, the CLI command, the MCP tool — all reduce to one Filter, and
// this is the one place that applies it. The scan's whole entries come
// back as a page: newest first, the order every reader answers in;
// inside the 180-day window on decided_at, inclusive at both edges and
// never passed at the retention floor, so nothing older than 180 days
// returns on any path (FR-009); every match term conjunctive, a repo
// and a case id that disagree selecting the empty set with no error
// (research.md Decision 7); and the page carved by limit and offset
// after the total is counted. Nothing here writes and no ownership is
// asked: a follower serves the list the way it serves the scan
// (FR-013).

// DecisionLogPage is one page of a filtered read of the log: the
// entries a query matched, newest first and already paged; how many
// matched in all, before the page was carved; and the corrupt-line
// warnings the scan beneath raised, carried back for the surfaces that
// report them (the hub RPC's warnings field).
type DecisionLogPage struct {
	// Entries is the page: the matched entries, newest first, inside
	// limit and past offset.
	Entries []DecisionLogEntry
	// Total is how many entries matched in all — every match term and
	// the window applied, limit and offset not.
	Total int
	// Warnings is one rendered warning per corrupt line the scan
	// skipped while gathering the entries, in line order.
	Warnings []string
}

// filterDecisions applies a validated Filter to the log's entries and
// returns the page it selects. entries arrive in disk order — oldest
// first, newest last, the order the scan returns and the monotonic
// guard maintains at every append — and the page comes back newest
// first: one reversal of that order, the settlement sequence the guard
// keeps honest. The window bounds decided_at inclusively —
// now-180d ≤ decided_at ≤ until, with the 180-day floor never passed
// even when Since asks for more, so entries older than retention match
// nothing on any path (FR-009). Every match term applies
// conjunctively: repo exact, case id exact — a case id whose repo
// disagrees with the repo term selects the empty set with no error,
// never a cross-repo leak (research.md Decision 7) — settled_by exact
// against what the entry recorded, and outcome through
// outcomeMatches, its one equivalence. Offset skips into the
// newest-first matches before the page begins and limit caps what the
// page carries; total counts the matches before either touched
// anything. f must have passed validate: the window, limit and offset
// resolution here trust the bounds it already held.
func filterDecisions(entries []DecisionLogEntry, f Filter, now time.Time) (paged []DecisionLogEntry, total int) {
	since, until := f.window(now)
	var matched []DecisionLogEntry
	for _, e := range entries {
		// The window first: it is the bound every entry must pass,
		// whatever else the query asks for.
		if e.DecidedAt.Before(since) || e.DecidedAt.After(until) {
			continue
		}
		if f.Repo != "" && e.Repo != f.Repo {
			continue
		}
		if f.CaseID != "" && e.CaseID != f.CaseID {
			continue
		}
		if f.SettledBy != "" && e.SettledBy != f.SettledBy {
			continue
		}
		if f.Outcome != "" && !outcomeMatches(e.Outcome, f.Outcome) {
			continue
		}
		matched = append(matched, e)
	}
	// Newest first: disk order is oldest-first, so one reversal is the
	// list's order — the newest settlement leads the page.
	slices.Reverse(matched)
	total = len(matched)
	if f.Offset < total {
		paged = matched[f.Offset:]
		if n := f.listLimit(); n < len(paged) {
			paged = paged[:n]
		}
	}
	return paged, total
}

// outcomeMatches is the outcome term's equality. Absent and unknown are
// the same never-guessed state on an entry (FR-008), so a filter asking
// for unknown matches both; every observed outcome matches itself
// exactly. filterOutcome is never empty here — the term only asks once
// something is asked for.
func outcomeMatches(entryOutcome, filterOutcome string) bool {
	if entryOutcome == "" {
		entryOutcome = OutcomeUnknown
	}
	return entryOutcome == filterOutcome
}

// listDecisionsLocked answers one Filter against the log: the filter's
// bounds first — the guard order every bounds check in this package
// takes, so a bad query is refused before any file is read (ErrBadFilter,
// mapped by its readers the way ErrBadCaseID's are) — then the scan,
// then filterDecisions over what the scan brought back, with the
// scan's warnings riding along for the surfaces that report them. now
// is the moment the window measures against: the hub passes the
// current moment, a test a fixed one. Nothing is written and no
// ownership is asked: the follower serves this list the way it serves
// the scan (FR-013). d.mu is held.
func (d *Dispatcher) listDecisionsLocked(f Filter, now time.Time) (DecisionLogPage, error) {
	if err := f.validate(); err != nil {
		return DecisionLogPage{}, fmt.Errorf("list decisions: %w", err)
	}
	read, err := d.readDecisionLogLocked()
	if err != nil {
		return DecisionLogPage{}, fmt.Errorf("list decisions: %w", err)
	}
	entries, total := filterDecisions(read.entries, f, now)
	return DecisionLogPage{Entries: entries, Total: total, Warnings: read.warnings}, nil
}

// ListDecisions answers one Filter against the log for the readers
// beyond this package — the hub's RPC, the CLI command, the MCP tool,
// which all reduce to it (FR-011, FR-012). It is the read path's one
// entry point: it takes the dispatcher's mutex itself, where the
// locked variant above expects the caller to hold it, and it measures
// the window against the current moment, the one a live reader asking
// for the last 180 days is owed (FR-009). Nothing is written and no
// ownership is asked: a follower serves the list the way it serves the
// scan (FR-013).
func (d *Dispatcher) ListDecisions(f Filter) (DecisionLogPage, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.listDecisionsLocked(f, time.Now())
}

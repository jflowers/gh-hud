package dispatch

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jflowers/gh-hud/internal/model"
)

// baseEntry mints a fully-populated entry for the table tests: every
// field set, every facts sub-field non-zero, so a case only breaks what
// its mutation touches.
func baseEntry() DecisionLogEntry {
	return newDecisionLogEntry(Case{
		ID:        caseID(CaseSharedFailure, "acme/app", "ci"),
		Kind:      CaseSharedFailure,
		Repo:      "acme/app",
		Check:     "ci",
		CaseFacts: CaseFacts{PRs: []int{40, 41}, OnBase: true, BaseOID: "abc123def", Stamp: "head-1"},
	})
}

func TestNewDecisionLogEntry_CopiesCaseIdentity(t *testing.T) {
	c := Case{
		ID:        caseID(CaseSharedFailure, "acme/app", "lint"),
		Kind:      CaseSharedFailure,
		Repo:      "acme/app",
		Check:     "lint",
		CaseFacts: CaseFacts{PRs: []int{7}, OnBase: false, BaseOID: "def456", Stamp: "head-2"},
	}
	e := newDecisionLogEntry(c)
	if e.CaseID != "shared_failure|acme/app|lint" {
		t.Errorf("CaseID = %q, want %q", e.CaseID, "shared_failure|acme/app|lint")
	}
	if e.Kind != CaseSharedFailure {
		t.Errorf("Kind = %q, want %q", e.Kind, CaseSharedFailure)
	}
	if e.Repo != "acme/app" {
		t.Errorf("Repo = %q, want %q", e.Repo, "acme/app")
	}
	if e.Check != "lint" {
		t.Errorf("Check = %q, want %q", e.Check, "lint")
	}
	if len(e.Facts.PRs) != 1 || e.Facts.PRs[0] != 7 {
		t.Errorf("Facts.PRs = %v, want [7]", e.Facts.PRs)
	}
	if e.Facts.OnBase {
		t.Error("Facts.OnBase = true, want false")
	}
	if e.Facts.BaseOID != "def456" {
		t.Errorf("Facts.BaseOID = %q, want %q", e.Facts.BaseOID, "def456")
	}
	if e.Facts.Stamp != "head-2" {
		t.Errorf("Facts.Stamp = %q, want %q", e.Facts.Stamp, "head-2")
	}
	// The id is a minted uuid v4: uuid-shaped, with the version nibble
	// fixed at 4 (data-model.md: ULID/uuid v4, unique per entry).
	if !uuidShape(e.ID) {
		t.Errorf("ID = %q, want a uuid-shaped id", e.ID)
	}
	if e.ID[14] != '4' {
		t.Errorf("ID = %q, want version 4 at offset 14", e.ID)
	}
}

func TestNewDecisionLogEntry_ClonesPRs(t *testing.T) {
	prs := []int{40, 41}
	e := newDecisionLogEntry(Case{
		ID:        caseID(CaseSharedFailure, "acme/app", "ci"),
		Kind:      CaseSharedFailure,
		Repo:      "acme/app",
		Check:     "ci",
		CaseFacts: CaseFacts{PRs: prs},
	})
	// The case keeps moving after a settlement; the entry must not.
	prs[0] = 99
	if e.Facts.PRs[0] != 40 {
		t.Errorf("Facts.PRs[0] = %d, want 40: the entry aliases the case's slice", e.Facts.PRs[0])
	}
}

func TestNewDecisionLogEntry_MintsUniqueIDs(t *testing.T) {
	c := Case{
		ID:    caseID(CaseSharedFailure, "acme/app", "ci"),
		Kind:  CaseSharedFailure,
		Repo:  "acme/app",
		Check: "ci",
	}
	seen := make(map[string]bool)
	for range 100 {
		e := newDecisionLogEntry(c)
		if seen[e.ID] {
			t.Fatalf("ID %q minted twice: entries must be unique per settlement", e.ID)
		}
		seen[e.ID] = true
	}
}

func TestNewDecisionLogEntry_StampsTheSettlementMoment(t *testing.T) {
	// The bracket is exact, never a timing bet: the mint takes its stamp
	// between two reads of the same clock, so the stamp must land inside
	// them.
	before := time.Now().UTC()
	e := newDecisionLogEntry(Case{
		ID:    caseID(CaseSharedFailure, "acme/app", "ci"),
		Kind:  CaseSharedFailure,
		Repo:  "acme/app",
		Check: "ci",
	})
	after := time.Now().UTC()
	if e.DecidedAt.IsZero() {
		t.Fatal("DecidedAt = zero, want the settlement moment stamped")
	}
	if e.DecidedAt.Location() != time.UTC {
		t.Errorf("DecidedAt location = %v, want UTC: data-model.md fixes RFC3339Nano UTC", e.DecidedAt.Location())
	}
	if e.DecidedAt.Before(before) || e.DecidedAt.After(after) {
		t.Errorf("DecidedAt = %v, want it inside the mint bracket [%v, %v]", e.DecidedAt, before, after)
	}
	// Nothing is observed at settlement, so the observation pair starts
	// absent — an outcome is never guessed (FR-008) — and the minted
	// entry passes the gate exactly as the write path will send it.
	if e.Outcome != "" {
		t.Errorf("Outcome = %q, want absent at settlement", e.Outcome)
	}
	if e.ObservedAt != nil {
		t.Errorf("ObservedAt = %v, want nil until an outcome is observed", *e.ObservedAt)
	}
	if err := e.validate(); err != nil {
		t.Errorf("validate() = %v, want nil: the minted stamp must pass the gate", err)
	}
}

func TestDecisionLogEntry_Validate_AcceptsBoundedIdentity(t *testing.T) {
	t.Run("minted entry", func(t *testing.T) {
		if err := baseEntry().validate(); err != nil {
			t.Errorf("validate() = %v, want nil", err)
		}
	})
	t.Run("case id at the 512-rune bound", func(t *testing.T) {
		// 14 + 1 + 494 + 1 + 2 = 512 runes — multibyte, so a byte count
		// would overcount it and break the bound's meaning.
		repo := strings.Repeat("é", 494)
		e := newDecisionLogEntry(Case{
			ID:    caseID(CaseSharedFailure, repo, "ci"),
			Kind:  CaseSharedFailure,
			Repo:  repo,
			Check: "ci",
		})
		if err := e.validate(); err != nil {
			t.Errorf("validate() = %v, want nil at exactly maxCaseID runes", err)
		}
	})
}

func TestDecisionLogEntry_Validate_RejectsBadIdentity(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(*DecisionLogEntry)
		wantErr []error
	}{
		{
			name:    "empty id",
			mutate:  func(e *DecisionLogEntry) { e.ID = "" },
			wantErr: []error{errBadDecisionLogEntry},
		},
		{
			name:    "empty kind",
			mutate:  func(e *DecisionLogEntry) { e.Kind = "" },
			wantErr: []error{errBadDecisionLogEntry},
		},
		{
			name:    "empty repo",
			mutate:  func(e *DecisionLogEntry) { e.Repo = "" },
			wantErr: []error{errBadDecisionLogEntry},
		},
		{
			name:    "empty check",
			mutate:  func(e *DecisionLogEntry) { e.Check = "" },
			wantErr: []error{errBadDecisionLogEntry},
		},
		{
			name:    "empty case id",
			mutate:  func(e *DecisionLogEntry) { e.CaseID = "" },
			wantErr: []error{errBadDecisionLogEntry, ErrBadCaseID},
		},
		{
			name:    "case id over the 512-rune bound",
			mutate:  func(e *DecisionLogEntry) { e.CaseID = strings.Repeat("a", maxCaseID+1) },
			wantErr: []error{errBadDecisionLogEntry, ErrBadCaseID},
		},
		{
			name:    "case id with a newline",
			mutate:  func(e *DecisionLogEntry) { e.CaseID = "shared_failure|acme/app|ci\n" },
			wantErr: []error{errBadDecisionLogEntry, ErrBadCaseID},
		},
		{
			name:    "case id with a control character",
			mutate:  func(e *DecisionLogEntry) { e.CaseID = "shared_failure|acme/app|ci\x00" },
			wantErr: []error{errBadDecisionLogEntry, ErrBadCaseID},
		},
		{
			name:    "case id disagreeing with kind|repo|check",
			mutate:  func(e *DecisionLogEntry) { e.CaseID = caseID(CaseSharedFailure, "acme/other", "ci") },
			wantErr: []error{errBadDecisionLogEntry},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := baseEntry()
			tt.mutate(&e)
			err := e.validate()
			if err == nil {
				t.Fatalf("validate() = nil, want an error")
			}
			for _, want := range tt.wantErr {
				if !errors.Is(err, want) {
					t.Errorf("validate() = %v, want an error matching %v", err, want)
				}
			}
		})
	}
}

func TestDecisionLogEntry_Validate_AcceptsStampedMoments(t *testing.T) {
	tests := []struct {
		name      string
		decidedAt time.Time
	}{
		{"nanosecond precision", time.Date(2026, 12, 28, 10, 30, 0, 123456789, time.UTC)},
		{"RFC3339's year zero", time.Date(0, 1, 1, 0, 0, 0, 0, time.UTC)},
		{"RFC3339's last in-range year", time.Date(9999, 12, 31, 23, 59, 59, 999999999, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := baseEntry()
			e.DecidedAt = tt.decidedAt
			if err := e.validate(); err != nil {
				t.Errorf("validate() = %v, want nil", err)
			}
		})
	}
}

func TestDecisionLogEntry_Validate_RejectsBadDecidedAt(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*DecisionLogEntry)
	}{
		{"unstamped", func(e *DecisionLogEntry) { e.DecidedAt = time.Time{} }},
		{"stamped in a fixed zone, not UTC", func(e *DecisionLogEntry) {
			// A fixed zone names the same kind of drift a Local stamp
			// carries, without depending on the machine's own zone.
			e.DecidedAt = time.Date(2026, 12, 28, 10, 30, 0, 0, time.FixedZone("+01:00", 3600))
		}},
		{"year past RFC3339's range", func(e *DecisionLogEntry) {
			// Formats, but never parses back — the round-trip bound is
			// what keeps the line's form honest, not just its presence.
			e.DecidedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := baseEntry()
			tt.mutate(&e)
			err := e.validate()
			if !errors.Is(err, errBadDecisionLogEntry) {
				t.Errorf("validate() = %v, want the bounds refusal", err)
			}
		})
	}
}

func TestDecisionLogEntry_Validate_ObservedAtRequiresAKnownOutcome(t *testing.T) {
	// data-model.md: "observed_at nil when outcome unknown" — absent and
	// OutcomeUnknown are the same never-guessed state, so the pairing
	// runs both ways: an observation time on either is a fabricated
	// observation.
	observed := time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		outcome  string
		observed *time.Time
		wantErr  bool
	}{
		{"nil while the outcome is absent", "", nil, false},
		{"nil while the outcome is unknown", OutcomeUnknown, nil, false},
		{"set once the outcome is observed", OutcomeCheckPassed, &observed, false},
		{"set while the outcome is absent", "", &observed, true},
		{"set while the outcome is unknown", OutcomeUnknown, &observed, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := baseEntry()
			e.Outcome = tt.outcome
			e.ObservedAt = tt.observed
			err := e.validate()
			if tt.wantErr && !errors.Is(err, errBadDecisionLogEntry) {
				t.Errorf("validate() = %v, want the bounds refusal", err)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("validate() = %v, want nil", err)
			}
		})
	}
}

func TestDecisionLogEntry_Validate_HoldsTheVerdictValueSets(t *testing.T) {
	// FR-004's settler is one of three values, FR-007's settlement one
	// of four. The entry may carry neither yet — the settlement capture
	// stamps them, and the mint that cannot know a verdict still passes
	// the gate — but what either carries must be a value its set knows:
	// a hand-edited fourth settler or fifth verdict reads as corrupt,
	// never as history. Both sets answer to one table because both
	// fields live under the same rule.
	sets := []struct {
		name   string
		set    func(*DecisionLogEntry, string)
		accept []string
		refuse []string
		probe  string
	}{
		{
			name:   "settled_by",
			set:    func(e *DecisionLogEntry, v string) { e.SettledBy = v },
			accept: []string{"", SettledByOwner, SettledByCouncil, SettledByRule},
			refuse: []string{"committee", "Owner", "owner "},
			probe:  "owner\n" + strings.Repeat("x", 100),
		},
		{
			// different_choice sits outside the accept list because it
			// can't ride a bare entry: the override is a verdict against
			// a proposal, so the value implies a shape — proposal and
			// applied both present — and the settlement-shapes test
			// holds its acceptance with that shape installed, and its
			// refusal without it.
			name:   "settlement",
			set:    func(e *DecisionLogEntry, v string) { e.Settlement = v },
			accept: []string{"", SettlementApproved, SettlementRejected, SettlementApplied},
			refuse: []string{"accepted", "Approved", "approved "},
			probe:  "approved\n" + strings.Repeat("x", 100),
		},
	}
	for _, s := range sets {
		for _, v := range s.accept {
			e := baseEntry()
			s.set(&e, v)
			if err := e.validate(); err != nil {
				t.Errorf("validate() with %s %q = %v, want nil", s.name, v, err)
			}
		}
		for _, v := range s.refuse {
			e := baseEntry()
			s.set(&e, v)
			if !errors.Is(e.validate(), errBadDecisionLogEntry) {
				t.Errorf("validate() with %s %q = nil, want the bounds refusal", s.name, v)
			}
		}
		// A rejected value may hold anything; the error carries the
		// quoted, cut form AuditEcho gives, never the raw bytes — a
		// real newline in the error means the value leaked unquoted.
		e := baseEntry()
		s.set(&e, s.probe)
		err := e.validate()
		if err == nil {
			t.Fatalf("%s: validate() = nil, want the bounds refusal", s.name)
		}
		if strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: validate() = %q, want the rejected value escaped, never raw", s.name, err)
		}
	}
}

func TestDecisionLogEntry_Validate_HoldsTheFR004Pairing(t *testing.T) {
	// FR-004 pairs who settled with how: the owner's settlement is a
	// verdict against the proposal — approved, rejected or the
	// different_choice override — and a rule or the council settles by
	// applying, with no owner verdict to record. That pairing is the
	// owner's distinct identity in the log (Constitution I: the owner's
	// act and automation's act are different acts), so a pair that
	// crosses is a conflation the gate refuses — on the write path it
	// never reaches the file, and on the read path it reads as corrupt,
	// never as history.
	pairs := []struct {
		settledBy  string
		settlement string
		ok         bool
		// shape installs what the settlement's value implies, for the
		// values a bare entry can no longer carry: different_choice is a
		// verdict against a proposal, so its rows carry both sides of
		// the choice — for the pairs that pass, because the shape is
		// part of passing; for the pairs the pairing refuses, so the
		// refusal is the crossing's alone, not a missing side's. The
		// settlement-shapes test holds the refusal when either side is
		// absent.
		shape func(*DecisionLogEntry)
	}{
		{SettledByOwner, SettlementApproved, true, nil},
		{SettledByOwner, SettlementRejected, true, nil},
		{SettledByOwner, SettlementDifferentChoice, true, installDifferentChoice},
		{SettledByCouncil, SettlementApplied, true, nil},
		{SettledByRule, SettlementApplied, true, nil},
		{SettledByOwner, SettlementApplied, false, nil},
		{SettledByCouncil, SettlementApproved, false, nil},
		{SettledByCouncil, SettlementRejected, false, nil},
		{SettledByCouncil, SettlementDifferentChoice, false, installDifferentChoice},
		{SettledByRule, SettlementApproved, false, nil},
		{SettledByRule, SettlementRejected, false, nil},
		{SettledByRule, SettlementDifferentChoice, false, installDifferentChoice},
	}
	for _, p := range pairs {
		e := baseEntry()
		e.SettledBy, e.Settlement = p.settledBy, p.settlement
		if p.shape != nil {
			p.shape(&e)
		}
		err := e.validate()
		if p.ok && err != nil {
			t.Errorf("validate() with %s/%s = %v, want nil", p.settledBy, p.settlement, err)
		}
		if !p.ok && !errors.Is(err, errBadDecisionLogEntry) {
			t.Errorf("validate() with %s/%s = %v, want the conflation refusal", p.settledBy, p.settlement, err)
		}
	}
	// Either field alone still passes: the mint stamps neither, and the
	// settlement capture fills both in before anything reaches the file.
	onlyWho := baseEntry()
	onlyWho.SettledBy = SettledByOwner
	if err := onlyWho.validate(); err != nil {
		t.Errorf("validate() with %s alone = %v, want nil", SettledByOwner, err)
	}
	onlyHow := baseEntry()
	onlyHow.Settlement = SettlementApplied
	if err := onlyHow.validate(); err != nil {
		t.Errorf("validate() with %s alone = %v, want nil", SettlementApplied, err)
	}
}

// installDifferentChoice gives e both sides of a different choice: the
// proposal the owner's verdict was different from, frozen as the
// capture freezes it, and the different decision that verdict put in
// force. US2 AC3's override is a verdict against a proposal that
// applied something else, so wherever the settlement carries the
// value, the shape travels with it.
func installDifferentChoice(e *DecisionLogEntry) {
	snapshot := newProposalSnapshot(baseProposal())
	e.Proposal = &snapshot
	e.Applied = &Decision{
		Case:    e.CaseID,
		Kind:    DecideLinkFix,
		FixPR:   42,
		Summary: "link #42 to #40",
		By:      "owner",
	}
}

// installApplied gives e the decision an approval accepted, the shape
// every applied-carrying settlement but the rejection installs: the
// link_fix twin of baseProposal's escalate, what the owner's different
// choice test puts in force and the forged rejection below claims.
func installApplied(e *DecisionLogEntry) {
	e.Applied = &Decision{
		Case:    e.CaseID,
		Kind:    DecideLinkFix,
		FixPR:   42,
		Summary: "link #42 to #40",
		By:      "owner",
	}
}

// shapeRow is one case of a settlement-shape table: the shape closure
// installs the settlement value and the shape that value implies, the
// mutation breaks or proves it, and ok is whether validate must accept
// the result.
type shapeRow struct {
	name   string
	shape  func(*DecisionLogEntry)
	mutate func(*DecisionLogEntry)
	ok     bool
}

// runShapeRows holds the settlement-shape table against the gate: each
// row starts from the owner's entry, installs the settlement's shape,
// then applies the row's own mutation, and validate's answer is held —
// nil where ok, the bounds refusal where not. The shapes share it
// (US2 AC2, US2 AC3) because each proves its rows the same way: what
// the settlement value carries, and what it must not.
func runShapeRows(t *testing.T, rows []shapeRow) {
	t.Helper()
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			e := baseEntry()
			e.SettledBy = SettledByOwner
			tt.shape(&e)
			tt.mutate(&e)
			err := e.validate()
			if tt.ok && err != nil {
				t.Errorf("validate() = %v, want nil", err)
			}
			if !tt.ok && !errors.Is(err, errBadDecisionLogEntry) {
				t.Errorf("validate() = %v, want the bounds refusal", err)
			}
		})
	}
}

func TestDecisionLogEntry_Validate_HoldsTheSettlementShapes(t *testing.T) {
	// US2 AC3: a different_choice is a verdict against a proposal, so
	// the entry must carry both sides of the choice — the proposal as
	// emitted, the thing the owner's verdict was different from
	// (FR-003), and the different decision that verdict put in force
	// (FR-005). US2 AC2: a rejection is the verdict that puts no
	// decision in force, so the entry must record that nothing was
	// applied — Applied nil, the data model's explicit record
	// (FR-005). An entry missing a side of its choice, or a rejection
	// claiming an applied decision, is a half-recorded or contradictory
	// verdict: it never reaches the file on the write path, and the
	// read path reads it as corrupt, never as history. The shapes are
	// the settlement values', not the pairing's — they fire on the
	// value alone — so entries whose settler is absent still pass with
	// the shapes intact, the either-field-alone convention the pairing
	// test above holds, and an approval carrying the same decision is
	// a shape neither leg touches.
	differentChoice := func(e *DecisionLogEntry) {
		e.Settlement = SettlementDifferentChoice
		installDifferentChoice(e)
	}
	rejected := func(e *DecisionLogEntry) { e.Settlement = SettlementRejected }
	runShapeRows(t, []shapeRow{
		{"a different choice with both sides", differentChoice, func(e *DecisionLogEntry) {}, true},
		{"a different choice with no proposal to be different from", differentChoice, func(e *DecisionLogEntry) { e.Proposal = nil }, false},
		{"a different choice that applied nothing", differentChoice, func(e *DecisionLogEntry) { e.Applied = nil }, false},
		{"a different choice with no settler recorded", differentChoice, func(e *DecisionLogEntry) { e.SettledBy = "" }, true},
		{"a rejection with nothing applied", rejected, func(e *DecisionLogEntry) {}, true},
		{"a rejection that claims something was applied", rejected, func(e *DecisionLogEntry) { installApplied(e) }, false},
		{"a rejection with no settler recorded", rejected, func(e *DecisionLogEntry) { e.SettledBy = "" }, true},
		{"an approval of the same decision", func(e *DecisionLogEntry) {
			e.Settlement = SettlementApproved
			installApplied(e)
		}, func(e *DecisionLogEntry) {}, true},
	})
}

func TestDecisionLogEntry_Validate_HoldsRunIDBounds(t *testing.T) {
	// data-model.md's validation: run ids are ID-like — non-empty, no
	// whitespace — and never existence-checked. A link whose run sits
	// in no snapshot at all is still a valid link, a run's retention
	// being independent of the decision's; only the shape of the id
	// itself is the gate's to refuse, and the refusal names the
	// position, never the id.
	tests := []struct {
		name    string
		runIDs  []string
		wantErr bool
	}{
		{"no run ids", nil, false},
		{"an empty slice", []string{}, false},
		{"id-like ids", []string{"luna|gh-hud-1|2026-12-28T10:30:00Z", "gannet|ops-7|2026-12-28T09:00:00.5Z"}, false},
		{"a run id that exists nowhere — no existence check", []string{"luna|gone|2020-01-01T00:00:00Z"}, false},
		{"an empty id among good ones", []string{"luna|gh-hud-1|2026-12-28T10:30:00Z", ""}, true},
		{"an id with a space", []string{"luna gh-hud-1"}, true},
		{"an id with a tab", []string{"luna\tgh-hud-1"}, true},
		{"an id with a newline", []string{"luna\ngh-hud-1"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := baseEntry()
			e.RunIDs = tt.runIDs
			err := e.validate()
			if tt.wantErr && !errors.Is(err, errBadDecisionLogEntry) {
				t.Errorf("validate() = %v, want the bounds refusal", err)
			}
			if !tt.wantErr && err != nil {
				t.Errorf("validate() = %v, want nil", err)
			}
		})
	}
}

func TestDecisionLogEntry_MarshalsToDataModelShape(t *testing.T) {
	e := baseEntry()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf(".Unmarshal(marshalled entry) = %v, want nil (entry: %s)", err, b)
	}
	for _, key := range []string{"id", "case_id", "kind", "repo", "check", "facts", "decided_at"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("marshalled entry %s is missing key %q", b, key)
		}
	}
	if raw["id"] != e.ID {
		t.Errorf("marshalled id = %v, want %q", raw["id"], e.ID)
	}
	if raw["case_id"] != "shared_failure|acme/app|ci" {
		t.Errorf("marshalled case_id = %v, want %q", raw["case_id"], "shared_failure|acme/app|ci")
	}
	if raw["kind"] != "shared_failure" {
		t.Errorf("marshalled kind = %v, want %q", raw["kind"], "shared_failure")
	}
	facts, ok := raw["facts"].(map[string]any)
	if !ok {
		t.Fatalf("marshalled facts = %v, want a nested object", raw["facts"])
	}
	prs, ok := facts["prs"].([]any)
	if !ok || len(prs) != 2 || prs[0] != float64(40) || prs[1] != float64(41) {
		t.Errorf("marshalled facts.prs = %v, want [40 41]", facts["prs"])
	}
	if facts["on_base"] != true {
		t.Errorf("marshalled facts.on_base = %v, want true", facts["on_base"])
	}
	if facts["base_oid"] != "abc123def" {
		t.Errorf("marshalled facts.base_oid = %v, want %q", facts["base_oid"], "abc123def")
	}
	if facts["stamp"] != "head-1" {
		t.Errorf("marshalled facts.stamp = %v, want %q", facts["stamp"], "head-1")
	}
	// The moment marshals as the RFC3339Nano form data-model.md fixes —
	// the exact string time.Time's own JSON encoder would write.
	if got, want := raw["decided_at"], e.DecidedAt.Format(time.RFC3339Nano); got != want {
		t.Errorf("marshalled decided_at = %v, want %q", got, want)
	}
	// Nothing is observed at settlement, so the observation pair stays
	// off the line (data-model.md: outcome "unknown initially/absent").
	if _, ok := raw["outcome"]; ok {
		t.Errorf("marshalled entry %s carries outcome %v, want it absent", b, raw["outcome"])
	}
	if _, ok := raw["observed_at"]; ok {
		t.Errorf("marshalled entry %s carries observed_at %v, want it absent", b, raw["observed_at"])
	}
}

func TestDecisionLogEntry_MarshalsTheObservedOutcome(t *testing.T) {
	// The shape an observed entry carries: outcome named, observation
	// timed — the pairing validate holds, marshaled in the same
	// RFC3339Nano form the settlement moment takes.
	observed := time.Date(2026, 12, 28, 11, 0, 0, 0, time.UTC)
	e := baseEntry()
	e.Outcome = OutcomeCheckPassed
	e.ObservedAt = &observed
	if err := e.validate(); err != nil {
		t.Fatalf("validate() = %v, want nil: a known outcome may carry a moment", err)
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf(".Unmarshal(marshalled entry) = %v, want nil (entry: %s)", err, b)
	}
	if raw["outcome"] != OutcomeCheckPassed {
		t.Errorf("marshalled outcome = %v, want %q", raw["outcome"], OutcomeCheckPassed)
	}
	if got, want := raw["observed_at"], observed.Format(time.RFC3339Nano); got != want {
		t.Errorf("marshalled observed_at = %v, want %q", got, want)
	}
}

func TestDecisionLogEntry_MarshalsSettledByAndRunIDs(t *testing.T) {
	// The settlement links ride the data-model's tags — settled_by,
	// run_ids — and stay off the line entirely while empty: the same
	// when-present shape the rest of the entry's optional fields carry.
	e := baseEntry()
	e.SettledBy = SettledByOwner
	e.RunIDs = []string{"luna|gh-hud-1|2026-12-28T10:30:00Z"}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf(".Unmarshal(marshalled entry) = %v, want nil (entry: %s)", err, b)
	}
	if raw["settled_by"] != SettledByOwner {
		t.Errorf("marshalled settled_by = %v, want %q", raw["settled_by"], SettledByOwner)
	}
	ids, ok := raw["run_ids"].([]any)
	if !ok || len(ids) != 1 || ids[0] != "luna|gh-hud-1|2026-12-28T10:30:00Z" {
		t.Errorf("marshalled run_ids = %v, want the one id", raw["run_ids"])
	}
	// A minted entry carries neither yet: both keys stay off the line.
	empty, err := json.Marshal(baseEntry())
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	var rawEmpty map[string]any
	if err := json.Unmarshal(empty, &rawEmpty); err != nil {
		t.Fatalf(".Unmarshal(marshalled entry) = %v, want nil (entry: %s)", err, empty)
	}
	for _, key := range []string{"settled_by", "run_ids"} {
		if _, ok := rawEmpty[key]; ok {
			t.Errorf("marshalled entry %s carries %s = %v, want it absent", empty, key, rawEmpty[key])
		}
	}
}

func TestDecisionLogEntry_MarshalsSettlementAndApplied(t *testing.T) {
	// The verdict and the applied decision ride the data-model's tags —
	// settlement, applied — and stay off the line entirely while empty:
	// a nil applied is the explicit record that nothing was (FR-005).
	// The applied decision itself links nothing: what a run's Record
	// carries — Epic, Pipeline, PipelineReason, Prompt, PieceVerdict —
	// never rides an entry, which holds run ids only (FR-006).
	e := baseEntry()
	e.Settlement = SettlementDifferentChoice
	e.Applied = &Decision{
		Case:    e.CaseID,
		Kind:    DecideLinkFix,
		FixPR:   42,
		Summary: "link #42 to #40",
		Options: []string{"link"},
	}
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf(".Unmarshal(marshalled entry) = %v, want nil (entry: %s)", err, b)
	}
	if raw["settlement"] != SettlementDifferentChoice {
		t.Errorf("marshalled settlement = %v, want %q", raw["settlement"], SettlementDifferentChoice)
	}
	applied, ok := raw["applied"].(map[string]any)
	if !ok {
		t.Fatalf("marshalled applied = %v, want an object (entry: %s)", raw["applied"], b)
	}
	if applied["kind"] != string(DecideLinkFix) {
		t.Errorf("marshalled applied.kind = %v, want %q", applied["kind"], DecideLinkFix)
	}
	if applied["fix_pr"] != float64(42) {
		t.Errorf("marshalled applied.fix_pr = %v, want 42", applied["fix_pr"])
	}
	if applied["summary"] != "link #42 to #40" {
		t.Errorf("marshalled applied.summary = %v, want %q", applied["summary"], "link #42 to #40")
	}
	opts, ok := applied["options"].([]any)
	if !ok || len(opts) != 1 || opts[0] != "link" {
		t.Errorf("marshalled applied.options = %v, want the one option", applied["options"])
	}
	for _, key := range []string{"Epic", "Pipeline", "PipelineReason", "Prompt", "PieceVerdict", "epic", "pipeline", "pipeline_reason", "prompt", "piece_verdict"} {
		if _, ok := applied[key]; ok {
			t.Errorf("marshalled applied carries %s: the run's fields never ride an entry (FR-006)", key)
		}
	}
	// A minted entry carries neither yet: both keys stay off the line.
	empty, err := json.Marshal(baseEntry())
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	var rawEmpty map[string]any
	if err := json.Unmarshal(empty, &rawEmpty); err != nil {
		t.Fatalf(".Unmarshal(marshalled entry) = %v, want nil (entry: %s)", err, empty)
	}
	for _, key := range []string{"settlement", "applied"} {
		if _, ok := rawEmpty[key]; ok {
			t.Errorf("marshalled entry %s carries %s = %v, want it absent", empty, key, rawEmpty[key])
		}
	}
}

// baseProposal builds a fully-populated proposal for the snapshot tests:
// every snapshot field set through the live Proposal's Decision, so a
// case only breaks what its mutation touches.
func baseProposal() Proposal {
	return Proposal{
		ID:     "0f3a9c1b2d",
		Status: ProposalPending,
		Decision: Decision{
			Case:    caseID(CaseSharedFailure, "acme/app", "ci"),
			Kind:    DecideEscalate,
			Summary: "re-run ci on both PRs or roll back the dep",
			Options: []string{"rerun ci", "roll back the dep", "close both"},
			Actions: []CaseAction{
				{Kind: CaseActionRerunWorkflow, Label: "Re-run ci (linux)", Repo: "acme/app", PRNumbers: []int64{40, 41}, RunID: 12345},
				{Kind: CaseActionPostComment, Label: "Comment", Comment: "bumping deps", Check: "ci"},
			},
			By: supervisorAgentName,
		},
	}
}

func TestNewProposalSnapshot_CopiesProposalAsEmitted(t *testing.T) {
	s := newProposalSnapshot(baseProposal())
	if s.ID != "0f3a9c1b2d" {
		t.Errorf("ID = %q, want %q", s.ID, "0f3a9c1b2d")
	}
	if s.Summary != "re-run ci on both PRs or roll back the dep" {
		t.Errorf("Summary = %q, want the proposal's summary unclipped", s.Summary)
	}
	wantOpts := []string{"rerun ci", "roll back the dep", "close both"}
	if !slices.Equal(s.Options, wantOpts) {
		t.Errorf("Options = %v, want %v", s.Options, wantOpts)
	}
	if len(s.Actions) != 2 {
		t.Fatalf("len(Actions) = %d, want 2", len(s.Actions))
	}
	if s.Actions[0].Kind != CaseActionRerunWorkflow || s.Actions[0].Label != "Re-run ci (linux)" ||
		s.Actions[0].Repo != "acme/app" || s.Actions[0].RunID != 12345 {
		t.Errorf("Actions[0] = %+v, want the rerun_workflow action as emitted", s.Actions[0])
	}
	if s.Actions[1].Kind != CaseActionPostComment || s.Actions[1].Comment != "bumping deps" {
		t.Errorf("Actions[1] = %+v, want the post_comment action as emitted", s.Actions[1])
	}
	if s.Kind != DecideEscalate {
		t.Errorf("Kind = %q, want %q", s.Kind, DecideEscalate)
	}
	if s.By != supervisorAgentName {
		t.Errorf("By = %q, want %q", s.By, supervisorAgentName)
	}
}

func TestNewProposalSnapshot_ClipsLongSummary(t *testing.T) {
	p := baseProposal()
	// 350 multibyte runes: a byte-based clip would both overcount the
	// bound and split the final rune, so this proves the clip counts
	// runes.
	p.Decision.Summary = strings.Repeat("é", 350)
	s := newProposalSnapshot(p)
	if got := utf8.RuneCountInString(s.Summary); got != maxProposalSummary {
		t.Errorf("summary is %d runes, want exactly %d", got, maxProposalSummary)
	}
	if want := strings.Repeat("é", maxProposalSummary-1) + "…"; s.Summary != want {
		t.Errorf("summary = %q, want the first %d runes and the cut marker", s.Summary, maxProposalSummary-1)
	}
	if err := s.validate(); err != nil {
		t.Errorf("validate() = %v, want nil: the mint's clip must land inside the bound", err)
	}
}

func TestNewProposalSnapshot_KeepsSummaryAtBound(t *testing.T) {
	p := baseProposal()
	p.Decision.Summary = strings.Repeat("é", maxProposalSummary)
	s := newProposalSnapshot(p)
	if s.Summary != strings.Repeat("é", maxProposalSummary) {
		t.Errorf("summary = %q, want a summary at the bound kept whole", s.Summary)
	}
	if err := s.validate(); err != nil {
		t.Errorf("validate() = %v, want nil at exactly the bound", err)
	}
}

func TestNewProposalSnapshot_CapsOptionsAtFive(t *testing.T) {
	p := baseProposal()
	p.Decision.Options = []string{"one", "two", "three", "four", "five", "six", "seven"}
	s := newProposalSnapshot(p)
	want := []string{"one", "two", "three", "four", "five"}
	if !slices.Equal(s.Options, want) {
		t.Errorf("Options = %v, want the first %d: %v", s.Options, maxProposalOptions, want)
	}
	if err := s.validate(); err != nil {
		t.Errorf("validate() = %v, want nil under the cap", err)
	}
}

func TestNewProposalSnapshot_ClonesOptionsAndActions(t *testing.T) {
	p := baseProposal()
	s := newProposalSnapshot(p)
	// The live proposal keeps moving after the snapshot; a settled entry
	// must not follow it.
	p.Decision.Options[0] = "mutated"
	p.Decision.Actions[0].PRNumbers[0] = 99
	if s.Options[0] != "rerun ci" {
		t.Errorf("Options[0] = %q, want %q: the snapshot aliases the proposal's options", s.Options[0], "rerun ci")
	}
	if s.Actions[0].PRNumbers[0] != 40 {
		t.Errorf("Actions[0].PRNumbers[0] = %d, want 40: the snapshot aliases the action's PRs", s.Actions[0].PRNumbers[0])
	}
}

func TestProposalSnapshot_Validate_AcceptsBoundedSnapshot(t *testing.T) {
	t.Run("minted snapshot", func(t *testing.T) {
		if err := newProposalSnapshot(baseProposal()).validate(); err != nil {
			t.Errorf("validate() = %v, want nil", err)
		}
	})
	t.Run("summary and options at the bounds", func(t *testing.T) {
		s := ProposalSnapshot{
			Summary: strings.Repeat("a", maxProposalSummary),
			Options: []string{"a", "b", "c", "d", "e"},
		}
		if err := s.validate(); err != nil {
			t.Errorf("validate() = %v, want nil at exactly the bounds", err)
		}
	})
}

func TestProposalSnapshot_Validate_RejectsOutOfBounds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*ProposalSnapshot)
	}{
		{
			name:   "summary over the 300-rune bound",
			mutate: func(s *ProposalSnapshot) { s.Summary = strings.Repeat("a", maxProposalSummary+1) },
		},
		{
			name:   "six options",
			mutate: func(s *ProposalSnapshot) { s.Options = []string{"1", "2", "3", "4", "5", "6"} },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newProposalSnapshot(baseProposal())
			tt.mutate(&s)
			err := s.validate()
			if err == nil {
				t.Fatalf("validate() = nil, want an error")
			}
			if !errors.Is(err, errBadDecisionLogEntry) {
				t.Errorf("validate() = %v, want an error matching %v", err, errBadDecisionLogEntry)
			}
		})
	}
}

func TestProposalSnapshot_MarshalsToDataModelShape(t *testing.T) {
	s := newProposalSnapshot(baseProposal())
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf(".Unmarshal(marshalled snapshot) = %v, want nil (snapshot: %s)", err, b)
	}
	for _, key := range []string{"id", "summary", "options", "actions", "kind", "by"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("marshalled snapshot %s is missing key %q", b, key)
		}
	}
	if raw["id"] != s.ID {
		t.Errorf("marshalled id = %v, want %q", raw["id"], s.ID)
	}
	if raw["kind"] != "escalate" {
		t.Errorf("marshalled kind = %v, want %q", raw["kind"], "escalate")
	}
	if raw["by"] != supervisorAgentName {
		t.Errorf("marshalled by = %v, want %q", raw["by"], supervisorAgentName)
	}
	// Actions keep CaseAction's wire tags (data-model.md: direct copy
	// via same wire tags).
	actions, ok := raw["actions"].([]any)
	if !ok || len(actions) != 2 {
		t.Fatalf("marshalled actions = %v, want 2", raw["actions"])
	}
	first, ok := actions[0].(map[string]any)
	if !ok {
		t.Fatalf("marshalled actions[0] = %v, want a nested object", actions[0])
	}
	if first["kind"] != "rerun_workflow" || first["label"] != "Re-run ci (linux)" || first["repo"] != "acme/app" {
		t.Errorf("marshalled actions[0] = %v, want CaseAction's wire tags", first)
	}
	prs, ok := first["pr_numbers"].([]any)
	if !ok || len(prs) != 2 || prs[0] != float64(40) || prs[1] != float64(41) {
		t.Errorf("marshalled actions[0].pr_numbers = %v, want [40 41]", first["pr_numbers"])
	}
}

func TestProposalSnapshot_OmitsEmptyFields(t *testing.T) {
	// id, summary, options, actions and by are "when present"
	// (data-model.md); kind always serializes, mirroring Decision's wire
	// tag, so an empty kind reads as emitted rather than absent.
	b, err := json.Marshal(ProposalSnapshot{})
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	if want := `{"kind":""}`; string(b) != want {
		t.Errorf("marshalled empty snapshot = %s, want %s", b, want)
	}
}

// opinionWhen is the fixed emission moment for the opinion tests:
// UTC, so the JSON round trip below comes back to exactly it.
var opinionWhen = time.Date(2026, 12, 28, 10, 30, 0, 0, time.UTC)

func TestNewOpinion_CopiesOpinionAsEmitted(t *testing.T) {
	o := newOpinion("anthropic/claude-sonnet-4", "re-run ci; the failure is flaky", opinionWhen)
	if o.Model != "anthropic/claude-sonnet-4" {
		t.Errorf("Model = %q, want %q", o.Model, "anthropic/claude-sonnet-4")
	}
	if o.Text != "re-run ci; the failure is flaky" {
		t.Errorf("Text = %q, want the opinion's text unclipped", o.Text)
	}
	if !o.CreatedAt.Equal(opinionWhen) {
		t.Errorf("CreatedAt = %v, want %v", o.CreatedAt, opinionWhen)
	}
	if err := o.validate(); err != nil {
		t.Errorf("validate() = %v, want nil", err)
	}
}

func TestNewOpinion_ClipsLongText(t *testing.T) {
	// 9000 multibyte runes: a byte-based clip would both overcount the
	// bound and split the final rune, so this proves the clip counts
	// runes.
	o := newOpinion("deepseek/deepseek-v4", strings.Repeat("é", maxOpinionText+1000), opinionWhen)
	if got := utf8.RuneCountInString(o.Text); got != maxOpinionText {
		t.Errorf("text is %d runes, want exactly %d", got, maxOpinionText)
	}
	if want := strings.Repeat("é", maxOpinionText-1) + "…"; o.Text != want {
		t.Errorf("text = %q, want the first %d runes and the cut marker", o.Text, maxOpinionText-1)
	}
	if err := o.validate(); err != nil {
		t.Errorf("validate() = %v, want nil: the mint's clip must land inside the bound", err)
	}
}

func TestNewOpinion_KeepsTextAtBound(t *testing.T) {
	text := strings.Repeat("é", maxOpinionText)
	o := newOpinion("provider/model", text, opinionWhen)
	if o.Text != text {
		t.Errorf("Text = %q, want a text at the bound kept whole", o.Text)
	}
	if err := o.validate(); err != nil {
		t.Errorf("validate() = %v, want nil at exactly the bound", err)
	}
}

func TestOpinion_Validate_RejectsOutOfBounds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Opinion)
	}{
		{
			name:   "text over the 8000-rune bound",
			mutate: func(o *Opinion) { o.Text = strings.Repeat("a", maxOpinionText+1) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := newOpinion("provider/model", "bump the dep and re-run", opinionWhen)
			tt.mutate(&o)
			err := o.validate()
			if err == nil {
				t.Fatalf("validate() = nil, want an error")
			}
			if !errors.Is(err, errBadDecisionLogEntry) {
				t.Errorf("validate() = %v, want an error matching %v", err, errBadDecisionLogEntry)
			}
		})
	}
}

func TestDecisionLogEntry_Validate_HoldsTheTextBounds(t *testing.T) {
	// The write path sanitizes into these bounds before it validates,
	// so a refusal here is the read path's: a hand-edited line past a
	// bound reads as corrupt, never as history. The errors carry
	// counts, never the text — a field past its bound may hold
	// anything, and an error line is no place to find out what.
	tests := []struct {
		name   string
		mutate func(*DecisionLogEntry)
	}{
		{"brief over the bound", func(e *DecisionLogEntry) {
			e.Brief = strings.Repeat("a", maxBriefText+1)
		}},
		{"proposal summary over the bound", func(e *DecisionLogEntry) {
			p := newProposalSnapshot(baseProposal())
			p.Summary = strings.Repeat("a", maxProposalSummary+1)
			e.Proposal = &p
		}},
		{"proposal with six options", func(e *DecisionLogEntry) {
			p := newProposalSnapshot(baseProposal())
			p.Options = []string{"1", "2", "3", "4", "5", "6"}
			e.Proposal = &p
		}},
		{"opinion text over the bound", func(e *DecisionLogEntry) {
			// The mint clips, so the over-long text is set by hand —
			// the shape a hand-edited line carries, validate's case.
			o := newOpinion("provider/model", "bump the dep and re-run", opinionWhen)
			o.Text = strings.Repeat("a", maxOpinionText+1)
			e.Opinions = []Opinion{o}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := baseEntry()
			tt.mutate(&e)
			err := e.validate()
			if !errors.Is(err, errBadDecisionLogEntry) {
				t.Errorf("validate() = %v, want the bounds refusal", err)
			}
		})
	}
	t.Run("text at the bounds passes", func(t *testing.T) {
		e := baseEntry()
		e.Brief = strings.Repeat("a", maxBriefText)
		p := newProposalSnapshot(baseProposal())
		p.Options = []string{"a", "b", "c", "d", "e"}
		e.Proposal = &p
		e.Opinions = []Opinion{newOpinion("provider/model", strings.Repeat("a", maxOpinionText), opinionWhen)}
		if err := e.validate(); err != nil {
			t.Errorf("validate() = %v, want nil at exactly the bounds", err)
		}
	})
}

func TestOpinion_MarshalsToDataModelShape(t *testing.T) {
	o := newOpinion("anthropic/claude-sonnet-4", "re-run ci; the failure is flaky", opinionWhen)
	b, err := json.Marshal(o)
	if err != nil {
		t.Fatalf("Marshal() = %v, want nil", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf(".Unmarshal(marshalled opinion) = %v, want nil (opinion: %s)", err, b)
	}
	// An opinion that reached the log is a complete record — model,
	// text and timestamp all serialize; data-model.md marks none of
	// them "when present" the way the snapshot's fields are.
	for _, key := range []string{"model", "text", "created_at"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("marshalled opinion %s is missing key %q", b, key)
		}
	}
	if raw["model"] != o.Model {
		t.Errorf("marshalled model = %v, want %q", raw["model"], o.Model)
	}
	if raw["text"] != o.Text {
		t.Errorf("marshalled text = %v, want %q", raw["text"], o.Text)
	}
	if raw["created_at"] != "2026-12-28T10:30:00Z" {
		t.Errorf("marshalled created_at = %v, want %q", raw["created_at"], "2026-12-28T10:30:00Z")
	}
}

// filterWhen is the fixed read moment for the filter tests: UTC, so
// the window's defaults come back to exactly the times derived from it.
var filterWhen = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

// baseFilter builds a fully-populated query for the filter tests:
// every term set, every bound inside its range, so a case only breaks
// what its mutation touches.
func baseFilter() Filter {
	since := filterWhen.Add(-48 * time.Hour)
	until := filterWhen.Add(-24 * time.Hour)
	return Filter{
		Repo:      "acme/app",
		CaseID:    caseID(CaseSharedFailure, "acme/app", "ci"),
		Since:     &since,
		Until:     &until,
		SettledBy: SettledByOwner,
		Outcome:   OutcomeCheckPassed,
		Limit:     defaultListLimit,
		Offset:    40,
	}
}

func TestFilter_Validate_AcceptsEmptyAndBoundedQueries(t *testing.T) {
	tests := []struct {
		name   string
		filter Filter
	}{
		{"empty filter, every default", Filter{}},
		{"settled by owner", Filter{SettledBy: SettledByOwner}},
		{"settled by council", Filter{SettledBy: SettledByCouncil}},
		{"settled by rule", Filter{SettledBy: SettledByRule}},
		{"outcome unknown", Filter{Outcome: OutcomeUnknown}},
		{"outcome check passed", Filter{Outcome: OutcomeCheckPassed}},
		{"limit at the smallest page", Filter{Limit: 1}},
		{"limit at the largest page", Filter{Limit: maxListLimit}},
		{"offset into the list", Filter{Offset: 40}},
		{"every term at once", baseFilter()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.filter.validate(); err != nil {
				t.Errorf("validate() = %v, want nil", err)
			}
		})
	}
}

func TestFilter_Validate_RejectsOutOfBounds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Filter)
	}{
		{
			name:   "settled_by outside the value set",
			mutate: func(f *Filter) { f.SettledBy = "committee" },
		},
		{
			name:   "outcome outside the value set",
			mutate: func(f *Filter) { f.Outcome = "guessed" },
		},
		{
			name:   "limit below the range",
			mutate: func(f *Filter) { f.Limit = -1 },
		},
		{
			name:   "limit over the largest page",
			mutate: func(f *Filter) { f.Limit = maxListLimit + 1 },
		},
		{
			name:   "offset negative",
			mutate: func(f *Filter) { f.Offset = -1 },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := baseFilter()
			tt.mutate(&f)
			err := f.validate()
			if err == nil {
				t.Fatalf("validate() = nil, want an error")
			}
			if !errors.Is(err, ErrBadFilter) {
				t.Errorf("validate() = %v, want an error matching %v", err, ErrBadFilter)
			}
		})
	}
}

func TestFilter_Validate_QuotesRejectedValues(t *testing.T) {
	// A rejected value may hold anything; the error must carry the
	// quoted, cut form AuditEcho gives, never the raw bytes a newline
	// or a flood could ride in on.
	f := Filter{SettledBy: "owner\n" + strings.Repeat("x", 100)}
	err := f.validate()
	if err == nil {
		t.Fatalf("validate() = nil, want an error")
	}
	if strings.Contains(err.Error(), "owner\n") {
		t.Errorf("validate() = %q, want the rejected value escaped, never raw", err)
	}
}

func TestFilter_Window_DefaultsTo180Days(t *testing.T) {
	since, until := Filter{}.window(filterWhen)
	if want := filterWhen.Add(-decisionRetention); !since.Equal(want) {
		t.Errorf("since = %v, want the default %v", since, want)
	}
	if !until.Equal(filterWhen) {
		t.Errorf("until = %v, want the default %v", until, filterWhen)
	}
}

func TestFilter_Window_KeepsExplicitBounds(t *testing.T) {
	since := filterWhen.Add(-72 * time.Hour)
	until := filterWhen.Add(-24 * time.Hour)
	gotSince, gotUntil := Filter{Since: &since, Until: &until}.window(filterWhen)
	if !gotSince.Equal(since) {
		t.Errorf("since = %v, want the explicit %v kept", gotSince, since)
	}
	if !gotUntil.Equal(until) {
		t.Errorf("until = %v, want the explicit %v kept", gotUntil, until)
	}
}

func TestFilter_Window_FillsTheUnsetSide(t *testing.T) {
	since := filterWhen.Add(-24 * time.Hour)
	gotSince, gotUntil := Filter{Since: &since}.window(filterWhen)
	if !gotSince.Equal(since) {
		t.Errorf("since = %v, want the explicit %v kept", gotSince, since)
	}
	if !gotUntil.Equal(filterWhen) {
		t.Errorf("until = %v, want the default %v", gotUntil, filterWhen)
	}
	until := filterWhen.Add(-24 * time.Hour)
	gotSince, gotUntil = Filter{Until: &until}.window(filterWhen)
	if want := filterWhen.Add(-decisionRetention); !gotSince.Equal(want) {
		t.Errorf("since = %v, want the default %v", gotSince, want)
	}
	if !gotUntil.Equal(until) {
		t.Errorf("until = %v, want the explicit %v kept", gotUntil, until)
	}
}

func TestFilter_Window_FloorsSinceAtRetention(t *testing.T) {
	// FR-009: nothing older than the 180-day window comes back on any
	// path, so a since that asks for more than retention allows is
	// clamped to the floor, not honored.
	since := filterWhen.Add(-400 * 24 * time.Hour)
	gotSince, _ := Filter{Since: &since}.window(filterWhen)
	if want := filterWhen.Add(-decisionRetention); !gotSince.Equal(want) {
		t.Errorf("since = %v, want the retention floor %v", gotSince, want)
	}
}

func TestFilter_ListLimit_AppliesTheDefault(t *testing.T) {
	if got := (Filter{}).listLimit(); got != defaultListLimit {
		t.Errorf("listLimit() = %d, want the default %d", got, defaultListLimit)
	}
	if got := (Filter{Limit: 250}).listLimit(); got != 250 {
		t.Errorf("listLimit() = %d, want the explicit 250", got)
	}
}

// entryFor mints an entry for one case, stamped at a fixed moment —
// the filter tests pin their stamps exactly, never the clock — with
// the settlement fields left for the test to set: what the capture
// will record is not the mint's to know yet.
func entryFor(repo, check string, at time.Time) DecisionLogEntry {
	e := newDecisionLogEntry(Case{
		ID:    caseID(CaseSharedFailure, repo, check),
		Kind:  CaseSharedFailure,
		Repo:  repo,
		Check: check,
	})
	e.DecidedAt = at
	return e
}

// pageIDs lists a page's entry ids, in the page's order — what the
// filter tests assert against, so a row says exactly which entries
// came back and in what order.
func pageIDs(entries []DecisionLogEntry) []string {
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	return ids
}

func TestFilterDecisions_ReturnsNewestFirst(t *testing.T) {
	// Disk order is oldest first; the page comes back newest first —
	// the settlement sequence the monotonic guard keeps honest, led by
	// the newest decision (FR-011).
	oldest := entryFor("acme/app", "ci", filterWhen.Add(-3*time.Hour))
	middle := entryFor("acme/app", "ci", filterWhen.Add(-2*time.Hour))
	newest := entryFor("acme/app", "ci", filterWhen.Add(-1*time.Hour))
	paged, total := filterDecisions([]DecisionLogEntry{oldest, middle, newest}, Filter{}, filterWhen)
	if total != 3 {
		t.Errorf("total = %d, want 3: every entry sits inside the default window", total)
	}
	if got, want := pageIDs(paged), []string{newest.ID, middle.ID, oldest.ID}; !slices.Equal(got, want) {
		t.Errorf("the page = %v, want %v newest first", got, want)
	}
}

func TestFilterDecisions_WindowIsInclusiveOnDecidedAt(t *testing.T) {
	// FR-009's boundary, inclusive at every edge it sets: now-180d
	// returns while now-180d less a nanosecond does not, an explicit
	// since or until binds the same way — and the retention floor
	// holds even when since asks for more, so nothing older than 180
	// days returns on any path.
	explicitSince := filterWhen.Add(-48 * time.Hour)
	explicitUntil := filterWhen.Add(-24 * time.Hour)
	longAgo := filterWhen.Add(-400 * 24 * time.Hour)
	later := filterWhen.Add(time.Hour)
	tests := []struct {
		name    string
		decided time.Time
		filter  Filter
		want    bool
	}{
		{"exactly now-180d, the default floor", filterWhen.Add(-decisionRetention), Filter{}, true},
		{"a nanosecond past the floor", filterWhen.Add(-decisionRetention - time.Nanosecond), Filter{}, false},
		{"exactly now, the default ceiling", filterWhen, Filter{}, true},
		{"a nanosecond past the ceiling", filterWhen.Add(time.Nanosecond), Filter{}, false},
		{"exactly an explicit since", explicitSince, Filter{Since: &explicitSince}, true},
		{"a nanosecond before an explicit since", explicitSince.Add(-time.Nanosecond), Filter{Since: &explicitSince}, false},
		{"exactly an explicit until", explicitUntil, Filter{Until: &explicitUntil}, true},
		{"a nanosecond past an explicit until", explicitUntil.Add(time.Nanosecond), Filter{Until: &explicitUntil}, false},
		{"a future stamp, visible once until reaches it", later, Filter{Until: &later}, true},
		{"200 days old, however far since asks", filterWhen.Add(-200 * 24 * time.Hour), Filter{Since: &longAgo}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e := entryFor("acme/app", "ci", tt.decided)
			paged, total := filterDecisions([]DecisionLogEntry{e}, tt.filter, filterWhen)
			if tt.want {
				if total != 1 || len(paged) != 1 || paged[0].ID != e.ID {
					t.Errorf("the page = %v (total %d), want exactly the one entry %s", pageIDs(paged), total, e.ID)
				}
			} else if total != 0 || len(paged) != 0 {
				t.Errorf("the page = %v (total %d), want the entry outside the window", pageIDs(paged), total)
			}
		})
	}
}

func TestFilterDecisions_AppliesEveryTermConjunctively(t *testing.T) {
	// research.md Decision 7: the terms AND together. A case id already
	// encodes its repo, so a repo that disagrees with the case id
	// selects the empty set — no error, never a cross-repo leak — and a
	// repo or case id that matches nothing, even a malformed one,
	// selects empty too: not ErrBadFilter, whose bounds the filter
	// itself already held.
	appCI := entryFor("acme/app", "ci", filterWhen.Add(-3*time.Hour))
	appLint := entryFor("acme/app", "lint", filterWhen.Add(-2*time.Hour))
	libCI := entryFor("acme/lib", "ci", filterWhen.Add(-1*time.Hour))
	all := []DecisionLogEntry{appCI, appLint, libCI}
	tests := []struct {
		name   string
		filter Filter
		want   []string // ids, newest first
	}{
		{"repo alone", Filter{Repo: "acme/app"}, []string{appLint.ID, appCI.ID}},
		{"case id alone", Filter{CaseID: caseID(CaseSharedFailure, "acme/app", "ci")}, []string{appCI.ID}},
		{"repo and case id agreeing", Filter{Repo: "acme/app", CaseID: caseID(CaseSharedFailure, "acme/app", "ci")}, []string{appCI.ID}},
		{"repo and case id disagreeing select empty", Filter{Repo: "acme/app", CaseID: caseID(CaseSharedFailure, "acme/lib", "ci")}, nil},
		{"a repo nothing carries", Filter{Repo: "acme/none"}, nil},
		{"a malformed case id selects empty", Filter{CaseID: "not a case id at all"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paged, total := filterDecisions(all, tt.filter, filterWhen)
			if got := pageIDs(paged); !slices.Equal(got, tt.want) {
				t.Errorf("the page = %v, want %v", got, tt.want)
			}
			if total != len(tt.want) {
				t.Errorf("total = %d, want %d", total, len(tt.want))
			}
		})
	}
}

func TestFilterDecisions_MatchesSettledByAndOutcome(t *testing.T) {
	// settled_by matches what the entry recorded, exactly; outcome
	// rides its one equivalence — absent and unknown are the same
	// never-guessed state (FR-008), so a filter asking for unknown
	// matches both; and every term ANDs with the rest.
	owner := entryFor("acme/app", "ci", filterWhen.Add(-3*time.Hour))
	owner.SettledBy = SettledByOwner
	owner.Outcome = OutcomeCheckPassed
	council := entryFor("acme/app", "lint", filterWhen.Add(-2*time.Hour))
	council.SettledBy = SettledByCouncil // outcome absent: never guessed
	rule := entryFor("acme/lib", "ci", filterWhen.Add(-1*time.Hour))
	rule.SettledBy = SettledByRule
	rule.Outcome = OutcomeUnknown
	all := []DecisionLogEntry{owner, council, rule}
	tests := []struct {
		name   string
		filter Filter
		want   []string
	}{
		{"settled by owner", Filter{SettledBy: SettledByOwner}, []string{owner.ID}},
		{"settled by council", Filter{SettledBy: SettledByCouncil}, []string{council.ID}},
		{"settled by rule", Filter{SettledBy: SettledByRule}, []string{rule.ID}},
		{"outcome check_passed", Filter{Outcome: OutcomeCheckPassed}, []string{owner.ID}},
		{"outcome unknown matches absent and unknown alike", Filter{Outcome: OutcomeUnknown}, []string{rule.ID, council.ID}},
		{"settled by and outcome conjunctive", Filter{SettledBy: SettledByOwner, Outcome: OutcomeCheckPassed}, []string{owner.ID}},
		{"settled by owner and outcome unknown select empty", Filter{SettledBy: SettledByOwner, Outcome: OutcomeUnknown}, nil},
		{"no terms match everything, newest first", Filter{}, []string{rule.ID, council.ID, owner.ID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paged, total := filterDecisions(all, tt.filter, filterWhen)
			if got := pageIDs(paged); !slices.Equal(got, tt.want) {
				t.Errorf("the page = %v, want %v", got, tt.want)
			}
			if total != len(tt.want) {
				t.Errorf("total = %d, want %d", total, len(tt.want))
			}
		})
	}
}

func TestFilterDecisions_PagesNewestFirst(t *testing.T) {
	// Offset walks into the newest-first matches before the page
	// begins, limit caps what the page carries, and total counts the
	// matches before either touched anything — the number a reader
	// paginates against. A limit left at zero is the default page,
	// never an unbounded ask.
	var all []DecisionLogEntry
	for i := range 5 {
		all = append(all, entryFor("acme/app", "ci", filterWhen.Add(-time.Duration(5-i)*time.Hour)))
	}
	// all[0] carries the oldest stamp and all[4] the newest, so the
	// slice is the disk order the scan returns, and the newest-first
	// order runs from all[4] down to all[0].
	tests := []struct {
		name      string
		filter    Filter
		want      []string
		wantTotal int
	}{
		{"the first page", Filter{Limit: 2}, []string{all[4].ID, all[3].ID}, 5},
		{"the page past an offset", Filter{Limit: 2, Offset: 2}, []string{all[2].ID, all[1].ID}, 5},
		{"the last entry alone", Filter{Offset: 4}, []string{all[0].ID}, 5},
		{"an offset at the end selects empty", Filter{Offset: 5}, nil, 5},
		{"an offset past the end selects empty", Filter{Offset: 9}, nil, 5},
		{"limit zero is the default page", Filter{}, []string{all[4].ID, all[3].ID, all[2].ID, all[1].ID, all[0].ID}, 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			paged, total := filterDecisions(all, tt.filter, filterWhen)
			if got := pageIDs(paged); !slices.Equal(got, tt.want) {
				t.Errorf("the page = %v, want %v", got, tt.want)
			}
			if total != tt.wantTotal {
				t.Errorf("total = %d, want %d", total, tt.wantTotal)
			}
		})
	}
	t.Run("the default page bounds the ask", func(t *testing.T) {
		// 150 entries inside the window and no limit named: the page
		// carries the default 100, the total keeps the 150, and the
		// newest settlement leads.
		var many []DecisionLogEntry
		for i := range 150 {
			many = append(many, entryFor("acme/app", "ci", filterWhen.Add(-time.Duration(150-i)*time.Minute)))
		}
		paged, total := filterDecisions(many, Filter{}, filterWhen)
		if total != 150 {
			t.Errorf("total = %d, want 150", total)
		}
		if len(paged) != defaultListLimit {
			t.Errorf("the page holds %d entries, want the default %d", len(paged), defaultListLimit)
		}
		if paged[0].ID != many[149].ID {
			t.Errorf("the page leads with %s, want the newest %s", paged[0].ID, many[149].ID)
		}
	})
}

func TestDecisionsLogPath_LivesInTheStateDir(t *testing.T) {
	// FR-013: the log is one more file in the hub's state dir — beside
	// cases.json and decisions.json — under the name research.md
	// Decision 1 fixes.
	if got := decisionsLogPath("/state/hub"); got != "/state/hub/decisions-log.jsonl" {
		t.Errorf("decisionsLogPath = %q, want %q", got, "/state/hub/decisions-log.jsonl")
	}
}

func TestDecisionsLogPath_CleansATrailingSeparator(t *testing.T) {
	// The helper joins (SC-003), never concatenates: a state dir that
	// arrives with a trailing separator still names the one file, the
	// separator never doubled.
	if got := decisionsLogPath("/state/hub/"); got != "/state/hub/decisions-log.jsonl" {
		t.Errorf("decisionsLogPath = %q, want %q", got, "/state/hub/decisions-log.jsonl")
	}
}

func TestDecisionsLogMode_IsTheStateFileDiscipline(t *testing.T) {
	// FR-013: the log is created 0600 — the mode every state file in
	// the dir takes, reused from atomicfile.Mode rather than
	// re-declared — never a looser default: the entries the log will
	// carry (data-model.md: briefs, proposals, opinions) are text the
	// state dir keeps to the owner.
	if decisionsLogMode != 0o600 {
		t.Errorf("decisionsLogMode = %v, want 0600", decisionsLogMode)
	}
}

// owningDispatcher builds a dispatcher that owns a fresh state dir — the
// writer the log's write path exercises — closing it when the test ends.
func owningDispatcher(t *testing.T) *Dispatcher {
	t.Helper()
	d, err := New(Options{StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

// logLines splits the log's bytes into entry lines, whole lines only:
// the file is newline-terminated, one entry per line, so a torn tail
// fails the test rather than masquerading as an entry.
func logLines(t *testing.T, dir string) []string {
	t.Helper()
	data, err := os.ReadFile(decisionsLogPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		return nil
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatalf("the log doesn't end in a newline: %q", data)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// decisionLogEntries reads the log the settlement captures wrote, whole
// lines only, tolerating its absence: the wiring tests' first assertion
// is usually that nothing settled yet, and a missing log is that answer,
// not a failure. A line that doesn't parse fails the test — the wiring
// must write what the read path serves, and a torn or hand-shaped line
// must never masquerade as history.
func decisionLogEntries(t *testing.T, dir string) []DecisionLogEntry {
	t.Helper()
	data, err := os.ReadFile(decisionsLogPath(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		return nil
	}
	if !strings.HasSuffix(string(data), "\n") {
		t.Fatalf("the log doesn't end in a newline: %q", data)
	}
	var out []DecisionLogEntry
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		var e DecisionLogEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("a settled line doesn't parse: %v (line: %s)", err, line)
		}
		out = append(out, e)
	}
	return out
}

func TestSanitizeDecisionText_StripsControlCharacters(t *testing.T) {
	// FR-010's redactor is the walk logger's, restated: every control
	// character — the C0 range and DEL, a newline, a NUL, an ANSI
	// escape, a carriage return among them — becomes a space, so
	// untrusted text can neither forge log lines nor hide escapes in
	// one, and everything else passes through untouched.
	t.Run("a newline, a NUL, DEL, an ANSI escape and a carriage return become spaces", func(t *testing.T) {
		got := sanitizeDecisionText("line\nbroken\x00nul\x7fdel\x1b[31mansi\rend", 100)
		if want := "line broken nul del [31mansi end"; got != want {
			t.Errorf("sanitizeDecisionText = %q, want %q", got, want)
		}
	})
	t.Run("text without a control character keeps its runes, multibyte ones included", func(t *testing.T) {
		const text = "plain text, cafés stay cafés"
		if got := sanitizeDecisionText(text, 100); got != text {
			t.Errorf("sanitizeDecisionText = %q, want the text unchanged", got)
		}
	})
}

func TestSanitizeDecisionText_ClipsIntoTheBound(t *testing.T) {
	t.Run("clips a long text into the bound in runes", func(t *testing.T) {
		// Multibyte, so a byte-based clip would both overcount the
		// bound and split the final rune — the clip counts runes, the
		// way the mints' does.
		got := sanitizeDecisionText(strings.Repeat("é", 50), 10)
		if want := strings.Repeat("é", 9) + "…"; got != want {
			t.Errorf("sanitizeDecisionText = %q, want the first 9 runes and the cut marker", got)
		}
	})
	t.Run("keeps a text at the bound whole", func(t *testing.T) {
		text := strings.Repeat("a", 10)
		if got := sanitizeDecisionText(text, 10); got != text {
			t.Errorf("sanitizeDecisionText = %q, want the text at the bound kept whole", got)
		}
	})
	t.Run("keeps the clip inside the bound and the window clean", func(t *testing.T) {
		// A control character inside the kept window is a space, so
		// the stored prefix is clean text — a secret split by a
		// control character never reassembles — and the marker lands
		// inside the bound: exactly n runes out.
		got := sanitizeDecisionText("ab\x00"+strings.Repeat("c", 20), 10)
		if want := "ab " + strings.Repeat("c", 6) + "…"; got != want {
			t.Errorf("sanitizeDecisionText = %q, want %q", got, want)
		}
		if n := utf8.RuneCountInString(got); n != 10 {
			t.Errorf("sanitizeDecisionText is %d runes, want exactly the bound 10", n)
		}
	})
}

func TestDecisionLogLine_SanitizesEveryUntrustedField(t *testing.T) {
	t.Run("strips control characters from every untrusted field", func(t *testing.T) {
		e := baseEntry()
		e.Brief = "line\none\x00two"
		prop := newProposalSnapshot(baseProposal())
		prop.Summary = "sum\x00mary"
		prop.Options = []string{"one\x00two", "opt\x1b[31mion"}
		e.Proposal = &prop
		e.Opinions = []Opinion{newOpinion("provider/model", "op\x00inion", opinionWhen)}
		line, err := decisionLogLine(e)
		if err != nil {
			t.Fatalf("decisionLogLine = %v, want nil: hostile text is bounded, never refused", err)
		}
		var got DecisionLogEntry
		if err := json.Unmarshal(line, &got); err != nil {
			t.Fatalf("the sanitized line doesn't parse: %v (line: %s)", err, line)
		}
		if got.Brief != "line one two" {
			t.Errorf("Brief = %q, want %q", got.Brief, "line one two")
		}
		if got.Proposal == nil {
			t.Fatal("Proposal = nil, want the sanitized snapshot")
		}
		if got.Proposal.Summary != "sum mary" {
			t.Errorf("Proposal.Summary = %q, want %q", got.Proposal.Summary, "sum mary")
		}
		wantOpts := []string{"one two", "opt [31mion"}
		if !slices.Equal(got.Proposal.Options, wantOpts) {
			t.Errorf("Proposal.Options = %q, want %q", got.Proposal.Options, wantOpts)
		}
		if len(got.Opinions) != 1 || got.Opinions[0].Text != "op inion" {
			t.Errorf("Opinions = %+v, want one holding %q", got.Opinions, "op inion")
		}
		// The caller's entry is untouched: the write path sanitizes a
		// copy, never the entry as it was emitted.
		if e.Brief != "line\none\x00two" {
			t.Errorf("the caller's Brief = %q, want it unmutated", e.Brief)
		}
		if e.Proposal.Summary != "sum\x00mary" {
			t.Errorf("the caller's Proposal.Summary = %q, want it unmutated", e.Proposal.Summary)
		}
		if e.Opinions[0].Text != "op\x00inion" {
			t.Errorf("the caller's opinion text = %q, want it unmutated", e.Opinions[0].Text)
		}
	})
	t.Run("clips every untrusted field into its bound rather than refusing", func(t *testing.T) {
		// FR-001: the log cannot refuse what was emitted — it must
		// record it, bounded. Every field lands exactly on its bound
		// with the cut marker, and the caller's entry keeps the
		// overlong text it was handed.
		e := baseEntry()
		e.Brief = strings.Repeat("b", maxBriefText+40)
		prop := newProposalSnapshot(baseProposal())
		prop.Summary = strings.Repeat("s", maxProposalSummary+40)
		prop.Options = []string{strings.Repeat("o", maxProposalSummary+40)}
		e.Proposal = &prop
		// The opinion mint clips at maxOpinionText, so the over-long
		// text is set by hand past it: this subtest is the write
		// path's bound, not the mint's.
		op := newOpinion("provider/model", "opinion", opinionWhen)
		op.Text = strings.Repeat("t", maxOpinionText+40)
		e.Opinions = []Opinion{op}
		line, err := decisionLogLine(e)
		if err != nil {
			t.Fatalf("decisionLogLine = %v, want nil: the log records what was emitted, bounded", err)
		}
		var got DecisionLogEntry
		if err := json.Unmarshal(line, &got); err != nil {
			t.Fatalf("the bounded line doesn't parse: %v (line: %s)", err, line)
		}
		if want := strings.Repeat("b", maxBriefText-1) + "…"; got.Brief != want {
			t.Errorf("Brief is %d runes, want exactly %d ending in the cut marker",
				utf8.RuneCountInString(got.Brief), maxBriefText)
		}
		if got.Proposal == nil {
			t.Fatal("Proposal = nil, want the bounded snapshot")
		}
		if want := strings.Repeat("s", maxProposalSummary-1) + "…"; got.Proposal.Summary != want {
			t.Errorf("Proposal.Summary is %d runes, want exactly %d ending in the cut marker",
				utf8.RuneCountInString(got.Proposal.Summary), maxProposalSummary)
		}
		if len(got.Proposal.Options) != 1 || got.Proposal.Options[0] != strings.Repeat("o", maxProposalSummary-1)+"…" {
			t.Errorf("Proposal.Options = %q, want the one option clipped into the summary's bound", got.Proposal.Options)
		}
		if len(got.Opinions) != 1 || got.Opinions[0].Text != strings.Repeat("t", maxOpinionText-1)+"…" {
			t.Errorf("opinion text is %d runes, want exactly %d ending in the cut marker",
				utf8.RuneCountInString(got.Opinions[0].Text), maxOpinionText)
		}
		if n := utf8.RuneCountInString(e.Brief); n != maxBriefText+40 {
			t.Errorf("the caller's Brief is %d runes, want it unclipped at %d", n, maxBriefText+40)
		}
	})
	t.Run("caps a proposal past its option bound", func(t *testing.T) {
		e := baseEntry()
		prop := newProposalSnapshot(baseProposal())
		prop.Options = []string{"1", "2", "3", "4", "5", "6", "7"}
		e.Proposal = &prop
		line, err := decisionLogLine(e)
		if err != nil {
			t.Fatalf("decisionLogLine = %v, want nil: the write path bounds, never refuses", err)
		}
		var got DecisionLogEntry
		if err := json.Unmarshal(line, &got); err != nil {
			t.Fatalf("the bounded line doesn't parse: %v (line: %s)", err, line)
		}
		want := []string{"1", "2", "3", "4", "5"}
		if !slices.Equal(got.Proposal.Options, want) {
			t.Errorf("Options = %q, want the first %d: %q", got.Proposal.Options, maxProposalOptions, want)
		}
	})
}

// baseSettlement builds a fully-populated settlement for the capture
// tests: every field set, so a case only breaks what its mutation
// touches. The applied decision is the proposal's link_fix twin — what
// an approval of baseProposal's escalate might have accepted instead.
func baseSettlement() DecisionSettlement {
	c := Case{
		ID:        caseID(CaseSharedFailure, "acme/app", "ci"),
		Kind:      CaseSharedFailure,
		Repo:      "acme/app",
		Check:     "ci",
		CaseFacts: CaseFacts{PRs: []int{40, 41}, OnBase: true, BaseOID: "abc123def"},
	}
	prop := baseProposal()
	return DecisionSettlement{
		Case:       c,
		Brief:      "two PRs fail ci on base",
		Proposal:   &prop,
		Opinions:   []Opinion{newOpinion("provider/model", "the rerun is safe", time.Now())},
		SettledBy:  SettledByOwner,
		Settlement: SettlementApproved,
		Applied: &Decision{
			Case:    c.ID,
			Kind:    DecideLinkFix,
			FixPR:   42,
			Summary: "link #42 to #40",
			Options: []string{"link", "escalate"},
			By:      supervisorAgentName + ", approved",
			Facts:   c.CaseFacts,
		},
		RunIDs: []string{"luna|gh-hud-1|2026-12-28T10:30:00Z"},
	}
}

func TestRecordDecision_SettlesTheCaptureIntoTheLog(t *testing.T) {
	// The one call a settlement makes: everything the settlement knows
	// lands as one line, whole and valid, in the file the read path
	// serves. RecordDecision takes the dispatcher's mutex itself — the
	// test calls it the way a settlement site that does not hold the
	// mutex does.
	d := owningDispatcher(t)
	s := baseSettlement()
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	lines := logLines(t, d.o().StateDir)
	if len(lines) != 1 {
		t.Fatalf("the log holds %d lines, want the one settlement: %q", len(lines), lines)
	}
	var got DecisionLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("the settled line doesn't parse: %v (line: %s)", err, lines[0])
	}
	if got.CaseID != s.Case.ID {
		t.Errorf("CaseID = %q, want %q", got.CaseID, s.Case.ID)
	}
	if !slices.Equal(got.Facts.PRs, []int{40, 41}) {
		t.Errorf("Facts.PRs = %v, want the case as it stood (FR-002)", got.Facts.PRs)
	}
	if got.Facts.BaseOID != "abc123def" {
		t.Errorf("Facts.BaseOID = %q, want %q", got.Facts.BaseOID, "abc123def")
	}
	if got.Brief != s.Brief {
		t.Errorf("Brief = %q, want %q", got.Brief, s.Brief)
	}
	if got.Proposal == nil {
		t.Fatalf("Proposal = nil, want the proposal as emitted (FR-003)")
	}
	if got.Proposal.Summary != s.Proposal.Decision.Summary {
		t.Errorf("Proposal.Summary = %q, want %q", got.Proposal.Summary, s.Proposal.Decision.Summary)
	}
	if len(got.Opinions) != 1 || got.Opinions[0].Model != "provider/model" || got.Opinions[0].Text != "the rerun is safe" {
		t.Errorf("Opinions = %+v, want the one opinion as emitted (FR-003)", got.Opinions)
	}
	if got.SettledBy != SettledByOwner {
		t.Errorf("SettledBy = %q, want %q (FR-004)", got.SettledBy, SettledByOwner)
	}
	if got.Settlement != SettlementApproved {
		t.Errorf("Settlement = %q, want %q (FR-004, FR-007)", got.Settlement, SettlementApproved)
	}
	if got.Applied == nil {
		t.Fatalf("Applied = nil, want the decision the approval accepted (FR-005)")
	}
	if got.Applied.Kind != DecideLinkFix || got.Applied.FixPR != 42 {
		t.Errorf("Applied = %s #%d, want the link_fix to #42", got.Applied.Kind, got.Applied.FixPR)
	}
	if got.Applied.Summary != "link #42 to #40" {
		t.Errorf("Applied.Summary = %q, want %q", got.Applied.Summary, "link #42 to #40")
	}
	if !slices.Equal(got.RunIDs, s.RunIDs) {
		t.Errorf("RunIDs = %q, want %q: ids only (FR-006)", got.RunIDs, s.RunIDs)
	}
	if got.DecidedAt.IsZero() || got.DecidedAt.Location() != time.UTC {
		t.Errorf("DecidedAt = %v, want a stamped UTC settlement moment", got.DecidedAt)
	}
	// Nothing is observed at settlement: an outcome is never guessed
	// (FR-008).
	if got.Outcome != "" || got.ObservedAt != nil {
		t.Errorf("Outcome = %q, ObservedAt = %v, want both unset at settlement (FR-008)", got.Outcome, got.ObservedAt)
	}
}

func TestRecordDecision_SettlesADifferentChoice(t *testing.T) {
	// US2 AC3's story end to end: a pending proposal offers one thing
	// — escalate, with its summary, options and the actions an
	// escalate carries — and the owner applies another, the link_fix
	// to a different PR. The one line that lands holds both sides of
	// the choice: the proposal as emitted (FR-003), the owner's
	// different decision as applied (FR-005), and the owner's verdict
	// against the proposal (FR-004). The opinion rides along with its
	// model (FR-003), the judgment kept even though the owner
	// overrode it.
	d := owningDispatcher(t)
	s := baseSettlement()
	s.Settlement = SettlementDifferentChoice
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	lines := logLines(t, d.o().StateDir)
	if len(lines) != 1 {
		t.Fatalf("the log holds %d lines, want the one settlement: %q", len(lines), lines)
	}
	var got DecisionLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("the settled line doesn't parse: %v (line: %s)", err, lines[0])
	}
	if got.SettledBy != SettledByOwner || got.Settlement != SettlementDifferentChoice {
		t.Errorf("verdict = %s/%s, want %s/%s (FR-004)",
			got.SettledBy, got.Settlement, SettledByOwner, SettlementDifferentChoice)
	}
	// The proposal the verdict was different from, as emitted.
	if got.Proposal == nil {
		t.Fatal("Proposal = nil, want the proposal as emitted (FR-003)")
	}
	if got.Proposal.Kind != DecideEscalate {
		t.Errorf("Proposal.Kind = %q, want the supervisor's %q, not the owner's choice", got.Proposal.Kind, DecideEscalate)
	}
	if got.Proposal.Summary != s.Proposal.Decision.Summary {
		t.Errorf("Proposal.Summary = %q, want %q", got.Proposal.Summary, s.Proposal.Decision.Summary)
	}
	if !slices.Equal(got.Proposal.Options, s.Proposal.Decision.Options) {
		t.Errorf("Proposal.Options = %v, want %v", got.Proposal.Options, s.Proposal.Decision.Options)
	}
	if len(got.Proposal.Actions) != 2 {
		t.Fatalf("Proposal.Actions = %+v, want the escalate's two (FR-003)", got.Proposal.Actions)
	}
	if got.Proposal.Actions[0].Kind != CaseActionRerunWorkflow || got.Proposal.Actions[0].RunID != 12345 ||
		!slices.Equal(got.Proposal.Actions[0].PRNumbers, []int64{40, 41}) {
		t.Errorf("Proposal.Actions[0] = %+v, want the rerun over PRs 40, 41", got.Proposal.Actions[0])
	}
	// The owner's different choice, as applied.
	if got.Applied == nil {
		t.Fatal("Applied = nil, want the owner's different decision (US2 AC3)")
	}
	if got.Applied.Kind != DecideLinkFix || got.Applied.FixPR != 42 {
		t.Errorf("Applied = %s #%d, want the link_fix to #42 — not the proposal's escalate", got.Applied.Kind, got.Applied.FixPR)
	}
	// The opinion retained with its model (FR-003).
	if len(got.Opinions) != 1 || got.Opinions[0].Model != "provider/model" || got.Opinions[0].Text != "the rerun is safe" {
		t.Errorf("Opinions = %+v, want the one opinion as emitted, model and all (FR-003)", got.Opinions)
	}
}

func TestRecordDecision_RefusesASettlementPastTheBounds(t *testing.T) {
	// The capture fails closed: no who, no how, a value either set
	// doesn't know, a pair that crosses FR-004's settler-settlement
	// pairing — an owner's verdict can't ride a rule's or council's
	// applied, and neither a rule nor the council can claim the owner's
	// verdict — a different_choice missing a side of the choice it
	// records, a half-recorded override (US2 AC3), or a rejection
	// claiming an applied decision (US2 AC2) — and the settlement
	// never reaches the file. The refusal happens before any file is
	// opened, so each case leaves a fresh state dir with no log in it.
	tests := []struct {
		name   string
		mutate func(*DecisionSettlement)
	}{
		{"no who settled", func(s *DecisionSettlement) { s.SettledBy = "" }},
		{"no how settled", func(s *DecisionSettlement) { s.Settlement = "" }},
		{"a settler the set doesn't know", func(s *DecisionSettlement) { s.SettledBy = "committee" }},
		{"a settlement the set doesn't know", func(s *DecisionSettlement) { s.Settlement = "deferred" }},
		{"an owner's applied", func(s *DecisionSettlement) { s.Settlement = SettlementApplied }},
		{"a rule claiming the owner's approval", func(s *DecisionSettlement) { s.SettledBy = SettledByRule }},
		{"a council claiming the owner's rejection", func(s *DecisionSettlement) {
			s.SettledBy, s.Settlement = SettledByCouncil, SettlementRejected
		}},
		{"a different choice with no proposal to be different from", func(s *DecisionSettlement) {
			s.Settlement = SettlementDifferentChoice
			s.Proposal = nil
		}},
		{"a different choice that applied nothing", func(s *DecisionSettlement) {
			s.Settlement = SettlementDifferentChoice
			s.Applied = nil
		}},
		{"a rejection that claims something was applied", func(s *DecisionSettlement) {
			s.Settlement = SettlementRejected
		}},
	}
	for _, tt := range tests {
		d := owningDispatcher(t)
		s := baseSettlement()
		tt.mutate(&s)
		if err := d.RecordDecision(s); !errors.Is(err, errBadDecisionLogEntry) {
			t.Errorf("%s: RecordDecision = %v, want the bounds refusal", tt.name, err)
		}
		if _, err := os.Stat(decisionsLogPath(d.o().StateDir)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: the refused settlement left a file behind (stat: %v)", tt.name, err)
		}
	}
}

func TestRecordDecision_FreezesWhatItRecords(t *testing.T) {
	// Everything the entry holds is the settlement's own copy: the
	// case, the proposal, the applied decision and the run ids keep
	// moving after the capture, and the settled line never moves with
	// them (FR-002's immutability).
	d := owningDispatcher(t)
	s := baseSettlement()
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	s.Case.PRs[0] = 99
	s.Proposal.Decision.Summary = "changed after"
	s.Opinions[0].Text = "changed after"
	s.Applied.Summary = "changed after"
	s.Applied.Options[0] = "changed after"
	s.RunIDs[0] = "gone-after"
	lines := logLines(t, d.o().StateDir)
	if len(lines) != 1 {
		t.Fatalf("the log holds %d lines, want the one settlement: %q", len(lines), lines)
	}
	var got DecisionLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("the settled line doesn't parse: %v (line: %s)", err, lines[0])
	}
	if got.Facts.PRs[0] != 40 || got.Applied.Facts.PRs[0] != 40 {
		t.Errorf("facts PRs = %v / applied %v, want both still 40: neither copy aliases the case",
			got.Facts.PRs, got.Applied.Facts.PRs)
	}
	if got.Proposal.Summary != baseProposal().Decision.Summary {
		t.Errorf("Proposal.Summary = %q, want the proposal as it was emitted", got.Proposal.Summary)
	}
	if got.Opinions[0].Text != "the rerun is safe" {
		t.Errorf("Opinions[0].Text = %q, want the opinion as it was emitted", got.Opinions[0].Text)
	}
	if got.Applied.Summary != "link #42 to #40" || got.Applied.Options[0] != "link" {
		t.Errorf("Applied = %q / %q, want the decision as it was accepted", got.Applied.Summary, got.Applied.Options[0])
	}
	if got.RunIDs[0] != "luna|gh-hud-1|2026-12-28T10:30:00Z" {
		t.Errorf("RunIDs[0] = %q, want the id the settlement named", got.RunIDs[0])
	}
}

func TestRecordDecision_KeepsALinkToARunTheDispatcherNoLongerHolds(t *testing.T) {
	// Runs leave by their own retention; the log keeps its 180 days.
	// The settlement names a run no store holds anymore, and the
	// entry is still written and still served with the id intact:
	// run ids are ID-like strings at the write path, never
	// existence-checked (data-model.md RunLink). The consumer joins
	// the id against Snapshot.runs and renders the gap as "run
	// expired" — the log's one job is to keep the link that names
	// it, so a later existence check would break the edge the
	// data model promises.
	d := owningDispatcher(t)
	s := baseSettlement()
	s.RunIDs = []string{"luna|gh-hud-1|2026-12-27T09:00:00Z"}
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	page, err := d.ListDecisions(Filter{})
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	if page.Total != 1 || len(page.Entries) != 1 {
		t.Fatalf("the page holds %d of %d entries, want the one settlement", len(page.Entries), page.Total)
	}
	if got := page.Entries[0]; !slices.Equal(got.RunIDs, s.RunIDs) {
		t.Errorf("RunIDs = %q, want %q intact: the link outlives the run", got.RunIDs, s.RunIDs)
	}
}

func TestRecordDecision_NothingAppliedStaysOffTheLine(t *testing.T) {
	// A rejected proposal applied nothing, and the entry says so the
	// one way the data model fixes: applied absent, nil when read
	// (FR-005).
	d := owningDispatcher(t)
	s := baseSettlement()
	s.Settlement = SettlementRejected
	s.Applied = nil
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	lines := logLines(t, d.o().StateDir)
	if len(lines) != 1 {
		t.Fatalf("the log holds %d lines, want the one settlement: %q", len(lines), lines)
	}
	if bytes.Contains([]byte(lines[0]), []byte(`"applied"`)) {
		t.Errorf("the rejected line carries an applied key: %s", lines[0])
	}
	var got DecisionLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("the settled line doesn't parse: %v (line: %s)", err, lines[0])
	}
	if got.Applied != nil {
		t.Errorf("Applied = %+v, want nil: a rejected proposal applied nothing (FR-005)", got.Applied)
	}
	if got.Settlement != SettlementRejected {
		t.Errorf("Settlement = %q, want %q", got.Settlement, SettlementRejected)
	}
}

func TestRecordDecision_SanitizesTheAppliedDecision(t *testing.T) {
	// FR-010's redactor over the applied decision's text — the fields
	// data-model.md says applied carries: a control character becomes a
	// space, and a token buried past the summary's bound never reaches
	// the file's bytes.
	token := "ghp_" + strings.Repeat("a", 36)
	d := owningDispatcher(t)
	s := baseSettlement()
	s.Applied.Summary = strings.Repeat("x", maxProposalSummary+40) + " " + token
	s.Applied.Options = []string{"line\nbreak\x00"}
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(token)) {
		t.Fatalf("the log's bytes hold the raw token: %q", data)
	}
	var got DecisionLogEntry
	if err := json.Unmarshal(bytes.Split(data, []byte("\n"))[0], &got); err != nil {
		t.Fatalf("the settled line doesn't parse: %v (line: %s)", err, data)
	}
	if want := strings.Repeat("x", maxProposalSummary-1) + "…"; got.Applied.Summary != want {
		t.Errorf("Applied.Summary = %q, want the %d-rune clip", got.Applied.Summary, maxProposalSummary)
	}
	if got.Applied.Options[0] != "line break " {
		t.Errorf("Applied.Options[0] = %q, want the control characters spaced", got.Applied.Options[0])
	}
}

func TestAppendDecisionLog_AppendsOneLinePerEntry(t *testing.T) {
	d := owningDispatcher(t)
	first, second := baseEntry(), baseEntry()
	if first.ID == second.ID {
		t.Fatalf("the mints share an id %q: every settlement is its own entry", first.ID)
	}
	// The write path runs under d.mu — the *Locked names say whose
	// callers hold it — so the tests hold it around each call the
	// settlement paths will make.
	d.mu.Lock()
	errFirst := d.appendDecisionLogLocked(first)
	errSecond := d.appendDecisionLogLocked(second)
	d.mu.Unlock()
	if errFirst != nil {
		t.Fatalf("append first: %v", errFirst)
	}
	if errSecond != nil {
		t.Fatalf("append second: %v", errSecond)
	}
	lines := logLines(t, d.o().StateDir)
	if len(lines) != 2 {
		t.Fatalf("the log holds %d lines, want 2: %q", len(lines), lines)
	}
	var gotFirst, gotSecond DecisionLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &gotFirst); err != nil {
		t.Fatalf("line 1 doesn't parse: %v (line: %s)", err, lines[0])
	}
	if err := json.Unmarshal([]byte(lines[1]), &gotSecond); err != nil {
		t.Fatalf("line 2 doesn't parse: %v (line: %s)", err, lines[1])
	}
	if gotFirst.ID != first.ID {
		t.Errorf("line 1 holds %s, want %s", gotFirst.ID, first.ID)
	}
	if gotSecond.ID != second.ID {
		t.Errorf("line 2 holds %s, want %s: newest last on disk", gotSecond.ID, second.ID)
	}
	fi, err := os.Stat(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != decisionsLogMode {
		t.Errorf("mode = %v, want %v: the log is a state file (FR-013)", fi.Mode().Perm(), decisionsLogMode)
	}
}

func TestAppendDecisionLog_RefusesAnEntryPastTheBounds(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*DecisionLogEntry)
	}{
		{"empty id", func(e *DecisionLogEntry) { e.ID = "" }},
		{"case id disagreeing with kind|repo|check", func(e *DecisionLogEntry) {
			e.CaseID = caseID(CaseSharedFailure, "acme/other", "ci")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := owningDispatcher(t)
			e := baseEntry()
			tt.mutate(&e)
			d.mu.Lock()
			err := d.appendDecisionLogLocked(e)
			d.mu.Unlock()
			if !errors.Is(err, errBadDecisionLogEntry) {
				t.Fatalf("append = %v, want the bounds refusal", err)
			}
			// The gate refuses before the file is touched: nothing was
			// opened, so nothing exists.
			if _, err := os.Stat(decisionsLogPath(d.o().StateDir)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the refused append left a file behind (stat: %v)", err)
			}
		})
	}
}

func TestAppendDecisionLog_StoresNoRawSecret(t *testing.T) {
	// FR-010's fixture, the walk logger's redaction test restated for
	// the log: the token — ghp_ plus 36 characters, a classic GitHub
	// PAT's shape, invented here, never a live one — must never survive
	// into the file's bytes, wherever in a field it lands: buried past
	// a bound, straddling the clip, split across a control character,
	// or carried by every untrusted field at once.
	token := "ghp_" + strings.Repeat("a", 36)

	t.Run("buried past the brief's bound", func(t *testing.T) {
		// The way a real secret sits buried deep in a long brief: the
		// bound cuts everything past it, token included, and the
		// record survives bounded — exactly maxBriefText runes ending
		// at the marker.
		d := owningDispatcher(t)
		e := baseEntry()
		e.Brief = strings.Repeat("x", maxBriefText+40) + " " + token
		d.mu.Lock()
		err := d.appendDecisionLogLocked(e)
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("append: %v", err)
		}
		data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(token)) {
			t.Fatalf("the log's bytes hold the raw token: %q", data)
		}
		var got DecisionLogEntry
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("the stored line doesn't parse: %v (line: %s)", err, data)
		}
		if want := strings.Repeat("x", maxBriefText-1) + "…"; got.Brief != want {
			t.Errorf("the stored brief is %d runes, want exactly %d x's and the cut marker",
				utf8.RuneCountInString(got.Brief), maxBriefText-1)
		}
	})
	t.Run("straddling the clip boundary", func(t *testing.T) {
		// The case the clip alone could not hold: the token begins
		// inside the kept prefix, where a bound never touches it, and
		// redaction runs before the clip — so the marker survives
		// inside the bound and no fragment of the token does.
		d := owningDispatcher(t)
		e := baseEntry()
		e.Brief = strings.Repeat("y", maxBriefText-25) + token
		d.mu.Lock()
		err := d.appendDecisionLogLocked(e)
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("append: %v", err)
		}
		data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(token)) {
			t.Fatalf("the log's bytes hold the raw token: %q", data)
		}
		if bytes.Contains(data, []byte("ghp_")) {
			t.Fatalf("the log's bytes hold the token's prefix: %q", data)
		}
		var got DecisionLogEntry
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("the stored line doesn't parse: %v (line: %s)", err, data)
		}
		if want := strings.Repeat("y", maxBriefText-25) + redactionMarker; got.Brief != want {
			t.Errorf("the stored brief is %d runes, want the %d y's and the redaction marker",
				utf8.RuneCountInString(got.Brief), maxBriefText-25)
		}
	})
	t.Run("split across a control character", func(t *testing.T) {
		// A token broken by a control character never reassembles: the
		// NUL becomes a space before the redaction scans, so the token
		// up to the space is redacted and the tail after it survives as
		// plain text — no run of bytes in the file spells the token
		// (FR-010).
		d := owningDispatcher(t)
		e := baseEntry()
		e.Brief = "ghp_" + strings.Repeat("a", 18) + "\x00" + strings.Repeat("a", 18)
		d.mu.Lock()
		err := d.appendDecisionLogLocked(e)
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("append: %v", err)
		}
		data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(token)) {
			t.Fatalf("the log's bytes hold the raw token: %q", data)
		}
		if bytes.Contains(data, []byte("ghp_")) {
			t.Fatalf("the log's bytes hold the token's prefix: %q", data)
		}
		d.mu.Lock()
		read, errRead := d.readDecisionLogLocked()
		d.mu.Unlock()
		if errRead != nil {
			t.Fatalf("read: %v", errRead)
		}
		if len(read.entries) != 1 {
			t.Fatalf("the read returned %d entries, want 1: %+v", len(read.entries), read.entries)
		}
		want := redactionMarker + " " + strings.Repeat("a", 18)
		if read.entries[0].Brief != want {
			t.Errorf("the read brief = %q, want the redacted form %q", read.entries[0].Brief, want)
		}
	})
	t.Run("buried in every untrusted field", func(t *testing.T) {
		// The brief, the proposal's summary, an option, an opinion and
		// the applied decision's summary and option each carry the
		// token past their own bound: every field is bounded
		// independently, the record survives with none of the secret,
		// and no byte of the file holds the whole token.
		d := owningDispatcher(t)
		e := baseEntry()
		e.Brief = strings.Repeat("x", maxBriefText+40) + " " + token
		prop := newProposalSnapshot(baseProposal())
		prop.Summary = strings.Repeat("s", maxProposalSummary+40) + " " + token
		prop.Options = []string{strings.Repeat("o", maxProposalSummary+40) + " " + token}
		e.Proposal = &prop
		// The opinion mint clips at maxOpinionText, so the over-long
		// text is set by hand past it: the write path must bound it.
		op := newOpinion("provider/model", "opinion", opinionWhen)
		op.Text = strings.Repeat("t", maxOpinionText+40) + " " + token
		e.Opinions = []Opinion{op}
		// The applied decision carries the same untrusted text (FR-010):
		// its summary and option carry the token past the proposal's
		// bound, the window sanitizeAppliedDecision takes.
		installApplied(&e)
		e.Applied.Summary = strings.Repeat("a", maxProposalSummary+40) + " " + token
		e.Applied.Options = []string{strings.Repeat("p", maxProposalSummary+40) + " " + token}
		d.mu.Lock()
		err := d.appendDecisionLogLocked(e)
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("append: %v", err)
		}
		data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(token)) {
			t.Fatalf("the log's bytes hold the raw token: %q", data)
		}
		if bytes.Contains(data, []byte("ghp_")) {
			t.Fatalf("the log's bytes hold the token's prefix: %q", data)
		}
		var got DecisionLogEntry
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("the stored line doesn't parse: %v (line: %s)", err, data)
		}
		if n := utf8.RuneCountInString(got.Brief); n != maxBriefText {
			t.Errorf("the stored brief is %d runes, want exactly %d", n, maxBriefText)
		}
		if got.Proposal == nil {
			t.Fatal("Proposal = nil, want the bounded snapshot")
		}
		if n := utf8.RuneCountInString(got.Proposal.Summary); n != maxProposalSummary {
			t.Errorf("the stored summary is %d runes, want exactly %d", n, maxProposalSummary)
		}
		if len(got.Proposal.Options) != 1 || utf8.RuneCountInString(got.Proposal.Options[0]) != maxProposalSummary {
			t.Errorf("the stored options = %q, want the one option clipped into the summary's bound", got.Proposal.Options)
		}
		if len(got.Opinions) != 1 || utf8.RuneCountInString(got.Opinions[0].Text) != maxOpinionText {
			t.Errorf("the stored opinion text is %d runes, want exactly %d",
				utf8.RuneCountInString(got.Opinions[0].Text), maxOpinionText)
		}
		if got.Applied == nil {
			t.Fatal("Applied = nil, want the bounded applied decision")
		}
		if n := utf8.RuneCountInString(got.Applied.Summary); n != maxProposalSummary {
			t.Errorf("the stored applied summary is %d runes, want exactly %d", n, maxProposalSummary)
		}
		if len(got.Applied.Options) != 1 || utf8.RuneCountInString(got.Applied.Options[0]) != maxProposalSummary {
			t.Errorf("the stored applied options = %q, want the one option clipped into the summary's bound", got.Applied.Options)
		}
	})
}

func TestAppendDecisionLog_FollowerNeverWritesTheOwnersLog(t *testing.T) {
	owner := owningDispatcher(t)
	// The owner's flock keeps a second dispatcher on the same state dir a
	// follower, the way TestWrapUpRelease_OwnerOnly stages one.
	follower, err := New(Options{StateDir: owner.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	defer follower.Close()
	follower.mu.Lock()
	err = follower.appendDecisionLogLocked(baseEntry())
	follower.mu.Unlock()
	if err != nil {
		t.Fatalf("a follower's append = %v, want nil: it declines silently, like every other save", err)
	}
	if _, err := os.Stat(decisionsLogPath(owner.o().StateDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the follower created the owner's log (stat: %v)", err)
	}
	// The owner's own append still lands: the follower's no-op took
	// neither the file nor the lock away.
	owner.mu.Lock()
	err = owner.appendDecisionLogLocked(baseEntry())
	owner.mu.Unlock()
	if err != nil {
		t.Fatalf("owner append after the follower's: %v", err)
	}
	if lines := logLines(t, owner.o().StateDir); len(lines) != 1 {
		t.Errorf("the log holds %d lines, want 1: %q", len(lines), lines)
	}
}

func TestAppendDecisionLog_WrapsAnOpenFailure(t *testing.T) {
	// A state dir that is really a file: every open under it fails. The
	// lock is placed by hand — acquireOwnership opens its lock file inside
	// the state dir, so a dispatcher this broken could never take the
	// lock the normal way.
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(blocked)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := &Dispatcher{opts: Options{StateDir: blocked}, lock: f}
	d.mu.Lock()
	err = d.appendDecisionLogLocked(baseEntry())
	d.mu.Unlock()
	if err == nil {
		t.Fatal("append = nil, want the open failure")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "open" {
		t.Fatalf("append = %v, want the open's *os.PathError wrapped, not another shape", err)
	}
	if !strings.HasPrefix(err.Error(), "append decision log: ") {
		t.Errorf("append = %v, want the append's own context wrapped around it", err)
	}
}

func TestMonotonicDecidedAt_KeepsTheLogMovingForward(t *testing.T) {
	// Fixed moments, never time.Now: the guard is arithmetic on stamps,
	// and every row pins one rule of data-model.md's "last.decided_at +
	// 1ns" exactly.
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	last := now.Add(-time.Hour)
	tests := []struct {
		name    string
		decided time.Time
		last    time.Time
		want    time.Time
	}{
		{"stamp after the last entry", now, last, now},
		{"stamp equal to the last entry is kept", now, now, now},
		{"clock backward: bump to last + 1ns", now.Add(-2 * time.Hour), last, last.Add(time.Nanosecond)},
		{"empty log: nothing to sit before", now, time.Time{}, now},
		{"unstamped entry passes through for the gate to refuse", time.Time{}, last, time.Time{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := monotonicDecidedAt(tt.decided, tt.last)
			if !got.Equal(tt.want) {
				t.Errorf("monotonicDecidedAt(%v, %v) = %v, want %v", tt.decided, tt.last, got, tt.want)
			}
		})
	}
}

func TestRetainedDecisions_KeepsTheWindowInclusive(t *testing.T) {
	// Fixed moments, never the clock: the boundary FR-009 keeps
	// inclusive — an entry decided exactly now-180d stays, one decided
	// a nanosecond before it goes — pinned as arithmetic, apart from
	// any file, the same way the guard's own test pins its rules.
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	atFloor := now.Add(-decisionRetention)
	older := atFloor.Add(-time.Nanosecond)
	entries := []DecisionLogEntry{
		entryFor("acme/app", "older", older),
		entryFor("acme/app", "floor", atFloor),
		entryFor("acme/app", "newer", now.Add(-time.Hour)),
	}
	retained, expired := retainedDecisions(entries, now)
	if expired != 1 {
		t.Errorf("expired = %d, want 1: only the entry before the floor", expired)
	}
	if got, want := pageIDs(retained), []string{entries[1].ID, entries[2].ID}; !slices.Equal(got, want) {
		t.Errorf("retained = %v, want the floor entry and the newer one, in order", got)
	}
	// A window that has moved past everything retains nothing — the
	// rewrite compaction would make is the empty file, retention's end
	// state, never a missing one.
	retained, expired = retainedDecisions(entries, now.Add(decisionRetention))
	if len(retained) != 0 || expired != len(entries) {
		t.Errorf("retainedDecisions past everything = %d retained, %d expired, want none and all", len(retained), expired)
	}
	// An empty log retains nothing and expires nothing.
	if retained, expired = retainedDecisions(nil, now); len(retained) != 0 || expired != 0 {
		t.Errorf("retainedDecisions(nil) = %d retained, %d expired, want none of either", len(retained), expired)
	}
}

func TestAppendDecisionLog_GuardsAClockThatMovedBackward(t *testing.T) {
	// quickstart's edge case: "Clock backward between two writes →
	// second entry's decided_at = first + 1ns". The last entry is
	// stamped an hour ahead of the real clock — the shape a hub is in
	// after its clock is corrected backward — seeded by stamp, never by
	// sleeping, so the scenario is exact.
	d := owningDispatcher(t)
	ahead := time.Now().UTC().Add(time.Hour)
	seed := baseEntry()
	seed.DecidedAt = ahead
	d.mu.Lock()
	errSeed := d.appendDecisionLogLocked(seed)
	d.mu.Unlock()
	if errSeed != nil {
		t.Fatalf("seed append: %v", errSeed)
	}
	next := baseEntry() // minted now: a stamp that sits before the seed's
	if !next.DecidedAt.Before(ahead) {
		t.Fatalf("the minted stamp %v is not before the seed's %v: the scenario collapsed", next.DecidedAt, ahead)
	}
	d.mu.Lock()
	errNext := d.appendDecisionLogLocked(next)
	d.mu.Unlock()
	if errNext != nil {
		t.Fatalf("append under a backward clock: %v", errNext)
	}
	d.mu.Lock()
	read, errRead := d.readDecisionLogLocked()
	d.mu.Unlock()
	if errRead != nil {
		t.Fatalf("read: %v", errRead)
	}
	if len(read.entries) != 2 {
		t.Fatalf("the read returned %d entries, want 2: %+v", len(read.entries), read.entries)
	}
	if !read.entries[0].DecidedAt.Equal(ahead) {
		t.Errorf("the seed's decided_at = %v, want the seeded %v: the guard must not rewrite the past",
			read.entries[0].DecidedAt, ahead)
	}
	if want := ahead.Add(time.Nanosecond); !read.entries[1].DecidedAt.Equal(want) {
		t.Errorf("the guarded decided_at = %v, want the last entry's + 1ns (%v)", read.entries[1].DecidedAt, want)
	}
}

func TestAppendDecisionLog_KeepsAForwardClock(t *testing.T) {
	// The honest clock: a stamp after the log's last entry is kept
	// exactly as minted — the guard moves nothing it doesn't have to.
	d := owningDispatcher(t)
	behind := time.Now().UTC().Add(-time.Hour)
	seed := baseEntry()
	seed.DecidedAt = behind
	d.mu.Lock()
	errSeed := d.appendDecisionLogLocked(seed)
	d.mu.Unlock()
	if errSeed != nil {
		t.Fatalf("seed append: %v", errSeed)
	}
	next := baseEntry() // minted now: after the seeded last entry
	if !next.DecidedAt.After(behind) {
		t.Fatalf("the minted stamp %v is not after the seed's %v: the scenario collapsed", next.DecidedAt, behind)
	}
	d.mu.Lock()
	errNext := d.appendDecisionLogLocked(next)
	d.mu.Unlock()
	if errNext != nil {
		t.Fatalf("append: %v", errNext)
	}
	d.mu.Lock()
	read, errRead := d.readDecisionLogLocked()
	d.mu.Unlock()
	if errRead != nil {
		t.Fatalf("read: %v", errRead)
	}
	if len(read.entries) != 2 {
		t.Fatalf("the read returned %d entries, want 2: %+v", len(read.entries), read.entries)
	}
	if !read.entries[1].DecidedAt.Equal(next.DecidedAt) {
		t.Errorf("the stored decided_at = %v, want the minted %v unchanged", read.entries[1].DecidedAt, next.DecidedAt)
	}
}

func TestAppendDecisionLog_GuardSurvivesARestart(t *testing.T) {
	// The guard measures against the file, not memory: a hub that
	// restarts between two writes must still guard the second against
	// the first — the clock can move backward across a restart too.
	dir := t.TempDir()
	d1, err := New(Options{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d1.Close)
	ahead := time.Now().UTC().Add(time.Hour)
	seed := baseEntry()
	seed.DecidedAt = ahead
	d1.mu.Lock()
	err = d1.appendDecisionLogLocked(seed)
	d1.mu.Unlock()
	if err != nil {
		t.Fatalf("seed append: %v", err)
	}
	// Close releases the dispatch lock, so the next dispatcher on the
	// same state dir is a restarted owner, not a follower.
	d1.Close()
	d2, err := New(Options{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d2.Close)
	next := baseEntry() // minted now, with no memory of the seeded entry
	d2.mu.Lock()
	err = d2.appendDecisionLogLocked(next)
	d2.mu.Unlock()
	if err != nil {
		t.Fatalf("append after restart: %v", err)
	}
	d2.mu.Lock()
	read, errRead := d2.readDecisionLogLocked()
	d2.mu.Unlock()
	if errRead != nil {
		t.Fatalf("read: %v", errRead)
	}
	if len(read.entries) != 2 {
		t.Fatalf("the read returned %d entries, want 2: %+v", len(read.entries), read.entries)
	}
	if want := ahead.Add(time.Nanosecond); !read.entries[1].DecidedAt.Equal(want) {
		t.Errorf("the guarded decided_at = %v, want the last entry's + 1ns (%v)", read.entries[1].DecidedAt, want)
	}
}

// seedDecisionLog plants entries in the log as one file, oldest first —
// the state a hub would have written them into — for the tests whose
// append must find an overflow already there: seeding through the append
// itself would compact the moment the threshold was crossed, so the
// overflow is planted whole, valid lines only.
func seedDecisionLog(t *testing.T, dir string, entries []DecisionLogEntry) {
	t.Helper()
	var buf bytes.Buffer
	for _, e := range entries {
		line, err := decisionLogLine(e)
		if err != nil {
			t.Fatalf("seed line for %s: %v", e.CaseID, err)
		}
		buf.Write(line)
	}
	writeFile(t, decisionsLogPath(dir), buf.String())
}

// expiredDecision mints an entry decided a day past the 180-day floor:
// past the window by a margin no test run's duration could close, the
// shape compaction exists to clear.
func expiredDecision(repo, check string, now time.Time) DecisionLogEntry {
	return entryFor(repo, check, now.Add(-decisionRetention-24*time.Hour))
}

func TestAppendDecisionLog_CompactsPastTheRetentionThreshold(t *testing.T) {
	// research.md Decision 5's eager half: a write that reads more than
	// decisionCompactionThreshold entries past the window rewrites the
	// log without them before the settlement lands, so storage does not
	// grow without bound (SC-008) — and what the window keeps survives
	// in order, the settlement newest last, in a file the rewrite
	// rebuilt through the atomic discipline (FR-013).
	d := owningDispatcher(t)
	now := time.Now().UTC()
	var entries []DecisionLogEntry
	for i := range decisionCompactionThreshold + 1 {
		entries = append(entries, expiredDecision("acme/app", fmt.Sprintf("old%d", i), now))
	}
	kept := []DecisionLogEntry{
		entryFor("acme/app", "new0", now.Add(-2*time.Hour)),
		entryFor("acme/app", "new1", now.Add(-time.Hour)),
	}
	seedDecisionLog(t, d.o().StateDir, append(entries, kept...))

	s := baseSettlement()
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != 3 {
		t.Fatalf("the log holds %d entries, want the two kept seeds and the settlement: %+v", len(got), got)
	}
	wantCaseIDs := []string{kept[0].CaseID, kept[1].CaseID, s.Case.ID}
	for i, want := range wantCaseIDs {
		if got[i].CaseID != want {
			t.Errorf("entry %d = %s, want %s: the kept seeds in order, the settlement newest last (got %v)",
				i, got[i].CaseID, want, pageIDs(got))
		}
	}
	// The rewrite rebuilt the file through atomicfile's temp-and-rename,
	// so the compacted log takes the state-file discipline again.
	fi, err := os.Stat(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != decisionsLogMode {
		t.Errorf("mode = %v, want %v: the compacted file is a state file (FR-013)", fi.Mode().Perm(), decisionsLogMode)
	}
}

func TestAppendDecisionLog_LeavesTheLogAloneAtTheRetentionThreshold(t *testing.T) {
	// "Exceeds 100" is strict: a write that reads exactly the threshold
	// past the window leaves the file alone — the log stays additive —
	// and the expired entries wait on disk for a later write to find one
	// more. The list's lazy floor keeps them out of every read either
	// way (FR-009).
	d := owningDispatcher(t)
	now := time.Now().UTC()
	var entries []DecisionLogEntry
	for i := range decisionCompactionThreshold {
		entries = append(entries, expiredDecision("acme/app", fmt.Sprintf("old%d", i), now))
	}
	kept := entryFor("acme/app", "new", now.Add(-time.Hour))
	seedDecisionLog(t, d.o().StateDir, append(entries, kept))

	if err := d.RecordDecision(baseSettlement()); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != decisionCompactionThreshold+2 {
		t.Fatalf("the log holds %d entries, want every seed and the settlement: nothing compacts at the threshold", len(got))
	}
	if last := got[len(got)-1]; last.CaseID != caseID(CaseSharedFailure, "acme/app", "ci") {
		t.Errorf("the last entry = %s, want the settlement appended after the seeds", last.CaseID)
	}
}

func TestAppendDecisionLog_AFailedCompactionNeverRefusesTheSettlement(t *testing.T) {
	// FR-009's MAY: deleting expired entries is hygiene, so a compaction
	// that cannot happen — here the atomic temp path is a directory, so
	// every rewrite fails while a plain append still can — is a warning
	// through the seam, never a failed settlement. The append lands on
	// the old bytes, expired entries included, and the next write
	// compacts again.
	var logs []string
	d, err := New(Options{StateDir: t.TempDir(), Logf: func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	now := time.Now().UTC()
	var entries []DecisionLogEntry
	for i := range decisionCompactionThreshold + 1 {
		entries = append(entries, expiredDecision("acme/lib", fmt.Sprintf("old%d", i), now))
	}
	seedDecisionLog(t, d.o().StateDir, entries)
	if err := os.Mkdir(decisionsLogPath(d.o().StateDir)+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}

	s := baseSettlement()
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v, want nil: the settlement outranks the hygiene", err)
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != decisionCompactionThreshold+2 {
		t.Fatalf("the log holds %d entries, want every seed and the settlement: the failed rewrite left the old bytes in place", len(got))
	}
	if last := got[len(got)-1]; last.CaseID != s.Case.ID {
		t.Errorf("the last entry = %s, want the settlement landed at the end", last.CaseID)
	}
	// The failure is visible — one line through the seam, the
	// compaction's own context — and nothing else the dispatcher says
	// mentions it.
	var compactionWarnings []string
	for _, line := range logs {
		if strings.HasPrefix(line, "dispatch: the decision log couldn't be compacted: ") {
			compactionWarnings = append(compactionWarnings, line)
		}
	}
	if len(compactionWarnings) != 1 {
		t.Errorf("compaction warnings = %q, want exactly one (all logs: %q)", compactionWarnings, logs)
	}
}

// The boot pass over the log: corruption the scan would skip is said
// out loud at startup, once, through the seam — not held for the first
// list to surface (research.md Decision 6, FR-013).
func TestLoadDecisionLog_SaysTheCorruptionAtBoot(t *testing.T) {
	dir := t.TempDir()
	d1, err := New(Options{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	d1.mu.Lock()
	err = d1.appendDecisionLogLocked(baseEntry())
	d1.mu.Unlock()
	if err != nil {
		t.Fatalf("seed append: %v", err)
	}
	d1.Close()
	f, err := os.OpenFile(decisionsLogPath(dir), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("this line is not json\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	var boot []string
	d2, err := New(Options{StateDir: dir, Logf: func(format string, args ...any) {
		boot = append(boot, fmt.Sprintf(format, args...))
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d2.Close)
	if joined := strings.Join(boot, "\n"); !strings.Contains(joined, "decisions-log: skipping corrupt entry line 2") {
		t.Errorf("boot log = %q, want the corrupt line said at startup", joined)
	}
}

// The history a restart finds is the history the last run wrote: the
// same entries, in the same order, the window holding the same edge,
// the corruption skipped the same way (FR-013, spec US1 AC3).
func TestListDecisions_SurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	d1, err := New(Options{StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	// One entry past retention and two inside the window, oldest first
	// so the monotonic guard never measures backwards.
	entry := func(repo string, at time.Time) DecisionLogEntry {
		e := baseEntry()
		e.Repo = repo
		e.CaseID = caseID(CaseSharedFailure, repo, "ci")
		e.DecidedAt = at
		return e
	}
	now := time.Now().UTC()
	old := entry("acme/old", now.Add(-200*24*time.Hour))
	recent1 := entry("acme/app", now.Add(-time.Hour))
	recent2 := entry("acme/lib", now)
	d1.mu.Lock()
	for _, e := range []DecisionLogEntry{old, recent1, recent2} {
		if err := d1.appendDecisionLogLocked(e); err != nil {
			d1.mu.Unlock()
			t.Fatalf("seed append: %v", err)
		}
	}
	d1.mu.Unlock()
	f, err := os.OpenFile(decisionsLogPath(dir), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("this line is not json\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	before, err := d1.ListDecisions(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if before.Total != 2 || len(before.Entries) != 2 || len(before.Warnings) != 1 {
		t.Fatalf("before = %+v, want the two in-window entries and the one warning", before)
	}
	if before.Entries[0].CaseID != recent2.CaseID || before.Entries[1].CaseID != recent1.CaseID {
		t.Fatalf("before order = %s, %s, want newest first", before.Entries[0].CaseID, before.Entries[1].CaseID)
	}

	// Close releases the dispatch lock, so the next dispatcher on the
	// same state dir is a restarted owner, not a follower.
	d1.Close()
	var boot []string
	d2, err := New(Options{StateDir: dir, Logf: func(format string, args ...any) {
		boot = append(boot, fmt.Sprintf(format, args...))
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d2.Close)
	if joined := strings.Join(boot, "\n"); !strings.Contains(joined, "skipping corrupt entry line 4") {
		t.Errorf("boot log = %q, want the corrupt line said at startup", joined)
	}
	after, err := d2.ListDecisions(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if after.Total != before.Total || len(after.Entries) != len(before.Entries) ||
		after.Entries[0].CaseID != before.Entries[0].CaseID || after.Entries[1].CaseID != before.Entries[1].CaseID ||
		!after.Entries[0].DecidedAt.Equal(before.Entries[0].DecidedAt) ||
		!after.Entries[1].DecidedAt.Equal(before.Entries[1].DecidedAt) ||
		len(after.Warnings) != len(before.Warnings) || after.Warnings[0] != before.Warnings[0] {
		t.Errorf("after = %+v, want the same page the restart started with: %+v", after, before)
	}
}

func TestAppendDecisionLog_RefusesAnUnstampedEntry(t *testing.T) {
	// The mint always stamps, so a zero decided_at is a missing stamp —
	// a bug, not a backward clock. The guard must not manufacture
	// last+1ns for it; the gate refuses it and the log keeps only what
	// it already holds.
	d := owningDispatcher(t)
	d.mu.Lock()
	errSeed := d.appendDecisionLogLocked(baseEntry())
	d.mu.Unlock()
	if errSeed != nil {
		t.Fatalf("seed append: %v", errSeed)
	}
	before, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	unstamped := baseEntry()
	unstamped.DecidedAt = time.Time{}
	d.mu.Lock()
	err = d.appendDecisionLogLocked(unstamped)
	d.mu.Unlock()
	if !errors.Is(err, errBadDecisionLogEntry) {
		t.Fatalf("append = %v, want the bounds refusal", err)
	}
	after, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("the refused append changed the log: before %q, after %q", before, after)
	}
}

func TestRewriteDecisionLog_ReplacesTheFileWhole(t *testing.T) {
	d := owningDispatcher(t)
	kept, dropped := baseEntry(), baseEntry()
	d.mu.Lock()
	errAppend := d.appendDecisionLogLocked(dropped)
	d.mu.Unlock()
	if errAppend != nil {
		t.Fatalf("append: %v", errAppend)
	}
	beforeFi, err := os.Stat(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	// The retention shape: the rewrite carries only what survives.
	d.mu.Lock()
	errRewrite := d.rewriteDecisionLogLocked([]DecisionLogEntry{kept})
	d.mu.Unlock()
	if errRewrite != nil {
		t.Fatalf("rewrite: %v", errRewrite)
	}
	afterFi, err := os.Stat(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	// The rewrite goes through a temp and a rename, never an in-place
	// write: a quit part way through leaves the last whole file.
	if os.SameFile(beforeFi, afterFi) {
		t.Error("the rewrite rewrote in place: a reader mid-rewrite could see half a file")
	}
	lines := logLines(t, d.o().StateDir)
	if len(lines) != 1 {
		t.Fatalf("the log holds %d lines, want 1: a rewrite replaces, never merges", len(lines))
	}
	var got DecisionLogEntry
	if err := json.Unmarshal([]byte(lines[0]), &got); err != nil {
		t.Fatalf("the rewritten line doesn't parse: %v (line: %s)", err, lines[0])
	}
	if got.ID != kept.ID {
		t.Errorf("the log holds %s, want the kept %s", got.ID, kept.ID)
	}
	if afterFi.Mode().Perm() != decisionsLogMode {
		t.Errorf("mode = %v, want %v: the rewrite keeps the state-file mode", afterFi.Mode().Perm(), decisionsLogMode)
	}
	// An append lands after a rewrite: both write paths share one file.
	next := baseEntry()
	d.mu.Lock()
	errNext := d.appendDecisionLogLocked(next)
	d.mu.Unlock()
	if errNext != nil {
		t.Fatalf("append after rewrite: %v", errNext)
	}
	if lines := logLines(t, d.o().StateDir); len(lines) != 2 {
		t.Fatalf("the log holds %d lines, want 2: %q", len(lines), lines)
	}
	// Retention's end state: nothing survives, and the file is empty —
	// not missing, so a reader never mistakes pruned for fresh.
	d.mu.Lock()
	errEmpty := d.rewriteDecisionLogLocked(nil)
	d.mu.Unlock()
	if errEmpty != nil {
		t.Fatalf("rewrite to empty: %v", errEmpty)
	}
	data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	if len(data) != 0 {
		t.Errorf("the pruned log holds %q, want empty", data)
	}
}

func TestRewriteDecisionLog_RefusesAnEntryPastTheBounds(t *testing.T) {
	d := owningDispatcher(t)
	good := baseEntry()
	d.mu.Lock()
	errAppend := d.appendDecisionLogLocked(good)
	d.mu.Unlock()
	if errAppend != nil {
		t.Fatalf("append: %v", errAppend)
	}
	before, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	bad := baseEntry()
	bad.ID = ""
	d.mu.Lock()
	err = d.rewriteDecisionLogLocked([]DecisionLogEntry{good, bad})
	d.mu.Unlock()
	if !errors.Is(err, errBadDecisionLogEntry) {
		t.Fatalf("rewrite = %v, want the bounds refusal", err)
	}
	after, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	// Fail closed: the refused rewrite leaves the old bytes in place,
	// the way saveStateLocked's failed save does.
	if string(after) != string(before) {
		t.Errorf("the refused rewrite changed the log: before %q, after %q", before, after)
	}
}

func TestRewriteDecisionLog_FollowerNeverWritesTheOwnersLog(t *testing.T) {
	owner := owningDispatcher(t)
	owner.mu.Lock()
	errAppend := owner.appendDecisionLogLocked(baseEntry())
	owner.mu.Unlock()
	if errAppend != nil {
		t.Fatalf("owner append: %v", errAppend)
	}
	before, err := os.ReadFile(decisionsLogPath(owner.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	follower, err := New(Options{StateDir: owner.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	defer follower.Close()
	// The strongest rewrite a follower could attempt — emptying the
	// owner's log — declines silently, like every other save.
	follower.mu.Lock()
	errRewrite := follower.rewriteDecisionLogLocked(nil)
	follower.mu.Unlock()
	if errRewrite != nil {
		t.Fatalf("a follower's rewrite = %v, want nil: it declines silently, like every other save", errRewrite)
	}
	after, err := os.ReadFile(decisionsLogPath(owner.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Errorf("the follower's rewrite touched the log: before %q, after %q", before, after)
	}
}

func TestRewriteDecisionLog_WrapsAWriteFailure(t *testing.T) {
	// The same broken state dir as the append's open-failure test: the
	// rewrite reaches its temp write and fails there instead.
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(blocked)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	d := &Dispatcher{opts: Options{StateDir: blocked}, lock: f}
	d.mu.Lock()
	err = d.rewriteDecisionLogLocked([]DecisionLogEntry{baseEntry()})
	d.mu.Unlock()
	if err == nil {
		t.Fatal("rewrite = nil, want the write failure")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "open" {
		t.Fatalf("rewrite = %v, want the temp write's *os.PathError wrapped, not another shape", err)
	}
	if !strings.HasPrefix(err.Error(), "rewrite decision log: ") {
		t.Errorf("rewrite = %v, want the rewrite's own context wrapped around it", err)
	}
}

// entryLine is one entry as the write path would write it — a JSON
// line and the newline that ends it — for seeding a file whose
// neighbors are corrupt. The file itself is staged with writeFile,
// bypassing the write path the way a crash or a bad hand-edit would.
func entryLine(t *testing.T, e DecisionLogEntry) string {
	t.Helper()
	line, err := decisionLogLine(e)
	if err != nil {
		t.Fatal(err)
	}
	return string(line)
}

func TestReadDecisionLog_ReturnsEntriesInDiskOrder(t *testing.T) {
	d := owningDispatcher(t)
	first, second := baseEntry(), baseEntry()
	d.mu.Lock()
	errFirst := d.appendDecisionLogLocked(first)
	errSecond := d.appendDecisionLogLocked(second)
	d.mu.Unlock()
	if errFirst != nil || errSecond != nil {
		t.Fatalf("append: %v, %v", errFirst, errSecond)
	}
	d.mu.Lock()
	read, err := d.readDecisionLogLocked()
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(read.entries) != 2 {
		t.Fatalf("the read returned %d entries, want 2: %+v", len(read.entries), read.entries)
	}
	// Disk order, the order the rewrite expects back: oldest first,
	// newest last.
	if read.entries[0].ID != first.ID || read.entries[1].ID != second.ID {
		t.Errorf("the read returned %s, %s, want %s, %s in disk order",
			read.entries[0].ID, read.entries[1].ID, first.ID, second.ID)
	}
	if want := []int{40, 41}; !slices.Equal(read.entries[0].Facts.PRs, want) {
		t.Errorf("Facts.PRs = %v, want %v: the entry must round-trip whole", read.entries[0].Facts.PRs, want)
	}
	if len(read.warnings) != 0 {
		t.Errorf("the read returned warnings %q, want none for a file the write path wrote", read.warnings)
	}
}

func TestReadDecisionLog_MissingOrEmptyLogReadsEmpty(t *testing.T) {
	t.Run("no log yet", func(t *testing.T) {
		// A fresh state dir has no log: the first append creates it.
		// Reading one that isn't there is the empty log, not a failure.
		d := owningDispatcher(t)
		d.mu.Lock()
		read, err := d.readDecisionLogLocked()
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("read: %v, want nil: a fresh state dir is not a failure", err)
		}
		if len(read.entries) != 0 || len(read.warnings) != 0 {
			t.Errorf("read = entries %d, warnings %q, want neither", len(read.entries), read.warnings)
		}
	})
	t.Run("empty file", func(t *testing.T) {
		// Retention's end state: the rewrite writes an empty file, not
		// a missing one, and the read must not mistake the terminator
		// for a corrupt line.
		d := owningDispatcher(t)
		writeFile(t, decisionsLogPath(d.o().StateDir), "")
		d.mu.Lock()
		read, err := d.readDecisionLogLocked()
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("read: %v, want nil", err)
		}
		if len(read.entries) != 0 || len(read.warnings) != 0 {
			t.Errorf("read = entries %d, warnings %q, want neither", len(read.entries), read.warnings)
		}
	})
}

func TestReadDecisionLog_SkipsMalformedLinesWithWarning(t *testing.T) {
	// FR-015: a corrupt line costs itself, never its neighbors, and the
	// skip is visible — logged through the Logf seam the package's tests
	// capture, and carried back for the surfaces that report it.
	var logged []string
	dir := t.TempDir()
	d := &Dispatcher{opts: Options{StateDir: dir}, logf: func(format string, args ...any) {
		logged = append(logged, fmt.Sprintf(format, args...))
	}}
	a, b := baseEntry(), baseEntry()
	writeFile(t, decisionsLogPath(dir), entryLine(t, a)+"{ not json\n"+entryLine(t, b))
	d.mu.Lock()
	read, err := d.readDecisionLogLocked()
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("read: %v, want nil: a corrupt line is skipped, not fatal (FR-015)", err)
	}
	if len(read.entries) != 2 {
		t.Fatalf("the read returned %d entries, want 2: %+v", len(read.entries), read.entries)
	}
	if read.entries[0].ID != a.ID || read.entries[1].ID != b.ID {
		t.Errorf("the read returned %s, %s, want %s, %s: the entries around the corrupt line survive it",
			read.entries[0].ID, read.entries[1].ID, a.ID, b.ID)
	}
	if len(read.warnings) != 1 {
		t.Fatalf("the read returned %d warnings, want 1: %q", len(read.warnings), read.warnings)
	}
	const wantPrefix = "decisions-log: skipping corrupt entry line 2: "
	if !strings.HasPrefix(read.warnings[0], wantPrefix) {
		t.Errorf("warning = %q, want the %q format research.md Decision 6 fixes", read.warnings[0], wantPrefix)
	}
	if len(logged) != 1 || logged[0] != read.warnings[0] {
		t.Errorf("logged %q, want the same warning the read returned: %q", logged, read.warnings)
	}
}

func TestReadDecisionLog_SkipsEntriesPastTheBounds(t *testing.T) {
	// A line can parse as JSON and still be wrong: the shared gate every
	// writer runs is the reader's gate too, so a hand-edited line past
	// the bounds reads as corrupt, never as history — the identity's
	// bounds here, FR-004's pairing of who settled with how, US2 AC3's
	// different_choice shape, and US2 AC2's rejected shape, each of
	// which a hand-edit can cross or drop but a settled entry never
	// would. The forged line is marshalled straight to the file, the
	// way a hand-edit would, bypassing the gate the write path runs,
	// and the entries around it survive whole.
	tests := []struct {
		name  string
		forge func(*DecisionLogEntry)
		want  string
	}{
		{"an empty id", func(e *DecisionLogEntry) { e.ID = "" },
			"decisions-log: skipping corrupt entry line 2: invalid decision log entry: id is empty"},
		{"a settler crossed with its settlement", func(e *DecisionLogEntry) {
			e.SettledBy, e.Settlement = SettledByOwner, SettlementApplied
		}, `decisions-log: skipping corrupt entry line 2: invalid decision log entry: an owner settles by approved, rejected or different_choice, never applied (case id: "shared_failure|acme/app|ci")`},
		{"a different choice without its proposal", func(e *DecisionLogEntry) {
			e.SettledBy, e.Settlement = SettledByOwner, SettlementDifferentChoice
			installDifferentChoice(e)
			e.Proposal = nil
		}, `decisions-log: skipping corrupt entry line 2: invalid decision log entry: a different choice without the proposal it was different from (case id: "shared_failure|acme/app|ci")`},
		{"a rejection that claims something was applied", func(e *DecisionLogEntry) {
			e.SettledBy, e.Settlement = SettledByOwner, SettlementRejected
			installApplied(e)
		}, `decisions-log: skipping corrupt entry line 2: invalid decision log entry: a rejection that applied something (case id: "shared_failure|acme/app|ci")`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			d := &Dispatcher{opts: Options{StateDir: dir}}
			a, b := baseEntry(), baseEntry()
			bad := baseEntry()
			tt.forge(&bad)
			raw, err := json.Marshal(bad)
			if err != nil {
				t.Fatal(err)
			}
			writeFile(t, decisionsLogPath(dir), entryLine(t, a)+string(raw)+"\n"+entryLine(t, b))
			d.mu.Lock()
			read, err := d.readDecisionLogLocked()
			d.mu.Unlock()
			if err != nil {
				t.Fatalf("read: %v, want nil", err)
			}
			if len(read.entries) != 2 {
				t.Fatalf("the read returned %d entries, want 2: %+v", len(read.entries), read.entries)
			}
			if read.entries[0].ID != a.ID || read.entries[1].ID != b.ID {
				t.Errorf("the read returned %s, %s, want %s, %s", read.entries[0].ID, read.entries[1].ID, a.ID, b.ID)
			}
			if len(read.warnings) != 1 || read.warnings[0] != tt.want {
				t.Errorf("warnings = %q, want exactly [%q]", read.warnings, tt.want)
			}
		})
	}
}

func TestReadDecisionLog_TornTailIsSkippedNotFatal(t *testing.T) {
	// quickstart's corruption-resilience case: a crash mid-append tears
	// the line it was writing — no closing quote, no newline — and the
	// entries before it survive (research.md Decision 1's promise).
	dir := t.TempDir()
	d := &Dispatcher{opts: Options{StateDir: dir}}
	a := baseEntry()
	writeFile(t, decisionsLogPath(dir), entryLine(t, a)+`{"id":"abc`)
	d.mu.Lock()
	read, err := d.readDecisionLogLocked()
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("read: %v, want nil: a torn tail is skipped, not fatal", err)
	}
	if len(read.entries) != 1 || read.entries[0].ID != a.ID {
		t.Errorf("the read returned %+v, want the one whole entry %s", read.entries, a.ID)
	}
	const wantPrefix = "decisions-log: skipping corrupt entry line 2: "
	if len(read.warnings) != 1 || !strings.HasPrefix(read.warnings[0], wantPrefix) {
		t.Errorf("warnings = %q, want one naming line 2 with the %q format", read.warnings, wantPrefix)
	}
}

func TestReadDecisionLog_WarningsStayOneLine(t *testing.T) {
	// A corrupt line's warning carries the entry's own validate error,
	// and that error echoes the case id through AuditEcho — Quote folds
	// a newline or a tab into an escape, and the cut at 32 runes keeps
	// a hostile payload from flooding the log. The case a hand-edit or
	// an attacker writes: an entry whose kind is empty — the branch
	// that echoes the case id — carrying a case id with a line break
	// and a tab stitched into it. The skip warning must stay one line:
	// no raw newline or tab, the escape spelled out, the cut marked —
	// or the corrupt line could forge the lines after it in every log
	// that carries the scan's warnings.
	dir := t.TempDir()
	d := &Dispatcher{opts: Options{StateDir: dir}}
	a := baseEntry()
	var m map[string]any
	if err := json.Unmarshal([]byte(entryLine(t, a)), &m); err != nil {
		t.Fatalf("the seeded line doesn't parse: %v", err)
	}
	m["kind"] = ""
	m["case_id"] = "shared|acme/app|ci\nEVIL: forged\tlines"
	hostile, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, decisionsLogPath(dir), string(hostile)+"\n")
	d.mu.Lock()
	read, err := d.readDecisionLogLocked()
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("read: %v, want nil: a hostile case id is skipped, not fatal", err)
	}
	if len(read.entries) != 0 {
		t.Fatalf("the read returned %d entries, want none: the hostile line is skipped", len(read.entries))
	}
	if len(read.warnings) != 1 {
		t.Fatalf("warnings = %q, want the one skip warning", read.warnings)
	}
	warning := read.warnings[0]
	if !strings.Contains(warning, "kind is empty") || !strings.Contains(warning, "case id") {
		t.Errorf("warning = %q, want it to name the kind and echo the case id", warning)
	}
	if strings.Contains(warning, "\n") || strings.Contains(warning, "\t") {
		t.Errorf("warning = %q, want no raw newline or tab: AuditEcho must keep the warning one line", warning)
	}
	if !strings.Contains(warning, `\nEVIL`) {
		t.Errorf("warning = %q, want the escaped newline spelled out", warning)
	}
	if !strings.Contains(warning, "…") {
		t.Errorf("warning = %q, want the cut's marker: the hostile id runs past the echo's bound", warning)
	}
}

// failReader is an io.Reader that always fails, for the scan's
// read-error branch: no file-level test can produce one.
type failReader struct{ err error }

func (r failReader) Read([]byte) (int, error) { return 0, r.err }

// TestScanDecisionLogLines covers the scan's line reader directly — the
// shapes a bufio.Reader forces on a newline-delimited scan, which the
// file-level tests above reach only through a real read: a line longer
// than the reader's 64KiB buffer must arrive whole through the carry, a
// line past maxDecisionLogLine must be delivered as nil — warned about
// and skipped, never buffered — on both its newline-terminated and
// torn-tail forms, and a read failure must come back as the error
// without a line delivered after it.
func TestScanDecisionLogLines(t *testing.T) {
	t.Run("a line past the reader's buffer arrives whole", func(t *testing.T) {
		long := strings.Repeat("x", 70<<10) // past the 64KiB reader buffer, under the line cap
		var lines []string
		err := scanDecisionLogLines(bufio.NewReaderSize(strings.NewReader(long+"\nok\n"), 64<<10), func(line []byte, lineNo int) {
			if line == nil {
				t.Errorf("line %d delivered as too long, want it whole", lineNo)
				return
			}
			lines = append(lines, string(line))
		})
		if err != nil {
			t.Fatalf("scanDecisionLogLines: %v", err)
		}
		if len(lines) != 2 || lines[0] != long || lines[1] != "ok" {
			t.Errorf("scan handed %d lines, want the %d-byte line and \"ok\"", len(lines), len(long))
		}
	})
	t.Run("a line past the cap is skipped, not buffered", func(t *testing.T) {
		huge := strings.Repeat("x", maxDecisionLogLine+1)
		var nils, whole []int
		err := scanDecisionLogLines(bufio.NewReaderSize(strings.NewReader(huge+"\nok\n"), 64<<10), func(line []byte, lineNo int) {
			if line == nil {
				nils = append(nils, lineNo)
				return
			}
			whole = append(whole, lineNo)
		})
		if err != nil {
			t.Fatalf("scanDecisionLogLines: %v", err)
		}
		if !slices.Equal(nils, []int{1}) || !slices.Equal(whole, []int{2}) {
			t.Errorf("too-long lines %v, whole lines %v; want [1] and [2]", nils, whole)
		}
	})
	t.Run("a torn tail past the cap is skipped too", func(t *testing.T) {
		huge := strings.Repeat("x", maxDecisionLogLine+1) // no newline after it
		var nils, whole []int
		err := scanDecisionLogLines(bufio.NewReaderSize(strings.NewReader(huge), 64<<10), func(line []byte, lineNo int) {
			if line == nil {
				nils = append(nils, lineNo)
				return
			}
			whole = append(whole, lineNo)
		})
		if err != nil {
			t.Fatalf("scanDecisionLogLines: %v", err)
		}
		if !slices.Equal(nils, []int{1}) || len(whole) != 0 {
			t.Errorf("too-long lines %v, whole lines %v; want [1] and none", nils, whole)
		}
	})
	t.Run("a line the accumulating branch saw cross is discarded whole", func(t *testing.T) {
		// Past the cap by two reader buffers: the accumulating branch
		// watches the carry cross the cap and discards the rest, so the
		// line never reaches the join.
		huge := strings.Repeat("x", maxDecisionLogLine+2*(64<<10))
		var nils, whole []int
		err := scanDecisionLogLines(bufio.NewReaderSize(strings.NewReader(huge+"\nok\n"), 64<<10), func(line []byte, lineNo int) {
			if line == nil {
				nils = append(nils, lineNo)
				return
			}
			whole = append(whole, lineNo)
		})
		if err != nil {
			t.Fatalf("scanDecisionLogLines: %v", err)
		}
		if !slices.Equal(nils, []int{1}) || !slices.Equal(whole, []int{2}) {
			t.Errorf("too-long lines %v, whole lines %v; want [1] and [2]", nils, whole)
		}
	})
	t.Run("a torn tail the accumulating branch saw cross is discarded whole", func(t *testing.T) {
		huge := strings.Repeat("x", maxDecisionLogLine+2*(64<<10)) // no newline after it
		var nils, whole []int
		err := scanDecisionLogLines(bufio.NewReaderSize(strings.NewReader(huge), 64<<10), func(line []byte, lineNo int) {
			if line == nil {
				nils = append(nils, lineNo)
				return
			}
			whole = append(whole, lineNo)
		})
		if err != nil {
			t.Fatalf("scanDecisionLogLines: %v", err)
		}
		if !slices.Equal(nils, []int{1}) || len(whole) != 0 {
			t.Errorf("too-long lines %v, whole lines %v; want [1] and none", nils, whole)
		}
	})
	t.Run("a read failure comes back as the error", func(t *testing.T) {
		want := errors.New("the disk went away")
		err := scanDecisionLogLines(bufio.NewReader(failReader{want}), func(line []byte, lineNo int) {
			t.Errorf("line %d delivered after the read failed", lineNo)
		})
		if !errors.Is(err, want) {
			t.Errorf("err = %v, want %v", err, want)
		}
	})
}

func TestReadDecisionLog_AppendAfterCorruptionPreservesValidEntries(t *testing.T) {
	// FR-015's second clause: the next valid write MUST NOT overwrite
	// prior valid entries. The append lands after everything on disk —
	// the corrupt line included — so nothing is lost; the corrupt line
	// stays until a rewrite compacts it away.
	d := owningDispatcher(t)
	a, b, c := baseEntry(), baseEntry(), baseEntry()
	writeFile(t, decisionsLogPath(d.o().StateDir), entryLine(t, a)+"{ not json\n"+entryLine(t, b))
	d.mu.Lock()
	errAppend := d.appendDecisionLogLocked(c)
	d.mu.Unlock()
	if errAppend != nil {
		t.Fatalf("append into a corrupt log: %v", errAppend)
	}
	if lines := logLines(t, d.o().StateDir); len(lines) != 4 {
		t.Fatalf("the log holds %d lines, want 4 — a, corrupt, b, c — nothing overwritten: %q", len(lines), lines)
	}
	d.mu.Lock()
	read, err := d.readDecisionLogLocked()
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if len(read.entries) != 3 {
		t.Fatalf("the read returned %d entries, want 3: %+v", len(read.entries), read.entries)
	}
	if read.entries[0].ID != a.ID || read.entries[1].ID != b.ID || read.entries[2].ID != c.ID {
		t.Errorf("the read returned %+v, want %s, %s, %s in disk order", read.entries, a.ID, b.ID, c.ID)
	}
	if len(read.warnings) != 1 {
		t.Errorf("warnings = %q, want the one corrupt line still on disk", read.warnings)
	}
}

func TestAppendDecisionLog_RepairsATornTailBeforeAppending(t *testing.T) {
	// The crash-safety hole the torn-tail read test left open: a crash
	// mid-append tears the line it was writing, the read skips the
	// fragment — and the next append, O_APPEND, lands straight after
	// the unterminated bytes, fusing the new settlement onto the
	// fragment. One unparseable line then holds both records, and the
	// scan drops the pair: the torn one by design, the new settlement
	// never by design. The write path repairs the tail before it
	// appends — research.md Decision 1's crash is the one the design
	// plans for — so the fragment is trimmed to the last whole line
	// and the settlement lands on its own.
	t.Run("a torn tail is trimmed before the settlement lands", func(t *testing.T) {
		d := owningDispatcher(t)
		a, b, c := baseEntry(), baseEntry(), baseEntry()
		writeFile(t, decisionsLogPath(d.o().StateDir), entryLine(t, a)+entryLine(t, b)+`{"id":"abc`)
		d.mu.Lock()
		err := d.appendDecisionLogLocked(c)
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("append past a torn tail: %v", err)
		}
		if lines := logLines(t, d.o().StateDir); len(lines) != 3 {
			t.Fatalf("the log holds %d lines, want 3 — a, b, c, the fragment trimmed away: %q", len(lines), lines)
		}
		d.mu.Lock()
		read, errRead := d.readDecisionLogLocked()
		d.mu.Unlock()
		if errRead != nil {
			t.Fatalf("read: %v", errRead)
		}
		if got, want := pageIDs(read.entries), []string{a.ID, b.ID, c.ID}; !slices.Equal(got, want) {
			t.Errorf("the read returned %v, want %v — the repair cost no whole entry", got, want)
		}
		if len(read.warnings) != 0 {
			t.Errorf("warnings = %q, want none: the repair left no fragment to skip", read.warnings)
		}
	})
	t.Run("a file that is one torn line empties first", func(t *testing.T) {
		d := owningDispatcher(t)
		e := baseEntry()
		writeFile(t, decisionsLogPath(d.o().StateDir), `{"id":"abc`)
		d.mu.Lock()
		err := d.appendDecisionLogLocked(e)
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("append into a torn-only log: %v", err)
		}
		if lines := logLines(t, d.o().StateDir); len(lines) != 1 {
			t.Fatalf("the log holds %d lines, want the one settlement: %q", len(lines), lines)
		}
		d.mu.Lock()
		read, errRead := d.readDecisionLogLocked()
		d.mu.Unlock()
		if errRead != nil {
			t.Fatalf("read: %v", errRead)
		}
		if len(read.entries) != 1 || read.entries[0].ID != e.ID {
			t.Errorf("the read returned %+v, want the settlement %s alone", read.entries, e.ID)
		}
		if len(read.warnings) != 0 {
			t.Errorf("warnings = %q, want none: a torn-only file repairs to empty", read.warnings)
		}
	})
}

func TestAppendDecisionLog_RetriesAStrandedSettlement(t *testing.T) {
	// FR-013's durability does not end at a clean write: a settlement
	// whose append fails — a full disk, a blocked path, anything that
	// may clear — is buffered, and the next supervisor pass retries
	// it, so a transient failure costs a delay, not the history. The
	// block here is the log's own path made a directory: every open
	// under it fails the way a full disk does, and clearing it is one
	// Remove away. The retry must land the settlement exactly once —
	// the buffer empties with the landing, and a second pass has
	// nothing left to retry.
	d := owningDispatcher(t)
	logPath := decisionsLogPath(d.o().StateDir)
	if err := os.Mkdir(logPath, 0o700); err != nil {
		t.Fatal(err)
	}
	stranded := baseEntry()
	d.mu.Lock()
	errAppend := d.appendDecisionLogLocked(stranded)
	pending := len(d.pendingDecisionLogs)
	d.mu.Unlock()
	if errAppend == nil {
		t.Fatal("append = nil, want the blocked log's failure")
	}
	if pending != 1 {
		t.Fatalf("the failed append buffered %d entries, want the one settlement", pending)
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	d.superviseRuns()
	if lines := logLines(t, d.o().StateDir); len(lines) != 1 {
		t.Fatalf("the log holds %d lines after the retry, want the one settlement: %q", len(lines), lines)
	}
	d.mu.Lock()
	pending = len(d.pendingDecisionLogs)
	d.mu.Unlock()
	if pending != 0 {
		t.Fatalf("the buffer holds %d entries after the retry, want it empty", pending)
	}
	// The landing is once: a second pass has nothing buffered, and the
	// settlement on disk is still one line.
	d.superviseRuns()
	if lines := logLines(t, d.o().StateDir); len(lines) != 1 {
		t.Fatalf("a second pass left %d lines, want the one settlement exactly once: %q", len(lines), lines)
	}
	d.mu.Lock()
	read, errRead := d.readDecisionLogLocked()
	d.mu.Unlock()
	if errRead != nil {
		t.Fatalf("read: %v", errRead)
	}
	if len(read.entries) != 1 || read.entries[0].ID != stranded.ID {
		t.Errorf("the read returned %+v, want the stranded settlement %s alone", read.entries, stranded.ID)
	}
}

func TestAppendDecisionLog_PendingBufferDrainsBeforeTheNextAppend(t *testing.T) {
	// The drain runs at the top of every append, so the buffered
	// settlement lands before the new one: the log's own order —
	// oldest first, the order the rewrite expects back — survives the
	// stranding, and the file reads a, then b, never b alone with a
	// still waiting in the buffer.
	d := owningDispatcher(t)
	logPath := decisionsLogPath(d.o().StateDir)
	if err := os.Mkdir(logPath, 0o700); err != nil {
		t.Fatal(err)
	}
	a := baseEntry()
	d.mu.Lock()
	errA := d.appendDecisionLogLocked(a)
	pending := len(d.pendingDecisionLogs)
	d.mu.Unlock()
	if errA == nil {
		t.Fatal("append = nil, want the blocked log's failure")
	}
	if pending != 1 {
		t.Fatalf("the failed append buffered %d entries, want the one settlement", pending)
	}
	if err := os.Remove(logPath); err != nil {
		t.Fatal(err)
	}
	b := baseEntry()
	d.mu.Lock()
	errB := d.appendDecisionLogLocked(b)
	pending = len(d.pendingDecisionLogs)
	d.mu.Unlock()
	if errB != nil {
		t.Fatalf("append after the block cleared: %v", errB)
	}
	if pending != 0 {
		t.Fatalf("the buffer holds %d entries, want the drain to have emptied it", pending)
	}
	if lines := logLines(t, d.o().StateDir); len(lines) != 2 {
		t.Fatalf("the log holds %d lines, want the two settlements: %q", len(lines), lines)
	}
	d.mu.Lock()
	read, errRead := d.readDecisionLogLocked()
	d.mu.Unlock()
	if errRead != nil {
		t.Fatalf("read: %v", errRead)
	}
	if got, want := pageIDs(read.entries), []string{a.ID, b.ID}; !slices.Equal(got, want) {
		t.Errorf("the read returned %v, want %v — the retry landed before the new settlement", got, want)
	}
}

func TestReadDecisionLog_RewriteFromReadCompactsCorruption(t *testing.T) {
	// The corruption compaction the rewrite's doc names: read the valid
	// entries, rewrite them back, and the corrupt line is gone while
	// every valid one survives — per-line skip, never a quarantine that
	// trades the whole file for one bad line.
	d := owningDispatcher(t)
	a, b := baseEntry(), baseEntry()
	writeFile(t, decisionsLogPath(d.o().StateDir), entryLine(t, a)+"{ not json\n"+entryLine(t, b))
	d.mu.Lock()
	read, err := d.readDecisionLogLocked()
	errRewrite := d.rewriteDecisionLogLocked(read.entries)
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if errRewrite != nil {
		t.Fatalf("rewrite: %v", errRewrite)
	}
	if len(read.entries) != 2 || read.entries[0].ID != a.ID || read.entries[1].ID != b.ID {
		t.Fatalf("the read returned %+v, want %s and %s", read.entries, a.ID, b.ID)
	}
	if lines := logLines(t, d.o().StateDir); len(lines) != 2 {
		t.Fatalf("the compacted log holds %d lines, want 2: %q", len(lines), lines)
	}
	d.mu.Lock()
	after, err := d.readDecisionLogLocked()
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("read after compaction: %v", err)
	}
	if len(after.warnings) != 0 {
		t.Errorf("warnings after compaction = %q, want none: the corrupt line is gone", after.warnings)
	}
	if len(after.entries) != 2 || after.entries[0].ID != a.ID || after.entries[1].ID != b.ID {
		t.Errorf("the compacted log lost entries: %+v", after.entries)
	}
}

func TestReadDecisionLog_FollowerReadsTheOwnersLog(t *testing.T) {
	// Every write declines for a follower; the read must not, or the
	// follower could never serve the read path (spec Assumptions: the
	// follower serves the log the way it serves Snapshot).
	owner := owningDispatcher(t)
	e := baseEntry()
	owner.mu.Lock()
	err := owner.appendDecisionLogLocked(e)
	owner.mu.Unlock()
	if err != nil {
		t.Fatalf("owner append: %v", err)
	}
	follower, err := New(Options{StateDir: owner.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	defer follower.Close()
	follower.mu.Lock()
	read, err := follower.readDecisionLogLocked()
	follower.mu.Unlock()
	if err != nil {
		t.Fatalf("follower read: %v", err)
	}
	if len(read.entries) != 1 || read.entries[0].ID != e.ID {
		t.Errorf("the follower read %+v, want the owner's entry %s", read.entries, e.ID)
	}
	if len(read.warnings) != 0 {
		t.Errorf("warnings = %q, want none", read.warnings)
	}
}

func TestReadDecisionLog_ReportsAReadFailure(t *testing.T) {
	// The same broken state dir as the append's open-failure test: a
	// read that cannot happen comes back as an error — fail closed, so a
	// hub that can't see its history says so instead of reporting an
	// empty one. No lock is placed: the read asks for no ownership.
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{opts: Options{StateDir: blocked}}
	d.mu.Lock()
	_, err := d.readDecisionLogLocked()
	d.mu.Unlock()
	if err == nil {
		t.Fatal("read = nil, want the read failure")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "open" {
		t.Fatalf("read = %v, want the read's *os.PathError wrapped, not another shape", err)
	}
	if !strings.HasPrefix(err.Error(), "read decision log: ") {
		t.Errorf("read = %v, want the read's own context wrapped around it", err)
	}
}

func TestListDecisions_AnswersAFilterOverTheLog(t *testing.T) {
	// The list composes the pieces beneath it: the scan that survives
	// a corrupt line (its warnings riding the page back), the filter
	// that answers newest first inside the window, and the bounds gate
	// that refuses a bad query — a repo and a case id that disagree
	// being a query, not a bad one, selecting empty with no error.
	d := owningDispatcher(t)
	rule := entryFor("acme/app", "ci", filterWhen.Add(-3*24*time.Hour))
	rule.SettledBy = SettledByRule
	ownerLint := entryFor("acme/app", "lint", filterWhen.Add(-2*time.Hour))
	ownerLint.SettledBy = SettledByOwner
	ownerLib := entryFor("acme/lib", "ci", filterWhen.Add(-1*time.Hour))
	ownerLib.SettledBy = SettledByOwner
	// Staged oldest first — the disk order the append keeps — with a
	// corrupt line in the middle, the shape a crash leaves behind
	// (FR-015).
	writeFile(t, decisionsLogPath(d.o().StateDir),
		entryLine(t, rule)+"{ not json\n"+entryLine(t, ownerLint)+entryLine(t, ownerLib))

	d.mu.Lock()
	page, err := d.listDecisionsLocked(Filter{SettledBy: SettledByOwner}, filterWhen)
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("list = %v, want nil: a corrupt line is skipped, not fatal", err)
	}
	if got, want := pageIDs(page.Entries), []string{ownerLib.ID, ownerLint.ID}; !slices.Equal(got, want) {
		t.Errorf("the page = %v, want %v newest first", got, want)
	}
	if page.Total != 2 {
		t.Errorf("total = %d, want 2", page.Total)
	}
	if len(page.Warnings) != 1 || !strings.HasPrefix(page.Warnings[0], "decisions-log: skipping corrupt entry line 2: ") {
		t.Errorf("warnings = %q, want the one corrupt line carried back", page.Warnings)
	}

	t.Run("a disagreeing repo and case id select empty with no error", func(t *testing.T) {
		d.mu.Lock()
		empty, err := d.listDecisionsLocked(Filter{Repo: "acme/app", CaseID: caseID(CaseSharedFailure, "acme/lib", "ci")}, filterWhen)
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("list = %v, want nil: the disagreeing terms are a query, not a refusal (research.md Decision 7)", err)
		}
		if len(empty.Entries) != 0 || empty.Total != 0 {
			t.Errorf("the page = %v (total %d), want empty: the terms select nothing", empty.Entries, empty.Total)
		}
	})
}

func TestListDecisions_RefusesABadFilter(t *testing.T) {
	// The bounds gate runs before the read — the guard order the
	// package takes — so a query past the filter's bounds is refused
	// without touching the file, as ErrBadFilter, wrapped in the
	// list's own context.
	d := owningDispatcher(t)
	d.mu.Lock()
	_, err := d.listDecisionsLocked(Filter{Limit: maxListLimit + 1}, filterWhen)
	d.mu.Unlock()
	if err == nil {
		t.Fatal("list = nil, want the bounds refusal")
	}
	if !errors.Is(err, ErrBadFilter) {
		t.Errorf("list = %v, want an error matching %v", err, ErrBadFilter)
	}
	if !strings.HasPrefix(err.Error(), "list decisions: ") {
		t.Errorf("list = %v, want the list's own context wrapped around it", err)
	}
}

func TestListDecisions_ReportsAReadFailure(t *testing.T) {
	// The same broken state dir as the read's failure test: a list
	// that cannot happen comes back as an error — fail closed, so a
	// hub that can't see its history says so instead of reporting an
	// empty page. No ownership is asked: the list serves any reader.
	blocked := filepath.Join(t.TempDir(), "blocked")
	if err := os.WriteFile(blocked, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{opts: Options{StateDir: blocked}}
	d.mu.Lock()
	_, err := d.listDecisionsLocked(Filter{}, filterWhen)
	d.mu.Unlock()
	if err == nil {
		t.Fatal("list = nil, want the read failure")
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) || pathErr.Op != "open" {
		t.Fatalf("list = %v, want the read's *os.PathError wrapped, not another shape", err)
	}
	if !strings.HasPrefix(err.Error(), "list decisions: ") {
		t.Errorf("list = %v, want the list's own context wrapped around it", err)
	}
}

func TestListDecisions_FollowerServesTheOwnersList(t *testing.T) {
	// Every write declines for a follower; the list must not, or the
	// follower could never serve the read path (FR-013): a second
	// dispatcher on the same state dir answers the filter over what
	// the owner appended.
	owner := owningDispatcher(t)
	e := entryFor("acme/app", "ci", filterWhen.Add(-time.Hour))
	owner.mu.Lock()
	err := owner.appendDecisionLogLocked(e)
	owner.mu.Unlock()
	if err != nil {
		t.Fatalf("owner append: %v", err)
	}
	follower, err := New(Options{Root: t.TempDir(), StateDir: owner.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	defer follower.Close()
	follower.mu.Lock()
	page, err := follower.listDecisionsLocked(Filter{CaseID: caseID(CaseSharedFailure, "acme/app", "ci")}, filterWhen)
	follower.mu.Unlock()
	if err != nil {
		t.Fatalf("follower list: %v", err)
	}
	if page.Total != 1 || len(page.Entries) != 1 || page.Entries[0].ID != e.ID {
		t.Errorf("the follower's page = %v (total %d), want the owner's entry %s", page.Entries, page.Total, e.ID)
	}
}

func TestListDecisions_ServesCallersOutsideThePackage(t *testing.T) {
	// The exported read is the one every reader beyond this package
	// has — the hub's RPC, the CLI, the MCP tool. It takes the
	// dispatcher's mutex itself, where the locked variants expect the
	// caller to hold it, and it answers at the current moment, so the
	// window is the live reader's own last 180 days (FR-009): the
	// entry retention holds back never reaches the page on this path
	// either. Appends racing the read from another goroutine stay
	// safe; the race detector is the oracle for a read that skipped
	// the lock.
	d := owningDispatcher(t)
	// decided_at validates as UTC, as every written entry is; the
	// window compares instants, so the local clock never leaks in.
	fresh := entryFor("acme/app", "ci", time.Now().UTC().Add(-time.Hour))
	expired := entryFor("acme/app", "lint", time.Now().UTC().Add(-181*24*time.Hour))
	writeFile(t, decisionsLogPath(d.o().StateDir), entryLine(t, fresh)+entryLine(t, expired))

	page, err := d.ListDecisions(Filter{})
	if err != nil {
		t.Fatalf("list = %v, want nil: the entry point serves the plainest ask", err)
	}
	if got, want := pageIDs(page.Entries), []string{fresh.ID}; !slices.Equal(got, want) {
		t.Errorf("the page = %v, want only the in-window entry %v", got, want)
	}
	if page.Total != 1 {
		t.Errorf("total = %d, want 1: retention holds the expired entry back", page.Total)
	}

	// Appends racing the read: the read keeps answering while another
	// goroutine appends under the same mutex, and the two sharing it
	// is what the race detector holds the run to.
	appends := make(chan struct{})
	go func() {
		defer close(appends)
		for i := 0; i < 20; i++ {
			e := entryFor("acme/app", "ci", time.Now().UTC().Add(-time.Minute))
			d.mu.Lock()
			err := d.appendDecisionLogLocked(e)
			d.mu.Unlock()
			if err != nil {
				t.Errorf("append: %v", err)
				return
			}
		}
	}()
	for done := false; !done; {
		if _, err := d.ListDecisions(Filter{}); err != nil {
			t.Fatalf("list under appends = %v, want nil", err)
		}
		select {
		case <-appends:
			done = true
		default:
		}
	}
	page, err = d.ListDecisions(Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 21 {
		t.Errorf("total = %d, want 21: the seeded in-window entry and the twenty appended", page.Total)
	}
}

// The observe path's tests (FR-008): what a refresh's base evidence
// marks, what it must never mark, and what the failures do.

// TestObserveDecisionOutcomes_MarksTheEntryTheBaseEvidenceCovers pins
// US4 AC1 (specs/258): a settled link_fix whose check was failing on the
// base it was decided under is marked check_passed, stamped with the
// moment the hub handed over — landed in UTC, the form every stamp the
// file carries takes. The update is a rewrite: the file keeps one line,
// the same id, the same frozen facts, and the answer names the case for
// the hub's log.
func TestObserveDecisionOutcomes_MarksTheEntryTheBaseEvidenceCovers(t *testing.T) {
	d := owningDispatcher(t)
	if err := d.RecordDecision(baseSettlement()); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	before := decisionLogEntries(t, d.o().StateDir)
	if len(before) != 1 || before[0].Outcome != "" || before[0].ObservedAt != nil {
		t.Fatalf("the settled entry = %+v, want one with nothing observed yet", before)
	}
	// A clock outside UTC: the hook lands the stamp in the file's form.
	observedOn := time.Date(2026, 12, 28, 13, 0, 0, 0, time.FixedZone("ahead", 3600))
	items := []model.Item{{
		Kind:        model.KindPR,
		Repo:        "acme/app",
		Num:         41,
		BaseOID:     "def456abc",
		BaseFailing: []string{"lint"},
	}}
	msgs, err := d.ObserveDecisionOutcomes(items, observedOn)
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes: %v", err)
	}
	wantMsgs := []string{"decision shared_failure|acme/app|ci observed check_passed"}
	if !slices.Equal(msgs, wantMsgs) {
		t.Errorf("msgs = %q, want %q", msgs, wantMsgs)
	}
	if lines := logLines(t, d.o().StateDir); len(lines) != 1 {
		t.Fatalf("the log holds %d lines, want the one entry rewritten, never a second appended", len(lines))
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != 1 {
		t.Fatalf("the log holds %d entries, want the one", len(got))
	}
	e := got[0]
	if e.ID != before[0].ID {
		t.Errorf("ID = %s, want %s: the rewrite keeps the entry, it doesn't mint one", e.ID, before[0].ID)
	}
	if e.Outcome != OutcomeCheckPassed {
		t.Errorf("Outcome = %q, want %q", e.Outcome, OutcomeCheckPassed)
	}
	if e.ObservedAt == nil || !e.ObservedAt.Equal(observedOn) || e.ObservedAt.Location() != time.UTC {
		t.Errorf("ObservedAt = %v, want %v in UTC", e.ObservedAt, observedOn)
	}
	// The observation adds what it saw; everything the settlement
	// recorded stays as it was (FR-002): the frozen facts, the verdict,
	// the moment of the decision.
	if e.DecidedAt != before[0].DecidedAt {
		t.Errorf("DecidedAt = %v, want %v: observation never restamps the decision", e.DecidedAt, before[0].DecidedAt)
	}
	if !slices.Equal(e.Facts.PRs, before[0].Facts.PRs) || e.Facts.OnBase != before[0].Facts.OnBase ||
		e.Facts.BaseOID != before[0].Facts.BaseOID || e.Facts.Stamp != before[0].Facts.Stamp {
		t.Errorf("Facts = %+v, want the frozen %+v", e.Facts, before[0].Facts)
	}
	if e.SettledBy != before[0].SettledBy || e.Settlement != before[0].Settlement {
		t.Errorf("the verdict = %s/%s, want the settlement as recorded (%s/%s)",
			e.SettledBy, e.Settlement, before[0].SettledBy, before[0].Settlement)
	}
	if e.Applied == nil || before[0].Applied == nil ||
		e.Applied.Kind != before[0].Applied.Kind || e.Applied.FixPR != before[0].Applied.FixPR {
		t.Errorf("Applied = %+v, want the link_fix the approval accepted (%+v)", e.Applied, before[0].Applied)
	}
}

// TestObserveDecisionOutcomes_LeavesUnknownWhatItCannotObserve pins the
// narrow evidence FR-008 allows (US4 AC3): each case here is the
// observable one missing a piece, and every one leaves the entry's
// outcome unknown — the observation never guesses, and it never rewrites
// the file for nothing.
func TestObserveDecisionOutcomes_LeavesUnknownWhatItCannotObserve(t *testing.T) {
	// seed settles the observable entry, breaks the piece the case
	// names, and returns the dispatcher holding it.
	seed := func(t *testing.T, mutate func(e *DecisionLogEntry)) *Dispatcher {
		t.Helper()
		d := owningDispatcher(t)
		e := entryFor("acme/app", "ci", filterWhen)
		e.Facts = CaseFacts{PRs: []int{40, 41}, OnBase: true, BaseOID: "abc123def"}
		mutate(&e)
		d.mu.Lock()
		defer d.mu.Unlock()
		if err := d.appendDecisionLogLocked(e); err != nil {
			t.Fatalf("append: %v", err)
		}
		return d
	}
	// movedBase is the refresh that carries the full evidence: the base
	// advanced past the decision's commit, and the check no longer fails
	// on the new one.
	movedBase := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41, BaseOID: "def456abc", BaseFailing: []string{"lint"}}}
	for _, tc := range []struct {
		name   string
		mutate func(e *DecisionLogEntry)
		items  []model.Item
	}{
		{
			name:   "the check still fails on the new base",
			mutate: func(e *DecisionLogEntry) {},
			items:  []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41, BaseOID: "def456abc", BaseFailing: []string{"ci", "lint"}}},
		},
		{
			name:   "the base has not moved past the decision's commit",
			mutate: func(e *DecisionLogEntry) {},
			items:  []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41, BaseOID: "abc123def", BaseFailing: []string{"lint"}}},
		},
		{
			name:   "the refresh holds no item of the repo",
			mutate: func(e *DecisionLogEntry) {},
			items:  []model.Item{{Kind: model.KindPR, Repo: "acme/lib", Num: 7, BaseOID: "def456abc"}},
		},
		{
			name: "the refresh's base fetch failed",
			// An empty BaseFailing alone is not a green base: a fetch
			// whose base section failed leaves the commit empty too.
			mutate: func(e *DecisionLogEntry) {},
			items:  []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41}},
		},
		{
			name:   "the failure never sat on base",
			mutate: func(e *DecisionLogEntry) { e.Facts.OnBase = false },
			items:  movedBase,
		},
		{
			name:   "the entry's base commit was never known",
			mutate: func(e *DecisionLogEntry) { e.Facts.BaseOID = "" },
			items:  movedBase,
		},
		{
			name: "the case is another kind, whose check is not a check name",
			mutate: func(e *DecisionLogEntry) {
				e.Kind = CaseReviewReply
				e.Check = "#40"
				e.CaseID = caseID(CaseReviewReply, "acme/app", "#40")
			},
			items: movedBase,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := seed(t, tc.mutate)
			msgs, err := d.ObserveDecisionOutcomes(tc.items, filterWhen.Add(time.Hour))
			if err != nil {
				t.Fatalf("ObserveDecisionOutcomes: %v, want nil: no evidence is no failure", err)
			}
			if len(msgs) != 0 {
				t.Errorf("msgs = %q, want none: nothing was observed", msgs)
			}
			got := decisionLogEntries(t, d.o().StateDir)
			if len(got) != 1 || got[0].Outcome != "" || got[0].ObservedAt != nil {
				t.Errorf("the entry = %+v, want the one seeded, still unobserved", got)
			}
		})
	}
}

// TestObserveDecisionOutcomes_AlreadyObservedKeepsItsStamp pins US4 AC2's
// hold (specs/258): an entry whose outcome is recorded keeps it — a later
// base, a later pass, restamps nothing, because the reopened case's new
// entry is where the next observation lands.
func TestObserveDecisionOutcomes_AlreadyObservedKeepsItsStamp(t *testing.T) {
	d := owningDispatcher(t)
	e := entryFor("acme/app", "ci", filterWhen)
	e.Facts = CaseFacts{PRs: []int{40, 41}, OnBase: true, BaseOID: "abc123def"}
	firstSeen := filterWhen.Add(time.Hour)
	e.Outcome = OutcomeCheckPassed
	e.ObservedAt = &firstSeen
	d.mu.Lock()
	err := d.appendDecisionLogLocked(e)
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	later := filterWhen.Add(2 * time.Hour)
	items := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41, BaseOID: "999000111", BaseFailing: []string{"lint"}}}
	msgs, err := d.ObserveDecisionOutcomes(items, later)
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes: %v", err)
	}
	if len(msgs) != 0 {
		t.Errorf("msgs = %q, want none: an observed entry is never re-observed", msgs)
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != 1 || got[0].ObservedAt == nil || !got[0].ObservedAt.Equal(firstSeen) {
		t.Fatalf("ObservedAt = %v, want the first observation %v kept", got[0].ObservedAt, firstSeen)
	}
}

// TestObserveDecisionOutcomes_MarksEveryEntryTheEvidenceCovers pins the
// reopen shape's observation half: a case settled twice under the same
// base holds two entries, and one refresh's evidence marks both — the
// rewrite keeps their order and their ids, so the log's story stays the
// sequence it settled in.
func TestObserveDecisionOutcomes_MarksEveryEntryTheEvidenceCovers(t *testing.T) {
	d := owningDispatcher(t)
	if err := d.RecordDecision(baseSettlement()); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	if err := d.RecordDecision(baseSettlement()); err != nil {
		t.Fatalf("RecordDecision, the reopened case: %v", err)
	}
	before := decisionLogEntries(t, d.o().StateDir)
	if len(before) != 2 || before[0].ID == before[1].ID {
		t.Fatalf("the log holds %d entries (%v), want two with distinct ids for the reopened case", len(before), pageIDs(before))
	}
	observedOn := filterWhen.Add(3 * time.Hour)
	items := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41, BaseOID: "def456abc", BaseFailing: []string{"lint"}}}
	msgs, err := d.ObserveDecisionOutcomes(items, observedOn)
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes: %v", err)
	}
	line := "decision shared_failure|acme/app|ci observed check_passed"
	if !slices.Equal(msgs, []string{line, line}) {
		t.Errorf("msgs = %q, want the line twice, once per entry", msgs)
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if !slices.Equal(pageIDs(got), pageIDs(before)) {
		t.Errorf("ids = %v, want %v: the rewrite keeps every entry where it lay", pageIDs(got), pageIDs(before))
	}
	for i := range got {
		if got[i].Outcome != OutcomeCheckPassed || got[i].ObservedAt == nil || !got[i].ObservedAt.Equal(observedOn) {
			t.Errorf("entry %d = %+v, want check_passed observed at %v", i, got[i], observedOn)
		}
	}
}

// TestObserveDecisionOutcomes_AReopenedCaseObservesOnlyItsNewEntry pins
// US4 AC2's story end to end (specs/258): the case settles and its
// outcome is observed, the case reopens for the same check and settles
// again under the same case id, and the reopen is a new entry — a fresh
// id and its own decided_at, never a reuse of the original's
// (data-model.md State Transitions) — whose outcome starts unknown,
// never guessed (FR-008). The next observation lands on the new entry
// alone; the original keeps the outcome and the moment it was first
// seen, because nothing restamps a settled entry to refresh a reopened
// case.
func TestObserveDecisionOutcomes_AReopenedCaseObservesOnlyItsNewEntry(t *testing.T) {
	d := owningDispatcher(t)
	// The first settlement: the failure sat on base abc123def.
	if err := d.RecordDecision(baseSettlement()); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	// The fix merges and the base moves past the decision's commit with
	// the check no longer failing there: the first entry is observed.
	firstSeen := filterWhen.Add(time.Hour)
	movedBase := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41, BaseOID: "def456abc", BaseFailing: []string{"lint"}}}
	msgs, err := d.ObserveDecisionOutcomes(movedBase, firstSeen)
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("msgs = %q, want the one observation", msgs)
	}
	observed := decisionLogEntries(t, d.o().StateDir)
	if len(observed) != 1 || observed[0].Outcome != OutcomeCheckPassed ||
		observed[0].ObservedAt == nil || !observed[0].ObservedAt.Equal(firstSeen) {
		t.Fatalf("the observed entry = %+v, want check_passed first seen at %v", observed, firstSeen)
	}
	original := observed[0]

	// The case reopens: ci fails again on the new base, and the second
	// settlement under the same case id is a fresh entry with the facts
	// as they now stand (FR-002) — a new id and its own moment, never a
	// touch of the original's.
	reopened := baseSettlement()
	reopened.Case.BaseOID = "def456abc"
	if err := d.RecordDecision(reopened); err != nil {
		t.Fatalf("RecordDecision, the reopened case: %v", err)
	}
	entries := decisionLogEntries(t, d.o().StateDir)
	if len(entries) != 2 {
		t.Fatalf("the log holds %d entries, want two: the reopen settles into a new entry", len(entries))
	}
	fresh := entries[1]
	if fresh.ID == original.ID {
		t.Errorf("the reopened entry reuses the id %s, want a fresh one (data-model.md State Transitions)", fresh.ID)
	}
	if fresh.CaseID != original.CaseID {
		t.Errorf("CaseID = %q, want the same case %q: the reopen keeps the case's identity", fresh.CaseID, original.CaseID)
	}
	if fresh.DecidedAt.Before(original.DecidedAt) {
		t.Errorf("the reopened entry decided at %v, never before the original's %v", fresh.DecidedAt, original.DecidedAt)
	}
	if fresh.Outcome != "" || fresh.ObservedAt != nil {
		t.Errorf("the reopened entry = %+v, want nothing observed yet (FR-008)", fresh)
	}

	// The base moves again with the check passing there: the observation
	// lands on the reopened entry alone, and the original keeps what it
	// recorded — the outcome, and the first moment it was seen.
	secondSeen := filterWhen.Add(2 * time.Hour)
	movedAgain := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41, BaseOID: "999000111", BaseFailing: []string{"lint"}}}
	msgs, err = d.ObserveDecisionOutcomes(movedAgain, secondSeen)
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes, the reopened case: %v", err)
	}
	if len(msgs) != 1 || msgs[0] != "decision shared_failure|acme/app|ci observed check_passed" {
		t.Fatalf("msgs = %q, want the one line, for the reopened entry alone", msgs)
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != 2 {
		t.Fatalf("the log holds %d entries, want two: the observation rewrites, never appends", len(got))
	}
	// Disk order is the settlement order: the original first, the
	// reopened entry last.
	if got[0].ID != original.ID {
		t.Fatalf("the log's first entry = %s, want the original %s", got[0].ID, original.ID)
	}
	if got[0].Outcome != OutcomeCheckPassed || got[0].ObservedAt == nil || !got[0].ObservedAt.Equal(firstSeen) {
		t.Errorf("the original = %+v, want check_passed kept at its first moment %v", got[0], firstSeen)
	}
	if got[1].ID != fresh.ID {
		t.Fatalf("the log's second entry = %s, want the reopened %s", got[1].ID, fresh.ID)
	}
	if got[1].Outcome != OutcomeCheckPassed || got[1].ObservedAt == nil || !got[1].ObservedAt.Equal(secondSeen) {
		t.Errorf("the reopened entry = %+v, want check_passed observed at %v", got[1], secondSeen)
	}
}

// TestObserveDecisionOutcomes_FollowerNeverWritesTheOwnersLog pins the
// owner gate on the observe path: a follower's hub calls the hook every
// refresh too, and the follower declines silently — no lines, no error,
// the owner's log untouched — the way every other save declines
// (FR-013).
func TestObserveDecisionOutcomes_FollowerNeverWritesTheOwnersLog(t *testing.T) {
	owner := owningDispatcher(t)
	if err := owner.RecordDecision(baseSettlement()); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	follower, err := New(Options{StateDir: owner.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	defer follower.Close()
	items := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 41, BaseOID: "def456abc", BaseFailing: []string{"lint"}}}
	msgs, err := follower.ObserveDecisionOutcomes(items, filterWhen)
	if err != nil {
		t.Fatalf("a follower's observation = %v, want nil: it declines silently, like every other save", err)
	}
	if len(msgs) != 0 {
		t.Errorf("a follower's msgs = %q, want none: it observed nothing it may write", msgs)
	}
	got := decisionLogEntries(t, owner.o().StateDir)
	if len(got) != 1 || got[0].Outcome != "" || got[0].ObservedAt != nil {
		t.Errorf("the owner's log = %+v, want the settled entry still unobserved", got)
	}
}

// TestObserveDecisionOutcomes_AFreshLogStaysUncreatedForNothingToObserve
// pins the no-op: a state dir with no log yet — a hub that has settled
// nothing — observes nothing, and the observation must not be the call
// that creates the file: the first settlement is.
func TestObserveDecisionOutcomes_AFreshLogStaysUncreatedForNothingToObserve(t *testing.T) {
	d := owningDispatcher(t)
	items := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 40, BaseOID: "def456abc"}}
	msgs, err := d.ObserveDecisionOutcomes(items, filterWhen)
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes: %v", err)
	}
	if len(msgs) != 0 {
		t.Errorf("msgs = %q, want none: nothing was observed", msgs)
	}
	if _, err := os.Stat(decisionsLogPath(d.o().StateDir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the log after a no-op observation (stat: %v), want it absent", err)
	}
}

// TestObserveDecisionOutcomes_FailsClosedWhenTheLogCannotBeRead pins the
// failure path: a read that cannot happen surfaces as the observation's
// own error — fail closed, so a hub that can't see its history says so
// instead of observing over nothing — and nothing is marked.
func TestObserveDecisionOutcomes_FailsClosedWhenTheLogCannotBeRead(t *testing.T) {
	d := owningDispatcher(t)
	// A directory where the log belongs: the read fails with something
	// other than the missing file a fresh state dir means.
	if err := os.Mkdir(decisionsLogPath(d.o().StateDir), 0o700); err != nil {
		t.Fatal(err)
	}
	items := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 40, BaseOID: "def456abc"}}
	msgs, err := d.ObserveDecisionOutcomes(items, filterWhen)
	if err == nil {
		t.Fatal("ObserveDecisionOutcomes = nil, want the read failure surfaced")
	}
	if !strings.HasPrefix(err.Error(), "observe decision outcomes: ") {
		t.Errorf("error = %v, want the observation's own context wrapped around it", err)
	}
	var pathErr *os.PathError
	if !errors.As(err, &pathErr) {
		t.Errorf("error = %v, want the read's *os.PathError wrapped, not another shape", err)
	}
	if len(msgs) != 0 {
		t.Errorf("msgs = %q, want none: nothing was observed", msgs)
	}
}

// TestObserveDecisionOutcomes_TheMarkedOutcomeNeverExtendsRetention pins
// the spec Assumption with research.md Decision 5: the 180-day window
// measures decided_at, never observed_at. Two entries whose checks the
// refresh can see passing — one decided a day past the 180-day floor,
// one decided exactly on it — both get their outcomes marked, the
// expired one's update as fresh as the floor one's. The list still
// returns only the entry decided inside the window: the outcome update
// extended nothing, not for the default window, not for a query asking
// for observed outcomes, not for a since asking past the floor —
// decided_at is the retention authority on every read path (FR-009).
func TestObserveDecisionOutcomes_TheMarkedOutcomeNeverExtendsRetention(t *testing.T) {
	d := owningDispatcher(t)
	// Two observable entries: one a day past the 180-day floor, one
	// exactly on it — the boundary FR-009 keeps inclusive.
	expired := entryFor("acme/app", "ci", filterWhen.Add(-decisionRetention-24*time.Hour))
	expired.Facts = CaseFacts{PRs: []int{40}, OnBase: true, BaseOID: "abc123def"}
	atFloor := entryFor("acme/lib", "lint", filterWhen.Add(-decisionRetention))
	atFloor.Facts = CaseFacts{PRs: []int{7}, OnBase: true, BaseOID: "abc123def"}
	d.mu.Lock()
	err := d.appendDecisionLogLocked(expired)
	if err == nil {
		err = d.appendDecisionLogLocked(atFloor)
	}
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("append: %v", err)
	}
	// One refresh marks both: the base moved past each entry's commit
	// with its check no longer failing there.
	observedAt := filterWhen.Add(-time.Hour)
	items := []model.Item{
		{Kind: model.KindPR, Repo: "acme/app", Num: 40, BaseOID: "def456abc", BaseFailing: []string{"lint"}},
		{Kind: model.KindPR, Repo: "acme/lib", Num: 7, BaseOID: "def456abc", BaseFailing: []string{"ci"}},
	}
	msgs, err := d.ObserveDecisionOutcomes(items, observedAt)
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes: %v", err)
	}
	if len(msgs) != 2 {
		t.Fatalf("msgs = %q, want both entries marked: the update itself is not retention's business", msgs)
	}
	marked := decisionLogEntries(t, d.o().StateDir)
	for _, e := range marked {
		if e.Outcome != OutcomeCheckPassed || e.ObservedAt == nil || !e.ObservedAt.Equal(observedAt) {
			t.Fatalf("the entries = %+v, want both marked at %v: the expired one updates like any other", marked, observedAt)
		}
	}
	// decided_at governs the window (FR-009): however recent the
	// observation, the entry decided past the floor never returns.
	longAgo := filterWhen.Add(-400 * 24 * time.Hour)
	tests := []struct {
		name   string
		filter Filter
	}{
		{"the default window", Filter{}},
		{"a query asking for observed outcomes", Filter{Outcome: OutcomeCheckPassed}},
		{"a since asking past the floor", Filter{Since: &longAgo}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d.mu.Lock()
			page, err := d.listDecisionsLocked(tt.filter, filterWhen)
			d.mu.Unlock()
			if err != nil {
				t.Fatalf("list = %v, want nil", err)
			}
			if got, want := pageIDs(page.Entries), []string{atFloor.ID}; !slices.Equal(got, want) {
				t.Errorf("the page = %v, want only %s: a marked outcome never extends retention", got, atFloor.ID)
			}
			if page.Total != 1 {
				t.Errorf("total = %d, want 1", page.Total)
			}
		})
	}
}

// TestObserveDecisionOutcomes_LeavesCompactionToTheAppend pins where
// research.md Decision 5 put the eager half: the append alone. A log
// holding far more expired entries than the compaction threshold keeps
// every one of them through an observation — the observe path rewrites
// entries where they lie, expired ones included, and never deletes: an
// outcome update is not a retention decision, and the next settlement's
// append is what clears the overflow.
func TestObserveDecisionOutcomes_LeavesCompactionToTheAppend(t *testing.T) {
	d := owningDispatcher(t)
	now := time.Now().UTC()
	var entries []DecisionLogEntry
	for i := range decisionCompactionThreshold + 50 {
		entries = append(entries, expiredDecision("acme/app", fmt.Sprintf("old%d", i), now))
	}
	// The one entry the refresh can see passing: its failure sat on base
	// at a commit it knows, and the base moved past that commit with the
	// check no longer failing there. The expired seeds carry no base
	// facts, so the observe path has nothing to say about them.
	observable := entryFor("acme/app", "ci", now.Add(-time.Hour))
	observable.Facts = CaseFacts{PRs: []int{40}, OnBase: true, BaseOID: "abc123def"}
	seedDecisionLog(t, d.o().StateDir, append(entries, observable))

	items := []model.Item{
		{Kind: model.KindPR, Repo: "acme/app", Num: 40, BaseOID: "def456abc", BaseFailing: []string{"lint"}},
	}
	msgs, err := d.ObserveDecisionOutcomes(items, now)
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("msgs = %q, want the one observable entry marked", msgs)
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != decisionCompactionThreshold+51 {
		t.Fatalf("the log holds %d entries, want every seed and the marked one: the observe path never compacts", len(got))
	}
	marked := got[len(got)-1]
	if marked.CaseID != observable.CaseID || marked.Outcome != OutcomeCheckPassed || marked.ObservedAt == nil || !marked.ObservedAt.Equal(now) {
		t.Errorf("the observable entry = %+v, want the outcome marked at %v", marked, now)
	}
}

func TestSC004_FilteredCallsStayUnderTwoSecondsForTenThousandEntries(t *testing.T) {
	// SC-004: a filtered decisions call returns only the entries it
	// matches and finishes inside two seconds over a log of 10,000
	// entries — the size plan.md scopes (entries ~1-4KB, 1k-10k per
	// hub) — while the page those entries make in memory stays under
	// the 40MB the storage mapping budgets (data-model.md Storage
	// Mapping). Both commands the scenario prices, `gh-hud decisions`
	// and `hud_decisions`, sit on this one load-and-filter seam, so
	// the timing and the matching are verified where they live. The
	// log is seeded through the file in a single write: ten thousand
	// appends are ten thousand re-reads of a growing file, and the
	// two seconds price the list, not the seeder.
	if testing.Short() {
		t.Skip("seeds a 10,000-entry log: too slow for -short")
	}
	d := owningDispatcher(t)
	now := time.Now().UTC()
	var log strings.Builder
	var firstLine string
	// Disk order is oldest first — the append's settlement sequence —
	// so line i is minted at now-9,999 minutes for i=0 and now for
	// i=9,999: the newest entry lands last, where the scan's newest-
	// first page can find it. One entry in four settles by rule; the
	// rest — the newest included — settle by owner, so the filtered
	// page and the unfiltered one lead with the same entry.
	for i := 0; i < 10000; i++ {
		e := entryFor("acme/app", fmt.Sprintf("check-%d", i%40), now.Add(-time.Duration(9999-i)*time.Minute))
		e.Brief = strings.Repeat("b", 2000)
		if i%4 == 0 {
			e.SettledBy = SettledByRule
		} else {
			e.SettledBy = SettledByOwner
		}
		line := entryLine(t, e)
		if i == 0 {
			firstLine = line
		}
		log.WriteString(line)
	}
	if n := len(firstLine); n < 1<<10 || n > 4<<10 {
		t.Fatalf("the seeded line is %d bytes, want one inside the 1-4KB band plan.md sizes entries by", n)
	}
	writeFile(t, decisionsLogPath(d.o().StateDir), log.String())

	// The storage mapping's <40MB prices the biggest []Entry these
	// paths make: the full load the filter reads — 10,000 entries at
	// once. The page a list returns is bounded by maxListLimit and
	// tiny beside it, so the bound is measured on the load itself,
	// its retained slice held live with the scan's file bytes
	// collected away — the mapping prices entries, not I/O buffers.
	runtime.GC()
	runtime.GC()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	d.mu.Lock()
	read, err := d.readDecisionLogLocked()
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	runtime.GC()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	if len(read.entries) != 10000 {
		t.Fatalf("the scan loaded %d entries, want all 10,000", len(read.entries))
	}
	if grown := after.HeapAlloc - before.HeapAlloc; grown >= 40<<20 {
		t.Errorf("the loaded entries grew the heap by %dMB, want it under 40MB (data-model.md Storage Mapping)", grown>>20)
	}

	start := time.Now()
	page, err := d.ListDecisions(Filter{})
	whole := time.Since(start)
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	// The 2s prices the scan, not the race detector's slowdown of it:
	// under -race the same load-and-filter runs well past the goal on
	// shared runners (2.40s and 2.84s on macos-latest) with the code
	// unchanged, so the clock asserts only without the detector
	// (race_test.go). The matching and the heap bound above hold in
	// every configuration; the goal itself is unchanged.
	if whole > 2*time.Second && !raceEnabled {
		t.Errorf("the unfiltered list took %v, want it under 2s (SC-004)", whole)
	}
	if page.Total != 10000 || len(page.Entries) != defaultListLimit {
		t.Fatalf("the page holds %d entries of %d matched, want the default page over all 10,000 matches", len(page.Entries), page.Total)
	}
	if !page.Entries[0].DecidedAt.After(page.Entries[1].DecidedAt) {
		t.Errorf("the page leads with %v, want the newest decision first (FR-011)", page.Entries[0].DecidedAt)
	}

	start = time.Now()
	filtered, err := d.ListDecisions(Filter{SettledBy: SettledByOwner})
	matched := time.Since(start)
	if err != nil {
		t.Fatalf("ListDecisions, the owner filter: %v", err)
	}
	if matched > 2*time.Second && !raceEnabled {
		t.Errorf("the filtered list took %v, want it under 2s (SC-004)", matched)
	}
	if filtered.Total != 7500 {
		t.Fatalf("the filtered page counts %d matches, want the 7,500 settled by owner", filtered.Total)
	}
	if len(filtered.Entries) != defaultListLimit {
		t.Fatalf("the filtered page holds %d entries, want the default page", len(filtered.Entries))
	}
	if filtered.Entries[0].ID != page.Entries[0].ID {
		t.Errorf("the filtered page leads with %s, want the newest owner entry %s", filtered.Entries[0].ID, page.Entries[0].ID)
	}
	for _, e := range filtered.Entries {
		if e.SettledBy != SettledByOwner {
			t.Fatalf("entry %s carries settled_by %q, want owner entries alone: a filter returns its matches only (SC-004)", e.ID, e.SettledBy)
		}
	}
}

func TestSC004_BoundSizedEntriesStayBoundedAndFast(t *testing.T) {
	// SC-004's gate priced minimal entries — the seeded line's 1-4KB —
	// while the storage bounds permit an 8,000-rune brief per entry,
	// and the same scan runs on every hub refresh (ObserveDecisionOutcomes
	// is wired into fetch). A log near the bound is an order of
	// magnitude past what the gate exercised, and a hand-edited one is
	// unbounded until the scan says stop. This seeds past the scan's
	// 64MB window with bound-sized entries: the read keeps the newest
	// window — FR-015's degradation, skip and warn, never an
	// unbounded read that could take the hub down — the oldest
	// entries are skipped with the window's own warning, and the list
	// still answers in bounded time. That bound is a loose tripwire,
	// not SC-004's two-second contract: the strict gate prices the
	// spec's 10,000 minimal-entry scenario and lives in
	// TestSC004_FilteredCallsStayUnderTwoSecondsForTenThousandEntries
	// above, while this variant streams several times those bytes
	// through the scan on shared CI runners far slower than the
	// pricing hardware — its ceiling trips only a read gone
	// pathological.
	if testing.Short() {
		t.Skip("seeds a >64MB log: too slow for -short")
	}
	d := owningDispatcher(t)
	now := time.Now().UTC()
	const entries = 8400
	var log strings.Builder
	var newest string
	for i := 0; i < entries; i++ {
		e := entryFor("acme/app", fmt.Sprintf("check-%d", i%40), now.Add(-time.Duration(entries-1-i)*time.Minute))
		e.Brief = strings.Repeat("b", maxBriefText)
		if i == entries-1 {
			newest = e.ID
		}
		log.WriteString(entryLine(t, e))
	}
	path := decisionsLogPath(d.o().StateDir)
	writeFile(t, path, log.String())
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if st.Size() <= maxDecisionLogBytes {
		t.Fatalf("the seeded log is %d bytes, want it past the %d a scan reads", st.Size(), maxDecisionLogBytes)
	}
	d.mu.Lock()
	read, errRead := d.readDecisionLogLocked()
	d.mu.Unlock()
	if errRead != nil {
		t.Fatalf("read: %v, want nil: a file past the window degrades, never fails", errRead)
	}
	if len(read.warnings) == 0 || !strings.Contains(read.warnings[0], "past the") {
		t.Errorf("warnings = %q, want the window's own warning first", read.warnings)
	}
	if len(read.entries) >= entries {
		t.Fatalf("the scan loaded %d of %d entries, want the window to have skipped the oldest", len(read.entries), entries)
	}
	if got := read.entries[len(read.entries)-1].ID; got != newest {
		t.Errorf("the window's newest entry is %s, want %s: the newest history is what a bounded read keeps", got, newest)
	}
	// The ceiling is a tripwire, not SC-004's gate: GitHub's 2-vCPU
	// shared runners clear this read in ~3.2s under -race, past the
	// spec's 2s, because this variant streams several times the bytes
	// the spec-priced test above loads. The strict two-second
	// contract stays with that test; 15s leaves shared-runner
	// variance room while still tripping a scan that degenerates
	// into repeated passes over the 64MB window.
	const unfilteredTripwire = 15 * time.Second
	start := time.Now()
	page, err := d.ListDecisions(Filter{})
	whole := time.Since(start)
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	if whole > unfilteredTripwire {
		t.Errorf("the unfiltered list took %v, want it under %v: a loose tripwire for pathological scans on slow CI hardware, not SC-004's 2s gate", whole, unfilteredTripwire)
	}
	if page.Total != len(read.entries) {
		t.Errorf("the page counts %d matches, want the %d entries the window kept", page.Total, len(read.entries))
	}
	if page.Entries[0].ID != newest {
		t.Errorf("the page leads with %s, want the newest entry %s", page.Entries[0].ID, newest)
	}
}

func TestSC005_StoredBytesNeverHoldTheRawSecret(t *testing.T) {
	// SC-005: no stored byte holds a secret the transcript redactor
	// would remove. That redactor is the discipline research.md
	// Decision 3 froze — control chars stripped, bounds enforced,
	// no new token patterns, because the spec forbids inventing
	// them — so the fixture plants the classic token (ghp_ + 36)
	// past the brief's and the opinion's bounds, where the redactor
	// bites, and reads the bytes back at both write surfaces: the
	// append that stores the settlement, then the outcome rewrite
	// that restamps the file. The redacted form is what reads
	// return, per US5 AC3 — the clip is the redaction.
	d := owningDispatcher(t)
	token := "ghp_" + strings.Repeat("a", 36)
	s := baseSettlement()
	s.Brief = strings.Repeat("x", maxBriefText+40) + " " + token
	s.Opinions[0].Text = strings.Repeat("t", maxOpinionText+40) + " " + token
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	scan := func(surface string) []byte {
		data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(token)) {
			t.Fatalf("%s: the log's bytes hold the raw token: %q", surface, data)
		}
		return data
	}
	scan("the append")

	page, err := d.ListDecisions(Filter{})
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	if len(page.Entries) != 1 {
		t.Fatalf("the page holds %d entries, want the one settlement", len(page.Entries))
	}
	if n := utf8.RuneCountInString(page.Entries[0].Brief); n != maxBriefText {
		t.Errorf("the served brief is %d runes, want exactly the %d-rune bound: reads return the redacted form (SC-005)", n, maxBriefText)
	}
	if n := utf8.RuneCountInString(page.Entries[0].Opinions[0].Text); n != maxOpinionText {
		t.Errorf("the served opinion is %d runes, want exactly the %d-rune bound: reads return the redacted form (SC-005)", n, maxOpinionText)
	}

	// The outcome rewrite is the second surface: the refresh sees the
	// base move past the entry's commit with the check no longer
	// failing, the entry is marked, and the whole file is rewritten
	// — the redaction must survive the restamp.
	items := []model.Item{
		{Kind: model.KindPR, Repo: "acme/app", Num: 40, BaseOID: "def456abc", BaseFailing: []string{"lint"}},
	}
	msgs, err := d.ObserveDecisionOutcomes(items, time.Now().UTC())
	if err != nil {
		t.Fatalf("ObserveDecisionOutcomes: %v", err)
	}
	if len(msgs) != 1 {
		t.Fatalf("msgs = %q, want the one entry marked — no mark, no rewrite to scan", msgs)
	}
	scan("the outcome rewrite")

	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != 1 {
		t.Fatalf("the log holds %d entries, want the one settlement", len(got))
	}
	if got[0].Outcome != OutcomeCheckPassed {
		t.Errorf("outcome = %q, want check_passed: the rewrite marked the entry", got[0].Outcome)
	}
	if n := utf8.RuneCountInString(got[0].Brief); n != maxBriefText {
		t.Errorf("the restamped brief is %d runes, want exactly the %d-rune bound: redaction survives the rewrite (SC-005)", n, maxBriefText)
	}
}

func TestSC005_AnInBoundTokenNeverReachesDisk(t *testing.T) {
	// SC-005's blind side, the review's F1 finding: the bound alone
	// never touched a token that rode in wholly inside it — a
	// 40-character PAT in an 8,000-rune brief — so the clip the
	// original fixture planted past its bounds proved nothing about
	// the token a real brief carries front and center. Every
	// untrusted field that can hold text gets the token well inside
	// its bound here, and the stored bytes must hold neither the
	// token nor its prefix: the redactor — not the clip — is what
	// keeps it off the disk, and the reads serve the marker.
	d := owningDispatcher(t)
	token := "ghp_" + strings.Repeat("a", 36)
	s := baseSettlement()
	s.Brief = "brief leaks " + token
	s.Opinions[0].Text = "opinion leaks " + token
	s.Proposal.Decision.Summary = token
	s.Applied.Summary = "applied leaks " + token
	s.Applied.Options = []string{token, "escalate"}
	if err := d.RecordDecision(s); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte(token)) {
		t.Fatalf("the log's bytes hold the raw token: %q", data)
	}
	if bytes.Contains(data, []byte("ghp_")) {
		t.Fatalf("the log's bytes hold the token's prefix: %q", data)
	}
	got := decisionLogEntries(t, d.o().StateDir)
	if len(got) != 1 {
		t.Fatalf("the log holds %d entries, want the one settlement", len(got))
	}
	if got[0].Applied == nil || got[0].Proposal == nil {
		t.Fatalf("the entry lost its proposal or applied part: %+v", got[0])
	}
	fields := []struct {
		name  string
		field string
	}{
		{"brief", got[0].Brief},
		{"opinion", got[0].Opinions[0].Text},
		{"proposal summary", got[0].Proposal.Summary},
		{"applied summary", got[0].Applied.Summary},
		{"applied option", got[0].Applied.Options[0]},
	}
	for _, f := range fields {
		if !strings.Contains(f.field, redactionMarker) {
			t.Errorf("%s = %q, want the redaction marker: a token inside the bound is redacted, not kept", f.name, f.field)
		}
	}
	// The served page carries the marker too (US5 AC3): the redacted
	// form is what every read returns.
	page, err := d.ListDecisions(Filter{})
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	if len(page.Entries) != 1 {
		t.Fatalf("the page holds %d entries, want the one settlement", len(page.Entries))
	}
	if !strings.Contains(page.Entries[0].Brief, redactionMarker) || !strings.Contains(page.Entries[0].Opinions[0].Text, redactionMarker) {
		t.Errorf("the served brief or opinion lost the redaction marker: %q / %q", page.Entries[0].Brief, page.Entries[0].Opinions[0].Text)
	}
}

func TestSC006_NoEntryStoresTheRunInlineOnlyItsID(t *testing.T) {
	// SC-006: run linkage is not duplicated. The entry carries
	// run_ids and nothing of the run's body — no Epic, Pipeline,
	// PipelineReason, Prompt or PieceVerdict nested anywhere in the
	// line. The check walks every key of the stored JSON at every
	// depth — the entry nests (facts, proposal, actions, opinions,
	// applied), and a buried field is still a stored one — and
	// refuses the names in any casing, while run_ids must be present:
	// the link exists as ids only (FR-006).
	d := owningDispatcher(t)
	if err := d.RecordDecision(baseSettlement()); err != nil {
		t.Fatalf("RecordDecision: %v", err)
	}
	data, err := os.ReadFile(decisionsLogPath(d.o().StateDir))
	if err != nil {
		t.Fatal(err)
	}
	var line map[string]any
	if err := json.Unmarshal(data, &line); err != nil {
		t.Fatalf("the stored line doesn't parse: %v (line: %s)", err, data)
	}
	keys := map[string]bool{}
	var walk func(v any)
	walk = func(v any) {
		switch typed := v.(type) {
		case map[string]any:
			for key, child := range typed {
				keys[strings.ToLower(key)] = true
				walk(child)
			}
		case []any:
			for _, child := range typed {
				walk(child)
			}
		}
	}
	walk(line)
	for _, forbidden := range []string{"epic", "pipeline", "pipeline_reason", "prompt", "pieceverdict", "piece_verdict"} {
		if keys[forbidden] {
			t.Errorf("the stored line holds the key %q: the run's body is not duplicated into the log, only run_ids (SC-006)", forbidden)
		}
	}
	if !keys["run_ids"] {
		t.Error("the stored line holds no run_ids: the id link is the whole of the run the entry stores (FR-006)")
	}
}

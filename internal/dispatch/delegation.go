package dispatch

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
)

// Delegation: which supervisor kinds the council may settle without the
// owner (issue #1035, specs/259-delegate-decisions-by-kind). The old
// `mode = "act"` was all or nothing — every council-agreed proposal
// applied, or none did — and `[supervisor] delegate` replaces it with a
// per-kind allowlist the owner sets: `link_fix` and `wrap_up` apply as
// soon as the council agrees for the proposal's choice, `epic_plan`
// never applies at once but opens the objection window
// (objection_window.go) instead, and a kind not listed stays with the
// owner whatever the verdict says. This file holds the gate —
// IsDelegable over the configured set, shouldDelegate over the brake,
// the verdict and the choice — and the ApplyGuard that bounds every
// delegated apply before anything moves: the pause check first, then the
// live-facts
// re-check against the facts the proposal was built on, then the
// per-repo daily cap (five applies per calendar day) and the
// once-per-case-until-facts-change cap, evaluated in that order under
// the hub's mutex so two applies racing in the same second cannot both
// spend the last slot. A refused apply fails closed: the case waits for
// the owner carrying the reason. The never-delegable kinds never reach
// this far — config load refuses them (FR-022) before any council
// convenes.

// IsDelegable reports whether the council may settle decisions of kind
// without the owner: whether the owner listed kind in [supervisor]
// delegate, the per-kind allowlist that replaced all-or-nothing
// mode = "act" (FR-001). The answer reads the live options — a config
// reload that edits the list is what the next proposal sees — and the
// list's default is empty: absent, null or [] delegates nothing,
// IsDelegable is false for every kind and no council proposal
// auto-applies; every case keeps waiting for the owner the way
// mode = "propose" always left it (FR-002). Membership is exact and
// case-sensitive, the shape Load's allowlist pins (research.md R-04):
// nothing trims or normalizes a kind into one the owner never named.
// Load has already refused every entry outside link_fix, wrap_up and
// epic_plan, and every never-delegable kind before those (FR-003,
// FR-004, FR-022), so the set this reads holds only kinds the owner
// deliberately opted in — the gate answers the opt-in alone, never
// whether the council agreed (shouldDelegate, FR-006), whether the
// caps permit the apply (ApplyGuard, FR-014..018) or whether pause
// holds (shouldDelegate and the ApplyGuard, FR-019).
func (d *Dispatcher) IsDelegable(kind string) bool {
	return slices.Contains(d.o().Supervisor.Delegate, kind)
}

// shouldDelegate is FR-006's gate: whether this one council verdict may
// settle this one proposal without the owner — the verdict half of
// delegation, on top of the IsDelegable opt-in, which answers the owner's
// list alone. True needs every leg to hold, and the emergency brake comes
// first (FR-019, spec US5): while the brake holds, no verdict settles
// anything — every delegated kind behaves as non-delegated, so the
// strongest grant the owner can give, a listed kind over a council
// unanimous for the proposal's own choice, waits for the owner exactly
// as a kind the list leaves out does, and an agreement reached while
// paused stays the proposal's recorded verdict alone (FR-020's first
// half: council agreement causes no apply). The brake is read live
// through the same predicate the guard runs (delegationPausedNow),
// under the mutex a pull or a restart-load writes it under, so a pull
// between two proposals holds the second — and the guard still runs the
// same check first in its own order, because a brake pulled between
// this gate and the apply must hold the apply too. Then the owner listed
// kind in delegate (IsDelegable, FR-001): a kind the list leaves out
// escalates
// whatever the verdict says — the spec's edge case about a case of a
// new kind arriving over a full delegate list — so even a council that
// agreed on it settles nothing (FR-002). The verdict is agreed: an
// escalate is every failure a council can carry — dissent, a timed-out
// or invalid reviewer, a short council — and spec US2 #4 leaves those
// with the owner; the leg reads CouncilVerdictKind.delegates, the
// vocabulary's own rule (supervisor_council.go), so a verdict kind this
// gate has never seen fails closed alongside the ones it has. And the
// choice that agreement carried is the
// proposal's own kind: an agreed verdict names what the council
// unanimously picked from the options it was shown, and a case council
// is shown link_fix beside escalate (runCase), so a council can be
// unanimous about escalating — an agreement, but not for the
// proposal's choice — and applying on it would settle the case against
// what the council actually chose. Any other choice fails the same leg
// fail closed: another kind's name, or the never-delegable release
// action a wrap_up proposal carries beside it. Admitting a verdict is
// not the apply: the ApplyGuard still bounds every delegated apply
// before anything moves (FR-014..018), while epic_plan — whose
// reviewers hold plan stances
// (councilPlanChoices), never their kind's name — routes through the
// objection window (FR-010, objection_window.go) instead of this
// immediate gate. The kinds this gate routes are the applicable ones
// FR-006 names: link_fix and wrap_up. The caller holds no locks; the
// brake read takes its own.
func (d *Dispatcher) shouldDelegate(kind string, verdict CouncilVerdictKind, choice string) bool {
	return !d.delegationPausedNow() && d.IsDelegable(kind) && verdict.delegates() && choice == kind
}

// delegatedKindEpicPlan is the third name in the owner's [supervisor]
// delegate vocabulary, the one with no Decision kind of its own: the
// epic planner's proposal, which delegation routes through the
// objection window (objection_window.go, FR-010) rather than an
// immediate apply, so its reviewers answer from councilPlanChoices and
// never see this name as an option. config.Load has already pinned the
// vocabulary to link_fix, wrap_up and epic_plan (FR-001), so the
// translation below is what gives the name a supervisor kind.
const delegatedKindEpicPlan = "epic_plan"

// delegateSupKinds translates the owner's [supervisor] delegate list
// into the supervisor kinds a council may be convened over (US2): the
// names the config vocabulary allows, mapped onto the runs that settle
// their decisions — link_fix runs as the case kind, wrap_up as the
// release kind, epic_plan as the epic kind. Anything else a caller
// hands in stays untranslated, so a name that slipped past Load
// convenes nothing rather than convening over a kind the owner never
// delegated (FR-002's fail-closed default). Pure on purpose: New and
// SetOptions both derive the dispatcher's allowlist through it, so the
// convene gate and the config's own translation can never disagree.
func delegateSupKinds(delegated []string) []string {
	var kinds []string
	for _, kind := range delegated {
		switch kind {
		case string(DecideLinkFix):
			kinds = append(kinds, supKindCase)
		case string(CaseActionWrapUp):
			kinds = append(kinds, supKindRelease)
		case delegatedKindEpicPlan:
			kinds = append(kinds, supKindEpic)
		}
	}
	return kinds
}

// liveDelegableKinds returns the supervisor kinds a council may be
// convened over as the options stand right now: the translated delegate
// list, read under the same mutex a config reload swaps opts under, so
// a convene racing a reload sees one list whole — never the old one
// half-kept — the same live-options contract o() gives every other
// supervisor setting (US2, FR-001). Empty means no kind is delegable
// and the council is a fail-closed no-op.
func (d *Dispatcher) liveDelegableKinds() []string {
	d.optsMu.RLock()
	defer d.optsMu.RUnlock()
	return d.delegation.kinds
}

// actModeGoverns reports whether mode = "act" decides applies on its
// own: only while the owner delegates nothing (R-02, FR-025). A
// non-empty delegate list supersedes the mode outright — the owner
// named the kinds the council may settle, so the mode's all-or-nothing
// grant governs none of them — and an empty list keeps the old
// behavior intact: act mode applies every escalation and every agreed
// verdict exactly as it did before delegation existed.
func (d *Dispatcher) actModeGoverns() bool {
	o := d.o()
	return len(o.Supervisor.Delegate) == 0 && o.Supervisor.Mode == "act"
}

// Fingerprint is a set of case facts as one comparable hash:
// hash(sorted(prs) | on_base | base_oid | stamp), the identity
// data-model.md fixes for ApplyGuard's Fingerprint. The PRs are sorted
// before hashing so the order they were listed in never changes one —
// a difference between fingerprints means the facts changed, never that
// someone ordered the same PRs differently (spec edge case). The
// per-case cap remembers one apply by it (FR-016, FR-018), and the
// state file delegation_cases.json holds map[caseID]Fingerprint
// (FR-023).
type Fingerprint string

// fingerprint folds the facts into the Fingerprint the ApplyGuard
// compares and stores: sha256 over
// sorted(prs) | on_base | base_oid | stamp — the identity data-model.md
// pins. The PRs are sorted on a copy, never on the facts themselves, so
// every ordering of the same set folds to one Fingerprint and the slice
// the caller handed in keeps its order: a difference between
// fingerprints always means the facts changed, never that the same PRs
// were listed differently (spec edge case, FR-014, FR-018). The preimage
// is pinned by test — the Fingerprints in delegation_cases.json outlive
// the process that wrote them, so the format is a durability contract:
// a silent change would make every stored fingerprint look stale and
// silently loosen the once-per-case cap (FR-016, SC-012).
func (f CaseFacts) fingerprint() Fingerprint {
	prs := slices.Clone(f.PRs)
	slices.Sort(prs)
	sum := sha256.Sum256([]byte(fmt.Sprintf("%v|%t|%s|%s", prs, f.OnBase, f.BaseOID, f.Stamp)))
	return Fingerprint(hex.EncodeToString(sum[:]))
}

// DailyCounter is one repo's ledger for the per-repo daily cap: how
// many council decisions have already applied for the repo on Day
// (data-model.md DailyCounter, FR-017). Count runs 0..5, the cap
// FR-015 fixes — the sixth delegated apply for the same repo on the
// same day refuses and the case waits for the owner — and the counter
// resets when the local calendar day rolls over (spec US4 #5). The
// ledgers live on ApplyGuard.DailyCount keyed by repo and persist
// whole in delegation_counters.json (FR-023).
type DailyCounter struct {
	// Day is the local calendar day the counter counts for, as
	// YYYY-MM-DD in the owner's local timezone. The day key reads
	// t.In(loc).Format("2006-01-02"), never a Truncate(24h), which
	// truncates absolute time and drifts across DST transitions
	// (research.md R-08).
	Day string `json:"day"`
	// Count is how many delegated applies the repo has spent on Day,
	// 0..5 per repo per day (FR-015, FR-017).
	Count int `json:"count"`
}

// delegationDayKeyFormat is the shape data-model.md pins for
// DailyCounter.Day: YYYY-MM-DD — the local calendar day as four-digit
// year, two-digit month, two-digit day (FR-017).
const delegationDayKeyFormat = "2006-01-02"

// delegationDayKey is the day a DailyCounter counts: the local calendar
// day t falls on in the owner's zone, keyed YYYY-MM-DD (FR-017). The key
// comes from t.In(loc) date components — never a Truncate(24h), which
// slices absolute time at UTC-aligned instants and reads days off for
// any zone whose midnight is not UTC midnight (research.md R-08) — so
// the per-repo cap rolls over at the owner's local midnight, and a key
// different from a counter's Day is the reset that starts the count at
// zero again (spec US4 #5). loc is the zone tzLoader.Load resolved; it
// is never nil, and t may carry any location of its own.
func delegationDayKey(t time.Time, loc *time.Location) string {
	return t.In(loc).Format(delegationDayKeyFormat)
}

// ApplyGuard bounds every delegated apply before anything moves
// (data-model.md ApplyGuard): the pause flag, the facts re-check, the
// per-repo daily cap and the per-case cap, evaluated in that order —
// Paused? then LiveFacts against ProposalFacts (FR-014), then the
// repo's DailyCounter against the five-per-day cap (FR-015), then the
// case's Fingerprint against LastApplied (FR-016) — under the hub's
// mutex, so of two applies racing in the same second the second sees
// the first's increments and cannot re-spend the last slot. Any
// refusal fails closed: the case waits for the owner carrying the
// reason. The ledgers are durable — DailyCount persists whole in
// delegation_counters.json, LastApplied in delegation_cases.json and
// Paused in delegation_pause.json (FR-023), read and written by
// delegation_state.go — while the facts pair is per-evaluation,
// re-derived from live state beside what the proposal was built on.
type ApplyGuard struct {
	// LiveFacts are the case's facts re-derived from current state
	// immediately before the apply (FR-014). Any difference from
	// ProposalFacts means the proposal is stale, and the apply
	// refuses.
	LiveFacts CaseFacts
	// ProposalFacts are the facts as they stood when the council
	// agreed, the side of the re-check the proposal carries (FR-014).
	ProposalFacts CaseFacts
	// DailyCount is the per-repo daily ledger the five-per-day cap
	// reads: repo → counter (FR-015, FR-017). Nil means no repo has
	// spent an apply yet — a lookup counts from zero.
	DailyCount map[string]DailyCounter
	// LastApplied is the per-case record the
	// once-per-case-until-facts-change cap reads: case ID → the
	// Fingerprint of the facts the case last applied under (FR-016,
	// FR-018). Nil means no case has applied; a fingerprint equal to
	// the stored one refuses until the facts change.
	LastApplied map[string]Fingerprint
	// Paused is the emergency brake, durable until an explicit
	// resume (FR-019, FR-020): while true every delegated kind
	// behaves as non-delegated, council agreement applies nothing,
	// and no open objection window advances toward apply. A restart
	// must not clear it.
	Paused bool
}

// delegationPausedReason is the refusal a paused delegation carries
// (FR-019): the owner-facing string naming the brake and what lifts it —
// every delegated kind waits for the owner until the owner resumes — so
// the note on a refused proposal says who is holding the apply and what
// has to happen before delegation settles anything again. Pause outranks
// every other condition: it is the first leg both the gate and the
// serialized seam run, exactly as the data model's evaluation order
// fixes.
const delegationPausedReason = "delegation is paused (every delegated kind waits for the owner until the owner resumes)"

// delegatedPauseRefusal is FR-019's emergency brake, the first leg of the
// ApplyGuard every delegated apply runs before anything else: while the
// brake holds, every delegated kind behaves as non-delegated — council
// agreement applies nothing — and the case waits for the owner carrying
// the reason. Most paused applies never reach it: shouldDelegate reads
// the same flag through the same predicate and refuses the gate first,
// so this leg is the catch for the one race the gate cannot close — a
// brake pulled between the gate's read and the apply — and leg one of
// the order the data model fixes stays leg one whatever reaches the
// seam. It returns "" when delegation is running and
// delegationPausedReason when it isn't. The flag is durable until an
// explicit resume (FR-020, delegation_pause.json), so a restart never
// clears it; the file's own wiring is the pause subsystem's
// (delegation_state.go: New loads the flag, PauseDelegation pulls it, and
// the resume that lifts it is FR-021's). The caller holds no locks; the
// flag read takes its own.
func (d *Dispatcher) delegatedPauseRefusal() string {
	if d.delegationPausedNow() {
		return delegationPausedReason
	}
	return ""
}

// delegationPausedNow is the brake's one line of truth: whether the
// emergency brake holds right now (FR-019), read under the mutex the
// pull and the restart-load write it under. Both of the brake's
// decision readers go through it — shouldDelegate's first leg, which
// makes every delegated kind behave as non-delegated while it holds,
// and delegatedPauseRefusal, the ApplyGuard's first leg, which refuses
// the applies that raced past the gate — so the gate and the guard can
// never disagree about whether delegation is running. The hub's
// snapshot read (DelegationPaused) reads the same flag under the same
// mutex directly, so all three answer one flag. The caller holds no
// locks.
func (d *Dispatcher) delegationPausedNow() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.delegation.paused
}

// DelegationPaused is the hub's read of the brake (specs/259,
// FR-019/024): whether the emergency brake holds right now — the same
// flag, under the same mutex, that delegationPausedNow reads for the
// gate and the guard — so the snapshot publishes exactly what the
// applies run under. A follower answers its own flag, which only its
// owner's acts move. The caller holds no locks.
func (d *Dispatcher) DelegationPaused() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.delegation.paused
}

// factsChangedReason is the refusal a moved-facts apply carries
// (FR-014): the owner-facing string data-model.md pins, naming the
// facts a difference was seen in — the PR set, the base commit, the
// state stamp — so the note on a refused proposal says what moved,
// not just that something did. Every leg of the re-check refuses with
// it: a fact that changed, or a case the refresh no longer shows.
const factsChangedReason = "facts changed (prs base_oid stamp)"

// recheckDelegatedFacts is FR-014's facts re-check, the leg of the
// ApplyGuard every delegated apply runs before anything moves: the
// case's live facts, re-derived from the latest refresh (d.Cases),
// against the facts the proposal was built on, compared as Fingerprints
// so the PRs' listing order never reads as a difference (the edge case
// data-model.md pins). The case itself missing from the refresh refuses
// the same way — a release whose latest moved is a different case id —
// so a proposal can never apply over facts the refresh no longer shows.
// It returns "" when the facts hold and the refusal reason when they
// don't; the comparison lives here alone, the single source of truth
// the apply paths invoke — never a copy of the Fingerprint logic beside
// a call site. The rest of the guard — the pause check, the per-repo
// daily cap, the once-per-case cap (FR-015 through FR-019) — grows
// around this seam under the hub's mutex, so two applies racing in the
// same second cannot both spend the last slot. The caller holds no
// locks; the snapshot read takes its own.
func (d *Dispatcher) recheckDelegatedFacts(id string, proposalFacts CaseFacts) string {
	live, ok := caseByID(d.Cases(), id)
	if !ok {
		return factsChangedReason
	}
	if live.fingerprint() != proposalFacts.fingerprint() {
		return factsChangedReason
	}
	return ""
}

// delegationDailyCap is the per-repo budget FR-015 fixes: five
// delegated applies per repo per local calendar day. No config key
// reads it — the data model fixes the number — so a repo's council
// settles at most five decisions a day and the owner's own taps are
// the only way past it.
const delegationDailyCap = 5

// dailyCapReason is the refusal a repo that spent its day carries
// (FR-015): the owner-facing string naming the budget and its scope —
// five delegated applies per repo per day — so the note on a refused
// proposal says what ran out, and that the day, not the council, is
// what has to change before this repo settles again.
const dailyCapReason = "daily cap reached (5 delegated applies per repo per day)"

// delegatedDailyCapRefusal is FR-015's per-repo daily cap, the leg of
// the ApplyGuard that runs after the facts re-check holds (FR-014) and
// before anything moves: the repo's DailyCounter against the local
// calendar day the injected Clock reads, counted in the zone
// tzLoader.Load resolved, so the day rolls over at the owner's local
// midnight (research.md R-08). The sixth delegated apply for the same
// repo on the same day refuses and the case waits for the owner (spec
// US4 #2); a counter from another day counts as zero, so the next day
// starts fresh (US4 #5), and another repo's spend never counts against
// this one. It returns "" when the cap permits the apply and
// dailyCapReason when it doesn't. The day key is computed before the
// mutex is taken, so the lock covers the one map read — the same
// ledger the record ticks (recordDelegatedApplyLocked, FR-023), and
// two applies racing in the same second see each other's counts. The
// caller holds no locks; act mode and the owner's own applies never
// reach it, the same scope the record keeps.
func (d *Dispatcher) delegatedDailyCapRefusal(repo string) string {
	day := delegationDayKey(d.windowClock().Now(), d.delegationZone())
	d.mu.Lock()
	counter := d.delegation.daily[repo]
	d.mu.Unlock()
	return dailyCapRefusal(counter, day)
}

// dailyCapRefusal decides the cap from one counter and the day it must
// count for: the repo applies while its count for today sits under
// delegationDailyCap. A counter holding another day — yesterday's, or
// the zero value a first apply reads — counts as zero, because the
// refusal must agree with the reset the record performs when the day
// changes (FR-017); a count at or past the cap refuses, so a corrupt
// ledger fails closed rather than granting a sixth. Pure on purpose:
// the decision is what the table test pins, and the seam above stays a
// two-line read.
func dailyCapRefusal(counter DailyCounter, day string) string {
	if counter.Day == day && counter.Count >= delegationDailyCap {
		return dailyCapReason
	}
	return ""
}

// caseCapReason is the refusal an already-settled case carries (FR-016):
// the owner-facing string naming the bound and what can lift it — one
// delegated apply per case until its facts change — so the note on a
// refused proposal says what has to move before this case settles again:
// the facts, never the council nor the day. The stamp the apply left in
// delegation_cases.json (FR-023) is the record the cap compared against.
const caseCapReason = "case already applied for these facts (one apply per case until the facts change)"

// delegatedCaseCapRefusal is FR-016's once-per-case cap, the leg of the
// ApplyGuard that runs after the facts re-check holds (FR-014) and the
// per-repo daily cap permits (FR-015): the case's last-applied
// Fingerprint against the Fingerprint of the facts this apply would land
// under, both folded by CaseFacts.fingerprint — the one identity the
// re-check compares and the record stores (FR-018) — so the PRs' listing
// order never reads as a difference (the edge case data-model.md pins).
// A stored stamp equal to the candidate means the case already settled
// exactly these facts, and a second apply of the same facts refuses: the
// case waits for the owner (spec US4 #3). A stamp that differs — the prs
// moved from [10, 11] to [10, 11, 12], the base commit moved, the stamp
// moved — is a case whose facts changed, and the change re-enables one
// apply (FR-018, spec US4 #4, SC-009); a case with no stamp at all —
// never applied — applies as the first. It returns "" when the cap
// permits the apply and caseCapReason when it doesn't. The fingerprint is
// folded before the mutex is taken, so the lock covers the one map read —
// the same ledger the record stamps (recordDelegatedApplyLocked,
// FR-023), and two applies racing in the same second see each other's
// stamps. The caller holds no locks; act mode and the owner's own applies
// never reach it, the same scope the record keeps.
func (d *Dispatcher) delegatedCaseCapRefusal(caseID string, facts CaseFacts) string {
	candidate := facts.fingerprint()
	d.mu.Lock()
	last := d.delegation.stamps[caseID]
	d.mu.Unlock()
	if last == candidate {
		return caseCapReason
	}
	return ""
}

// applyDelegated runs one delegated apply as one indivisible sequence —
// the ApplyGuard's evaluation order whole (data-model.md): the pause
// check first (FR-019), then the facts re-check (FR-014), then the
// per-repo daily cap (FR-015), then the once-per-case cap (FR-016), then
// the apply itself, and only after it succeeded the ledger spend — the
// repo's daily count ticking and the case's last-applied Fingerprint
// stamping, persisted atomically (FR-023). Of two applies racing in the
// same second for the same repo, the second sees the first's increments
// and respects the caps (spec edge case, research.md R-08):
// delegationApplyMu serializes the whole sequence, so the guards, the
// apply and the spend never interleave. The mutex is taken before mu and
// never after it, and nothing else takes it, so the lock order cannot
// cycle; it spans the apply's network I/O on purpose — the same
// one-atomic-step shape WrapUpRelease holds its marker in (#630),
// because a check-then-act gap between the caps and the spend is exactly
// what two racing applies would both slip through, and the bounded rate
// (five per repo per day) keeps the wait rare. Act mode and the owner's
// own applies never reach this seam: the guard bounds delegated applies
// alone.
//
// apply is the apply itself — acceptDecision for a case, WrapUpRelease
// for a release — run between the guards and the spend; it runs in the
// caller's goroutine, must take no lock before mu, and must never call
// back into this seam. A refusal returns (reason, nil): the apply never
// ran, nothing spent, and the caller carries the reason to the owner
// (fail closed, FR-014 through FR-019). An apply that fails returns
// ("", err): nothing spent either — the spend is success's tail, so a
// failed apply burns no slot — and the caller keeps its own failure
// path. A persist that fails after a successful apply is a warning,
// never an undo (SC-012): the apply already happened, the in-memory
// ledgers still bound the running hub, and the file the warning names is
// what a restart would miss. The spend reads the clock the daily cap
// reads — windowClock, never the wall — so the day a tick counts and
// the day the cap compares are one and the same.
func (d *Dispatcher) applyDelegated(repo, caseID string, proposalFacts CaseFacts, apply func() error) (refusal string, err error) {
	d.delegation.applyMu.Lock()
	defer d.delegation.applyMu.Unlock()
	if refusal = d.delegatedPauseRefusal(); refusal != "" {
		return refusal, nil
	}
	if refusal = d.recheckDelegatedFacts(caseID, proposalFacts); refusal != "" {
		return refusal, nil
	}
	if refusal = d.delegatedDailyCapRefusal(repo); refusal != "" {
		return refusal, nil
	}
	if refusal = d.delegatedCaseCapRefusal(caseID, proposalFacts); refusal != "" {
		return refusal, nil
	}
	if err = apply(); err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if perr := d.recordDelegatedApplyLocked(repo, caseID, proposalFacts, d.windowClock().Now()); perr != nil {
		d.logger()("dispatch: the delegated apply of %s didn't reach its ledgers: %v", caseID, perr)
	}
	return "", nil
}

// windowCaseID is the case a window's apply settles and spends under: the
// plan it holds under the delegated kind — kind|repo|planHash, the shape the
// settlement already settles into the decision log
// (recordWindowSettlementLocked) — so the per-case cap, the stamp ledger and
// the log's entry all read one identity for one window. The window's own
// camelCase id stays the CLI's handle alone; the two share repo and plan
// hash, so a reader of history joins them.
func windowCaseID(w ObjectionWindow) string {
	return caseID(CaseKind(delegatedKindEpicPlan), w.Repo, w.PlanHash)
}

// windowFacts is the facts a window's apply spends under (FR-014, FR-018):
// the plan hash the window holds — the content the council reviewed — as
// the stamp alone. The stamp is the half that moves: a plan whose content
// changed is a different fingerprint and so a case whose facts changed,
// which is what re-enables one more apply (FR-018). The naming half — the
// epic the window holds — lives in the window's case ID (windowCaseID),
// not here: CaseFacts' PRs are a case kind's integer PR set, a shape the
// window's case carries none of, and the ref names the case the way every
// case ID does, kind|repo|plan-hash.
func windowFacts(w ObjectionWindow) CaseFacts {
	return CaseFacts{Stamp: w.PlanHash}
}

// recheckWindowFacts is FR-014's facts re-check with the window's shape:
// the live plan the epic now carries against the plan hash the window
// holds, refused with the same factsChangedReason every delegated kind's
// re-check refuses with — the string data-model.md pins — so an
// owner reading the refusal sees one vocabulary whether a link_fix or a
// window was held. The live side is the epic's own plan (an epic plan is
// not a case in the refresh, so recheckDelegatedFacts — which reads
// d.Cases — cannot answer for it): a window whose epic went missing, lost
// its plan, or now carries a different plan than the one the council
// agreed over refuses — the apply must spend only while the plan is still
// the one the window holds (FR-014), and a window that applied a plan it
// never opened for is the one thing the hold must never do. The comparison
// lives here alone, the single source of truth the window's apply paths
// invoke; approveEpicLocked's own plan-changed guard still runs inside the
// guarded apply as the last say, catching the race the re-check cannot
// (a plan swapped between the legs and the critical section). The caller
// holds no locks; the epic read takes its own.
func (d *Dispatcher) recheckWindowFacts(w ObjectionWindow) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == w.EpicRef })
	if i < 0 {
		return factsChangedReason
	}
	if d.epics[i].Plan == nil || d.epics[i].Plan.ID != w.PlanHash {
		return factsChangedReason
	}
	return ""
}

// applyDelegatedWindow runs one objection-window apply through the same
// ApplyGuard sequence applyDelegated runs (data-model.md's evaluation
// order, FR-014..019): the pause check first, then the window's facts
// re-check (recheckWindowFacts), then the per-repo daily cap over the
// window's repo, then the once-per-case cap over the window's case —
// windowCaseID's identity under windowFacts' fingerprint — then the apply
// itself, and only after it succeeded the ledger spend. The window's two
// exits (approve, elapse) are delegated applies like any other — the
// council's agreement is what applies, whichever hand pulled the trigger —
// so they spend the same counters and stamps an immediate apply spends and
// refuse for the same reasons, in the same order, fail closed (specs/259
// review: both exits route through the cap sequence; a refusal settles
// nothing and the window stays open, the plan waiting for the owner). The
// mutex is the seam's own — delegationApplyMu, taken before mu and never
// after it — so a window apply racing an immediate apply for the same repo
// sees each other's spend and cannot re-spend the last slot. apply runs in
// the caller's goroutine between the guards and the spend; it must take no
// lock before mu, and must never call back into this seam — it re-takes
// mu, re-reads the window (first act wins: a window the owner settled
// between the guards and the critical section answers its state, never
// acts twice), runs approveEpicLocked so the epic, the window and the
// settlement commit together, and flips and persists the window. A refusal
// returns (reason, nil): nothing applied, nothing spent, and the caller
// carries the reason to the owner. An apply that fails returns ("", err):
// nothing spent — the spend is success's tail. A persist that fails after
// a successful apply is a warning, never an undo (SC-012). Act mode and
// the owner's own applies never reach this seam.
func (d *Dispatcher) applyDelegatedWindow(w ObjectionWindow, apply func() error) (refusal string, err error) {
	d.delegation.applyMu.Lock()
	defer d.delegation.applyMu.Unlock()
	if refusal = d.delegatedPauseRefusal(); refusal != "" {
		return refusal, nil
	}
	if refusal = d.recheckWindowFacts(w); refusal != "" {
		return refusal, nil
	}
	if refusal = d.delegatedDailyCapRefusal(w.Repo); refusal != "" {
		return refusal, nil
	}
	if refusal = d.delegatedCaseCapRefusal(windowCaseID(w), windowFacts(w)); refusal != "" {
		return refusal, nil
	}
	if err = apply(); err != nil {
		return "", err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if perr := d.recordDelegatedApplyLocked(w.Repo, windowCaseID(w), windowFacts(w), d.windowClock().Now()); perr != nil {
		d.logger()("dispatch: the delegated apply of %s didn't reach its ledgers: %v", windowCaseID(w), perr)
	}
	return "", nil
}

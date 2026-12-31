package dispatch

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
)

// The objection window: the hold a delegated `epic_plan` sits in before
// it may apply (issue #1035, specs/259-delegate-decisions-by-kind). A
// council-agreed epic_plan never applies at once; the hub opens a
// window — default 4 hours — and notifies the owner that it opened,
// naming the epic, the plan, and how to approve or object. Only hours
// between 08:00 and 20:00 in the owner's local timezone count toward
// the window: off-hours do not advance it, and an undetermined timezone
// falls back to UTC with the fallback recorded so it stays auditable.
// The owner may approve at any time, which applies the plan immediately,
// or object, which closes the window without applying; a window that
// elapses with no objection applies the plan. No timer goroutine runs:
// each pass of the hub's existing refresh evaluates the open windows,
// so the polling budget is reused, and while delegation is paused every
// window freezes in place. Time itself is injected — a Clock and a
// timezone loader — so tests move the clock instead of sleeping on it.

// WindowState is where an objection window stands (data-model.md
// ObjectionWindow.state, FR-010..013): open while it counts its hours,
// elapsed when it has counted its full duration with no objection,
// approved when the owner approved before that, objected when the owner
// closed it. The words are the vocabulary the state file, the
// supervisor CLI and the hub's snapshot all share, so they are pinned
// as written: a renamed state would orphan every operator's open
// windows on upgrade (SC-012).
type WindowState string

const (
	// WindowStateOpen is a window counting toward its duration: the
	// plan has not applied, and the owner may still approve or object
	// (FR-012). While delegation is paused an open window freezes —
	// it stays open, the count just stops (FR-020).
	WindowStateOpen WindowState = "open"
	// WindowStateElapsed is a window that counted its full
	// CountedDuration with no objection: the plan applies on the
	// evaluation that observes it (FR-013).
	WindowStateElapsed WindowState = "elapsed"
	// WindowStateApproved is a window the owner approved before it
	// elapsed: the plan applies immediately, window or not (FR-012).
	WindowStateApproved WindowState = "approved"
	// WindowStateObjected is a window the owner objected to: closed
	// without applying, the plan stays with the owner (FR-013).
	WindowStateObjected WindowState = "objected"
)

// ObjectionWindow is the time-bounded hold a delegated epic_plan sits
// in before it may apply (data-model.md ObjectionWindow, FR-010..013).
// It opens only when delegation includes epic_plan, the plan has no
// gates, the repo is in the owner's epic_plan_repos allowlist and the
// council agreed (FR-008, FR-009); otherwise no window opens and the
// plan waits for the owner. Windows persist whole in
// delegation_windows.json (FR-023) so a restart loses none of them,
// and the ID is the handle `gh-hud supervisor approve` and `object`
// take.
type ObjectionWindow struct {
	// ID identifies the window: epicPlan|<repo>|<planHash> — the
	// repo the plan lives in and the hash of its content, the shape
	// data-model.md fixes for the CLI's <window-id>.
	ID string `json:"id"`
	// EpicRef names the epic the plan belongs to.
	EpicRef string `json:"epic_ref"`
	// Repo is the owner/name repo the plan lives in; it was in the
	// epic_plan_repos allowlist when the window opened (FR-009).
	Repo string `json:"repo"`
	// PlanHash is the hash of the plan content the window holds, so
	// a plan whose content changed is not the plan this window
	// opened for (FR-010).
	PlanHash string `json:"plan_hash"`
	// OpenedAt is when the window opened, wall clock.
	OpenedAt time.Time `json:"opened_at"`
	// CountedDuration is how much counted time the window runs
	// before the plan applies unopposed — the config's
	// objection_window, default 4h — and only hours 08:00–20:00 in
	// the owner's local timezone advance it (FR-010).
	CountedDuration time.Duration `json:"counted_duration"`
	// State is where the window stands (see WindowState).
	State WindowState `json:"state"`
	// TZFallbackUTC records that the owner's timezone could not be
	// determined and the count fell back to UTC (research.md R-07):
	// counting proceeds — the window must not stall on a missing
	// zone — and the fallback stays in the record so it remains
	// auditable.
	TZFallbackUTC bool `json:"tz_fallback_utc"`
	// BankedCount is the counted time the window had banked when
	// delegation's emergency brake froze it (FR-020): zero while the
	// window never froze, the whole count while it stands frozen —
	// countedElapsed answers the bank alone — and the head start the
	// live count adds to once the owner resumed, so the paused hours
	// never re-count and the count continues where the freeze stopped
	// it (data-model.md ObjectionWindow.state's paused transition).
	BankedCount time.Duration `json:"banked_count,omitempty"`
	// CountFrom is the anchor the count measures from once a freeze
	// lifted: the instant the brake came off, so [CountFrom, the
	// tick) is the only span the resumed count measures. Nil while
	// the window never froze — OpenedAt is the anchor then
	// (windowAnchor).
	CountFrom *time.Time `json:"count_from,omitempty"`
	// FrozenAt is the instant the brake froze this window: non-nil
	// exactly while it stands frozen, nil again once a resume's first
	// evaluation lifted the freeze — and never set at all for a
	// window no brake caught. It is the window's own record of the
	// freeze, not the brake's: delegation_pause.json holds the
	// brake's latest instant, and a window frozen across a re-pull
	// keeps the instant that froze it.
	FrozenAt *time.Time `json:"frozen_at,omitempty"`
	// Decision records the owner's act once there was one: approve
	// or object, with the actor and the timestamp (FR-012, FR-013).
	// Empty while the window only counts.
	Decision string `json:"decision,omitempty"`
}

// ShouldOpenObjectionWindow is the open gate for the epic_plan hold
// (FR-008, FR-009, spec US3 #5): whether a council verdict over an epic
// plan may open the objection window at all — never whether the plan
// applies, which only the window's exits settle (FR-010..013). True
// needs every leg to hold, and the legs are the four guards
// data-model.md fixes for the record's opening:
//
//   - IsDelegable(delegatedKindEpicPlan): the owner delegated
//     epic_plan. A kind the live delegate list leaves out never opens a
//     window, whatever the council concluded, and the default-empty
//     list (FR-002) opens nothing at all — the window is the most
//     consequential act delegation performs, so it passes the same
//     first gate every other delegated settlement does.
//   - planGateless(plan): the plan carries no gate that still holds a
//     piece (FR-008). A gated plan can start nothing the council could
//     settle for the owner, so the plan stays with the owner whole.
//   - The plan's repo is in [supervisor] epic_plan_repos — the
//     per-kind allowlist the owner listed (FR-009), read live like
//     every supervisor setting, so a config reload takes effect on the
//     next convene; its default empty leaves no repo eligible.
//   - The council agreed for the plan: verdict.Kind.delegates() and the
//     approve stance the epic kind's reply vocabulary names
//     (councilPlanChoices) — the same choice match ShouldDelegate runs
//     for the applicable kinds. A council can be unanimous about
//     escalating — an agreement, but one that says the owner must look —
//     and a window opened on it would apply the plan after it elapsed
//     against what the council chose.
//
// Any leg that fails opens no window and the plan waits for the owner
// exactly as it does without delegation (spec US3 #5).
func (d *Dispatcher) ShouldOpenObjectionWindow(repo string, plan *epic.Plan, verdict CouncilVerdict) bool {
	if !d.IsDelegable(delegatedKindEpicPlan) {
		return false
	}
	if !planGateless(plan) {
		return false
	}
	if !slices.Contains(d.o().Supervisor.EpicPlanRepos, repo) {
		return false
	}
	return verdict.Kind.delegates() && verdict.Choice == councilPlanChoiceApprove
}

// planGateless is FR-008's gate scan: whether an epic plan carries no
// gate that still holds a piece — the "plan with no gates" bound
// epic_plan delegation lives inside. A gate is a condition that isn't
// an issue or a PR (epic.Node.Gate), and it holds its piece only while
// uncleared: this is the same test epic.Refresh marks a node gated on
// (n.Gate != "" && !n.Cleared), because Node.Cleared is the owner
// saying the condition was met — a cleared gate no longer holds
// anything. A nil plan is not a gateless plan: there is no plan to hold
// a window for, so it fails closed instead of passing vacuously.
func planGateless(plan *epic.Plan) bool {
	if plan == nil {
		return false
	}
	for _, n := range plan.Nodes {
		if n.Gate != "" && !n.Cleared {
			return false
		}
	}
	return true
}

// objectionWindowIDPrefix is the fixed front of every window ID: the
// literal epicPlan data-model.md writes for ObjectionWindow.id. Camel
// case on purpose — it names the hold a delegated epic_plan sits in,
// not the kind's own snake-case name — and pinned by test because it
// is half the CLI's durable contract: gh-hud supervisor approve and
// object take the ID whole, and a renamed prefix would strand every
// operator's open windows on upgrade (SC-012).
const objectionWindowIDPrefix = "epicPlan"

// objectionWindowID names a window the way data-model.md fixes
// ObjectionWindow.id: epicPlan|<repo>|<planHash> — the repo the plan
// lives in, then the hash of the plan the window holds. Neither side
// can contain the separator (a repo is owner/name, a plan hash is
// hex), so an ID always reads back the pair it was built from, the
// same guarantee the dispatch keys keep. The shape exists here alone,
// so the record, the CLI and the lookups its exits run can never
// disagree about what a window is called.
func objectionWindowID(repo, planHash string) string {
	return objectionWindowIDPrefix + "|" + repo + "|" + planHash
}

// newObjectionWindow builds the record for the hold a council-agreed
// epic_plan sits in before it may apply (FR-010, data-model.md
// ObjectionWindow). The apply is never creation's to make — the open
// guards (ShouldOpenObjectionWindow) ran before it, and the count and
// the exits (approve, object, elapsed) settle after it — so the
// builder's whole job is a record whose every field says which plan it
// holds and how long the owner has to answer it. The ID is
// objectionWindowID's epicPlan|<repo>|<planHash>, keyed by the plan
// itself, so the same plan always names the same window and a plan
// whose content changed names another. The repo is read off the epic
// ref, never passed in beside it, so the record cannot hold a repo the
// epic isn't in. PlanHash is the plan's own ID — the hash of its graph
// and rules, the content the council reviewed — which is also the
// handle ApproveEpic compares a planID against, so the window holds
// exactly the plan its apply would be asked to approve, and a plan that
// changed underneath reads as changed the same way there. OpenedAt is
// the injected Clock's reading, never the wall's (constitution VI), and
// CountedDuration is the live objection_window the options carry — the
// config package's 4h default when they carry none, a dispatcher
// hand-built without Load, never a zero duration a window would elapse
// on the spot. The window opens in state open, counting toward that
// duration.
//
// Any leg that cannot hold opens no window and the plan waits for the
// owner: an epic ref that doesn't parse, a nil plan, or a plan with no
// ID — an unnamed plan has no content hash to hold and no handle an
// apply could compare, and a window opened over one would approve
// whatever is current once it elapsed, the one thing the hold must
// never do.
func (d *Dispatcher) newObjectionWindow(epicRef string, plan *epic.Plan) (ObjectionWindow, bool) {
	repo, _, ok := epic.ParseRef(epicRef)
	if !ok || plan == nil || plan.ID == "" {
		return ObjectionWindow{}, false
	}
	duration := d.o().Supervisor.ObjectionWindow
	if duration <= 0 {
		duration = config.DefaultObjectionWindow
	}
	return ObjectionWindow{
		ID:              objectionWindowID(repo, plan.ID),
		EpicRef:         epicRef,
		Repo:            repo,
		PlanHash:        plan.ID,
		OpenedAt:        d.windowClock().Now(),
		CountedDuration: duration,
		State:           WindowStateOpen,
	}, true
}

// SetObjectionWindowNotifier wires the window-opened notification
// (FR-011): fn is the hub's alert post, handed the window the moment it
// registers so the owner learns it opened — a line naming the epic, the
// plan and the commands that answer it (hub.ObjectionWindowNotify). It
// is a field rather than an Options entry because the hub is built
// after the dispatcher — cmd/gh-hud wires it once the hub exists — and
// a config reload (SetOptions) swaps options whole, so a path that
// lived there would not survive one. The hook runs after the window
// registered, outside the dispatch mutex, and must not call back into
// the dispatcher (the reviewFiled contract): the window's fate never
// depends on it. An error return reports a delivery that failed; the
// open path logs that as a warning and the window counts anyway (spec
// edge case). Nil — tests, and any caller without a hub — leaves every
// open logging that the owner was not told.
func (d *Dispatcher) SetObjectionWindowNotifier(fn func(ObjectionWindow) error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.delegationNotify = fn
}

// openObjectionWindow is the whole open path a delegated epic_plan
// takes (FR-008..011): the guards run, the record is built, the window
// registers — durably, whole in delegation_windows.json under the same
// mutex (FR-023, T032) — and the owner is notified it opened — one
// function, so no caller can open a window that skips a leg. The repo
// is read off the epic ref, never passed in beside it, so the record
// cannot hold a repo the epic isn't in; the guards then read it off
// the same parse. A window already registered under the ID — whatever
// its state — opens no second: the ID names the one hold a plan
// content can sit in, and the state's exits are one-way
// (data-model.md), so a re-agreement over the same plan either meets
// the hold that already counts or the settlement that already happened
// — and either way the owner was notified when it opened, so this call
// stays quiet. The returned window is the one holding the plan when
// one is; opened says this call opened it, the only case that
// notifies.
//
// The notification is the last leg and never undoes the open (spec edge
// case): the window registers first, then the hook runs outside the
// mutex, and a failure — or no hook wired at all — only logs a warning,
// because the hold is the delegation's promise to wait for the owner's
// objection, not a courtesy the notification could revoke: the window
// stays open and keeps counting. The registry write one leg earlier
// takes the same stance: a persist that fails is a warning too, and the
// window counts on — only a restart loses what the file never got
// (SC-012).
func (d *Dispatcher) openObjectionWindow(epicRef string, plan *epic.Plan, verdict CouncilVerdict) (ObjectionWindow, bool) { //nolint:unparam // the epic_plan delegation wiring is the production caller this seam waits for; until it lands, the tests' shared acme/app fixture reads as one constant ref
	repo, _, ok := epic.ParseRef(epicRef)
	if !ok {
		return ObjectionWindow{}, false
	}
	if !d.ShouldOpenObjectionWindow(repo, plan, verdict) {
		return ObjectionWindow{}, false
	}
	w, ok := d.newObjectionWindow(epicRef, plan)
	if !ok {
		return ObjectionWindow{}, false
	}
	d.mu.Lock()
	if i := slices.IndexFunc(d.objectionWindows, func(o ObjectionWindow) bool { return o.ID == w.ID }); i >= 0 {
		existing := d.objectionWindows[i]
		d.mu.Unlock()
		return existing, false
	}
	d.objectionWindows = append(d.objectionWindows, w)
	// Durable before the owner hears it opened (FR-023): the write runs
	// under the same mu the append took, so the registry on disk never
	// trails the one in memory by more than this critical section.
	d.persistObjectionWindowsLocked()
	hook := d.delegationNotify
	d.mu.Unlock()
	d.notifyObjectionWindow(w, hook)
	return w, true
}

// notifyObjectionWindow delivers the window-opened notification
// (FR-011) and owns the edge case's answer: a delivery that fails — or
// a dispatcher no path was wired into — logs a warning and nothing
// more, because the window is already registered and counting; the hold
// does not depend on the owner hearing about it (spec edge case). The
// hook runs outside the dispatch mutex — it must not call back into d —
// and its error is the delivery's own report, kept whole.
func (d *Dispatcher) notifyObjectionWindow(w ObjectionWindow, hook func(ObjectionWindow) error) {
	if hook == nil {
		d.logger()("dispatch: objection window %s opened with no notification path wired: the owner was not told it opened", w.ID)
		return
	}
	if err := hook(w); err != nil {
		d.logger()("dispatch: telling the owner that objection window %s opened failed: %v; the window stays open and counts", w.ID, err)
	}
}

// The window's exits (FR-012): the errors a refusal answers with, the
// shape of the act the window's Decision field records, and the two
// paths themselves — approve, which applies the plan at once, and
// object, which closes the window without applying.
var (
	// ErrBadWindowID is the malformed window id: not the
	// epicPlan|<repo>|<planHash> shape objectionWindowID mints. It is
	// raised before any lookup — the same discipline ErrBadCaseID gives
	// a case id — so an id that never names a window never reads one
	// either, and the errors carry the sanitized echo, never raw bytes.
	ErrBadWindowID = errors.New("invalid window id")
	// ErrUnknownWindow is the id that names no registered window: one
	// that already settled, or one this hub never opened. A follower
	// answers it for every id — its windows live in the owner's process
	// alone.
	ErrUnknownWindow = errors.New("unknown window")
	// ErrWindowNotOpen is a window past its exits — elapsed, approved or
	// objected. The states are one-way (data-model.md), so a second act
	// on a settled window answers this instead of acting again: the
	// first act wins, the same rule a case action's claim takes.
	ErrWindowNotOpen = errors.New("window isn't open")
)

// parseObjectionWindowID validates a window id as the CLI hands it in:
// exactly the epicPlan|<repo>|<planHash> shape objectionWindowID mints,
// within the bounds every id surface shares (CheckCaseID: non-empty, at
// most maxCaseID runes, no control characters — a window id is the same
// kind|repo|check composite a case id is). It runs before any lookup,
// so the guards after it never see what escapes can hide, and its
// errors carry the sanitized echo (AuditEcho), never the raw bytes.
func parseObjectionWindowID(id string) error {
	if err := CheckCaseID(id); err != nil {
		return fmt.Errorf("%w: %w", ErrBadWindowID, err)
	}
	parts := strings.Split(id, "|")
	if len(parts) != 3 || parts[0] != objectionWindowIDPrefix || parts[1] == "" || parts[2] == "" {
		return fmt.Errorf("%w: want %s|<repo>|<planHash> (id: %s)", ErrBadWindowID, objectionWindowIDPrefix, AuditEcho(id))
	}
	return nil
}

// windowDecision renders the owner's act for the window's Decision field
// (data-model.md ObjectionWindow.decision): "<verb> by <actor> at
// <RFC3339 UTC>" — approve or object, the actor the trust boundary
// vouched for (the hub hands the caller's name in; the dispatcher never
// mints one), and the moment of the act off the injected Clock, in UTC
// so the record reads the same from every zone it's opened in.
func windowDecision(verb, actor string, at time.Time) string {
	return fmt.Sprintf("%s by %s at %s", verb, actor, at.UTC().Format(time.RFC3339))
}

// objectionWindowLocked finds the registered window by id. d.mu is held.
func (d *Dispatcher) objectionWindowLocked(id string) *ObjectionWindow {
	i := slices.IndexFunc(d.objectionWindows, func(o ObjectionWindow) bool { return o.ID == id })
	if i < 0 {
		return nil
	}
	return &d.objectionWindows[i]
}

// ApproveObjectionWindow is FR-012's first exit: the owner approves an
// open window and the plan it holds applies immediately, counted hours
// or not. The window must be open — a settled one answers
// ErrWindowNotOpen, the states being one-way — and the apply runs
// through applyDelegatedWindow, the same ApplyGuard sequence every
// delegated apply runs (pause, the window's facts re-check, the
// per-repo daily cap, the once-per-case cap, FR-014..019), so a
// window's approve spends the same counters and stamps an immediate
// apply spends and refuses for the same reasons, in the same order.
// The guard's apply is ApproveEpic's own, re-taking the mutex and
// re-reading the window first — first act wins — then running
// approveEpicLocked so the epic, the window and the settlement commit
// together: a guard that refuses — the facts changed, the epic went
// stale, the run budget already spent — leaves every record untouched
// and the window open, so the owner can reread, retry or object. Fail
// closed, first act wins. The window's flip is durable before the
// settle is taken — rewritten whole in delegation_windows.json under
// the same critical section (FR-023) — so a restart never loads a
// window whose plan already applied.
//
// The apply settles into the durable log through the same capture every
// delegated apply lands in (specs/258, recordDecisionLocked):
// SettledByCouncil — the council's agreed verdict is what applied, the
// owner's approve being the trigger, never the settler — paired with
// SettlementApplied, the pairing FR-004 refuses to let drift. A failed
// append — or a failed windows persist — is logged, never returned: the
// apply stands, and an error here would report an approved plan as
// failed.
func (d *Dispatcher) ApproveObjectionWindow(id, actor string) error {
	if err := parseObjectionWindowID(id); err != nil {
		return err
	}
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	w := d.objectionWindowLocked(id)
	if w == nil {
		d.mu.Unlock()
		return fmt.Errorf("%w: %s", ErrUnknownWindow, id)
	}
	if w.State != WindowStateOpen {
		d.mu.Unlock()
		return fmt.Errorf("%w: it's %s", ErrWindowNotOpen, w.State)
	}
	held := *w
	d.mu.Unlock()
	refusal, err := d.applyDelegatedWindow(held, func() error {
		d.mu.Lock()
		defer d.mu.Unlock()
		w := d.objectionWindowLocked(id)
		if w == nil {
			return fmt.Errorf("%w: %s", ErrUnknownWindow, id)
		}
		if w.State != WindowStateOpen {
			return fmt.Errorf("%w: it's %s", ErrWindowNotOpen, w.State)
		}
		if err := d.approveEpicLocked(w.EpicRef, w.PlanHash); err != nil {
			return err
		}
		w.State = WindowStateApproved
		w.Decision = windowDecision("approve", actor, d.windowClock().Now())
		d.persistObjectionWindowsLocked()
		d.recordWindowSettlementLocked(*w, fmt.Sprintf("approved epic %s's plan %s (window %s)", w.EpicRef, w.PlanHash, w.ID))
		return nil
	})
	if err != nil {
		return err
	}
	if refusal != "" {
		return fmt.Errorf("objection window %s's apply was refused: %s", id, refusal)
	}
	return nil
}

// ObjectObjectionWindow is FR-012's second exit: the owner objects, and
// the window closes without applying — the plan stays with the owner,
// exactly as an elapsed window with an objection never applies
// (FR-013). Nothing settles into the decision log: the act recorded is
// a refusal, not an apply, so the window's own Decision field is the
// whole record of it (T034), and the epic keeps waiting for the owner.
// The closure is durable (FR-023): delegation_windows.json carries the
// objection past a restart, so a window the owner closed can never
// apply off a reloaded file — the hold ends where the owner said it
// did, whatever the count reached.
func (d *Dispatcher) ObjectObjectionWindow(id, actor string) error {
	if err := parseObjectionWindowID(id); err != nil {
		return err
	}
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	w := d.objectionWindowLocked(id)
	if w == nil {
		return fmt.Errorf("%w: %s", ErrUnknownWindow, id)
	}
	if w.State != WindowStateOpen {
		return fmt.Errorf("%w: it's %s", ErrWindowNotOpen, w.State)
	}
	w.State = WindowStateObjected
	w.Decision = windowDecision("object", actor, d.windowClock().Now())
	d.persistObjectionWindowsLocked()
	return nil
}

// OpenObjectionWindows answers the open holds (specs/259, FR-010..012):
// the windows still counting toward their CountedDuration, oldest opened
// first, copied out under the registry's lock. The hub's publish reads it
// for the snapshot's ObjectionWindows — the list `gh-hud supervisor
// windows` and every client of the snapshot answers from — so a hold
// that needs the owner's answer carries its whole record: the id approve
// and object take, the epic, the plan, when it opened and how long it
// runs. Settled windows stay in the registry and its durable file — and
// an apply's settlement in the decision log (specs/258) — but never the
// snapshot: the list is what still waits, bounded by the delegations in
// flight, never the history. Reading asks for no ownership — a follower
// answers its own registry, empty, its windows living in the owner's
// process alone.
func (d *Dispatcher) OpenObjectionWindows() []ObjectionWindow {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []ObjectionWindow
	for _, w := range d.objectionWindows {
		if w.State == WindowStateOpen {
			out = append(out, w)
		}
	}
	slices.SortFunc(out, func(a, b ObjectionWindow) int {
		if c := a.OpenedAt.Compare(b.OpenedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// EvaluateObjectionWindows is the tick's half of the window (FR-013, spec
// US3 #6): the pass every hub refresh runs over the open windows. A
// window whose counted time has reached its CountedDuration with no
// objection has elapsed, and the plan it holds applies on the evaluation
// that observes it — the open ──► elapsed ──► applied leg of
// data-model.md's state transitions, the exit nobody has to ask for. No
// timer goroutine drives it: the hub's existing refresh is the tick, so
// the polling budget is reused (research.md R-07), and each window's
// count is read fresh off the injected Clock, so a tick observes whatever
// the clock says the moment it lands. The elapse apply runs through
// applyDelegatedWindow, the same ApplyGuard sequence every delegated
// apply runs (pause, the window's facts re-check, the per-repo daily
// cap, the once-per-case cap, FR-014..019), so a window that elapses
// spends the same counters and stamps an immediate apply spends and
// refuses for the same reasons, in the same order. The walk runs in two
// passes: under the mutex it freezes and counts each open window and
// snapshots the ones whose count has met the duration; outside it each
// snapshot's apply runs the guard's whole sequence, its guarded half —
// ApproveEpic's own, re-taking the mutex and re-reading the window
// first, so the epic, the window and the settlement commit together
// (first act wins) — and a guard that refuses leaves every record
// untouched and the window open, fail closed: the next refresh
// evaluates it again, and the owner's object stays the way out. While
// delegation's brake holds (FR-019, FR-020), each open window freezes
// at the brake's instant before the walk reads it
// (syncWindowFreezeLocked): the count banks and stands still, and a
// window whose banked count has met its duration does not apply — the
// apply is a delegated act, and the brake refuses every delegated act —
// so the tick answers the line that says it waits for the owner's
// resume, one per refresh, and the first evaluation after the resume
// applies. The flip is durable before the settle is taken, the same
// windows write the approve exit makes (FR-023), so a restart never
// re-applies a plan whose window already elapsed. A window the owner
// objected to never applies (FR-013): its state is past open, and the
// walk reads open windows alone. The elapse is not the owner's act, so
// the window's Decision stays empty — the state itself is the record. It
// answers one line per window that elapsed — the apply it made, the
// refusal that left it open, or the brake's hold that waits for the
// resume — for the hub's log, and nothing for the windows still
// counting. The return is nil for a follower, which never writes the
// owner's state: the windows live in the owner's process alone.
func (d *Dispatcher) EvaluateObjectionWindows() []string {
	d.mu.Lock()
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		d.mu.Unlock()
		return nil // a follower never writes the owner's state
	}
	var due []ObjectionWindow
	var msgs []string
	for i := range d.objectionWindows {
		w := &d.objectionWindows[i]
		if w.State != WindowStateOpen {
			continue
		}
		d.syncWindowFreezeLocked(w)
		if d.countedElapsed(w) < w.CountedDuration {
			continue
		}
		if d.delegationPaused {
			// The brake holds: the apply is a delegated act, and the
			// brake refuses every delegated act (FR-019) — the window
			// stays open, saying it waits, so the owner sees the hold.
			msgs = append(msgs, fmt.Sprintf("objection window %s reached its counted duration but delegation is paused: it applies when the owner resumes", w.ID))
			continue
		}
		due = append(due, *w)
	}
	d.mu.Unlock()
	for _, held := range due {
		refusal, err := d.applyDelegatedWindow(held, func() error {
			d.mu.Lock()
			defer d.mu.Unlock()
			w := d.objectionWindowLocked(held.ID)
			if w == nil {
				return fmt.Errorf("%w: %s", ErrUnknownWindow, held.ID)
			}
			if w.State != WindowStateOpen {
				return fmt.Errorf("%w: it's %s", ErrWindowNotOpen, w.State)
			}
			if err := d.approveEpicLocked(w.EpicRef, w.PlanHash); err != nil {
				return err
			}
			w.State = WindowStateElapsed
			d.persistObjectionWindowsLocked()
			d.recordWindowSettlementLocked(*w, fmt.Sprintf("applied epic %s's plan %s after its objection window elapsed (window %s)", w.EpicRef, w.PlanHash, w.ID))
			return nil
		})
		switch {
		case err != nil:
			msgs = append(msgs, fmt.Sprintf("objection window %s elapsed with no objection but its apply was refused: %v", held.ID, err))
		case refusal != "":
			msgs = append(msgs, fmt.Sprintf("objection window %s elapsed with no objection but its apply was refused: %s", held.ID, refusal))
		default:
			msgs = append(msgs, fmt.Sprintf("applied %s's plan %s: objection window %s elapsed with no objection", held.EpicRef, held.PlanHash, held.ID))
		}
	}
	return msgs
}

// syncWindowFreezeLocked moves an open window across the brake's edge
// (FR-020): the freeze and the thaw, each observed by the tick, never a
// timer's. A window the brake finds counting banks its counted time at
// the brake's instant — BankedCount adds what [the anchor, the brake)
// counted to the bank it already holds, so a window frozen twice, a
// pause a week after the first, keeps every cycle's hours, and FrozenAt
// takes the instant itself — and the count stands there for as long as
// the brake holds: countedElapsed answers the bank whole, so the paused
// hours advance nothing. A window the first unpaused tick finds frozen
// resumes where it froze: CountFrom anchors the count at the lift — the
// delegationPausedAt the owner's resume wrote (FR-021), the tick's own
// reading for a record without a usable one — so the frozen interval
// never re-counts and the next counted hour is the first one after the
// lift. Both moves persist whole (FR-023), under the same d.mu the tick
// holds: a restart loads a window frozen exactly as the brake left it,
// and the brake's own record being durable, the pair re-derives the
// same bank — the freeze is idempotent, so a tick that already froze,
// and a hub that rebooted into the same pause, bank the same hours. The
// brake is observed, never interrupting: a pause no tick saw — pulled
// and lifted between two refreshes — froze nothing, and its hours count
// like any others, the same granularity the elapse itself has (FR-013:
// the evaluation that observes it). Only open windows move; the walk
// reads them alone, and a settled window is past freezing exactly as it
// is past applying. d.mu is held.
func (d *Dispatcher) syncWindowFreezeLocked(w *ObjectionWindow) {
	if d.delegationPaused {
		if w.FrozenAt != nil {
			return // already frozen: the bank stands
		}
		brake := d.delegationPausedAt
		if brake.IsZero() {
			// A brake pulled without its stamp — a flag a test set by
			// hand, a record that lost its at — still freezes, off the
			// tick's own clock.
			brake = d.windowClock().Now()
		}
		loc, _ := d.windowZone()
		w.BankedCount += countedBetween(windowAnchor(w), brake, loc)
		w.FrozenAt = &brake
		d.persistObjectionWindowsLocked()
		return
	}
	if w.FrozenAt == nil {
		return // in step with the brake: counting, never frozen
	}
	lift := d.delegationPausedAt
	if !lift.After(*w.FrozenAt) {
		// No lift the window can use — a resume that stamped nothing,
		// or one older than the freeze — so counting resumes from this
		// tick rather than an instant the record cannot vouch for.
		lift = d.windowClock().Now()
	}
	w.CountFrom = &lift
	w.FrozenAt = nil
	d.persistObjectionWindowsLocked()
}

// windowAnchor is where the window's live count measures from: OpenedAt,
// or — once a freeze has lifted — CountFrom, the instant the brake came
// off. The freeze banks against the same anchor the live count measures,
// so the two can never disagree about where a segment began and
// double-count or drop an hour between them.
func windowAnchor(w *ObjectionWindow) time.Time {
	if w.CountFrom != nil {
		return *w.CountFrom
	}
	return w.OpenedAt
}

// recordWindowSettlementLocked settles a window's apply into the durable
// log (specs/258): the council settled it — its agreed verdict is what
// applied, whichever exit pulled the trigger — so SettledByCouncil pairs
// with SettlementApplied, the pairing FR-004 fixes. summary is the
// applied decision's own account of that trigger — the owner's approve,
// or the window that elapsed unopposed — because the pairing records
// who settled and how while the summary keeps the exit a reader of
// history can tell apart. The case is windowCaseID(w) — the window's
// plan under the delegated kind, kind|repo|planHash, the one identity
// the ApplyGuard's ledgers spend the apply under, so the log's entry
// and the ledgers' counters name one case for one window (FR-026) and
// the shape the log's identity gate requires — not the window's own
// camelCase id, which stays the CLI's handle alone; the two share repo
// and plan hash, so a reader joins them. No proposal frames it yet:
// nil Proposal is the entry for a settlement nothing framed, and
// Applied carries the decision the apply put in force — the plan's
// approval on the epic the window holds. d.mu is held.
func (d *Dispatcher) recordWindowSettlementLocked(w ObjectionWindow, summary string) {
	c := Case{
		ID:    windowCaseID(w),
		Kind:  CaseKind(delegatedKindEpicPlan),
		Repo:  w.Repo,
		Check: w.PlanHash,
	}
	applied := Decision{
		Case:    c.ID,
		Kind:    DecisionKind(delegatedKindEpicPlan),
		Summary: summary,
		Decided: d.windowClock().Now(),
	}
	if rerr := d.recordDecisionLocked(DecisionSettlement{
		Case:       c,
		SettledBy:  SettledByCouncil,
		Settlement: SettlementApplied,
		Applied:    &applied,
	}); rerr != nil {
		d.logger()("dispatch: the settlement of %s didn't reach the decision log: %v", c.ID, rerr)
	}
}

// countedHourStart and countedHourEnd are the wall-clock hours the window
// counts between — R-07's 08:00–20:00 (FR-010). The day's counting span
// opens at hour 8, inclusive, and closes at hour 20, exclusive, so the
// hour 20 itself never advances a window and neither does the night.
// They are hours on the owner's local clock, never offsets from UTC: the
// span moves with the calendar the zone draws, the same locality the
// delegation day key keeps (FR-017).
const (
	countedHourStart = 8
	countedHourEnd   = 20
)

// countedElapsed reports how much of the window's life has counted toward
// its CountedDuration (FR-010): the bank a freeze left behind
// (BankedCount, zero while the window never froze) plus the measure of
// [the anchor, the Clock's per-tick reading) that falls inside local
// hours 08:00–20:00 — time outside that range does not advance the window
// (spec US3 #2, SC-006), the anchor being OpenedAt, or CountFrom once a
// freeze lifted (windowAnchor), so the frozen interval never re-counts.
// While the brake holds the window frozen — FrozenAt non-nil — the bank
// is the whole answer and the Clock's reading advances nothing (FR-020,
// syncWindowFreezeLocked): the count stops with the brake and resumes
// where it stopped, never from the wall. Each evaluation resolves the
// owner's zone through the TzLoader and the instant through the Clock, so
// a test pins both instead of waiting out a wall (constitution VI); no
// timer goroutine drives the count — the hub's existing refresh calls it
// per tick, reusing the polling budget (R-07). A zone that could not be
// determined counts in UTC and sets the window's TZFallbackUTC: counting
// proceeds — the window must not stall on a missing zone — and the
// fallback stays in the record, auditable (data-model.md
// ObjectionWindow.tzFallbackUTC, R-07). Once set the flag is never
// cleared: a window that counted hours under UTC keeps saying so even
// after a later evaluation's zone resolved. The measure is raw, not
// clamped to CountedDuration — the caller's compare decides the window
// has elapsed (FR-013, T031) — and a nil window counts nothing: there is
// no record to measure, and a zero count leaves the plan with the owner.
func (d *Dispatcher) countedElapsed(w *ObjectionWindow) time.Duration {
	if w == nil {
		return 0
	}
	loc, fallbackUTC := d.windowZone()
	if fallbackUTC {
		w.TZFallbackUTC = true
	}
	if w.FrozenAt != nil {
		// The brake holds: the bank is the count (FR-020) — the paused
		// hours advance nothing, whatever the Clock says.
		return w.BankedCount
	}
	return w.BankedCount + countedBetween(windowAnchor(w), d.windowClock().In(loc), loc)
}

// countedBetween measures how much of [start, end) counts: the time whose
// local hour in loc is one of 08:00–20:00, the span R-07 fixes (FR-010).
// The walk visits one local calendar day at a time, intersecting each
// day's [08:00, 20:00) with what remains of the interval — a window
// opened at 19:00 counts one hour that day, nothing through the night,
// and resumes at 08:00 the next morning, so a 4h duration spans calendar
// days (SC-006). Day boundaries are rebuilt from the calendar —
// time.Date(y, m, d, 8, …, loc), never an absolute Add(24h) — so Go's
// location arithmetic carries the count across DST: the days around a
// transition stay on their own walls, a spring-forward gap never counts
// and a fall-back hour counts once per pass (R-07). A nil loc counts in
// UTC — the same liveness-preserving fallback Load takes — and end at or
// before start counts nothing.
func countedBetween(start, end time.Time, loc *time.Location) time.Duration {
	if loc == nil {
		loc = time.UTC
	}
	if !end.After(start) {
		return 0
	}
	var counted time.Duration
	cur := start
	for cur.Before(end) {
		c := cur.In(loc)
		open := time.Date(c.Year(), c.Month(), c.Day(), countedHourStart, 0, 0, 0, loc)
		shut := time.Date(c.Year(), c.Month(), c.Day(), countedHourEnd, 0, 0, 0, loc)
		segStart, segEnd := cur, end
		if open.After(segStart) {
			segStart = open
		}
		if shut.Before(segEnd) {
			segEnd = shut
		}
		if segEnd.After(segStart) {
			counted += segEnd.Sub(segStart)
		}
		// The next instant that can matter: today's close while the day's
		// span is still ahead or underway, tomorrow's open once cur sits
		// at or past it — 20:00 and the night before 08:00 count nothing,
		// so the walk steps over them whole.
		next := shut
		if !next.After(cur) {
			next = time.Date(c.Year(), c.Month(), c.Day()+1, countedHourStart, 0, 0, 0, loc)
		}
		if !next.After(cur) {
			// A calendar that cannot move the cursor would spin the walk.
			// No real zone draws one; the guard keeps a tick from hanging
			// and counts what it already has.
			break
		}
		cur = next
	}
	return counted
}

// Clock is the window's source of time (constitution VI: new tests
// MUST NOT depend on timing). The instant a window opens at and the
// instant each evaluation tick lands on come from the Clock rather
// than the wall, so a test moves the clock to the moment it is
// pinning instead of sleeping toward it — the window code never
// calls time.Now itself. The hub runs on the systemClock; a test
// supplies its own.
type Clock interface {
	// Now is the current instant, wall clock — what OpenedAt is
	// stamped with.
	Now() time.Time
	// In is the current instant in loc: the per-tick reading the
	// 08:00–20:00 count takes (research.md R-07), whose Hour() is
	// the local hour being counted. Go's location arithmetic
	// carries the conversion across DST, so a fall-back hour counts
	// once per wall hour and a spring-forward skip does not count
	// at all.
	In(loc *time.Location) time.Time
}

// systemClock reads the real wall clock — the Clock the hub runs on.
// A test does not use it: it builds a Clock whose Now and In return
// the moment the test chose, which is the whole point of the seam.
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func (systemClock) In(loc *time.Location) time.Time { return time.Now().In(loc) }

var _ Clock = systemClock{}

// windowClock is the Clock the window code reads time through: the
// dispatcher's delegationClock, with the system clock standing in for a
// dispatcher built without one — a hand-built test dispatcher — so a
// nil Clock can never panic here. The same guard delegationZone gives
// the TzLoader (delegation_state.go); the hub always runs the
// systemClock New set.
func (d *Dispatcher) windowClock() Clock {
	if d.delegationClock == nil {
		return systemClock{}
	}
	return d.delegationClock
}

// TzLoader resolves the owner's timezone for the window's 08:00–20:00
// count (research.md R-07): time.Local as Go resolved it from the OS —
// deliberately no config key, the OS already knows. A machine whose
// zone cannot be determined does not fail closed: when Go fell back to
// UTC and the OS's /etc/localtime is absent, counting proceeds in UTC
// and Load reports the fallback so the window can record it in
// TZFallbackUTC and stay auditable (data-model.md
// ObjectionWindow.tzFallbackUTC). Both probes are injected — the
// loader is a helper around them — so tests pin the rule without
// reading the machine they run on (constitution VI: tests run without
// the developer's own configuration).
type TzLoader struct {
	// Local returns the location the OS resolved for the owner;
	// NewSystemTzLoader sets it to time.Local.
	Local func() *time.Location
	// LocaltimeExists reports whether the OS's /etc/localtime is
	// present — the half of the undetermined-zone test that tells
	// an owner who chose UTC from a machine that never had a zone.
	LocaltimeExists func() bool
}

// Load returns the zone the window counts in and whether that zone is
// a UTC fallback for one that could not be determined (research.md
// R-07). The zone is undetermined exactly when Go's local location
// resolved to UTC and /etc/localtime is absent; any other resolution —
// a zone Go loaded from /etc/localtime, one named by $TZ, or a UTC set
// on purpose — is determined and returned as-is.
func (l TzLoader) Load() (loc *time.Location, fallbackUTC bool) {
	local := l.Local()
	if local.String() == time.UTC.String() && !l.LocaltimeExists() {
		return time.UTC, true
	}
	return local, false
}

// localtimePath is the OS timezone file R-07's undetermined-zone test
// probes: its absence, with Go's time.Local already fallen back to
// UTC, marks the owner's zone as undetermined.
const localtimePath = "/etc/localtime"

// NewSystemTzLoader returns the loader the hub runs with: the location
// Go resolved from the OS, and /etc/localtime's presence.
func NewSystemTzLoader() TzLoader {
	return TzLoader{
		Local:           func() *time.Location { return time.Local },
		LocaltimeExists: func() bool { _, err := os.Stat(localtimePath); return err == nil },
	}
}

// windowZone is the zone the window's count counts in and whether that
// zone is a UTC fallback: the loader New defaults (delegationTz), with the
// system loader standing in for a dispatcher built without one — a
// hand-built test dispatcher — so a zero TzLoader can never panic here,
// the same guard windowClock gives the Clock. It carries R-07's answer
// whole — the zone Load resolved and the fallback flag — so
// countedElapsed can record the fallback in the window it evaluated
// (TZFallbackUTC); the delegation day key reads the zone alone
// (delegationZone, delegation_state.go) and drops the flag, its day key
// keeping no fallback of its own.
func (d *Dispatcher) windowZone() (*time.Location, bool) {
	tz := d.delegationTz
	if tz.Local == nil || tz.LocaltimeExists == nil {
		tz = NewSystemTzLoader()
	}
	return tz.Load()
}

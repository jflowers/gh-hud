// Executing case actions (#322): what a tap comes back with. Every
// attempt answers an ExecutionResult — a status a client can branch on,
// and text a person reads. GitHub call failures are sorted into the
// classes FR-017 maps (not found, permission denied, rate limited) and
// everything beyond that map lands as a generic error with a re-tap
// hint; the raw error, whatever body or token it carries, never reaches
// the result.

package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
)

// ExecutionStatus is how running one case action ended
// (data-model.md, ExecutionResult). The values are the wire spellings:
// ExecuteCaseAction answers ok, pending_undo, superseded or error;
// cancelled is CancelPendingAction's alone (FR-014).
type ExecutionStatus string

const (
	// ExecutionOK is the side effect committed — on tap for immediate
	// actions, at window expiry for undoable ones.
	ExecutionOK ExecutionStatus = "ok"
	// ExecutionPendingUndo is an undoable action's ~5s window open,
	// before its side effect commits (FR-010).
	ExecutionPendingUndo ExecutionStatus = "pending_undo"
	// ExecutionSuperseded is a liveness re-check refusing to run the
	// action: the case's facts changed since the decision (FR-015).
	ExecutionSuperseded ExecutionStatus = "superseded"
	// ExecutionCancelled is a cancel inside the undo window, which
	// CancelPendingAction returns.
	ExecutionCancelled ExecutionStatus = "cancelled"
	// ExecutionError is the attempt failing; Result carries the
	// sanitized human-readable reason (FR-017).
	ExecutionError ExecutionStatus = "error"
)

// ExecutionResult is the outcome of running one case action
// (data-model.md): a status a client can branch on, a result a person
// reads, and the case and action echoed for correlation.
type ExecutionResult struct {
	// Status says how the attempt ended.
	Status ExecutionStatus `json:"status"`
	// Result is the human-readable account of what happened, built
	// only from FR-017's allowlist — never raw GitHub bodies.
	Result string `json:"result"`
	// CaseID echoes the case the action ran on.
	CaseID string `json:"case_id"`
	// ActionIndex echoes which action of the decision ran; 0 is the
	// first, so it is never dropped for being zero.
	ActionIndex int `json:"action_index"`
}

// The sentinel errors ExecuteCaseAction returns for what its handler
// maps to gRPC codes (FR-015, FR-019); the api layer stays thin and
// decides nothing here.
var (
	// ErrUnknownCase is when no case answers the case_id.
	ErrUnknownCase = errors.New("unknown case")
	// ErrIndexOutOfRange is when action_index falls outside the live
	// decision's actions.
	ErrIndexOutOfRange = errors.New("action index out of range")
	// ErrSuperseded is when the decision is no longer live: the case's
	// facts changed since the supervisor looked (CaseFacts.equal).
	ErrSuperseded = errors.New("the case changed since the supervisor looked")
	// ErrInFlight is when the same case action is already executing or
	// waiting out its undo window: first tap wins (FR-019).
	ErrInFlight = errors.New("action already in flight")
	// ErrBadCaseID is when a case id misses the input bounds FR-006
	// fixes: empty, longer than maxCaseID characters, or carrying a
	// control character (a newline is one). Errors wrapping it carry
	// the sanitized echo of the id (AuditEcho) — never the raw bytes,
	// which have no business in a log line.
	ErrBadCaseID = errors.New("invalid case id")
)

// ErrNotWired is the honest refusal for an action kind whose backend
// has not landed (#322): Tier() sorts kinds by name alone, so a kind
// added later (FR-001) can reach execution — execImmediate's default
// arm is where it lands — before any backend answers for it, and it is
// told so rather than handed a pretend result. Both undoable kinds
// have their backends now — noop_push pushes (T026, execNoopPush),
// dispatch starts the agent mechanism (T027, execDispatch) — but the
// undoable default arm keeps the same honest shape for a kind that
// lands after them, answering inside its own ExecutionResult
// (execUndoable), where no caller is left to raise this to. The API
// shows it as Unimplemented.
var ErrNotWired = errors.New("action kind not wired up yet")

// The bounds a case id must meet, and how much of one an audit line may
// echo before they've been met (FR-006).
const (
	// maxCaseID is the longest case id the entry takes: room for
	// kind|repo|check and more, short enough that a payload can't flood
	// a line. Counted in characters, and checked before any existence
	// lookup.
	maxCaseID = 512
	// maxCaseIDEcho is how much of a case id an audit line carries
	// before the id has passed its bounds: enough to recognize a
	// payload, too little to flood.
	maxCaseIDEcho = 32
)

// ExecuteCaseAction runs one action of a case's live escalation decision
// (#322) — an owner tap through one of the hub's surfaces (FR-009). The
// guard floor, in the order a tap meets it:
//
//   - the case id's bounds (FR-006), as ErrBadCaseID — with the
//     sanitized echo, never the raw bytes;
//   - the case's existence among the open cases, as ErrUnknownCase;
//   - an escalation still attached, with actions to run, as
//     ErrSuperseded (the decision the tap assumed is gone);
//   - the action index's range, as ErrIndexOutOfRange;
//   - the case's facts still matching what the supervisor decided on
//     (CaseFacts.equal, FR-015), as ErrSuperseded;
//   - first tap wins on the (case, action) pair (FR-019), as
//     ErrInFlight.
//
// What survives goes to the action's tier (supervisor_action.go): the
// immediate kinds commit on tap (execImmediate below, their facts
// re-checked first, FR-015); the undoable ones open their ~5s window
// first (FR-010) — openPending below — and answer pending_undo, so
// nothing side-effecting runs while the window stands: the owner's
// regret (CancelPendingAction) is the way out, and at expiry the
// commit re-validates the decision and, still live, runs the deferred
// side effect (commitPending). The rejections are sentinels the API
// maps to gRPC codes (contracts/hub-api.md); a success answers an
// *ExecutionResult.
func (d *Dispatcher) ExecuteCaseAction(ctx context.Context, caseID string, actionIndex int) (*ExecutionResult, error) {
	if err := CheckCaseID(caseID); err != nil {
		return nil, err
	}
	c, ok := caseByID(d.Cases(), caseID)
	if !ok {
		return nil, ErrUnknownCase
	}
	if c.Decision == nil || c.Decision.Kind != DecideEscalate || len(c.Decision.Actions) == 0 {
		return nil, fmt.Errorf("%w: no escalation to act on", ErrSuperseded)
	}
	if actionIndex < 0 || actionIndex >= len(c.Decision.Actions) {
		return nil, fmt.Errorf("%w: %d isn't among the decision's %d actions", ErrIndexOutOfRange, actionIndex, len(c.Decision.Actions))
	}
	if !c.Decision.Facts.equal(c.CaseFacts) {
		return nil, ErrSuperseded
	}
	if k := c.Decision.Actions[actionIndex].Kind; k == CaseActionRelease || k == CaseActionWrapUp {
		return nil, ErrReleaseAction
	}
	key := execKey{caseID: caseID, action: actionIndex}
	if !d.claimExec(key) {
		// First tap wins (FR-019): the claim goes to the tap that ran
		// first — an undo window's outlives the call, held to its
		// expiry.
		return nil, ErrInFlight
	}
	act := c.Decision.Actions[actionIndex]
	if act.Tier() == TierUndoable {
		// An undoable kind never runs on its tap (FR-010): the tap
		// opens the undo window — the action copied out of the
		// decision at this moment, the ~5s timer armed to fire the
		// commit at expiry (openPending below) — and answers
		// pending_undo, the status that tells the owner the window
		// is theirs to close (FR-014). Nothing side-effecting has
		// run, and none does while the window stands. The claim the
		// tap took goes with it, held to the window's end and
		// released exactly once there, by whichever ends it — the
		// expiry commit (commitPending) or the cancel
		// (CancelPendingAction) — so a second tap of the pair
		// bounces with ErrInFlight as long as the window stands
		// (FR-019).
		d.openPending(caseID, actionIndex, act)
		return &ExecutionResult{
			Status:      ExecutionPendingUndo,
			Result:      pendingResultMessage(act),
			CaseID:      caseID,
			ActionIndex: actionIndex,
		}, nil
	}
	// The immediate kinds — rerun_workflow, rerun_check, post_comment,
	// reinspect — route below, with CaseFacts.equal re-checked inside
	// the held claim, immediately before the side effect commits
	// (FR-015). A commit-time refusal answers the superseded result,
	// not a guard sentinel. The deferred release is an immediate tap's
	// alone — one call, one claim — the undoable arm above having
	// carried its claim to the window (FR-019).
	defer d.releaseExec(key)
	return d.execImmediate(ctx, caseID, actionIndex, act)
}

// caseGitHub is the GitHub side of the immediate-tier case actions
// (#322): the typed calls a tap can end in, as one interface — the two
// whole effects (rerun_workflow, post_comment) plus the four primitive
// reads and writes rerun_check's scan walks, its orchestration living
// beside its caller (case_rerun.go: the #322 review moved the scan out
// of the gh client, where it had grown up inside the transport — the
// client owns the wire shape, dispatch owns the scoping policy).
// *gh.Client (gh/client.go) carries them for the hub, and a test
// injects a fake (T010; quickstart's scenario 3) so the routing runs
// without a live GitHub. Nothing here is ever interpolation fodder:
// each call is a typed API request (FR-002).
type caseGitHub interface {
	// RerunWorkflow re-runs one Actions run (rerun_workflow).
	RerunWorkflow(ctx context.Context, repo string, runID int64) error
	// PRHeadBranch answers pr's head branch — the branch whose failed
	// runs a rerun_check's scope may touch (case_rerun.go).
	PRHeadBranch(ctx context.Context, repo string, pr int64) (string, error)
	// FailedRunsByBranch reads one failed-run page — branch's own when
	// branch is named, the repo's unfiltered when it is empty, the
	// no-PR fallback's page — at most limit of them; the scan that
	// sets the limit and walks the pages is case_rerun.go's.
	FailedRunsByBranch(ctx context.Context, repo, branch string, limit int) ([]int64, error)
	// RunHasFailedJob says whether run holds a job named job that ended
	// in failure — the test the scan applies before re-running a run
	// (case_rerun.go).
	RunHasFailedJob(ctx context.Context, repo string, runID int64, job string) (bool, error)
	// RerunFailedJobs re-runs run's failed jobs — the rerun_check
	// scan's one side effect (case_rerun.go).
	RerunFailedJobs(ctx context.Context, repo string, runID int64) error
	// PostComment posts comment on the repo's pull request pr
	// (post_comment), the body an exec argument — never shell text
	// (FR-002).
	PostComment(ctx context.Context, repo string, pr int64, comment string) error
}

// caseNoopGitHub is the GitHub side of the undo tier's noop_push
// (#322, FR-007): the one call a window's expiry can end in — an empty
// commit pushed to a PR head branch over the Git Data API, the
// branch-moved refusal carried in it (gh.ErrBranchMoved). *gh.Client
// holds it for the hub, its runner the bot's composed one
// (NewWithRunner over identity.go's bot wrapper: the empty commit is
// the bot's to push, never the operator's), and a test injects a fake,
// the same contract caseGitHub gives the immediate tier (research.md's
// Decision 6).
type caseNoopGitHub interface {
	// NoopPush pushes an empty commit onto repo's branch and answers
	// the new commit's sha, or the refusal a branch moved beneath the
	// push; gh/client.go holds the compare-and-set underneath.
	NoopPush(ctx context.Context, repo, branch, message string) (string, error)
}

// execImmediate runs one immediate-tier action (#322, FR-007): the four
// kinds that commit on tap, each over its existing dispatch path. The
// caller holds the first-tap-wins claim (FR-019), so the liveness
// re-check and the side effect below are one critical section — a
// second tap of the same pair can't re-enter, and no other path runs
// for the case until the tap lands.
//
// The re-check comes first (FR-015): the guards above blessed the
// decision as the tap arrived, and it is re-read immediately before the
// side effect, because the case may have moved underneath the tap — a
// close, a lapse, a newer decision. A refusal answers the superseded
// result, not a guard sentinel: the tap was heard, and it reports why
// there was nothing left to run.
//
// GitHub failures answer ghErrorResult (FR-017): a distinct,
// human-readable class per mapped failure, the generic
// kind-plus-re-tap hint beyond them, and nothing else — the raw error,
// whatever body or token it carries, never reaches the result.
func (d *Dispatcher) execImmediate(ctx context.Context, caseID string, index int, act CaseAction) (*ExecutionResult, error) {
	if why := actionSuperseded(d.Cases(), caseID, index, act); why != "" {
		return &ExecutionResult{
			Status:      ExecutionSuperseded,
			Result:      fmt.Sprintf("%s on %s: %s — nothing ran", act.Kind, actionTarget(act), why),
			CaseID:      caseID,
			ActionIndex: index,
		}, nil
	}
	cg := d.caseGitHub
	if cg == nil {
		cg = ghClient()
	}
	var err error
	switch act.Kind {
	case CaseActionRerunWorkflow:
		err = cg.RerunWorkflow(ctx, act.Repo, act.RunID)
	case CaseActionRerunCheck:
		// The scan runs scoped to the case (#322's review) — the runs
		// the case's PRs own, never the repo's at large.
		live, _ := caseByID(d.Cases(), caseID) // actionSuperseded proved the case live
		err = rerunCheck(ctx, cg, act.Repo, act.JobName, rerunCheckScope(act, live))
	case CaseActionPostComment:
		if len(act.PRNumbers) == 0 {
			// Intake (Validate) requires the PR; a decision that skipped
			// it — a hand-edited decisions.json — answers a sanitized
			// error, never an out-of-bounds panic.
			return &ExecutionResult{
				Status:      ExecutionError,
				Result:      fmt.Sprintf("%s on %s needs a PR to comment on; the decision's action %d is malformed", act.Kind, actionTarget(act), index),
				CaseID:      caseID,
				ActionIndex: index,
			}, nil
		}
		// The body rides as an exec argument into the typed API call
		// (FR-002); whether any of its lines may lead with a /command
		// was settled when the decision carrying it was accepted
		// (Validate's allowlist).
		err = cg.PostComment(ctx, act.Repo, act.PRNumbers[0], act.Comment)
	case CaseActionReinspect:
		// The existing run-reinspection flow (finish.go), with the case
		// named for it; what reinspection re-reads, and when, is its own
		// behavior — out of scope here. That flow matches records by run
		// id ("machine|pane|started"), and a case id ("kind|repo|check")
		// is never one, so the tap's reachable outcome is a deterministic
		// miss. A stable miss is not a transport blip, and it cannot ride
		// ghErrorResult below: "run not found" carries no HTTP status, so
		// the classifier would sort it beyond the mapped classes and
		// answer the generic re-tap hint — advising a retry the miss
		// makes impossible. It is answered in the arm, with what actually
		// happened. Rerouting the arm to a case-appropriate reinspection
		// — re-reading the case's own PRs, the sentence okResultMessage
		// spells — is a deferred follow-up.
		if _, rerr := d.Reinspect(ctx, caseID); rerr != nil {
			//nolint:nilerr // the miss is the answer (FR-017): its sentence rides the result, never the error return
			return &ExecutionResult{
				Status:      ExecutionError,
				Result:      fmt.Sprintf("%s on %s found no finished run to re-inspect for this case", act.Kind, actionTarget(act)),
				CaseID:      caseID,
				ActionIndex: index,
			}, nil
		}
	default:
		// Tier() sends a kind it doesn't know here on purpose (nothing
		// is ever silently undoable), so a kind with no backend yet
		// answers ErrNotWired rather than pretending to have run.
		return nil, ErrNotWired
	}
	if err != nil {
		res := ghErrorResult(act, caseID, index, err)
		return &res, nil
	}
	return &ExecutionResult{
		Status:      ExecutionOK,
		Result:      okResultMessage(act),
		CaseID:      caseID,
		ActionIndex: index,
	}, nil
}

// actionSuperseded is the commit-time liveness re-check (FR-015): the
// decision the tap named, re-read from the live cases and measured
// against the action the tap holds. It answers "" when that decision is
// still the one to run — an escalation, its facts still matching the
// case (CaseFacts.equal), still offering this very action at this
// index — and the human-readable reason it isn't otherwise, so the
// caller suppresses the side effect without a sentinel.
func actionSuperseded(cases []Case, caseID string, index int, act CaseAction) string {
	c, ok := caseByID(cases, caseID)
	if !ok {
		return "the case closed"
	}
	if c.Decision == nil || c.Decision.Kind != DecideEscalate {
		return "the decision it answered is gone"
	}
	if !c.Decision.Facts.equal(c.CaseFacts) {
		return "the case changed since the supervisor looked"
	}
	if index >= len(c.Decision.Actions) || !sameCaseAction(c.Decision.Actions[index], act) {
		return "the decision's actions changed"
	}
	return ""
}

// sameCaseAction says whether two actions are the same executable step:
// every field equal, the PR list included. The re-check measures the
// live decision's action against the one the tap holds, so a decision
// swapped in while the facts held still is caught before its side
// effect runs.
func sameCaseAction(a, b CaseAction) bool {
	return a.Kind == b.Kind &&
		a.Label == b.Label &&
		a.Repo == b.Repo &&
		slices.Equal(a.PRNumbers, b.PRNumbers) &&
		a.RunID == b.RunID &&
		a.JobName == b.JobName &&
		a.Comment == b.Comment &&
		a.Branch == b.Branch &&
		a.Check == b.Check
}

// rerunCheckScope is the PR scope a rerun_check's failed-run scan runs
// over (#322's review: the repo-wide scan re-ran other PRs' same-named
// jobs): the action's own PRs when it names them — FR-016's scope, what
// the card showed before the tap — else the live case's PRs, the
// whole of what the case owns. Neither is the no-PR case (a failing
// check on the base branch): no scope is left to narrow to, and
// case_rerun.go's rerunCheck documents the repo-wide fallback it
// takes there.
func rerunCheckScope(act CaseAction, live Case) []int64 {
	if len(act.PRNumbers) > 0 {
		return act.PRNumbers
	}
	prs := make([]int64, 0, len(live.PRs))
	for _, pr := range live.PRs {
		prs = append(prs, int64(pr))
	}
	return prs
}

// okResultMessage is the success a finished action answers with: one
// human sentence per kind, built from FR-017's allowlist — the kind and
// the target identifiers — and nothing else. The comment's text, say,
// is never echoed back.
func okResultMessage(a CaseAction) string {
	switch a.Kind {
	case CaseActionRerunWorkflow:
		return fmt.Sprintf("Re-ran workflow %d on %s", a.RunID, a.Repo)
	case CaseActionRerunCheck:
		return fmt.Sprintf("Re-ran check %q on %s", a.JobName, a.Repo)
	case CaseActionPostComment:
		return fmt.Sprintf("Posted the comment on %s", actionTarget(a))
	case CaseActionReinspect:
		return fmt.Sprintf("Read %s's PRs again", a.Repo)
	}
	return fmt.Sprintf("%s on %s ran", a.Kind, actionTarget(a))
}

// pendingResultMessage is the answer an undoable action's tap opens
// its window with (FR-010): what was tapped and where, spelled from
// FR-017's allowlist; when it runs — the ~5s window undoWindow fixes;
// and the regret the window exists for, in words no one surface owns
// (the Android toast names its button, the TUI its status line, MCP
// its hud_cancel_action — the hub's sentence names only the window and
// leaves each surface its own affordance). Nothing has run when it is
// answered: pending_undo is the window's status alone (FR-014), and
// nothing runs until its timer lands.
func pendingResultMessage(a CaseAction) string {
	return fmt.Sprintf("%s on %s runs when its ~5 s undo window closes — cancel it in time", a.Kind, actionTarget(a))
}

// CheckCaseID validates a case id against the bounds FR-006 fixes —
// non-empty, at most maxCaseID characters, no control characters, a
// newline being one — and returns ErrBadCaseID, wrapped with the cause
// and the sanitized echo, the moment it doesn't. It runs before any
// existence lookup, so the guards after it never see what escapes can
// hide; the MCP case-action tools run the same check at their edge
// (contracts/mcp-tools.md), so a malformed ask is refused there before
// it becomes a hub call, with the bounds living in this one place.
func CheckCaseID(caseID string) error {
	var why string
	switch {
	case caseID == "":
		why = "it's empty"
	case utf8.RuneCountInString(caseID) > maxCaseID:
		why = fmt.Sprintf("it's %d characters long; the bound is %d", utf8.RuneCountInString(caseID), maxCaseID)
	case strings.ContainsFunc(caseID, unicode.IsControl):
		why = "it has control characters in it"
	default:
		return nil
	}
	return fmt.Errorf("%w: %s (id: %s)", ErrBadCaseID, why, AuditEcho(caseID))
}

// AuditEcho is the form of a case id an audit line carries while the id
// still owes its bounds (FR-006): Quote folds control characters —
// newlines included — into escapes, so nothing can smuggle a line break
// or stranger bytes through a log, and the cut keeps a rejected payload
// from flooding. It answers the quoted, cut form; the raw bytes never
// appear.
func AuditEcho(caseID string) string {
	q := strconv.Quote(caseID)
	runes := []rune(q)
	if len(runes) <= maxCaseIDEcho {
		return q
	}
	return string(runes[:maxCaseIDEcho-1]) + "…"
}

// caseByID finds the open case with that id among the cases the last
// refresh left (Dispatcher.Cases, supervisor.go) — the truth an
// execution is validated against, its live decision attached when there
// is one.
func caseByID(cases []Case, id string) (Case, bool) {
	for _, c := range cases {
		if c.ID == id {
			return c, true
		}
	}
	return Case{}, false
}

// execKey names one executable: the case and the action's index in its
// decision. Case ids carry the very separator a joined-string key would
// need ('|' is part of the kind|repo|check shape), so the key is a
// struct: two ids can never splice into a third pair nobody tapped.
type execKey struct {
	caseID string
	action int
}

// claimExec takes the exclusive claim on one case action — first tap
// wins (FR-019) — reporting false when a tap or an undo window already
// holds it. The map grows lazily: nothing is paid until a first tap.
func (d *Dispatcher) claimExec(key execKey) bool {
	d.execMu.Lock()
	defer d.execMu.Unlock()
	if d.execBusy == nil {
		d.execBusy = map[execKey]bool{}
	}
	if d.execBusy[key] {
		return false
	}
	d.execBusy[key] = true
	return true
}

// releaseExec returns the claim claimExec took. A landing immediate tap
// holds its claim for one call; an undo window's outlives the tap, held
// to the window's end (FR-019) — and it is released exactly once, by
// whoever ends the window: the expiry commit (commitPending) or the
// cancel (CancelPendingAction), and no one else.
func (d *Dispatcher) releaseExec(key execKey) {
	d.execMu.Lock()
	defer d.execMu.Unlock()
	delete(d.execBusy, key)
}

// The undo window (#322): an undoable action — a no-op push, a task
// dispatch, the kinds TierUndoable names (supervisor_action.go) — does
// not run on tap. Its tap opens a PendingAction instead: the action
// copied out of its decision, an expiry at created + undoWindow, and a
// timer that fires the commit there (FR-010, data-model.md). The owner
// has the window to regret the tap: CancelPendingAction (below, the
// cancel the api layer's T025 handler answers) stops the timer inside
// it, and expiry re-validates the decision before anything runs — the
// re-validation and the transition to executing under the pending
// lock, where a cancel racing the expiry either wins the whole window
// or finds it closed; the deferred side effect runs after the lock —
// the pending lock waits on no backend's I/O — with the noop push
// re-reading the live decision at push time (execNoopPush), so
// commit-time drift is caught there. The window is Hub-side memory
// alone: never serialized, lost on a crash — acceptable, since the
// side effect it held never committed and the owner can tap again.

// undoWindow is how long an undoable action waits before its side
// effect commits — the "approximately five seconds" FR-010 fixes and
// data-model.md spells "created + 5s" — the interval the owner has to
// cancel a tap the case didn't need.
const undoWindow = 5 * time.Second

// pendingCommitTimeout bounds the deferred commit itself: a context
// cut fresh at expiry, because the tap whose request opened the window
// is long gone by then. FR-017 lets no undo-window timer hang — the
// backends the commit routes to (execNoopPush's push, T027's dispatch
// when it lands) answer to this bound, so the window always completes,
// with a result.
const pendingCommitTimeout = 2 * time.Minute

// PendingAction is one open undo window (#322, data-model.md): the
// transient state an undoable action waits out its undoWindow in. It
// lives only in Dispatcher.pending — keyed by its case and index,
// never in a file — and outlives the tap that opened it by design:
// cancellation and expiry are the roads off it, and neither owes the
// tap a ride.
type PendingAction struct {
	// CaseID is the case whose decision the action came from.
	CaseID string
	// ActionIndex is which action of that decision this window holds.
	ActionIndex int
	// Action is the action, copied from the decision when the window
	// opened — the copy matters: a decision replaced while the window
	// waits leaves the window holding exactly what the owner tapped,
	// for better or worse, and the expiry commit measures it against
	// the live one.
	Action CaseAction
	// ExpiresAt is when the window closes: created + undoWindow.
	ExpiresAt time.Time
	// Timer fires the commit at expiry (commitPending) — unless Cancel
	// stops it first.
	Timer *time.Timer
}

// Cancel stops the pending action's timer (data-model.md: the timer
// fires the commit "unless Cancel() stops it"). It is the mechanism of
// a cancellation, not its bookkeeping: who wins a cancel racing the
// expiry is decided by who removes the window from Dispatcher.pending
// under the pending lock. So a cancel that loses may stop a timer that
// already fired — harmlessly, because the commit then finds no window
// left to run — and a cancel that wins stops a timer that would never
// have found one.
func (p *PendingAction) Cancel() {
	if p.Timer != nil {
		p.Timer.Stop()
	}
}

// openPending opens the undo window for one undoable action (#322):
// the state entered with ExpiresAt at created + undoWindow and the
// timer armed to fire the commit when it lands, keyed in
// Dispatcher.pending by the case and index the pair names (FR-010).
// The caller — an undoable tap or a test — holds the
// pair's execution claim (FR-019) and hands it to the window here:
// from this point the window holds it, to its expiry or its cancel,
// and the claim's release moves to whichever of the two ends it. A
// second window on the same pair is unreachable while the claim rules
// the pair, so no live window can be orphaned — and a stale window's
// timer, if one ever raced in anyway, commits nothing: commitPending
// runs only for the window it finds under its key.
func (d *Dispatcher) openPending(caseID string, index int, act CaseAction) *PendingAction {
	p := &PendingAction{
		CaseID:      caseID,
		ActionIndex: index,
		Action:      act,
		ExpiresAt:   time.Now().Add(undoWindow),
	}
	key := execKey{caseID: caseID, action: index}
	d.pendingMu.Lock()
	if d.pending == nil {
		d.pending = map[execKey]*PendingAction{}
	}
	if d.pendingDone == nil {
		d.pendingDone = map[execKey]ExecutionResult{}
	}
	// The last window on this pair landed before the claim freed for
	// this one; its record retires with the new window's opening, so
	// pendingDone always speaks for the latest window the pair ran.
	delete(d.pendingDone, key)
	// The window is visible before its timer is armed — a commit can
	// only fire for a window the pending map vouches for — and the
	// whole arm is one critical section, so a cancel sees Timer set
	// the moment it can see the window at all.
	d.pending[key] = p
	p.Timer = time.AfterFunc(undoWindow, func() { d.commitPending(p) })
	d.pendingMu.Unlock()
	return p
}

// CancelPendingAction stops one open undo window (#322, FR-010): the
// cancellation an owner's second thoughts take, answering the status
// CancelPendingAction's alone returns (FR-014's ExecutionCancelled).
// A window found open leaves with its side effect unrun: the timer
// stopped (Cancel), the window out of Dispatcher.pending, the claim it
// held released — the window's end of the pair, exactly once (FR-019).
// A window not found is answered inside the result rather than raised,
// with what the state can say: the window had already closed — its
// expiry won the race, and pendingDone holds how it landed — or no
// window was ever open on that pair. The case id meets the same input
// bounds an execution's does (FR-006), before anything is looked up.
func (d *Dispatcher) CancelPendingAction(caseID string, actionIndex int) (*ExecutionResult, error) {
	if err := CheckCaseID(caseID); err != nil {
		return nil, err
	}
	key := execKey{caseID: caseID, action: actionIndex}
	// One removal, one release: whoever takes the window out of
	// pending — a cancel here, the commit at expiry — releases the
	// claim. A cancel that finds nothing releases nothing: the pair
	// was never its window to end.
	d.pendingMu.Lock()
	p, open := d.pending[key]
	var res ExecutionResult
	if open {
		delete(d.pending, key)
		p.Cancel()
		res = ExecutionResult{
			Status:      ExecutionCancelled,
			Result:      fmt.Sprintf("Cancelled %s on %s — nothing ran", p.Action.Kind, actionTarget(p.Action)),
			CaseID:      caseID,
			ActionIndex: actionIndex,
		}
	} else if _, landed := d.pendingDone[key]; landed {
		res = ExecutionResult{
			Status:      ExecutionError,
			Result:      "Nothing to cancel: that action's undo window had already closed",
			CaseID:      caseID,
			ActionIndex: actionIndex,
		}
	} else {
		res = ExecutionResult{
			Status:      ExecutionError,
			Result:      "Nothing to cancel: no undo window is open for that case action",
			CaseID:      caseID,
			ActionIndex: actionIndex,
		}
	}
	d.pendingMu.Unlock()
	if open {
		d.releaseExec(key)
	}
	return &res, nil
}

// commitPending is what a window's timer fires (#322, FR-010): the end
// of the undo window, where the deferred side effect is either run or
// suppressed — the state machine data-model.md draws:
//
//	pending_undo ──(cancel within ~5s)──▶ cancelled
//	pending_undo ──(timer fires)──▶ re-validate liveness
//	  ├─ still live → executing ──▶ ok | error
//	  └─ superseded → suppressed (status "superseded")
//
// The window is taken out of pending and FR-010 re-validated under
// the pending lock, and the deferred side effect runs outside it: the
// lock covers the map move and the liveness measure alone, never the
// backends' I/O — one window committing holds up no other's cancel,
// tap, or expiry. A cancel racing the expiry either wins the whole
// window — the entry was still here to take under the lock — or
// finds it closed; once the window leaves pending, no cancel
// interacts with the side effect, whose commit-time drift is the
// backend's to catch (execNoopPush re-reads trainSnapshot() and
// re-validates liveness at push time). The pendingDone record is
// written under the lock after the side effect lands, so a late
// cancel sees the closed answer. In order:
//
//   - the window still pending: the entry under its key is still this
//     one. A cancel that took it first leaves nothing to run, and the
//     cancel — the remover — releases the claim: releases happen
//     exactly once, by whoever ends the window.
//   - FR-010's re-validation, the live decision re-read and measured
//     the way any commit-time liveness is (actionSuperseded:
//     CaseFacts.equal and the very action still at its index,
//     FR-015's measure carried to the undo tier). A failure suppresses
//     the side effect and records the superseded outcome with its
//     reason — the record FR-010 owes. The branch half of a
//     noop_push's re-validation — the target branch still the live PR
//     head — runs with the backend that pushes (execNoopPush, outside
//     the lock), where the live PRs' head branches are known.
//   - still live: executing — the lock released, the pair's claim
//     (FR-019) held on through, so a fresh tap of the pair keeps
//     answering ErrInFlight until the window lands. The deferred side
//     effect (execUndoable) answers everything inside the result it
//     returns, over a context cut fresh and bounded — the tap's
//     request is gone, and FR-017 lets no undo-window timer hang —
//     and whatever it lands as is recorded with it, for the pending
//     record and the audit it feeds.
func (d *Dispatcher) commitPending(p *PendingAction) {
	key := execKey{caseID: p.CaseID, action: p.ActionIndex}
	d.pendingMu.Lock()
	if cur, open := d.pending[key]; !open || cur != p {
		// The window left before its timer landed — a cancel took it,
		// and the cancel released the claim the window held.
		d.pendingMu.Unlock()
		return
	}
	// pending_undo → executing: the window leaves the pending map the
	// moment its timer lands, so a cancel racing the expiry either
	// wins the whole window — the entry was still here to take — or
	// finds it closed; there is no cancelling a side effect in flight.
	delete(d.pending, key)
	if why := actionSuperseded(d.Cases(), p.CaseID, p.ActionIndex, p.Action); why != "" {
		d.pendingDone[key] = ExecutionResult{
			Status:      ExecutionSuperseded,
			Result:      fmt.Sprintf("%s on %s: %s — nothing ran", p.Action.Kind, actionTarget(p.Action), why),
			CaseID:      p.CaseID,
			ActionIndex: p.ActionIndex,
		}
		d.pendingMu.Unlock()
		d.releaseExec(key)
		return
	}
	// The critical section ends before the side effect: holding the
	// lock across the backends' I/O would stack every other window's
	// cancel, tap, and expiry behind one push, while buying no
	// supersession protection — execNoopPush re-validates liveness at
	// push time. The claim (FR-019) stays held through the run, so a
	// fresh tap of the pair still answers ErrInFlight.
	d.pendingMu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), pendingCommitTimeout)
	res := d.execUndoable(ctx, p.CaseID, p.ActionIndex, p.Action)
	cancel()
	// The record lands under the lock after the side effect does: a
	// cancel that raced the run saw the window gone and its landing
	// not yet written, and answered the never-open truth; the record
	// stands from here until the next window's opening retires it.
	d.pendingMu.Lock()
	d.pendingDone[key] = *res
	d.pendingMu.Unlock()
	d.releaseExec(key)
}

// execUndoable is the deferred side effect a window commits at expiry
// (#322, FR-007): noop_push pushes the empty commit onto its branch —
// resolved against the case the commit reads and drift-checked there
// (execNoopPush below, T026) — and dispatch starts the case's task on
// the existing agent mechanism (T027). It runs after commitPending's
// critical section, over the bounded ctx it cut — the pending lock
// is held across none of its I/O. No caller is left by expiry — the
// window's tap is long gone — so everything it meets is answered
// inside the result it returns, synchronous errors included (FR-017:
// the window completes with an error result, never a hang, never an
// error raised to a caller nobody left to catch it).
func (d *Dispatcher) execUndoable(ctx context.Context, caseID string, index int, act CaseAction) *ExecutionResult {
	switch act.Kind {
	case CaseActionNoopPush:
		// ctx is the bounded one commitPending cut (pendingCommitTimeout),
		// and the push answers to it: the window lands within it, with a
		// result, whatever GitHub says (FR-017).
		return d.execNoopPush(ctx, caseID, index, act)
	case CaseActionDispatch:
		// ctx is the bounded one commitPending cut (pendingCommitTimeout),
		// and the start answers to it: machines tried in candidate order,
		// each bounded itself, the window lands within it, with a result,
		// whatever the fleet says (FR-017).
		return d.execDispatch(ctx, caseID, index, act)
	default:
		// Unreachable while Tier() routes the undoable kinds alone;
		// kept honest anyway — a window built around anything else
		// closes without running a thing.
		return &ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s: %s — nothing ran", act.Kind, actionTarget(act), "not an undoable kind"),
			CaseID:      caseID,
			ActionIndex: index,
		}
	}
}

// noopCommitMessage is the message every empty commit carries (#322):
// the intent, so the PR's history says why (the bot account that pushes
// it says who; the tool's own name never goes up, nameguard) — and nothing variable rides in it, so the commit a bot
// pushes spells itself the same way every time (FR-017's allowlist,
// carried one level down into the thing it pushes).
const noopCommitMessage = "chore: re-run checks (empty commit)"

// execNoopPush is the noop_push a window's expiry commits (#322,
// FR-007): the target resolved against the case the commit reads, then
// pushed through the bot's seam. The resolution is FR-010's branch
// half — the target proved still the live PR head it was decided as,
// the arbitrary-ref guard FR-007 demands — and it reads the PRs' head
// branches from the one train snapshot it takes, heads a CaseFacts
// can't carry (numbers and base alone); the decision's liveness is
// re-measured against that same snapshot too (the same measure
// commitPending ran, one read fresher at most — a refresh landing
// between the two can only refuse more, never less). Everything it
// meets is answered inside the result (FR-017): superseded when the
// branch isn't the case's to push, the mapped classes and the push's
// two own refusals when GitHub says no, ok with the branch it pushed.
func (d *Dispatcher) execNoopPush(ctx context.Context, caseID string, index int, act CaseAction) *ExecutionResult {
	tp := d.trainSnapshot()
	if why := actionSuperseded(tp.openCases(), caseID, index, act); why != "" {
		return &ExecutionResult{
			Status:      ExecutionSuperseded,
			Result:      fmt.Sprintf("%s on %s: %s — nothing ran", act.Kind, actionTarget(act), why),
			CaseID:      caseID,
			ActionIndex: index,
		}
	}
	live, _ := caseByID(tp.openCases(), caseID) // actionSuperseded proved the case live
	branch, why, malformed := noopPushBranch(act, live, tp)
	if malformed {
		return &ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s needs a branch, or exactly one PR to take it from; the decision's action %d is malformed", act.Kind, actionTarget(act), index),
			CaseID:      caseID,
			ActionIndex: index,
		}
	}
	if why != "" {
		return &ExecutionResult{
			Status:      ExecutionSuperseded,
			Result:      fmt.Sprintf("%s on %s: %s — nothing ran", act.Kind, actionTarget(act), why),
			CaseID:      caseID,
			ActionIndex: index,
		}
	}
	ng := d.caseNoopGitHub
	if ng == nil {
		// The bot's composed gh (identity.go): the empty commit lands on
		// someone's PR, and FR-007 routes it through the bot token —
		// never the operator's account (the immediate tier's client).
		ng = gh.NewWithRunner(botGHRun)
	}
	_, err := ng.NoopPush(ctx, act.Repo, branch, noopCommitMessage)
	if err != nil {
		res := noopPushErrorResult(act, branch, caseID, index, err)
		return &res
	}
	return &ExecutionResult{
		Status:      ExecutionOK,
		Result:      fmt.Sprintf("Pushed the empty commit onto %s:%s", act.Repo, branch),
		CaseID:      caseID,
		ActionIndex: index,
	}
}

// noopPushBranch resolves a noop_push's target branch (FR-007) from
// the case and the train it is handed: the branch the action names, or
// the sole PR's head branch when it names none — Validate's shape —
// proved a live PR head among the case's live PRs in the action's
// repo, the scope the intake couldn't see (validateScope: CaseFacts
// carries numbers, not heads). It answers the branch to push to; or,
// when the branch isn't the case's to push, a "" branch with the
// human-readable why for the superseded record — the same shape
// actionSuperseded gives the decision's liveness. An action no branch
// can be taken from (no branch, not the lone PR Validate requires)
// answers malformed: it never passed the inbox, so a live decision
// carrying it came by hand, and the caller says so rather than
// pretending a case closed.
func noopPushBranch(act CaseAction, live Case, tp *trainPlan) (branch, why string, malformed bool) {
	// The shape Validate guarantees at the inbox (validateKindParams):
	// a branch named, or exactly one PR to take it from.
	if act.Branch == "" && len(act.PRNumbers) != 1 {
		return "", "", true
	}
	if tp == nil {
		return "", "the case closed", false
	}
	// The case's live PRs' head branches, out of the train's own items
	// for the action's repo — the heads the case's facts can't carry.
	livePRs := map[int]bool{}
	for _, pr := range live.PRs {
		livePRs[pr] = true
	}
	heads := map[string]bool{}
	headOfPR := map[int64]string{}
	for _, it := range tp.order[act.Repo] {
		if it.HeadBranch == "" || !livePRs[it.Num] {
			continue
		}
		heads[it.HeadBranch] = true
		headOfPR[int64(it.Num)] = it.HeadBranch
	}
	const notALiveHead = "the target branch is no longer a live PR head in the case"
	if act.Branch != "" {
		if !heads[act.Branch] {
			return "", notALiveHead, false
		}
		return act.Branch, "", false
	}
	// The lone PR's head branch, taken live (FR-007's inference).
	b, ok := headOfPR[act.PRNumbers[0]]
	if !ok || b == "" {
		return "", notALiveHead, false
	}
	return b, "", false
}

// noopPushErrorResult turns a failed push into the window's error
// result (FR-017): the two failures the push itself can name answer
// their own sentences — the branch moved beneath it (gh.ErrBranchMoved,
// #322's branch-moved detection: detected, not retried in place, the
// hint honest — a re-tap reads the new head and pushes onto it) and
// the bot's token missing (a re-tap can't fix that, so it never gets
// the retry hint) — and everything else rides the same class sorting
// the immediate tier takes (ghErrorResult). The resolved branch is the
// target spelled, the thing that actually moved; the error's own bytes
// never reach the text.
func noopPushErrorResult(act CaseAction, branch, caseID string, index int, err error) ExecutionResult {
	target := fmt.Sprintf("%s:%s", act.Repo, branch)
	switch {
	case errors.Is(err, gh.ErrBranchMoved):
		return ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s: the branch moved beneath the push — the empty commit didn't land; tap it again to push onto the new head", act.Kind, target),
			CaseID:      caseID,
			ActionIndex: index,
		}
	case errors.Is(err, errBotToken):
		return ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s: the bot's token %s is missing or empty on the hub machine — the empty commit didn't land", act.Kind, target, botTokenVar),
			CaseID:      caseID,
			ActionIndex: index,
		}
	}
	return ghErrorResult(act, caseID, index, err)
}

// execDispatch is the dispatch a window's expiry commits (#322, FR-007,
// T027): the ci agent started on the action's first PR through the
// existing agent mechanism — its placement ranking, candidate fallback
// and refusal reporting whole, nothing new beside them (research.md's
// Decision 6). The task is fixed: the case's subject is its failing
// checks, so ci is the agent a dispatch action starts — the same task
// the supervisor pairs with its own next moves (StageNext,
// supervisor.go) — and the action's wire carries no task field to
// vary (data-model.md). The PR is the action's first, the one Validate
// demands the kind carry; the rest spell the case's scope, not more
// starts. The item handed on is the live one off the train — labels
// and head branch included, the things the mechanism reads (the
// human-gate rule, checkout matching) that an action can't carry —
// and a train fresher than the one the commit's liveness gate read can
// only refuse more, never less: a PR the fresh train no longer holds
// is superseded, the branch half's stance carried to this tier
// (execNoopPush). The start runs by hand (caseDispatchStart below):
// the tap is the owner's hand, so it neither arms nor trips the auto
// passes' backoff — the by-hand flag is the rate-limit posture
// Decision 6 keeps — and no rounds gate a hand. Whatever the attempt
// meets is answered inside the result it returns (FR-017,
// dispatchErrorResult below): the spec's edge case — a dispatch
// target unavailable or rate-limited — is those error classes.
func (d *Dispatcher) execDispatch(ctx context.Context, caseID string, index int, act CaseAction) *ExecutionResult {
	if len(act.PRNumbers) == 0 {
		// Intake (Validate) demands the PR; a decision that skipped it —
		// a hand-edited decisions.json — answers a sanitized error
		// inside the result, never an out-of-bounds panic (the
		// post_comment arm's guard, the same shape here).
		return &ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s needs a PR to start an agent on; the decision's action %d is malformed", act.Kind, actionTarget(act), index),
			CaseID:      caseID,
			ActionIndex: index,
		}
	}
	// The live item out of the train, not a bare ref built from the
	// action: decision liveness (actionSuperseded, commitPending) put
	// this PR among the live case's a moment ago, and the train holds
	// the whole of it for the mechanism to read.
	tp := d.trainSnapshot()
	num := int(act.PRNumbers[0])
	var it model.Item
	found := false
	for _, pr := range tp.order[act.Repo] {
		if pr.Kind == model.KindPR && pr.Num == num {
			it, found = pr, true
			break
		}
	}
	if !found {
		// The race the fresher read catches: the PR left the train
		// since the gate — nothing starts on a guess.
		return &ExecutionResult{
			Status:      ExecutionSuperseded,
			Result:      fmt.Sprintf("%s on %s: %s — nothing ran", act.Kind, actionTarget(act), "the PR to start an agent on is no longer live"),
			CaseID:      caseID,
			ActionIndex: index,
		}
	}
	start := d.caseDispatch
	if start == nil {
		start = d.caseDispatchStart
	}
	// The record the mechanism kept — machine, checkout, log — is the
	// agents view's to show, not the result's: the sentence below keeps
	// FR-017's allowlist, the action's own identifiers alone.
	_, err := start(ctx, TaskCI, it)
	if err != nil {
		res := dispatchErrorResult(act, caseID, index, err)
		return &res
	}
	return &ExecutionResult{
		Status:      ExecutionOK,
		Result:      fmt.Sprintf("Started the %s agent on %s", TaskCI, actionTarget(act)),
		CaseID:      caseID,
		ActionIndex: index,
	}
}

// caseDispatchStart is the dispatch backend a nil caseDispatch seam
// falls back to: the existing agent dispatch, the mechanism's own entry
// (Dispatch, dispatch.go), run by hand — auto=false — because a
// case-action tap is the owner's hand, one tap wide. That one flag is
// the rate-limit handling Decision 6 assigns this route: a hand start
// can't trip the auto passes' backoff (it was no auto failure) and
// isn't gated by it — backoff arms the queue's starts, never a hand's,
// the same by-hand path the `a` keypress takes.
func (d *Dispatcher) caseDispatchStart(ctx context.Context, task Task, it model.Item) (Record, error) {
	return d.Dispatch(ctx, task, it, false)
}

// dispatchErrorResult turns a failed start into the window's error
// result (FR-017), sorted by the failure's plane the way the noop tier
// sorts its push (noopPushErrorResult). The two a start can name that
// a re-tap can't fix — the bot's token missing, the ci task carrying
// no command on this hub — answer their own sentences with no retry
// hint, the honest shape; the mapped GitHub classes ride the uniform
// sentences every backend shares (ghErrorResult — Decision 6: a
// GitHub 429 some candidate met in its refusal reads as the rate
// limit it is); the mechanism's own two refusals — no placement to
// take the task, every candidate refusing it — answer the unavailable
// sentences the spec's edge case asks after (#322: a dispatch target
// unavailable or rate-limited); and past all of it the generic re-tap
// hint, the failure plane named as the machine's, not GitHub's. None
// of the refusal's own bytes reach a sentence: the machine names and
// reasons stay under their sentinels (errNoTarget, errNoTaker,
// dispatch.go), the allowlist keeps the text — the tested leak never
// lands anywhere.
func dispatchErrorResult(act CaseAction, caseID string, index int, err error) ExecutionResult {
	target := actionTarget(act)
	var nc *noCommandError
	switch {
	case errors.Is(err, errBotToken):
		return ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s: the bot's token %s is missing or empty on the hub machine — the agent didn't start", act.Kind, target, botTokenVar),
			CaseID:      caseID,
			ActionIndex: index,
		}
	case errors.As(err, &nc):
		return ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s: the %s task has no command configured on this hub — the agent didn't start", act.Kind, target, TaskCI),
			CaseID:      caseID,
			ActionIndex: index,
		}
	case classifyGHError(err) != ghUnmapped:
		return ghErrorResult(act, caseID, index, err)
	case errors.Is(err, errNoTarget):
		return ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s: no machine can take it right now — tap it again once one can", act.Kind, target),
			CaseID:      caseID,
			ActionIndex: index,
		}
	case errors.Is(err, errNoTaker):
		return ExecutionResult{
			Status:      ExecutionError,
			Result:      fmt.Sprintf("%s on %s: every machine that could take it was busy or unreachable — tap it again to retry", act.Kind, target),
			CaseID:      caseID,
			ActionIndex: index,
		}
	}
	return ExecutionResult{
		Status:      ExecutionError,
		Result:      fmt.Sprintf("%s on %s didn't get through to a machine — tap it again to retry", act.Kind, target),
		CaseID:      caseID,
		ActionIndex: index,
	}
}

// ghStatusInError picks the HTTP status out of a GitHub error as gh
// prints it — "HTTP 404: Not Found (…)" today, the older "(HTTP 404)"
// too.
var ghStatusInError = regexp.MustCompile(`\bHTTPS? (\d{3})\b`)

// ghClass is which of FR-017's mapped GitHub failures an error is.
// Anything beyond the mapped set — 5xx responses, network timeouts,
// malformed bodies, and GraphQL's code-less errors — is ghUnmapped and
// gets the generic retry hint rather than a class it didn't earn.
type ghClass int

const (
	ghUnmapped    ghClass = iota
	ghNotFound            // 404: the target is gone
	ghDenied              // 403: the token can't do this
	ghRateLimited         // 429: try again later
)

// classifyGHError sorts a failed GitHub call into FR-017's classes.
// Only an embedded HTTP status decides the class: no status (a timeout
// kill, an unparseable body, GitHub's GraphQL errors, which carry plain
// text) leaves it unmapped by design, so look-alike prose in an error —
// a URL, a PR number — can never mint itself into a mapped class.
func classifyGHError(err error) ghClass {
	if err == nil {
		return ghUnmapped
	}
	m := ghStatusInError.FindStringSubmatch(err.Error())
	if m == nil {
		return ghUnmapped
	}
	code, _ := strconv.Atoi(m[1])
	switch code {
	case 404:
		return ghNotFound
	case 403:
		return ghDenied
	case 429:
		return ghRateLimited
	}
	return ghUnmapped
}

// actionTarget is the action's target, spelled for a person out of the
// identifiers FR-017 allows in a result: repo, PR numbers, run, check,
// branch. The same shapes are the audit entry's target
// (data-model.md, AuditEntry).
func actionTarget(a CaseAction) string {
	switch a.Kind {
	case CaseActionRerunWorkflow:
		return fmt.Sprintf("%s run %d", a.Repo, a.RunID)
	case CaseActionRerunCheck:
		return fmt.Sprintf("%s check %q", a.Repo, a.JobName)
	case CaseActionNoopPush:
		if a.Branch != "" {
			return fmt.Sprintf("%s:%s", a.Repo, a.Branch)
		}
	}
	if len(a.PRNumbers) == 0 {
		return a.Repo
	}
	refs := make([]string, len(a.PRNumbers))
	for i, n := range a.PRNumbers {
		refs[i] = fmt.Sprintf("%s#%d", a.Repo, n)
	}
	return strings.Join(refs, ", ")
}

// ghErrorResult turns a failed GitHub call into the action's sanitized
// error result (FR-017): distinct, human-readable text per mapped class,
// and the generic kind-plus-re-tap hint for everything beyond the
// mapped set. The text is built only from the action's kind, its target
// identifiers and the mapped class — the error itself never reaches it,
// so credentials and raw response bodies cannot leak through.
func ghErrorResult(a CaseAction, caseID string, index int, err error) ExecutionResult {
	res := ExecutionResult{Status: ExecutionError, CaseID: caseID, ActionIndex: index}
	target := actionTarget(a)
	switch classifyGHError(err) {
	case ghNotFound:
		res.Result = fmt.Sprintf("%s on %s: GitHub says not found — the target may have been deleted", a.Kind, target)
	case ghDenied:
		res.Result = fmt.Sprintf("%s on %s: GitHub denied permission — the token may lack a needed permission", a.Kind, target)
	case ghRateLimited:
		res.Result = fmt.Sprintf("%s on %s: rate limited — try again in a little while", a.Kind, target)
	default:
		res.Result = fmt.Sprintf("%s on %s didn't get through to GitHub — tap it again to retry", a.Kind, target)
	}
	return res
}

// ---------------------------------------------------------------------------
// the gh commands a supervisor run may claim

// A supervisor works GitHub through one tool: the read-only gh set
// hud-supervisor.md's permission block spells
// (add-claude-code-as-a-supervisor-backend, FR-003). The opencode harness
// enforces the set at exec time with loose prefix patterns, and a shell
// wrapper was rejected (design D4): the agent can still spell a command
// the wrapper would refuse — a pipe onto a read-only command, gh pr
// merge, a flag like --hostname that would send the run's token to a
// foreign host. So each harness validates what its run CLAIMED — the
// bash tool calls in the run log it already keeps — against the precise
// check here, and both run the same one (askAgent and askClaudeAgent,
// supervisor_run.go / supervisor_claude.go): the claim refusal rides the
// answer check's path, taking the one retry every refused answer gets.
// gh-hud never runs a claimed command; refusing the answer is the one
// thing it controls, and a decision still only ever holds or orders
// work (supervisor.go).

// ghReadFlags is what one read-only gh command takes beyond
// -R owner/repo: how many positional ids or branch names (the list
// commands take none), and its flags, each with the check its value must
// pass — nil for a flag that takes no value (FR-003). Every one only
// chooses what is read. --jq and --template never join them: both can
// print the environment, where the GitHub token is.
type ghReadFlags struct {
	selectors int
	flags     map[string]func(string) bool
}

// ghReadOnly is the read-only gh command set hud-supervisor.md's
// permission patterns allow — the set both harnesses validate claimed
// commands against (FR-003). The key is the subcommand after `gh`;
// anything not in the table is refused, whatever it spells: a write,
// delete or admin action, gh auth, any gh api call on any verb or
// endpoint — the allowlist is exactly these eight.
// TestGHReadOnlyMatchesAgentMD pins the keys and flags to the md, so the
// Go check and the agent md — which the opencode harness also enforces
// at exec time — cannot drift apart.
var ghReadOnly = map[string]ghReadFlags{
	"pr view":   {selectors: 1, flags: map[string]func(string) bool{"--comments": nil, "--json": validJSONFields}},
	"pr list":   {flags: map[string]func(string) bool{"--state": validListState, "--limit": validNumber, "--json": validJSONFields}},
	"pr checks": {selectors: 1},
	"pr diff":   {selectors: 1, flags: map[string]func(string) bool{"--name-only": nil}},
	"run view": {selectors: 1, flags: map[string]func(string) bool{
		"--job": validNumber, "--log": nil, "--log-failed": nil, "--json": validJSONFields}},
	"run list": {flags: map[string]func(string) bool{
		"--branch": validSelector, "--workflow": validSelector, "--limit": validNumber, "--json": validJSONFields}},
	"issue view": {selectors: 1, flags: map[string]func(string) bool{"--comments": nil, "--json": validJSONFields}},
	"issue list": {flags: map[string]func(string) bool{"--state": validListState, "--limit": validNumber, "--json": validJSONFields}},
}

// claimJSONFields is a --json value: gh's field names, comma-separated.
var claimJSONFields = regexp.MustCompile(`^[A-Za-z]+(,[A-Za-z]+)*$`)

// claimNumber is a --limit or --job value.
var claimNumber = regexp.MustCompile(`^[0-9]{1,20}$`)

func validJSONFields(s string) bool { return claimJSONFields.MatchString(s) }

func validNumber(s string) bool { return claimNumber.MatchString(s) }

// validListState takes a --state value in any case, as gh does.
func validListState(s string) bool {
	return slices.Contains([]string{"open", "closed", "merged", "all"}, strings.ToLower(s))
}

// ghReadOnlyWhy is the refusal every out-of-set claimed command gets:
// the set spelled out, with its -R rule. The command itself follows in
// the message, so the retry prompt shows the agent both what it may run
// and what it tried.
const ghReadOnlyWhy = "only the read-only gh commands are allowed: gh pr view, gh pr list, gh pr checks, gh pr diff, gh run view, gh run list, gh issue view, gh issue list — each naming its repo with -R owner/repo"

// ghMetaChars are the shell metacharacters a claimed command must not
// carry anywhere (FR-003): ;, &, |, backticks, $( ) — both its
// characters — the redirects < and >, and line breaks, which end a
// command just as ; does. They are refused on the raw
// string before any parsing, so a second command spelled after a
// read-only one never reaches the argv checks. Quotes and backslashes
// need no entry here: the agent md asks for plain commands, and a quoted
// token dies on the argv checks instead — a selector starts with a
// letter or digit, an -R value is an owner/name.
const ghMetaChars = ";&|`$()<>\n\r"

// maxGHSelector bounds the positional id or branch name a read-only gh
// command carries: far past any real PR number, run id or branch name,
// small enough that a payload can't flood the refusal that names it.
const maxGHSelector = 255

// ghAlnum says whether c is an ASCII letter or digit — the character a
// repo name and a command's id or branch name must both start with
// (FR-003): never a hyphen, which would parse as a flag, never a dot,
// which could hide a dot-segment.
func ghAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// validGHRepo says whether repo can ride -R on an argument vector
// (FR-003): the same owner/name shapes every repo-scoped path through
// gh-hud is held to — releases.ValidRepo, shared, never a second regex —
// plus the bounds an argv position adds: the owner must not start or end
// with a hyphen, the name must start with a letter or digit, so
// owner/-evil and owner/.hidden — shapes the path-side check accepts —
// are refused before the command runs. A leading hyphen would parse as
// a flag; GitHub names never start with - or . anyway.
func validGHRepo(repo string) bool {
	if !releases.ValidRepo(repo) {
		return false
	}
	owner, name, _ := strings.Cut(repo, "/")
	if strings.HasPrefix(owner, "-") || strings.HasSuffix(owner, "-") {
		return false
	}
	return ghAlnum(name[0])
}

// validSelector says whether s can be the positional id or number a
// read-only gh command carries — a PR or issue number, a run id, a
// branch name: ASCII alphanumerics plus . _ - / (so feat/x fits),
// starting with a letter or digit so it can never parse as a flag, at
// most maxGHSelector bytes. Everything else — a quote, a glob, an
// escape — fails here rather than reaching gh.
func validSelector(s string) bool {
	if s == "" || len(s) > maxGHSelector || !ghAlnum(s[0]) {
		return false
	}
	for i := 1; i < len(s); i++ {
		if c := s[i]; !ghAlnum(c) && c != '.' && c != '_' && c != '-' && c != '/' {
			return false
		}
	}
	return true
}

// checkClaimedCommands holds every command a supervisor run claimed to
// the read-only gh set (FR-003): one refusal per claimed command, joined,
// or nil when every claim was in the set. askAgent's loops run it on each
// attempt's log beside the answer check, so a refusal rides the same
// one-retry path a refused answer takes.
func checkClaimedCommands(cmds []string) error {
	var refused []error
	for _, cmd := range cmds {
		if err := checkClaimedCommand(cmd); err != nil {
			refused = append(refused, err)
		}
	}
	return errors.Join(refused...)
}

// claimRepoFlag takes the -R flag at argv[i]: exactly once, with a
// valid owner/repo after it. It returns the repo named and the index of
// the value it consumed.
func claimRepoFlag(argv []string, i int, repo string, refuse func(string) error) (string, int, error) {
	if repo != "" {
		return "", 0, refuse("-R appears twice")
	}
	if i+1 >= len(argv) {
		return "", 0, refuse("-R needs an owner/repo after it")
	}
	repo = argv[i+1]
	if !validGHRepo(repo) {
		return "", 0, refuse("the -R value isn't a valid owner/repo")
	}
	return repo, i + 1, nil
}

// claimParts walks the argument vector past the subcommand — the parts
// a claimed command may carry (FR-003): -R exactly once with a valid
// owner/repo, the flags its ghReadOnly entry lists, each with a value
// that passes its check, and beyond those at most the one positional id
// or branch name, a valid selector. It returns the repo -R named, or the
// refusal a part that breaks the rule earns.
func claimParts(argv []string, allowed ghReadFlags, refuse func(string) error) (string, error) {
	repo := ""
	selectors := 0
	for i := 3; i < len(argv); i++ {
		tok := argv[i]
		if tok == "-R" {
			r, next, err := claimRepoFlag(argv, i, repo, refuse)
			if err != nil {
				return "", err
			}
			repo, i = r, next
			continue
		}
		if strings.HasPrefix(tok, "-") {
			valid, ok := allowed.flags[tok]
			if !ok {
				return "", refuse(flagWhy(argv[1]+" "+argv[2], allowed))
			}
			if valid == nil {
				continue
			}
			i++
			if i >= len(argv) || !valid(argv[i]) {
				return "", refuse("the " + tok + " value is missing or isn't valid")
			}
			continue
		}
		selectors++
		if selectors > allowed.selectors {
			return "", refuse("a command takes at most one id or branch name, and a list command none")
		}
		if !validSelector(tok) {
			return "", refuse("that id or branch name isn't valid")
		}
	}
	return repo, nil
}

// flagWhy is the refusal of a flag sub doesn't take, naming those it does.
func flagWhy(sub string, allowed ghReadFlags) string {
	names := slices.Sorted(maps.Keys(allowed.flags))
	return "that flag isn't allowed — gh " + sub + " takes only " + strings.Join(append([]string{"-R"}, names...), ", ")
}

// checkClaimedCommand refuses one claimed command when it isn't a shape
// the read-only set allows (FR-003). The command is treated as an
// argument vector — Fields splits it, nothing is ever shell-evaluated —
// and the checks run in the order the requirement states them:
// metacharacters on the raw string first, so a smuggled second command
// can't survive to the argv checks; then the set; then the parts, which
// claimParts holds to the shapes above. The refusal names the
// rule and the command, sanitized and quoted, and takes the one retry
// every refused answer gets.
func checkClaimedCommand(cmd string) error {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return nil
	}
	refuse := func(why string) error {
		return fmt.Errorf("claimed command refused (%s): %s", why, quoteClaimed(cmd))
	}
	if strings.ContainsAny(cmd, ghMetaChars) {
		return refuse("run plain commands — no ;, &, |, backticks, $( ), redirects or line breaks")
	}
	argv := strings.Fields(cmd)
	if len(argv) < 3 || argv[0] != "gh" {
		return refuse(ghReadOnlyWhy)
	}
	flags, ok := ghReadOnly[argv[1]+" "+argv[2]]
	if !ok {
		return refuse(ghReadOnlyWhy)
	}
	repo, err := claimParts(argv, flags, refuse)
	if err != nil {
		return err
	}
	if repo == "" {
		return refuse("name the repo with -R owner/repo")
	}
	return nil
}

// quoteClaimed carries a claimed command into a refusal message:
// sanitized, bounded, quoted. A claimed command is untrusted output —
// sanitizeReason strips credential shapes and control characters, clip
// bounds it — because a refusal lands in a retry prompt and a case's
// note; the run log keeps the raw stream whole, as the owner's record.
func quoteClaimed(cmd string) string {
	return strconv.Quote(clip(sanitizeReason(cmd), 100))
}

// opencodeDenied and opencodeV2Denied open the error opencode 1 and 2 give
// a bash call their permission rules stopped before it ran.
const (
	opencodeDenied   = "The user has specified a rule which prevents you from using this specific tool call"
	opencodeV2Denied = "Permission denied: bash"
)

// opencodeBashCommands is every bash command an `opencode run --format
// json` stream says ran — the part.state.input.command of its tool_use
// events for bash, each written once the call finished. Other tools, text
// events and unparseable lines carry no claim and are skipped, as is a
// bash event with an empty command (FR-003). So is a call opencode's own
// permission rules denied: nothing ran, and the agent was told why. Any
// other error counts, since the command may have run before it failed.
func opencodeBashCommands(out []byte) []string {
	var cmds []string
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			Type string `json:"type"`
			Part struct {
				Tool  string `json:"tool"`
				State struct {
					Status string          `json:"status"`
					Error  json.RawMessage `json:"error"`
					Input  struct {
						Command string `json:"command"`
					} `json:"input"`
				} `json:"state"`
			} `json:"part"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Type != "tool_use" || ev.Part.Tool != "bash" {
			continue
		}
		st := ev.Part.State
		if st.Status == "error" {
			why := v2ToolErrorText(st.Error)
			if strings.HasPrefix(why, opencodeDenied) || strings.HasPrefix(why, opencodeV2Denied) {
				continue
			}
		}
		if cmd := strings.TrimSpace(st.Input.Command); cmd != "" {
			cmds = append(cmds, cmd)
		}
	}
	return cmds
}

// claudeBashCommands is every bash command a `claude -p --output-format
// stream-json` run claims — the Bash tool_use blocks of its assistant
// events, the stream's record of what the run asked the shell to do.
// Same rule as opencodeBashCommands: claims only — other tools, text
// blocks and unparseable lines are skipped (FR-003). So is a call the CLI
// denied, which its result event lists: the guard stopped it, the agent
// was told why, and nothing ran.
func claudeBashCommands(out []byte) []string {
	var cmds []string
	denied := claudeDenied(out)
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			Type    string `json:"type"`
			Message struct {
				Content []struct {
					Type  string         `json:"type"`
					ID    string         `json:"id"`
					Name  string         `json:"name"`
					Input map[string]any `json:"input"`
				} `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Type != "assistant" {
			continue
		}
		for _, block := range ev.Message.Content {
			if block.Type != "tool_use" || block.Name != "Bash" || denied[block.ID] {
				continue
			}
			cmd, _ := block.Input["command"].(string)
			if cmd = strings.TrimSpace(cmd); cmd != "" {
				cmds = append(cmds, cmd)
			}
		}
	}
	return cmds
}

// claudeDenied is the tool calls a run's result events say were denied, by
// id. A call with no id is never in it.
func claudeDenied(out []byte) map[string]bool {
	denied := map[string]bool{}
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			Type    string `json:"type"`
			Denials []struct {
				ID string `json:"tool_use_id"`
			} `json:"permission_denials"`
		}
		if json.Unmarshal(line, &ev) != nil || ev.Type != "result" {
			continue
		}
		for _, d := range ev.Denials {
			if d.ID != "" {
				denied[d.ID] = true
			}
		}
	}
	return denied
}

// maxGuardInput bounds the hook input CheckCommand reads.
const maxGuardInput = 1 << 20

// CheckCommand is the PreToolUse hook a Claude supervisor run puts in front
// of Bash (`gh-hud supervisor check-command`): it reads the call from in and
// writes allow, or deny with the reason, by checkClaimedCommand's rule
// (FR-003). A call it can't read is denied.
func CheckCommand(in io.Reader, out io.Writer) error {
	var call struct {
		Input struct {
			Command string `json:"command"`
		} `json:"tool_input"`
	}
	decision, reason := "allow", "a read-only gh command"
	body, err := io.ReadAll(io.LimitReader(in, maxGuardInput))
	if err == nil {
		err = json.Unmarshal(body, &call)
	}
	switch {
	case err != nil:
		decision, reason = "deny", "the command couldn't be read"
	case strings.TrimSpace(call.Input.Command) == "":
		decision, reason = "deny", "the command is empty"
	default:
		if cerr := checkClaimedCommand(call.Input.Command); cerr != nil {
			decision, reason = "deny", cerr.Error()
		}
	}
	return json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": "PreToolUse", "permissionDecision": decision, "permissionDecisionReason": reason,
	}})
}

package hub

import (
	"context"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/notify"
	"github.com/jflowers/gh-hud/internal/releases"
	"github.com/jflowers/gh-hud/internal/slacknotify"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// Dispatcher is the part of *dispatch.Dispatcher the hub drives.
type Dispatcher interface {
	Sessions(ctx context.Context) ([]dispatch.Session, error)
	Runs(ctx context.Context) []dispatch.Run
	MachineUsage(ctx context.Context) []dispatch.MachineUsage
	Owner() (bool, string)
	Workspaces(ctx context.Context) []dispatch.CheckoutHealth
	StartUpkeep(ws []dispatch.CheckoutHealth)
	AutoMerge(ctx context.Context, items []model.Item) []string
	// RecordRefreshDiagnostics hands the dispatcher the last refresh's
	// failed and cut-short sections, so a later auto pass can name them
	// when a queued item turns out to be missing from that refresh. fetch
	// records every completed fetch before publishing; a clean fetch
	// clears both, so no cause is invented from a stale one.
	RecordRefreshDiagnostics(errs []model.SectionError, cutShort []model.SectionCut)
	// ObserveDecisionOutcomes updates the durable decision log's
	// outcomes from what the last refresh already fetched (FR-008,
	// specs/258): an entry whose check was failing on the base branch
	// it was decided under is marked check_passed once the base branch
	// has moved past that commit and the check no longer fails on its
	// latest one. It renders from the refresh's items — no new GitHub
	// calls — and answers one line per entry observed, for the log;
	// what it cannot observe stays unknown, never guessed.
	ObserveDecisionOutcomes(items []model.Item, now time.Time) ([]string, error)
	AutoDispatch(ctx context.Context, items []model.Item) []string
	Stage(it model.Item, runs []dispatch.Run) dispatch.Stage
	Plan(items []model.Item, runs []dispatch.Run) []dispatch.PlanRow
	// Shown is the plan as the Plan views draw it (rows a config hides left out).
	Shown(rows []dispatch.PlanRow) []dispatch.PlanRow
	Queue() []dispatch.QueueEntry
	Cases() []dispatch.Case
	// RunnersDown are the pipeline steps that last failed to start because
	// their runner can't run (dispatch/pipelines.go).
	RunnersDown() []dispatch.RunnerDown
	// SupervisorWaits is the epic, piece and finding items a Claude
	// harness failure left waiting (supervisor-claude-backend-FR-005):
	// synthesized cases for the runner-unavailable alert (FR-006) only —
	// publish appends them to what ownedAlerts sees, never to the
	// snapshot's Cases.
	SupervisorWaits() []dispatch.Case
	SnoozeRelease(repo string, d time.Duration, now time.Time) (dispatch.ReleaseSnooze, error)
	WrapUpRelease(ctx context.Context, caseID string) (string, error)
	Epics() []epic.Epic
	// EpicsWithRuns is Epics with the pieces that have a run on them
	// marked running (dispatch.EpicsWithRuns), fullsend's runs included.
	EpicsWithRuns(runs []dispatch.Run) []epic.Epic
	EnrollEpic(target string) (string, error)
	ApproveEpic(ref, planID string) error
	DropEpic(ref string) error
	RereadEpic(ref string) error
	ClearEpicGate(ref, piece string) error
	FinishEpic(ref, planID string) error
	// ApproveObjectionWindow and ObjectObjectionWindow settle an open
	// objection window (specs/259, FR-012): approve applies the plan the
	// window holds at once; object closes the window without applying.
	// The actor is who the hub's trust boundary vouched for — the caller
	// the handler gated on — and lands in the window's Decision record;
	// the dispatcher owns every guard (the id's bounds, the open state,
	// first act wins) and the sentinels each refusal answers with.
	ApproveObjectionWindow(id, actor string) error
	ObjectObjectionWindow(id, actor string) error
	// EvaluateObjectionWindows is the refresh's elapse tick over the
	// open objection windows (specs/259, FR-013): the pass that applies
	// a window's plan once its counted time has run its duration with
	// no objection — no timer goroutine, the hub's own refresh is the
	// tick, so the polling budget is reused. It renders from the
	// dispatcher's own state — no items, no new GitHub calls — and
	// answers one line per window that elapsed, applied or refused, for
	// the log; a follower's tick answers nothing, its windows living in
	// the owner's process alone.
	EvaluateObjectionWindows() []string
	// OpenObjectionWindows is the read half of the window (specs/259):
	// the open holds, oldest opened first — what the snapshot's
	// ObjectionWindows publishes at every pass, and `gh-hud supervisor
	// windows` lists. Settled windows never ride it: their story is the
	// decision log's (#1032) and the state file's. Reading asks for no
	// ownership — a follower answers its own empty registry, its windows
	// living in the owner's process alone.
	OpenObjectionWindows() []dispatch.ObjectionWindow
	// DelegationPaused is the brake's read half (specs/259, FR-019):
	// whether the emergency brake holds right now — the same flag
	// PauseDelegation pulls, a restart reloads, and the resume lifts.
	// The snapshot publishes it (FR-024) so clients can say the brake
	// holds wherever they show delegation; a follower answers its own
	// flag, which only its owner's acts move.
	DelegationPaused() bool
	// PauseDelegation is FR-019's emergency brake: the owner act that
	// stops all delegation at once. While it holds, every delegated kind
	// behaves as non-delegated (FR-019), a council's agreed verdict
	// applies nothing, and an open objection window freezes instead of
	// advancing (FR-020). The pull is durable: a restart never clears
	// it, only resume does. The dispatcher owns every guard — ownership
	// (a follower answers errFollower), the record, the idempotent
	// re-pull — mirroring the lift.
	PauseDelegation() error
	// ResumeDelegation is FR-021's lift of the emergency brake: the
	// owner act that ends the pause PauseDelegation set — the only
	// thing that does, a restart never lifting it. It restores no kind
	// by name: what comes back is exactly what the delegate config
	// lists now (FR-021), read through the same pause-blind
	// IsDelegable the gate always read, and a frozen objection window
	// thaws on the next tick from the lift this stamps. The dispatcher
	// owns every guard — ownership (a follower answers errFollower),
	// the record, the idempotent re-lift — mirroring the pull.
	ResumeDelegation() error
	Approve(id string) error
	Reject(id string) error
	// ExecuteCaseAction runs one action of a case's live escalation
	// decision (#322), by case id and index into the decision's actions.
	// The dispatcher owns every guard — the id's bounds (FR-006), the
	// case's existence, the index's range, the decision's liveness
	// (FR-015), first tap wins (FR-019) — and answers with the outcome
	// a client can branch on.
	ExecuteCaseAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error)
	// CancelPendingAction stops a case action's open undo window (#322),
	// by case id and index, before its side effect commits. The window is
	// hub-side memory, so there is no context to carry; the answer comes
	// inside the result — cancelled, or why nothing stood to stop
	// (FR-014) — and the case id's bounds (FR-006) raise the only
	// sentinel it can.
	CancelPendingAction(caseID string, actionIndex int) (*dispatch.ExecutionResult, error)
	// ListDecisions answers one Filter against the durable decision
	// log (#1032): every settled case's record, newest first inside
	// the window. The dispatcher owns the log, but reading asks for no
	// ownership — a follower serves the owner's log as-is (FR-013).
	ListDecisions(f dispatch.Filter) (dispatch.DecisionLogPage, error)

	// The *Why variants say why nothing can start when the list is empty.
	MenuChoicesWhy(it model.Item) ([]dispatch.MenuChoice, string)
	ItemChoicesWhy(it model.Item) ([]dispatch.MenuChoice, string)
	Explain(it model.Item, runs []dispatch.Run, reviewQueue []model.Rule) dispatch.Explanation
	Dispatch(ctx context.Context, task dispatch.Task, it model.Item, auto bool) (dispatch.Record, error)
	Reinspect(ctx context.Context, id string) (dispatch.Run, error)
	CancelRun(ctx context.Context, id string) error
	SkipAuto(task dispatch.Task, it model.Item, undo bool) error
	PruneBranches(ctx context.Context, apply bool) (dispatch.BranchSweep, error)
	AutoPruneBranches(ctx context.Context) []string
	// SettleTrial records whether the ripwire trial's feedback and issue
	// runs' work landed, when that pass is due (dispatch/trialcheck.go).
	SettleTrial(ctx context.Context)
	StartCheckoutAction(machine, dir string, a dispatch.CheckoutAction, done func(string, error)) (string, error)
	// CheckoutHistory is what gh-hud did to the checkouts besides
	// dispatching, newest first.
	CheckoutHistory() []dispatch.CheckoutEvent
	// Comment commands (dispatch/comments.go): what can be posted on an
	// item, posting one as you, and what was posted, newest first.
	CommentChoices(it model.Item) []dispatch.CommentChoice
	PostComment(ctx context.Context, name string, it model.Item) (dispatch.CommentEvent, error)
	CommentHistory() []dispatch.CommentEvent
	QueueChoices(it model.Item) []dispatch.Task
	Enqueue(task dispatch.Task, it model.Item) error
	StartByHand(task dispatch.Task, it model.Item, expires time.Time) error
	TryQueued(ctx context.Context, task dispatch.Task, it model.Item) (dispatch.Record, error)
	Unqueue(task dispatch.Task, ref string) error
	MoveQueued(task dispatch.Task, ref string, delta int) (int, error)
	Watch(s dispatch.Session) error
	WatchRun(r dispatch.Run) error
	OpenTranscript(r dispatch.Run) error
	// The viewers' content, for apps on other devices (read-only).
	PaneText(ctx context.Context, s dispatch.Session, lines int) (string, error)
	RunPaneText(ctx context.Context, r dispatch.Run, lines int) (string, error)
	Transcript(ctx context.Context, r dispatch.Run) (string, error)

	// SetOptions applies a reloaded config; it returns the settings that
	// changed but need a restart (dispatch.Dispatcher.SetOptions).
	SetOptions(o dispatch.Options) (restart []string)
}

// Fleet is the part of *fleet.Coordinator the hub drives.
type Fleet interface {
	Snapshot() fleet.Snapshot
	Run(ctx context.Context)
	SetPaused(paused bool)
	ApplyNow()
	SkipWait()
	Retry()
	RetryHeld()
	// Dewey reindex passes by fleet machine, "" for every one (#139).
	StartDeweyReindex(machine string, force bool) (fleet.PassStart, error)
	CancelDeweyReindex(machine string) ([]string, error)
}

// Nudger is the part of *slacknotify.Client the hub uses.
type Nudger interface {
	Status(ctx context.Context, ref string) (slacknotify.Status, error)
	Nudge(ctx context.Context, ref string) (slacknotify.Result, error)
}

// Toolkit is the part of *toolkit.Coordinator the hub drives.
type Toolkit interface {
	Snapshot() toolkit.Snapshot
	Run(ctx context.Context)
	Start(ctx context.Context, tool, version string) (string, error)
	Cancel(id string) error
	Retry(id string) error
	Dismiss(id string) error
	Check()
	CheckDrift()
	FixDrift(target string) error
}

// Releases is the part of *releases.Watcher the hub drives.
type Releases interface {
	Snapshot() releases.Snapshot
	Run(ctx context.Context)
	Check()
}

// ToolkitAction is a ToolkitControl command.
type ToolkitAction string

const (
	ToolkitCancel  ToolkitAction = "cancel"
	ToolkitRetry   ToolkitAction = "retry"
	ToolkitDismiss ToolkitAction = "dismiss"
	ToolkitCheck   ToolkitAction = "check"
	ToolkitDrift   ToolkitAction = "drift" // check scaffold drift now
)

// Backend is what a client needs from the hub. *Hub implements it
// in-process; a remote implementation (Phase 2) keeps the same contract,
// which is why every call takes a context and can fail.
//
// Clients name things by stable keys: items by URL, runs and sessions by
// ID, queue entries by task and ref (a queued PR can drop out of the
// refresh, leaving only its ref). State changes show up in the next
// snapshot; commands return only what the caller needs at once.
type Backend interface {
	Snapshot() Snapshot
	Subscribe(ctx context.Context) (<-chan Snapshot, <-chan Event)

	// Refresh triggers: they only ask, and coalesce with work in flight.
	Refresh(ctx context.Context) error
	RefreshAgents(ctx context.Context) error
	RefreshWorkspaces(ctx context.Context) error

	// Dispatch. These need dispatch configured; the dispatcher refuses
	// changes when another gh-hud owns dispatch.
	// MenuChoices lists the tasks a row can start now, and where; when
	// none can, why says so in one line.
	MenuChoices(ctx context.Context, url string) (choices []dispatch.MenuChoice, why string, err error)
	Dispatch(ctx context.Context, task dispatch.Task, url string) (dispatch.Record, error)
	// Start asks the hub to start a task and returns once it has the
	// request: the hub tries at once, in the background, then keeps
	// trying until it starts or an hour has passed. The entry waits at the
	// front of your queue meanwhile (with why it hasn't started); each
	// start, new refusal and give-up is a notice.
	// It returns until when the hub keeps trying.
	Start(ctx context.Context, task dispatch.Task, url string) (expires time.Time, err error)
	// ItemChoices looks up an issue or PR you name (a GitHub URL or
	// owner/repo#N), in the latest refresh or else on GitHub, and lists
	// every task that fits it, or why none can start. Dispatch takes the
	// item's URL after.
	ItemChoices(ctx context.Context, ref string) (it model.Item, choices []dispatch.MenuChoice, why string, err error)
	// ExplainItem looks up an item as ItemChoices does and explains, task
	// by task, whether its state calls for the task and why (see
	// dispatch.Explanation).
	ExplainItem(ctx context.Context, ref string) (model.Item, dispatch.Explanation, error)
	// CommentChoices looks up an issue or PR you name, as ItemChoices
	// does, and lists the comment commands that apply to it, the ones its
	// state calls for first. PostComment posts one on the item at url, as
	// you, and records it in Snapshot.CommentHistory.
	CommentChoices(ctx context.Context, ref string) (model.Item, []dispatch.CommentChoice, error)
	PostComment(ctx context.Context, name, url string) (dispatch.CommentEvent, error)
	Reinspect(ctx context.Context, runID string) (dispatch.Run, error)
	// CancelRun stops a live run; it finishes as cancelled in the
	// background, its checkout's uncommitted changes discarded.
	CancelRun(ctx context.Context, runID string) error
	// PruneBranches sweeps for branches whose PR is done; apply deletes them.
	PruneBranches(ctx context.Context, apply bool) (dispatch.BranchSweep, error)
	// CheckoutAction starts an action on one fleet checkout of the last
	// Workspaces read (machine "" is the hub) and returns what started;
	// its outcome comes as an event and in the next Workspaces read.
	CheckoutAction(ctx context.Context, machine, dir string, a dispatch.CheckoutAction) (string, error)

	// Your queue. Enqueue returns the entry's position (1 is first),
	// MoveQueued its new index (0 is first).
	QueueChoices(ctx context.Context, url string) ([]dispatch.Task, error)
	Enqueue(ctx context.Context, task dispatch.Task, url string) (int, error)
	Unqueue(ctx context.Context, task dispatch.Task, ref string) error
	MoveQueued(ctx context.Context, task dispatch.Task, ref string, delta int) (int, error)
	// SkipAuto skips a due auto step on the item at url until it changes;
	// undo resumes it.
	SkipAuto(ctx context.Context, task dispatch.Task, url string, undo bool) error

	// Supervisor proposals, by proposal ID (Snapshot.Cases).
	ApproveProposal(ctx context.Context, id string) error
	RejectProposal(ctx context.Context, id string) error
	// ExecuteCaseAction runs one action of a case's live escalation
	// decision (#322), by case id and index into the decision's actions.
	// The guard rejections come back as the dispatcher's sentinels —
	// dispatch.ErrBadCaseID, ErrUnknownCase, ErrIndexOutOfRange,
	// ErrSuperseded, ErrInFlight — which the API maps to gRPC codes
	// (contracts/hub-api.md).
	ExecuteCaseAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error)
	// CancelPendingAction stops a case action's open undo window (#322),
	// by case id and index, before its side effect commits — the owner's
	// way out of a tap whose action is still waiting behind it. This one
	// call is the whole mechanism (ExecuteCaseAction takes no cancel
	// flag, FR-014): the window's state answers inside the result —
	// cancelled, or why nothing stood to stop — and the case id's bounds
	// (FR-006) raise the one sentinel it can, dispatch.ErrBadCaseID,
	// which the API maps to gRPC codes (contracts/hub-api.md). The window
	// stays Hub-side, and an accepted cancellation is attributed in the
	// execution audit log (FR-018), like an execution.
	CancelPendingAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error)
	// ListDecisions reads the durable decision log (#1032): every
	// settled case's record, newest first inside the filter's window —
	// the history that survives the case closing or its facts changing
	// (FR-001). Reading asks for no dispatch ownership — a hub that
	// follows serves the owner's log as-is (FR-013) — but the hub must
	// have a dispatcher, whose state dir holds the log.
	ListDecisions(ctx context.Context, f dispatch.Filter) (dispatch.DecisionLogPage, error)

	// Epics, by ref (owner/repo#N). EnrollEpic takes a URL or a ref and
	// returns the ref; ApproveEpic approves the plan with planID ("" for
	// the current one).
	EnrollEpic(ctx context.Context, target string) (string, error)
	ApproveEpic(ctx context.Context, ref, planID string) error
	DropEpic(ctx context.Context, ref string) error
	RereadEpic(ctx context.Context, ref string) error
	ClearEpicGate(ctx context.Context, ref, piece string) error
	// FinishEpic posts a finished epic's summary and closes it, as you.
	FinishEpic(ctx context.Context, ref, planID string) error

	// Objection windows, by window id (specs/259): approve applies the
	// plan at once, object closes the window without applying. Both
	// attribute the act — the caller the trust boundary vouched for
	// rides the context in from the handler's gate (Caller) and lands in
	// the window's Decision record — and settle into the epic the plan
	// belongs to, so the hub publishes after them.
	ApproveObjectionWindow(ctx context.Context, id string) error
	ObjectObjectionWindow(ctx context.Context, id string) error
	// PauseDelegation pulls the delegation emergency brake (specs/259,
	// FR-019): the owner act that stops all delegation at once — every
	// delegated kind waits for the owner until the resume lifts it. It
	// takes no id and names no actor: the brake's record keeps only
	// {paused, at}, and the who is the handler's gate (requireOwnerFor)
	// — the agent token can never touch the brake in either direction,
	// the same boundary the window's exits hold.
	PauseDelegation(ctx context.Context) error
	// ResumeDelegation lifts the delegation emergency brake (specs/259,
	// FR-021): the owner act that ends the pause, re-enabling exactly
	// the kinds the delegate config lists — and nothing else. It takes
	// no id and names no actor: the brake's record keeps only
	// {paused, at}, and the who is the handler's gate (requireOwnerFor)
	// — the agent token that reads the hub can never be the one to
	// lift the brake that stops it, the same boundary the window's
	// exits hold.
	ResumeDelegation(ctx context.Context) error

	// Viewers. They open a terminal window on the hub's machine.
	Watch(ctx context.Context, sessionID string) error
	WatchRun(ctx context.Context, runID string) error
	OpenTranscript(ctx context.Context, runID string) error

	// The viewers' content, for apps on other devices: the end of a live
	// agent's pane (by run, else by session), and a run's transcript (its
	// last messages). Read-only: a follower serves them too.
	ReadPane(ctx context.Context, runID, sessionID string, lines int) (string, error)
	Transcript(ctx context.Context, runID string, last int) (Transcript, error)

	// Fleet rollout controls; they fail when the fleet is off.
	FleetPause(ctx context.Context, paused bool) error
	FleetApplyNow(ctx context.Context) error
	FleetSkipWait(ctx context.Context) error
	FleetRetry(ctx context.Context) error
	FleetRetryHeld(ctx context.Context) error
	// DeweyReindex starts a pass reindexing the Dewey vaults on a fleet
	// machine ("" for every one) that need it, or every one with force,
	// and DeweyReindexCancel cancels it; they return the machines they
	// acted on (#139). A pass's progress is the fleet snapshot's
	// MachineStatus.Pass. They fail when the fleet is off.
	DeweyReindex(ctx context.Context, machine string, force bool) (fleet.PassStart, error)
	DeweyReindexCancel(ctx context.Context, machine string) ([]string, error)

	// Toolkit rollouts (issue #75); they fail when the toolkit is off.
	// ToolkitRollout starts one ("" version for the latest release) and
	// returns its ID; ToolkitControl acts on one by ID.
	ToolkitRollout(ctx context.Context, tool, version string) (string, error)
	ToolkitControl(ctx context.Context, action ToolkitAction, id string) error
	// ToolkitFixDrift opens the scaffold PR that brings a drifted target
	// back to the pins (issue #77).
	ToolkitFixDrift(ctx context.Context, target string) error

	// RestartHub restarts gh-hud serve in place, to apply settings a
	// config reload can't: once no rollout step runs, or at once with now.
	// It returns what the hub will do; it fails when the hub isn't
	// gh-hud serve.
	RestartHub(ctx context.Context, now bool) (string, error)
	// NudgeStatus says when gh-slack-notify last nudged a PR's
	// maintainers, and where a nudge would go; Nudge has it nudge them
	// now ([slack_notify]). ref is a PR URL or owner/repo#N.
	NudgeStatus(ctx context.Context, ref string) (slacknotify.Status, error)
	Nudge(ctx context.Context, ref string) (slacknotify.Result, error)

	// ReleasePlan reads what releasing a repo in ship's repos.yaml as tag
	// ("" for the suggested tag) would be, and checks it (#549).
	// CutRelease plans it again and, when every check passes and the
	// plan still matches what the client approved — sha (the commit it
	// releases), or head (the branch HEAD it was approved for) when sha
	// is empty — runs its release workflow. They
	// fail with ErrNoReleases when the Releases view is off; the agent
	// token can't cut a release (ErrAgentRelease).
	ReleasePlan(ctx context.Context, repo, tag string) (*releases.Plan, error)
	CutRelease(ctx context.Context, repo, tag, head, sha string) (*releases.CutResult, error)
	// SnoozeRelease holds repo's release_due case for days (1 to 90),
	// until its next release (0), or lifts the snooze (-1) (#550).
	SnoozeRelease(ctx context.Context, repo string, days int) (dispatch.ReleaseSnooze, error)
	// WrapUpRelease opens and enrolls the wrap-up epic a release_due
	// case's answer proposes (#558), returning its ref; an error with a
	// ref says what to fix by hand. The agent token can't (ErrAgentRelease).
	WrapUpRelease(ctx context.Context, caseID string) (string, error)
	// ReviewRelease approves (or, with approve false, rejects) repo's run
	// runID waiting on a deployment review that gh-hud didn't approve
	// (#829). The owner's alone: the agent token can't
	// (ErrAgentRelease).
	ReviewRelease(ctx context.Context, repo string, runID int64, approve bool) (releases.Waiting, error)
}

// Options configures a Hub.
type Options struct {
	// Config is the config at start. With ConfigPath the hub watches that
	// file and applies changes (config.go); read the current one with
	// Hub.Config.
	Config     *config.Config
	ConfigPath string
	// DispatchOptions builds the dispatcher's options from a reloaded
	// config; nil leaves the dispatcher as it started.
	DispatchOptions func(*config.Config) dispatch.Options
	// FleetMachines builds the rollout's machines, in [fleet] order, from
	// a reloaded config; nil leaves the fleet's machines as they started.
	FleetMachines func(*config.Config) []dispatch.Machine
	// Fetch reads GitHub (model.FetchAll in production).
	Fetch func(ctx context.Context) *model.FetchResult
	// Lookup reads one issue or PR outside the latest refresh
	// (model.FetchItem in production); nil means only refreshed items.
	Lookup func(ctx context.Context, ref string) (model.Item, error)
	// Dispatcher and Fleet are nil when dispatch / the fleet are off.
	Dispatcher Dispatcher
	Fleet      Fleet
	Toolkit    Toolkit  // nil when the toolkit is off
	Releases   Releases // nil when the Releases view is off
	// ReleaseAPI is the GitHub client that cuts releases (#549); nil
	// leaves ReleasePlan and CutRelease off.
	ReleaseAPI releases.Dispatcher
	// ReleaseGate records the owner's cuts and approves their runs'
	// reviews (#829); nil leaves every review to you on GitHub and turns
	// ReviewRelease off.
	ReleaseGate *releases.Gate
	// Toolkit is nil when the toolkit is off. LateToolkit, when set, is
	// asked on each config check while it is: it returns the toolkit once
	// its manifest appears (nil until then), and the hub starts it.
	LateToolkit func(*config.Config) Toolkit
	// RegisterMachines saves in herdr the [[machines]] that take agents and
	// herdr lacks (dispatch.RegisterMachines), returning those added and
	// why others weren't; nil leaves herdr to you. The hub runs it when
	// it owns dispatch: at start, now and then, and when [[machines]]
	// changes.
	RegisterMachines func(ctx context.Context, cfg *config.Config) (added []string, failed map[string]error, err error)
	// Restart schedules gh-hud serve's in-place restart (now: without
	// waiting for rollout steps) and says what it will do; nil when the
	// hub can't restart itself (it isn't gh-hud serve).
	Restart func(now bool) (string, error)
	// Nudger is gh-slack-notify where cfg's [slack_notify] says it runs,
	// nil when that is off (or when Nudger is).
	Nudger func(cfg *config.Config) Nudger
	// Notifier delivers alerts (nil drops them).
	Notifier notify.Notifier
	// Now is the clock (time.Now when nil).
	Now func() time.Time
	// Logf writes the hub's log (log.Printf when nil): what isn't a notice
	// for the apps, such as a dispatch's step timings.
	Logf func(format string, args ...any)

	// Cadences; zero means the default.
	AgentsEvery     time.Duration // agent sessions, runs, slot usage (30s)
	WorkspacesEvery time.Duration // checkout health, one ssh per worker (2m)
	PublishEvery    time.Duration // fleet state and pipeline stages (1s)
	ConfigEvery     time.Duration // how often to look at ConfigPath (5s)
}

// Default cadences.
const (
	DefaultAgentsEvery     = 30 * time.Second
	DefaultWorkspacesEvery = 2 * time.Minute
	DefaultPublishEvery    = time.Second
	DefaultConfigEvery     = 5 * time.Second
)

// Per-call deadlines, as the TUI used them.
const (
	sessionsTimeout   = 30 * time.Second
	liveTimeout       = 20 * time.Second // runs and slot usage
	workspacesTimeout = 60 * time.Second
	autoTimeout       = 90 * time.Second
	pruneTimeout      = 5 * time.Minute // a branch sweep across the fleet
	settleTimeout     = 2 * time.Minute // the ripwire trial's landing pass
)

// Snapshot is the hub's state at one moment. Clients treat it as read-only:
// the hub replaces slices and maps rather than changing them in place.
type Snapshot struct {
	// Seq increases with every publish; clients drop older snapshots.
	Seq uint64

	Res       *model.FetchResult // nil until the first fetch completes
	FetchedAt time.Time
	Fetching  bool
	// FetchErr is fatal: the user could not be resolved.
	FetchErr string

	// Dispatch is true when a dispatcher is configured.
	Dispatch bool
	// Follower is the owning gh-hud's pid when this one only follows
	// ("?" when unknown); "" when this hub owns dispatch.
	Follower string
	Sessions []dispatch.Session
	Runs     []dispatch.Run // newest first
	Usage    []dispatch.MachineUsage
	AgentsAt time.Time
	// Stages is each item's pipeline stage, keyed by Item.URL (nil
	// without a dispatcher).
	Stages map[string]dispatch.Stage
	// Plan is what agents work on next, in start order (dispatch.Plan);
	// Queue is your queue, first to start first. Both nil without a
	// dispatcher.
	Plan  []dispatch.PlanRow
	Queue []dispatch.QueueEntry
	// Cases are the open cases the rules can't settle, with the supervisor's
	// decisions, runs and proposals; nil without a dispatcher. A decision
	// rides the case whole — summary and options, and an escalate's
	// executable actions (Decision.Actions, #322) — so a client can offer a
	// tappable action from this snapshot alone, through GetSnapshot or
	// Subscribe; there is no separate ask for them (contracts/hub-api.md).
	// A decision without actions rides it just as whole (FR-003,
	// data-model.md Decision.actions): pre-#322 decisions carry the field
	// absent, and a no-action escalate may carry an explicitly empty list
	// (spec US3). The hub passes either through unchanged and normalizes
	// neither empty away — every surface that cares counts, and
	// decisions.json's omitempty and the proto's repeated field both write
	// nil and empty as nothing — so summary and options stand alone and a
	// client that knows nothing of actions renders the card it always did
	// (SC-004).
	Cases []dispatch.Case
	// Epics are the enrolled epics with their plans and status.
	Epics []epic.Epic

	Workspaces        []dispatch.CheckoutHealth
	WorkspacesAt      time.Time
	WorkspacesLoading bool
	// CheckoutHistory is what gh-hud did to the checkouts besides
	// dispatching (actions asked for by hand, upkeep and reindex sweeps
	// that changed something or failed), newest first. With Runs it is
	// the History pane.
	CheckoutHistory []dispatch.CheckoutEvent
	// CommentHistory is the comment commands gh-hud posted as you, or
	// failed to, newest first. It belongs in the History pane too.
	CommentHistory []dispatch.CommentEvent

	Fleet *fleet.Snapshot // nil when the fleet is off

	Toolkit *toolkit.Snapshot // nil when the toolkit is off

	// Releases is what ship releases and where each repo stands; nil
	// when [releases] is off.
	Releases *releases.Snapshot

	// WrappingUp is the repos a wrap-up epic is being opened for
	// (FR-005): a WrapUpRelease RPC is in flight for each, so clients
	// can disable their Wrap Up affordance meanwhile. Sorted; empty
	// when none runs. Projected from the live markers at publish.
	WrappingUp []string

	// ObjectionWindows are the open holds (specs/259): one per delegated
	// epic_plan waiting out its counted hours, oldest opened first. nil
	// without a dispatcher. Projected from the dispatcher's registry at
	// publish, like Cases and Queue — a hold that needs the owner's
	// answer rides the snapshot whole, so `gh-hud supervisor windows`
	// and the apps' clients read it without another ask. Only open
	// windows ride; a settled one is the decision log's story (#1032).
	ObjectionWindows []dispatch.ObjectionWindow

	// DelegationPaused is the brake (specs/259, FR-019): true while
	// `gh-hud supervisor pause` holds — every delegated kind waiting
	// for the owner, an agreed council settling nothing — false once
	// the resume lifts it. Read live from the dispatcher at publish, so
	// clients can say the brake holds wherever they show delegation;
	// false without a dispatcher, which has no brake (FR-024).
	DelegationPaused bool

	// ConfigWarnings are problems with config.toml that didn't stop it
	// loading (config.Config.Warnings).
	ConfigWarnings []string
	// Nudge is true when the hub can nudge a PR's maintainers through
	// gh-slack-notify ([slack_notify] is set).
	Nudge bool
}

// EventKind says what an Event carries.
type EventKind int

const (
	// EventNotice is a status-line message (auto-pass results).
	EventNotice EventKind = iota
	// EventAlert is an alert the hub also sent to its Notifier.
	EventAlert
)

// Event is something that happened, as opposed to state.
type Event struct {
	Kind  EventKind
	Text  string
	Alert *Alert // EventAlert
}

// Hub runs gh-hud's refresh loops and publishes snapshots to subscribers.
type Hub struct {
	opts Options

	mu   sync.Mutex // guards snap
	snap Snapshot

	alertMu sync.Mutex // guards alerter (fetch and agents loops both use it)
	alerter *Alerter
	// ended is the runs seen finished, by ID; only the agents loop uses
	// it (runsEnded).
	ended   map[string]bool
	started time.Time // when the hub started (reindex alerts)

	publishMu sync.Mutex // one publish at a time, so Seq order is data order

	subsMu sync.Mutex
	subs   map[*subscriber]struct{}

	fetchReq, agentsReq, wsReq, cfgReq, regReq chan struct{}
	startReq                                   chan struct{} // try the starts by hand now
	// tk is the toolkit (a toolkitBox): Options.Toolkit, or one
	// Options.LateToolkit turned on after start.
	tk atomic.Value
	// regSaid is the last word on each machine's herdr registration
	// (register.go), so a failure is said once, not every pass.
	regSaid map[string]string
	// refreshLog is what the log last said about each refresh section, so
	// a lasting problem is said once. Only the fetch loop uses it.
	refreshLog refreshLog

	startMu sync.Mutex
	starts  map[string]*startTry // starts by hand, by task|ref (start.go)

	cutMu   sync.Mutex
	cutting map[string]bool // repos a release is being cut for (release.go)

	wrapMu     sync.Mutex
	wrappingUp map[string]bool // repos a wrap-up epic is being opened for (release.go)

	cfg atomic.Pointer[config.Config] // the config in effect
	// Only the config loop uses these: ConfigPath when last read, and
	// whether that read failed.
	cfgStamp    fileStamp
	cfgBroken   bool
	autoMu      sync.Mutex
	autoRunning bool

	// muted counts clients that show alerts themselves (MuteNotifier).
	muted atomic.Int32

	// wsByHand is set by RefreshWorkspaces: the next read also asks Dewey
	// for each idle vault's status, which the timed poll does only now and
	// then.
	wsByHand atomic.Bool
}

type subscriber struct {
	snaps  chan Snapshot
	events chan Event
}

// New builds a hub; Run starts it.
func New(opts Options) *Hub {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Logf == nil {
		opts.Logf = log.Printf
	}
	if opts.AgentsEvery <= 0 {
		opts.AgentsEvery = DefaultAgentsEvery
	}
	if opts.WorkspacesEvery <= 0 {
		opts.WorkspacesEvery = DefaultWorkspacesEvery
	}
	if opts.PublishEvery <= 0 {
		opts.PublishEvery = DefaultPublishEvery
	}
	if opts.ConfigEvery <= 0 {
		opts.ConfigEvery = DefaultConfigEvery
	}
	if opts.Config == nil {
		opts.Config = config.Default()
	}
	h := &Hub{
		opts:      opts,
		started:   opts.Now(),
		alerter:   NewAlerter(opts.Config),
		subs:      map[*subscriber]struct{}{},
		fetchReq:  make(chan struct{}, 1),
		agentsReq: make(chan struct{}, 1),
		wsReq:     make(chan struct{}, 1),
		cfgReq:    make(chan struct{}, 1),
		regReq:    make(chan struct{}, 1),
		regSaid:   map[string]string{},
		startReq:  make(chan struct{}, 1),
		starts:    map[string]*startTry{},
	}
	h.cfg.Store(opts.Config)
	if opts.ConfigPath != "" {
		h.cfgStamp = stampOf(opts.ConfigPath)
	}
	h.snap.Dispatch = opts.Dispatcher != nil
	h.snap.ConfigWarnings = opts.Config.Warnings
	h.snap.Nudge = h.nudger(opts.Config) != nil
	if opts.Fleet != nil {
		fs := opts.Fleet.Snapshot()
		h.snap.Fleet = &fs
	}
	if opts.Toolkit != nil {
		h.tk.Store(toolkitBox{opts.Toolkit})
		ts := opts.Toolkit.Snapshot()
		h.snap.Toolkit = &ts
	}
	if opts.Releases != nil {
		rs := opts.Releases.Snapshot()
		h.snap.Releases = &rs
	}
	return h
}

// Run fetches right away and then on each cadence until ctx ends. It
// starts the fleet coordinator when this hub owns dispatch, so a second
// gh-hud never competes for rollouts.
func (h *Hub) Run(ctx context.Context) {
	if h.opts.Fleet != nil && h.ownsDispatch() {
		go h.opts.Fleet.Run(ctx)
	}
	if t := h.toolkit(); t != nil && h.ownsDispatch() {
		go t.Run(ctx)
	}
	// Releases only reads, so a follower runs it too.
	if h.opts.Releases != nil {
		go h.opts.Releases.Run(ctx)
	}
	go loop(ctx, h.refreshEvery, h.fetchReq, h.fetch)
	if h.opts.Dispatcher != nil {
		go loop(ctx, every(h.opts.AgentsEvery), h.agentsReq, h.refreshAgents)
		go loop(ctx, every(h.opts.WorkspacesEvery), h.wsReq, h.refreshWorkspaces)
		go loop(ctx, every(startRetryEvery), h.startReq, h.startPass)
	}
	if h.opts.ConfigPath != "" {
		go loop(ctx, every(h.opts.ConfigEvery), h.cfgReq, h.checkConfig)
	}
	if h.opts.RegisterMachines != nil {
		go loop(ctx, every(registerEvery), h.regReq, h.registerMachines)
	}
	t := time.NewTicker(h.opts.PublishEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			h.publish()
		}
	}
}

// refreshEvery is the GitHub cadence from the current config, so a
// reload changes it from the next wait.
func (h *Hub) refreshEvery() time.Duration {
	if d := time.Duration(h.Config().RefreshSecs) * time.Second; d > 0 {
		return d
	}
	return time.Duration(config.Default().RefreshSecs) * time.Second
}

// every is a fixed interval for loop.
func every(d time.Duration) func() time.Duration { return func() time.Duration { return d } }

// loop runs fn now, then again every interval after it finishes or when
// req fires. Requests that arrive while fn runs collapse into one rerun.
func loop(ctx context.Context, interval func() time.Duration, req <-chan struct{}, fn func(context.Context)) {
	for {
		fn(ctx)
		t := time.NewTimer(interval())
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		case <-req:
			t.Stop()
		}
	}
}

func poke(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Refresh asks for a GitHub fetch now (coalesced with one in flight), and
// looks at the config file now too.
func (h *Hub) Refresh(context.Context) error {
	poke(h.fetchReq)
	poke(h.cfgReq)
	if h.opts.Releases != nil {
		h.opts.Releases.Check()
	}
	return nil
}

// RefreshAgents asks for an agents refresh now.
func (h *Hub) RefreshAgents(context.Context) error { poke(h.agentsReq); return nil }

// RefreshWorkspaces asks for a checkout-health read now.
func (h *Hub) RefreshWorkspaces(context.Context) error {
	h.wsByHand.Store(true)
	poke(h.wsReq)
	return nil
}

func (h *Hub) ownsDispatch() bool {
	if h.opts.Dispatcher == nil {
		return true
	}
	own, _ := h.opts.Dispatcher.Owner()
	return own
}

func (h *Hub) update(f func(s *Snapshot)) {
	h.mu.Lock()
	f(&h.snap)
	h.mu.Unlock()
	h.publish()
}

func (h *Hub) fetch(ctx context.Context) {
	h.update(func(s *Snapshot) { s.Fetching = true })
	res := h.opts.Fetch(ctx)
	if ctx.Err() != nil {
		return
	}
	// A Fetch that returns nil (tests do; the real FetchAll never does)
	// has no result to read, and both blocks below dereference one: fetch
	// stops here the way the cancelled-context guard above does — no
	// diagnostics handed off, nothing logged — instead of panicking in
	// the handoff and taking the fetch loop down with it.
	if res == nil {
		return
	}
	// Hand this fetch's diagnostics to the dispatcher before the snapshot
	// publishes and before the auto pass reads them. Every completed fetch
	// records — a pass the autoRunning guard skips would otherwise leave a
	// stale cause on record — and a clean fetch clears both slices. The
	// setter only copies state, so it cannot fail the fetch.
	if h.opts.Dispatcher != nil {
		h.opts.Dispatcher.RecordRefreshDiagnostics(res.Errors, res.CutShort)
	}
	// The refresh's own report, before the snapshot publishes (FR-001,
	// FR-002): one line per section that started or stopped failing or
	// being cut short — none when nothing changed — rendered from what
	// the fetch already returned, so no new GitHub calls. FormatDiagnostics
	// owns the sanitization and the byte cap; each line reaches Logf as an
	// argument, never as the format, so external text can't forge verbs.
	// Logging is best-effort (FR-006): it writes and returns, and cannot
	// change fetch's flow.
	for _, line := range h.refreshLog.lines(res) {
		h.opts.Logf("%s", line)
	}
	h.update(func(s *Snapshot) {
		s.Res = res
		s.Fetching = false
		s.FetchedAt = h.opts.Now()
		if res.User != "" {
			s.FetchErr = ""
			return
		}
		for _, e := range res.Errors {
			if e.Section == "user" {
				s.FetchErr = e.Err.Error()
			}
		}
	})
	h.alertMu.Lock()
	alerts := h.alerter.Items(res.User, res.Items)
	h.alertMu.Unlock()
	h.post(alerts)

	if h.opts.Dispatcher != nil && res.User != "" {
		// FR-008's outcome observation (specs/258): the refresh just
		// brought back the base state an entry's outcome is measured
		// against, so the entries it gives the evidence for are marked
		// now — within one refresh cycle (SC-007) — before the auto
		// pass runs. The call renders from what the fetch already
		// returned; it cannot add a GitHub call.
		h.observeDecisionOutcomes(res.Items)
		// The window's elapse tick (specs/259, FR-013): the refresh is
		// the tick, so a plan whose window elapsed unopposed applies
		// before the auto pass below — the pass can already dispatch
		// for it.
		h.evaluateObjectionWindows()
		go h.autoPass(ctx, res.Items)
		poke(h.agentsReq)
	}
}

// observeDecisionOutcomes is fetch's half of the outcome observation
// hook (FR-008, specs/258): every fetch that resolves the user hands
// the dispatcher its items and the hub's clock, and the lines the
// observation answers are logged the way the refresh's own report is —
// each as an argument, never the format, best-effort: an observation
// that fails logs the failure and moves on, leaving the outcome to the
// next refresh.
func (h *Hub) observeDecisionOutcomes(items []model.Item) {
	msgs, err := h.opts.Dispatcher.ObserveDecisionOutcomes(items, h.opts.Now())
	if err != nil {
		h.opts.Logf("%v", err)
		return
	}
	for _, line := range msgs {
		h.opts.Logf("%s", line)
	}
}

// evaluateObjectionWindows is fetch's half of the window's elapse tick
// (specs/259, FR-013): every fetch that resolves the user runs the
// dispatcher's evaluation over the open windows — no timer goroutine,
// the refresh itself is the tick, so the polling budget is reused
// (research.md R-07). The lines the evaluation answers are logged the
// way the observation's are: each as an argument, never the format,
// best-effort, because the apply a line reports already stands.
func (h *Hub) evaluateObjectionWindows() {
	for _, line := range h.opts.Dispatcher.EvaluateObjectionWindows() {
		h.opts.Logf("%s", line)
	}
}

// autoPass runs auto-merge and auto-dispatch for a fetch's items. A fetch
// that lands while the previous pass still runs skips its pass, as the
// dispatcher would.
func (h *Hub) autoPass(ctx context.Context, items []model.Item) {
	h.autoMu.Lock()
	if h.autoRunning {
		h.autoMu.Unlock()
		return
	}
	h.autoRunning = true
	h.autoMu.Unlock()
	defer func() {
		h.autoMu.Lock()
		h.autoRunning = false
		h.autoMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(ctx, autoTimeout)
	defer cancel()
	d := h.opts.Dispatcher
	go h.autoPrune(context.WithoutCancel(ctx))
	go h.autoSettle(context.WithoutCancel(ctx))
	msgs := d.AutoMerge(ctx, items)
	msgs = append(msgs, d.AutoDispatch(ctx, items)...)
	if len(msgs) > 0 {
		h.emit(Event{Kind: EventNotice, Text: strings.Join(msgs, " · ")})
		poke(h.agentsReq)
	}
}

// autoPrune runs the dispatcher's own branch sweep when it is due
// ([branches] prune); it keeps to itself so a slow sweep can't hold up
// auto-merge and auto-dispatch.
func (h *Hub) autoPrune(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, pruneTimeout)
	defer cancel()
	if msgs := h.opts.Dispatcher.AutoPruneBranches(ctx); len(msgs) > 0 {
		h.emit(Event{Kind: EventNotice, Text: strings.Join(msgs, " · ")})
	}
}

// autoSettle runs the ripwire trial's landing pass when it is due; like
// autoPrune it keeps to itself, so its GitHub query can't hold up the auto
// pass.
func (h *Hub) autoSettle(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, settleTimeout)
	defer cancel()
	h.opts.Dispatcher.SettleTrial(ctx)
}

func (h *Hub) refreshAgents(ctx context.Context) {
	d := h.opts.Dispatcher
	sctx, cancel := context.WithTimeout(ctx, sessionsTimeout)
	sessions, err := d.Sessions(sctx)
	cancel()
	// Runs and slot usage get their own deadline: a slow session scan must
	// not expire the herdr calls that say which agents are live.
	live, cancelLive := context.WithTimeout(ctx, liveTimeout)
	usage := d.MachineUsage(live)
	runs := d.Runs(live)
	cancelLive()
	if err != nil || ctx.Err() != nil {
		return
	}
	history := d.CheckoutHistory()
	comments := d.CommentHistory()
	follower := ""
	if own, pid := d.Owner(); !own {
		follower = pid
		if follower == "" {
			follower = "?"
		}
	}
	h.update(func(s *Snapshot) {
		s.Sessions, s.Runs, s.Usage, s.Follower = sessions, runs, usage, follower
		s.CheckoutHistory, s.CommentHistory = history, comments
		s.AgentsAt = h.opts.Now()
	})
	if follower != "" {
		return // the owner alerts; a follower would only repeat it
	}
	// A run that just ended has changed its PR on GitHub (a review, a
	// push, a reply), but the items still read as they were before it
	// ran: until the next fetch its stage says "ran, nothing changed" and
	// the next step looks not due. Fetch now instead of up to
	// refresh_secs later; pokes coalesce, so runs ending together cost
	// one fetch.
	if h.runsEnded(runs) {
		poke(h.fetchReq)
	}
	h.alertMu.Lock()
	alerts := h.alerter.Sessions(sessions, h.opts.Now())
	alerts = append(alerts, h.alerter.Runs(runs)...)
	h.alertMu.Unlock()
	h.post(alerts)
}

// runsEnded says whether a run finished since the previous call. The
// first call only seeds, so runs that ended before the hub started don't
// cost a fetch.
func (h *Hub) runsEnded(runs []dispatch.Run) bool {
	seen := map[string]bool{}
	for _, r := range runs {
		if r.Status != dispatch.RunRunning && r.Status != dispatch.RunBlocked {
			seen[r.ID] = true
		}
	}
	prev := h.ended
	h.ended = seen
	if prev == nil {
		return false
	}
	for id := range seen {
		if !prev[id] {
			return true
		}
	}
	return false
}

func (h *Hub) refreshWorkspaces(ctx context.Context) {
	h.update(func(s *Snapshot) { s.WorkspacesLoading = true })
	wctx, cancel := context.WithTimeout(ctx, workspacesTimeout)
	if h.wsByHand.Swap(false) {
		wctx = dispatch.WithIndexStatus(wctx)
	}
	ws := h.opts.Dispatcher.Workspaces(wctx)
	cancel()
	history := h.opts.Dispatcher.CheckoutHistory()
	h.update(func(s *Snapshot) {
		s.Workspaces, s.WorkspacesLoading = ws, false
		s.CheckoutHistory = history
		s.WorkspacesAt = h.opts.Now()
	})
	if own, _ := h.opts.Dispatcher.Owner(); !own || ctx.Err() != nil {
		return // the owner runs the reindexes and upkeep, and alerts on them
	}
	// Keep the idle fleet checkouts up (#159), in the background.
	h.opts.Dispatcher.StartUpkeep(ws)
	h.alertMu.Lock()
	alerts := h.alerter.Workspaces(ws, h.started)
	h.alertMu.Unlock()
	h.post(alerts)
}

// MuteNotifier stops the hub posting alerts to its Notifier until the
// returned release is called (once per call). A client that shows alerts
// natively holds it while subscribed, so you aren't notified twice.
// Alerts still go to subscribers as events.
func (h *Hub) MuteNotifier() (release func()) {
	h.muted.Add(1)
	var once sync.Once
	return func() { once.Do(func() { h.muted.Add(-1) }) }
}

// ToolkitNotify posts the toolkit's progress (toolkit.CoordOptions.Notify)
// as an AlertToolkit, so it reaches the apps and a native client's mute
// covers it like any other alert.
func (h *Hub) ToolkitNotify(title, body string) {
	text := strings.TrimPrefix(title, "toolkit: ")
	if body != "" {
		text += ": " + body
	}
	h.post([]Alert{{Type: AlertToolkit, Text: text}})
}

// ObjectionWindowNotify posts the notification that an objection window
// opened (specs/259 FR-011, dispatch.SetObjectionWindowNotifier): the
// dispatcher hands the window over as it registers it, and the alert —
// the epic, the plan, and the commands that answer it — reaches the
// apps and a native client's mute covers it like any other alert. The
// line is logged through Options.Logf as well, so the window leaves a
// trace even where no alert is being watched. The dispatcher treats
// delivery as fire-and-forget: a window never depends on this post
// (spec edge case), so there is no failure to report back.
func (h *Hub) ObjectionWindowNotify(w dispatch.ObjectionWindow) {
	text := objectionWindowText(w)
	h.opts.Logf("%s", text)
	h.post([]Alert{{Type: AlertObjectionWindow, Ref: w.EpicRef, Text: text}})
}

// objectionWindowText renders FR-011's one line: the epic, the plan, and
// how to approve or object — the supervisor CLI's two commands with the
// window's own ID as the handle they take — plus what silence means: the
// plan applies once the window's counted hours elapse. The counted span
// rides along because a window's duration is counted 08:00-20:00 time,
// never wall time.
func objectionWindowText(w dispatch.ObjectionWindow) string {
	return fmt.Sprintf("An objection window opened on %s's plan %s (%s): approve with gh-hud supervisor approve %s, object with gh-hud supervisor object %s; unopposed it applies after %s of 08:00-20:00 counted time",
		w.EpicRef, w.PlanHash, w.Repo, w.ID, w.ID, objectionWindowCount(w.CountedDuration))
}

// objectionWindowCount renders how long the owner has to object — the
// window's CountedDuration in the words a notification reads, "4h",
// "1h30m" — never Go's "4h0m0s" with its trailing zero seconds. Every
// config value is whole minutes (objection_window parses as a Go
// duration and the default is 4h), so rounding to the minute loses
// nothing; a hand-built dispatcher's stranger remainder rounds the same
// way.
func objectionWindowCount(d time.Duration) string {
	d = d.Round(time.Minute)
	if d%time.Hour == 0 {
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return strings.TrimSuffix(d.String(), "0s")
}

// post sends alerts to the notifier and, as events, to subscribers.
func (h *Hub) post(alerts []Alert) {
	if h.muted.Load() == 0 {
		Post(h.opts.Notifier, alerts)
	}
	for i := range alerts {
		h.emit(Event{Kind: EventAlert, Text: alerts[i].Text, Alert: &alerts[i]})
	}
}

// ownedAlerts is what a publish alerts, on the hub that owns dispatch
// only, in the order it posts: release_due answers, release runs waiting
// on you, runner-unavailable waits — a pipeline step's or a case's
// supervisor kind's — then toolkit drift.
func (h *Hub) ownedAlerts(ts *toolkit.Snapshot, rs *releases.Snapshot, cases []dispatch.Case) []Alert {
	if !h.ownsDispatch() {
		return nil
	}
	h.alertMu.Lock()
	defer h.alertMu.Unlock()
	var out []Alert
	if h.opts.Dispatcher != nil {
		out = append(out, h.alerter.ReleaseDue(cases)...)
		out = append(out, h.alerter.RunnersDown(h.opts.Dispatcher.RunnersDown())...)
		out = append(out, h.alerter.RunnerUnavailable(cases, h.opts.Now())...)
	}
	if rs != nil {
		out = append(out, h.alerter.ReleasesWaiting(*rs)...)
	}
	if ts != nil {
		out = append(out, h.alerter.Toolkit(*ts)...)
	}
	return out
}

// Snapshot returns the current state.
func (h *Hub) Snapshot() Snapshot {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.snap
}

// publish refreshes the derived fields (fleet state, pipeline stages,
// the plan and queue),
// bumps Seq, and hands the snapshot to every subscriber.
func (h *Hub) publish() {
	h.publishMu.Lock()
	defer h.publishMu.Unlock()

	cur := h.Snapshot()
	var fs *fleet.Snapshot
	if h.opts.Fleet != nil {
		v := h.opts.Fleet.Snapshot()
		fs = &v
	}
	var ts *toolkit.Snapshot
	if t := h.toolkit(); t != nil {
		v := t.Snapshot()
		ts = &v
	}
	var rs *releases.Snapshot
	if h.opts.Releases != nil {
		v := h.opts.Releases.Snapshot()
		rs = &v
	}
	var (
		stages     map[string]dispatch.Stage
		plan       []dispatch.PlanRow
		queue      []dispatch.QueueEntry
		cases      []dispatch.Case
		alertCases []dispatch.Case
		epics      []epic.Epic
		windows    []dispatch.ObjectionWindow
		paused     bool
	)
	if d := h.opts.Dispatcher; d != nil {
		queue = d.Queue()
		cases = d.Cases()
		windows = d.OpenObjectionWindows()
		paused = d.DelegationPaused()
		// supervisor-claude-backend-FR-006: the epic, piece and finding
		// items a Claude failure left waiting ride with the alerts only
		// — they aren't cases the rules raised, so the snapshot's Cases
		// (the TUI's list, writeCases) never sees them.
		alertCases = append(alertCases, cases...)
		alertCases = append(alertCases, d.SupervisorWaits()...)
		epics = d.EpicsWithRuns(cur.Runs)
		if cur.Res != nil {
			stages = make(map[string]dispatch.Stage, len(cur.Res.Items))
			for _, it := range cur.Res.Items {
				stages[it.URL] = d.Stage(it, cur.Runs)
			}
			plan = d.Shown(d.Plan(cur.Res.Items, cur.Runs))
		}
	}

	// WrappingUp projects the live wrap-up markers (FR-005). Read under
	// wrapMu before mu is taken, so the guard's lock never nests and the
	// snapshot can't catch the map mid-mutation; publish replaces the
	// slice wholesale, like every other list field.
	wrapping := h.wrappingRepos()

	h.mu.Lock()
	h.snap.Seq++
	h.snap.Fleet = fs
	h.snap.Toolkit = ts
	h.snap.Releases = rs
	h.snap.Stages = stages
	h.snap.Plan, h.snap.Queue = plan, queue
	h.snap.Cases, h.snap.Epics = cases, epics
	h.snap.ObjectionWindows = windows
	h.snap.DelegationPaused = paused
	h.snap.WrappingUp = wrapping
	snap := h.snap
	h.mu.Unlock()

	defer h.post(h.ownedAlerts(ts, rs, alertCases)) // after the snapshot that shows them

	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	for s := range h.subs {
		// Latest wins: replace an undelivered snapshot rather than block.
		select {
		case s.snaps <- snap:
		default:
			select {
			case <-s.snaps:
			default:
			}
			s.snaps <- snap
		}
	}
}

// emit sends an event to every subscriber, dropping it for one whose
// buffer is full (alerts have already gone to the Notifier).
func (h *Hub) emit(e Event) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	for s := range h.subs {
		select {
		case s.events <- e:
		default:
		}
	}
}

// Subscribe delivers the current snapshot right away, then every later
// one, until ctx ends (both channels are then closed). A slow reader
// skips intermediate snapshots but always gets the newest.
func (h *Hub) Subscribe(ctx context.Context) (<-chan Snapshot, <-chan Event) {
	s := &subscriber{snaps: make(chan Snapshot, 1), events: make(chan Event, 16)}
	h.subsMu.Lock()
	s.snaps <- h.Snapshot()
	h.subs[s] = struct{}{}
	h.subsMu.Unlock()
	go func() {
		<-ctx.Done()
		h.subsMu.Lock()
		delete(h.subs, s)
		close(s.snaps)
		close(s.events)
		h.subsMu.Unlock()
	}()
	return s.snaps, s.events
}

// toolkitBox holds the toolkit in an atomic.Value (one concrete type).
type toolkitBox struct{ t Toolkit }

// toolkit is the toolkit in effect, nil when it is off.
func (h *Hub) toolkit() Toolkit {
	b, _ := h.tk.Load().(toolkitBox)
	return b.t
}

// lateToolkit turns the toolkit on once its manifest appears, when it
// was off at start for want of one. Only the hub that owns dispatch runs
// it, as at start.
func (h *Hub) lateToolkit(ctx context.Context) {
	if h.opts.LateToolkit == nil || h.toolkit() != nil || !h.ownsDispatch() {
		return
	}
	t := h.opts.LateToolkit(h.Config())
	if t == nil {
		return
	}
	h.tk.Store(toolkitBox{t})
	go t.Run(ctx)
	h.emit(Event{Kind: EventNotice, Text: "toolkit: its manifest appeared; the toolkit is on"})
	h.publish()
}

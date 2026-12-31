// Package dispatch launches autonomous opencode (uf) agent sessions against
// ghws checkouts: it infers the task a dashboard row implies, preflights the
// workspace (busy session, dirty tree, upstream sync), starts a detached
// `opencode run` (or, in TUI mode, an interactive opencode TUI; see tui.go)
// with the autonomy agent, and tracks outcome in a state file.
// Dispatch targets live on the hub or on configured remote machines (herdr
// workers reached over ssh); placement is capacity-based across machines.
package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/jflowers/gh-hud/internal/atomicfile"
	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/lean"
	"github.com/jflowers/gh-hud/internal/model"
)

// Task is a dispatchable agent task kind.
type Task string

const (
	TaskRebase   Task = "rebase"   // PR has merge conflicts
	TaskCI       Task = "ci"       // PR checks failing
	TaskFeedback Task = "feedback" // change requests on my PR
	TaskReview   Task = "review"   // my review requested
	TaskIssue    Task = "issue"    // implement an issue
)

// onPRHead reports whether the task works on the PR's own branch, so the
// agent starts with the PR head checked out rather than the default branch.
func (t Task) onPRHead() bool {
	return t == TaskRebase || t == TaskCI || t == TaskFeedback
}

// TaskOrder is the priority order tasks are offered/dispatched in.
var TaskOrder = []Task{TaskRebase, TaskCI, TaskFeedback, TaskReview, TaskIssue}

// InferTasks returns the agent tasks implied by the item's signals, most
// urgent first.
func InferTasks(it model.Item) []Task {
	var tasks []Task
	if it.Kind == model.KindPR {
		if it.Merge == "⚠️" {
			tasks = append(tasks, TaskRebase)
		}
		if ciMatters(it) {
			tasks = append(tasks, TaskCI)
		}
		if it.Cats&model.CatMy != 0 && feedbackDue(it) {
			tasks = append(tasks, TaskFeedback)
		}
		if it.Cats&model.CatQueue != 0 && !appReviewsMine(it) {
			tasks = append(tasks, TaskReview)
		}
	}
	if it.Kind == model.KindIssue {
		tasks = append(tasks, TaskIssue)
	}
	return tasks
}

// appReviewsMine reports whether the item is my PR in a model.ReviewAppOrgs
// org: the org's review app reviews it, so gh-hud never does, and its
// feedback has no round limit.
func appReviewsMine(it model.Item) bool {
	return it.Kind == model.KindPR && mine(it) && it.InReviewAppOrg()
}

// noRoundLimit reports whether task runs on it for as many rounds as it
// takes, whatever its round limit: feedback on my PR in a review-app org
// (the app reviews every push), a review of a PR in a
// model.ReviewerBoundOrgs org, where a maintainer who has reviewed a PR
// sees it through, and a review someone asked you for (asked), each ask
// answered by your review.
func noRoundLimit(task Task, it model.Item) bool {
	if appReviewsMine(it) {
		return true
	}
	if asked(task, it) {
		return true
	}
	return task == TaskReview && it.Kind == model.KindPR &&
		model.RepoOwnedByOneOf(it.Repo, model.ReviewerBoundOrgs)
}

// errAppReviews refuses an auto review of my PR where the org's review
// app reviews it. A review you start by hand still runs.
var errAppReviews = errors.New("the org's review app reviews your PRs here; gh-hud doesn't")

// taskConfig is task's config for it, its by_label rule applied (rule is
// the matching label, "" for none); ok is false when there's no command.
func taskConfig(tasks map[string]config.TaskConfig, task Task, it model.Item) (tc config.TaskConfig, rule string, ok bool) {
	tc, ok = tasks[string(task)]
	if !ok {
		return tc, "", false
	}
	tc, rule = tc.ForLabels(it.Labels)
	return tc, rule, tc.Command != ""
}

// autoWants reports whether a task's auto settings cover the item: auto
// on, the repo owner in orgs, the item yours when mine is set, and not a
// chore PR. Chores can still be dispatched by hand. A review someone asked
// you for (asked) needs only auto on and the repo outside exclude_repos,
// chore or not.
func autoWants(tc config.TaskConfig, task Task, it model.Item) bool {
	if asked(task, it) {
		return tc.Auto && !tc.Excludes(it.Repo)
	}
	return tc.AutoFor(it.Repo) && (!tc.Mine || mine(it)) && !it.IsChore()
}

// asked reports whether task is a review someone with triage access or
// more asked you for by mentioning you or requesting your review
// (model.ReviewAsk). Each ask is
// answered by your review, so it has no round limit.
func asked(task Task, it model.Item) bool {
	return task == TaskReview && it.Asked()
}

// mine reports whether the item is yours for a task's `mine` limit: a PR
// you opened, or an issue assigned to you (not one that only mentions you).
func mine(it model.Item) bool {
	if it.Kind == model.KindIssue {
		return it.Tagged
	}
	return it.Cats&model.CatMy != 0
}

// MenuTasks is InferTasks plus tasks offered only on request: a review of
// my own PRs. /uf.review-pr posts a self-review as a COMMENT, since GitHub
// rejects approving your own PR; in model.BotOrgs the poster is the bot (see
// identity.go), so its real verdict is posted, and those PRs also reach
// the Queue.
func MenuTasks(it model.Item) []Task {
	tasks := InferTasks(it)
	// Any failing check can be handed to an agent by hand, required or not.
	if it.Kind == model.KindPR && it.CI == model.CIFail && !slices.Contains(tasks, TaskCI) {
		tasks = append(tasks, TaskCI)
	}
	if it.Kind == model.KindPR && it.Cats&model.CatMy != 0 && !appReviewsMine(it) && !slices.Contains(tasks, TaskReview) {
		tasks = append(tasks, TaskReview)
	}
	return tasks
}

// Record is one dispatched agent, persisted in state.json.
type Record struct {
	Task      Task
	Ref       string // owner/repo#N
	Repo      string
	Num       int
	Dir       string // checkout directory (remote absolute path for remotes)
	Workspace string
	Machine   string `json:"machine,omitempty"` // herdr machine label ("" = local hub)
	PID       int
	// ProcStart is the raw process start-time token (on Linux, the
	// `starttime` ticks from /proc/<pid>/stat, field 22) captured with
	// PID at launch, so a hub that restarted mid-run can confirm the PID
	// still names the same process before reaping it. Zero — a failed
	// capture, or a record that predates the field — means unverified,
	// and the fail-closed reap rule (FR-003) governs it. Optional on the
	// wire: state without it loads, and a hub that doesn't know it
	// ignores it.
	ProcStart   uint64 `json:"procStart,omitempty"`
	Log         string
	Title       string
	StartedAt   time.Time
	ExitCode    *int
	Stash       string // stash label created by preflight, if any
	Fingerprint string // task|ref|updatedAt — re-arms auto-dispatch
	Auto        bool
	Runner      string // "local" | "herdr" ("" = legacy local)
	Agent       string `json:"agent,omitempty"` // lean agent that ran it (lean.go); "" = opencode
	WSID        string // herdr workspace id (herdr runner)
	PaneID      string // herdr pane id (herdr runner)
	AgentName   string // herdr agent name (herdr runner)
	// TUI mode (see tui.go): the agent runs as an interactive TUI and
	// completion comes from herdr state instead of a process exit.
	Mode      string `json:"mode,omitempty"`       // "tui"; "" = headless run
	Worked    bool   `json:"worked,omitempty"`     // TUI seen working or blocked
	SessionID string `json:"session_id,omitempty"` // opencode session (TUI mode)
	// Major is the opencode major the run launched as (1 or 2); zero —
	// records that predate v2 support — reads as 1. It picks the
	// completion semantics: a v2 run finishes only once its subagents
	// are finished too (FR-008), a v1 run keeps its pane-idle
	// completion (FR-009).
	Major int `json:"major,omitempty"`
	// OrphanBound caps how long a v2 run stays live on a subagent
	// liveness read that cannot be made (FR-008); zero uses the
	// default. Validated at dispatch setup, before the run starts.
	OrphanBound time.Duration `json:"orphan_bound,omitempty"`
	FinishedAt  *time.Time    `json:"finished_at,omitempty"` // TUI finished (outcome may be unknown)
	// FinishError is why a finished TUI's outcome could not be read
	// (ExitCode stays nil).
	FinishError string `json:"finish_error,omitempty"`
	// Outcome detail and after-run inspection (see finish.go).
	FailReason  string `json:"fail_reason,omitempty"`  // why the run failed
	HumanNeeded bool   `json:"human_needed,omitempty"` // the agent handed a decision to a person
	// Basis is what a ci run started from, Finding what it found, while
	// it's recorded, and FindingNote why there is none; FindingRead says
	// the finding was settled (stated, refused or read by the supervisor)
	// and FindingLog is the supervisor's log (findings.go).
	Basis       *FindingBasis `json:"basis,omitempty"`
	Finding     *Finding      `json:"finding,omitempty"`
	FindingNote string        `json:"finding_note,omitempty"`
	FindingRead bool          `json:"finding_read,omitempty"`
	FindingLog  string        `json:"finding_log,omitempty"`
	// Cancelled: you cancelled the run (cancel.go); it counts as failed and
	// its checkout's uncommitted changes were discarded.
	Cancelled bool `json:"cancelled,omitempty"`
	// Moot is why the run was cancelled as no longer needed (moot.go); ""
	// for a run you cancelled or one that wasn't.
	Moot string `json:"moot,omitempty"`
	// Start is the PR's state when the run started (moot.go).
	Start     *StartState `json:"start,omitempty"`
	Summary   string      `json:"summary,omitempty"`    // the agent's final message
	StartHead string      `json:"start_head,omitempty"` // HEAD when the agent started
	Branch    string      `json:"branch,omitempty"`     // branch left checked out
	Left      []string    `json:"left,omitempty"`       // leftovers: uncommitted/unpushed work
	// Backup is where upkeep saved the leftovers when it cleaned the
	// checkout ("origin/wip/<label>/...", upkeep_backup.go).
	Backup       string     `json:"backup,omitempty"`
	Pushed       []string   `json:"pushed,omitempty"`        // commits pushed during the run
	Cleaned      bool       `json:"cleaned,omitempty"`       // returned to the default branch
	InspectError string     `json:"inspect_error,omitempty"` // inspection could not run
	InspectedAt  *time.Time `json:"inspected_at,omitempty"`
	// IndexHealth is the checkout's Dewey index health after a clean run
	// (deweyhealth.go): "ok", "reindex needed: <reasons>", "check failed:
	// <err>", a machine problem, or a skip. "" when the checkout isn't a
	// Dewey vault or the run left work behind.
	IndexHealth string `json:"index_health,omitempty"`
	// Arm is the run's arm in the ripwire trial ("control" or "ripwire",
	// ripwire.go); "" when it wasn't in the trial. Ripwire is the
	// machine's ripwire version then, LegendSeen whether its opencode
	// legend-seen plugin was installed.
	Arm        string `json:"arm,omitempty"`
	Ripwire    string `json:"ripwire,omitempty"`
	LegendSeen bool   `json:"legend_seen,omitempty"`
	// Usage is what the run and its subagents spent, read from their
	// opencode sessions when it finished (usage.go); nil for lean runs
	// and runs whose session couldn't be read.
	Usage *RunUsage `json:"usage,omitempty"`
	// Trial is the ripwire trial's check on the run's work: what a review
	// run posted, and whether a feedback or issue run's work landed
	// (trialcheck.go); nil outside the trial and until known.
	Trial *TrialCheck `json:"trial,omitempty"`
	// Opencode is the machine's `opencode --version` when the run started
	// (as last polled, see opencodeVersion); "" when unknown.
	Opencode string `json:"opencode,omitempty"`
	// Harness is what ran the run: HarnessOpencode or HarnessLean; ""
	// only on a record from before the field (run-record-harness).
	Harness string `json:"harness,omitempty"`
	// Model is the model the run used: opencode's from its session,
	// a lean run's from its log's init event; "" when unknown.
	Model string `json:"model,omitempty"`
	// Result is how the run ended: "done", "nothing" (a lean run's task
	// needed no change) or "failed"; "" while running or when unknown.
	Result string `json:"result,omitempty"`
	// PR is the pull request the run opened or pushed to; 0 for none or
	// unknown.
	PR int `json:"pr,omitempty"`
	// EndHead is HEAD after the run (40 hex), before any cleanup.
	EndHead string `json:"end_head,omitempty"`
	// Round is the feedback-triage round the hub wrote for a lean
	// feedback run (lean_pr.go); 0 otherwise.
	Round int `json:"round,omitempty"`
	// DispatchCorrelation is, for a feedback run, the correlation id of
	// the review dispatch it answered, read at launch from the newest
	// review dispatch artifact for the PR in its checkout; "" when none
	// was there.
	DispatchCorrelation string `json:"dispatch_correlation,omitempty"`
	// Epic is, for a run on an approved epic's piece or its PR, the
	// epic's ref whose pipeline started it, Pipeline that pipeline's
	// name, and PipelineReason why it was chosen — "label:<label> →
	// <pipeline>", "org:<org> → <pipeline>" or "default" (pipelines.go);
	// "" otherwise.
	Epic           string `json:"epic,omitempty"`
	Pipeline       string `json:"pipeline,omitempty"`
	PipelineReason string `json:"pipeline_reason,omitempty"`
	// Prompt is, for a lean run, its prompt file and a short hash of the
	// full prompt text; "" for opencode runs.
	Prompt string `json:"prompt,omitempty"`
	// PieceVerdict and PieceVerdictWhy are the supervisor's verdict on a
	// piece run that left no PR, kept here because the epic keeps only
	// its latest report per piece.
	PieceVerdict    string `json:"piece_verdict,omitempty"`
	PieceVerdictWhy string `json:"piece_verdict_why,omitempty"`
	// Unread: the outcome couldn't be read because the machine didn't
	// answer; it's read again later (reread.go), RereadTries times so far.
	Unread      bool       `json:"unread,omitempty"`
	RereadTries int        `json:"reread_tries,omitempty"`
	RereadAfter *time.Time `json:"reread_after,omitempty"`
}

// Session is an opencode session running under the ghws root, joined with
// gh-hud dispatch knowledge.
type Session struct {
	ID        string
	Title     string
	Directory string
	UpdatedAt time.Time
	Running   bool   // dispatched by gh-hud, process still alive
	Failed    bool   // dispatched by gh-hud, exited non-zero
	Unknown   bool   // dispatched TUI finished but its outcome could not be read
	Note      string // why the outcome is unknown
	Task      Task
	Log       string
	Workspace string
	Ref       string
	Machine   string // herdr machine label ("" = local hub)
	State     string // herdr agent_status for live agents; "working" for a live lean run
	PaneID    string // herdr pane hosting the agent
	WSID      string // herdr workspace
	Blocked   bool   // herdr agent is waiting for input (approval/question)
	// BlockedSince is when gh-hud first saw the agent blocked (zero when
	// not blocked or not yet observed).
	BlockedSince time.Time
	RunID        string // the dispatch record behind the session (see Runs)
}

// Options configures a Dispatcher.
type Options struct {
	Root          string // ghws root; sessions outside it are ignored
	Agent         string // opencode agent for headless runs (default "autonomy")
	MaxConcurrent int    // the hub's slots (default 2)
	// NoHubSlots is max_concurrent = 0: the hub takes no dispatch, and
	// MaxConcurrent stays 0 instead of defaulting to 2.
	NoHubSlots bool
	BusyWindow time.Duration // a foreign session newer than this blocks dispatch
	Dirty      string        // refuse | stash | stash-tracked
	Tasks      map[string]config.TaskConfig
	// Agents are the lean agents, by name (lean.go).
	Agents map[string]config.AgentConfig
	// Comments are the comment commands ([comments.<name>], comments.go).
	Comments map[string]config.CommentConfig
	StateDir string // default ~/.local/state/gh-hud
	WatchCmd string // template with {log} {session} {dir}
	// Dirs are workspace repo dirs to scan for opencode sessions; opencode
	// lists sessions per project, so each checkout dir must be queried from
	// itself. Empty means only the current directory's project is visible.
	Dirs []string
	// Runner selects the dispatch runner: "herdr" (default) or "local".
	Runner string
	// Mode is the default dispatch mode on every machine: "run" (headless
	// opencode run, default) or "tui" (interactive TUI in the herdr pane,
	// herdr runner only). Machine.Mode overrides it per machine.
	Mode          string
	HerdrWatchCmd string // template with {workspace} {pane} {machine}
	// TUIPort is the port a dispatched TUI listens on. 0 — what
	// production passes — picks a random port in the dispatch range
	// (tuiPort); any other value pins it. That pin is the injection
	// seam of design D4 (test-dispatch-against-a-pinned-opencode): a
	// parameter on Options, never a package var, and production never
	// reads a test-only env var to fill it.
	TUIPort int
	// Machines are remote dispatch workers (herdr-managed). Empty keeps
	// the historic hub-only behavior.
	Machines []Machine
	// First names machines ("hub" for the hub) that come first in line
	// for new dispatches, in this order, when the running-agent counts
	// tie. Others follow in the default order: the hub, then Machines.
	First []string
	// LocalLabels and LocalExcludeLabels are the hub machine's placement
	// rules by item label (top-level labels and exclude_labels; see
	// Machine.Labels).
	LocalLabels        []string
	LocalExcludeLabels []string
	// LocalIndex is the hub's ghws workspace index, used for placement.
	// New keeps only its fleet checkouts (Orgs).
	LocalIndex *ghws.Index
	// Rediscover rescans the hub's ghws root. When set, the hub's index
	// is refreshed like a remote machine's (remoteIndexTTL), so a
	// checkout ghws adds after start (a repo newly listed in an org's
	// .ghws.toml) is placed into without a restart; LocalIndex is the
	// start's index, and the last good one is kept when a rescan fails.
	// Nil keeps LocalIndex for the dispatcher's life.
	Rediscover func() (*ghws.Index, error)
	// Orgs are the fleet's orgs (the top-level orgs). gh-hud reads and
	// changes only fleet checkouts, their org@label instances
	// (ghws.InFleet), on every machine: the hub's index, every remote
	// scan and the Dewey vault list are cut down to them (#157). Empty:
	// any instance. The one exception is upkeep on the workers, which also
	// keeps the fleet orgs' plain dirs current (ghws.IsPlain): ghws clones
	// new instances from them. They're never dispatch targets.
	Orgs []string
	// InstancesOnly restricts dispatch targets to @ instance workspaces
	// (base workspaces are human-only). The fleet scope (Orgs) already
	// holds only instances, so it no longer changes anything.
	InstancesOnly bool
	// Overlays maps a stealth overlay's repo, lowercased, to the repo its
	// checkouts are linked into ([[overlays]]): an issue in the overlay's
	// repo runs in a checkout of that repo (placeRepo).
	Overlays map[string]string
	// LearningsPR opens a chore PR with a checkout's untracked dewey
	// learnings after a clean run, and one per stealth overlay with the
	// overlay's (learnings.go).
	LearningsPR bool
	// AutoMerge says where to turn on auto-merge (automerge.go).
	AutoMerge config.AutoMergeConfig
	// RipwireTrial is [ripwire_trial] (ripwire.go).
	RipwireTrial config.RipwireTrialConfig
	// Supervisor configures the supervisor agent (supervisor_run.go).
	Supervisor config.SupervisorConfig
	// Epics bounds the work started on approved epics (epic_run.go).
	Epics config.EpicsConfig
	// HumanGate is the label that keeps agents and auto-merge off an item
	// ("" = none).
	HumanGate string
	// Branches turns on the hub's own branch pruning (branches.go).
	Branches config.BranchesConfig
	// DeweyReindex is what the after-run Dewey index check does with a
	// checkout that needs a reindex: "report" (default) records it,
	// "auto" also reindexes it (deweyreindex.go), "off" skips
	// the check.
	DeweyReindex string
	// DeweyReindexTimeout is [dispatch] dewey_reindex_timeout: how long
	// one vault's reindex may run on its machine (0 = the
	// default, config.DefaultDeweyReindexTimeout).
	DeweyReindexTimeout time.Duration
	// LeanMaxRun is [dispatch] lean_max_run: how long a lean run may
	// take before it is stopped (0 = the default,
	// config.DefaultLeanMaxRun).
	LeanMaxRun time.Duration
	// Upkeep is what the idle fleet checkouts' upkeep does (upkeep.go):
	// "report" (default) records what it would do, "auto" does it,
	// "off" skips it.
	Upkeep string
	// KeepBackups is how long branch pruning keeps upkeep's wip/ and
	// backup/ branches on the forks (upkeep_prune.go); 0 is 14 days.
	KeepBackups time.Duration
	// KeepSessions is how long upkeep keeps each machine's opencode
	// sessions after their last update (upkeep_opencode.go); 0 keeps
	// them all.
	KeepSessions time.Duration
	// Logf writes the dispatcher's log lines (log.Printf when nil): a
	// seam for callers outside this package, which cannot reach the
	// unexported logf field, to supply the log destination — the hub's
	// end-to-end test captures lines through it instead of swapping the
	// process-wide standard logger. Unset, the dispatcher logs through
	// the standard logger exactly as before.
	Logf func(format string, args ...any)
}

// Dispatcher launches and tracks agent sessions.
type Dispatcher struct {
	opts    Options
	mu      sync.Mutex
	records []Record
	// hubStartTime is when New built this hub: records with StartedAt before it are from a previous hub incarnation.
	hubStartTime time.Time

	cacheMu     sync.Mutex
	agentsCache map[string]agentSnapshot // machine key → live agents
	agentsAt    time.Time
	reachCache  map[string]bool // machine label → herdr-reachable; nil until probed
	reachAt     time.Time
	// reachProbe runs `herdr machine status --json` for reachability (a
	// hook for tests; nil runs herdr). ok = false: the probe said nothing
	// about the machines (the caller's deadline cut it short).
	reachProbe   func(ctx context.Context) (reach map[string]bool, ok bool)
	indexCache   map[string]indexEntry // machine label → ghws index
	indexLoading map[string]bool
	// local is the hub's own ghws index (localindex.go), refreshed
	// through Options.Rediscover under localMu.
	localMu sync.Mutex
	local   indexEntry
	// ocVersions are each principal's opencode version (machine+user
	// key → answer; ocversion.go), guarded by cacheMu like the other
	// caches. ocLocalBusy marks the hub's probe in flight; ocLocal runs
	// it, and ocRemote runs a remote's point-of-use probe (hooks for
	// tests; nil runs the real probe).
	ocVersions  map[string]ocVersionEntry
	ocLocalBusy bool
	ocLocal     func(ctx context.Context) (string, error)
	ocRemote    func(ctx context.Context, m Machine) (string, error)
	// scanHook stands in for scanRemote (a hook for tests).
	scanHook func(ctx context.Context, m Machine, version bool) (*ghws.Index, string, bool, error)

	scanMu   sync.Mutex
	scans    map[string]sessionScan // checkout dir → last good session listing
	scanning map[string]bool        // checkout dir → listing in flight

	drainMu  sync.RWMutex
	drainSet map[string]bool // machine keys receiving no new placements

	// Guarded by mu (see tui.go).
	blockedSince map[string]time.Time // machine|pane → first seen blocked
	tuiBusy      map[string]bool      // machine|pane → TUI goroutine in flight
	// subagentSince/subagentBusy track v2 subagent liveness reads
	// (FR-008, v2finish.go): a run whose pane is idle stays live while
	// a subagent session reports work, and a read that cannot be made
	// costs the run only until its orphan bound elapses.
	subagentSince map[string]time.Time // machine|pane → first unreadable liveness read
	subagentBusy  map[string]bool      // machine|pane → liveness read in flight
	// gateSignal broadcasts gate and finish state changes so tests
	// synchronize on it (check-then-select) instead of sleep-polling
	// (see signalGate in v2finish.go); created by New, nil-safe to signal.
	gateSignal chan struct{}
	// subagentsActive reads whether any subagent session under a run's
	// session id is still working (v2, FR-008). A nil seam falls back
	// to the pane-idle completion — v1 semantics — so a zero-value
	// Dispatcher behaves as before.
	subagentsActive func(ctx context.Context, m Machine, dir, id string) (bool, error)
	// interruptV2 stops a session on the v2 server (the cancellation a
	// hung subagent gets at its run's orphan bound); nil skips it.
	interruptV2 func(ctx context.Context, m Machine, dir, id string) error
	// v2ConfinementProbe runs the confinement scenarios against one
	// binary (FR-007); nil uses the pinned probe (probeV2Confinement).
	v2ConfinementProbe func(ctx context.Context, bin string) (v2ConfinementVerdict, error)
	// v2ProbeCache holds confinement verdicts keyed
	// machine|binary-path|probed-version — the version a swap at the
	// same path changes — guarded by mu alongside the records it
	// refuses dispatches for.
	v2ProbeCache map[string]v2ProbeEntry
	leanOwned    map[string]bool      // run ID → a goroutine here finishes it (lean.go)
	leanProbing  map[string]bool      // run ID → a remote lean run's probe is out (lean.go)
	leanProbed   map[string]time.Time // run ID → when its last probe went out
	leanTermed   map[string]time.Time // run ID → when a lean run past its cap, or cancelled on the hub, was first sent SIGTERM

	// timing bounds the TUI dispatch waits (tui.go): zero fields resolve
	// to the production defaults (tuiWaits), so a test shortens the
	// refusal waits on its own dispatcher without shared mutable state.
	timing tuiTiming

	// leanStartWait is how long a remote launcher has to write its process
	// group; leanProbeEvery is how often a remote lean run is asked
	// whether it's still going; leanKillGrace is how long a lean run
	// has between SIGTERM and SIGKILL (lean.go). Fields, not package
	// vars, so a test tunes its own dispatcher without racing the reaper.
	leanStartWait  time.Duration
	leanProbeEvery time.Duration
	leanKillGrace  time.Duration
	// bgctx is the parent of the contexts that outlive a request (a remote
	// lean probe, the cancel watcher); bgcancel stops it when Close runs.
	// A zero-value Dispatcher falls back to context.Background (bgCtx).
	bgctx    context.Context
	bgcancel context.CancelFunc

	// graphql runs auto-merge's mutations (a hook for tests).
	graphql func(ctx context.Context, query string, vars map[string]any) error
	// choreFiles checks a chore PR's (learnings, toolkit) files, and
	// approve approves it as the bot (hooks for tests).
	choreFiles func(ctx context.Context, k choreKind, it model.Item) error
	approve    func(ctx context.Context, k choreKind, it model.Item) error
	// rerun re-runs the cancelled workflow runs on a repo's commit and
	// returns how many (a hook for tests).
	rerun func(ctx context.Context, repo, sha string) (int, error)
	// Guarded by mu: the state auto-merge last acted on, per PR.
	mergeTried map[string]string

	// leanReady and leanPull check a lean agent's login and the pull
	// request it names (hooks for tests; nil uses the real ones).
	leanReady func(ctx context.Context, m Machine) error
	leanPull  func(ctx context.Context, repo string, pr int) (lean.Pull, string, error)
	// leanTriage reads what a lean feedback run's artifact step checks
	// on GitHub (lean_pr.go; the zero value reads GitHub).
	leanTriage triageGitHub
	// export returns a session's transcript export, run with the argv the
	// principal's opencode major demands (exportSessionVersioned; stubbed
	// in tests).
	export func(ctx context.Context, m Machine, dir, id string) (string, error)
	// listSessions lists a checkout's opencode sessions, decoded for the
	// principal's opencode major (listSessionsVersioned; a hook for tests).
	listSessions func(ctx context.Context, m Machine, dir string) ([]rawSession, error)
	// sessionListOut runs `opencode session list` and returns its raw JSON
	// output before decoding (sessionListOut; a hook for tests, so tests
	// drive the version-dispatched read itself).
	sessionListOut func(ctx context.Context, m Machine, dir string, major int) (string, error)
	// sessionTree lists every session under a run's (sessionTree in
	// usage.go; stubbed in tests).
	sessionTree func(ctx context.Context, m Machine, dir, id string) ([]string, error)
	// usageBudget caps the usage walk's time inside the finish envelope
	// (usage.go); 0 means maxUsageBudget.
	usageBudget time.Duration

	botWarned map[string]bool // refs already reported as missing the bot token
	// Guarded by mu: auto dispatches that failed, per ref (autoBackoff).
	autoFails map[string]autoFail
	capNoted  map[string]bool // task|ref already reported as out of rounds

	// Coordination (coord.go). claims and stateMod are guarded by mu.
	claims map[string]string // ref|… and dir|… → the dispatch holding them
	// starting is, per machine key, the refs reserved there and not yet
	// released, in the order they reserved (reserve, startsAhead).
	starting map[string][]string
	stateMod time.Time // state.json mtime at the last load or save
	ownMu    sync.Mutex
	closing  bool // guarded by ownMu: stopping, so no launch and no new lock (Drain)
	// optsMu guards opts, which SetOptions swaps on a config reload; read
	// it through o(). retired are machines a reload removed, kept so runs
	// already on them stay reachable.
	optsMu  sync.RWMutex
	retired []Machine

	lock   *os.File   // held dispatch.lock; nil in a follower
	autoMu sync.Mutex // one auto pass at a time
	train  *trainPlan // guarded by mu: merge order from the latest refresh (train.go)
	// baseBroke is guarded by mu: repo → checks seen failing on its base
	// branch that some PR of yours still fails (train.go noteBaseLocked).
	baseBroke map[string]map[string]bool
	queue     []QueueEntry // guarded by mu: tasks you queued (queue.go)
	queueMod  time.Time    // queue.json mtime at the last load or save

	// Refresh diagnostics and the queued-missing edge state
	// (log-queued-item-missing-from-refresh), guarded by mu.
	// lastRefreshErrors and lastRefreshCutShort are a defensive copy of
	// the last fetch's FetchResult.Errors / CutShort
	// (RecordRefreshDiagnostics), kept so a queued item missing from that
	// refresh can name that refresh's incompleteness as context.
	// queueMissingLogged holds the QueueEntry.key() values (task|ref)
	// already logged missing — once per edge, not every pass — and is
	// created lazily at its first write, like autoFails. The string key
	// cannot collide: task names are menu-validated and refs are validated
	// owner/repo#N, so neither side contains |; any future entry-creation
	// path must keep that true, or key this map by a struct instead. All
	// of it is memory-only, like autoFails: a restart re-logs a
	// still-missing entry once, which the design accepts.
	lastRefreshErrors   []model.SectionError
	lastRefreshCutShort []model.SectionCut
	queueMissingLogged  map[string]bool

	// skips are the auto steps you skipped (cancel.go), guarded by mu;
	// skipsMod is skips.json's mtime.
	skips    []SkipEntry
	skipsMod time.Time
	// decisions are the supervisor's accepted decisions (supervisor.go),
	// guarded by mu; decisionsMod is decisions.json's mtime.
	decisions    []Decision
	decisionsMod time.Time
	// pendingDecisionLogs are the settlements whose decision log append
	// failed transiently (decision_log.go), guarded by mu; the next
	// append or supervisor pass retries them, bounded by
	// maxPendingDecisionLogs. In-memory only — a crash drops what never
	// reached the file, which the buffer accepts: the live state still
	// records the settlement itself, and the log only loses the entry
	// the failed write already failed to write.
	pendingDecisionLogs []DecisionLogEntry
	// proposals are the supervisor agent's answers (supervisor_run.go),
	// guarded by mu; proposalsMod is proposals.json's mtime and supRunning
	// the cases with a run in flight. supWaiting holds the cases whose
	// run couldn't run (FR-005): the harness failed, the case waits.
	proposals    []Proposal
	proposalsMod time.Time
	supRunning   map[string]bool
	supWaiting   map[string]supWait
	// supItemWaiting holds the items a Claude harness failure left
	// waiting (FR-005) — an epic's read, a piece's review, a finding's
	// read — keyed supItemKey(kind, ref), under the same memory-only
	// contract as supWaiting above: a restart loses them, and each
	// flow's next attempt either re-waits or answers. Cases and items
	// are keyed apart because an item is not a case the rules raised:
	// its wait never enters Cases(), it surfaces through
	// SupervisorWaits() for the hub's alert.
	supItemWaiting map[string]supItemWait
	supNotes       []string
	// findingReviewing is the ci runs the supervisor is reading, by run id
	// (findings.go).
	findingReviewing map[string]bool
	// delegation groups the delegated-decision state (specs/259, issue
	// #1035): the convene allowlist, the cap ledgers, the emergency
	// brake, the clock and zone the caps count in, the objection windows
	// and the window-opened notify hook — one struct so every method
	// that reads or moves any of it shares one seam. The struct's own doc
	// names each member's contract; the grouping nests the state one
	// level deeper and changes neither the locks that guard it nor the
	// files that persist it.
	delegation delegation
	// supervisorRun runs one supervisor agent and returns its output; a
	// test hook (nil uses runOpencodeSupervisor).
	supervisorRun func(ctx context.Context, spec supervisorSpec) ([]byte, error)
	// reviewFiled is called when a review-reply run goroutine has filed
	// its case's proposal, with d.mu held — a test hook (nil is a no-op),
	// the same seam as supervisorRun, so a gated test waits on a channel
	// instead of polling for the run to end. Holding the lock across the
	// call is what orders a waiting test's next read after the filing;
	// the hook must not call back into d.
	reviewFiled func()
	// supervisorClaudeRun runs one Claude Code supervisor run and
	// returns its stream; a test hook (nil uses runClaudeSupervisor).
	supervisorClaudeRun func(ctx context.Context, spec claudeSupervisorSpec) ([]byte, error)
	// supWaited, when non-nil, receives the id of each case whose run
	// ended waiting on the owner (FR-005): a buffered send inside
	// waitSupervisorFailure, dropped when nobody reads, fired after the
	// wait is recorded under mu. A hook for tests (waiting()) so they
	// synchronize on the record instead of polling the snapshot; nil in
	// production.
	supWaited chan string
	// caseGitHub runs the case actions' GitHub side effects
	// (supervisor_execute.go): re-runs, re-checks, comments. A hook for
	// tests (T010's fake); nil falls back to the real client.
	caseGitHub caseGitHub
	// caseNoopGitHub is the noop_push backend (supervisor_execute.go):
	// like caseGitHub, a hook a test stands a fake in; nil composes the
	// bot's own client, so a live hub pushes the empty commit as the
	// bot account (identity.go), never as the operator.
	caseNoopGitHub caseNoopGitHub
	// caseDispatch starts a case action's agent on the existing
	// mechanism (supervisor_execute.go, T027): the same seam shape as
	// the two above — a hook a test stands a fake in (research.md's
	// Decision 10), nil running the real dispatch by hand
	// (caseDispatchStart, supervisor_execute.go).
	caseDispatch func(ctx context.Context, task Task, it model.Item) (Record, error)
	// execBusy is the set of case actions a tap or an undo window holds
	// the execution claim on — first tap wins (FR-019,
	// supervisor_execute.go); execMu guards it.
	execMu   sync.Mutex
	execBusy map[execKey]bool
	// The undo window (#322, FR-010; supervisor_execute.go): pending
	// holds each open window, keyed case_id:action_index (execKey) —
	// in-memory and transient, never serialized: a crash drops it,
	// which is acceptable, since the side effect it was holding never
	// committed and the owner can tap again. pendingDone holds how the
	// last window on each pair landed — the record FR-010's expiry
	// re-validation owes (a superseded side effect is recorded, not
	// merely skipped). pendingMu guards both, and it is the outermost
	// lock a window holds: Cases() (mu) runs inside the pending
	// critical section, so nothing may take pendingMu while holding
	// those.
	pendingMu   sync.Mutex
	pending     map[execKey]*PendingAction
	pendingDone map[execKey]ExecutionResult
	// epics are the enrolled epics (epics.go), guarded by mu; epicsMod is
	// epics.json's mtime, epicReading the epics being read, epicChecking a
	// status refresh in flight.
	epics []epic.Epic
	// relSrc is where release_due cases come from (release_due.go);
	// releaseAsk stands in for askAgent on them in tests. snoozesBad is why
	// the snoozes file last couldn't be read, already logged; logf stands
	// in for log.Printf in tests — set directly in this package, or
	// through Options.Logf at New from outside it. snoozeMu serializes
	// SnoozeRelease's read and write of the snoozes file, which it does
	// outside mu (#563); it is taken before mu, never while holding it.
	// snoozeIO, when set, is called before each of those file steps, so a
	// test can check what is held during them.
	relSrc ReleaseSource
	// rollSrc is where the rolled-out leg of an epic's outcome comes
	// from (epic_stall.go); nil when the toolkit is off.
	rollSrc      RolloutSource
	snoozesBad   string
	snoozeMu     sync.Mutex
	snoozeIO     func(step string)
	logf         func(format string, args ...any)
	releaseAsk   func(ctx context.Context, kind, repo, title, brief, id string, useSchema bool, check func(out []byte) error) (agentRun, error)
	epicsMod     time.Time
	epicReading  map[string]bool
	epicChecking bool
	// epicWork tracks the epic goroutines (reads, status checks, piece
	// reviews), so a test can wait for them before its temp dirs go.
	epicWork  sync.WaitGroup
	epicNotes []string
	// runnersDown are the pipeline steps whose runner can't run, by ref
	// and step (pipelines.go).
	runnersDown   map[string]RunnerDown
	epicFailed    map[string]string // piece ref → the start error last announced
	epicReviewing map[string]bool   // pieces whose last run the supervisor is reviewing
	// fullsend are the /fs-code runs on epic pieces (epic_fullsend.go),
	// guarded by mu; fullsendMod is fullsend-runs.json's mtime.
	fullsend    []fullsendRun
	fullsendMod time.Time
	// viewer is your GitHub node ID, read once to assign fullsend's work
	// to you (assign.go); guarded by mu.
	viewer string
	// fixes are the /fs-fix posts gh-hud made by rule (fullsend_cases.go),
	// guarded by mu; fixesMod is fullsend-fixes.json's mtime.
	fixes    []fixPost
	fixesMod time.Time
	// gate are the uf reviews gating fullsend's PRs (fullsend_gate.go),
	// guarded by mu; gateMod is fullsend-gate.json's mtime.
	gate    []gateReview
	gateMod time.Time
	// recoveries are the stall sweep's retries (recover.go), guarded by
	// mu; recoveriesMod is recoveries.json's mtime; stallSwept is when
	// the sweep last looked.
	recoveries    []recovery
	recoveriesMod time.Time
	stallSwept    time.Time
	// fixCounts are fullsend PRs' fix runs at their head, by ref
	// (fullsend_runs.go); guarded by mu, owner only, not saved.
	fixCounts map[string]fixRuns
	// fixRunsSeen are the fix runs of /fs-fix posts on fullsend PRs'
	// heads, by fixRunKey (fullsend_fixrun.go); guarded by mu, owner only,
	// not saved.
	fixRunsSeen map[string]fixRun
	// fsReviews are fullsend's latest reviews of piece PRs held for a
	// maintainer, at their head, by ref (fullsend_settled.go)
	fsReviews   map[string]fsReview
	budgetNoted map[string]bool // epic|approval whose spent run budget was noted
	replanBusy  map[string]bool // replans being settled (epic_replan.go)
	// ghQuery runs a GraphQL query and decodes its data (a hook for tests;
	// nil uses gh).
	ghQuery func(ctx context.Context, query string, out any) error
	// prepareRules writes the org-names rule on a machine before a
	// dispatch to a guarded repo (orgrules.go); nil is prepareOrgRules.
	// A hook for tests, which must not write to the real home.
	prepareRules func(ctx context.Context, m Machine) error
	// prepareRipwire reads a machine's ripwire before a trial dispatch
	// (ripwire.go); nil is prepareRipwire. A hook for tests.
	prepareRipwire func(ctx context.Context, m Machine) (ripwireInfo, error)
	// busyAgents lists m's live herdr agents for busyDirs (a hook for
	// tests, which must not see the host's own agents; nil asks herdr).
	busyAgents func(ctx context.Context, m Machine) ([]herdrAgent, map[string]string, error)
	// mootSeen is each live run found moot on the last auto pass (run ID →
	// why), mootLooked when each ref missing from the items was last
	// looked up (moot.go).
	mootSeen   map[string]string
	mootLooked map[string]time.Time
	// ghMutate runs a GraphQL mutation with variables (a hook for tests).
	ghMutate func(ctx context.Context, query string, vars map[string]any, out any) error
	// ghREST runs a REST GET and decodes its body (a hook for tests; nil
	// uses gh).
	ghREST func(ctx context.Context, path string, out any) error
	// ghPost runs a REST POST with form fields (a hook for tests; nil
	// uses gh).
	ghPost func(ctx context.Context, path string, fields map[string]string, out any) error
	// closingPiece are wrap-up epics' release pieces being closed now
	// (release_wrapup.go).
	closingPiece map[string]bool
	// wrappingUp are the repos whose wrap-up epic is being opened now
	// (WrapUpRelease). Guarded by mu.
	wrappingUp map[string]bool
	// Guarded by mu (branches.go): a sweep in flight, and when the last
	// automatic one finished.
	pruning  bool
	prunedAt time.Time
	// settling and settledAt pace the trial's landing pass (trialcheck.go).
	settling  bool
	settledAt time.Time
	// baseMu guards the last reindexes (reindexes, reindexesMod).
	baseMu sync.Mutex
	// idxStatus is the last dewey status read per checkout, for the
	// Workspaces tab (workspaces_index.go).
	idxStatus indexStatusCache
	// reindexing is the checkout each machine is reindexing (machine key
	// → dir; deweyreindex.go), guarded by mu: one per machine. reindexes
	// are the last reindex per checkout, guarded by baseMu;
	// reindexesMod is dewey-reindexes.json's mtime.
	reindexing   map[string]string
	reindexes    map[string]ReindexResult
	reindexesMod time.Time
	// upkeeping is the checkout each machine's upkeep holds (machine key
	// → dir, under mu); sweeping the machines whose upkeep sweep runs
	// (under mu). upkeeps are the last upkeep per checkout, guarded by
	// baseMu; upkeepsMod is upkeep.json's mtime. upkeepWork tracks sweep
	// goroutines, so a test can wait for them.
	upkeeping map[string]string
	// slotWork is what holds each machine's one slot (machine key; under
	// mu): the checkout, the action asked for by hand ("" for a sweep's
	// upkeep or reindex) and when it started, for the Workspaces list.
	slotWork   map[string]heldSlot
	sweeping   map[string]bool
	upkeeps    map[string]UpkeepResult
	upkeepsMod time.Time
	upkeepWork sync.WaitGroup
	// overlaysChecked is when each machine's overlay sync last ran and
	// found no overlay (machine key; under mu): such a sync records
	// nothing (upkeep_overlays.go).
	overlaysChecked map[string]time.Time
	// overlayWork is, per machine key and workspace, why the workspace's
	// overlays refuse a dispatch (work in them), so placement passes its
	// checkouts by (overlay_placement.go; under mu).
	overlayWork map[string]map[string]string
	// history is what gh-hud did to the checkouts, oldest first
	// (history.go), guarded by historyMu; historyMod is
	// checkout-history.json's mtime at the last load or save.
	historyMu     sync.Mutex
	history       []CheckoutEvent
	historyMod    time.Time
	historyLoaded bool
	// comments is the comment commands posted, oldest first (comments.go),
	// also under historyMu; commentsMod is comment-history.json's mtime at
	// the last load or save.
	comments    []CommentEvent
	commentsMod time.Time
	// unmanagedShell runs removeUnmanaged's script in place of the
	// machine's shell (tests).
	unmanagedShell func(ctx context.Context, script string) (string, error)
	// reindexWork tracks reindex goroutines, so a test can wait for them.
	reindexWork sync.WaitGroup
}

// delegation is the Dispatcher's delegated-decision state (specs/259,
// issue #1035): everything the council gate, the ApplyGuard and the
// objection window share, grouped so the state reads as one subsystem
// instead of ten flat fields. Grouping changes where the state lives,
// never how it is guarded or written: each member keeps the lock and
// persistence contract its flat field carried, noted per member below.
type delegation struct {
	// kinds is the supervisor kinds a council may be convened over
	// (supervisor_council.go): delegateSupKinds' translation of the
	// owner's [supervisor] delegate list, derived once at New and
	// re-derived on every SetOptions swap, and read through
	// liveDelegableKinds so a config reload is what the next convene
	// sees. nil or empty means no kind is delegable, so the council is a
	// fail-closed no-op and every proposal keeps its pre-council path
	// (FR-001). Tests may still set it directly to convene over a kind.
	kinds []string
	// daily is the per-repo daily-cap ledger (delegation_state.go): how
	// many delegated applies each repo spent on the counter's local day,
	// the record the five-per-day cap reads (FR-015, FR-017). Loaded from
	// delegation_counters.json at New, kept under mu, and rewritten whole
	// through atomicfile by recordDelegatedApplyLocked after every
	// delegated apply records (FR-023); delegatedDailyCapRefusal reads it
	// before every delegated apply spends another (FR-015).
	daily map[string]DailyCounter
	// stamps is the per-case last-applied ledger (delegation_state.go):
	// the Fingerprint of the facts each case last applied under, the
	// record the once-per-case cap reads (FR-016, FR-018). Loaded from
	// delegation_cases.json at New, kept under mu, rewritten by
	// recordDelegatedApplyLocked (FR-023); the cap enforces in Phase 6
	// (T037).
	stamps map[string]Fingerprint
	// paused is the ApplyGuard's emergency brake (FR-019, FR-020): while
	// set, every delegated kind behaves as non-delegated —
	// delegatedPauseRefusal (delegation.go) refuses every delegated apply
	// before any other leg runs, so council agreement applies nothing and
	// the case waits for the owner. Kept under mu; the durable half is
	// the pause subsystem's own (delegation_state.go): New loads the flag
	// from delegation_pause.json — a restart never clears it, and a
	// record that cannot be read holds the brake (spec Assumptions) — and
	// PauseDelegation pulls it. The explicit resume that lifts it
	// (FR-021) is still the pause subsystem's to come.
	paused bool
	// pausedAt is when the brake was pulled — the at half of
	// delegation_pause.json's {paused, at} (data-model.md Storage Layout,
	// FR-023): stamped off the injected Clock when PauseDelegation pulls,
	// and loaded back whole at New, so the record a restart boots from is
	// the record the pull wrote (SC-012). Zero while no pause is held.
	pausedAt time.Time
	// applyMu serializes the delegated apply's whole sequence — the pause
	// check, the facts re-check, both caps, the apply and the ledger
	// spend (applyDelegated, delegation.go) — so of two applies racing in
	// the same second for the same repo the second sees the first's
	// increments and cannot re-spend the last slot (data-model.md
	// ApplyGuard, research.md R-08). It is taken before mu and never
	// after it — nothing acquires it while holding mu — and it spans the
	// apply's network I/O on purpose: the bounded rate (five per repo per
	// day) makes the wait rare, and the atomic spend is what the caps
	// promise.
	applyMu sync.Mutex
	// tz resolves the zone the delegation day key counts in
	// (delegation_state.go): the owner's local zone, with R-07's UTC
	// fallback shared with the window count when the zone could not be
	// determined. New defaults it to the system loader; a test swaps it
	// to pin a day without reading the machine it runs on (constitution
	// VI).
	tz tzLoader
	// clock is the window's source of time (objection_window.go): the
	// instant a window opens at — and each instant its count is evaluated
	// on — comes from it rather than the wall, so a test moves the clock
	// to the moment it is pinning instead of sleeping toward it
	// (constitution VI). New defaults it to the system clock; a test
	// swaps it.
	clock Clock
	// windows is every window a delegated epic_plan opened
	// (objection_window.go), in open order — the registry the window's
	// exits read, persisted whole in delegation_windows.json (FR-023):
	// loaded at New (delegation_state.go) and rewritten through
	// atomicfile under mu at every mutation, so a restart loses none of
	// them (SC-012). A window is never removed, only state-moved,
	// because its ID names the one hold a plan content can open (a
	// re-agreement over the same plan must not open a second).
	windows []ObjectionWindow
	// notify delivers the window-opened notification
	// (objection_window.go, FR-011): the hub's alert post, wired where
	// the dispatcher and the hub meet through SetObjectionWindowNotifier
	// — a field, not an Options entry, because the hub is built after
	// the dispatcher and a config reload (SetOptions) must not drop the
	// path. Read under mu in the open path, called outside it: the hook
	// must not call back into d (the reviewFiled contract). An error
	// return reports a delivery that failed; the open path logs it as a
	// warning and the window counts anyway (spec edge case). Nil means
	// no path was wired, which the open path also logs — FR-011's
	// notification went nowhere.
	notify func(ObjectionWindow) error
}

// agentSnapshot is one machine's live herdr agent list.
type agentSnapshot struct {
	agents []herdrAgent
	labels map[string]string // workspace id → label
	ok     bool              // herdr answered
}

type indexEntry struct {
	ix    *ghws.Index // the machine's fleet checkouts: dispatch targets
	plain *ghws.Index // the fleet orgs' plain dirs: upkeep only
	at    time.Time
}

// normalizeOptions fills in the defaults of unset options.
func normalizeOptions(opts *Options) error {
	if opts.Agent == "" {
		opts.Agent = "autonomy"
	}
	switch {
	case opts.NoHubSlots:
		opts.MaxConcurrent = 0
	case opts.MaxConcurrent < 1:
		opts.MaxConcurrent = 2
	}
	if opts.BusyWindow <= 0 {
		opts.BusyWindow = 15 * time.Minute
	}
	switch opts.Dirty {
	case "stash", "stash-tracked":
	default:
		opts.Dirty = "refuse"
	}
	switch opts.Upkeep {
	case config.UpkeepOff, config.UpkeepReport, config.UpkeepAuto:
	default:
		opts.Upkeep = config.UpkeepReport
	}
	switch opts.DeweyReindex {
	case config.DeweyReindexOff, config.DeweyReindexAuto:
	default:
		opts.DeweyReindex = config.DeweyReindexReport
	}
	if opts.DeweyReindexTimeout <= 0 {
		opts.DeweyReindexTimeout = config.DefaultDeweyReindexTimeout
	}
	if opts.LeanMaxRun <= 0 {
		opts.LeanMaxRun = config.DefaultLeanMaxRun
	}
	if opts.StateDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		opts.StateDir = filepath.Join(home, ".local", "state", "gh-hud")
	}
	if opts.WatchCmd == "" {
		opts.WatchCmd = "/Applications/Ghostty.app/Contents/MacOS/ghostty -e tail -n 200 -f {log}"
	}
	if opts.Runner != "local" {
		opts.Runner = "herdr"
	}
	if opts.Mode != modeTUI {
		opts.Mode = modeRun
	}
	if opts.HerdrWatchCmd == "" {
		opts.HerdrWatchCmd = "/Applications/Ghostty.app/Contents/MacOS/ghostty -e herdr"
	}
	for i := range opts.Machines {
		m := &opts.Machines[i]
		if m.SSH == "" {
			m.SSH = m.Name
		}
		if m.Max < 1 {
			m.Max = 2
		}
		if m.GhwsRoot == "" {
			m.GhwsRoot = "~/Projects/github"
		}
		if m.Mode != modeRun && m.Mode != modeTUI {
			m.Mode = ""
		}
	}
	return nil
}

// New builds a Dispatcher, defaulting unset options and loading state.
func New(opts Options) (*Dispatcher, error) {
	if err := normalizeOptions(&opts); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(opts.StateDir, "logs"), 0o700); err != nil {
		return nil, fmt.Errorf("state dir: %w", err)
	}
	opts.LocalIndex = opts.LocalIndex.Fleet(opts.Orgs)
	dirs := make([]string, 0, len(opts.Dirs))
	seenDir := map[string]bool{}
	for _, dir := range opts.Dirs {
		if dir == "" || seenDir[dir] {
			continue
		}
		if opts.LocalIndex != nil && opts.LocalIndex.RepoFor(dir) == "" {
			continue // not a fleet checkout
		}
		seenDir[dir] = true
		dirs = append(dirs, dir)
	}
	opts.Dirs = dirs
	d := &Dispatcher{
		opts:            opts,
		logf:            opts.Logf,
		hubStartTime:    time.Now(),
		local:           indexEntry{ix: opts.LocalIndex, at: time.Now()},
		indexCache:      map[string]indexEntry{},
		indexLoading:    map[string]bool{},
		sessionListOut:  sessionListOut,
		sessionTree:     sessionTree,
		subagentsActive: subagentsActiveV2,
		interruptV2:     interruptV2Session,
		gateSignal:      make(chan struct{}, 1),
		graphql: func(ctx context.Context, query string, vars map[string]any) error {
			return gh.New().Graphql(ctx, query, vars, nil)
		},
		choreFiles: choreFilesGH,
		approve:    approveChoreGH,
		rerun:      rerunCancelledGH,
		caseGitHub: gh.New(),
		// the delegated-decision state starts where New derives it: the
		// convene allowlist follows the delegate list the options carry
		// (delegation.go), never a second source of truth; the zone the
		// day key counts in is the owner's local zone as the OS resolved
		// it, with R-07's UTC fallback shared with the window count
		// (objection_window.go); and the window's source of time is the
		// system clock, the seam a test replaces to pin the moment a
		// window opens (objection_window.go). The pause, the ledgers and
		// any open windows load after, from their files
		// (loadDelegationStateLocked).
		delegation: delegation{
			kinds: delegateSupKinds(opts.Supervisor.Delegate),
			tz:    newSystemTzLoader(),
			clock: systemClock{},
		},
		mergeTried: map[string]string{},
	}
	// The listing is version-dispatched at the point of use (task 2.2,
	// FR-001): the default hook reads the principal's opencode major
	// (majorFor) and decodes with the decoder that major demands, so every
	// listSessions caller — the busy check, the scan cache, the session
	// lookup — fails closed on a probe or shape it can't parse instead of
	// guessing v1. A test that needs a fixed list replaces this hook.
	d.listSessions = d.listSessionsVersioned
	// The transcript export is version-dispatched the same way (task
	// 3.1, FR-005): the default hook reads the principal's opencode
	// major and runs the argv that major demands — v2's `--standalone
	// session export`, without which a v2 CLI waits on the background
	// service a dispatch machine never runs. A test that needs a fixed
	// export replaces this hook.
	d.export = d.exportSessionVersioned
	d.leanStartWait, d.leanProbeEvery, d.leanKillGrace = 20*time.Second, 30*time.Second, cancelGone
	d.bgctx, d.bgcancel = context.WithCancel(context.Background())
	d.loadState()
	d.loadQueueLocked()
	d.loadSkipsLocked()
	d.loadDecisionsLocked()
	d.loadDecisionLogLocked()
	d.loadProposalsLocked()
	d.loadEpicsLocked()
	d.loadDelegationStateLocked()
	d.acquireOwnership()
	return d, nil
}

// Configured reports the command template configured for task, if any.
func (d *Dispatcher) Configured(task Task) (string, bool) {
	tc, ok := d.o().Tasks[string(task)]
	return tc.Command, ok && tc.Command != ""
}

// errNoTarget marks a dispatch refused before a machine was tried: no
// placement could take the task on the item, noPlacement (scheduler.go)
// spelling why — labels, blocked machines, no checkout. Case actions key
// their own sentence off it (#322, T027).
var errNoTarget = errors.New("no dispatch target")

// errNoTaker marks a dispatch every candidate placement refused — busy,
// unreachable, or lacking the command — bare, or wrapping errBotToken
// when a token was among the refusals. The refusal aggregate is
// dispatchWith's own text; the sentinel lets a caller read the shape
// without scraping it (#322, T027).
var errNoTaker = errors.New("no candidate took")

// Dispatch launches an agent session for task: it ranks candidate
// placements across machines (fewest running first; see pickMachines) and tries
// them in order, skipping candidates that turn out busy or unreachable.
// The opencode process is detached: it keeps running after gh-hud exits.
// auto records whether this dispatch came from the auto-drain queue.
func (d *Dispatcher) Dispatch(ctx context.Context, task Task, it model.Item, auto bool) (Record, error) {
	return d.dispatchWith(ctx, task, it, auto, nil)
}

// dispatchWith is Dispatch with prep, when set, run for each candidate
// placement before it's tried: it returns the command's arguments there
// (epic pieces write their plan file this way).
func (d *Dispatcher) dispatchWith(ctx context.Context, task Task, it model.Item, auto bool, prep func(context.Context, Machine, ghws.Checkout) ([]string, error)) (Record, error) {
	if !d.owns() {
		return Record{}, d.followerErr()
	}
	if humanGated(it, d.o().HumanGate) {
		return Record{}, fmt.Errorf("%s has the %q label: a person handles it, so no agent is sent", it.Ref(), d.o().HumanGate)
	}
	// A start by hand runs whatever the rules say; auto never reviews my
	// PR where the org's review app does.
	if auto && task == TaskReview && appReviewsMine(it) {
		return Record{}, errAppReviews
	}
	name, args, title, err := d.taskCommand(task, it)
	if err != nil {
		return Record{}, err
	}
	v := d.buildState(ctx)
	cands := candidates(v, task, it, d.o().InstancesOnly)
	mark(ctx, "machines")
	if len(cands) == 0 {
		return Record{}, fmt.Errorf("%w for %s: %s", errNoTarget, it.Ref(), noPlacement(v, task, it, d.o().InstancesOnly))
	}
	// An issue run resumes where its earlier run left work (#61).
	cands = d.preferOwnLeftovers(cands, TaskBase(task), it.Ref())
	var rec Record
	noToken := false
	refusals, err := tryCandidates(ctx, cands, func(ctx context.Context, c placement) (bool, error) {
		cargs := args
		if prep != nil {
			a, err := prep(ctx, c.machine, c.checkout)
			if err != nil {
				return len(cands) == 1, err
			}
			cargs = a
		}
		r, err := d.dispatchCore(ctx, task, it, c.machine, c.checkout, name, cargs, title, auto)
		if err == nil {
			rec = r
			return true, nil
		}
		// The checkouts all sit on the default branch: another one lacks
		// the command too.
		nc := (*noCommandError)(nil)
		noToken = noToken || errors.Is(err, errBotToken)
		return len(cands) == 1 || errors.As(err, &nc), err
	})
	if err != nil || refusals == nil {
		return rec, err
	}
	err = fmt.Errorf("%w %s — %s", errNoTaker, it.Ref(), strings.Join(refusals, " · "))
	if noToken {
		err = fmt.Errorf("%w (%w)", err, errBotToken)
	}
	return Record{}, err
}

// candidateTimeout caps one candidate placement's attempt while others are
// still waiting, so one stalled machine (an opencode that hangs on a busy
// database, a slow ssh) can't spend the whole dispatch's time and leave
// the rest untried. The last candidate gets whatever time is left. A var
// for tests.
var candidateTimeout = time.Minute

// sessionBusyTimeout bounds the opencode session listing behind the busy
// check; past it the dispatch goes ahead, as on any listing error.
const sessionBusyTimeout = 20 * time.Second

// tryCandidates tries each placement in order until try takes one (stop
// with a nil error) or rejects the dispatch outright (stop with an error,
// returned as is). Every other failure is a refusal, labelled by
// placement; nil refusals and a nil error mean a candidate took it. Each
// candidate but the last runs under candidateTimeout. Once the dispatch's
// own deadline passes, the rest are reported as never tried rather than
// each failing with a deadline error that reads like an outage.
func tryCandidates(ctx context.Context, cands []placement, try func(context.Context, placement) (stop bool, err error)) ([]string, error) {
	refusals := []string{}
	for i, c := range cands {
		if ctx.Err() != nil {
			refusals = append(refusals, fmt.Sprintf("%d more not tried: out of time", len(cands)-i))
			break
		}
		cctx, cancel := ctx, context.CancelFunc(func() {})
		if i < len(cands)-1 {
			cctx, cancel = context.WithTimeout(ctx, candidateTimeout)
		}
		tracePlacement(ctx, placementLabel(c))
		stop, err := try(cctx, c)
		if err != nil {
			mark(ctx, "refused")
		}
		tracePlacement(ctx, "")
		timedOut := err != nil && cctx.Err() != nil && ctx.Err() == nil
		outOfTime := err != nil && ctx.Err() != nil
		cancel()
		if err == nil {
			return nil, nil
		}
		if stop {
			return nil, err
		}
		msg := err.Error()
		switch {
		case timedOut:
			msg = fmt.Sprintf("gave up after %s (%s)", candidateTimeout, msg)
		case outOfTime:
			msg = fmt.Sprintf("out of time (%s)", msg)
		}
		refusals = append(refusals, placementLabel(c)+": "+msg)
	}
	return refusals, nil
}

// DispatchIn launches the task at one exact placement (machine +
// checkout), without candidate fallback. For tests and tooling.
func (d *Dispatcher) DispatchIn(ctx context.Context, task Task, it model.Item, m Machine, co ghws.Checkout, auto bool) (Record, error) {
	if !d.owns() {
		return Record{}, d.followerErr()
	}
	name, args, title, err := d.taskCommand(task, it)
	if err != nil {
		return Record{}, err
	}
	return d.dispatchCore(ctx, task, it, m, co, name, args, title, auto)
}

// taskCommand resolves the configured command and record title for task.
func (d *Dispatcher) taskCommand(task Task, it model.Item) (string, []string, string, error) {
	if taskAgent(task) != "" {
		if _, err := d.leanFor(task, it); err != nil {
			return "", nil, "", err
		}
		if it.Ref() == "" {
			return "", nil, "", fmt.Errorf("item has no PR/issue number")
		}
		return "", nil, fmt.Sprintf("gh-hud ▸ %s %s", task, it.Ref()), nil
	}
	tc, _, ok := taskConfig(d.o().Tasks, task, it)
	if !ok {
		return "", nil, "", fmt.Errorf("no command configured for task %q", task)
	}
	name, args, err := splitCommand(tc.Command, it.Num)
	if err != nil {
		return "", nil, "", fmt.Errorf("task %q: %w", task, err)
	}
	if it.Ref() == "" {
		return "", nil, "", fmt.Errorf("item has no PR/issue number")
	}
	return name, args, fmt.Sprintf("gh-hud ▸ %s %s", task, it.Ref()), nil
}

// errHerdrDown signals the local herdr server could not be reached or
// started; the local machine falls back to the local runner when it sees
// this. Remote machines never do.
var errHerdrDown = errors.New("herdr server unavailable")

// errMachineUnreachable signals a remote machine could not be reached;
// placement falls through to the next candidate.
var errMachineUnreachable = errors.New("machine unreachable")

// liveOnRef returns a live agent already working on ref, on any machine:
// one at a time per PR, so a review never starts while feedback is still
// pushing. agents is the fresh list for the target machine (key); other
// machines use the snapshot.
func liveOnRef(recs []Record, ref, key string, agents []herdrAgent, snaps map[string]agentSnapshot) (Record, bool) {
	for _, r := range recs {
		if r.Ref != ref {
			continue
		}
		ag := snaps[r.Machine].agents
		if r.Machine == key {
			ag = agents
		}
		if recordLive(r, ag) {
			return r, true
		}
	}
	return Record{}, false
}

// recordLive reports whether a dispatched agent is still running. Local
// records are tracked by PID; herdr records by the pane's live agent entry
// on the record's machine (entries clear when the process exits); TUI
// records by the agent's herdr state, since the TUI never exits. A herdr
// agent not listed yet is live while it may still be registering.
func recordLive(r Record, agents []herdrAgent) bool {
	if r.ExitCode != nil || r.FinishedAt != nil {
		return false
	}
	if r.Agent != "" && r.Machine != "" {
		// herdr can't tell a headless agent's state: a remote lean run is
		// live until its probe finishes it (reapLeanLocked).
		return true
	}
	if r.Runner == "herdr" && r.Mode == modeTUI {
		return tuiPhaseOf(r, agents, time.Now()) == tuiLive
	}
	if r.Runner == "herdr" {
		for _, a := range agents {
			if a.PaneID == r.PaneID {
				return true
			}
		}
		return registering(r, time.Now())
	}
	return pidAlive(r.PID)
}

// dispatchCore preflights and launches at one exact placement. All busy
// checks run against the target machine; the ref must not be live on any
// other machine (cross-machine dedupe). A failure after preflight has
// already moved the checkout, and leaves no run record: launchFailed puts
// the PR checkout back and records the attempt in the checkout history.
func (d *Dispatcher) dispatchCore(ctx context.Context, task Task, it model.Item, m Machine, co ghws.Checkout, name string, args []string, title string, auto bool) (_ Record, err error) {
	if !m.Local && d.o().Runner != "herdr" {
		return Record{}, fmt.Errorf("remote dispatch requires runner = %q", "herdr")
	}
	run := task // with its lean agent, if any
	task = TaskBase(task)
	ref := it.Ref()
	// A machine you name runs only what its label rules take, like one
	// placement picks.
	if b := m.labelBlock(it.Labels); b != "" {
		return Record{}, fmt.Errorf("%s %s, so it doesn't take %s", machineLabel(m), b, ref)
	}
	if agent := taskAgent(run); agent != "" {
		if !d.o().Agents[agent].RunsOn(machineLabel(m)) {
			return Record{}, fmt.Errorf("%s doesn't run on %s: [agents.%s] machines", agent, machineLabel(m), agent)
		}
		if err := d.leanReadyOn(ctx, m); err != nil {
			return Record{}, err
		}
	}
	// Hold the PR and the checkout from the busy checks until the run is
	// recorded: the preflight below takes seconds, and without the claim a
	// second dispatch passes the same checks before this one is on record.
	release, err := d.reserve(task, ref, m, co.Dir)
	if err != nil {
		return Record{}, err
	}
	defer release()
	if runsAsBot(task, it) {
		if err := prepareBot(ctx, m, ref); err != nil {
			return Record{}, err
		}
		mark(ctx, "bot")
	}
	var setup agentSetup
	if wantsOrgRules(it) {
		prep := d.prepareRules
		if prep == nil {
			prep = prepareOrgRules
		}
		if err := prep(ctx, m); err != nil {
			return Record{}, err
		}
		mark(ctx, "rules")
		setup.Instructions = append(setup.Instructions, orgRulesFile)
	}
	if arm := ripwireArm(d.o(), run, it); arm != "" {
		prep := d.prepareRipwire
		if prep == nil {
			prep = prepareRipwire
		}
		info, err := prep(ctx, m)
		if err != nil {
			return Record{}, err
		}
		mark(ctx, "ripwire")
		setup = setup.withRipwire(arm, info)
	}
	snaps := d.agentsSnapshot(ctx)
	// Busy checks against the target machine use a fresh agent list: the
	// cached snapshot can lag an agent that just exited (cross-machine
	// accounting below tolerates the lag).
	agents := snaps[m.key()].agents
	if d.o().Runner == "herdr" {
		if fresh, _, err := herdrAgents(ctx, m); err == nil {
			agents = fresh
		}
	}
	mark(ctx, "agents")

	// The records come after the agent list, which takes seconds: a start
	// that went on record and released meanwhile must be in them. The
	// starts ahead come before the records (startsAhead).
	ahead := d.startsAhead(m.key(), ref)
	recs := d.snapshot()
	if err := slotFree(m, ahead, recs, agents); err != nil {
		return Record{}, err
	}
	if r, ok := liveOnRef(recs, ref, m.key(), agents, snaps); ok {
		return Record{}, fmt.Errorf("%s already running on %s", ref, recordMachineLabel(r))
	}
	for _, r := range recs {
		if r.Machine == m.key() && r.Dir == co.Dir && recordLive(r, agents) {
			return Record{}, fmt.Errorf("agent already running in %s", co.Workspace)
		}
	}
	for _, a := range agents {
		if samePath(a.Cwd, co.Dir) {
			return Record{}, fmt.Errorf("busy: herdr agent active in %s", co.Workspace)
		}
	}

	// An issue run of the ref whose earlier run left work here resumes it
	// as it is (resume.go, #61): no dirty refusal, preflight or overlay
	// sync, which would refuse, stash or move that work.
	resume := d.resumes(ctx, m, co.Dir, task, ref)
	mark(ctx, "resume")

	// Refuse a dirty checkout before anything starts opencode in it: the
	// session scan below bootstraps opencode in the checkout, and a first
	// bootstrap installs .opencode plugin deps, which can rewrite tracked
	// files (package-lock.json) and make the checkout look dirty.
	if d.o().Dirty == "refuse" && !resume {
		if err := d.refuseDirty(ctx, m, co.Dir); err != nil {
			return Record{}, err
		}
		mark(ctx, "dirty")
	}

	// Best effort: an opencode that hangs on a busy database once held
	// this check for minutes, so it gets a short leash of its own.
	sctx, scancel := context.WithTimeout(ctx, sessionBusyTimeout)
	rs, err := d.listSessions(sctx, m, co.Dir)
	scancel()
	mark(ctx, "sessions")
	if err == nil {
		ours := map[string]bool{}
		for _, r := range recs {
			if r.Machine == m.key() {
				ours[r.Title] = true
			}
		}
		for _, r := range rs {
			if r.Directory == co.Dir && !ours[r.Title] && time.Since(time.UnixMilli(r.Updated)) < d.o().BusyWindow {
				return Record{}, fmt.Errorf("busy: opencode session active in %s", co.Workspace)
			}
		}
	}

	stash := ""
	at := &launchAttempt{started: time.Now()}
	if !resume {
		if stash, err = d.preflight(ctx, m, co.Dir, task, ref); err != nil {
			return Record{}, err
		}
		mark(ctx, "preflight")
		// From here on the checkout has moved: a failure is recorded, and
		// the PR checkout below put back.
		at.stash = stash
		defer func() {
			if err != nil {
				d.launchFailed(ctx, m, co, task, ref, at, err)
			}
		}()
		at.step = "overlays"
		if err := d.syncOverlays(ctx, m, co.Dir); err != nil {
			// The overlays are the workspace's: its other checkouts
			// would refuse the same way, so placement passes them by.
			if ore := (*overlayRefusedError)(nil); errors.As(err, &ore) {
				d.noteOverlayRefused(m.key(), co.Workspace, ore.msg)
			}
			return Record{}, err
		}
		mark(ctx, "overlays")
	}
	if task.onPRHead() && it.Kind == model.KindPR {
		at.step = "check out the PR"
		pc, err := d.checkoutPR(ctx, m, co.Dir, it)
		at.pr = pc
		if err != nil {
			return Record{}, err
		}
		mark(ctx, "checkout-pr")
	}
	at.step = "toolchain"
	if err := d.prepareToolchain(ctx, m, co.Dir); err != nil {
		return Record{}, err
	}
	mark(ctx, "toolchain")
	at.step = "launch"
	startHead := strings.TrimSpace(orEmpty(m.Run(ctx, co.Dir, "git", "rev-parse", "HEAD")))
	corr := ""
	if task == TaskFeedback && it.Kind == model.KindPR {
		corr = reviewCorrelation(ctx, m, co.Dir, it.Num)
	}

	if taskAgent(run) != "" {
		rec, err := d.dispatchLean(ctx, run, it, m, co, title, stash, auto, runStart{head: startHead, corr: corr, note: leanNote(args)})
		if err == nil {
			mark(ctx, "launch")
			rec = d.setStart(rec, startHead, "", corr)
			d.invalidateScan(co.Dir)
		}
		return rec, err
	}
	if d.o().Runner == "herdr" {
		rec, err := d.dispatchHerdr(ctx, task, it, m, co, name, args, title, stash, auto, setup)
		if !errors.Is(err, errHerdrDown) {
			if err == nil {
				mark(ctx, "launch")
				rec = d.setStart(rec, startHead, d.opencodeVersion(m), corr)
				d.invalidateScan(co.Dir)
			}
			return rec, err
		}
		if !m.Local {
			// Remote herdr failure: never fall back to the local runner.
			return Record{}, err
		}
		if d.modeFor(m) == modeTUI {
			// The local runner is `opencode run`, which has no question
			// tool: a TUI dispatch never degrades to it.
			return Record{}, fmt.Errorf("%w; not falling back to a headless run (dispatch_mode = \"tui\")", err)
		}
		// Local herdr server unreachable: fall through to the local runner.
	}
	rec, err := d.dispatchLocal(task, it, co, name, args, title, stash, auto, setup)
	if err == nil {
		mark(ctx, "launch")
		rec = d.setStart(rec, startHead, d.opencodeVersion(m), corr)
		d.invalidateScan(co.Dir)
	}
	return rec, err
}

// setStart stores the commit the agent started from, so the after-run
// inspection can list what the run pushed, the machine's opencode
// version, so the run says which opencode it ran on, the harness that
// runs it, and a feedback run's review dispatch (corr).
func (d *Dispatcher) setStart(rec Record, head, opencode, corr string) Record {
	rec.StartHead, rec.Opencode = head, opencode
	rec.Harness, rec.DispatchCorrelation = harnessOf(rec), corr
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.records {
		if !sameRecord(d.records[i], rec) {
			continue
		}
		changed := false
		if d.records[i].Harness == "" {
			d.records[i].Harness, changed = rec.Harness, true
		}
		if d.records[i].DispatchCorrelation == "" && corr != "" {
			d.records[i].DispatchCorrelation, changed = corr, true
		}
		if d.records[i].StartHead == "" && head != "" {
			d.records[i].StartHead, changed = head, true
		}
		if d.records[i].Opencode == "" && opencode != "" {
			d.records[i].Opencode, changed = opencode, true
		}
		if changed {
			_ = d.saveStateLocked()
		}
	}
	return rec
}

// dispatchLocal launches a detached local opencode run (the fallback
// runner when herdr is unavailable).
func (d *Dispatcher) dispatchLocal(task Task, it model.Item, co ghws.Checkout, name string, args []string, title, stash string, auto bool, setup agentSetup) (Record, error) {
	logPath := filepath.Join(d.o().StateDir, "logs", fmt.Sprintf("%d-%s-%s.log", time.Now().Unix(), task, sanitize(it.Ref())))
	f, err := os.Create(logPath)
	if err != nil {
		return Record{}, fmt.Errorf("create log: %w", err)
	}
	maj, bound, err := d.localLaunchMajor()
	if err != nil {
		f.Close()
		return Record{}, err
	}
	argv := agentArgs(modeRun, maj, d.o().Agent, title, name, args, 0)
	cmd := exec.Command(opencodeBinary(), argv...)
	if runsAsBot(task, it) {
		cmd = botCommand(opencodeBinary(), argv)
	}
	if env, err := setup.localEnvForMajor(maj, co.Dir); err != nil {
		f.Close()
		return Record{}, fmt.Errorf("agent setup: %w", err)
	} else if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.Dir = co.Dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout = f
	cmd.Stderr = f
	if err := cmd.Start(); err != nil {
		f.Close()
		return Record{}, fmt.Errorf("start opencode: %w", err)
	}
	f.Close()

	rec := Record{
		Task:        task,
		Ref:         it.Ref(),
		Repo:        it.Repo,
		Num:         it.Num,
		Dir:         co.Dir,
		Workspace:   co.Workspace,
		PID:         cmd.Process.Pid,
		Log:         logPath,
		Title:       title,
		StartedAt:   time.Now().UTC(),
		Stash:       stash,
		Fingerprint: fingerprint(task, it),
		Auto:        auto,
		Basis:       ciBasis(task, it),
		Start:       startState(it),
		Arm:         setup.Arm,
		Ripwire:     setup.Ripwire,
		LegendSeen:  setup.LegendSeen,
		Major:       maj,
		OrphanBound: bound,
	}
	d.mu.Lock()
	d.records = append(d.records, rec)
	_ = d.saveStateLocked()
	d.mu.Unlock()

	go func() {
		err := cmd.Wait()
		code := 0
		if err != nil {
			code = 1
			if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
				code = ee.ExitCode()
			}
		}
		d.finishRecord(rec, &code, false)
	}()

	return rec, nil
}

// localLaunchMajor reads the hub machine's opencode major and enforces
// the pre-start gates a local run needs before any process starts,
// returning the major the run's argv and env dispatch on and the orphan
// bound its record carries — herdrLaunchMajor is the herdr runner's
// counterpart. The error prefixes match dispatchLocal's wraps exactly:
// version and major refusals are "start opencode", setup refusals
// "dispatch setup".
func (d *Dispatcher) localLaunchMajor() (int, time.Duration, error) {
	// The version decides the run's argv and env (FR-004/FR-005), so it
	// is probed before either is built — agentArgs dispatches on it and
	// localEnvForMajor branches on it. A probe that fails, or names no
	// usable major, refuses the launch (FR-007): a fallback to major 1
	// would build the v1 shape and skip the v2 confinement gate below on
	// a machine that may be running v2 — the herdr path (majorAtLaunch)
	// probes fresh the same way. A probed major this hub cannot serve
	// still refuses rather than running a guessed shape (D1).
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	out, probeErr := localOpencodeVersion(ctx)
	cancel()
	maj, err := majorFromProbe(out, probeErr)
	if err != nil {
		return 0, 0, fmt.Errorf("start opencode: %w", err)
	}
	// majorFromProbe validated this very parse; the version keys the
	// confinement verdict cache below, so a binary swapped in at the
	// same path inside the TTL re-probes (D1, round-9).
	ocVersion := parseOpencodeVersion(out)
	if err := supportedMajor(maj); err != nil {
		return 0, 0, fmt.Errorf("start opencode: %w", err)
	}
	// The orphan bound is validated before the run starts (FR-008): an
	// invalid configured value refuses the dispatch naming the value.
	// Only v2 reads it — a v1 dispatch's setup is unchanged (FR-009);
	// orphanBoundForMajor holds both halves.
	bound, err := orphanBoundForMajor(maj)
	if err != nil {
		return 0, 0, fmt.Errorf("dispatch setup: %w", err)
	}
	// Confinement is a pre-start gate on v2 (FR-007): a machine this hub
	// cannot prove confined refuses here, before any process starts —
	// the local runner is the hub's own machine, so the probe's verdict
	// is the pane's verdict too.
	if maj == 2 {
		if err := d.ensureV2Confinement(context.Background(), d.localMachine(), ocVersion); err != nil {
			return 0, 0, fmt.Errorf("dispatch setup: %w", err)
		}
	}
	return maj, bound, nil
}

// closePane closes a dispatch's pane after the launch failed. The
// failure is often the dispatch's own deadline, so the close gets a
// context of its own: a pane left behind keeps its TUI running with no
// record, and its agent marks the checkout busy for later dispatches.
func closePane(ctx context.Context, m Machine, paneID string) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	_, _ = herdrRun(cctx, m, "pane", "close", paneID)
}

// dispatchHerdr launches one agent run inside a herdr pane: it gates the
// launch, opens the workspace and tab, prepares the pane, starts the agent,
// and — for a TUI run — the server session, then records the run. Each step
// that can fail before the agent is running closes the pane it made, so a
// failed launch leaves nothing behind that would mark the checkout busy.
func (d *Dispatcher) dispatchHerdr(ctx context.Context, task Task, it model.Item, m Machine, co ghws.Checkout, name string, args []string, title, stash string, auto bool, setup agentSetup) (Record, error) {
	if err := herdrPreLaunchGate(ctx, m, co); err != nil {
		return Record{}, err
	}
	major, err := d.herdrLaunchMajor(ctx, m)
	if err != nil {
		return Record{}, err
	}
	// The orphan bound is validated before the run starts (FR-008) —
	// only v2 reads it, a v1 dispatch's setup is unchanged (FR-009);
	// orphanBoundForMajor holds both halves — and the pane setup line is
	// built before the tab opens: a v2 setup that cannot be built — an
	// unscannable checkout, a payload without its deny rule — refuses the
	// dispatch with no tab or pane to clean up.
	bound, err := orphanBoundForMajor(major)
	if err != nil {
		return Record{}, fmt.Errorf("dispatch setup: %w", err)
	}
	line, err := paneSetupForMajor(major, runsAsBot(task, it), setup, co.Dir)
	if err != nil {
		return Record{}, fmt.Errorf("dispatch setup: %w", err)
	}
	wsID, paneID, err := herdrOpenTab(ctx, m, co, task, it)
	if err != nil {
		return Record{}, err
	}
	if err := herdrPanePrepared(ctx, m, paneID, line, it.Ref()); err != nil {
		return Record{}, err
	}
	mode := d.modeFor(m)
	port := tuiPortOrDefault(d.o())
	password, err := herdrPanePassword(ctx, m, paneID, mode, major)
	if err != nil {
		return Record{}, err
	}
	tail := agentArgs(mode, major, d.o().Agent, title, name, args, port)
	agentName := herdrAgentName(task, it.Num)
	if err := herdrAgentStarted(ctx, m, agentName, paneID, tail, mode); err != nil {
		return Record{}, err
	}
	sessionID, err := herdrTUISession(ctx, m, co, paneID, port, mode, major, password, d.o().Agent, title, name, args, d.tuiWaits())
	if err != nil {
		return Record{}, err
	}
	rec := Record{
		Task:        task,
		Ref:         it.Ref(),
		Repo:        it.Repo,
		Num:         it.Num,
		Dir:         co.Dir,
		Workspace:   co.Workspace,
		Machine:     m.key(),
		Title:       title,
		StartedAt:   time.Now().UTC(),
		Stash:       stash,
		Fingerprint: fingerprint(task, it),
		Auto:        auto,
		Basis:       ciBasis(task, it),
		Start:       startState(it),
		Runner:      "herdr",
		WSID:        wsID,
		PaneID:      paneID,
		AgentName:   agentName,
		Arm:         setup.Arm,
		Ripwire:     setup.Ripwire,
		LegendSeen:  setup.LegendSeen,
		Major:       major,
		OrphanBound: bound,
	}
	if mode == modeTUI {
		rec.Mode = modeTUI
		rec.SessionID = sessionID
	}
	d.mu.Lock()
	d.records = append(d.records, rec)
	_ = d.saveStateLocked()
	d.mu.Unlock()
	d.invalidateAgents()
	return rec, nil
}

// herdrPreLaunchGate refuses a herdr dispatch before anything is made: a
// herdr server that cannot be reached, or another herdr agent already
// working in this checkout. A remote machine's reachability error comes
// back already classified; a local one is wrapped as errHerdrDown.
func herdrPreLaunchGate(ctx context.Context, m Machine, co ghws.Checkout) error {
	if err := ensureHerdrServer(ctx, m); err != nil {
		if !m.Local {
			return err // already classified unreachable
		}
		return fmt.Errorf("%w (%w)", errHerdrDown, err)
	}
	agents, _, err := herdrAgents(ctx, m)
	if err != nil {
		return err
	}
	for _, a := range agents {
		if samePath(a.Cwd, co.Dir) {
			return fmt.Errorf("busy: herdr agent active in %s", co.Workspace)
		}
	}
	return nil
}

// herdrLaunchMajor reads the principal's opencode major and enforces the
// pre-start gates that need it. The launch's argv and env are
// version-dispatched (FR-005), so the principal's major is read before any
// pane is made: a machine this hub cannot serve (major 3, say) refuses here
// — no tab, no pane to clean up — with the exact reason, never a guessed
// shape (D1). The major is probed fresh, never served from the TTL cache
// (majorAtLaunch): a launch decision fails open on a stale major — a v1→v2
// upgrade on a running hub would otherwise build the v1 pane line against
// the now-v2 binary for the rest of the TTL window — where a session read
// fails closed on a stale shape at decode time. The probe costs one
// `opencode --version` locally or one ssh round trip per dispatch.
// Confinement is a pre-start gate on v2 machines (FR-007): the
// probe refuses the dispatch — no tab, no pane to clean up — when the
// machine cannot confine an agent. v1 panes have no such gate; v1's
// env-based permission export is verified in-pane. The verdict cache
// is keyed by the freshly probed version, so a binary swapped in at
// the same path inside the TTL re-probes rather than inheriting the
// previous binary's Confined verdict (D1).
func (d *Dispatcher) herdrLaunchMajor(ctx context.Context, m Machine) (int, error) {
	major, ocVersion, err := d.majorAtLaunch(ctx, m)
	if err != nil {
		return 0, err
	}
	if err := supportedMajor(major); err != nil {
		return 0, fmt.Errorf("start opencode: %w", err)
	}
	if major == 2 {
		if err := d.ensureV2Confinement(ctx, m, ocVersion); err != nil {
			return 0, err
		}
	}
	return major, nil
}

// herdrOpenTab opens the checkout's workspace and a tab in it. Both
// failures need no cleanup: nothing pane-shaped exists yet.
func herdrOpenTab(ctx context.Context, m Machine, co ghws.Checkout, task Task, it model.Item) (wsID, paneID string, err error) {
	wsID, err = herdrWorkspaceFor(ctx, m, co.Workspace, filepath.Dir(co.Dir))
	if err != nil {
		return "", "", fmt.Errorf("herdr workspace: %w", err)
	}
	tab := fmt.Sprintf("%s %s#%d", task, shortRepo(it.Repo), it.Num)
	paneID, err = herdrNewTab(ctx, m, wsID, co.Dir, tab)
	if err != nil {
		return "", "", fmt.Errorf("herdr tab: %w", err)
	}
	return wsID, paneID, nil
}

// herdrPanePrepared readies the pane for its agent, closing the pane on
// failure: a pane left behind keeps its TUI running with no record, and its
// agent marks the checkout busy for later dispatches. The setup line
// arrives pre-built (paneSetupForMajor) so a build failure refuses before
// any pane exists; this step's failures are the pane's own — a missing bot
// token is reported through botTokenError, naming the machine and ref, a
// failed confinement check through errV2Confinement.
func herdrPanePrepared(ctx context.Context, m Machine, paneID, line, ref string) error {
	if err := herdrPaneReady(ctx, m, paneID, line); err != nil {
		closePane(ctx, m, paneID)
		if errors.Is(err, errBotToken) {
			return botTokenError(m, ref)
		}
		return fmt.Errorf("herdr pane ready: %w", err)
	}
	return nil
}

// herdrPanePassword exports the server password into a v2 TUI pane (FR-005):
// exported into the pane before the server starts, fresh per dispatch so
// one pane's server never accepts another's requests. Headless panes and
// all v1 panes know no password and export nothing. The pane is closed when
// the password cannot be made or exported.
func herdrPanePassword(ctx context.Context, m Machine, paneID, mode string, major int) (string, error) {
	if mode != modeTUI || major != 2 {
		return "", nil
	}
	password, err := tuiPassword()
	if err != nil {
		closePane(ctx, m, paneID)
		return "", err
	}
	if err := herdrPaneRun(ctx, m, paneID, "export OPENCODE_SERVER_PASSWORD="+shellQuote(password)); err != nil {
		closePane(ctx, m, paneID)
		return "", fmt.Errorf("herdr pane password: %w", err)
	}
	return password, nil
}

// herdrAgentStarted starts the agent in its pane. Registration can time
// out even though the command was typed and ran; the dispatch is kept when
// the agent is verifiably in the pane. Otherwise the pane is closed.
func herdrAgentStarted(ctx context.Context, m Machine, name, paneID string, tail []string, mode string) error {
	if err := herdrAgentStart(ctx, m, name, paneID, tail); err != nil {
		if !herdrAgentLaunched(ctx, m, paneID, launchMarker(mode)) {
			closePane(ctx, m, paneID)
			return fmt.Errorf("herdr agent start: %w", err)
		}
	}
	return nil
}

// herdrTUISession starts the TUI server session for a TUI-mode dispatch;
// headless dispatches have no session. An idle TUI would read as finished
// later, and it holds the checkout ("busy") for every later dispatch, so
// the pane is closed when the session cannot be started.
func herdrTUISession(ctx context.Context, m Machine, co ghws.Checkout, paneID string, port int, mode string, major int, password, agent, title, command string, args []string, tm tuiTiming) (string, error) {
	if mode != modeTUI {
		return "", nil
	}
	sessionID, err := tuiStartCommand(ctx, m, co.Dir, paneID, port, major, password, agent, title, command, args, tm)
	if err != nil {
		closePane(ctx, m, paneID)
		return "", err
	}
	return sessionID, nil
}

// AutoDispatch runs one auto pass: for each item, the most urgent task
// auto-dispatch handles (see pipelineTasks), and nothing else on that item
// until that step is done. A step that is waiting (cooldown) or stopped
// (out of rounds, or its last run changed nothing) holds the item
// rather than letting a later step run on a PR that isn't ready for it.
// Only one pass runs at a time, and only in the gh-hud that owns
// dispatch; a pass that would overlap returns nothing. A pass that runs
// out of time (ctx done) stops, leaving the rest to the next. Returns
// human-readable messages, one per dispatch or notice.
func (d *Dispatcher) AutoDispatch(ctx context.Context, items []model.Item) []string {
	d.updateTrain(items)
	if d.localIndex() == nil && len(d.remoteMachines()) == 0 {
		return nil
	}
	if !d.autoMu.TryLock() {
		return nil
	}
	defer d.autoMu.Unlock()
	if !d.owns() {
		return nil
	}
	d.countFixRuns(ctx, items)
	d.readFixRuns(ctx, items, time.Now())
	d.readFullsendReviews(ctx, items)
	msgs := d.superviseAndRebuild(items)
	runs := d.Runs(ctx)
	if moot := d.cancelMoot(ctx, items, runs); len(moot) > 0 {
		msgs = append(msgs, moot...)
		runs = d.Runs(ctx)
	}
	rows := d.Plan(items, runs)
	recovered, started := d.sweepStalls(ctx, rows, runs, time.Now())
	msgs = append(msgs, recovered...)
	if started == nil {
		started = map[string]bool{}
	}
	for _, row := range rows {
		if ctx.Err() != nil {
			// The pass is out of time. The rows left were never tried, so
			// they wait for the next pass rather than fail: a failure here
			// would hold each one for autoRetryFirst.
			break
		}
		ref := row.Item.Ref()
		if ref == "" || started[ref] || d.reserved(ref) {
			continue
		}
		if row.Queued > 0 {
			// A queued row that was missing and is back says so once, on
			// its first pass back (FR-004) — whether it starts this pass,
			// waits for a slot, or is a hand start the hub still owns.
			// queuedBackLine composes under mu and has returned by the
			// time the logger runs, so no log call happens under the
			// lock (FR-006). It also deletes the key, so a row that goes
			// on to start leaves nothing for queueStarted's removal
			// check to say.
			if line := d.queuedBackLine(row); line != "" {
				d.logger()("%s", line)
			}
			// A start you asked for is the hub's to try (StartByHand).
			if !row.Starts() || !row.Expires.IsZero() {
				// A queued row missing from the latest refresh says so
				// once, here, whichever arm caught it: !row.Starts()
				// for a missing row, Expires for a hand-started one
				// (design D4). queuedMissingLine composes under mu and
				// has returned by the time the logger runs, so no log
				// call happens under the lock (FR-006).
				if line := d.queuedMissingLine(row); line != "" {
					d.logger()("%s", line)
				}
				continue
			}
			msg, ok := d.startQueued(ctx, row)
			if msg != "" {
				msgs = append(msgs, msg)
			}
			started[ref] = started[ref] || ok
			continue
		}
		st := row.Stage
		switch st.Kind {
		case StageNext:
		case StageNeedsYou:
			if note := d.stopNote(st, ref); note != "" {
				msgs = append(msgs, note)
			}
			continue
		default:
			continue
		}
		fp := fingerprint(st.Task, row.Item)
		if d.autoBackoff(ref, fp, time.Now()) {
			continue
		}
		rec, err := d.autoStart(ctx, st, row)
		d.noteRunner(ref, st.Task, err)
		if row.Epic != "" {
			// A piece that didn't start pauses like any auto step, so one
			// that can't be placed (its repo has no checkout, or no uf
			// command) stops being next and stops holding its epic's slot.
			retry := d.autoFailed(ref, fp, time.Now(), err)
			if note := d.epicFailNote(row.Epic, ref, err); note != "" {
				if retry > 0 {
					note += fmt.Sprintf(" (retrying in %s unless it changes)", retry)
				}
				msgs = append(msgs, note)
			}
		} else {
			note, ok := d.autoFailNote(st.Task, ref, err)
			if retry := d.autoFailed(ref, fp, time.Now(), err); retry > 0 && !ok {
				note, ok = fmt.Sprintf("auto %s %s failed, retrying in %s unless it changes: %s", st.Task, ref, retry, truncateRunes(err.Error(), 400)), true
			}
			if ok {
				msgs = append(msgs, note)
			}
		}
		if err != nil {
			continue
		}
		started[ref] = true
		if row.Epic != "" {
			msgs = append(msgs, fmt.Sprintf("epic %s: started %s → %s", row.Epic, ref, recordTarget(rec)))
			continue
		}
		msgs = append(msgs, fmt.Sprintf("auto %s %s → %s", st.Task, ref, recordTarget(rec)))
	}
	return msgs
}

// autoStart starts row's next task. The arms live here rather than in
// AutoDispatch so the pass loop stays small enough for the quality
// gates: an epic piece, a gate review, a fix on a PR fullsend owns, a
// step of a piece's pipeline, or the plain dispatch.
func (d *Dispatcher) autoStart(ctx context.Context, st Stage, row PlanRow) (Record, error) {
	switch {
	case row.Epic != "":
		return d.startEpicPiece(ctx, row)
	case st.Task == TaskReview && d.gatePiece(row.Item):
		return d.runGate(ctx, row.Item)
	case st.Task.onPRHead() && d.fullsendOwnsPR(row.Item):
		return d.postFix(ctx, st.Task, row.Item)
	case d.isPieceStep(st.Task, row.Item):
		return d.startPieceStep(ctx, st.Task, row.Item)
	}
	return d.Dispatch(ctx, st.Task, row.Item, true)
}

// RecordRefreshDiagnostics stores a defensive copy of the last refresh's
// diagnostics — errs, the sections whose fetch failed, and cutShort, the
// sections that showed fewer items than they matched — so a later auto pass
// can append them as correlational context when a queued item turns out to
// be missing from that refresh. The hub stores each fetch's result right
// after the fetch, before the snapshot is published and before
// AutoDispatch runs. It only copies state under mu (FR-006): nothing here
// logs, so the mutex never spans a logger call, and a clean fetch clears
// both slices, so no cause is invented from a stale one.
func (d *Dispatcher) RecordRefreshDiagnostics(errs []model.SectionError, cutShort []model.SectionCut) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.lastRefreshErrors = slices.Clone(errs)
	d.lastRefreshCutShort = slices.Clone(cutShort)
}

// queuedMissingLine is the once-per-edge log line for a queued row whose
// PR or issue the latest refresh didn't carry (FR-003):
// "queued <task> <ref> missing: not in the latest refresh", with the last
// fetch's diagnostics appended as correlational context when the hub
// recorded any (FR-005) — the Cause from model.FormatDiagnostics, the one
// renderer the hub's own fetch lines use (design D6), appended verbatim.
// It returns "" once the row's QueueEntry.key() (task|ref) is in
// queueMissingLogged, and for any row that isn't Missing, so later passes
// over a still-missing row stay quiet. Task and ref reach the line through
// model.LogSafeText — defense in depth beyond the menu-validated task and
// the validated owner/repo#N (FR-001) — and the cause arrives already
// sanitized. The whole transition — edge test, mark, cause copy — happens
// under mu, and the mutex is released before the caller logs the line
// (FR-006): another path touching the same key can't race past the mark,
// and the best-effort logger never runs under the lock. Like capNoted, the
// map is born at its first write: reading a nil map is safe, writing one
// is not.
func (d *Dispatcher) queuedMissingLine(row PlanRow) string {
	if !row.Missing {
		return ""
	}
	e := QueueEntry{Ref: row.Item.Ref(), Task: row.Task}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.queueMissingLogged[e.key()] {
		return ""
	}
	if d.queueMissingLogged == nil {
		d.queueMissingLogged = map[string]bool{}
	}
	d.queueMissingLogged[e.key()] = true
	return fmt.Sprintf("queued %s %s missing: not in the latest refresh%s",
		model.LogSafeText(string(e.Task)), model.LogSafeText(e.Ref),
		model.FormatDiagnostics(d.lastRefreshErrors, d.lastRefreshCutShort).Cause)
}

// queuedBackLine is the once-per-edge return log line for a queued row
// whose PR or issue the latest refresh carries again (FR-004):
// "queued <task> <ref> back in refresh". It returns "" for a row that is
// still Missing (that edge is queuedMissingLine's) and once the row's
// QueueEntry.key() (task|ref) has left queueMissingLogged — so a later
// pass over a present row stays quiet, and a row that goes on to start
// leaves nothing for the removal checks to say. Task and ref reach the
// line through model.LogSafeText — defense in depth beyond the
// menu-validated task and the validated owner/repo#N (FR-001). The edge
// test and delete both happen under mu, and the mutex is released before
// the caller logs the line (FR-006): a removal path racing this pass
// can't see the key again. Reading a nil map is safe (queuedMissingLine).
func (d *Dispatcher) queuedBackLine(row PlanRow) string {
	if row.Missing {
		return ""
	}
	e := QueueEntry{Ref: row.Item.Ref(), Task: row.Task}
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.queueMissingLogged[e.key()] {
		return ""
	}
	delete(d.queueMissingLogged, e.key())
	return fmt.Sprintf("queued %s %s back in refresh",
		model.LogSafeText(string(e.Task)), model.LogSafeText(e.Ref))
}

// MenuChoice is one dispatchable task for a dashboard row with its best
// current target (best effort, from cached machine state; placement is
// finalized at dispatch time).
type MenuChoice struct {
	Task   Task
	Cmd    string
	Target string // "workspace" locally, "machine:workspace" remotely
	// Suggested: the item's state calls for the task (MenuTasks). Only
	// ItemChoices offers others.
	Suggested bool
}

// MenuChoices lists the row's dispatchable tasks and where each would
// run, using cached machine state only (no I/O; safe from the UI loop).
func (d *Dispatcher) MenuChoices(it model.Item) []MenuChoice {
	out, _ := d.MenuChoicesWhy(it)
	return out
}

// MenuChoicesWhy is MenuChoices plus, when it offers nothing, why not:
// one line for a person ("an agent is already running on it (lap2:acme@x)").
func (d *Dispatcher) MenuChoicesWhy(it model.Item) ([]MenuChoice, string) {
	return d.choices(it, MenuTasks(it))
}

// ItemChoices is MenuChoices for an item you name: every task that fits
// its kind (KindTasks), the ones its state calls for first and marked
// Suggested, since you picked the item and know what it needs.
func (d *Dispatcher) ItemChoices(it model.Item) []MenuChoice {
	out, _ := d.ItemChoicesWhy(it)
	return out
}

// ItemChoicesWhy is ItemChoices plus, when it offers nothing, why not.
func (d *Dispatcher) ItemChoicesWhy(it model.Item) ([]MenuChoice, string) {
	return d.choices(it, HandTasks(it))
}

// HandTasks are the tasks ItemChoices offers on an item you name: the
// ones its state calls for (MenuTasks) first, then every other task that
// fits its kind, less a review the org's review app does. (StartByHand
// takes any task that fits the kind.)
func HandTasks(it model.Item) []Task {
	tasks := MenuTasks(it)
	for _, t := range KindTasks(it.Kind) {
		if t == TaskReview && appReviewsMine(it) {
			continue
		}
		if !slices.Contains(tasks, t) {
			tasks = append(tasks, t)
		}
	}
	return tasks
}

// KindTasks are the tasks that can run on an item of kind k, in TaskOrder:
// a PR's (rebase, ci, feedback, review), or an issue's.
func KindTasks(k model.Kind) []Task {
	switch k {
	case model.KindPR:
		return []Task{TaskRebase, TaskCI, TaskFeedback, TaskReview}
	case model.KindIssue:
		return []Task{TaskIssue}
	}
	return nil
}

// choices places each task, best target first. With none, why says why,
// checked in the order Dispatch refuses: the human gate, a live run on the
// item, no command for any task, then no machine or checkout free.
func (d *Dispatcher) choices(it model.Item, tasks []Task) (out []MenuChoice, why string) {
	if humanGated(it, d.o().HumanGate) {
		return nil, "a person handles it (the " + d.o().HumanGate + " label)"
	}
	if len(tasks) == 0 {
		return nil, "no agent task fits it now"
	}
	v := d.cachedView()
	// Dispatch refuses a second agent on an item anywhere in the fleet.
	if r, ok := v.liveRef[it.Ref()]; ok {
		return nil, fmt.Sprintf("an agent is already running on it (%s, %s)", r.Task, recordTarget(r))
	}
	suggested := MenuTasks(it)
	var whys []string
	configured := 0
	for _, task := range d.withLean(it, tasks) {
		cmd, ok := d.commandFor(task, it)
		if !ok {
			continue
		}
		configured++
		cs := candidates(v, task, it, d.o().InstancesOnly)
		if len(cs) == 0 {
			if w := noPlacement(v, task, it, d.o().InstancesOnly); !slices.Contains(whys, w) {
				whys = append(whys, w)
			}
			continue
		}
		out = append(out, MenuChoice{Task: task, Cmd: cmd, Target: placementLabel(cs[0]), Suggested: slices.Contains(suggested, task)})
	}
	switch {
	case len(out) > 0:
		return out, ""
	case configured == 0:
		names := make([]string, len(tasks))
		for i, t := range tasks {
			names[i] = string(t)
		}
		return nil, "no command is set for " + strings.Join(names, ", ") + " (config [tasks])"
	}
	return nil, strings.Join(whys, "; ")
}

// MachineUsage is per-machine slot usage for the status line.
type MachineUsage struct {
	Name string
	Used int
	Max  int  // 0 for a services box
	OK   bool // reachable and in dispatch; false renders as "—"
	// Role is RoleAgents (the machine runs agents) or RoleServices (a
	// fleet member that runs none: rollouts reach it, dispatch never
	// does). "" from an older hub means RoleAgents.
	Role string
	// Off: an agent machine taken out of dispatch ([[machines]]
	// enabled = false). Never set for a services box, which is never in it.
	Off bool
	// Opencode is the machine's opencode version as last polled (e.g.
	// "1.14.2"); "" when not known yet or opencode didn't answer.
	Opencode string
}

// The machine roles MachineUsage reports.
const (
	RoleAgents   = "agents"
	RoleServices = "services"
)

// Services reports whether u is a services box: in the fleet, never in
// dispatch.
func (u MachineUsage) Services() bool { return u.Role == RoleServices }

// MachineUsage reports live dispatch counts per machine (local first,
// then config order).
func (d *Dispatcher) MachineUsage(ctx context.Context) []MachineUsage {
	snaps := d.agentsSnapshot(ctx)
	// The hub's agents poll lands here: refresh reachability too, so the
	// cached view the menus, choices and Explain read is filled soon after
	// a start and stays current without a dispatch attempt (#899).
	d.reachability(ctx)
	live := map[string]int{}
	for _, r := range d.snapshot() {
		if recordLive(r, snaps[r.Machine].agents) {
			live[r.Machine]++
		}
	}
	out := []MachineUsage{{Name: config.HubMachine, Used: live[""], Max: d.o().MaxConcurrent, OK: true, Role: RoleAgents,
		Opencode: d.opencodeVersion(d.localMachine())}}
	for _, m := range d.o().Machines {
		u := MachineUsage{
			Name:     m.Name,
			Used:     live[m.Name],
			Max:      m.Max,
			OK:       m.Enabled && snaps[m.Name].ok,
			Role:     RoleAgents,
			Off:      !m.Enabled,
			Opencode: d.opencodeVersion(m),
		}
		if m.NoAgents {
			u.Role, u.Off, u.Max = RoleServices, false, 0
		}
		out = append(out, u)
	}
	return out
}

// localMachine is the hub machine; its slot count is the top-level
// max_concurrent.
func (d *Dispatcher) localMachine() Machine {
	o := d.o()
	return Machine{Name: config.HubMachine, Max: o.MaxConcurrent, GhwsRoot: o.Root, Enabled: true, Local: true,
		Labels: o.LocalLabels, ExcludeLabels: o.LocalExcludeLabels}
}

// remoteMachines returns the enabled remote machines in config order.
func (d *Dispatcher) remoteMachines() []Machine {
	var out []Machine
	for _, m := range d.o().Machines {
		if m.Enabled {
			out = append(out, m)
		}
	}
	return out
}

// machineFor resolves a record/session Machine field back to a Machine.
func (d *Dispatcher) machineFor(name string) Machine {
	for _, m := range d.o().Machines {
		if m.Name == name {
			return m
		}
	}
	d.optsMu.RLock()
	defer d.optsMu.RUnlock()
	for _, m := range d.retired {
		if m.Name == name {
			return m
		}
	}
	return d.localMachine()
}

// buildState assembles the scheduler's view: live records, reachability,
// and per-machine indexes. Remote indexes come from the TTL cache; a
// missing one is fetched synchronously.
func (d *Dispatcher) buildState(ctx context.Context) machineView {
	v := d.cachedViewBase(d.agentsSnapshot(ctx), d.reachability(ctx))
	for _, m := range v.remotes {
		v.index[m.Name] = d.remoteIndex(ctx, m)
	}
	return v
}

// cachedView builds a machineView from caches only (no I/O), for
// synchronous UI paths.
func (d *Dispatcher) cachedView() machineView {
	d.cacheMu.Lock()
	snaps := d.agentsCache
	reach := d.reachCache
	indexes := make(map[string]*ghws.Index, len(d.indexCache))
	for name, e := range d.indexCache {
		indexes[name] = e.ix
	}
	d.cacheMu.Unlock()
	if snaps == nil {
		snaps = map[string]agentSnapshot{}
	}
	unprobed := reach == nil
	if unprobed {
		reach = map[string]bool{}
	}
	v := d.cachedViewBase(snaps, reach)
	// Not probed yet is not unreachable: until the first probe, remotes
	// are offered and Dispatch, which probes, has the last word (#899).
	v.reachUnknown = unprobed
	for name, ix := range indexes {
		v.index[name] = ix
	}
	return v
}

// cachedViewBase assembles a machineView from the given agent snapshots
// and reachability map over the dispatcher's records.
func (d *Dispatcher) cachedViewBase(snaps map[string]agentSnapshot, reach map[string]bool) machineView {
	v := machineView{
		local:           d.localMachine(),
		remotes:         d.remoteMachines(),
		reach:           reach,
		live:            map[string]int{},
		liveRefMachines: map[string]map[string]bool{},
		liveRef:         map[string]Record{},
		liveDirs:        map[string]map[string]bool{},
		draining:        d.drainSnapshot(),
		index:           map[string]*ghws.Index{"": d.localIndex()},
		first:           d.o().First,
		overlays:        d.o().Overlays,
		runsOn:          func(agent, machine string) bool { return d.o().Agents[agent].RunsOn(machine) },
		overlayWork:     d.overlayWorkSnapshot(),
	}
	if d.o().Runner != "herdr" {
		v.remotes = nil // remote dispatch requires the herdr runner
	}
	recs := d.snapshot()
	v.leftovers = leftoverRefs(recs)
	for _, r := range recs {
		if !recordLive(r, snaps[r.Machine].agents) {
			continue
		}
		v.live[r.Machine]++
		if v.liveRefMachines[r.Ref] == nil {
			v.liveRefMachines[r.Ref] = map[string]bool{}
		}
		v.liveRefMachines[r.Ref][r.Machine] = true
		if _, ok := v.liveRef[r.Ref]; !ok {
			v.liveRef[r.Ref] = r
		}
		if v.liveDirs[r.Machine] == nil {
			v.liveDirs[r.Machine] = map[string]bool{}
		}
		v.liveDirs[r.Machine][r.Dir] = true
	}
	// A checkout being reindexed or kept up takes no dispatch
	// (deweyreindex.go, upkeep.go).
	held := d.reindexingDirs()
	for mk, dir := range d.upkeepingDirs() {
		if v.liveDirs[mk] == nil {
			v.liveDirs[mk] = map[string]bool{}
		}
		v.liveDirs[mk][dir] = true
	}
	for mk, dir := range held {
		if v.liveDirs[mk] == nil {
			v.liveDirs[mk] = map[string]bool{}
		}
		v.liveDirs[mk][dir] = true
	}
	return v
}

// recordTarget renders a dispatch record's target for messages.
func recordTarget(rec Record) string {
	switch {
	case rec.Machine == "":
		return rec.Workspace
	case rec.Workspace == "":
		return rec.Machine
	}
	return rec.Machine + ":" + rec.Workspace
}

// machineLabel names a machine for error messages.
func machineLabel(m Machine) string {
	if m.Local {
		return config.HubMachine
	}
	return m.Name
}

// recordMachineLabel names the machine a record runs on ("" = the hub).
func recordMachineLabel(r Record) string {
	if r.Machine == "" {
		return config.HubMachine
	}
	return r.Machine
}

// rawSession mirrors one entry of `opencode session list --format json`.
type rawSession struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Updated   int64  `json:"updated"`
	Created   int64  `json:"created"`
	Directory string `json:"directory"`
}

// decodeSessions decodes `opencode session list --format json` output from a
// host running the given opencode major into canonical rawSession values.
// The major comes from the version probe at the call site (majorFor, task
// 2.1), never from the payload, so a host whose major is neither 1 nor 2
// fails closed here instead of being parsed with a guessed decoder (design
// D1: version-dispatched parsing, not shape sniffing).
func decodeSessions(major int, out []byte) ([]rawSession, error) {
	switch major {
	case 1:
		// v1's tags and unmarshal, exactly as listSessions has always
		// decoded them (FR-010: v1 behaviour stays unchanged).
		var raw []rawSession
		if err := json.Unmarshal(out, &raw); err != nil {
			return nil, fmt.Errorf("opencode session list: %w", err)
		}
		return raw, nil
	case 2:
		return decodeV2Sessions(out)
	default:
		return nil, fmt.Errorf("opencode session list: unsupported opencode major %d", major)
	}
}

// v2RawSession mirrors one entry of a v2 session list as its own tagged
// shape, separate from rawSession's v1 tags, so a later v2 key change moves
// this struct without touching the v1 decoder (design D3). The five
// canonical keys keep their v1 names and units — updated and created are
// epoch milliseconds under both majors, which the existing
// time.UnixMilli(r.Updated) readers rely on — so they map across unchanged;
// projectId is v2-only and is dropped here because nothing downstream reads
// it, and a title that v2 omits entirely when unset decodes to the zero
// value rather than an error.
type v2RawSession struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Updated   int64  `json:"updated"`
	Created   int64  `json:"created"`
	ProjectID string `json:"projectId"`
	Directory string `json:"directory"`
}

// decodeV2Sessions decodes a v2 session list into canonical rawSession
// values, normalizing the v2 shape so callers downstream of the listing keep
// one canonical type across majors.
func decodeV2Sessions(out []byte) ([]rawSession, error) {
	var raw []v2RawSession
	if err := json.Unmarshal(out, &raw); err != nil {
		return nil, fmt.Errorf("opencode session list: %w", err)
	}
	sessions := make([]rawSession, len(raw))
	for i, r := range raw {
		sessions[i] = rawSession{
			ID:        r.ID,
			Title:     r.Title,
			Updated:   r.Updated,
			Created:   r.Created,
			Directory: r.Directory,
		}
	}
	return sessions, nil
}

// sessionListOut runs `opencode session list` rooted at dir on the machine
// and returns its raw JSON output. opencode scopes session listings per
// project, so sessions in a workspace are only visible when the listing
// runs from that workspace's directory; an empty dir lists the current
// directory's project only. Remotes run their own opencode through the
// login shell.
//
// The argv is version-dispatched (task 3.1): v1's is unchanged, and v2
// prefixes --standalone — without it a v2 CLI waits on the background
// service a dispatch machine does not run, and never returns (measured
// against the pinned binary; same fix as v2ExportChildSession).
func sessionListOut(ctx context.Context, m Machine, dir string, major int) (string, error) {
	bin := "opencode"
	if m.Local {
		bin = opencodeBinary()
	}
	argv := []string{bin, "session", "list", "-n", "60", "--format", "json"}
	if major == 2 {
		argv = append([]string{bin, "--standalone"}, argv[1:]...)
	}
	out, err := m.Run(ctx, dir, argv...)
	if err != nil {
		return "", fmt.Errorf("opencode session list: %w", err)
	}
	return out, nil
}

// listSessionsVersioned is the listSessions hook's default: the version
// half of the session read (task 2.2). The principal's opencode major is
// read at the point of use (majorFor, task 2.1) and the listing is decoded
// with the decoder that major demands — version-dispatched parsing, never
// shape sniffing (design D1). A probe that fails, or a major neither
// decoder handles, fails closed: the error goes back to the caller, which
// reports the session read unknown instead of parsing with a stale or
// guessed version (FR-001, FR-002).
func (d *Dispatcher) listSessionsVersioned(ctx context.Context, m Machine, dir string) ([]rawSession, error) {
	major, err := d.majorFor(ctx, m)
	if err != nil {
		return nil, err
	}
	// The guard fails before the listing runs: a major without an argv
	// must not run one anyway. The wrap keeps decodeSessions' error text,
	// so callers see one shape of refusal.
	if err := supportedMajor(major); err != nil {
		return nil, fmt.Errorf("opencode session list: %w", err)
	}
	out, err := d.sessionListOut(ctx, m, dir, major)
	if err != nil {
		return nil, err
	}
	return decodeSessions(major, []byte(out))
}

// exportSessionVersioned is the export hook's default: the version half
// of the transcript read (task 3.1). The principal's opencode major is
// read at the point of use and the export runs with the argv that major
// demands (exportSession); a probe that fails, or a major neither argv
// serves, fails closed with the exact reason instead of running a v1 or
// v2 shape against it (design D1, FR-005).
func (d *Dispatcher) exportSessionVersioned(ctx context.Context, m Machine, dir, id string) (string, error) {
	major, err := d.majorFor(ctx, m)
	if err != nil {
		return "", fmt.Errorf("opencode export: %w", err)
	}
	if err := supportedMajor(major); err != nil {
		return "", fmt.Errorf("opencode export: %w", err)
	}
	return exportSession(ctx, m, dir, id, major)
}

// sessionScanDirs is one checkout dir per repo: opencode keys sessions
// by project (the repo), so a listing in any checkout returns the sessions
// of every checkout of that repo (each carries its own directory). One
// listing per checkout took over a minute on a hub with ~100 checkouts.
func (d *Dispatcher) sessionScanDirs() []string {
	ix := d.localIndex()
	if ix == nil {
		return d.o().Dirs
	}
	seen := map[string]bool{}
	var out []string
	for _, dir := range d.localDirs(ix) {
		repo := ix.RepoFor(dir)
		if repo != "" {
			if seen[repo] {
				continue
			}
			seen[repo] = true
		}
		out = append(out, dir)
	}
	return out
}

// sessionScanTTL is how long a checkout's session listing is reused. Each
// listing starts opencode (seconds each), and a hub has dozens of repos.
const sessionScanTTL = 2 * time.Minute

type sessionScan struct {
	at  time.Time
	raw []rawSession
}

// scanDir lists dir's sessions through a per-dir cache: a fresh listing
// is reused, a failed one falls back to the last good one, and a listing
// already in flight (an overlapping refresh) is never started twice.
func (d *Dispatcher) scanDir(ctx context.Context, m Machine, dir string) ([]rawSession, error) {
	d.scanMu.Lock()
	if d.scans == nil {
		d.scans, d.scanning = map[string]sessionScan{}, map[string]bool{}
	}
	prev, ok := d.scans[dir]
	if ok && time.Since(prev.at) < sessionScanTTL {
		d.scanMu.Unlock()
		return prev.raw, nil
	}
	if d.scanning[dir] {
		d.scanMu.Unlock()
		if ok {
			return prev.raw, nil
		}
		return nil, fmt.Errorf("opencode session list: already running in %s", dir)
	}
	d.scanning[dir] = true
	d.scanMu.Unlock()

	rs, err := d.listSessions(ctx, m, dir)
	d.scanMu.Lock()
	defer d.scanMu.Unlock()
	delete(d.scanning, dir)
	if err != nil {
		if ok {
			return prev.raw, nil
		}
		return nil, err
	}
	d.scans[dir] = sessionScan{at: time.Now(), raw: rs}
	return rs, nil
}

// invalidateScan drops the cached session listings of dir's repo (every
// checkout that shares it), after a run started or finished there.
func (d *Dispatcher) invalidateScan(dir string) {
	repo := ""
	ix := d.localIndex()
	if ix != nil {
		repo = ix.RepoFor(dir)
	}
	d.scanMu.Lock()
	defer d.scanMu.Unlock()
	for k := range d.scans {
		if samePath(k, dir) || (repo != "" && ix.RepoFor(k) == repo) {
			delete(d.scans, k)
		}
	}
}

// remoteRecordWindow is how long a remote dispatch record stays in the
// sessions panel once it is no longer live (v1 does not scan remote
// opencode sessions, so records are the only history).
const remoteRecordWindow = 24 * time.Hour

// Sessions lists opencode sessions under the ghws root, joined with
// dispatch records (matched by title and directory) so gh-hud-dispatched
// sessions carry task, log, and running/failed state. Every configured
// workspace checkout dir is scanned in parallel (the listing is
// per-project); with no Dirs only the current directory's project is
// listed. Remote machines contribute gh-hud's own records plus their live
// herdr agents (best effort).
func (d *Dispatcher) Sessions(ctx context.Context) ([]Session, error) {
	// Live herdr agents enrich sessions with run state (working/blocked).
	// Best effort: without a herdr server the plain session scan still
	// works. Read first, while the deadline is fresh: the scan below can
	// take most of it.
	snaps := d.agentsSnapshot(ctx)
	dirs := d.sessionScanDirs()
	if len(dirs) == 0 {
		dirs = []string{""}
	}
	local := d.localMachine()
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		raw  []rawSession
		seen = map[string]bool{}
		errs int
	)
	sem := make(chan struct{}, 6)
	for _, dir := range dirs {
		wg.Add(1)
		go func(dir string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			rs, err := d.scanDir(ctx, local, dir)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs++
				return
			}
			for _, r := range rs {
				if !seen[r.ID] {
					seen[r.ID] = true
					raw = append(raw, r)
				}
			}
		}(dir)
	}
	wg.Wait()
	if len(raw) == 0 && errs > 0 {
		return nil, fmt.Errorf("opencode session list failed in all %d workspace dirs", errs)
	}
	recs := d.snapshot()
	prefix := d.o().Root
	if prefix != "" {
		prefix = normPath(prefix)
	}
	prefix += string(filepath.Separator)

	localAgents := snaps[""].agents
	localLabels := snaps[""].labels
	// A foreign session borrows the live state of a herdr agent in its
	// directory only when no dispatch record owns that agent's pane, and
	// only the directory's newest session does: one agent is one running
	// session, never every session that shares its checkout.
	owned := map[string]bool{}
	for _, rec := range recs {
		if rec.Machine == "" && rec.PaneID != "" && !finished(rec) {
			owned[rec.PaneID] = true
		}
	}
	agentByPane := map[string]herdrAgent{}
	agentByDir := map[string]herdrAgent{}
	for _, a := range localAgents {
		agentByPane[a.PaneID] = a
		if _, ok := agentByDir[normPath(a.Cwd)]; !ok && !owned[a.PaneID] {
			agentByDir[normPath(a.Cwd)] = a
		}
	}
	newestInDir := map[string]rawSession{}
	for _, r := range raw {
		if cur, ok := newestInDir[normPath(r.Directory)]; !ok || r.Updated > cur.Updated {
			newestInDir[normPath(r.Directory)] = r
		}
	}

	sessions := make([]Session, 0, len(raw))
	for _, r := range raw {
		if !strings.HasPrefix(normPath(r.Directory), prefix) {
			continue
		}
		s := Session{
			ID:        r.ID,
			Title:     r.Title,
			Directory: r.Directory,
			UpdatedAt: time.UnixMilli(r.Updated),
		}
		for i := range recs {
			rec := &recs[i]
			if rec.Machine != "" {
				continue // remote records are synthesized below
			}
			if rec.SessionID != "" {
				if rec.SessionID != r.ID {
					continue
				}
			} else if rec.Title != r.Title || !samePath(rec.Dir, r.Directory) {
				continue
			}
			s.Task = rec.Task
			s.RunID = runID(*rec)
			s.Log = rec.Log
			s.Workspace = rec.Workspace
			s.Ref = rec.Ref
			switch {
			case rec.ExitCode != nil:
				s.Failed = *rec.ExitCode != 0
			case rec.FinishedAt != nil:
				s.Unknown, s.Note = true, rec.FinishError
			case rec.Runner == "herdr":
				s.PaneID, s.WSID = rec.PaneID, rec.WSID
				// Presence in the agent list means an agent process is live
				// in the pane (entries clear on exit); headless runs report
				// idle/unknown rather than working, so presence — not the
				// status word — is the running signal. Blocked is TUI-state
				// derived and only set for screen-recognized agents.
				if a, ok := agentByPane[rec.PaneID]; ok && recordLive(*rec, localAgents) {
					s.State = a.Status
					s.Running = true
					s.Blocked = a.Status == "blocked"
				}
			case pidAlive(rec.PID):
				s.Running = true
			}
			break
		}
		if s.Task == "" {
			// Foreign session: still surface live herdr agent state for it.
			if a, ok := agentByDir[normPath(r.Directory)]; ok && newestInDir[normPath(r.Directory)].ID == r.ID {
				s.State = a.Status
				s.Running = true
				s.Blocked = a.Status == "blocked"
				s.PaneID, s.WSID = a.PaneID, a.WorkspaceID
				if s.Workspace == "" {
					s.Workspace = localLabels[a.WorkspaceID]
				}
			}
		}
		sessions = append(sessions, s)
	}

	// Remote machines: gh-hud's own records plus live herdr agents. v1
	// does not scan remote opencode sessions. Touching the index cache
	// here keeps placement indexes fresh in the background.
	for _, m := range d.remoteMachines() {
		d.remoteIndex(ctx, m)
		snap := snaps[m.Name]
		agentByPane := map[string]herdrAgent{}
		for _, a := range snap.agents {
			agentByPane[a.PaneID] = a
		}
		used := map[string]bool{}
		for _, rec := range recs {
			if rec.Machine != m.Name {
				continue
			}
			live := recordLive(rec, snap.agents)
			if !live && rec.ExitCode == nil && time.Since(rec.StartedAt) > remoteRecordWindow {
				continue
			}
			id := rec.AgentName
			if id == "" {
				id = rec.PaneID
			}
			s := Session{
				ID:        m.Name + "/" + id,
				Title:     rec.Title,
				Directory: rec.Dir,
				UpdatedAt: rec.StartedAt,
				Task:      rec.Task,
				Log:       rec.Log,
				Workspace: rec.Workspace,
				Ref:       rec.Ref,
				Machine:   rec.Machine,
				PaneID:    rec.PaneID,
				WSID:      rec.WSID,
				RunID:     runID(rec),
			}
			a, listed := agentByPane[rec.PaneID]
			if listed {
				used[a.PaneID] = true // live, or a finished TUI still closing
			}
			switch {
			case live && rec.Agent != "":
				// herdr's status for a headless agent is a guess from a
				// pane that shows only its log.
				s.State, s.Running = "working", true
			case live && listed:
				s.State = a.Status
				s.Running = true
				s.Blocked = a.Status == "blocked"
			}
			if !live && rec.ExitCode != nil {
				s.Failed = *rec.ExitCode != 0
			} else if rec.FinishedAt != nil {
				s.Unknown, s.Note = true, rec.FinishError
			}
			sessions = append(sessions, s)
		}
		if !snap.ok {
			continue
		}
		for _, a := range snap.agents {
			if used[a.PaneID] {
				continue // pane already shown via a record
			}
			sessions = append(sessions, Session{
				ID:        m.Name + "/" + a.Name,
				Title:     a.TerminalTitle,
				Directory: a.Cwd,
				UpdatedAt: time.Now(),
				Machine:   m.Name,
				State:     a.Status,
				Running:   true,
				Blocked:   a.Status == "blocked",
				PaneID:    a.PaneID,
				WSID:      a.WorkspaceID,
				Workspace: snap.labels[a.WorkspaceID],
			})
		}
	}

	for i := range sessions {
		if sessions[i].Blocked {
			sessions[i].BlockedSince = d.blockedAt(sessions[i].Machine, sessions[i].PaneID)
		}
	}

	sort.SliceStable(sessions, func(i, j int) bool {
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
	return sessions, nil
}

// Watch opens a viewer for the session via the configured watch command.
// The command runs fully detached: stdio is redirected to /dev/null (the
// Ghostty bundle binary blocks until its window closes and must not touch
// the TUI's terminal) and the child is reaped in the background, so no
// viewer can freeze the dashboard.
func (d *Dispatcher) Watch(s Session) error {
	if s.PaneID != "" {
		return d.watchHerdr(s)
	}
	if s.Log == "" {
		return fmt.Errorf("no log for this session (not dispatched by gh-hud)")
	}
	cmdStr := d.o().WatchCmd
	cmdStr = strings.ReplaceAll(cmdStr, "{log}", s.Log)
	cmdStr = strings.ReplaceAll(cmdStr, "{session}", s.ID)
	cmdStr = strings.ReplaceAll(cmdStr, "{dir}", s.Directory)
	return detachLaunch(cmdStr)
}

// watchHerdr focuses the agent's workspace on its machine and attaches a
// read-write herdr terminal so the user can answer prompts in the agent's
// pane directly.
func (d *Dispatcher) watchHerdr(s Session) error {
	m := d.machineFor(s.Machine)
	if s.WSID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = herdrRun(ctx, m, "workspace", "focus", s.WSID)
	}
	cmdStr := d.o().HerdrWatchCmd
	cmdStr = strings.ReplaceAll(cmdStr, "{workspace}", s.WSID)
	cmdStr = strings.ReplaceAll(cmdStr, "{pane}", s.PaneID)
	if !m.Local {
		cmdStr = attachMachineCmd(cmdStr, m.Name)
	}
	return detachLaunch(cmdStr)
}

// attachMachineCmd points a herdr attach command at a remote machine: a
// {machine} placeholder is replaced with "--machine <name>", otherwise
// the flag is appended (correct for the default `ghostty -e herdr`).
func attachMachineCmd(cmdStr, name string) string {
	if strings.Contains(cmdStr, "{machine}") {
		return strings.ReplaceAll(cmdStr, "{machine}", "--machine "+name)
	}
	return cmdStr + " --machine " + name
}

// detachLaunch starts a shell command fully detached: stdio is redirected
// to /dev/null (the Ghostty bundle binary blocks until its window closes
// and must not touch the TUI's terminal) and the child is reaped in the
// background, so no viewer can freeze the dashboard.
func detachLaunch(cmdStr string) error {
	cmd := exec.Command("sh", "-c", cmdStr)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if devnull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil {
		cmd.Stdin = devnull
		cmd.Stdout = devnull
		cmd.Stderr = devnull
		defer devnull.Close()
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// preflight brings the checkout to a clean, upstream-synced default
// branch, on the target machine. Never assumes workspace state: dirty
// trees follow the dirty policy, local divergence from upstream is
// refused, never clobbered.
func (d *Dispatcher) preflight(ctx context.Context, m Machine, dir string, task Task, ref string) (string, error) {
	git := func(args ...string) (string, error) {
		argv := append([]string{"git"}, args...)
		return m.Run(ctx, dir, argv...)
	}

	out, err := git("status", "--porcelain", "--untracked-files=all")
	if err != nil {
		if !m.Local {
			return "", fmt.Errorf("%w: %w", errMachineUnreachable, err)
		}
		return "", err
	}
	if slices.ContainsFunc(nonEmptyLines(out), cacheChurn) {
		// Dewey's cache churn isn't work, but it would stop the
		// fast-forward below: put it back (#156).
		if _, err := m.shell(ctx, "cd -- "+shellQuoteTilde(dir)+" || exit 1\n"+restoreCacheScript("")); err != nil {
			return "", fmt.Errorf("restore Dewey's cache: %w", err)
		}
	}
	// Sibling churn: restore .uf/sibling-repos.yaml when narrow predicate holds (DCF-FR-002, DCF-FR-007).
	restoreFailed := false
	if strings.Contains(out, siblingFile) {
		if err := verifySiblingPath(dir); err != nil {
			fmt.Fprintf(os.Stderr, "sibling restore verification failed: %s: verification: %v\n", dir, err)
		} else if siblingChurn(dir) {
			if _, err := git("checkout", "HEAD", "--", siblingFile); err != nil {
				fmt.Fprintf(os.Stderr, "sibling restore failed: %s: restore: %v\n", dir, err)
				restoreFailed = true
			} else if err := verifySiblingPath(dir); err != nil {
				fmt.Fprintf(os.Stderr, "sibling restore re-verification failed: %s: re-verification: %v\n", dir, err)
				restoreFailed = true
			} else {
				fmt.Fprintf(os.Stderr, "sibling restore: %s: restored: predicate true\n", dir)
				// Re-read status after successful restore so dirty check reflects cleaned tree.
				// A failed refresh must never leave a stale porcelain trusted as
				// clean (DCF-FR-002 fail closed): keep the pre-restore status,
				// which still counts the sibling file, and mark the restore failed.
				if refreshed, rerr := git("status", "--porcelain", "--untracked-files=all"); rerr != nil {
					fmt.Fprintf(os.Stderr, "sibling restore: %s: status refresh failed: %v\n", dir, rerr)
					restoreFailed = true
				} else {
					out = refreshed
				}
			}
		} else {
			fmt.Fprintf(os.Stderr, "sibling restore: %s: predicate false\n", dir)
		}
	}
	stash := ""
	if n := len(dirtyLinesForRootWithRestore(dir, out, restoreFailed)); n > 0 {
		// With dirty = refuse, dispatchCore already checked before the
		// session scan; anything here appeared since (e.g. a lockfile the
		// scan's opencode bootstrap rewrote) and still refuses.
		switch d.o().Dirty {
		case "stash", "stash-tracked":
			stash = fmt.Sprintf("gh-hud/%s/%s/%d", task, sanitize(ref), time.Now().Unix())
			args := []string{"stash", "push", "-m", stash}
			if d.o().Dirty == "stash" {
				args = append(args, "-u")
			}
			if _, err := git(args...); err != nil {
				return "", err
			}
		default:
			return "", fmt.Errorf("%s", d.leftNote(m, dir, fmt.Sprintf("dirty checkout: %d uncommitted file(s) in %s (set dirty = \"stash\" to auto-stash)", n, filepath.Base(dir))))
		}
	}

	short, err := upstreamDefault(git)
	if err != nil {
		return "", fmt.Errorf("%s: %w", filepath.Base(dir), err)
	}
	if _, err := git("fetch", "upstream", short); err != nil {
		if !remoteRefGone(err) {
			return "", err
		}
		// Upstream may have renamed its default branch since.
		def, ferr := followRename(ctx, m, dir)
		if ferr != nil || def == "" || def == short {
			return "", err
		}
		short = def
	}
	before := headOf(ctx, m, dir)
	cur := strings.TrimSpace(orEmpty(git("rev-parse", "--abbrev-ref", "HEAD")))
	if cur != short {
		if _, err := git("checkout", short); err != nil {
			if _, err2 := git("checkout", "-b", short, "--track", "upstream/"+short); err2 != nil {
				return "", err
			}
		}
	}
	if _, err := git("merge", "--ff-only", "upstream/"+short); err != nil {
		return "", fmt.Errorf("%s: %w", d.leftNote(m, dir, fmt.Sprintf("sync %s with upstream/%s failed (local branch diverged?)", short, short)), err)
	}
	// The checkout and fast-forward move gitlinks, never submodule work
	// trees (#13): bring the submodules they left behind along.
	if after := headOf(ctx, m, dir); after != before {
		if _, err := d.syncSubmodules(ctx, m, dir, before); err != nil {
			return "", err
		}
	}
	return stash, nil
}

func (d *Dispatcher) snapshot() []Record {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refreshFollowerLocked()
	out := make([]Record, len(d.records))
	copy(out, d.records)
	return out
}

func (d *Dispatcher) loadState() {
	path := filepath.Join(d.o().StateDir, "state.json")
	if st, err := os.Stat(path); err == nil {
		d.stateMod = st.ModTime()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var recs []Record
	if err := json.Unmarshal(data, &recs); err != nil {
		d.keepBadState(path, data, err)
		return
	}
	d.records = recs
}

// logger returns d.logf, or the standard logger when it is unset: New
// copies Options.Logf into logf, and tests set it — directly in this
// package, or through the option from outside it — to capture lines.
func (d *Dispatcher) logger() func(format string, args ...any) {
	if d.logf == nil {
		return log.Printf
	}
	return d.logf
}

// keepBadState copies a state.json that doesn't parse to state.json.bad
// and says so: the next save replaces the file, and with it every run on
// record.
func (d *Dispatcher) keepBadState(path string, data []byte, cause error) {
	bad := path + ".bad"
	if !writeAtomic(bad, data) {
		d.logger()("dispatch: %s doesn't parse, and couldn't be copied to %s: %v", path, bad, cause)
		return
	}
	d.logger()("dispatch: %s doesn't parse, so its runs are lost to this gh-hud; kept a copy in %s: %v", path, bad, cause)
}

// saveStateLocked persists the records to state.json, returning the
// save's error so a caller that must not lose a run — a dispatch
// recording a launch — can fail with it; every other caller still
// discards it, and a failed save leaves the file's old bytes in place.
// d.mu is held.
func (d *Dispatcher) saveStateLocked() error {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return nil // a follower never writes the owner's state
	}
	if len(d.records) > 500 {
		d.records = append([]Record(nil), d.records[len(d.records)-500:]...)
	}
	data, err := json.Marshal(d.records)
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	path := filepath.Join(d.o().StateDir, "state.json")
	// Never in place: a quit part way would leave a file that doesn't parse.
	if err := atomicfile.Write(path, data); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	if st, err := os.Stat(path); err == nil {
		d.stateMod = st.ModTime()
	}
	return nil
}

// checkoutPR checks the PR head out in the preflighted checkout with
// `gh pr checkout`, which tracks the head repo's branch (fork heads
// included) so the agent can push to it. A local branch left by an
// earlier run is reset to the PR head (--force) only when every commit on
// it is on a remote; one holding unpushed commits is refused, naming the
// run that left it, so no work is dropped. It returns the branch it left
// the checkout on, and whether that branch is new, so a dispatch whose
// agent then fails to launch can put the checkout back (undoPRCheckout).
func (d *Dispatcher) checkoutPR(ctx context.Context, m Machine, dir string, it model.Item) (prCheckout, error) {
	if b := it.HeadBranch; b != "" {
		if _, err := m.Run(ctx, dir, "git", "rev-parse", "--verify", "--quiet", "refs/heads/"+b); err == nil {
			out, err := m.Run(ctx, dir, "git", "rev-list", "--count", "refs/heads/"+b, "--not", "--remotes")
			if err != nil {
				return prCheckout{}, fmt.Errorf("check out %s in %s: %w", it.Ref(), filepath.Base(dir), err)
			}
			if n := strings.TrimSpace(out); n != "0" {
				return prCheckout{}, fmt.Errorf("%s", d.leftNote(m, dir, fmt.Sprintf("local branch %s in %s has %s unpushed commit(s)", b, filepath.Base(dir), n)))
			}
		}
	}
	had := map[string]bool{}
	if out, err := m.Run(ctx, dir, "git", "for-each-ref", "--format=%(refname:short)", "refs/heads"); err == nil {
		for _, b := range nonEmptyLines(out) {
			had[strings.TrimSpace(b)] = true
		}
	}
	before := headOf(ctx, m, dir)
	if _, err := m.Run(ctx, dir, "gh", "pr", "checkout", strconv.Itoa(it.Num), "--repo", it.Repo, "--force"); err != nil {
		return prCheckout{}, fmt.Errorf("check out %s in %s: %w", it.Ref(), filepath.Base(dir), err)
	}
	pc := prCheckout{Branch: strings.TrimSpace(orEmpty(m.Run(ctx, dir, "git", "rev-parse", "--abbrev-ref", "HEAD")))}
	pc.Created = pc.Branch != "" && pc.Branch != "HEAD" && !had[pc.Branch]
	// A PR that moves a submodule's gitlink leaves its work tree at the
	// old commit (#13): bring it to the PR's.
	if _, err := d.syncSubmodules(ctx, m, dir, before); err != nil {
		return pc, fmt.Errorf("check out %s in %s: %w", it.Ref(), filepath.Base(dir), err)
	}
	return pc, nil
}

// prCheckout is what checkoutPR left a checkout on: the PR's local branch
// ("HEAD" when detached), and whether the checkout created it.
type prCheckout struct {
	Branch  string
	Created bool
}

// refuseDirty reports a dirty checkout as an error (read-only).
func (d *Dispatcher) refuseDirty(ctx context.Context, m Machine, dir string) error {
	out, err := m.Run(ctx, dir, "git", "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		if !m.Local {
			return fmt.Errorf("%w: %w", errMachineUnreachable, err)
		}
		return err
	}
	if n := len(dirtyLinesForRoot(dir, out)); n > 0 {
		return fmt.Errorf("%s", d.leftNote(m, dir, fmt.Sprintf("dirty checkout: %d uncommitted file(s) in %s (set dirty = \"stash\" to auto-stash)", n, filepath.Base(dir))))
	}
	return nil
}

// upstreamDefault returns the upstream remote's default branch name. It
// prefers the local upstream/HEAD and upstream/{main,master} refs; when
// the remote exists but was never fetched (ghws instances start with only
// origin fetched), it asks the remote itself. The caller fetches the
// branch, which creates the missing ref.
func upstreamDefault(git func(args ...string) (string, error)) (string, error) {
	if def := strings.TrimSpace(orEmpty(git("symbolic-ref", "--short", "refs/remotes/upstream/HEAD"))); def != "" {
		return strings.TrimPrefix(def, "upstream/"), nil
	}
	for _, cand := range []string{"main", "master"} {
		if _, err := git("rev-parse", "--verify", "--quiet", "upstream/"+cand); err == nil {
			return cand, nil
		}
	}
	if _, err := git("remote", "get-url", "upstream"); err != nil {
		return "", fmt.Errorf("no upstream remote")
	}
	out, err := git("ls-remote", "--symref", "upstream", "HEAD")
	if err != nil {
		return "", fmt.Errorf("upstream default branch: %w", err)
	}
	if b := symrefBranch(out); b != "" {
		return b, nil
	}
	return "", fmt.Errorf("upstream default branch: no HEAD symref in ls-remote output")
}

// symrefBranch parses `git ls-remote --symref <remote> HEAD` output
// ("ref: refs/heads/main\tHEAD") into the branch name.
func symrefBranch(out string) string {
	for _, line := range nonEmptyLines(out) {
		if rest, ok := strings.CutPrefix(line, "ref: refs/heads/"); ok {
			if i := strings.IndexAny(rest, "\t "); i > 0 {
				return rest[:i]
			}
		}
	}
	return ""
}

// Auto dispatch retries a failed item with a growing pause: a failure
// that repeats (a repo missing the command, a checkout that can't sync)
// otherwise relaunched its agent on every refresh, in every candidate
// checkout. The pause resets once the item changes or a dispatch takes.
const (
	autoRetryFirst = 10 * time.Minute
	autoRetryMax   = 4 * time.Hour
)

type autoFail struct {
	fp    string        // the item's fingerprint when it failed
	at    time.Time     // last failure
	pause time.Duration // wait before the next try
	why   string        // the failure, shortened for the plan
	hard  bool          // the repo lacks the command: no retry until the item changes
	// needsYou: the step's runner can't run (pipelines.go); it shows as
	// needing you while it waits, and is tried again after the pause.
	needsYou bool
}

// autoBackoff reports whether ref's last auto dispatch failed recently
// enough, with the item unchanged, that this pass skips it.
func (d *Dispatcher) autoBackoff(ref, fp string, now time.Time) bool {
	_, _, ok := d.autoPaused(ref, fp, now)
	return ok
}

// autoPaused is autoBackoff with the plan's reason: what failed and when
// the next try is. hard is a stop that needs you (the repo lacks the
// command), held until the item changes.
func (d *Dispatcher) autoPaused(ref, fp string, now time.Time) (why string, hard, ok bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := d.autoFails[ref]
	if !ok || f.fp != fp {
		return "", false, false
	}
	if f.hard {
		return f.why, true, true
	}
	if now.Sub(f.at) >= f.pause {
		return "", false, false
	}
	left := (f.at.Add(f.pause).Sub(now) + time.Minute - 1).Truncate(time.Minute)
	return fmt.Sprintf("failed, retry in %s: %s", strings.TrimSuffix(left.String(), "0s"), f.why), f.needsYou, true
}

// failWhy shortens a dispatch error for the plan: a "no candidate took"
// error keeps its first refusal, without the placement.
func failWhy(err error) string {
	s := err.Error()
	if _, rest, ok := strings.Cut(s, " — "); ok && strings.HasPrefix(s, "no candidate took ") {
		s, _, _ = strings.Cut(rest, " · ")
		if _, r, ok := strings.Cut(s, ": "); ok {
			s = r
		}
	}
	return truncateRunes(s, 160)
}

// autoFailed records an auto dispatch's outcome for ref and returns the
// pause before the next try: 0 when it took, or when it stopped for good
// (the plan then says it needs you, and stopNote reports it once).
func (d *Dispatcher) autoFailed(ref, fp string, now time.Time, err error) time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err == nil {
		delete(d.autoFails, ref)
		return 0
	}
	if d.autoFails == nil {
		d.autoFails = map[string]autoFail{}
	}
	pause := autoRetryFirst
	if f, ok := d.autoFails[ref]; ok && f.fp == fp {
		pause = min(f.pause*2, autoRetryMax)
	}
	if nc := (*noCommandError)(nil); errors.As(err, &nc) {
		d.autoFails[ref] = autoFail{fp: fp, at: now, why: nc.short(), hard: true}
		return 0
	}
	var ru *runnerUnavailableError
	d.autoFails[ref] = autoFail{fp: fp, at: now, pause: pause, why: failWhy(err), needsYou: errors.As(err, &ru)}
	return pause
}

func fingerprint(task Task, it model.Item) string {
	return fmt.Sprintf("%s|%s|%d", task, it.Ref(), it.UpdatedAt.Unix())
}

func splitCommand(template string, num int) (string, []string, error) {
	t := strings.ReplaceAll(template, "{num}", strconv.Itoa(num))
	t = strings.TrimPrefix(t, "/")
	fields := strings.Fields(t)
	if len(fields) == 0 {
		return "", nil, fmt.Errorf("empty command template")
	}
	return fields[0], fields[1:], nil
}

func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			return r
		default:
			return '-'
		}
	}, s)
}

var (
	ocOnce sync.Once
	ocBin  string
)

// opencodeBinary is the hub's opencode path. GH_HUD_OPENCODE_BIN names
// another binary outright — the v2 integration test points every local
// run (the version probe included) at the pinned v2 binary without a
// PATH shim and without racing the lookup cache below.
func opencodeBinary() string {
	if p := os.Getenv("GH_HUD_OPENCODE_BIN"); p != "" {
		return p
	}
	ocOnce.Do(func() {
		if p, err := exec.LookPath("opencode"); err == nil {
			ocBin = p
			return
		}
		for _, p := range []string{"/opt/homebrew/bin/opencode", "/usr/local/bin/opencode"} {
			if _, err := os.Stat(p); err == nil {
				ocBin = p
				return
			}
		}
		ocBin = "opencode"
	})
	return ocBin
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func runCmd(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	if dir != "" {
		cmd.Dir = dir
	}
	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s: %s", args[0], msg)
	}
	return out.String(), nil
}

func nonEmptyLines(s string) []string {
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
}

func orEmpty(s string, err error) string {
	if err != nil {
		return ""
	}
	return s
}

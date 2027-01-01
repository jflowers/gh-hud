// Package config loads gh-hud configuration from TOML.
package config

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/jflowers/gh-hud/internal/ghws"
)

// Config is the full gh-hud configuration. Fields left unset in the TOML
// file fall back to the defaults in Default().
type Config struct {
	// Warnings are problems with the file that didn't stop it loading,
	// such as keys nothing reads. Not read from the file.
	Warnings []string `toml:"-"`

	// Orgs limits PR/issue searches to these orgs; empty searches all of GitHub.
	Orgs            []string `toml:"orgs"`
	RefreshSecs     int      `toml:"refresh_secs"`
	Limit           int      `toml:"limit"` // how many queue-sweep PRs to read (others' PRs, the costly search); default 100
	MyPRsEverywhere bool     `toml:"my_prs_everywhere"`
	WatchRepos      []string `toml:"watch_repos"`
	// KnownBots are login prefixes considered bots for review/actor logic.
	KnownBots []string `toml:"known_bots"`
	// BotReviewRepos are single "owner/name" repos outside the bot orgs
	// (unbound-force, zero-dot-force) where uf-divisor reviews my PRs,
	// as it does there. It needs write access for its approval to count.
	BotReviewRepos []string `toml:"bot_review_repos"`
	// URLClick / RefClick pick the mouse gesture that copies the item URL /
	// its owner/repo#N reference. One of Gestures; a plain click always opens.
	URLClick string `toml:"url_click"`
	RefClick string `toml:"ref_click"`
	// FetchTimeoutSecs bounds each individual API call.
	FetchTimeoutSecs int `toml:"fetch_timeout_secs"`

	// Notify sends a macOS desktop notification when one of my PRs becomes
	// ready for a human maintainer review.
	Notify bool `toml:"notify"`
	// QueueWindowHours bounds how old a PR may be and still enter the
	// review queue sweep (others' recently updated PRs).
	QueueWindowHours int `toml:"queue_window_hours"`

	// DispatchInstancesOnly restricts dispatch (auto and manual, on every
	// machine) to ghws @ instance workspaces; base workspaces stay
	// human-only. Always so now: gh-hud only sees fleet checkouts, the
	// org@label instances of Orgs (#157), and false only warns.
	DispatchInstancesOnly bool `toml:"dispatch_instances_only"`
	// LearningsPR opens a chore PR to upstream with a checkout's untracked
	// .uf/dewey/learnings files after a clean agent run, at most once a
	// day per checkout, and one to each stealth overlay's own repo with
	// the overlay's. Untracked learnings never block a dispatch.
	LearningsPR bool `toml:"learnings_pr"`
	// HumanGateLabel marks issues and PRs a person handles: gh-hud
	// dispatches no agent to them, by hand or automatically, and never
	// merges them (default "human-gate").
	HumanGateLabel string `toml:"human_gate_label"`
	// Machines are remote dispatch workers: herdr-managed machines saved
	// with `herdr machine add`, reached over ssh. Empty keeps the historic
	// hub-only behavior.
	Machines []Machine `toml:"machines"`
	// DispatchFirst puts these machines (by [[machines]] name, "hub" for
	// the hub) first in line for new dispatches, in this order. Placement
	// still prefers the machine running the fewest agents; this decides
	// the ties, ahead of the default (the hub, then [[machines]] order).
	DispatchFirst []string `toml:"dispatch_first"`
	// Overlays name stealth overlay repos whose issues gh-hud should run
	// in the checkouts they're linked into: an overlay (".uf/agents" in a
	// workspace, linked from the agents checkout's .uf) has no checkout of
	// its own, so an issue filed in its repo (a weekly dewey-distill
	// trigger) would find nowhere to run.
	Overlays []Overlay `toml:"overlays"`

	// Agent dispatch launches autonomous opencode/uf sessions from the
	// dashboard against ghws checkouts.
	GhwsRoot       string `toml:"ghws_root"`
	Agent          string `toml:"agent"`
	MaxConcurrent  int    `toml:"max_concurrent"` // the hub's slots; 0 = no dispatch on the hub
	BusyWindowSecs int    `toml:"busy_window_secs"`
	// Dirty is the policy for checkouts with uncommitted files: refuse
	// (default), stash, or stash-tracked.
	Dirty         string `toml:"dirty"`
	AgentWatchCmd string `toml:"agent_watch_cmd"`
	// Runner selects the dispatch runner: herdr (default) or local
	// (detached process with a log file).
	Runner        string `toml:"runner"`
	HerdrWatchCmd string `toml:"herdr_watch_cmd"`
	// DispatchMode is how agents run under the herdr runner: "run"
	// (headless opencode run, default) or "tui" (interactive TUI, so
	// agents can ask questions and auto-question can answer them).
	// [[machines]] dispatch_mode overrides it per machine.
	DispatchMode string `toml:"dispatch_mode"`
	// Labels and ExcludeLabels are the hub's own placement rules by item
	// label, like [[machines]] labels and exclude_labels: the hub takes
	// only items with at least one of Labels (empty takes any), and never
	// one with any of ExcludeLabels. Matching ignores case.
	Labels        []string `toml:"labels"`
	ExcludeLabels []string `toml:"exclude_labels"`
	// BlockedNotifySecs sends a desktop notification when a dispatched
	// agent stays blocked this long; 0 disables it. Requires notify. The
	// default sits past auto-question's 120s handler timeout so a slow
	// decision is not reported as needing a human.
	BlockedNotifySecs int `toml:"blocked_notify_secs"`
	// Dispatch is the [dispatch] table's tasks, one [dispatch.<task>]
	// table each. Load decodes it by hand (decodeDispatch), because the
	// same table also holds the scalar settings below.
	Dispatch map[string]TaskConfig `toml:"-"`
	// DeweyReindex is [dispatch] dewey_reindex: what the after-run Dewey
	// index check does when a checkout's index needs a reindex. "report"
	// (default) only records it on the run; "auto" reindexes
	// the index once the checkout is idle (#133); "off" skips the check.
	DeweyReindex string `toml:"-"`
	// DeweyReindexTimeout is [dispatch] dewey_reindex_timeout (a
	// duration, default DefaultDeweyReindexTimeout): how long one
	// vault's reindex may run before the script on the machine
	// stops it. Every reindex uses it: the automatic one, a rollout's, a
	// requested pass.
	DeweyReindexTimeout time.Duration `toml:"-"`
	// LeanMaxRun is [dispatch] lean_max_run (a duration, default
	// DefaultLeanMaxRun): how long a lean run may take before it is
	// stopped, on the hub or a worker. A run it stops says so in its
	// reason: "stopped after <it>".
	LeanMaxRun time.Duration `toml:"-"`
	// Agents are the lean agents: other coding CLIs that take a short
	// prompt instead of a uf command ([agents.<name>], agents.go).
	Agents map[string]AgentConfig `toml:"agents"`
	// Comments are slash commands gh-hud posts as you, as comments
	// ([comments.<name>], comments.go).
	Comments map[string]CommentConfig `toml:"comments"`
	// AutoMerge turns on GitHub auto-merge for your PRs ([auto_merge]).
	AutoMerge AutoMergeConfig `toml:"auto_merge"`
	// RipwireTrial is the ripwire A/B trial ([ripwire_trial], ripwire.go).
	RipwireTrial RipwireTrialConfig `toml:"ripwire_trial"`
	// Supervisor starts a read-only agent on cases the rules can't settle
	// ([supervisor]).
	Supervisor SupervisorConfig `toml:"supervisor"`
	// Epics bounds how gh-hud runs approved epics ([epics]).
	Epics EpicsConfig `toml:"epics"`
	// Pipelines name a runner per step for an epic's pieces and their
	// PRs ([pipelines.<name>], pipelines.go).
	Pipelines map[string]Pipeline `toml:"pipelines"`
	// Branches turns on pruning branches whose PR is done ([branches]).
	Branches BranchesConfig `toml:"branches"`
	// Upkeep keeps idle fleet checkouts current with upstream ([upkeep]).
	Upkeep UpkeepConfig `toml:"upkeep"`
	// Fleet is the GitOps rollout coordinator ([fleet]).
	Fleet FleetConfig `toml:"fleet"`
	// Toolkit rolls tool releases out ([toolkit], issue #75).
	Toolkit ToolkitConfig `toml:"toolkit"`
	// Releases watches the repos jflowers/ship releases ([releases],
	// issue #218).
	Releases ReleasesConfig `toml:"releases"`
	// SlackNotify is where gh-slack-notify runs, for nudging a PR's
	// maintainers by hand ([slack_notify]).
	SlackNotify SlackNotifyConfig `toml:"slack_notify"`
	// Hub is how other apps reach the hub ([hub]).
	Hub HubConfig `toml:"hub"`
}

// HubConfig is how apps other than the TUI reach the hub. The TUI uses
// the unix socket in the state directory; the Mac app can't, so the hub
// also listens on loopback TCP behind a per-start token, and writes both
// to hub.json in the state directory (readable only by you). The phone
// reaches it over your tailnet instead.
type HubConfig struct {
	// Listen is the loopback address ("127.0.0.1:0" picks a free port);
	// "" turns the TCP listener off.
	Listen string `toml:"listen"`
	// Tailnet is the hostname the hub joins your tailnet as, for the
	// phone; "" (the default) keeps it off the tailnet.
	Tailnet string `toml:"tailnet"`
	// LAN is the address the hub listens on for the Mac app on other Macs
	// on your local network, e.g. "0.0.0.0:7377"; "" (the default) is off.
	// Plain HTTP with the LAN token: use it only on a network you trust.
	LAN string `toml:"lan"`
	// AgentToken has the LAN listener also take the agent token
	// (agent-token in the state directory): it reads the hub, dispatches,
	// queues, enrolls epics and operates the fleet (rollouts, Dewey
	// reindex passes, branch pruning), but can't approve plans or
	// proposals or clear gates. Each call it makes that changes something
	// is logged. Needs lan.
	AgentToken bool `toml:"agent_token"`
	// SelfRestart has gh-hud serve restart itself, in place, when its
	// binary is replaced (go install, a fleet apply): once the new binary
	// has settled and runs, and no rollout step is in progress. Default on;
	// false leaves the restart to you.
	SelfRestart *bool `toml:"self_restart"`
}

// Restarts reports whether gh-hud serve restarts itself into a new binary.
func (h HubConfig) Restarts() bool {
	return h.SelfRestart == nil || *h.SelfRestart
}

// Default returns the built-in defaults.
func Default() *Config {
	return &Config{
		Orgs:            []string{},
		RefreshSecs:     120,
		Limit:           100,
		MyPRsEverywhere: false,
		WatchRepos:      []string{},
		KnownBots: []string{
			"fullsend-ai-", "codecov", "github-actions", "qodo-code-",
			"dependabot", "renovate", "greenkeeper",
		},
		URLClick:         "cmd+right",
		RefClick:         "shift+click",
		FetchTimeoutSecs: 45,
		Notify:           true,
		QueueWindowHours: 48,

		DispatchInstancesOnly: true,
		LearningsPR:           true,
		Machines:              []Machine{},

		GhwsRoot:            ghws.DefaultRoot(),
		Agent:               "autonomy",
		MaxConcurrent:       2,
		BusyWindowSecs:      900,
		Dirty:               "refuse",
		AgentWatchCmd:       defaultWatchCmd,
		Runner:              "herdr",
		HerdrWatchCmd:       defaultHerdrWatchCmd,
		DispatchMode:        "run",
		Dispatch:            DefaultDispatch(),
		DeweyReindex:        DeweyReindexReport,
		DeweyReindexTimeout: DefaultDeweyReindexTimeout,
		LeanMaxRun:          DefaultLeanMaxRun,
		Upkeep:              UpkeepConfig{Mode: UpkeepReport, KeepBackups: 14, KeepSessions: 14},
		Fleet:               DefaultFleet(),
		Hub:                 HubConfig{Listen: "127.0.0.1:0"},
		Supervisor:          SupervisorConfig{DelegationConfig: DelegationConfig{ObjectionWindow: DefaultObjectionWindow}},

		BlockedNotifySecs: 180,
	}
}

// SupervisorConfig turns on the supervisor agent: when the rules open a
// case (a check failing on several of your PRs), gh-hud starts a headless,
// read-only agent run that investigates and proposes a decision —
// opencode by default, Claude Code for a kind [supervisor.kinds.<kind>]
// configures for it (add-claude-code-as-a-supervisor-backend).
type SupervisorConfig struct {
	Enabled bool `toml:"enabled"`
	// Mode is "propose" (default): a proposal waits for you to approve it;
	// or "act": a proposal that passes gh-hud's checks applies at once. A
	// non-empty delegate supersedes "act" for the delegated kinds —
	// delegate governs, mode act is ignored, and Load says so in a warning
	// (FR-025) — while act alone keeps its all-or-nothing meaning for the
	// configs that delegate nothing.
	Mode string `toml:"mode"`
	// Model is the opencode model, provider/model; empty uses opencode's
	// default.
	Model string `toml:"model"`
	// TimeoutSecs bounds one run (default 600).
	TimeoutSecs int `toml:"timeout_secs"`
	// SecondOpinion lets the agent call the auto-question plugin's
	// second_opinion tool before an answer gh-hud may apply (default true).
	// Without the plugin there is no such tool and the setting does nothing.
	SecondOpinion *bool `toml:"second_opinion"`
	// SecondOpinionModels are the plugin's llm.alternateModels for the
	// supervisor: used for the second opinion instead of the plugin's
	// llm.model when that is the supervisor's own model. Empty keeps the
	// plugin's own settings.
	SecondOpinionModels []string `toml:"second_opinion_models"`
	// DelegationConfig — the council-settlement allowlist
	// (259-delegate-decisions-by-kind, issue #1035) — is embedded, not a
	// named field, so its keys (delegate, epic_plan_repos,
	// objection_window) sit directly under [supervisor] in the TOML file,
	// the shape the spec's config contract pins; a named field would
	// demand a [supervisor.delegation] table nothing writes. Its fields
	// read as SupervisorConfig's own: Delegate, EpicPlanRepos,
	// ObjectionWindow.
	DelegationConfig
	// Kinds picks the harness and model per kind of supervisor run
	// ([supervisor.kinds.<kind>]: case, release, epic, piece, finding,
	// replies, summary). A kind left out of the table behaves as before:
	// opencode, with Model above. Load decodes the table by hand
	// (decodeSupervisorKinds), because a table that cannot be parsed must
	// warn, not fail the load: every kind then runs as unset.
	Kinds map[string]SupervisorKindConfig `toml:"-"`
	// Council is the [supervisor.council] table: the independent
	// reviewers gh-hud convenes to check a delegable proposal before any
	// of it applies (have-gh-hud-convene-the-council-itself). Load
	// decodes the table by hand (decodeSupervisorCouncil), as it does
	// Kinds, because a table that cannot be parsed must warn, not fail
	// the load: the council then runs as unset, so a delegable proposal
	// escalates to the owner instead of applying unchecked.
	Council CouncilConfig `toml:"-"`
}

// DelegationConfig is the [supervisor] delegation allowlist: which kinds of
// supervisor decision the council may settle without the owner
// (specs/259-delegate-decisions-by-kind, issue #1035). It is embedded in
// SupervisorConfig so its keys sit directly under [supervisor]; see the
// comment there for why. Delegation is effective only while Delegate is
// non-empty: absent, null or [] delegates nothing, and every
// council-agreed proposal waits for the owner the way mode = "propose"
// always left it (FR-002). While it is non-empty it also supersedes
// mode = "act": delegate governs, mode act is ignored, and Load warns
// so (FR-025, research.md R-02).
type DelegationConfig struct {
	// Delegate is the kinds the council may settle without the owner:
	// link_fix, wrap_up or epic_plan (FR-001). Empty — the default —
	// delegates nothing (FR-002). An entry that is empty, duplicated or
	// not a string fails the load, naming the entry and its position
	// (FR-005); one naming a never-delegable kind fails it naming also
	// the category it would permit (FR-004; see neverDelegableKinds);
	// any other value fails it naming the value, its position and the
	// allowed kinds (FR-003; see delegableKinds).
	Delegate []string `toml:"delegate"`
	// EpicPlanRepos are the "owner/name" repos an epic_plan may be
	// delegated in; empty means no repo is eligible, so a delegated
	// epic plan never opens an objection window (FR-009). An entry
	// that isn't owner/name fails the load naming the entry and its
	// position; see checkSupervisorEpicPlanRepos.
	EpicPlanRepos []string `toml:"epic_plan_repos"`
	// ObjectionWindow is how long an epic_plan objection window counts
	// before the plan applies unopposed — only hours 08:00–20:00 in the
	// owner's local timezone advance it (FR-010). A TOML duration string
	// ("4h") that must parse and be over 0 or the load fails naming the
	// key and the value as written; DefaultObjectionWindow when the file
	// leaves it unset. A duration string only, never a bare integer: the
	// reflection decode would read one as nanoseconds — a 4-ns window
	// for a 4 that meant hours — so decodeSupervisorObjectionWindow
	// refuses it before that decode runs, the shape data-model.md pins
	// this key to.
	ObjectionWindow time.Duration `toml:"objection_window"`
}

// DefaultObjectionWindow is the default [supervisor] objection_window: how
// long an epic_plan objection window counts before the plan applies
// unopposed (FR-010). Four hours of counted time — only 08:00–20:00 in the
// owner's local timezone advance a window — is the value the spec pins;
// Default sets it, and a file that names its own wins.
const DefaultObjectionWindow = 4 * time.Hour

// neverDelegableKind is one kind the system must never auto-apply —
// data-model NeverDelegableKind, a category from epic #1029 — as
// config-load vocabulary: the substrings a [supervisor] delegate entry
// is refused for containing, and the phrase that says why. It is stored
// nowhere and never reaches a council or an apply; it exists only as
// the blocklist that makes a delegate listing fail at Load, before any
// council convenes (FR-004, FR-022).
type neverDelegableKind struct {
	// substrs are the blocklist substrings that name this kind: a
	// delegate entry containing any of them — matched
	// case-insensitively, as a substring, so my_release_helper fails as
	// surely as release (research.md R-03) — is refused.
	substrs []string
	// reason is the never-delegable explanation the Load error carries,
	// naming the category the refused entry would have permitted.
	reason string
}

// neverDelegableKinds is the [supervisor] delegate blocklist (FR-004):
// the epic #1029 categories the council may never settle for the owner,
// each with the substrings a delegate entry is refused for containing.
// Cutting or approving a release matches release and publish; posting
// public comments or replies, /ok-to-test included, matches comment and
// ok-to-test; clearing a gate, changing a quality threshold, changing
// permissions and touching credentials match themselves. The list is
// closed — a new category is the epic's governance to add, never a
// config's (spec Out of Scope) — and ordered, so the refusal an entry
// draws is deterministic when more than one substring matches it.
var neverDelegableKinds = []neverDelegableKind{
	{substrs: []string{"release", "publish"}, reason: "cutting a release may not be delegated"},
	{substrs: []string{"comment", "ok-to-test"}, reason: "posting public comments or replies may not be delegated"},
	{substrs: []string{"gate"}, reason: "clearing a gate may not be delegated"},
	{substrs: []string{"threshold"}, reason: "changing a quality threshold may not be delegated"},
	{substrs: []string{"permission"}, reason: "changing permissions may not be delegated"},
	{substrs: []string{"credential"}, reason: "touching credentials may not be delegated"},
}

// matchNeverDelegable returns the never-delegable kind a [supervisor]
// delegate entry names — the first of neverDelegableKinds one of whose
// substrings the entry contains, ignoring case — or ok false when it
// names none. No match is not an approval: an entry this returns false
// for may still fail the delegate allowlist (FR-003); this matcher
// answers only FR-004's question of whether the entry names a kind that
// is never delegable at all.
func matchNeverDelegable(entry string) (kind neverDelegableKind, ok bool) {
	lower := strings.ToLower(entry)
	for _, k := range neverDelegableKinds {
		for _, s := range k.substrs {
			if strings.Contains(lower, s) {
				return k, true
			}
		}
	}
	return neverDelegableKind{}, false
}

// delegableKinds is the [supervisor] delegate allowlist (FR-003): the
// kinds of supervisor decision the council may settle without the owner,
// exactly link_fix, wrap_up and epic_plan (research.md R-01). The list
// is closed — a delegate value outside it fails the load — and its names
// are the spec's decision kinds, not the run kinds [supervisor.kinds]
// picks harnesses for: link_fix and wrap_up are the decision and action
// kinds dispatch settles (DecideLinkFix, CaseActionWrapUp), epic_plan
// the epic plan review. Matching is exact and case-sensitive
// (research.md R-04): Link_Fix is no more delegable than auto_merge, and
// nothing trims or normalizes an entry into a kind it didn't name. The
// order is the error's: checkSupervisorDelegate's want-one-of names the
// kinds in list order, the order the contract pins.
var delegableKinds = []string{"link_fix", "wrap_up", "epic_plan"}

// delegateRunKinds maps each delegable kind to the kind of supervisor run
// that proposes it, one of supervisorKinds.
var delegateRunKinds = map[string]string{"link_fix": "case", "wrap_up": "release", "epic_plan": "epic"}

// DelegateRunKind is the kind of supervisor run that proposes the delegated
// kind, or "" for a kind that can't be delegated.
func DelegateRunKind(delegated string) string { return delegateRunKinds[delegated] }

// checkSupervisorDelegate refuses a [supervisor] delegate entry that is
// empty, duplicated, names a never-delegable kind or is not a delegable
// kind at all, at Load — fail closed, so a misconfiguration is visible
// before any council convenes instead of at the apply it was about to
// authorize (FR-022) — with an error naming the entry, its position and
// what was wanted: want string for an empty entry (FR-005), the first
// occurrence for a duplicate (FR-005), the epic #1029 category a
// forbidden entry would permit (FR-004), or the allowed kinds for a
// value outside the allowlist (FR-003). Entries are checked in list
// order, each against every rule before the next, so the first bad one
// is the error's; within one entry the blocklist outranks the allowlist,
// so a value that is both unknown and forbidden — release — fails with
// the never-delegable error, the one that says why it must never apply,
// not the one that only says it was misnamed (FR-003, FR-004).
// Duplicates are exact: link_fix and Link_Fix are two entries, not one
// listed twice, and refusing the second is the allowlist's job — its
// match is exact and case-sensitive, so Link_Fix fails as an unknown
// value (FR-003, research.md R-04). The delegable kinds themselves
// never match the blocklist: none of link_fix, wrap_up or epic_plan
// contains a blocklist substring. A non-string entry never reaches this
// check: decodeSupervisorDelegate refuses it first, at decode, where its
// type is still visible (FR-005).
func checkSupervisorDelegate(s *SupervisorConfig) error {
	seen := make(map[string]int, len(s.Delegate))
	for i, kind := range s.Delegate {
		if kind == "" {
			return fmt.Errorf("supervisor delegate[%d] = %q: want string", i, kind)
		}
		if first, dup := seen[kind]; dup {
			return fmt.Errorf("supervisor delegate[%d] = %q: duplicate of delegate[%d]", i, kind, first)
		}
		seen[kind] = i
		nk, forbidden := matchNeverDelegable(kind)
		if forbidden {
			return fmt.Errorf("supervisor delegate[%d] = %q: never-delegable: %s", i, kind, nk.reason)
		}
		if !slices.Contains(delegableKinds, kind) {
			return fmt.Errorf("supervisor delegate[%d] = %q: want one of %s", i, kind, strings.Join(delegableKinds, ", "))
		}
	}
	return nil
}

// decodeSupervisorDelegate refuses a [supervisor] delegate entry that is
// not a string — an integer, bool, float, date or table — with an error
// naming the entry's position and want string (FR-005), the shape the
// contract's Validation section pins (contracts/config-delegate.md). The
// reflection decode cannot say that: a non-string entry stops it at the
// key, "incompatible types ... destination has type string", naming
// neither the entry nor its position — so the entries are probed here,
// before that decode runs, while their types are still visible.
// decodeSupervisorKinds and decodeSupervisorCouncil read their tables by
// hand for the same reason; delegate differs in that a bad entry fails
// the load (fail closed, FR-022) instead of warning. Nothing is filled
// in: a list that passes here is all strings, and the reflection decode
// in decodeConfigFile reads it as it always did. A file that cannot be
// parsed at all is left for the main decode to report, which does it
// identically.
func decodeSupervisorDelegate(data string) error {
	var raw struct {
		Supervisor struct {
			Delegate toml.Primitive `toml:"delegate"`
		} `toml:"supervisor"`
	}
	md, err := toml.Decode(data, &raw)
	if err != nil {
		return nil //nolint:nilerr // deliberate: the main decode below reports this parse error itself, identically
	}
	if !md.IsDefined("supervisor", "delegate") || md.Type("supervisor", "delegate") != "Array" {
		// Absent delegates nothing (FR-002), and a delegate that is not
		// an array at all fails in the reflection decode, whose
		// incompatible-types error names the key.
		return nil
	}
	var entries []any
	if err := md.PrimitiveDecode(raw.Supervisor.Delegate, &entries); err != nil {
		return fmt.Errorf("supervisor delegate: %w", err)
	}
	for i, e := range entries {
		if _, ok := e.(string); ok {
			continue
		}
		return fmt.Errorf("supervisor delegate[%d] = %s: want string", i, sanitizeValue(fmt.Sprintf("%v", e)))
	}
	return nil
}

// epicPlanRepo is the shape of a repo a [supervisor] epic_plan_repos
// entry names: owner and name in the GitHub charset, cut by a slash. It
// is dispatch's actionRepo (internal/dispatch/supervisor_action.go),
// the shape data-model.md pins the key to
// (specs/259-delegate-decisions-by-kind, FR-009), mirrored here the
// way supervisorKinds mirrors the supKind constants: dispatch imports
// this package, so the regex cannot be shared, and dispatch's
// TestEpicPlanRepoShape_MatchActionRepo pins the pair together, so a
// shape only one side accepts fails a test, never a load that
// silently never matches. Not releases.ValidRepo, the codebase's one
// REST-path repo check: that shape answers traversal — stricter
// owners, length bounds — and would refuse a dot-carrying owner
// actionRepo takes, where the spec pins this key to the action-repo
// shape.
var epicPlanRepo = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// checkSupervisorEpicPlanRepos refuses a [supervisor] epic_plan_repos
// entry that is not an "owner/name" repo — fail closed, beside
// checkSupervisorDelegate, so a typo'd allowlist is visible before any
// council convenes, not discovered when a window silently never opens —
// with an error naming the entry and its position. The shape is
// epicPlanRepo's and nothing more: an entry may name a repo that
// doesn't exist yet (the owner lists one ahead of its first plan), and
// a duplicate is harmless set notation, unlike the duplicate delegate
// kind FR-005 refuses. Empty is valid — the default — and means no
// repo is eligible (FR-009). A non-string entry never reaches this
// check: the reflection decode refuses it first, at the key.
func checkSupervisorEpicPlanRepos(s *SupervisorConfig) error {
	for i, repo := range s.EpicPlanRepos {
		if !epicPlanRepo.MatchString(repo) {
			return fmt.Errorf("supervisor epic_plan_repos[%d] = %q: want owner/name", i, repo)
		}
	}
	return nil
}

// decodeSupervisorObjectionWindow refuses a [supervisor]
// objection_window that is not a positive duration string, before the
// reflection decode runs (FR-010): that decode would take a bare
// integer as nanoseconds — a 4-ns window for a 4 that meant hours —
// and cannot see the over-0 bound, which "0s" and "-1h" parse right
// past, so the value is probed here, where what the file wrote is
// still visible, the way decodeSupervisorDelegate probes the delegate
// entries. The error names the key, the value as written and what was
// wanted. Nothing is filled in: a value that passes here is a string
// time.ParseDuration accepts, so the reflection decode below lands it
// as it always did. A file that cannot be parsed at all is left for
// the main decode to report, which does it identically.
func decodeSupervisorObjectionWindow(data string) error {
	var raw struct {
		Supervisor struct {
			ObjectionWindow toml.Primitive `toml:"objection_window"`
		} `toml:"supervisor"`
	}
	md, err := toml.Decode(data, &raw)
	if err != nil {
		return nil //nolint:nilerr // deliberate: the main decode below reports this parse error itself, identically
	}
	if !md.IsDefined("supervisor", "objection_window") {
		// Absent keeps DefaultObjectionWindow; nothing is refused.
		return nil
	}
	if t := md.Type("supervisor", "objection_window"); t != "String" {
		return fmt.Errorf("supervisor objection_window = %s: want a duration string, like \"4h\"",
			nameTomlValue(md, raw.Supervisor.ObjectionWindow, t))
	}
	var s string
	if err := md.PrimitiveDecode(raw.Supervisor.ObjectionWindow, &s); err != nil {
		return fmt.Errorf("supervisor objection_window: %w", err)
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return fmt.Errorf("supervisor objection_window = %q: want a duration over 0, like \"4h\"", s)
	}
	return nil
}

// checkSupervisorModePrecedence returns the FR-025 warning for a
// [supervisor] mode = "act" set beside a non-empty delegate: delegate
// governs, mode act is ignored — the precedence research.md R-02 pins,
// announced at Load so the owner knows which knob is live. mode stays
// for the configs that delegate nothing — a reload that empties
// delegate reverts to act's all-or-nothing behavior, the backward
// compatibility the spec keeps the key for — so nothing is refused and
// nothing is rewritten: the file is valid, its act is only redundant
// for the delegated kinds. Every other combination stays silent: an
// empty delegate never warns, act alone being the all-or-nothing
// behavior it always was (FR-002), and propose beside delegate is the
// delegation opt-in itself, nothing for the keys to disagree over.
// normalizeModeDefaults has already narrowed Mode to propose or act by
// the time this runs, and this check follows checkSupervisorDelegate,
// so the delegate list it names is one Load accepted — a list the
// blocklist refused never gets here.
func checkSupervisorModePrecedence(s *SupervisorConfig) []string {
	if len(s.Delegate) == 0 || s.Mode != "act" {
		return nil
	}
	return []string{"config: [supervisor]: delegate governs, mode act ignored"}
}

// SupervisorKindConfig is one [supervisor.kinds.<kind>] table: the harness
// and model that kind of supervisor run uses, in place of [supervisor]'s
// opencode default.
type SupervisorKindConfig struct {
	// Agent is the harness the kind runs on: AgentClaude ("claude") or
	// AgentOpencode ("opencode", also what an unset Agent means).
	Agent string `toml:"agent"`
	// Model is the model the kind runs, as its harness takes it; empty
	// keeps [supervisor]'s Model, as an unset kind uses it.
	Model string `toml:"model"`
}

// supervisorKinds is the kinds of supervisor run [supervisor.kinds.<kind>]
// may pick a harness and model for (supervisor-claude-backend-FR-001),
// the same list dispatch's supKind constants spell (design D11): each
// kind lives in exactly two places — here and internal/dispatch — and
// TestSupervisorKindNames_MatchConfig pins the pair together, so a kind
// only one side knows fails a test, never a run. Unexported so nothing
// outside config can rearrange it; SupervisorKinds hands out copies.
var supervisorKinds = []string{"case", "release", "epic", "piece", "finding", "replies", "summary"}

// SupervisorKinds returns the kinds of supervisor run
// [supervisor.kinds.<kind>] may pick a harness and model for
// (supervisor-claude-backend-FR-001): case, release, epic, piece,
// finding, replies, summary. The caller gets a copy — mutating what it
// hands back can't reach the list the next caller reads — and any kind
// configured outside it draws a load warning naming it and behaves as
// unset: no run of a real kind ever reads it.
func SupervisorKinds() []string {
	return slices.Clone(supervisorKinds)
}

// SecondOpinionOn reports whether the supervisor may ask for a second
// opinion.
func (s SupervisorConfig) SecondOpinionOn() bool {
	return s.SecondOpinion == nil || *s.SecondOpinion
}

// checkSupervisorKinds validates the [supervisor.kinds.<kind>] tables,
// filling the defaults of the good ones and warning the rest away, each
// warning naming the kind and the value: a kind outside SupervisorKinds, an
// Agent other than AgentClaude or AgentOpencode (unset means opencode), or a
// set Model that misses validModel — the one model-shape check
// [agents.<name>] models run through too, never a copy beside the supervisor
// table (supervisor-claude-backend-FR-001). A warned kind behaves as unset:
// it is dropped, so a run of it keeps today's opencode default. A kind left
// out of the table is left alone: it keeps today's behavior, opencode with
// [supervisor]'s model.
func checkSupervisorKinds(s *SupervisorConfig) []string {
	var warns []string
	for _, kind := range slices.Sorted(maps.Keys(s.Kinds)) {
		kc := s.Kinds[kind]
		where := fmt.Sprintf("[supervisor.kinds.%s]", sanitizeValue(kind))
		if !slices.Contains(supervisorKinds, kind) {
			warns = append(warns, fmt.Sprintf("config: %s: unknown kind; want one of %s", where, strings.Join(supervisorKinds, ", ")))
			delete(s.Kinds, kind)
			continue
		}
		bad := false
		switch kc.Agent {
		case "":
			kc.Agent = AgentOpencode
		case AgentClaude, AgentOpencode:
		default:
			warns = append(warns, fmt.Sprintf("config: %s: agent %q: want %q or %q; kind runs as unset", where, sanitizeValue(kc.Agent), AgentClaude, AgentOpencode))
			bad = true
		}
		if kc.Model != "" && !validModel(kc.Model) {
			warns = append(warns, fmt.Sprintf("config: %s: model %q: %s; kind runs as unset", where, sanitizeValue(kc.Model), modelShapeHint))
			bad = true
		}
		if bad {
			delete(s.Kinds, kind)
			continue
		}
		s.Kinds[kind] = kc
	}
	return warns
}

// warnValueLimit bounds the config value a load warning carries, matching
// the wait-reason cap supervisor-claude-backend-FR-002 sets, which FR-001
// extends to config values.
const warnValueLimit = 500

// sanitizeValue makes a config value safe for a warning line, the way the
// supervisor sanitizes wait reasons (supervisor-claude-backend-FR-001 on
// FR-002): control characters (0x00–0x1F, 0x7F) are stripped and the result
// truncated to warnValueLimit runes, so an unvalidated value never reaches
// a log raw.
func sanitizeValue(s string) string {
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if r := []rune(clean); len(r) > warnValueLimit {
		return string(r[:warnValueLimit])
	}
	return clean
}

// nameTomlValue renders a TOML value a load warning names: the type's
// lowercase name, or the value itself when it can be shown safely — a
// string quoted, anything else by %v — sanitized the way sanitizeValue
// sanitizes, so an unvalidated value never reaches a log raw. A warning
// that names what the file set where a table belongs reads better than
// the decoder's own error.
func nameTomlValue(md toml.MetaData, prim toml.Primitive, typ string) string {
	shown := strings.ToLower(typ)
	var val any
	if err := md.PrimitiveDecode(prim, &val); err == nil && val != nil {
		if str, ok := val.(string); ok {
			shown = fmt.Sprintf("%q", sanitizeValue(str))
		} else {
			shown = sanitizeValue(fmt.Sprintf("%v", val))
		}
	}
	return shown
}

// decodeSupervisorKinds reads the [supervisor.kinds] table by hand, the way
// decodeDispatch reads [dispatch], apart from the main decode: a table that
// cannot be parsed must warn instead of failing the load, with every kind
// then behaving as unset — never a partial load
// (supervisor-claude-backend-FR-001). It returns the kind-table keys nothing
// read, for the unknown-key warning, and the load warnings.
func decodeSupervisorKinds(data string, s *SupervisorConfig) ([]toml.Key, []string) {
	var raw struct {
		Supervisor struct {
			Kinds toml.Primitive `toml:"kinds"`
		} `toml:"supervisor"`
	}
	md, err := toml.Decode(data, &raw)
	if err != nil {
		// The main decode already accepted this data, so this is
		// unreachable; treat it as unparsable all the same.
		return nil, []string{fmt.Sprintf("config: [supervisor.kinds]: cannot be parsed (%s); all kinds run as unset", sanitizeValue(err.Error()))}
	}
	if !md.IsDefined("supervisor", "kinds") {
		return nil, nil
	}
	// A kinds key that isn't a table decodes nowhere — the decoder drops it
	// silently — so it is caught here by its type, naming the value.
	if t := md.Type("supervisor", "kinds"); t != "" && t != "Hash" {
		return nil, []string{fmt.Sprintf("config: [supervisor.kinds]: cannot be parsed (kinds = %s is not a table); all kinds run as unset", nameTomlValue(md, raw.Supervisor.Kinds, t))}
	}
	var prims map[string]toml.Primitive
	if err := md.PrimitiveDecode(raw.Supervisor.Kinds, &prims); err != nil {
		return nil, []string{fmt.Sprintf("config: [supervisor.kinds]: cannot be parsed (%s); all kinds run as unset", sanitizeValue(err.Error()))}
	}
	kinds := make(map[string]SupervisorKindConfig, len(prims))
	var parseWarns []string
	for _, kind := range slices.Sorted(maps.Keys(prims)) {
		var kc SupervisorKindConfig
		if err := md.PrimitiveDecode(prims[kind], &kc); err != nil {
			parseWarns = append(parseWarns, fmt.Sprintf("config: [supervisor.kinds.%s]: cannot be parsed (%s); all kinds run as unset", sanitizeValue(kind), sanitizeValue(err.Error())))
			continue
		}
		kinds[kind] = kc
	}
	if len(parseWarns) > 0 {
		// Never a partial load: one unparsable kind voids the whole table.
		return nil, parseWarns
	}
	s.Kinds = kinds
	var undecoded []toml.Key
	for _, k := range md.Undecoded() {
		if isSupervisorTableKey(k, "kinds") {
			undecoded = append(undecoded, k)
		}
	}
	return undecoded, nil
}

// isSupervisorTableKey reports whether a TOML key names the
// [supervisor.<table>] table or something in it: the keys a hand decode
// owns, kept out of the main decode's unknown-key accounting.
func isSupervisorTableKey(k toml.Key, table string) bool {
	return len(k) >= 2 && k[0] == "supervisor" && k[1] == table
}

// The [supervisor.council] defaults and bounds
// (supervisor-council-FR-008). The timeout cap deliberately matches
// [supervisor]'s run timeout default of 600: a council reviewer is the
// same shape of headless agent run as the supervisor itself, so a
// reviewer must not be configurable to outlast the run it reviews —
// this is the numeric ceiling the spec leaves to the implementation.
const (
	// DefaultCouncilTimeoutSecs is a council reviewer's timeout, in
	// seconds, when [supervisor.council] leaves timeout_secs unset or
	// sets it out of range.
	DefaultCouncilTimeoutSecs = 30
	// DefaultCouncilMinReviewers is how many valid replies a verdict
	// needs when min_reviewers is unset — and the floor it clamps to,
	// the minimum supervisor-council-FR-007 sets.
	DefaultCouncilMinReviewers = 2
	// MaxCouncilTimeoutSecs is the highest timeout_secs, council or
	// reviewer, that loads; anything above falls back with a warning.
	MaxCouncilTimeoutSecs = 600
)

// LensEvidence is the Evidence lens a [[supervisor.council.reviewers]] entry
// may set (supervisor-council-FR-008): the reviewer is asked only whether the
// facts support the proposal, and whether its named cause is the cause or a
// symptom (supervisor-council-FR-003).
const LensEvidence = "evidence"

// LensProcess is the Process lens a [[supervisor.council.reviewers]] entry
// may set (supervisor-council-FR-008): the reviewer is asked only the process
// questions — declarative source, PR, gh-hud handling, repo ownership,
// in-flight work (supervisor-council-FR-004).
const LensProcess = "process"

// CouncilConfig is the [supervisor.council] table: the independent
// reviewers gh-hud convenes to check a delegable supervisor proposal
// before any of it applies, the verdict computed in gh-hud code
// (have-gh-hud-convene-the-council-itself, supervisor-council-FR-008).
// A table that cannot be parsed warns and leaves the council unset —
// never a failed load — and an unset council configures no reviewers,
// so a delegable proposal escalates to the owner without calling any
// reviewer (fail-closed, supervisor-council-FR-001). VendorDiverse is
// the vendor-diversity half of that fail-closed check: a convene runs
// it with the model the kind runs and escalates as too few reviewers
// when no reviewer's vendor differs from the supervisor model's
// (supervisor-council-FR-001, design D3).
type CouncilConfig struct {
	// TimeoutSecs bounds one reviewer run, in seconds
	// (DefaultCouncilTimeoutSecs by default). A value below 1 or above
	// MaxCouncilTimeoutSecs falls back to the default at load with a
	// warning.
	TimeoutSecs int
	// MinReviewers is how many reviewers must return a valid reply in
	// time for a verdict to stand (DefaultCouncilMinReviewers by
	// default). A value below DefaultCouncilMinReviewers clamps to it at
	// load with a warning. A value above the configured reviewer count
	// is the documented way to leave every proposal with the owner: the
	// council always runs short and escalates.
	MinReviewers int
	// Reviewers are the [[supervisor.council.reviewers]] entries: the
	// models and lenses the council fans out to, in file order. After
	// a load every one of them carries a lens of LensEvidence or
	// LensProcess and a model validModel accepts; an entry that misses
	// either warns and is dropped (supervisor-council-FR-008).
	Reviewers []CouncilReviewerConfig
}

// CouncilReviewerConfig is one [[supervisor.council.reviewers]] entry: a
// reviewer gh-hud asks for an opinion on a delegable supervisor proposal
// (supervisor-council-FR-008), with the lens picking which slice of the
// question it sees (supervisor-council-FR-003, FR-004).
type CouncilReviewerConfig struct {
	// Model is the reviewer's model, provider/model, the shape
	// [supervisor]'s Model takes.
	Model string `toml:"model"`
	// Lens is the slice of the question the reviewer is asked:
	// LensEvidence or LensProcess.
	Lens string `toml:"lens"`
	// TimeoutSecs bounds this reviewer's run. A reviewer that leaves it
	// unset runs with the council's TimeoutSecs, and one that sets it
	// below 1 or above MaxCouncilTimeoutSecs falls back to that at load
	// with a warning. After a load it is always the reviewer's effective
	// timeout, within 1 through MaxCouncilTimeoutSecs.
	TimeoutSecs int `toml:"timeout_secs"`
}

// councilReviewerTable mirrors one [[supervisor.council.reviewers]] entry
// for decodeSupervisorCouncil's hand decode. TimeoutSecs is a pointer so a
// value the file set — 0 included — stays distinguishable from one it left
// unset: both run with the council's timeout, but only a set out-of-range
// one draws a load warning.
type councilReviewerTable struct {
	Model       string `toml:"model"`
	Lens        string `toml:"lens"`
	TimeoutSecs *int   `toml:"timeout_secs"`
}

// decodeCouncilReviewers reads the [[supervisor.council.reviewers]] array:
// a reviewers key that is neither an array of tables nor an array has no
// entry to decode — caught here by its type, naming the value, like the
// council table above — and a reviewer that cannot be parsed voids the
// whole table, never a partial load, the way one unparsable kind voids
// [supervisor.kinds] (supervisor-council-FR-008). It returns the decoded
// entries; warnings mean none of them may load.
func decodeCouncilReviewers(md toml.MetaData, reviewers toml.Primitive) ([]councilReviewerTable, []string) {
	if !md.IsDefined("supervisor", "council", "reviewers") {
		return nil, nil
	}
	switch t := md.Type("supervisor", "council", "reviewers"); t {
	case "ArrayHash", "Array":
	default:
		return nil, []string{fmt.Sprintf("config: [supervisor.council.reviewers]: cannot be parsed (reviewers = %s is not an array of tables); council runs as unset", nameTomlValue(md, reviewers, t))}
	}
	var prims []toml.Primitive
	if err := md.PrimitiveDecode(reviewers, &prims); err != nil {
		return nil, []string{fmt.Sprintf("config: [supervisor.council.reviewers]: cannot be parsed (%s); council runs as unset", sanitizeValue(err.Error()))}
	}
	var entries []councilReviewerTable
	var parseWarns []string
	for i, prim := range prims {
		var rt councilReviewerTable
		if err := md.PrimitiveDecode(prim, &rt); err != nil {
			parseWarns = append(parseWarns, fmt.Sprintf("config: [supervisor.council.reviewers[%d]]: cannot be parsed (%s); council runs as unset", i, sanitizeValue(err.Error())))
			continue
		}
		entries = append(entries, rt)
	}
	if len(parseWarns) > 0 {
		// Never a partial load: one unparsable reviewer voids the
		// whole table, the way one unparsable kind does.
		return nil, parseWarns
	}
	return entries, nil
}

// councilReviewers turns decoded reviewer entries into the ones the council
// loads, in file order: each is checked against supervisor-council-FR-008 —
// a lens other than LensEvidence or LensProcess, a model validModel refuses
// (the one model-shape check [supervisor.kinds.<kind>] models run through
// too), or no model at all warns naming the entry and drops just that
// reviewer, never the load — and each survivor gets its effective timeout:
// one left without a usable timeout runs with the council's. The check
// comes before the timeout, so a dropped reviewer never draws the fallback
// warning for a run it will not make. It returns the survivors and the
// warnings.
func councilReviewers(councilTimeout int, entries []councilReviewerTable) ([]CouncilReviewerConfig, []string) {
	var reviewers []CouncilReviewerConfig
	var warns []string
	for i, rt := range entries {
		where := fmt.Sprintf("[supervisor.council.reviewers[%d]]", i)
		bad := false
		switch rt.Lens {
		case LensEvidence, LensProcess:
		default:
			warns = append(warns, fmt.Sprintf("config: %s: lens %q: want %q or %q; reviewer dropped", where, sanitizeValue(rt.Lens), LensEvidence, LensProcess))
			bad = true
		}
		switch {
		case strings.TrimSpace(rt.Model) == "":
			warns = append(warns, fmt.Sprintf("config: %s: model is empty; reviewer dropped", where))
			bad = true
		case !validModel(rt.Model):
			warns = append(warns, fmt.Sprintf("config: %s: model %q: %s; reviewer dropped", where, sanitizeValue(rt.Model), modelShapeHint))
			bad = true
		}
		if bad {
			continue
		}
		// A reviewer left without a usable timeout runs with the
		// council's, so what lands in the config is always the
		// reviewer's effective timeout.
		rc := CouncilReviewerConfig{Model: rt.Model, Lens: rt.Lens, TimeoutSecs: councilTimeout}
		switch {
		case rt.TimeoutSecs == nil:
		case *rt.TimeoutSecs >= 1 && *rt.TimeoutSecs <= MaxCouncilTimeoutSecs:
			rc.TimeoutSecs = *rt.TimeoutSecs
		default:
			warns = append(warns, fmt.Sprintf("config: %s: timeout_secs %d: want 1 through %d; using the council timeout %d", where, *rt.TimeoutSecs, MaxCouncilTimeoutSecs, councilTimeout))
		}
		reviewers = append(reviewers, rc)
	}
	return reviewers, warns
}

// decodeSupervisorCouncil reads the [supervisor.council] table by hand, the
// way decodeSupervisorKinds reads [supervisor.kinds], apart from the main
// decode: a table that cannot be parsed must warn instead of failing the
// load, with the council then running as unset — no reviewers, so a
// delegable proposal escalates to the owner — never a partial load. It
// clamps the numbers as supervisor-council-FR-008 asks, each with a load
// warning: timeout_secs below 1 or above MaxCouncilTimeoutSecs falls back
// to DefaultCouncilTimeoutSecs, min_reviewers below
// DefaultCouncilMinReviewers clamps to it, and a reviewer timeout out of
// range runs with the council's. The reviewers themselves are decoded by
// decodeCouncilReviewers and checked by councilReviewers: one FR-008
// refuses warns naming it and drops, never the load, and the rest keep
// their file order. It returns the council-table keys nothing read, for
// the unknown-key warning, and the load warnings.
func decodeSupervisorCouncil(data string, s *SupervisorConfig) ([]toml.Key, []string) {
	var raw struct {
		Supervisor struct {
			Council toml.Primitive `toml:"council"`
		} `toml:"supervisor"`
	}
	md, err := toml.Decode(data, &raw)
	if err != nil {
		// The main decode already accepted this data, so this is
		// unreachable; treat it as unparsable all the same.
		return nil, []string{fmt.Sprintf("config: [supervisor.council]: cannot be parsed (%s); council runs as unset", sanitizeValue(err.Error()))}
	}
	if !md.IsDefined("supervisor", "council") {
		return nil, nil
	}
	// A council key that isn't a table decodes nowhere — the decoder drops
	// it silently — so it is caught here by its type, naming the value.
	if t := md.Type("supervisor", "council"); t != "" && t != "Hash" {
		return nil, []string{fmt.Sprintf("config: [supervisor.council]: cannot be parsed (council = %s is not a table); council runs as unset", nameTomlValue(md, raw.Supervisor.Council, t))}
	}
	var c struct {
		TimeoutSecs  int            `toml:"timeout_secs"`
		MinReviewers int            `toml:"min_reviewers"`
		Reviewers    toml.Primitive `toml:"reviewers"`
	}
	if err := md.PrimitiveDecode(raw.Supervisor.Council, &c); err != nil {
		return nil, []string{fmt.Sprintf("config: [supervisor.council]: cannot be parsed (%s); council runs as unset", sanitizeValue(err.Error()))}
	}
	// A reviewers key that cannot be parsed warns and voids the whole
	// table — never a partial load — the way an unparsable kind voids
	// [supervisor.kinds].
	entries, entryWarns := decodeCouncilReviewers(md, c.Reviewers)
	if len(entryWarns) > 0 {
		return nil, entryWarns
	}
	var warns []string
	if c.TimeoutSecs < 1 || c.TimeoutSecs > MaxCouncilTimeoutSecs {
		if md.IsDefined("supervisor", "council", "timeout_secs") {
			warns = append(warns, fmt.Sprintf("config: [supervisor.council]: timeout_secs %d: want 1 through %d; using the default %d", c.TimeoutSecs, MaxCouncilTimeoutSecs, DefaultCouncilTimeoutSecs))
		}
		c.TimeoutSecs = DefaultCouncilTimeoutSecs
	}
	if c.MinReviewers < DefaultCouncilMinReviewers {
		if md.IsDefined("supervisor", "council", "min_reviewers") {
			warns = append(warns, fmt.Sprintf("config: [supervisor.council]: min_reviewers %d: want %d or more; clamped to %d", c.MinReviewers, DefaultCouncilMinReviewers, DefaultCouncilMinReviewers))
		}
		c.MinReviewers = DefaultCouncilMinReviewers
	}
	// councilReviewers drops what FR-008 refuses, one entry at a time,
	// and gives each survivor its effective timeout.
	reviewers, reviewerWarns := councilReviewers(c.TimeoutSecs, entries)
	warns = append(warns, reviewerWarns...)
	s.Council = CouncilConfig{TimeoutSecs: c.TimeoutSecs, MinReviewers: c.MinReviewers, Reviewers: reviewers}
	var undecoded []toml.Key
	for _, k := range md.Undecoded() {
		if isSupervisorTableKey(k, "council") {
			undecoded = append(undecoded, k)
		}
	}
	return undecoded, warns
}

// modelVendor returns a model's vendor (supervisor-council-FR-001) and
// whether it has one at all. The vendor is the segment before the model's
// own name: "openai" in "openai/gpt-4o". For a gateway's longer name that is
// the maker, not the gateway — "maker" in "gateway/team/maker/model" —
// because two makers behind one gateway are independent, and one maker
// reached through two gateways is not (#1179). It is lowercased, since
// gateways spell makers differently. The shared validator accepts
// single-token models ("gpt-4o"), which carry no vendor: for a reviewer that
// means it cannot count toward diversity, and for the supervisor that no
// reviewer can be proved independent of it. [supervisor]'s Model is the one
// model that bypasses load validation (it reaches the harness as written),
// so a malformed model reports no vendor rather than a partial one.
func modelVendor(model string) (vendor string, ok bool) {
	if !validModel(model) {
		return "", false
	}
	segs := strings.Split(model, "/")
	if len(segs) < 2 {
		return "", false
	}
	return strings.ToLower(segs[len(segs)-2]), true
}

// claudeVendor is the vendor of every model Claude Code runs.
const claudeVendor = "anthropic"

// VendorModel is model as the vendor-diversity check should read it when
// agent runs it: Claude Code takes bare names ("opus") and runs only
// Anthropic's models, so a bare one gets its vendor here (#1179). Any other
// model is returned as it is, an empty one included: no vendor is guessed.
func VendorModel(agent, model string) string {
	if agent == AgentClaude && model != "" && !strings.Contains(model, "/") {
		return claudeVendor + "/" + model
	}
	return model
}

// VendorDiverse reports whether the council's reviewers pass
// supervisor-council-FR-001's vendor-diversity check against
// supervisorModel, the model the supervisor runs for the kind a proposal
// came from: at least one reviewer's vendor (modelVendor) MUST differ from
// the supervisor model's, because a
// different model of the same vendor is not independence (design D3). A
// reviewer model without a "/" carries no vendor and does not count toward
// diversity. A supervisor model that is missing (empty), that validModel
// refuses, or that carries no "/" fails the check: the council cannot be
// proved diverse, so the caller escalates to the owner as too few
// reviewers without calling any reviewer (fail-closed). internal/dispatch
// calls this at convene time with the model its supervisorHarnessFor resolver
// picked for the kind and repo — the model that actually ran;
// checkCouncilVendorDiversity is the advisory load-time twin, warning over
// the same predicate.
func (c CouncilConfig) VendorDiverse(supervisorModel string) bool {
	supervisor, ok := modelVendor(supervisorModel)
	if !ok {
		return false
	}
	for _, r := range c.Reviewers {
		if vendor, ok := modelVendor(r.Model); ok && vendor != supervisor {
			return true
		}
	}
	return false
}

// checkCouncilVendorDiversity warns when the reviewers that loaded cannot
// pass the vendor-diversity check against a supervisor model the file sets
// — [supervisor]'s Model and each [supervisor.kinds.<kind>] override, the
// two places dispatch's supervisorHarness resolves a kind's model from —
// so the operator hears about reviewer/supervisor vendor drift at load,
// not at the escalation. One warning per distinct failing model: every
// kind a file leaves unset runs [supervisor]'s model, so one warning
// covers them all, and a kind that repeats that model draws no second.
// The check is advisory here (supervisor-council-FR-001 is the run's to
// enforce): VendorDiverse decides at convene time with the model that
// actually ran and escalates when it fails. A model the file leaves unset is
// opencode's to pick and gh-hud can't know it, so a delegated kind that runs
// one always escalates; one warning names those kinds (#1179). A
// council with no reviewers configured is the documented off state —
// nothing to check. It must run after checkSupervisorKinds so a
// warned-away kind's model is already gone: its kind runs [supervisor]'s
// model, the one the first check covers, instead of warning over a model
// no run would use.
func checkCouncilVendorDiversity(s *SupervisorConfig) []string {
	if len(s.Council.Reviewers) == 0 {
		return nil
	}
	var warns []string
	checked := make(map[string]bool)
	check := func(where, model string) {
		if model == "" || checked[model] {
			return
		}
		checked[model] = true
		if s.Council.VendorDiverse(model) {
			return
		}
		warns = append(warns, fmt.Sprintf("config: [supervisor.council]: no reviewer model's vendor differs from %s model %q; the council escalates to the owner as too few reviewers", where, sanitizeValue(model)))
	}
	check("[supervisor]", s.Model)
	for _, kind := range supervisorKinds {
		if kc, ok := s.Kinds[kind]; ok && kc.Model != "" {
			check(fmt.Sprintf("[supervisor.kinds.%s]", sanitizeValue(kind)), VendorModel(kc.Agent, kc.Model))
		}
	}
	var unset []string
	for _, d := range s.Delegate {
		if kind := DelegateRunKind(d); s.Model == "" && s.Kinds[kind].Model == "" {
			unset = append(unset, d)
		}
	}
	if len(unset) > 0 {
		warns = append(warns, fmt.Sprintf("config: [supervisor.council]: [supervisor] model is unset, so no reviewer can be shown to come from another vendor; the council escalates every %s to the owner as too few reviewers", strings.Join(unset, ", ")))
	}
	return warns
}

// EpicsConfig bounds the work gh-hud starts on an approved epic.
type EpicsConfig struct {
	// MaxActive is how many of one epic's pieces may be active at once:
	// an agent on it, or an open PR for it (default 2).
	MaxActive int `toml:"max_active"`
	// MaxRuns is how many runs one piece gets after the plan is approved
	// before it's left to you (default 2).
	MaxRuns int `toml:"max_runs"`
	// MaxTotalRuns is how many runs one epic's pieces get, all told, after
	// the plan is approved; then nothing new starts until you approve it
	// again (default 20; negative: no limit).
	MaxTotalRuns int `toml:"max_total_runs"`
	// StatusComment keeps an approved epic's progress in one comment on
	// the epic, edited in place (gh-hud#118; default on).
	StatusComment *bool `toml:"status_comment"`
	// Runner picks, by org, who works an approved epic's pieces: "agent"
	// (the default: a gh-hud issue agent in a checkout), "fullsend"
	// (gh-hud posts /fs-code on the piece's issue, as you, and fullsend's
	// code agent writes the PR), or an [agents.<name>] name (the lean
	// agent). It is shorthand for a pipeline whose issue step is that
	// runner (pipelines.go).
	Runner map[string]string `toml:"runner"`
	// Pipeline picks, by org, the preferred [pipelines.<name>] for an
	// approved epic's pieces and their PRs. It wins over Runner.
	Pipeline map[string]string `toml:"pipeline"`
	// Labels picks, by label on the epic issue, the preferred
	// [pipelines.<name>] for an approved epic's pieces and their PRs. It
	// wins over Pipeline for the org. Keys are GitHub label names;
	// matching ignores case and surrounding space.
	Labels map[string]string `toml:"labels"`
	// OutcomeStall is how long a finished epic's outcome may wait — on a
	// release or a rollout — before it opens an epic_stall case for you
	// (issue #1036). A duration string, default "72h"; "0" turns it off.
	OutcomeStall string `toml:"outcome_stall"`
	// Pipelines are the [pipelines.<name>] tables, copied here by Load so
	// PipelineFor needs nothing else.
	Pipelines map[string]Pipeline `toml:"-"`
}

// RunBudget is the runs one epic gets after approval; 0 means no limit.
func (c EpicsConfig) RunBudget() int {
	switch {
	case c.MaxTotalRuns < 0:
		return 0
	case c.MaxTotalRuns == 0:
		return 20
	}
	return c.MaxTotalRuns
}

// StatusCommentOn reports whether gh-hud keeps epics' progress comments.
func (c EpicsConfig) StatusCommentOn() bool { return c.StatusComment == nil || *c.StatusComment }

// parseOutcomeStall is the one parse of an [epics] outcome_stall: the
// trimmed value, the interval it names — the 72h default when unset or
// unparsable, the same fallback the fleet's poll uses — and whether it
// parsed. OutcomeStallEvery runs the interval and checkOutcomeStall
// warns from the trimmed value, so the two readers can't drift apart
// (issue #1036).
func parseOutcomeStall(raw string) (s string, d time.Duration, parsed bool) {
	s = strings.TrimSpace(raw)
	if s == "" {
		return s, 72 * time.Hour, true
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return s, 72 * time.Hour, false
	}
	return s, d, true
}

// OutcomeStallEvery is how long a finished epic's outcome may wait — on
// a release or a rollout — before it opens an epic_stall case; 0 turns
// the case off. An unset or unparsable stall is the default (72h), the
// same fallback the fleet's poll uses.
func (c EpicsConfig) OutcomeStallEvery() time.Duration {
	_, d, _ := parseOutcomeStall(c.OutcomeStall)
	return d
}

// checkOutcomeStall warns about an [epics] outcome_stall that won't do
// what its writer may expect: one that doesn't parse silently falls
// back to 72h, and one at zero or below silently turns the stall case
// off — the only escalation a stalled outcome wait has. The load
// warning keeps both visible (constitution III; issue #1036).
func checkOutcomeStall(e EpicsConfig) []string {
	s, d, parsed := parseOutcomeStall(e.OutcomeStall)
	switch {
	case s == "":
		return nil // unset: the 72h default, nothing to say
	case !parsed:
		return []string{fmt.Sprintf("config: [epics] outcome_stall %q isn't a duration; using 72h", s)}
	case d <= 0:
		return []string{fmt.Sprintf("config: [epics] outcome_stall %s: outcome waits open no stall case", s)}
	}
	return nil
}

// BranchesConfig is the hub's branch pruning (`gh-hud branches` runs it
// by hand either way).
type BranchesConfig struct {
	// Prune makes the hub delete, every few hours, dispatch checkouts'
	// branches whose PR is merged or closed, and their copy in your fork.
	Prune bool `toml:"prune"`
	// SyncForks makes the hub fast-forward each dispatch fork's default
	// branch to its parent's, at the same pace, when the fork has no
	// commits of its own there.
	SyncForks bool `toml:"sync_forks"`
}

// UpkeepConfig is the idle fleet checkouts' upkeep (#159): fetch, then
// fast-forward the default branch, fast-forward only.
type UpkeepConfig struct {
	// Mode: "off", "report" (the default: record what upkeep would do)
	// or "auto" (do it).
	Mode string `toml:"mode"`
	// KeepBackups is how many days branch pruning keeps the wip/ and
	// backup/ branches upkeep pushes to the forks (default 14; a wip
	// branch goes sooner once its item is closed or merged).
	KeepBackups int `toml:"keep_backups"`
	// KeepSessions is how many days upkeep keeps each machine's opencode
	// sessions after their last update before deleting them (default 14;
	// 0 keeps them all).
	KeepSessions int `toml:"keep_sessions"`
}

// [upkeep] mode values.
const (
	UpkeepOff    = "off"
	UpkeepReport = "report"
	UpkeepAuto   = "auto"
)

// AutoMergeConfig says where gh-hud turns on GitHub auto-merge for your own
// PRs. Off by default, and with orgs and repos both empty it covers nothing.
// RipwireTrialConfig is [ripwire_trial]: the A/B trial of ripwire's
// workflow instructions on dispatched opencode agents (jflowers/gh-hud#626).
// Off by default.
type RipwireTrialConfig struct {
	Enabled bool `toml:"enabled"`
	// Exclude keeps work out of the trial: an "owner/name" repo, an owner,
	// or a task name (review, feedback, issue, ci, rebase). Excluded runs
	// get today's dispatch and no arm.
	Exclude []string `toml:"exclude"`
}

type AutoMergeConfig struct {
	Enabled   bool     `toml:"enabled"`
	Orgs      []string `toml:"orgs"`       // repo owners covered
	Repos     []string `toml:"repos"`      // single owner/name repos covered
	Method    string   `toml:"method"`     // squash (default), merge or rebase
	HoldLabel string   `toml:"hold_label"` // a PR with this label stays open
	// UpdateMethod is how the merge train brings the next PR up to date in
	// a repo that requires it: merge (default) or rebase.
	UpdateMethod string `toml:"update_method"`
	// ChoreRepos are repos with no branch rules (a private repo on GitHub
	// Free has none), where gh-hud merges its own learnings and toolkit
	// PRs itself, by Method, once their files check out. Elsewhere the
	// bot approves them and auto-merge waits on the branch rules.
	ChoreRepos []string `toml:"chore_repos"`
}

// ChoreRepo reports whether gh-hud merges its chore PRs in repo itself.
func (c AutoMergeConfig) ChoreRepo(repo string) bool {
	return c.Enabled && slices.ContainsFunc(c.ChoreRepos, func(r string) bool { return strings.EqualFold(r, repo) })
}

// Covers reports whether auto-merge applies to repo ("owner/name").
func (c AutoMergeConfig) Covers(repo string) bool {
	if !c.Enabled {
		return false
	}
	owner, _, _ := strings.Cut(repo, "/")
	for _, o := range c.Orgs {
		if strings.EqualFold(o, owner) {
			return true
		}
	}
	for _, r := range c.Repos {
		if strings.EqualFold(r, repo) {
			return true
		}
	}
	return false
}

// TaskConfig is one dispatchable agent task.
type TaskConfig struct {
	Command string   `toml:"command"` // slash command template, {num} = PR/issue number
	Auto    bool     `toml:"auto"`    // auto-dispatch on refresh without confirmation
	Orgs    []string `toml:"orgs"`    // limits auto to these repo owners; empty (with repos) = every org
	Repos   []string `toml:"repos"`   // and these single owner/name repos (gh-hud#189)
	// ExcludeRepos are owner/name repos the task never auto-dispatches in,
	// even when orgs or repos cover them: repos in a covered org whose PRs
	// are handled by hand. It wins over orgs and repos.
	ExcludeRepos []string `toml:"exclude_repos"`
	Mine         bool     `toml:"mine"` // limits auto to your PRs and issues assigned to you
	// MaxRounds caps how many times the task auto-dispatches on one PR,
	// counting runs started by hand but not a review that posted nothing
	// (dispatch.isRound). 0 uses the default (see RoundLimit),
	// negative means no limit.
	MaxRounds int `toml:"max_rounds"`
	// ByLabel overrides the command (and optionally auto) for items with
	// a label; the first matching rule wins. Only [dispatch.issue] takes
	// it, e.g. a scheduled dewey-distill issue runs /dewey-distill-auto.
	ByLabel []LabelRule `toml:"by_label"`
}

// LabelRule is one [[dispatch.<task>.by_label]] entry.
type LabelRule struct {
	Label   string `toml:"label"`   // matched case-insensitively
	Command string `toml:"command"` // replaces the task's command
	// Auto, when set, replaces the task's auto for matching items, so
	// scheduled issues can auto-dispatch while the rest stay manual.
	Auto *bool `toml:"auto"`
	// HideWaiting leaves a matching issue off the Plan while it waits for
	// its next trigger after a run that went well. It still shows when it
	// is due, running, held or needs you.
	HideWaiting bool `toml:"hide_waiting"`
}

// ForLabels is the task config for an item with labels: the first
// by_label rule that matches replaces the command and, when it sets one,
// auto. It returns the rule's label ("" when none matched).
func (tc TaskConfig) ForLabels(labels []string) (TaskConfig, string) {
	for _, r := range tc.ByLabel {
		for _, l := range labels {
			if !strings.EqualFold(l, r.Label) {
				continue
			}
			out := tc
			out.ByLabel = nil
			out.Command = r.Command
			if r.Auto != nil {
				out.Auto = *r.Auto
			}
			return out, r.Label
		}
	}
	return tc, ""
}

// checkByLabel rejects by_label rules that can't work, naming the entry.
func checkByLabel(tasks map[string]TaskConfig) error {
	for task, tc := range tasks {
		if len(tc.ByLabel) > 0 && task != "issue" {
			return fmt.Errorf("[[dispatch.%s.by_label]]: per-label commands are only for [dispatch.issue]", task)
		}
		for i, r := range tc.ByLabel {
			where := fmt.Sprintf("[[dispatch.%s.by_label]] #%d", task, i+1)
			if r.Label != "" {
				where += fmt.Sprintf(" (label %q)", r.Label)
			}
			switch {
			case strings.TrimSpace(r.Label) == "":
				return fmt.Errorf("%s: label is empty", where)
			case strings.TrimSpace(r.Command) == "":
				return fmt.Errorf("%s: command is empty", where)
			}
		}
	}
	return nil
}

// defaultRounds caps review and feedback, which feed each other: every
// review finds something and every fix earns another review.
var defaultRounds = map[string]int{"review": 3, "feedback": 3}

// RoundLimit is the task's per-PR auto round cap; 0 means unlimited.
func (tc TaskConfig) RoundLimit(task string) int {
	switch {
	case tc.MaxRounds < 0:
		return 0
	case tc.MaxRounds > 0:
		return tc.MaxRounds
	}
	return defaultRounds[task]
}

// AutoFor reports whether the task auto-dispatches for repo ("owner/name"):
// auto is on and Covers the repo. Neither orgs nor repos limits a dispatch
// you start with a keypress.
func (tc TaskConfig) AutoFor(repo string) bool {
	return tc.Auto && tc.Covers(repo)
}

// Excludes reports whether repo ("owner/name") is in exclude_repos.
func (tc TaskConfig) Excludes(repo string) bool {
	return slices.ContainsFunc(tc.ExcludeRepos, func(r string) bool { return strings.EqualFold(r, repo) })
}

// Covers reports whether repo ("owner/name") is in the task's scope: it
// isn't in exclude_repos, and its owner is in orgs or it is in repos (any
// repo when both are empty). [dispatch.review]'s scope also bounds the
// Agent review queue.
func (tc TaskConfig) Covers(repo string) bool {
	if tc.Excludes(repo) {
		return false
	}
	if len(tc.Orgs) == 0 && len(tc.Repos) == 0 {
		return true
	}
	owner, _, _ := strings.Cut(repo, "/")
	for _, o := range tc.Orgs {
		if strings.EqualFold(o, owner) {
			return true
		}
	}
	for _, r := range tc.Repos {
		if strings.EqualFold(r, repo) {
			return true
		}
	}
	return false
}

// HubMachine names the hub itself as a fleet and dispatch machine. It was
// "local" until agents on other machines read that as their own machine;
// LegacyHubMachine is still accepted wherever a machine name is read.
const (
	HubMachine       = "hub"
	LegacyHubMachine = "local"
)

// HubName maps the legacy hub name to HubMachine and returns any other
// name unchanged.
func HubName(name string) string {
	if name == LegacyHubMachine {
		return HubMachine
	}
	return name
}

// Machine is a remote dispatch worker: a herdr-managed machine (saved via
// `herdr machine add`, same label) reached over ssh. The hub itself is the
// implicit machine named "hub" and cannot be configured.
type Machine struct {
	Name          string   `toml:"name"`           // herdr machine label; required, "hub" and "local" reserved
	SSH           string   `toml:"ssh"`            // ssh target; defaults to name
	MaxConcurrent int      `toml:"max_concurrent"` // live gh-hud dispatches allowed; defaults to 2
	GhwsRoot      string   `toml:"ghws_root"`      // remote ghws root; defaults to ~/Projects/github
	Tasks         []string `toml:"tasks"`          // task allowlist; empty allows every task
	Enabled       *bool    `toml:"enabled"`        // defaults to true
	DispatchMode  string   `toml:"dispatch_mode"`  // "run" | "tui"; empty uses the top-level dispatch_mode
	// Labels: the machine takes only items with at least one of these
	// labels; empty takes any. ExcludeLabels: it never takes an item with
	// any of them. Matching ignores case.
	Labels        []string `toml:"labels"`
	ExcludeLabels []string `toml:"exclude_labels"`
	// RemoveUnmanaged: upkeep removes what isn't the fleet's from the
	// machine's ghws root (#161): every workspace dir except fleet
	// instances, fleet orgs' plain dirs (ghws clones new instances from
	// them) and Keep. Never the hub, which isn't a [[machines]] entry.
	RemoveUnmanaged bool `toml:"remove_unmanaged"`
	// Keep: paths under ghws_root removal leaves, a workspace dir
	// ("jflowers") or one repo in it ("jflowers/opencode-session-notes"),
	// e.g. the opencode plugins the machine loads from there.
	Keep []string `toml:"keep"`
	// Role is what the machine is in the fleet: RoleAgents (the default)
	// runs agents and is in the dispatch pool unless enabled = false;
	// RoleServices is a services box, which runs no agents and has no
	// herdr: fleet rollouts reach it, dispatch never does, and a fleet
	// drain counts it idle without asking herdr.
	Role string `toml:"role"`
	// Agents: false is the old way to say role = "services" (still read,
	// with a warning).
	Agents *bool `toml:"agents"`
}

// The machine roles ([[machines]] role).
const (
	RoleAgents   = "agents"
	RoleServices = "services"
)

// Services reports whether the machine is a services box: role =
// "services", or the old agents = false.
func (m Machine) Services() bool {
	return m.Role == RoleServices || (m.Agents != nil && !*m.Agents)
}

// RunsAgents reports whether the machine runs agents (and herdr).
func (m Machine) RunsAgents() bool {
	return !m.Services()
}

// IsEnabled reports whether the machine participates in dispatch: never
// for a services box; for an agent machine unless enabled = false.
func (m Machine) IsEnabled() bool {
	return !m.Services() && (m.Enabled == nil || *m.Enabled)
}

// FleetConfig is the [fleet] GitOps rollout coordinator: it watches a
// dotfiles repo branch and rolls each configured machine (plus the hub,
// always last) forward to green commits via each machine's fleet-apply.
type FleetConfig struct {
	Enabled   bool     `toml:"enabled"`    // run the coordinator at all
	Repo      string   `toml:"repo"`       // owner/name of the dotfiles repo
	Branch    string   `toml:"branch"`     // branch whose head is the target
	Poll      string   `toml:"poll"`       // target poll interval (duration string)
	RequireCI bool     `toml:"require_ci"` // only roll out green commits
	Order     []string `toml:"order"`      // rollout order; default = machines then "hub"
	MaxWait   string   `toml:"max_wait"`   // drain grace before notifying (duration string)
	Notify    bool     `toml:"notify"`     // herdr push notifications
	// Drain is when a machine drains before its apply: "auto" (the
	// default) skips it for a commit range that only bumps mise pins;
	// "always" drains for every apply.
	Drain string `toml:"drain"`
	// Summary is how the fleet view says what a rollout rolls out:
	// "agent" (the default) asks the read-only supervisor agent to sum up
	// the commit range, listing the commits until it answers; "commits"
	// lists them only.
	Summary string `toml:"summary"`
	// Ansible is whether a machine runs the dotfiles repo's
	// ansible/fleet-ansible, on the hub, before its fleet-apply: "auto"
	// (the default) for a commit range that changes ansible/ or can't be
	// read; "off" never.
	Ansible string `toml:"ansible"`
	// Alertmanager is the fleet machine whose Alertmanager listens on
	// 127.0.0.1:9093; a rollout's completion notice is posted there as an
	// info alert, which its routing sends on to Slack. "" posts nothing.
	Alertmanager string `toml:"alertmanager"`
}

// FleetAnsibleAuto and FleetAnsibleOff are the [fleet] ansible values.
const (
	FleetAnsibleAuto = "auto"
	FleetAnsibleOff  = "off"
)

// [fleet] summary values.
const (
	FleetSummaryAgent   = "agent"
	FleetSummaryCommits = "commits"
)

// [fleet] drain values.
const (
	FleetDrainAuto   = "auto"
	FleetDrainAlways = "always"
)

// ToolkitConfig places the toolkit rollout coordinator. It opens pin PRs
// on [fleet]'s repo and branch.
type ToolkitConfig struct {
	// Enabled turns it on or off; unset, it runs when Manifest exists.
	Enabled *bool `toml:"enabled"`
	// Manifest is the toolkit manifest (default ~/.config/gh-hud/toolkit.toml).
	Manifest string `toml:"manifest"`
	// Dotfiles is a clone of [fleet]'s repo to cut pin branches from
	// (default: the chezmoi source, ~/.local/share/chezmoi).
	Dotfiles string `toml:"dotfiles"`
	// DriftEvery is how often every repo's scaffold is dry-run against the
	// pins (issue #77): a duration ("24h", the default), or "off".
	DriftEvery string `toml:"drift_every"`
}

// DriftInterval is DriftEvery as the coordinator takes it: 0 for the
// default, negative for off, an error for anything else it can't read.
func (t ToolkitConfig) DriftInterval() (time.Duration, error) {
	switch t.DriftEvery {
	case "":
		return 0, nil
	case "off":
		return -1, nil
	}
	d, err := time.ParseDuration(t.DriftEvery)
	if err != nil || d < time.Hour {
		return 0, fmt.Errorf("[toolkit] drift_every %q: want a duration of at least 1h, like \"24h\", or \"off\"", t.DriftEvery)
	}
	return d, nil
}

// ReleasesConfig turns on the Releases view: the hub reads ship's
// repos.yaml, then each repo's latest release, the commits since it and
// its last release run.
type ReleasesConfig struct {
	// Manifest is ship's repos.yaml as "owner/repo" (its repos.yaml) or
	// "owner/repo/path"; empty turns the view off.
	Manifest string `toml:"manifest"`
	// Poll is how often it reads them again (a duration; default 15m).
	Poll string `toml:"poll"`
}

// SlackNotifyConfig is where jflowers/gh-slack-notify runs. The apps'
// "Nudge Maintainers…" asks it, over ssh, to post its needs_maintainer
// nudge about a PR now, and when it last did (gh-slack-notify nudge).
type SlackNotifyConfig struct {
	// Machine is the [[machines]] name gh-slack-notify runs on, or "hub";
	// empty turns nudging off.
	Machine string `toml:"machine"`
	// Command is gh-slack-notify there, run in a login shell (default
	// "gh-slack-notify", found on its PATH).
	Command string `toml:"command"`
	// SSH is the machine's ssh target, "" for the hub (set by Load).
	SSH string `toml:"-"`
}

// resolveSlackNotify fills in the ssh target and the default command.
func resolveSlackNotify(sn *SlackNotifyConfig, ms []Machine) error {
	sn.Machine = strings.TrimSpace(sn.Machine)
	if sn.Machine == "" {
		return nil
	}
	if sn.Command == "" {
		sn.Command = "gh-slack-notify"
	}
	if sn.Machine == HubMachine || sn.Machine == LegacyHubMachine {
		sn.Machine, sn.SSH = HubMachine, ""
		return nil
	}
	for _, m := range ms {
		if m.Name == sn.Machine {
			sn.SSH = m.SSH
			return nil
		}
	}
	return fmt.Errorf("slack_notify machine %q: not hub or a [[machines]] name", sn.Machine)
}

// DefaultFleet returns the built-in fleet defaults.
func DefaultFleet() FleetConfig {
	return FleetConfig{
		Enabled:   false,
		Repo:      "jflowers/dotfiles",
		Branch:    "main",
		Poll:      "5m",
		RequireCI: true,
		MaxWait:   "4h",
		Notify:    true,
		Drain:     FleetDrainAuto,
		Summary:   FleetSummaryAgent,
		Ansible:   FleetAnsibleAuto,
	}
}

// [dispatch] dewey_reindex values.
const (
	DeweyReindexOff    = "off"
	DeweyReindexReport = "report"
	DeweyReindexAuto   = "auto"
)

// DefaultDeweyReindexTimeout is the default [dispatch]
// dewey_reindex_timeout. The old fixed 30 minutes was too short for a
// worker embedding on CPU through a local Ollama (lap1, #139), and a
// reindex cut short leaves the vault no better off, so the default is
// four times that: long enough for those vaults, still short of the
// hours four piled-up reindexes once ran.
const DefaultDeweyReindexTimeout = 2 * time.Hour

// DefaultLeanMaxRun is the default [dispatch] lean_max_run: how long a
// lean run may take before it is stopped. It was lean.MaxRun, a fixed
// four hours, before the cap became configurable (#682); the default
// keeps the README's promise. The default lives here, not in
// internal/lean, for two reasons: lean imports config (its agents are
// configured by the [agents] tables), so config referencing lean back
// would be an import cycle; and the cap is dispatch's operational
// policy, not part of the claude protocol the lean package holds.
const DefaultLeanMaxRun = 4 * time.Hour

// dispatchScalars are the [dispatch] keys that are settings, not tasks.
var dispatchScalars = map[string]bool{"dewey_reindex": true, "dewey_reindex_timeout": true, "lean_max_run": true}

// decodeDispatch reads the [dispatch] table: its task tables into
// cfg.Dispatch and its scalar settings (dispatchScalars) into their fields.
// The main decode skips the table, since one Go type can't hold both a
// task table and a string. It returns the table's keys nothing read.
func decodeDispatch(data string, cfg *Config) ([]toml.Key, error) {
	var raw struct {
		Dispatch map[string]toml.Primitive `toml:"dispatch"`
	}
	md, err := toml.Decode(data, &raw)
	if err != nil {
		return nil, err
	}
	if raw.Dispatch == nil {
		return nil, nil
	}
	tasks := map[string]TaskConfig{}
	for name, prim := range raw.Dispatch {
		if dispatchScalars[name] {
			if err := decodeDispatchScalar(md, name, prim, cfg); err != nil {
				return nil, fmt.Errorf("dispatch %s: %w", name, err)
			}
			continue
		}
		var tc TaskConfig
		if err := md.PrimitiveDecode(prim, &tc); err != nil {
			return nil, fmt.Errorf("dispatch.%s: %w", name, err)
		}
		tasks[name] = tc
	}
	cfg.Dispatch = tasks
	var undecoded []toml.Key
	for _, k := range md.Undecoded() {
		if k[0] == "dispatch" {
			undecoded = append(undecoded, k)
		}
	}
	return undecoded, nil
}

// decodeDispatchScalar reads one of dispatchScalars into cfg.
func decodeDispatchScalar(md toml.MetaData, name string, prim toml.Primitive, cfg *Config) error {
	if name == "dewey_reindex" {
		return md.PrimitiveDecode(prim, &cfg.DeweyReindex)
	}
	var v string
	if err := md.PrimitiveDecode(prim, &v); err != nil {
		return err
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Second {
		return fmt.Errorf("%q: want a duration of at least 1s, like \"2h\"", v)
	}
	switch name {
	case "dewey_reindex_timeout":
		cfg.DeweyReindexTimeout = d
	case "lean_max_run":
		cfg.LeanMaxRun = d
	}
	return nil
}

// DefaultDispatch returns the built-in task → command map.
func DefaultDispatch() map[string]TaskConfig {
	return map[string]TaskConfig{
		"rebase":   {Command: "/uf.rebase-pr {num}"},
		"feedback": {Command: "/uf.address-feedback {num}"},
		"review":   {Command: "/uf.review-pr {num}"},
		"ci":       {Command: "/uf.fix-ci {num}"},
		"issue":    {Command: "/uf.run-pipeline-plan #{num}"},
	}
}

const defaultWatchCmd = "/Applications/Ghostty.app/Contents/MacOS/ghostty -e tail -n 200 -f {log}"

const defaultHerdrWatchCmd = "/Applications/Ghostty.app/Contents/MacOS/ghostty -e herdr"

// DefaultPath returns ~/.config/gh-hud/config.toml.
func DefaultPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "gh-hud.toml"
	}
	return filepath.Join(home, ".config", "gh-hud", "config.toml")
}

// Load reads the config at path, applying defaults for unset values.
// A missing file is not an error; the defaults are returned.
func Load(path string) (*Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			if ferr := fillFleet(&cfg.Fleet, cfg.Machines); ferr != nil {
				return nil, ferr
			}
			return cfg, nil
		}
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if err := decodeConfigFile(path, string(data), cfg); err != nil {
		return nil, err
	}
	if err := normalizeUpkeep(path, cfg); err != nil {
		return nil, err
	}
	normalizeRefreshLimits(cfg)
	if err := validateLabels(path, cfg); err != nil {
		return nil, err
	}
	if err := normalizeModeDefaults(cfg); err != nil {
		return nil, err
	}
	if err := normalizeSupervisorDefaults(cfg); err != nil {
		return nil, err
	}
	normalizeMachineDefaults(cfg)
	if err := normalizeWorkspace(path, cfg); err != nil {
		return nil, err
	}
	applyRunnerDefaults(cfg)
	defaultDispatchTasks(cfg)
	if err := checkAgents(cfg.Agents, cfg.Machines); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	cfg.Warnings = append(cfg.Warnings, checkPipelines(cfg)...)
	cfg.Warnings = append(cfg.Warnings, checkOutcomeStall(cfg.Epics)...)
	if err := checkByLabel(cfg.Dispatch); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := fillFleet(&cfg.Fleet, cfg.Machines); err != nil {
		return nil, err
	}
	return cfg, nil
}

// decodeSupervisorPrechecks runs the [supervisor] checks the file needs
// before the reflection decode (decodeConfigFile): a non-string
// delegate entry would stop that decode at the key, with an error
// naming neither the entry nor its position (FR-005), and a bare
// integer objection_window would decode as nanoseconds and never see
// the over-0 bound (FR-010). Both run first, each failure wrapped the
// way the decode's own are, so the reflection decode starts only from
// a file that can mean what it says.
func decodeSupervisorPrechecks(path, data string) error {
	if err := decodeSupervisorDelegate(data); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if err := decodeSupervisorObjectionWindow(data); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	return nil
}

// decodeConfigFile decodes the config file's tables into cfg — the
// reflection decode plus the hand-decoded [dispatch], [supervisor.kinds]
// and [supervisor.council] tables — and appends the warnings the file
// itself asks for: unknown keys, the agents-to-role deprecation, comments
// that need attention, and the dispatch_instances_only notice. The
// [supervisor] pre-checks (decodeSupervisorPrechecks) run first, so the
// reflection decode starts only from a file that can mean what it says.
func decodeConfigFile(path, data string, cfg *Config) error {
	if err := decodeSupervisorPrechecks(path, data); err != nil {
		return err
	}
	md, err := toml.Decode(data, cfg)
	if err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	dispUndecoded, err := decodeDispatch(data, cfg)
	if err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	kindsUndecoded, kindsWarns := decodeSupervisorKinds(data, &cfg.Supervisor)
	if len(kindsWarns) > 0 {
		cfg.Warnings = append(cfg.Warnings, kindsWarns...)
	}
	councilUndecoded, councilWarns := decodeSupervisorCouncil(data, &cfg.Supervisor)
	if len(councilWarns) > 0 {
		cfg.Warnings = append(cfg.Warnings, councilWarns...)
	}
	var undecoded []toml.Key
	for _, k := range md.Undecoded() {
		// [dispatch], [supervisor.kinds] and [supervisor.council] are
		// decoded by hand; their leftovers join below, from each decode's
		// own bookkeeping.
		if k[0] == "dispatch" || isSupervisorTableKey(k, "kinds") || isSupervisorTableKey(k, "council") {
			continue
		}
		undecoded = append(undecoded, k)
	}
	undecoded = append(undecoded, dispUndecoded...)
	undecoded = append(undecoded, kindsUndecoded...)
	undecoded = append(undecoded, councilUndecoded...)
	if w := unknownKeys(undecoded); w != "" {
		cfg.Warnings = append(cfg.Warnings, w)
	}
	for _, m := range cfg.Machines {
		if m.Agents != nil {
			cfg.Warnings = append(cfg.Warnings, fmt.Sprintf("config: machine %q: agents is replaced by role (agents = false is role = %q)", m.Name, RoleServices))
		}
	}
	cfg.Warnings = append(cfg.Warnings, checkComments(cfg.Comments)...)
	if !cfg.DispatchInstancesOnly {
		cfg.Warnings = append(cfg.Warnings, "config: dispatch_instances_only = false does nothing: gh-hud only uses the fleet's org@label instances (#157)")
	}
	return nil
}

// normalizeUpkeep validates dewey_reindex and the [upkeep] table:
// unset values take their defaults, and a value that isn't one of the
// allowed modes is an error.
func normalizeUpkeep(path string, cfg *Config) error {
	switch cfg.DeweyReindex {
	case "":
		cfg.DeweyReindex = DeweyReindexReport
	case DeweyReindexOff, DeweyReindexReport, DeweyReindexAuto:
	default:
		return fmt.Errorf("%s: dispatch dewey_reindex %q: want off, report or auto", path, cfg.DeweyReindex)
	}
	if cfg.Upkeep.KeepBackups < 1 {
		cfg.Upkeep.KeepBackups = 14
	}
	if cfg.Upkeep.KeepSessions < 0 {
		return fmt.Errorf("%s: upkeep keep_sessions %d: want 0 (keep all) or more days", path, cfg.Upkeep.KeepSessions)
	}
	switch cfg.Upkeep.Mode {
	case "":
		cfg.Upkeep.Mode = UpkeepReport
	case UpkeepOff, UpkeepReport, UpkeepAuto:
	default:
		return fmt.Errorf("%s: upkeep mode %q: want off, report or auto", path, cfg.Upkeep.Mode)
	}
	return nil
}

// normalizeRefreshLimits defaults the fetch limits, and warns when
// [hub] agent_token can't work without [hub] lan.
func normalizeRefreshLimits(cfg *Config) {
	if cfg.Hub.AgentToken && cfg.Hub.LAN == "" {
		cfg.Warnings = append(cfg.Warnings, "config: [hub] agent_token does nothing without [hub] lan")
	}
	if cfg.RefreshSecs < 10 {
		cfg.RefreshSecs = 10
	}
	if cfg.Limit < 1 {
		cfg.Limit = 100
	}
	if cfg.FetchTimeoutSecs < 5 {
		cfg.FetchTimeoutSecs = 5
	}
	if cfg.QueueWindowHours < 1 {
		cfg.QueueWindowHours = 48
	}
}

// validateLabels checks the machines, the dispatch order, the overlays
// and the label rules, normalizing each machine's label rules in place.
func validateLabels(path string, cfg *Config) error {
	if err := validateMachines(cfg.Machines); err != nil {
		return err
	}
	if err := validateDispatchFirst(cfg.DispatchFirst, cfg.Machines); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := validateOverlays(cfg.Overlays); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := normalizeLabelRules("", &cfg.Labels, &cfg.ExcludeLabels); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for i := range cfg.Machines {
		mc := &cfg.Machines[i]
		if err := normalizeLabelRules("machines "+mc.Name+": ", &mc.Labels, &mc.ExcludeLabels); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	return nil
}

// normalizeModeDefaults defaults the auto_merge method and the
// supervisor mode; any other value in them is an error.
func normalizeModeDefaults(cfg *Config) error {
	switch cfg.AutoMerge.Method {
	case "":
		cfg.AutoMerge.Method = "squash"
	case "squash", "merge", "rebase":
	default:
		return fmt.Errorf("auto_merge method %q: want squash, merge or rebase", cfg.AutoMerge.Method)
	}
	switch cfg.Supervisor.Mode {
	case "":
		cfg.Supervisor.Mode = "propose"
	case "propose", "act":
	default:
		return fmt.Errorf("supervisor mode %q: want propose or act", cfg.Supervisor.Mode)
	}
	return nil
}

// normalizeSupervisorDefaults defaults the epics' and supervisor's
// numbers, checks the second-opinion models and the supervisor kinds,
// refuses a [supervisor] delegate entry that is empty, duplicated,
// never-delegable or outside the delegable kinds and an epic_plan_repos
// entry that is not an owner/name repo, warns when mode = "act" sits
// beside a non-empty delegate — delegate governs, mode act is ignored
// (FR-025) — defaults the council's numbers, warns when the council's
// reviewers cannot be vendor-diverse against the supervisor models the
// file sets, and defaults the gate labels.
func normalizeSupervisorDefaults(cfg *Config) error {
	if cfg.Epics.MaxActive <= 0 {
		cfg.Epics.MaxActive = 2
	}
	if cfg.Epics.MaxRuns <= 0 {
		cfg.Epics.MaxRuns = 2
	}
	if cfg.Supervisor.TimeoutSecs <= 0 {
		cfg.Supervisor.TimeoutSecs = 600
	}
	// An absent or warned-away [supervisor.council] leaves its numbers at
	// zero here, the way the supervisor's timeout above does; values the
	// table set out of range were already clamped, with a warning, by
	// decodeSupervisorCouncil.
	if cfg.Supervisor.Council.TimeoutSecs < 1 || cfg.Supervisor.Council.TimeoutSecs > MaxCouncilTimeoutSecs {
		cfg.Supervisor.Council.TimeoutSecs = DefaultCouncilTimeoutSecs
	}
	if cfg.Supervisor.Council.MinReviewers < DefaultCouncilMinReviewers {
		cfg.Supervisor.Council.MinReviewers = DefaultCouncilMinReviewers
	}
	for _, m := range cfg.Supervisor.SecondOpinionModels {
		if strings.TrimSpace(m) == "" {
			return fmt.Errorf("supervisor second_opinion_models: empty model name")
		}
	}
	if err := checkSupervisorDelegate(&cfg.Supervisor); err != nil {
		return err
	}
	if err := checkSupervisorEpicPlanRepos(&cfg.Supervisor); err != nil {
		return err
	}
	cfg.Warnings = append(cfg.Warnings, checkSupervisorModePrecedence(&cfg.Supervisor)...)
	cfg.Warnings = append(cfg.Warnings, checkSupervisorKinds(&cfg.Supervisor)...)
	cfg.Warnings = append(cfg.Warnings, checkCouncilVendorDiversity(&cfg.Supervisor)...)
	if cfg.HumanGateLabel == "" {
		cfg.HumanGateLabel = "human-gate"
	}
	if cfg.AutoMerge.HoldLabel == "" {
		cfg.AutoMerge.HoldLabel = "hold"
	}
	return nil
}

// normalizeMachineDefaults defaults each machine's ssh target, slots,
// workspace root and dispatch mode.
func normalizeMachineDefaults(cfg *Config) {
	for i := range cfg.Machines {
		mc := &cfg.Machines[i]
		if mc.SSH == "" {
			mc.SSH = mc.Name
		}
		if mc.MaxConcurrent < 1 {
			mc.MaxConcurrent = 2
		}
		if mc.GhwsRoot == "" {
			mc.GhwsRoot = "~/Projects/github"
		}
		if mc.DispatchMode != "run" && mc.DispatchMode != "tui" {
			mc.DispatchMode = ""
		}
	}
}

// normalizeWorkspace resolves the slack notify table and defaults the
// known bots, the click gestures, the workspace root and the agent
// name.
func normalizeWorkspace(path string, cfg *Config) error {
	if err := resolveSlackNotify(&cfg.SlackNotify, cfg.Machines); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if len(cfg.KnownBots) == 0 {
		cfg.KnownBots = Default().KnownBots
	}
	if !validGesture(cfg.URLClick) {
		cfg.URLClick = Default().URLClick
	}
	if !validGesture(cfg.RefClick) {
		cfg.RefClick = Default().RefClick
	}
	if cfg.GhwsRoot == "" {
		cfg.GhwsRoot = ghws.DefaultRoot()
	}
	if cfg.Agent == "" {
		cfg.Agent = "autonomy"
	}
	return nil
}

// applyRunnerDefaults defaults how dispatch runs on the hub: its
// slots, the busy window, the dirty-tree policy, the watch commands,
// the dispatch mode and the blocked-notify floor.
func applyRunnerDefaults(cfg *Config) {
	// The hub's slots: unset keeps Default's 2, and an explicit 0 means the
	// hub takes no dispatch (its agents all run on the workers).
	if cfg.MaxConcurrent < 0 {
		cfg.MaxConcurrent = 2
	}
	if cfg.BusyWindowSecs < 60 {
		cfg.BusyWindowSecs = 900
	}
	switch cfg.Dirty {
	case "stash", "stash-tracked":
	default:
		cfg.Dirty = "refuse"
	}
	if cfg.AgentWatchCmd == "" {
		cfg.AgentWatchCmd = defaultWatchCmd
	}
	if cfg.Runner != "local" {
		cfg.Runner = "herdr"
	}
	if cfg.HerdrWatchCmd == "" {
		cfg.HerdrWatchCmd = defaultHerdrWatchCmd
	}
	if cfg.DispatchMode != "tui" {
		cfg.DispatchMode = "run"
	}
	if cfg.BlockedNotifySecs < 0 {
		cfg.BlockedNotifySecs = 0
	}
}

// defaultDispatchTasks fills the [dispatch] task table's missing
// entries from the defaults, in place.
func defaultDispatchTasks(cfg *Config) {
	if cfg.Dispatch == nil {
		cfg.Dispatch = DefaultDispatch()
	} else {
		// A task table that sets only auto (e.g. [dispatch.review]
		// auto = true) keeps the default command.
		for k, v := range DefaultDispatch() {
			tc, ok := cfg.Dispatch[k]
			if !ok {
				cfg.Dispatch[k] = v
			} else if tc.Command == "" {
				tc.Command = v.Command
				cfg.Dispatch[k] = tc
			}
		}
	}
}

// fillFleet applies fleet defaults and validates the [fleet] table against
// the configured machines: durations must parse, order names must exist
// ("hub" or a [[machines]] name; "local" still names the hub), and no name may repeat.
func fillFleet(f *FleetConfig, machines []Machine) error {
	def := DefaultFleet()
	if f.Repo == "" {
		f.Repo = def.Repo
	}
	if f.Branch == "" {
		f.Branch = def.Branch
	}
	if f.Poll == "" {
		f.Poll = def.Poll
	}
	if f.MaxWait == "" {
		f.MaxWait = def.MaxWait
	}
	switch f.Drain {
	case "":
		f.Drain = def.Drain
	case FleetDrainAuto, FleetDrainAlways:
	default:
		return fmt.Errorf("fleet: drain = %q: want %q or %q", f.Drain, FleetDrainAuto, FleetDrainAlways)
	}
	switch f.Summary {
	case "":
		f.Summary = def.Summary
	case FleetSummaryAgent, FleetSummaryCommits:
	default:
		return fmt.Errorf("fleet: summary = %q: want %q or %q", f.Summary, FleetSummaryAgent, FleetSummaryCommits)
	}
	switch f.Ansible {
	case "":
		f.Ansible = def.Ansible
	case FleetAnsibleAuto, FleetAnsibleOff:
	default:
		return fmt.Errorf("fleet: ansible = %q: want %q or %q", f.Ansible, FleetAnsibleAuto, FleetAnsibleOff)
	}
	for _, d := range []struct{ name, val string }{
		{"poll", f.Poll},
		{"max_wait", f.MaxWait},
	} {
		v, err := time.ParseDuration(d.val)
		if err != nil || v <= 0 {
			return fmt.Errorf("fleet: %s = %q: invalid duration", d.name, d.val)
		}
	}
	if len(f.Order) == 0 {
		f.Order = defaultFleetOrder(machines)
		return nil
	}
	names := map[string]bool{HubMachine: true}
	for _, m := range machines {
		names[m.Name] = true
	}
	seen := map[string]bool{}
	for i, name := range f.Order {
		name = HubName(name)
		f.Order[i] = name
		if !names[name] {
			return fmt.Errorf("fleet: order entry %q is not a configured machine (or %q)", name, HubMachine)
		}
		if seen[name] {
			return fmt.Errorf("fleet: order entry %q appears twice", name)
		}
		seen[name] = true
	}
	return nil
}

// defaultFleetOrder rolls machines out in config order, hub last.
func defaultFleetOrder(machines []Machine) []string {
	out := make([]string, 0, len(machines)+1)
	for _, m := range machines {
		out = append(out, m.Name)
	}
	return append(out, HubMachine)
}

// validateDispatchFirst checks dispatch_first names machines that exist,
// each once, and reads the legacy "local" as the hub.
func validateDispatchFirst(first []string, machines []Machine) error {
	names := map[string]bool{HubMachine: true}
	for _, m := range machines {
		names[m.Name] = true
	}
	seen := map[string]bool{}
	for i, name := range first {
		name = HubName(name)
		first[i] = name
		if !names[name] {
			return fmt.Errorf("dispatch_first: %q is not a configured machine (or %q)", name, HubMachine)
		}
		if seen[name] {
			return fmt.Errorf("dispatch_first: %q appears twice", name)
		}
		seen[name] = true
	}
	return nil
}

// validateMachines checks [[machines]] entries before defaults are filled.
func validateMachines(ms []Machine) error {
	seen := map[string]bool{}
	for i := range ms {
		m := &ms[i]
		if m.Name == "" {
			return fmt.Errorf("machines[%d]: name is required", i)
		}
		if m.Name == HubMachine || m.Name == LegacyHubMachine {
			return fmt.Errorf("machines[%d]: name %q is reserved for the hub", i, m.Name)
		}
		if seen[m.Name] {
			return fmt.Errorf("machines[%d]: duplicate name %q", i, m.Name)
		}
		seen[m.Name] = true
		if m.RemoveUnmanaged && isLoopback(m.SSH) {
			return fmt.Errorf("machines[%d]: remove_unmanaged: ssh %q is this machine, and the hub keeps what it has", i, m.SSH)
		}
		switch m.Role {
		case "", RoleAgents, RoleServices:
		default:
			return fmt.Errorf("machines[%d]: role %q: want %q or %q", i, m.Role, RoleAgents, RoleServices)
		}
		if m.Role == RoleAgents && m.Agents != nil && !*m.Agents {
			return fmt.Errorf("machines[%d]: role = %q and agents = false disagree", i, m.Role)
		}
		if m.Services() && m.Enabled != nil && *m.Enabled {
			return fmt.Errorf("machines[%d]: enabled = true on a services box: it runs no agents, so it takes no dispatch", i)
		}
		for _, k := range m.Keep {
			if !validKeep(k) {
				return fmt.Errorf("machines[%d]: keep %q: want a workspace dir or workspace/repo under ghws_root", i, k)
			}
		}
	}
	return nil
}

// isLoopback reports whether an ssh target ([user@]host) names this
// machine by a loopback name.
func isLoopback(target string) bool {
	host := target
	if _, h, ok := strings.Cut(target, "@"); ok {
		host = h
	}
	switch strings.ToLower(strings.Trim(host, "[]")) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// validKeep reports whether k is "<workspace>" or "<workspace>/<repo>":
// one or two plain path components.
func validKeep(k string) bool {
	parts := strings.Split(k, "/")
	if len(parts) > 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || strings.ContainsAny(p, "\t\n") {
			return false
		}
	}
	return true
}

// normalizeLabelRules tidies a machine's labels and exclude_labels: names
// trimmed, empty ones dropped, repeats (ignoring case) kept once. A label
// in both lists is an error: the machine could never take an item with it,
// which is exclude_labels alone. where prefixes the error ("" for the hub).
func normalizeLabelRules(where string, labels, exclude *[]string) error {
	*labels = tidyLabels(*labels)
	*exclude = tidyLabels(*exclude)
	for _, l := range *labels {
		for _, x := range *exclude {
			if strings.EqualFold(l, x) {
				return fmt.Errorf("%slabel %q is in both labels and exclude_labels", where, l)
			}
		}
	}
	return nil
}

// tidyLabels trims each label, drops empty ones and keeps the first of
// labels that differ only in case. nil stays nil.
func tidyLabels(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, l := range in {
		l = strings.TrimSpace(l)
		k := strings.ToLower(l)
		if l == "" || seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, l)
	}
	return out
}

// Gestures are the modified clicks iTerm2 actually forwards to a
// mouse-reporting app (measured on iTerm2 3.7): ⌥-click is kept for text
// selection, ⌃-click and plain right-click open macOS/iTerm context menus.
// iTerm2 reports ⌘ as the meta bit.
var Gestures = []string{"cmd+right", "shift+click", "shift+right", "ctrl+right", "cmd+click"}

func validGesture(g string) bool {
	for _, v := range Gestures {
		if v == g {
			return true
		}
	}
	return false
}

// unknownKeys describes keys in the file that no setting reads, or "".
// TOML puts every key after a [table] header in that table, so a table
// placed above top-level settings quietly swallows them; the hint names
// that case when a stray key's last part is a top-level setting.
func unknownKeys(keys []toml.Key) string {
	if len(keys) == 0 {
		return ""
	}
	top := topLevelKeys()
	names := make([]string, 0, len(keys))
	swallowed := false
	for _, k := range keys {
		names = append(names, k.String())
		if len(k) > 1 && top[k[len(k)-1]] {
			swallowed = true
		}
	}
	msg := "config: unknown keys " + strings.Join(names, ", ")
	if len(keys) == 1 {
		msg = "config: unknown key " + names[0]
	}
	if swallowed {
		msg += " (a [table] header above top-level settings?)"
	}
	return msg
}

// topLevelKeys are the TOML names of Config's own fields.
func topLevelKeys() map[string]bool {
	t := reflect.TypeFor[Config]()
	out := make(map[string]bool, t.NumField())
	for i := range t.NumField() {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("toml"), ",")
		if name != "" && name != "-" {
			out[name] = true
		}
	}
	out["dispatch"] = true // decoded by hand (decodeDispatch)
	return out
}

// Overlay maps a stealth overlay's GitHub repo to the repo whose checkouts
// link it in ([[overlays]]).
type Overlay struct {
	// Repo is the overlay's own repo, "owner/name"
	// (jflowers/fullsend-ai-uf-agents).
	Repo string `toml:"repo"`
	// LinkedInto is the repo whose checkouts link the overlay in, where
	// its issues run (fullsend-ai/agents).
	LinkedInto string `toml:"linked_into"`
}

// OverlayHosts maps each overlay repo, lowercased, to the repo it's
// linked into.
func (c *Config) OverlayHosts() map[string]string {
	if len(c.Overlays) == 0 {
		return nil
	}
	out := make(map[string]string, len(c.Overlays))
	for _, o := range c.Overlays {
		out[strings.ToLower(o.Repo)] = o.LinkedInto
	}
	return out
}

// validateOverlays checks each [[overlays]] entry names two different
// "owner/name" repos and no overlay twice.
func validateOverlays(ovs []Overlay) error {
	seen := map[string]bool{}
	for i, o := range ovs {
		for _, r := range []struct{ key, val string }{{"repo", o.Repo}, {"linked_into", o.LinkedInto}} {
			owner, name, ok := strings.Cut(r.val, "/")
			if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
				return fmt.Errorf("overlays[%d] %s %q: want owner/name", i, r.key, r.val)
			}
		}
		if strings.EqualFold(o.Repo, o.LinkedInto) {
			return fmt.Errorf("overlays[%d]: repo and linked_into are both %q", i, o.Repo)
		}
		k := strings.ToLower(o.Repo)
		if seen[k] {
			return fmt.Errorf("overlays: %q listed twice", o.Repo)
		}
		seen[k] = true
	}
	return nil
}

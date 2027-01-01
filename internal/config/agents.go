package config

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// AgentClaude names Claude Code in [agents.<name>], in a task run by it
// ("issue@claude") and in [supervisor.kinds.<kind>] agent.
const AgentClaude = "claude"

// AgentOpencode names opencode in [supervisor.kinds.<kind>] agent — the
// harness a kind of supervisor run uses when the key is unset.
const AgentOpencode = "opencode"

// AgentTasks are the tasks a lean agent can take: each has its own prompt
// (internal/lean's prompts/). review is not one: a lean review would post
// a verdict nobody judged.
var AgentTasks = []string{"issue", "feedback", "ci", "rebase"}

// DefaultAgentTasks is what an agent takes when [agents.<name>] lists no
// tasks.
var DefaultAgentTasks = []string{"issue"}

// DefaultPermissionMode is the permission mode a lean agent runs under
// when [agents.<name>] names none.
const DefaultPermissionMode = "auto"

// PermissionModeBypass is the permission mode that turns Claude Code's
// permission checks off: the agent can run any command and write any
// file the hub's (or worker's) user can.
const PermissionModeBypass = "bypassPermissions"

// AgentConfig is one [agents.<name>] table: a coding agent other than
// opencode that takes a short prompt instead of a uf command
// (dispatch/lean.go). It runs on the machines the Machines field names, started by
// hand.
type AgentConfig struct {
	// Model is the model the agent runs, as its CLI takes it. Required:
	// these prompts rely on a frontier model, so it is never left to
	// the CLI's own default.
	Model string `toml:"model"`
	// Orgs and Repos are where the agent may run. Both empty is nowhere
	// (unlike a task's): the code there goes to the agent's vendor.
	Orgs  []string `toml:"orgs"`
	Repos []string `toml:"repos"`
	// ExcludeRepos are owner/name repos it never runs in, whatever Orgs
	// and Repos say.
	ExcludeRepos []string `toml:"exclude_repos"`
	// PermissionMode is the CLI's permission mode: "auto" (default) or
	// "bypassPermissions". Nobody answers a prompt either way.
	PermissionMode string `toml:"permission_mode"`
	// AllowUnverified lets the Claude supervisor run against a claude
	// binary with no Anthropic code signature (macOS) and no checksum
	// beside it
	// (supervisor-claude-backend-FR-002). The binary gate refuses it
	// otherwise; set, the run proceeds with the version recorded in the
	// run log for audit — the one deliberate unverified exec the hub
	// allows.
	AllowUnverified bool `toml:"allow_unverified"`
	// Machines are the dispatch machines the agent may run on: "hub" or
	// a [[machines]] name. Empty is the hub only. Each needs the CLI
	// installed and logged in.
	Machines []string `toml:"machines"`
	// Tasks are the tasks the agent may take, by base name ("issue",
	// "feedback", "ci", "rebase"). Empty is DefaultAgentTasks.
	Tasks []string `toml:"tasks"`
}

// Takes reports whether the agent may take task, a base task name.
func (a AgentConfig) Takes(task string) bool {
	tasks := a.Tasks
	if len(tasks) == 0 {
		tasks = DefaultAgentTasks
	}
	return slices.Contains(tasks, task)
}

// RunsOn reports whether the agent may run on the machine named name
// (HubMachine for the hub).
func (a AgentConfig) RunsOn(name string) bool {
	if len(a.Machines) == 0 {
		return name == HubMachine
	}
	return slices.Contains(a.Machines, name)
}

// Covers reports whether the agent may run in repo ("owner/name").
func (a AgentConfig) Covers(repo string) bool {
	if len(a.Orgs) == 0 && len(a.Repos) == 0 {
		return false
	}
	return TaskConfig{Orgs: a.Orgs, Repos: a.Repos, ExcludeRepos: a.ExcludeRepos}.Covers(repo)
}

// modelSegment is the one shape a model name's "/"-separated segment may
// have: a letter or digit, then letters, digits, dots, hyphens or
// underscores, at most 64 characters in all.
var modelSegment = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// modelShapeHint is the shape the errors for [agents.<name>],
// [supervisor.kinds.<kind>] and [supervisor.council.reviewers] models name,
// so the three can't drift.
const modelShapeHint = `"provider/model" or "model": segments of letters, digits, dots, hyphens or underscores starting with a letter or digit, separated by "/", at most 128 characters in all`

// validModel reports whether m is a model name a harness can take safely:
// "/"-separated segments each matching modelSegment, none empty, at most
// 128 characters in all — so no space, "..", shell or URL metacharacter can
// pass. A gateway's names have more than one "/"
// ("gateway/team/maker/model"), so the count isn't limited (#1179). It is
// the one model-shape check in
// internal/config: [agents.<name>] models (checkAgents),
// [supervisor.kinds.<kind>] models (checkSupervisorKinds) and
// [supervisor.council.reviewers] models (councilReviewers) all run
// through it, and the council's vendor-diversity check runs the
// supervisor model through it (CouncilConfig.VendorDiverse) so a
// malformed model fails that check rather than yielding a partial
// vendor; no second copy may grow beside the supervisor tables
// (supervisor-claude-backend-FR-001, supervisor-council-FR-008).
func validModel(m string) bool {
	if len(m) == 0 || len(m) > 128 {
		return false
	}
	for s := range strings.SplitSeq(m, "/") {
		if !modelSegment.MatchString(s) {
			return false
		}
	}
	return true
}

// checkAgents fills the defaults of the [agents.<name>] tables and refuses
// ones that can't work, naming the entry. machines are the [[machines]]
// entries its machines may name.
func checkAgents(agents map[string]AgentConfig, machines []Machine) error {
	for name, a := range agents {
		if name != AgentClaude {
			return fmt.Errorf("[agents.%s]: unknown agent, want %s", name, AgentClaude)
		}
		if strings.TrimSpace(a.Model) == "" {
			return fmt.Errorf("[agents.%s]: model is empty", name)
		}
		if !validModel(a.Model) {
			return fmt.Errorf("[agents.%s]: model %q: %s", name, a.Model, modelShapeHint)
		}
		if a.PermissionMode == "" {
			a.PermissionMode = DefaultPermissionMode
		}
		if modes := []string{DefaultPermissionMode, PermissionModeBypass}; !slices.Contains(modes, a.PermissionMode) {
			return fmt.Errorf("[agents.%s]: permission_mode %q: want %s", name, a.PermissionMode, strings.Join(modes, " or "))
		}
		// Fresh slices, so the caller's tables are never written through.
		a.Machines = slices.Clone(a.Machines)
		for i, m := range a.Machines {
			if err := agentMachine(HubName(m), machines); err != nil {
				return fmt.Errorf("[agents.%s]: machines: %w", name, err)
			}
			a.Machines[i] = HubName(m)
		}
		if len(a.Tasks) == 0 {
			a.Tasks = slices.Clone(DefaultAgentTasks)
		} else {
			a.Tasks = slices.Clone(a.Tasks)
		}
		for _, t := range a.Tasks {
			if !slices.Contains(AgentTasks, t) {
				return fmt.Errorf("[agents.%s]: tasks: %q: want any of %s", name, t, strings.Join(AgentTasks, ", "))
			}
		}
		agents[name] = a
	}
	return nil
}

// agentMachine refuses a name in an agent's machines that isn't a machine
// that runs agents.
func agentMachine(name string, machines []Machine) error {
	if name == HubMachine {
		return nil
	}
	for _, m := range machines {
		if m.Name != name {
			continue
		}
		if !m.RunsAgents() {
			return fmt.Errorf("%q is a services machine, which runs no agents", name)
		}
		return nil
	}
	return fmt.Errorf("%q is not a configured machine (or %q)", name, HubMachine)
}

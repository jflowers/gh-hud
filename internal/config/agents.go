package config

import (
	"fmt"
	"slices"
	"strings"
)

// AgentClaude names Claude Code in [agents.<name>] and in a task run by it
// ("issue@claude").
const AgentClaude = "claude"

// DefaultPermissionMode is the permission mode a lean agent runs under
// when [agents.<name>] names none.
const DefaultPermissionMode = "auto"

// AgentConfig is one [agents.<name>] table: a coding agent other than
// opencode that takes a short prompt instead of a uf command
// (dispatch/lean.go). It runs on the hub, started by hand.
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
}

// Covers reports whether the agent may run in repo ("owner/name").
func (a AgentConfig) Covers(repo string) bool {
	if len(a.Orgs) == 0 && len(a.Repos) == 0 {
		return false
	}
	return TaskConfig{Orgs: a.Orgs, Repos: a.Repos, ExcludeRepos: a.ExcludeRepos}.Covers(repo)
}

// checkAgents fills the defaults of the [agents.<name>] tables and refuses
// ones that can't work, naming the entry.
func checkAgents(agents map[string]AgentConfig) error {
	for name, a := range agents {
		if name != AgentClaude {
			return fmt.Errorf("[agents.%s]: unknown agent, want %s", name, AgentClaude)
		}
		if strings.TrimSpace(a.Model) == "" {
			return fmt.Errorf("[agents.%s]: model is empty", name)
		}
		if a.PermissionMode == "" {
			a.PermissionMode = DefaultPermissionMode
		}
		if modes := []string{"auto", "bypassPermissions"}; !slices.Contains(modes, a.PermissionMode) {
			return fmt.Errorf("[agents.%s]: permission_mode %q: want %s", name, a.PermissionMode, strings.Join(modes, " or "))
		}
		agents[name] = a
	}
	return nil
}

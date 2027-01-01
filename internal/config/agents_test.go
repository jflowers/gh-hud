package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func loadAgents(t *testing.T, body string) (*Config, error) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return Load(p)
}

func TestAgents_Defaults(t *testing.T) {
	cfg, err := loadAgents(t, "[agents.claude]\nmodel = \"opus\"\nrepos = [\"acme/r\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Agents["claude"].PermissionMode; got != "auto" {
		t.Errorf("permission_mode = %q, want auto", got)
	}
	if got := cfg.Agents["claude"].Tasks; !slices.Equal(got, []string{"issue"}) {
		t.Errorf("tasks = %q, want [issue]", got)
	}
	if cfg.Agents["claude"].AllowUnverified {
		t.Error("allow_unverified defaults on, want off")
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", cfg.Warnings)
	}
}

// [agents.claude] allow_unverified is the one deliberate unverified exec
// the hub allows (supervisor-claude-backend-FR-002): off unless set.
func TestAgents_AllowUnverified(t *testing.T) {
	cfg, err := loadAgents(t, "[agents.claude]\nmodel = \"opus\"\nrepos = [\"acme/r\"]\nallow_unverified = true\n")
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Agents["claude"].AllowUnverified {
		t.Error("allow_unverified = false, want true")
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", cfg.Warnings)
	}
}

func TestAgents_Tasks(t *testing.T) {
	cfg, err := loadAgents(t, "[agents.claude]\nmodel = \"opus\"\nrepos = [\"acme/r\"]\ntasks = [\"issue\", \"feedback\", \"ci\", \"rebase\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Agents["claude"].Tasks; !slices.Equal(got, []string{"issue", "feedback", "ci", "rebase"}) {
		t.Errorf("tasks = %q, want all four", got)
	}
}

func TestAgentConfig_Takes(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    AgentConfig
		task string
		want bool
	}{
		{"none listed takes issues", AgentConfig{}, "issue", true},
		{"none listed takes no PR task", AgentConfig{}, "feedback", false},
		{"listed", AgentConfig{Tasks: []string{"issue", "ci"}}, "ci", true},
		{"not listed", AgentConfig{Tasks: []string{"issue", "ci"}}, "rebase", false},
		{"a list without issue", AgentConfig{Tasks: []string{"ci"}}, "issue", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.a.Takes(tc.task); got != tc.want {
				t.Errorf("Takes(%q) = %v, want %v", tc.task, got, tc.want)
			}
		})
	}
}

// checkAgents fills defaults into its own copies: a table it was handed
// keeps the slices it had.
func TestCheckAgents_LeavesInputAlone(t *testing.T) {
	machines := []string{LegacyHubMachine}
	in := map[string]AgentConfig{AgentClaude: {Model: "opus", Repos: []string{"acme/r"}, Machines: machines}}
	orig := in[AgentClaude]
	if err := checkAgents(in, nil); err != nil {
		t.Fatal(err)
	}
	if machines[0] != LegacyHubMachine {
		t.Errorf("caller's machines = %q, want it untouched", machines)
	}
	if orig.Tasks != nil {
		t.Errorf("caller's tasks = %q, want nil", orig.Tasks)
	}
}

func TestAgents_Refused(t *testing.T) {
	for body, want := range map[string]string{
		"[agents.claude]\nrepos = [\"acme/r\"]\n":                                                                   "model is empty",
		"[agents.other]\nmodel = \"x\"\n":                                                                           "unknown agent",
		"[agents.claude]\nmodel = \"m/../../etc\"\nrepos = [\"acme/r\"]\n":                                          `[agents.claude]: model "m/../../etc"`,
		"[agents.claude]\nmodel = \"x\"\npermission_mode = \"no\"\n":                                                "permission_mode",
		"[agents.claude]\nmodel = \"x\"\nmachines = [\"nope\"]\n":                                                   "not a configured machine",
		"[agents.claude]\nmodel = \"x\"\nmachines = [\"box\"]\n[[machines]]\nname = \"box\"\nrole = \"services\"\n": "services machine",
		"[agents.claude]\nmodel = \"x\"\ntasks = [\"review\"]\n":                                                    `[agents.claude]: tasks: "review"`,
		"[agents.claude]\nmodel = \"x\"\ntasks = [\"issue\", \"nope\"]\n":                                           `[agents.claude]: tasks: "nope"`,
	} {
		if _, err := loadAgents(t, body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Load(%q) = %v, want an error with %q", body, err, want)
		}
	}
}

// validModel is the one shape check every model the config names runs
// through, [agents.<name>] and [supervisor.kinds.<kind>] alike
// (supervisor-claude-backend-FR-001): "/"-separated segments, as many as a
// gateway's names need (#1179),
// segments starting with a letter or digit, no empty segment, and bounds
// of 64 characters a segment, 128 in all.
func TestValidModel(t *testing.T) {
	for _, ok := range []string{
		"opus",
		"anthropic/claude-opus-4",
		"zai-org/glm-5.3",
		"Model.8b_-x/y",
		"provider/model/extra",
		"gateway/team/maker/Model-816B-A42B",
		strings.Repeat("a", 64),
		strings.Repeat("a", 64) + "/" + strings.Repeat("b", 63), // 128 characters in all
	} {
		if !validModel(ok) {
			t.Errorf("validModel(%q) = false, want true", ok)
		}
	}
	for _, bad := range []string{
		"",
		"/",
		"anthropic/",
		"/opus",
		"anthropic//opus",
		"gateway/team//model",
		"gateway/team/maker/",
		"gateway/team/../model",
		"gateway/team/ma ker/model",
		"m/../../etc", // FR-001's traversal payload; "." can't start a segment either
		"-hyphen/start",
		".dot/start",
		"_under/start",
		"sp ace/x",
		"semi;colon",
		"pipe|x",
		"$(sub)",
		"new\nline",
		strings.Repeat("a", 65),
		strings.Repeat("a", 64) + "/" + strings.Repeat("b", 64), // 129 characters in all
	} {
		if validModel(bad) {
			t.Errorf("validModel(%q) = true, want false", bad)
		}
	}
}

func TestAgentConfig_Covers(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    AgentConfig
		want bool
	}{
		{"nothing listed is nowhere", AgentConfig{}, false},
		{"only an exclude is nowhere", AgentConfig{ExcludeRepos: []string{"acme/x"}}, false},
		{"repo", AgentConfig{Repos: []string{"acme/r"}}, true},
		{"org", AgentConfig{Orgs: []string{"acme"}}, true},
		{"excluded", AgentConfig{Orgs: []string{"acme"}, ExcludeRepos: []string{"acme/r"}}, false},
	} {
		if got := tc.a.Covers("acme/r"); got != tc.want {
			t.Errorf("%s: Covers = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAgents_Machines(t *testing.T) {
	cfg, err := loadAgents(t, "[agents.claude]\nmodel = \"opus\"\nrepos = [\"acme/r\"]\nmachines = [\"mini2\", \"local\"]\n[[machines]]\nname = \"mini2\"\n")
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Agents["claude"]
	for name, want := range map[string]bool{"mini2": true, HubMachine: true, "lap2": false} {
		if got := a.RunsOn(name); got != want {
			t.Errorf("RunsOn(%q) = %v, want %v", name, got, want)
		}
	}
	// The stored slice is canonicalized in place too, not just the
	// predicate: "local" became HubMachine in cfg.Agents["claude"].Machines.
	if len(a.Machines) != 2 || a.Machines[0] != "mini2" || a.Machines[1] != HubMachine {
		t.Errorf("Machines = %q, want [%q %q]", a.Machines, "mini2", HubMachine)
	}
}

func TestAgentConfig_RunsOnHubByDefault(t *testing.T) {
	a := AgentConfig{}
	if !a.RunsOn(HubMachine) || a.RunsOn("mini2") {
		t.Errorf("no machines: RunsOn(hub) = %v, RunsOn(mini2) = %v; want the hub only", a.RunsOn(HubMachine), a.RunsOn("mini2"))
	}
}

func TestAgents_BypassPermissions(t *testing.T) {
	cfg, err := loadAgents(t, "[agents.claude]\nmodel = \"opus\"\nrepos = [\"acme/r\"]\npermission_mode = \"bypassPermissions\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Agents["claude"].PermissionMode; got != PermissionModeBypass {
		t.Errorf("permission_mode = %q, want %s", got, PermissionModeBypass)
	}
}

package config

import (
	"os"
	"path/filepath"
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
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", cfg.Warnings)
	}
}

func TestAgents_Refused(t *testing.T) {
	for body, want := range map[string]string{
		"[agents.claude]\nrepos = [\"acme/r\"]\n":                                                                   "model is empty",
		"[agents.other]\nmodel = \"x\"\n":                                                                           "unknown agent",
		"[agents.claude]\nmodel = \"x\"\npermission_mode = \"no\"\n":                                                "permission_mode",
		"[agents.claude]\nmodel = \"x\"\nmachines = [\"nope\"]\n":                                                   "not a configured machine",
		"[agents.claude]\nmodel = \"x\"\nmachines = [\"box\"]\n[[machines]]\nname = \"box\"\nrole = \"services\"\n": "services machine",
	} {
		if _, err := loadAgents(t, body); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Load(%q) = %v, want an error with %q", body, err, want)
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

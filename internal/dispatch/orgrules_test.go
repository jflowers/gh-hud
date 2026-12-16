package dispatch

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/model"
)

func TestWantsOrgRules(t *testing.T) {
	for repo, want := range map[string]bool{
		"unbound-force/website": true,
		"zero-dot-force/x":      true,
		"jflowers/gh-hud":       false,
		"fullsend-ai/fullsend":  false,
	} {
		if got := wantsOrgRules(model.Item{Repo: repo}); got != want {
			t.Errorf("wantsOrgRules(%s) = %v, want %v", repo, got, want)
		}
	}
}

// TestOrgRulesSay: the rule names what an agent must keep out and the
// website trackers it must not file.
func TestOrgRulesSay(t *testing.T) {
	md := string(orgRulesMD)
	for _, want := range []string{"unbound-force", "zero-dot-force", "Dewey learnings", "commit messages", "unbound-force/website", "Cross-Repo Documentation", "gh[-_ ]?hud"} {
		if !strings.Contains(md, want) {
			t.Errorf("org-names rule doesn't say %q", want)
		}
	}
	if strings.Contains(md, "\n"+orgRulesEOF+"\n") {
		t.Fatal("the rule holds its own heredoc delimiter")
	}
}

// TestPrepareOrgRulesWritesFile: the script writes the rule under $HOME,
// and again only when it changed.
func TestPrepareOrgRulesWritesFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	d := newTestDispatcher(t, "refuse")
	m := d.localMachine()
	if err := prepareOrgRules(context.Background(), m); err != nil {
		t.Fatalf("prepareOrgRules: %v", err)
	}
	path := filepath.Join(home, filepath.FromSlash(orgRulesRel))
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(orgRulesMD) {
		t.Fatalf("rule file = %q, %v; want the embedded rule", got, err)
	}
	if err := os.WriteFile(path, []byte("stale\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := prepareOrgRules(context.Background(), m); err != nil {
		t.Fatalf("prepareOrgRules again: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(orgRulesMD) {
		t.Fatalf("stale rule not replaced: %q", got)
	}
	left, _ := filepath.Glob(path + ".*")
	if len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

// TestPaneSetupOrgRules: a pane for a guarded repo exports opencode
// config whose instructions name the rule file under $HOME; another
// pane doesn't.
func TestPaneSetupOrgRules(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	line := strings.Replace(paneSetup(false, true), "echo ghhud-$RANDOM-ready", `printf %s "$OPENCODE_CONFIG_CONTENT"`, 1)
	out, err := exec.Command("sh", "-c", line).Output()
	if err != nil {
		t.Fatalf("pane setup: %v", err)
	}
	var cfg struct {
		Instructions []string `json:"instructions"`
	}
	if err := json.Unmarshal(out, &cfg); err != nil {
		t.Fatalf("OPENCODE_CONFIG_CONTENT = %q: %v", out, err)
	}
	if want := filepath.Join(home, filepath.FromSlash(orgRulesRel)); len(cfg.Instructions) != 1 || cfg.Instructions[0] != want {
		t.Fatalf("instructions = %q, want [%s]", cfg.Instructions, want)
	}
	if strings.Contains(paneSetup(false, false), "OPENCODE_CONFIG_CONTENT") || strings.Contains(paneSetup(true, false), "OPENCODE_CONFIG_CONTENT") {
		t.Fatal("a pane without rules sets OPENCODE_CONFIG_CONTENT")
	}
	if !strings.Contains(paneSetup(true, true), orgRulesExport) {
		t.Fatal("a bot pane with rules drops the export")
	}
}

func TestOrgRulesEnv(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	env, err := orgRulesEnv()
	if err != nil {
		t.Fatal(err)
	}
	val, ok := strings.CutPrefix(env, "OPENCODE_CONFIG_CONTENT=")
	if !ok {
		t.Fatalf("env = %q", env)
	}
	var cfg struct {
		Instructions []string `json:"instructions"`
	}
	if err := json.Unmarshal([]byte(val), &cfg); err != nil || len(cfg.Instructions) != 1 || cfg.Instructions[0] != filepath.Join(home, filepath.FromSlash(orgRulesRel)) {
		t.Fatalf("env = %q (%v)", env, err)
	}
}

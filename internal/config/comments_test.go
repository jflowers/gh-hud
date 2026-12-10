package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fullsendTOML is the README's fullsend-ai set.
const fullsendTOML = `
[comments.fs-review]
comment = "/fs-review"
on = "pr"
orgs = ["fullsend-ai"]
suggest = "review_waiting"

[comments.fs-fix]
comment = "/fs-fix"
on = "pr"
orgs = ["fullsend-ai"]
suggest = "fix_waiting"

[comments.fs-fix-stop]
comment = "/fs-fix-stop"
on = "pr"
orgs = ["fullsend-ai"]
suggest = "fix_loop_live"

[comments.fs-triage]
comment = "/fs-triage"
on = "both"
orgs = ["fullsend-ai"]
suggest = "triage_waiting"

[comments.fs-code]
comment = "/fs-code"
on = "issue"
orgs = ["fullsend-ai"]
suggest = "code_waiting"

[comments.fs-retro]
comment = "/fs-retro"
on = "both"
orgs = ["fullsend-ai"]

[comments.fs-prioritize]
comment = "/fs-prioritize"
on = "issue"
orgs = ["fullsend-ai"]

[comments.ok-to-test]
comment = "/ok-to-test {head}"
on = "pr"
repos = ["fullsend-ai/fullsend", "fullsend-ai/agents"]
suggest = "e2e_waiting"
checks = ["behaviour", "playback", "functional-tests-complete"]
confirm = "You are saying you reviewed {head_short}: e2e runs on it with the repo's secrets."

[comments.ok-to-test-live]
comment = "/ok-to-test {head} live"
on = "pr"
repos = ["fullsend-ai/fullsend", "fullsend-ai/agents"]
confirm = "You are saying you reviewed {head_short}: e2e, and the live suites, run on it with the repo's secrets."
`

func loadTOML(t *testing.T, body string) *Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestCommentsFullsendSet(t *testing.T) {
	cfg := loadTOML(t, fullsendTOML)
	if len(cfg.Comments) != 9 {
		t.Errorf("%d commands, want 9", len(cfg.Comments))
	}
	for _, w := range cfg.Warnings {
		if strings.Contains(w, "comments") {
			t.Errorf("warning: %s", w)
		}
	}
	ok := cfg.Comments["ok-to-test"]
	if !ok.UsesHead() || !ok.Covers("Fullsend-AI/agents") || ok.Covers("fullsend-ai/org") || !ok.Fits(true) || ok.Fits(false) {
		t.Errorf("ok-to-test = %+v", ok)
	}
	if tr := cfg.Comments["fs-triage"]; !tr.Fits(true) || !tr.Fits(false) {
		t.Error("fs-triage should fit both")
	}
}

// A command that can't work is left out with a warning naming it; the
// rest of the config loads.
func TestCommentsBad(t *testing.T) {
	cases := map[string]string{
		`comment = ""`:                                                "comment is empty",
		`comment = "fs-review"`:                                       "isn't a slash command",
		"comment = \"/x\"\non = \"prs\"":                              `on is "prs"`,
		"comment = \"/x {sha}\"\non = \"pr\"":                         "unknown {sha}",
		"comment = \"/x\"\non = \"pr\"\nconfirm = \"{nope}\"":         "confirm: unknown {nope}",
		"comment = \"/x {head}\"\non = \"both\"":                      "{head} needs on",
		"comment = \"/x\"\non = \"pr\"\nsuggest = \"whenever\"":       `no rule "whenever"`,
		"comment = \"/x\"\non = \"issue\"\nsuggest = \"fix_waiting\"": "reads a pr",
		"comment = \"/x\"\non = \"pr\"\nsuggest = \"e2e_waiting\"":    "needs checks",
	}
	for body, want := range cases {
		cfg := loadTOML(t, "[comments.bad]\norgs = [\"o\"]\n"+body+"\n\n[comments.good]\ncomment = \"/y\"\non = \"pr\"\norgs = [\"o\"]\n")
		if _, ok := cfg.Comments["bad"]; ok {
			t.Errorf("%q: kept", body)
		}
		if _, ok := cfg.Comments["good"]; !ok {
			t.Errorf("%q: dropped the good one too", body)
		}
		if w := strings.Join(cfg.Warnings, "\n"); !strings.Contains(w, "[comments.bad] is left out") || !strings.Contains(w, want) {
			t.Errorf("%q: warnings %q, want %q", body, w, want)
		}
	}
}

// With neither orgs nor repos a command applies nowhere, and says so.
func TestCommentsNowhere(t *testing.T) {
	cfg := loadTOML(t, "[comments.x]\ncomment = \"/x\"\non = \"pr\"\n")
	if cfg.Comments["x"].Covers("acme/app") {
		t.Error("covers a repo with no orgs or repos")
	}
	if w := strings.Join(cfg.Warnings, "\n"); !strings.Contains(w, "[comments.x] applies nowhere") {
		t.Errorf("warnings %q", w)
	}
}

// [epics] runner picks fullsend by org, any case; anything else is the
// agent, and a value that isn't a runner is a warning.
func TestEpicsRunner(t *testing.T) {
	cfg := loadTOML(t, "[epics]\nrunner = { \"fullsend-ai\" = \"fullsend\", \"acme\" = \"robots\" }\n")
	for repo, want := range map[string]string{
		"fullsend-ai/agents": RunnerFullsend,
		"Fullsend-AI/x":      RunnerFullsend,
		"acme/app":           RunnerAgent,
		"jflowers/gh-hud":    RunnerAgent,
	} {
		if got := cfg.Epics.PieceRunner(repo); got != want {
			t.Errorf("PieceRunner(%s) = %q, want %q", repo, got, want)
		}
	}
	if w := strings.Join(cfg.Warnings, "\n"); !strings.Contains(w, `[epics] runner for "acme" is "robots"`) {
		t.Errorf("warnings %q", w)
	}
}

package config

import (
	"strings"
	"testing"
)

const claudeAgent = `[agents.claude]
model = "opus"
orgs = ["jflowers"]
tasks = ["issue", "ci"]
`

// [epics] pipeline picks a pipeline by org, any case; runner is shorthand
// for one whose issue step is the runner; an org in neither gets the
// default, every step on "agent".
func TestPipelineFor(t *testing.T) {
	cfg := loadTOML(t, claudeAgent+`
[pipelines.lean-build]
issue = "claude"
ci = "claude"

[epics]
pipeline = { "jflowers" = "lean-build", "ghost" = "nope" }
runner = { "fullsend-ai" = "fullsend", "acme" = "claude" }
`)
	for _, tc := range []struct {
		repo, name string
		issue, ci  string
		ok         bool
	}{
		{"JFlowers/gh-hud", "lean-build", "claude", "claude", true},
		{"fullsend-ai/x", "runner:fullsend", RunnerFullsend, RunnerAgent, true},
		{"acme/app", "runner:claude", "claude", RunnerAgent, true},
		{"other/app", DefaultPipeline, RunnerAgent, RunnerAgent, true},
		{"ghost/app", "nope", RunnerAgent, RunnerAgent, false},
	} {
		name, p, ok := cfg.Epics.PipelineFor(tc.repo)
		if name != tc.name || ok != tc.ok || PipelineRunner(p, StepIssue) != tc.issue || PipelineRunner(p, StepCI) != tc.ci {
			t.Errorf("PipelineFor(%s) = %q %v issue=%q ci=%q, want %q %v %q %q", tc.repo, name, ok, PipelineRunner(p, StepIssue), PipelineRunner(p, StepCI), tc.name, tc.ok, tc.issue, tc.ci)
		}
	}
	if got := cfg.Epics.PieceRunner("acme/app"); got != "claude" {
		t.Errorf("PieceRunner = %q, want the agent", got)
	}
	if w := strings.Join(cfg.Warnings, "\n"); !strings.Contains(w, `[epics] pipeline for "ghost" is "nope", which no [pipelines.nope] defines`) {
		t.Errorf("warnings %q", w)
	}
}

// Each kind of pipeline that can't work is a warning naming it, and the
// config still loads.
func TestPipelineWarnings(t *testing.T) {
	cfg := loadTOML(t, claudeAgent+`
[pipelines.bad]
review = "claude"
ci = "fullsend"
rebase = "claude"
deploy = "agent"
feedback = "robots"

[pipelines.fs]
issue = "fullsend"
ci = "claude"

[epics]
pipeline = { "jflowers" = "bad" }
runner = { "jflowers" = "claude" }
`)
	w := strings.Join(cfg.Warnings, "\n")
	for _, want := range []string{
		`[pipelines.bad] review = "claude": review always runs on "agent"`,
		`[pipelines.bad] ci = "fullsend": fullsend runs only the issue step`,
		`[pipelines.bad] rebase = "claude", but [agents.claude] doesn't take rebase`,
		`[pipelines.bad] has unknown step "deploy"`,
		`[pipelines.bad] feedback = "robots": not a runner`,
		`[pipelines.fs] ci = "claude" is ignored: a fullsend PR is fullsend's`,
		`[epics] names "jflowers" in both runner and pipeline; pipeline wins`,
	} {
		if !strings.Contains(w, want) {
			t.Errorf("warnings lack %q:\n%s", want, w)
		}
	}
	if name, _, _ := cfg.Epics.PipelineFor("jflowers/x"); name != "bad" {
		t.Errorf("PipelineFor = %q, want the pipeline over the runner", name)
	}
}

// An [epics.labels] entry naming a pipeline no [pipelines.<name>] defines
// warns like [epics] pipeline does, and labels differing only in case warn
// too; the entries stay as written and the config still loads.
func TestEpicLabels_WarnsMissingPipeline(t *testing.T) {
	cfg := loadTOML(t, claudeAgent+`
[pipelines.lean-build]
issue = "claude"
ci = "claude"

[epics.labels]
lean = "lean-build"
ghost = "nope"
Lean = "lean-build"
`)
	w := strings.Join(cfg.Warnings, "\n")
	for _, want := range []string{
		`[epics.labels] "ghost" maps to "nope", which no [pipelines.nope] defines`,
		`[epics.labels] "Lean" and "lean" differ only in case; matching ignores case`,
	} {
		if !strings.Contains(w, want) {
			t.Errorf("warnings lack %q:\n%s", want, w)
		}
	}
	if n := strings.Count(w, "[epics.labels]"); n != 2 {
		t.Errorf("%d [epics.labels] warnings, want exactly the two above:\n%s", n, w)
	}
	if got := cfg.Epics.Labels["lean"]; got != "lean-build" {
		t.Errorf(`Epics.Labels["lean"] = %q, want "lean-build"`, got)
	}
}

// A runner naming an agent that doesn't take issue is a warning.
func TestRunnerAgentWithoutIssue(t *testing.T) {
	cfg := loadTOML(t, `[agents.claude]
model = "opus"
orgs = ["acme"]
tasks = ["ci"]

[epics]
runner = { "acme" = "claude" }
`)
	if w := strings.Join(cfg.Warnings, "\n"); !strings.Contains(w, `[epics] runner for "acme" is "claude", but [agents.claude] doesn't take issue`) {
		t.Errorf("warnings %q", w)
	}
}

// An [epics] runner that isn't a runner is dropped with a warning, so
// the org keeps the default runner.
func TestRunnerNotARunner(t *testing.T) {
	cfg := loadTOML(t, claudeAgent+`
[epics]
runner = { "ghost" = "robots" }
`)
	w := strings.Join(cfg.Warnings, "\n")
	if !strings.Contains(w, `[epics] runner for "ghost" is "robots"; use "agent", "fullsend" or an [agents.<name>] name`) {
		t.Errorf("warnings %q", w)
	}
	if got := cfg.Epics.PieceRunner("ghost/x"); got != RunnerAgent {
		t.Errorf("PieceRunner = %q, want the default %q after the drop", got, RunnerAgent)
	}
}

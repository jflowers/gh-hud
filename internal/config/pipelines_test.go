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

// With no epic labels, [epics] pipeline picks a pipeline by org, any
// case; runner is shorthand for one whose issue step is the runner; an
// org in neither gets the default, every step on "agent". The reason
// names the org as configured, or "default".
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
		repo, name, reason string
		issue, ci          string
		ok                 bool
	}{
		{"JFlowers/gh-hud", "lean-build", "org:jflowers → lean-build", "claude", "claude", true},
		{"fullsend-ai/x", "runner:fullsend", "org:fullsend-ai → runner:fullsend", RunnerFullsend, RunnerAgent, true},
		{"acme/app", "runner:claude", "org:acme → runner:claude", "claude", RunnerAgent, true},
		{"other/app", DefaultPipeline, "default", RunnerAgent, RunnerAgent, true},
		{"ghost/app", "nope", `[epics] pipeline names "nope", which no [pipelines.nope] defines`, RunnerAgent, RunnerAgent, false},
	} {
		name, p, reason, ok := cfg.Epics.PipelineFor(nil, tc.repo)
		if name != tc.name || reason != tc.reason || ok != tc.ok || PipelineRunner(p, StepIssue) != tc.issue || PipelineRunner(p, StepCI) != tc.ci {
			t.Errorf("PipelineFor(nil, %s) = %q %v %q issue=%q ci=%q, want %q %v %q %q %q", tc.repo, name, ok, reason, PipelineRunner(p, StepIssue), PipelineRunner(p, StepCI), tc.name, tc.ok, tc.reason, tc.issue, tc.ci)
		}
	}
	if got := cfg.Epics.PieceRunner("acme/app"); got != "claude" {
		t.Errorf("PieceRunner = %q, want the agent", got)
	}
	if w := strings.Join(cfg.Warnings, "\n"); !strings.Contains(w, `[epics] pipeline for "ghost" is "nope", which no [pipelines.nope] defines`) {
		t.Errorf("warnings %q", w)
	}
}

// [epics.labels] picks the pipeline before [epics] pipeline does: one
// mapped label wins over the org's pipeline, two labels naming one
// pipeline are one choice, and a label no [epics.labels] entry names
// never routes — the org, then the default, picks. A label naming a
// pipeline no [pipelines.<name>] defines, or two naming different ones,
// pick nothing: ok is false, the reason says why, and no fallback runs.
func TestPipelineFor_LabelPrecedence(t *testing.T) {
	cfg := loadTOML(t, claudeAgent+`
[pipelines.lean-build]
issue = "claude"
ci = "claude"

[pipelines.agent-build]
issue = "agent"
ci = "agent"

[pipelines.agent-heavy]
issue = "agent"
ci = "agent"

[epics]
pipeline = { "jflowers" = "agent-heavy" }

[epics.labels]
lean = "lean-build"
also-lean = "lean-build"
full = "agent-build"
ghost = "nope"
" lean-two " = "agent-build"
`)
	for _, tc := range []struct {
		labels     []string
		repo, name string
		issue, ci  string
		reason     string
		ok         bool
	}{
		{[]string{"lean"}, "jflowers/foo", "lean-build", "claude", "claude", "label:lean → lean-build", true},
		// Case and space don't hide a match; the reason names the config key.
		{[]string{"Lean "}, "other/foo", "lean-build", "claude", "claude", "label:lean → lean-build", true},
		// Space on the config key's side doesn't hide a match either; the
		// reason names the key as written.
		{[]string{"lean-two"}, "other/foo", "agent-build", RunnerAgent, RunnerAgent, "label: lean-two  → agent-build", true},
		// Two labels naming one pipeline are one choice; the first mapped
		// label in sorted order goes in the reason.
		{[]string{"lean", "also-lean"}, "jflowers/foo", "lean-build", "claude", "claude", "label:also-lean → lean-build", true},
		{[]string{"epic", "unmapped"}, "jflowers/foo", "agent-heavy", RunnerAgent, RunnerAgent, "org:jflowers → agent-heavy", true},
		{[]string{"unmapped"}, "other/foo", DefaultPipeline, RunnerAgent, RunnerAgent, "default", true},
		{[]string{"ghost"}, "jflowers/foo", "nope", RunnerAgent, RunnerAgent, `label "ghost" maps to "nope", which no [pipelines.nope] defines`, false},
		{[]string{"lean", "full"}, "jflowers/foo", "", RunnerAgent, RunnerAgent, `labels "full"→"agent-build" and "lean"→"lean-build" conflict`, false},
	} {
		name, p, reason, ok := cfg.Epics.PipelineFor(tc.labels, tc.repo)
		if name != tc.name || reason != tc.reason || ok != tc.ok || PipelineRunner(p, StepIssue) != tc.issue || PipelineRunner(p, StepCI) != tc.ci {
			t.Errorf("PipelineFor(%v, %s) = %q %v %q issue=%q ci=%q, want %q %v %q %q %q", tc.labels, tc.repo, name, ok, reason, PipelineRunner(p, StepIssue), PipelineRunner(p, StepCI), tc.name, tc.ok, tc.reason, tc.issue, tc.ci)
		}
	}
}

// Each kind of pipeline that can't work is a warning naming it, and the
// config still loads — whether an org or an epic label picks the
// pipeline: review always runs on agent either way.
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

[pipelines.labelled]
review = "claude"

[epics]
pipeline = { "jflowers" = "bad" }
runner = { "jflowers" = "claude" }

[epics.labels]
lean = "labelled"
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
		`[pipelines.labelled] review = "claude": review always runs on "agent"`,
	} {
		if !strings.Contains(w, want) {
			t.Errorf("warnings lack %q:\n%s", want, w)
		}
	}
	if name, _, _, _ := cfg.Epics.PipelineFor(nil, "jflowers/x"); name != "bad" {
		t.Errorf("PipelineFor = %q, want the pipeline over the runner", name)
	}
	// The label picks the warned pipeline over the org's.
	if name, _, reason, ok := cfg.Epics.PipelineFor([]string{"lean"}, "jflowers/x"); name != "labelled" || reason != "label:lean → labelled" || !ok {
		t.Errorf("PipelineFor(lean) = %q, %q, %v, want the label's pipeline", name, reason, ok)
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

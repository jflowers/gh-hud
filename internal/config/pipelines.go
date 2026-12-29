package config

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Epic piece runners: who runs a step of a pipeline. A runner that is
// neither names an [agents.<name>] entry, the lean agent.
const (
	RunnerAgent    = "agent"
	RunnerFullsend = "fullsend"
)

// Pipeline steps: the dispatch tasks a pipeline names a runner for.
const (
	StepIssue    = "issue"
	StepReview   = "review"
	StepFeedback = "feedback"
	StepCI       = "ci"
	StepRebase   = "rebase"
)

// PipelineSteps are the steps a [pipelines.<name>] table may name.
var PipelineSteps = []string{StepIssue, StepReview, StepFeedback, StepCI, StepRebase}

// DefaultPipeline is the name of the pipeline an org gets when [epics]
// names it in neither pipeline nor runner: every step on RunnerAgent.
const DefaultPipeline = "default"

// Pipeline is one [pipelines.<name>] table: a runner per step.
type Pipeline map[string]string

// PipelineRunner is who runs step of p; RunnerAgent when p names none.
// A package function, not a method on the map: it shares no struct
// field with the package's other methods, and vibe-check's LCOM4 would
// count a method on Pipeline as its own component (structural gate).
func PipelineRunner(p Pipeline, step string) string {
	if r := strings.TrimSpace(p[step]); r != "" {
		return r
	}
	return RunnerAgent
}

// PipelineFor is the pipeline an approved epic's pieces run under in
// repo (owner/name), its name, and why it was chosen: a label on the
// epic mapped in [epics.labels] (reason "label:<label> → <pipeline>"),
// else [epics] pipeline for the repo's org (reason "org:<org> →
// <pipeline>"), else the pipeline [epics] runner implies
// ("runner:<value>"), else the default (reason "default"). ok is false
// when the labels or the org name a pipeline no [pipelines.<name>]
// defines, or two labels name two different pipelines; reason then says
// why, and neither the org nor the default is tried.
func (c EpicsConfig) PipelineFor(epicLabels []string, repo string) (name string, p Pipeline, reason string, ok bool) {
	if name, p, reason, ok, found := c.labelPipeline(epicLabels); found {
		return name, p, reason, ok
	}
	owner, _, _ := strings.Cut(repo, "/")
	if org, found := orgKey(c.Pipeline, owner); found {
		name = c.Pipeline[org]
		p, ok = c.Pipelines[name]
		reason = "org:" + org + " → " + name
		if !ok {
			reason = fmt.Sprintf("[epics] pipeline names %q, which no [pipelines.%s] defines", name, name)
		}
		return name, p, reason, ok
	}
	if org, found := orgKey(c.Runner, owner); found {
		r := c.Runner[org]
		name = "runner:" + r
		return name, Pipeline{StepIssue: r}, "org:" + org + " → " + name, true
	}
	return DefaultPipeline, Pipeline{}, DefaultPipeline, true
}

// labelPipeline is the pipeline the epic's labels pick when one of them
// is mapped in [epics.labels]: the one pipeline the mapped labels name.
// Labels naming the same pipeline are one choice — the first mapped
// label in sorted order goes in the reason — but a label naming a
// pipeline no [pipelines.<name>] defines, or two naming different ones,
// pick nothing: ok is false, reason says why, and neither the org nor
// the default is tried. found reports whether any mapped label matched.
func (c EpicsConfig) labelPipeline(epicLabels []string) (name string, p Pipeline, reason string, ok, found bool) {
	var label, pipeline string
	var matched bool
	for _, l := range slices.Sorted(maps.Keys(c.Labels)) {
		if !hasLabel(epicLabels, l) {
			continue
		}
		switch n := c.Labels[l]; {
		case !matched:
			label, pipeline, matched = l, n, true
		case n == pipeline:
			// Two labels naming one pipeline are one choice.
		default:
			return "", nil, fmt.Sprintf("labels %q→%q and %q→%q conflict", label, pipeline, l, n), false, true
		}
	}
	if !matched {
		return "", nil, "", false, false
	}
	p, ok = c.Pipelines[pipeline]
	reason = "label:" + label + " → " + pipeline
	if !ok {
		reason = fmt.Sprintf("label %q maps to %q, which no [pipelines.%s] defines", label, pipeline, pipeline)
	}
	return pipeline, p, reason, ok, true
}

// hasLabel reports whether labels carries want, in any case and ignoring
// surrounding space — matching follows every other label rule in the repo.
func hasLabel(labels []string, want string) bool {
	return slices.ContainsFunc(labels, func(l string) bool {
		return strings.EqualFold(strings.TrimSpace(l), strings.TrimSpace(want))
	})
}

// PieceRunner is who implements a piece in repo: the issue step of the
// pipeline its org picks, then the default. The epic's labels aren't
// known to this query — only the piece's repo is — so [epics.labels]
// never changes its answer.
func (c EpicsConfig) PieceRunner(repo string) string {
	_, p, _, _ := c.PipelineFor(nil, repo)
	return PipelineRunner(p, StepIssue)
}

// orgKey is the key of m that names owner, in any case.
func orgKey(m map[string]string, owner string) (string, bool) {
	for _, org := range slices.Sorted(maps.Keys(m)) {
		if strings.EqualFold(org, owner) {
			return org, true
		}
	}
	return "", false
}

// isRunner reports whether r is a runner: a fixed one or a configured
// agent.
func isRunner(r string, agents map[string]AgentConfig) bool {
	_, agent := agents[r]
	return r == RunnerAgent || r == RunnerFullsend || agent
}

// checkPipelines warns about [pipelines.*] and [epics] runner, pipeline
// and label values that can't work, and copies the pipelines into
// cfg.Epics. A runner value that isn't a runner is dropped, so the org
// keeps the default as before; a pipeline is kept as written, and a step
// it can't run fails when it would start. Each kind of check is its own
// function, small enough for the gaze gate's per-function CRAP ceiling.
func checkPipelines(cfg *Config) []string {
	var out []string
	out = append(out, checkEpicRunners(cfg)...)
	out = append(out, checkPipelineSteps(cfg)...)
	out = append(out, checkEpicPipelines(cfg)...)
	out = append(out, checkEpicLabels(cfg)...)
	cfg.Epics.Pipelines = cfg.Pipelines
	return out
}

// checkEpicRunners drops and warns about [epics] runner values that
// aren't runners, so the org keeps the default, and warns about agents
// that don't take an issue.
func checkEpicRunners(cfg *Config) []string {
	var out []string
	for _, org := range slices.Sorted(maps.Keys(cfg.Epics.Runner)) {
		r := cfg.Epics.Runner[org]
		if !isRunner(r, cfg.Agents) {
			out = append(out, fmt.Sprintf("config: [epics] runner for %q is %q; use %q, %q or an [agents.<name>] name", org, r, RunnerAgent, RunnerFullsend))
			delete(cfg.Epics.Runner, org)
			continue
		}
		if a, ok := cfg.Agents[r]; ok && !a.Takes(StepIssue) {
			out = append(out, fmt.Sprintf("config: [epics] runner for %q is %q, but [agents.%s] doesn't take issue", org, r, r))
		}
	}
	return out
}

// checkPipelineSteps warns about steps a [pipelines.<name>] table names
// that can't run, and about the steps a fullsend pipeline ignores on its
// PR: a fullsend PR is fullsend's.
func checkPipelineSteps(cfg *Config) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(cfg.Pipelines)) {
		p := cfg.Pipelines[name]
		for _, step := range slices.Sorted(maps.Keys(p)) {
			if w := stepWarning(cfg, name, step, p[step]); w != "" {
				out = append(out, w)
			}
		}
		if PipelineRunner(p, StepIssue) == RunnerFullsend {
			out = append(out, ignoredSteps(name, p)...)
		}
	}
	return out
}

// stepWarning is why [pipelines.<name>]'s step can't run as written, or
// "" when it can.
func stepWarning(cfg *Config, name, step, r string) string {
	switch {
	case !slices.Contains(PipelineSteps, step):
		return fmt.Sprintf("config: [pipelines.%s] has unknown step %q; want any of %s", name, step, strings.Join(PipelineSteps, ", "))
	case !isRunner(r, cfg.Agents):
		return fmt.Sprintf("config: [pipelines.%s] %s = %q: not a runner; use %q, %q or an [agents.<name>] name", name, step, r, RunnerAgent, RunnerFullsend)
	case step == StepReview && r != RunnerAgent:
		return fmt.Sprintf("config: [pipelines.%s] review = %q: review always runs on %q", name, r, RunnerAgent)
	case r == RunnerFullsend && step != StepIssue:
		return fmt.Sprintf("config: [pipelines.%s] %s = %q: fullsend runs only the issue step; its PR is fullsend's", name, step, r)
	case r != RunnerAgent && r != RunnerFullsend && !cfg.Agents[r].Takes(step):
		return fmt.Sprintf("config: [pipelines.%s] %s = %q, but [agents.%s] doesn't take %s", name, step, r, r, step)
	}
	return ""
}

// ignoredSteps warns about the steps a fullsend pipeline names for its
// PR steps but fullsend ignores: a fullsend PR is fullsend's.
func ignoredSteps(name string, p Pipeline) []string {
	var out []string
	for _, step := range PipelineSteps {
		if step != StepIssue && step != StepReview && p[step] != "" && p[step] != RunnerFullsend {
			out = append(out, fmt.Sprintf("config: [pipelines.%s] %s = %q is ignored: a fullsend PR is fullsend's", name, step, p[step]))
		}
	}
	return out
}

// checkEpicPipelines warns about [epics] pipeline values no
// [pipelines.<name>] defines, and about orgs [epics] names in both
// runner and pipeline; pipeline wins.
func checkEpicPipelines(cfg *Config) []string {
	var out []string
	for _, org := range slices.Sorted(maps.Keys(cfg.Epics.Pipeline)) {
		name := cfg.Epics.Pipeline[org]
		if _, ok := cfg.Pipelines[name]; !ok {
			out = append(out, fmt.Sprintf("config: [epics] pipeline for %q is %q, which no [pipelines.%s] defines", org, name, name))
		}
		if _, ok := orgKey(cfg.Epics.Runner, org); ok {
			out = append(out, fmt.Sprintf("config: [epics] names %q in both runner and pipeline; pipeline wins", org))
		}
	}
	return out
}

// checkEpicLabels warns about [epics.labels] values no [pipelines.<name>]
// defines, and about labels that differ only in case: a label matches
// ignoring case, so two such entries can't both apply.
func checkEpicLabels(cfg *Config) []string {
	var out []string
	for _, label := range slices.Sorted(maps.Keys(cfg.Epics.Labels)) {
		out = append(out, labelWarnings(cfg, label)...)
	}
	return out
}

// labelWarnings is what [epics.labels] says about label that can't work:
// another label that differs from it only in case, and a pipeline name
// no [pipelines.<name>] defines.
func labelWarnings(cfg *Config, label string) []string {
	name := cfg.Epics.Labels[label]
	var out []string
	if first, dup := orgKey(cfg.Epics.Labels, label); dup && first != label {
		out = append(out, fmt.Sprintf("config: [epics.labels] %q and %q differ only in case; matching ignores case", first, label))
	}
	if _, ok := cfg.Pipelines[name]; !ok {
		out = append(out, fmt.Sprintf("config: [epics.labels] %q maps to %q, which no [pipelines.%s] defines", label, name, name))
	}
	return out
}

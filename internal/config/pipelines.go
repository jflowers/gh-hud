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

// Runner is who runs step; RunnerAgent when the pipeline doesn't name it.
func (p Pipeline) Runner(step string) string {
	if r := strings.TrimSpace(p[step]); r != "" {
		return r
	}
	return RunnerAgent
}

// PipelineFor is the preferred pipeline for an approved epic's pieces in
// repo (owner/name), and its name: [epics] pipeline for the repo's org,
// else the pipeline [epics] runner implies ("runner:<value>"), else the
// default. ok is false when [epics] pipeline names no [pipelines.<name>].
func (c EpicsConfig) PipelineFor(repo string) (name string, p Pipeline, ok bool) {
	owner, _, _ := strings.Cut(repo, "/")
	if org, found := orgKey(c.Pipeline, owner); found {
		name = c.Pipeline[org]
		p, ok = c.Pipelines[name]
		return name, p, ok
	}
	if org, found := orgKey(c.Runner, owner); found {
		r := c.Runner[org]
		return "runner:" + r, Pipeline{StepIssue: r}, true
	}
	return DefaultPipeline, Pipeline{}, true
}

// PieceRunner is who implements a piece in repo: the issue step of its
// pipeline.
func (c EpicsConfig) PieceRunner(repo string) string {
	_, p, _ := c.PipelineFor(repo)
	return p.Runner(StepIssue)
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

// checkPipelines warns about [pipelines.*] and [epics] runner and
// pipeline values that can't work, and copies the pipelines into
// cfg.Epics. A runner value that isn't a runner is dropped, so the org
// keeps the default as before; a pipeline is kept as written, and a step
// it can't run fails when it would start.
func checkPipelines(cfg *Config) []string {
	var out []string
	for _, org := range slices.Sorted(maps.Keys(cfg.Epics.Runner)) {
		if r := cfg.Epics.Runner[org]; !isRunner(r, cfg.Agents) {
			out = append(out, fmt.Sprintf("config: [epics] runner for %q is %q; use %q, %q or an [agents.<name>] name", org, r, RunnerAgent, RunnerFullsend))
			delete(cfg.Epics.Runner, org)
		} else if a, ok := cfg.Agents[r]; ok && !a.Takes(StepIssue) {
			out = append(out, fmt.Sprintf("config: [epics] runner for %q is %q, but [agents.%s] doesn't take issue", org, r, r))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(cfg.Pipelines)) {
		p := cfg.Pipelines[name]
		for _, step := range slices.Sorted(maps.Keys(p)) {
			r := p[step]
			switch {
			case !slices.Contains(PipelineSteps, step):
				out = append(out, fmt.Sprintf("config: [pipelines.%s] has unknown step %q; want any of %s", name, step, strings.Join(PipelineSteps, ", ")))
			case !isRunner(r, cfg.Agents):
				out = append(out, fmt.Sprintf("config: [pipelines.%s] %s = %q: not a runner; use %q, %q or an [agents.<name>] name", name, step, r, RunnerAgent, RunnerFullsend))
			case step == StepReview && r != RunnerAgent:
				out = append(out, fmt.Sprintf("config: [pipelines.%s] review = %q: review always runs on %q", name, r, RunnerAgent))
			case r == RunnerFullsend && step != StepIssue:
				out = append(out, fmt.Sprintf("config: [pipelines.%s] %s = %q: fullsend runs only the issue step; its PR is fullsend's", name, step, r))
			case r != RunnerAgent && r != RunnerFullsend && !cfg.Agents[r].Takes(step):
				out = append(out, fmt.Sprintf("config: [pipelines.%s] %s = %q, but [agents.%s] doesn't take %s", name, step, r, r, step))
			}
		}
		if p.Runner(StepIssue) == RunnerFullsend {
			for _, step := range PipelineSteps {
				if step != StepIssue && step != StepReview && p[step] != "" && p[step] != RunnerFullsend {
					out = append(out, fmt.Sprintf("config: [pipelines.%s] %s = %q is ignored: a fullsend PR is fullsend's", name, step, p[step]))
				}
			}
		}
	}
	for _, org := range slices.Sorted(maps.Keys(cfg.Epics.Pipeline)) {
		name := cfg.Epics.Pipeline[org]
		if _, ok := cfg.Pipelines[name]; !ok {
			out = append(out, fmt.Sprintf("config: [epics] pipeline for %q is %q, which no [pipelines.%s] defines", org, name, name))
		}
		if _, ok := orgKey(cfg.Epics.Runner, org); ok {
			out = append(out, fmt.Sprintf("config: [epics] names %q in both runner and pipeline; pipeline wins", org))
		}
	}
	cfg.Epics.Pipelines = cfg.Pipelines
	return out
}

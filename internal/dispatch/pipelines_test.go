package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/nameguard"
)

// leanPipeline runs acme's pieces' issue and ci steps on claude.
func leanPipeline() config.EpicsConfig {
	return config.EpicsConfig{MaxActive: 1, MaxRuns: 2,
		Pipeline:  map[string]string{"acme": "lean-build"},
		Pipelines: map[string]config.Pipeline{"lean-build": {"issue": "claude", "ci": "claude"}}}
}

// pipelineDispatcher is a dispatcher with acme's pieces on the lean
// pipeline, claude covering acme and taking issue and ci, and no
// checkouts: nothing really starts.
func pipelineDispatcher(t *testing.T) *Dispatcher {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.Tasks["issue"] = config.TaskConfig{Command: "/uf.run-pipeline-plan #{num}"}
	d.opts.Epics = leanPipeline()
	d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Orgs: []string{"acme"}, Tasks: []string{"issue", "ci"}}}
	d.leanReady = func(context.Context, Machine) error { return nil }
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix
	return d
}

// A runner that can't run stops the piece with the reason, keeps it out
// of opencode, and is listed for the hub to alert on; trying again with
// the same reason adds nothing.
func TestPipeline_RunnerUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(d *Dispatcher)
		why  string
	}{
		{"logged out", func(d *Dispatcher) {
			d.leanReady = func(context.Context, Machine) error { return errors.New("claude is not logged in") }
		}, "hub: claude is not logged in"},
		{"no agent", func(d *Dispatcher) { d.opts.Agents = nil }, "no [agents.claude] configured"},
		{"not covered", func(d *Dispatcher) {
			a := d.opts.Agents["claude"]
			a.Orgs, a.Repos = nil, []string{"acme/other"}
			d.opts.Agents["claude"] = a
		}, "[agents.claude] doesn't cover acme/app"},
		{"no such pipeline", func(d *Dispatcher) {
			d.opts.Epics.Pipeline = map[string]string{"acme": "nope"}
		}, `[epics] pipeline names "nope", which no [pipelines.nope] defines`},
		{"no machine", func(d *Dispatcher) {
			a := d.opts.Agents["claude"]
			a.Machines = []string{"lap9"}
			d.opts.Agents["claude"] = a
		}, "no machine in [agents.claude] machines is a dispatch machine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pipelineDispatcher(t)
			tc.set(d)
			withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
			msgs := strings.Join(d.AutoDispatch(context.Background(), nil), "\n")
			if !strings.Contains(msgs, "acme/app#2 didn't start") || !strings.Contains(msgs, tc.why) {
				t.Errorf("msgs = %s, want the reason %q", msgs, tc.why)
			}
			if recs := d.snapshot(); len(recs) != 0 {
				t.Errorf("started %d runs, want none (no fallback)", len(recs))
			}
			down := d.RunnersDown()
			if len(down) != 1 || down[0].Ref != "acme/app#2" || down[0].Step != "issue" || down[0].Why != tc.why {
				t.Errorf("RunnersDown = %+v, want the issue step with %q", down, tc.why)
			}
			r := rowsByRef(d.Plan(nil, nil))["acme/app#2"]
			if r.Stage.Kind != StageNeedsYou || !strings.Contains(r.Stage.Reason, tc.why) {
				t.Errorf("row = %+v, want needs you with the reason", r.Stage)
			}
			// The next pass starts nothing; the plan's stop note says the
			// piece waits on you.
			again := strings.Join(d.AutoDispatch(context.Background(), nil), "\n")
			if strings.Contains(again, "started") || len(d.snapshot()) != 0 || !strings.Contains(again, "auto stopped on acme/app#2") {
				t.Errorf("second pass = %s, want only the stop note", again)
			}
		})
	}
}

// A runner that can run but has no free placement is no outage: the piece
// isn't listed for an alert, and its row doesn't need you.
func TestPipeline_NoPlacementIsNoAlert(t *testing.T) {
	d := pipelineDispatcher(t)
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
	msgs := strings.Join(d.AutoDispatch(context.Background(), nil), "\n")
	if !strings.Contains(msgs, "no checkout of acme/app") {
		t.Fatalf("msgs = %s", msgs)
	}
	if down := d.RunnersDown(); len(down) != 0 {
		t.Errorf("RunnersDown = %+v, want none", down)
	}
	if r := rowsByRef(d.Plan(nil, nil))["acme/app#2"]; r.Stage.Kind != StageWait {
		t.Errorf("row = %+v, want waiting", r.Stage)
	}
}

// Once the runner can run again, the step's entry goes.
func TestPipeline_RunnerBackClearsDown(t *testing.T) {
	d := pipelineDispatcher(t)
	d.noteRunner("acme/app#2", TaskIssue, &runnerUnavailableError{Step: "issue", Runner: "claude", Why: "logged out"})
	d.noteRunner("acme/app#2", TaskIssue, errors.New("no checkout"))
	if down := d.RunnersDown(); len(down) != 0 {
		t.Errorf("RunnersDown = %+v, want it cleared", down)
	}
}

// The auto pass never plans a lean task itself; only a configured
// pipeline turns a piece's step, or its PR's, into one. A plain PR in the
// same org keeps opencode.
func TestAutoPlan_LeanOnlyThroughPipelines(t *testing.T) {
	d := pipelineDispatcher(t)
	ci := d.opts.Tasks[string(TaskCI)]
	ci.Auto, ci.Orgs = true, []string{"acme"}
	d.opts.Tasks[string(TaskCI)] = ci
	n := node(2, epic.NodeInProgress)
	n.PR = 40
	withEpic(d, time.Now().Add(-time.Minute), n, node(3, epic.NodeReady))
	red := func(num int) model.Item {
		return model.Item{Kind: model.KindPR, Repo: "acme/app", Num: num, URL: "u", CI: model.CIFail, Cats: model.CatMy, Author: "me"}
	}
	piecePR, plain := red(40), red(41)

	for _, row := range d.Plan([]model.Item{piecePR, plain}, nil) {
		if taskAgent(row.Task) != "" || taskAgent(row.Stage.Task) != "" {
			t.Errorf("the auto plan holds a lean task: %+v", row)
		}
	}
	if !d.isPieceStep(TaskCI, piecePR) || d.isPieceStep(TaskCI, plain) || d.isPieceStep(TaskIssue, piecePR) {
		t.Error("isPieceStep: want only the piece's PR's ci step")
	}
	e, _ := d.piecePR(piecePR)
	name, p, why, ok := d.epicPipeline(e, piecePR.Repo)
	for step, want := range map[string]Task{"ci": "ci@claude", "rebase": "rebase", "feedback": "feedback", "review": "review"} {
		if got, err := d.stepTask(name, p, why, ok, step, piecePR); err != nil || got != want {
			t.Errorf("stepTask(%s) = %q, %v, want %q", step, got, err, want)
		}
	}

	// With claude logged out the piece's PR's ci step is listed as down
	// (so it went the lean way); the plain PR's isn't (opencode).
	d.leanReady = func(context.Context, Machine) error { return errors.New("logged out") }
	d.AutoDispatch(context.Background(), []model.Item{piecePR, plain})
	var steps []string
	for _, r := range d.RunnersDown() {
		steps = append(steps, r.Ref+" "+r.Step)
	}
	if got := strings.Join(steps, ","); got != "acme/app#40 ci" {
		t.Errorf("RunnersDown = %s, want the piece's PR's ci", got)
	}
}

// An invalid step errors instead of running another way, naming the
// runner that can't take it.
func TestPipeline_InvalidSteps(t *testing.T) {
	d := pipelineDispatcher(t)
	it := model.Item{Kind: model.KindPR, Repo: "acme/app", Num: 40}
	for _, tc := range []struct {
		p      config.Pipeline
		step   string
		runner string
		why    string
	}{
		{config.Pipeline{"review": "claude"}, "review", "claude", "review always runs on agent"},
		{config.Pipeline{"ci": "fullsend"}, "ci", "fullsend", "fullsend runs only the issue step"},
		{config.Pipeline{"rebase": "claude"}, "rebase", "claude", "[agents.claude] doesn't take rebase"},
	} {
		_, err := d.stepTask("x", tc.p, "", true, tc.step, it)
		var ru *runnerUnavailableError
		if !errors.As(err, &ru) || ru.Runner != tc.runner || ru.Why != tc.why || ru.Step != tc.step {
			t.Fatalf("%s: %v, want %q", tc.step, err, tc.why)
		}
		if got, want := ru.Error(), fmt.Sprintf("the %s step's runner %q can't run: %s", tc.step, tc.runner, tc.why); got != want {
			t.Errorf("%s: error = %q, want %q", tc.step, got, want)
		}
	}
}

// FR-007 (epic-pipeline-routing): the review step always runs on agent,
// whichever pipeline the epic's labels picked — the rule an org-picked
// pipeline already follows. A label-picked pipeline naming no review
// runner, or "agent", runs the plain review task; one naming another
// runner is refused at start with the runner-unavailable error, never a
// fallback runner.
func TestStepTask_Review(t *testing.T) {
	for _, tc := range []struct {
		name   string
		p      config.Pipeline
		refuse string
	}{
		{"no review entry", config.Pipeline{"issue": "agent"}, ""},
		{"review on agent", config.Pipeline{config.StepReview: config.RunnerAgent}, ""},
		{"review on claude", config.Pipeline{config.StepReview: "claude"}, "claude"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pipelineDispatcher(t)
			// acme's org pick stays; the epic's label wins over it.
			d.opts.Epics.Pipelines = map[string]config.Pipeline{
				"lean-build": {"issue": "claude", "ci": "claude"},
				"labelled":   tc.p,
			}
			d.opts.Epics.Labels = map[string]string{"lean": "labelled"}
			piece := node(2, epic.NodeReady)
			piece.PR = 40
			withEpic(d, time.Now().Add(-time.Minute), piece)
			d.epics[0].Labels = []string{"lean"}

			it := model.Item{Kind: model.KindPR, Repo: "acme/app", Num: 40, URL: "u", Author: "me"}
			e, _ := d.piecePR(it)
			name, p, why, ok := d.epicPipeline(e, it.Repo)
			if !ok || name != "labelled" || why != "label:lean → labelled" {
				t.Fatalf("epicPipeline = %q, %q, %v, want the label's pipeline", name, why, ok)
			}
			run, err := d.stepTask(name, p, why, ok, config.StepReview, it)
			if tc.refuse == "" {
				if err != nil || run != Task(config.StepReview) {
					t.Errorf("stepTask = %q, %v, want the %s task on %s", run, err, config.StepReview, config.RunnerAgent)
				}
				return
			}
			var ru *runnerUnavailableError
			want := &runnerUnavailableError{Step: config.StepReview, Runner: tc.refuse, Why: "review always runs on agent"}
			if !errors.As(err, &ru) || *ru != *want {
				t.Errorf("stepTask error = %v, want %v", err, want)
			}
		})
	}
}

// An epic's labels pick the pipeline its pieces and their PRs run under,
// ahead of the org: one mapped label wins over [epics] pipeline, two
// labels naming one pipeline are one choice, and a label nothing maps
// never routes. A label naming a pipeline no [pipelines.<name>] defines,
// two naming different ones, labels no check has confirmed, or an epic
// the dispatcher can't find pick nothing: the start fails with the
// runner-unavailable alert text, and no fallback pipeline is tried.
func TestPipelineFor(t *testing.T) {
	for _, tc := range []struct {
		name        string
		epicLabels  []string
		labelsKnown bool
		epicRef     string
		org         map[string]string
		pipeline    string
		why         string
		ok          bool
		task        Task
	}{
		{"label only", []string{"lean"}, true, "acme/app#100", nil,
			"lean-build", "label:lean → lean-build", true, TaskIssue + "@claude"},
		{"org only", nil, true, "acme/app#100", map[string]string{"acme": "agent-heavy"},
			"agent-heavy", "org:acme → agent-heavy", true, TaskIssue},
		{"neither is the default", nil, true, "acme/app#100", nil,
			config.DefaultPipeline, config.DefaultPipeline, true, TaskIssue},
		{"label beats org", []string{"lean"}, true, "acme/app#100", map[string]string{"acme": "agent-heavy"},
			"lean-build", "label:lean → lean-build", true, TaskIssue + "@claude"},
		{"two labels one pipeline", []string{"lean", "also-lean"}, true, "acme/app#100", nil,
			"lean-build", "label:also-lean → lean-build", true, TaskIssue + "@claude"},
		{"two labels two pipelines", []string{"lean", "full"}, true, "acme/app#100", map[string]string{"acme": "agent-heavy"},
			"", `labels "full"→"full-build" and "lean"→"lean-build" conflict`, false, ""},
		{"undefined pipeline", []string{"ghost"}, true, "acme/app#100", map[string]string{"acme": "agent-heavy"},
			"nope", `label "ghost" maps to "nope", which no [pipelines.nope] defines`, false, ""},
		{"labels not confirmed", []string{"lean"}, false, "acme/app#100", map[string]string{"acme": "agent-heavy"},
			"", "epic labels not confirmed", false, ""},
		{"epic not found", []string{"lean"}, true, "acme/app#404", map[string]string{"acme": "agent-heavy"},
			"", "epic not found", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pipelineDispatcher(t)
			d.opts.Epics.Pipelines = map[string]config.Pipeline{
				"lean-build":  {"issue": "claude", "ci": "claude"},
				"agent-heavy": {"issue": "agent", "ci": "agent"},
				"full-build":  {"issue": "agent", "ci": "agent"},
			}
			d.opts.Epics.Pipeline = tc.org
			d.opts.Epics.Labels = map[string]string{
				"lean": "lean-build", "also-lean": "lean-build",
				"full": "full-build", "ghost": "nope",
			}
			withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
			d.epics[0].Labels, d.epics[0].LabelsKnown = tc.epicLabels, tc.labelsKnown

			it := model.Item{Kind: model.KindIssue, Repo: "acme/app", Num: 2}
			// The same two steps the start makes: pieceEpic resolves the
			// epic the pass planned the row under — a row's epic no
			// approved epic answers to fails closed there, leaving
			// epicPipeline no epic to read — and epicPipeline chooses.
			e, _, _ := d.pieceEpic(PlanRow{Item: it, Epic: tc.epicRef})
			name, p, why, ok := d.epicPipeline(e, it.Repo)
			if name != tc.pipeline || why != tc.why || ok != tc.ok {
				t.Errorf("epicPipeline for a piece of %s = %q, %q, %v, want %q, %q, %v", tc.epicRef, name, why, ok, tc.pipeline, tc.why, tc.ok)
			}
			run, err := d.stepTask(name, p, why, ok, config.StepIssue, it)
			if !tc.ok {
				// A choice that failed names no pipeline, so the alert
				// says the pipeline can't be chosen; one that named a
				// pipeline keeps the runner form.
				want := fmt.Sprintf("the issue step's pipeline can't be chosen: %s", tc.why)
				if name != "" {
					want = fmt.Sprintf("the issue step's runner %q can't run: %s", name, tc.why)
				}
				var ru *runnerUnavailableError
				if !errors.As(err, &ru) || ru.Error() != want {
					t.Errorf("stepTask error = %v, want the runner-unavailable alert %q", err, want)
				}
				return
			}
			if err != nil || run != tc.task {
				t.Errorf("stepTask = %q, %v, want %q", run, err, tc.task)
			}
		})
	}
}

// FR-008 (epic-pipeline-routing): the plan's rows say which pipeline a
// piece runs under and why it was chosen — "label:…", "org:…" or
// "default" — rendered "pipeline (reason)" in the plan tab. A piece's
// PR carries the same pipeline as its issue row (its steps run under
// it); a plain PR runs none; and a choice that failed carries neither
// field: its stage and the runner-unavailable alert say why
// (FR-004/005), and no fallback pipeline is tried.
func TestPlan_PipelineReason(t *testing.T) {
	for _, tc := range []struct {
		name       string
		epicLabels []string
		org        map[string]string
		pipeline   string
		why        string
	}{
		{"label beats org", []string{"lean"}, map[string]string{"acme": "agent-heavy"},
			"lean-build", "label:lean → lean-build"},
		{"org", nil, map[string]string{"acme": "agent-heavy"},
			"agent-heavy", "org:acme → agent-heavy"},
		{"default", nil, nil, config.DefaultPipeline, config.DefaultPipeline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pipelineDispatcher(t)
			d.opts.Epics.Pipelines["agent-heavy"] = config.Pipeline{"issue": "agent", "ci": "agent"}
			d.opts.Epics.Pipeline = tc.org
			d.opts.Epics.Labels = map[string]string{"lean": "lean-build"}
			withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
			d.epics[0].Labels = tc.epicLabels

			r := rowsByRef(d.Plan(nil, nil))["acme/app#2"]
			if r.Pipeline != tc.pipeline || r.PipelineReason != tc.why {
				t.Errorf("the piece's row = %q (%q), want %q (%q)", r.Pipeline, r.PipelineReason, tc.pipeline, tc.why)
			}
		})
	}

	// A piece's PR row carries the pipeline its steps run under; a
	// plain PR's row runs no epic pipeline and carries neither field.
	d := pipelineDispatcher(t)
	ci := d.opts.Tasks[string(TaskCI)]
	ci.Auto, ci.Orgs = true, []string{"acme"}
	d.opts.Tasks[string(TaskCI)] = ci
	piece := node(2, epic.NodeInProgress)
	piece.PR = 40
	withEpic(d, time.Now().Add(-time.Minute), piece)
	red := func(num int) model.Item {
		return model.Item{Kind: model.KindPR, Repo: "acme/app", Num: num, URL: "u", CI: model.CIFail, Cats: model.CatMy, Author: "me"}
	}
	rows := rowsByRef(d.Plan([]model.Item{red(40), red(41)}, nil))
	if r := rows["acme/app#40"]; r.Pipeline != "lean-build" || r.PipelineReason != "org:acme → lean-build" {
		t.Errorf("the piece's PR row = %q (%q), want the org's lean pipeline", r.Pipeline, r.PipelineReason)
	}
	if r := rows["acme/app#41"]; r.Pipeline != "" || r.PipelineReason != "" {
		t.Errorf("the plain PR row = %q (%q), want neither field", r.Pipeline, r.PipelineReason)
	}

	// A choice that failed — two mapped labels naming different
	// pipelines — carries neither field: the row's stage and the
	// runner-unavailable alert say why, and no fallback ran.
	d = pipelineDispatcher(t)
	d.opts.Epics.Pipelines["full-build"] = config.Pipeline{"issue": "agent", "ci": "agent"}
	d.opts.Epics.Labels = map[string]string{"lean": "lean-build", "full": "full-build"}
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
	d.epics[0].Labels = []string{"lean", "full"}
	r, ok := rowsByRef(d.Plan(nil, nil))["acme/app#2"]
	if !ok {
		t.Fatal("the conflicting piece has no plan row")
	}
	if r.Pipeline != "" || r.PipelineReason != "" {
		t.Errorf("a conflicting choice = %q (%q), want neither field", r.Pipeline, r.PipelineReason)
	}
}

// A plan build resolves the approved epics once and threads that one pass
// through every auto row, so each piece's PR still finds its own epic —
// across several enrolled epics — and a plain PR's row carries no
// pipeline. The epics pick their pipelines by label, so a row that
// resolved the wrong epic would name the wrong one.
func TestPlan_PiecePRRowsAcrossEpics(t *testing.T) {
	d := pipelineDispatcher(t)
	ci := d.opts.Tasks[string(TaskCI)]
	ci.Auto, ci.Orgs = true, []string{"acme", "other"}
	d.opts.Tasks[string(TaskCI)] = ci
	d.opts.Epics.Pipeline = nil // the labels are the only chooser
	d.opts.Epics.Pipelines["full-build"] = config.Pipeline{"issue": "agent", "ci": "agent"}
	d.opts.Epics.Labels = map[string]string{"lean": "lean-build", "full": "full-build"}

	approved := time.Now().Add(-time.Minute)
	acmePiece := node(2, epic.NodeReady)
	acmePiece.PR = 40
	withEpic(d, approved, acmePiece)
	d.epics[0].Labels = []string{"lean"}
	otherPiece := epic.Node{Ref: epic.Ref("other/org", 5), Title: "piece other", State: epic.NodeReady}
	otherPiece.PR = 60
	d.mu.Lock()
	d.epics = append(d.epics, epic.Epic{Ref: "other/org#200", Title: "The other epic", State: epic.StateApproved,
		Approved: &approved, ApprovedPlan: "p1", CheckedAt: time.Now(), LabelsKnown: true, Labels: []string{"full"},
		Plan: &epic.Plan{ID: "p1", Nodes: []epic.Node{otherPiece}}})
	d.mu.Unlock()

	red := func(repo string, num int) model.Item {
		return model.Item{Kind: model.KindPR, Repo: repo, Num: num, URL: "u", CI: model.CIFail, Cats: model.CatMy, Author: "me"}
	}
	rows := rowsByRef(d.Plan([]model.Item{red("acme/app", 40), red("other/org", 60), red("acme/app", 41)}, nil))
	for ref, want := range map[string][2]string{
		"acme/app#40":  {"lean-build", "label:lean → lean-build"},
		"other/org#60": {"full-build", "label:full → full-build"},
	} {
		r, ok := rows[ref]
		if !ok {
			t.Errorf("%s has no plan row", ref)
			continue
		}
		if r.Pipeline != want[0] || r.PipelineReason != want[1] {
			t.Errorf("%s's row = %q (%q), want %q (%q)", ref, r.Pipeline, r.PipelineReason, want[0], want[1])
		}
	}
	if r := rows["acme/app#41"]; r.Pipeline != "" || r.PipelineReason != "" {
		t.Errorf("plain PR row = %q (%q), want neither field", r.Pipeline, r.PipelineReason)
	}
}

// FR-008 (epic-pipeline-routing): the snapshot's epics carry the
// pipeline their pieces run under and why it was chosen — "label:…",
// "org:…" or "default" — rendered "pipeline (reason)" in gh-hud epic
// list, so a client can show them without the config. A choice that
// failed, or labels no check has confirmed, fills neither field, and
// the stored epic stays clean.
func TestEpicsWithRuns_NotesPipeline(t *testing.T) {
	for _, tc := range []struct {
		name   string
		set    func(*Dispatcher)
		labels []string
		known  bool
		pipe   string
		why    string
	}{
		{"label", func(d *Dispatcher) { d.opts.Epics.Labels = map[string]string{"lean": "lean-build"} },
			[]string{"lean"}, true, "lean-build", "label:lean → lean-build"},
		{"org", nil, nil, true, "lean-build", "org:acme → lean-build"},
		{"default", func(d *Dispatcher) { d.opts.Epics.Pipeline = nil }, nil, true,
			config.DefaultPipeline, config.DefaultPipeline},
		{"conflicting labels", func(d *Dispatcher) {
			d.opts.Epics.Pipelines["full-build"] = config.Pipeline{"issue": "agent", "ci": "agent"}
			d.opts.Epics.Labels = map[string]string{"lean": "lean-build", "full": "full-build"}
		}, []string{"lean", "full"}, true, "", ""},
		{"unconfirmed labels", nil, []string{"lean"}, false, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pipelineDispatcher(t)
			if tc.set != nil {
				tc.set(d)
			}
			withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
			d.epics[0].Labels, d.epics[0].LabelsKnown = tc.labels, tc.known
			e := d.EpicsWithRuns(nil)[0]
			if e.Pipeline != tc.pipe || e.PipelineReason != tc.why {
				t.Errorf("the epic's pipeline = %q (%q), want %q (%q)", e.Pipeline, e.PipelineReason, tc.pipe, tc.why)
			}
			if s := d.Epics()[0]; s.Pipeline != "" || s.PipelineReason != "" {
				t.Errorf("the stored epic = %q (%q), want it clean", s.Pipeline, s.PipelineReason)
			}
		})
	}
}

// A piece whose epic's labels no check has confirmed doesn't start on the
// org pipeline either: no fallback runs, the runner-unavailable alert
// says why, the row needs you, and the next pass starts nothing.
func TestPipelineFor_UnconfirmedLabels(t *testing.T) {
	d := pipelineDispatcher(t)
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
	d.epics[0].LabelsKnown = false // a plan from before labels were read

	want := `the issue step's pipeline can't be chosen: epic labels not confirmed`
	msgs := strings.Join(d.AutoDispatch(context.Background(), nil), "\n")
	if !strings.Contains(msgs, "acme/app#2 didn't start") || !strings.Contains(msgs, want) {
		t.Errorf("msgs = %s, want the reason %q", msgs, want)
	}
	if recs := d.snapshot(); len(recs) != 0 {
		t.Errorf("started %d runs, want none (no fallback)", len(recs))
	}
	down := d.RunnersDown()
	if len(down) != 1 || down[0].Ref != "acme/app#2" || down[0].Step != "issue" || down[0].Why != "epic labels not confirmed" {
		t.Errorf("RunnersDown = %+v, want the issue step with the reason", down)
	}
	if r := rowsByRef(d.Plan(nil, nil))["acme/app#2"]; r.Stage.Kind != StageNeedsYou || !strings.Contains(r.Stage.Reason, "epic labels not confirmed") {
		t.Errorf("row = %+v, want needs you with the reason", r.Stage)
	}
	// The next pass starts nothing; the plan's stop note says the piece
	// waits on you.
	again := strings.Join(d.AutoDispatch(context.Background(), nil), "\n")
	if strings.Contains(again, "started") || len(d.snapshot()) != 0 || !strings.Contains(again, "auto stopped on acme/app#2") {
		t.Errorf("second pass = %s, want only the stop note", again)
	}
}

// A label mapping that can't pick one pipeline fails the start like a
// runner that can't run (epic-pipeline-routing FR-004/005/006): the
// runner-unavailable alert carries the piece's ref and the reason, the
// row needs you, and no fallback pipeline is tried — the org's
// lean-build is there to catch one.
func TestRunnerUnavailable_Label(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(d *Dispatcher)
		why  string
	}{
		{"undefined pipeline", func(d *Dispatcher) {
			d.opts.Epics.Labels = map[string]string{"lean": "nope"}
			d.epics[0].Labels = []string{"lean"}
		}, `label "lean" maps to "nope", which no [pipelines.nope] defines`},
		{"conflicting labels", func(d *Dispatcher) {
			d.opts.Epics.Pipelines["p1"] = config.Pipeline{"issue": "claude"}
			d.opts.Epics.Pipelines["p2"] = config.Pipeline{"issue": "agent"}
			d.opts.Epics.Labels = map[string]string{"a": "p1", "b": "p2"}
			d.epics[0].Labels = []string{"a", "b"}
		}, `labels "a"→"p1" and "b"→"p2" conflict`},
		{"labels not confirmed", func(d *Dispatcher) {
			d.opts.Epics.Labels = map[string]string{"lean": "lean-build"}
			d.epics[0].Labels = []string{"lean"}
			d.epics[0].LabelsKnown = false // a label was mapped but never read
		}, "epic labels not confirmed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pipelineDispatcher(t)
			withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
			tc.set(d)
			msgs := strings.Join(d.AutoDispatch(context.Background(), nil), "\n")
			if !strings.Contains(msgs, "acme/app#2 didn't start") || !strings.Contains(msgs, tc.why) {
				t.Errorf("msgs = %s, want the reason %q", msgs, tc.why)
			}
			if recs := d.snapshot(); len(recs) != 0 {
				t.Errorf("started %d runs, want none (no fallback)", len(recs))
			}
			down := d.RunnersDown()
			if len(down) != 1 || down[0].Ref != "acme/app#2" || down[0].Step != "issue" || down[0].Why != tc.why {
				t.Errorf("RunnersDown = %+v, want acme/app#2's issue step with %q", down, tc.why)
			}
			r := rowsByRef(d.Plan(nil, nil))["acme/app#2"]
			if r.Stage.Kind != StageNeedsYou || !strings.Contains(r.Stage.Reason, tc.why) {
				t.Errorf("row = %+v, want needs you with the reason", r.Stage)
			}
			// The next pass starts nothing; the plan's stop note says the
			// piece waits on you.
			again := strings.Join(d.AutoDispatch(context.Background(), nil), "\n")
			if strings.Contains(again, "started") || len(d.snapshot()) != 0 || !strings.Contains(again, "auto stopped on acme/app#2") {
				t.Errorf("second pass = %s, want only the stop note", again)
			}
		})
	}

	// A piece whose epic no approved epic answers to — it was re-read or
	// unapproved after the pass planned the row — fails the same way
	// (FR-006): the alert carries the ref and "epic not found", and no
	// fallback runs. The vanish can't be staged inside one AutoDispatch
	// call without racing it, so the start and noteRunner run here as
	// the pass would (dispatch.go's autoStart arm).
	t.Run("epic not found", func(t *testing.T) {
		d := pipelineDispatcher(t)
		withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
		row := rowsByRef(d.Plan(nil, nil))["acme/app#2"]
		d.mu.Lock()
		d.epics = nil // the epic is gone by the time the start runs
		d.mu.Unlock()
		_, err := d.startEpicPiece(context.Background(), row)
		var ru *runnerUnavailableError
		want := &runnerUnavailableError{Step: config.StepIssue, Why: epicNotFoundWhy}
		if !errors.As(err, &ru) || *ru != *want {
			t.Fatalf("startEpicPiece = %v, want %v", err, want)
		}
		if got := ru.Error(); got != "the issue step's pipeline can't be chosen: "+epicNotFoundWhy {
			t.Errorf("error = %q, want the choice-failure form", got)
		}
		d.noteRunner(row.Item.Ref(), TaskIssue, err)
		down := d.RunnersDown()
		if len(down) != 1 || down[0].Ref != "acme/app#2" || down[0].Step != "issue" || down[0].Why != epicNotFoundWhy {
			t.Errorf("RunnersDown = %+v, want acme/app#2's issue step with %q", down, epicNotFoundWhy)
		}
		if recs := d.snapshot(); len(recs) != 0 {
			t.Errorf("started %d runs, want none (no fallback)", len(recs))
		}
	})
}

// FR-009 (epic-pipeline-routing): a piece's own labels never pick its
// pipeline, and neither does the supervisor — the hub is the only
// resolver (design D2). A piece issue carrying `lean` while its epic
// carries no mapped label runs under the org's pipeline, or the default
// when the org names none, never the label's; and the supervisor's
// retry verdict — the one piece answer that starts another run, and one
// whose schema names no pipeline — restarts the piece the same way.
func TestPipelineFor_PieceLabelsIgnored(t *testing.T) {
	for _, tc := range []struct {
		name     string
		org      map[string]string
		pipeline string
		why      string
	}{
		{"org wins", map[string]string{"acme": "agent-heavy"}, "agent-heavy", "org:acme → agent-heavy"},
		{"default wins", nil, config.DefaultPipeline, config.DefaultPipeline},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := pipelineDispatcher(t)
			// lean is mapped, and its pipeline is defined and runnable,
			// so a piece label that (wrongly) routed would name it.
			d.opts.Epics.Pipelines["agent-heavy"] = config.Pipeline{"issue": "agent", "ci": "agent"}
			d.opts.Epics.Pipelines["labelled"] = config.Pipeline{"issue": "claude", "ci": "claude"}
			d.opts.Epics.Labels = map[string]string{"lean": "labelled"}
			d.opts.Epics.Pipeline = tc.org
			// The epic carries no label; withEpic counts its labels as read.
			withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))

			piece := model.Item{Kind: model.KindIssue, Repo: "acme/app", Num: 2, Labels: []string{"lean"}}
			e, _, _ := d.pieceEpic(PlanRow{Item: piece, Epic: "acme/app#100"})
			name, p, why, ok := d.epicPipeline(e, piece.Repo)
			if name != tc.pipeline || why != tc.why || !ok {
				t.Errorf("epicPipeline = %q, %q, %v, want %q, %q, true", name, why, ok, tc.pipeline, tc.why)
			}
			run, err := d.stepTask(name, p, why, ok, config.StepIssue, piece)
			if err != nil || run != TaskIssue {
				t.Errorf("stepTask = %q, %v, want the plain %s task on agent", run, err, config.StepIssue)
			}
		})
	}

	// The supervisor's retry verdict restarts the piece through the same
	// hub resolution: the piece still carries `lean`, the restart goes
	// the org pipeline's way — opencode, which waits on the checkout —
	// and never asks the label's lean runner. A label that (wrongly)
	// routed would leave the piece's issue step in RunnersDown: claude's
	// machines name no dispatch machine.
	t.Run("supervisor retry keeps the org pipeline", func(t *testing.T) {
		f := &fakeSupervisor{answers: [][]byte{
			verdictJSON("retry", "The tests need a database.", "Start the test database first."),
		}}
		d := pipelineDispatcher(t)
		d.opts.Supervisor = config.SupervisorConfig{Enabled: true, Mode: "propose", TimeoutSecs: 30}
		d.supervisorRun = f.run
		d.opts.Epics.Pipeline = map[string]string{"acme": "agent-heavy"}
		d.opts.Epics.Pipelines["agent-heavy"] = config.Pipeline{"issue": "agent", "ci": "agent"}
		d.opts.Epics.Pipelines["labelled"] = config.Pipeline{"issue": "claude", "ci": "claude"}
		d.opts.Epics.Labels = map[string]string{"lean": "labelled"}
		claude := d.opts.Agents["claude"]
		claude.Machines = []string{"lap9"}
		d.opts.Agents["claude"] = claude
		now := time.Now()
		withEpic(d, now.Add(-time.Hour), node(2, epic.NodeReady))
		run := pieceRun(d, "acme/app#2", now.Add(-10*time.Minute), now.Add(-time.Minute), "done?")
		checkedAt(d, now)
		d.epicPass()
		if rep := verdict(t, d, "acme/app#2"); rep.Verdict != epic.VerdictRetry {
			t.Fatalf("verdict = %+v, want retry", rep)
		}

		piece := model.Item{Kind: model.KindIssue, Repo: "acme/app", Num: 2, Labels: []string{"lean"}}
		msgs := strings.Join(d.AutoDispatch(context.Background(), []model.Item{piece}), "\n")
		if !strings.Contains(msgs, "no checkout of acme/app") {
			t.Errorf("msgs = %s, want the org pipeline's opencode start (no checkout)", msgs)
		}
		if down := d.RunnersDown(); len(down) != 0 {
			t.Errorf("RunnersDown = %+v, want none: the label's lean runner was never asked", down)
		}
		if recs := d.snapshot(); len(recs) != 1 {
			t.Errorf("started %d runs, want only the reviewed one", len(recs))
		}
		if r := rowsByRef(d.Plan([]model.Item{piece}, []Run{run}))["acme/app#2"]; r.Stage.Kind != StageWait {
			t.Errorf("row = %+v, want waiting on the checkout", r.Stage)
		}
	})
}

// Lean runs on a piece count as its runs: two without a PR use up
// max_runs, and a live one holds the epic's active slot.
func TestPipeline_LeanRunsCount(t *testing.T) {
	d := pipelineDispatcher(t)
	now := time.Now()
	withEpic(d, now.Add(-time.Hour), node(2, epic.NodeReady), node(3, epic.NodeReady))
	ended := now.Add(-2 * epicRetryAfter)
	lean := func(start time.Time) Run {
		return Run{ID: start.String(), Task: TaskIssue, Agent: "claude", Harness: HarnessLean, Ref: "acme/app#2",
			Status: RunFailed, StartedAt: start, FinishedAt: &ended}
	}
	runs := []Run{lean(now.Add(-30 * time.Minute)), lean(now.Add(-50 * time.Minute))}
	if r := rowsByRef(d.Plan(nil, runs))["acme/app#2"]; r.Stage != (Stage{Kind: StageNeedsYou, Task: TaskIssue, Reason: "epic: 2 runs, still no PR"}) {
		t.Errorf("two lean runs: %+v", r.Stage)
	}
	live := Run{ID: "live", Task: TaskIssue, Agent: "claude", Harness: HarnessLean, Ref: "acme/app#2", Status: RunRunning, StartedAt: now}
	rows := rowsByRef(d.Plan(nil, []Run{live}))
	if r := rows["acme/app#2"]; r.Stage.Kind != StageRunning {
		t.Errorf("live lean run: %+v", r.Stage)
	}
	if r := rows["acme/app#3"]; r.Stage.Reason != "epic: 1 active (max 1)" {
		t.Errorf("other piece: %+v, want waiting for the slot", r.Stage)
	}
	// And they spend the epic's run budget.
	d.opts.Epics.MaxTotalRuns = 2
	if r := rowsByRef(d.Plan(nil, runs))["acme/app#3"]; r.Stage.Reason != "epic: run budget spent (2/2 runs)" {
		t.Errorf("budget: %+v, want spent by the lean runs", r.Stage)
	}
}

// A piece on the default pipeline still starts on opencode, and its record
// names the epic, the pipeline and why it was chosen, with no lean prompt.
func TestPipeline_OpencodePieceTagged(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	bin := t.TempDir()
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeExec(t, filepath.Join(bin, "opencode"), "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 'opencode 1.2.3'; fi\nexit 0\n")
	ocOnce, ocBin = sync.Once{}, ""
	t.Cleanup(func() { ocOnce, ocBin = sync.Once{}, "" })
	upstream, _ := setupClone(t)
	root := t.TempDir()
	ghwsCheckout(t, root, "acme@a", upstream, "app")
	ix, err := ghws.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	d := newTestDispatcher(t, "refuse")
	d.opts.Runner, d.opts.Root, d.opts.LocalIndex = "local", root, ix
	d.opts.Tasks = map[string]config.TaskConfig{"issue": {Command: "/uf.triage-issue {num}"}}
	d.opts.Epics = config.EpicsConfig{MaxActive: 1, MaxRuns: 2}
	d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) { return nil, nil }
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))

	msgs := d.AutoDispatch(context.Background(), nil)
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "epic acme/app#100: started acme/app#2 → ") {
		t.Fatalf("msgs = %v", msgs)
	}
	got := waitRun(t, d)
	if got.Agent != "" || got.Epic != "acme/app#100" || got.Pipeline != config.DefaultPipeline || got.PipelineReason != "default" || got.Prompt != "" {
		t.Errorf("record = agent %q epic %q pipeline %q (%q) prompt %q, want opencode under the default pipeline", got.Agent, got.Epic, got.Pipeline, got.PipelineReason, got.Prompt)
	}
}

// A lean piece's note carries the epic's context and the resume note,
// stays under its cap, and names no tool.
func TestPieceNote(t *testing.T) {
	when := time.Now()
	n := node(2, epic.NodeReady)
	n.Phase = "phase 1"
	e := epic.Epic{Ref: "acme/app#100", Title: "The epic", Approved: &when,
		Plan:    &epic.Plan{ID: "p1", Nodes: []epic.Node{n}, Rules: []string{"Never weaken a guard.", "Keep promotion human"}},
		Reports: []epic.Report{{Piece: n.Ref, Verdict: epic.VerdictRetry, Why: "The migration hadn't run.", Hint: "Run the migration first."}}}
	note := pieceNote(e, n, " A previous run of this issue left its work in this checkout.")
	for _, want := range []string{
		"This issue is a piece of epic acme/app#100 (The epic), phase 1. Do only this issue;",
		"Don't edit epic acme/app#100's body to record progress",
		"the supervisor's read: The migration hadn't run. This time: Run the migration first.",
		"- Never weaken a guard\n- Keep promotion human",
		"\n\nA previous run of this issue left its work in this checkout.",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("note lacks %q:\n%s", want, note)
		}
	}
	if err := nameguard.Check("unbound-force/x", note); err != nil {
		t.Errorf("note names the tool: %v", err)
	}
	e.Plan.Rules = []string{strings.Repeat("x", 2*pieceNoteMax)}
	if long := pieceNote(e, n, ""); len([]rune(long)) > pieceNoteMax+len("\n[… cut]") || !strings.HasSuffix(long, "[… cut]") {
		t.Errorf("a long note isn't cut: %d runes", len([]rune(long)))
	}
}

// The supervisor's brief on a lean run says so and gives its result, and
// each run keeps its own verdict past the next review.
func TestPipeline_LeanRunReview(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{
		verdictJSON("retry", "The tests need a database.", "Start the test database first."),
		verdictJSON("human", "Only a person can pick the schema.", ""),
	}}
	d := supervisedDispatcher(t, "propose", f)
	d.opts.Epics = config.EpicsConfig{MaxActive: 2, MaxRuns: 3}
	now := time.Now()
	withEpic(d, now.Add(-time.Hour), node(4, epic.NodeReady))
	leanRun := func(started, ended time.Time) Record {
		zero := 1
		rec := Record{Task: TaskIssue, Agent: "claude", Harness: HarnessLean, Result: "failed", FailReason: "tests need a database",
			Ref: "acme/app#4", Repo: "acme/app", Machine: "lap1", Workspace: "app@oak", StartedAt: started, FinishedAt: &ended, ExitCode: &zero}
		d.mu.Lock()
		d.records = append(d.records, rec)
		d.mu.Unlock()
		return rec
	}
	first := leanRun(now.Add(-10*time.Minute), now.Add(-time.Minute))
	checkedAt(d, now)
	d.epicPass()
	if rep := verdict(t, d, "acme/app#4"); rep.Verdict != epic.VerdictRetry {
		t.Fatalf("report = %+v", rep)
	}
	brief := f.calls()[0].Prompt
	for _, s := range []string{"gh-hud started a headless claude agent on it", "- result: failed", "- failure: tests need a database"} {
		if !strings.Contains(brief, s) {
			t.Errorf("brief lacks %q:\n%s", s, brief)
		}
	}
	second := leanRun(now.Add(-time.Minute/2), now.Add(-time.Second))
	checkedAt(d, time.Now())
	d.epicPass()
	if rep := verdict(t, d, "acme/app#4"); rep.Verdict != epic.VerdictHuman {
		t.Fatalf("report = %+v", rep)
	}
	got := map[string]Record{}
	for _, r := range d.snapshot() {
		got[runID(r)] = r
	}
	if r := got[runID(first)]; r.PieceVerdict != "retry" || r.PieceVerdictWhy != "The tests need a database." {
		t.Errorf("first run kept %q %q, want retry", r.PieceVerdict, r.PieceVerdictWhy)
	}
	if r := got[runID(second)]; r.PieceVerdict != "human" {
		t.Errorf("second run kept %q, want human", r.PieceVerdict)
	}
}

// A lean piece starts as issue@claude in a real checkout: its prompt
// carries the epic's context and no plan file, and its record names the
// epic, the pipeline, why it was chosen, and the prompt.
func TestPipeline_LeanPieceStarts(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	out := t.TempDir()
	d, _ := leanDispatcher(t, `for a in "$@"; do printf '%s\n' "$a"; done >`+out+`/argv
printf '%s\n' '`+leanDone+`'
`)
	upstream, _ := setupClone(t)
	root := t.TempDir()
	ghwsCheckout(t, root, "acme@a", upstream, "app")
	ix, err := ghws.Discover(root)
	if err != nil {
		t.Fatal(err)
	}
	d.opts.Root, d.opts.LocalIndex = root, ix
	d.opts.Tasks = queueTasks()
	d.opts.Tasks["issue"] = config.TaskConfig{Command: "/uf.run-pipeline-plan #{num}"}
	d.opts.Epics = leanPipeline()
	d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Orgs: []string{"acme"}, PermissionMode: "auto"}}
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))

	msgs := d.AutoDispatch(context.Background(), nil)
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "epic acme/app#100: started acme/app#2 → ") {
		t.Fatalf("msgs = %v", msgs)
	}
	got := waitRun(t, d)
	if got.Agent != "claude" || got.Task != TaskIssue || got.Epic != "acme/app#100" || got.Pipeline != "lean-build" || got.PipelineReason != "org:acme → lean-build" {
		t.Errorf("record = agent %q task %q epic %q pipeline %q (%q)", got.Agent, got.Task, got.Epic, got.Pipeline, got.PipelineReason)
	}
	if !regexp.MustCompile(`^issue\.md\+piece@[0-9a-f]{8}$`).MatchString(got.Prompt) {
		t.Errorf("prompt id = %q", got.Prompt)
	}
	argv, _ := os.ReadFile(filepath.Join(out, "argv"))
	for _, want := range []string{"Resolve https://github.com/acme/app/issues/2", "This issue is a piece of epic acme/app#100 (The epic)", "- Never weaken a guard"} {
		if !strings.Contains(string(argv), want) {
			t.Errorf("argv lacks %q:\n%s", want, argv)
		}
	}
	if strings.Contains(string(argv), epicPlanDir) {
		t.Errorf("the prompt names a plan file:\n%s", argv)
	}
}

// A fullsend piece's run names the epic, the pipeline and why it was
// chosen on every surface the run stores hold — the record the start
// returns, the persisted fullsendRun, and the Run the epic rows and Runs
// listing count (lean-epic-runner FR-011, epic-pipeline-routing FR-008).
// The label picks fullsend in a lean org, the change's headline case, and
// the piece isn't held at triage, so it starts.
func TestPipeline_FullsendPieceTagged(t *testing.T) {
	d := pipelineDispatcher(t)
	g := &commentGitHub{}
	d.ghMutate = g.mutate
	d.ghQuery = func(_ context.Context, q string, out any) error {
		if q == "query { viewer { id } }" {
			return json.Unmarshal([]byte(`{"viewer":{"id":"U_me"}}`), out)
		}
		if !strings.Contains(q, "issueOrPullRequest") {
			return errors.New("test: GitHub isn't reachable")
		}
		return json.Unmarshal([]byte(`{"repository":{"issueOrPullRequest":{"id":"I_1"}}}`), out)
	}
	d.opts.Epics.Pipelines["full-build"] = config.Pipeline{"issue": "fullsend"}
	d.opts.Epics.Labels = map[string]string{"full": "full-build"}
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
	d.epics[0].Labels = []string{"full"}

	// The label routes the piece to fullsend, so no gate holds it: it's
	// next, and its start posts /fs-code rather than leaning on claude.
	row := rowsByRef(d.Plan(nil, nil))["acme/app#2"]
	if row.Stage.Kind != StageNext {
		t.Fatalf("the piece's stage = %+v, want next", row.Stage)
	}
	rec, err := d.startEpicPiece(context.Background(), row)
	if err != nil {
		t.Fatalf("startEpicPiece: %v", err)
	}
	if rec.Machine != fullsendMachine || rec.Epic != "acme/app#100" ||
		rec.Pipeline != "full-build" || rec.PipelineReason != "label:full → full-build" {
		t.Errorf("record = machine %q epic %q pipeline %q (%q), want fullsend under the label's pipeline",
			rec.Machine, rec.Epic, rec.Pipeline, rec.PipelineReason)
	}
	if len(g.bodies) != 1 || !strings.HasPrefix(g.bodies[0], "/fs-code\n") {
		t.Errorf("posted %v", g.bodies)
	}
	// The persisted run carries the same fields.
	d.mu.Lock()
	var f fullsendRun
	stored := len(d.fullsend)
	if stored > 0 {
		f = d.fullsend[stored-1]
	}
	d.mu.Unlock()
	if stored != 1 || f.Epic != "acme/app#100" || f.Pipeline != "full-build" || f.PipelineReason != "label:full → full-build" {
		t.Errorf("the stored fullsendRun = %+v (%d stored), want the epic, the pipeline and its reason", f, stored)
	}
	// And so does the Run the stores surface, before and after a restart.
	runs := d.fullsendRuns()
	if len(runs) != 1 || runs[0].Epic != "acme/app#100" || runs[0].Pipeline != "full-build" || runs[0].PipelineReason != "label:full → full-build" {
		t.Errorf("fullsendRuns = %+v, want the epic, the pipeline and its reason", runs)
	}
	d2, err := New(Options{Root: t.TempDir(), StateDir: d.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	if rs := d2.fullsendRuns(); len(rs) != 1 || rs[0].Epic != "acme/app#100" || rs[0].Pipeline != "full-build" || rs[0].PipelineReason != "label:full → full-build" {
		t.Errorf("reloaded = %+v, want the epic, the pipeline and its reason", rs)
	}
}

// FR-006 (epic-pipeline-routing): every fullsend gate reads the epic's
// label-aware pipeline choice, the same one the start makes. A label that
// routes the epic's pieces to fullsend in a lean org holds a triage-held
// piece for fullsend's answer — the auto pass starts nothing and posts
// nothing — and fullsend keeps its coder-bot PR: the case gate opens on
// it. The org runner alone would have said lean and let gh-hud's agents
// at the piece.
func TestFullsendGates_LabelToFullsendInLeanOrg(t *testing.T) {
	d := pipelineDispatcher(t)
	g := &commentGitHub{}
	d.ghMutate = g.mutate
	d.opts.Epics.Pipelines["full-build"] = config.Pipeline{"issue": "fullsend"}
	d.opts.Epics.Labels = map[string]string{"full": "full-build"}
	d.opts.Supervisor = config.SupervisorConfig{Enabled: true, Mode: "propose"}
	held := node(2, epic.NodeReady)
	held.Labels, held.LabelsKnown = []string{labelNeedsInfo}, true
	held.PR = 40
	withEpic(d, time.Now(), held)
	d.epics[0].Labels = []string{"full"}

	rows := rowsByRef(d.Plan(nil, nil))
	r := rows["acme/app#2"]
	want := Stage{Kind: StageNeedsYou, Task: TaskIssue,
		Reason: "epic: " + pieceTriageHold(model.Item{Labels: []string{labelNeedsInfo}})}
	if r.Stage != want {
		t.Errorf("held piece stage = %+v", r.Stage)
	}
	if r.Pipeline != "full-build" || r.PipelineReason != "label:full → full-build" {
		t.Errorf("held row pipeline = %q (%q)", r.Pipeline, r.PipelineReason)
	}
	msgs := d.AutoDispatch(context.Background(), nil)
	if len(msgs) != 1 || !strings.HasPrefix(msgs[0], "auto stopped on acme/app#2 at issue (epic: fullsend's triage asked for information") {
		t.Errorf("auto pass said %v", msgs)
	}
	if len(g.bodies) != 0 {
		t.Errorf("posted %v", g.bodies)
	}

	stuck := coderPR(func(it *model.Item) { it.Labels = []string{"needs-human"}; it.Merge = "⚠️" })
	d.updateTrain([]model.Item{stuck})
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Kind != CaseFullsend || cs[0].Check != "needs-human" || cs[0].PR != 40 || cs[0].Stamp != coderHead+"|needs-human" {
		t.Fatalf("cases = %+v", cs)
	}
	if !d.fullsendOwnsPR(coderPR(nil)) {
		t.Error("fullsend doesn't own its coder-bot PR on a full-labeled piece")
	}
	// A PR no approved epic claims answers to the org runner alone, and
	// acme's is lean: gh-hud's agents keep it.
	stray := coderPR(func(it *model.Item) { it.Num, it.NodeID = 99, "PR_99" })
	if d.fullsendOwnsPR(stray) {
		t.Error("fullsend owns a PR no epic claims in a lean org")
	}
}

// FR-006 (epic-pipeline-routing), the other way round: a label that routes
// an epic's pieces off fullsend frees them from fullsend's gates in a
// fullsend org. A needs-info piece is not held for a fullsend answer, the
// unknown-labels placement wait stands instead of being skipped, no case
// opens on the coder-bot PR, and gh-hud's agents keep it — while a PR no
// epic claims still answers to the org runner: fullsend's.
func TestFullsendGates_LabelToLeanInFullsendOrg(t *testing.T) {
	d, _ := fullsendDispatcher(t)
	d.opts.Epics.Pipelines = map[string]config.Pipeline{"lean-build": {"issue": "claude", "ci": "claude"}}
	d.opts.Epics.Labels = map[string]string{"lean": "lean-build"}
	d.opts.Epics.MaxActive = 2
	d.opts.Supervisor = config.SupervisorConfig{Enabled: true, Mode: "propose"}
	d.opts.Runner = "herdr"
	d.opts.Machines = []Machine{{Name: "lap1", Max: 2, Enabled: true, ExcludeLabels: []string{"v2"}}}
	tri := node(2, epic.NodeReady)
	tri.Labels, tri.LabelsKnown = []string{labelNeedsInfo}, true
	tri.PR = 40
	withEpic(d, time.Now(), tri, node(3, epic.NodeReady))
	d.epics[0].Labels = []string{"lean"}

	rows := rowsByRef(d.Plan(nil, nil))
	if r := rows["acme/app#2"]; r.Stage != (Stage{Kind: StageNext, Task: TaskIssue}) {
		t.Errorf("needs-info piece held for fullsend anyway: %+v", r.Stage)
	} else if r.Pipeline != "lean-build" || r.PipelineReason != "label:lean → lean-build" {
		t.Errorf("row pipeline = %q (%q)", r.Pipeline, r.PipelineReason)
	}
	if r := rows["acme/app#3"]; r.Stage != (Stage{Kind: StageWait, Task: TaskIssue, Reason: labelsUnknownWhy}) {
		t.Errorf("unknown labels: %+v", r.Stage)
	}
	if d.fullsendOwnsPR(coderPR(nil)) {
		t.Error("fullsend owns a PR whose epic runs lean")
	}
	stuck := coderPR(func(it *model.Item) { it.Labels = []string{"needs-human"}; it.Merge = "⚠️" })
	d.updateTrain([]model.Item{stuck})
	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("cases = %+v", cs)
	}
	stray := coderPR(func(it *model.Item) { it.Num, it.NodeID = 99, "PR_99" })
	if !d.fullsendOwnsPR(stray) {
		t.Error("fullsend doesn't own a stray coder-bot PR in a fullsend org")
	}
}

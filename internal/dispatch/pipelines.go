package dispatch

// Pipelines (openspec/changes/lean-epic-runner): a runner per step for an
// approved epic's pieces and their PRs. The issue step is started by
// startEpicPiece, a piece's PR steps by startPieceStep. A step whose
// runner can't run fails with a runnerUnavailableError, which pauses the
// row as needing you and raises an alert (RunnersDown), and never falls
// back to another runner.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// pieceNoteMax bounds a lean piece's context note, so a long rule list
// can't crowd out the prompt.
const pieceNoteMax = 4000

// runnerUnavailableError is a step that didn't start because its runner
// can't run: the agent isn't configured, doesn't take the step or cover
// the repo, the step is invalid, or no machine can run the agent — or
// the pipeline choice itself failed (a mapped label no
// [pipelines.<name>] defines, two that conflict, epic labels no refresh
// has confirmed, or an epic that can't be found). Error() names the
// runner that can't run; a choice that failed names no runner — no
// pipeline was chosen to name — so it says the pipeline can't be
// chosen, rather than quote an empty runner that would read as one
// literally named "".
type runnerUnavailableError struct {
	Step, Runner, Why string
}

func (e *runnerUnavailableError) Error() string {
	if e.Runner == "" {
		return fmt.Sprintf("the %s step's pipeline can't be chosen: %s", e.Step, e.Why)
	}
	return fmt.Sprintf("the %s step's runner %q can't run: %s", e.Step, e.Runner, e.Why)
}

// RunnerDown is a pipeline step that didn't start because its runner
// can't run; the hub alerts once per Ref, Step and Why. Runner is empty
// when the pipeline choice itself failed — no pipeline was named — and
// the hub's alert says the choice failed rather than quote a runner "".
type RunnerDown struct {
	Ref, Step, Runner, Why string
}

// epicNotFoundWhy is why no pipeline can be picked for a piece whose
// epic no approved epic answers to: its labels can't be read, so the
// start fails closed — alert, needs-you row, no fallback — rather than
// fall back to the org or the default (epic-pipeline-routing FR-006).
const epicNotFoundWhy = "epic not found"

// epicPipeline is the pipeline a piece of the approved epic e runs under
// in repo, its name, and why it was chosen — "label:<label> →
// <pipeline>", "org:<org> → <pipeline>" or "default" — or, when ok is
// false, why the choice failed, with nothing tried instead: no approved
// epic answers to the piece (e nil), no check has confirmed its labels
// (a label may have come or gone unread, so [epics.labels] can't be
// trusted to be empty), a mapped label names a pipeline no
// [pipelines.<name>] defines, or two mapped labels name different ones.
// It is the one place that answers "which pipeline" (design D2): the
// start and the fullsend gates resolve through it, so they can't
// disagree (epic-pipeline-routing FR-006), and a later supervisor may
// choose here, from the epic and the piece.
func (d *Dispatcher) epicPipeline(e *epic.Epic, repo string) (string, config.Pipeline, string, bool) {
	if e == nil {
		return "", nil, epicNotFoundWhy, false
	}
	if !e.LabelsKnown {
		// Routing on an unconfirmed label set would act on missing
		// information (Constitution III): the piece waits for the
		// epic's next status check instead.
		return "", nil, "epic labels not confirmed", false
	}
	return d.o().Epics.PipelineFor(e.Labels, repo)
}

// pieceRunsFullsend reports whether the issue step of a piece of the
// approved epic e in repo runs through fullsend. Every fullsend gate —
// this one, piecePipelineChoice for the plan's rows, fullsendOwnsPR,
// pieceEpicLocked — resolves the same label-aware choice the start
// makes (epic-pipeline-routing FR-006), so a piece the gates hold is
// the piece the start would send there; a choice that failed fails
// closed: not fullsend's.
func (d *Dispatcher) pieceRunsFullsend(e *epic.Epic, repo string) bool {
	_, p, _, ok := d.epicPipeline(e, repo)
	return ok && config.PipelineRunner(p, config.StepIssue) == config.RunnerFullsend
}

// piecePipelineChoice is the pipeline a piece row of the approved epic e
// runs under in repo — epicPipeline's name, why and ok — and whether
// that choice sends the issue step through fullsend. One resolution
// answers both the row's fullsend gate and its pipeline note
// (notePipelineChoice), so the plan build doesn't re-sort the
// [epics.labels] keys twice per row: every epicPipeline call sorts them
// (PipelineFor → labelPipeline). A choice that failed is not
// fullsend's, and names no pipeline for the note.
func (d *Dispatcher) piecePipelineChoice(e *epic.Epic, repo string) (name, why string, ok, viaFullsend bool) {
	name, p, why, ok := d.epicPipeline(e, repo)
	return name, why, ok, ok && config.PipelineRunner(p, config.StepIssue) == config.RunnerFullsend
}

// notePipeline fills row's Pipeline and PipelineReason — rendered
// "pipeline (reason)" in the plan tab (epic-pipeline-routing FR-008) —
// for a row that runs under e's pipeline. A choice that failed
// fills neither: the row's stage and the runner-unavailable alert carry
// why, and no fallback pipeline is tried.
func (d *Dispatcher) notePipeline(row *PlanRow, e *epic.Epic, it model.Item) {
	name, _, why, ok := d.epicPipeline(e, it.Repo)
	notePipelineChoice(row, name, why, ok)
}

// notePipelineChoice notes a pipeline choice the caller already
// resolved, so a row that reads the choice twice — the fullsend gate
// and the note — resolves it once: every resolution re-sorts the
// [epics.labels] keys (PipelineFor → labelPipeline).
func notePipelineChoice(row *PlanRow, name, why string, ok bool) {
	if ok {
		row.Pipeline, row.PipelineReason = name, why
	}
}

// notePiecePipeline fills row's Pipeline and PipelineReason when it is a
// piece's PR — one whose steps run under its epic's pipeline — so its
// plan row says which one. es are the approved epics the plan build
// resolved once for all its rows. A plain PR's row runs no epic
// pipeline.
func (d *Dispatcher) notePiecePipeline(row *PlanRow, it model.Item, es []epic.Epic) {
	e, ok := piecePRIn(it, es)
	if !ok {
		return
	}
	d.notePipeline(row, e, it)
}

// noteEpicPipeline fills e's Pipeline and PipelineReason — rendered
// "pipeline (reason)" in gh-hud epic list and the Plan tab
// (epic-pipeline-routing FR-008) — from the config and the epic's
// confirmed labels, so a client can show them without the config. The
// epic's own repo stands in for the org a piece looks up by its own
// repo; the label choice, which is what [epics.labels] is about, reads
// no repo at all. Like a plan row's, a choice that failed fills
// neither field: the plan's rows and the runner-unavailable alert say
// why instead, and no fallback ran. Labels no check has confirmed pick
// nothing — routing on them would act on missing information
// (Constitution III).
func (d *Dispatcher) noteEpicPipeline(e *epic.Epic) {
	if !e.LabelsKnown {
		return
	}
	repo, _, _ := epic.ParseRef(e.Ref)
	if name, _, why, ok := d.o().Epics.PipelineFor(e.Labels, repo); ok {
		e.Pipeline, e.PipelineReason = name, why
	}
}

// stepTask is the task that runs step on it under p: the step itself for
// "agent", the lean task for an agent's name. why is why the pipeline
// choice failed, when ok is false. An invalid step, or one whose agent
// can't take it here, is a runnerUnavailableError too.
func (d *Dispatcher) stepTask(name string, p config.Pipeline, why string, ok bool, step string, it model.Item) (Task, error) {
	if !ok {
		return "", &runnerUnavailableError{Step: step, Runner: name, Why: why}
	}
	r := config.PipelineRunner(p, step)
	switch {
	case r == config.RunnerAgent:
		return Task(step), nil
	case r == config.RunnerFullsend:
		return "", &runnerUnavailableError{Step: step, Runner: r, Why: "fullsend runs only the issue step"}
	case step == config.StepReview:
		return "", &runnerUnavailableError{Step: step, Runner: r, Why: "review always runs on " + config.RunnerAgent}
	}
	lean := Task(step + "@" + r)
	if _, err := d.leanFor(lean, it); err != nil {
		return "", &runnerUnavailableError{Step: step, Runner: r, Why: err.Error()}
	}
	return lean, nil
}

// leanRunnable refuses a lean task when no machine its agent may run on
// has claude installed and logged in. Busy machines pass: the step then
// waits for a slot like any other.
func (d *Dispatcher) leanRunnable(ctx context.Context, task Task) error {
	agent := taskAgent(task)
	cfg := d.o().Agents[agent]
	var whys []string
	for _, m := range d.placementMachines() {
		if !cfg.RunsOn(machineLabel(m)) {
			continue
		}
		err := d.leanReadyOn(ctx, m)
		if err == nil {
			return nil
		}
		whys = append(whys, machineLabel(m)+": "+err.Error())
	}
	why := fmt.Sprintf("no machine in [agents.%s] machines is a dispatch machine", agent)
	if len(whys) > 0 {
		why = strings.Join(whys, "; ")
	}
	return &runnerUnavailableError{Step: string(TaskBase(task)), Runner: agent, Why: why}
}

// piecePR is the approved epic a PR is a piece's PR of: the PR of one of
// its nodes, in the same repo. The epic comes back with it, so callers
// that go on to resolve its pipeline (startPieceStep, fullsendOwnsPR)
// don't look it up a second time. It resolves the approved epics per
// call, which suits a once-per-event caller; a pass that asks per row
// (Plan) resolves them once and scans with piecePRIn.
func (d *Dispatcher) piecePR(it model.Item) (*epic.Epic, bool) {
	return piecePRIn(it, d.approvedEpics())
}

// piecePRIn is piecePR against approved epics the caller already
// resolved, so one plan build scans every row against one pass instead
// of deep-cloning the epic state per row. The epics are deep clones
// (Epics clones), and every caller only reads the one it gets back.
func piecePRIn(it model.Item, es []epic.Epic) (*epic.Epic, bool) {
	if it.Kind != model.KindPR {
		return nil, false
	}
	for i := range es {
		for _, n := range es[i].Plan.Nodes {
			if repo, _, ok := epic.ParseRef(n.Ref); ok && n.PR == it.Num && strings.EqualFold(repo, it.Repo) {
				return &es[i], true
			}
		}
	}
	return nil, false
}

// isPieceStep reports whether the auto pass starts task on it through
// its epic's pipeline: a PR step on a piece's PR.
func (d *Dispatcher) isPieceStep(task Task, it model.Item) bool {
	if !slices.Contains(config.PipelineSteps, string(task)) || task == TaskIssue {
		return false
	}
	_, ok := d.piecePR(it)
	return ok
}

// startPieceStep starts a PR step on a piece's PR with the runner its
// epic's pipeline names, and tags the run with the epic, the pipeline
// and why it was chosen.
func (d *Dispatcher) startPieceStep(ctx context.Context, task Task, it model.Item) (Record, error) {
	e, _ := d.piecePR(it)
	name, p, why, ok := d.epicPipeline(e, it.Repo)
	run, err := d.stepTask(name, p, why, ok, string(task), it)
	if err != nil {
		return Record{}, err
	}
	if taskAgent(run) != "" {
		if err := d.leanRunnable(ctx, run); err != nil {
			return Record{}, err
		}
	}
	rec, err := d.Dispatch(ctx, run, it, true)
	if err != nil {
		return rec, err
	}
	return d.tagRun(rec, e.Ref, name, why), nil
}

// startLeanPiece starts a piece's issue step as the lean task run, with
// the epic's context in its prompt's note and no plan file.
func (d *Dispatcher) startLeanPiece(ctx context.Context, e epic.Epic, n epic.Node, row PlanRow, run Task, pipeline, reason string) (Record, error) {
	if err := d.leanRunnable(ctx, run); err != nil {
		return Record{}, err
	}
	if row.labelsUnknown && d.placesByLabel() {
		return Record{}, fmt.Errorf("%s: %s", row.Item.Ref(), labelsUnknownWhy)
	}
	rec, err := d.dispatchWith(ctx, run, row.Item, true, func(_ context.Context, m Machine, co ghws.Checkout) ([]string, error) {
		return []string{pieceNote(e, n, d.resumeNote(m, co.Dir, row.Item.Ref()))}, nil
	})
	if err != nil {
		return rec, err
	}
	return d.tagRun(rec, e.Ref, pipeline, reason), nil
}

// leanNote is a lean run's prompt note from its dispatch arguments: the
// one argument a piece's start passes (startLeanPiece), else "".
func leanNote(args []string) string {
	if len(args) == 1 {
		return args[0]
	}
	return ""
}

// pieceFacts is what every runner tells a piece's run about its epic:
// fullsend's comment, the plan file and the lean note each render it.
type pieceFacts struct {
	epic, title, phase string
	// retry: the last run got a retry verdict; retryOn is where it ran,
	// retryWhy and hint the supervisor's read, without a final period.
	retry                   bool
	retryOn, retryWhy, hint string
	// rules are the epic's rules on one line each without a final
	// period; rawRules keep it.
	rules, rawRules []string
}

// pieceContext is what every runner tells a piece's run about its epic.
func pieceContext(e epic.Epic, n epic.Node) pieceFacts {
	f := pieceFacts{epic: e.Ref, title: oneLine(e.Title), phase: oneLine(n.Phase)}
	if rep, ok := e.Report(n.Ref); ok && rep.Verdict == epic.VerdictRetry {
		f.retry, f.retryOn = true, rep.On
		f.retryWhy = strings.TrimSuffix(oneLine(rep.Why), ".")
		f.hint = strings.TrimSuffix(oneLine(rep.Hint), ".")
	}
	if e.Plan != nil {
		for _, r := range e.Plan.Rules {
			f.rawRules = append(f.rawRules, oneLine(r))
			f.rules = append(f.rules, strings.TrimSuffix(oneLine(r), "."))
		}
	}
	return f
}

// pieceNote is a lean piece's prompt note: the epic's context, then
// resume, the resume note for its checkout. It names no tool.
func pieceNote(e epic.Epic, n epic.Node, resume string) string {
	f := pieceContext(e, n)
	var b strings.Builder
	fmt.Fprintf(&b, "This issue is a piece of epic %s (%s)", f.epic, f.title)
	if f.phase != "" {
		fmt.Fprintf(&b, ", %s", f.phase)
	}
	b.WriteString(". Do only this issue; the epic's other pieces are separate runs.")
	fmt.Fprintf(&b, " Don't edit epic %s's body to record progress: a progress comment on it is kept automatically.", f.epic)
	if f.retry {
		fmt.Fprintf(&b, " A previous run ended without a PR; the supervisor's read: %s.", f.retryWhy)
		if f.hint != "" {
			fmt.Fprintf(&b, " This time: %s.", f.hint)
		}
	}
	if len(f.rules) > 0 {
		b.WriteString("\n\nThe epic's rules, which this change must respect:\n")
		for _, r := range f.rules {
			b.WriteString("- " + r + "\n")
		}
	}
	s := strings.TrimSpace(b.String())
	if r := []rune(s); len(r) > pieceNoteMax {
		s = strings.TrimSpace(string(r[:pieceNoteMax])) + "\n[… cut]"
	}
	if resume = strings.TrimSpace(resume); resume != "" {
		s += "\n\n" + resume
	}
	return s
}

// tagRun records the epic, the pipeline a run started under, and why it
// was chosen, on the record and in the state file.
func (d *Dispatcher) tagRun(rec Record, epicRef, pipeline, reason string) Record {
	rec.Epic, rec.Pipeline, rec.PipelineReason = epicRef, pipeline, reason
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.records {
		if sameRecord(d.records[i], rec) {
			d.records[i].Epic, d.records[i].Pipeline = epicRef, pipeline
			d.records[i].PipelineReason = reason
			_ = d.saveStateLocked()
		}
	}
	return rec
}

// noteRunner keeps the step of ref that didn't start because its runner
// can't run, for RunnersDown, and forgets it once the step starts or
// fails otherwise.
func (d *Dispatcher) noteRunner(ref string, task Task, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	key := ref + "|" + string(TaskBase(task))
	var ru *runnerUnavailableError
	if !errors.As(err, &ru) {
		delete(d.runnersDown, key)
		return
	}
	if d.runnersDown == nil {
		d.runnersDown = map[string]RunnerDown{}
	}
	d.runnersDown[key] = RunnerDown{Ref: ref, Step: ru.Step, Runner: ru.Runner, Why: ru.Why}
}

// RunnersDown are the pipeline steps that last failed to start because
// their runner can't run, by ref and step.
func (d *Dispatcher) RunnersDown() []RunnerDown {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]RunnerDown, 0, len(d.runnersDown))
	for _, r := range d.runnersDown {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Ref != out[j].Ref {
			return out[i].Ref < out[j].Ref
		}
		return out[i].Step < out[j].Step
	})
	return out
}

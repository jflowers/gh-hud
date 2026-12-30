package dispatch

// Keeping fullsend's PRs moving (PLAN-fullsend.md, phase 3). In an org
// whose epic pieces run through fullsend (epic_fullsend.go), gh-hud's own
// agents don't push to the coder bot's PRs. Where fullsend stops on its
// own, gh-hud answers with a slash command, posted as you:
//
//   - A merge conflict or a red required check is the rule's to answer:
//     where gh-hud's rebase or ci step would start, it posts /fs-fix with
//     the instruction ("fix merge conflicts", or the checks failing on the
//     head) instead. fullsend's fix agent reads the CI logs itself. One
//     post per head and step; it waits fullsendFixWait for the fix, and
//     after fullsendFixRounds posts on a PR the PR is yours. Nothing posts
//     while fullsend's fix agent is answering its own review.
//   - requires-manual-review (fullsend's reviewers disagreed, or a
//     protected-path PR with a finding open; settled, it goes to the gate:
//     fullsend_settled.go) and
//     needs-human (its fix loop is near its cap) need judgment: on an epic
//     piece's PR each opens a fullsend_pr case for the supervisor. It
//     answers with a command (/fs-review, or /fs-fix with an instruction)
//     or escalates to you. A command waits for your approval, except
//     /fs-review in act mode; approving posts it.
//
// A posted command is a comment command in History, with its epic.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
)

const (
	CaseFullsend   CaseKind     = "fullsend_pr"
	DecideCommand  DecisionKind = "command"
	DecideDispatch DecisionKind = "dispatch"

	fullsendFixesName = "fullsend-fixes.json"
	// fullsendFixRounds is how many /fs-fix posts gh-hud makes on one PR
	// by rule before the PR is yours.
	fullsendFixRounds = 3
	// fullsendFixWait is how long a /fs-fix post waits for the PR's head
	// to move before the PR is yours.
	fullsendFixWait = time.Hour
	// fullsendInstructionMax is fullsend's limit on a /fs-fix instruction.
	fullsendInstructionMax = 10000

	labelNeedsHuman    = "needs-human"
	labelManualReview  = "requires-manual-review"
	labelNeedsInfo     = "needs-info"
	labelTriageBlocked = "blocked"
)

// ---------------------------------------------------------------------------
// /fs-fix by rule

// fixPost is one /fs-fix gh-hud posted on a PR by rule.
type fixPost struct {
	Ref  string    `json:"ref"`
	Task Task      `json:"task"` // the step it stands in for: rebase or ci
	Head string    `json:"head"` // the PR's head when it posted
	At   time.Time `json:"at"`
	URL  string    `json:"url,omitempty"`
}

// fixInstruction is what /fs-fix asks for in place of a step.
func fixInstruction(task Task, it model.Item) string {
	if task == TaskRebase {
		return "fix merge conflicts"
	}
	checks := mattering(it)
	what := "the failing checks"
	if len(checks) > 0 {
		what = strings.Join(checks, ", ")
	}
	return fmt.Sprintf("the required checks fail on %s: %s. Fix the failures this PR causes; for a flaky or unrelated one, say so instead of changing code.", short(it.HeadOID), what)
}

// fixStage is the stage of a step on a PR fullsend keeps going: the rebase
// and ci steps post /fs-fix; the feedback step is fullsend's.
func (d *Dispatcher) fixStage(it model.Item, st Stage) Stage {
	if st.Task != TaskRebase && st.Task != TaskCI {
		return Stage{Kind: StageWait, Task: st.Task, Reason: fullsendOwnsWhy}
	}
	if why, ok := fixLoopLive(it); ok {
		return Stage{Kind: StageWait, Task: st.Task, Reason: d.withFixRuns("fullsend: "+why, it.Ref(), it.HeadOID, it.Labels)}
	}
	posts := d.fixPostsOn(it.Ref())
	for i := len(posts) - 1; i >= 0; i-- { // the newest: the stall sweep may post again
		p := posts[i]
		if p.Head != it.HeadOID || p.Task != st.Task {
			continue
		}
		if fs, ok := d.fixRunStage(it, st.Task, p.At, "/fs-fix"); ok {
			return fs
		}
		if since := time.Since(p.At); since < fullsendFixWait {
			return Stage{Kind: StageWait, Task: st.Task, Reason: d.withFixRuns(fmt.Sprintf("posted /fs-fix %s ago; fullsend is on it", since.Round(time.Minute)), it.Ref(), it.HeadOID, it.Labels)}
		}
		return Stage{Kind: StageNeedsYou, Task: st.Task, Reason: fmt.Sprintf("fullsend's /fs-fix left the PR at %s", short(it.HeadOID))}
	}
	if len(posts) >= fullsendFixRounds {
		return Stage{Kind: StageNeedsYou, Task: st.Task, Reason: fmt.Sprintf("%d /fs-fix posts on this PR; it's yours now", len(posts))}
	}
	if why := d.fixSpent(it.Ref(), it.HeadOID); why != "" {
		return Stage{Kind: StageNeedsYou, Task: st.Task, Reason: why}
	}
	return Stage{Kind: StageNext, Task: st.Task, Reason: "/fs-fix " + clip(fixInstruction(st.Task, it), 80)}
}

// fixPostsOn are the rule's /fs-fix posts on a PR, oldest first.
func (d *Dispatcher) fixPostsOn(ref string) []fixPost {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []fixPost
	for _, p := range d.fixes {
		if p.Ref == ref {
			out = append(out, p)
		}
	}
	return out
}

// postFix posts /fs-fix in place of a rebase or ci step, as you, and
// records it.
func (d *Dispatcher) postFix(ctx context.Context, task Task, it model.Item) (Record, error) {
	if st := d.fixStage(it, Stage{Kind: StageNext, Task: task}); st.Kind != StageNext {
		return Record{}, fmt.Errorf("%s: %s", it.Ref(), st.Reason)
	}
	return d.postFixNow(ctx, task, it)
}

// postFixNow posts /fs-fix in place of a rebase or ci step and records
// it, whatever the step's stage (the stall sweep's retry).
func (d *Dispatcher) postFixNow(ctx context.Context, task Task, it model.Item) (Record, error) {
	body := "/fs-fix " + fixInstruction(task, it)
	ev, err := d.postCommand(ctx, it, "fs-fix", body)
	if err != nil {
		return Record{}, err
	}
	d.mu.Lock()
	d.fixes = append(d.fixes, fixPost{Ref: it.Ref(), Task: task, Head: it.HeadOID, At: ev.At, URL: ev.URL})
	d.saveFixesLocked()
	d.mu.Unlock()
	return Record{Task: task, Ref: it.Ref(), Repo: it.Repo, Num: it.Num, Machine: fullsendMachine, StartedAt: ev.At}, nil
}

// postCommand posts a command's comment on an item, as you, and records it
// in History with the epic the item is a piece PR of.
func (d *Dispatcher) postCommand(ctx context.Context, it model.Item, name, body string) (CommentEvent, error) {
	d.mu.Lock()
	ep := d.pieceEpicLocked(it)
	d.mu.Unlock()
	url, err := d.addComment(ctx, it, body)
	ev := CommentEvent{Name: name, Ref: it.Ref(), Text: body, URL: url, At: time.Now(), Epic: ep}
	if err != nil {
		ev.Err = err.Error()
	}
	d.recordCommentEvent(ev)
	if err != nil {
		return ev, fmt.Errorf("post %s on %s: %w", name, it.Ref(), err)
	}
	return ev, nil
}

// pieceEpicLocked is the approved epic whose fullsend piece the PR works
// on, or "". mu held. The runner gate reads that epic's own label-aware
// pipeline choice — the same one the start made (epic-pipeline-routing
// FR-006) — and fails closed: a PR whose choice can't be made isn't
// fullsend's here either.
func (d *Dispatcher) pieceEpicLocked(it model.Item) string {
	if it.Kind != model.KindPR {
		return ""
	}
	for i := range d.epics {
		e := &d.epics[i]
		if e.State != epic.StateApproved || e.Plan == nil {
			continue
		}
		for _, n := range e.Plan.Nodes {
			if repo, _, _ := epic.ParseRef(n.Ref); n.PR == it.Num && repo == it.Repo {
				if !d.pieceRunsFullsend(e, it.Repo) {
					return ""
				}
				return e.Ref
			}
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// fullsend_pr cases

// fullsendCase is an epic piece's coder-bot PR that fullsend left waiting
// for a maintainer.
type fullsendCase struct {
	Repo  string
	Num   int
	Label string // needs-human or requires-manual-review
	Epic  string
	Stamp string
}

func fullsendCaseID(repo string, num int) string {
	return caseID(CaseFullsend, repo, fmt.Sprintf("#%d", num))
}

// fullsendWaiting is the label a coder-bot PR waits on a maintainer for.
func fullsendWaiting(it model.Item) string {
	switch {
	case hasLabel(it, labelNeedsHuman):
		return labelNeedsHuman
	case hasLabel(it, labelManualReview):
		return labelManualReview
	}
	return ""
}

// fullsendCasesLocked finds the epic pieces' PRs fullsend left to a
// maintainer. mu held.
func (d *Dispatcher) fullsendCasesLocked(items []model.Item) map[string]fullsendCase {
	out := map[string]fullsendCase{}
	sup := d.o().Supervisor.Enabled
	for _, it := range items {
		// The bot check is fullsendOwnsPR's cheap arm, not its call:
		// it resolves the runner through piecePR, which would re-lock
		// the mu this holds. The runner gate is pieceEpicLocked's
		// label-aware one (FR-006).
		if !coderBotPR(it) {
			continue
		}
		ep := d.pieceEpicLocked(it)
		if ep == "" {
			continue
		}
		// Not the updated time: posting the answer updates it, and the case
		// would open again on its own comment.
		var label, stamp string
		if sup {
			label = fullsendWaiting(it)
			// fullsend's review is done and only a maintainer's approval is
			// wanted: the gate answers it, not the supervisor.
			if label == labelManualReview && d.manualSettledLocked(it) {
				label = ""
			}
			stamp = it.HeadOID + "|" + label
		}
		// Findings fullsend left to a person block the merge; the supervisor
		// answers them (fullsend_threads.go).
		if sup && label == "" && len(it.NeedsHumanThreads) > 0 {
			label, stamp = threadsCheck, threadsStamp(it)
		}
		// The gate's proposal needs no supervisor: gh-hud writes it.
		if r, _, ok := d.gateOverLocked(it); label == "" && ok && d.fixSpentLocked(it.Ref(), it.HeadOID) == "" {
			label, stamp = gateCaseCheck, gateStamp(it, r)
		}
		if label == "" {
			continue
		}
		out[fullsendCaseID(it.Repo, it.Num)] = fullsendCase{Repo: it.Repo, Num: it.Num, Label: label, Epic: ep, Stamp: stamp}
	}
	return out
}

// caseAnswer is the supervisor's answer on a fullsend_pr case.
type caseAnswer struct {
	Kind        string   `json:"kind"`    // command, dispatch or escalate
	Command     string   `json:"command"` // fs-review or fs-fix
	Task        string   `json:"task"`    // review (for kind dispatch)
	Instruction string   `json:"instruction"`
	Summary     string   `json:"summary"`
	Options     []string `json:"options"`
}

// decision checks the answer against the case and turns it into one.
func (a caseAnswer) decision(c Case) (Decision, error) {
	sum := strings.TrimSpace(a.Summary)
	switch {
	case sum == "":
		return Decision{}, errors.New("summary is empty")
	case len(sum) > 300:
		return Decision{}, fmt.Errorf("the summary is %d characters; keep it under 300", len(sum))
	}
	dec := Decision{Case: c.ID, By: supervisorAgentName, Facts: c.CaseFacts, Summary: oneLine(sum)}
	switch a.Kind {
	case string(DecideEscalate):
		if len(a.Options) > 5 {
			return Decision{}, errors.New("give at most 5 options")
		}
		dec.Kind, dec.Options = DecideEscalate, a.Options
		return dec, nil
	case string(DecideDispatch):
		task := strings.TrimSpace(a.Task)
		if task != string(TaskReview) {
			return Decision{}, fmt.Errorf("dispatch task %q isn't review", task)
		}
		dec.Kind = DecideDispatch
		dec.Command = task
		return dec, nil
	case string(DecideCommand):
	default:
		return Decision{}, fmt.Errorf("kind %q isn't command, dispatch or escalate", a.Kind)
	}
	ins := strings.TrimSpace(a.Instruction)
	dec.Kind = DecideCommand
	switch strings.TrimPrefix(a.Command, "/") {
	case "fs-review":
		if c.Check != labelManualReview {
			return Decision{}, errors.New("fs-review only answers requires-manual-review")
		}
		if ins != "" {
			return Decision{}, errors.New("fs-review takes no instruction")
		}
		dec.Command = "/fs-review"
	case "fs-fix":
		if len(ins) > fullsendInstructionMax {
			return Decision{}, fmt.Errorf("the instruction is %d bytes; fullsend takes up to %d", len(ins), fullsendInstructionMax)
		}
		dec.Command = strings.TrimSpace("/fs-fix " + ins)
	default:
		return Decision{}, fmt.Errorf("command %q isn't fs-review or fs-fix", a.Command)
	}
	return dec, nil
}

// actsAlone reports whether a command answer posts without you in act
// mode: only /fs-review, which asks fullsend's reviewers again.
func actsAlone(dec Decision) bool { return dec.Kind == DecideCommand && dec.Command == "/fs-review" }

// caseContext is the bounded context a supervisor case runs under: the
// configured timeout, or ten minutes when none is set.
func (d *Dispatcher) caseContext() (context.Context, context.CancelFunc) {
	timeout := time.Duration(d.o().Supervisor.TimeoutSecs) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	return context.WithTimeout(context.Background(), timeout)
}

// noAnswerDecision is the escalation a case files when the supervisor
// run produced no answer: it only says so, and never pretends a run
// that failed answered.
func noAnswerDecision(c Case, why string) Decision {
	return Decision{Case: c.ID, Kind: DecideEscalate, By: supervisorAgentName, Facts: c.CaseFacts,
		Summary: "the supervisor found no answer: " + why}
}

// parseCaseAnswer reads the supervisor's fenced json answer for a
// fullsend_pr case into a decision.
func parseCaseAnswer(out []byte, c Case) (Decision, error) {
	block, err := agentJSON(out)
	if err != nil {
		return Decision{}, err
	}
	var a caseAnswer
	if err := json.Unmarshal([]byte(block), &a); err != nil {
		return Decision{}, fmt.Errorf("the json block doesn't parse: %w", err)
	}
	return a.decision(c)
}

// runFullsendCase asks the supervisor about a fullsend_pr case and files
// its answer: an escalation applies at once; a command waits for you, or
// posts in act mode when it may.
func (d *Dispatcher) runFullsendCase(c Case) {
	ctx, cancel := d.caseContext()
	defer cancel()

	p := Proposal{ID: proposalID(c, time.Now()), Created: time.Now()}
	var dec Decision
	var run agentRun
	tp := d.trainSnapshot()
	it, ok := caseItem(tp, c)
	if !ok {
		p.NoAnswer, p.Note = true, "the PR isn't in the latest refresh"
		dec = noAnswerDecision(c, p.Note)
	} else {
		var err error
		run, err = d.askAgent(ctx, supKindCase, c.Repo, fmt.Sprintf("gh-hud fullsend: %s#%d", c.Repo, c.PR), fullsendBrief(c, it, tp.fullsend[c.ID].Epic, len(d.fixPostsOn(it.Ref())), d.fixRunWords(it.Ref(), it.HeadOID, it.Labels)), "fullsend-"+shortHash(c.ID), false, func(out []byte) error {
			var err error
			dec, err = parseCaseAnswer(out, c)
			return err
		})
		if err != nil {
			// supervisor-claude-backend-FR-005: a Claude harness
			// failure waits for the owner; it never falls back, files
			// nothing, and no escalation pretends the run answered.
			var cf *claudeFail
			if errors.As(err, &cf) {
				d.waitSupervisorFailure(c, cf)
				return
			}
			p.NoAnswer, p.Note = true, err.Error()
			dec = noAnswerDecision(c, clip(err.Error(), 200))
		}
	}
	p.Log, p.Usage, p.Harness = run.log, run.usage, run.harness
	p.Decision = dec
	d.applyFullsendDecision(ctx, dec, &p)
	d.fileProposal(c, p)
}

// applyFullsendDecision sets the proposal's status from the answer: an
// escalation only says so, a dispatch runs at once, and a command runs
// at once only in act mode when it may act alone. An apply that fails
// refuses the proposal with the error.
func (d *Dispatcher) applyFullsendDecision(ctx context.Context, dec Decision, p *Proposal) {
	p.Status = ProposalPending
	switch {
	case dec.Kind == DecideEscalate:
		p.Status = ProposalApplied // it only says so
	case dec.Kind == DecideDispatch:
		p.Status = ProposalApplied
		if err := d.dispatchForCase(ctx, dec); err != nil {
			p.Status, p.Note = ProposalRefused, err.Error()
		}
	case d.o().Supervisor.Mode == "act" && actsAlone(dec):
		p.Status = ProposalApplied
		if err := d.postCaseCommand(ctx, dec); err != nil {
			p.Status, p.Note = ProposalRefused, err.Error()
		}
	}
}

// caseItem is a fullsend_pr case's PR as the latest refresh has it.
func caseItem(tp *trainPlan, c Case) (model.Item, bool) {
	if tp == nil {
		return model.Item{}, false
	}
	it, ok := tp.open[fmt.Sprintf("%s#%d", c.Repo, c.PR)]
	return it, ok
}

// postCaseCommand posts a command answer, when its case is still open
// with the facts it was given for.
func (d *Dispatcher) postCaseCommand(ctx context.Context, dec Decision) error {
	tp := d.trainSnapshot()
	if tp == nil {
		return errors.New("no refresh yet")
	}
	fc, ok := tp.fullsend[dec.Case]
	if !ok {
		return fmt.Errorf("case %q is closed", dec.Case)
	}
	if fc.Stamp != dec.Facts.Stamp {
		return errors.New("the PR changed since the supervisor looked")
	}
	it, ok := tp.open[fmt.Sprintf("%s#%d", fc.Repo, fc.Num)]
	if !ok {
		return errors.New("the PR isn't in the latest refresh")
	}
	var gate gateReview
	if fc.Label == gateCaseCheck {
		d.mu.Lock()
		r, _, ok := d.gateOverLocked(it)
		d.mu.Unlock()
		if !ok || gateStamp(it, r) != fc.Stamp {
			return errors.New("uf review's state changed since the proposal")
		}
		gate = r
	}
	name := strings.TrimPrefix(strings.Fields(dec.Command)[0], "/")
	if why := d.fixSpent(it.Ref(), it.HeadOID); name == "fs-fix" && why != "" {
		return errors.New(why)
	}
	ev, err := d.postCommand(ctx, it, name, dec.Command)
	if err == nil && fc.Label == gateCaseCheck {
		d.recordGateFix(gate, ev, false) // a round, and the gate waits for fullsend
	}
	return err
}

// dispatchForCase dispatches a gate review on the case's PR: the review
// runs with --body-only --result so the gate reads the output and posts
// /fs-fix or approves. The case must still be open with the same facts.
func (d *Dispatcher) dispatchForCase(ctx context.Context, dec Decision) error {
	tp := d.trainSnapshot()
	if tp == nil {
		return errors.New("no refresh yet")
	}
	fc, ok := tp.fullsend[dec.Case]
	if !ok {
		return fmt.Errorf("case %q is closed", dec.Case)
	}
	if fc.Stamp != dec.Facts.Stamp {
		return errors.New("the PR changed since the supervisor looked")
	}
	it, ok := tp.open[fmt.Sprintf("%s#%d", fc.Repo, fc.Num)]
	if !ok {
		return errors.New("the PR isn't in the latest refresh")
	}
	switch dec.Command {
	case string(TaskReview):
	default:
		return fmt.Errorf("dispatch task %q isn't review", dec.Command)
	}
	_, err := d.startGateReview(ctx, it)
	return err
}

// fullsendCaseStage is what an epic piece's PR in a fullsend_pr case shows.
func (d *Dispatcher) fullsendCaseStage(it model.Item) (Stage, bool) {
	tp := d.trainSnapshot()
	if tp == nil {
		return Stage{}, false
	}
	id := fullsendCaseID(it.Repo, it.Num)
	fc, ok := tp.fullsend[id]
	if !ok {
		return Stage{}, false
	}
	if st, ok := tp.sup[id]; ok {
		if s, live := fullsendSupStage(st, fc.Label); live {
			return s, true
		}
	}
	return fullsendProposalStage(d.lastCaseProposal(id, fc.Stamp), fc.Label)
}

// fullsendSupStage is the stage a case shows while the supervisor works
// it: a pending answer needs you, and a run or a wait is a wait. The
// second return is false when the state has nothing live to show.
func fullsendSupStage(st supState, label string) (Stage, bool) {
	switch {
	case st.pending != nil && label == threadsCheck:
		return Stage{Kind: StageNeedsYou, Reason: "approve: " + answerWords(st.pending.Decision) + "?"}, true
	case st.pending != nil:
		return Stage{Kind: StageNeedsYou, Reason: "approve: " + clip(st.pending.Decision.Command, 120) + "?"}, true
	case st.running:
		return Stage{Kind: StageWait, Reason: "supervisor looking (" + label + ")"}, true
	case st.waiting != nil:
		return Stage{Kind: StageWait, Reason: clip(st.waiting.reason, 120)}, true
	}
	return Stage{}, false
}

// lastCaseProposal is the newest proposal for the case's current facts.
func (d *Dispatcher) lastCaseProposal(id, stamp string) *Proposal {
	d.mu.Lock()
	defer d.mu.Unlock()
	var last *Proposal
	for i := range d.proposals {
		if p := d.proposals[i]; p.Decision.Case == id && p.Decision.Facts.Stamp == stamp {
			last = &p
		}
	}
	return last
}

// applied reports whether a proposal's answer ran: you approved it, or
// it never needed approval.
func (p Proposal) applied() bool {
	return p.Status == ProposalApplied || p.Status == ProposalApproved
}

// fullsendProposalStage is the stage from the case's last proposal for
// its current facts, or from the label when there is none.
func fullsendProposalStage(last *Proposal, label string) (Stage, bool) {
	if last == nil {
		return fullsendNoProposalStage(label), true
	}
	if last.Decision.Kind == DecideEscalate {
		return Stage{Kind: StageNeedsYou, Reason: last.Decision.Summary}, true
	}
	if last.applied() {
		return fullsendAppliedStage(last, label), true
	}
	if last.Status == ProposalRejected {
		return fullsendRejectedStage(last, label), true
	}
	return Stage{Kind: StageNeedsYou, Reason: label + ": " + last.Note}, true
}

// fullsendNoProposalStage is the stage a case shows when the supervisor
// has filed nothing for its current facts.
func fullsendNoProposalStage(label string) Stage {
	if label == gateCaseCheck {
		return Stage{Kind: StageNeedsYou, Reason: fmt.Sprintf("uf review still asks for changes after %d /fs-fix rounds", gateRounds)}
	}
	return Stage{Kind: StageNeedsYou, Reason: "fullsend waits for a maintainer (" + label + ")"}
}

// fullsendAppliedStage is the stage a case shows while its answer runs.
func fullsendAppliedStage(last *Proposal, label string) Stage {
	switch {
	case label == threadsCheck:
		return Stage{Kind: StageWait, Reason: clip(last.Note, 120)}
	case last.Decision.Kind == DecideDispatch:
		return Stage{Kind: StageWait, Reason: "dispatched " + last.Decision.Command + " (supervisor)"}
	}
	return Stage{Kind: StageWait, Reason: "posted " + clip(last.Decision.Command, 80) + "; fullsend is on it"}
}

// fullsendRejectedStage is the stage a case shows when you rejected the
// supervisor's answer.
func fullsendRejectedStage(last *Proposal, label string) Stage {
	if last.Decision.By == gateProposer {
		return Stage{Kind: StageNeedsYou, Reason: "uf review: yours (you rejected another /fs-fix)"}
	}
	return Stage{Kind: StageNeedsYou, Reason: label + ": yours (you rejected the supervisor's answer)"}
}

// fullsendBrief is the supervisor's prompt for a fullsend_pr case.
func fullsendBrief(c Case, it model.Item, epicRef string, fixes int, runs string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# fullsend waits for a maintainer on %s#%d\n\n", c.Repo, c.PR)
	fmt.Fprintf(&b, "%s#%d (%s, %s) is a PR by fullsend's coder bot for a piece of the epic\n", c.Repo, c.PR, oneLine(it.Title), it.URL)
	fmt.Fprintf(&b, "%s. Its head is %s. gh-hud runs the epic; the owner is a maintainer of\n", epicRef, short(it.HeadOID))
	b.WriteString("the repo, and whatever you answer is posted as the owner.\n\n")
	b.WriteString("fullsend runs agents on its own PRs: a review agent, and a fix agent that answers\n" +
		"the review bot's changes-requested review. It stopped, and labelled the PR:\n\n")
	switch c.Check {
	case labelManualReview:
		b.WriteString("- requires-manual-review: fullsend wants a maintainer. Its review agents disagreed, or the PR touches a protected path and a finding is still open.\n")
	case labelNeedsHuman:
		b.WriteString("- needs-human: the fix loop is near its cap (runs it starts stop past 5, or a\n" +
			"  fullsend-fix-budget/N label's N; /fs-fix runs stop past 10 in all) and\n" +
			"  stopped for a person.\n")
	}
	fmt.Fprintf(&b, "\ngh-hud has posted /fs-fix on this PR %d time(s) by rule (conflicts, red checks).\n", fixes)
	if runs != "" {
		fmt.Fprintf(&b, "fullsend's %s (a /fs-fix past 10 is refused).\n", runs)
	}
	fmt.Fprintf(&b, `
## How to look
- gh pr view %[1]d -R %[2]s --comments, gh pr diff %[1]d -R %[2]s, gh pr checks %[1]d -R %[2]s.
- The review bot's reviews say what it found; read the latest ones and what the
  fix agent did since.
- If one of fullsend's agents is running on the PR now (a status comment that
  says Started and hasn't finished), escalate: nothing should be posted over it.

## Allowed answers (pick exactly one)
1. command fs-review (only for requires-manual-review): ask fullsend's
   reviewers again, when the disagreement looks settled by the latest commits.
   {"kind": "command", "command": "fs-review", "summary": "<why>"}
2. command fs-fix: give fullsend's fix agent one instruction. It reads only the
   review bot's latest changes-requested review and this instruction, not other
   comments or threads: restate what to change, with file:line where you can,
   and what to run to check it. Under 10000 bytes.
   {"kind": "command", "command": "fs-fix", "instruction": "<what to change>", "summary": "<why>"}
3. dispatch review: start gh-hud's uf review on the PR, which acts as the
   maintainer's review. Use this when fullsend's review has only medium or low
   findings, or the PR touches a protected path and needs a maintainer's
   approval that the review agent can provide.
   {"kind": "dispatch", "task": "review", "summary": "<why>"}
4. escalate: the owner has to decide (a design choice, a disagreement that
   isn't technical, a cap the fix loop will hit again, an agent still running).
   {"kind": "escalate", "summary": "<what and why, under 300 characters>", "options": ["<option>", "<option>"]}

A dispatch runs at once (no approval needed: it starts the owner's own review
agent). Commands wait for the owner's approval, except fs-review when the owner
lets the supervisor act. Keep the summary under 300 characters.
End with exactly one fenced json block.
`, c.PR, c.Repo)
	return b.String()
}

// ---------------------------------------------------------------------------
// the fixes file

// saveFixesLocked writes the rule's /fs-fix posts, owner only. mu held.
func (d *Dispatcher) saveFixesLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	if n := len(d.fixes); n > fullsendRunsCap {
		d.fixes = slices.Clone(d.fixes[n-fullsendRunsCap:])
	}
	data, err := json.MarshalIndent(d.fixes, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, fullsendFixesName)
	if writeAtomic(path, data) {
		if st, err := os.Stat(path); err == nil {
			d.fixesMod = st.ModTime()
		}
	}
}

// loadFixesLocked reads them when the file changed. mu held.
func (d *Dispatcher) loadFixesLocked() {
	path := filepath.Join(d.o().StateDir, fullsendFixesName)
	st, err := os.Stat(path)
	if err != nil || st.ModTime().Equal(d.fixesMod) {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var fs []fixPost
	if json.Unmarshal(data, &fs) == nil {
		d.fixes, d.fixesMod = fs, st.ModTime()
	}
}

// pieceTriageHold is why a fullsend piece's issue waits on a person:
// fullsend's triage asked for information or found it blocked. "" when it
// doesn't.
func pieceTriageHold(it model.Item) string {
	switch {
	case hasLabel(it, labelNeedsInfo):
		return "fullsend's triage asked for information (needs-info): answer on the issue, then /fs-triage"
	case hasLabel(it, labelTriageBlocked):
		return "fullsend's triage found it blocked (blocked)"
	}
	return ""
}

package dispatch

// The supervisor agent (issue #16, slice 2): when the rules open a case and
// nothing has decided it, gh-hud starts a headless, read-only opencode run
// on the hub's machine that investigates the case and proposes a decision.
//
// The agent only proposes; gh-hud decides. A proposal goes through the same
// check as a decision dropped in the inbox (checkDecision), and then:
//
//   - escalate applies at once: it only changes what the PRs say when they
//     stop at "needs you".
//   - link_fix waits for you to approve it (Approve), unless the supervisor
//     is in "act" mode.
//
// A run that gives no valid proposal, after one retry that tells the agent
// why its answer was refused, becomes an escalation: "the supervisor found
// no answer". A case gets one run per set of facts: a proposal of any
// status, approved, rejected or applied, holds off another run until the
// case's PRs or main's commit change.
//
// The agent runs outside the slots, in an empty directory under the state
// dir, with gh-hud's own opencode config (opencode/agents/hud-supervisor.md,
// embedded): read-only gh commands and nothing else. Its model keys come
// from agent-env, loaded by the shell that starts it, so their values never
// pass through gh-hud; the bot token is unset first.

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

//go:embed opencode/agents/hud-supervisor.md
var supervisorAgentMD []byte

const (
	proposalsName       = "proposals.json"
	supervisorAgentName = "hud-supervisor"
	supervisorDir       = "supervisor"

	// supervisorMaxRunning is how many supervisor runs go at once.
	supervisorMaxRunning = 1
	// supervisorKeepLogs is how many run logs stay in the state dir.
	supervisorKeepLogs = 50
)

// ProposalStatus is where a supervisor proposal stands.
type ProposalStatus string

const (
	ProposalPending  ProposalStatus = "pending"  // waits for you
	ProposalApproved ProposalStatus = "approved" // you approved it; it's a decision
	ProposalRejected ProposalStatus = "rejected" // you rejected it
	ProposalApplied  ProposalStatus = "applied"  // applied without asking (escalate, or act mode)
	ProposalRefused  ProposalStatus = "refused"  // it no longer fit the case when it was applied
)

// Proposal is the supervisor agent's answer to a case.
type Proposal struct {
	ID       string         `json:"id"`
	Decision Decision       `json:"decision"` // Facts: the case's facts when the run started
	Status   ProposalStatus `json:"status"`
	Created  time.Time      `json:"created"`
	// NoAnswer marks an escalation gh-hud made because the run gave no
	// valid proposal; Note says why.
	NoAnswer bool   `json:"no_answer,omitempty"`
	Note     string `json:"note,omitempty"`
	Log      string `json:"log,omitempty"` // the run's output, in the state dir
}

// supState is a case's supervisor state, as the stages show it.
type supState struct {
	running bool
	pending *Proposal
	// answer is a release_due case's escalation, which stands on the
	// case as its decision (release_due.go).
	answer *Proposal
	// settled is an answer that no longer waits for you: the case's Note
	// says how it ended.
	settled *Proposal
}

// outcome says how a settled proposal ended, for a case left to you.
func (p Proposal) outcome() string {
	switch p.Status {
	case ProposalRejected:
		return "you rejected the supervisor's answer"
	case ProposalRefused:
		return "the supervisor's answer couldn't be applied: " + p.Note
	case ProposalApproved:
		if p.Note != "" {
			return p.Note
		}
		return "you approved: " + p.Decision.Summary
	default:
		return p.Decision.Summary
	}
}

// supervising is the stage of a PR whose shared failure the supervisor is
// looking at, or has a proposal for that waits on you.
func (tp *trainPlan) supervising(it model.Item) (Stage, bool) {
	if tp == nil {
		return Stage{}, false
	}
	for _, c := range mattering(it) {
		st, ok := tp.sup[caseID(CaseSharedFailure, it.Repo, c)]
		switch {
		case !ok:
		case st.pending != nil && st.pending.Decision.FixPR != it.Num:
			return Stage{Kind: StageNeedsYou, Task: TaskCI, Reason: "approve: " + st.pending.Decision.stageReason() + "?"}, true
		case st.running:
			return Stage{Kind: StageWait, Task: TaskCI, Reason: "supervisor looking"}, true
		}
	}
	return Stage{}, false
}

// supStatesLocked is each case's supervisor state. Caller holds d.mu.
func (d *Dispatcher) supStatesLocked() map[string]supState {
	out := map[string]supState{}
	for id := range d.supRunning {
		out[id] = supState{running: true}
	}
	for i := range d.proposals {
		p := d.proposals[i]
		switch {
		case p.Status == ProposalPending:
			st := out[p.Decision.Case]
			st.pending = &p
			out[p.Decision.Case] = st
		case p.Status == ProposalApplied && strings.HasPrefix(p.Decision.Case, string(CaseReleaseDue)+"|"):
			st := out[p.Decision.Case]
			st.answer = &p
			out[p.Decision.Case] = st
		default:
			st := out[p.Decision.Case]
			st.settled = &p
			out[p.Decision.Case] = st
		}
	}
	return out
}

// resupLocked swaps in a copy of the train with fresh supervisor state, so
// stages show a run or a proposal at once. Caller holds d.mu.
func (d *Dispatcher) resupLocked() {
	if d.train == nil {
		return
	}
	cp := *d.train
	cp.sup = d.supStatesLocked()
	d.train = &cp
}

func factsKey(f CaseFacts) string {
	return fmt.Sprintf("%v|%t|%s", f.PRs, f.OnBase, f.BaseOID)
}

// Proposals returns the supervisor's proposals for the open cases, newest
// first.
func (d *Dispatcher) Proposals() []Proposal {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refreshFollowerLocked()
	out := slices.Clone(d.proposals)
	slices.Reverse(out)
	return out
}

// superviseRuns drops proposals whose case closed or changed, and starts a
// supervisor run for each open case that has no decision, no proposal for
// its facts and no run in flight. It first retries any settlement whose
// decision log write failed transiently — the log is a record, not a
// gate, and this pass is its retry seam (decision_log.go) — and it
// returns the notes of runs that ended since the last pass. Owner only.
func (d *Dispatcher) superviseRuns() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.retryPendingDecisionLogsLocked()
	d.findingReviewsLocked()
	notes := d.supNotes
	d.supNotes = nil
	if d.train == nil {
		return notes
	}
	cases := d.train.openCases()
	byID := map[string]Case{}
	for _, c := range cases {
		byID[c.ID] = c
	}
	n := len(d.proposals)
	d.proposals = slices.DeleteFunc(d.proposals, func(p Proposal) bool {
		c, ok := byID[p.Decision.Case]
		return !ok || !p.Decision.Facts.equal(c.CaseFacts)
	})
	changed := len(d.proposals) != n
	if gn := d.fileGateProposalsLocked(cases, time.Now()); len(gn) > 0 {
		notes, changed = append(notes, gn...), true
	}
	if d.o().Supervisor.Enabled {
		for _, c := range cases {
			if len(d.supRunning) >= supervisorMaxRunning {
				break
			}
			if c.Check == gateCaseCheck && c.Kind == CaseFullsend {
				continue // gh-hud's own proposal, never the supervisor's
			}
			if c.Decision != nil || d.supRunning[c.ID] || slices.ContainsFunc(d.proposals, func(p Proposal) bool { return p.Decision.Case == c.ID }) {
				continue
			}
			if d.supRunning == nil {
				d.supRunning = map[string]bool{}
			}
			d.supRunning[c.ID] = true
			changed = true
			if c.Kind == CaseFullsend && c.Check == threadsCheck {
				notes = append(notes, fmt.Sprintf("supervisor: answering fullsend's needs_human threads on %s#%d", c.Repo, c.PR))
				go d.runThreadsCase(c)
				continue
			}
			if c.Kind == CaseFullsend {
				notes = append(notes, fmt.Sprintf("supervisor: looking at %s#%d (%s)", c.Repo, c.PR, c.Check))
				go d.runFullsendCase(c)
				continue
			}
			if c.Kind == CaseReleaseDue {
				notes = append(notes, fmt.Sprintf("supervisor: a release of %s is due; looking at what's in flight", c.Repo))
				go d.runReleaseCase(c, d.train.release[c.ID])
				continue
			}
			if c.Kind == CaseReviewReply {
				notes = append(notes, fmt.Sprintf("supervisor: drafting replies on %s#%d", c.Repo, c.PR))
				go d.runReviewCase(c)
				continue
			}
			brief := supervisorBrief(c, d.train.items, time.Now())
			notes = append(notes, fmt.Sprintf("supervisor: looking at %s %s", c.Repo, c.Check))
			go d.runCase(c, brief)
		}
	}
	if changed {
		d.saveProposalsLocked()
		d.resupLocked()
	}
	return notes
}

// runCase runs the supervisor on one case and files its proposal.
func (d *Dispatcher) runCase(c Case, brief string) {
	timeout := time.Duration(d.o().Supervisor.TimeoutSecs) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	p := Proposal{ID: proposalID(c, time.Now()), Created: time.Now()}
	dec, log, err := d.askSupervisor(ctx, c, brief, p.ID)
	p.Log = log
	if err != nil {
		p.NoAnswer = true
		p.Note = err.Error()
		dec = Decision{Case: c.ID, Kind: DecideEscalate,
			Summary: noAnswerSummary(err)}
	}
	dec.Case = c.ID
	dec.By = supervisorAgentName
	dec.Facts = c.CaseFacts
	p.Decision = dec

	apply := dec.Kind == DecideEscalate || d.o().Supervisor.Mode == "act"
	var applied *Decision
	if apply {
		p.Status = ProposalApplied
		if aerr := d.acceptDecision(dec); aerr != nil {
			p.Status, p.Note = ProposalRefused, aerr.Error()
		} else {
			// acceptDecision stamps its own copy when it stores the
			// decision; this copy is what the settlement's record
			// freezes, so it carries the same moment.
			dec.Decided = time.Now()
			applied = &dec
		}
	} else {
		p.Status = ProposalPending
	}

	d.mu.Lock()
	delete(d.supRunning, c.ID)
	d.proposals = slices.DeleteFunc(d.proposals, func(o Proposal) bool { return o.Decision.Case == c.ID })
	d.proposals = append(d.proposals, p)
	d.supNotes = append(d.supNotes, proposalNote(p, c))
	d.saveProposalsLocked()
	d.resupLocked()
	// The status flip above is the settlement moment FR-007 fixes, so
	// the durable record is taken here, as settle takes its own; the
	// mutex is held, so the locked capture is the one to call.
	d.recordRuleSettlementLocked(p, c, brief, applied)
	d.mu.Unlock()
}

func proposalNote(p Proposal, c Case) string {
	what := fmt.Sprintf("%s %s", c.Repo, c.Check)
	if c.Kind == CaseFullsend {
		what = fmt.Sprintf("%s#%d (%s)", c.Repo, c.PR, c.Check)
		who := "supervisor"
		if p.Decision.By == gateProposer {
			who = "gh-hud"
		}
		switch {
		case p.Decision.Kind == DecideEscalate:
			return fmt.Sprintf("supervisor on %s: yours: %s", what, p.Decision.Summary)
		case p.Decision.Kind == DecideDispatch && p.Status == ProposalRefused:
			return fmt.Sprintf("supervisor's dispatch %s on %s failed: %s", p.Decision.Command, what, p.Note)
		case p.Decision.Kind == DecideDispatch:
			return fmt.Sprintf("supervisor dispatched %s on %s: %s", p.Decision.Command, what, p.Decision.Summary)
		case p.Decision.Kind == DecideAnswer && p.Status == ProposalPending:
			return fmt.Sprintf("supervisor proposes %s on %s: approve or reject in the Plan tab", answerWords(p.Decision), what)
		case p.Decision.Kind == DecideAnswer && p.Status == ProposalRefused:
			return fmt.Sprintf("supervisor's answer on %s didn't all post: %s", what, p.Note)
		case p.Decision.Kind == DecideAnswer:
			return fmt.Sprintf("supervisor on %s: %s", what, p.Note)
		case p.Status == ProposalPending:
			return fmt.Sprintf("%s proposes %s on %s: approve or reject in the Plan tab", who, clip(p.Decision.Command, 80), what)
		case p.Status == ProposalRefused:
			return fmt.Sprintf("%s's %s on %s wasn't posted: %s", who, clip(p.Decision.Command, 80), what, p.Note)
		}
		return fmt.Sprintf("%s posted %s on %s", who, clip(p.Decision.Command, 80), what)
	}
	if c.Kind == CaseReviewReply {
		what = fmt.Sprintf("%s#%d", c.Repo, c.PR)
		if p.Status == ProposalPending {
			return fmt.Sprintf("supervisor drafted %s on %s's review threads: read and approve or reject in the Plan tab", replyCount(len(p.Decision.Replies), ""), what)
		}
		return fmt.Sprintf("supervisor on %s's review threads: %s", what, p.Decision.Summary)
	}
	switch p.Status {
	case ProposalPending:
		return fmt.Sprintf("supervisor proposes %s for %s: approve or reject in the Plan tab", p.Decision.stageReason(), what)
	case ProposalRefused:
		return fmt.Sprintf("supervisor proposal for %s refused: %s", what, p.Note)
	}
	return fmt.Sprintf("supervisor: %s → %s", what, p.Decision.stageReason())
}

func proposalID(c Case, now time.Time) string {
	sum := sha256.Sum256([]byte(c.ID + "|" + factsKey(c.CaseFacts) + "|" + now.String()))
	return hex.EncodeToString(sum[:])[:10]
}

// clip bounds display text — error notes, commands, stage reasons — at
// n bytes, whitespace squeezed to single spaces and a bare ellipsis
// marking the cut. Bytes are a budget here, so the cut can split a
// multi-byte rune; a summary's bound is a contract
// (supervisor-answer-FR-002), and summaries go through clipSummary
// (supervisor.go) instead: rune-aware, marker visible.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n-1] + "…"
	}
	return s
}

// Approve applies a pending proposal as a decision.
func (d *Dispatcher) Approve(id string) error {
	return d.settle(id, true)
}

// Reject drops a pending proposal; the case stops at "needs you" and gets
// no new run until its facts change.
func (d *Dispatcher) Reject(id string) error {
	return d.settle(id, false)
}

func (d *Dispatcher) settle(id string, approve bool) error {
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	i := slices.IndexFunc(d.proposals, func(p Proposal) bool { return p.ID == id })
	if i < 0 {
		d.mu.Unlock()
		return d.settleReplan(id, approve) // a change to an epic's plan
	}
	p := d.proposals[i]
	d.mu.Unlock()
	if p.Status != ProposalPending {
		return fmt.Errorf("proposal %s is %s, not pending", id, p.Status)
	}
	status := ProposalRejected
	var applied *Decision
	var err error
	switch {
	case !approve:
	case p.Decision.Kind == DecideCommand:
		status = ProposalApproved
		ctx, cancel := context.WithTimeout(context.Background(), replyPostTimeout)
		err = d.postCaseCommand(ctx, p.Decision)
		cancel()
		if err != nil {
			status = ProposalRefused
		} else {
			applied = &p.Decision
		}
	case p.Decision.Kind == DecideDispatch:
		status = ProposalApproved
		ctx, cancel := context.WithTimeout(context.Background(), replyPostTimeout)
		err = d.dispatchForCase(ctx, p.Decision)
		cancel()
		if err != nil {
			status = ProposalRefused
		} else {
			applied = &p.Decision
		}
	case p.Decision.Kind == DecideAnswer:
		status = ProposalApproved
		post := d.postReplies
		if strings.HasPrefix(p.Decision.Case, string(CaseFullsend)+"|") {
			post = d.postThreadsAnswer
		}
		var what string
		if what, err = post(p.Decision); err != nil {
			status = ProposalRefused
		} else {
			p.Note = what
			applied = &p.Decision
		}
	default:
		status = ProposalApproved
		dec := p.Decision
		dec.By = supervisorAgentName + ", approved"
		if err = d.acceptDecision(dec); err != nil {
			status = ProposalRefused
		} else {
			// acceptDecision stamps its own copy when it stores the
			// decision; this copy is what the settlement's record
			// freezes, so it carries the same moment.
			dec.Decided = time.Now()
			applied = &dec
		}
	}
	d.mu.Lock()
	if i = slices.IndexFunc(d.proposals, func(o Proposal) bool { return o.ID == id }); i >= 0 {
		d.proposals[i].Status = status
		if err != nil {
			d.proposals[i].Note = err.Error()
		} else if p.Note != "" {
			d.proposals[i].Note = p.Note
		}
		d.saveProposalsLocked()
		d.resupLocked()
		// The status flip above is the settlement moment FR-007 fixes,
		// so the durable record is taken here and nowhere else; the
		// mutex is held, so the locked capture is the one to call.
		d.recordSettlementLocked(p, approve, status, applied)
	}
	d.mu.Unlock()
	return err
}

// recordSettlementLocked settles the owner's verdict into the durable
// log: the durable half of the flip settle just made. Approve and Reject
// are the Plan tab's owner actions, so the settler is the owner and the
// verdict the settlement (FR-004, SC-002); the proposal freezes as
// emitted (FR-003) and Applied carries what the approval put in force —
// nil for a rejection, the explicit record that nothing was (FR-005).
// A refused apply records nothing: nothing was applied and the case is
// still open, an intermediate state FR-007 keeps out of history. Brief
// stays empty: settle never had one, and the run's brief is the run's,
// not the verdict's. A failed append is logged, never returned — the
// settlement stands, and an error here would report a settled proposal
// as failed. d.mu is held.
func (d *Dispatcher) recordSettlementLocked(p Proposal, approve bool, status ProposalStatus, applied *Decision) {
	if status == ProposalRefused {
		return
	}
	kind, rest, _ := strings.Cut(p.Decision.Case, "|")
	repo, check, _ := strings.Cut(rest, "|")
	verdict := SettlementRejected
	if approve {
		verdict = SettlementApproved
	}
	if rerr := d.recordDecisionLocked(DecisionSettlement{
		Case:       Case{ID: p.Decision.Case, Kind: CaseKind(kind), Repo: repo, Check: check, CaseFacts: p.Decision.Facts},
		Proposal:   &p,
		SettledBy:  SettledByOwner,
		Settlement: verdict,
		Applied:    applied,
	}); rerr != nil {
		d.logger()("dispatch: the settlement of %s didn't reach the decision log: %v", p.Decision.Case, rerr)
	}
}

// recordRuleSettlementLocked settles an apply runCase made without the
// owner into the durable log: the durable half of the flip runCase just
// made. Escalate answers apply at once and act mode applies them all, so
// a rule settled, never the owner — the distinction SC-003 asks history
// to keep — and the settlement is applied, the pairing FR-004 fixes. The
// brief is the one the run was given (FR-002), the one settlement site
// that has one; the proposal freezes as emitted (FR-003), and Applied
// carries the decision the rule put in force (FR-005). A refused apply,
// or a proposal still pending in propose mode, records nothing — a nil
// applied is both — because nothing was settled and the case is still
// open, the intermediate state FR-007 keeps out of history. A council's
// settlements land through the same capture with SettledByCouncil — the
// pairing FR-004 holds there too — but the council itself is this
// feature's out-of-scope assumption, so no site sets it yet. A failed
// append is logged, never returned — the settlement stands, and an
// error here would report an applied proposal as failed. d.mu is held.
func (d *Dispatcher) recordRuleSettlementLocked(p Proposal, c Case, brief string, applied *Decision) {
	if applied == nil {
		return
	}
	if rerr := d.recordDecisionLocked(DecisionSettlement{
		Case:       c,
		Brief:      brief,
		Proposal:   &p,
		SettledBy:  SettledByRule,
		Settlement: SettlementApplied,
		Applied:    applied,
	}); rerr != nil {
		d.logger()("dispatch: the settlement of %s didn't reach the decision log: %v", c.ID, rerr)
	}
}

// acceptDecision checks a decision against the case as it stands and, when
// it fits, stores it and rebuilds the train so it applies at once.
func (d *Dispatcher) acceptDecision(dec Decision) error {
	tp := d.trainSnapshot()
	if tp == nil {
		return errors.New("no refresh yet")
	}
	if err := tp.checkDecision(&dec, openPRs(tp.items)); err != nil {
		return err
	}
	_, rest, _ := strings.Cut(dec.Case, "|")
	repo, check, _ := strings.Cut(rest, "|")
	facts := sharedFacts(tp.shared[repo][check], baseOIDs(tp)[repo])
	if !dec.Facts.equal(facts) {
		return errors.New("the case changed since the supervisor looked")
	}
	dec.Decided = time.Now()
	d.mu.Lock()
	d.decisions = slices.DeleteFunc(d.decisions, func(o Decision) bool { return o.Case == dec.Case })
	d.decisions = append(d.decisions, dec)
	d.saveDecisionsLocked()
	d.mu.Unlock()
	d.updateTrain(tp.items)
	d.writeCases()
	return nil
}

// ---------------------------------------------------------------------------
// the brief

// supervisorBrief is the prompt for one case: its facts, the open PRs
// gh-hud sees in the repo, the answers allowed, and the guidance for the
// typed actions an escalate answer may also carry (#322).
func supervisorBrief(c Case, items []model.Item, now time.Time) string {
	byNum := map[int]model.Item{}
	var others []model.Item
	seen := map[int]bool{}
	for _, it := range items {
		if it.Kind != model.KindPR || it.Repo != c.Repo || it.Num <= 0 || seen[it.Num] {
			continue
		}
		seen[it.Num] = true
		byNum[it.Num] = it
		if !slices.Contains(c.PRs, it.Num) {
			others = append(others, it)
		}
	}
	slices.SortFunc(others, func(a, b model.Item) int { return b.Num - a.Num })

	var b strings.Builder
	fmt.Fprintf(&b, "# Case %s\n\n", c.ID)
	fmt.Fprintf(&b, "## Facts (from gh-hud, %s)\n", now.UTC().Format(time.RFC3339))
	fmt.Fprintf(&b, "- repo: %s (use -R %s on every gh command)\n", c.Repo, c.Repo)
	fmt.Fprintf(&b, "- check: %q\n", c.Check)
	b.WriteString("- PRs failing this check:\n")
	for _, n := range c.PRs {
		fmt.Fprintf(&b, "  #%d %s\n", n, byNum[n].Title)
	}
	if c.OnBase {
		b.WriteString("- main fails it too: yes, on its latest commit")
	} else {
		b.WriteString("- main fails it too: no, main's latest commit passes it or hasn't run it")
	}
	if c.BaseOID != "" {
		fmt.Fprintf(&b, " (%s)", short(c.BaseOID))
	}
	b.WriteString("\n- other open PRs gh-hud sees in this repo:\n")
	if len(others) == 0 {
		b.WriteString("  (none; `gh pr list -R " + c.Repo + "` lists the rest)\n")
	}
	for _, it := range others {
		fmt.Fprintf(&b, "  #%d %s [%s]\n", it.Num, it.Title, it.HeadBranch)
	}
	b.WriteString(`
## Question
Several PRs fail the same required check. Is there an open PR that fixes
this failure for all of them, or does the owner need to decide?

## Allowed answers (pick exactly one)
1. link_fix: an open PR, not one of the failing PRs, fixes this check's
   failure. gh-hud puts it first in the merge train and the failing PRs
   wait for it. Only answer this with evidence, ideally that the PR's own
   run of this check passes.
   {"case": "<case id>", "kind": "link_fix", "fix_pr": <number>, "summary": "<one or two sentences of evidence>"}
2. escalate: no open PR clearly fixes it, or the evidence is weak. The
   summary says what is failing and why, in under 300 characters; give two
   or three concrete options.
   {"case": "<case id>", "kind": "escalate", "summary": "<what and why>", "options": ["<option>", "<option>"]}

`)
	b.WriteString(actionsGuidance())
	fmt.Fprintf(&b, "The case id is: %s\n", c.ID)
	return b.String()
}

// actionsGuidance is the brief's short actions section
// (contracts/supervisor-prompt.md, "Brief additions"): when an escalate
// answer may also carry typed actions, and the bounds the answer's
// validation holds them to. The safe-command list is rendered from
// safeCommentCommands — the same function that names the list when a bad
// comment is refused — rather than spelled out again, so the guidance
// and the validation that enforces it can never disagree. Per the
// contract it stays prose: the case facts already in the brief remain
// the grounding data, and no PR payloads ride along.
func actionsGuidance() string {
	safe := "`" + strings.Join(safeCommentCommands(), "`, `") + "`"
	return `## Actions
An escalate answer may also carry an ` + "`actions`" + ` array alongside ` + "`options`" + `: if
you can determine the concrete GitHub resource for a suggestion (a workflow
run ID, a check job name, the comment text, a branch), add one typed action
for it. Only these kinds are valid: rerun_workflow, rerun_check, reinspect,
post_comment, noop_push, dispatch. Anything structural (merge, close, branch
protection, gate rules) stays prose in ` + "`options`" + `. Only emit actions scoped
to the case's own repositories: validation rejects out-of-scope repos. When
a line of a comment action leads with a slash command, that command must be
on the repo's safe-command allowlist
(` + safe + `); validation refuses any
other comment command. Put unlisted suggestions in ` + "`options`" + ` as prose
instead.

`
}

func short(oid string) string {
	if len(oid) > 8 {
		return oid[:8]
	}
	return oid
}

// ---------------------------------------------------------------------------
// running the agent

// supervisorSpec is one supervisor run.
type supervisorSpec struct {
	Dir       string // working directory (empty)
	ConfigDir string // OPENCODE_CONFIG_DIR, holding agents/hud-supervisor.md
	Model     string // provider/model, or "" for opencode's default
	Title     string
	Prompt    string
	Session   string // continue this opencode session (a retry); "" starts one
}

// supervisorShell starts opencode with the model keys from agent-env and
// without the bot token. The prompt is $1; HUD_SUPERVISOR_SESSION continues
// an earlier run's session (a retry), HUD_SUPERVISOR_MODEL picks the model.
// agent-env holds plain KEY=value lines, so set -a exports them to opencode.
const supervisorShell = agentEnvLoad + `
unset ` + botTokenVar + ` GH_TOKEN
set -- "$1" --agent ` + supervisorAgentName + ` --format json --title "$HUD_SUPERVISOR_TITLE"
if [ -n "$HUD_SUPERVISOR_MODEL" ]; then set -- "$@" --model "$HUD_SUPERVISOR_MODEL"; fi
if [ -n "$HUD_SUPERVISOR_SESSION" ]; then set -- "$@" --session "$HUD_SUPERVISOR_SESSION"; fi
prompt=$1
shift
exec opencode run "$@" "$prompt"
`

// runOpencodeSupervisor runs opencode headless. Stdin is the null device:
// opencode run waits on an open stdin.
func runOpencodeSupervisor(ctx context.Context, spec supervisorSpec) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", supervisorShell, "sh", spec.Prompt) //nolint:gosec // fixed script; the prompt is an argument
	cmd.Dir = spec.Dir
	cmd.Env = append(os.Environ(),
		"OPENCODE_CONFIG_DIR="+spec.ConfigDir,
		"OPENCODE_DISABLE_PROJECT_CONFIG=1",
		"HUD_SUPERVISOR_MODEL="+spec.Model,
		"HUD_SUPERVISOR_TITLE="+spec.Title,
		"HUD_SUPERVISOR_SESSION="+spec.Session,
	)
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("timed out: %w", ctx.Err())
	}
	return out.Bytes(), err
}

// askSupervisor runs the agent and returns its proposal, checked against
// the case as it stands. A refused answer gets one retry that says why:
// an escalate's typed actions (#322) take that single retry whichever way
// they fail (FR-005, contracts/supervisor-prompt.md, "Validation &
// retry") — a field the json block won't decode, or a structural bound
// checkDecision's per-action Validate rejects — and on the second refusal
// the run ends, where runCase files the no-answer escalation, which
// carries none of the refused actions.
func (d *Dispatcher) askSupervisor(ctx context.Context, c Case, brief, id string) (Decision, string, error) {
	var dec Decision
	logPath, err := d.askAgent(ctx, "gh-hud supervisor: "+c.Repo+" "+c.Check, brief, id, func(out []byte) error {
		var perr error
		dec, perr = parseProposal(out)
		if perr == nil && dec.Case != c.ID {
			perr = fmt.Errorf("the proposal names case %q, not %q", dec.Case, c.ID)
		}
		if perr == nil {
			tp := d.trainSnapshot()
			if tp == nil {
				perr = errors.New("no refresh yet")
			} else {
				perr = tp.checkDecision(&dec, openPRs(tp.items))
			}
		}
		return perr
	})
	if err != nil {
		return Decision{}, logPath, err
	}
	return dec, logPath, nil
}

// refusalNoteBound is the byte budget each refusal gets in askAgent's
// joined error. Validation refusals are short, but a parse refusal —
// "the json block doesn't parse: …" — can embed long agent output, and
// the note the join lands in must stay bounded while both refusals stay
// visible (the spec review's advisory on #1030). It is also the unit
// refusalJoinBound composes, so the join's worst case is knowable and
// the no-answer summary fits it whole.
const refusalNoteBound = 200

// refusalJoinBound is the byte budget noAnswerSummary clips the joined
// refusal to: both pieces — each already held to refusalNoteBound by
// joinRefusals — plus the "refused: " and "; retry refused: "
// scaffolding the join adds, its exact worst case (supervisor-answer-
// FR-003, #1030). That the pieces are pre-bounded is what makes a bound
// this wide safe: the summary stays bounded, it just no longer cuts the
// join where the second refusal begins — a refusalNoteBound clip did
// whenever the first piece ran long, leaving the owner no wiser about
// why the retry failed. The lengths mirror joinRefusals' format string;
// keep them in step. A single refusal that never retried comes back
// raw — nothing pre-bounded it — so the clip still matters there.
const refusalJoinBound = 2*refusalNoteBound + len("refused: ") + len("; retry refused: ")

// boundedRefusal carries one refusal — the first answer's or the
// retry's — into the joined error with its text held to
// refusalNoteBound bytes: Error() clips for display while Unwrap keeps
// the chain, so errors.Is still reaches the refusal itself though the
// joined note shows only its first bytes.
type boundedRefusal struct{ err error }

func (b boundedRefusal) Error() string { return clip(b.err.Error(), refusalNoteBound) }
func (b boundedRefusal) Unwrap() error { return b.err }

// joinRefusals shapes askAgent's final error (supervisor-answer-FR-003,
// #1030): two refusals join as "refused: <first>; retry refused:
// <last>", each piece bounded and both wrapped for the chain, so
// errors.Is reaches either refusal through the join, and a run whose
// retry never happened — last is nil — returns its one refusal alone,
// with no "retry refused" fragment for a retry that never ran.
func joinRefusals(first, last error) error {
	if last == nil {
		return first
	}
	return fmt.Errorf("refused: %w; retry refused: %w",
		boundedRefusal{err: first}, boundedRefusal{err: last})
}

// noAnswerSummary is the escalation a case files when its run ended
// with no valid answer (supervisor-answer-FR-003, #1030): the joined
// refusal — both pieces, the first answer's and the retry's — under the
// fixed prefix, clipped to refusalJoinBound so the whole join fits and
// the owner sees why each answer was refused. runCase and
// runReleaseCase share it, so the shared-failure and release paths
// can't drift apart; Proposal.Note keeps the same joined error whole.
func noAnswerSummary(err error) string {
	return "the supervisor found no answer: " + clip(err.Error(), refusalJoinBound)
}

// ensureSupervisorFile writes want to path unless the file there already
// holds it, so every run starts from the agent and auto-question config
// this build ships. A write that fails refuses the run with failMsg.
func ensureSupervisorFile(path string, want []byte, failMsg string) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, want) {
		return nil
	}
	if !writeAtomic(path, want) {
		return errors.New(failMsg)
	}
	return nil
}

// askAgent runs the read-only hud-supervisor agent on a brief until check
// accepts its output, at most twice: a refused answer gets exactly one
// retry (FR-005), never more — its prompt is the refused-answer heading
// plus check's error, sent in the session the run reported so the agent
// keeps what it found and need only fix the answer; a run that left no
// session starts over with the whole brief. A second refusal ends the
// run with both refusals joined, "refused: <first>; retry refused:
// <last>" (supervisor-answer-FR-003, #1030): the case's note says both
// things to fix, not just the last. Each piece is bounded at
// refusalNoteBound bytes — a parse refusal can embed long agent output —
// and both errors stay wrapped for error-chain tooling. When the
// retry never ran, because the context died after the first refusal,
// that refusal is returned alone: no "retry refused" for a retry that
// never happened. It returns the run's log path.
func (d *Dispatcher) askAgent(ctx context.Context, title, brief, id string, check func(out []byte) error) (string, error) {
	base := filepath.Join(d.o().StateDir, supervisorDir)
	cfgDir := filepath.Join(base, "opencode")
	work := filepath.Join(base, "work")
	logs := filepath.Join(base, "runs")
	for _, dir := range []string{filepath.Join(cfgDir, "agents"), work, logs} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", err
		}
	}
	agentFile := filepath.Join(cfgDir, "agents", supervisorAgentName+".md")
	if err := ensureSupervisorFile(agentFile, supervisorAgentMD, "can't write the supervisor agent"); err != nil {
		return "", err
	}
	aqFile := filepath.Join(cfgDir, autoQuestionFile)
	aq := supervisorAutoQuestion(d.o().Supervisor)
	if err := ensureSupervisorFile(aqFile, aq, "can't write the supervisor's auto-question config"); err != nil {
		return "", err
	}
	run := d.supervisorRun
	if run == nil {
		run = runOpencodeSupervisor
	}
	logPath := filepath.Join(logs, time.Now().UTC().Format("20060102T150405")+"-"+id+".jsonl")
	defer pruneLogs(logs)
	prompt, session := brief, ""
	var firstErr, lastErr error
	for attempt := 1; attempt <= 2; attempt++ {
		out, err := run(ctx, supervisorSpec{Dir: work, ConfigDir: cfgDir, Model: d.o().Supervisor.Model,
			Title: title, Prompt: prompt, Session: session})
		appendLog(logPath, out)
		perr := check(out)
		if perr == nil {
			return logPath, nil
		}
		if err != nil {
			perr = fmt.Errorf("%w (run: %w)", perr, err)
		}
		// supervisor-answer-FR-003 (#1030): keep both refusals — the
		// second used to overwrite the first, so the case's note could
		// name only the last thing to fix.
		if attempt == 1 {
			firstErr = perr
		} else {
			lastErr = perr
		}
		if ctx.Err() != nil {
			break
		}
		session = agentSession(out)
		prompt = retryPrompt(brief, perr, session)
	}
	return logPath, joinRefusals(firstErr, lastErr)
}

// retryPrompt is the prompt for the one retry a refused answer gets
// (FR-005): the refused-answer heading plus check's error. In the session
// the run reported it goes alone, so the agent keeps what it found and
// need only fix the answer; a run that left no session starts over with
// the whole brief ahead of it.
func retryPrompt(brief string, perr error, session string) string {
	refusal := "## Your previous answer was refused\n" + perr.Error() +
		"\nAnswer again: end with exactly one fenced json block holding one allowed answer.\n"
	if session != "" {
		return refusal
	}
	return brief + "\n\n" + refusal
}

// autoQuestionFile is the auto-question plugin's config file in an
// OPENCODE_CONFIG_DIR. The plugin merges it over the user's global
// auto-question.jsonc, so it applies to supervisor runs only.
const autoQuestionFile = "auto-question.jsonc"

// supervisorAutoQuestion is the auto-question config for supervisor runs:
// the second_opinion tool on or off, and a profile for the supervisor agent.
// The profile turns off the plugin's guidance pass: the supervisor has no
// project, and the user's global guidance is written for coding agents (it
// may say "always proceed"), which would bias an independent check. Its
// llm.alternateModels are the models to use instead of the supervisor's
// own. Engines, keys and models come from the user's own config.
func supervisorAutoQuestion(s config.SupervisorConfig) []byte {
	profile := map[string]any{"guidance": map[string]any{"enabled": false}}
	if len(s.SecondOpinionModels) > 0 {
		profile["llm"] = map[string]any{"alternateModels": s.SecondOpinionModels}
	}
	cfg := map[string]any{
		"secondOpinion": map[string]any{"enabled": s.SecondOpinionOn()},
		"profiles":      map[string]any{supervisorAgentName: profile},
	}
	body, _ := json.MarshalIndent(cfg, "", "  ")
	return append([]byte("// Written by gh-hud from [supervisor] in config.toml; edits here are overwritten.\n"), append(body, '\n')...)
}

// agentSession is the opencode session id an `opencode run --format json`
// stream reports.
func agentSession(out []byte) string {
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			SessionID string `json:"sessionID"`
		}
		if json.Unmarshal(line, &ev) == nil && ev.SessionID != "" {
			return ev.SessionID
		}
	}
	return ""
}

func appendLog(path string, out []byte) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // the state dir plus a timestamp and a hex id
	if err != nil {
		return
	}
	_, _ = f.Write(out)
	_ = f.Close()
}

// pruneLogs keeps the newest run logs.
func pruneLogs(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= supervisorKeepLogs {
		return
	}
	// ReadDir sorts by name, and names start with the time.
	for _, e := range entries[:len(entries)-supervisorKeepLogs] {
		_ = os.Remove(filepath.Join(dir, e.Name()))
	}
}

// parseProposal finds the proposal in an `opencode run --format json`
// stream: the last fenced json block in the agent's text, or — when
// the text carries no fence — the whole text, which counts only when
// it is exactly one JSON object (FR-001, #1030). The block unmarshals
// straight into Decision, so an escalate answer's optional
// actions array — the third answer format (#322,
// contracts/supervisor-prompt.md) — lands in Decision.Actions through
// CaseAction's own wire tags: no translation layer stands between what
// the agent spells and what checkDecision's per-action Validate holds
// to the data-model bounds (FR-005). An action a decode can't take — a
// run_id that isn't a number — fails this parse as a refused answer;
// the structural bounds (unknown kind, missing per-kind params) are
// checkDecision's, checked over the actions this parse hands it. Both
// refusals take askAgent's one retry. By, Facts and Decided belong to
// gh-hud and the case, so the agent's values for them don't survive;
// Actions are the answer's payload, so they ride through.
func parseProposal(out []byte) (Decision, error) {
	block, err := agentJSON(out)
	if err != nil {
		return Decision{}, err
	}
	var dec Decision
	if err := json.Unmarshal([]byte(block), &dec); err != nil {
		return Decision{}, fmt.Errorf("the json block doesn't parse: %w", err)
	}
	dec.By, dec.Facts, dec.Decided = "", CaseFacts{}, time.Time{}
	return dec, nil
}

// agentJSON is the answer's json in an `opencode run --format json`
// stream's text, or why there is none. The last fenced json block wins
// when one is there; with no fence, the whole trimmed text counts as
// the answer only when it is exactly one JSON object — a retry that
// drops the fence but returns the right object must not be lost to
// formatting alone (FR-001, #1030).
func agentJSON(out []byte) (string, error) {
	var text strings.Builder
	var runErr string
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			Type string `json:"type"`
			Part struct {
				Text string `json:"text"`
			} `json:"part"`
			Error struct {
				Data struct {
					Message string `json:"message"`
				} `json:"data"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		switch ev.Type {
		case "text":
			text.WriteString(ev.Part.Text)
			text.WriteString("\n")
		case "error":
			runErr = ev.Error.Data.Message
		}
	}
	s := text.String()
	block, ok := lastJSONBlock(s)
	if !ok {
		// FR-001 (#1030): a retry can drop the fence and still end in
		// a whole JSON object, so accept the trimmed text only when it
		// is exactly one. A bare answer outranks an error event, as a
		// fenced one does above: the error explains a missing answer,
		// not a present one. Anything else keeps the refusals below.
		trimmed := strings.TrimSpace(s)
		if isSingleJSONObject(trimmed) {
			return trimmed, nil
		}
		if runErr != "" {
			return "", fmt.Errorf("the run failed: %s", clip(runErr, 160))
		}
		return "", errors.New("the answer has no fenced json block")
	}
	return block, nil
}

// lastJSONBlock reports the last fenced json block in s and whether
// one is there. Only when it reports none does agentJSON try the
// bare-object fallback (FR-001, #1030), so a stream with prose and a
// fence always reads the fence.
func lastJSONBlock(s string) (string, bool) {
	i := strings.LastIndex(s, "```json")
	if i < 0 {
		return "", false
	}
	rest := s[i+len("```json"):]
	j := strings.Index(rest, "```")
	if j < 0 {
		return "", false
	}
	return strings.TrimSpace(rest[:j]), true
}

// isSingleJSONObject reports whether s, a stream's text that carries no
// fenced json block, is exactly one JSON object — the only bare form
// agentJSON accepts (FR-001, #1030). json.Valid can't make that call:
// it passes arrays and primitives as readily as objects, so one decoder
// pass does the whole job — the single value must decode, be an object
// (its first byte is '{'), and leave a second decode with nothing but
// end of input, so prose, arrays, primitives and a second value all
// refuse. Whitespace around the object is not prose: the decoder skips
// it as json.Valid would, so the verdict never depends on the caller
// trimming first — agentJSON still trims, for the text it returns.
func isSingleJSONObject(s string) bool {
	dec := json.NewDecoder(strings.NewReader(s))
	var obj json.RawMessage
	if err := dec.Decode(&obj); err != nil || len(obj) == 0 || obj[0] != '{' {
		return false
	}
	var next json.RawMessage
	return dec.Decode(&next) == io.EOF
}

// ---------------------------------------------------------------------------
// proposals.json

func (d *Dispatcher) loadProposalsLocked() {
	path := filepath.Join(d.o().StateDir, proposalsName)
	if st, err := os.Stat(path); err == nil {
		d.proposalsMod = st.ModTime()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var ps []Proposal
	if json.Unmarshal(data, &ps) == nil {
		d.proposals = ps
	}
}

func (d *Dispatcher) saveProposalsLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	data, err := json.MarshalIndent(d.proposals, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, proposalsName)
	if writeAtomic(path, data) {
		if st, err := os.Stat(path); err == nil {
			d.proposalsMod = st.ModTime()
		}
	}
}

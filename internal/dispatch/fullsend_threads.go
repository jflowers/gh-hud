package dispatch

// Findings fullsend leaves to a person (PLAN-fullsend.md, phase 3's "left
// for later"). fullsend's fix agent settles each review-bot finding as
// fixed, declined or needs_human. It resolves the first two, and leaves a
// needs_human thread open with a reply that says so. A branch that
// requires resolved conversations then holds the merge until a maintainer
// answers it.
//
// On an epic piece's coder-bot PR, with the supervisor on, those threads
// open a fullsend_pr case (Check threadsCheck). The supervisor reads each
// thread and answers it one of two ways:
//
//   - resolve: a reply, as you, that settles the finding (it's fine as
//     is, or not worth the change, and why), then the thread is resolved;
//   - fix: a line for one /fs-fix that asks fullsend's fix agent to
//     settle the findings it names.
//
// It may leave a thread out, or hand the PR to you. Its answer is always a
// proposal: approving posts the replies and resolves those threads, then
// posts the /fs-fix. A thread that moved since the draft is left as it is.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/model"
)

// threadsCheck is the fullsend_pr case Check for needs_human threads.
const threadsCheck = "needs_human threads"

// threadsStamp is the facts a threads case holds for: the head and the
// threads left to a person.
func threadsStamp(it model.Item) string {
	ids := slices.Clone(it.NeedsHumanThreads)
	slices.Sort(ids)
	return it.HeadOID + "|" + threadsCheck + "|" + strings.Join(ids, ",")
}

// needsHumanThreads reads a PR's unresolved threads that a bot opened and
// fullsend's fix agent left to a person.
func (d *Dispatcher) needsHumanThreads(ctx context.Context, repo string, num int) (title, url string, threads []reviewThread, err error) {
	return d.readThreads(ctx, repo, num, func(t reviewThread, openerBot bool, _ string) bool {
		return openerBot && model.NeedsHumanReply(t.last().Body)
	})
}

// threadsAnswer is the supervisor's answer on a threads case.
type threadsAnswer struct {
	Kind    string   `json:"kind"` // threads or escalate
	Summary string   `json:"summary"`
	Options []string `json:"options"`
	Threads []struct {
		Thread      string `json:"thread"` // T1, T2, …
		Action      string `json:"action"` // resolve or fix
		Reply       string `json:"reply"`
		Instruction string `json:"instruction"`
	} `json:"threads"`
}

// decision checks the answer against the case's threads and turns it into
// one: the resolve replies, and the /fs-fix for the rest.
func (a threadsAnswer) decision(c Case, threads []reviewThread) (Decision, error) {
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
	case "threads":
	default:
		return Decision{}, fmt.Errorf("kind %q isn't threads or escalate", a.Kind)
	}
	byLabel := map[string]reviewThread{}
	for _, t := range threads {
		byLabel[t.Label] = t
	}
	seen := map[string]bool{}
	var fixes []string
	for _, ta := range a.Threads {
		t, ok := byLabel[strings.TrimSpace(ta.Thread)]
		switch {
		case !ok:
			return Decision{}, fmt.Errorf("thread %q isn't one of the threads listed", ta.Thread)
		case seen[t.Label]:
			return Decision{}, fmt.Errorf("two answers for %s; give one", t.Label)
		}
		seen[t.Label] = true
		last := t.last()
		switch ta.Action {
		case "resolve":
			body := strings.TrimSpace(ta.Reply)
			switch {
			case body == "":
				return Decision{}, fmt.Errorf("resolving %s needs a reply that says why", t.Label)
			case len(body) > replyBodyMax:
				return Decision{}, fmt.Errorf("the reply to %s is %d bytes; keep it under %d", t.Label, len(body), replyBodyMax)
			}
			dec.Replies = append(dec.Replies, Reply{Thread: t.ID, LastComment: last.ID, Path: t.Path, Line: t.Line,
				Author: last.Author, Quote: clip(last.Body, replyQuoteMax), URL: last.URL, Body: body, Resolve: true})
		case "fix":
			ins := strings.TrimSpace(ta.Instruction)
			if ins == "" {
				return Decision{}, fmt.Errorf("fixing %s needs an instruction", t.Label)
			}
			what := t.Comments[0].URL
			if f := model.FixReplyFinding(last.Body); f != "" {
				what = f + " (" + what + ")"
			}
			fixes = append(fixes, fmt.Sprintf("%d. %s: %s", len(fixes)+1, what, ins))
		default:
			return Decision{}, fmt.Errorf("action %q for %s isn't resolve or fix", ta.Action, t.Label)
		}
	}
	if len(dec.Replies) == 0 && len(fixes) == 0 {
		return Decision{}, errors.New("no thread answered; hand the PR over (escalate) instead")
	}
	if len(fixes) > 0 {
		dec.Command = "/fs-fix Settle the review findings your last run left needs_human, as the owner asks:\n" + strings.Join(fixes, "\n")
		if len(dec.Command)-len("/fs-fix ") > fullsendInstructionMax {
			return Decision{}, fmt.Errorf("the /fs-fix instruction is %d bytes; fullsend takes up to %d", len(dec.Command)-len("/fs-fix "), fullsendInstructionMax)
		}
	}
	dec.Kind = DecideAnswer
	return dec, nil
}

// runThreadsCase reads the threads fullsend left to a person, asks the
// supervisor, and files its answer: an escalation applies at once, the
// rest waits for you.
func (d *Dispatcher) runThreadsCase(c Case) {
	ctx, cancel := d.caseContext()
	defer cancel()

	p := Proposal{ID: proposalID(c, time.Now()), Created: time.Now()}
	noAnswer := func(why string) Decision {
		p.NoAnswer, p.Note = true, why
		return noAnswerDecision(c, clip(why, 200))
	}
	var dec Decision
	tp := d.trainSnapshot()
	it, ok := caseItem(tp, c)
	title, url, threads, err := "", "", []reviewThread(nil), error(nil)
	var run agentRun
	if ok {
		title, url, threads, err = d.needsHumanThreads(ctx, c.Repo, c.PR)
	}
	switch {
	case !ok:
		dec = noAnswer("the PR isn't in the latest refresh")
	case err != nil:
		dec = noAnswer("can't read the review threads: " + err.Error())
	case len(threads) == 0:
		dec = noAnswer("no thread fullsend left to a person is open now")
	default:
		var aerr error
		dec, run, aerr = d.askThreadsAgent(ctx, c, it, tp, title, url, threads)
		if aerr != nil {
			// supervisor-claude-backend-FR-005: a Claude harness
			// failure waits for the owner; it never falls back, files
			// nothing, and no escalation pretends the run answered.
			var cf *claudeFail
			if errors.As(aerr, &cf) {
				d.waitSupervisorFailure(c, cf)
				return
			}
			dec = noAnswer(aerr.Error())
		}
	}
	p.Log, p.Usage, p.Harness = run.log, run.usage, run.harness
	p.Decision = dec
	p.Status = ProposalPending // replies, resolves and /fs-fix always wait for you
	if dec.Kind == DecideEscalate {
		p.Status = ProposalApplied // it only says so
	}
	d.fileProposal(c, p)
}

// askThreadsAgent asks the supervisor how to settle the threads
// fullsend left, and parses its fenced json answer.
func (d *Dispatcher) askThreadsAgent(ctx context.Context, c Case, it model.Item, tp *trainPlan, title, url string, threads []reviewThread) (Decision, agentRun, error) {
	brief := threadsBrief(c, it, tp.fullsend[c.ID].Epic, title, url, threads, d.fixRunWords(it.Ref(), it.HeadOID, it.Labels))
	var dec Decision
	run, err := d.askAgent(ctx, supKindReplies, c.Repo, fmt.Sprintf("gh-hud fullsend threads: %s#%d", c.Repo, c.PR), brief, "fullsend-threads-"+shortHash(c.ID), false, func(out []byte) error {
		var err error
		dec, err = parseThreadsAnswer(out, c, threads)
		return err
	})
	return dec, run, err
}

// parseThreadsAnswer reads the supervisor's fenced json answer for a
// threads case into a decision.
func parseThreadsAnswer(out []byte, c Case, threads []reviewThread) (Decision, error) {
	block, err := agentJSON(out)
	if err != nil {
		return Decision{}, err
	}
	var a threadsAnswer
	if err := json.Unmarshal([]byte(block), &a); err != nil {
		return Decision{}, fmt.Errorf("the json block doesn't parse: %w", err)
	}
	return a.decision(c, threads)
}

// fileProposal keeps a case's new proposal in place of its old ones and
// notes it. Its run is over.
func (d *Dispatcher) fileProposal(c Case, p Proposal) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.supRunning, c.ID)
	delete(d.supWaiting, c.ID) // an answer filed: the wait is over
	d.proposals = slices.DeleteFunc(d.proposals, func(o Proposal) bool { return o.Decision.Case == c.ID })
	d.proposals = append(d.proposals, p)
	d.supNotes = append(d.supNotes, proposalNote(p, c))
	d.saveProposalsLocked()
	d.resupLocked()
}

// threadsBrief is the supervisor's prompt for a threads case.
func threadsBrief(c Case, it model.Item, epicRef, title, url string, threads []reviewThread, runs string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Findings fullsend left to a maintainer on %s#%d\n\n", c.Repo, c.PR)
	fmt.Fprintf(&b, "%s#%d (%s, %s) is a PR by fullsend's coder bot for a piece of the epic\n", c.Repo, c.PR, oneLine(title), url)
	fmt.Fprintf(&b, "%s. Its head is %s. gh-hud runs the epic; the owner is a maintainer of\n", epicRef, short(it.HeadOID))
	b.WriteString("the repo, and whatever you answer is posted as the owner once the owner approves it.\n\n")
	b.WriteString("fullsend's review bot opened these threads. Its fix agent read each finding and\n" +
		"replied needs_human: a valid or uncertain concern it did not settle. The branch\n" +
		"holds the merge until every thread is resolved, and nothing in fullsend resolves\n" +
		"these. The fix agent reads only its review and the text after /fs-fix: never\n" +
		"these threads' replies.\n")
	if runs != "" {
		fmt.Fprintf(&b, "\nfullsend's %s (a /fs-fix past 10 is refused).\n", runs)
	}
	fmt.Fprintf(&b, "\nUse -R %s on every gh command. Read the PR and its diff (gh pr view %d,\ngh pr diff %d) as far as you need to judge each finding.\n", c.Repo, c.PR, c.PR)
	for _, t := range threads {
		fmt.Fprintf(&b, "\n## %s: %s", t.Label, t.Path)
		if t.Line > 0 {
			fmt.Fprintf(&b, ":%d", t.Line)
		}
		if t.Outdated {
			b.WriteString(" (outdated: the code it's on has changed)")
		}
		b.WriteString("\n")
		for _, cm := range t.Comments {
			who := "@" + cm.Author
			if cm.Bot {
				who += " (bot)"
			}
			fmt.Fprintf(&b, "%s, %s:\n````\n%s\n````\n", who, cm.At.UTC().Format("2006-01-02 15:04"), clipKeep(cm.Body, 1500))
		}
	}
	fmt.Fprintf(&b, `
## How to answer
For each thread, one of:
- resolve: the finding needs no change (it's wrong, already handled, or not
  worth the change here). Write the owner's reply saying why, first person,
  short and plain, no greeting, no sign-off, no mention of being an agent,
  under %d characters. Approving posts it and resolves the thread.
- fix: the finding is right and the code should change. Write one line for
  fullsend's fix agent: what to change, where (file:line), and the check
  that shows it's done. gh-hud collects these into one /fs-fix.
Leave a thread out when only the owner can decide it, and say so in the
summary. If nothing here is yours to answer, hand the PR over (escalate).

## Answer
End with exactly one fenced json block:
{"kind": "threads", "summary": "<one sentence>",
 "threads": [{"thread": "T1", "action": "resolve", "reply": "<the reply>"},
             {"thread": "T2", "action": "fix", "instruction": "<one line>"}]}
or {"kind": "escalate", "summary": "<why it's the owner's>", "options": ["<up to 5>"]}
`, replyBodyMax)
	return b.String()
}

// postThreadsAnswer posts an approved threads answer, as you: each reply
// whose thread hasn't moved, resolving its thread, then the /fs-fix. It
// says what it did.
func (d *Dispatcher) postThreadsAnswer(dec Decision) (string, error) {
	tp := d.trainSnapshot()
	if tp == nil {
		return "", errors.New("no refresh yet")
	}
	fc, ok := tp.fullsend[dec.Case]
	switch {
	case !ok:
		return "", fmt.Errorf("case %q is closed", dec.Case)
	case fc.Stamp != dec.Facts.Stamp:
		return "", errors.New("the PR changed since the supervisor looked")
	}
	it, ok := tp.open[fmt.Sprintf("%s#%d", fc.Repo, fc.Num)]
	if !ok {
		return "", errors.New("the PR isn't in the latest refresh")
	}
	if why := d.fixSpent(it.Ref(), it.HeadOID); dec.Command != "" && why != "" {
		return "", errors.New(why)
	}
	ctx, cancel := context.WithTimeout(context.Background(), replyPostTimeout)
	defer cancel()
	var parts, errs []string
	if len(dec.Replies) > 0 {
		_, _, threads, err := d.needsHumanThreads(ctx, fc.Repo, fc.Num)
		if err != nil {
			return "", fmt.Errorf("can't read the review threads again: %w", err)
		}
		posted, moved, perrs := d.postDrafts(ctx, fc.Repo, dec.Replies, threads)
		errs = append(errs, perrs...)
		resolved := 0
		for _, r := range posted {
			if !r.Resolve {
				continue
			}
			if err := d.mutate(ctx, resolveThreadMutation, map[string]any{"id": r.Thread}, nil); err != nil {
				errs = append(errs, fmt.Sprintf("resolve %s: %s", replyWhere(r), clip(err.Error(), 160)))
				continue
			}
			resolved++
		}
		parts = append(parts, fmt.Sprintf("posted %s and resolved %d", replyCount(len(posted), ""), resolved))
		if moved > 0 {
			parts = append(parts, fmt.Sprintf("%s left out: the thread moved since the draft", replyCount(moved, "")))
		}
	}
	if dec.Command != "" {
		if _, err := d.postCommand(ctx, it, "fs-fix", dec.Command); err != nil {
			errs = append(errs, err.Error())
		} else {
			parts = append(parts, "posted /fs-fix")
		}
	}
	what := strings.Join(parts, "; ") + fmt.Sprintf(" on %s#%d", fc.Repo, fc.Num)
	if len(errs) > 0 {
		return what, fmt.Errorf("%s; failed: %s", what, strings.Join(errs, "; "))
	}
	return what, nil
}

// answerWords is a threads answer in a few words: "2 replies (resolving)
// and /fs-fix for 1".
func answerWords(dec Decision) string {
	var parts []string
	if n := len(dec.Replies); n > 0 {
		parts = append(parts, replyCount(n, "")+" resolving their threads")
	}
	if dec.Command != "" {
		parts = append(parts, "/fs-fix for "+replyFixCount(dec.Command))
	}
	return strings.Join(parts, " and ")
}

// replyFixCount is how many findings a threads /fs-fix names.
func replyFixCount(cmd string) string {
	n := strings.Count(cmd, "\n")
	if n == 1 {
		return "1 finding"
	}
	return fmt.Sprintf("%d findings", n)
}

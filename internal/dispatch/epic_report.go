package dispatch

// Run reports for epic pieces (issue #22): when a piece's run ends and no
// PR shows up for it, gh-hud keeps a report of the run (where it ran, its
// status, the agent's last message, why it failed) and asks the read-only
// supervisor what it makes of it:
//
//   - retry: another run can get it done. The next run starts without the
//     usual wait, and its plan file carries the supervisor's hint.
//   - human: it needs a person first (a question only you can answer, a
//     missing permission, an issue that's unclear). The piece needs you;
//     starting a run on it yourself (a in the Plan tab) or a PR for it
//     moves it on.
//
// Without a supervisor (or when its review fails) the piece goes on as
// before: a wait, then another run, up to max_runs.
//
// A review waits until GitHub has been asked about the piece since the run
// ended, so a PR the run opened is seen first.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
)

const (
	// reportSummaryMax bounds the agent's last message kept in a report.
	reportSummaryMax = 4000
	// reportHintMax bounds the supervisor's hint for the next run.
	reportHintMax = 600
)

// runOn names where a run ran: the workspace, with the machine for a
// worker.
func runOn(machine, workspace string) string {
	switch {
	case workspace == "":
		if machine == "" {
			return "the hub"
		}
		return machine
	case machine == "":
		return workspace
	}
	return machine + ":" + workspace
}

// epicReviewsLocked starts a review of each approved piece's run that
// ended without a PR and has no report yet. mu held.
func (d *Dispatcher) epicReviewsLocked() {
	if d.epicReviewing == nil {
		d.epicReviewing = map[string]bool{}
	}
	sup := d.o().Supervisor.Enabled
	changed := false
	// live is each piece whose run this pass would review, and the run it
	// would review: the sweep below keys an item wait's life on it.
	live := map[string]string{}
	for i := range d.epics {
		if d.reviewPieceRunsLocked(&d.epics[i], sup, live) {
			changed = true
		}
	}
	d.prunePieceWaitsLocked(live)
	if changed {
		d.saveEpicsLocked()
	}
}

// reviewPieceRunsLocked walks one approved epic's ready pieces and
// starts the reviews that are due, reporting whether the epic changed.
// It skips every epic that isn't approved-as-read: not approved, no
// plan, a stale plan, an approval that names another plan. mu held.
func (d *Dispatcher) reviewPieceRunsLocked(e *epic.Epic, sup bool, live map[string]string) bool {
	if e.State != epic.StateApproved || e.Plan == nil || e.Plan.Stale || e.Approved == nil || e.ApprovedPlan != e.Plan.ID {
		return false
	}
	changed := false
	recs := d.pieceRecordsLocked()
	for _, n := range e.Plan.Nodes {
		rec, end, id, ok := d.pieceRunToReview(e, n, recs, sup)
		if !ok {
			continue
		}
		live[n.Ref] = id
		if d.pieceWaitHoldsLocked(n.Ref, id) {
			continue
		}
		d.startPieceReviewLocked(e, n, rec, end, id, sup)
		changed = true
	}
	return changed
}

// pieceRunToReview is the piece's run this pass would review, when
// there is one: a ready piece not already being reviewed, whose newest
// issue run ended — past the unread window, checked against GitHub
// since — that no report covers yet, unless the run needed a person.
// mu held.
func (d *Dispatcher) pieceRunToReview(e *epic.Epic, n epic.Node, recs []Record, sup bool) (Record, time.Time, string, bool) {
	if n.State != epic.NodeReady || d.epicReviewing[n.Ref] {
		return Record{}, time.Time{}, "", false
	}
	rec, ok := lastPieceRecord(recs, n.Ref, *e.Approved)
	if !ok || rec.FinishedAt == nil && rec.ExitCode == nil {
		return Record{}, time.Time{}, "", false // never ran, or still running
	}
	end := recordEnd(rec)
	if unread(rec) && time.Since(end) < epicUnreadWait {
		return Record{}, time.Time{}, "", false // its machine didn't answer yet; the outcome may still come
	}
	if !e.CheckedAt.After(end) {
		return Record{}, time.Time{}, "", false // GitHub hasn't been asked since it ended
	}
	id := runID(rec)
	if r, ok := e.Report(n.Ref); ok && r.RunID == id && (r.Verdict != epic.VerdictReviewing || !sup || rec.HumanNeeded) {
		return Record{}, time.Time{}, "", false // reviewed; one still "reviewing" after a restart is asked again
	}
	return rec, end, id, true
}

// pieceWaitHoldsLocked says whether a Claude wait holds the piece's
// review this pass (supervisor-claude-backend-FR-005/FR-007): a wait
// from another run is a stale episode — dropped, and the re-ask starts
// fresh — while one not yet ready holds the re-ask for its reset. mu
// held.
func (d *Dispatcher) pieceWaitHoldsLocked(ref, id string) bool {
	if w, ok := d.supItemWaiting[supItemKey(supKindPiece, ref)]; ok {
		if w.runID != id {
			delete(d.supItemWaiting, supItemKey(supKindPiece, ref))
		} else if !w.ready(time.Now()) {
			return true
		}
	}
	return false
}

// startPieceReviewLocked files the piece's report for its ended run —
// verdict human when the agent already handed the decision to a
// person, none when no supervisor runs — and asks the supervisor to
// judge it otherwise, in the background on a clone of the epic. mu
// held; the goroutine outlives the lock.
func (d *Dispatcher) startPieceReviewLocked(e *epic.Epic, n epic.Node, rec Record, end time.Time, id string, sup bool) {
	rep := epic.Report{Piece: n.Ref, RunID: id, On: runOn(rec.Machine, rec.Workspace),
		Status: string(runStatus(rec, false, false)), Finished: end,
		Summary: clipKeep(rec.Summary, reportSummaryMax), Reason: firstOf(rec.FinishError, rec.FailReason)}
	if rec.HumanNeeded {
		// The agent already handed the decision to a person; there's
		// nothing for the supervisor to judge.
		rep.Verdict, rep.Why = epic.VerdictHuman, "the agent asked a person to decide (see its comment on the issue)"
	} else if !sup {
		rep.Verdict = epic.VerdictNone
	}
	e.Reports = slices.DeleteFunc(e.Reports, func(r epic.Report) bool { return r.Piece == n.Ref })
	e.Reports = append(e.Reports, rep)
	if sup && !rec.HumanNeeded {
		d.epicReviewing[n.Ref] = true
		ce := cloneEpic(*e)
		d.goEpic(func() { d.reviewPiece(ce, n, rec, rep) })
	}
}

// prunePieceWaitsLocked drops the piece waits whose episode is over:
// the piece was reviewed or its run was replaced, its epic stopped
// being approved, or it left the plan. One still in flight keeps its
// wait — the retry it is running needs the rate count. mu held.
func (d *Dispatcher) prunePieceWaitsLocked(live map[string]string) {
	for k, w := range d.supItemWaiting {
		if w.kind != supKindPiece || d.epicReviewing[w.item] {
			continue
		}
		if live[w.item] != w.runID {
			delete(d.supItemWaiting, k)
		}
	}
}

// pieceRecordsLocked are the dispatch records and fullsend's runs as
// records. mu held.
func (d *Dispatcher) pieceRecordsLocked() []Record {
	if len(d.fullsend) == 0 {
		return d.records
	}
	out := slices.Clone(d.records)
	for _, f := range d.fullsend {
		out = append(out, f.record())
	}
	return out
}

// lastPieceRecord is the newest issue run on a piece since since.
func lastPieceRecord(recs []Record, ref string, since time.Time) (Record, bool) {
	var last Record
	found := false
	for _, r := range recs {
		if r.Ref == ref && r.Task == TaskIssue && !r.StartedAt.Before(since) && (!found || !r.StartedAt.Before(last.StartedAt)) {
			last, found = r, true
		}
	}
	return last, found
}

func recordEnd(r Record) time.Time {
	if r.FinishedAt != nil {
		return *r.FinishedAt
	}
	return r.StartedAt
}

func firstOf(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// clipKeep cuts s to n bytes, keeping its lines.
func clipKeep(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n[… cut]"
}

// pieceVerdict is the supervisor's answer on a piece's run. FollowUp is
// new work the run turned up, proposed as a new piece (replan.go).
type pieceVerdict struct {
	Verdict  string `json:"verdict"`
	Why      string `json:"why"`
	Hint     string `json:"hint"`
	FollowUp *struct {
		Title string `json:"title"`
		Body  string `json:"body"`
	} `json:"follow_up,omitempty"`
}

func (v pieceVerdict) check() error {
	if f := v.FollowUp; f != nil {
		switch {
		case strings.TrimSpace(f.Title) == "" && strings.TrimSpace(f.Body) == "":
			// an empty follow-up is none
		case strings.TrimSpace(f.Title) == "" || len(f.Title) > replanTitleMax:
			return fmt.Errorf("follow_up needs a title under %d characters", replanTitleMax)
		case len(f.Body) > replanBodyMax:
			return fmt.Errorf("the follow_up body is %d bytes; keep it under %d", len(f.Body), replanBodyMax)
		}
	}
	switch {
	case v.Verdict != epic.VerdictRetry && v.Verdict != epic.VerdictHuman && v.Verdict != epic.VerdictDrop:
		return fmt.Errorf("verdict %q isn't retry, human or drop", v.Verdict)
	case strings.TrimSpace(v.Why) == "":
		return fmt.Errorf("why is empty")
	case len(v.Hint) > reportHintMax:
		return fmt.Errorf("the hint is %d bytes; keep it under %d", len(v.Hint), reportHintMax)
	}
	return nil
}

// reviewPiece asks the supervisor about a piece's run and records its
// verdict.
func (d *Dispatcher) reviewPiece(e epic.Epic, n epic.Node, rec Record, rep epic.Report) {
	timeout := time.Duration(d.o().Supervisor.TimeoutSecs) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var v pieceVerdict
	run, err := d.askAgent(ctx, supKindPiece, n.Ref, "gh-hud piece: "+n.Ref, pieceBrief(e, n, rec, rep), "piece-"+shortHash(rep.RunID), false, func(out []byte) error {
		block, err := agentJSON(out)
		if err != nil {
			return err
		}
		v = pieceVerdict{}
		if err := json.Unmarshal([]byte(block), &v); err != nil {
			return fmt.Errorf("the json block doesn't parse: %w", err)
		}
		return v.check()
	})

	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.epicReviewing, n.Ref)
	i := slices.IndexFunc(d.epics, func(x epic.Epic) bool { return x.Ref == e.Ref })
	if i < 0 {
		return
	}
	j := slices.IndexFunc(d.epics[i].Reports, func(r epic.Report) bool { return r.Piece == n.Ref && r.RunID == rep.RunID })
	if j < 0 {
		return // a newer run replaced it
	}
	r := &d.epics[i].Reports[j]
	r.Log = run.log
	// supervisor-claude-backend-FR-005: a Claude harness failure waits —
	// the report stays "reviewing" (the state a restart re-asks), its Why
	// carries the wait's reason, and the next pass re-asks when the wait
	// is ready (FR-007). No opencode review starts, and no can't-review
	// note: the wait's note and its alert are the record.
	var cf *claudeFail
	if errors.As(err, &cf) {
		w := d.waitSupervisorItemLocked(supKindPiece, n.Ref, rep.RunID, cf)
		r.Why = w.reason
		d.saveEpicsLocked()
		return
	}
	d.clearSupervisorItemWaitLocked(supKindPiece, n.Ref)
	if err != nil {
		r.Verdict, r.Why = epic.VerdictNone, "the review failed: "+clip(err.Error(), 200)
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: can't review %s's run: %s", e.Ref, n.Ref, clip(err.Error(), 160)))
	} else {
		r.Verdict, r.Why, r.Hint = v.Verdict, oneLine(v.Why), oneLine(v.Hint)
		d.keepVerdictLocked(rep.RunID, r.Verdict, r.Why)
		what := "another run can do it"
		switch v.Verdict {
		case epic.VerdictHuman:
			what = "it needs you"
		case epic.VerdictDrop:
			what = "the supervisor proposes dropping it (approve or reject in the Plan tab)"
			d.proposeReplanLocked(i, epic.Replan{Kind: epic.ReplanDrop, Piece: n.Ref, Why: r.Why})
		}
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: %s's run on %s left no PR; %s: %s", e.Ref, n.Ref, rep.On, what, clip(r.Why, 200)))
		if f := v.FollowUp; f != nil && strings.TrimSpace(f.Title) != "" {
			d.proposeReplanLocked(i, epic.Replan{Kind: epic.ReplanFollowUp, Piece: n.Ref, Title: oneLine(f.Title), Body: strings.TrimSpace(f.Body), Why: r.Why})
			d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: the supervisor proposes a new piece from %s's run: %s (approve or reject in the Plan tab)", e.Ref, n.Ref, clip(f.Title, 120)))
		}
	}
	d.saveEpicsLocked()
}

// keepVerdictLocked copies the supervisor's verdict on a piece run onto
// its Record: the epic keeps only its latest report per piece, and the
// verdicts are what a later choice of runner learns from. mu held.
func (d *Dispatcher) keepVerdictLocked(id, verdict, why string) {
	for i := range d.records {
		if runID(d.records[i]) == id {
			d.records[i].PieceVerdict, d.records[i].PieceVerdictWhy = verdict, why
			_ = d.saveStateLocked()
			return
		}
	}
}

// pieceBrief is the supervisor's prompt for a piece's run.
func pieceBrief(e epic.Epic, n epic.Node, rec Record, rep epic.Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# A run on %s ended without a PR\n\n", n.Ref)
	fmt.Fprintf(&b, "%s is a piece of the epic %s (%s)", n.Ref, e.Ref, oneLine(e.Title))
	if n.Phase != "" {
		fmt.Fprintf(&b, ", %s", oneLine(n.Phase))
	}
	fmt.Fprintf(&b, ". Its title: %s\n\n", oneLine(n.Title))
	switch {
	case rec.Runner == fullsendMachine:
		b.WriteString("gh-hud posted /fs-code on the issue, as its owner, and fullsend's code agent\n" +
			"(a GitHub workflow in the repo) ran on it; it reports its start and end in a\n" +
			"status comment on the issue, and any no-PR or failure notice in another. The run\n" +
			"ended, but no open or merged PR closes the issue. Say whether another /fs-code\n" +
			"can get it done, or whether a person has to act first.\n\n")
	case rec.Harness == HarnessLean:
		fmt.Fprintf(&b, "gh-hud started a headless %s agent on it, with the issue prompt and the epic's\n"+
			"context in a note after it (no plan file), and the run ended, but no open or\n"+
			"merged PR closes the issue. Say whether another run can get it done, or whether\n"+
			"a person has to act first.\n\n", rec.Agent)
	default:
		b.WriteString("gh-hud started an agent on it (the issue task, with a one-item plan file) and\n" +
			"the run ended, but no open or merged PR closes the issue. Say whether another\n" +
			"run can get it done, or whether a person has to act first.\n\n")
	}
	fmt.Fprintf(&b, "## The run\n- on: %s\n- status: %s\n- started: %s, ended: %s\n",
		rep.On, rep.Status, rec.StartedAt.UTC().Format(time.RFC3339), rep.Finished.UTC().Format(time.RFC3339))
	if rec.Result != "" {
		fmt.Fprintf(&b, "- result: %s\n", rec.Result)
	}
	if rep.Reason != "" {
		fmt.Fprintf(&b, "- failure: %s\n", oneLine(rep.Reason))
	}
	if rec.Branch != "" {
		fmt.Fprintf(&b, "- branch left checked out: %s\n", rec.Branch)
	}
	if len(rec.Pushed) > 0 {
		fmt.Fprintf(&b, "- commits pushed during the run: %s\n", strings.Join(rec.Pushed, "; "))
	}
	if len(rec.Left) > 0 {
		fmt.Fprintf(&b, "- left behind: %s\n", strings.Join(rec.Left, "; "))
	}
	b.WriteString("\n## The agent's last message\n")
	if rep.Summary == "" {
		b.WriteString("(none recorded)\n")
	} else {
		b.WriteString("````\n" + rep.Summary + "\n````\n")
	}
	if len(e.Plan.Rules) > 0 {
		b.WriteString("\n## The epic's rules\n")
		for _, r := range e.Plan.Rules {
			b.WriteString("- " + oneLine(r) + "\n")
		}
	}
	repo, number, _ := strings.Cut(n.Ref, "#")
	fmt.Fprintf(&b, `
## How to judge
- You may look at the issue and its comments (gh issue view %s -R %s --comments)
  and the repo's PRs; don't open more than you need.
- retry: the run hit something another run can get past: a flaky test, a
  timeout, an interruption, a step it skipped, a wrong turn you can point
  out. Put what the next run should do differently in hint.
- human: a person has to act first: the agent asked a question only a person
  can answer, it needs a decision, a permission or a secret, the issue is
  unclear, or the work would break one of the epic's rules.
- drop: the piece isn't needed: the run showed it's already done another
  way, made moot by another piece, or not wanted. Say why with evidence.
  gh-hud proposes closing the issue as not planned; nothing happens until
  the owner approves.
- follow_up (optional, with any verdict): the run turned up new work the
  epic needs that no listed piece covers, e.g. a prerequisite or a bug it
  found. Give a title and a short body for a new issue. gh-hud proposes
  opening it as a new piece; nothing happens until the owner approves.
  Leave it out unless the evidence is clear.
- Say why in one sentence. Keep the hint to two sentences, or leave it empty.

## Answer
End with exactly one fenced json block:
{"verdict": "retry" | "human" | "drop", "why": "<one sentence>", "hint": "<for the next run, or empty>",
 "follow_up": {"title": "<new issue title>", "body": "<what and why>"} or omit it}
`, number, repo)
	return b.String()
}

// pieceReport is the report on a piece's latest run, when it's about the
// run given.
func pieceReport(e epic.Epic, piece string, r *Run) (epic.Report, bool) {
	if r == nil {
		return epic.Report{}, false
	}
	rep, ok := e.Report(piece)
	if !ok || rep.RunID != r.ID {
		return epic.Report{}, false
	}
	return rep, true
}

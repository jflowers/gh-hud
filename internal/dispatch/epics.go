package dispatch

// Epics (issue #22, slice 1): enroll an epic issue, read it as a plan, keep
// each piece's status current, and record your approval of the plan.
//
// Reading an epic takes two sources, merged (package epic):
//
//   - prose: the read-only supervisor agent reads the epic's body and the
//     issues and PRs it mentions, and proposes the pieces, their phases,
//     what each waits on, gates that only you can clear, and the rules
//     every piece must respect. gh-hud refuses refs the body doesn't
//     mention, PRs as pieces, and cycles; a refused answer gets one retry.
//   - blocked_by: GitHub's blocked-by links of the pieces.
//   - sub_issues: the epic's GitHub sub-issues, each a piece.
//   - task_list: the first issue on each checkbox line of the body, each a
//     piece, unless the supervisor skipped it on purpose.
//
// When the body mentions nothing but sub-issues and task-list issues, the
// plan is built from them and the blocked-by links alone, without the
// supervisor.
//
// Status comes from GitHub on every refresh, never from the body's
// checkboxes. Approving a plan is consent to start its ready pieces within
// the epic's caps (epic_run.go). A plan whose epic body changes is marked
// stale and read again on its own, with the old plan in the brief so what
// didn't change keeps its wording: a reread that gives the same plan keeps
// your approval; a different one waits for it again. A gate only you can
// clear is cleared with ClearEpicGate, and stays cleared across rereads
// while the piece has the same gate.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/nameguard"
	"github.com/jflowers/gh-hud/internal/releases"
)

const (
	epicsName = "epics.json"
	// epicCheckEvery is how often the pieces' status is refreshed.
	epicCheckEvery = 2 * time.Minute
	// epicMaxMentions bounds the refs an epic's read looks at.
	epicMaxMentions = 80
	// epicBodyMax bounds the body text the planner gets.
	epicBodyMax = 30000
	// epicReadFloor is the least time a read gets.
	epicReadFloor = 20 * time.Minute
	// epicFactsBatch is how many refs one GraphQL query asks about.
	epicFactsBatch = 25
)

// Epics returns the enrolled epics, oldest first.
func (d *Dispatcher) Epics() []epic.Epic {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refreshFollowerLocked()
	out := make([]epic.Epic, len(d.epics))
	for i, e := range d.epics {
		out[i] = cloneEpic(e)
		out[i].Runs, out[i].RunBudget = d.epicBudgetLocked(e)
	}
	return out
}

// epicBudgetLocked is how many runs an approved epic's pieces have started
// since its approval, and its run budget (0: no limit, or not approved).
// mu held.
func (d *Dispatcher) epicBudgetLocked(e epic.Epic) (used, budget int) {
	if e.State != epic.StateApproved || e.Approved == nil || e.Plan == nil {
		return 0, 0
	}
	refs := map[string]bool{}
	for _, n := range e.Plan.Nodes {
		refs[n.Ref] = true
	}
	for _, r := range d.pieceRecordsLocked() {
		if r.Task == TaskIssue && refs[r.Ref] && !r.StartedAt.Before(*e.Approved) {
			used++
		}
	}
	return used, d.o().Epics.RunBudget()
}

func clonePlan(in *epic.Plan) *epic.Plan {
	if in == nil {
		return nil
	}
	p := *in
	p.Nodes = slices.Clone(p.Nodes)
	for i := range p.Nodes {
		p.Nodes[i].After = slices.Clone(p.Nodes[i].After)
		p.Nodes[i].Area = slices.Clone(p.Nodes[i].Area)
	}
	p.Sources, p.Rules, p.Skipped = slices.Clone(p.Sources), slices.Clone(p.Rules), slices.Clone(p.Skipped)
	return &p
}

func cloneEpic(e epic.Epic) epic.Epic {
	e.Plan = clonePlan(e.Plan)
	e.ApprovedSnapshot = clonePlan(e.ApprovedSnapshot)
	e.Changes = slices.Clone(e.Changes)
	e.Labels = slices.Clone(e.Labels)
	if e.Approved != nil {
		t := *e.Approved
		e.Approved = &t
	}
	e.Reports = slices.Clone(e.Reports)
	e.Replans = slices.Clone(e.Replans)
	e.ApprovedAdds = slices.Clone(e.ApprovedAdds)
	return e
}

// EnrollEpic adds an epic issue, by URL or owner/repo#N, and starts reading
// it. It returns the epic's ref.
func (d *Dispatcher) EnrollEpic(target string) (string, error) {
	if !d.owns() {
		return "", d.followerErr()
	}
	repo, num, ok := epic.ParseRef(target)
	if !ok {
		return "", fmt.Errorf("%q isn't an issue URL or owner/repo#N", target)
	}
	ref := epic.Ref(repo, num)
	d.mu.Lock()
	if slices.ContainsFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref }) {
		d.mu.Unlock()
		return ref, fmt.Errorf("%s is already enrolled", ref)
	}
	d.epics = append(d.epics, epic.Epic{Ref: ref, Enrolled: time.Now(), State: epic.StateReading})
	d.saveEpicsLocked()
	d.startEpicReadLocked(ref)
	d.mu.Unlock()
	return ref, nil
}

// DropEpic stops tracking an epic. Nothing on GitHub changes.
func (d *Dispatcher) DropEpic(ref string) error {
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref })
	if i < 0 {
		return fmt.Errorf("%s isn't enrolled", ref)
	}
	d.epics = slices.Delete(d.epics, i, i+1)
	d.saveEpicsLocked()
	return nil
}

// RereadEpic reads an epic again; a new plan needs approving again.
func (d *Dispatcher) RereadEpic(ref string) error {
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref })
	if i < 0 {
		return fmt.Errorf("%s isn't enrolled", ref)
	}
	if d.epicReading[ref] {
		return fmt.Errorf("%s is being read already", ref)
	}
	d.epics[i].State, d.epics[i].Error = epic.StateReading, ""
	d.saveEpicsLocked()
	d.startEpicReadLocked(ref)
	return nil
}

// ApproveEpic approves an epic's plan. planID must be the plan you saw, so
// a plan that changed underneath isn't approved by accident; "" approves
// the current one.
func (d *Dispatcher) ApproveEpic(ref, planID string) error {
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.approveEpicLocked(ref, planID)
}

// approveEpicLocked is ApproveEpic with the mutex already held, for the
// one caller that settles more than the epic in the same critical
// section: an objection window's approve (objection_window.go, FR-012),
// which flips the window and records the settlement only because the
// epic it just approved did apply — the two commit together, and a
// guard that refuses leaves both untouched with the window still open.
// d.mu is held.
func (d *Dispatcher) approveEpicLocked(ref, planID string) error {
	i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref })
	if i < 0 {
		return fmt.Errorf("%s isn't enrolled", ref)
	}
	e := &d.epics[i]
	switch {
	case e.Plan == nil:
		return fmt.Errorf("%s has no plan yet", ref)
	case planID != "" && planID != e.Plan.ID:
		return fmt.Errorf("%s's plan changed (now %s): look at it again", ref, e.Plan.ID)
	case e.Plan.Stale:
		return fmt.Errorf("%s changed since its plan was read: reread it first", ref)
	case e.ApprovedPlan == e.Plan.ID:
		// Approving it again grants a fresh run budget, once the last is
		// spent: the counts start over.
		if used, budget := d.epicBudgetLocked(*e); budget == 0 || used < budget {
			return fmt.Errorf("%s's plan is already approved", ref)
		}
	}
	now := time.Now()
	e.Approved, e.ApprovedPlan, e.State = &now, e.Plan.ID, epic.StateApproved
	e.ApprovedSnapshot, e.Changes = clonePlan(e.Plan), nil
	d.saveEpicsLocked()
	return nil
}

// holdLabel is the label among labels that holds an epic or a piece: the
// hold label (auto-merge's "don't merge yet", here "don't start yet") or
// the human-gate label (a person handles it). "" when neither is there.
func (d *Dispatcher) holdLabel(labels []string) string {
	for _, want := range []string{d.o().AutoMerge.HoldLabel, d.o().HumanGate} {
		if want == "" {
			continue
		}
		for _, l := range labels {
			if strings.EqualFold(l, want) {
				return l
			}
		}
	}
	return ""
}

// noteFinishedLocked keeps e.Complete, e.Summary and the outcome wait
// (e.PiecesDone, e.WaitsOn, e.WaitingSince) in step with whether the
// epic is finished — every piece done or dropped and its outcome
// holding — and says so once when it first is. A finished epic whose
// outcome doesn't hold yet waits: it stays open, showing what it waits
// on, until the wait ends (issue #1036). The epic owns the state
// (epic.Epic); the dispatcher supplies the wait from its snapshots.
func (d *Dispatcher) noteFinishedLocked(e *epic.Epic) {
	if !e.Finished() {
		e.ResetFinish()
		return
	}
	now := time.Now()
	e.StampPiecesDone(now)
	wait, _, _, _ := d.outcomeWait(*e)
	newWait, justFinished := e.NoteOutcomeWait(wait, now)
	if newWait {
		// The pieces are done but the outcome isn't holding yet: the
		// epic stays open, showing its wait. Complete stays nil, so
		// nothing finishes it and the summary isn't drafted over a wait.
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: all %d pieces are finished; it now waits on %s (outcome %s)", e.Ref, len(e.Plan.Nodes), wait, epic.Defaulted(e.Plan.Outcome)))
	}
	if justFinished {
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: all %d pieces are finished. Finish it to post a summary and close it (gh-hud epic finish %s)", e.Ref, len(e.Plan.Nodes), e.Ref))
	}
}

// outcomeWait is what a finished epic still waits on before its
// outcome holds, the wait's kind — "release" or "rollout" — or ""
// when the outcome holds and the epic can finish, and the repo's
// latest release as the releases watcher holds it, with whether the
// watcher covers the repo at all: the stall case's Cut Release action
// reads the release without fetching it a second time. merged always
// holds. released holds once the repo's latest release was published
// after the pieces were done; rolled-out once that release's rollout
// is done too. Both come from what the hub already fetched — the
// releases snapshot and the toolkit's — so a wait costs no GitHub
// budget. What can't be checked (the repo isn't watched, the toolkit
// is off) waits, saying so: gh-hud never mistakes unknown for done
// (issue #1036). Before the releases watcher's first read the epic
// keeps the wait it already carries: a held finish holds, and neither
// a finish nor a wait is churned by the startup window. An epic with
// no plan has no outcome to judge: it
// keeps the wait it already carries and is never finished on the
// unknown. Caller holds d.mu.
func (d *Dispatcher) outcomeWait(e epic.Epic) (wait, kind string, rel releases.Repo, watched bool) {
	if e.Plan == nil {
		return e.WaitsOn, "", releases.Repo{}, false
	}
	oc := epic.Defaulted(e.Plan.Outcome)
	if oc == epic.OutcomeMerged || e.PiecesDone == nil {
		return "", "", releases.Repo{}, false
	}
	repo, _, _ := epic.ParseRef(e.Ref)
	rel, watched, read := d.latestReleaseLocked(repo)
	if !watched || rel.ReleasedAt.IsZero() {
		wait, kind = unknownWait(e, repo, rel, watched, read)
		return wait, kind, rel, watched
	}
	if !rel.ReleasedAt.After(*e.PiecesDone) {
		return fmt.Sprintf("a release of %s (latest %s predates the pieces)", repo, rel.Latest), "release", rel, watched
	}
	if oc == epic.OutcomeReleased {
		return "", "", rel, watched
	}
	// rolled-out: the release is out; its rollout is the wait.
	if d.rollSrc == nil {
		return "the rollout of " + rel.Latest + " (the toolkit is off)", "rollout", rel, watched
	}
	done, state := d.rollSrc.RolloutDone(repo, rel.Latest)
	switch {
	case done:
		return "", "", rel, watched
	case state != "":
		return "the rollout of " + rel.Latest + " (" + state + ")", "rollout", rel, watched
	}
	return "the rollout of " + rel.Latest, "rollout", rel, watched
}

// unknownWait is what a finished epic waits on when the releases
// snapshot can't judge its outcome: the watcher hasn't finished its
// first read, doesn't cover the repo, couldn't read its latest
// release, or the repo has published none. Each cause says itself:
// the remedy that clears one (the manifest, a first release, the
// watcher's fetch) must not answer another, and the startup window's
// empty snapshot leaves coverage unknown, so its fall-through names
// the read, never a non-coverage it can't know. An epic that already
// carries state keeps it through that window — a held finish holds,
// a wait keeps its text and its clock — and unknown is never
// mistaken for done (issue #1036).
func unknownWait(e epic.Epic, repo string, rel releases.Repo, watched, read bool) (wait, kind string) {
	if !read && (e.Complete != nil || e.WaitsOn != "") {
		if e.Complete != nil {
			return "", ""
		}
		return e.WaitsOn, ""
	}
	if !read {
		return "a release of " + repo + " (the releases watcher hasn't read it yet)", "release"
	}
	if !watched {
		return "a release of " + repo + " (the releases watcher isn't watching it)", "release"
	}
	if rel.Err != "" {
		return "a release of " + repo + " (its latest release couldn't be read)", "release"
	}
	return "a release of " + repo + " (none published yet)", "release"
}

// latestReleaseLocked is the repo's latest release from the releases
// watcher, whether the watcher covers the repo at all, and whether the
// watcher has finished a read: Snapshot.CheckedAt is zero until the
// first read lands, so an unread snapshot is the startup window where
// nothing is known yet. With no source at all the watcher is off, not
// starting up — that reads as read. Caller holds d.mu.
func (d *Dispatcher) latestReleaseLocked(repo string) (rel releases.Repo, watched, read bool) {
	if d.relSrc == nil {
		return releases.Repo{}, false, true
	}
	snap := d.relSrc.Snapshot()
	read = !snap.CheckedAt.IsZero()
	for _, r := range snap.Repos {
		if r.Repo == repo {
			return r, true, read
		}
	}
	return releases.Repo{}, false, read
}

// releaseSourceReadLocked reports whether the releases watcher has
// finished a read. Until it has — the hub just started — its snapshot
// is empty and everything about releases is unknown; a watcher that
// isn't configured is off, not starting up, and reads as read. Caller
// holds d.mu.
func (d *Dispatcher) releaseSourceReadLocked() bool {
	if d.relSrc == nil {
		return true
	}
	return !d.relSrc.Snapshot().CheckedAt.IsZero()
}

// FinishEpic posts a finished epic's summary on it, as you, and closes it
// as completed. planID must be the plan you saw finished ("" for the
// current one). A finish retried after the close failed doesn't post the
// summary again.
func (d *Dispatcher) FinishEpic(ref, planID string) error {
	if !d.owns() {
		return d.followerErr()
	}
	d.mu.Lock()
	i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref })
	if i < 0 {
		d.mu.Unlock()
		return fmt.Errorf("%s isn't enrolled", ref)
	}
	e := d.epics[i]
	d.mu.Unlock()
	switch {
	case e.State == epic.StateClosed:
		return fmt.Errorf("%s is already closed", ref)
	case e.Plan == nil:
		return fmt.Errorf("%s has no plan yet", ref)
	case planID != "" && planID != e.Plan.ID:
		return fmt.Errorf("%s's plan changed (now %s): look at it again", ref, e.Plan.ID)
	case !e.Finished() || e.Complete == nil || e.Summary == "":
		return fmt.Errorf("%s isn't finished: every piece of its approved plan must be done or dropped", ref)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	issueID, err := d.epicIssueID(ctx, ref)
	if err != nil {
		return err
	}
	comment := e.SummaryComment
	if comment == "" {
		repo, _, _ := epic.ParseRef(ref)
		if err := nameguard.Check(repo, e.Summary); err != nil {
			return fmt.Errorf("posting the summary: %w", err)
		}
		var out struct {
			AddComment struct {
				CommentEdge struct {
					Node struct {
						ID string `json:"id"`
					} `json:"node"`
				} `json:"commentEdge"`
			} `json:"addComment"`
		}
		if err := d.mutate(ctx, addCommentMutation, map[string]any{"id": issueID, "body": e.Summary}, &out); err != nil {
			return fmt.Errorf("posting the summary: %w", err)
		}
		comment = out.AddComment.CommentEdge.Node.ID
		if comment == "" {
			comment = "posted"
		}
		d.setEpic(ref, func(e *epic.Epic) { e.SummaryComment = comment })
	}
	if err := d.mutate(ctx, closeIssueMutation, map[string]any{"id": issueID}, nil); err != nil {
		return fmt.Errorf("the summary is posted, but closing %s failed (finish again to retry the close): %w", ref, err)
	}
	d.setEpic(ref, func(e *epic.Epic) {
		now := time.Now()
		e.State, e.Closed, e.ClosedNote = epic.StateClosed, &now, "finished by gh-hud"
	})
	return nil
}

// setEpic edits an enrolled epic and saves; a dropped one is left alone.
func (d *Dispatcher) setEpic(ref string, f func(*epic.Epic)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref }); i >= 0 {
		f(&d.epics[i])
		d.saveEpicsLocked()
	}
}

// ClearEpicGate clears a piece's gate: you say the condition holds. piece
// is owner/repo#N, or #N in the epic's repo.
func (d *Dispatcher) ClearEpicGate(ref, piece string) error {
	if !d.owns() {
		return d.followerErr()
	}
	repo, _, _ := epic.ParseRef(ref)
	if strings.HasPrefix(piece, "#") {
		piece = repo + piece
	}
	if r, n, ok := epic.ParseRef(piece); ok {
		piece = epic.Ref(r, n)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref })
	if i < 0 {
		return fmt.Errorf("%s isn't enrolled", ref)
	}
	e := &d.epics[i]
	if e.Plan == nil {
		return fmt.Errorf("%s has no plan yet", ref)
	}
	j := slices.IndexFunc(e.Plan.Nodes, func(n epic.Node) bool { return n.Ref == piece })
	switch {
	case j < 0:
		return fmt.Errorf("%s isn't a piece of %s", piece, ref)
	case e.Plan.Nodes[j].Gate == "":
		return fmt.Errorf("%s has no gate", piece)
	case e.Plan.Nodes[j].Cleared:
		return fmt.Errorf("%s's gate is already cleared", piece)
	}
	n := &e.Plan.Nodes[j]
	n.Cleared = true
	if n.State == epic.NodeGated {
		n.State, n.Note = epic.NodeReady, ""
	}
	d.saveEpicsLocked()
	return nil
}

// epicPass starts the reads and status refreshes that are due, and returns
// the notes of those that ended. Owner only.
func (d *Dispatcher) epicPass() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	notes := d.epicNotes
	d.epicNotes = nil
	due := false
	for i := range d.epics {
		if d.epicPassOneLocked(&d.epics[i]) {
			due = true
		}
	}
	d.pruneEpicWaitsLocked()
	if due && !d.epicChecking {
		d.epicChecking = true
		d.goEpic(func() {
			d.checkEpics()
			d.followFullsend()
			d.writeEpicStatus()
		})
	}
	d.epicReviewsLocked()
	return notes
}

// epicPassOneLocked advances one epic's own state machine and reports
// whether a status refresh is due for it: a reading epic not actually
// reading — e.g. after a restart — starts its read; an errored one
// retries when its wait is ready (supervisor-claude-backend-FR-005/
// FR-007: a Claude failure waits — the same contract a case gets — and
// the next pass retries when the wait lifts: a rate limit after its
// clamped delay, anything else at once; an error with no wait — a
// GitHub failure, or a restart that lost the memory-only one — keeps
// today's behavior: nothing here retries it); a plan holding steady
// past epicCheckEvery is due. mu held.
func (d *Dispatcher) epicPassOneLocked(e *epic.Epic) bool {
	switch {
	case e.State == epic.StateReading && !d.epicReading[e.Ref]:
		d.startEpicReadLocked(e.Ref) // e.g. after a restart
	case e.State == epic.StateError && !d.epicReading[e.Ref]:
		if w, ok := d.supItemWaiting[supItemKey(supKindEpic, e.Ref)]; ok && w.ready(time.Now()) {
			e.State, e.Error = epic.StateReading, ""
			d.startEpicReadLocked(e.Ref)
		}
	case e.Plan != nil && e.State != epic.StateClosed && time.Since(e.CheckedAt) >= epicCheckEvery:
		return true
	}
	return false
}

// pruneEpicWaitsLocked drops the epic waits whose epic can no longer
// retry: closed, re-planned, dropped. One still in error or still
// reading keeps its wait — the retry it holds, or is running, needs
// the rate count. mu held.
func (d *Dispatcher) pruneEpicWaitsLocked() {
	for k, w := range d.supItemWaiting {
		if w.kind != supKindEpic {
			continue
		}
		if i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == w.item }); i < 0 ||
			d.epics[i].State != epic.StateError && d.epics[i].State != epic.StateReading {
			delete(d.supItemWaiting, k)
		}
	}
}

func (d *Dispatcher) startEpicReadLocked(ref string) {
	if d.epicReading == nil {
		d.epicReading = map[string]bool{}
	}
	d.epicReading[ref] = true
	d.goEpic(func() { d.readEpic(ref) })
}

// goEpic runs f in the background, tracked by epicWork.
func (d *Dispatcher) goEpic(f func()) {
	d.epicWork.Add(1)
	go func() {
		defer d.epicWork.Done()
		f()
	}()
}

// ---------------------------------------------------------------------------
// reading

// epicFact is what the epic issue itself says.
type epicIssue struct {
	Ref, Title, URL, Body string
	State                 string   // OPEN or CLOSED
	Labels                []string // label names
	SubIssues             []string // its sub-issues, owner/repo#N, in GitHub's order
}

// epicSubIssuesMax bounds the sub-issues read: a plan has at most 60 pieces.
const epicSubIssuesMax = 60

// readEpic reads one epic into a plan.
func (d *Dispatcher) readEpic(ref string) {
	// Reading a large epic takes a while (dewey#153: ten minutes), so it
	// gets twice the supervisor's timeout, and at least epicReadFloor.
	timeout := max(2*time.Duration(d.o().Supervisor.TimeoutSecs)*time.Second, epicReadFloor)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	d.mu.Lock()
	var prev *epic.Plan
	wasApproved := ""
	if i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref }); i >= 0 && d.epics[i].Plan != nil {
		prev = cloneEpic(d.epics[i]).Plan
		wasApproved = d.epics[i].ApprovedPlan
	}
	d.mu.Unlock()

	plan, iss, log, err := d.planEpic(ctx, ref, prev)

	d.mu.Lock()
	// 259 US3 #5: the delegation gate reads under the mutex here, before
	// the reading flag clears — the convene at the tail must not touch
	// the options after the flag clears, because everything that waits
	// on the read (the UI's polls, a test's next line) starts moving the
	// moment it does. The gate is the pre-check that keeps a
	// non-delegated config from burning reviewer runs; the live list
	// still governs at the convene itself (conveneCouncil), so a reload
	// between here and there fails closed.
	delegatedEpicPlan := d.IsDelegable(delegatedKindEpicPlan)
	delete(d.epicReading, ref)
	i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == ref })
	if i < 0 {
		d.mu.Unlock()
		return // dropped while reading
	}
	e := &d.epics[i]
	e.Log = log
	if iss.Title != "" {
		e.Title, e.URL = iss.Title, iss.URL
	}
	if err != nil {
		// supervisor-claude-backend-FR-005: a Claude harness failure
		// waits — the epic holds in StateError with the reason, no
		// opencode read starts, and FR-007's clamped retry re-reads when
		// the wait lifts (epicPass). Any other failure ends the episode:
		// its error is the record, and nothing retries it here.
		var cf *claudeFail
		if errors.As(err, &cf) {
			d.waitSupervisorItemLocked(supKindEpic, ref, "", cf)
		} else {
			d.clearSupervisorItemWaitLocked(supKindEpic, ref)
		}
		e.State, e.Error = epic.StateError, err.Error()
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: can't read it: %v", ref, clip(err.Error(), 160)))
		d.saveEpicsLocked()
		d.mu.Unlock()
		return
	}
	d.clearSupervisorItemWaitLocked(supKindEpic, ref)
	e.Plan, e.Error, e.CheckedAt = plan, "", time.Now()
	e.Changes = nil
	diff := d.reappraiseEpicLocked(e, ref, wasApproved, plan)
	d.epicReadNoteLocked(ref, wasApproved, e, plan, diff)
	d.saveEpicsLocked()
	planned := e.State == epic.StatePlanned
	d.mu.Unlock()

	// 259 US3 #5: a fresh plan over a delegated epic_plan convenes the
	// epic council before anything opens, the same blindness the case
	// and release kinds run under: each reviewer weighs the plan alone —
	// its steps and its rules, never the planner's reasoning — and
	// answers from councilPlanChoices, approve beside escalate. The
	// convene runs only when the read left the epic planned: an
	// approved plan already got its owner's decision, and a
	// re-agreement over it would be a second say over a settled
	// question. Councils still convene while paused — the brake holds
	// the apply, never the deliberation — and a paused agreement opens
	// a window that freezes at the brake (FR-020): the window's exits
	// are the delegated applies the ApplyGuard refuses while paused
	// (FR-019), so nothing applies until the owner resumes. The kind
	// must be delegated before any reviewer is asked (the gate
	// read above), so a config that delegates nothing burns no reviewer
	// runs here, and the council runs on its own deadline at the
	// supervisor's timeout — a fresh context, never the read's, which is
	// nearly spent — so reviewer timeouts derive from a budget that
	// still has its whole window. An agreement the open guards pass — a
	// gateless plan (FR-008), the repo in epic_plan_repos (FR-009),
	// agreed for approve — opens the objection window (FR-010),
	// notifying the owner it opened (FR-011); anything else opens
	// nothing and the plan waits for the owner exactly as it does
	// without delegation (fail closed).
	if planned && delegatedEpicPlan {
		timeout := time.Duration(d.o().Supervisor.TimeoutSecs) * time.Second
		if timeout <= 0 {
			timeout = 10 * time.Minute
		}
		cctx, ccancel := context.WithTimeout(context.Background(), timeout)
		defer ccancel()
		if verdict, convened := d.conveneCouncil(cctx, d.liveDelegableKinds(), councilConveneInput{
			Kind:    supKindEpic,
			Ref:     ref,
			Options: councilPlanChoices(),
			Plan:    plan,
		}); convened {
			d.openObjectionWindow(ref, plan, verdict)
		}
	}
}

// reappraiseEpicLocked re-checks a freshly read plan against the one
// you approved: rewording alone keeps the approval (gh-hud#118) — the
// approved plan and snapshot move to what was just read — while
// anything structural asks you again, its changes named on the epic.
// The state lands approved or planned either way, and the diff it
// judged returns so the note can quote it. mu held.
func (d *Dispatcher) reappraiseEpicLocked(e *epic.Epic, ref, wasApproved string, plan *epic.Plan) epic.PlanDiff {
	var diff epic.PlanDiff
	if wasApproved != "" && wasApproved != plan.ID && e.ApprovedSnapshot != nil {
		repo, _, _ := epic.ParseRef(ref)
		short := func(r string) string { return epic.Short(repo, r) }
		diff = epic.Diff(e.ApprovedSnapshot, plan)
		if !diff.Structural() || diff.AddsOnly(e.ApprovedAdds) {
			e.ApprovedPlan, e.ApprovedSnapshot = plan.ID, clonePlan(plan)
		} else {
			e.Changes = diff.Lines(short)
		}
	}
	if e.ApprovedPlan == plan.ID {
		e.State = epic.StateApproved
	} else {
		e.State = epic.StatePlanned
	}
	return diff
}

// epicReadNoteLocked notes what a fresh read of an epic found: the
// same plan staying approved, rewording that keeps the approval, a
// changed plan that waits for you, or a first read. mu held.
func (d *Dispatcher) epicReadNoteLocked(ref, wasApproved string, e *epic.Epic, plan *epic.Plan, diff epic.PlanDiff) {
	c := e.Counts()
	switch {
	case wasApproved != "" && wasApproved == plan.ID:
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: read again; the plan is the same, so it stays approved", ref))
	case wasApproved != "" && e.State == epic.StateApproved:
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: read again; only wording changed, so it stays approved: %s",
			ref, clip(strings.Join(diff.Lines(func(r string) string { return r }), "; "), 400)))
	case wasApproved != "" && len(e.Changes) > 0:
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: read again and the plan changed: %s; its pieces wait for you: approve it in the Plan tab (E) or with gh-hud epic approve %s",
			ref, clip(strings.Join(e.Changes, "; "), 400), ref))
	case wasApproved != "":
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: read again and the plan changed (%d pieces: %d done, %d ready); its pieces wait for you: approve it in the Plan tab (E) or with gh-hud epic approve %s",
			ref, len(plan.Nodes), c[epic.NodeDone], c[epic.NodeReady], ref))
	default:
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: plan read (%d pieces: %d done, %d ready): approve it in the Plan tab (E) or with gh-hud epic approve %s",
			ref, len(plan.Nodes), c[epic.NodeDone], c[epic.NodeReady], ref))
	}
}

// planEpic fetches an epic, has the planner read it, checks the answer and
// fills in links and status.
// prev is the plan it had, if any.
func (d *Dispatcher) planEpic(ctx context.Context, ref string, prev *epic.Plan) (*epic.Plan, epicIssue, string, error) {
	iss, err := d.fetchEpicIssue(ctx, ref)
	if err != nil {
		return nil, iss, "", err
	}
	repo, _, _ := epic.ParseRef(ref)
	mentioned := slices.DeleteFunc(epic.MentionedRefs(repo, iss.Body), func(r string) bool { return r == ref })
	if len(mentioned) == 0 && len(iss.SubIssues) == 0 {
		return nil, iss, "", errors.New("the epic mentions no issues or PRs and has no sub-issues")
	}
	if len(mentioned) > epicMaxMentions {
		mentioned = mentioned[:epicMaxMentions]
	}
	facts := d.fetchFacts(ctx, append(slices.Clone(iss.SubIssues), mentioned...))
	tasks := epic.TaskListIssues(slices.DeleteFunc(epic.TaskListRefs(repo, iss.Body), func(r string) bool { return r == ref }), facts)
	others := slices.DeleteFunc(slices.Clone(mentioned), func(r string) bool {
		return slices.Contains(iss.SubIssues, r)
	})
	if !slices.ContainsFunc(others, func(r string) bool { return !slices.Contains(tasks, r) }) {
		// Structured: its sub-issues and task list are the plan. No
		// supervisor read.
		plan, err := epic.FromStructure(iss.SubIssues, tasks, iss.Body, facts)
		if err != nil {
			return nil, iss, "", err
		}
		return d.finishPlan(ctx, plan, iss, prev, facts), iss, "", nil
	}
	// The planner may place the sub-issues even where the body doesn't
	// mention them, and everything the body does mention, its task list
	// included.
	allowed := append(slices.Clone(iss.SubIssues), others...)
	brief := epicBrief(ref, iss, allowed, facts, prev)
	var plan *epic.Plan
	run, err := d.askAgent(ctx, supKindEpic, ref, "gh-hud epic: "+ref, brief, "epic-"+shortHash(ref), false, func(out []byte) error {
		block, err := agentJSON(out)
		if err != nil {
			return err
		}
		var ans epic.Answer
		if err := json.Unmarshal([]byte(block), &ans); err != nil {
			return fmt.Errorf("the json block doesn't parse: %w", err)
		}
		plan, err = epic.BuildPlan(ref, ans, allowed, facts)
		return err
	})
	if err != nil {
		return nil, iss, run.log, err
	}
	// Every sub-issue is a piece, placed by the planner or not; so is every
	// task-list issue the planner didn't skip on purpose.
	epic.MergeSubIssues(plan, iss.SubIssues, facts)
	epic.MergeTaskList(plan, tasks, facts)
	return d.finishPlan(ctx, plan, iss, prev, facts), iss, run.log, nil
}

// finishPlan adds GitHub's blocked-by links and the gates you cleared to
// a plan, works out its status and names it.
func (d *Dispatcher) finishPlan(ctx context.Context, plan *epic.Plan, iss epicIssue, prev *epic.Plan, facts map[string]epic.Fact) *epic.Plan {
	repo, _, _ := epic.ParseRef(iss.Ref)
	// Blocked-by links can point outside what the body mentions.
	epic.MergeBlockedBy(plan, facts)
	epic.CarryCleared(prev, plan)
	var missing []string
	for _, r := range plan.Refs() {
		if _, ok := facts[r]; !ok {
			missing = append(missing, r)
		}
	}
	for r, f := range d.fetchFacts(ctx, missing) {
		facts[r] = f
	}
	epic.Refresh(plan, repo, facts)
	plan.Created, plan.BodyHash = time.Now(), planHash(iss.Body)
	plan.SubIssues = slices.Clone(iss.SubIssues)
	plan.ID = planID(plan)
	return plan
}

// checkbox matches a task-list box, ticked or not.
var checkbox = regexp.MustCompile(`(?m)^(\s*[-*+]\s+)\[[ xX]\]`)

// bodyHash hashes an epic's body with its checkboxes unticked: status
// comes from GitHub, so ticking a box doesn't make the plan stale.
// planHash is what a plan records of its body: bodyHash with blank-line
// runs and the ends trimmed, so the blank lines a removed progress block
// leaves behind (gh-hud#118) don't count as an edit.
func planHash(body string) string {
	return bodyHash(strings.TrimSpace(blankRun.ReplaceAllString(strings.ReplaceAll(body, "\r\n", "\n"), "\n\n")))
}

var blankRun = regexp.MustCompile(`\n[ \t]*\n(?:[ \t]*\n)+`)

// bodyMatches reports whether body (progress blocks already stripped) is
// the one a plan was read from. Plans read before planHash hold bodyHash,
// and older ones a raw hash.
func bodyMatches(body, hash string) bool {
	return planHash(body) == hash || bodyHash(body) == hash || shortHash(body) == hash
}

func bodyHash(body string) string {
	return shortHash(checkbox.ReplaceAllString(strings.ReplaceAll(body, "\r\n", "\n"), "${1}[ ]"))
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])[:12]
}

// planID names a plan by its graph and rules, and — when it isn't
// merged — its outcome, not its status. A merged plan's ID is what it
// always was: no epic's approval is asked again because outcomes
// arrived (issue #1036).
func planID(p *epic.Plan) string {
	var b strings.Builder
	if oc := epic.Defaulted(p.Outcome); oc != epic.OutcomeMerged {
		fmt.Fprintf(&b, "outcome %s\n", oc)
	}
	for _, n := range p.Nodes {
		fmt.Fprintf(&b, "%s|%s|%v|%s\n", n.Ref, n.Phase, n.After, n.Gate)
	}
	for _, r := range p.Rules {
		b.WriteString(r + "\n")
	}
	return shortHash(b.String())[:8]
}

// epicBrief is the planner's prompt.
func epicBrief(ref string, iss epicIssue, mentioned []string, facts map[string]epic.Fact, prev *epic.Plan) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Read the epic %s as a plan\n\n", ref)
	b.WriteString("An epic is an issue that tracks a larger piece of work done through other\n" +
		"issues. Read it and propose its plan: which issues are its pieces, what each\n" +
		"waits on, and the rules every piece must respect. gh-hud will later start\n" +
		"the pieces that are ready, so the order matters.\n\n")
	fmt.Fprintf(&b, "## The epic: %s\n%s\n\n", iss.Title, iss.URL)
	body := iss.Body
	if len(body) > epicBodyMax {
		body = body[:epicBodyMax] + "\n[… cut]"
	}
	b.WriteString("````markdown\n" + body + "\n````\n\n")
	if len(iss.SubIssues) > 0 {
		b.WriteString("## Its GitHub sub-issues\n" +
			"These are pieces whatever the text says: GitHub records them as the\n" +
			"epic's children. Give each its phase, after and gate as the text says;\n" +
			"don't list them in skipped. They are in the list below with the rest.\n")
		for _, r := range iss.SubIssues {
			b.WriteString("- " + r + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("## The issues and PRs it mentions or has as sub-issues (from GitHub, now)\n")
	for _, r := range mentioned {
		f := facts[r]
		kind := "?"
		switch f.Kind {
		case "Issue":
			kind = "issue"
		case "PullRequest":
			kind = "PR"
		}
		state := strings.ToLower(f.State)
		if f.StateReason != "" && f.State == "CLOSED" {
			state += " (" + strings.ToLower(strings.ReplaceAll(f.StateReason, "_", " ")) + ")"
		}
		if f.Merged {
			state = "merged"
		}
		fmt.Fprintf(&b, "- %s [%s, %s] %s\n", r, kind, state, f.Title)
	}
	fmt.Fprintf(&b, `
## How to read it
- The list above already gives each ref's kind, state and title. Open an
  issue or PR only when the epic's text leaves its place in the order
  unclear; don't open each one.
- Pieces are issues the epic means to get done (work items, checklist
  entries, phases' items). Issues and PRs it only mentions for context
  ("Related", background, prior art) are not pieces: list them in skipped.
- Only issues can be pieces. A PR can be something a piece waits on.
- "after" lists what a piece waits on, only when the text says so: phase
  order ("Phase 2 after Phase 1"), "after X merges", "builds on X", "start
  after X". Pieces the text says can run in parallel wait on nothing new.
- "gate" is a condition that isn't an issue or PR and that only a person can
  clear, e.g. "a second refresh proves repetition". Put it on the pieces it
  holds back. Leave it empty otherwise.
- "area" is the files or directories, in the piece's own repo, the piece
  is expected to change, when the epic or the issue says or makes it plain
  (e.g. ["internal/index", "cmd/dewey/reindex.go"]). gh-hud runs pieces
  whose areas overlap one at a time, so their PRs don't conflict. At most 8
  paths, no globs; name a directory rather than every file in it. Leave it
  empty when you can't tell: a wrong area only delays a piece, a missing
  one lets it run alongside the others. You may open an issue to find it.
- "rules" are the epic's constraints every piece must respect: non-goals,
  principles, things never to do (e.g. "never weaken a guard in a repo's
  committed config"). Keep each one sentence under 300 characters, and
  list at most 24, merging related ones rather than dropping any.
- "outcome" is how far this epic tracks its work once its pieces merge:
  "merged" (the default: the merges end it), "released" (a release of the
  repo published after the pieces must be out), or "rolled-out" (that
  release's rollout must be done too). Say "released" or "rolled-out"
  only when the epic's text says the work isn't done at the merge — a
  rollout, a ship, an announce. gh-hud keeps the epic open until the
  outcome holds, and says what it waits on.
- Use the refs exactly as listed above (owner/repo#N). Ignore the body's
  checkboxes: gh-hud takes status from GitHub.

%s
## Answer
End with exactly one fenced json block:
{"nodes": [{"ref": "owner/repo#N", "phase": "<short phase name, e.g. Phase 2, or empty>", "after": ["owner/repo#M"], "gate": "<condition or empty>", "area": ["<path>"]}],
 "rules": ["<rule>"],
 "outcome": "merged",
 "skipped": [{"ref": "owner/repo#N", "why": "<a few words>"}]}
`, prevSection(prev, mentioned))
	return b.String()
}

// prevSection shows the planner the plan it read last time, so a reread
// after an edit keeps what didn't change as it was: the same plan keeps
// your approval.
func prevSection(prev *epic.Plan, mentioned []string) string {
	if prev == nil {
		return ""
	}
	var ans epic.Answer
	for _, n := range prev.Nodes {
		if n.Source != "" && n.Source != epic.SourceProse {
			continue // added from blocked-by links, not the planner's
		}
		// Edges from blocked-by links come back on their own; the planner
		// may only name refs the body mentions.
		after := slices.DeleteFunc(slices.Clone(n.After), func(r string) bool { return !slices.Contains(mentioned, r) })
		ans.Nodes = append(ans.Nodes, epic.AnswerNode{Ref: n.Ref, Phase: n.Phase, After: after, Gate: n.Gate, Area: n.Area})
	}
	ans.Rules = prev.Rules
	ans.Outcome = string(epic.Defaulted(prev.Outcome))
	b, _ := json.MarshalIndent(ans, "", " ")
	return "\n## The plan you read last time\n" +
		"The epic has been edited since. Here is your previous answer. Where the\n" +
		"edit doesn't touch a piece, a phase, a gate or a rule, keep it exactly as it\n" +
		"was, wording included: an unchanged plan keeps the person's approval.\n" +
		"Change only what the edit changed.\n```json\n" + string(b) + "\n```\n"
}

// ---------------------------------------------------------------------------
// status

// epicCheck is what a status refresh learned about one epic: the plan
// refreshed, whether its body changed since the plan was read, whether
// the epic issue closed on GitHub, the label holding it ("" for none),
// the issue's labels, and whether the issue was read at all.
type epicCheck struct {
	plan   *epic.Plan
	stale  bool
	closed bool     // the epic issue is closed on GitHub
	held   string   // the label holding the epic; "" for none
	labels []string // the epic issue's labels, when it was read
	read   bool     // the epic issue was read
}

// checkEpics refreshes every planned epic's status and notices body changes.
func (d *Dispatcher) checkEpics() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	d.mu.Lock()
	var todo []epic.Epic
	for _, e := range d.epics {
		if e.Plan != nil && e.State != epic.StateClosed {
			todo = append(todo, cloneEpic(e))
		}
	}
	d.mu.Unlock()

	results := d.checkEpicPlans(ctx, todo)

	d.mu.Lock()
	defer d.mu.Unlock()
	d.epicChecking = false
	for i := range d.epics {
		e := &d.epics[i]
		r, ok := results[e.Ref]
		if !ok || e.Plan == nil || e.Plan.ID != r.plan.ID {
			continue // reread or dropped meanwhile
		}
		if e.State == epic.StateClosed {
			continue // finished meanwhile
		}
		d.applyEpicCheckLocked(e, r)
	}
	d.saveEpicsLocked()
}

// checkEpicPlans refreshes each epic's plan against GitHub — its
// pieces' status and its own issue — and returns what it learned by
// ref. A refresh that can't read the issue keeps the plan's own
// staleness and reads nothing.
func (d *Dispatcher) checkEpicPlans(ctx context.Context, todo []epic.Epic) map[string]epicCheck {
	results := map[string]epicCheck{}
	for _, e := range todo {
		repo, _, _ := epic.ParseRef(e.Ref)
		facts := d.fetchFacts(ctx, e.Plan.Refs())
		epic.Refresh(e.Plan, repo, facts)
		r := epicCheck{plan: e.Plan, stale: e.Plan.Stale}
		if iss, err := d.fetchEpicIssue(ctx, e.Ref); err == nil {
			// A raw hash is what plans read before bodyHash existed hold.
			r.stale = !bodyMatches(iss.Body, e.Plan.BodyHash) || !slices.Equal(iss.SubIssues, e.Plan.SubIssues)
			r.closed = iss.State == "CLOSED"
			r.labels = iss.Labels
			r.held, r.read = d.holdLabel(iss.Labels), true
		}
		results[e.Ref] = r
	}
	return results
}

// applyEpicCheckLocked carries what a status refresh learned onto the
// epic: the refreshed plan and its staleness, a hold label come or
// gone, a close on GitHub, the pieces finished meanwhile, and the
// fresh read a changed body earns — held by a wait not yet ready
// (supervisor-claude-backend-FR-007), started otherwise. mu held.
func (d *Dispatcher) applyEpicCheckLocked(e *epic.Epic, r epicCheck) {
	fresh := r.stale && !e.Plan.Stale
	r.plan.Stale = r.stale
	e.Plan, e.CheckedAt = r.plan, time.Now()
	if r.read && r.held != e.Held {
		d.noteHeldLabelLocked(e, r.held)
		e.Held = r.held
	}
	if r.read {
		// Confirmed by this read; a check that couldn't read the issue
		// keeps the last confirmed labels, as it keeps Held.
		e.Labels, e.LabelsKnown = r.labels, true
	}
	if r.closed {
		// Closed on GitHub: nothing more starts, and it's no longer
		// checked. Its plan and progress stay as they were.
		now := time.Now()
		e.State, e.Closed, e.ClosedNote = epic.StateClosed, &now, "closed on GitHub"
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s was closed on GitHub: gh-hud stopped working on it", e.Ref))
		return
	}
	d.noteFinishedLocked(e)
	if fresh && !d.epicReading[e.Ref] {
		// supervisor-claude-backend-FR-007: a wait not yet ready
		// holds this read too — a rate limit waits for its clamped
		// retry, or for you; the fresh read below is not it.
		if w, ok := d.supItemWaiting[supItemKey(supKindEpic, e.Ref)]; ok && !w.ready(time.Now()) {
			return
		}
		// Read it again now; its pieces wait until the read ends.
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s changed since its plan was read: reading it again", e.Ref))
		e.State, e.Error = epic.StateReading, ""
		d.startEpicReadLocked(e.Ref)
	}
}

// noteHeldLabelLocked notes a hold label arriving or going: held, its
// pieces never start; released from an approved plan, they start
// again. mu held.
func (d *Dispatcher) noteHeldLabelLocked(e *epic.Epic, held string) {
	if held != "" {
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s has the %s label: none of its pieces start until it's removed", e.Ref, held))
	} else if e.State == epic.StateApproved {
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: the %s label is gone, so its pieces start again", e.Ref, e.Held))
	}
}

// ---------------------------------------------------------------------------
// GitHub

const factFields = `__typename
... on Issue { title url state stateReason
  labels(first: 20) { nodes { name } }
  closedByPullRequestsReferences(first: 10, includeClosedPrs: true) { nodes { number state merged } }
  blockedBy(first: 20) { nodes { number repository { nameWithOwner } } } }
... on PullRequest { title url state merged }`

type factNode struct {
	Typename    string `json:"__typename"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	State       string `json:"state"`
	StateReason string `json:"stateReason"`
	Merged      bool   `json:"merged"`
	ClosedBy    struct {
		Nodes []struct {
			Number int    `json:"number"`
			State  string `json:"state"`
			Merged bool   `json:"merged"`
		} `json:"nodes"`
	} `json:"closedByPullRequestsReferences"`
	Labels struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	} `json:"labels"`
	BlockedBy struct {
		Nodes []struct {
			Number     int `json:"number"`
			Repository struct {
				NameWithOwner string `json:"nameWithOwner"`
			} `json:"repository"`
		} `json:"nodes"`
	} `json:"blockedBy"`
}

func (n factNode) fact() epic.Fact {
	f := epic.Fact{Kind: n.Typename, Title: n.Title, URL: n.URL, State: n.State, StateReason: n.StateReason, Merged: n.Merged}
	for _, p := range n.ClosedBy.Nodes {
		switch {
		case p.Merged:
			f.ClosedBy = append(f.ClosedBy, p.Number)
		case p.State == "OPEN":
			f.OpenPRs = append(f.OpenPRs, p.Number)
		}
	}
	for _, l := range n.Labels.Nodes {
		f.Labels = append(f.Labels, l.Name)
	}
	for _, b := range n.BlockedBy.Nodes {
		f.BlockedBy = append(f.BlockedBy, epic.Ref(b.Repository.NameWithOwner, b.Number))
	}
	return f
}

// query runs a GraphQL query and decodes its data.
func (d *Dispatcher) query(ctx context.Context, q string, out any) error {
	if d.ghQuery != nil {
		return d.ghQuery(ctx, q, out)
	}
	return ghClient().Graphql(ctx, q, nil, out)
}

// fetchFacts asks GitHub about refs, in batches. A batch that fails (a repo
// that doesn't exist fails its whole query) is retried one ref at a time;
// refs GitHub can't answer for are left out.
func (d *Dispatcher) fetchFacts(ctx context.Context, refs []string) map[string]epic.Fact {
	out := map[string]epic.Fact{}
	ask := func(batch []string) error {
		var b strings.Builder
		b.WriteString("query {")
		for i, r := range batch {
			repo, num, _ := epic.ParseRef(r)
			owner, name, _ := strings.Cut(repo, "/")
			fmt.Fprintf(&b, "\n r%d: repository(owner: %q, name: %q) { issueOrPullRequest(number: %d) { %s } }", i, owner, name, num, factFields)
		}
		b.WriteString("\n}")
		var data map[string]*struct {
			Item *factNode `json:"issueOrPullRequest"`
		}
		if err := d.query(ctx, b.String(), &data); err != nil {
			return err
		}
		for i, r := range batch {
			if v := data[fmt.Sprintf("r%d", i)]; v != nil && v.Item != nil {
				out[r] = v.Item.fact()
			}
		}
		return nil
	}
	var valid []string
	for _, r := range refs {
		if _, _, ok := epic.ParseRef(r); ok {
			valid = append(valid, r)
		}
	}
	for start := 0; start < len(valid); start += epicFactsBatch {
		batch := valid[start:min(start+epicFactsBatch, len(valid))]
		if ask(batch) != nil && len(batch) > 1 {
			for _, r := range batch {
				_ = ask([]string{r})
			}
		}
	}
	return out
}

func (d *Dispatcher) fetchEpicIssue(ctx context.Context, ref string) (epicIssue, error) {
	repo, num, ok := epic.ParseRef(ref)
	if !ok {
		return epicIssue{}, fmt.Errorf("bad ref %q", ref)
	}
	owner, name, _ := strings.Cut(repo, "/")
	q := fmt.Sprintf("query { repository(owner: %q, name: %q) { issue(number: %d) { title url body state labels(first: 30) { nodes { name } } subIssues(first: %d) { nodes { number repository { nameWithOwner } } } } } }", owner, name, num, epicSubIssuesMax)
	var data struct {
		Repository *struct {
			Issue *struct {
				Title  string `json:"title"`
				URL    string `json:"url"`
				Body   string `json:"body"`
				State  string `json:"state"`
				Labels struct {
					Nodes []struct {
						Name string `json:"name"`
					} `json:"nodes"`
				} `json:"labels"`
				SubIssues struct {
					Nodes []struct {
						Number     int `json:"number"`
						Repository struct {
							NameWithOwner string `json:"nameWithOwner"`
						} `json:"repository"`
					} `json:"nodes"`
				} `json:"subIssues"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if err := d.query(ctx, q, &data); err != nil {
		return epicIssue{}, err
	}
	if data.Repository == nil || data.Repository.Issue == nil {
		return epicIssue{}, fmt.Errorf("%s isn't an issue GitHub knows", ref)
	}
	i := data.Repository.Issue
	// The progress block isn't plan: editing it neither changes the hash
	// nor reaches the planner (gh-hud#118).
	out := epicIssue{Ref: ref, Title: i.Title, URL: i.URL, Body: epic.StripStatus(i.Body), State: i.State}
	for _, l := range i.Labels.Nodes {
		out.Labels = append(out.Labels, l.Name)
	}
	for _, s := range i.SubIssues.Nodes {
		out.SubIssues = append(out.SubIssues, epic.Ref(s.Repository.NameWithOwner, s.Number))
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// epics.json

func (d *Dispatcher) loadEpicsLocked() {
	d.loadFullsendLocked()
	d.loadFixesLocked()
	d.loadGateLocked()
	path := filepath.Join(d.o().StateDir, epicsName)
	if st, err := os.Stat(path); err == nil {
		d.epicsMod = st.ModTime()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var es []epic.Epic
	if json.Unmarshal(data, &es) == nil {
		for i := range es {
			// Approved before gh-hud kept the approved plan: the current one is it.
			if e := &es[i]; e.ApprovedSnapshot == nil && e.Plan != nil && e.ApprovedPlan == e.Plan.ID {
				e.ApprovedSnapshot = clonePlan(e.Plan)
			}
		}
		d.epics = es
	}
}

func (d *Dispatcher) saveEpicsLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	data, err := json.MarshalIndent(d.epics, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, epicsName)
	if writeAtomic(path, data) {
		if st, err := os.Stat(path); err == nil {
			d.epicsMod = st.ModTime()
		}
	}
}

func ghClient() *gh.Client { return gh.New() }

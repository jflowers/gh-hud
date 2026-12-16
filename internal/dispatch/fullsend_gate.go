package dispatch

// uf review as the gate on fullsend's PRs (PLAN-fullsend.md, phase 4).
// An epic piece's coder-bot PR that fullsend labels ready-for-merge, or
// holds for a maintainer once its own review is settled
// (fullsend_settled.go), gets gh-hud's review run, as you:
//
//	/uf.review-pr N --body-only --result <file>
//
// The result file says what the review posted: its verdict and event,
// the head it read, and each finding (id, severity, file:line, the change
// wanted, how to check it). gh-hud reads it when the run ends, from the
// run's machine, and keeps it in fullsend-gate.json.
//
//   - Changes requested: gh-hud posts /fs-fix with an instruction built
//     from the findings. fullsend fixes, reviews again and labels
//     ready-for-merge, and the next review (uf.review-pr's light mode)
//     checks the prior findings. After gateRounds of these the PR is
//     yours.
//   - Approved with findings (advisories): one /fs-fix round for them,
//     once per PR, before the merge; the review after it decides.
//   - Approved clean: the gate is passed. Auto-merge treats the PR as
//     yours: your approval is the review GitHub wants. Unresolved
//     conversations need you rather than wait silently.
//
// The council reviews the diff on its own: it isn't given fullsend's
// review.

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

	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

const (
	fullsendGateName = "fullsend-gate.json"
	labelReadyMerge  = "ready-for-merge"
	// gateRounds is how many changes-requested /fs-fix posts the gate
	// makes on one PR before it's yours.
	gateRounds = 3
	gateCap    = 500
)

// reviewFinding is one finding in the review's result file.
type reviewFinding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Title    string `json:"title"`
	Change   string `json:"change"`
	Check    string `json:"check"`
}

// reviewResult is the file /uf.review-pr --result writes.
type reviewResult struct {
	Verdict   string          `json:"verdict"`
	Event     string          `json:"event"`
	Posted    bool            `json:"posted"`
	ReviewURL string          `json:"review_url"`
	HeadSHA   string          `json:"head_sha"`
	Mode      string          `json:"mode"`
	Findings  []reviewFinding `json:"findings"`
	Resolved  []string        `json:"resolved"`
}

// gateReview is one gate review gh-hud ran on a PR, and what it did with it.
type gateReview struct {
	Ref     string    `json:"ref"`
	Head    string    `json:"head"`
	Started time.Time `json:"started"`
	Path    string    `json:"path,omitempty"` // the result file, until read
	Machine string    `json:"machine,omitempty"`
	// Read is when the result was read; Err says why there is none.
	Read   *time.Time    `json:"read,omitempty"`
	Err    string        `json:"err,omitempty"`
	Result *reviewResult `json:"result,omitempty"`
	// Fix is when gh-hud posted /fs-fix from this review; Advisory marks
	// the advisories' round.
	Fix      *time.Time `json:"fix,omitempty"`
	FixURL   string     `json:"fix_url,omitempty"`
	Advisory bool       `json:"advisory,omitempty"`
}

func (g gateReview) approved() bool {
	return g.Result != nil && strings.EqualFold(g.Result.Event, "APPROVE")
}

func (g gateReview) changesRequested() bool {
	return g.Result != nil && strings.EqualFold(g.Result.Event, "REQUEST_CHANGES")
}

// gateAct is what the gate does next on a PR.
type gateAct int

const (
	gateNone  gateAct = iota // nothing: the stage stands
	gateStart                // start the review run
	gateFix                  // post /fs-fix from the latest review
)

// gatePiece reports whether the gate applies: a coder-bot PR for an
// approved epic's fullsend piece.
func (d *Dispatcher) gatePiece(it model.Item) bool {
	if !d.fullsendOwnsPR(it) {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.pieceEpicLocked(it) != ""
}

// gateReviewsOn are a PR's gate reviews, oldest first.
func (d *Dispatcher) gateReviewsOn(ref string) []gateReview {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.gateReviewsOnLocked(ref)
}

// gateReviewsOnLocked is gateReviewsOn with mu held.
func (d *Dispatcher) gateReviewsOnLocked(ref string) []gateReview {
	var out []gateReview
	for _, g := range d.gate {
		if g.Ref == ref {
			out = append(out, g)
		}
	}
	return out
}

// gateRoundsSpent is the non-advisory /fs-fix rounds a PR's gate reviews
// have spent: the count the gate posts up to gateRounds of, and the stall
// sweep's retry never goes past.
func gateRoundsSpent(gs []gateReview) int {
	rounds := 0
	for _, g := range gs {
		if g.Fix != nil && !g.Advisory {
			rounds++
		}
	}
	return rounds
}

// gateStage is the gate's stage for a PR (ok false: the gate has nothing
// to say), and what AutoDispatch does on Next.
func (d *Dispatcher) gateStage(it model.Item) (Stage, gateAct, bool) {
	if !d.gatePiece(it) {
		return Stage{}, gateNone, false
	}
	gs := d.gateReviewsOn(it.Ref())
	var last *gateReview
	for i := range gs {
		if gs[i].Head == it.HeadOID {
			last = &gs[i]
		}
	}
	if last == nil {
		reason := "uf review: fullsend says ready-for-merge"
		if !hasLabel(it, labelReadyMerge) {
			if !d.manualSettled(it) {
				return Stage{}, gateNone, false
			}
			reason = "uf review: fullsend's review is settled; it waits on a maintainer (requires-manual-review)"
		}
		if why, live := fixLoopLive(it); live {
			return Stage{Kind: StageWait, Task: TaskReview, Reason: "fullsend: " + why}, gateNone, true
		}
		return Stage{Kind: StageNext, Task: TaskReview, Reason: reason}, gateStart, true
	}
	if last.Read == nil {
		return Stage{Kind: StageWait, Task: TaskReview, Reason: "uf review running"}, gateNone, true
	}
	if last.Err != "" {
		return Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: "uf review: " + last.Err}, gateNone, true
	}
	n := len(last.Result.Findings)
	if last.Fix != nil {
		if fs, ok := d.fixRunStage(it, TaskReview, *last.Fix, "uf review's /fs-fix"); ok {
			return fs, gateNone, true
		}
		if since := time.Since(*last.Fix); since < fullsendFixWait {
			return Stage{Kind: StageWait, Task: TaskReview, Reason: d.withFixRuns(fmt.Sprintf("posted /fs-fix from uf review %s ago; fullsend is on it", since.Round(time.Minute)), it.Ref(), it.HeadOID, it.Labels)}, gateNone, true
		}
		return Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: fmt.Sprintf("fullsend's fix of uf review left the PR at %s", short(it.HeadOID))}, gateNone, true
	}
	switch {
	case last.changesRequested():
		rounds := gateRoundsSpent(gs)
		if why := d.fixSpent(it.Ref(), it.HeadOID); why != "" {
			return Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: "uf review asks for changes, but " + why}, gateNone, true
		}
		if rounds >= gateRounds { // the uf-review case's stage, once it opens
			return Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: fmt.Sprintf("uf review still asks for changes after %d /fs-fix rounds: %s", rounds, last.Result.ReviewURL)}, gateNone, true
		}
		return Stage{Kind: StageNext, Task: TaskReview, Reason: fmt.Sprintf("/fs-fix: %d finding(s) from uf review", n)}, gateFix, true
	case last.approved():
		advised := slices.ContainsFunc(gs, func(g gateReview) bool { return g.Advisory && g.Fix != nil })
		if n > 0 && !advised {
			if d.fixSpent(it.Ref(), it.HeadOID) == "" {
				return Stage{Kind: StageNext, Task: TaskReview, Reason: fmt.Sprintf("/fs-fix: %d advisory finding(s) before the merge", n)}, gateFix, true
			} // no runs left for them: the advisories don't hold the merge
		}
		if !it.ThreadsClear() {
			return Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: "uf review approved; unresolved conversations block the merge"}, gateNone, true
		}
		return Stage{}, gateNone, false // passed: auto-merge takes it
	}
	return Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: fmt.Sprintf("uf review posted %s, not a verdict the gate reads", strings.ToLower(last.Result.Event))}, gateNone, true
}

// gatePassed reports whether uf review approved the PR's head, its
// advisories' round done: auto-merge may take it.
func (d *Dispatcher) gatePassed(it model.Item) bool {
	if !d.gatePiece(it) || it.HeadOID == "" {
		return false
	}
	gs := d.gateReviewsOn(it.Ref())
	advised := slices.ContainsFunc(gs, func(g gateReview) bool { return g.Advisory && g.Fix != nil })
	for i := len(gs) - 1; i >= 0; i-- {
		if g := gs[i]; g.Head == it.HeadOID && g.Read != nil {
			return g.Err == "" && g.approved() && g.Fix == nil &&
				(len(g.Result.Findings) == 0 || advised || d.fixSpent(it.Ref(), it.HeadOID) != "")
		}
	}
	return false
}

// runGate does the gate's next step on a PR: the review run, or the
// /fs-fix post.
func (d *Dispatcher) runGate(ctx context.Context, it model.Item) (Record, error) {
	st, act, _ := d.gateStage(it)
	switch act {
	case gateStart:
		return d.startGateReview(ctx, it)
	case gateFix:
		return d.postGateFix(ctx, it)
	}
	return Record{}, fmt.Errorf("%s: %s", it.Ref(), st.Reason)
}

// gateResultPath is where a review run writes its result: outside the
// checkout, so it isn't left work.
func gateResultPath(it model.Item, at time.Time) string {
	return fmt.Sprintf("/tmp/gh-hud-gate-%s-%d-%d.json", strings.ReplaceAll(it.Repo, "/", "-"), it.Num, at.UnixNano())
}

// startGateReview starts the review run with --body-only and --result.
func (d *Dispatcher) startGateReview(ctx context.Context, it model.Item) (Record, error) {
	_, args, _, err := d.taskCommand(TaskReview, it)
	if err != nil {
		return Record{}, err
	}
	now := time.Now()
	path := gateResultPath(it, now)
	args = append(slices.Clone(args), "--body-only", "--result", path)
	d.mu.Lock()
	d.gate = append(d.gate, gateReview{Ref: it.Ref(), Head: it.HeadOID, Started: now, Path: path})
	d.saveGateLocked()
	d.mu.Unlock()
	rec, err := d.dispatchWith(ctx, TaskReview, it, true, func(context.Context, Machine, ghws.Checkout) ([]string, error) {
		return args, nil
	})
	d.mu.Lock()
	for i := range d.gate {
		if d.gate[i].Path == path {
			if err != nil {
				d.gate = slices.Delete(d.gate, i, i+1)
			} else {
				d.gate[i].Machine = rec.Machine
			}
			break
		}
	}
	d.saveGateLocked()
	d.mu.Unlock()
	return rec, err
}

// postGateFix posts /fs-fix built from the PR's latest gate review.
func (d *Dispatcher) postGateFix(ctx context.Context, it model.Item) (Record, error) {
	gs := d.gateReviewsOn(it.Ref())
	var last gateReview
	for _, g := range gs {
		if g.Head == it.HeadOID {
			last = g
		}
	}
	if last.Result == nil {
		return Record{}, fmt.Errorf("%s: no uf review result on %s", it.Ref(), short(it.HeadOID))
	}
	advisory := last.approved()
	body := "/fs-fix " + gateInstruction(*last.Result, advisory)
	ev, err := d.postCommand(ctx, it, "fs-fix", body)
	if err != nil {
		return Record{}, err
	}
	d.recordGateFix(last, ev, advisory)
	return Record{Task: TaskReview, Ref: it.Ref(), Repo: it.Repo, Num: it.Num, Machine: fullsendMachine, StartedAt: ev.At}, nil
}

// recordGateFix notes the /fs-fix posted for a gate review.
func (d *Dispatcher) recordGateFix(r gateReview, ev CommentEvent, advisory bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.gate {
		if d.gate[i].Ref == r.Ref && d.gate[i].Started.Equal(r.Started) {
			at := ev.At
			d.gate[i].Fix, d.gate[i].FixURL, d.gate[i].Advisory = &at, ev.URL, advisory
		}
	}
	d.saveGateLocked()
}

// ---------------------------------------------------------------------------
// past the rounds: a proposal
//
// After gateRounds changes-requested /fs-fix posts, the next one is yours
// to approve: the PR opens a fullsend_pr case (Check gateCaseCheck), and
// gh-hud files the /fs-fix it would post as a proposal, without asking the
// supervisor. Approving posts it as you and counts as a round; rejecting
// leaves the PR to you until uf review looks at a new head.

const (
	gateCaseCheck = "uf-review"
	// gateProposer is a gate proposal's Decision.By.
	gateProposer = "gh-hud"
)

// gateOverLocked is the PR's latest gate review when it asks for changes
// on the head, no /fs-fix posted for it, after gateRounds rounds; and the
// rounds. mu held.
func (d *Dispatcher) gateOverLocked(it model.Item) (gateReview, int, bool) {
	gs := d.gateReviewsOnLocked(it.Ref())
	var last *gateReview
	for i := range gs {
		if gs[i].Head == it.HeadOID {
			last = &gs[i]
		}
	}
	rounds := gateRoundsSpent(gs)
	if last == nil || last.Read == nil || last.Err != "" || last.Result == nil || last.Fix != nil ||
		!last.changesRequested() || rounds < gateRounds {
		return gateReview{}, rounds, false
	}
	return *last, rounds, true
}

// gateStamp is a uf-review case's facts: the head and the review.
func gateStamp(it model.Item, r gateReview) string {
	return it.HeadOID + "|" + gateCaseCheck + "|" + r.Started.UTC().Format(time.RFC3339Nano)
}

// gateProposalLocked is the proposal for a uf-review case: the /fs-fix the
// gate would post. mu held.
func (d *Dispatcher) gateProposalLocked(c Case, now time.Time) (Proposal, bool) {
	it, ok := caseItem(d.train, c)
	if !ok {
		return Proposal{}, false
	}
	r, rounds, ok := d.gateOverLocked(it)
	if !ok || gateStamp(it, r) != c.Stamp {
		return Proposal{}, false
	}
	return Proposal{ID: proposalID(c, now), Created: now, Status: ProposalPending, Decision: Decision{
		Case: c.ID, Kind: DecideCommand, By: gateProposer, Facts: c.CaseFacts,
		Summary: oneLine(fmt.Sprintf("uf review still asks for changes after %d /fs-fix rounds (%s); post one more?", rounds, r.Result.ReviewURL)),
		Command: "/fs-fix " + gateInstruction(*r.Result, false),
	}}, true
}

// fileGateProposalsLocked files a proposal for each uf-review case that has
// none, and returns their notes. mu held.
func (d *Dispatcher) fileGateProposalsLocked(cases []Case, now time.Time) []string {
	var notes []string
	for _, c := range cases {
		if c.Kind != CaseFullsend || c.Check != gateCaseCheck ||
			slices.ContainsFunc(d.proposals, func(p Proposal) bool { return p.Decision.Case == c.ID }) {
			continue
		}
		if p, ok := d.gateProposalLocked(c, now); ok {
			d.proposals = append(d.proposals, p)
			notes = append(notes, proposalNote(p, c))
		}
	}
	return notes
}

// severityRank orders findings: the most severe first.
func severityRank(s string) int {
	switch strings.ToLower(s) {
	case "critical":
		return 0
	case "high":
		return 1
	case "medium":
		return 2
	case "low":
		return 3
	}
	return 4
}

// gateInstruction is the /fs-fix instruction from a review's findings:
// the review and its link, one numbered item per finding with its id,
// then the checks to run. It stays under fullsend's limit by leaving out
// the least severe findings, and says so.
func gateInstruction(r reviewResult, advisory bool) string {
	fs := slices.Clone(r.Findings)
	slices.SortStableFunc(fs, func(a, b reviewFinding) int { return severityRank(a.Severity) - severityRank(b.Severity) })
	build := func(fs []reviewFinding, left int) string {
		var b strings.Builder
		if advisory {
			fmt.Fprintf(&b, "uf review approved with advisories (%s). Address these before the merge:\n", r.ReviewURL)
		} else {
			fmt.Fprintf(&b, "uf review requested changes (%s). Make these changes:\n", r.ReviewURL)
		}
		var checks []string
		for i, f := range fs {
			where := f.File
			if f.Line > 0 {
				where = fmt.Sprintf("%s:%d", f.File, f.Line)
			}
			fmt.Fprintf(&b, "\n%d. [%s] %s: %s", i+1, strings.ToUpper(f.Severity), where, oneLine(f.Title))
			if f.Change != "" {
				fmt.Fprintf(&b, "\n   Change: %s", oneLine(f.Change))
			}
			if f.ID != "" {
				fmt.Fprintf(&b, "\n   (uf-finding:%s)", f.ID)
			}
			if c := strings.TrimSpace(f.Check); c != "" && !slices.Contains(checks, c) {
				checks = append(checks, c)
			}
		}
		if len(checks) > 0 {
			b.WriteString("\n\nThen check:")
			for _, c := range checks {
				fmt.Fprintf(&b, "\n- %s", oneLine(c))
			}
		}
		if left > 0 {
			fmt.Fprintf(&b, "\n\nLeft out %d less severe finding(s) for length; they are in the review.", left)
		}
		return b.String()
	}
	for keep := len(fs); ; keep-- {
		s := build(fs[:keep], len(fs)-keep)
		if len(s) <= fullsendInstructionMax-len("/fs-fix ") || keep == 0 {
			return s
		}
	}
}

// readGateResult reads a finished review run's result file, when the run
// was a gate review. A cancelled run leaves the gate to start again.
func (d *Dispatcher) readGateResult(ctx context.Context, m Machine, r Record, cancelled bool, failReason string) {
	if r.Task != TaskReview {
		return
	}
	d.mu.Lock()
	idx := -1
	for i, g := range d.gate {
		if g.Ref == r.Ref && g.Read == nil && g.Path != "" && !g.Started.After(r.StartedAt.Add(reviewPostedSlack)) {
			idx = i
		}
	}
	var g gateReview
	if idx >= 0 {
		g = d.gate[idx]
	}
	d.mu.Unlock()
	if idx < 0 {
		return
	}
	var res *reviewResult
	why := ""
	data, err := readMachineFile(ctx, m, g.Path)
	switch {
	case cancelled:
	case err != nil && failReason != "":
		why = "the review run failed: " + failReason
	case err != nil:
		why = "the review left no result: " + clip(err.Error(), 200)
	default:
		var rr reviewResult
		if err := json.Unmarshal(data, &rr); err != nil {
			why = "the review's result doesn't parse: " + clip(err.Error(), 200)
		} else if !rr.Posted && !d.verdictStands(ctx, r, &rr) {
			why = fmt.Sprintf("the review posted nothing (verdict %q)", rr.Verdict)
		} else {
			res = &rr
		}
	}
	now := time.Now().UTC()
	d.mu.Lock()
	for i := range d.gate {
		if d.gate[i].Path != g.Path {
			continue
		}
		if cancelled {
			d.gate = slices.Delete(d.gate, i, i+1)
			break
		}
		d.gate[i].Read, d.gate[i].Err, d.gate[i].Result, d.gate[i].Path = &now, why, res, ""
		if res != nil && res.HeadSHA != "" {
			d.gate[i].Head = res.HeadSHA
		}
		break
	}
	d.saveGateLocked()
	d.mu.Unlock()
}

// verdictStands reports whether a review that posted nothing found its
// verdict already standing: uf.review-pr skips a review that would repeat
// my review of the same head. When my newest review of the head it read
// has the verdict, the result takes that review's event and link.
func (d *Dispatcher) verdictStands(ctx context.Context, r Record, rr *reviewResult) bool {
	var event, state string
	switch strings.ReplaceAll(strings.ToUpper(strings.TrimSpace(rr.Verdict)), " ", "_") {
	case "APPROVE", "APPROVED":
		event, state = "APPROVE", "APPROVED"
	case "REQUEST_CHANGES", "CHANGES_REQUESTED":
		event, state = "REQUEST_CHANGES", "CHANGES_REQUESTED"
	default:
		return false
	}
	if rr.HeadSHA == "" {
		return false
	}
	p, err := d.readPosted(ctx, r.Repo, r.Num)
	if err != nil {
		return false
	}
	n := p.standing(rr.HeadSHA)
	if n == nil || n.State != state {
		return false
	}
	rr.Event, rr.ReviewURL = event, n.URL
	return true
}

// readMachineFile reads a file on a machine and removes it.
func readMachineFile(ctx context.Context, m Machine, path string) ([]byte, error) {
	if m.Local {
		data, err := os.ReadFile(path)
		if err == nil {
			_ = os.Remove(path)
		}
		return data, err
	}
	out, err := m.runScript(ctx, "cat -- "+shellQuote(path)+" || exit 1\nrm -f -- "+shellQuote(path))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(out) == "" {
		return nil, errors.New("empty result file")
	}
	return []byte(out), nil
}

// saveGateLocked writes the gate reviews, owner only. mu held.
func (d *Dispatcher) saveGateLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	if n := len(d.gate); n > gateCap {
		d.gate = slices.Clone(d.gate[n-gateCap:])
	}
	data, err := json.MarshalIndent(d.gate, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, fullsendGateName)
	if writeAtomic(path, data) {
		if st, err := os.Stat(path); err == nil {
			d.gateMod = st.ModTime()
		}
	}
}

// loadGateLocked reads them when the file changed. mu held.
func (d *Dispatcher) loadGateLocked() {
	path := filepath.Join(d.o().StateDir, fullsendGateName)
	st, err := os.Stat(path)
	if err != nil || st.ModTime().Equal(d.gateMod) {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var gs []gateReview
	if json.Unmarshal(data, &gs) == nil {
		d.gate, d.gateMod = gs, st.ModTime()
	}
}

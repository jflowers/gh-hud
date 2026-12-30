// Package epic reads an epic issue as a graph of work and works out where
// each piece stands (issue #22).
//
// An epic's plan comes from several sources, merged into one graph:
//
//   - prose: a read-only planner agent reads the epic's body and the issues
//     and PRs it mentions, and proposes the nodes, their phases, "after"
//     edges, non-code gates and the rules every child must respect. Only
//     refs the body mentions are accepted, and the graph must have no cycle.
//   - blocked_by: GitHub's blocked-by links between the nodes, added as edges.
//   - sub_issues: the epic's GitHub sub-issues, each a node. An epic whose
//     body mentions nothing but its sub-issues is planned from them alone,
//     without the planner (FromSubIssues); otherwise the planner places
//     them and any it leaves out are added (MergeSubIssues).
//   - rules: without the planner, the rules come from the list in the
//     body's rules section (WrittenRules).
//
// Task lists are the next source to add.
//
// Status always comes from GitHub (issue and PR state), never from the
// body's checkboxes. Everything here is pure: the dispatcher fetches facts
// and runs the planner; this package decides.
package epic

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Source names where a plan's nodes and edges came from.
const (
	SourceProse     = "prose"
	SourceBlockedBy = "blocked_by"
	SourceSubIssues = "sub_issues"
	SourceTaskList  = "task_list"
)

// State is where an epic stands.
type State string

const (
	StateReading  State = "reading"  // the planner is reading it
	StatePlanned  State = "planned"  // a plan waits for your approval
	StateApproved State = "approved" // you approved the plan
	StateError    State = "error"    // the last read failed (Error says why)
	// StateClosed: the epic issue is closed, by you through gh-hud's
	// finish or on GitHub. Nothing more starts or is checked; drop it to
	// stop listing it.
	StateClosed State = "closed"
)

// NodeState is where one piece of an epic stands.
type NodeState string

const (
	NodeDone       NodeState = "done"        // closed as completed, or merged
	NodeDropped    NodeState = "dropped"     // closed without being completed
	NodeInProgress NodeState = "in_progress" // open, with an open PR that closes it
	NodeRunning    NodeState = "running"     // an agent is on it, no PR yet (the hub's view, not Refresh's)
	NodeReady      NodeState = "ready"       // open, nothing it waits on is left
	NodeWaiting    NodeState = "waiting"     // waits on another piece
	NodeGated      NodeState = "gated"       // waits on a condition only you can clear
	NodeBlocked    NodeState = "blocked"     // waits on a piece that was dropped
	NodeUnknown    NodeState = "unknown"     // GitHub didn't answer for it
)

// Node is one piece of work in an epic.
type Node struct {
	Ref   string   `json:"ref"` // owner/repo#N, an issue
	Title string   `json:"title,omitempty"`
	Phase string   `json:"phase,omitempty"`
	After []string `json:"after,omitempty"` // refs it waits on: nodes, or other issues and PRs
	Gate  string   `json:"gate,omitempty"`  // a condition that isn't an issue or PR
	// Area is the paths (files or directories, in the piece's repo) the
	// planner expects the piece to change. Pieces whose areas overlap run
	// one at a time (area.go). Not part of the plan's identity: changing
	// it never asks for approval again.
	Area []string `json:"area,omitempty"`
	// Cleared says you cleared the gate; it no longer holds the piece.
	Cleared bool   `json:"cleared,omitempty"`
	Source  string `json:"source,omitempty"`

	// Status, worked out on each refresh.
	State NodeState `json:"state,omitempty"`
	Note  string    `json:"note,omitempty"` // e.g. "waits on dewey#145", "PR #159"
	PR    int       `json:"pr,omitempty"`   // the open PR working on it
	// Labels are the piece's GitHub labels as of the last status check;
	// LabelsKnown says a check read them (a plan stored before labels
	// were read has none, which isn't the same as unlabelled).
	Labels      []string `json:"labels,omitempty"`
	LabelsKnown bool     `json:"labels_known,omitempty"`
}

// Outcome is how far an epic tracks its work past the merges (issue
// #1036): merged (the default) ends it when every piece is merged;
// released holds it until the repo publishes a release after them;
// rolled-out until that release's rollout is done. The planner states
// it; an absent outcome means merged, so plans read before it behave
// as they always did.
type Outcome string

const (
	OutcomeMerged    Outcome = "merged"
	OutcomeReleased  Outcome = "released"
	OutcomeRolledOut Outcome = "rolled-out"
)

// Defaulted is the outcome an empty one means: merged. A free
// function, like ParseRef below, not a method: Outcome is a bare
// value with no fields of its own.
func Defaulted(o Outcome) Outcome {
	if o == "" {
		return OutcomeMerged
	}
	return o
}

// Valid reports whether o is an outcome a plan can carry.
func Valid(o Outcome) bool {
	switch Defaulted(o) {
	case OutcomeMerged, OutcomeReleased, OutcomeRolledOut:
		return true
	}
	return false
}

// Plan is an epic read as a graph.
type Plan struct {
	ID      string   `json:"id"`
	Sources []string `json:"sources"`
	Nodes   []Node   `json:"nodes"`
	Rules   []string `json:"rules,omitempty"` // constraints every child must respect
	Skipped []string `json:"skipped,omitempty"`
	// Outcome is how far the epic tracks its work: merged (the
	// default), released, or rolled-out (above). A plan's outcome is
	// part of what you approve, but not of its ID when it's merged: a
	// merged plan's ID stays what it always was, so no approval is
	// asked again for work already tracked.
	Outcome Outcome   `json:"outcome,omitempty"`
	Created time.Time `json:"created"`
	// BodyHash is the epic body the plan was read from; Stale says the
	// body has changed since.
	BodyHash string `json:"body_hash"`
	Stale    bool   `json:"stale,omitempty"`
	// SubIssues are the epic's sub-issues the plan was read with, in
	// GitHub's order; a change to them makes the plan stale, like an edit.
	SubIssues []string `json:"sub_issues,omitempty"`
}

// Wait is the outcome wait an epic carries once its pieces are done
// and its outcome doesn't hold yet (issue #1036): when the pieces
// finished — the moment a release must postdate for the released
// outcome to hold — what the epic waits on ("a release of owner/repo",
// "the rollout of vX.Y.Z", "" once nothing does), and since when, for
// the stall clock. Embedded in Epic, so the state file and the
// snapshot see the same flat keys — pieces_done, waits_on,
// waiting_since — they always have, and the fields read as the epic's
// own (e.WaitsOn). One unit on purpose: the episode semantics — a wait
// that moves keeps its clock, one that clears and returns starts a new
// one — are meaningless apart from the stamps that keep them.
type Wait struct {
	PiecesDone   *time.Time `json:"pieces_done,omitempty"`
	WaitsOn      string     `json:"waits_on,omitempty"`
	WaitingSince *time.Time `json:"waiting_since,omitempty"`
}

// Epic is an enrolled epic.
type Epic struct {
	Ref      string    `json:"ref"` // owner/repo#N
	URL      string    `json:"url,omitempty"`
	Title    string    `json:"title,omitempty"`
	Enrolled time.Time `json:"enrolled"`
	State    State     `json:"state"`
	Error    string    `json:"error,omitempty"`
	Plan     *Plan     `json:"plan,omitempty"`
	// Approved is when you approved the plan with ID ApprovedPlan:
	// consent to start its ready pieces, within the epic's caps.
	Approved     *time.Time `json:"approved,omitempty"`
	ApprovedPlan string     `json:"approved_plan,omitempty"`
	// ApprovedSnapshot is the plan you approved, kept to show what a later
	// read changed and to carry the approval over rewording (gh-hud#118).
	ApprovedSnapshot *Plan `json:"approved_snapshot,omitempty"`
	// Changes is what the current plan changed from the approved one, one
	// line each, while it waits for your approval again.
	Changes []string `json:"changes,omitempty"`
	// StatusComment is the node ID of gh-hud's progress comment on the
	// epic; StatusHash the text it last wrote there.
	StatusComment string    `json:"status_comment,omitempty"`
	StatusHash    string    `json:"status_hash,omitempty"`
	CheckedAt     time.Time `json:"checked_at"` // last status refresh
	// Log is the planner run's output on the hub's machine.
	Log string `json:"log,omitempty"`
	// Reports are the latest run report of each piece whose run ended
	// without a PR.
	Reports []Report `json:"reports,omitempty"`
	// Replans are the supervisor's proposed changes to the plan, kept
	// after you settle them; ApprovedAdds are the follow-up issues you
	// approved, so a reread that adds them keeps the plan approved
	// (replan.go).
	Replans      []Replan `json:"replans,omitempty"`
	ApprovedAdds []string `json:"approved_adds,omitempty"`
	// Complete is when the epic was first seen finished: every piece of
	// the approved plan done or dropped, and its outcome holding —
	// merged, or the release or rollout it tracks (issue #1036); nil
	// while something is left. Summary is then the comment gh-hud
	// offers to post as it closes the epic (FinishSummary).
	Complete *time.Time `json:"complete,omitempty"`
	Summary  string     `json:"summary,omitempty"`
	// Wait is what the epic waits on before its outcome holds (above).
	Wait
	// SummaryComment is the node ID of the summary once posted, so a
	// finish retried after the close failed doesn't post it twice.
	SummaryComment string `json:"summary_comment,omitempty"`
	// Closed is when gh-hud saw the epic issue closed: by finishing it, or
	// on GitHub (ClosedNote says which).
	Closed     *time.Time `json:"closed,omitempty"`
	ClosedNote string     `json:"closed_note,omitempty"`
	// Held is the label holding the whole epic (the hold or human-gate
	// label on the epic issue, as of the last check): none of its pieces
	// start while it's there. "" when none is.
	Held string `json:"held,omitempty"`
	// Labels are the epic issue's GitHub labels as of the last status
	// check; LabelsKnown says a check read them (an epic not checked yet,
	// or whose check couldn't read the issue, has none, which isn't the
	// same as unlabelled). [epics.labels] pipeline routing only reads a
	// confirmed set — it never acts on missing information.
	Labels      []string `json:"labels,omitempty"`
	LabelsKnown bool     `json:"labels_known,omitempty"`
	// Pipeline is the pipeline its pieces run under, and PipelineReason
	// why it was chosen — "label:<label> → <pipeline>", "org:<org> →
	// <pipeline>" or "default" — rendered "pipeline (reason)" in
	// gh-hud epic list and the Plan tab. The label choice reads no
	// repo; the org fallback resolves from the epic issue's own repo, a
	// stand-in: a piece of a cross-org epic runs its own repo's choice,
	// on its plan row and run record. Worked out from the config and
	// the labels above when the hub builds a snapshot, never stored:
	// both are empty for a choice that failed (its plan's rows and the
	// runner-unavailable alert say why, and no fallback ran) or for
	// labels no check has confirmed.
	Pipeline       string `json:"pipeline,omitempty"`
	PipelineReason string `json:"pipeline_reason,omitempty"`
	// Runs is how many runs the epic's pieces have started since the plan
	// was approved, and RunBudget how many they get ([epics]
	// max_total_runs; 0: no limit). Worked out from the runs, not stored.
	Runs      int `json:"runs,omitempty"`
	RunBudget int `json:"run_budget,omitempty"`
	// Release is set on a wrap-up epic gh-hud opened for a due release
	// (#558): its last piece is the release, which only you cut.
	Release *Release `json:"release,omitempty"`
}

// PipelineText renders a pipeline choice — "pipeline <name> (<reason>)" —
// or "" when no pipeline was chosen. Every presenter renders this one
// shape — the Plan tab's epic lines and piece rows, and `gh-hud epic
// list` (epic-pipeline-routing FR-008) — so they can't drift apart.
func PipelineText(pipeline, reason string) string {
	if pipeline == "" {
		return ""
	}
	return "pipeline " + pipeline + " (" + reason + ")"
}

// Release is a wrap-up epic's release: the repo and tag it ends in, and
// the piece that stands for cutting it. No agent ever starts on Piece;
// gh-hud closes it once the repo has released Tag or later (Released).
type Release struct {
	Repo     string `json:"repo"`
	Tag      string `json:"tag"`
	Piece    string `json:"piece"` // owner/repo#N
	Released bool   `json:"released,omitempty"`
	// Commented: the "Released …" comment is on the piece, so a retry
	// after the close failed only closes it, never comments twice.
	Commented bool `json:"commented,omitempty"`
}

// BudgetSpent reports whether an approved epic has used its run budget:
// nothing new starts until you approve the plan again.
func (e Epic) BudgetSpent() bool {
	return e.State == StateApproved && e.RunBudget > 0 && e.Runs >= e.RunBudget
}

// Finished reports whether every piece of the epic's approved, current
// plan is done or dropped: nothing is left to run. A piece blocked by a
// dropped one isn't finished; it needs you.
func (e Epic) Finished() bool {
	if e.State != StateApproved || e.Plan == nil || e.Plan.Stale || e.ApprovedPlan != e.Plan.ID || len(e.Plan.Nodes) == 0 {
		return false
	}
	for _, n := range e.Plan.Nodes {
		if n.State != NodeDone && n.State != NodeDropped {
			return false
		}
	}
	return true
}

// FinishSummary is the comment that closes a finished epic: the tally,
// then each piece with the PR that did it or why it was dropped. It
// carries no clock, so it reads the same until a piece changes.
func FinishSummary(e Epic) string {
	if e.Plan == nil {
		return ""
	}
	repo, _, _ := ParseRef(e.Ref)
	c := e.Counts()
	var b strings.Builder
	fmt.Fprintf(&b, "**Epic finished.** All %d pieces of plan `%s` are closed: %d done", len(e.Plan.Nodes), e.Plan.ID, c[NodeDone])
	if c[NodeDropped] > 0 {
		fmt.Fprintf(&b, ", %d dropped", c[NodeDropped])
	}
	b.WriteString(".\n")
	for _, s := range []NodeState{NodeDone, NodeDropped} {
		if c[s] == 0 {
			continue
		}
		head := "Done"
		if s == NodeDropped {
			head = "Dropped"
		}
		fmt.Fprintf(&b, "\n%s:\n", head)
		for _, n := range e.Plan.Nodes {
			if n.State != s {
				continue
			}
			line := "- " + Short(repo, n.Ref)
			if t := strings.Join(strings.Fields(n.Title), " "); t != "" {
				line += " " + t
			}
			if n.Note != "" {
				line += " (" + n.Note + ")"
			}
			b.WriteString(line + "\n")
		}
	}
	b.WriteString("\n<sub>Posted automatically as the epic closes.</sub>\n")
	return b.String()
}

// ended marks the wait over — nothing is waited on anymore. The
// pieces-done stamp stays: it anchors the finish that follows.
func (w *Wait) ended() {
	w.WaitsOn, w.WaitingSince = "", nil
}

// noteWait applies what the epic still waits on, keeping the wait's
// episode: WaitingSince is stamped once per wait — a wait whose reason
// changes but never clears keeps its clock, and only a wait that
// cleared and returns starts a new one. It reports whether the wait is
// new (first seen now).
func (w *Wait) noteWait(waitOn string, now time.Time) (newWait bool) {
	if w.WaitingSince == nil {
		w.WaitingSince = &now
		newWait = true
	}
	w.WaitsOn = waitOn
	return newWait
}

// ResetFinish clears an epic's finish and its wait: an epic that
// isn't finished — a piece reopened, a plan re-approved — has no
// Complete, no summary, and no outcome wait left over from when it
// was.
func (e *Epic) ResetFinish() {
	e.Complete, e.Summary = nil, ""
	e.PiecesDone, e.WaitsOn, e.WaitingSince = nil, "", nil
}

// StampPiecesDone records, once, when every piece of the approved
// plan was first seen finished: the moment a release must postdate
// for the released and rolled-out outcomes to hold. Never moved
// while the epic waits (issue #1036). On Epic, writing the wait's
// field directly, so the stamp and the finish methods that judge
// against it stay one unit.
func (e *Epic) StampPiecesDone(now time.Time) {
	if e.PiecesDone == nil {
		e.PiecesDone = &now
	}
}

// NoteOutcomeWait applies what a finished epic still waits on before
// its outcome holds — "" once nothing does — keeping its wait
// (WaitsOn, WaitingSince) and its finish (Complete, Summary) in
// step. WaitingSince is stamped once per wait: a wait whose reason
// changes but never clears — a rollout moving through its stages —
// keeps its clock, and only a wait that clears and returns starts a
// new one. It reports whether the wait is new (first seen now) and
// whether the epic just finished, so the caller says each once.
// What the wait is comes from the hub's snapshots; the epic only
// records it. Stamp PiecesDone first: the wait is judged against it.
func (e *Epic) NoteOutcomeWait(wait string, now time.Time) (newWait, justFinished bool) {
	if wait == "" {
		e.ended()
		e.Summary = FinishSummary(*e)
		if e.Complete == nil {
			e.Complete = &now
			justFinished = true
		}
		return false, justFinished
	}
	newWait = e.noteWait(wait, now)
	e.Complete, e.Summary = nil, ""
	return newWait, false
}

// Verdicts on a piece's run that left no PR.
const (
	VerdictReviewing = ""           // the supervisor is looking at it
	VerdictRetry     = "retry"      // another run can get it done
	VerdictHuman     = "human"      // it needs a person before another run
	VerdictDrop      = "drop"       // it isn't needed: dropping it waits for you (replan.go)
	VerdictNone      = "unreviewed" // no supervisor, or its review failed
)

// Report is what a piece's run that left no PR did, and what the
// supervisor makes of it.
type Report struct {
	Piece    string    `json:"piece"`  // owner/repo#N
	RunID    string    `json:"run_id"` // the run it's about
	On       string    `json:"on"`     // where it ran
	Status   string    `json:"status"` // open set: runStatus's ok, failed, left-work, superseded, unknown
	Finished time.Time `json:"finished"`
	Summary  string    `json:"summary,omitempty"` // the agent's last message, clipped
	Reason   string    `json:"reason,omitempty"`  // why it failed, if known
	Verdict  string    `json:"verdict,omitempty"`
	Why      string    `json:"why,omitempty"`  // the verdict's reason
	Hint     string    `json:"hint,omitempty"` // for the next run
	Log      string    `json:"log,omitempty"`  // the review's log
}

// Report is the latest report on a piece, if any.
func (e Epic) Report(piece string) (Report, bool) {
	for _, r := range e.Reports {
		if r.Piece == piece {
			return r, true
		}
	}
	return Report{}, false
}

// Counts tallies an epic's nodes by state.
func (e Epic) Counts() map[NodeState]int {
	out := map[NodeState]int{}
	if e.Plan != nil {
		for _, n := range e.Plan.Nodes {
			out[n.State]++
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// refs

var (
	refRe = regexp.MustCompile(`(?:https://github\.com/)?([A-Za-z0-9][\w.-]*/[\w.-]+)(?:#|/(?:issues|pull)/)(\d+)`)
	numRe = regexp.MustCompile(`(?:^|[^\w/#])#(\d+)\b`)
)

// ParseRef splits owner/repo#N, or an issue or PR URL.
func ParseRef(s string) (repo string, num int, ok bool) {
	m := refRe.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil || m[0] != strings.TrimRight(strings.TrimSpace(s), "/") {
		return "", 0, false
	}
	n, err := strconv.Atoi(m[2])
	if err != nil || n <= 0 {
		return "", 0, false
	}
	return m[1], n, true
}

// Ref formats owner/repo#N.
func Ref(repo string, num int) string { return fmt.Sprintf("%s#%d", repo, num) }

// MentionedRefs lists the issues and PRs a body mentions, in order, without
// repeats: owner/repo#N, issue and PR URLs, and #N in the epic's own repo.
func MentionedRefs(repo, body string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(r string) {
		if !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	type hit struct {
		at  int
		ref string
	}
	var hits []hit
	for _, m := range refRe.FindAllStringSubmatchIndex(body, -1) {
		n, _ := strconv.Atoi(body[m[4]:m[5]])
		hits = append(hits, hit{m[0], Ref(body[m[2]:m[3]], n)})
	}
	for _, m := range numRe.FindAllStringSubmatchIndex(body, -1) {
		n, _ := strconv.Atoi(body[m[2]:m[3]])
		hits = append(hits, hit{m[2], Ref(repo, n)})
	}
	slices.SortFunc(hits, func(a, b hit) int { return a.at - b.at })
	for _, h := range hits {
		add(h.ref)
	}
	return out
}

// ---------------------------------------------------------------------------
// the planner's answer

// Answer is what the planner proposes.
type Answer struct {
	Nodes []AnswerNode `json:"nodes"`
	Rules []string     `json:"rules"`
	// Outcome is how far the epic tracks its work (Outcome, above):
	// "merged" (the default), "released", or "rolled-out".
	Outcome string `json:"outcome,omitempty"`
	Skipped []struct {
		Ref string `json:"ref"`
		Why string `json:"why"`
	} `json:"skipped,omitempty"`
}

// AnswerNode is one piece in the planner's answer.
type AnswerNode struct {
	Ref   string   `json:"ref"`
	Phase string   `json:"phase"`
	After []string `json:"after"`
	Gate  string   `json:"gate"`
	Area  []string `json:"area,omitempty"`
}

// Fact is what GitHub says about one ref.
type Fact struct {
	Kind        string // "Issue" or "PullRequest"; "" when it wasn't found
	Title       string
	URL         string
	State       string // OPEN, CLOSED, MERGED
	StateReason string // issues: COMPLETED, NOT_PLANNED, DUPLICATE, REOPENED
	Merged      bool
	// OpenPRs are open PRs that close the issue; ClosedBy are merged ones.
	OpenPRs   []int
	ClosedBy  []int
	BlockedBy []string // refs of issues blocking it
	Labels    []string // label names (placement by label, #140)
}

// Limits on a plan.
const (
	maxNodes      = 60
	maxRules      = 24
	maxRuleLen    = 500
	maxGateLen    = 300
	maxPhaseLen   = 80
	maxOutcomeLen = 64
)

// parseOutcome is BuildPlan's outcome step, on its own so BuildPlan
// stays small: the planner's stated outcome, trimmed, defaulted to
// merged when absent, and checked against the outcomes a plan can
// carry. A free function, like the Defaulted and Valid it calls, not
// a method: Outcome is a bare value with no fields of its own.
func parseOutcome(raw string) (Outcome, error) {
	oc := Outcome(strings.TrimSpace(raw))
	if len(oc) > maxOutcomeLen {
		// Refuse before echoing anything: a planner's answer is data
		// (constitution V), and an oversized outcome must not bloat
		// the error, the plan ID or the logs.
		return "", fmt.Errorf("the outcome is over %d characters", maxOutcomeLen)
	}
	oc = Defaulted(oc)
	if !Valid(oc) {
		// Refuse without echoing the value, like the length refusal
		// above it: a planner's answer is data (constitution V), and the
		// refused word must reach no error, plan ID or log.
		return "", errors.New("the outcome isn't one of merged, released, or rolled-out")
	}
	return oc, nil
}

// normRef is BuildPlan's piece-ref step, on its own so BuildPlan stays
// small: r must parse as owner/repo#N, be one the epic body mentions,
// and not be the epic itself.
func normRef(r, epicRef string, allowed map[string]bool) (string, error) {
	repo, num, ok := ParseRef(r)
	if !ok {
		return "", fmt.Errorf("%q isn't owner/repo#N", r)
	}
	ref := Ref(repo, num)
	if !allowed[ref] {
		return "", fmt.Errorf("%s isn't mentioned in the epic", ref)
	}
	if ref == epicRef {
		return "", errors.New("the epic can't be a piece of itself")
	}
	return ref, nil
}

// BuildPlan checks the planner's answer and turns it into a plan. mentioned
// are the refs the body mentions (the only refs allowed) and facts what
// GitHub says about them.
func BuildPlan(epicRef string, ans Answer, mentioned []string, facts map[string]Fact) (*Plan, error) {
	allowed := map[string]bool{}
	for _, r := range mentioned {
		allowed[r] = true
	}
	if len(ans.Nodes) == 0 {
		return nil, errors.New("the plan has no nodes")
	}
	if len(ans.Nodes) > maxNodes {
		return nil, fmt.Errorf("the plan has %d nodes, more than %d", len(ans.Nodes), maxNodes)
	}
	rules, err := checkRules(ans.Rules)
	if err != nil {
		return nil, err
	}
	oc, err := parseOutcome(ans.Outcome)
	if err != nil {
		return nil, err
	}
	p := &Plan{Sources: []string{SourceProse}, Rules: rules, Outcome: oc}
	have := map[string]bool{}
	for _, an := range ans.Nodes {
		ref, err := normRef(an.Ref, epicRef, allowed)
		if err != nil {
			return nil, err
		}
		if have[ref] {
			return nil, fmt.Errorf("%s is listed twice", ref)
		}
		if f, ok := facts[ref]; !ok || f.Kind != "Issue" {
			return nil, fmt.Errorf("%s isn't an issue GitHub knows; only issues can be pieces (PRs go in after)", ref)
		}
		if len(an.Phase) > maxPhaseLen {
			return nil, fmt.Errorf("%s: phase %q is over %d characters; use a short name", ref, an.Phase, maxPhaseLen)
		}
		if len(an.Gate) > maxGateLen {
			return nil, fmt.Errorf("%s: gate is over %d characters", ref, maxGateLen)
		}
		have[ref] = true
		area, err := CleanArea(an.Area)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", ref, err)
		}
		n := Node{Ref: ref, Title: facts[ref].Title, Phase: strings.TrimSpace(an.Phase),
			Gate: strings.TrimSpace(an.Gate), Source: SourceProse, Area: area}
		for _, a := range an.After {
			ar, err := normRef(a, epicRef, allowed)
			if err != nil {
				return nil, fmt.Errorf("%s after: %w", ref, err)
			}
			if ar == ref {
				return nil, fmt.Errorf("%s waits on itself", ref)
			}
			if !slices.Contains(n.After, ar) {
				n.After = append(n.After, ar)
			}
		}
		p.Nodes = append(p.Nodes, n)
	}
	for _, s := range ans.Skipped {
		if s.Ref != "" {
			p.Skipped = append(p.Skipped, strings.TrimSpace(s.Ref+": "+s.Why))
		}
	}
	if c := cycle(p.Nodes); c != "" {
		return nil, fmt.Errorf("the plan has a cycle through %s", c)
	}
	return p, nil
}

// FromSubIssues plans an epic from its sub-issues alone, in GitHub's
// order: each one a node, none waiting on another (MergeBlockedBy adds
// GitHub's links). Only issues can be pieces.
func FromSubIssues(epicRef string, subs []string, facts map[string]Fact) (*Plan, error) {
	if len(subs) == 0 {
		return nil, errors.New("the epic has no sub-issues")
	}
	if len(subs) > maxNodes {
		return nil, fmt.Errorf("the epic has %d sub-issues, more than %d", len(subs), maxNodes)
	}
	p := &Plan{Sources: []string{SourceSubIssues}}
	MergeSubIssues(p, subs, facts)
	if len(p.Nodes) == 0 {
		return nil, errors.New("none of the epic's sub-issues is an issue GitHub knows")
	}
	return p, nil
}

// MergeSubIssues adds the epic's sub-issues that the plan lacks as nodes,
// and records the sub-issues it was read with. It reports whether it
// added any. A sub-issue GitHub doesn't know as an issue is left out.
func MergeSubIssues(p *Plan, subs []string, facts map[string]Fact) bool {
	p.SubIssues = slices.Clone(subs)
	added := false
	for _, r := range subs {
		if slices.ContainsFunc(p.Nodes, func(n Node) bool { return n.Ref == r }) {
			continue
		}
		f, ok := facts[r]
		if !ok || f.Kind != "Issue" || len(p.Nodes) >= maxNodes {
			continue
		}
		p.Nodes = append(p.Nodes, Node{Ref: r, Title: f.Title, Source: SourceSubIssues})
		added = true
	}
	if added && !slices.Contains(p.Sources, SourceSubIssues) {
		p.Sources = append(p.Sources, SourceSubIssues)
	}
	return added
}

// MergeBlockedBy adds GitHub's blocked-by links between a plan's nodes as
// edges. Links to issues outside the plan are added too: a node waits on
// them like on any other prerequisite. It reports whether it added any.
func MergeBlockedBy(p *Plan, facts map[string]Fact) bool {
	added := false
	for i := range p.Nodes {
		n := &p.Nodes[i]
		for _, b := range facts[n.Ref].BlockedBy {
			if b == n.Ref || slices.Contains(n.After, b) {
				continue
			}
			n.After = append(n.After, b)
			added = true
		}
	}
	if added && !slices.Contains(p.Sources, SourceBlockedBy) {
		p.Sources = append(p.Sources, SourceBlockedBy)
	}
	// A blocked-by link that closes a cycle is GitHub's to fix; don't
	// start anything on such a plan's cycle.
	return added
}

// cycle returns a ref on a cycle among the nodes, or "".
func cycle(nodes []Node) string {
	after := map[string][]string{}
	for _, n := range nodes {
		after[n.Ref] = n.After
	}
	const (
		white = iota
		grey
		black
	)
	color := map[string]int{}
	var visit func(string) string
	visit = func(r string) string {
		color[r] = grey
		for _, a := range after[r] {
			if _, isNode := after[a]; !isNode {
				continue
			}
			switch color[a] {
			case grey:
				return a
			case white:
				if c := visit(a); c != "" {
					return c
				}
			}
		}
		color[r] = black
		return ""
	}
	for _, n := range nodes {
		if color[n.Ref] == white {
			if c := visit(n.Ref); c != "" {
				return c
			}
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// status

// done reports whether a ref counts as finished: an issue closed as
// completed, or a merged PR.
func done(f Fact) bool {
	switch f.Kind {
	case "Issue":
		return f.State == "CLOSED" && (f.StateReason == "" || f.StateReason == "COMPLETED")
	case "PullRequest":
		return f.Merged || f.State == "MERGED"
	}
	return false
}

func dropped(f Fact) bool {
	return f.State == "CLOSED" && !done(f)
}

// Short shortens a ref for display: #N in the epic's own repo, repo#N in
// the same owner's other repos, the full ref otherwise.
func Short(epicRepo, ref string) string {
	if strings.HasPrefix(ref, epicRepo+"#") {
		return ref[len(epicRepo):]
	}
	owner, _, _ := strings.Cut(epicRepo, "/")
	if strings.HasPrefix(ref, owner+"/") {
		return ref[len(owner)+1:]
	}
	return ref
}

// Refresh works out each node's state from GitHub's facts. Titles fill in
// from the facts too.
func Refresh(p *Plan, epicRepo string, facts map[string]Fact) {
	if p == nil {
		return
	}
	for i := range p.Nodes {
		n := &p.Nodes[i]
		f, ok := facts[n.Ref]
		n.PR, n.Note = 0, ""
		if !ok || f.Kind == "" {
			n.State, n.Note = NodeUnknown, "GitHub didn't answer"
			continue
		}
		if f.Title != "" {
			n.Title = f.Title
		}
		n.Labels, n.LabelsKnown = f.Labels, true
		switch {
		case done(f):
			n.State = NodeDone
			if len(f.ClosedBy) > 0 {
				n.Note = fmt.Sprintf("PR #%d", f.ClosedBy[0])
			}
			continue
		case dropped(f):
			n.State, n.Note = NodeDropped, "closed "+strings.ToLower(strings.ReplaceAll(f.StateReason, "_", " "))
			continue
		case len(f.OpenPRs) > 0:
			n.State, n.PR, n.Note = NodeInProgress, f.OpenPRs[0], fmt.Sprintf("PR #%d open", f.OpenPRs[0])
			continue
		}
		var waits, gone []string
		for _, a := range n.After {
			af, ok := facts[a]
			switch {
			case !ok || af.Kind == "":
				waits = append(waits, Short(epicRepo, a)+"?")
			case done(af):
			case dropped(af):
				gone = append(gone, Short(epicRepo, a))
			default:
				waits = append(waits, Short(epicRepo, a))
			}
		}
		switch {
		case len(gone) > 0:
			n.State, n.Note = NodeBlocked, "waits on "+strings.Join(gone, ", ")+" (closed, not done)"
		case len(waits) > 0:
			n.State, n.Note = NodeWaiting, "waits on "+strings.Join(waits, ", ")
		case n.Gate != "" && !n.Cleared:
			n.State, n.Note = NodeGated, n.Gate
		default:
			n.State = NodeReady
		}
	}
}

// CarryCleared keeps the gates you cleared on an earlier plan cleared on
// a new one, where the same piece has the same gate.
func CarryCleared(prev, next *Plan) {
	if prev == nil || next == nil {
		return
	}
	cleared := map[string]string{}
	for _, n := range prev.Nodes {
		if n.Cleared {
			cleared[n.Ref] = n.Gate
		}
	}
	for i := range next.Nodes {
		if g, ok := cleared[next.Nodes[i].Ref]; ok && g == next.Nodes[i].Gate {
			next.Nodes[i].Cleared = true
		}
	}
}

// Refs are every ref a plan needs facts for: its nodes and what they wait on.
func (p *Plan) Refs() []string {
	var out []string
	seen := map[string]bool{}
	for _, n := range p.Nodes {
		for _, r := range append([]string{n.Ref}, n.After...) {
			if !seen[r] {
				seen[r] = true
				out = append(out, r)
			}
		}
	}
	return out
}

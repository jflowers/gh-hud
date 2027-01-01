package dispatch

// The supervisor agent (issue #16, slice 2): when the rules open a case and
// nothing has decided it, gh-hud starts a headless, read-only agent run
// on the hub's machine that investigates the case and proposes a decision.
// The harness that runs it is per-kind ([supervisor.kinds.<kind>],
// supervisor-claude-backend-FR-001): opencode by default, Claude Code
// where a kind is configured for it — Claude's own failures wait on the
// case with a reason instead of falling back (FR-005), and a repo
// [agents.claude] doesn't cover never reaches it (FR-009).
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
	"cmp"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
)

//go:embed opencode/agents/hud-supervisor.md
var supervisorAgentMD []byte

// reviewerAgentMD is the council reviewers' agent: the supervisor's
// read-only permissions with second_opinion denied by name — opencode still
// offers a plugin's tool under "*": deny — and instructions that leave the
// reply's shape to the prompt. hud-supervisor's own name the supervisor's
// answers as the only ones allowed, so a reviewer that heeds them answers in
// a shape parseCouncilReply refuses (#1182).
//
//go:embed opencode/agents/hud-reviewer.md
var reviewerAgentMD []byte

// supervisorSchemaJSON is the supervisor answer's shape
// (supervisor.schema.json), shared by both harnesses (design D11): the
// Claude harness hands its text to --json-schema (the flag takes the
// schema itself, not a path) so the CLI validates its own reply, and
// validateAnswerSchema holds every answer gh-hud parses, from either
// harness, to the same fields plus what each kind requires. Keeping one file the
// single source is the point — two harnesses each inventing an answer
// format is the drift this change exists to prevent.
//
//go:embed supervisor.schema.json
var supervisorSchemaJSON []byte

const (
	proposalsName       = "proposals.json"
	supervisorAgentName = "hud-supervisor"
	reviewerAgentName   = "hud-reviewer"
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
	// Usage is what the run spent (FR-010): the claude seam converts
	// what its stream's result event reported, the opencode seam sums
	// the messages its JSON lines carry where they do; nil when the
	// stream said nothing.
	Usage *RunUsage `json:"usage,omitempty"`
	// Harness is what ran the run — Run.harness's vocabulary: "lean"
	// for a Claude Code run (the config's agent = "claude"
	// notwithstanding), "opencode" otherwise — so Run- and
	// Proposal-side grouping matches; "" on a proposal from before the
	// field.
	Harness string `json:"harness,omitempty"`
	// CouncilVerdict is what the council concluded over this proposal
	// (supervisor_council.go): an agreed verdict with the unanimous
	// choice, or an escalate carrying the sanitized one-line summary
	// FR-006 leaves with the owner. Nil when no council was convened.
	// Durable: saveProposalsLocked round-trips it, so a restart keeps it.
	CouncilVerdict *CouncilVerdict `json:"council_verdict,omitempty"`
}

// supState is a case's supervisor state, as the stages show it.
type supState struct {
	running bool
	pending *Proposal
	// answer is a case whose escalation gh-hud applied without you — a
	// release_due case's (release_due.go) or an epic_stall case's
	// (epic_stall.go): it stands on the case as its decision.
	answer *Proposal
	// settled is an answer that no longer waits for you: the case's Note
	// says how it ended.
	settled *Proposal
	// waiting is a run that can't run (FR-005): the harness failed and
	// the case waits for the owner with the reason. Set only when no run
	// is in flight — an in-flight retry keeps the wait beneath it for
	// FR-007's counter, and shows as running.
	waiting *supWait
}

// councilVerdict is the council's verdict over the case's proposal, nil
// when none was convened: a pending proposal carries its own, and a
// settled one keeps the verdict that applied it or left it to you.
// answer is skipped by construction — release_due escalations
// (release_due.go) never convene, so theirs is always nil.
func (st supState) councilVerdict() *CouncilVerdict {
	switch {
	case st.pending != nil:
		return st.pending.CouncilVerdict
	case st.settled != nil:
		return st.settled.CouncilVerdict
	}
	return nil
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
		case st.waiting != nil:
			return Stage{Kind: StageWait, Task: TaskCI, Reason: clip(st.waiting.reason, 120)}, true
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
		case p.Status == ProposalApplied && (strings.HasPrefix(p.Decision.Case, string(CaseReleaseDue)+"|") ||
			strings.HasPrefix(p.Decision.Case, string(CaseEpicStall)+"|")):
			st := out[p.Decision.Case]
			st.answer = &p
			out[p.Decision.Case] = st
		default:
			st := out[p.Decision.Case]
			st.settled = &p
			out[p.Decision.Case] = st
		}
	}
	for id, w := range d.supWaiting {
		st := out[id]
		if !st.running {
			wCopy := w
			st.waiting = &wCopy
		}
		out[id] = st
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

// supWait is a case whose supervisor run couldn't run (FR-005): the
// harness failed — the run never falls back to opencode — and the case
// waits for the owner with the reason. It lives in memory only: a
// restart re-runs the case, and either a failure re-waits or an answer
// files a proposal, so there is nothing to reload. A rate limit carries
// the one clamped retry FR-007 schedules; every other failure waits for
// you and the next pass tries again (the retry FR-006's scenario
// assumes). The rate count survives a retry only while the facts hold:
// new facts start a fresh episode.
type supWait struct {
	reason      string         // owner-facing, sanitized where it quotes the run
	code        claudeFailCode // FR-006's dedup key component
	kind        string         // the supervisor kind that failed (a supKind constant)
	retryAt     time.Time      // FR-007: when the retry may start; zero: never
	rateRetries int            // rate-limit events under these facts so far
	badAnswers  int            // unreadable answers in a row under these facts
	facts       CaseFacts      // the facts the run failed under; a change drops the wait
	at          time.Time      // when the failure was recorded
}

// FR-007's retry clamps: a scheduled retry waits at least supRetryFloor
// and at most supRetryCeiling after the failure, plus jitter.
const (
	supRetryFloor   = 60 * time.Second
	supRetryCeiling = time.Hour

	// rateRetryLimit is FR-007's budget: two rate-limit events each
	// schedule exactly one clamped retry; a third waits for the owner.
	rateRetryLimit = 2

	// badAnswerLimit is how many runs in a row may end in an answer gh-hud
	// can't read before the wait stops retrying: the same facts and the same
	// brief mostly get the same answer (#1166).
	badAnswerLimit = 3
)

// ready says whether a waiting case may run again now (FR-007): a rate
// limit waits for its scheduled retry — a zero retryAt never retries:
// a reset time that was missing, malformed or already past, or a rate
// limit that already used its two — while every other failure retries
// on the next pass, the logged-out scenario FR-006 describes, until
// badAnswerLimit answers in a row couldn't be read.
func (w supWait) ready(now time.Time) bool {
	if w.badAnswers >= badAnswerLimit {
		return false
	}
	if w.code != failRateLimited {
		return true
	}
	return !w.retryAt.IsZero() && !now.Before(w.retryAt)
}

// supRetryJitter spreads a retry across the tail of its clamped delay,
// uniformly 0–10% of it (FR-007), so cases rate-limited by the same
// reset don't all retry the same second.
func supRetryJitter(clamped time.Duration) time.Duration {
	return time.Duration(rand.Int64N(int64(clamped / 10))) //nolint:gosec // jitter, not a secret: predictable timing of a retry's delay is safe to know
}

// scheduleRetry is FR-007's one retry: the delay from the failure to
// the reported reset time, clamped to [supRetryFloor,
// supRetryCeiling], plus jitter uniformly 0–10% of the clamped delay.
// A reset six days out never waits six days — the ceiling holds it —
// and one 30s out still waits the floor, so a near reset can't loop
// the retry.
func scheduleRetry(reset, now time.Time) time.Time {
	delay := reset.Sub(now)
	if delay < supRetryFloor {
		delay = supRetryFloor
	}
	if delay > supRetryCeiling {
		delay = supRetryCeiling
	}
	return now.Add(delay + supRetryJitter(delay))
}

// supWaitReason shapes what a failed run leaves the case waiting on
// (FR-005, FR-007): the class in the owner's words with the detail —
// sanitized where it came from the run — and, for a rate limit, what
// its reset time means for the case: a retry is scheduled, or none is
// and why. The bad-value spellings name the value the run reported,
// sanitized and held to the 200 chars FR-007 names, never the raw
// output.
func supWaitReason(cf *claudeFail, now time.Time, scheduled bool) string {
	base := cf.Error()
	if cf.code != failRateLimited {
		return base
	}
	switch {
	case scheduled:
		return base + " (one retry scheduled)"
	case !cf.reset.present:
		return base + " (no reset time reported: waiting for you)"
	case !cf.reset.valid:
		return base + " (bad reset time: " + clip(sanitizeReason(cf.reset.value), 200) + ")"
	case cf.reset.at.After(now):
		return base + " (rate-limited twice already: waiting for you)"
	default:
		return base + " (reset time already passed: " + clip(sanitizeReason(cf.reset.value), 200) + ")"
	}
}

// planRateRetry counts and schedules FR-007's rate-limit retry. The
// count survives within one episode — prev non-nil means the previous
// wait was the same rate limit under the same episode — and a retry is
// scheduled only while the count is under the limit and the reported
// reset time is present, valid, and still ahead. It reports whether
// this wait is a scheduled retry.
func planRateRetry(w *supWait, prev *supWait, cf *claudeFail, now time.Time) bool {
	w.rateRetries = 1
	if prev != nil {
		w.rateRetries = prev.rateRetries + 1
	}
	if w.rateRetries > rateRetryLimit || !cf.reset.present || !cf.reset.valid || !cf.reset.at.After(now) {
		return false
	}
	w.retryAt = scheduleRetry(cf.reset.at, now)
	return true
}

// countBadAnswer counts w's answer when gh-hud couldn't read it, on top of
// prev, the wait it replaces in the same episode (nil for none). At the
// limit the reason says that no run follows.
func countBadAnswer(w, prev *supWait) {
	if w.code != failSchemaInvalid {
		return
	}
	w.badAnswers = 1
	if prev != nil {
		w.badAnswers += prev.badAnswers
	}
	if w.badAnswers >= badAnswerLimit {
		w.reason = fmt.Sprintf("no more tries after %d unreadable answers: %s", w.badAnswers, w.reason)
	}
}

// waitSupervisorFailure records a Claude harness failure (FR-005): the
// case waits for the owner with the reason, no proposal is filed — a
// no-answer escalation would read as an answer the run never gave —
// and no opencode run starts. A rate limit schedules FR-007's one
// clamped retry; the event count survives in the wait it replaces
// while the facts hold, so a second rate limit earns exactly one more
// retry and a third none. The note carries the failed run's log path,
// so the owner can read what the CLI actually said; supWaited, when a
// test set it, is told once the record is in.
func (d *Dispatcher) waitSupervisorFailure(c Case, cf *claudeFail) {
	now := time.Now()
	what := fmt.Sprintf("%s %s", c.Repo, c.Check)
	if c.Kind == CaseFullsend || c.Kind == CaseReviewReply {
		what = fmt.Sprintf("%s#%d", c.Repo, c.PR)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	w := supWait{code: cf.code, kind: cf.kind, facts: c.CaseFacts, at: now}
	scheduled := false
	if cf.code == failRateLimited {
		var prev *supWait
		if p, ok := d.supWaiting[c.ID]; ok && p.code == failRateLimited && p.facts.equal(c.CaseFacts) {
			prev = &p
		}
		scheduled = planRateRetry(&w, prev, cf, now)
	}
	w.reason = supWaitReason(cf, now, scheduled)
	if p, ok := d.supWaiting[c.ID]; ok && p.facts.equal(c.CaseFacts) {
		countBadAnswer(&w, &p)
	} else {
		countBadAnswer(&w, nil)
	}
	delete(d.supRunning, c.ID)
	if d.supWaiting == nil {
		d.supWaiting = map[string]supWait{}
	}
	d.supWaiting[c.ID] = w
	note := "supervisor: " + what + " waits: " + clip(w.reason, 200)
	if cf.log != "" {
		note += " (log: " + cf.log + ")"
	}
	d.supNotes = append(d.supNotes, note)
	d.resupLocked()
	if d.supWaited != nil {
		select {
		case d.supWaited <- c.ID:
		default:
		}
	}
}

// supItemKey keys a supItemWaiting entry: the supervisor kind and the
// item's owner-facing ref. Neither contains | — a ref is owner/repo#N,
// a kind a bare word — so the two can't blur; the same invariant
// caseID's key leans on.
func supItemKey(kind, item string) string {
	return kind + "|" + item
}

// supItemWait is an item a Claude harness failure left waiting (FR-005):
// an epic's read, a piece's review, a finding's read. It is supWait's
// contract carried to items — the sanitized reason, FR-006's code,
// FR-007's clamped rate-limit retry, the next-pass retry any other
// failure gets — with the episode where a case has its facts: item is
// the owner-facing ref the flow keyed on, runID the run the failure was
// working (a piece's report run, a finding's ci run; "" for an epic,
// whose ref is the episode). A run that moved on ends the episode — the
// same thing changed case facts do — and memory-only is the same trade
// supWait makes: a restart leaves each flow's own record (an epic's
// Error, a report still reviewing, an unread finding with its note) and
// a fresh failure re-waits.
type supItemWait struct {
	supWait
	item  string // the owner-facing ref the wait is keyed on
	runID string // the episode: the run the failure was reading; "" for an epic
}

// waitSupervisorItemLocked records a Claude harness failure on an item
// (FR-005), mirroring waitSupervisorFailure for the flows whose record
// isn't a case: the wait carries the reason and FR-007's clamped retry,
// the rate count surviving within the episode exactly as it survives
// under one set of case facts, and the note carries the failed run's log
// path so the owner can read what the CLI actually said. Nothing is
// filed or proposed — the item's own record keeps showing what it
// showed — and the train is untouched, so no resupLocked: an item is
// not a case and Cases() must not grow one. supWaited, when a test set
// it, is told the map key once the record is in. mu held; the wait
// recorded is returned so the caller can surface its reason on the
// record the way a case's wait surfaces on the case.
func (d *Dispatcher) waitSupervisorItemLocked(kind, item, runID string, cf *claudeFail) supItemWait {
	now := time.Now()
	key := supItemKey(kind, item)
	w := supItemWait{supWait: supWait{code: cf.code, kind: cf.kind, at: now}, item: item, runID: runID}
	scheduled := false
	if cf.code == failRateLimited {
		var prev *supWait
		if p, ok := d.supItemWaiting[key]; ok && p.code == failRateLimited && p.runID == runID {
			prev = &p.supWait
		}
		scheduled = planRateRetry(&w.supWait, prev, cf, now)
	}
	w.reason = supWaitReason(cf, now, scheduled)
	if p, ok := d.supItemWaiting[key]; ok && p.runID == runID {
		countBadAnswer(&w.supWait, &p.supWait)
	} else {
		countBadAnswer(&w.supWait, nil)
	}
	if d.supItemWaiting == nil {
		d.supItemWaiting = map[string]supItemWait{}
	}
	d.supItemWaiting[key] = w
	note := "supervisor: " + item + " waits: " + clip(w.reason, 200)
	if cf.log != "" {
		note += " (log: " + cf.log + ")"
	}
	d.supNotes = append(d.supNotes, note)
	if d.supWaited != nil {
		select {
		case d.supWaited <- key:
		default:
		}
	}
	return w
}

// clearSupervisorItemWaitLocked ends an item's wait: the episode
// answered, or failed a way that isn't the harness's — a GitHub error,
// a refused check — which keeps the flow's own error path. mu held.
func (d *Dispatcher) clearSupervisorItemWaitLocked(kind, item string) {
	delete(d.supItemWaiting, supItemKey(kind, item))
}

// SupervisorWaits lists the epic, piece and finding items a Claude
// harness failure left waiting (FR-005), as synthesized cases for the
// hub's runner-unavailable alert (FR-006): Waiting with the reason,
// FR-006's dedup key (ID, WaitKind, WaitCode) and FR-007's scheduled
// retry. They never enter Cases() — an item is not a case the rules
// raised — so only the alert sees them, keyed by the item's ref, and
// items whose flow is in flight are skipped: a retry running now is not
// waiting, the same !running the case family's surface applies. Sorted
// by key, so a caller's order is stable.
func (d *Dispatcher) SupervisorWaits() []Case {
	d.mu.Lock()
	defer d.mu.Unlock()
	keys := make([]string, 0, len(d.supItemWaiting))
	for k := range d.supItemWaiting {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var out []Case
	for _, k := range keys {
		w := d.supItemWaiting[k]
		switch w.kind {
		case supKindEpic:
			if d.epicReading[w.item] {
				continue
			}
		case supKindPiece:
			if d.epicReviewing[w.item] {
				continue
			}
		case supKindFinding:
			if d.findingReviewing[w.runID] {
				continue
			}
		}
		repo, num, _ := epic.ParseRef(w.item)
		out = append(out, Case{ID: w.item, Kind: CaseSupervisorWait, Repo: repo, PR: num,
			Waiting: true, WaitReason: w.reason, WaitCode: string(w.code), WaitKind: w.kind, WaitRetryAt: w.retryAt})
	}
	return out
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

// superviseRuns drops proposals whose case closed or changed, prunes
// the waits whose case closed, got decided or changed facts (FR-005),
// and starts a supervisor run for each open case that has no decision,
// no proposal for its facts, no run in flight and no wait holding it
// (FR-007: a rate limit waits for its reset). It first retries any
// settlement whose decision log write failed transiently — the log is
// a record, not a gate, and this pass is its retry seam
// (decision_log.go) — and it returns the notes of runs that ended
// since the last pass. Owner only.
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
	changed := d.pruneSupervisorWorkLocked(cases)
	if gn := d.fileGateProposalsLocked(cases, time.Now()); len(gn) > 0 {
		notes, changed = append(notes, gn...), true
	}
	if gn := d.fileEpicStallProposalsLocked(cases, time.Now()); len(gn) > 0 {
		notes, changed = append(notes, gn...), true
	}
	if d.o().Supervisor.Enabled {
		for _, c := range cases {
			if len(d.supRunning) >= supervisorMaxRunning {
				break
			}
			if note, started := d.startSupervisorCaseLocked(c); started {
				notes = append(notes, note)
				changed = true
			}
		}
	}
	if changed {
		d.saveProposalsLocked()
		d.resupLocked()
	}
	return notes
}

// pruneSupervisorWorkLocked drops the proposals and waits whose case
// closed, got decided or changed facts (FR-005) — a wait over is over,
// and the next failure starts a fresh episode with FR-007's rate count
// at zero — and reports whether anything moved. mu held.
func (d *Dispatcher) pruneSupervisorWorkLocked(cases []Case) bool {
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
	for id, w := range d.supWaiting {
		c, ok := byID[id]
		if !ok || c.Decision != nil || !w.facts.equal(c.CaseFacts) {
			delete(d.supWaiting, id)
			changed = true
		}
	}
	return changed
}

// startSupervisorCaseLocked starts a supervisor run on c when nothing
// holds it — a decision, a proposal for its facts, a run in flight, or
// a wait not yet ready (FR-007) — and returns the run's note. The run
// is marked in flight before it starts, so supervisorMaxRunning counts
// it; the second return says whether a run started at all. mu held.
func (d *Dispatcher) startSupervisorCaseLocked(c Case) (string, bool) {
	if c.Check == gateCaseCheck && c.Kind == CaseFullsend {
		return "", false // gh-hud's own proposal, never the supervisor's
	}
	if c.Kind == CaseEpicStall {
		return "", false // gh-hud's own answer, never the supervisor's
	}
	if c.Decision != nil || d.supRunning[c.ID] || slices.ContainsFunc(d.proposals, func(p Proposal) bool { return p.Decision.Case == c.ID }) {
		return "", false
	}
	if w, ok := d.supWaiting[c.ID]; ok && !w.ready(time.Now()) {
		return "", false // FR-007: a rate limit waits for its reset, or for you
	}
	if d.supRunning == nil {
		d.supRunning = map[string]bool{}
	}
	d.supRunning[c.ID] = true
	return d.launchSupervisorRunLocked(c), true
}

// launchSupervisorRunLocked starts c's run goroutine and returns its
// note: each case kind its own flow. mu held; the train is the pass's
// own snapshot, so the goroutine may outlive the lock.
func (d *Dispatcher) launchSupervisorRunLocked(c Case) string {
	if c.Kind == CaseFullsend && c.Check == threadsCheck {
		note := fmt.Sprintf("supervisor: answering fullsend's needs_human threads on %s#%d", c.Repo, c.PR)
		go d.runThreadsCase(c)
		return note
	}
	if c.Kind == CaseFullsend {
		note := fmt.Sprintf("supervisor: looking at %s#%d (%s)", c.Repo, c.PR, c.Check)
		go d.runFullsendCase(c)
		return note
	}
	if c.Kind == CaseReleaseDue {
		note := fmt.Sprintf("supervisor: a release of %s is due; looking at what's in flight", c.Repo)
		go d.runReleaseCase(c, d.train.release[c.ID])
		return note
	}
	if c.Kind == CaseReviewReply {
		note := fmt.Sprintf("supervisor: drafting replies on %s#%d", c.Repo, c.PR)
		go d.runReviewCase(c)
		return note
	}
	brief := supervisorBrief(c, d.train.items, time.Now())
	note := fmt.Sprintf("supervisor: looking at %s %s", c.Repo, c.Check)
	go d.runCase(c, brief)
	return note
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
	dec, run, err := d.askSupervisor(ctx, c, brief, p.ID)
	p.Log, p.Usage, p.Harness = run.log, run.usage, run.harness
	if err != nil {
		// supervisor-claude-backend-FR-005: a Claude harness failure
		// waits — the case holds for the owner with the reason, no
		// opencode run starts, and no escalation pretends the run
		// answered. Anything else keeps the no-answer path.
		var cf *claudeFail
		if errors.As(err, &cf) {
			d.waitSupervisorFailure(c, cf)
			return
		}
		p.NoAnswer = true
		p.Note = err.Error()
		dec = Decision{Case: c.ID, Kind: DecideEscalate,
			Summary: noAnswerSummary(err)}
	}
	dec.Case = c.ID
	dec.By = supervisorAgentName
	dec.Facts = c.CaseFacts
	p.Decision = dec

	// supervisor-council-FR-001/FR-006, 259-US2: a real proposal over a
	// delegable kind convenes the council before anything applies — the
	// no-answer escalation above has no proposal to review, and a
	// claudeFail already returned. The verdict supersedes the default
	// gate: an agreed verdict in act mode applies without the owner
	// while the owner delegates nothing (actModeGoverns); a non-empty
	// delegate list governs instead — act mode is ignored (R-02) — and
	// a delegated link_fix applies on the agreement alone when the
	// council agreed for that choice (shouldDelegate, FR-006), bounded
	// at the apply below by the facts re-check (FR-014). A
	// dissent, a failed reviewer or a short council waits for the owner
	// carrying the sanitized one-line summary. A council that never met
	// — a kind the owner never listed — leaves the pre-council gate
	// untouched.
	act := d.actModeGoverns()
	apply := dec.Kind == DecideEscalate || act
	delegated := false
	if err == nil {
		if verdict, convened := d.conveneCouncil(ctx, d.liveDelegableKinds(), councilConveneInput{
			Kind:    supKindCase,
			Case:    c,
			Facts:   brief,
			Options: []string{string(DecideLinkFix), string(DecideEscalate)},
		}); convened {
			p.CouncilVerdict = &verdict
			delegated = dec.Kind == DecideLinkFix && d.shouldDelegate(string(DecideLinkFix), verdict.Kind, verdict.Choice)
			apply = (verdict.Kind == councilVerdictAgreed && act) || delegated
		}
	}
	var applied *Decision
	if apply {
		p.Status = ProposalApplied
		// 259-US4 (T038): a delegated apply runs the ApplyGuard's whole
		// sequence through the one serialized seam every delegated kind
		// shares (settleCaseDecision → applyDelegated, delegation.go);
		// the owner's own paths keep acceptDecision's checks. Any
		// refusal fails closed — nothing applies, nothing spends, the
		// proposal carries the reason, the case waits for the owner.
		var refusal string
		var applyErr error
		applied, refusal, applyErr = d.settleCaseDecision(c, dec, delegated)
		if refusal != "" {
			p.Status, p.Note = ProposalRefused, refusal
		} else if applyErr != nil {
			p.Status, p.Note = ProposalRefused, applyErr.Error()
		}
	} else {
		p.Status = ProposalPending
	}

	d.mu.Lock()
	delete(d.supRunning, c.ID)
	delete(d.supWaiting, c.ID) // an answer filed: the wait is over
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

// settleCaseDecision is runCase's apply half (259-US4, T038). A
// delegated apply runs the ApplyGuard's whole sequence — the pause
// check, the facts re-check, both caps, the apply, then the ledger
// spend — through the one serialized seam every delegated kind shares
// (applyDelegated, delegation.go), never a copy of the comparisons
// here, so of two applies racing in the same second the second waits
// and sees the first's increments instead of re-spending the last
// slot. A refresh landing mid-run is the drift the re-check catches:
// the council agreed over what the case was, and the apply spends that
// agreement only while the case still is that; the daily cap bounds the
// repo's spend for the day, so the sixth delegated apply refuses and
// waits for the rollover or the owner's hand; and the case cap holds
// the case to one apply per facts, so the same facts never settle twice
// — a facts change is what re-enables one more. The owner's own paths
// never reach the seam: act mode and the owner's own taps keep
// acceptDecision's checks; the guard bounds delegated applies alone.
// The returned applied is the decision the settlement's record freezes,
// or nil when nothing applied; refusal is the guard's reason — not an
// error, and nothing spent — and err the apply's own failure. Either
// way runCase refuses the proposal: the case waits for the owner.
func (d *Dispatcher) settleCaseDecision(c Case, dec Decision, delegated bool) (applied *Decision, refusal string, err error) {
	if delegated {
		refusal, err = d.applyDelegated(c.Repo, c.ID, dec.Facts, func() error {
			if aerr := d.acceptDecision(dec); aerr != nil {
				return aerr
			}
			// acceptDecision stamps its own copy when it stores the
			// decision; this copy is what the settlement's record
			// freezes, so it carries the same moment.
			dec.Decided = time.Now()
			applied = &dec
			return nil
		})
		return applied, refusal, err
	}
	err = d.acceptDecision(dec)
	if err == nil {
		// The settlement's record freezes this copy, the same moment
		// the delegated path carries.
		dec.Decided = time.Now()
		applied = &dec
	}
	return applied, "", err
}

// councilVerdictNote is the fragment a pending proposal's note carries
// for the council's verdict (supervisor-council-FR-006): nothing when no
// council was convened, the council's agreement, or its escalation with
// the one-line summary the owner reads. The wording is pinned by the
// council tests, so the three fragments stay byte-stable; it is a helper
// of proposalNote so the verdict's branching stays out of the note's
// case arms.
func councilVerdictNote(v *CouncilVerdict) string {
	if v == nil {
		return ""
	}
	if v.Kind == councilVerdictEscalate {
		return ": the council escalated: " + v.Summary
	}
	return ": the council agreed"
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
		note := fmt.Sprintf("supervisor proposes %s for %s", p.Decision.stageReason(), what)
		note += councilVerdictNote(p.CouncilVerdict)
		return note + ": approve or reject in the Plan tab"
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
	p, status, applied, err := d.applySettlement(p, approve)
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

// applySettlement carries out a pending proposal's verdict — the half of
// settle that runs before the proposals are locked again — and reports
// the status it settled to, the decision the approval put in force (nil
// for a rejection or a refusal) and the error behind a refusal. The
// proposal copy it returns carries what the verdict changed: an answer
// arm's Note says what posted. d.mu is not held here — the arms post to
// GitHub and take their time, and acceptDecision takes the lock itself.
func (d *Dispatcher) applySettlement(p Proposal, approve bool) (Proposal, ProposalStatus, *Decision, error) {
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
		post := d.answerPoster(p.Decision.Case)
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
	return p, status, applied, err
}

// answerPoster picks where an approved answer posts: a fullsend case's
// threads answer to its threads, every other case's replies to theirs.
func (d *Dispatcher) answerPoster(caseID string) func(Decision) (string, error) {
	if strings.HasPrefix(caseID, string(CaseFullsend)+"|") {
		return d.postThreadsAnswer
	}
	return d.postReplies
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
// pairing FR-004 holds there too: the verdict rides the proposal, so
// only an agreed verdict that applied marks the council as the settler;
// a rule-applied proposal carries no verdict, and an escalated council
// never applied. A failed append is logged, never returned — the
// settlement stands, and an error here would report an applied proposal
// as failed. d.mu is held.
func (d *Dispatcher) recordRuleSettlementLocked(p Proposal, c Case, brief string, applied *Decision) {
	if applied == nil {
		return
	}
	// supervisor-council-FR-006: the verdict rides the proposal, and
	// only an agreed council can have applied it — the escalate path
	// never applies — so the council, not the rule, settled it.
	settledBy := SettledByRule
	if p.CouncilVerdict != nil && p.CouncilVerdict.Kind == councilVerdictAgreed {
		settledBy = SettledByCouncil
	}
	if rerr := d.recordDecisionLocked(DecisionSettlement{
		Case:       c,
		Brief:      brief,
		Proposal:   &p,
		SettledBy:  settledBy,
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

// The kinds of supervisor run, as [supervisor.kinds.<kind>] names them
// (config.SupervisorKinds()): case, release, epic, piece, finding,
// replies, summary. Design D11 keeps each kind spelled in exactly two
// places — this list and config's — with
// TestSupervisorKindNames_MatchConfig pinning the pair together, so a
// kind only one side knows fails a test, never a run. Each askAgent
// call site passes its own — a run's kind is chosen in code where the
// run starts, never read from config or agent output.
const (
	supKindCase    = "case"
	supKindRelease = "release"
	supKindEpic    = "epic"
	supKindPiece   = "piece"
	supKindFinding = "finding"
	supKindReplies = "replies"
	supKindSummary = "summary"
)

// supervisorHarness is the single kind-to-harness resolver (design D2/D11,
// add-claude-code-as-a-supervisor-backend; supervisor-claude-backend-FR-001):
// one function maps a kind of supervisor run to the harness and model that
// kind runs, so the default — a kind [supervisor.kinds] leaves unset runs
// opencode on [supervisor]'s model — is spelled once. askAgent resolves
// every run through it and nothing else in dispatch reads Supervisor.Kinds
// or picks a model on its own, which is what keeps the two harnesses from
// drifting apart once the Claude one lands; per-caller branching, D2's
// rejected alternative, would duplicate the defaulting. Config load has
// already warned away unknown kinds, unknown agents and malformed models
// (checkSupervisorKinds), so an entry the map holds here is as validated
// as the file ever makes it, and a kind absent from it — unset, or warned
// away — keeps the default. A hand-built Agent left empty means opencode,
// the way load would have defaulted it.
func (d *Dispatcher) supervisorHarness(kind string) (harness, model string) {
	s := d.o().Supervisor
	harness, model = config.AgentOpencode, s.Model
	if kc, ok := s.Kinds[kind]; ok {
		if kc.Agent != "" {
			harness = kc.Agent
		}
		if kc.Model != "" {
			model = kc.Model
		}
	}
	return harness, model
}

// supervisorHarnessFor is supervisorHarness for a run about repo
// ("owner/name", or "owner/name#N"): a kind set to Claude runs opencode on
// [supervisor]'s model where the Anthropic allowlist doesn't cover the repo
// (supervisor-claude-backend-FR-009), and reason then says why. askAgent and
// the council's vendor check both resolve through it, so the check reads the
// model that ran (#1179).
func (d *Dispatcher) supervisorHarnessFor(kind, repo string) (harness, model, reason string) {
	harness, model = d.supervisorHarness(kind)
	if harness == config.AgentClaude {
		if ok, why := d.claudeAllowed(repo); !ok {
			return config.AgentOpencode, d.o().Supervisor.Model, why
		}
	}
	return harness, model, ""
}

// supervisorSpec is one supervisor run.
type supervisorSpec struct {
	Dir       string // working directory (empty)
	ConfigDir string // OPENCODE_CONFIG_DIR, holding the agents' files
	Agent     string // the agent to run as; "" for hud-supervisor
	Model     string // provider/model, or "" for opencode's default
	Title     string
	Prompt    string
	Session   string // continue this opencode session (a retry); "" starts one
}

// supervisorEnvForMajor branches supervisor config env on major (design D4, FR-004).
// v1 keeps OPENCODE_CONFIG_DIR and OPENCODE_DISABLE_PROJECT_CONFIG byte-for-byte;
// v2 uses the v2 equivalents (OPENCODE_CONFIG_PROJECT_DISABLE). Unknown majors
// fail closed without leaking absolute host paths.
func supervisorEnvForMajor(major int, cfgDir string) ([]string, error) {
	switch major {
	case 1:
		return []string{
			"OPENCODE_CONFIG_DIR=" + cfgDir,
			"OPENCODE_DISABLE_PROJECT_CONFIG=1",
		}, nil
	case 2:
		// FR-004: when v2 honours both legacy and replacement, v2 mechanism takes
		// precedence and legacy MUST NOT be exported alongside it.
		return []string{
			"OPENCODE_CONFIG_DIR=" + cfgDir,
			"OPENCODE_CONFIG_PROJECT_DISABLE=1",
		}, nil
	default:
		return nil, fmt.Errorf("opencode major %d: no config export defined", major)
	}
}

// claudeAllowed is the FR-009 Anthropic allowlist gate: a Claude
// supervisor run may only read a repo [agents.claude] Covers. The repo
// is the part of ref before "#" — call sites pass owner/repo#N refs and
// bare owner/name both, and a run with no repo (the fleet summary)
// passes "", which fails the shape check and so never reaches
// Anthropic — and must first pass the canonical repo shapes from FR-003
// (releases.ValidRepo); a malformed value fails closed too, naming what
// it saw. When [agents.claude] is absent or empty every repo counts as
// uncovered (Covers is false then; the reason names the allowlist state
// so an owner can tell a missing allowlist from an excluded repo). This
// is policy, not a transient failure (design D8): the caller resolves
// the run to opencode with the returned reason visible in the log; it
// never waits — FR-005's waits are for Claude's own failures — and
// never picks an alternate agent.
func (d *Dispatcher) claudeAllowed(ref string) (bool, string) {
	repo, _, _ := strings.Cut(ref, "#")
	if !releases.ValidRepo(repo) {
		return false, fmt.Sprintf("repo %q isn't a canonical owner/name shape", clip(ref, 120))
	}
	cfg, ok := d.o().Agents[config.AgentClaude]
	if !ok || (len(cfg.Orgs) == 0 && len(cfg.Repos) == 0) {
		return false, "no [agents.claude] allowlist is configured (absent or empty), so no repo may use Claude"
	}
	if !cfg.Covers(repo) {
		return false, fmt.Sprintf("%s isn't covered by [agents.claude] (orgs/repos/exclude_repos)", repo)
	}
	return true, ""
}

// supervisorShell starts opencode with the model keys from agent-env and
// without the bot token. The prompt is $1; HUD_SUPERVISOR_SESSION continues
// an earlier run's session (a retry), HUD_SUPERVISOR_MODEL picks the model
// and HUD_SUPERVISOR_AGENT the agent.
// agent-env holds plain KEY=value lines, so set -a exports them to opencode.
const supervisorShell = agentEnvLoad + `
unset ` + botTokenVar + ` GH_TOKEN
set -- "$1" --agent "$HUD_SUPERVISOR_AGENT" --format json --title "$HUD_SUPERVISOR_TITLE"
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
	// Branch supervisor config env on detected major (design D4, FR-004).
	// v1 keeps legacy env byte-for-byte; v2 uses v2 equivalents. A probe
	// that fails, or names no usable major, refuses the run (FR-007): a
	// fallback to major 1 would build the v1 env on a machine that may be
	// running v2, whose confinement this gate never verified. Unknown
	// majors fail closed with a redacted reason (FR-007).
	probeOut, probeErr := localOpencodeVersion(ctx)
	maj, err := majorFromProbe(probeOut, probeErr)
	if err != nil {
		return nil, err
	}
	cfgEnv, err := supervisorEnvForMajor(maj, spec.ConfigDir)
	if err != nil {
		return nil, err
	}
	cmd.Env = append(os.Environ(), cfgEnv...)
	cmd.Env = append(cmd.Env,
		"HUD_SUPERVISOR_AGENT="+cmp.Or(spec.Agent, supervisorAgentName),
		"HUD_SUPERVISOR_MODEL="+spec.Model,
		"HUD_SUPERVISOR_TITLE="+spec.Title,
		"HUD_SUPERVISOR_SESSION="+spec.Session,
	)
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err = cmd.Run()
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
func (d *Dispatcher) askSupervisor(ctx context.Context, c Case, brief, id string) (Decision, agentRun, error) {
	var dec Decision
	run, err := d.askAgent(ctx, supKindCase, c.Repo, "gh-hud supervisor: "+c.Repo+" "+c.Check, brief, id, true, func(out []byte) error {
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
		return Decision{}, run, err
	}
	return dec, run, nil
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
// accepts its output, at most twice. kind names which sort of supervisor
// run this is (a supKind constant); supervisorHarness resolves it to the
// harness and model — the one place that mapping happens — so a kind
// [supervisor.kinds] leaves unset runs opencode on [supervisor]'s model.
// A kind configured for Claude runs on Claude (askClaudeAgent, which
// shares this loop's shape); a kind configured for any harness this
// build can't run refuses here rather than quietly running opencode:
// the owner picked the harness, and a silent switch is what this change
// exists to forbid (design D6). What the run claimed to run is checked
// too (checkClaimedCommands over the stream's bash tool calls,
// supervisor-claude-backend-FR-003): a command outside the read-only gh
// set — the set hud-supervisor.md's permission patterns allow, checked
// by the same function the Claude half runs on its own stream — refuses
// the attempt beside the answer check, so the two harnesses hold one
// line. A refused answer gets exactly one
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
// agentRun is a finished supervisor run: where its log is, what it
// spent, and what harness ran it (FR-010). Usage comes from the seam —
// the claude path converts what the stream's result event reported, the
// opencode path sums the messages its JSON lines carry — and Harness
// uses Run.harness's vocabulary (lean or opencode; the config's
// agent = "claude" records as lean), so Run- and Proposal-side grouping
// matches. The zero agentRun is a run that never happened; errors carry
// the refusal, and what a refusal's run did spend stays recorded beside
// its log.
type agentRun struct {
	log     string
	usage   *RunUsage
	harness string
}

// prepareOpencodeSupervisor lays out the opencode supervisor's
// directories and config files — the agents dir, the work and runs
// dirs, the supervisor agent and the auto-question config — and
// resolves the run seam. Its dirs are 0700: the run's config and work
// are its own.
func (d *Dispatcher) prepareOpencodeSupervisor() (work, cfgDir, logs string, run func(ctx context.Context, spec supervisorSpec) ([]byte, error), err error) {
	base := filepath.Join(d.o().StateDir, supervisorDir)
	cfgDir = filepath.Join(base, "opencode")
	work = filepath.Join(base, "work")
	logs = filepath.Join(base, "runs")
	for _, dir := range []string{filepath.Join(cfgDir, "agents"), work, logs} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", "", "", nil, err
		}
	}
	for name, md := range map[string][]byte{supervisorAgentName: supervisorAgentMD, reviewerAgentName: reviewerAgentMD} {
		if err := ensureSupervisorFile(filepath.Join(cfgDir, "agents", name+".md"), md, "can't write the "+name+" agent"); err != nil {
			return "", "", "", nil, err
		}
	}
	aqFile := filepath.Join(cfgDir, autoQuestionFile)
	aq := supervisorAutoQuestion(d.o().Supervisor)
	if err := ensureSupervisorFile(aqFile, aq, "can't write the supervisor's auto-question config"); err != nil {
		return "", "", "", nil, err
	}
	run = d.supervisorRun
	if run == nil {
		run = runOpencodeSupervisor
	}
	return work, cfgDir, logs, run, nil
}

// askAgent runs one supervisor ask on the harness the kind picks: the
// gated claude half when [supervisor.kinds.<kind>] says so (FR-009),
// opencode otherwise. useSchema says the run's answer is a Decision
// checked against supervisor.schema.json — only askSupervisor's case
// answers are. The other kinds' answers have their own shapes and their
// own checks (the schema file's own description says they don't use
// it), so they run schema-less, exactly like the opencode half below,
// where the check is the only validator.
func (d *Dispatcher) askAgent(ctx context.Context, kind, repo, title, brief, id string, useSchema bool, check func(out []byte) error) (agentRun, error) {
	// supervisor-claude-backend-FR-009: the Anthropic allowlist is policy,
	// not a transient Claude failure — a repo it doesn't cover resolves to
	// opencode with a visible reason, never a wait (design D8).
	harness, model, reason := d.supervisorHarnessFor(kind, repo)
	if harness == config.AgentClaude {
		return d.askClaudeAgent(ctx, kind, model, title, brief, id, useSchema, check)
	}
	if reason != "" {
		d.logger()("supervisor: the %s run for %s stays on opencode: %s", kind, repo, reason)
	}
	if harness != config.AgentOpencode {
		return agentRun{}, fmt.Errorf("the %s supervisor is set to the %s harness, which this build can't run; it refused rather than fall back to opencode", kind, harness)
	}
	work, cfgDir, logs, run, err := d.prepareOpencodeSupervisor()
	if err != nil {
		return agentRun{}, err
	}
	logPath := filepath.Join(logs, time.Now().UTC().Format("20060102T150405")+"-"+id+".jsonl")
	defer pruneLogs(logs)
	prompt, session := brief, ""
	var firstErr, lastErr error
	var spent *RunUsage
	for attempt := 1; attempt <= 2; attempt++ {
		out, err := run(ctx, supervisorSpec{Dir: work, ConfigDir: cfgDir, Model: model,
			Title: title, Prompt: prompt, Session: session})
		appendLog(logPath, out)
		// Same decision as askClaudeAgent: the stream is parsed once per
		// concern — usage, claimed Bash, the answer agentJSON extracts
		// inside check — not folded into one decoder, so each fail-closed
		// rule stays separately tested. The claude half names the why.
		// supervisor-claude-backend-FR-010: what the stream's messages
		// said the run spent, where they carry it (D9's "where
		// available"); the latest attempt's word.
		spent = opencodeUsage(out)
		perr := check(out)
		// supervisor-claude-backend-FR-003: what the run claimed to run is
		// checked beside the answer — a bash command outside the read-only
		// gh set refuses this attempt exactly like the check does, on the
		// same single retry. Join keeps a nil piece out of the refusal the
		// retry prompt carries, and both pieces visible when both refuse.
		if cerr := checkClaimedCommands(opencodeBashCommands(out)); cerr != nil {
			perr = errors.Join(perr, cerr)
		}
		if perr == nil {
			return agentRun{log: logPath, usage: spent, harness: HarnessOpencode}, nil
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
	return agentRun{log: logPath, usage: spent, harness: HarnessOpencode}, joinRefusals(firstErr, lastErr)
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
// the second_opinion tool on or off, and a profile each for the supervisor
// agent and the council's reviewers. A profile turns off the plugin's
// guidance pass: the supervisor has no project, and the user's global guidance is written for coding agents (it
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
		"profiles": map[string]any{
			supervisorAgentName: profile,
			reviewerAgentName:   map[string]any{"guidance": map[string]any{"enabled": false}},
		},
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
// it is exactly one JSON object (FR-001, #1030). The block is held to
// the shared answer schema first (validateAnswerSchema): both harnesses
// parse against the same shape, and an opencode answer drifting from
// it — a field the taught answer doesn't define, an action kind the
// schema doesn't teach — refuses here exactly as the Claude CLI's own
// schema validation would refuse it (add-claude-code-as-a-supervisor-
// backend, D11, FR-002). What passes unmarshals straight into Decision,
// so an escalate answer's optional actions array — the third answer
// format (#322, contracts/supervisor-prompt.md) — lands in
// Decision.Actions through CaseAction's own wire tags: no translation
// layer stands between what the agent spells and what checkDecision's
// per-action Validate holds to the data-model bounds (FR-005). An
// action a decode can't take — a run_id that isn't a number — fails
// this parse as a refused answer; the structural bounds (unknown kind,
// missing per-kind params) are checkDecision's, checked over the
// actions this parse hands it. Both refusals take askAgent's one
// retry. By, Facts and Decided belong to gh-hud and the case, so the
// agent's values for them don't survive; Actions are the answer's
// payload, so they ride through.
func parseProposal(out []byte) (Decision, error) {
	block, err := agentJSON(out)
	if err != nil {
		return Decision{}, err
	}
	if err := validateAnswerSchema([]byte(block)); err != nil {
		return Decision{}, err
	}
	var dec Decision
	if err := json.Unmarshal([]byte(block), &dec); err != nil {
		return Decision{}, fmt.Errorf("the json block doesn't parse: %w", err)
	}
	dec.By, dec.Facts, dec.Decided = "", CaseFacts{}, time.Time{}
	return dec, nil
}

// schemaAnswer mirrors supervisor.schema.json's answer object: the
// fields a supervisor answer may carry, exactly. A strict decode into
// it — validateAnswerSchema — rejects any field this leaves out, which
// is the schema's additionalProperties: false half: the taught answer
// defines these fields and no others, so a drifted one refuses rather
// than quietly dropping what it misspelled (FR-002). By, Facts and
// Decided are here because the answer type (Decision) carries them on
// the wire; the agent's values for them are wiped after the parse, and
// an answer carrying them is tolerated exactly as an opencode answer
// always was. Replies and Command are not: no case answer carries them
// (they belong to the answer and command kinds, which this schema's
// kind enum doesn't include), so an answer naming them is drifted, and
// refused.
type schemaAnswer struct {
	Case    string         `json:"case"`
	Kind    string         `json:"kind"`
	FixPR   int            `json:"fix_pr"`
	Summary string         `json:"summary"`
	Options []string       `json:"options"`
	Actions []schemaAction `json:"actions"`
	By      string         `json:"by"`
	Facts   CaseFacts      `json:"facts"`
	Decided time.Time      `json:"decided"`
}

// schemaAction mirrors the schema's action object: CaseAction's wire
// tags, except Tag — that field belongs to the release kinds the case
// answer's schema doesn't teach, so an answer carrying it is refused
// rather than silently dropped. The field types match CaseAction's so
// a value CaseAction could never hold (a run_id that isn't a number)
// fails the same strict decode.
type schemaAction struct {
	Kind      string  `json:"kind"`
	Label     string  `json:"label"`
	Repo      string  `json:"repo"`
	PRNumbers []int64 `json:"pr_numbers"`
	RunID     int64   `json:"run_id"`
	JobName   string  `json:"job_name"`
	Comment   string  `json:"comment"`
	Branch    string  `json:"branch"`
	Check     string  `json:"check"`
}

// schemaActionKinds are the action kinds the case answer's schema
// teaches (hud-supervisor.md): the six a case can run, spelled from
// the CaseActionKind constants so the names can't drift from
// supervisor_action.go. The release kinds answer a different supervisor
// kind with its own answer shape, so an answer carrying them here is
// refused (FR-002).
var schemaActionKinds = []string{
	string(CaseActionRerunWorkflow),
	string(CaseActionRerunCheck),
	string(CaseActionReinspect),
	string(CaseActionPostComment),
	string(CaseActionNoopPush),
	string(CaseActionDispatch),
}

// validateAnswerSchema holds one supervisor answer to the shared schema
// (supervisor.schema.json, FR-002): a strict decode — unknown fields,
// including fields Decision defines but the taught answer doesn't
// carry, are refused — plus the enum and required checks a JSON decode
// alone can't say. It is the one validation both harnesses run: the
// Claude CLI checks its reply against the same schema through
// --json-schema before it ever returns, but that schema can't say what
// each kind requires (it allows no top-level oneOf), so those rules are
// enforced only here. This also catches what a CLI
// that skips or botches its own validation would let through, and what
// an opencode answer drifts into. The count bounds the schema states
// (maxItems) stay checkDecision's to enforce, as they always were: the
// schema and its Go mirror exist so both harnesses agree on the
// answer's shape, not to move the case's own checks. Every message
// names what's wrong without quoting the answer — a malformed answer
// is untrusted output; it goes to the run log whole, never into an
// error that lands in a case's note.
func validateAnswerSchema(block []byte) error {
	dec := json.NewDecoder(bytes.NewReader(block))
	dec.DisallowUnknownFields()
	var a schemaAnswer
	if err := dec.Decode(&a); err != nil {
		return fmt.Errorf("the answer doesn't match the schema: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("the answer doesn't match the schema: it isn't exactly one JSON object")
	}
	switch a.Kind {
	case string(DecideLinkFix), string(DecideEscalate):
	default:
		return fmt.Errorf("the answer doesn't match the schema: kind %q isn't link_fix or escalate", clip(a.Kind, 40))
	}
	if strings.TrimSpace(a.Case) == "" {
		return errors.New("the answer doesn't match the schema: case is empty")
	}
	if a.Kind == string(DecideLinkFix) {
		if a.FixPR < 1 {
			return errors.New("the answer doesn't match the schema: link_fix needs fix_pr, a real PR number")
		}
		if len(a.Options) > 0 || len(a.Actions) > 0 {
			return errors.New("the answer doesn't match the schema: link_fix takes no options or actions")
		}
		return nil
	}
	if a.FixPR != 0 {
		return errors.New("the answer doesn't match the schema: escalate takes no fix_pr")
	}
	if strings.TrimSpace(a.Summary) == "" {
		return errors.New("the answer doesn't match the schema: escalate needs a summary")
	}
	for i, act := range a.Actions {
		if !slices.Contains(schemaActionKinds, act.Kind) {
			return fmt.Errorf("the answer doesn't match the schema: action %d's kind %q isn't one the case answer teaches", i+1, clip(act.Kind, 40))
		}
		if act.Label == "" {
			return fmt.Errorf("the answer doesn't match the schema: action %d needs a label", i+1)
		}
		if act.Repo == "" {
			return fmt.Errorf("the answer doesn't match the schema: action %d needs a repo", i+1)
		}
	}
	return nil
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

package dispatch

// Supervisor: cases the rules can't settle, and the decisions that settle
// them (issue #16).
//
// The rules stay in charge. When they hit a case that needs judgment, they
// open a case and list it in cases.json in the state dir. A supervisor (an
// agent, or you) answers by dropping a decision file in the state dir's
// decisions/ inbox. On its next pass the owning gh-hud reads the inbox,
// checks each decision against the case as it stands, and applies or
// refuses it. A decision only ever holds or orders work; it can't start an
// agent, merge, push or post, so the limits (one agent per PR, the bot
// never merges, only required checks start ci) aren't the supervisor's to
// change.
//
// Cases:
//
//   - shared_failure: a required check failing on main or on several of
//     your PRs (checks.go). Without a decision, the PRs stop at "needs you".
//
// Decisions:
//
//   - link_fix {case, fix_pr}: the open PR fix_pr in the same repo fixes
//     the check. The group's PRs wait for it ("fix in #N") instead of
//     stopping, and if it's yours it goes first in the merge train. Once it
//     merges, main passes the check and the PRs are updated so their checks
//     rerun (checks.go, fixed on main).
//   - escalate {case, summary, options}: the supervisor can't decide. The
//     PRs stop at "needs you" with its summary instead of the bare reason.
//
// A decision is tied to the case it answered: it lapses when the case
// closes, when a linked fix PR is no longer open, or, for an escalation,
// when the case's facts (its PRs, main's commit) change.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jflowers/gh-hud/internal/atomicfile"
	"github.com/jflowers/gh-hud/internal/model"
)

const (
	casesName     = "cases.json"
	decisionsName = "decisions.json"
	inboxDir      = "decisions"
)

// CaseKind is the kind of case the rules raise.
type CaseKind string

const CaseSharedFailure CaseKind = "shared_failure"

// CaseSupervisorWait is the kind of the synthesized cases
// SupervisorWaits returns: not a case any rule raised, but an item — an
// epic, a piece, a finding — whose Claude supervisor run couldn't run
// (FR-005). They ride with the hub's runner-unavailable alert (FR-006)
// only; Cases() never lists them, so the train, the TUI's case list and
// writeCases never see them.
const CaseSupervisorWait CaseKind = "supervisor_wait"

// DecisionKind is the kind of answer a supervisor gives.
type DecisionKind string

const (
	DecideLinkFix  DecisionKind = "link_fix"
	DecideEscalate DecisionKind = "escalate"
)

// CaseFacts are what a case looked like; an escalation lapses when they
// change.
type CaseFacts struct {
	PRs     []int  `json:"prs"`
	OnBase  bool   `json:"on_base"`
	BaseOID string `json:"base_oid,omitempty"`
	// Stamp is a review_reply case's PR state: its head and the last
	// comments of the threads waiting on you (replies.go).
	Stamp string `json:"stamp,omitempty"`
}

// Case is one open case.
type Case struct {
	ID    string   `json:"id"` // kind|repo|check, or review_reply|repo|#N
	Kind  CaseKind `json:"kind"`
	Repo  string   `json:"repo"`
	Check string   `json:"check"`
	PR    int      `json:"pr,omitempty"` // review_reply: the PR
	CaseFacts
	Decision *Decision `json:"decision,omitempty"` // the live decision, if any
	// Supervising says a supervisor run is looking at the case; Proposal
	// is its answer waiting for you (supervisor_run.go).
	Supervising bool      `json:"supervising,omitempty"`
	Proposal    *Proposal `json:"proposal,omitempty"`
	// CouncilVerdict is what the council concluded over the case's
	// proposal (supervisor_council.go): agreed with the unanimous choice,
	// or escalate with the sanitized one-line disagreement the owner
	// reads. Nil when no council was convened. It rides the proposal in
	// proposals.json and this copy in cases.json, so a restart keeps it
	// either way (FR-006).
	CouncilVerdict *CouncilVerdict `json:"council_verdict,omitempty"`
	// Waiting says the case's supervisor run couldn't run and the case
	// waits for the owner (FR-005): the harness failed — never a fall
	// back to opencode — and WaitReason names why. WaitCode and WaitKind
	// are FR-006's alert dedup key; WaitRetryAt is FR-007's scheduled
	// retry, zero when none is. In-memory only: the hub reads them
	// straight from the dispatcher, clients get the reason in Note.
	Waiting     bool      `json:"waiting,omitempty"`
	WaitReason  string    `json:"wait_reason,omitempty"`
	WaitCode    string    `json:"wait_code,omitempty"`
	WaitKind    string    `json:"wait_kind,omitempty"`
	WaitRetryAt time.Time `json:"wait_retry_at,omitempty"`
	// Note says how the supervisor's last answer ended when the case is
	// left to you: why it drafted nothing, that you rejected it, or what
	// approving it did.
	Note string `json:"note,omitempty"`
}

// Decision is a supervisor's answer to a case.
type Decision struct {
	Case    string       `json:"case"`
	Kind    DecisionKind `json:"kind"`
	FixPR   int          `json:"fix_pr,omitempty"`
	Summary string       `json:"summary,omitempty"`
	Options []string     `json:"options,omitempty"`
	// Actions are the executable steps an escalate adds to its options
	// (supervisor_action.go, #322). Empty or absent is the old shape —
	// options alone — and stays valid (FR-003, data-model.md).
	Actions []CaseAction `json:"actions,omitempty"`
	By      string       `json:"by,omitempty"`
	// Replies are an answer's drafted review replies (replies.go).
	Replies []Reply `json:"replies,omitempty"`
	// Command is a command answer's comment, posted on the case's PR as
	// you (fullsend_cases.go).
	Command string `json:"command,omitempty"`
	// Facts and Decided are set when the decision is accepted.
	Facts   CaseFacts `json:"facts"`
	Decided time.Time `json:"decided"`
}

func caseID(kind CaseKind, repo, check string) string {
	return string(kind) + "|" + repo + "|" + check
}

// sharedFacts are a shared group's facts.
func sharedFacts(g *sharedGroup, baseOID string) CaseFacts {
	return CaseFacts{PRs: slices.Clone(g.PRs), OnBase: g.OnBase, BaseOID: baseOID}
}

func (f CaseFacts) equal(o CaseFacts) bool {
	return slices.Equal(f.PRs, o.PRs) && f.OnBase == o.OnBase && f.BaseOID == o.BaseOID && f.Stamp == o.Stamp
}

// openPRs maps "repo#num" to an open PR among the items, any category.
func openPRs(items []model.Item) map[string]model.Item {
	out := map[string]model.Item{}
	for _, it := range items {
		if it.Kind == model.KindPR && it.Num > 0 {
			out[fmt.Sprintf("%s#%d", it.Repo, it.Num)] = it
		}
	}
	return out
}

// baseOIDs is each repo's base commit as seen on your PRs.
func baseOIDs(tp *trainPlan) map[string]string {
	out := map[string]string{}
	for repo, prs := range tp.order {
		for _, p := range prs {
			if p.BaseOID != "" {
				out[repo] = p.BaseOID
				break
			}
		}
	}
	return out
}

// maxDecisionActions is the ceiling on one decision's actions: the TUI
// gives each a keybind and stops at nine (data-model.md; FR-012), so a
// longer list is refused whole and takes the single supervisor retry
// (FR-005).
const maxDecisionActions = 9

// maxDecisionOptions is the ceiling on a decision's free-text options,
// the suggestion strings an escalate carries for the surfaces that can't
// render typed actions. The schema's options maxItems states the same
// bound, so the two are asserted against each other
// (TestSupervisorSchemaMatchesGoMirror).
const maxDecisionOptions = 5

// maxSummaryRunes is the ceiling on a summary a supervisor or a release
// answer carries: 300 characters counted as runes — the unit the
// package's other text bounds count in (maxActionLabel, maxCaseID) —
// with the clipped marker inside the count, so what lands never runs
// past the bound (supervisor-answer-FR-002).
const maxSummaryRunes = 300

// clippedMarker ends a summary the bound cut short. One fixed spelling —
// the spec's "e.g." pinned to a single form — so a stage, a case note and
// a test all know a clipped summary by its tail.
const clippedMarker = "… [clipped]"

// clipSummary bounds a summary at maxSummaryRunes runes, marker included:
// one that fits comes back unchanged with clipped false; a longer one
// keeps every leading rune that fits beside clippedMarker inside the
// bound, then ends with the marker — exactly maxSummaryRunes runes in
// all — and reports clipped true. Both the count and the cut are
// rune-aware — multi-byte text is measured in characters and never split
// mid-rune — unlike the byte-oriented clip (supervisor_run.go), which
// bounds error text and stage reasons, where the budget isn't a contract.
//
// s MUST be the trimmed summary: both checkers TrimSpace before they
// bound (checkDecision's empty-summary test, releaseAnswer.decision's
// own trim), and clipSummary never trims itself — leading or trailing
// space would spend the bound. A caller that clips stores the returned
// text as its summary and notes the clip from the flag.
func clipSummary(s string) (string, bool) {
	if utf8.RuneCountInString(s) <= maxSummaryRunes {
		return s, false
	}
	keep := maxSummaryRunes - utf8.RuneCountInString(clippedMarker)
	return string([]rune(s)[:keep]) + clippedMarker, true
}

// checkDecision reports why a decision doesn't fit the case as it stands,
// or nil when it does. dec is the decision under check, by pointer: a
// summary past the bound is clipped into it (supervisor-answer-FR-002),
// and the clipped text must survive in the value the caller keeps — the
// answer askSupervisor returns, the inbox decision supervise stores, the
// store acceptDecision keeps, the live copy applyDecisions holds.
// pruneDecisions only filters, so its copy is its own.
func (tp *trainPlan) checkDecision(dec *Decision, open map[string]model.Item) error {
	kind, rest, _ := strings.Cut(dec.Case, "|")
	repo, check, ok := strings.Cut(rest, "|")
	if !ok || CaseKind(kind) != CaseSharedFailure {
		return fmt.Errorf("no such case %q", dec.Case)
	}
	if tp.shared[repo][check] == nil {
		return fmt.Errorf("case %q is closed", dec.Case)
	}
	// Actions ride escalate decisions only (data-model.md, Decision
	// validation): any other kind carrying them is malformed whatever
	// they hold — the shape half of FR-008's allowlist guard.
	if dec.Kind != DecideEscalate && len(dec.Actions) > 0 {
		return fmt.Errorf("decision kind %q can't carry actions; only escalate does", dec.Kind)
	}
	switch dec.Kind {
	case DecideLinkFix:
		if dec.FixPR <= 0 {
			return errors.New("link_fix needs fix_pr")
		}
		if _, ok := open[fmt.Sprintf("%s#%d", repo, dec.FixPR)]; !ok {
			return fmt.Errorf("%s#%d isn't an open PR gh-hud can see", repo, dec.FixPR)
		}
	case DecideEscalate:
		summary := strings.TrimSpace(dec.Summary)
		if summary == "" {
			return errors.New("escalate needs a summary")
		}
		// supervisor-answer-FR-002: a summary past the bound is a
		// presentation problem, not a malformed answer, so it clips —
		// marker inside the 300 — instead of refusing, and the decision
		// reaches the owner. The marker in the stored summary is the
		// clip's whole provenance: Decision has no Note field, and a
		// clipped flag threaded out to Proposal.Note would need a new
		// channel where the marker already tells the tale. Every other
		// bound below still refuses.
		if s, clipped := clipSummary(summary); clipped {
			dec.Summary = s
		}
		// The options bound keeps its long-standing refusal text — the
		// retry brief and the tests quote it — even though the summary
		// half of the message now clips instead of refusing.
		if len(dec.Options) > maxDecisionOptions {
			return errors.New("escalate: summary over 300 characters or more than 5 options")
		}
		if len(dec.Actions) > maxDecisionActions {
			return fmt.Errorf("escalate: %d actions is over the %d the TUI has keybinds for", len(dec.Actions), maxDecisionActions)
		}
		// Actions and options pair only loosely (FR-004): every action
		// SHOULD carry a matching option so older clients can convey it,
		// but the pairing is advisory — neither this nor anything below
		// checks one list against the other.
		facts := sharedFacts(tp.shared[repo][check], baseOIDs(tp)[repo])
		for i, a := range dec.Actions {
			if err := a.Validate(&facts); err != nil {
				return fmt.Errorf("action %d: %w", i+1, err)
			}
			// The repo half of the out-of-scope guard (FR-002): Validate
			// checks an action's PRs against the case's live facts; the
			// case's own repo is the only one an action may act on —
			// CaseFacts carries PRs, not repos, so this half is
			// checkDecision's (supervisor_action.go's contract).
			if a.Repo != repo {
				return fmt.Errorf("action %d: repo %q isn't the case's repo", i+1, a.Repo)
			}
		}
	default:
		return fmt.Errorf("decision kind %q isn't supported", dec.Kind)
	}
	return nil
}

// applyDecisions keeps the decisions that still fit their cases, and puts
// each linked fix PR of yours first in its repo's train.
func (tp *trainPlan) applyDecisions(items []model.Item, decs []Decision) {
	tp.live = map[string]Decision{}
	tp.prio = map[string]bool{}
	open := openPRs(items)
	tp.open = open
	bases := baseOIDs(tp)
	for _, dec := range decs {
		if tp.checkDecision(&dec, open) != nil {
			continue
		}
		if dec.Kind == DecideEscalate {
			_, rest, _ := strings.Cut(dec.Case, "|")
			repo, check, _ := strings.Cut(rest, "|")
			if !dec.Facts.equal(sharedFacts(tp.shared[repo][check], bases[repo])) {
				continue
			}
		}
		tp.live[dec.Case] = dec
		if dec.Kind == DecideLinkFix {
			_, rest, _ := strings.Cut(dec.Case, "|")
			repo, _, _ := strings.Cut(rest, "|")
			tp.prio[fmt.Sprintf("%s#%d", repo, dec.FixPR)] = true
		}
	}
	if len(tp.prio) == 0 {
		return
	}
	for repo, prs := range tp.order {
		sort.SliceStable(prs, func(i, j int) bool { return trainLessPrio(prs[i], prs[j], tp.prio) })
		tp.order[repo] = prs
		if len(prs) > 0 && tp.prio[prs[0].Ref()] && trainRank(prs[0]) == 0 {
			tp.head[repo] = prs[0].Ref()
		}
	}
}

// decided is the live decision for a PR's shared failure, if any: the
// first of its failing checks with one.
func (tp *trainPlan) decided(it model.Item) (Decision, bool) {
	if tp == nil {
		return Decision{}, false
	}
	for _, c := range mattering(it) {
		if dec, ok := tp.live[caseID(CaseSharedFailure, it.Repo, c)]; ok {
			if dec.Kind == DecideLinkFix && dec.FixPR == it.Num {
				continue // the fix itself isn't held for itself
			}
			return dec, true
		}
	}
	return Decision{}, false
}

// stageReason is what a decided PR shows.
func (dec Decision) stageReason() string {
	if dec.Kind == DecideAnswer {
		if len(dec.Replies) == 0 {
			return clip(dec.Summary, 60)
		}
		if dec.Command != "" {
			return answerWords(dec)
		}
		return replyCount(len(dec.Replies), "drafted ")
	}
	if dec.Kind == DecideLinkFix {
		return fmt.Sprintf("fix in #%d", dec.FixPR)
	}
	s := strings.Join(strings.Fields(dec.Summary), " ")
	if len(s) > 40 {
		s = s[:39] + "…"
	}
	return "supervisor: " + s
}

// waitFields carries a waiting run onto the case (FR-005): the case
// waits for the owner, the reason names why, and the code and kind are
// FR-006's alert dedup key. An in-flight retry keeps its wait beneath
// the run — only for FR-007's counter — and shows as running, not
// waiting; a pending proposal always outranks the wait beneath it.
func (c *Case) waitFields(st supState) {
	if st.waiting == nil || st.running || st.pending != nil {
		return
	}
	c.Waiting = true
	c.WaitReason = st.waiting.reason
	c.WaitCode = string(st.waiting.code)
	c.WaitKind = st.waiting.kind
	c.WaitRetryAt = st.waiting.retryAt
	c.Note = st.waiting.reason
}

// epicStallCases lists the epic-stall cases with their live supervisor
// state, in map order. Where gh-hud applied the answer without you —
// the stall case's own decision path — the answer stands on the case as
// its decision, the same promotion the release loop makes (issue #1036).
func (tp *trainPlan) epicStallCases() []Case {
	var out []Case
	for id, sc := range tp.epicstall {
		c := Case{ID: id, Kind: CaseEpicStall, Repo: sc.Repo, Check: sc.check(), CaseFacts: epicStallFacts(sc)}
		if st, ok := tp.supCaseState(&c, id); ok && st.answer != nil {
			dec := st.answer.Decision
			c.Decision = &dec
		}
		out = append(out, c)
	}
	return out
}

// openCases lists the plan's cases, in a stable order, with their live
// decisions.
func (tp *trainPlan) openCases() []Case {
	if tp == nil {
		return nil
	}
	bases := baseOIDs(tp)
	var out []Case
	for repo, groups := range tp.shared {
		for check, g := range groups {
			c := Case{ID: caseID(CaseSharedFailure, repo, check), Kind: CaseSharedFailure, Repo: repo, Check: check,
				CaseFacts: sharedFacts(g, bases[repo])}
			if dec, ok := tp.live[c.ID]; ok {
				c.Decision = &dec
			}
			tp.supCaseState(&c, c.ID)
			out = append(out, c)
		}
	}
	for id, r := range tp.review {
		c := Case{ID: id, Kind: CaseReviewReply, Repo: r.Repo, PR: r.Num, CaseFacts: CaseFacts{PRs: []int{r.Num}, Stamp: r.Stamp}}
		tp.supCaseState(&c, id)
		out = append(out, c)
	}
	for id, rc := range tp.release {
		c := Case{ID: id, Kind: CaseReleaseDue, Repo: rc.Repo, Check: rc.Latest, CaseFacts: releaseCaseFacts(rc)}
		if st, ok := tp.supCaseState(&c, id); ok && st.answer != nil {
			dec := st.answer.Decision
			c.Decision = &dec
		}
		out = append(out, c)
	}
	out = append(out, tp.epicStallCases()...)
	for id, f := range tp.fullsend {
		c := Case{ID: id, Kind: CaseFullsend, Repo: f.Repo, Check: f.Label, PR: f.Num, CaseFacts: CaseFacts{PRs: []int{f.Num}, Stamp: f.Stamp}}
		tp.supCaseState(&c, id)
		out = append(out, c)
	}
	tp.noteSettled(out)
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// supCaseState carries a case's live supervisor state onto it — a run
// in flight, the pending proposal, and the wait's fields (FR-005) —
// and returns the state for callers that need more of it.
func (tp *trainPlan) supCaseState(c *Case, id string) (supState, bool) {
	st, ok := tp.sup[id]
	if !ok {
		return supState{}, false
	}
	c.Supervising, c.Proposal = st.running, st.pending
	c.CouncilVerdict = st.councilVerdict()
	c.waitFields(st)
	return st, true
}

// noteSettled carries each case's settled outcome onto it as its note,
// when nothing live outranks the note.
func (tp *trainPlan) noteSettled(out []Case) {
	for i := range out {
		c := &out[i]
		if c.Decision != nil || c.Proposal != nil || c.Supervising || c.Waiting {
			continue
		}
		if st := tp.sup[c.ID]; st.settled != nil {
			c.Note = st.settled.outcome()
		}
	}
}

// Cases returns the open cases from the latest refresh.
func (d *Dispatcher) Cases() []Case {
	return d.trainSnapshot().openCases()
}

// ---------------------------------------------------------------------------
// the inbox and the files

// supervise reads the decision inbox, keeps the decisions that fit their
// cases and refuses the rest, and writes cases.json. Owner only; call it
// with a fresh train. It reports whether any decision was accepted, so the
// caller can rebuild the train.
func (d *Dispatcher) supervise(items []model.Item) ([]string, bool) {
	tp := d.trainSnapshot()
	if tp == nil {
		return nil, false
	}
	dir := filepath.Join(d.o().StateDir, inboxDir)
	entries, _ := os.ReadDir(dir)
	open := openPRs(items)
	bases := baseOIDs(tp)
	var msgs []string
	accepted := false
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var dec Decision
		if err = json.Unmarshal(data, &dec); err == nil {
			err = tp.checkDecision(&dec, open)
		}
		if err != nil {
			refusal, _ := json.MarshalIndent(map[string]string{"decision": string(data), "error": err.Error()}, "", "  ")
			_ = os.WriteFile(strings.TrimSuffix(path, ".json")+".refused", refusal, 0o600)
			_ = os.Remove(path)
			msgs = append(msgs, fmt.Sprintf("supervisor decision %s refused: %v", name, err))
			continue
		}
		_, rest, _ := strings.Cut(dec.Case, "|")
		repo, check, _ := strings.Cut(rest, "|")
		dec.Facts = sharedFacts(tp.shared[repo][check], bases[repo])
		dec.Decided = time.Now()
		d.mu.Lock()
		d.decisions = slices.DeleteFunc(d.decisions, func(o Decision) bool { return o.Case == dec.Case })
		d.decisions = append(d.decisions, dec)
		d.saveDecisionsLocked()
		// The settlement's durable record (FR-007): an accepted inbox
		// decision is gh-hud applying what its rule — checkDecision —
		// vetted, with no owner verdict framing it, so the entry
		// settles by rule and records the decision as applied (FR-004);
		// the author the file names rides in Applied.By. checkDecision
		// admits only shared_failure cases, so the kind is fixed. The
		// capture runs only on acceptance — a refused file settles
		// nothing above, and nothing before this moment does either, so
		// a supervisor retrying its answer can't mint history. The mutex
		// is held as saveDecisionsLocked holds it, so the locked capture
		// is the one to call; a failed append is a message, not an undo:
		// the decision is in force whether or not its record landed.
		if rerr := d.recordDecisionLocked(DecisionSettlement{
			Case:       Case{ID: dec.Case, Kind: CaseSharedFailure, Repo: repo, Check: check, CaseFacts: dec.Facts},
			SettledBy:  SettledByRule,
			Settlement: SettlementApplied,
			Applied:    &dec,
		}); rerr != nil {
			msgs = append(msgs, fmt.Sprintf("supervisor: the %s decision for %s/%s didn't reach the decision log: %v", dec.Kind, repo, check, rerr))
		}
		d.mu.Unlock()
		_ = os.Remove(path)
		accepted = true
		msgs = append(msgs, fmt.Sprintf("supervisor: %s %s/%s → %s", dec.Kind, repo, check, dec.stageReason()))
	}
	d.pruneDecisions(tp, open)
	d.writeCases()
	return msgs, accepted
}

// pruneDecisions drops decisions whose case has closed, so decisions.json
// only holds what's still in force or waiting on changed facts.
func (d *Dispatcher) pruneDecisions(tp *trainPlan, open map[string]model.Item) {
	d.mu.Lock()
	defer d.mu.Unlock()
	n := len(d.decisions)
	d.decisions = slices.DeleteFunc(d.decisions, func(dec Decision) bool {
		return tp.checkDecision(&dec, open) != nil
	})
	if len(d.decisions) != n {
		d.saveDecisionsLocked()
	}
}

// writeCases writes the open cases for a supervisor to read, when they
// changed.
func (d *Dispatcher) writeCases() {
	data, err := json.MarshalIndent(d.Cases(), "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, casesName)
	if old, err := os.ReadFile(path); err == nil && string(old) == string(data) {
		return
	}
	writeAtomic(path, data)
}

func (d *Dispatcher) loadDecisionsLocked() {
	path := filepath.Join(d.o().StateDir, decisionsName)
	if st, err := os.Stat(path); err == nil {
		d.decisionsMod = st.ModTime()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var decs []Decision
	if json.Unmarshal(data, &decs) == nil {
		d.decisions = decs
	}
}

func (d *Dispatcher) saveDecisionsLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	data, err := json.MarshalIndent(d.decisions, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, decisionsName)
	if writeAtomic(path, data) {
		if st, err := os.Stat(path); err == nil {
			d.decisionsMod = st.ModTime()
		}
	}
}

// writeAtomic writes a file through a temp file and a rename, and
// reports whether it landed.
func writeAtomic(path string, data []byte) bool {
	return atomicfile.Write(path, data) == nil
}

// superviseAndRebuild runs supervise and, when it accepted a decision,
// rebuilds the train so the decision applies on this pass. Then it starts
// supervisor runs on the cases still undecided.
func (d *Dispatcher) superviseAndRebuild(items []model.Item) []string {
	msgs, accepted := d.supervise(items)
	if accepted {
		d.updateTrain(items)
		d.writeCases()
	}
	msgs = append(msgs, d.superviseRuns()...)
	return append(msgs, d.epicPass()...)
}

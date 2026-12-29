package dispatch

// The stall case: a finished epic whose outcome has waited longer than
// [epics] outcome_stall (issue #1036).
//
// A finished epic that tracks a release or a rollout stays open while it
// waits, and an open epic in a repo holds that repo's release_due case,
// so the wait needs its own voice. Once the wait has run past
// outcome_stall, gh-hud opens an epic_stall case and answers it itself —
// an applied proposal, like a release case's answer, never the
// supervisor's — saying what the wait is and, when it waits on a
// release, carrying the Cut Release action for you. Cutting the release
// stays with the owner: the hub refuses the action, a client opens the
// release sheet.
//
// The case ends when the wait does — the train rebuild drops it — and a
// wait that moves on (the release is out, the rollout is next) changes
// the case's facts, which drops the old proposal and files a fresh one.

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/releases"
)

// CaseEpicStall is a finished epic whose outcome has waited longer than
// [epics] outcome_stall: the wait needs you.
const CaseEpicStall CaseKind = "epic_stall"

// stallProposer is a stall case's Decision.By.
const stallProposer = "gh-hud"

// RolloutSource is where the rolled-out leg of an epic's outcome comes
// from: the hub's toolkit coordinator. Nil (the toolkit is off) leaves a
// rolled-out epic waiting on the rollout it names — gh-hud never
// mistakes unknown for done.
type RolloutSource interface {
	// RolloutDone reports whether repo's release tag was rolled out, and
	// where that rollout stands when it hasn't ("" when there is none):
	// a stage, or why there is no rollout to speak of.
	RolloutDone(repo, tag string) (done bool, state string)
}

// SetRollouts sets where the rolled-out leg of an epic's outcome comes
// from; nil turns it off. A rolled-out epic waiting before this shows
// from the next status check.
func (d *Dispatcher) SetRollouts(src RolloutSource) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.rollSrc = src
}

// epicStallCase is a stalled outcome wait as its case holds it.
type epicStallCase struct {
	Ref     string // owner/repo#N, the epic
	Repo    string
	Num     int       // the epic issue's number
	WaitsOn string    // what the epic waits on (Epic.WaitsOn)
	Kind    string    // "release" or "rollout" (outcomeWait's kind)
	Next    string    // the tag the repo's commits call for; "" for none
	Since   time.Time // when the wait was first seen (Epic.WaitingSince)
}

// check is the case's Check: which epic, short.
func (sc epicStallCase) check() string {
	return "epic #" + strconv.Itoa(sc.Num)
}

// stamp is the facts a stall case holds: the wait, its start and the tag
// it names. Stable while the wait is unchanged — no churn from a
// ticking clock — and changed by any move in the wait, which drops the
// old proposal and files a fresh one.
func (sc epicStallCase) stamp() string {
	return strings.Join([]string{sc.WaitsOn, sc.Since.UTC().Format(time.RFC3339), sc.Next}, "|")
}

// epicStallCasesLocked are the finished epics whose outcome has waited
// past [epics] outcome_stall, by case id. prev holds the cases the last
// pass built: while the releases watcher hasn't finished its first read
// — the hub just started — a case whose wait hasn't moved stands as the
// last read built it, so the startup window drops no answer and files
// no fresh one (issue #1036). Caller holds d.mu.
func (d *Dispatcher) epicStallCasesLocked(now time.Time, prev map[string]epicStallCase) map[string]epicStallCase {
	stall := d.o().Epics.OutcomeStallEvery()
	if stall <= 0 {
		return nil
	}
	read := d.releaseSourceReadLocked()
	out := map[string]epicStallCase{}
	for _, e := range d.epics {
		if e.State == epic.StateClosed || e.WaitsOn == "" || e.WaitingSince == nil {
			continue
		}
		if now.Sub(*e.WaitingSince) < stall {
			continue
		}
		if e.Plan == nil {
			// No plan: no outcome to judge, so no case either — the
			// wait keeps whatever it says until a plan returns and the
			// status pass settles it. Never judged on the unknown
			// (FR-003).
			continue
		}
		repo, num, _ := epic.ParseRef(e.Ref)
		id := caseID(CaseEpicStall, repo, "epic #"+strconv.Itoa(num))
		if old, ok := prev[id]; ok && !read &&
			old.WaitsOn == e.WaitsOn && old.Since.Equal(*e.WaitingSince) {
			out[id] = old
			continue
		}
		_, kind, rel, watched := d.outcomeWait(e)
		var next string
		if kind == "release" && watched && rel.Err == "" {
			// The Cut Release action names the tag the repo's commits
			// call for now — the same call a release_due case makes,
			// read from the one fetch outcomeWait already made. Only
			// with the latest read: on a failed read Latest is empty
			// and NextTagFor would answer v0.1.0, colliding with the
			// real latest behind the error, so that case escalates
			// with no action. A never-released repo has no Err, and
			// v0.1.0 is its correct first tag.
			next = releases.NextTagFor(rel.Latest, rel.Pending)
		}
		out[id] = epicStallCase{
			Ref: e.Ref, Repo: repo, Num: num, WaitsOn: e.WaitsOn, Kind: kind, Next: next, Since: *e.WaitingSince,
		}
	}
	return out
}

// epicStallFacts are a stall case's facts: its wait's stamp.
func epicStallFacts(sc epicStallCase) CaseFacts {
	return CaseFacts{Stamp: sc.stamp()}
}

// fileEpicStallProposalsLocked files gh-hud's own answer on each open
// epic_stall case that has no proposal for its facts: what the wait is,
// since when, and — when it waits on a release the commits name a tag
// for — the Cut Release action, which a client opens and the hub never
// runs. Applied from the start, like a release case's answer: an
// escalation to you, not a judgment for you to approve. Caller holds
// d.mu.
func (d *Dispatcher) fileEpicStallProposalsLocked(cases []Case, now time.Time) []string {
	var notes []string
	for _, c := range cases {
		if c.Kind != CaseEpicStall {
			continue
		}
		if slices.ContainsFunc(d.proposals, func(p Proposal) bool { return p.Decision.Case == c.ID }) {
			continue
		}
		sc := d.train.epicstall[c.ID]
		dec := Decision{
			Case: c.ID, Kind: DecideEscalate, By: stallProposer, Facts: c.CaseFacts,
			Summary: stallSummary(sc, now),
		}
		if sc.Kind == "release" && sc.Next != "" {
			dec.Actions = []CaseAction{{Kind: CaseActionRelease, Label: "Cut Release " + sc.Next + "…", Repo: sc.Repo, Tag: sc.Next}}
		}
		dec.Decided = now
		d.proposals = append(d.proposals, Proposal{ID: proposalID(c, now), Created: now, Status: ProposalApplied, Decision: dec})
		notes = append(notes, fmt.Sprintf("epic %s stalled: %s", sc.Ref, dec.Summary))
	}
	return notes
}

// stallSummary is the stall answer's line: what the wait is and how long
// it has run, in whole days — a clock the owner reads, not one the case
// chases (the stamp keeps the case stable). The wait renders as data
// (FR-004), the same escape the progress comment uses: markdown-active
// characters in it read as text, never as formatting.
func stallSummary(sc epicStallCase, now time.Time) string {
	w := waitMarkdown(sc.WaitsOn)
	if days := int(now.Sub(sc.Since).Hours() / 24); days > 0 {
		return fmt.Sprintf("finished pieces have waited %dd on %s", days, w)
	}
	return "finished pieces have waited less than a day on " + w
}

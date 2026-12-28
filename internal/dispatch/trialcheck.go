package dispatch

// The ripwire trial's checks on the work (jflowers/gh-hud#626).
//
// The trial adopts ripwire only if it cuts tokens with ok and findings
// rates no worse. Exit code and leftovers can't tell the arms apart, so a
// trial run records what its work came to:
//
//   - A review run: the verdict of the review it posted and its inline
//     comments, the findings. It comes from the query that decides whether
//     the run posted anything (reviewposted.go), at no extra cost.
//   - A feedback or issue run: whether the PR it worked on was merged or
//     closed, or is still open trialSettleMax after the run, and how many
//     more feedback rounds the PR took. That's known only later, so an
//     hourly pass settles it with the batched facts query epics use.

import (
	"context"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
)

const (
	// trialSettleEvery is how often the landing pass asks GitHub.
	trialSettleEvery = time.Hour
	// trialSettleMax is how long after a run its work may stay open before
	// it settles as open (or unknown, when GitHub never answered).
	trialSettleMax = 14 * 24 * time.Hour
)

// What a feedback or issue run's work came to (TrialCheck.Landed).
const (
	landedMerged  = "merged"
	landedClosed  = "closed"
	landedOpen    = "open"
	landedUnknown = "unknown"
)

// TrialCheck is the ripwire trial's check on a run's work.
type TrialCheck struct {
	// Verdict is the review a review run posted: APPROVED,
	// CHANGES_REQUESTED, COMMENTED, or COMMENT for a plain PR comment.
	Verdict string `json:"verdict,omitempty"`
	// Findings is that review's inline comments; nil for a plain comment.
	Findings *int `json:"findings,omitempty"`
	// PR is the pull request a feedback or issue run's work is on; 0 when
	// none is known.
	PR int `json:"pr,omitempty"`
	// Landed is what became of it: merged, closed, open (still open
	// trialSettleMax after the run) or unknown; "" until settled.
	Landed string `json:"landed,omitempty"`
	// Rounds is the feedback runs on PR that started after this run, as
	// of SettledAt.
	Rounds int `json:"rounds,omitempty"`
	// SettledAt is when Landed was decided.
	SettledAt *time.Time `json:"settled_at,omitempty"`
}

// applyTrialReview records what a trial review run posted.
func applyTrialReview(rec *Record, o outcome) {
	if rec.Arm == "" || o.posted == nil {
		return
	}
	rec.Trial = &TrialCheck{Verdict: o.posted.Verdict, Findings: o.posted.Findings}
}

// trialPending reports whether r is a trial feedback or issue run whose
// work isn't settled yet.
func trialPending(r Record) bool {
	if r.Arm == "" || r.Cancelled || r.Moot != "" || !finished(r) {
		return false
	}
	if b := TaskBase(r.Task); b != TaskFeedback && b != TaskIssue {
		return false
	}
	return r.Trial == nil || r.Trial.SettledAt == nil
}

// SettleTrial settles the trial's feedback and issue runs whose work has
// landed (see the file comment), at most every trialSettleEvery.
func (d *Dispatcher) SettleTrial(ctx context.Context) {
	d.settleTrialAt(ctx, time.Now().UTC())
}

func (d *Dispatcher) settleTrialAt(ctx context.Context, now time.Time) {
	if !d.owns() {
		return
	}
	d.mu.Lock()
	if d.settling || now.Sub(d.settledAt) < trialSettleEvery {
		d.mu.Unlock()
		return
	}
	var refs []string
	seen := map[string]bool{}
	for _, r := range d.records {
		if trialPending(r) && !seen[r.Ref] {
			seen[r.Ref] = true
			refs = append(refs, r.Ref)
		}
	}
	if len(refs) == 0 {
		d.settledAt = now
		d.mu.Unlock()
		return
	}
	d.settling = true
	d.mu.Unlock()

	facts := d.fetchFacts(ctx, refs)

	d.mu.Lock()
	defer d.mu.Unlock()
	d.settling = false
	d.settledAt = now
	changed := false
	for i := range d.records {
		if !trialPending(d.records[i]) {
			continue
		}
		f, ok := facts[d.records[i].Ref]
		if settleTrial(&d.records[i], f, ok, d.records, now) {
			changed = true
		}
	}
	if changed {
		_ = d.saveStateLocked()
	}
}

// settleTrial updates rec's check from f, GitHub's fact on its ref (ok
// false when GitHub didn't answer for it), and reports whether it changed.
// recs are every record, for the rounds.
func settleTrial(rec *Record, f epic.Fact, ok bool, recs []Record, now time.Time) bool {
	t := TrialCheck{}
	if rec.Trial != nil {
		t = *rec.Trial
	}
	if rec.PR > 0 {
		t.PR = rec.PR
	}
	if ok {
		switch TaskBase(rec.Task) {
		case TaskFeedback:
			if f.Kind != "PullRequest" {
				break
			}
			t.PR = rec.Num
			switch {
			case f.Merged:
				t.Landed = landedMerged
			case f.State == "CLOSED":
				t.Landed = landedClosed
			}
		case TaskIssue:
			if f.Kind != "Issue" {
				break
			}
			switch {
			case len(f.ClosedBy) > 0:
				t.Landed, t.PR = landedMerged, f.ClosedBy[0]
			case f.State == "CLOSED":
				t.Landed = landedClosed
			case t.PR == 0 && len(f.OpenPRs) > 0:
				t.PR = f.OpenPRs[0]
			}
		}
	}
	if t.Landed == "" && now.Sub(rec.StartedAt) >= trialSettleMax {
		t.Landed = landedOpen
		if !ok {
			t.Landed = landedUnknown
		}
	}
	if t.Landed != "" {
		t.Rounds = laterRounds(recs, *rec, t.PR)
		t.SettledAt = &now
	}
	if rec.Trial != nil && *rec.Trial == t {
		return false
	}
	if rec.Trial == nil && t == (TrialCheck{}) {
		return false
	}
	rec.Trial = &t
	return true
}

// laterRounds counts the feedback runs on r's repo's PR pr that started
// after r and took part (not cancelled or moot).
func laterRounds(recs []Record, r Record, pr int) int {
	if pr <= 0 {
		return 0
	}
	ref := epic.Ref(r.Repo, pr)
	n := 0
	for _, x := range recs {
		if TaskBase(x.Task) == TaskFeedback && x.Ref == ref && x.StartedAt.After(r.StartedAt) && !x.Cancelled && x.Moot == "" {
			n++
		}
	}
	return n
}

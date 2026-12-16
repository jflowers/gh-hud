package dispatch

// Recovering PRs that fell between the pipeline's stages: the stall sweep.
//
// Most of a PR's stage is worked out fresh from GitHub on every pass, so
// it moves when GitHub does. A few stops rest on something gh-hud
// recorded and never reads again, and hold until the PR's head moves:
//
//   - the gate's uf review ended without a verdict gh-hud could read
//     (it failed, left no result, or posted nothing);
//   - a /fs-fix (the gate's, or one posted for a conflict or a red check)
//     left the PR's head where it was past fullsendFixWait;
//   - a step's run on a PR failed, or ended with an outcome gh-hud
//     couldn't read, and nothing about the PR changed since.
//
// When nothing pushes, such a PR sits at "needs you" for good, even once
// the world has moved on. The sweep looks at each one that has sat there
// for stallAge, with no run live on it. It reads GitHub again first: if my
// review of the head already stands as an approval, the gate is passed
// (that's what the review would have said). Otherwise it retries the step
// once: the review runs again, the /fs-fix posts again, the run starts
// again. Once per PR head (per PR state, for a run) and stall: a second
// stop is yours, and the stage says it was retried.
//
// A /fs-fix whose fix run gh-hud found (fullsend_fixrun.go) doesn't wait
// stallAge: a failed run is retried on the next sweep, and one that
// finished without a push, or a post that started none, is a decision.
//
// The sweep never touches a stop that is a decision: a supervisor case
// (pending, escalated, or one you rejected), a round cap, fullsend's spent
// fix runs, a human gate, a run that handed you a question, or one that
// left work in its checkout. Each retry is a notice, and the post or run
// it starts is in History by auto, like any other.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jflowers/gh-hud/internal/model"
)

const (
	recoveriesName = "recoveries.json"
	recoveriesCap  = 500
	// stallAge is how long a PR sits at a recorded stop before the sweep
	// retries it: long enough not to race fullsend's own rounds or a
	// person who's looking at it.
	stallAge = 6 * time.Hour
	// stallSweepEvery is how often the sweep looks.
	stallSweepEvery = 15 * time.Minute
)

// stallKind is which recorded stop a PR sits at.
type stallKind string

const (
	stallGate    stallKind = "gate"     // the gate's review run left no verdict
	stallGateFix stallKind = "gate-fix" // the gate's /fs-fix left the head where it was
	stallFix     stallKind = "fs-fix"   // a rule's /fs-fix left the head where it was
	stallRun     stallKind = "run"      // a step's run failed or ended unclear
)

// stall is a PR stopped at one of them.
type stall struct {
	Kind  stallKind
	Task  Task
	Key   string    // the PR head; for a run, the state it ran from (fingerprint)
	Since time.Time // when the PR stopped there
	Due   time.Time // when the sweep may retry it; zero: stallAge after Since
	Why   string    // the stage's reason
}

// due is when the sweep may retry the stall.
func (s stall) due() time.Time {
	if !s.Due.IsZero() {
		return s.Due
	}
	return s.Since.Add(stallAge)
}

// recovery is one retry the sweep made.
type recovery struct {
	Ref   string    `json:"ref"`
	Kind  stallKind `json:"kind"`
	Task  Task      `json:"task"`
	Key   string    `json:"key"`
	Since time.Time `json:"since"`
	At    time.Time `json:"at"`
	Why   string    `json:"why"`
	How   string    `json:"how,omitempty"`
	Err   string    `json:"err,omitempty"`
}

func (r recovery) matches(ref string, s stall) bool {
	return r.Ref == ref && r.Kind == s.Kind && r.Task == s.Task && r.Key == s.Key
}

// stallOf reports whether a PR's stop (st, its stage) is one the sweep
// may retry, and which.
func (d *Dispatcher) stallOf(it model.Item, st Stage, runs []Run) (stall, bool) {
	if st.Kind != StageNeedsYou || it.Kind != model.KindPR || it.HeadOID == "" || st.Task == "" {
		return stall{}, false
	}
	ref, head := it.Ref(), it.HeadOID
	if d.fullsendOwnsPR(it) {
		if _, ok := d.fullsendCaseStage(it); ok {
			return stall{}, false // the supervisor's or yours
		}
		if d.fixSpent(ref, head) != "" {
			return stall{}, false // fullsend refuses any more fixes
		}
		switch st.Task {
		case TaskReview:
			var last *gateReview
			gs := d.gateReviewsOn(ref)
			for i := range gs {
				if gs[i].Head == head {
					last = &gs[i]
				}
			}
			switch {
			case last == nil || last.Read == nil:
			case last.Err != "":
				return stall{Kind: stallGate, Task: TaskReview, Key: head, Since: *last.Read, Why: st.Reason}, true
			case last.Fix != nil:
				if gateRoundsSpent(gs) >= gateRounds {
					return stall{}, false // past the gate's rounds: a proposal, not a retry
				}
				if from, retry, ok := d.fixRunStall(ref, *last.Fix); ok {
					if !retry {
						return stall{}, false
					}
					return stall{Kind: stallGateFix, Task: TaskReview, Key: head, Since: from, Due: from, Why: st.Reason}, true
				}
				return stall{Kind: stallGateFix, Task: TaskReview, Key: head, Since: last.Fix.Add(fullsendFixWait), Why: st.Reason}, true
			}
		case TaskRebase, TaskCI:
			posts := d.fixPostsOn(ref)
			for i := len(posts) - 1; i >= 0; i-- {
				if p := posts[i]; p.Head == head && p.Task == st.Task {
					if len(posts) >= fullsendFixRounds {
						return stall{}, false
					}
					if from, retry, ok := d.fixRunStall(ref, p.At); ok {
						if !retry {
							return stall{}, false
						}
						return stall{Kind: stallFix, Task: st.Task, Key: head, Since: from, Due: from, Why: st.Reason}, true
					}
					return stall{Kind: stallFix, Task: st.Task, Key: head, Since: p.At.Add(fullsendFixWait), Why: st.Reason}, true
				}
			}
		}
		return stall{}, false
	}
	if st.Reason != reasonRunFailed && st.Reason != reasonRunUnclear {
		return stall{}, false
	}
	for _, r := range runs {
		if r.Ref != ref || r.Task != st.Task {
			continue
		}
		if r.FinishedAt == nil || r.HumanNeeded || r.Moot != "" || r.Fingerprint != fingerprint(st.Task, it) {
			return stall{}, false
		}
		return stall{Kind: stallRun, Task: st.Task, Key: r.Fingerprint, Since: *r.FinishedAt, Why: st.Reason}, true
	}
	return stall{}, false
}

// recoveredOn is the sweep's retry of the stall, if it made one.
func (d *Dispatcher) recoveredOn(ref string, s stall) (recovery, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.loadRecoveriesLocked()
	for i := len(d.recoveries) - 1; i >= 0; i-- {
		if d.recoveries[i].matches(ref, s) {
			return d.recoveries[i], true
		}
	}
	return recovery{}, false
}

// stallNote adds to a recoverable stop's reason when the sweep will retry
// it, or that it did.
func (d *Dispatcher) stallNote(it model.Item, st Stage, runs []Run) Stage {
	s, ok := d.stallOf(it, st, runs)
	if !ok {
		return st
	}
	if r, ok := d.recoveredOn(it.Ref(), s); ok {
		did := r.How
		if r.Err != "" {
			did = "it failed: " + r.Err
		}
		st.Reason += fmt.Sprintf("; auto retried it once at %s (%s)", r.At.Local().Format("Jan 2 15:04"), clip(did, 120))
		return st
	}
	st.Reason += fmt.Sprintf("; auto retries it once at %s", s.due().Local().Format("Jan 2 15:04"))
	return st
}

// errStallLater: the stall's step can't be retried yet (fullsend is
// working on the PR); the sweep looks again later.
var errStallLater = errors.New("not yet")

// sweepStalls retries the PRs that have sat at a recorded stop for
// stallAge, once each, at most every stallSweepEvery. It returns its
// notices and the PRs it tried, which the rest of the pass leaves
// alone. Owner only, from
// AutoDispatch.
func (d *Dispatcher) sweepStalls(ctx context.Context, rows []PlanRow, runs []Run, now time.Time) ([]string, map[string]bool) {
	d.mu.Lock()
	due := now.Sub(d.stallSwept) >= stallSweepEvery
	if due {
		d.stallSwept = now
	}
	d.mu.Unlock()
	if !due {
		return nil, nil
	}
	var msgs []string
	acted := map[string]bool{}
	for _, row := range rows {
		if ctx.Err() != nil {
			break
		}
		it := row.Item
		ref := it.Ref()
		if row.Queued > 0 || row.Epic != "" || ref == "" || acted[ref] || d.reserved(ref) {
			continue
		}
		if row.Stage.Kind != StageNeedsYou {
			continue
		}
		s, ok := d.stallOf(it, d.stage(it, runs), runs) // the stop without its note
		if !ok || now.Before(s.due()) {
			continue
		}
		if _, done := d.recoveredOn(ref, s); done {
			continue
		}
		how, err := d.recoverStall(ctx, it, s)
		if errors.Is(err, errStallLater) {
			continue
		}
		r := recovery{Ref: ref, Kind: s.Kind, Task: s.Task, Key: s.Key, Since: s.Since, At: now, Why: s.Why, How: how}
		stopped := now.Sub(s.Since).Round(time.Minute)
		if stopped >= time.Hour {
			stopped = stopped.Round(time.Hour)
		}
		acted[ref] = true
		if err != nil {
			r.Err = clip(err.Error(), 300)
			msgs = append(msgs, fmt.Sprintf("auto couldn't recover %s at %s, stopped %s ago (%s): %s", ref, s.Task, stopped, s.Why, r.Err))
		} else {
			msgs = append(msgs, fmt.Sprintf("auto recovered %s at %s, stopped %s ago (%s): %s", ref, s.Task, stopped, s.Why, how))
		}
		d.mu.Lock()
		d.loadRecoveriesLocked()
		d.recoveries = append(d.recoveries, r)
		d.saveRecoveriesLocked()
		d.mu.Unlock()
	}
	return msgs, acted
}

// recoverStall does the stall's retry, after reading GitHub again: what it
// did, in a few words.
func (d *Dispatcher) recoverStall(ctx context.Context, it model.Item, s stall) (string, error) {
	if s.Kind != stallRun {
		if why, live := fixLoopLive(it); live {
			return "", fmt.Errorf("%w: fullsend: %s", errStallLater, why)
		}
	}
	switch s.Kind {
	case stallGate:
		if p, err := d.readPosted(ctx, it.Repo, it.Num); err == nil {
			if n := p.standing(it.HeadOID); n != nil && n.State == "APPROVED" {
				d.gateStands(it, n.URL)
				return fmt.Sprintf("your approval stands on %s (%s): the gate is passed", short(it.HeadOID), n.URL), nil
			}
		}
		if !hasLabel(it, labelReadyMerge) && !d.manualSettled(it) {
			return "", errors.New("fullsend no longer says ready-for-merge, and its review isn't settled")
		}
		rec, err := d.startGateReview(ctx, it)
		if err != nil {
			return "", err
		}
		return "ran uf review again → " + recordTarget(rec), nil
	case stallGateFix:
		if _, err := d.postGateFix(ctx, it); err != nil {
			return "", err
		}
		return "posted uf review's /fs-fix again", nil
	case stallFix:
		if _, err := d.postFixNow(ctx, s.Task, it); err != nil {
			return "", err
		}
		return "posted /fs-fix again", nil
	case stallRun:
		rec, err := d.Dispatch(ctx, s.Task, it, true)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("started %s again → %s", s.Task, recordTarget(rec)), nil
	}
	return "", fmt.Errorf("unknown stall %q", s.Kind)
}

// gateStands settles the head's gate review that left no verdict with the
// approval of mine that stands on the head.
func (d *Dispatcher) gateStands(it model.Item, url string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := len(d.gate) - 1; i >= 0; i-- {
		g := &d.gate[i]
		if g.Ref != it.Ref() || g.Head != it.HeadOID {
			continue
		}
		g.Err = ""
		g.Result = &reviewResult{Verdict: "APPROVE", Event: "APPROVE", ReviewURL: url, HeadSHA: it.HeadOID, Mode: "standing"}
		break
	}
	d.saveGateLocked()
}

// saveRecoveriesLocked writes the sweep's retries, owner only. mu held.
func (d *Dispatcher) saveRecoveriesLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	if n := len(d.recoveries); n > recoveriesCap {
		d.recoveries = slices.Clone(d.recoveries[n-recoveriesCap:])
	}
	data, err := json.MarshalIndent(d.recoveries, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, recoveriesName)
	if writeAtomic(path, data) {
		if st, err := os.Stat(path); err == nil {
			d.recoveriesMod = st.ModTime()
		}
	}
}

// loadRecoveriesLocked reads them when the file changed. mu held.
func (d *Dispatcher) loadRecoveriesLocked() {
	path := filepath.Join(d.o().StateDir, recoveriesName)
	st, err := os.Stat(path)
	if err != nil || st.ModTime().Equal(d.recoveriesMod) {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var rs []recovery
	if json.Unmarshal(data, &rs) == nil {
		d.recoveries, d.recoveriesMod = rs, st.ModTime()
	}
}

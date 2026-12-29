package epic

import (
	"strings"
	"testing"
	"time"
)

// The outcome a planner's answer states lands on the plan, defaulted and
// validated (issue #1036).
func TestBuildPlanOutcome(t *testing.T) {
	for name, tc := range map[string]struct {
		ans  string
		want Outcome
	}{
		"absent":    {`{"nodes":[{"ref":"unbound-force/dewey#146"}]}`, OutcomeMerged},
		"merged":    {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":"merged"}`, OutcomeMerged},
		"released":  {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":"released"}`, OutcomeReleased},
		"rolled":    {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":"rolled-out"}`, OutcomeRolledOut},
		"padded":    {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":" released "}`, OutcomeReleased},
		"empty str": {`{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":""}`, OutcomeMerged},
	} {
		p, err := BuildPlan(epicRef, answer(t, tc.ans), mentioned(), facts)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p.Outcome != tc.want {
			t.Errorf("%s: outcome = %q, want %q", name, p.Outcome, tc.want)
		}
	}
	_, err := BuildPlan(epicRef, answer(t, `{"nodes":[{"ref":"unbound-force/dewey#146"}],"outcome":"shipped"}`), mentioned(), facts)
	if err == nil || err.Error() != "the outcome isn't one of merged, released, or rolled-out" {
		t.Errorf("bad outcome err = %v, want the refusal", err)
	} else if strings.Contains(err.Error(), "shipped") {
		t.Error("the refusal echoes the refused value")
	}
}

// An oversized outcome is refused before anything echoes it back: a
// planner's answer is data, not something to quote at length (issue
// #1036 review).
func TestBuildPlanOutcomeTooLong(t *testing.T) {
	payload := strings.Repeat("x", 65)
	_, err := BuildPlan(epicRef, onePieceAnswer(t, `"outcome":"`+payload+`"`), mentioned(), facts)
	if err == nil || !strings.Contains(err.Error(), "the outcome is over 64 characters") {
		t.Fatalf("err = %v, want the length refusal", err)
	}
	if strings.Contains(err.Error(), payload) {
		t.Error("the refusal echoes the payload")
	}
}

// The epic keeps its own wait state (issue #1036): PiecesDone is
// stamped once and never moved, a wait is stamped once per episode —
// a wait whose reason changes keeps its clock; only one that clears
// and returns starts a new one — and the finish is drafted only when
// nothing is left to wait on, once.
func TestNoteOutcomeWait(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	e := &Epic{Ref: "unbound-force/dewey#145",
		Plan: &Plan{ID: "p", Nodes: []Node{{Ref: "unbound-force/dewey#146", State: NodeDone}}}}

	// A wait starts the clock and is new exactly once.
	e.StampPiecesDone(now)
	if newWait, _ := e.NoteOutcomeWait("a release of unbound-force/dewey", now); !newWait {
		t.Error("the first wait must be new")
	}
	if e.PiecesDone == nil || e.WaitsOn == "" || e.WaitingSince == nil || e.Complete != nil {
		t.Fatalf("wait state = piecesDone %v waitsOn %q waitingSince %v complete %v",
			e.PiecesDone, e.WaitsOn, e.WaitingSince, e.Complete)
	}
	since := *e.WaitingSince

	// A wait that moves keeps its clock: no new episode until it clears.
	if newWait, _ := e.NoteOutcomeWait("the rollout of v1.2.3 (its rollout is pin)", now.Add(time.Hour)); newWait {
		t.Error("a moved wait must not be new")
	}
	if !e.WaitingSince.Equal(since) {
		t.Errorf("a moved wait re-stamped the clock: %v, want %v", *e.WaitingSince, since)
	}

	// The wait ends: the finish is drafted, once.
	later := now.Add(48 * time.Hour)
	if _, justFinished := e.NoteOutcomeWait("", later); !justFinished {
		t.Error("the finish must be new")
	}
	if e.Complete == nil || e.WaitsOn != "" || e.WaitingSince != nil || !strings.Contains(e.Summary, "Epic finished") {
		t.Fatalf("finish state = complete %v waitsOn %q waitingSince %v summary\n%s",
			e.Complete, e.WaitsOn, e.WaitingSince, e.Summary)
	}
	if _, justFinished := e.NoteOutcomeWait("", later.Add(time.Minute)); justFinished {
		t.Error("a second finish must not be new")
	}

	// A wait that returns starts a new episode, against the same
	// PiecesDone — stamped once, never moved — and clears the finish.
	back := later.Add(time.Hour)
	if newWait, _ := e.NoteOutcomeWait("a release of unbound-force/dewey", back); !newWait {
		t.Error("a returned wait must be new")
	}
	if !e.WaitingSince.Equal(back) || e.Complete != nil {
		t.Errorf("returned wait = waitingSince %v complete %v, want a fresh clock and no finish",
			*e.WaitingSince, e.Complete)
	}
	if !e.PiecesDone.Equal(now) {
		t.Errorf("PiecesDone moved to %v, want %v", *e.PiecesDone, now)
	}

	// An unfinished epic has no finish and no wait left over.
	e.ResetFinish()
	if e.Complete != nil || e.Summary != "" || e.PiecesDone != nil || e.WaitsOn != "" || e.WaitingSince != nil {
		t.Fatalf("reset left state behind: complete %v summary %q piecesDone %v waitsOn %q waitingSince %v",
			e.Complete, e.Summary, e.PiecesDone, e.WaitsOn, e.WaitingSince)
	}
}

// NoteOutcomeWait's contract, one fresh epic per case and every effect
// asserted by exact value: the returns, the wait state, the
// once-stamped PiecesDone, the finish, and the summary. A wait never
// completes the epic — Complete stays nil across every waiting step —
// and only a wait that cleared and returned starts a new clock
// (issue #1036).
func TestNoteOutcomeWait_ExactEffectsPerCall(t *testing.T) {
	stamp := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	first := stamp.Add(time.Hour)
	again := first.Add(time.Hour)
	moved := again.Add(time.Hour)
	cleared := moved.Add(time.Hour)
	back := cleared.Add(time.Hour)
	const release = "a release of unbound-force/dewey"
	const rollout = "the rollout of v1.2.3"
	at := func(ts time.Time) *time.Time { return &ts }
	// sameTime reports whether got is nil exactly when want is, and
	// holds the same instant when neither is.
	sameTime := func(got, want *time.Time) bool {
		if got == nil || want == nil {
			return got == nil && want == nil
		}
		return got.Equal(*want)
	}
	newEpic := func() *Epic {
		return &Epic{Ref: "unbound-force/dewey#145",
			Plan: &Plan{ID: "p", Nodes: []Node{{Ref: "unbound-force/dewey#146", State: NodeDone}}}}
	}
	// The summary a finish stores: FinishSummary of the same epic,
	// which reads none of the fields the finish itself sets.
	wantFinish := FinishSummary(*newEpic())

	type step struct {
		wait                string
		now                 time.Time
		newWait, justFinish bool
		waitsOn             string
		waitingSince        *time.Time
		complete            *time.Time
		summary             string
	}
	cases := []struct {
		name  string
		steps []step
	}{
		{
			name: "a new wait is new, stamps the clock, and finishes nothing",
			steps: []step{
				{wait: release, now: first, newWait: true, waitsOn: release, waitingSince: at(first)},
			},
		},
		{
			name: "the same wait again is not new and keeps the clock",
			steps: []step{
				{wait: release, now: first, newWait: true, waitsOn: release, waitingSince: at(first)},
				{wait: release, now: again, waitsOn: release, waitingSince: at(first)},
			},
		},
		{
			name: "a moved wait moves WaitsOn but keeps the clock",
			steps: []step{
				{wait: release, now: first, newWait: true, waitsOn: release, waitingSince: at(first)},
				{wait: rollout, now: moved, waitsOn: rollout, waitingSince: at(first)},
			},
		},
		{
			name: "a different wait, once the last cleared, is new again",
			steps: []step{
				{wait: release, now: first, newWait: true, waitsOn: release, waitingSince: at(first)},
				{wait: "", now: cleared, justFinish: true, complete: at(cleared), summary: wantFinish},
				{wait: rollout, now: back, newWait: true, waitsOn: rollout, waitingSince: at(back)},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEpic()
			e.StampPiecesDone(stamp)
			for i, s := range tc.steps {
				newWait, justFinished := e.NoteOutcomeWait(s.wait, s.now)
				if newWait != s.newWait || justFinished != s.justFinish {
					t.Errorf("step %d (%q): returns (%t, %t), want (%t, %t)",
						i, s.wait, newWait, justFinished, s.newWait, s.justFinish)
				}
				if e.WaitsOn != s.waitsOn {
					t.Errorf("step %d (%q): WaitsOn = %q, want %q", i, s.wait, e.WaitsOn, s.waitsOn)
				}
				if !sameTime(e.WaitingSince, s.waitingSince) {
					t.Errorf("step %d (%q): WaitingSince = %v, want %v",
						i, s.wait, e.WaitingSince, s.waitingSince)
				}
				if !sameTime(e.Complete, s.complete) {
					t.Errorf("step %d (%q): Complete = %v, want %v",
						i, s.wait, e.Complete, s.complete)
				}
				if e.PiecesDone == nil || *e.PiecesDone != stamp {
					t.Errorf("step %d (%q): PiecesDone = %v, want the once-stamped %v",
						i, s.wait, e.PiecesDone, stamp)
				}
				if e.Summary != s.summary {
					t.Errorf("step %d (%q): Summary = %q, want %q", i, s.wait, e.Summary, s.summary)
				}
			}
		})
	}
}

// A lost pieces-done stamp re-anchors forward (issue #1036): the next
// check stamps the pieces again at that moment and the wait is measured
// against the new stamp, while the wait keeps its own episode — and the
// epic stays open, never closed on lost state. The re-anchored stamp
// then never moves again, forward or back.
func TestStampPiecesDoneReanchorsForward(t *testing.T) {
	first := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	since := first.Add(time.Hour)
	again := first.Add(48 * time.Hour)
	e := &Epic{Ref: "unbound-force/dewey#145",
		Plan: &Plan{ID: "p", Nodes: []Node{{Ref: "unbound-force/dewey#146", State: NodeDone}}}}
	e.StampPiecesDone(first)
	e.NoteOutcomeWait("a release of unbound-force/dewey", since)
	if !e.WaitingSince.Equal(since) {
		t.Fatalf("wait state = waitingSince %v, want %v", *e.WaitingSince, since)
	}

	// The stamp is lost — a restart without state — but the wait isn't.
	e.PiecesDone = nil
	e.StampPiecesDone(again)
	if e.PiecesDone == nil || !e.PiecesDone.Equal(again) {
		t.Fatalf("PiecesDone = %v, want the re-anchor to %v", e.PiecesDone, again)
	}
	if newWait, _ := e.NoteOutcomeWait("a release of unbound-force/dewey", again); newWait {
		t.Error("a re-anchor restarted the wait's clock")
	}
	if !e.WaitingSince.Equal(since) {
		t.Errorf("WaitingSince = %v, want the episode kept at %v", *e.WaitingSince, since)
	}
	if e.Complete != nil {
		t.Error("a re-anchored epic finished on lost state")
	}

	// The re-anchored stamp holds: an earlier stamp must not move it back.
	e.StampPiecesDone(first)
	if !e.PiecesDone.Equal(again) {
		t.Errorf("PiecesDone moved back to %v, want %v", *e.PiecesDone, again)
	}
}

func TestOutcomeValid(t *testing.T) {
	for in, want := range map[string]bool{
		"":           true, // absent means merged
		"merged":     true,
		"released":   true,
		"rolled-out": true,
		"shipped":    false,
		"MERGED":     false,
	} {
		if got := Valid(Outcome(in)); got != want {
			t.Errorf("Valid(Outcome(%q)) = %t, want %t", in, got, want)
		}
	}
	if Defaulted(Outcome("")) != OutcomeMerged || Defaulted(Outcome("released")) != OutcomeReleased {
		t.Error("Defaulted lost its value")
	}
}

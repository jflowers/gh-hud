package dispatch

import (
	"context"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

// A review whose verdict hung on a failing check runs again once the checks
// pass on the same commit, though the PR's UpdatedAt never moved.
func TestReviewRunsAgainOnceChecksClear(t *testing.T) {
	now := time.Now()
	tasks := map[string]config.TaskConfig{"review": {Command: "/v {num}", Auto: true}}
	stuck := Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: "ran, nothing changed"}
	for _, c := range []struct {
		name   string
		start  *StartState
		status RunStatus
		age    time.Duration
		ci     model.CIState
		want   Stage
	}{
		{"checks cleared", &StartState{Head: "aaa", CI: model.CIFail}, RunOK, time.Hour, model.CIOK, Stage{Kind: StageNext, Task: TaskReview}},
		{"cleared within the cooldown", &StartState{Head: "aaa", CI: model.CIFail}, RunOK, time.Minute, model.CIOK, Stage{Kind: StageWait, Task: TaskReview, Reason: "cooldown"}},
		{"still failing", &StartState{Head: "aaa", CI: model.CIFail}, RunOK, time.Hour, model.CIFail, stuck},
		{"re-run still going", &StartState{Head: "aaa", CI: model.CIFail}, RunOK, time.Hour, model.CIPending, stuck},
		{"passing when it started", &StartState{Head: "aaa", CI: model.CIOK}, RunOK, time.Hour, model.CIOK, stuck},
		{"started on another commit", &StartState{Head: "bbb", CI: model.CIFail}, RunOK, time.Hour, model.CIOK, stuck},
		{"no start state", nil, RunOK, time.Hour, model.CIOK, stuck},
		{"the review failed", &StartState{Head: "aaa", CI: model.CIFail}, RunFailed, time.Hour, model.CIOK, Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: reasonRunFailed}},
	} {
		t.Run(c.name, func(t *testing.T) {
			// The failing check isn't required, so no ci step is due.
			it := model.Item{Kind: model.KindPR, Cats: model.CatMy | model.CatQueue, Repo: "acme/r", Num: 1,
				UpdatedAt: now.Add(-2 * time.Hour), Merge: " ", HeadOID: "aaa", CI: c.ci, ChecksRequired: true}
			runs := []Run{{Task: TaskReview, Ref: it.Ref(), Status: c.status, StartedAt: now.Add(-c.age),
				Fingerprint: fingerprint(TaskReview, it), start: c.start}}
			if got := stageOf(it, runs, tasks, config.AutoMergeConfig{}, nil, now); got != c.want {
				t.Errorf("stageOf = %+v, want %+v", got, c.want)
			}
		})
	}
}

// A start with no head came from a row without the PR's state: it matches
// no commit, not even an item whose head is unknown too.
func TestChecksClearedNeedsAHead(t *testing.T) {
	if checksCleared(&StartState{CI: model.CIFail}, model.Item{CI: model.CIOK}) {
		t.Error("checksCleared = true with no head recorded, want false")
	}
}

// Runs carries the record's start state, which stageOf reads.
func TestRunsCarryStartState(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	end := time.Now().UTC()
	code := 0
	want := StartState{Head: "aaa", Merge: " ", CI: model.CIFail}
	d.records = []Record{{Task: TaskReview, Ref: "acme/r#1", Repo: "acme/r", Num: 1, Runner: "local",
		StartedAt: end.Add(-time.Hour), FinishedAt: &end, ExitCode: &code, Start: &want}}
	runs := d.Runs(context.Background())
	if len(runs) != 1 || runs[0].start == nil || *runs[0].start != want {
		t.Fatalf("Runs = %+v, want one run with start %+v", runs, want)
	}
}

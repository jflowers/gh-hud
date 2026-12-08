package dispatch

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// My PR in a review-app org: the org's app reviews it, so gh-hud offers,
// queues and starts no review of it, by hand or auto.
func TestReviewAppOrgNoReview(t *testing.T) {
	mineFS := model.Item{Kind: model.KindPR, Cats: model.CatMy | model.CatQueue, Repo: "Fullsend-AI/fullsend", Num: 1, Thread: 1}
	if got := MenuTasks(mineFS); !slices.Equal(got, []Task{TaskFeedback}) {
		t.Errorf("MenuTasks(my fullsend-ai pr) = %v, want [feedback]", got)
	}
	if got := InferTasks(mineFS); slices.Contains(got, TaskReview) {
		t.Errorf("InferTasks(my fullsend-ai pr) = %v, want no review", got)
	}
	// Someone else's PR there, and my PR elsewhere, still get reviews.
	theirs := model.Item{Kind: model.KindPR, Cats: model.CatQueue, Repo: "fullsend-ai/fullsend", Num: 2}
	if got := MenuTasks(theirs); !slices.Equal(got, []Task{TaskReview}) {
		t.Errorf("MenuTasks(their fullsend-ai pr) = %v, want [review]", got)
	}
	if got := MenuTasks(model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r"}); !slices.Equal(got, []Task{TaskReview}) {
		t.Errorf("MenuTasks(my acme pr) = %v, want [review]", got)
	}

	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = map[string]config.TaskConfig{}
	for _, task := range TaskOrder {
		d.opts.Tasks[string(task)] = config.TaskConfig{Command: "/x {num}"}
	}
	d.opts.LocalIndex = ghws.NewIndex([]ghws.Checkout{{Workspace: "fullsend-ai", Repo: "fullsend-ai/fullsend", Dir: t.TempDir()}})
	for _, c := range d.ItemChoices(mineFS) {
		if c.Task == TaskReview {
			t.Errorf("ItemChoices(my fullsend-ai pr) offers a review: %+v", c)
		}
	}
	if _, _, _, err := d.taskCommand(TaskReview, mineFS); !errors.Is(err, errAppReviews) {
		t.Errorf("taskCommand(review, my fullsend-ai pr) err = %v, want errAppReviews", err)
	}
	if err := d.canQueue(TaskReview, mineFS); err == nil {
		t.Error("canQueue(review, my fullsend-ai pr) = nil, want a refusal")
	}
}

// My PR in a review-app org answers the app's findings past the round
// limit; elsewhere the limit still stops it.
func TestReviewAppOrgNoRoundLimit(t *testing.T) {
	now := time.Now()
	tasks := map[string]config.TaskConfig{"feedback": {Command: "/f {num}", Auto: true}}
	am := config.AutoMergeConfig{}
	for _, c := range []struct {
		repo string
		want Stage
	}{
		{"fullsend-ai/fullsend", Stage{Kind: StageNext, Task: TaskFeedback}},
		{"acme/r", Stage{Kind: StageNeedsYou, Task: TaskFeedback, Reason: "3/2 rounds"}},
	} {
		it := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: c.repo, Num: 1, UpdatedAt: now.Add(-time.Minute), Merge: " ", BotThreadOpen: 1}
		var runs []Run
		for h := 2; h <= 4; h++ {
			runs = append(runs, Run{Task: TaskFeedback, Ref: it.Ref(), Status: RunOK, StartedAt: now.Add(-time.Duration(h) * time.Hour), Fingerprint: "older"})
		}
		if got := stageOf(it, runs, tasks, am, nil, now); got != c.want {
			t.Errorf("%s: stageOf = %+v, want %+v", c.repo, got, c.want)
		}
	}
}

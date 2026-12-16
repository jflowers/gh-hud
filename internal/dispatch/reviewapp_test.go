package dispatch

import (
	"context"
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
	mineFS := model.Item{Kind: model.KindPR, Cats: model.CatMy | model.CatQueue, Repo: "Fullsend-AI/fullsend", Num: 1, Thread: 1, ThreadOpen: 1}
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
	if _, err := d.Dispatch(context.Background(), TaskReview, mineFS, true); !errors.Is(err, errAppReviews) {
		t.Errorf("auto Dispatch(review, my fullsend-ai pr) err = %v, want errAppReviews", err)
	}
	// By hand it runs whatever the rules say: refused only for want of a
	// machine here, not by the review app.
	if _, err := d.Dispatch(context.Background(), TaskReview, mineFS, false); errors.Is(err, errAppReviews) {
		t.Errorf("hand Dispatch(review, my fullsend-ai pr) err = %v, want no errAppReviews", err)
	}
	if err := d.Enqueue(TaskReview, mineFS); err == nil {
		t.Error("Enqueue(review, my fullsend-ai pr) = nil, want a refusal")
	}
	if err := d.StartByHand(TaskReview, mineFS, time.Now().Add(time.Hour)); err != nil {
		t.Errorf("StartByHand(review, my fullsend-ai pr) = %v, want it queued: a start by hand runs whatever the rules say", err)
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

// Someone else's PR in a reviewer-bound org: a maintainer who reviewed it
// sees it through, so its reviews run past the round limit and the limit
// isn't among its auto rules. Elsewhere the limit still stops them.
func TestReviewerBoundOrgNoRoundLimit(t *testing.T) {
	now := time.Now()
	tasks := map[string]config.TaskConfig{"review": {Command: "/v {num}", Auto: true}}
	am := config.AutoMergeConfig{}
	for _, c := range []struct {
		repo     string
		want     Stage
		hasLimit bool
	}{
		{"Fullsend-AI/fullsend", Stage{Kind: StageNext, Task: TaskReview}, false},
		{"acme/r", Stage{Kind: StageNeedsYou, Task: TaskReview, Reason: "3/2 rounds"}, true},
	} {
		it := model.Item{Kind: model.KindPR, Cats: model.CatQueue, Repo: c.repo, Num: 1, UpdatedAt: now.Add(-time.Minute), Merge: " "}
		var runs []Run
		for h := 2; h <= 4; h++ {
			runs = append(runs, Run{Task: TaskReview, Ref: it.Ref(), Status: RunOK, StartedAt: now.Add(-time.Duration(h) * time.Hour), Fingerprint: "older"})
		}
		if got := stageOf(it, runs, tasks, am, nil, now); got != c.want {
			t.Errorf("%s: stageOf = %+v, want %+v", c.repo, got, c.want)
		}
		has := slices.ContainsFunc(autoRules(it, TaskReview, tasks, runs), func(r model.Rule) bool { return r.Text == "Under its round limit" })
		if has != c.hasLimit {
			t.Errorf("%s: round limit among auto rules = %v, want %v", c.repo, has, c.hasLimit)
		}
	}
	// Feedback on someone else's PR there keeps its limit: the binding is
	// the reviewer's.
	if noRoundLimit(TaskFeedback, model.Item{Kind: model.KindPR, Cats: model.CatQueue, Repo: "fullsend-ai/fullsend"}) {
		t.Error("noRoundLimit(feedback, their fullsend-ai pr) = true, want false")
	}
}

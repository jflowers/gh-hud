package dispatch

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

// My PR that its repo's reviewer may never approve needs me; one that may
// still get an approval waits.
func TestStageOf_MergeByHand(t *testing.T) {
	am := config.AutoMergeConfig{Enabled: true, Orgs: []string{"acme"}, HoldLabel: "hold"}
	byHand := Stage{Kind: StageNeedsYou, Reason: "merge by hand: the reviewer can't approve this"}
	needsApproval := Stage{Kind: StageWait, Reason: "needs approval"}
	cases := []struct {
		name string
		mod  func(*model.Item)
		want Stage
	}{
		{"labelled", func(*model.Item) {}, byHand},
		{"label in another case", func(i *model.Item) { i.Labels = []string{"bug", "Waiting On You"} }, byHand},
		{"labelled, auto-merge not armed", func(i *model.Item) { i.AutoMergeOn = false }, byHand},
		{"labelled, a repo auto-merge doesn't cover", func(i *model.Item) {
			i.Repo, i.AutoMergeOn = "other/r", false
		}, byHand},
		{"labelled chore", func(i *model.Item) { i.Title = "chore: bump the reviewer" }, byHand},
		{"unlabelled: awaits a review", func(i *model.Item) { i.Labels = nil }, needsApproval},
		{"another label only", func(i *model.Item) { i.Labels = []string{"bug"} }, needsApproval},
		{"labelled, a required check running", func(i *model.Item) {
			i.CI, i.RequiredCI, i.ChecksRunning = model.CIPending, model.CIPending, 1
		}, needsApproval},
		{"labelled, only an optional check running", func(i *model.Item) { i.ChecksRunning = 1 }, needsApproval},
		{"labelled, a required check not started", func(i *model.Item) { i.MissingChecks = []string{"CI OK"} }, needsApproval},
		{"labelled, an optional check failed", func(i *model.Item) {
			i.CI, i.FailingChecks = model.CIFail, []string{"review"}
		}, Stage{Kind: StageNeedsYou, Reason: "waiting on you: see the PR's comment"}},
		{"labelled, on hold", func(i *model.Item) { i.Labels = append(i.Labels, "hold") }, needsApproval},
		{"labelled draft", func(i *model.Item) { i.Draft = true }, needsApproval},
		{"labelled, changes requested", func(i *model.Item) {
			i.ReviewDecision = "CHANGES_REQUESTED"
		}, Stage{Kind: StageWait, Reason: "changes requested"}},
		{"labelled, approved since", func(i *model.Item) {
			i.ReviewDecision, i.MergeState = "APPROVED", "CLEAN"
		}, Stage{Kind: StageMerge}},
		{"labelled, no review required", func(i *model.Item) {
			i.ReviewDecision, i.MergeState, i.WaitingOn = "", "CLEAN", "them"
		}, Stage{Kind: StageMerge}},
		{"labelled, someone else's", func(i *model.Item) { i.Cats, i.Author = 0, "someone" }, Stage{}},
		{"labelled, Dependabot's", func(i *model.Item) { i.Cats, i.Author = 0, "dependabot" }, needsApproval},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			it := model.Item{
				Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 1, Merge: " ",
				AutoMergeOn: true, MergeState: "BLOCKED", ReviewDecision: "REVIEW_REQUIRED",
				CI: model.CIOK, ChecksRequired: true, RequiredCI: model.CIOK,
				Labels: []string{"waiting on you"},
			}
			c.mod(&it)
			if got := stageOf(it, nil, nil, am, nil, time.Now()); got != c.want {
				t.Errorf("got %+v want %+v", got, c.want)
			}
		})
	}
}

// The auto pass says once that the PR needs me, and names no step to start.
func TestAutoDispatch_MergeByHandNotice(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.Machines = []Machine{{Name: "lap1", Enabled: true, Max: 1}}
	it := model.Item{
		Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 1, Merge: " ",
		MergeState: "BLOCKED", ReviewDecision: "REVIEW_REQUIRED", CI: model.CIOK,
		Labels: []string{"waiting on you"},
	}
	want := []string{"acme/r#1 needs you: merge by hand: the reviewer can't approve this"}
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); !slices.Equal(got, want) {
		t.Errorf("first pass: got %q want %q", got, want)
	}
	if got := d.AutoDispatch(context.Background(), []model.Item{it}); len(got) != 0 {
		t.Errorf("second pass: got %q want nothing", got)
	}
}

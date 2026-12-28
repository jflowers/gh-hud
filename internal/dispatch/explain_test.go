package dispatch

import (
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

// Explain's rules are MenuTasks taken apart: across many item states, a
// task's rules are all met exactly when MenuTasks has it. The review queue
// bit is set as the refresh sets it (model's markReady): ReviewQueueReady
// and [dispatch.review]'s scope.
func TestTaskRulesAgreeWithMenuTasks(t *testing.T) {
	now := time.Now()
	window := 48 * time.Hour
	bots := model.NewBotFilter([]string{"renovate"})
	const me = "me"
	review := config.TaskConfig{Command: "/v {num}", Orgs: []string{"acme", "fullsend-ai"}}

	var items []model.Item
	for _, author := range []string{me, "them", "renovate"} {
		for _, repo := range []string{"acme/r", "fullsend-ai/fullsend", "other/x"} {
			for _, ci := range []model.CIState{model.CIOK, model.CIFail, model.CIPending, model.CINone} {
				for _, merge := range []string{" ", "⚠️"} {
					for _, waiting := range []string{"them", "me", ""} {
						for _, draft := range []bool{false, true} {
							// Feedback: none, changes requested with every thread
							// answered, a thread answered, a thread to answer.
							for _, fb := range []struct {
								review       string
								thread, open int
							}{{"", 0, 0}, {"❌", 0, 0}, {"❌", 1, 0}, {"❌", 1, 1}} {
								it := model.Item{
									Kind: model.KindPR, Repo: repo, Num: 1, Author: author, CI: ci, Merge: merge,
									WaitingOn: waiting, Draft: draft, Review: fb.review, Thread: fb.thread, ThreadOpen: fb.open,
									Title: "feat: x", UpdatedAt: now.Add(-time.Hour), BotReviewDue: true,
								}
								if author == me {
									it.Cats |= model.CatMy
								}
								items = append(items, it)
							}
						}
					}
				}
			}
		}
	}
	old := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 2, Author: "them", CI: model.CIOK, Merge: " ",
		WaitingOn: "them", UpdatedAt: now.Add(-72 * time.Hour)}
	chore := old
	chore.UpdatedAt, chore.Title = now.Add(-time.Hour), "chore: bump"
	items = append(items, old, chore, model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: 3})

	for _, it := range items {
		rq := it.ReviewQueueRules(me, window, bots, now)
		if it.ReviewQueueReady(me, window, bots) && review.Covers(it.Repo) {
			it.Cats |= model.CatQueue
		}
		menu := MenuTasks(it)
		for _, task := range KindTasks(it.Kind) {
			rs := taskRules(it, task, rq, review.Covers(it.Repo))
			if got, want := model.AllMet(rs), slices.Contains(menu, task); got != want {
				t.Errorf("%s by %s in %s (ci %v, merge %q, waiting %q, draft %v, review %q, threads %d/%d open): rules met = %v, MenuTasks has it = %v\nrules: %+v",
					task, it.Author, it.Repo, it.CI, it.Merge, it.WaitingOn, it.Draft, it.Review, it.Thread, it.ThreadOpen, got, want, rs)
			}
		}
	}
}

// #9936's case: someone else's PR whose author didn't act last. Review's
// rules say which one fails, and the auto rules count its rounds.
func TestExplainSaysWhyReviewIsNotCalledFor(t *testing.T) {
	now := time.Now()
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 7, Author: "ella", CI: model.CIOK, Merge: " ",
		LastActor: "wayne", UpdatedAt: now.Add(-time.Hour)}
	rq := it.ReviewQueueRules("me", 48*time.Hour, nil, now)
	rs := taskRules(it, TaskReview, rq, true)
	var failed []string
	for _, r := range rs {
		if !r.Met {
			failed = append(failed, r.Text+" ("+r.Detail+")")
		}
	}
	if want := []string{"Its author acted last, or it has new commits since your change request (last: wayne)"}; !slices.Equal(failed, want) {
		t.Errorf("failed rules = %q, want %q", failed, want)
	}

	tasks := map[string]config.TaskConfig{"review": {Command: "/v {num}", Auto: true}}
	runs := []Run{
		{Task: TaskReview, Ref: it.Ref()},
		{Task: TaskReview, Ref: it.Ref(), Moot: "PR merged"},
		{Task: TaskReview, Ref: it.Ref(), Status: RunFailed, Reason: noReviewReason},
		{Task: TaskReview, Ref: "acme/r#8"},
	}
	var limit model.Rule
	for _, r := range autoRules(it, TaskReview, tasks, runs) {
		if r.Text == "Under its round limit" {
			limit = r
		}
	}
	if !limit.Met || limit.Detail != "1 of 3 rounds" {
		t.Errorf("round limit rule = %+v, want met, 1 of 3 rounds", limit)
	}
}

// Changes still requested with every thread answered is the reviewer's
// turn: feedback's rule is unmet, and its detail says why.
func TestExplainFeedbackAnsweredIsReviewersTurn(t *testing.T) {
	it := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 1, Review: "❌", Thread: 2, WaitingOn: "them"}
	rs := taskRules(it, TaskFeedback, nil, false)
	if model.AllMet(rs) {
		t.Fatalf("feedback rules met with every thread answered: %+v", rs)
	}
	if got, want := rs[1].Detail, "changes requested, 2 open threads answered: the reviewer's turn"; got != want {
		t.Errorf("detail = %q, want %q", got, want)
	}
	it.ThreadOpen = 1
	if rs := taskRules(it, TaskFeedback, nil, false); !model.AllMet(rs) || rs[1].Detail != "1 thread to answer" {
		t.Errorf("one to answer: %+v", rs)
	}
}

// replicator#252's case: a chore: PR of mine. Its unmet "Not a chore" rule
// reads backwards without a detail, so it says the PR is a chore.
func TestExplainSaysAChoreIsAChore(t *testing.T) {
	tasks := map[string]config.TaskConfig{"review": {Command: "/v {num}", Auto: true}}
	for _, tc := range []struct {
		title, detail string
		met           bool
	}{
		{"chore: remove references", "it's a chore", false},
		{"feat: add a thing", "", true},
	} {
		it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 252, Title: tc.title, Cats: model.CatMy}
		var found bool
		for _, r := range autoRules(it, TaskReview, tasks, nil) {
			if r.Text != "Not a chore (chore: title or distill branch)" {
				continue
			}
			found = true
			if r.Met != tc.met || r.Detail != tc.detail {
				t.Errorf("%q: rule met = %v detail = %q, want %v %q", tc.title, r.Met, r.Detail, tc.met, tc.detail)
			}
		}
		if !found {
			t.Errorf("%q: no chore rule in autoRules", tc.title)
		}
	}
}

// The Start dialog lists what Explain does, so a lean agent that covers
// the repo is explained after the opencode task: the issue's rules, its
// CLI and model as the command, and auto-dispatch never sending it. One
// that doesn't cover the repo, or an item it can't take, isn't listed.
func TestExplainListsLeanTasks(t *testing.T) {
	agents := map[string]config.AgentConfig{"claude": {Model: "opus", Repos: []string{"acme/r"}}}
	for _, tc := range []struct {
		name string
		it   model.Item
		want []Task
	}{
		{"covered issue", leanItem(), []Task{TaskIssue, leanTask}},
		{"repo not covered", model.Item{Kind: model.KindIssue, Repo: "acme/other", Num: 7}, []Task{TaskIssue}},
		{"pull request", model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 8}, KindTasks(model.KindPR)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.opts.Agents = agents
			d.opts.Tasks = config.DefaultDispatch()
			ex := d.Explain(tc.it, nil, nil)
			var got []Task
			for _, tr := range ex.Tasks {
				got = append(got, tr.Task)
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("tasks = %v, want %v", got, tc.want)
			}
			if !slices.Contains(tc.want, leanTask) {
				return
			}
			lean := ex.Tasks[1]
			if !lean.Meets || !slices.Equal(lean.Rules, ex.Tasks[0].Rules) {
				t.Errorf("lean rules = %+v (meets %v), want the issue's %+v", lean.Rules, lean.Meets, ex.Tasks[0].Rules)
			}
			if lean.Cmd != "claude (opus)" {
				t.Errorf("cmd = %q, want %q", lean.Cmd, "claude (opus)")
			}
			if !slices.Equal(lean.Auto, []model.Rule{leanAutoRule}) {
				t.Errorf("auto = %+v, want only %+v", lean.Auto, leanAutoRule)
			}
		})
	}
}

package dispatch

import (
	"fmt"
	"strings"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

// Explaining an item: for each task that fits its kind, whether its state
// calls for the task (the rules MenuTasks applies, one by one), what
// auto-dispatch checks on top, and where a start would run now. The apps
// show it beside an item and in the Start dialog, where any of the tasks
// can still be started by hand.

// TaskRules is one task's rules for an item.
type TaskRules struct {
	Task Task
	// Meets: the item's state calls for the task (MenuTasks has it).
	// Rules are what decide it; Meets is AllMet(Rules).
	Meets bool
	Rules []model.Rule
	// Auto are what auto-dispatch checks on top of Rules. The item's
	// Stage says where the pipeline stands (cooldown, round limit, a
	// failed run, ...).
	Auto []model.Rule
	Cmd  string // the command; "" when none is set
	// Target is where a start would run now ("workspace" locally,
	// "machine:workspace" remotely); NoTarget says why nowhere. A start
	// by hand keeps trying for an hour, so it may still start.
	Target   string
	NoTarget string
}

// Explanation is an item's tasks and rules, its auto stage, what stops
// any start (the human-gate label, a live agent on it), and its comment
// commands' rules.
type Explanation struct {
	Tasks    []TaskRules
	Stage    Stage
	Blockers []string
	Comments []CommentRules
}

// Explain explains it from cached state (no I/O). runs are the hub's
// runs; reviewQueue is the item's model.ReviewQueueRules, which need the
// login, bot filter and window the refresh used.
func (d *Dispatcher) Explain(it model.Item, runs []Run, reviewQueue []model.Rule) Explanation {
	o := d.o()
	var ex Explanation
	if humanGated(it, o.HumanGate) {
		ex.Blockers = append(ex.Blockers, fmt.Sprintf("it has the %q label: a person handles it, so no agent is sent", o.HumanGate))
	}
	v := d.cachedView()
	if r, ok := v.liveRef[it.Ref()]; ok {
		ex.Blockers = append(ex.Blockers, fmt.Sprintf("an agent is already running on it (%s, %s)", r.Task, recordTarget(r)))
	}
	if it.Kind == model.KindPR || it.Kind == model.KindIssue {
		ex.Stage = d.Stage(it, runs)
	}
	reviewCovers := model.InReviewScope(it, o.Tasks[string(TaskReview)])
	// The lean tasks come after the opencode ones, as the menus list them,
	// so the Start dialog can start one too.
	for _, task := range d.withLean(it, KindTasks(it.Kind)) {
		base := TaskBase(task)
		tr := TaskRules{Task: task, Rules: taskRules(it, base, reviewQueue, reviewCovers)}
		tr.Meets = model.AllMet(tr.Rules)
		if taskAgent(task) != "" {
			tr.Auto = []model.Rule{leanAutoRule}
			tr.Cmd, _ = d.commandFor(task, it)
		} else {
			tr.Auto = autoRules(it, task, o.Tasks, runs)
			if tc, _, ok := taskConfig(o.Tasks, task, it); ok {
				tr.Cmd = tc.Command
			}
		}
		if d.skipped(task, it) {
			tr.Auto = append(tr.Auto, model.Rule{Text: "Not skipped by you", Detail: SkippedReason})
		}
		if cs := candidates(v, task, it, o.InstancesOnly); len(cs) > 0 {
			tr.Target = placementLabel(cs[0])
		} else {
			tr.NoTarget = noPlacement(v, task, it, o.InstancesOnly)
		}
		ex.Tasks = append(ex.Tasks, tr)
	}
	ex.Comments = commentRulesFor(o.Comments, it)
	return ex
}

// leanAutoRule is a lean task's one auto rule: auto-dispatch never sends a
// lean agent, so it is always unmet.
var leanAutoRule = model.Rule{Text: "Run by opencode", Detail: "a lean agent is started by hand only"}

// taskRules are the rules MenuTasks applies for task on it, one by one:
// AllMet of them is whether MenuTasks has the task. reviewQueue and
// reviewCovers decide the review queue for someone else's PR (see
// model.Item.ReviewQueueReady and [dispatch.review]'s scope).
func taskRules(it model.Item, task Task, reviewQueue []model.Rule, reviewCovers bool) []model.Rule {
	mineRule := model.Rule{Text: "You opened it", Met: it.Cats&model.CatMy != 0}
	if !mineRule.Met && it.Author != "" {
		mineRule.Detail = "opened by " + it.Author
	}
	switch task {
	case TaskRebase:
		return []model.Rule{{Text: "Has a merge conflict", Met: it.Merge == "⚠️", Detail: mergeWords(it)}}
	case TaskCI:
		r := model.Rule{Text: "A check failed", Met: it.CI == model.CIFail, Detail: model.CIWords(it.CI)}
		if len(it.FailingChecks) > 0 {
			r.Detail = "failing: " + strings.Join(it.FailingChecks, ", ")
		}
		return []model.Rule{r}
	case TaskFeedback:
		return []model.Rule{
			mineRule,
			{Text: "It has feedback to answer: a thread whose last word isn't yours, a reviewer acting after you, an open bot thread, or a bot asking for changes",
				Met: feedbackDue(it), Detail: feedbackWords(it)},
		}
	case TaskReview:
		if mineRule.Met {
			app := it.InReviewAppOrg()
			r := model.Rule{Text: "Not in an org whose review app reviews your PRs", Met: !app}
			if app {
				r.Detail = "the org's review app reviews it"
			}
			return []model.Rule{mineRule, r}
		}
		rs := []model.Rule{{Text: "Someone else opened it", Met: true, Detail: mineRule.Detail}}
		rs = append(rs, reviewQueue...)
		cov := model.Rule{Text: "[dispatch.review] orgs/repos cover " + it.Repo, Met: reviewCovers}
		if it.Asked() {
			cov = model.Rule{Text: "Not in [dispatch.review] exclude_repos (you were asked)", Met: reviewCovers}
		}
		return append(rs, cov)
	case TaskIssue:
		return []model.Rule{{Text: "Is an issue", Met: it.Kind == model.KindIssue}}
	}
	return nil
}

// autoRules are what auto-dispatch checks for task on it besides
// taskRules (autoWants, and pipelineTasks' extra conditions), and the
// round limit stageOf applies.
func autoRules(it model.Item, task Task, tasks map[string]config.TaskConfig, runs []Run) []model.Rule {
	tc, _, ok := taskConfig(tasks, task, it)
	if !ok {
		return []model.Rule{{Text: fmt.Sprintf("A command is set ([dispatch.%s])", task)}}
	}
	rs := []model.Rule{{Text: "auto = true", Met: tc.Auto}}
	if asked(task, it) {
		a := it.ReviewAsk
		rs = append(rs, model.Rule{Text: "Not in exclude_repos (asked by " + a.By + ", any repo)", Met: !tc.Excludes(it.Repo)})
	} else {
		rs = append(rs, model.Rule{Text: "Its orgs/repos cover " + it.Repo, Met: tc.Covers(it.Repo)})
		if tc.Mine {
			rs = append(rs, model.Rule{Text: "Yours (mine = true)", Met: mine(it)})
		}
		if it.Kind == model.KindPR {
			r := model.Rule{Text: "Not a chore (chore: title or distill branch)", Met: !it.IsChore()}
			if !r.Met {
				r.Detail = "it's a chore"
			}
			rs = append(rs, r)
		}
	}
	if task == TaskCI {
		rs = append(rs, model.Rule{Text: "A required check failed, or the repo requires none", Met: ciMatters(it),
			Detail: strings.Join(it.RequiredFails, ", ")})
	}
	if limit := tc.RoundLimit(string(task)); limit > 0 && !noRoundLimit(task, it) {
		n := 0
		for _, r := range runs {
			if r.Ref == it.Ref() && r.Task == task && isRound(r) {
				n++
			}
		}
		rs = append(rs, model.Rule{Text: "Under its round limit", Met: n < limit, Detail: fmt.Sprintf("%d of %d rounds", n, limit)})
	}
	return rs
}

func mergeWords(it model.Item) string {
	if it.RebaseConflict {
		return "can't be rebased: it lands by rebase, and its commits conflict with the base"
	}
	switch it.Merge {
	case "⚠️":
		return "merge conflict"
	case "?":
		return "merge state unknown"
	}
	return "merges cleanly"
}

func feedbackWords(it model.Item) string {
	var parts []string
	if it.ThreadOpen > 0 {
		parts = append(parts, plural(it.ThreadOpen, "thread")+" to answer")
	}
	if it.WaitingOn == "me" {
		parts = append(parts, "a reviewer acted after you")
	}
	if it.BotThreadOpen > 0 {
		parts = append(parts, fmt.Sprintf("%d open bot threads", it.BotThreadOpen))
	}
	if it.BotChanges {
		parts = append(parts, "a bot asks for changes")
	}
	if len(parts) > 0 {
		return strings.Join(parts, ", ")
	}
	// Answered feedback is the reviewer's turn: say so, so a standing
	// changes-requested doesn't read as a rule that's wrongly unmet.
	switch {
	case it.Review == "❌" && it.Thread > 0:
		return "changes requested, " + plural(it.Thread, "open thread") + " answered: the reviewer's turn"
	case it.Review == "❌":
		return "changes requested, all answered: the reviewer's turn"
	case it.Thread > 0:
		return plural(it.Thread, "open thread") + " answered: the reviewer's turn"
	}
	return "none"
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

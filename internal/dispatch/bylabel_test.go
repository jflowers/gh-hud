package dispatch

import (
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

func distillTasks() map[string]config.TaskConfig {
	yes := true
	return map[string]config.TaskConfig{
		"issue": {Command: "/uf.run-pipeline-plan #{num}", ByLabel: []config.LabelRule{
			{Label: "dewey-distill", Command: "/dewey-distill-auto #{num}", Auto: &yes},
		}},
	}
}

// A dewey-distill issue runs the label's command and auto-dispatches; an
// ordinary issue runs the task's command and stays manual.
func TestIssueByLabel(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = distillTasks()
	distill := model.Item{Kind: model.KindIssue, Repo: "unbound-force/dewey", Num: 210, Title: "weekly distill", Labels: []string{"Dewey-Distill"}}
	plain := model.Item{Kind: model.KindIssue, Repo: "unbound-force/dewey", Num: 211, Title: "a feature"}

	for _, tc := range []struct {
		it   model.Item
		want []string
	}{
		{distill, []string{"/dewey-distill-auto", "#210"}},
		{plain, []string{"/uf.run-pipeline-plan", "#211"}},
	} {
		name, args, _, err := d.taskCommand(TaskIssue, tc.it)
		if err != nil {
			t.Fatal(err)
		}
		if got := append([]string{"/" + name}, args...); !slices.Equal(got, tc.want) {
			t.Errorf("#%d sends %q, want %q", tc.it.Num, got, tc.want)
		}
	}

	if got := pipelineTasks(distill, d.opts.Tasks); !slices.Equal(got, []Task{TaskIssue}) {
		t.Errorf("distill auto tasks = %v", got)
	}
	if got := pipelineTasks(plain, d.opts.Tasks); len(got) != 0 {
		t.Errorf("plain issue auto tasks = %v", got)
	}

	rows := d.Plan([]model.Item{distill, plain}, nil)
	if len(rows) != 1 || rows[0].Item.Num != 210 || rows[0].Rule != "dewey-distill" || rows[0].Stage.Kind != StageNext {
		t.Errorf("plan = %+v", rows)
	}
	for _, c := range d.MenuChoices(distill) {
		if c.Task == TaskIssue && c.Cmd != "/dewey-distill-auto #{num}" {
			t.Errorf("menu shows %q", c.Cmd)
		}
	}
}

// A dewey-distill issue stays open between weekly runs: after a run that
// went well it waits for the workflow's next trigger comment, which
// updates the issue and starts it again. An ordinary issue, or a labelled
// one whose run didn't go well, still comes to you.
func TestLabelledIssueWaitsForNextTrigger(t *testing.T) {
	now := time.Now()
	tasks := distillTasks()
	tasks["issue"] = func(tc config.TaskConfig) config.TaskConfig { tc.Auto = true; return tc }(tasks["issue"])
	am := config.AutoMergeConfig{}
	distill := model.Item{Kind: model.KindIssue, Repo: "jflowers/gh-hud", Num: 337, Title: "Weekly dewey-distill", Labels: []string{"dewey-distill"}, UpdatedAt: now.Add(-2 * time.Hour)}
	plain := model.Item{Kind: model.KindIssue, Repo: "jflowers/gh-hud", Num: 338, Title: "a feature", Tagged: true, UpdatedAt: now.Add(-2 * time.Hour)}
	ran := func(it model.Item, status RunStatus) []Run {
		return []Run{{Task: TaskIssue, Ref: it.Ref(), Status: status, StartedAt: now.Add(-time.Hour), Fingerprint: fingerprint(TaskIssue, it)}}
	}
	for _, c := range []struct {
		name string
		it   model.Item
		runs []Run
		want Stage
	}{
		{"distill ran well", distill, ran(distill, RunOK), Stage{Kind: StageWait, Task: TaskIssue, Reason: reasonAwaitsTrigger}},
		{"distill failed", distill, ran(distill, RunFailed), Stage{Kind: StageNeedsYou, Task: TaskIssue, Reason: reasonRunFailed}},
		{"plain issue ran well", plain, ran(plain, RunOK), Stage{Kind: StageNeedsYou, Task: TaskIssue, Reason: "ran, nothing changed"}},
	} {
		if got := stageOf(c.it, c.runs, tasks, am, nil, now); got != c.want {
			t.Errorf("%s: stageOf = %+v, want %+v", c.name, got, c.want)
		}
	}
	// The next trigger comment updates the issue: it runs again.
	retriggered := distill
	retriggered.UpdatedAt = now.Add(-time.Minute)
	want := Stage{Kind: StageNext, Task: TaskIssue}
	if got := stageOf(retriggered, ran(distill, RunOK), tasks, am, nil, now); got != want {
		t.Errorf("retriggered distill: stageOf = %+v, want %+v", got, want)
	}
}

// hide_waiting on a by_label rule leaves its issues off the Plan views only
// while they wait for their next trigger. Every other stage still shows,
// as do a row you queued and a rule that doesn't set it; Plan itself, which
// the auto pass walks, keeps every row.
func TestShownHidesTriggerWaits(t *testing.T) {
	now := time.Now()
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = distillTasks()
	d.opts.Tasks["issue"].ByLabel[0].HideWaiting = true

	distill := model.Item{Kind: model.KindIssue, Repo: "jflowers/gh-hud", Num: 337, Title: "Weekly dewey-distill", Labels: []string{"Dewey-Distill"}, UpdatedAt: now.Add(-2 * time.Hour)}
	runs := []Run{{Task: TaskIssue, Ref: distill.Ref(), Status: RunOK, StartedAt: now.Add(-time.Hour), Fingerprint: fingerprint(TaskIssue, distill)}}
	plan := d.Plan([]model.Item{distill}, runs)
	if len(plan) != 1 || !plan[0].Stage.AwaitsTrigger() {
		t.Fatalf("plan = %+v, want the distill issue waiting for its trigger", plan)
	}
	if got := d.Shown(plan); len(got) != 0 {
		t.Errorf("Shown = %+v, want the trigger wait hidden", got)
	}

	waits := Stage{Kind: StageWait, Task: TaskIssue, Reason: reasonAwaitsTrigger}
	rows := []PlanRow{
		{Item: model.Item{Num: 1}, Task: TaskIssue, Rule: "dewey-distill", Stage: waits},
		{Item: model.Item{Num: 2}, Task: TaskIssue, Rule: "dewey-distill", Stage: Stage{Kind: StageWait, Task: TaskIssue, Reason: "failed, retry in 15m"}},
		{Item: model.Item{Num: 3}, Task: TaskIssue, Rule: "dewey-distill", Stage: Stage{Kind: StageNeedsYou, Task: TaskIssue, Reason: reasonRunFailed}},
		{Item: model.Item{Num: 4}, Task: TaskIssue, Rule: "dewey-distill", Stage: waits, Queued: 1},
		{Item: model.Item{Num: 5}, Task: TaskIssue, Rule: "weekly-report", Stage: waits},
	}
	var nums []int
	for _, r := range d.Shown(rows) {
		nums = append(nums, r.Item.Num)
	}
	if want := []int{2, 3, 4, 5}; !slices.Equal(nums, want) {
		t.Errorf("Shown kept %v, want %v", nums, want)
	}

	d.opts.Tasks = distillTasks() // hide_waiting off
	if got := d.Shown(rows); len(got) != len(rows) {
		t.Errorf("without hide_waiting Shown kept %d of %d rows", len(got), len(rows))
	}
}

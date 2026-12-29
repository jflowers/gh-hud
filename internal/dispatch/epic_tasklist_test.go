package dispatch

import (
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/epic"
)

// gh-hud#22: an epic whose body is a checklist of issues is planned from
// it, in order, without the supervisor.
func TestEpicFromTaskList(t *testing.T) {
	d, g, f := epicSetup(t)
	g.body = "Do these in any order:\n- [ ] #102 second\n- [x] acme/lib#5 the lib part\n  - [ ] #103 builds on #102"
	g.subs = []string{"acme/app#104"}
	ref, _ := d.EnrollEpic("acme/app#100")
	e := read(t, d, ref)
	if e.State != epic.StatePlanned || e.Plan == nil {
		t.Fatalf("epic = %s %s", e.State, e.Error)
	}
	if len(f.calls()) != 0 {
		t.Errorf("the supervisor read a checklist epic: %d calls", len(f.calls()))
	}
	if got, want := nodeRefs(e.Plan), []string{"acme/app#104", "acme/app#102", "acme/lib#5", "acme/app#103"}; !slices.Equal(got, want) {
		t.Errorf("nodes = %v, want %v", got, want)
	}
	if !slices.Contains(e.Plan.Sources, epic.SourceTaskList) || !slices.Contains(e.Plan.Sources, epic.SourceSubIssues) {
		t.Errorf("sources = %v", e.Plan.Sources)
	}
}

// With prose around it, the supervisor reads the epic; a checklist issue
// it neither placed nor skipped is added, one it skipped stays out.
func TestEpicTaskListWithProse(t *testing.T) {
	d, g, f := epicSetup(t, planJSON(planAnswer))
	g.body = epicBody + "\n- [ ] #104 (the planner skips it)\n- [ ] #106 a late addition"
	g.set("acme/app#106", issueNode("late", "OPEN"))
	ref, _ := d.EnrollEpic("acme/app#100")
	e := read(t, d, ref)
	if len(f.calls()) != 1 {
		t.Fatalf("supervisor calls = %d, want 1", len(f.calls()))
	}
	refs := nodeRefs(e.Plan)
	if !slices.Contains(refs, "acme/app#106") || slices.Contains(refs, "acme/app#104") || len(refs) != 5 {
		t.Errorf("nodes = %v, want the planner's four and #106", refs)
	}
	if !slices.Contains(e.Plan.Sources, epic.SourceTaskList) {
		t.Errorf("sources = %v", e.Plan.Sources)
	}
}

// With prose around it, the planner may place a checklist issue that isn't
// a sub-issue: its brief lists each ref once, and its first answer stands.
func TestEpicTaskListWithProse_PlannerPlacesChecklistIssues(t *testing.T) {
	d, g, f := epicSetup(t, planJSON(`{"nodes": [
		{"ref": "acme/app#102", "phase": "Spike"},
		{"ref": "acme/lib#5", "phase": "Ports", "after": ["acme/app#102"]},
		{"ref": "acme/app#103", "phase": "Ports", "after": ["acme/lib#5"]}],
		"skipped": [{"ref": "acme/app#104", "why": "context"}]}`))
	g.body = "- [ ] #102 the spike\n- [ ] acme/lib#5 the lib part\n- [ ] #103 the port\n\nBackground: #104."
	g.subs = []string{"acme/app#103"}
	ref, _ := d.EnrollEpic("acme/app#100")
	e := read(t, d, ref)
	if e.State != epic.StatePlanned || e.Plan == nil {
		t.Fatalf("epic = %s %q, want it planned", e.State, e.Error)
	}
	if len(f.calls()) != 1 {
		t.Errorf("supervisor calls = %d, want 1", len(f.calls()))
	}
	var got []string
	for _, n := range e.Plan.Nodes {
		got = append(got, n.Ref+" "+n.Phase+" after "+strings.Join(n.After, ","))
	}
	want := []string{"acme/app#102 Spike after ", "acme/lib#5 Ports after acme/app#102", "acme/app#103 Ports after acme/lib#5"}
	if !slices.Equal(got, want) {
		t.Errorf("nodes = %q, want %q", got, want)
	}
	brief := f.calls()[0].Prompt
	for _, line := range []string{"- acme/app#102 [issue, open] second\n", "- acme/lib#5 [issue, open] lib piece\n",
		"- acme/app#103 [issue, open] third\n", "- acme/app#104 [issue, open] related\n"} {
		if n := strings.Count(brief, line); n != 1 {
			t.Errorf("brief lists %q %d times, want once", line, n)
		}
	}
}

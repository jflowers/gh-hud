package epic

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// These tests each call one function and assert on its result with a
// comparison or cmp.Diff, the forms gaze maps to a function's contract.

// TaskListRefs returns the first ref of each task-list line, once each.
func TestTaskListRefsReturnsEachTaskOnce(t *testing.T) {
	body := "- [ ] #12 the parser\n- [x] acme/lib#4 needs #12\n+ [ ] #12 again\n- not a task #99\n"
	got := TaskListRefs("acme/app", body)
	want := []string{"acme/app#12", "acme/lib#4"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("TaskListRefs (-want +got):\n%s", diff)
	}
}

// Refs lists every node and every wait, once each, in plan order.
func TestPlanRefsListsNodesAndWaitsOnce(t *testing.T) {
	p := &Plan{Nodes: []Node{
		{Ref: "acme/app#1"},
		{Ref: "acme/app#2", After: []string{"acme/app#1", "acme/lib#9"}},
		{Ref: "acme/lib#9"},
	}}
	got := p.Refs()
	want := []string{"acme/app#1", "acme/app#2", "acme/lib#9"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Refs (-want +got):\n%s", diff)
	}
}

// MergeSubIssues records the sub-issues and adds the issues the plan
// lacks, skipping PRs, unknown refs and pieces already in it.
func TestMergeSubIssuesAddsMissingIssues(t *testing.T) {
	p := &Plan{Nodes: []Node{{Ref: "acme/app#1"}}}
	facts := map[string]Fact{
		"acme/app#1": {Kind: "Issue", Title: "one"},
		"acme/app#2": {Kind: "Issue", Title: "two"},
		"acme/app#3": {Kind: "PullRequest", Title: "a PR"},
	}
	added := MergeSubIssues(p, []string{"acme/app#1", "acme/app#2", "acme/app#3", "acme/app#4"}, facts)
	if added != true {
		t.Errorf("added = %v, want true", added)
	}
	wantNodes := []Node{{Ref: "acme/app#1"}, {Ref: "acme/app#2", Title: "two", Source: SourceSubIssues}}
	if diff := cmp.Diff(wantNodes, p.Nodes); diff != "" {
		t.Errorf("nodes (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{SourceSubIssues}, p.Sources); diff != "" {
		t.Errorf("sources (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"acme/app#1", "acme/app#2", "acme/app#3", "acme/app#4"}, p.SubIssues); diff != "" {
		t.Errorf("sub-issues (-want +got):\n%s", diff)
	}

	again := MergeSubIssues(p, []string{"acme/app#2"}, facts)
	if again != false {
		t.Errorf("merging a piece already there: added = %v, want false", again)
	}
}

// MergeTaskList adds the task-list issues the plan lacks, skipping those
// it skipped before.
func TestMergeTaskListAddsMissingIssues(t *testing.T) {
	p := &Plan{Nodes: []Node{{Ref: "acme/app#1"}}, Skipped: []string{"acme/app#5: closed"}}
	facts := map[string]Fact{
		"acme/app#2": {Kind: "Issue", Title: "two"},
		"acme/app#5": {Kind: "Issue", Title: "five"},
	}
	added := MergeTaskList(p, []string{"acme/app#1", "acme/app#2", "acme/app#5", "acme/app#6"}, facts)
	if added != true {
		t.Errorf("added = %v, want true", added)
	}
	wantNodes := []Node{{Ref: "acme/app#1"}, {Ref: "acme/app#2", Title: "two", Source: SourceTaskList}}
	if diff := cmp.Diff(wantNodes, p.Nodes); diff != "" {
		t.Errorf("nodes (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{SourceTaskList}, p.Sources); diff != "" {
		t.Errorf("sources (-want +got):\n%s", diff)
	}
}

// AddsOnly is true only for a diff that adds approved pieces and changes
// nothing else.
func TestPlanDiffAddsOnly(t *testing.T) {
	cases := []struct {
		name     string
		diff     PlanDiff
		approved []string
		want     bool
	}{
		{"adds approved", PlanDiff{Added: []string{"a#1", "a#2"}}, []string{"a#2", "a#1"}, true},
		{"adds one not approved", PlanDiff{Added: []string{"a#1", "a#3"}}, []string{"a#1"}, false},
		{"adds nothing", PlanDiff{}, []string{"a#1"}, false},
		{"also removes", PlanDiff{Added: []string{"a#1"}, Removed: []string{"a#9"}}, []string{"a#1"}, false},
		{"also changes a rule", PlanDiff{Added: []string{"a#1"}, RulesAdded: []string{"r"}}, []string{"a#1"}, false},
	}
	for _, c := range cases {
		got := c.diff.AddsOnly(c.approved)
		if got != c.want {
			t.Errorf("%s: AddsOnly = %v, want %v", c.name, got, c.want)
		}
	}
}

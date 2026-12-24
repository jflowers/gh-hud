package model

import (
	"reflect"
	"testing"
	"time"
)

func TestRequiredAndFailingChecks(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 1004, "url": "u", "repository": {"nameWithOwner": "acme/r"},
		"changedFiles": 2, "additions": 5, "deletions": 3,
		"files": {"nodes": [{"path": "a.go"}, {"path": "b.go"}]},
		"baseRef": {
			"branchProtectionRule": {"requiredStatusCheckContexts": ["Lint"]},
			"rules": {"nodes": [{"type": "REQUIRED_STATUS_CHECKS",
				"parameters": {"requiredStatusChecks": [{"context": "Build and Test"}]}}]}
		},
		"commits": {"nodes": [{"commit": {"statusCheckRollup": {"contexts": {"nodes": [
			{"name": "Build and Test", "status": "COMPLETED", "conclusion": "SUCCESS"},
			{"name": "OSV-Scanner (plugin transitive)", "status": "COMPLETED", "conclusion": "FAILURE"},
			{"context": "Lint", "state": "FAILURE"}
		]}}}}]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter(nil))
	if !it.ChecksRequired {
		t.Error("required checks not read")
	}
	if want := []string{"OSV-Scanner (plugin transitive)", "Lint"}; !reflect.DeepEqual(it.FailingChecks, want) {
		t.Errorf("failing = %v", it.FailingChecks)
	}
	if want := []string{"Lint"}; !reflect.DeepEqual(it.RequiredFails, want) {
		t.Errorf("required failing = %v", it.RequiredFails)
	}
	if it.Size != 8 || !reflect.DeepEqual(it.Files, []string{"a.go", "b.go"}) {
		t.Errorf("size %d files %v", it.Size, it.Files)
	}

	// More files than the page holds: the list is unknown, not partial.
	n.Changed = 300
	if it := BuildPRItem(n, "me", NewBotFilter(nil)); it.Files != nil {
		t.Errorf("partial file list kept: %v", it.Files)
	}
}

// A check that failed and passed on a later run counts as passed, as
// GitHub judges it (unbound-force#1727: a stale Name guard failure kept a
// clean, approved PR from merging). A check of the same name in another
// workflow is a different check and keeps its own verdict.
func TestRerunCheckCountsNewestRun(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 1727, "url": "u", "repository": {"nameWithOwner": "acme/r"},
		"baseRef": {"rules": {"nodes": [{"type": "REQUIRED_STATUS_CHECKS",
			"parameters": {"requiredStatusChecks": [{"context": "Name guard"}]}}]}},
		"commits": {"nodes": [{"commit": {"statusCheckRollup": {"contexts": {"nodes": [
			{"name": "Name guard", "status": "COMPLETED", "conclusion": "FAILURE", "startedAt": "2026-12-24T18:47:38Z",
				"checkSuite": {"workflowRun": {"workflow": {"name": "Name guard"}}}},
			{"name": "changes / Scope", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-12-24T18:47:37Z",
				"checkSuite": {"workflowRun": {"workflow": {"name": "CI"}}}},
			{"name": "Name guard", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-12-24T18:49:05Z",
				"checkSuite": {"workflowRun": {"workflow": {"name": "Name guard"}}}},
			{"name": "changes / Scope", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-12-24T18:47:38Z",
				"checkSuite": {"workflowRun": {"workflow": {"name": "Local CI"}}}}
		]}}}}]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter(nil))
	if it.CI != CIOK || it.RequiredCI != CIOK || len(it.FailingChecks) != 0 || len(it.RequiredFails) != 0 {
		t.Errorf("CI %v required %v failing %v required failing %v", it.CI, it.RequiredCI, it.FailingChecks, it.RequiredFails)
	}

	// The same name in another workflow failing is a real failure.
	n = prNodeFromJSON(t, `{
		"number": 2, "url": "u", "repository": {"nameWithOwner": "acme/r"},
		"commits": {"nodes": [{"commit": {"statusCheckRollup": {"contexts": {"nodes": [
			{"name": "changes / Scope", "status": "COMPLETED", "conclusion": "FAILURE", "startedAt": "2026-12-24T18:47:37Z",
				"checkSuite": {"workflowRun": {"workflow": {"name": "CI"}}}},
			{"name": "changes / Scope", "status": "COMPLETED", "conclusion": "SUCCESS", "startedAt": "2026-12-24T18:50:00Z",
				"checkSuite": {"workflowRun": {"workflow": {"name": "Local CI"}}}}
		]}}}}]}
	}`)
	if it := BuildPRItem(n, "me", NewBotFilter(nil)); it.CI != CIFail {
		t.Errorf("a failure in another workflow was hidden: CI %v", it.CI)
	}
}

func TestLatestChecks(t *testing.T) {
	at := func(s string) *time.Time {
		tm, err := time.Parse(time.RFC3339, s)
		if err != nil {
			t.Fatal(err)
		}
		return &tm
	}
	fail := checkContext{Name: "build", Status: "COMPLETED", Conclusion: "FAILURE", StartedAt: at("2026-01-01T10:00:00Z")}
	pass := checkContext{Name: "build", Status: "COMPLETED", Conclusion: "SUCCESS", StartedAt: at("2026-01-01T11:00:00Z")}
	queued := checkContext{Name: "build", Status: "QUEUED"}
	lint := checkContext{Name: "lint", Status: "COMPLETED", Conclusion: "SUCCESS", StartedAt: at("2026-01-01T09:00:00Z")}
	oldStatus := checkContext{Context: "build", State: "FAILURE", CreatedAt: at("2026-01-01T12:00:00Z")}
	newStatus := checkContext{Context: "build", State: "SUCCESS", CreatedAt: at("2026-01-01T13:00:00Z")}

	cases := []struct {
		name string
		in   []checkContext
		want []checkContext
	}{
		{"nothing repeated is kept as is", []checkContext{fail, lint}, []checkContext{fail, lint}},
		{"newer run wins in either order", []checkContext{pass, lint, fail}, []checkContext{pass, lint}},
		{"a re-run not started yet is newest", []checkContext{pass, queued}, []checkContext{queued}},
		{"a queued run stays over a later finished entry", []checkContext{queued, fail}, []checkContext{queued}},
		{"status contexts by created time", []checkContext{newStatus, oldStatus}, []checkContext{newStatus}},
		{"a status and a run of one name are separate", []checkContext{fail, newStatus}, []checkContext{fail, newStatus}},
		{"no times: the later entry wins", []checkContext{{Name: "x", Status: "QUEUED"}, {Name: "x", Status: "IN_PROGRESS"}},
			[]checkContext{{Name: "x", Status: "IN_PROGRESS"}}},
	}
	for _, c := range cases {
		if got := latestChecks(c.in); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %+v", c.name, got)
		}
	}
}

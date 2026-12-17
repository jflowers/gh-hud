package model

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

// prWithChecks is a PR into a branch whose rules require "test" (by
// ruleset) and "lint" (by classic protection), with the given check
// contexts on its head.
func prWithChecks(t *testing.T, contexts string, more bool) prNode {
	t.Helper()
	next := "false"
	if more {
		next = "true"
	}
	return prNodeFromJSON(t, `{
		"number": 7, "url": "u", "repository": {"nameWithOwner": "acme/r"},
		"baseRef": {
			"branchProtectionRule": {"requiredStatusCheckContexts": ["lint"]},
			"rules": {"nodes": [{"type": "REQUIRED_STATUS_CHECKS",
				"parameters": {"requiredStatusChecks": [{"context": "test"}]}}]}
		},
		"commits": {"nodes": [{"commit": {"statusCheckRollup": {"contexts": {
			"pageInfo": {"hasNextPage": `+next+`}, "nodes": [`+contexts+`]}}}}]}
	}`)
}

func TestRequiredChecksAsAMergeCountsThem(t *testing.T) {
	const (
		testOK      = `{"name": "test", "status": "COMPLETED", "conclusion": "SUCCESS"}`
		testRunning = `{"name": "test", "status": "IN_PROGRESS"}`
		testFailed  = `{"name": "test", "status": "COMPLETED", "conclusion": "FAILURE"}`
		lintOK      = `{"context": "lint", "state": "SUCCESS"}`
		e2eFailed   = `{"name": "e2e", "status": "COMPLETED", "conclusion": "FAILURE"}`
		e2eRunning  = `{"name": "e2e", "status": "QUEUED"}`
	)
	for _, tc := range []struct {
		name     string
		contexts string
		more     bool
		required CIState
		missing  []string
		running  int
		settled  bool
		detail   string
	}{
		{"all required passed", testOK + "," + lintOK, false, CIOK, nil, 0, true, "required checks passed"},
		{"only an unrequired check failed", testOK + "," + lintOK + "," + e2eFailed, false, CIOK, nil, 0, true, "others failed: e2e"},
		{"an unrequired check still running", testOK + "," + lintOK + "," + e2eRunning, false, CIOK, nil, 1, false, "1 check(s) still running"},
		{"a required check hasn't appeared", testOK, false, CIPending, []string{"lint"}, 0, false, "not started yet: lint"},
		{"past the first page nothing counts as missing", testOK, true, CIOK, nil, 0, true, "required checks passed"},
		{"a required check running", testRunning + "," + lintOK, false, CIPending, nil, 1, false, "a required check is running"},
		{"a required check failed", testFailed + "," + lintOK, false, CIFail, nil, 0, false, "required check failed: test"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			it := BuildPRItem(prWithChecks(t, tc.contexts, tc.more), "me", NewBotFilter(nil))
			if it.RequiredCI != tc.required || !reflect.DeepEqual(it.MissingChecks, tc.missing) || it.ChecksRunning != tc.running {
				t.Errorf("required %v missing %v running %d; want %v %v %d",
					it.RequiredCI, it.MissingChecks, it.ChecksRunning, tc.required, tc.missing, tc.running)
			}
			r := it.ChecksRule()
			if r.Met != tc.settled || it.ChecksSettled() != tc.settled || !strings.Contains(r.Detail, tc.detail) {
				t.Errorf("rule %+v, want met %v with %q", r, tc.settled, tc.detail)
			}
		})
	}

	// Without required checks every check counts, as before.
	it := Item{Kind: KindPR, CI: CIFail}
	if r := it.ChecksRule(); r.Met || r.Text != "CI passed, or it has no checks" {
		t.Errorf("no required checks, CI failed: %+v", r)
	}
	if it.CI = CINone; !it.ChecksSettled() {
		t.Error("no checks at all should be settled")
	}
}

func TestMyStandingChanges(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 9, "url": "u", "repository": {"nameWithOwner": "acme/r"},
		"author": {"login": "ella"}, "headRefOid": "bbbbbbbbbb", "reviewDecision": "CHANGES_REQUESTED",
		"reviews": {"nodes": [
			{"state": "APPROVED", "author": {"login": "me"}, "commit": {"oid": "0000000000"}},
			{"state": "CHANGES_REQUESTED", "author": {"login": "me"}, "commit": {"oid": "aaaaaaaaaa"}},
			{"state": "COMMENTED", "author": {"login": "me"}, "commit": {"oid": "bbbbbbbbbb"}},
			{"state": "APPROVED", "author": {"login": "wayne"}, "commit": {"oid": "bbbbbbbbbb"}}
		]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter(nil))
	if it.MyApprovedAt != "" {
		t.Errorf("a change request stands, yet approved at %q", it.MyApprovedAt)
	}
	if it.MyChangesAt != "aaaaaaaaaa" || !it.MyChangesDue() {
		t.Errorf("a comment after my change request leaves it standing: at %q, due %v", it.MyChangesAt, it.MyChangesDue())
	}
	// No new commits since: nothing for me to look at again.
	it.HeadOID = "aaaaaaaaaa"
	if it.MyChangesDue() {
		t.Error("due with the head still on the commit I reviewed")
	}
	// GitHub doesn't count it (say, dismissed): it holds nothing up.
	it.HeadOID, it.ReviewDecision = "bbbbbbbbbb", "REVIEW_REQUIRED"
	if it.MyChangesDue() {
		t.Error("due though GitHub's decision isn't changes requested")
	}
	// A later approval of mine replaces it.
	n.Reviews.Nodes = append(n.Reviews.Nodes, reviewNode{State: "APPROVED", Author: author{Login: "me"}})
	if at := BuildPRItem(n, "me", NewBotFilter(nil)).MyChangesAt; at != "" {
		t.Errorf("approved since, still standing at %q", at)
	}
}

func TestMyStandingApproval(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 9, "url": "u", "repository": {"nameWithOwner": "acme/r"},
		"author": {"login": "ella"}, "headRefOid": "bbbbbbbbbb",
		"reviews": {"nodes": [
			{"state": "CHANGES_REQUESTED", "author": {"login": "me"}, "commit": {"oid": "0000000000"}},
			{"state": "APPROVED", "author": {"login": "Me"}, "commit": {"oid": "bbbbbbbbbb"}},
			{"state": "COMMENTED", "author": {"login": "me"}, "commit": {"oid": "cccccccccc"}},
			{"state": "CHANGES_REQUESTED", "author": {"login": "wayne"}, "commit": {"oid": "bbbbbbbbbb"}}
		]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter(nil))
	if it.MyApprovedAt != "bbbbbbbbbb" || !it.MyApprovalStands() {
		t.Errorf("a comment after my approval leaves it standing: at %q, stands %v", it.MyApprovedAt, it.MyApprovalStands())
	}
	if it.MyChangesAt != "" {
		t.Errorf("an approval stands, yet changes at %q", it.MyChangesAt)
	}
	// New commits since: the approval is of an older head.
	it.HeadOID = "dddddddddd"
	if it.MyApprovalStands() {
		t.Error("stands with the head moved on")
	}
	// A later change request of mine replaces it.
	n.Reviews.Nodes = append(n.Reviews.Nodes, reviewNode{State: "CHANGES_REQUESTED", Author: author{Login: "me"}})
	if at := BuildPRItem(n, "me", NewBotFilter(nil)).MyApprovedAt; at != "" {
		t.Errorf("changes requested since, approval still standing at %q", at)
	}
	// No login: nothing is mine.
	if at := BuildPRItem(n, "", NewBotFilter(nil)).MyApprovedAt; at != "" {
		t.Errorf("no login, approved at %q", at)
	}
}

// fullsend-ai/fullsend#9265: someone else approved after the author's
// side pushed, so the author didn't act last, but my change request on an
// older commit still blocks the merge. My review is what it waits on.
func TestReviewQueueTakesAPRMyChangeRequestHolds(t *testing.T) {
	bots := NewBotFilter(nil)
	it := Item{
		Kind: KindPR, Author: "ella", CI: CIOK, Merge: " ", UpdatedAt: time.Now().Add(-time.Hour),
		WaitingOn: "", LastActor: "wayne",
		ReviewDecision: "CHANGES_REQUESTED", MyChangesAt: "c3e5230aaaa", HeadOID: "f43ef02bbbb",
	}
	if !it.ReviewQueueReady("me", 48*time.Hour, bots) {
		t.Errorf("not queue-ready: %+v", it.ReviewQueueRules("me", 48*time.Hour, bots, time.Now()))
	}
	rs := it.ReviewQueueRules("me", 48*time.Hour, bots, time.Now())
	last := rs[len(rs)-1]
	if !last.Met || !strings.Contains(last.Detail, "c3e5230") || !strings.Contains(last.Detail, "f43ef02") {
		t.Errorf("turn rule = %+v", last)
	}
	it.HeadOID = it.MyChangesAt
	if it.ReviewQueueReady("me", 48*time.Hour, bots) {
		t.Error("queue-ready with no commits since my change request")
	}
}

func TestMyMaintainerReadyGoesByGitHubsDecision(t *testing.T) {
	base := Item{
		Kind: KindPR, Cats: CatMy, CI: CIOK, Merge: " ", Review: " ",
		ReviewDecision: "REVIEW_REQUIRED", MergeState: "BLOCKED",
		ChecksRequired: true, RequiredCI: CIOK,
	}
	for _, tc := range []struct {
		name  string
		mutae func(*Item)
		want  bool
	}{
		{"blocked only on a required review", func(*Item) {}, true},
		{"a reviewer commented after me", func(i *Item) { i.WaitingOn = "me" }, true},
		{"one approval of two", func(i *Item) { i.Review = "✅" }, true},
		{"an unrequired check failed", func(i *Item) { i.CI = CIFail; i.FailingChecks = []string{"e2e"} }, true},
		{"a check still running", func(i *Item) { i.ChecksRunning = 1 }, false},
		{"a required check not started", func(i *Item) { i.MissingChecks = []string{"lint"}; i.RequiredCI = CIPending }, false},
		{"a required check failed", func(i *Item) { i.RequiredCI = CIFail }, false},
		{"approved", func(i *Item) { i.ReviewDecision = "APPROVED" }, false},
		{"changes requested", func(i *Item) { i.ReviewDecision = "CHANGES_REQUESTED" }, false},
		{"blocked by something else", func(i *Item) { i.MergeState = "BEHIND" }, false},
		{"unresolved threads", func(i *Item) { i.Thread, i.ThreadsRequired = 1, true }, false},
		{"unresolved threads the rules don't hold on", func(i *Item) { i.Thread = 1 }, true},
		{"draft", func(i *Item) { i.Draft = true }, false},
		{"no required reviews, I acted last", func(i *Item) { i.ReviewDecision, i.MergeState, i.WaitingOn = "", "CLEAN", "them" }, true},
		{"no required reviews, they acted last", func(i *Item) { i.ReviewDecision, i.WaitingOn = "", "me" }, false},
	} {
		it := base
		tc.mutae(&it)
		if got := it.MyMaintainerReady(); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

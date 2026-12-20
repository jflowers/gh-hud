package model

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

func TestMyMaintainerReady(t *testing.T) {
	base := Item{
		Kind:      KindPR,
		Cats:      CatMy,
		Draft:     false,
		CI:        CIOK,
		Merge:     " ",
		Thread:    0,
		Review:    " ",
		WaitingOn: "them",
	}
	cases := []struct {
		name  string
		mutae func(*Item)
		want  bool
	}{
		{"ready", func(*Item) {}, true},
		{"no checks", func(i *Item) { i.CI = CINone }, true},
		{"pending ci", func(i *Item) { i.CI = CIPending }, false},
		{"failing ci", func(i *Item) { i.CI = CIFail }, false},
		{"draft", func(i *Item) { i.Draft = true }, false},
		{"conflict", func(i *Item) { i.Merge = "⚠️" }, false},
		{"unresolved threads", func(i *Item) { i.Thread, i.ThreadsRequired = 2, true }, false},
		{"an unresolved bot thread", func(i *Item) { i.BotThread, i.ThreadsRequired = 1, true }, false},
		{"unresolved threads the rules don't hold on", func(i *Item) { i.Thread = 2 }, true},
		{"approved", func(i *Item) { i.Review = "✅" }, false},
		{"waiting on me", func(i *Item) { i.WaitingOn = "me" }, false},
		{"not mine", func(i *Item) { i.Cats = CatRQ }, false},
		{"issue kind", func(i *Item) { i.Kind = KindIssue }, false},
	}
	for _, tc := range cases {
		it := base
		tc.mutae(&it)
		if got := it.MyMaintainerReady(); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestReviewQueueReady(t *testing.T) {
	bots := NewBotFilter([]string{"dependabot"})
	window := 48 * time.Hour
	base := Item{
		Kind:      KindPR,
		Author:    "someone",
		Draft:     false,
		CI:        CIOK,
		Merge:     " ",
		WaitingOn: "them",
		UpdatedAt: time.Now().Add(-1 * time.Hour),
	}
	cases := []struct {
		name  string
		mutae func(*Item)
		want  bool
	}{
		{"ready", func(*Item) {}, true},
		{"no checks", func(i *Item) { i.CI = CINone }, true},
		{"updated just now", func(i *Item) { i.UpdatedAt = time.Now() }, true},
		{"pending ci", func(i *Item) { i.CI = CIPending }, false},
		{"failing ci", func(i *Item) { i.CI = CIFail }, false},
		{"draft", func(i *Item) { i.Draft = true }, false},
		{"conflict", func(i *Item) { i.Merge = "⚠️" }, false},
		{"author acted after me", func(i *Item) { i.WaitingOn = "me" }, false},
		{"no waiting signal", func(i *Item) { i.WaitingOn = "" }, false},
		{"my own pr", func(i *Item) { i.Author = "me" }, false},
		{"chore", func(i *Item) { i.Title = "chore: bump x" }, false},
		{"scoped chore", func(i *Item) { i.Title = "chore(dewey): store learnings" }, false},
		{"breaking chore", func(i *Item) { i.Title = "chore!: drop x" }, false},
		{"chore in capitals", func(i *Item) { i.Title = "Chore: bump x" }, false},
		{"fix", func(i *Item) { i.Title = "fix: chore: x" }, true},
		{"word starting with chore", func(i *Item) { i.Title = "chores: tidy" }, true},
		{"chore without a colon", func(i *Item) { i.Title = "chore up the docs" }, true},
		{"bot author", func(i *Item) { i.Author = "dependabot[bot]" }, false},
		{"stale beyond window", func(i *Item) { i.UpdatedAt = time.Now().Add(-72 * time.Hour) }, false},
		{"issue kind", func(i *Item) { i.Kind = KindIssue }, false},
		// fullsend-ai/fullsend#10329: the author commented after my
		// approval of the head; three runs found nothing to post.
		{"my approval stands on the head", func(i *Item) { i.HeadOID, i.MyApprovedAt = "80acb2d", "80acb2d" }, false},
		{"I approved an older commit", func(i *Item) { i.HeadOID, i.MyApprovedAt = "9240cff", "80acb2d" }, true},
		{"I haven't approved", func(i *Item) { i.HeadOID = "80acb2d" }, true},
	}
	for _, tc := range cases {
		it := base
		tc.mutae(&it)
		if got := it.ReviewQueueReady("me", window, bots); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
	if (Item{}).ReviewQueueReady("", window, bots) {
		t.Error("empty me must never be queue-ready")
	}

	own := base
	own.Author, own.Repo, own.BotReviewDue, own.WaitingOn = "me", "unbound-force/dewey", true, ""
	ownCases := []struct {
		name  string
		mutae func(*Item)
		want  bool
	}{
		{"own pr in bot org", func(*Item) {}, true},
		{"waiting signal is ignored", func(i *Item) { i.WaitingOn = "me" }, true},
		{"owner case differs", func(i *Item) { i.Repo = "Unbound-Force/dewey" }, true},
		{"bot reviewed head", func(i *Item) { i.BotReviewDue = false }, false},
		{"chore", func(i *Item) { i.Title = "chore(dewey): store learnings" }, false},
		{"other org", func(i *Item) { i.Repo = "fullsend-ai/agents" }, false},
		{"draft", func(i *Item) { i.Draft = true }, false},
		{"failing ci", func(i *Item) { i.CI = CIFail }, false},
		{"conflict", func(i *Item) { i.Merge = "⚠️" }, false},
		{"stale beyond window", func(i *Item) { i.UpdatedAt = time.Now().Add(-72 * time.Hour) }, false},
	}
	for _, tc := range ownCases {
		it := own
		tc.mutae(&it)
		if got := it.ReviewQueueReady("me", window, bots); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestMarkReady(t *testing.T) {
	bots := NewBotFilter(nil)
	items := []Item{
		{Kind: KindPR, Cats: CatMy, Author: "me", CI: CIOK, Merge: " ", WaitingOn: "them"},                           // ready
		{Kind: KindPR, Cats: CatRQ, Author: "other", CI: CIOK, Merge: " ", WaitingOn: "them", UpdatedAt: time.Now()}, // queued
		{Kind: KindPR, Cats: CatMy | CatRQ, CI: CIFail, WaitingOn: "them"},                                           // neither
		{Kind: KindIssue, Cats: CatISS, WaitingOn: "them"},                                                           // not a PR
	}
	markReady(items, "me", 48*time.Hour, bots, config.TaskConfig{})
	if items[0].Cats&CatReady == 0 {
		t.Errorf("my ready PR should get CatReady, got %s", items[0].Cats)
	}
	if items[0].Cats&CatQueue != 0 {
		t.Errorf("my own PR must not enter the queue, got %s", items[0].Cats)
	}
	if items[1].Cats&CatQueue == 0 {
		t.Errorf("review-requested foreign PR should get CatQueue, got %s", items[1].Cats)
	}
	if items[1].Cats&CatRQ == 0 {
		t.Errorf("markReady must not clear existing section bits, got %s", items[1].Cats)
	}
	if items[2].Cats&(CatReady|CatQueue) != 0 {
		t.Errorf("failing PR must not be ready or queued, got %s", items[2].Cats)
	}
	if items[3].Cats&CatReady != 0 {
		t.Errorf("issue must not be marked ready, got %s", items[3].Cats)
	}
}

func TestBotReviewDue(t *testing.T) {
	review := func(login, oid string) string {
		return `{"author":{"login":"` + login + `"},"commit":{"oid":"` + oid + `"}}`
	}
	// at is a review at 10:mm on Nov 14.
	at := func(login, state, oid string, mm int) string {
		commit := "null"
		if oid != "" {
			commit = `{"oid":"` + oid + `"}`
		}
		return fmt.Sprintf(`{"author":{"login":%q},"state":%q,"submittedAt":"2026-11-14T10:%02d:00Z","commit":%s}`, login, state, mm, commit)
	}
	cases := []struct {
		name    string
		reviews string
		want    bool
	}{
		{"no reviews", ``, true},
		{"reviewed head", review("uf-divisor", "head"), false},
		{"login case differs", review("UF-Divisor", "head"), false},
		{"reviewed an older commit", review("uf-divisor", "old"), true},
		{"someone else reviewed head", review("jflowers", "head"), true},
		{"older then head", review("uf-divisor", "old") + "," + review("uf-divisor", "head"), false},
		{"review without a commit", `{"author":{"login":"uf-divisor"},"commit":null}`, true},
		// Changes requested on the head commit, then answered without a push.
		{"changes requested, not answered", at("uf-divisor", "CHANGES_REQUESTED", "head", 10), false},
		{"changes requested, then my replies", at("uf-divisor", "CHANGES_REQUESTED", "head", 10) + "," + at("me", "COMMENTED", "", 11), true},
		{"my replies came before it", at("me", "COMMENTED", "", 9) + "," + at("uf-divisor", "CHANGES_REQUESTED", "head", 10), false},
		{"someone else replied", at("uf-divisor", "CHANGES_REQUESTED", "head", 10) + "," + at("other", "COMMENTED", "", 11), false},
		{"re-reviewed after my replies", at("uf-divisor", "CHANGES_REQUESTED", "head", 10) + "," + at("me", "COMMENTED", "", 11) + "," + at("uf-divisor", "CHANGES_REQUESTED", "head", 12), false},
		{"approved, then I commented", at("uf-divisor", "APPROVED", "head", 10) + "," + at("me", "COMMENTED", "", 11), false},
	}
	cases = append(cases, struct {
		name    string
		reviews string
		want    bool
	}{"changes requested, then my comment", at("uf-divisor", "CHANGES_REQUESTED", "head", 10) + `]},"comments":{"nodes":[{"author":{"login":"me"},"createdAt":"2026-11-14T10:20:00Z"}`, true})
	for _, tc := range cases {
		var n prNode
		raw := `{"headRefOid":"head","reviews":{"nodes":[` + tc.reviews + `]}}`
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := BuildPRItem(n, "me", NewBotFilter(nil)).BotReviewDue; got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
}

func TestBuildPRItemAutoMergeFields(t *testing.T) {
	raw := `{"id":"PR_1","headRefOid":"abc","mergeStateStatus":"BLOCKED","reviewDecision":"REVIEW_REQUIRED",
		"autoMergeRequest":{"enabledAt":"2026-11-07T00:00:00Z"},"labels":{"nodes":[{"name":"hold"}]},
		"repository":{"nameWithOwner":"o/r","autoMergeAllowed":true}}`
	var n prNode
	if err := json.Unmarshal([]byte(raw), &n); err != nil {
		t.Fatal(err)
	}
	it := BuildPRItem(n, "me", NewBotFilter(nil))
	if it.NodeID != "PR_1" || it.HeadOID != "abc" || it.MergeState != "BLOCKED" || it.ReviewDecision != "REVIEW_REQUIRED" ||
		!it.AutoMergeOn || !it.AutoMergeAllowed || len(it.Labels) != 1 || it.Labels[0] != "hold" {
		t.Errorf("item = %+v", it)
	}

	var bare prNode
	if err := json.Unmarshal([]byte(`{"reviewDecision":null,"autoMergeRequest":null}`), &bare); err != nil {
		t.Fatal(err)
	}
	if it := BuildPRItem(bare, "me", NewBotFilter(nil)); it.ReviewDecision != "" || it.AutoMergeOn {
		t.Errorf("item = %+v", it)
	}
}

func TestBuildPRItemMergeQueue(t *testing.T) {
	build := func(raw string) Item {
		t.Helper()
		var n prNode
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		return BuildPRItem(n, "me", NewBotFilter(nil))
	}
	rules := `"baseRef":{"rules":{"nodes":[{"type":"MERGE_QUEUE","parameters":{"mergeMethod":"MERGE"}}]}}`
	queued := build(`{"headRefOid":"abc","isMergeQueueEnabled":true,` + rules + `,"mergeQueueEntry":{"position":3},
		"queueEvents":{"nodes":[{}]}}`)
	if !queued.MergeQueue || queued.QueueMethod != "MERGE" || !queued.InMergeQueue || queued.QueuePosition != 3 || queued.QueueLeft != "" {
		t.Errorf("queued = %+v", queued)
	}
	none := build(`{"headRefOid":"abc"}`)
	if none.MergeQueue || none.InMergeQueue || none.QueueMethod != "" || none.QueueLeft != "" {
		t.Errorf("no queue = %+v", none)
	}
	left := func(reason, oid string) string {
		return build(`{"headRefOid":"abc","isMergeQueueEnabled":true,"queueEvents":{"nodes":[{"reason":"` + reason +
			`","beforeCommit":{"oid":"` + oid + `"}}]}}`).QueueLeft
	}
	if got := left("failed_checks", "abc"); got != "failed_checks" {
		t.Errorf("left on this head = %q", got)
	}
	if got := left("failed_checks", "older"); got != "" {
		t.Errorf("left before a push = %q", got)
	}
	noCommit := func(removed, committed string) string {
		return build(`{"headRefOid":"abc","isMergeQueueEnabled":true,
			"recentCommits":{"nodes":[{"commit":{"committedDate":"` + committed + `"}}]},
			"queueEvents":{"nodes":[{"reason":"manual","createdAt":"` + removed + `","beforeCommit":null}]}}`).QueueLeft
	}
	if got := noCommit("2026-12-07T12:00:00Z", "2026-12-07T11:00:00Z"); got != "manual" {
		t.Errorf("removed after the head, commit unknown = %q", got)
	}
	if got := noCommit("2026-12-07T10:00:00Z", "2026-12-07T11:00:00Z"); got != "" {
		t.Errorf("removed before the head, commit unknown = %q", got)
	}
	if got := left("merged", "abc"); got != "" {
		t.Errorf("merged = %q", got)
	}
	if got := (Item{QueueLeft: "merge_conflict"}).QueueLeftReason(); got != "merge conflict" {
		t.Errorf("reason = %q", got)
	}
}

func TestRequiredReviews(t *testing.T) {
	for raw, want := range map[string]int{
		`{}`:                                 0,
		`{"baseRef":null}`:                   0,
		`{"baseRef":{"rules":{"nodes":[]}}}`: 0,
		`{"baseRef":{"branchProtectionRule":{"requiresApprovingReviews":true,"requiredApprovingReviewCount":1}}}`:                                                                                             1,
		`{"baseRef":{"branchProtectionRule":{"requiresApprovingReviews":false,"requiredApprovingReviewCount":2}}}`:                                                                                            0,
		`{"baseRef":{"rules":{"nodes":[{"type":"PULL_REQUEST","parameters":{"requiredApprovingReviewCount":0}},{"type":"DELETION","parameters":null}]}}}`:                                                     0,
		`{"baseRef":{"rules":{"nodes":[{"type":"PULL_REQUEST","parameters":{"requiredApprovingReviewCount":2}}]}}}`:                                                                                           2,
		`{"baseRef":{"branchProtectionRule":{"requiresApprovingReviews":true,"requiredApprovingReviewCount":1},"rules":{"nodes":[{"type":"PULL_REQUEST","parameters":{"requiredApprovingReviewCount":2}}]}}}`: 2,
	} {
		var n prNode
		if err := json.Unmarshal([]byte(raw), &n); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		if got := BuildPRItem(n, "me", NewBotFilter(nil)).RequiredReviews; got != want {
			t.Errorf("%s: got %d want %d", raw, got, want)
		}
	}
}

func TestReviewQueueReadyDependabot(t *testing.T) {
	bots := NewBotFilter([]string{"dependabot"})
	window := 48 * time.Hour
	dep := Item{
		Kind: KindPR, Author: "dependabot", Repo: "unbound-force/unbound-force",
		Title: "chore(deps): bump x from 1.0.0 to 2.0.0", CI: CIOK, Merge: " ",
		BotReviewDue: true, AutoMergeOn: true, AutoMergeBy: "github-actions", UpdatedAt: time.Now().Add(-time.Hour),
	}
	cases := []struct {
		name  string
		mutae func(*Item)
		want  bool
	}{
		{"dependabot in bot org", func(*Item) {}, true},
		{"not armed", func(i *Item) { i.AutoMergeOn = false }, false},
		{"armed by hand", func(i *Item) { i.AutoMergeBy = "jflowers" }, false},
		{"armed by ship, rest login", func(i *Item) { i.AutoMergeBy = "app/github-actions" }, true},
		{"rest login", func(i *Item) { i.Author = "dependabot[bot]" }, true},
		{"ci title", func(i *Item) { i.Title = "ci(deps): bump actions/setup-go" }, true},
		{"bot reviewed head", func(i *Item) { i.BotReviewDue = false }, false},
		{"other org", func(i *Item) { i.Repo = "fullsend-ai/coverport" }, false},
		{"pending ci", func(i *Item) { i.CI = CIPending }, false},
		{"conflict", func(i *Item) { i.Merge = "⚠️" }, false},
		{"another bot", func(i *Item) { i.Author = "renovate" }, false},
	}
	for _, tc := range cases {
		it := dep
		tc.mutae(&it)
		if got := it.ReviewQueueReady("me", window, bots); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
	if dep.IsChore() {
		t.Error("a Dependabot PR must not count as a chore")
	}
	if !(Item{Kind: KindPR, Author: "me", Title: dep.Title}).IsChore() {
		t.Error("my chore(deps) PR is still a chore")
	}
	distill := Item{Kind: KindPR, Author: "me", Title: "dewey-distill: gh-cli", HeadBranch: "dewey-distill/gh-cli-1a2b3c4d"}
	if !distill.IsChore() || distill.ReviewQueueReady("me", window, bots) {
		t.Error("a Dewey distill PR must be a chore that never queues for review")
	}
	if (Item{Kind: KindPR, Author: "me", Title: "feat: x", HeadBranch: "feat/dewey-distill"}).IsChore() {
		t.Error("a feature branch merely naming dewey-distill counted as a chore")
	}
}

func TestDependabotSettled(t *testing.T) {
	dep := Item{
		Kind: KindPR, Author: "dependabot[bot]", Repo: "jflowers/gh-hud",
		AutoMergeOn: true, CI: CIPending, Merge: " ", Cats: CatRQ,
	}
	cases := []struct {
		name   string
		mutate func(*Item)
		want   bool
	}{
		{"armed, no review needed", func(*Item) {}, true},
		{"not armed", func(i *Item) { i.AutoMergeOn = false }, false},
		{"ci failed", func(i *Item) { i.CI = CIFail }, false},
		{"conflict", func(i *Item) { i.Merge = "⚠️" }, false},
		{"needs approval", func(i *Item) { i.RequiredReviews = 1; i.ReviewDecision = "REVIEW_REQUIRED" }, false},
		{"approved", func(i *Item) { i.RequiredReviews = 1; i.ReviewDecision = "APPROVED" }, true},
		{"not dependabot", func(i *Item) { i.Author = "someone" }, false},
	}
	for _, tc := range cases {
		it := dep
		tc.mutate(&it)
		if got := it.DependabotSettled(); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
	items := []Item{dep}
	markReady(items, "me", time.Hour, NewBotFilter(nil), config.TaskConfig{})
	if items[0].Cats&CatRQ != 0 {
		t.Error("a settled Dependabot PR should leave review-requested")
	}
}

func TestMarkReadyQueueScope(t *testing.T) {
	bots := NewBotFilter(nil)
	pr := func(repo string) Item {
		return Item{Kind: KindPR, Repo: repo, Author: "other", CI: CIOK, Merge: " ", WaitingOn: "them", UpdatedAt: time.Now()}
	}
	ask := &ReviewAsk{By: "maint", Role: "maintain", At: time.Now().Add(-time.Hour)}
	asked := func(repo string) Item {
		it := pr(repo)
		it.WaitingOn = "me" // the asker, not the author, acted last
		it.ReviewAsk = ask
		return it
	}
	items := []Item{pr("fullsend-ai/fullsend"), pr("fullsend-ai/rfe-creator"), asked("fullsend-ai/rfe-creator"), asked("fullsend-ai/excluded")}
	// auto is off on purpose: the Queue holds what review would take,
	// asked or not, and auto only decides whether it drains by itself
	// (dispatch's autoWants). An asked PR waits for you like any other.
	review := config.TaskConfig{Repos: []string{"fullsend-ai/fullsend"}, ExcludeRepos: []string{"fullsend-ai/excluded"}}
	markReady(items, "me", 48*time.Hour, bots, review)
	if items[0].Cats&CatQueue == 0 {
		t.Errorf("in-scope PR should be queued, got %s", items[0].Cats)
	}
	if items[1].Cats&CatQueue != 0 {
		t.Errorf("PR outside [dispatch.review]'s scope must not be queued, got %s", items[1].Cats)
	}
	if items[2].Cats&CatQueue == 0 {
		t.Errorf("a PR someone asked me to review should be queued outside the scope, got %s", items[2].Cats)
	}
	if items[3].Cats&CatQueue != 0 {
		t.Errorf("exclude_repos must hold even when asked, got %s", items[3].Cats)
	}
}

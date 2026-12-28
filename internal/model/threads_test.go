package model

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// A thread whose last comment is mine has been answered: it still counts as
// unresolved, but not as one to answer.
func TestThreadsAnswered(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 205, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
		"reviewThreads": {"nodes": [
			{"isResolved": false, "comments": {"nodes": [{"author": {"login": "reviewer"}}]},
				"last": {"nodes": [{"author": {"login": "me"}}]}},
			{"isResolved": false, "comments": {"nodes": [{"author": {"login": "reviewer"}}]},
				"last": {"nodes": [{"author": {"login": "reviewer"}}]}},
			{"isResolved": true, "comments": {"nodes": [{"author": {"login": "reviewer"}}]},
				"last": {"nodes": [{"author": {"login": "reviewer"}}]}},
			{"isResolved": false, "comments": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]}}
		]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter([]string{"qodo"}))
	if it.Thread != 2 || it.ThreadOpen != 1 || it.BotThread != 1 {
		t.Errorf("Thread %d, ThreadOpen %d, BotThread %d; want 2, 1, 1", it.Thread, it.ThreadOpen, it.BotThread)
	}
}

// More threads than the query reads: the count may be short, so the item
// says so and, where the rules require resolved threads, doesn't look
// clear to merge.
func TestThreadsMore(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 206, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
		"baseRef": {"rules": {"nodes": [{"type": "PULL_REQUEST", "parameters": {"requiredReviewThreadResolution": true}}]}},
		"reviewThreads": {"pageInfo": {"hasPreviousPage": true}, "nodes": [
			{"isResolved": true, "comments": {"nodes": [{"author": {"login": "reviewer"}}]},
				"last": {"nodes": [{"author": {"login": "reviewer"}}]}}
		]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter(nil))
	if it.Thread != 0 || !it.ThreadsMore || it.ThreadsClear() {
		t.Errorf("Thread %d, ThreadsMore %v, ThreadsClear %v; want 0, true, false", it.Thread, it.ThreadsMore, it.ThreadsClear())
	}
	n.Threads.PageInfo.HasPreviousPage = false
	if it := BuildPRItem(n, "me", NewBotFilter(nil)); it.ThreadsMore || !it.ThreadsClear() {
		t.Errorf("all threads read: ThreadsMore %v, ThreadsClear %v", it.ThreadsMore, it.ThreadsClear())
	}
}

// A bot's thread is still to answer unless it's outdated or my reply is
// its last word.
func TestBotThreadsOpen(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 207, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
		"reviewThreads": {"nodes": [
			{"isResolved": false, "comments": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]}},
			{"isResolved": false, "isOutdated": true, "comments": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]}},
			{"isResolved": false, "comments": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "me"}}]}},
			{"isResolved": true, "comments": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "qodo-merge[bot]"}}]}}
		]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter([]string{"qodo"}))
	if it.BotThread != 3 || it.BotThreadOpen != 1 || it.Thread != 0 {
		t.Errorf("BotThread %d, BotThreadOpen %d, Thread %d; want 3, 1, 0", it.BotThread, it.BotThreadOpen, it.Thread)
	}
}

// A review bot that posts its review-resolve marker as a thread's last word
// has closed its own finding, even if the thread stays unresolved on GitHub
// (fullsend-ai/experiments#72). The marker from anyone else doesn't count.
func TestBotThreadResolvedByBot(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 209, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
		"reviewThreads": {"nodes": [
			{"isResolved": false, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}, "body": "<!-- fullsend:review-resolve finding=f_573c800d head=abc123 -->\nResolved by the review agent. Resolving this thread."}]}},
			{"isResolved": false, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}, "body": "Still an issue: the loop never exits."}]}},
			{"isResolved": false, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "someone"}, "body": "<!-- fullsend:review-resolve finding=f_1 head=abc123 -->"}]}}
		]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter([]string{"fullsend-ai-review"}))
	if it.BotThread != 3 || it.BotThreadOpen != 2 {
		t.Errorf("BotThread %d, BotThreadOpen %d; want 3, 2", it.BotThread, it.BotThreadOpen)
	}
}

// The query reads the last comment's body, for the review-resolve marker,
// and its id, for the review reply stamp.
func TestThreadsQueryReadsLastBody(t *testing.T) {
	if !strings.Contains(threadCommentsQuery, "last: comments(last: 1) { nodes { author { login __typename } body id } }") {
		t.Error("threadCommentsQuery doesn't read the last thread comment's body and id")
	}
}

// A bot's changes-requested on the head is open until I answer it; one on
// an older commit is left to the bot's re-review. One GitHub doesn't count
// (its decision isn't changes requested) holds nothing, so it isn't open.
func TestBotChanges(t *testing.T) {
	decision := "CHANGES_REQUESTED"
	build := func(reviewOID, extra string) Item {
		n := prNodeFromJSON(t, `{
			"number": 208, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
			"headRefOid": "head", "reviewDecision": "`+decision+`",
			"reviews": {"nodes": [
				{"state": "CHANGES_REQUESTED", "author": {"login": "qodo-merge[bot]"}, "submittedAt": "2026-12-07T10:00:00Z", "commit": {"oid": "`+reviewOID+`"}}
				`+extra+`
			]}
		}`)
		return BuildPRItem(n, "me", NewBotFilter([]string{"qodo"}))
	}
	if !build("head", "").BotChanges {
		t.Error("changes requested on the head: want BotChanges")
	}
	if build("older", "").BotChanges {
		t.Error("changes requested on an older commit: want no BotChanges")
	}
	if build("head", `,{"state": "COMMENTED", "author": {"login": "me"}, "submittedAt": "2026-12-07T11:00:00Z"}`).BotChanges {
		t.Error("answered since: want no BotChanges")
	}
	if build("head", `,{"state": "APPROVED", "author": {"login": "qodo-merge[bot]"}, "submittedAt": "2026-12-07T11:00:00Z", "commit": {"oid": "head"}}`).BotChanges {
		t.Error("bot approved since: want no BotChanges")
	}
	decision = "REVIEW_REQUIRED"
	if build("head", "").BotChanges {
		t.Error("GitHub doesn't count the bot's verdict: want no BotChanges")
	}
}

// A long-lived PR's open findings are its newest threads: the query reads
// the newest 50 and says when older ones are left out, so 137 resolved
// threads can't hide the 3 open ones behind them.
func TestThreadsQueryReadsNewest(t *testing.T) {
	for _, want := range []string{"reviewThreads(last: 50)", "pageInfo { hasPreviousPage startCursor }"} {
		if !strings.Contains(prFields, want) {
			t.Errorf("prFields lacks %q", want)
		}
	}
}

// Where the base branch's rules require resolved threads, every unresolved
// thread holds the merge, a bot's or an answered one too; elsewhere none
// does (fullsend-ai/experiments#72). The done ones are left to resolve.
func TestThreadsHoldTheMergeAsGitHubDoes(t *testing.T) {
	const threads = `"reviewThreads": {"nodes": [
			{"id": "T_answered", "isResolved": false, "comments": {"nodes": [{"author": {"login": "reviewer"}}]},
				"last": {"nodes": [{"author": {"login": "me"}, "body": "Fixed in abc."}]}},
			{"id": "T_botfixed", "isResolved": false, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}, "body": "<!-- fullsend:review-resolve finding=f_1 head=abc -->"}]}},
			{"id": "T_botoutdated", "isResolved": true, "isOutdated": true, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}, "body": "finding"}]}},
			{"id": "T_stale", "isResolved": false, "isOutdated": true, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}, "body": "finding"}]}},
			{"id": "T_botopen", "isResolved": false, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}, "body": "finding"}]}},
			{"id": "T_humanopen", "isResolved": false, "isOutdated": true, "comments": {"nodes": [{"author": {"login": "reviewer"}}]},
				"last": {"nodes": [{"author": {"login": "reviewer"}, "body": "why?"}]}}
		]}`
	bots := NewBotFilter([]string{"fullsend-ai-review"})
	for _, tc := range []struct {
		name, base string
		required   bool
	}{
		{"ruleset", `"baseRef": {"rules": {"nodes": [{"type": "PULL_REQUEST", "parameters": {"requiredApprovingReviewCount": 1, "requiredReviewThreadResolution": true}}]}}`, true},
		{"classic protection", `"baseRef": {"branchProtectionRule": {"requiresApprovingReviews": true, "requiredApprovingReviewCount": 1, "requiresConversationResolution": true}}`, true},
		{"not required", `"baseRef": {"rules": {"nodes": [{"type": "PULL_REQUEST", "parameters": {"requiredApprovingReviewCount": 1}}]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := prNodeFromJSON(t, `{"number": 72, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"}, `+tc.base+`, `+threads+`}`)
			it := BuildPRItem(n, "me", bots)
			if it.ThreadsRequired != tc.required || it.ThreadsClear() == tc.required {
				t.Errorf("required %v clear %v; want required %v", it.ThreadsRequired, it.ThreadsClear(), tc.required)
			}
			if got := strings.Join(it.DoneThreads, ","); got != "T_answered,T_botfixed,T_stale" {
				t.Errorf("DoneThreads %s", got)
			}
		})
	}
}

// With every thread resolved, a base that requires it is clear.
func TestThreadsClearWhenAllResolved(t *testing.T) {
	it := Item{ThreadsRequired: true}
	if !it.ThreadsClear() {
		t.Error("no threads: not clear")
	}
	it.BotThread = 1
	if it.ThreadsClear() {
		t.Error("a bot thread holds a merge that requires resolved threads")
	}
}

// A review bot's thread whose last word is fullsend's fix agent replying
// needs_human is one fullsend left to a person: gh-hud keeps its id. Fixed
// and declined replies, and the marker on a person's thread, aren't.
func TestNeedsHumanThreads(t *testing.T) {
	const nh = "<!-- fullsend:fix-reply finding=f_9 disposition=needs_human head=abc -->\nThis needs a maintainer."
	n := prNodeFromJSON(t, `{
		"number": 210, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "fullsend-ai-coder[bot]"},
		"reviewThreads": {"nodes": [
			{"id": "RT_1", "isResolved": false, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-coder[bot]"}, "body": `+jsonString(nh)+`}]}},
			{"id": "RT_2", "isResolved": false, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-coder[bot]"}, "body": "<!-- fullsend:fix-reply finding=f_2 disposition=declined head=abc -->"}]}},
			{"id": "RT_3", "isResolved": false, "comments": {"nodes": [{"author": {"login": "alice"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-coder[bot]"}, "body": `+jsonString(nh)+`}]}},
			{"id": "RT_4", "isResolved": true, "comments": {"nodes": [{"author": {"login": "fullsend-ai-review[bot]"}}]},
				"last": {"nodes": [{"author": {"login": "fullsend-ai-coder[bot]"}, "body": `+jsonString(nh)+`}]}}
		]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter([]string{"fullsend-ai-review"}))
	if len(it.NeedsHumanThreads) != 1 || it.NeedsHumanThreads[0] != "RT_1" {
		t.Errorf("NeedsHumanThreads = %v; want [RT_1]", it.NeedsHumanThreads)
	}
	if FixReplyFinding(nh) != "f_9" || !NeedsHumanReply(nh) || NeedsHumanReply("disposition=needs_human") {
		t.Error("fix-reply marker misread")
	}
}

func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// A PR with more threads than the query reads is read back to its oldest:
// all resolved, it reads clear; an open one back there holds it; a page
// that fails leaves it ThreadsMore.
func TestOlderThreads(t *testing.T) {
	build := func() prNode {
		return prNodeFromJSON(t, `{
			"number": 1677, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
			"baseRef": {"rules": {"nodes": [{"type": "PULL_REQUEST", "parameters": {"requiredReviewThreadResolution": true}}]}},
			"reviewThreads": {"pageInfo": {"hasPreviousPage": true, "startCursor": "c50"}, "nodes": [
				{"id": "new", "isResolved": true, "comments": {"nodes": [{"author": {"login": "reviewer"}}]}}
			]}
		}`)
	}
	thread := func(id string, resolved bool) threadNode {
		var th threadNode
		th.ID, th.IsResolved = id, resolved
		th.Comments.Nodes = append(th.Comments.Nodes, struct {
			Author threadAuthor `json:"author"`
		}{threadAuthor{Login: "reviewer"}})
		return th
	}
	pages := func(oldOpen bool) func(owner, name string, num int, before string) (threadPage, error) {
		return func(owner, name string, num int, before string) (threadPage, error) {
			var pg threadPage
			if owner != "acme" || name != "r" || num != 1677 {
				t.Errorf("read %s/%s#%d", owner, name, num)
			}
			switch before {
			case "c50":
				pg.Nodes = []threadNode{thread("mid", true)}
				pg.PageInfo.HasPreviousPage, pg.PageInfo.StartCursor = true, "c150"
			case "c150":
				pg.Nodes = []threadNode{thread("old", !oldOpen)}
			default:
				t.Errorf("read before %q", before)
			}
			return pg, nil
		}
	}

	nodes := []prNode{build()}
	readOlderThreads(nodes, pages(false))
	it := BuildPRItem(nodes[0], "me", NewBotFilter(nil))
	if it.ThreadsMore || !it.ThreadsClear() {
		t.Errorf("all resolved: ThreadsMore %v, ThreadsClear %v; want false, true", it.ThreadsMore, it.ThreadsClear())
	}
	var ids []string
	for _, th := range nodes[0].Threads.Nodes {
		ids = append(ids, th.ID)
	}
	if got := strings.Join(ids, ","); got != "old,mid,new" {
		t.Errorf("threads %s; want old,mid,new", got)
	}

	nodes = []prNode{build()}
	readOlderThreads(nodes, pages(true))
	if it := BuildPRItem(nodes[0], "me", NewBotFilter(nil)); it.Thread != 1 || it.ThreadsClear() {
		t.Errorf("an old one open: Thread %d, ThreadsClear %v; want 1, false", it.Thread, it.ThreadsClear())
	}

	nodes = []prNode{build()}
	readOlderThreads(nodes, func(string, string, int, string) (threadPage, error) { return threadPage{}, errors.New("boom") })
	if it := BuildPRItem(nodes[0], "me", NewBotFilter(nil)); !it.ThreadsMore || it.ThreadsClear() {
		t.Errorf("page failed: ThreadsMore %v, ThreadsClear %v; want true, false", it.ThreadsMore, it.ThreadsClear())
	}
}

// A GitHub app's threads are a bot's even when known_bots doesn't name it
// (CodeRabbit's opened a review_reply case nobody could draft for), and a
// person's stay a person's.
func TestThreadsByAppNotInKnownBots(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 1098, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
		"reviewThreads": {"nodes": [
			{"id": "T1", "comments": {"nodes": [{"author": {"login": "coderabbitai", "__typename": "Bot"}}]},
				"last": {"nodes": [{"author": {"login": "coderabbitai", "__typename": "Bot"}}]}},
			{"id": "T2", "isOutdated": true, "comments": {"nodes": [{"author": {"login": "coderabbitai", "__typename": "Bot"}}]},
				"last": {"nodes": [{"author": {"login": "coderabbitai", "__typename": "Bot"}}]}},
			{"id": "T3", "comments": {"nodes": [{"author": {"login": "alice", "__typename": "User"}}]},
				"last": {"nodes": [{"author": {"login": "alice", "__typename": "User"}}]}}
		]}
	}`)
	it := BuildPRItem(n, "me", NewBotFilter(nil))
	if it.Thread != 1 || it.ThreadOpen != 1 || it.BotThread != 2 || it.BotThreadOpen != 1 {
		t.Errorf("Thread %d, ThreadOpen %d, BotThread %d, BotThreadOpen %d; want 1, 1, 2, 1",
			it.Thread, it.ThreadOpen, it.BotThread, it.BotThreadOpen)
	}
	if !strings.Contains(threadCommentsQuery, "comments(first: 1) { nodes { author { login __typename } } }") {
		t.Error("the query doesn't ask for the author's type")
	}
}

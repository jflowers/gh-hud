package model

import (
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
// says so and doesn't look clear to merge.
func TestThreadsMore(t *testing.T) {
	n := prNodeFromJSON(t, `{
		"number": 206, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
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

// The query reads the last comment's body, for the review-resolve marker.
func TestThreadsQueryReadsLastBody(t *testing.T) {
	if !strings.Contains(prFields, "last: comments(last: 1) { nodes { author { login } body } }") {
		t.Error("prFields doesn't read the last thread comment's body")
	}
}

// A bot's changes-requested on the head is open until I answer it; one on
// an older commit is left to the bot's re-review.
func TestBotChanges(t *testing.T) {
	build := func(reviewOID, extra string) Item {
		n := prNodeFromJSON(t, `{
			"number": 208, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
			"headRefOid": "head",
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
}

// A long-lived PR's open findings are its newest threads: the query reads
// the newest 50 and says when older ones are left out, so 137 resolved
// threads can't hide the 3 open ones behind them.
func TestThreadsQueryReadsNewest(t *testing.T) {
	for _, want := range []string{"reviewThreads(last: 50)", "pageInfo { hasPreviousPage }"} {
		if !strings.Contains(prFields, want) {
			t.Errorf("prFields lacks %q", want)
		}
	}
}

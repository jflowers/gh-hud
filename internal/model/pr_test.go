package model

import "testing"

// The review-reply stamp's waiting component: one `threadID:lastCommentID`
// pair per human-opened thread waiting on me, sorted by thread id so a
// refresh's GraphQL order can't change it. A waiting thread whose identity
// didn't read fails the whole component — empty, which dispatch reads as
// unknown while ThreadOpen > 0 — and a ThreadsMore partial read is prefixed
// `more|`, never silent (re-draft-review-replies-only-when-a-wait, FR-001).
// Labels never reach the component (FR-002): a refresh that only adds a
// label stamps the same waiting threads, so a pending draft holds.
func TestReviewReplyStamp(t *testing.T) {
	// waiting is an unresolved human thread whose last word is the
	// reviewer's: one that waits on me.
	waiting := func(id, cid string) string {
		return `{"id": "` + id + `", "comments": {"nodes": [{"author": {"login": "reviewer"}}]},` +
			` "last": {"nodes": [{"author": {"login": "reviewer"}, "id": "` + cid + `"}]}}`
	}
	// answered is a human thread whose last word is mine: still open, but
	// not waiting on me.
	answered := `{"id": "T1", "comments": {"nodes": [{"author": {"login": "reviewer"}}]},` +
		` "last": {"nodes": [{"author": {"login": "me"}, "id": "IC_1"}]}}`
	// byBot is a review app's thread: never the stamp's to index.
	byBot := `{"id": "T2", "comments": {"nodes": [{"author": {"login": "coderabbitai", "__typename": "Bot"}}]},` +
		` "last": {"nodes": [{"author": {"login": "coderabbitai", "__typename": "Bot"}, "id": "IC_2"}]}}`
	resolved := `{"id": "T3", "isResolved": true, "comments": {"nodes": [{"author": {"login": "reviewer"}}]},` +
		` "last": {"nodes": [{"author": {"login": "reviewer"}, "id": "IC_3"}]}}`
	// noLast is a waiting thread readThreadComments couldn't enrich: it
	// still counts in ThreadOpen, so its missing pair must read unknown.
	noLast := `{"id": "T2", "comments": {"nodes": [{"author": {"login": "reviewer"}}]}}`
	noLastID := `{"id": "T2", "comments": {"nodes": [{"author": {"login": "reviewer"}}]},` +
		` "last": {"nodes": [{"author": {"login": "reviewer"}}]}}`
	noThreadID := `{"comments": {"nodes": [{"author": {"login": "reviewer"}}]},` +
		` "last": {"nodes": [{"author": {"login": "reviewer"}, "id": "IC_2"}]}}`
	cases := []struct {
		name     string
		threads  string
		labels   string
		more     bool
		want     string
		wantOpen int
	}{
		{"two waiting threads, in unsorted order",
			waiting("T2", "IC_2") + "," + waiting("T1", "IC_1"), "", false, "T1:IC_1|T2:IC_2", 2},
		{"nothing waits: answered, a bot's, and a resolved thread",
			answered + "," + byBot + "," + resolved, "", false, "", 0},
		{"a waiting thread without a last comment",
			waiting("T1", "IC_1") + "," + noLast, "", false, "", 2},
		{"a waiting thread whose last comment has no id",
			waiting("T1", "IC_1") + "," + noLastID, "", false, "", 2},
		{"a waiting thread with no thread id",
			waiting("T1", "IC_1") + "," + noThreadID, "", false, "", 2},
		{"a thread id holding a stamp delimiter",
			waiting("T1", "IC_1") + "," + waiting("T|2", "IC_2"), "", false, "", 2},
		{"a last-comment id holding a stamp delimiter",
			waiting("T1", "IC_1") + "," + waiting("T2", "IC:2"), "", false, "", 2},
		{"a partial thread read prefixes more",
			waiting("T1", "IC_1"), "", true, "more|T1:IC_1", 1},
		{"unknown beats the more prefix",
			waiting("T1", "IC_1") + "," + noLast, "", true, "", 2},
		// Nothing read waits, but the read was partial: an older waiting
		// thread could be hiding past the pages read, so the stamp says
		// more instead of reading as none (FR-001).
		{"a partial read with nothing waiting still says more",
			answered, "", true, "more|", 0},
		// A refresh that only adds a label (FR-002): labels are read after
		// the component is built and never reach it, so the labeled twin
		// built below must stamp this waiting thread identically.
		{"a label-only change yields the same stamp",
			waiting("T1", "IC_1"), `"labels": {"nodes": [{"name": "needs-review"}]},`, false, "T1:IC_1", 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pageInfo := ""
			if tc.more {
				pageInfo = `"pageInfo": {"hasPreviousPage": true},`
			}
			n := prNodeFromJSON(t, `{
				"number": 1, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
				"reviewThreads": {`+pageInfo+`"nodes": [`+tc.threads+`]}
			}`)
			it := BuildPRItem(n, "me", NewBotFilter(nil))
			if it.ReviewReplyStamp != tc.want {
				t.Errorf("ReviewReplyStamp = %q, want %q", it.ReviewReplyStamp, tc.want)
			}
			if it.ThreadOpen != tc.wantOpen {
				t.Errorf("ThreadOpen = %d, want %d", it.ThreadOpen, tc.wantOpen)
			}
			// The label-only case's twin: the same fixture with the labels
			// fragment injected. The two differ only in Labels, which the
			// component never reads, so the stamps must match (FR-002).
			if tc.labels != "" {
				twin := prNodeFromJSON(t, `{
					"number": 1, "url": "u", "repository": {"nameWithOwner": "acme/r"}, "author": {"login": "me"},
					`+tc.labels+`
					"reviewThreads": {`+pageInfo+`"nodes": [`+tc.threads+`]}
				}`)
				twinIt := BuildPRItem(twin, "me", NewBotFilter(nil))
				if twinIt.ReviewReplyStamp != it.ReviewReplyStamp {
					t.Errorf("ReviewReplyStamp = %q without labels, %q with; a label-only change must not move the stamp",
						it.ReviewReplyStamp, twinIt.ReviewReplyStamp)
				}
			}
		})
	}
}

package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/model"
)

const needsHumanBody = "<!-- fullsend:fix-reply finding=f_9 disposition=needs_human head=c0ffee -->\nNeeds a maintainer: the cache size is a product call."

// threadsGitHub answers the needs_human threads read and records replies,
// resolves and comments.
type threadsGitHub struct {
	replies, resolved, comments []string
}

func (g *threadsGitHub) query(_ context.Context, q string, out any) error {
	switch {
	case strings.Contains(q, "reviewThreads"):
		return json.Unmarshal([]byte(`{"viewer":{"login":"me"},"repository":{"pullRequest":{"title":"fix: piece b","url":"https://github.com/acme/app/pull/40","reviewThreads":{"nodes":[
  {"id":"RT_1","isResolved":false,"path":"cache.go","line":12,
   "opener":{"nodes":[{"author":{"__typename":"Bot","login":"fullsend-ai-review"}}]},
   "comments":{"nodes":[
     {"id":"C_1","url":"https://github.com/c/1","body":"<!-- finding:f_9 -->\nThe cache is unbounded.","author":{"__typename":"Bot","login":"fullsend-ai-review"}},
     {"id":"C_2","url":"https://github.com/c/2","body":`+jsonQuote(needsHumanBody)+`,"author":{"__typename":"Bot","login":"fullsend-ai-coder"}}]}},
  {"id":"RT_2","isResolved":false,"path":"sync.go","line":40,
   "opener":{"nodes":[{"author":{"__typename":"Bot","login":"fullsend-ai-review"}}]},
   "comments":{"nodes":[
     {"id":"C_3","url":"https://github.com/c/3","body":"Retry never stops.","author":{"__typename":"Bot","login":"fullsend-ai-review"}},
     {"id":"C_4","url":"https://github.com/c/4","body":"<!-- fullsend:fix-reply finding=f_4 disposition=needs_human head=c0ffee -->","author":{"__typename":"Bot","login":"fullsend-ai-coder"}}]}},
  {"id":"RT_3","isResolved":false,"path":"x.go","line":1,
   "opener":{"nodes":[{"author":{"__typename":"User","login":"alice"}}]},
   "comments":{"nodes":[{"id":"C_5","url":"https://github.com/c/5","body":"why?","author":{"__typename":"User","login":"alice"}}]}}
]}}}}`), out)
	case strings.Contains(q, "issueOrPullRequest"):
		return json.Unmarshal([]byte(`{"repository":{"issueOrPullRequest":{"id":"I_1"}}}`), out)
	}
	return errors.New("test: unexpected query")
}

func (g *threadsGitHub) mutate(_ context.Context, q string, vars map[string]any, out any) error {
	switch {
	case strings.Contains(q, "addPullRequestReviewThreadReply"):
		g.replies = append(g.replies, vars["id"].(string)+": "+vars["body"].(string))
	case strings.Contains(q, "resolveReviewThread"):
		g.resolved = append(g.resolved, vars["id"].(string))
	case strings.Contains(q, "addComment"):
		g.comments = append(g.comments, vars["body"].(string))
		return json.Unmarshal([]byte(`{"addComment":{"commentEdge":{"node":{"url":"https://github.com/c/9"}}}}`), out)
	default:
		return errors.New("test: unexpected mutation")
	}
	return nil
}

func jsonQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Review-bot findings fullsend's fix agent left needs_human open a
// fullsend_pr case. The supervisor's answer waits for you; approving posts
// the replies as you, resolves their threads, and posts one /fs-fix for
// the findings that need a change.
func TestFullsendThreadsCase(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "act")
	g := &threadsGitHub{}
	d.ghQuery, d.ghMutate = g.query, g.mutate
	it := coderPR(func(x *model.Item) { x.NeedsHumanThreads = []string{"RT_2", "RT_1"} })
	d.updateTrain([]model.Item{it})
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Check != threadsCheck || cs[0].Stamp != coderHead+"|"+threadsCheck+"|RT_1,RT_2" {
		t.Fatalf("cases = %+v", cs)
	}

	_, _, threads, err := d.needsHumanThreads(context.Background(), "acme/app", 40)
	if err != nil || len(threads) != 2 || threads[0].ID != "RT_1" || threads[1].ID != "RT_2" {
		t.Fatalf("threads = %+v, %v", threads, err)
	}
	brief := threadsBrief(cs[0], it, "acme/app#100", "fix: piece b", "u", threads, "")
	for _, want := range []string{"## T1: cache.go:12", "The cache is unbounded.", "the epic\nacme/app#100", `"action": "resolve"`} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q", want)
		}
	}

	var a threadsAnswer
	if err := json.Unmarshal([]byte(`{"kind":"threads","summary":"one is a product call, one needs a fix",
		"threads":[{"thread":"T1","action":"resolve","reply":"Bounded by the run's lifetime; fine as is."},
		           {"thread":"T2","action":"fix","instruction":"stop retrying after 3 tries in sync.go:40; go test ./sync"}]}`), &a); err != nil {
		t.Fatal(err)
	}
	dec, err := a.decision(cs[0], threads)
	if err != nil {
		t.Fatal(err)
	}
	if len(dec.Replies) != 1 || !dec.Replies[0].Resolve || dec.Replies[0].LastComment != "C_2" ||
		dec.Command != "/fs-fix Settle the review findings your last run left needs_human, as the owner asks:\n1. f_4 (https://github.com/c/3): stop retrying after 3 tries in sync.go:40; go test ./sync" {
		t.Fatalf("decision = %+v", dec)
	}
	// Act mode doesn't post it: replies and resolves always wait.
	p := Proposal{ID: "p1", Decision: dec, Status: ProposalPending}
	d.mu.Lock()
	d.proposals = append(d.proposals, p)
	d.resupLocked()
	d.mu.Unlock()
	if st := d.Stage(it, nil); st.Kind != StageNeedsYou || st.Reason != "approve: 1 reply resolving their threads and /fs-fix for 1 finding?" {
		t.Errorf("pending: %+v", st)
	}
	if err := d.Approve("p1"); err != nil {
		t.Fatal(err)
	}
	if len(g.replies) != 1 || g.replies[0] != "RT_1: Bounded by the run's lifetime; fine as is." ||
		len(g.resolved) != 1 || g.resolved[0] != "RT_1" || len(g.comments) != 1 || !strings.HasPrefix(g.comments[0], "/fs-fix Settle") {
		t.Errorf("replies %q, resolved %q, comments %q", g.replies, g.resolved, g.comments)
	}
	if st := d.Stage(it, nil); st.Kind != StageWait || !strings.Contains(st.Reason, "posted 1 reply and resolved 1; posted /fs-fix") {
		t.Errorf("after: %+v", st)
	}
}

// The answer is checked: every thread named exists, a resolve says why,
// and nothing answered is an escalation, not an answer.
func TestThreadsAnswerChecked(t *testing.T) {
	threads := []reviewThread{{Label: "T1", ID: "RT_1", Comments: []threadComment{{ID: "C_1", Body: needsHumanBody}}}}
	c := Case{ID: fullsendCaseID("acme/app", 40), Check: threadsCheck}
	for _, raw := range []string{
		`{"kind":"threads","summary":"s","threads":[{"thread":"T9","action":"resolve","reply":"x"}]}`,
		`{"kind":"threads","summary":"s","threads":[{"thread":"T1","action":"resolve","reply":""}]}`,
		`{"kind":"threads","summary":"s","threads":[{"thread":"T1","action":"fix"}]}`,
		`{"kind":"threads","summary":"s","threads":[]}`,
		`{"kind":"threads","summary":"","threads":[{"thread":"T1","action":"resolve","reply":"x"}]}`,
		`{"kind":"command","summary":"s"}`,
	} {
		var a threadsAnswer
		if err := json.Unmarshal([]byte(raw), &a); err != nil {
			t.Fatal(err)
		}
		if _, err := a.decision(c, threads); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

// Without a supervisor, or with a label case open, no threads case.
func TestThreadsCaseScope(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "propose")
	it := coderPR(func(x *model.Item) { x.NeedsHumanThreads = []string{"RT_1"}; x.Labels = []string{"needs-human"} })
	d.updateTrain([]model.Item{it})
	if cs := d.Cases(); len(cs) != 1 || cs[0].Check != "needs-human" {
		t.Errorf("label first: %+v", cs)
	}
	d.opts.Supervisor.Enabled = false
	it.Labels = nil
	d.updateTrain([]model.Item{it})
	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("no supervisor: %+v", cs)
	}
}

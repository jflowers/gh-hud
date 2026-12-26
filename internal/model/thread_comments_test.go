package model

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/gh"
)

// ghVars reads the variables of one `gh api graphql` call: name to value,
// with a list variable's values under "name[]".
func ghVars(args []string) map[string][]string {
	vars := map[string][]string{}
	for _, a := range args {
		if k, v, ok := strings.Cut(a, "="); ok {
			vars[k] = append(vars[k], v)
		}
	}
	return vars
}

// commentsReply answers threadCommentsQuery: every thread opened by alice,
// with bob's last word.
func commentsReply(ids []string) []byte {
	var nodes []string
	for _, id := range ids {
		nodes = append(nodes, fmt.Sprintf(`{"id":%q,"comments":{"nodes":[{"author":{"login":"alice"}}]},"last":{"nodes":[{"author":{"login":"bob"},"body":"re %s"}]}}`, id, id))
	}
	return []byte(`{"data":{"nodes":[` + strings.Join(nodes, ",") + `]}}`)
}

func prWithThreads(threads ...threadNode) prNode {
	var n prNode
	n.Threads.Nodes = threads
	return n
}

func TestReadThreadComments_OnlyUnresolvedInBatches(t *testing.T) {
	first := prWithThreads(threadNode{ID: "resolved", IsResolved: true})
	var want []string
	for i := range threadCommentsBatch {
		id := fmt.Sprintf("a%d", i)
		first.Threads.Nodes = append(first.Threads.Nodes, threadNode{ID: id})
		want = append(want, id)
	}
	nodes := []prNode{first, prWithThreads(threadNode{ID: "b0"})}

	var asked [][]string
	c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
		ids := ghVars(args)["ids[]"]
		asked = append(asked, ids)
		return commentsReply(ids), nil
	})
	if err := readThreadComments(context.Background(), c, nodes, 0); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 2 || !slices.Equal(asked[0], want) || !slices.Equal(asked[1], []string{"b0"}) {
		t.Fatalf("asked for %v; want a0..a%d, then b0", asked, threadCommentsBatch-1)
	}
	got := nodes[1].Threads.Nodes[0]
	if len(got.Comments.Nodes) != 1 || got.Comments.Nodes[0].Author.Login != "alice" ||
		len(got.Last.Nodes) != 1 || got.Last.Nodes[0].Author.Login != "bob" || got.Last.Nodes[0].Body != "re b0" {
		t.Errorf("b0 = %+v; want opened by alice, last word bob's", got)
	}
	if r := nodes[0].Threads.Nodes[0]; len(r.Comments.Nodes) != 0 {
		t.Errorf("the resolved thread got comments: %+v", r)
	}
}

func TestReadThreadComments_NothingOpenAsksNothing(t *testing.T) {
	c := gh.NewWithRunner(func(context.Context, ...string) ([]byte, error) {
		t.Error("asked GitHub with no unresolved thread")
		return nil, errors.New("unexpected")
	})
	nodes := []prNode{prWithThreads(threadNode{ID: "r", IsResolved: true}), prWithThreads()}
	if err := readThreadComments(context.Background(), c, nodes, 0); err != nil {
		t.Fatal(err)
	}
}

// A thread with no comments would count as a person's to answer, so a read
// that fails or leaves one out is an error.
func TestReadThreadComments_MissingIsAnError(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name, reply, want string
		err               error
	}{
		{"call fails", "", "read review thread comments: boom", boom},
		{"thread is null", `{"data":{"nodes":[null]}}`, `read review thread comments: GitHub left out thread "T"`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := gh.NewWithRunner(func(context.Context, ...string) ([]byte, error) { return []byte(tc.reply), tc.err })
			err := readThreadComments(context.Background(), c, []prNode{prWithThreads(threadNode{ID: "T"})}, 0)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v; want %s", err, tc.want)
			}
			if tc.err != nil && !errors.Is(err, tc.err) {
				t.Errorf("err %v doesn't wrap %v", err, tc.err)
			}
		})
	}
}

const onePR = `"number":5,"url":"https://github.com/acme/r/pull/5","author":{"login":"me"},"repository":{"nameWithOwner":"acme/r"},
	"reviewThreads":{"nodes":[{"id":"T1","isResolved":false}]}`

func TestFetchItem_ReadsThreadComments(t *testing.T) {
	fetch := func(comments func([]string) ([]byte, error)) (Item, error) {
		c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
			if args[1] == "user" {
				return []byte(`{"login":"me"}`), nil
			}
			if ids := ghVars(args)["ids[]"]; ids != nil {
				return comments(ids)
			}
			return []byte(`{"data":{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","state":"OPEN",` + onePR + `}}}}`), nil
		})
		return FetchItem(context.Background(), c, &config.Config{KnownBots: []string{"alice"}}, "acme/r#5")
	}
	it, err := fetch(func(ids []string) ([]byte, error) { return commentsReply(ids), nil })
	if err != nil {
		t.Fatal(err)
	}
	if it.BotThread != 1 || it.Thread != 0 {
		t.Errorf("BotThread %d, Thread %d; want 1, 0", it.BotThread, it.Thread)
	}
	boom := errors.New("boom")
	if _, err := fetch(func([]string) ([]byte, error) { return nil, boom }); !errors.Is(err, boom) {
		t.Errorf("err = %v; want boom", err)
	}
}

// fetchAllMine runs FetchAll against a GitHub holding one PR of mine, and
// returns the result and the PR searches for my PRs it ran.
func fetchAllMine(t *testing.T, everywhere bool, commentsErr error) (*FetchResult, []string) {
	t.Helper()
	var (
		mu       sync.Mutex
		searches []string
	)
	c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
		if args[1] == "user" {
			return []byte(`{"login":"me"}`), nil
		}
		if args[1] != "graphql" {
			return []byte(`[]`), nil
		}
		vars := ghVars(args)
		if ids := vars["ids[]"]; ids != nil {
			return commentsReply(ids), commentsErr
		}
		if q := vars["searchQuery"]; len(q) == 1 && strings.Contains(" "+q[0], " author:@me") {
			mu.Lock()
			searches = append(searches, q[0])
			mu.Unlock()
			return []byte(`{"data":{"search":{"issueCount":1,"nodes":[{` + onePR + `}]}}}`), nil
		}
		return []byte(`{"data":{}}`), nil
	})
	cfg := &config.Config{Orgs: []string{"acme"}, MyPRsEverywhere: everywhere, KnownBots: []string{"alice"}, Limit: 15, FetchTimeoutSecs: 60}
	return FetchAll(context.Background(), c, cfg), searches
}

// my_prs_everywhere covers the orgs too, so my PRs are searched for once.
func TestFetchAll_SearchesMyPRsOnce(t *testing.T) {
	for _, tc := range []struct {
		name       string
		everywhere bool
		want       string
	}{
		{"in my orgs", false, "org:acme author:@me is:pr is:open sort:updated-desc"},
		{"everywhere", true, "author:@me is:pr is:open sort:updated-desc"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, got := fetchAllMine(t, tc.everywhere, nil)
			if !slices.Equal(got, []string{tc.want}) {
				t.Errorf("searches = %q; want only %q", got, tc.want)
			}
		})
	}
}

func TestFetchAll_ReadsThreadComments(t *testing.T) {
	res, _ := fetchAllMine(t, false, nil)
	i := slices.IndexFunc(res.Items, func(it Item) bool { return it.Num == 5 })
	if i < 0 {
		t.Fatalf("no PR 5 in %+v (errors %v)", res.Items, res.Errors)
	}
	if it := res.Items[i]; it.BotThread != 1 || it.Thread != 0 {
		t.Errorf("BotThread %d, Thread %d; want 1, 0", it.BotThread, it.Thread)
	}

	boom := errors.New("boom")
	res, _ = fetchAllMine(t, false, boom)
	if !slices.ContainsFunc(res.Errors, func(e SectionError) bool { return e.Section == "my-prs" && errors.Is(e.Err, boom) }) {
		t.Errorf("errors = %v; want my-prs: boom", res.Errors)
	}
	if slices.ContainsFunc(res.Items, func(it Item) bool { return it.Num == 5 }) {
		t.Error("PR 5 shown with its threads unread")
	}
}

// The search leaves comments out: asking for them on every thread is what
// made a refresh use most of the hourly GraphQL budget.
func TestThreadFields_LeaveCommentsOut(t *testing.T) {
	if strings.Contains(threadFields, "comments") {
		t.Errorf("threadFields = %q asks for comments", threadFields)
	}
}

package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/gh"
)

func TestMentionsLogin(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"@jflowers could you take another look?", true},
		{"ready for you @jflowers", true},
		{"thanks @JFlowers!", true},
		{"Address @jflowers' review", true},
		{"@jflowers-bot please", false},
		{"mail jay@jflowers.example", false},
		{"see jflowers/gh-hud@jflowers", false},
		{"> @jflowers could you review?\n\nI think it's fine", false},
		{"no mention here", false},
	} {
		if got := mentionsLogin(tc.body, "jflowers"); got != tc.want {
			t.Errorf("%q: got %v want %v", tc.body, got, tc.want)
		}
	}
}

// The mentions are ones seen on fullsend-ai PRs.
func TestReviewAskWords(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"@jflowers could you take another look when you have a minute?", true},
		{"ready for you @jflowers", true},
		{"@jflowers the two HIGHs from your last review are in fd60b26a2", true},
		{"@jflowers your change request from 12-04 is the last blocker", true},
		{"as a maintainer do you approve? @jflowers", true},
		{"@jflowers can i get your blessing - so i can merge this.", true},
		{"@jflowers PTAL", true},
		{"Thanks @jflowers !", false},
		{"I'd like @jflowers and @waynesun09 to weigh in on whether the check should be tracked", false},
		{"@jflowers, tell me if I've got that wrong.", false},
	} {
		if got := reviewAskWords.MatchString(tc.body); got != tc.want {
			t.Errorf("%q: got %v want %v", tc.body, got, tc.want)
		}
	}
}

func TestAskCandidate(t *testing.T) {
	bots := NewBotFilter([]string{"coderabbitai"})
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	ask := askText{By: "maint", Assoc: "MEMBER", Body: "@me could you review this?", At: t0}
	at := func(t askText, d time.Duration) askText { t.At = t0.Add(d); return t }
	with := func(t askText, f func(*askText)) askText { f(&t); return t }
	for _, tc := range []struct {
		name         string
		texts        []askText
		reviewedAt   time.Time
		approvedHead bool
		want         bool
	}{
		{"an org member asks", []askText{ask}, time.Time{}, false, true},
		{"an owner asks", []askText{with(ask, func(a *askText) { a.Assoc = "OWNER" })}, time.Time{}, false, true},
		{"a collaborator outside the org", []askText{with(ask, func(a *askText) { a.Assoc = "COLLABORATOR" })}, time.Time{}, false, false},
		{"a contributor", []askText{with(ask, func(a *askText) { a.Assoc = "CONTRIBUTOR" })}, time.Time{}, false, false},
		{"a bot account", []askText{with(ask, func(a *askText) { a.Bot = true })}, time.Time{}, false, false},
		{"a known bot", []askText{with(ask, func(a *askText) { a.By = "coderabbitai" })}, time.Time{}, false, false},
		{"me mentioning myself", []askText{with(ask, func(a *askText) { a.By = "Me" })}, time.Time{}, false, false},
		{"no mention", []askText{with(ask, func(a *askText) { a.Body = "could you review this?" })}, time.Time{}, false, false},
		{"a mention that isn't an ask", []askText{with(ask, func(a *askText) { a.Body = "thanks @me!" })}, time.Time{}, false, false},
		{"a slash command naming me", []askText{with(ask, func(a *askText) { a.Body = "/fs-fix Address @me's review" })}, time.Time{}, false, false},
		{"I reviewed since", []askText{ask}, t0.Add(time.Minute), false, false},
		{"I reviewed before", []askText{ask}, t0.Add(-time.Minute), false, true},
		{"I approved the head", []askText{ask}, time.Time{}, true, false},
		{"a newer mention that isn't an ask wins", []askText{ask, at(with(ask, func(a *askText) { a.Body = "never mind @me, thanks" }), time.Hour)}, time.Time{}, false, false},
		{"an older non-ask doesn't hide a newer ask", []askText{at(with(ask, func(a *askText) { a.Body = "thanks @me" }), -time.Hour), ask}, time.Time{}, false, true},
		{"a newer non-mention doesn't matter", []askText{ask, at(with(ask, func(a *askText) { a.Body = "pushed a fix" }), time.Hour)}, time.Time{}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := askCandidate(tc.texts, "me", bots, tc.reviewedAt, tc.approvedHead)
			if ok != tc.want {
				t.Errorf("got %v want %v", ok, tc.want)
			}
		})
	}
}

func TestRoleAsks(t *testing.T) {
	for _, tc := range []struct {
		role, perm string
		want       bool
	}{
		{"read", "read", false},
		{"triage", "read", true},
		{"write", "write", true},
		{"maintain", "write", true},
		{"admin", "admin", true},
		{"release-manager", "write", true}, // a custom role on write
		{"auditor", "read", false},         // a custom role on read
		{"", "none", false},
	} {
		if got := roleAsks(tc.role, tc.perm); got != tc.want {
			t.Errorf("%s/%s: got %v want %v", tc.role, tc.perm, got, tc.want)
		}
	}
}

func TestAskPRTexts(t *testing.T) {
	const raw = `{
	  "url": "https://github.com/fullsend-ai/fullsend/pull/1",
	  "body": "Fixes it. @me PTAL",
	  "createdAt": "2026-12-14T09:00:00Z",
	  "authorAssociation": "MEMBER",
	  "author": {"login": "author", "__typename": "User"},
	  "headRefOid": "head2",
	  "comments": {"nodes": [
	    {"url": "u#c1", "body": "ready for you @me", "createdAt": "2026-12-15T09:00:00Z", "authorAssociation": "MEMBER", "author": {"login": "maint", "__typename": "User"}},
	    {"url": "u#c2", "body": "hi", "createdAt": "2026-12-15T09:30:00Z", "authorAssociation": "NONE", "author": null}
	  ]},
	  "reviews": {"nodes": [
	    {"url": "u#r1", "body": "", "submittedAt": "2026-12-14T10:00:00Z", "state": "APPROVED", "authorAssociation": "MEMBER", "author": {"login": "me", "__typename": "User"}, "commit": {"oid": "head1"}},
	    {"url": "u#r2", "body": "looks good", "submittedAt": "2026-12-14T11:00:00Z", "state": "COMMENTED", "authorAssociation": "MEMBER", "author": {"login": "fullsend-ai-review", "__typename": "Bot"}, "commit": {"oid": "head1"}}
	  ]}
	}`
	var p askPR
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	texts, reviewedAt, approvedHead := p.texts("me")
	if len(texts) != 4 {
		t.Fatalf("got %d texts (body, 2 comments, the bot's review), want 4", len(texts))
	}
	if want := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC); !reviewedAt.Equal(want) {
		t.Errorf("reviewedAt %v, want %v", reviewedAt, want)
	}
	if approvedHead {
		t.Error("my approval was of an older commit, not the head")
	}
	a, ok := askCandidate(texts, "me", NewBotFilter(nil), reviewedAt, approvedHead)
	if !ok || a.By != "maint" || a.URL != "u#c1" {
		t.Errorf("got %+v %v, want maint's comment", a, ok)
	}

	p.HeadOID = "head1"
	if _, _, approvedHead := p.texts("me"); !approvedHead {
		t.Error("my approval of the head should count")
	}
}

func TestReviewQueueRulesAsked(t *testing.T) {
	now := time.Now()
	it := Item{Kind: KindPR, Repo: "fullsend-ai/agents", Author: "fullsend-ai-coder", Title: "chore: bump", CI: CIOK, Merge: " ",
		WaitingOn: "me", UpdatedAt: now.Add(-time.Hour),
		ReviewAsk: &ReviewAsk{By: "maint", Role: "maintain", At: now.Add(-2 * time.Hour)}}
	bots := NewBotFilter([]string{"fullsend-ai-coder"})
	rs := it.ReviewQueueRules("me", 24*time.Hour, bots, now)
	if !AllMet(rs) {
		t.Fatalf("an asked review should be ready whoever acted last, bot author or chore: %+v", rs)
	}
	var found bool
	for _, r := range rs {
		if strings.Contains(r.Detail, "maint (maintain) asked") {
			found = true
		}
	}
	if !found {
		t.Errorf("rules should name the asker: %+v", rs)
	}

	it.Draft = true
	if AllMet(it.ReviewQueueRules("me", 24*time.Hour, bots, now)) {
		t.Error("an asked draft still waits")
	}
	it.Draft = false
	it.Cats = CatMy
	if it.Asked() {
		t.Error("an ask on my own PR isn't one")
	}
}

// wantAskQuery spells the exact single-PR query fetchReviewAsks must send.
// The field list is written out literally — not through askFields — so a
// dropped field (say commit { oid }) fails this pin instead of riding
// along silently.
const wantAskQuery = `query($o0: String!, $n0: String!, $k0: Int!) {
  p0: repository(owner: $o0, name: $n0) { pullRequest(number: $k0) {
        url
        body
        createdAt
        authorAssociation
        author { login __typename }
        headRefOid
        comments(last: 30) { nodes { url body createdAt authorAssociation author { login __typename } } }
        reviews(last: 30) { nodes { url body submittedAt state authorAssociation author { login __typename } commit { oid } } }
} }
}`

// ghCall records one gh invocation: the argv, plus the query text and
// variables when the call is a graphql one.
type ghCall struct {
	argv  []string
	query string
	vars  map[string]string
}

type scriptEntry struct {
	stdout string
	err    error
}

// scriptGh plays canned calls back in order and records every invocation,
// so a test can pin the exact query text, variables, and REST paths — the
// pattern internal/gh/client_test.go's cannedGh established.
type scriptGh struct {
	t      *testing.T
	script []scriptEntry
	calls  []ghCall
	pos    int
}

func (s *scriptGh) run(_ context.Context, args ...string) ([]byte, error) {
	s.t.Helper()
	if s.pos >= len(s.script) {
		s.t.Fatalf("gh invoked with %v after the %d scripted calls", args, len(s.script))
	}
	call := ghCall{argv: args, vars: map[string]string{}}
	if len(args) > 3 && args[0] == "api" && args[1] == "graphql" && args[2] == "-f" &&
		strings.HasPrefix(args[3], "query=") {
		call.query = strings.TrimPrefix(args[3], "query=")
		// Variables ride as -f k=v / -F k=v pairs in map order; collecting
		// them into a set keeps the pin order-independent.
		for i := 4; i+1 < len(args); i += 2 {
			k, v, _ := strings.Cut(args[i+1], "=")
			call.vars[k] = v
		}
	}
	s.calls = append(s.calls, call)
	out := s.script[s.pos]
	s.pos++
	if out.err != nil {
		return nil, out.err
	}
	return []byte(out.stdout), nil
}

// resetRoleCache empties the package-level role cache so tests that touch
// repoRole stay independent of each other and of -shuffle=on order.
func resetRoleCache(t *testing.T) {
	t.Helper()
	roleMu.Lock()
	defer roleMu.Unlock()
	roleCache = map[string]roleEntry{}
}

// askPRJSON builds one "pN": {...} graphql payload member: PR number's
// only ask is a MEMBER comment from login at a fixed time.
func askPRJSON(i, number int, login string) string {
	return fmt.Sprintf(`"p%d":{"pullRequest":{
		"url": "https://github.com/fullsend-ai/agents/pull/%d",
		"body": "",
		"createdAt": "2026-12-01T00:00:00Z",
		"authorAssociation": "CONTRIBUTOR",
		"author": {"login": "author1", "__typename": "User"},
		"headRefOid": "head1",
		"comments": {"nodes": [
			{"url": "https://github.com/fullsend-ai/agents/pull/%d#issuecomment-1", "body": "@me can you review this? PTAL", "createdAt": "2026-12-10T10:00:00Z", "authorAssociation": "MEMBER", "author": {"login": "%s", "__typename": "User"}}
		]},
		"reviews": {"nodes": []}
	}}`, i, number, number, login)
}

func prNodeFor(t *testing.T, n int) prNode {
	t.Helper()
	return prNodeFromJSON(t, fmt.Sprintf(`{"number": %d, "url": "https://github.com/fullsend-ai/agents/pull/%d", "repository": {"nameWithOwner": "fullsend-ai/agents"}}`, n, n))
}

// TestFetchReviewAsks_PinsTheQueryAndItsVariables pins the exact graphql
// query text — every field written literally — and its $o/$n/$k variables,
// plus the REST permission route the ask's role lookup takes.
func TestFetchReviewAsks_PinsTheQueryAndItsVariables(t *testing.T) {
	resetRoleCache(t)
	s := &scriptGh{t: t, script: []scriptEntry{
		{stdout: `{"data":{` + askPRJSON(0, 1, "maint") + `}}`},
		{stdout: `{"permission":"maintain","role_name":"maintain"}`},
	}}
	out, err := fetchReviewAsks(context.Background(), gh.NewWithRunner(s.run),
		[]prNode{prNodeFor(t, 1)}, "me", NewBotFilter(nil), 5*time.Second)
	if err != nil {
		t.Fatalf("fetchReviewAsks: %v", err)
	}
	if len(s.calls) != 2 {
		t.Fatalf("gh invoked %d times, want 2 (graphql + role REST): %+v", len(s.calls), s.calls)
	}
	if s.calls[0].query != wantAskQuery {
		t.Errorf("graphql query:\ngot  %q\nwant %q", s.calls[0].query, wantAskQuery)
	}
	wantVars := map[string]string{"o0": "fullsend-ai", "n0": "agents", "k0": "1"}
	if !reflect.DeepEqual(s.calls[0].vars, wantVars) {
		t.Errorf("graphql vars: got %v want %v", s.calls[0].vars, wantVars)
	}
	wantREST := []string{"api", "repos/fullsend-ai/agents/collaborators/maint/permission"}
	if !slices.Equal(s.calls[1].argv, wantREST) {
		t.Errorf("REST argv: got %v want %v", s.calls[1].argv, wantREST)
	}
	want := map[string]*ReviewAsk{
		"https://github.com/fullsend-ai/agents/pull/1": {
			By:   "maint",
			Role: "maintain",
			At:   time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
			URL:  "https://github.com/fullsend-ai/agents/pull/1#issuecomment-1",
		},
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("asks: got %+v want %+v", out, want)
	}
}

// TestFetchReviewAsks_BatchesAtTen pins the batch boundary: 11 PRs ride
// exactly two graphql queries — ten in the first, one in the second — and
// the aliases and variables restart per batch.
func TestFetchReviewAsks_BatchesAtTen(t *testing.T) {
	resetRoleCache(t)
	var prs []prNode
	for i := 1; i <= 11; i++ {
		prs = append(prs, prNodeFor(t, i))
	}
	s := &scriptGh{t: t, script: []scriptEntry{{stdout: `{"data":{}}`}, {stdout: `{"data":{}}`}}}
	out, err := fetchReviewAsks(context.Background(), gh.NewWithRunner(s.run), prs, "me", NewBotFilter(nil), 5*time.Second)
	if err != nil {
		t.Fatalf("fetchReviewAsks: %v", err)
	}
	if len(out) != 0 {
		t.Errorf("got asks %+v, want none", out)
	}
	if len(s.calls) != 2 {
		t.Fatalf("gh invoked %d times, want 2 graphql batches: %+v", len(s.calls), s.calls)
	}
	first, second := s.calls[0], s.calls[1]
	wantFirst := map[string]string{}
	for i := 1; i <= 10; i++ {
		wantFirst[fmt.Sprintf("o%d", i-1)] = "fullsend-ai"
		wantFirst[fmt.Sprintf("n%d", i-1)] = "agents"
		wantFirst[fmt.Sprintf("k%d", i-1)] = fmt.Sprintf("%d", i)
	}
	if !reflect.DeepEqual(first.vars, wantFirst) {
		t.Errorf("first batch vars: got %v want %v", first.vars, wantFirst)
	}
	for _, probe := range []string{"p9:", "$k9: Int!"} {
		if !strings.Contains(first.query, probe) {
			t.Errorf("first batch query should contain %q:\n%s", probe, first.query)
		}
	}
	for _, probe := range []string{"p10:", "$k10:"} {
		if strings.Contains(first.query, probe) {
			t.Errorf("first batch query should not contain %q:\n%s", probe, first.query)
		}
	}
	if second.query != wantAskQuery {
		t.Errorf("second batch query:\ngot  %q\nwant %q", second.query, wantAskQuery)
	}
	wantSecond := map[string]string{"o0": "fullsend-ai", "n0": "agents", "k0": "11"}
	if !reflect.DeepEqual(second.vars, wantSecond) {
		t.Errorf("second batch vars: got %v want %v", second.vars, wantSecond)
	}
}

// TestFetchReviewAsks_ReturnsTheAsksFoundWithTheAggregatedError pins the
// partial-results contract: role-lookup failures don't discard the asks
// that did resolve, and every failure rides one aggregated error.
func TestFetchReviewAsks_ReturnsTheAsksFoundWithTheAggregatedError(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prs     []prNode
		script  []scriptEntry
		want    map[string]*ReviewAsk
		wantErr string
	}{
		{
			name: "aggregates role errors",
			prs:  []prNode{prNodeFor(t, 1), prNodeFor(t, 2)},
			script: []scriptEntry{
				{stdout: `{"data":{` + askPRJSON(0, 1, "maint1") + `,` + askPRJSON(1, 2, "maint2") + `}}`},
				{err: errors.New("role lookup failed")},
				{err: errors.New("role lookup failed")},
			},
			want:    map[string]*ReviewAsk{},
			wantErr: "maint1's role on fullsend-ai/agents: role lookup failed; maint2's role on fullsend-ai/agents: role lookup failed",
		},
		{
			name: "keeps the asks found beside the error",
			prs:  []prNode{prNodeFor(t, 1), prNodeFor(t, 2)},
			script: []scriptEntry{
				{stdout: `{"data":{` + askPRJSON(0, 1, "maint1") + `,` + askPRJSON(1, 2, "maint2") + `}}`},
				{stdout: `{"permission":"maintain","role_name":"maintain"}`},
				{err: errors.New("role lookup failed")},
			},
			want: map[string]*ReviewAsk{
				"https://github.com/fullsend-ai/agents/pull/1": {
					By:   "maint1",
					Role: "maintain",
					At:   time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
					URL:  "https://github.com/fullsend-ai/agents/pull/1#issuecomment-1",
				},
			},
			wantErr: "maint2's role on fullsend-ai/agents: role lookup failed",
		},
		{
			name:    "graphql errors carry the gh error",
			prs:     []prNode{prNodeFor(t, 1)},
			script:  []scriptEntry{{err: errors.New("gh exploded")}},
			want:    map[string]*ReviewAsk{},
			wantErr: "gh exploded",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetRoleCache(t)
			s := &scriptGh{t: t, script: tc.script}
			out, err := fetchReviewAsks(context.Background(), gh.NewWithRunner(s.run), tc.prs, "me", NewBotFilter(nil), 5*time.Second)
			if !reflect.DeepEqual(out, tc.want) {
				t.Errorf("asks: got %+v want %+v", out, tc.want)
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Errorf("error: got %v want %q", err, tc.wantErr)
			}
		})
	}
}

// TestRepoRole_CachesForTheTTL pins the 1h role cache: a cold lookup takes
// the REST route, a warm one doesn't, and an expired entry goes back to
// the wire.
func TestRepoRole_CachesForTheTTL(t *testing.T) {
	resetRoleCache(t)
	s := &scriptGh{t: t, script: []scriptEntry{
		{stdout: `{"permission":"maintain","role_name":"maintain"}`},
		{stdout: `{"permission":"maintain","role_name":"maintain"}`},
	}}
	c := gh.NewWithRunner(s.run)

	role, perm, err := repoRole(context.Background(), c, "fullsend-ai/agents", "maint")
	if err != nil || role != "maintain" || perm != "maintain" {
		t.Fatalf("cold lookup: got %s/%s %v, want maintain/maintain", role, perm, err)
	}
	role, perm, err = repoRole(context.Background(), c, "fullsend-ai/agents", "maint")
	if err != nil || role != "maintain" || perm != "maintain" {
		t.Fatalf("warm lookup: got %s/%s %v, want maintain/maintain", role, perm, err)
	}

	// A planted entry past the TTL must not answer: the lookup goes back
	// to the wire and refreshes the cache.
	roleMu.Lock()
	roleCache[strings.ToLower("fullsend-ai/agents|maint")] = roleEntry{
		role: "stale", permission: "none", at: time.Now().Add(-(roleTTL + time.Minute)),
	}
	roleMu.Unlock()

	role, perm, err = repoRole(context.Background(), c, "fullsend-ai/agents", "maint")
	if err != nil || role != "maintain" || perm != "maintain" {
		t.Fatalf("expired lookup: got %s/%s %v, want maintain/maintain", role, perm, err)
	}
	role, perm, err = repoRole(context.Background(), c, "fullsend-ai/agents", "maint")
	if err != nil || role != "maintain" || perm != "maintain" {
		t.Fatalf("re-warmed lookup: got %s/%s %v, want maintain/maintain", role, perm, err)
	}

	if len(s.calls) != 2 {
		t.Errorf("gh invoked %d times, want 2 REST lookups (cold + expired)", len(s.calls))
	}
	wantREST := []string{"api", "repos/fullsend-ai/agents/collaborators/maint/permission"}
	for i, call := range s.calls {
		if !slices.Equal(call.argv, wantREST) {
			t.Errorf("call %d argv: got %v want %v", i, call.argv, wantREST)
		}
	}
}

package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// reviewPostedAnswer is GitHub's answer for a PR with these reviews and
// comments, each "login@time" (time "" for a pending review); the viewer is "me".
func reviewPostedAnswer(reviews, comments []string) string {
	nodes := func(items []string, field string) string {
		var parts []string
		for _, it := range items {
			login, at, _ := strings.Cut(it, "@")
			t := "null"
			if at != "" {
				t = fmt.Sprintf("%q", at)
			}
			parts = append(parts, fmt.Sprintf(`{"author":{"login":%q},%q:%s}`, login, field, t))
		}
		return "[" + strings.Join(parts, ",") + "]"
	}
	return fmt.Sprintf(`{"viewer":{"login":"me"},"repository":{"pullRequest":{"reviews":{"nodes":%s},"comments":{"nodes":%s}}}}`,
		nodes(reviews, "submittedAt"), nodes(comments, "createdAt"))
}

func TestCheckReviewPosted(t *testing.T) {
	start := time.Date(2026, 12, 10, 16, 23, 30, 0, time.UTC)
	before := start.Add(-time.Hour).Format(time.RFC3339)
	after := start.Add(2 * time.Minute).Format(time.RFC3339)
	skewed := start.Add(-30 * time.Second).Format(time.RFC3339)
	cases := []struct {
		name     string
		task     Task
		code     int
		human    bool
		answer   string
		err      error
		wantCode int
	}{
		{name: "bot review after start", task: TaskReview, answer: reviewPostedAnswer([]string{"uf-divisor@" + after}, nil)},
		{name: "my review after start", task: TaskReview, answer: reviewPostedAnswer([]string{"me@" + after}, nil)},
		{name: "my comment after start", task: TaskReview, answer: reviewPostedAnswer(nil, []string{"me@" + after})},
		{name: "within clock slack", task: TaskReview, answer: reviewPostedAnswer([]string{"uf-divisor@" + skewed}, nil)},
		{name: "nothing posted", task: TaskReview, answer: reviewPostedAnswer(nil, nil), wantCode: 1},
		{name: "only an older review", task: TaskReview, answer: reviewPostedAnswer([]string{"uf-divisor@" + before}, nil), wantCode: 1},
		{name: "someone else's review", task: TaskReview, answer: reviewPostedAnswer([]string{"alice@" + after}, []string{"bob@" + after}), wantCode: 1},
		{name: "pending review only", task: TaskReview, answer: reviewPostedAnswer([]string{"uf-divisor@"}, nil), wantCode: 1},
		{name: "GitHub unreachable keeps ok", task: TaskReview, err: errors.New("offline")},
		{name: "not a review run", task: TaskCI, answer: reviewPostedAnswer(nil, nil)},
		{name: "already failed", task: TaskReview, code: 1, answer: reviewPostedAnswer(nil, nil), wantCode: 1},
		{name: "handed to a person", task: TaskReview, human: true, answer: reviewPostedAnswer(nil, nil)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			asked := 0
			d.ghQuery = func(_ context.Context, q string, out any) error {
				asked++
				if !strings.Contains(q, `repository(owner: "unbound-force", name: "gaze")`) || !strings.Contains(q, "pullRequest(number: 490)") {
					t.Errorf("query = %s", q)
				}
				if tc.err != nil {
					return tc.err
				}
				return json.Unmarshal([]byte(tc.answer), out)
			}
			r := Record{Task: tc.task, Ref: "unbound-force/gaze#490", Repo: "unbound-force/gaze", Num: 490, StartedAt: start}
			code := tc.code
			o := outcome{code: &code, humanNeeded: tc.human}
			d.checkReviewPosted(context.Background(), r, &o)
			if *o.code != tc.wantCode {
				t.Errorf("code = %d, want %d (reason %q)", *o.code, tc.wantCode, o.reason)
			}
			if tc.wantCode == 1 && tc.code == 0 && o.reason != noReviewReason {
				t.Errorf("reason = %q, want %q", o.reason, noReviewReason)
			}
			if (tc.task != TaskReview || tc.code != 0 || tc.human) && asked != 0 {
				t.Errorf("asked GitHub %d times, want none", asked)
			}
		})
	}
}

// The gaze#490 run: opencode ended the session cleanly partway through the
// review, so the run read as ok though it posted nothing.
func TestFinishReviewRunWithoutReview(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	start := time.Now().UTC()
	rec := Record{Task: TaskReview, Ref: "unbound-force/gaze#490", Repo: "unbound-force/gaze", Num: 490,
		Runner: "herdr", Mode: modeTUI, PaneID: "w2:pV", StartedAt: start, SessionID: "ses_1", Worked: true}
	d.export = func(context.Context, Machine, string, string) (string, error) {
		return `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[{"type":"text","text":"Continuing at Step 2."}]}]}`, nil
	}
	d.ghQuery = func(_ context.Context, _ string, out any) error {
		return json.Unmarshal([]byte(reviewPostedAnswer(nil, nil)), out)
	}
	d.records = []Record{rec}
	d.finishRecord(rec, nil, false)
	got := d.records[0]
	if st := runStatus(got, false, false); st != RunFailed {
		t.Errorf("status = %s, want failed", st)
	}
	if got.FailReason != noReviewReason {
		t.Errorf("FailReason = %q, want %q", got.FailReason, noReviewReason)
	}
}

// standingAnswer is GitHub's answer for a PR at head whose reviews are all
// login's, of commit oid, in the given states oldest first, submitted long
// before any run.
func standingAnswer(head, login, oid string, states ...string) string {
	nodes := make([]string, len(states))
	for i, s := range states {
		nodes[i] = fmt.Sprintf(`{"author":{"login":%q},"submittedAt":"2026-01-01T00:00:00Z","state":%q,"url":"https://example/review/1","commit":{"oid":%q}}`, login, s, oid)
	}
	return fmt.Sprintf(`{"viewer":{"login":"me"},"repository":{"pullRequest":{"headRefOid":%q,"reviews":{"nodes":[%s]},"comments":{"nodes":[]}}}}`,
		head, strings.Join(nodes, ","))
}

// uf.review-pr posts nothing when my review of the head already stands
// with the same verdict: that run did its job.
func TestReviewPostedStanding(t *testing.T) {
	cases := []struct {
		name     string
		answer   string
		wantCode int
	}{
		{"my approval stands on the head", standingAnswer("h1", "me", "h1", "APPROVED"), 0},
		{"my comment review stands on the head", standingAnswer("h1", "me", "h1", "COMMENTED"), 0},
		{"my changes-requested review stands", standingAnswer("h1", "me", "h1", "CHANGES_REQUESTED"), 0},
		{"my review of an older head", standingAnswer("h2", "me", "h1", "APPROVED"), 1},
		{"my review was dismissed", standingAnswer("h1", "me", "h1", "DISMISSED"), 1},
		{"my pending review doesn't stand", standingAnswer("h1", "me", "h1", "PENDING"), 1},
		{"someone else's review of the head", standingAnswer("h1", "alice", "h1", "APPROVED"), 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.ghQuery = func(_ context.Context, q string, out any) error {
				for _, want := range []string{"headRefOid", "state", "url", "commit { oid }"} {
					if !strings.Contains(q, want) {
						t.Errorf("query = %s", q)
					}
				}
				return json.Unmarshal([]byte(tc.answer), out)
			}
			r := Record{Task: TaskReview, Ref: "unbound-force/gaze#490", Repo: "unbound-force/gaze", Num: 490, StartedAt: time.Now()}
			code := 0
			o := outcome{code: &code}
			d.checkReviewPosted(context.Background(), r, &o)
			if *o.code != tc.wantCode {
				t.Errorf("code = %d, want %d (reason %q)", *o.code, tc.wantCode, o.reason)
			}
			// The reason becomes the run's FailReason, so pin it
			// (TestCheckReviewPosted's convention), not just the code.
			if tc.wantCode == 1 && o.reason != noReviewReason {
				t.Errorf("reason = %q, want %q", o.reason, noReviewReason)
			}
		})
	}
}

// standing picks my newest submitted review of the head, not an older one.
func TestStandingNewestWins(t *testing.T) {
	cases := []struct {
		name   string
		answer string
		want   string
	}{
		{"newest is changes-requested", standingAnswer("h1", "me", "h1", "APPROVED", "CHANGES_REQUESTED"), "CHANGES_REQUESTED"},
		{"newest is approval", standingAnswer("h1", "me", "h1", "CHANGES_REQUESTED", "APPROVED"), "APPROVED"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var p postedPR
			if err := json.Unmarshal([]byte(tc.answer), &p); err != nil {
				t.Fatal(err)
			}
			if n := p.standing("h1"); n == nil || n.State != tc.want {
				t.Errorf("standing = %+v, want state %s", n, tc.want)
			}
		})
	}
}

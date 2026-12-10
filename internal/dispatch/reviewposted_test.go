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
// comments, each "login@time" (time "" for a pending review).
func reviewPostedAnswer(viewer string, reviews, comments []string) string {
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
	return fmt.Sprintf(`{"viewer":{"login":%q},"repository":{"pullRequest":{"reviews":{"nodes":%s},"comments":{"nodes":%s}}}}`,
		viewer, nodes(reviews, "submittedAt"), nodes(comments, "createdAt"))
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
		{name: "bot review after start", task: TaskReview, answer: reviewPostedAnswer("me", []string{"uf-divisor@" + after}, nil)},
		{name: "my review after start", task: TaskReview, answer: reviewPostedAnswer("me", []string{"me@" + after}, nil)},
		{name: "my comment after start", task: TaskReview, answer: reviewPostedAnswer("me", nil, []string{"me@" + after})},
		{name: "within clock slack", task: TaskReview, answer: reviewPostedAnswer("me", []string{"uf-divisor@" + skewed}, nil)},
		{name: "nothing posted", task: TaskReview, answer: reviewPostedAnswer("me", nil, nil), wantCode: 1},
		{name: "only an older review", task: TaskReview, answer: reviewPostedAnswer("me", []string{"uf-divisor@" + before}, nil), wantCode: 1},
		{name: "someone else's review", task: TaskReview, answer: reviewPostedAnswer("me", []string{"alice@" + after}, []string{"bob@" + after}), wantCode: 1},
		{name: "pending review only", task: TaskReview, answer: reviewPostedAnswer("me", []string{"uf-divisor@"}, nil), wantCode: 1},
		{name: "GitHub unreachable keeps ok", task: TaskReview, err: errors.New("offline")},
		{name: "not a review run", task: TaskCI, answer: reviewPostedAnswer("me", nil, nil)},
		{name: "already failed", task: TaskReview, code: 1, answer: reviewPostedAnswer("me", nil, nil), wantCode: 1},
		{name: "handed to a person", task: TaskReview, human: true, answer: reviewPostedAnswer("me", nil, nil)},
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
		return json.Unmarshal([]byte(reviewPostedAnswer("me", nil, nil)), out)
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

package releases

// The secondary rate limit, release-planning FR-007: gh wraps the 429
// whose body names it so errors.Is reports gh.ErrSecondaryLimit
// (internal/gh), and NewPlan wraps its api with retry.go — the whole walk
// answers that one sentinel with a single backoff step and one retry,
// bounded by the caller's deadline. The backoff is injected to
// milliseconds so nothing here sleeps a real second.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/gh"
)

// limitErr is what gh.Client.REST answers a secondary rate limit with
// (internal/gh): the sentinel for errors.Is, the limit named in the text.
func limitErr(path string) error {
	return fmt.Errorf("%s: %w: gh api: HTTP 429: You have exceeded a secondary rate limit and need to wait before trying again", path, gh.ErrSecondaryLimit)
}

// fixedErrAPI answers every REST call with the same error and counts the
// calls — the decorator against one unchanging failure, no GitHub state.
type fixedErrAPI struct {
	err error

	mu    sync.Mutex
	calls int
}

// REST counts the call and answers the one canned error.
func (f *fixedErrAPI) REST(_ context.Context, _ string, _ any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.err
}

// limitOnceAPI is fakeGitHub with one path that answers the secondary
// limit the first time it's asked, then the canned state: the transient
// limit the walk must wait out and retry. asked counts every ask at that
// path, the failed one included — fakeAPI only sees the calls that reach
// its canned state.
type limitOnceAPI struct {
	*fakeGitHub
	path string

	mu    sync.Mutex
	hit   bool
	asked int
}

// REST answers path with the limit once, then calls through.
func (f *limitOnceAPI) REST(ctx context.Context, path string, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if path == f.path {
		f.asked++
		if !f.hit {
			f.hit = true
			return limitErr(path)
		}
	}
	return f.fakeGitHub.REST(ctx, path, out)
}

// TestSecondaryLimit_WalkRetriesOnceAndContinues: one mid-walk call
// answers the secondary limit, the plan waits out the backoff and retries
// once, and the walk goes on to the green commit — the retried path
// asked exactly twice.
func TestSecondaryLimit_WalkRetriesOnceAndContinues(t *testing.T) {
	f := &limitOnceAPI{fakeGitHub: walkable(), path: runsPath(mid)}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	p, err := NewPlan(ctx, f, PlanOptions{Repo: "acme/tool", RetryBackoff: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Ready() || p.SHA != green || len(p.PassedOver) != 2 {
		t.Errorf("ready %v sha %.7s passed over %q: want the walk to continue to 3333333: %v",
			p.Ready(), p.SHA, p.PassedOver, p.Failed())
	}
	if f.asked != 2 {
		t.Errorf("%s asked %d times, want the one call and its single retry", runsPath(mid), f.asked)
	}
}

// TestSecondaryLimit_ExhaustedRetryNamesTheLimit: a limit that never
// lifts spends the one retry and fails the plan naming the limit, the
// sentinel still findable in the chain.
func TestSecondaryLimit_ExhaustedRetryNamesTheLimit(t *testing.T) {
	f := &fixedErrAPI{err: limitErr("repos/acme/tool")}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err := NewPlan(ctx, f, PlanOptions{Repo: "acme/tool", RetryBackoff: 5 * time.Millisecond})
	if err == nil || !strings.Contains(err.Error(), "secondary rate limit") {
		t.Fatalf("err = %v, want the plan to fail naming the limit", err)
	}
	if !errors.Is(err, gh.ErrSecondaryLimit) {
		t.Errorf("err = %v, want the sentinel in the chain", err)
	}
	if f.calls != 2 {
		t.Errorf("%d calls, want the one call and its single retry", f.calls)
	}
}

// TestSecondaryLimit_OtherFailuresNeverRetried: a bare 429 (no
// secondary-limit body), a 5xx, and a transport failure each fail the
// call outright — exactly one call, the client's own error back.
func TestSecondaryLimit_OtherFailuresNeverRetried(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{"a bare 429", errors.New("gh api: HTTP 429: Too Many Requests")},
		{"a 502", errors.New("gh api: HTTP 502: Bad Gateway")},
		{"a transport failure", errors.New("gh api: dial tcp: lookup api.github.com: no such host")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fixedErrAPI{err: c.err}
			got := newRetrySecondary(f, time.Millisecond).REST(t.Context(), "repos/acme/tool", nil)
			if f.calls != 1 {
				t.Errorf("%d calls, want exactly one: only the secondary limit is retryable", f.calls)
			}
			if !errors.Is(got, c.err) {
				t.Errorf("err = %v, want the client's own error back untouched", got)
			}
		})
	}
}

// TestSecondaryLimit_DeadlineOverrunFailsFast: a deadline the default
// backoff would overrun never waits — the call fails fast naming the
// limit and the deadline, with the sentinel kept, and the retry never
// happens.
func TestSecondaryLimit_DeadlineOverrunFailsFast(t *testing.T) {
	f := &fixedErrAPI{err: limitErr("repos/acme/tool")}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	got := newRetrySecondary(f, 0).REST(ctx, "repos/acme/tool", nil)
	if f.calls != 1 {
		t.Errorf("%d calls, want no retry once the deadline would be overrun", f.calls)
	}
	if !errors.Is(got, gh.ErrSecondaryLimit) || !strings.Contains(got.Error(), "retry would overrun the") {
		t.Errorf("err = %v, want a fast failure naming the limit and the overrun deadline", got)
	}
}

// TestSecondaryLimit_CancelledWaitAborts: a context already cancelled
// when the wait would start aborts it — one call, no retry — and the
// error says the retry was aborted and why.
func TestSecondaryLimit_CancelledWaitAborts(t *testing.T) {
	f := &fixedErrAPI{err: limitErr("repos/acme/tool")}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got := newRetrySecondary(f, 0).REST(ctx, "repos/acme/tool", nil)
	if f.calls != 1 {
		t.Errorf("%d calls, want the cancelled wait to abort before the retry", f.calls)
	}
	if !errors.Is(got, context.Canceled) || !strings.Contains(got.Error(), "secondary rate limit; retry aborted") {
		t.Errorf("err = %v, want the aborted retry naming the limit and the cancellation", got)
	}
}

// TestSecondaryLimit_BackoffIsBounded: PlanOptions.RetryBackoff is
// caller-settable and the walk's ctx may carry no deadline, so the step
// alone must stay bounded (FR-007): zero or below means the 1s default, a
// sane value passes through, and one past maxSecondaryBackoff is capped
// there — a misconfigured value can't stall the walk unbounded.
func TestSecondaryLimit_BackoffIsBounded(t *testing.T) {
	cases := []struct {
		in   time.Duration
		want time.Duration
	}{
		{0, secondaryBackoff},
		{-time.Second, secondaryBackoff},
		{5 * time.Millisecond, 5 * time.Millisecond},
		{time.Hour, maxSecondaryBackoff},
	}
	for _, c := range cases {
		r := newRetrySecondary(&fixedErrAPI{}, c.in).(*retrySecondary)
		if r.backoff != c.want {
			t.Errorf("newRetrySecondary(backoff %s) waits %s, want %s", c.in, r.backoff, c.want)
		}
	}
}

// TestSecondaryLimit_NoDeadlineStillRetriesBounded: the walk's ctx may
// carry no deadline at all (the hub's context.Background path), and the
// retry must still work — wait the bounded backoff, retry once, continue —
// rather than fail fast the way a deadline-overrun does. The backoff is
// injected to milliseconds so the wait is real but brief.
func TestSecondaryLimit_NoDeadlineStillRetriesBounded(t *testing.T) {
	f := &limitOnceAPI{fakeGitHub: walkable(), path: runsPath(mid)}
	// t.Context() carries no deadline until the test's own timeout
	// looms: the retry.go branch under test is the ctx.Deadline() miss.
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool", RetryBackoff: 5 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Ready() || p.SHA != green {
		t.Errorf("ready %v sha %.7s: want the walk to continue to 3333333: %v",
			p.Ready(), p.SHA, p.Failed())
	}
	if f.asked != 2 {
		t.Errorf("%s asked %d times, want the one call and its single retry", runsPath(mid), f.asked)
	}
}

package releases

// The walk back's one retryable failure (release-planning FR-007): a
// GitHub secondary rate limit, the HTTP 429 whose body names it. internal/gh
// wraps matching failures so errors.Is reports gh.ErrSecondaryLimit, and
// this file answers that one sentinel with a single backoff step and one
// retry, bounded by the caller's deadline. Every other failure — a bare
// 429, a 5xx, a transport or parse error — passes through untouched: the
// limit is the one failure class worth waiting out mid-walk, and one step
// keeps the retry window inside the ReleasePlan deadline's headroom
// (design D6; walk_timing_test.go sizes that budget).

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jflowers/gh-hud/internal/gh"
)

// secondaryBackoff is the one backoff step a secondary-limit retry waits:
// long enough for a transient limit to lift, a rounding error against the
// ReleasePlan deadline's ~2x headroom (FR-004, design D3/D6 —
// walk_timing_test.go's budget comparison).
const secondaryBackoff = time.Second

// maxSecondaryBackoff caps a caller-set RetryBackoff: PlanOptions makes the
// step configurable and ctx may carry no deadline, so without a cap one
// misconfigured value could stall the walk unbounded (FR-007's "bounded"
// backoff). A minute is generous against the 1s default yet still bounded.
const maxSecondaryBackoff = time.Minute

// retrySecondary is an API that answers gh.ErrSecondaryLimit with one
// retry after a single backoff step, bounded by ctx's deadline: a wait
// that would overrun the deadline fails fast instead, naming the limit.
// It holds no state, so the walk's bounded concurrency (gate.go) shares
// one safely.
type retrySecondary struct {
	api     API
	backoff time.Duration
}

// newRetrySecondary wraps api for the secondary-limit retry. backoff at
// or below zero means secondaryBackoff; one above maxSecondaryBackoff is
// capped there.
func newRetrySecondary(api API, backoff time.Duration) API {
	switch {
	case backoff <= 0:
		backoff = secondaryBackoff
	case backoff > maxSecondaryBackoff:
		backoff = maxSecondaryBackoff
	}
	return &retrySecondary{api: api, backoff: backoff}
}

// REST calls through, retrying once when the call answered a secondary
// rate limit. The wait is ctx-aware — a cancelled context aborts it — and
// deadline-bounded: a retry that would overrun ctx's deadline never
// waits, so the plan fails inside the caller's budget, not past it.
func (r *retrySecondary) REST(ctx context.Context, path string, out any) error {
	err := r.api.REST(ctx, path, out)
	if !errors.Is(err, gh.ErrSecondaryLimit) {
		return err
	}
	if d, ok := ctx.Deadline(); ok && time.Now().Add(r.backoff).After(d) {
		return fmt.Errorf("secondary rate limit; retry would overrun the %s deadline: %w", d.Format(time.RFC3339), err)
	}
	t := time.NewTimer(r.backoff)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return fmt.Errorf("secondary rate limit; retry aborted: %w", ctx.Err())
	case <-t.C:
	}
	return r.api.REST(ctx, path, out)
}

var _ API = (*retrySecondary)(nil)

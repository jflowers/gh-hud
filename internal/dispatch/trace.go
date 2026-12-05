package dispatch

// A dispatch's trace: how long each step of one start took, so a start
// that was slow or failed can be explained afterwards. A start from the
// phone once timed out with nothing on the hub to say where its two
// minutes went; the hub now logs the trace of every start by hand.
//
// The trace rides in the context. Steps mark the time since the previous
// mark, so a step's time includes any wait before it. A context without a
// trace marks nothing.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Trace is the step timings of one dispatch.
type Trace struct {
	mu    sync.Mutex
	now   func() time.Time
	start time.Time
	last  time.Time
	where string // the placement being tried, prefixed to its steps
	steps []string
}

type traceKey struct{}

// WithTrace returns ctx carrying a new trace that starts now.
func WithTrace(ctx context.Context) (context.Context, *Trace) {
	return withTraceClock(ctx, time.Now)
}

func withTraceClock(ctx context.Context, now func() time.Time) (context.Context, *Trace) {
	t := &Trace{now: now}
	t.start = now()
	t.last = t.start
	return context.WithValue(ctx, traceKey{}, t), t
}

func traceOf(ctx context.Context) *Trace {
	t, _ := ctx.Value(traceKey{}).(*Trace)
	return t
}

// mark records step as ended now, taking the time since the last mark.
func mark(ctx context.Context, step string) {
	if t := traceOf(ctx); t != nil {
		t.mark(step)
	}
}

// Mark records step as ended now (for steps outside this package).
func (t *Trace) Mark(step string) { t.mark(step) }

// tracePlacement sets the placement later steps are tried at ("" to clear).
func tracePlacement(ctx context.Context, where string) {
	if t := traceOf(ctx); t != nil {
		t.mu.Lock()
		t.where = where
		t.mu.Unlock()
	}
}

func (t *Trace) mark(step string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.now()
	if t.where != "" {
		step = t.where + " " + step
	}
	t.steps = append(t.steps, fmt.Sprintf("%s %s", step, roundTook(now.Sub(t.last))))
	t.last = now
}

// Took is the time since the trace started.
func (t *Trace) Took() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	return roundTook(t.now().Sub(t.start))
}

// String is the steps in order, e.g. "find 0.2s · candidates 1.1s ·
// local:zero-dot-force@zinnia prepare-bot 0.3s · …".
func (t *Trace) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	if len(t.steps) == 0 {
		return "no steps"
	}
	return strings.Join(t.steps, " · ")
}

// roundTook rounds to a tenth of a second under a minute, a second above.
func roundTook(d time.Duration) time.Duration {
	if d < time.Minute {
		return d.Round(100 * time.Millisecond)
	}
	return d.Round(time.Second)
}

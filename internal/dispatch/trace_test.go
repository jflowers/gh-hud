package dispatch

import (
	"context"
	"testing"
	"time"
)

func TestTraceSteps(t *testing.T) {
	now := time.Date(2026, 12, 5, 16, 8, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	ctx, tr := withTraceClock(context.Background(), clock)
	now = now.Add(1200 * time.Millisecond)
	mark(ctx, "machines")
	tracePlacement(ctx, "local:acme@zinnia")
	now = now.Add(300 * time.Millisecond)
	mark(ctx, "bot")
	now = now.Add(95 * time.Second)
	mark(ctx, "refused")
	tracePlacement(ctx, "")
	now = now.Add(40 * time.Millisecond)
	tr.Mark("done")
	want := "machines 1.2s · local:acme@zinnia bot 300ms · local:acme@zinnia refused 1m35s · done 0s"
	if got := tr.String(); got != want {
		t.Errorf("trace = %q\nwant    %q", got, want)
	}
	if got := tr.Took(); got != 97*time.Second {
		t.Errorf("took = %s, want 1m37s", got)
	}
}

func TestTraceAbsentMarksNothing(t *testing.T) {
	mark(context.Background(), "machines") // no trace: no panic, no effect
	tracePlacement(context.Background(), "x")
	_, tr := WithTrace(context.Background())
	if got := tr.String(); got != "no steps" {
		t.Errorf("empty trace = %q", got)
	}
}

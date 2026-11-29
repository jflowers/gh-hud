package dispatch

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// A sweep's upkeep that changed something is history; one that found the
// checkout up to date isn't.
func TestHistorySweepUpkeep(t *testing.T) {
	d, _, work := upkeepTest(t, config.UpkeepAuto)
	ctx := context.Background()
	if _, err := d.upkeepCheckout(ctx, d.localMachine(), work); err != nil {
		t.Fatal(err)
	}
	if _, err := d.upkeepCheckout(ctx, d.localMachine(), work); err != nil {
		t.Fatal(err)
	}
	h := d.CheckoutHistory()
	if len(h) != 1 {
		t.Fatalf("history = %+v, want the fast-forward only", h)
	}
	e := h[0]
	if e.Kind != EventUpkeep || e.Action != "" || e.Dir != work || e.Outcome != "fast-forward main by 1" ||
		!slices.Equal(e.Did, []string{"fast-forward main by 1"}) || e.Err != "" {
		t.Errorf("event = %+v", e)
	}
	if e.Started.IsZero() || e.Ended.Before(e.Started) {
		t.Errorf("times = %v → %v", e.Started, e.Ended)
	}
}

// Report mode says what it would do on every sweep: not news.
func TestHistorySkipsReportUpkeep(t *testing.T) {
	d, _, work := upkeepTest(t, config.UpkeepReport)
	if _, err := d.upkeepCheckout(context.Background(), d.localMachine(), work); err != nil {
		t.Fatal(err)
	}
	if h := d.CheckoutHistory(); len(h) != 0 {
		t.Errorf("history = %+v", h)
	}
}

// An action asked for by hand is one event, the action's, even though it
// runs an upkeep; and actions that did nothing are history too.
func TestHistoryCheckoutActions(t *testing.T) {
	d, _, work := upkeepTest(t, config.UpkeepReport)
	if _, err := runAction(t, d, work, CheckoutPull); err != nil {
		t.Fatal(err)
	}
	if _, err := runAction(t, d, work, CheckoutDiscard); err != nil {
		t.Fatal(err)
	}
	h := d.CheckoutHistory()
	if len(h) != 2 {
		t.Fatalf("history = %+v", h)
	}
	if e := h[0]; e.Kind != EventAction || e.Action != CheckoutDiscard || e.Outcome != "nothing to discard" {
		t.Errorf("newest = %+v", e)
	}
	if e := h[1]; e.Kind != EventAction || e.Action != CheckoutPull || e.Outcome != "fast-forward main by 1" || e.Err != "" {
		t.Errorf("oldest = %+v", e)
	}
	if ws, repo := checkoutNames(work); h[0].Workspace != ws || h[0].Repo != repo {
		t.Errorf("names = %q %q, want %q %q", h[0].Workspace, h[0].Repo, ws, repo)
	}
}

// A failed action records why.
func TestHistoryActionFailure(t *testing.T) {
	d, _, work := upkeepTest(t, config.UpkeepReport)
	if _, err := runAction(t, d, work, CheckoutLearnings); err == nil {
		t.Fatal("learnings ran with learnings_pr off")
	}
	h := d.CheckoutHistory()
	if len(h) != 1 || h[0].Action != CheckoutLearnings || !strings.Contains(h[0].Err, "learnings_pr is off") {
		t.Errorf("history = %+v", h)
	}
}

// Reindexes that ran are history; skipped ones aren't.
func TestHistoryReindex(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	at := time.Now()
	d.recordReindex("", "/w/acme@1/r", ReindexResult{At: at, Skipped: "dewey.lock held"})
	d.recordReindex("mini", "/w/acme@1/r", ReindexResult{At: at, Duration: 41 * time.Second, Reasons: []string{"unindexed"}})
	h := d.CheckoutHistory()
	if len(h) != 1 {
		t.Fatalf("history = %+v", h)
	}
	e := h[0]
	if e.Kind != EventReindex || e.Machine != "mini" || e.Outcome != "ok in 41s" || e.Workspace != "acme@1" ||
		e.Repo != "acme/r" || !e.Started.Equal(at.Add(-41*time.Second)) || !slices.Equal(e.Did, []string{"reindex: unindexed"}) {
		t.Errorf("event = %+v", e)
	}
}

// The history keeps the newest events, and a follower reads the owner's
// file.
func TestHistoryCapAndPersistence(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	if !d.owns() {
		t.Skip("the test dispatcher doesn't own dispatch")
	}
	for i := range checkoutHistoryCap + 5 {
		d.recordCheckoutEvent(CheckoutEvent{Kind: EventUpkeep, Dir: "/w/acme@1/r", Outcome: strings.Repeat("x", i%3+1), Started: time.Unix(int64(i), 0)})
	}
	h := d.CheckoutHistory()
	if len(h) != checkoutHistoryCap || h[0].Started.Unix() != checkoutHistoryCap+4 || h[len(h)-1].Started.Unix() != 5 {
		t.Fatalf("history: %d events, newest %v, oldest %v", len(h), h[0].Started, h[len(h)-1].Started)
	}
	other := &Dispatcher{opts: d.opts}
	if got := other.CheckoutHistory(); len(got) != checkoutHistoryCap || !got[0].Started.Equal(h[0].Started) {
		t.Errorf("read back %d events", len(got))
	}
}

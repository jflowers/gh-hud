package hub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/model"
)

// slowDisp's Dispatch runs hook before answering like fakeDisp.
type slowDisp struct {
	*fakeDisp
	hook func(ctx context.Context) error
}

func (d *slowDisp) Dispatch(ctx context.Context, task dispatch.Task, it model.Item, auto bool) (dispatch.Record, error) {
	if err := d.hook(ctx); err != nil {
		return dispatch.Record{}, err
	}
	return d.fakeDisp.Dispatch(ctx, task, it, auto)
}

type logLines struct {
	mu    sync.Mutex
	lines []string
}

func (l *logLines) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *logLines) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

// logged returns the lines logged so far, in order, as a fresh slice: tests
// that assert exact lines and exact counts read it after the call under
// test.
func (l *logLines) logged() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.lines)
}

func dispatchHub(t *testing.T, d Dispatcher) (*Hub, *logLines) {
	t.Helper()
	h := withItems(t, d)
	l := &logLines{}
	h.opts.Logf = l.logf
	return h, l
}

func TestDispatchLogsTraceAndOutcome(t *testing.T) {
	h, l := dispatchHub(t, &fakeDisp{owner: true})
	if _, err := h.Dispatch(t.Context(), dispatch.TaskReview, "u1"); err != nil {
		t.Fatal(err)
	}
	got := l.all()
	for _, want := range []string{"dispatch review u1: asked", "dispatch review u1: find ", "dispatch review u1 started in ws after "} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q:\n%s", want, got)
		}
	}
}

func TestDispatchLogsRefusal(t *testing.T) {
	d := &slowDisp{fakeDisp: &fakeDisp{owner: true}, hook: func(context.Context) error { return errors.New("busy: herdr agent active in zinnia") }}
	h, l := dispatchHub(t, d)
	if _, err := h.Dispatch(t.Context(), dispatch.TaskReview, "u1"); err == nil {
		t.Fatal("want the refusal")
	}
	if got := l.all(); !strings.Contains(got, "review u1 didn't start after ") || !strings.Contains(got, "busy: herdr agent active in zinnia") {
		t.Errorf("log lacks the refusal:\n%s", got)
	}
}

// A caller that stops waiting (the phone's deadline) still gets the
// outcome told: as a notice, which the apps show and serve logs.
func TestDispatchOutcomeIsANoticeWhenTheCallerLeft(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	d := &slowDisp{fakeDisp: &fakeDisp{owner: true}, hook: func(context.Context) error { cancel(); return nil }}
	h, _ := dispatchHub(t, d)
	sub, subCancel := context.WithCancel(t.Context())
	defer subCancel()
	_, events := h.Subscribe(sub)
	if _, err := h.Dispatch(ctx, dispatch.TaskReview, "u1"); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(2 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Kind == EventNotice && strings.Contains(e.Text, "review u1 started in ws") && strings.Contains(e.Text, "the caller had stopped waiting") {
				return
			}
		case <-deadline:
			t.Fatal("no notice of the outcome")
		}
	}
}

// TestExecuteCaseActionNamesTheCaller holds the audit attribution
// FR-018 asks: every attempt's line names who ran it — the owner the
// trust boundary vouched for, and a call from inside the hub's own
// process (the embedded TUI, a test) named for what it is.
func TestExecuteCaseActionNamesTheCaller(t *testing.T) {
	h, l := dispatchHub(t, &fakeDisp{owner: true})
	res, err := h.ExecuteCaseAction(WithCaller(t.Context(), CallerOwner), "case|acme/r#1|run1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != dispatch.ExecutionOK {
		t.Errorf("status %q", res.Status)
	}
	got := l.all()
	// The ask's id is AuditEcho's sanitized echo (quoted); the outcome
	// carries the validated id and the FR-017 result text. Both name
	// the action index and the caller.
	for _, want := range []string{
		`case action "case|acme/r#1|run1"[0] (owner): asked`,
		"case action case|acme/r#1|run1[0] (owner): ok: ran",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q:\n%s", want, got)
		}
	}
	if _, err := h.ExecuteCaseAction(t.Context(), "case|acme/r#2|run2", 1); err != nil {
		t.Fatal(err)
	}
	if want := `case action "case|acme/r#2|run2"[1] (local): asked`; !strings.Contains(l.all(), want) {
		t.Errorf("log lacks %q:\n%s", want, l.all())
	}
}

// TestCancelPendingActionNamesTheCaller holds the other half of FR-018's
// attribution: a cancellation's lines name who ran it, exactly an
// execution's do, marked cancel — the kind its AuditEntry carries
// (data-model.md). The owner the trust boundary vouched for, and a call
// from inside the hub's own process named for what it is.
func TestCancelPendingActionNamesTheCaller(t *testing.T) {
	h, l := dispatchHub(t, &fakeDisp{owner: true})
	res, err := h.CancelPendingAction(WithCaller(t.Context(), CallerOwner), "case|acme/r#1|run1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != dispatch.ExecutionCancelled {
		t.Errorf("status %q", res.Status)
	}
	got := l.all()
	// The ask's id is AuditEcho's sanitized echo (quoted); the outcome
	// carries the validated id, the FR-014 status, and the result text.
	// Both mark the attempt cancel and name the caller.
	for _, want := range []string{
		`case action cancel "case|acme/r#1|run1"[0] (owner): asked`,
		"case action cancel case|acme/r#1|run1[0] (owner): cancelled: nothing ran",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q:\n%s", want, got)
		}
	}
	if _, err := h.CancelPendingAction(t.Context(), "case|acme/r#2|run2", 1); err != nil {
		t.Fatal(err)
	}
	if want := `case action cancel "case|acme/r#2|run2"[1] (local): asked`; !strings.Contains(l.all(), want) {
		t.Errorf("log lacks %q:\n%s", want, l.all())
	}
}

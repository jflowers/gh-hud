package hub

import (
	"context"
	"errors"
	"fmt"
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

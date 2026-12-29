package hub

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/model"
)

// refuseDisp's TryQueued refuses with errs in turn, then starts.
type refuseDisp struct {
	*fakeDisp
	mu   sync.Mutex
	errs []error
}

func (d *refuseDisp) TryQueued(ctx context.Context, task dispatch.Task, it model.Item) (dispatch.Record, error) {
	d.mu.Lock()
	var err error
	if len(d.errs) > 0 {
		err, d.errs = d.errs[0], d.errs[1:]
	}
	d.mu.Unlock()
	if err != nil {
		return dispatch.Record{}, err
	}
	return d.fakeDisp.TryQueued(ctx, task, it)
}

type noticeLog struct {
	mu   sync.Mutex
	text []string
}

func (n *noticeLog) all() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return strings.Join(n.text, "\n")
}

func startHub(t *testing.T, d Dispatcher) (*Hub, *logLines, *noticeLog) {
	t.Helper()
	h, l := dispatchHub(t, d)
	n := &noticeLog{}
	_, events := h.Subscribe(t.Context())
	go func() {
		for e := range events {
			if e.Kind == EventNotice {
				n.mu.Lock()
				n.text = append(n.text, e.Text)
				n.mu.Unlock()
			}
		}
	}()
	return h, l, n
}

// pass runs one start pass and waits for its tries to end.
func pass(t *testing.T, h *Hub) {
	t.Helper()
	h.startPass(t.Context())
	waitFor(t, "tries to end", func() bool {
		h.startMu.Lock()
		defer h.startMu.Unlock()
		for _, st := range h.starts {
			if st.running {
				return false
			}
		}
		return true
	})
}

func TestStartAnswersThenStarts(t *testing.T) {
	d := &fakeDisp{owner: true, queue: []dispatch.QueueEntry{{Task: dispatch.TaskCI, Ref: "acme/r#9"}}}
	h, l, n := startHub(t, d)
	expires, err := h.Start(t.Context(), dispatch.TaskReview, "u1")
	if err != nil {
		t.Fatal(err)
	}
	if want := h.opts.Now().Add(startCap); expires.Sub(want).Abs() > time.Second {
		t.Errorf("expires = %v, want about %v", expires, want)
	}
	q := d.Queue()
	if len(q) != 2 || q[0].Ref != "acme/r#1" || q[0].Expires != expires {
		t.Fatalf("queue = %+v, want the start first with its expiry", q)
	}
	if d.calls != nil {
		t.Fatalf("Start dispatched before answering: %v", d.calls)
	}
	pass(t, h)
	if q := d.Queue(); len(q) != 1 || q[0].Ref != "acme/r#9" {
		t.Errorf("queue = %+v, want only the entry queued before", q)
	}
	got := l.all()
	for _, want := range []string{
		"start review acme/r#1: asked; trying now, then every 1m0s until ",
		"start review acme/r#1: try 1",
		"start review acme/r#1: try 1: find ",
		"start review acme/r#1 started in ws after ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q:\n%s", want, got)
		}
	}
	waitFor(t, "started notice", func() bool { return strings.Contains(n.all(), "review acme/r#1 started in ws") })
	// The entry queued by hand isn't the hub's to try.
	if strings.Contains(strings.Join(d.calls, "\n"), "acme/r#9") {
		t.Errorf("tried an entry you queued: %v", d.calls)
	}
}

func TestStartRetriesAndAnnouncesEachNewReason(t *testing.T) {
	busy := errors.New("no idle checkout")
	d := &refuseDisp{fakeDisp: &fakeDisp{owner: true}, errs: []error{busy, busy, errors.New("dirty checkout")}}
	h, l, n := startHub(t, d)
	if _, err := h.Start(t.Context(), dispatch.TaskReview, "u1"); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		pass(t, h)
	}
	if q := d.Queue(); len(q) != 1 {
		t.Fatalf("queue = %+v, want the start still waiting", q)
	}
	pass(t, h)
	if q := d.Queue(); len(q) != 0 {
		t.Fatalf("queue = %+v, want it started", q)
	}
	got := l.all()
	for _, want := range []string{
		"start review acme/r#1: try 1 didn't start after ",
		": no idle checkout; trying again in 1m0s, until ",
		"start review acme/r#1: try 3 didn't start after ",
		"start review acme/r#1 started in ws after ",
		"(try 4)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("log lacks %q:\n%s", want, got)
		}
	}
	waitFor(t, "notices", func() bool { return strings.Contains(n.all(), "started in ws") })
	all := n.all()
	if c := strings.Count(all, "hasn't started: no idle checkout"); c != 1 {
		t.Errorf("busy announced %d times, want once:\n%s", c, all)
	}
	if !strings.Contains(all, "hasn't started: dirty checkout") {
		t.Errorf("new reason not announced:\n%s", all)
	}
}

func TestStartGivesUpAfterItsHour(t *testing.T) {
	d := &refuseDisp{fakeDisp: &fakeDisp{owner: true}, errs: []error{errors.New("no idle checkout")}}
	h, l, n := startHub(t, d)
	// A clock the test can move without racing a pass goroutine: a try's
	// publish runs on its own goroutine and asks Now for the alert
	// windows, so the field itself stays put and only the value it
	// returns moves — atomically.
	var later atomic.Value // a time.Time, once the clock jumps
	h.opts.Now = func() time.Time {
		if v, ok := later.Load().(time.Time); ok {
			return v
		}
		return time.Now()
	}
	if _, err := h.Start(t.Context(), dispatch.TaskReview, "u1"); err != nil {
		t.Fatal(err)
	}
	pass(t, h)
	later.Store(time.Now().Add(startCap + time.Minute))
	pass(t, h)
	if q := d.Queue(); len(q) != 0 {
		t.Fatalf("queue = %+v, want it dropped", q)
	}
	want := "gave up starting review acme/r#1 after 1h0m0s (1 tries): no idle checkout"
	if !strings.Contains(l.all(), want) {
		t.Errorf("log lacks %q:\n%s", want, l.all())
	}
	waitFor(t, "give-up notice", func() bool { return strings.Contains(n.all(), want) })
}

func TestStartRemovedFromTheQueueIsForgotten(t *testing.T) {
	d := &refuseDisp{fakeDisp: &fakeDisp{owner: true}, errs: []error{errors.New("no idle checkout")}}
	h, l, _ := startHub(t, d)
	if _, err := h.Start(t.Context(), dispatch.TaskReview, "u1"); err != nil {
		t.Fatal(err)
	}
	pass(t, h)
	if err := d.Unqueue(dispatch.TaskReview, "acme/r#1"); err != nil {
		t.Fatal(err)
	}
	pass(t, h)
	if !strings.Contains(l.all(), "start review acme/r#1: removed from the queue after 1 tries") {
		t.Errorf("removal not logged:\n%s", l.all())
	}
	if len(h.starts) != 0 {
		t.Errorf("starts = %v, want none", h.starts)
	}
}

func TestStartRefusalIsLogged(t *testing.T) {
	h, l, _ := startHub(t, &fakeDisp{owner: true})
	if _, err := h.Start(t.Context(), dispatch.TaskCI, "nope"); err == nil {
		t.Fatal("want an error for an unknown item")
	}
	if !strings.Contains(l.all(), "start ci nope: refused: ") {
		t.Errorf("refusal not logged:\n%s", l.all())
	}
}

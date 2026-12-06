package hub

// Starts by hand. Start answers as soon as the hub has the request; the
// hub then does the starting. It tries at once, then every minute, each
// time choosing a checkout afresh, until the task starts or an hour has
// passed. Meanwhile the start waits at the front of your queue with why
// it hasn't started, so every app shows it, and it can be removed there.
//
// The hub logs every step: the request, each try's trace (the steps and
// how long each took), each outcome, and a give-up or removal. A start,
// a refusal for a new reason and a give-up are also notices.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
)

const (
	startCap        = time.Hour   // how long a start by hand keeps trying
	startRetryEvery = time.Minute // between tries
)

// startTry is the hub's record of one start by hand.
type startTry struct {
	tries   int
	running bool
	lastErr string
}

func startKey(task dispatch.Task, ref string) string { return string(task) + "|" + ref }

// Start takes a start by hand and returns once it is queued.
func (h *Hub) Start(ctx context.Context, task dispatch.Task, url string) (expires time.Time, err error) {
	defer func() {
		if err != nil {
			h.opts.Logf("start %s %s: refused: %v", task, url, err)
		}
	}()
	d, err := h.disp()
	if err != nil {
		return time.Time{}, err
	}
	it, err := h.find(ctx, url)
	if err != nil {
		return time.Time{}, err
	}
	if err := taskFits(task, it); err != nil {
		return time.Time{}, err
	}
	expires = h.opts.Now().Add(startCap)
	if err := d.StartByHand(task, it, expires); err != nil {
		return time.Time{}, err
	}
	h.startMu.Lock()
	if _, ok := h.starts[startKey(task, it.Ref())]; !ok {
		h.starts[startKey(task, it.Ref())] = &startTry{}
	}
	h.startMu.Unlock()
	h.opts.Logf("start %s %s: asked; trying now, then every %s until %s", task, it.Ref(), startRetryEvery, expires.Format("15:04"))
	h.publish()
	poke(h.startReq)
	return expires, nil
}

// startPass tries each start by hand that isn't being tried, drops those
// past their time, and forgets those removed from the queue.
func (h *Hub) startPass(ctx context.Context) {
	d := h.opts.Dispatcher
	if d == nil || !h.ownsDispatch() {
		return
	}
	now := h.opts.Now()
	queued := map[string]bool{}
	for _, e := range d.Queue() {
		if e.Expires.IsZero() {
			continue
		}
		k := startKey(e.Task, e.Ref)
		queued[k] = true
		h.startMu.Lock()
		st := h.starts[k]
		if st == nil { // queued before the hub restarted
			st = &startTry{lastErr: e.LastErr}
			h.starts[k] = st
		}
		if st.running {
			h.startMu.Unlock()
			continue
		}
		if now.After(e.Expires) {
			delete(h.starts, k)
			h.startMu.Unlock()
			h.giveUp(e, st)
			continue
		}
		st.running = true
		st.tries++
		try := st.tries
		h.startMu.Unlock()
		go h.tryStart(ctx, e, try)
	}
	h.startMu.Lock()
	for k, st := range h.starts {
		if !queued[k] && !st.running {
			delete(h.starts, k)
			h.opts.Logf("start %s: removed from the queue after %d tries", strings.Replace(k, "|", " ", 1), st.tries)
		}
	}
	h.startMu.Unlock()
}

// tryStart makes one try, with its own deadline, apart from any caller.
func (h *Hub) tryStart(ctx context.Context, e dispatch.QueueEntry, try int) {
	k := startKey(e.Task, e.Ref)
	ctx, trace := dispatch.WithTrace(ctx)
	h.opts.Logf("start %s %s: try %d", e.Task, e.Ref, try)
	var rec dispatch.Record
	it, err := h.named(ctx, e.Ref)
	if err == nil {
		trace.Mark("find")
		tctx, cancel := context.WithTimeout(ctx, dispatchTimeout)
		rec, err = h.opts.Dispatcher.TryQueued(tctx, e.Task, it)
		cancel()
	}
	took := trace.Took()
	h.opts.Logf("start %s %s: try %d: %s", e.Task, e.Ref, try, trace)

	h.startMu.Lock()
	st := h.starts[k]
	newReason := false
	if st != nil {
		st.running = false
		if err == nil {
			delete(h.starts, k)
		} else if st.lastErr != err.Error() {
			st.lastErr, newReason = err.Error(), true
		}
	}
	h.startMu.Unlock()

	if err == nil {
		target := rec.Workspace
		if rec.Machine != "" {
			target = rec.Machine + ":" + target
		}
		line := fmt.Sprintf("%s %s started in %s after %s (try %d)", e.Task, e.Ref, target, took, try)
		h.opts.Logf("start %s", line)
		h.emit(Event{Kind: EventNotice, Text: line})
		poke(h.agentsReq)
		h.publish()
		return
	}
	until := e.Expires.Format("15:04")
	h.opts.Logf("start %s %s: try %d didn't start after %s: %v; trying again in %s, until %s", e.Task, e.Ref, try, took, err, startRetryEvery, until)
	if newReason {
		h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("%s %s hasn't started: %v (trying every %s until %s)", e.Task, e.Ref, err, startRetryEvery, until)})
	}
	h.publish()
}

// giveUp drops a start by hand that ran out of time.
func (h *Hub) giveUp(e dispatch.QueueEntry, st *startTry) {
	if err := h.opts.Dispatcher.Unqueue(e.Task, e.Ref); err != nil {
		h.opts.Logf("start %s %s: couldn't drop it after its hour: %v", e.Task, e.Ref, err)
		return
	}
	why := st.lastErr
	if why == "" {
		why = e.LastErr
	}
	line := fmt.Sprintf("gave up starting %s %s after %s (%d tries): %s", e.Task, e.Ref, startCap, st.tries, why)
	h.opts.Logf("start %s", line)
	h.emit(Event{Kind: EventNotice, Text: line})
	h.publish()
}

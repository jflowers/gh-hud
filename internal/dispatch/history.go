package dispatch

// The checkout history: what gh-hud did to the fleet's checkouts besides
// dispatching agents (the runs are their own history, in state.json). It
// records every checkout action asked for by hand (#172), the upkeep and
// reindex sweeps that changed something or failed (a sweep that found a
// checkout up to date, or skipped a busy one, isn't news), and every
// dispatch that prepared a checkout but never launched its agent: such a
// dispatch has no run record, so this is its only trace. The Mac and
// Android apps show it beside the runs as one History list.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Checkout event kinds (CheckoutEvent.Kind).
const (
	EventAction  = "action"  // a checkout action asked for by hand
	EventUpkeep  = "upkeep"  // a sweep's upkeep (or removal of what isn't the fleet's)
	EventReindex = "reindex" // an automatic Dewey reindex
	EventLaunch  = "launch"  // a dispatch that prepared the checkout, then failed to launch
)

// checkoutHistoryName is the file the owner keeps the history in, and
// checkoutHistoryCap how many events it keeps (the newest).
const (
	checkoutHistoryName = "checkout-history.json"
	checkoutHistoryCap  = 300
)

// CheckoutEvent is one thing gh-hud did to a checkout.
type CheckoutEvent struct {
	Kind      string         `json:"kind"`
	Action    CheckoutAction `json:"action,omitempty"` // Kind "action"
	Machine   string         `json:"machine,omitempty"`
	Workspace string         `json:"workspace,omitempty"`
	Repo      string         `json:"repo,omitempty"`
	Dir       string         `json:"dir"`
	Started   time.Time      `json:"started"`
	Ended     time.Time      `json:"ended"`
	// Outcome is the one line the event ended with ("fast-forward main
	// 3 commits", "ok in 41s", "nothing to discard"); Err is why it failed.
	Outcome string   `json:"outcome,omitempty"`
	Did     []string `json:"did,omitempty"`
	Left    []string `json:"left,omitempty"`
	Err     string   `json:"error,omitempty"`
}

// CheckoutHistory returns the checkout events, newest first.
func (d *Dispatcher) CheckoutHistory() []CheckoutEvent {
	d.historyMu.Lock()
	defer d.historyMu.Unlock()
	d.loadHistoryLocked()
	out := make([]CheckoutEvent, len(d.history))
	for i, e := range d.history {
		out[len(d.history)-1-i] = e
	}
	return out
}

// recordCheckoutEvent appends e to the history. Only the dispatch owner
// writes the file (and only the owner acts on checkouts); a follower reads
// the owner's.
func (d *Dispatcher) recordCheckoutEvent(e CheckoutEvent) {
	if e.Workspace == "" {
		e.Workspace, e.Repo = checkoutNames(e.Dir)
	}
	d.historyMu.Lock()
	defer d.historyMu.Unlock()
	d.loadHistoryLocked()
	d.history = append(d.history, e)
	if n := len(d.history); n > checkoutHistoryCap {
		d.history = append([]CheckoutEvent(nil), d.history[n-checkoutHistoryCap:]...)
	}
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	data, err := json.Marshal(d.history)
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, checkoutHistoryName)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) != nil || os.Rename(tmp, path) != nil {
		return
	}
	if st, err := os.Stat(path); err == nil {
		d.historyMod = st.ModTime()
	}
}

// loadHistoryLocked (re)reads the history when the file changed since the
// last load or save. Caller holds historyMu.
func (d *Dispatcher) loadHistoryLocked() {
	path := filepath.Join(d.o().StateDir, checkoutHistoryName)
	st, err := os.Stat(path)
	if err != nil || (d.historyLoaded && st.ModTime().Equal(d.historyMod)) {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var es []CheckoutEvent
	if json.Unmarshal(data, &es) == nil {
		d.history, d.historyMod, d.historyLoaded = es, st.ModTime(), true
	}
}

// checkoutNames is a checkout's workspace and repo from its path, the way
// ghws names them: .../<owner>[@label]/<repo>.
func checkoutNames(dir string) (workspace, repo string) {
	if dir == "" {
		return "", ""
	}
	workspace = filepath.Base(filepath.Dir(dir))
	owner, _, _ := strings.Cut(workspace, "@")
	return workspace, owner + "/" + filepath.Base(dir)
}

// slotByHand says whether a checkout action asked for by hand holds the
// machine's slot on dir: its own event records the outcome, so the
// upkeep or reindex it runs isn't a sweep's.
func (d *Dispatcher) slotByHand(machine, dir string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	w, ok := d.slotWork[machine]
	return ok && w.Dir == dir && w.Action != ""
}

// slotStarted is when the work holding the machine's slot on dir started;
// the zero time when nothing holds it there.
func (d *Dispatcher) slotStarted(machine, dir string) time.Time {
	d.mu.Lock()
	defer d.mu.Unlock()
	if w, ok := d.slotWork[machine]; ok && w.Dir == dir {
		return w.Started
	}
	return time.Time{}
}

// noteUpkeep records a sweep's upkeep in the history when it changed
// something or failed. Report mode only says what it would do, every
// sweep, so only its failures are news.
func (d *Dispatcher) noteUpkeep(machine, dir string, u UpkeepResult) {
	if d.slotByHand(machine, dir) || u.Skipped != "" {
		return
	}
	if u.Err == "" && (u.Report || len(u.Did) == 0) {
		return
	}
	started := d.slotStarted(machine, dir)
	if started.IsZero() {
		started = u.At
	}
	d.recordCheckoutEvent(CheckoutEvent{
		Kind: EventUpkeep, Machine: machine, Dir: dir,
		Started: started, Ended: u.At,
		Outcome: u.String(), Did: u.Did, Left: u.Left, Err: u.Err,
	})
}

// noteReindex records an automatic reindex that ran (ok or failed) in the
// history.
func (d *Dispatcher) noteReindex(machine, dir string, r ReindexResult) {
	if d.slotByHand(machine, dir) || r.Skipped != "" {
		return
	}
	end := r.At
	if end.IsZero() {
		end = time.Now()
	}
	var did []string
	if len(r.Reasons) > 0 {
		did = []string{"reindex: " + strings.Join(r.Reasons, ", ")}
	}
	d.recordCheckoutEvent(CheckoutEvent{
		Kind: EventReindex, Machine: machine, Dir: dir,
		Started: end.Add(-r.Duration), Ended: end,
		Outcome: r.String(), Did: did, Err: r.Err,
	})
}

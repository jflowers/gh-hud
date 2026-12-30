package dispatch

// Your queue and the plan.
//
// The queue is the work you lined up yourself: a task on a PR or issue,
// in the order you want it. It goes ahead of everything auto-dispatch
// would pick, and a queued PR gets nothing else automatically until its
// entry has started. A queued task starts as if you had pressed `a` when a
// slot frees, so it runs even where the auto pipeline would wait or stop.
// The safety limits still apply: one agent per PR, and the machines' slots.
//
// The plan is everything the next auto pass will do, in order: your queue,
// then the auto steps due, then what waits and what stopped. AutoDispatch
// walks the plan, and the Plan view (p) draws the same plan, so what you
// see is what runs.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
)

const queueName = "queue.json"

// QueueEntry is one task you queued.
type QueueEntry struct {
	Ref     string
	Task    Task
	Title   string
	Added   time.Time
	LastErr string `json:",omitempty"` // why it didn't start on the last try
	// Expires is set on a start you asked for (StartByHand): the hub
	// keeps trying it until then, and then drops it. Auto passes leave
	// such an entry to the hub. Zero on an entry you queued, which waits
	// for as long as it takes.
	Expires time.Time `json:",omitzero"`
}

// key identifies an entry: one per task per PR.
func (e QueueEntry) key() string { return string(e.Task) + "|" + e.Ref }

// Queue returns your queued tasks, first to start first.
func (d *Dispatcher) Queue() []QueueEntry {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.refreshFollowerLocked()
	return slices.Clone(d.queue)
}

// Enqueue adds a task on an item to the end of your queue.
func (d *Dispatcher) Enqueue(task Task, it model.Item) error {
	if err := d.canQueue(task, it, MenuTasks(it)); err != nil {
		return err
	}
	e := QueueEntry{Ref: it.Ref(), Task: task, Title: it.Title, Added: time.Now()}
	d.mu.Lock()
	defer d.mu.Unlock()
	if slices.ContainsFunc(d.queue, func(q QueueEntry) bool { return q.key() == e.key() }) {
		return fmt.Errorf("%s %s is already queued", task, e.Ref)
	}
	d.queue = append(d.queue, e)
	d.saveQueueLocked()
	return nil
}

// canQueue refuses task on it unless it is one of tasks and has a command.
func (d *Dispatcher) canQueue(task Task, it model.Item, tasks []Task) error {
	if !d.owns() {
		return d.followerErr()
	}
	if it.Ref() == "" {
		return errors.New("item has no PR/issue number")
	}
	if !slices.Contains(tasks, TaskBase(task)) {
		return fmt.Errorf("%s doesn't apply to %s", task, it.Ref())
	}
	if taskAgent(task) != "" {
		_, err := d.leanFor(task, it)
		return err
	}
	if _, _, ok := taskConfig(d.o().Tasks, task, it); !ok {
		return fmt.Errorf("no command configured for task %q", task)
	}
	return nil
}

// StartByHand puts a start you asked for at the front of your queue, to
// be tried until expires (the hub tries it at once, then again until it
// starts or expires). A task already queued moves to the front and takes
// the expiry. Any task that fits the item's kind can start, whatever its
// state calls for (Explain says what that is): you picked it and know
// what it needs.
func (d *Dispatcher) StartByHand(task Task, it model.Item, expires time.Time) error {
	if err := d.canQueue(task, it, KindTasks(it.Kind)); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	e := QueueEntry{Ref: it.Ref(), Task: task, Title: it.Title, Added: time.Now()}
	if i := d.queueIndexLocked(task, e.Ref); i >= 0 {
		e = d.queue[i]
		d.queue = slices.Delete(d.queue, i, i+1)
	}
	e.Expires = expires
	d.queue = slices.Insert(d.queue, 0, e)
	d.saveQueueLocked()
	return nil
}

// TryQueued makes one try at starting a queued task, as if by hand. A
// start drops the entry; a refusal stays queued with its reason.
func (d *Dispatcher) TryQueued(ctx context.Context, task Task, it model.Item) (Record, error) {
	e := QueueEntry{Ref: it.Ref(), Task: task}
	rec, err := d.Dispatch(ctx, task, it, false)
	if err != nil {
		d.queueRefused(e, err)
		return rec, err
	}
	d.queueStarted(e)
	return rec, nil
}

// QueueChoices are the tasks you can queue on an item: the agent menu's
// tasks that have a command, whether or not a checkout is free now.
func (d *Dispatcher) QueueChoices(it model.Item) []Task {
	var out []Task
	for _, t := range d.withLean(it, MenuTasks(it)) {
		if _, ok := d.commandFor(t, it); ok {
			out = append(out, t)
		}
	}
	return out
}

// queuedRef reports whether any task on ref is in your queue.
func (d *Dispatcher) queuedRef(ref string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.ContainsFunc(d.queue, func(q QueueEntry) bool { return q.Ref == ref })
}

// Unqueue removes a task from your queue. An entry that was logged
// missing says so in the log once, as it leaves (FR-004) — this is also
// the hand-start expiry route: Hub.giveUp drops a start whose hour ran
// out through it (internal/hub/start.go). The locked mutation lives in
// takeQueued, which defers its unlock, and the line it returns is logged
// after it returns, outside the lock (FR-006).
func (d *Dispatcher) Unqueue(task Task, ref string) error {
	if !d.owns() {
		return d.followerErr()
	}
	line, ok := d.takeQueued(task, ref, "unqueued")
	if !ok {
		return fmt.Errorf("%s %s isn't queued", task, ref)
	}
	if line != "" {
		d.logger()("%s", line)
	}
	return nil
}

// MoveQueued moves a queued task by delta places (negative is earlier),
// stopping at either end. It returns the entry's new index.
func (d *Dispatcher) MoveQueued(task Task, ref string, delta int) (int, error) {
	if !d.owns() {
		return 0, d.followerErr()
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.queueIndexLocked(task, ref)
	if i < 0 {
		return 0, fmt.Errorf("%s %s isn't queued", task, ref)
	}
	j := min(max(i+delta, 0), len(d.queue)-1)
	if i != j {
		e := d.queue[i]
		d.queue = slices.Delete(d.queue, i, i+1)
		d.queue = slices.Insert(d.queue, j, e)
		d.saveQueueLocked()
	}
	return j, nil
}

func (d *Dispatcher) queueIndexLocked(task Task, ref string) int {
	return slices.IndexFunc(d.queue, func(q QueueEntry) bool { return q.Task == task && q.Ref == ref })
}

// queueLeftLineLocked is the once-per-edge removal log line for a queued
// entry that left the queue (FR-004): "queued <task> <ref> left the
// queue: <how>", with how naming what the removal site did — "started"
// (queueStarted, the auto pass's startQueued or a hand try's TryQueued)
// or "unqueued" (Unqueue, an owner's request or a hand start's expiry;
// that site cannot tell the two apart, so it says only what it knows).
// It returns "" once the entry's QueueEntry.key() (task|ref) has left
// queueMissingLogged, so an entry that was never missing — or whose
// return the pass already logged — leaves nothing to say, and a second
// removal path racing the first sees the key gone and stays quiet. Task
// and ref reach the line through model.LogSafeText (FR-001). Caller
// holds mu: the check and delete happen inside the removal's own
// critical section, and the caller logs the line only after releasing
// it (FR-006).
func (d *Dispatcher) queueLeftLineLocked(task Task, ref, how string) string {
	e := QueueEntry{Ref: ref, Task: task}
	if !d.queueMissingLogged[e.key()] {
		return ""
	}
	delete(d.queueMissingLogged, e.key())
	return fmt.Sprintf("queued %s %s left the queue: %s",
		model.LogSafeText(string(e.Task)), model.LogSafeText(e.Ref), how)
}

// takeQueued removes one task|ref entry from the queue and returns the
// removal log line for it (FR-004), "" when no such entry is queued —
// the caller decides what a missing entry means. how names what the
// removal site did, the word queueLeftLineLocked puts in the line. The
// helper owns mu for the whole mutation and defers its unlock, so a
// panic inside the critical section (a save that goes wrong) releases
// the mutex on the way out instead of leaving it held and stalling all
// dispatch; the line it returns is logged by the caller after the lock
// is gone, so the mutex never spans a logger call (FR-006).
func (d *Dispatcher) takeQueued(task Task, ref, how string) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.queueIndexLocked(task, ref)
	if i < 0 {
		return "", false
	}
	d.queue = slices.Delete(d.queue, i, i+1)
	line := d.queueLeftLineLocked(task, ref, how)
	d.saveQueueLocked()
	return line, true
}

// queueStarted drops an entry once its task has started. An entry that
// was logged missing says so in the log once, as it leaves (FR-004).
func (d *Dispatcher) queueStarted(e QueueEntry) {
	line, _ := d.takeQueued(e.Task, e.Ref, "started")
	if line != "" {
		d.logger()("%s", line)
	}
}

// queueRefused records why an entry didn't start. It reports whether the
// reason is new, so a refusal is announced once, not every pass.
func (d *Dispatcher) queueRefused(e QueueEntry, err error) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	i := d.queueIndexLocked(e.Task, e.Ref)
	if i < 0 || d.queue[i].LastErr == err.Error() {
		return false
	}
	d.queue[i].LastErr = err.Error()
	d.saveQueueLocked()
	return true
}

func (d *Dispatcher) loadQueueLocked() {
	path := filepath.Join(d.o().StateDir, queueName)
	if st, err := os.Stat(path); err == nil {
		d.queueMod = st.ModTime()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var q []QueueEntry
	if json.Unmarshal(data, &q) == nil {
		d.queue = q
	}
}

func (d *Dispatcher) saveQueueLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	data, err := json.Marshal(d.queue)
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, queueName)
	if !writeAtomic(path, data) {
		return
	}
	if st, err := os.Stat(path); err == nil {
		d.queueMod = st.ModTime()
	}
}

// ---------------------------------------------------------------------------
// the plan

// PlanRow is one line of the plan.
type PlanRow struct {
	Item   model.Item
	Task   Task
	Stage  Stage
	Queued int    // position in your queue (1 first); 0 for auto rows
	Note   string // for a queued row: why it isn't starting yet
	// Expires is a queued start-by-hand's deadline (QueueEntry.Expires).
	Expires time.Time
	// Missing is set on a queued row whose PR wasn't in the latest refresh
	// (merged, closed, or a section failed to load).
	Missing bool
	// Epic is the epic (owner/repo#N) a piece's row comes from; such a
	// row's Item is the piece's issue (epic_run.go).
	Epic string
	// Rule is the by_label rule (its label) that picks the row's command,
	// e.g. "dewey-distill"; "" for the task's own command.
	Rule string
	// Pipeline is the pipeline a piece's row runs under, and
	// PipelineReason why it was chosen — "label:<label> → <pipeline>",
	// "org:<org> → <pipeline>" or "default" — which the plan tab renders
	// as "pipeline (reason)". Both are empty for a row that runs no
	// epic pipeline, and for a choice that failed: its stage and the
	// runner-unavailable alert say why instead, and no fallback ran.
	Pipeline, PipelineReason string
	// labelsUnknown: an epic piece's row whose labels neither the refresh
	// nor the epic's status check has read (startEpicPiece won't place it
	// on a fleet that places by label).
	labelsUnknown bool
}

// Starts reports whether the next pass tries to start this row.
func (r PlanRow) Starts() bool {
	if r.Queued > 0 {
		return !r.Missing && r.Stage.Kind != StageRunning
	}
	return r.Stage.Kind == StageNext
}

// Plan is what auto-dispatch does next, in order: your queue, then the
// auto steps due (merge-train order), then waiting, stopped and running
// rows, and PRs set to merge. runs are as Runs returns them. No I/O.
func (d *Dispatcher) Plan(items []model.Item, runs []Run) []PlanRow {
	byRef := map[string]model.Item{}
	for _, it := range items {
		if ref := it.Ref(); ref != "" {
			if _, dup := byRef[ref]; !dup {
				byRef[ref] = it
			}
		}
	}
	queued := map[string]bool{}
	var rows []PlanRow
	for i, e := range d.Queue() {
		queued[e.Ref] = true
		it, ok := byRef[e.Ref]
		row := PlanRow{Task: e.Task, Queued: i + 1, Expires: e.Expires}
		if !ok {
			row.Item = model.Item{Title: e.Title}
			row.Missing = true
			row.Note = "not in the latest refresh"
		} else {
			row.Item = it
			row.Stage = d.Stage(it, runs)
			switch {
			case row.Stage.Kind == StageRunning:
				row.Note = "waits: " + string(row.Stage.Task) + " agent on it"
			case d.reserved(e.Ref):
				row.Note = "starting"
			case d.labelWhy(it) != "":
				row.Note = d.labelWhy(it)
			case e.LastErr != "":
				row.Note = e.LastErr
			case !e.Expires.IsZero():
				row.Note = "starting"
			default:
				row.Note = "next free slot"
			}
			if !e.Expires.IsZero() && row.Note != "starting" {
				row.Note += " · trying until " + e.Expires.Local().Format("15:04")
			}
		}
		if row.Missing {
			row.Item.Repo, row.Item.Num = splitRef(e.Ref)
		}
		rows = append(rows, row)
	}
	order := map[StageKind]int{StageNext: 0, StageRunning: 1, StageWait: 2, StageNeedsYou: 3, StageMerge: 4}
	var auto []PlanRow
	seen := map[string]bool{}
	var prio map[string]bool
	if tp := d.trainSnapshot(); tp != nil {
		prio = tp.prio
	}
	// One resolved pass of the approved epics serves the auto rows'
	// pipeline notes and the epic rows: resolving per PR row would
	// deep-clone the whole epic state once per row.
	es := d.approvedEpics()
	for _, it := range trainOrderPrio(items, prio) {
		ref := it.Ref()
		if ref == "" || queued[ref] || seen[ref] {
			continue
		}
		st := d.Stage(it, runs) // with any auto-dispatch pause
		if _, shown := order[st.Kind]; !shown {
			continue // an epic piece hidden here still gets its epic row
		}
		seen[ref] = true
		row := PlanRow{Item: it, Task: st.Task, Stage: st}
		d.notePiecePipeline(&row, it, es) // a piece's PR runs under its epic's pipeline
		auto = append(auto, row)
	}
	auto = append(auto, d.epicRows(es, runs, queued, seen, byRef)...)
	auto = append(auto, d.liveRows(runs, queued, auto)...)
	slices.SortStableFunc(auto, func(a, b PlanRow) int { return order[a.Stage.Kind] - order[b.Stage.Kind] })
	rows = append(rows, auto...)
	for i := range rows {
		if rows[i].Task != "" {
			_, rows[i].Rule, _ = taskConfig(d.o().Tasks, rows[i].Task, rows[i].Item)
		}
	}
	return rows
}

// Shown is the plan as the Plan views draw it: rows leaves out a labelled
// issue that waits for its next trigger when its by_label rule sets
// hide_waiting. The auto pass walks Plan itself, so hiding changes nothing
// it does.
func (d *Dispatcher) Shown(rows []PlanRow) []PlanRow {
	hide := map[string]bool{}
	for _, tc := range d.o().Tasks {
		for _, r := range tc.ByLabel {
			if r.HideWaiting {
				hide[strings.ToLower(r.Label)] = true
			}
		}
	}
	if len(hide) == 0 {
		return rows
	}
	out := make([]PlanRow, 0, len(rows))
	for _, r := range rows {
		if r.Queued == 0 && r.Stage.AwaitsTrigger() && hide[strings.ToLower(r.Rule)] {
			continue
		}
		out = append(out, r)
	}
	return out
}

// liveRows are the runs still going that no other row shows: on an item
// outside the latest refresh that no readable epic plan covers (a piece of
// an epic whose plan the hub can't read, a run started by hand). Without
// them the plan's Running misses agents the Agents pane shows. One row per
// ref; a piece of an epic the hub has a plan for, stale or not, says so.
func (d *Dispatcher) liveRows(runs []Run, queued map[string]bool, shown []PlanRow) []PlanRow {
	now := time.Now()
	have := map[string]bool{}
	for _, r := range shown {
		have[r.Item.Ref()] = true
	}
	var rows []PlanRow
	for _, r := range runs {
		pending := r.Status == RunUnknown && r.FinishedAt == nil && now.Sub(r.StartedAt) < headlessMaxAge
		live := r.Status == RunRunning || r.Status == RunBlocked || pending
		if !live || r.Ref == "" || queued[r.Ref] || have[r.Ref] {
			continue
		}
		have[r.Ref] = true
		repo, num := r.Repo, r.Num
		if repo == "" || num == 0 {
			repo, num = splitRef(r.Ref)
		}
		row := PlanRow{Task: r.Task, Stage: Stage{Kind: StageRunning, Task: r.Task}}
		if n, epicRef, ok := d.pieceOf(r.Ref); ok {
			row.Item, row.Epic, row.Note = epicItem(n), epicRef, "epic "+epicRef
		} else if r.Task == TaskIssue {
			row.Item = model.Item{Kind: model.KindIssue, Repo: repo, Num: num,
				URL: fmt.Sprintf("https://github.com/%s/issues/%d", repo, num)}
		} else {
			row.Item = model.Item{Kind: model.KindPR, Repo: repo, Num: num,
				URL: fmt.Sprintf("https://github.com/%s/pull/%d", repo, num)}
		}
		rows = append(rows, row)
	}
	return rows
}

// pieceOf finds the epic plan, approved or not, that has ref as a piece.
func (d *Dispatcher) pieceOf(ref string) (epic.Node, string, bool) {
	for _, e := range d.Epics() {
		if e.Plan == nil {
			continue
		}
		for _, n := range e.Plan.Nodes {
			if n.Ref == ref {
				return n, e.Ref, true
			}
		}
	}
	return epic.Node{}, "", false
}

// splitRef parses "owner/repo#N".
func splitRef(ref string) (string, int) {
	var num int
	for i := len(ref) - 1; i >= 0; i-- {
		if ref[i] == '#' {
			_, _ = fmt.Sscanf(ref[i+1:], "%d", &num) // num stays 0 when not a number
			return ref[:i], num
		}
	}
	return ref, 0
}

// startQueued starts one queued row as if by hand. It returns a message
// ("" for a refusal already announced) and whether the task started; a
// refusal stays queued with its reason.
func (d *Dispatcher) startQueued(ctx context.Context, row PlanRow) (string, bool) {
	e := QueueEntry{Ref: row.Item.Ref(), Task: row.Task}
	rec, err := d.Dispatch(ctx, row.Task, row.Item, false)
	if err != nil {
		if d.queueRefused(e, err) {
			return fmt.Sprintf("queued %s %s didn't start: %v", row.Task, e.Ref, err), false
		}
		return "", false
	}
	d.queueStarted(e)
	return fmt.Sprintf("queued %s %s → %s", row.Task, e.Ref, recordTarget(rec)), true
}

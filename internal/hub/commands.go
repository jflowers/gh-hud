package hub

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/slacknotify"
)

// Command errors a client can test for.
var (
	ErrNoDispatch = errors.New("dispatch unavailable")
	ErrNoFleet    = errors.New("fleet is off")
	ErrNoToolkit  = errors.New("toolkit is off")
	ErrNoRestart  = errors.New("this hub can't restart itself: it isn't gh-hud serve")
)

// Deadlines for the slower commands (as the TUI used them).
const (
	dispatchTimeout  = 2 * time.Minute
	reinspectTimeout = time.Minute
)

// disp returns the hub's dispatcher, or ErrNoDispatch when the wiring
// never set one — the check every command act starts with. The window
// and brake handlers inline it (reading h.opts.Dispatcher themselves,
// below) rather than calling through: a handler body that only made
// method calls would read none of the hub's own state, and the wiring
// read is the edge that keeps the hub's command surface one cohesive
// whole (the vibe-check LCOM4 gate measures exactly that).
func (h *Hub) disp() (Dispatcher, error) {
	if h.opts.Dispatcher == nil {
		return nil, ErrNoDispatch
	}
	return h.opts.Dispatcher, nil
}

// item finds an item of the latest refresh by URL. A PR or issue that is
// only there as a notification counts as missing when GitHub can be asked
// (see named).
func (h *Hub) item(url string) (model.Item, error) {
	s := h.Snapshot()
	if s.Res != nil {
		for _, it := range s.Res.Items {
			if it.URL == url && (!it.NoteOnly() || h.opts.Lookup == nil) {
				return it, nil
			}
		}
	}
	return model.Item{}, fmt.Errorf("%s isn't in the latest refresh", url)
}

// lookupTimeout bounds reading one item from GitHub.
const lookupTimeout = 30 * time.Second

// named finds the issue or PR a URL or owner/repo#N names: in the latest
// refresh, else on GitHub. A row that is only a notification has no head,
// checks or reviews (a run started from it would record an empty start,
// and the first full refresh would make it look moot), so it is read from
// GitHub too, keeping the notification's reasons.
func (h *Hub) named(ctx context.Context, ref string) (model.Item, error) {
	repo, num, err := model.ParseItemRef(ref)
	if err != nil {
		return model.Item{}, err
	}
	want := fmt.Sprintf("%s#%d", repo, num)
	var note *model.Item
	if s := h.Snapshot(); s.Res != nil {
		for _, it := range s.Res.Items {
			if (it.Kind == model.KindPR || it.Kind == model.KindIssue) && strings.EqualFold(it.Ref(), want) {
				if it.NoteOnly() && h.opts.Lookup != nil {
					note = &it
					break
				}
				return it, nil
			}
		}
	}
	if h.opts.Lookup == nil {
		return model.Item{}, fmt.Errorf("%s isn't in the latest refresh", want)
	}
	ctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	defer cancel()
	it, err := h.opts.Lookup(ctx, want)
	if err != nil {
		return model.Item{}, err
	}
	if note != nil {
		it.Cats |= model.CatNT
		for _, r := range note.Reasons {
			if !slices.Contains(it.Reasons, r) {
				it.Reasons = append(it.Reasons, r)
			}
		}
	}
	return it, nil
}

// find finds an item by URL in the latest refresh, else names it on
// GitHub: an epic piece or a queued item needn't be assigned to you or
// mention you to be in the plan.
func (h *Hub) find(ctx context.Context, url string) (model.Item, error) {
	if it, err := h.item(url); err == nil {
		return it, nil
	}
	return h.named(ctx, url)
}

// ItemChoices lists every task that fits an issue or PR you name, and
// where each would run.
func (h *Hub) ItemChoices(ctx context.Context, ref string) (model.Item, []dispatch.MenuChoice, string, error) {
	d, err := h.disp()
	if err != nil {
		return model.Item{}, nil, "", err
	}
	it, err := h.named(ctx, ref)
	if err != nil {
		return model.Item{}, nil, "", err
	}
	cs, why := d.ItemChoicesWhy(it)
	return it, cs, why, nil
}

// CommentChoices lists the comment commands that apply to an issue or PR
// you name.
func (h *Hub) CommentChoices(ctx context.Context, ref string) (model.Item, []dispatch.CommentChoice, error) {
	d, err := h.disp()
	if err != nil {
		return model.Item{}, nil, err
	}
	it, err := h.named(ctx, ref)
	if err != nil {
		return model.Item{}, nil, err
	}
	return it, d.CommentChoices(it), nil
}

// PostComment posts a comment command on an item, as you. A {head} in it
// is the head the refresh last saw: the one you looked at, not one pushed
// since, which /ok-to-test then refuses.
func (h *Hub) PostComment(ctx context.Context, name, url string) (ev dispatch.CommentEvent, err error) {
	d, err := h.disp()
	if err != nil {
		return dispatch.CommentEvent{}, err
	}
	it, err := h.find(ctx, url)
	if err != nil {
		return dispatch.CommentEvent{}, err
	}
	h.opts.Logf("comment %s %s: asked", name, it.Ref())
	ev, err = d.PostComment(context.WithoutCancel(ctx), name, it)
	switch {
	case err != nil && ev.Ref == "":
		h.opts.Logf("comment %s %s: refused: %v", name, it.Ref(), err)
		return ev, err
	case err != nil:
		h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("comment %s on %s failed: %v", name, it.Ref(), err)})
	default:
		h.opts.Logf("comment %s %s: posted %q: %s", name, it.Ref(), ev.Text, ev.URL)
		h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("posted %s on %s", ev.Text, it.Ref())})
	}
	poke(h.agentsReq) // the snapshot's History reads it with the agents
	return ev, err
}

// ExplainItem explains an issue or PR you name, task by task. The review
// queue's rules use the login, bot filter and window the refresh uses.
func (h *Hub) ExplainItem(ctx context.Context, ref string) (model.Item, dispatch.Explanation, error) {
	d, err := h.disp()
	if err != nil {
		return model.Item{}, dispatch.Explanation{}, err
	}
	it, err := h.named(ctx, ref)
	if err != nil {
		return model.Item{}, dispatch.Explanation{}, err
	}
	s := h.Snapshot()
	me := ""
	if s.Res != nil {
		me = s.Res.User
	}
	cfg := h.Config()
	rq := it.ReviewQueueRules(me, time.Duration(cfg.QueueWindowHours)*time.Hour, model.NewBotFilter(cfg.KnownBots), h.opts.Now())
	return it, d.Explain(it, s.Runs, rq), nil
}

func (h *Hub) run(id string) (dispatch.Run, error) {
	for _, r := range h.Snapshot().Runs {
		if r.ID == id {
			return r, nil
		}
	}
	return dispatch.Run{}, fmt.Errorf("no run %s", id)
}

// MenuChoices lists the item's dispatchable tasks and where each would
// run, or why none can start.
func (h *Hub) MenuChoices(ctx context.Context, url string) ([]dispatch.MenuChoice, string, error) {
	d, err := h.disp()
	if err != nil {
		return nil, "", err
	}
	it, err := h.find(ctx, url)
	if err != nil {
		return nil, "", err
	}
	cs, why := d.MenuChoicesWhy(it)
	return cs, why, nil
}

// Dispatch starts an agent task on an item now, then refreshes agents.
func (h *Hub) Dispatch(ctx context.Context, task dispatch.Task, url string) (rec dispatch.Record, err error) {
	d, err := h.disp()
	if err != nil {
		return dispatch.Record{}, err
	}
	// The start goes on if the caller stops waiting: stopping partway
	// can leave a checkout half prepared.
	caller := ctx
	ctx, trace := dispatch.WithTrace(context.WithoutCancel(ctx))
	h.opts.Logf("dispatch %s %s: asked", task, url)
	defer func() { h.logDispatch(caller, task, url, trace, rec, err) }()
	// An item you named with ItemChoices may not be in the refresh.
	it, err := h.find(ctx, url)
	if err != nil {
		return dispatch.Record{}, err
	}
	if err := taskFits(task, it); err != nil {
		return dispatch.Record{}, err
	}
	trace.Mark("find")
	ctx, cancel := context.WithTimeout(ctx, dispatchTimeout)
	defer cancel()
	rec, err = d.Dispatch(ctx, task, it, false)
	poke(h.agentsReq)
	return rec, err
}

// taskFits refuses a task that doesn't run on the item's kind.
func taskFits(task dispatch.Task, it model.Item) error {
	if slices.Contains(dispatch.KindTasks(it.Kind), dispatch.TaskBase(task)) {
		return nil
	}
	what := "an issue"
	if it.Kind == model.KindPR {
		what = "a pull request"
	}
	return fmt.Errorf("%s doesn't run on %s, %s", task, it.Ref(), what)
}

// logDispatch logs how a Dispatch (the answer-when-started call older apps
// make) ended and where its time went. When the caller stopped waiting
// first (the phone's deadline, a dropped connection), nobody saw the
// outcome, so it is also a notice.
func (h *Hub) logDispatch(caller context.Context, task dispatch.Task, url string, trace *dispatch.Trace, rec dispatch.Record, err error) {
	took := trace.Took()
	h.opts.Logf("dispatch %s %s: %s", task, url, trace)
	target := rec.Workspace
	if rec.Machine != "" {
		target = rec.Machine + ":" + target
	}
	line := fmt.Sprintf("%s %s started in %s after %s", task, url, target, took)
	if err != nil {
		line = fmt.Sprintf("%s %s didn't start after %s: %v", task, url, took, err)
	}
	if caller.Err() == nil {
		h.opts.Logf("dispatch %s", line)
		return
	}
	h.emit(Event{Kind: EventNotice, Text: line + " (the caller had stopped waiting: " + caller.Err().Error() + ")"})
}

// PruneBranches sweeps the dispatch checkouts for branches whose PR is
// done; apply deletes them.
func (h *Hub) PruneBranches(ctx context.Context, apply bool) (dispatch.BranchSweep, error) {
	d, err := h.disp()
	if err != nil {
		return dispatch.BranchSweep{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, pruneTimeout)
	defer cancel()
	return d.PruneBranches(ctx, apply)
}

// CheckoutAction starts action a on a fleet checkout of the last
// Workspaces read. The outcome is a notice (an alert when it failed) and
// a Workspaces read, so the row shows it.
func (h *Hub) CheckoutAction(_ context.Context, machine, dir string, a dispatch.CheckoutAction) (string, error) {
	d, err := h.disp()
	if err != nil {
		return "", err
	}
	known := false
	for _, w := range h.Snapshot().Workspaces {
		if w.Machine == machine && w.Dir == dir {
			if w.Unmanaged {
				return "", fmt.Errorf("%s isn't a fleet checkout", dir)
			}
			known = true
			break
		}
	}
	if !known {
		return "", fmt.Errorf("%s isn't in the last Workspaces read", dir)
	}
	started, err := d.StartCheckoutAction(machine, dir, a, func(line string, err error) {
		if err != nil {
			line = "checkout " + string(a) + " failed: " + line
		}
		h.emit(Event{Kind: EventNotice, Text: line})
		_ = h.RefreshWorkspaces(context.Background())
	})
	if err != nil {
		return "", err
	}
	_ = h.RefreshWorkspaces(context.Background())
	return started, nil
}

// Reinspect re-runs a finished run's after-run inspection.
func (h *Hub) Reinspect(ctx context.Context, runID string) (dispatch.Run, error) {
	d, err := h.disp()
	if err != nil {
		return dispatch.Run{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, reinspectTimeout)
	defer cancel()
	run, err := d.Reinspect(ctx, runID)
	poke(h.agentsReq)
	return run, err
}

// CancelRun stops a live run; it finishes as cancelled in the background.
func (h *Hub) CancelRun(ctx context.Context, runID string) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, reinspectTimeout)
	defer cancel()
	if err := d.CancelRun(ctx, runID); err != nil {
		return err
	}
	poke(h.agentsReq)
	h.publish()
	return nil
}

// SkipAuto skips (or with undo resumes) a due auto step on an item.
func (h *Hub) SkipAuto(ctx context.Context, task dispatch.Task, url string, undo bool) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	it, err := h.find(ctx, url)
	if err != nil {
		return err
	}
	if err := d.SkipAuto(task, it, undo); err != nil {
		return err
	}
	h.publish()
	return nil
}

// QueueChoices lists the tasks that can be queued on an item.
func (h *Hub) QueueChoices(ctx context.Context, url string) ([]dispatch.Task, error) {
	d, err := h.disp()
	if err != nil {
		return nil, err
	}
	it, err := h.find(ctx, url)
	if err != nil {
		return nil, err
	}
	return d.QueueChoices(it), nil
}

// Enqueue adds a task on an item to the end of your queue and returns its
// position.
func (h *Hub) Enqueue(ctx context.Context, task dispatch.Task, url string) (int, error) {
	d, err := h.disp()
	if err != nil {
		return 0, err
	}
	it, err := h.find(ctx, url)
	if err != nil {
		return 0, err
	}
	if err := d.Enqueue(task, it); err != nil {
		return 0, err
	}
	h.publish()
	return len(h.Snapshot().Queue), nil
}

// ApproveProposal applies a supervisor proposal as a decision.
func (h *Hub) ApproveProposal(_ context.Context, id string) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	if err := d.Approve(id); err != nil {
		return err
	}
	h.publish()
	return nil
}

// RejectProposal drops a supervisor proposal.
func (h *Hub) RejectProposal(_ context.Context, id string) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	if err := d.Reject(id); err != nil {
		return err
	}
	h.publish()
	return nil
}

// ExecuteCaseAction runs one action of a case's live escalation decision
// (#322). The dispatcher owns every guard; the hub routes the call and
// attributes the attempt — one line at the ask, the refusal and the
// outcome, each naming the caller it ran as (FR-018): the verdict the
// trust boundary vouched rides the context in from the handler's gate
// (Caller), and a call from inside the hub's own process — the embedded
// TUI, a test — is named for what it is (CallerLocal). The ask's line
// carries the sanitized echo of the case id (dispatch.AuditEcho): the id
// hasn't passed its bounds yet, and raw bytes from an unvalidated
// payload never reach a log (FR-006). The durable audit log is T056's;
// these lines are its precursor.
func (h *Hub) ExecuteCaseAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error) {
	d, err := h.disp()
	if err != nil {
		return nil, err
	}
	// who is the attribution every attempt's lines carry.
	who := Caller(ctx)
	if who == "" {
		who = CallerLocal
	}
	h.opts.Logf("case action %s[%d] (%s): asked", dispatch.AuditEcho(caseID), actionIndex, who)
	res, err := d.ExecuteCaseAction(ctx, caseID, actionIndex)
	if err != nil {
		h.opts.Logf("case action %s[%d] (%s): refused: %v", dispatch.AuditEcho(caseID), actionIndex, who, err)
		return nil, err
	}
	h.opts.Logf("case action %s[%d] (%s): %s: %s", res.CaseID, res.ActionIndex, who, res.Status, res.Result)
	return res, nil
}

// CancelPendingAction stops a case action's open undo window (#322) before
// its side effect commits. The dispatcher owns the window's answer
// (FR-010): what stopped, or — no window open, the window gone while the
// call was in flight, the action past waiting — why nothing did, answered
// inside the result, whose cancelled status this call alone returns
// (FR-014). The hub routes the call and attributes the attempt exactly as
// ExecuteCaseAction does (FR-018): one line at the ask, the refusal and
// the outcome, each naming the caller — the verdict the trust boundary
// vouched riding the context in from the handler's gate (Caller), a call
// from inside the hub's own process named for what it is (CallerLocal).
// The ask's line carries the sanitized echo of the case id
// (dispatch.AuditEcho): the id hasn't passed its bounds yet, and raw bytes
// from an unvalidated payload never reach a log (FR-006). The durable
// audit log is T056's; these lines are its precursor.
func (h *Hub) CancelPendingAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error) {
	d, err := h.disp()
	if err != nil {
		return nil, err
	}
	// who is the attribution every attempt's lines carry.
	who := Caller(ctx)
	if who == "" {
		who = CallerLocal
	}
	h.opts.Logf("case action cancel %s[%d] (%s): asked", dispatch.AuditEcho(caseID), actionIndex, who)
	res, err := d.CancelPendingAction(caseID, actionIndex)
	if err != nil {
		h.opts.Logf("case action cancel %s[%d] (%s): refused: %v", dispatch.AuditEcho(caseID), actionIndex, who, err)
		return nil, err
	}
	h.opts.Logf("case action cancel %s[%d] (%s): %s: %s", res.CaseID, res.ActionIndex, who, res.Status, res.Result)
	return res, nil
}

// ListDecisions reads the durable decision log (#1032): every settled
// case's record, newest first inside the filter's window — the history
// that survives the case closing or its facts changing (FR-001). The
// dispatcher owns the log; reading asks for no ownership, so a hub
// that follows dispatch serves the owner's log as-is (FR-013). A hub
// with no dispatcher says ErrNoDispatch, and nothing changes, so
// nothing is published.
func (h *Hub) ListDecisions(_ context.Context, f dispatch.Filter) (dispatch.DecisionLogPage, error) {
	d, err := h.disp()
	if err != nil {
		return dispatch.DecisionLogPage{}, err
	}
	return d.ListDecisions(f)
}

// EnrollEpic adds an epic and starts reading it; it returns the epic's ref.
func (h *Hub) EnrollEpic(_ context.Context, target string) (string, error) {
	d, err := h.disp()
	if err != nil {
		return "", err
	}
	ref, err := d.EnrollEpic(target)
	if err != nil {
		return ref, err
	}
	h.publish()
	return ref, nil
}

// ApproveEpic approves an epic's plan.
func (h *Hub) ApproveEpic(_ context.Context, ref, planID string) error {
	return h.epicCmd(func(d Dispatcher) error { return d.ApproveEpic(ref, planID) })
}

// DropEpic stops tracking an epic.
func (h *Hub) DropEpic(_ context.Context, ref string) error {
	return h.epicCmd(func(d Dispatcher) error { return d.DropEpic(ref) })
}

// ClearEpicGate clears an epic piece's gate.
func (h *Hub) ClearEpicGate(_ context.Context, ref, piece string) error {
	return h.epicCmd(func(d Dispatcher) error { return d.ClearEpicGate(ref, piece) })
}

// FinishEpic posts a finished epic's summary and closes it.
func (h *Hub) FinishEpic(_ context.Context, ref, planID string) error {
	return h.epicCmd(func(d Dispatcher) error { return d.FinishEpic(ref, planID) })
}

// RereadEpic reads an epic again.
func (h *Hub) RereadEpic(_ context.Context, ref string) error {
	return h.epicCmd(func(d Dispatcher) error { return d.RereadEpic(ref) })
}

func (h *Hub) epicCmd(f func(Dispatcher) error) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	if err := f(d); err != nil {
		return err
	}
	h.publish()
	return nil
}

// windowCmd routes one objection-window act (specs/259, FR-012): the
// dispatcher settles it, attributed as the case actions are — the
// caller the trust boundary vouched for rides the context in from the
// handler's gate (Caller), and a call from inside the hub's own process
// is named for what it is (CallerLocal) — and the hub publishes after,
// because an approve sets an epic's plan in motion. The window itself
// rides the snapshot now (FR-024: ObjectionWindows), an act's settle
// taking it out of the open list; the epic's half is what publishing
// shows. The handlers hand the act's dispatcher half in through the
// closure, having resolved the dispatcher themselves (disp's nil-check
// inlined, see disp) so each act's body reads the hub's wiring directly.
func (h *Hub) windowCmd(ctx context.Context, f func(who string) error) error {
	who := Caller(ctx)
	if who == "" {
		who = CallerLocal
	}
	if err := f(who); err != nil {
		return err
	}
	h.publish()
	return nil
}

// ApproveObjectionWindow is FR-012's first exit: the owner approves an
// open window and the plan it holds applies immediately. Thin by design
// (AP-002) — the dispatcher owns every guard, the apply and the
// settlement; the hub owns the who and the publish.
func (h *Hub) ApproveObjectionWindow(ctx context.Context, id string) error {
	d := h.opts.Dispatcher
	if d == nil {
		return ErrNoDispatch
	}
	return h.windowCmd(ctx, func(who string) error { return d.ApproveObjectionWindow(id, who) })
}

// ObjectObjectionWindow is FR-012's second exit: the owner objects, and
// the window closes without applying — the plan stays with the owner,
// exactly as an elapsed window with an objection never applies
// (FR-013).
func (h *Hub) ObjectObjectionWindow(ctx context.Context, id string) error {
	d := h.opts.Dispatcher
	if d == nil {
		return ErrNoDispatch
	}
	return h.windowCmd(ctx, func(who string) error { return d.ObjectObjectionWindow(id, who) })
}

// PauseDelegation is FR-019's emergency brake: the owner act that stops
// all delegation at once. Thin by design (AP-002) — the dispatcher owns
// the flag, the record, the guards and the window's freeze; the hub owns
// the publish, uniform with every act that moves dispatch state, and
// the brake rides the snapshot the publish carries now (FR-024's
// DelegationPause, T046), the proto change kept additive. The context
// rides unused: no actor names the pull, the record keeping only
// {paused, at}.
func (h *Hub) PauseDelegation(_ context.Context) error {
	d := h.opts.Dispatcher
	if d == nil {
		return ErrNoDispatch
	}
	if err := d.PauseDelegation(); err != nil {
		return err
	}
	h.publish()
	return nil
}

// ResumeDelegation is FR-021's lift of the emergency brake: the owner act
// that ends the pause PauseDelegation set. Thin by design (AP-002) — the
// dispatcher owns the flag, the record, the guards and the window's thaw;
// the hub owns the publish, uniform with every act that moves dispatch
// state, and the brake rides the snapshot the publish carries now
// (FR-024's DelegationPause, T046), the proto change kept additive. The
// context rides unused: no actor names the lift, the record keeping only
// {paused, at}.
func (h *Hub) ResumeDelegation(_ context.Context) error {
	d := h.opts.Dispatcher
	if d == nil {
		return ErrNoDispatch
	}
	if err := d.ResumeDelegation(); err != nil {
		return err
	}
	h.publish()
	return nil
}

// Unqueue removes a task from your queue.
func (h *Hub) Unqueue(_ context.Context, task dispatch.Task, ref string) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	if err := d.Unqueue(task, ref); err != nil {
		return err
	}
	h.publish()
	return nil
}

// MoveQueued moves a queued task by delta places (negative is earlier) and
// returns its new index.
func (h *Hub) MoveQueued(_ context.Context, task dispatch.Task, ref string, delta int) (int, error) {
	d, err := h.disp()
	if err != nil {
		return 0, err
	}
	i, err := d.MoveQueued(task, ref, delta)
	if err != nil {
		return 0, err
	}
	h.publish()
	return i, nil
}

// Watch opens a viewer for an agent session.
func (h *Hub) Watch(_ context.Context, sessionID string) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	for _, s := range h.Snapshot().Sessions {
		if s.ID == sessionID {
			return d.Watch(s)
		}
	}
	return fmt.Errorf("no session %s", sessionID)
}

// WatchRun attaches to a live run (or tails its log).
func (h *Hub) WatchRun(_ context.Context, runID string) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	r, err := h.run(runID)
	if err != nil {
		return err
	}
	return d.WatchRun(r)
}

// OpenTranscript opens a run's opencode session.
func (h *Hub) OpenTranscript(_ context.Context, runID string) error {
	d, err := h.disp()
	if err != nil {
		return err
	}
	r, err := h.run(runID)
	if err != nil {
		return err
	}
	return d.OpenTranscript(r)
}

// ReadPane returns the end of a live agent's pane: the run's when runID
// is set (run IDs are unique), else the session's. lines 0 asks for 200.
func (h *Hub) ReadPane(ctx context.Context, runID, sessionID string, lines int) (string, error) {
	d, err := h.disp()
	if err != nil {
		return "", err
	}
	if lines <= 0 {
		lines = 200
	}
	if runID != "" {
		r, err := h.run(runID)
		if err != nil {
			return "", err
		}
		return d.RunPaneText(ctx, r, lines)
	}
	for _, s := range h.Snapshot().Sessions {
		if s.ID == sessionID {
			return d.PaneText(ctx, s, lines)
		}
	}
	return "", fmt.Errorf("no session %s", sessionID)
}

// Transcript returns a run's opencode session as its last messages
// (last 0 asks for 100).
func (h *Hub) Transcript(ctx context.Context, runID string, last int) (Transcript, error) {
	d, err := h.disp()
	if err != nil {
		return Transcript{}, err
	}
	r, err := h.run(runID)
	if err != nil {
		return Transcript{}, err
	}
	raw, err := d.Transcript(ctx, r)
	if err != nil {
		return Transcript{}, err
	}
	return ParseTranscript(raw, last)
}

// fleetDo runs a fleet control and publishes the result at once.
func (h *Hub) fleetDo(f func(Fleet)) error {
	if h.opts.Fleet == nil {
		return ErrNoFleet
	}
	f(h.opts.Fleet)
	h.publish()
	return nil
}

// FleetPause pauses or resumes the rollout.
func (h *Hub) FleetPause(_ context.Context, paused bool) error {
	return h.fleetDo(func(f Fleet) { f.SetPaused(paused) })
}

// FleetApplyNow forces a fleet poll.
func (h *Hub) FleetApplyNow(context.Context) error {
	return h.fleetDo(func(f Fleet) { f.ApplyNow() })
}

// FleetSkipWait applies to the draining machine without waiting for its
// agents to finish.
func (h *Hub) FleetSkipWait(context.Context) error {
	return h.fleetDo(func(f Fleet) { f.SkipWait() })
}

// FleetRetry retries the machines whose rollout failed. Held machines
// stay held; FleetRetryHeld releases those.
func (h *Hub) FleetRetry(context.Context) error {
	return h.fleetDo(func(f Fleet) { f.Retry() })
}

// FleetRetryHeld lets a held machine's static IP change through: the
// person has moved it by hand and confirmed the release.
func (h *Hub) FleetRetryHeld(context.Context) error {
	return h.fleetDo(func(f Fleet) { f.RetryHeld() })
}

// DeweyReindex starts a Dewey reindex pass on the fleet machine, or on
// every one for ""; force reindexes every vault. Only the dispatch owner
// reindexes.
func (h *Hub) DeweyReindex(_ context.Context, machine string, force bool) (fleet.PassStart, error) {
	if h.opts.Fleet == nil {
		return fleet.PassStart{}, ErrNoFleet
	}
	if !h.ownsDispatch() {
		return fleet.PassStart{}, errNotOwner
	}
	st, err := h.opts.Fleet.StartDeweyReindex(machine, force)
	h.publish()
	return st, err
}

// DeweyReindexCancel cancels the Dewey reindex pass on the fleet machine,
// or on every one for "".
func (h *Hub) DeweyReindexCancel(_ context.Context, machine string) ([]string, error) {
	if h.opts.Fleet == nil {
		return nil, ErrNoFleet
	}
	if !h.ownsDispatch() {
		return nil, errNotOwner
	}
	got, err := h.opts.Fleet.CancelDeweyReindex(machine)
	h.publish()
	return got, err
}

// ToolkitFixDrift starts the fix for a drifted target.
func (h *Hub) ToolkitFixDrift(_ context.Context, target string) error {
	t := h.toolkit()
	if t == nil {
		return ErrNoToolkit
	}
	err := t.FixDrift(target)
	h.publish()
	return err
}

// errNotOwner refuses what only the gh-hud that owns dispatch does.
var errNotOwner = errors.New("this gh-hud doesn't own dispatch: ask the hub that does")

var _ Backend = (*Hub)(nil)

// ToolkitRollout starts rolling tool out at version ("" for the latest).
func (h *Hub) ToolkitRollout(ctx context.Context, tool, version string) (string, error) {
	t := h.toolkit()
	if t == nil {
		return "", ErrNoToolkit
	}
	id, err := t.Start(ctx, tool, version)
	h.publish()
	return id, err
}

// ToolkitControl cancels, retries or dismisses a rollout, or asks for a
// status check.
func (h *Hub) ToolkitControl(_ context.Context, action ToolkitAction, id string) error {
	t := h.toolkit()
	if t == nil {
		return ErrNoToolkit
	}
	var err error
	switch action {
	case ToolkitCancel:
		err = t.Cancel(id)
	case ToolkitRetry:
		err = t.Retry(id)
	case ToolkitDismiss:
		err = t.Dismiss(id)
	case ToolkitCheck:
		t.Check()
	case ToolkitDrift:
		t.CheckDrift()
	default:
		err = fmt.Errorf("unknown toolkit action %q", action)
	}
	h.publish()
	return err
}

// RestartHub schedules the hub's in-place restart and says so.
func (h *Hub) RestartHub(_ context.Context, now bool) (string, error) {
	if h.opts.Restart == nil {
		return "", ErrNoRestart
	}
	msg, err := h.opts.Restart(now)
	if err != nil {
		return "", err
	}
	h.emit(Event{Kind: EventNotice, Text: msg})
	return msg, nil
}

// nudger is gh-slack-notify for cfg, or nil when nudging is off.
func (h *Hub) nudger(cfg *config.Config) Nudger {
	if h.opts.Nudger == nil || cfg == nil {
		return nil
	}
	return h.opts.Nudger(cfg)
}

// nudgeRef is the notifier and "owner/repo#N" for a nudge about ref.
func (h *Hub) nudgeRef(ref string) (Nudger, string, error) {
	n := h.nudger(h.Config())
	if n == nil {
		return nil, "", slacknotify.ErrOff
	}
	repo, num, err := model.ParseItemRef(ref)
	if err != nil {
		return nil, "", err
	}
	return n, fmt.Sprintf("%s#%d", repo, num), nil
}

// NudgeStatus says when gh-slack-notify last nudged a PR's maintainers.
func (h *Hub) NudgeStatus(ctx context.Context, ref string) (slacknotify.Status, error) {
	n, r, err := h.nudgeRef(ref)
	if err != nil {
		return slacknotify.Status{}, err
	}
	return n.Status(ctx, r)
}

// Nudge has gh-slack-notify nudge a PR's maintainers now. The outcome is
// a notice too, so every client sees it.
func (h *Hub) Nudge(ctx context.Context, ref string) (slacknotify.Result, error) {
	n, r, err := h.nudgeRef(ref)
	if err != nil {
		return slacknotify.Result{}, err
	}
	res, err := n.Nudge(ctx, r)
	switch {
	case err != nil:
		h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("can't nudge the maintainers about %s: %v", r, err)})
	case res.State == slacknotify.Sent:
		h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("nudged the maintainers about %s (%s)", r, strings.Join(res.Routes, ", "))})
	case res.State == slacknotify.Failed:
		h.emit(Event{Kind: EventNotice, Text: fmt.Sprintf("can't nudge the maintainers about %s: %s", r, res.Error)})
	}
	return res, err
}

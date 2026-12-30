package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1/ghhudv1connect"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
	"github.com/jflowers/gh-hud/internal/slacknotify"
)

// Deadlines for calls made without one (the TUI calls with
// context.Background). The hub bounds dispatch and reinspect itself;
// these leave it room to answer.
const (
	callTimeout      = 15 * time.Second
	snapshotTimeout  = 2 * time.Second
	dispatchDeadline = 3 * time.Minute
	lookupDeadline   = time.Minute     // the hub allows a GitHub lookup 30s
	pruneDeadline    = 6 * time.Minute // the hub allows a sweep 5
	// planDeadline bounds ReleasePlan's read walk (release-planning
	// FR-004): worst case ~150 serial calls for 30 red commits with
	// cancelled-job lookups — ~45s at p95 300ms/call plus one retry
	// window (measured by internal/releases/walk_timing_test.go) — so 2m
	// gives ~2x headroom while staying under the Mac app's 3-minute
	// wait. A caller's tighter deadline still wins: withDeadline applies
	// this only when ctx has none.
	planDeadline = 2 * time.Minute
)

// Reconnect backoff for a dropped subscription.
const (
	retryFirst   = 250 * time.Millisecond
	retryLongest = 5 * time.Second
)

// quietHeartbeats is how many of the hub's heartbeat intervals a
// subscription may stay silent before it is taken for dead.
const quietHeartbeats = 3

// Client is a hub.Backend for a hub in another process.
//
// Snapshot sequence numbers are the client's own: they follow the hub's
// while it runs, and keep increasing when a restarted hub starts again
// from 1, so a client that drops older snapshots keeps working.
type Client struct {
	rpc ghhudv1connect.HubServiceClient

	mu        sync.Mutex
	last      hub.Snapshot // newest snapshot seen, with a local Seq
	offset    uint64       // local Seq = hub Seq + offset
	lastLocal uint64
}

var _ hub.Backend = (*Client)(nil)

// NewClient returns a client for the hub at baseURL.
func NewClient(httpClient connect.HTTPClient, baseURL string, opts ...connect.ClientOption) *Client {
	return &Client{rpc: ghhudv1connect.NewHubServiceClient(httpClient, baseURL, opts...)}
}

// withDeadline applies d when ctx has no deadline of its own.
func withDeadline(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, d)
}

// fromConnect turns a Connect error back into what the hub returned: its
// sentinel errors, context errors, or its message alone.
func fromConnect(err error) error {
	if err == nil {
		return nil
	}
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return err
	}
	msg := ce.Message()
	switch ce.Code() {
	case connect.CodeFailedPrecondition:
		for _, sentinel := range []error{hub.ErrNoDispatch, hub.ErrNoFleet, hub.ErrNoToolkit} {
			if msg == sentinel.Error() {
				return sentinel
			}
		}
		// The case-action guards (supervisor_execute.go) wrap their
		// sentinel with the case's evidence, so what comes back takes
		// the identity by prefix and keeps the evidence as context;
		// ErrInFlight arrives bare, which the prefix covers too.
		for _, sentinel := range []error{dispatch.ErrSuperseded, dispatch.ErrInFlight} {
			if strings.HasPrefix(msg, sentinel.Error()) {
				return fmt.Errorf("%w%s", sentinel, msg[len(sentinel.Error()):])
			}
		}
	case connect.CodeCanceled:
		return fmt.Errorf("%s: %w", msg, context.Canceled)
	case connect.CodeDeadlineExceeded:
		return fmt.Errorf("%s: %w", msg, context.DeadlineExceeded)
	case connect.CodeUnavailable:
		return fmt.Errorf("hub unreachable: %s", msg)
	}
	return errors.New(msg)
}

// local maps a hub snapshot onto the client's sequence. fresh marks the
// first snapshot of a new subscription: one older than the newest seen
// means the hub restarted, so the sequence moves on from where it was.
func (c *Client) local(p *pb.Snapshot, fresh bool) hub.Snapshot {
	s := SnapshotFromPB(p)
	c.mu.Lock()
	defer c.mu.Unlock()
	if fresh && s.Seq+c.offset <= c.lastLocal && c.lastLocal > 0 {
		c.offset = c.lastLocal + 1 - s.Seq
	}
	s.Seq += c.offset
	if s.Seq > c.lastLocal {
		c.lastLocal = s.Seq
		c.last = s
	}
	return s
}

// Fetch reads the hub's current state, failing when no hub answers.
func (c *Client) Fetch(ctx context.Context) (hub.Snapshot, error) {
	resp, err := c.rpc.GetSnapshot(ctx, connect.NewRequest(&pb.GetSnapshotRequest{}))
	if err != nil {
		return hub.Snapshot{}, fromConnect(err)
	}
	return c.local(resp.Msg.GetSnapshot(), false), nil
}

// Snapshot returns the hub's current state, or the newest one seen when
// the hub doesn't answer quickly.
func (c *Client) Snapshot() hub.Snapshot {
	ctx, cancel := context.WithTimeout(context.Background(), snapshotTimeout)
	defer cancel()
	if s, err := c.Fetch(ctx); err == nil {
		return s
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// Subscribe streams the hub's snapshots and events until ctx ends, then
// closes both channels. When the connection drops it says so with a
// notice and reconnects, and says so again once it's back.
func (c *Client) Subscribe(ctx context.Context) (<-chan hub.Snapshot, <-chan hub.Event) {
	snaps := make(chan hub.Snapshot, 1)
	events := make(chan hub.Event, 16)
	go func() {
		defer close(snaps)
		defer close(events)
		lost := false
		wait := retryFirst
		for ctx.Err() == nil {
			got := c.stream(ctx, snaps, events, lost)
			if ctx.Err() != nil {
				return
			}
			if got {
				wait = retryFirst
			}
			if !lost {
				lost = true
				sendEvent(events, hub.Event{Kind: hub.EventNotice, Text: "lost the hub; reconnecting…"})
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			wait = min(wait*2, retryLongest)
		}
	}()
	return snaps, events
}

// stream runs one subscription and reports whether it received anything.
func (c *Client) stream(ctx context.Context, snaps chan hub.Snapshot, events chan hub.Event, wasLost bool) bool {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st, err := c.rpc.Subscribe(ctx, connect.NewRequest(&pb.SubscribeRequest{}))
	if err != nil {
		return false
	}
	defer func() { _ = st.Close() }()
	// Once the hub has sent a heartbeat (older hubs send none), hearing
	// nothing for quietHeartbeats of its intervals means the connection
	// died without closing: drop it and subscribe again.
	watchdog := time.AfterFunc(time.Hour, cancel)
	watchdog.Stop()
	defer watchdog.Stop()
	var quiet time.Duration
	first := true
	for st.Receive() {
		if hb := st.Msg().GetHeartbeat(); hb != nil && hb.GetIntervalMs() > 0 {
			quiet = quietHeartbeats * time.Duration(hb.GetIntervalMs()) * time.Millisecond
		}
		if quiet > 0 {
			watchdog.Reset(quiet)
		}
		switch m := st.Msg().GetMsg().(type) {
		case *pb.SubscribeResponse_Snapshot:
			s := c.local(m.Snapshot, first)
			if first && wasLost {
				sendEvent(events, hub.Event{Kind: hub.EventNotice, Text: "reconnected to the hub"})
			}
			first = false
			// Latest wins: replace an undelivered snapshot rather than block.
			select {
			case snaps <- s:
			default:
				select {
				case <-snaps:
				default:
				}
				snaps <- s
			}
		case *pb.SubscribeResponse_Event:
			sendEvent(events, EventFromPB(m.Event))
		}
	}
	return !first
}

func sendEvent(events chan hub.Event, e hub.Event) {
	select {
	case events <- e:
	default: // a full buffer drops it, as the hub does
	}
}

func (c *Client) refresh(ctx context.Context, t pb.RefreshTarget) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.Refresh(ctx, connect.NewRequest(&pb.RefreshRequest{Target: t}))
	return fromConnect(err)
}

func (c *Client) Refresh(ctx context.Context) error {
	return c.refresh(ctx, pb.RefreshTarget_REFRESH_TARGET_GITHUB)
}

func (c *Client) RefreshAgents(ctx context.Context) error {
	return c.refresh(ctx, pb.RefreshTarget_REFRESH_TARGET_AGENTS)
}

func (c *Client) RefreshWorkspaces(ctx context.Context) error {
	return c.refresh(ctx, pb.RefreshTarget_REFRESH_TARGET_WORKSPACES)
}

func (c *Client) MenuChoices(ctx context.Context, url string) ([]dispatch.MenuChoice, string, error) {
	ctx, cancel := withDeadline(ctx, lookupDeadline) // may look the item up on GitHub
	defer cancel()
	resp, err := c.rpc.MenuChoices(ctx, connect.NewRequest(&pb.MenuChoicesRequest{Url: url}))
	if err != nil {
		return nil, "", fromConnect(err)
	}
	return mapSlice(resp.Msg.GetChoices(), menuChoiceFromPB), resp.Msg.GetWhy(), nil
}

func (c *Client) Dispatch(ctx context.Context, task dispatch.Task, url string) (dispatch.Record, error) {
	ctx, cancel := withDeadline(ctx, dispatchDeadline)
	defer cancel()
	resp, err := c.rpc.Dispatch(ctx, connect.NewRequest(&pb.DispatchRequest{Task: string(task), Url: url}))
	if err != nil {
		return dispatch.Record{}, fromConnect(err)
	}
	return recordFromPB(resp.Msg), nil
}

func (c *Client) Start(ctx context.Context, task dispatch.Task, url string) (time.Time, error) {
	ctx, cancel := withDeadline(ctx, lookupDeadline)
	defer cancel()
	resp, err := c.rpc.Start(ctx, connect.NewRequest(&pb.StartRequest{Task: string(task), Url: url}))
	if err != nil {
		return time.Time{}, fromConnect(err)
	}
	return fromTS(resp.Msg.GetExpires()), nil
}

func (c *Client) ItemChoices(ctx context.Context, ref string) (model.Item, []dispatch.MenuChoice, string, error) {
	ctx, cancel := withDeadline(ctx, lookupDeadline)
	defer cancel()
	resp, err := c.rpc.ItemChoices(ctx, connect.NewRequest(&pb.ItemChoicesRequest{Ref: ref}))
	if err != nil {
		return model.Item{}, nil, "", fromConnect(err)
	}
	return ItemFromPB(resp.Msg.GetItem()), mapSlice(resp.Msg.GetChoices(), menuChoiceFromPB), resp.Msg.GetWhy(), nil
}

func (c *Client) CommentChoices(ctx context.Context, ref string) (model.Item, []dispatch.CommentChoice, error) {
	ctx, cancel := withDeadline(ctx, lookupDeadline)
	defer cancel()
	resp, err := c.rpc.CommentChoices(ctx, connect.NewRequest(&pb.CommentChoicesRequest{Ref: ref}))
	if err != nil {
		return model.Item{}, nil, fromConnect(err)
	}
	return ItemFromPB(resp.Msg.GetItem()), mapSlice(resp.Msg.GetChoices(), CommentChoiceFromPB), nil
}

func (c *Client) PostComment(ctx context.Context, name, url string) (dispatch.CommentEvent, error) {
	ctx, cancel := withDeadline(ctx, lookupDeadline)
	defer cancel()
	resp, err := c.rpc.PostComment(ctx, connect.NewRequest(&pb.PostCommentRequest{Name: name, Url: url}))
	if err != nil {
		return dispatch.CommentEvent{}, fromConnect(err)
	}
	return CommentEventFromPB(resp.Msg.GetEvent()), nil
}

func (c *Client) ExplainItem(ctx context.Context, ref string) (model.Item, dispatch.Explanation, error) {
	ctx, cancel := withDeadline(ctx, lookupDeadline)
	defer cancel()
	resp, err := c.rpc.ExplainItem(ctx, connect.NewRequest(&pb.ExplainItemRequest{Ref: ref}))
	if err != nil {
		return model.Item{}, dispatch.Explanation{}, fromConnect(err)
	}
	return explanationFromPB(resp.Msg)
}

func (c *Client) Reinspect(ctx context.Context, runID string) (dispatch.Run, error) {
	ctx, cancel := withDeadline(ctx, dispatchDeadline)
	defer cancel()
	resp, err := c.rpc.Reinspect(ctx, connect.NewRequest(&pb.ReinspectRequest{RunId: runID}))
	if err != nil {
		return dispatch.Run{}, fromConnect(err)
	}
	return RunFromPB(resp.Msg.GetRun()), nil
}

func (c *Client) PruneBranches(ctx context.Context, apply bool) (dispatch.BranchSweep, error) {
	ctx, cancel := withDeadline(ctx, pruneDeadline)
	defer cancel()
	resp, err := c.rpc.PruneBranches(ctx, connect.NewRequest(&pb.PruneBranchesRequest{Apply: apply}))
	if err != nil {
		return dispatch.BranchSweep{}, fromConnect(err)
	}
	return sweepFromPB(resp.Msg), nil
}

func (c *Client) CheckoutAction(ctx context.Context, machine, dir string, a dispatch.CheckoutAction) (string, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.CheckoutAction(ctx, connect.NewRequest(&pb.CheckoutActionRequest{
		Machine: machine, Dir: dir, Action: checkoutActionToPB(a),
	}))
	if err != nil {
		return "", fromConnect(err)
	}
	return resp.Msg.GetStarted(), nil
}

func (c *Client) QueueChoices(ctx context.Context, url string) ([]dispatch.Task, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.QueueChoices(ctx, connect.NewRequest(&pb.QueueChoicesRequest{Url: url}))
	if err != nil {
		return nil, fromConnect(err)
	}
	return mapSlice(resp.Msg.GetTasks(), func(t string) dispatch.Task { return dispatch.Task(t) }), nil
}

func (c *Client) Enqueue(ctx context.Context, task dispatch.Task, url string) (int, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.Enqueue(ctx, connect.NewRequest(&pb.EnqueueRequest{Task: string(task), Url: url}))
	if err != nil {
		return 0, fromConnect(err)
	}
	return int(resp.Msg.GetPosition()), nil
}

func (c *Client) ApproveProposal(ctx context.Context, id string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.ApproveProposal(ctx, connect.NewRequest(&pb.ApproveProposalRequest{Id: id}))
	return fromConnect(err)
}

func (c *Client) RejectProposal(ctx context.Context, id string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.RejectProposal(ctx, connect.NewRequest(&pb.RejectProposalRequest{Id: id}))
	return fromConnect(err)
}

// ExecuteCaseAction runs one action of a case's live escalation decision
// (#322) and returns the outcome to branch on. The guard rejections come
// back with their text whole; the two a client might act on — the case
// moved under the decision, the action already claimed — keep their
// sentinels (dispatch.ErrSuperseded, ErrInFlight).
func (c *Client) ExecuteCaseAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.ExecuteCaseAction(ctx, connect.NewRequest(&pb.ExecuteCaseActionRequest{
		CaseId: caseID,
		// Clamped to the field's int32 (a count of actions never gets
		// near it); past it a caller is asking out of range, which the
		// hub answers for.
		ActionIndex: int32(max(min(actionIndex, math.MaxInt32), math.MinInt32)), //nolint:gosec // clamped on this line
	}))
	if err != nil {
		return nil, fromConnect(err)
	}
	return &dispatch.ExecutionResult{
		Status:      dispatch.ExecutionStatus(resp.Msg.GetStatus()),
		Result:      resp.Msg.GetResult(),
		CaseID:      caseID,
		ActionIndex: actionIndex,
	}, nil
}

// CancelPendingAction stops a case action's open undo window (#322) and
// returns how that went, in the shape ExecuteCaseAction returns an
// outcome: the response's status — cancelled, or error saying why nothing
// stood to stop (FR-014) — with the caller's case id and index echoed
// back for correlation. The window stays hub-side
// (contracts/hub-api.md); the bounds refusal comes back with its text
// whole, and none of the sentinels a client might act on — the case moved
// under its decision, the action already claimed — ride a cancel.
func (c *Client) CancelPendingAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.CancelPendingAction(ctx, connect.NewRequest(&pb.CancelPendingActionRequest{
		CaseId: caseID,
		// Clamped the way the execute request's index is; past it a
		// caller is asking out of range, which the hub answers for.
		ActionIndex: int32(max(min(actionIndex, math.MaxInt32), math.MinInt32)), //nolint:gosec // clamped on this line
	}))
	if err != nil {
		return nil, fromConnect(err)
	}
	return &dispatch.ExecutionResult{
		Status:      dispatch.ExecutionStatus(resp.Msg.GetStatus()),
		Result:      resp.Msg.GetResult(),
		CaseID:      caseID,
		ActionIndex: actionIndex,
	}, nil
}

// ListDecisions reads the hub's durable decision log through the RPC
// that shares its name (#1032): the filter crosses as given — the
// hub's validate is the gate, never a clamp here — and the page comes
// back as the entries the filter matched, the total as it stood
// before limit and offset carved them, and the corrupt-line warnings
// the hub's read skipped.
func (c *Client) ListDecisions(ctx context.Context, filter dispatch.Filter) (dispatch.DecisionLogPage, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.ListDecisions(ctx, connect.NewRequest(FilterToPB(filter)))
	if err != nil {
		return dispatch.DecisionLogPage{}, fromConnect(err)
	}
	entries, total, warnings := ListDecisionsResponseFromPB(resp.Msg)
	return dispatch.DecisionLogPage{Entries: entries, Total: total, Warnings: warnings}, nil
}

func (c *Client) EnrollEpic(ctx context.Context, target string) (string, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.EnrollEpic(ctx, connect.NewRequest(&pb.EnrollEpicRequest{Target: target}))
	if err != nil {
		return "", fromConnect(err)
	}
	return resp.Msg.GetRef(), nil
}

func (c *Client) ApproveEpic(ctx context.Context, ref, planID string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.ApproveEpic(ctx, connect.NewRequest(&pb.ApproveEpicRequest{Ref: ref, PlanId: planID}))
	return fromConnect(err)
}

func (c *Client) DropEpic(ctx context.Context, ref string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.DropEpic(ctx, connect.NewRequest(&pb.DropEpicRequest{Ref: ref}))
	return fromConnect(err)
}

// ApproveObjectionWindow applies the plan an open window holds
// (specs/259, FR-012): the window's id is the one the notification
// names, epicPlan|<repo>|<planHash>.
func (c *Client) ApproveObjectionWindow(ctx context.Context, id string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.ApproveObjectionWindow(ctx, connect.NewRequest(&pb.ApproveObjectionWindowRequest{Id: id}))
	return fromConnect(err)
}

// ObjectObjectionWindow closes an open window without applying
// (specs/259, FR-012).
func (c *Client) ObjectObjectionWindow(ctx context.Context, id string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.ObjectObjectionWindow(ctx, connect.NewRequest(&pb.ObjectObjectionWindowRequest{Id: id}))
	return fromConnect(err)
}

// PauseDelegation pulls the delegation brake (specs/259, FR-019): the
// owner act that stops all delegation at once — every delegated kind
// waits for the owner until the resume lifts it.
func (c *Client) PauseDelegation(ctx context.Context) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.PauseDelegation(ctx, connect.NewRequest(&pb.PauseDelegationRequest{}))
	return fromConnect(err)
}

// ResumeDelegation lifts the delegation brake (specs/259, FR-021): the
// owner act that ends the pause, re-enabling exactly the kinds the
// delegate config lists — and nothing else.
func (c *Client) ResumeDelegation(ctx context.Context) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.ResumeDelegation(ctx, connect.NewRequest(&pb.ResumeDelegationRequest{}))
	return fromConnect(err)
}

func (c *Client) RereadEpic(ctx context.Context, ref string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.RereadEpic(ctx, connect.NewRequest(&pb.RereadEpicRequest{Ref: ref}))
	return fromConnect(err)
}

func (c *Client) ClearEpicGate(ctx context.Context, ref, piece string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.ClearEpicGate(ctx, connect.NewRequest(&pb.ClearEpicGateRequest{Ref: ref, Piece: piece}))
	return fromConnect(err)
}

func (c *Client) FinishEpic(ctx context.Context, ref, planID string) error {
	ctx, cancel := withDeadline(ctx, 2*time.Minute) // posts and closes on GitHub
	defer cancel()
	_, err := c.rpc.FinishEpic(ctx, connect.NewRequest(&pb.FinishEpicRequest{Ref: ref, PlanId: planID}))
	return fromConnect(err)
}

func (c *Client) CancelRun(ctx context.Context, runID string) error {
	ctx, cancel := withDeadline(ctx, dispatchDeadline)
	defer cancel()
	_, err := c.rpc.CancelRun(ctx, connect.NewRequest(&pb.CancelRunRequest{RunId: runID}))
	return fromConnect(err)
}

func (c *Client) SkipAuto(ctx context.Context, task dispatch.Task, url string, undo bool) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.SkipAuto(ctx, connect.NewRequest(&pb.SkipAutoRequest{Task: string(task), Url: url, Undo: undo}))
	return fromConnect(err)
}

func (c *Client) Unqueue(ctx context.Context, task dispatch.Task, ref string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.Unqueue(ctx, connect.NewRequest(&pb.UnqueueRequest{Task: string(task), Ref: ref}))
	return fromConnect(err)
}

func (c *Client) MoveQueued(ctx context.Context, task dispatch.Task, ref string, delta int) (int, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.MoveQueued(ctx, connect.NewRequest(&pb.MoveQueuedRequest{Task: string(task), Ref: ref, Delta: int64(delta)}))
	if err != nil {
		return 0, fromConnect(err)
	}
	return int(resp.Msg.GetIndex()), nil
}

func (c *Client) Watch(ctx context.Context, sessionID string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.Watch(ctx, connect.NewRequest(&pb.WatchRequest{SessionId: sessionID}))
	return fromConnect(err)
}

func (c *Client) WatchRun(ctx context.Context, runID string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.WatchRun(ctx, connect.NewRequest(&pb.WatchRunRequest{RunId: runID}))
	return fromConnect(err)
}

func (c *Client) OpenTranscript(ctx context.Context, runID string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.OpenTranscript(ctx, connect.NewRequest(&pb.OpenTranscriptRequest{RunId: runID}))
	return fromConnect(err)
}

func (c *Client) ReadPane(ctx context.Context, runID, sessionID string, lines int) (string, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.ReadPane(ctx, connect.NewRequest(&pb.ReadPaneRequest{RunId: runID, SessionId: sessionID, Lines: clamp32(lines)}))
	if err != nil {
		return "", fromConnect(err)
	}
	return resp.Msg.GetText(), nil
}

func (c *Client) Transcript(ctx context.Context, runID string, last int) (hub.Transcript, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.Transcript(ctx, connect.NewRequest(&pb.TranscriptRequest{RunId: runID, Last: clamp32(last)}))
	if err != nil {
		return hub.Transcript{}, fromConnect(err)
	}
	return transcriptFromPB(resp.Msg), nil
}

func (c *Client) fleet(ctx context.Context, a pb.FleetAction) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.FleetControl(ctx, connect.NewRequest(&pb.FleetControlRequest{Action: a}))
	return fromConnect(err)
}

func (c *Client) FleetPause(ctx context.Context, paused bool) error {
	if paused {
		return c.fleet(ctx, pb.FleetAction_FLEET_ACTION_PAUSE)
	}
	return c.fleet(ctx, pb.FleetAction_FLEET_ACTION_RESUME)
}

func (c *Client) FleetApplyNow(ctx context.Context) error {
	return c.fleet(ctx, pb.FleetAction_FLEET_ACTION_APPLY_NOW)
}

func (c *Client) FleetSkipWait(ctx context.Context) error {
	return c.fleet(ctx, pb.FleetAction_FLEET_ACTION_SKIP_WAIT)
}

func (c *Client) FleetRetry(ctx context.Context) error {
	return c.fleet(ctx, pb.FleetAction_FLEET_ACTION_RETRY)
}

func (c *Client) FleetRetryHeld(ctx context.Context) error {
	return c.fleet(ctx, pb.FleetAction_FLEET_ACTION_RETRY_HELD)
}

func (c *Client) DeweyReindex(ctx context.Context, machine string, force bool) (fleet.PassStart, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.DeweyReindex(ctx, connect.NewRequest(&pb.DeweyReindexRequest{Machine: machine, All: machine == "", Force: force}))
	if err != nil {
		return fleet.PassStart{}, fromConnect(err)
	}
	return fleet.PassStart{Started: resp.Msg.GetMachines(), Refused: resp.Msg.GetRefused()}, nil
}

func (c *Client) DeweyReindexCancel(ctx context.Context, machine string) ([]string, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.DeweyReindex(ctx, connect.NewRequest(&pb.DeweyReindexRequest{Machine: machine, All: machine == "", Cancel: true}))
	if err != nil {
		return nil, fromConnect(err)
	}
	return resp.Msg.GetMachines(), nil
}

// toolkitTimeout covers a rollout start, which looks up the latest release.
const toolkitTimeout = time.Minute

func (c *Client) ToolkitRollout(ctx context.Context, tool, version string) (string, error) {
	ctx, cancel := withDeadline(ctx, toolkitTimeout)
	defer cancel()
	resp, err := c.rpc.ToolkitRollout(ctx, connect.NewRequest(&pb.ToolkitRolloutRequest{Tool: tool, Version: version}))
	if err != nil {
		return "", fromConnect(err)
	}
	return resp.Msg.GetId(), nil
}

func (c *Client) ToolkitControl(ctx context.Context, action hub.ToolkitAction, id string) error {
	var a pb.ToolkitAction
	switch action {
	case hub.ToolkitCancel:
		a = pb.ToolkitAction_TOOLKIT_ACTION_CANCEL
	case hub.ToolkitRetry:
		a = pb.ToolkitAction_TOOLKIT_ACTION_RETRY
	case hub.ToolkitDismiss:
		a = pb.ToolkitAction_TOOLKIT_ACTION_DISMISS
	case hub.ToolkitCheck:
		a = pb.ToolkitAction_TOOLKIT_ACTION_CHECK
	case hub.ToolkitDrift:
		a = pb.ToolkitAction_TOOLKIT_ACTION_DRIFT
	default:
		return fmt.Errorf("unknown toolkit action %q", action)
	}
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.ToolkitControl(ctx, connect.NewRequest(&pb.ToolkitControlRequest{Action: a, Id: id}))
	return fromConnect(err)
}

// ToolkitFixDrift opens the scaffold PR that brings a drifted target back
// to the pins.
func (c *Client) ToolkitFixDrift(ctx context.Context, target string) error {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	_, err := c.rpc.ToolkitFixDrift(ctx, connect.NewRequest(&pb.ToolkitFixDriftRequest{Target: target}))
	return fromConnect(err)
}

// RestartHub asks the hub to restart in place; now skips the wait for
// rollout steps.
func (c *Client) RestartHub(ctx context.Context, now bool) (string, error) {
	ctx, cancel := withDeadline(ctx, callTimeout)
	defer cancel()
	resp, err := c.rpc.RestartHub(ctx, connect.NewRequest(&pb.RestartHubRequest{Now: now}))
	if err != nil {
		return "", fromConnect(err)
	}
	return resp.Msg.GetMessage(), nil
}

func (c *Client) NudgeStatus(ctx context.Context, ref string) (slacknotify.Status, error) {
	ctx, cancel := withDeadline(ctx, slacknotify.StatusTimeout+10*time.Second)
	defer cancel()
	resp, err := c.rpc.NudgeStatus(ctx, connect.NewRequest(&pb.NudgeStatusRequest{Ref: ref}))
	if err != nil {
		return slacknotify.Status{}, fromConnect(err)
	}
	return NudgeStatusFromPB(resp.Msg), nil
}

func (c *Client) Nudge(ctx context.Context, ref string) (slacknotify.Result, error) {
	ctx, cancel := withDeadline(ctx, slacknotify.Wait+time.Minute) // the notifier waits for its daemon
	defer cancel()
	resp, err := c.rpc.Nudge(ctx, connect.NewRequest(&pb.NudgeRequest{Ref: ref}))
	if err != nil {
		return slacknotify.Result{}, fromConnect(err)
	}
	return NudgeResultFromPB(resp.Msg), nil
}

func (c *Client) ReleasePlan(ctx context.Context, repo, tag string) (*releases.Plan, error) {
	// The walk's budget and its sizing live on planDeadline above
	// (release-planning FR-004).
	ctx, cancel := withDeadline(ctx, planDeadline)
	defer cancel()
	resp, err := c.rpc.ReleasePlan(ctx, connect.NewRequest(&pb.ReleasePlanRequest{Repo: repo, Tag: tag}))
	if err != nil {
		return nil, fromConnect(err)
	}
	return ReleasePlanFromPB(resp.Msg), nil
}

func (c *Client) SnoozeRelease(ctx context.Context, repo string, days int) (dispatch.ReleaseSnooze, error) {
	ctx, cancel := withDeadline(ctx, 30*time.Second)
	defer cancel()
	resp, err := c.rpc.SnoozeRelease(ctx, connect.NewRequest(&pb.SnoozeReleaseRequest{Repo: repo, Days: clamp32(days)}))
	if err != nil {
		return dispatch.ReleaseSnooze{}, fromConnect(err)
	}
	sn := dispatch.ReleaseSnooze{Repo: resp.Msg.GetRepo(), Latest: resp.Msg.GetLatest()}
	if resp.Msg.GetUntil() != nil {
		sn.Until = resp.Msg.GetUntil().AsTime()
	}
	return sn, nil
}

// WrapUpRelease opens a due release's wrap-up epic. A note (something to
// fix by hand) comes back as an error with the epic's ref.
func (c *Client) WrapUpRelease(ctx context.Context, caseID string) (string, error) {
	ctx, cancel := withDeadline(ctx, 3*time.Minute)
	defer cancel()
	resp, err := c.rpc.WrapUpRelease(ctx, connect.NewRequest(&pb.WrapUpReleaseRequest{CaseId: caseID}))
	if err != nil {
		return "", fromConnect(err)
	}
	if n := resp.Msg.GetNote(); n != "" {
		return resp.Msg.GetEpic(), errors.New(n)
	}
	return resp.Msg.GetEpic(), nil
}

func (c *Client) CutRelease(ctx context.Context, repo, tag, head, sha string) (*releases.CutResult, error) {
	ctx, cancel := withDeadline(ctx, 3*time.Minute) // the hub plans again, dispatches and looks for the run
	defer cancel()
	resp, err := c.rpc.CutRelease(ctx, connect.NewRequest(&pb.CutReleaseRequest{Repo: repo, Tag: tag, Head: head, Sha: sha}))
	if err != nil {
		if hubSaidNo(err) {
			return nil, fromConnect(err)
		}
		return nil, fmt.Errorf("%w: %w", ErrNoAnswer, fromConnect(err))
	}
	return CutResultFromPB(resp.Msg), nil
}

// ReviewRelease approves or rejects the deployment review a release run
// waits on (#829).
func (c *Client) ReviewRelease(ctx context.Context, repo string, runID int64, approve bool) (releases.Waiting, error) {
	ctx, cancel := withDeadline(ctx, time.Minute)
	defer cancel()
	if approve {
		resp, err := c.rpc.ApproveReleaseRun(ctx, connect.NewRequest(&pb.ApproveReleaseRunRequest{Repo: repo, RunId: runID}))
		if err != nil {
			return releases.Waiting{}, fromConnect(err)
		}
		return WaitingFromPB(resp.Msg.GetRun()), nil
	}
	resp, err := c.rpc.RejectReleaseRun(ctx, connect.NewRequest(&pb.RejectReleaseRunRequest{Repo: repo, RunId: runID}))
	if err != nil {
		return releases.Waiting{}, fromConnect(err)
	}
	return WaitingFromPB(resp.Msg.GetRun()), nil
}

// ErrNoAnswer is what CutRelease wraps when no answer said what came of
// the cut: a timeout, a lost connection, the hub failing midway. The hub
// keeps a cut going when its caller goes away, so the release may be
// running (#587).
var ErrNoAnswer = errors.New("no answer from the hub")

// hubSaidNo says err is the hub refusing, so nothing happened: only these
// codes are an answer. The Mac's HubConnection.cutError reads them the
// same way (#691).
func hubSaidNo(err error) bool {
	var ce *connect.Error
	if !errors.As(err, &ce) {
		return false
	}
	switch ce.Code() {
	case connect.CodeFailedPrecondition, connect.CodePermissionDenied, connect.CodeInvalidArgument, connect.CodeNotFound,
		connect.CodeAlreadyExists, connect.CodeUnauthenticated, connect.CodeUnimplemented:
		return true
	}
	return false
}

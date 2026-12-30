package api

import (
	"bytes"
	"context"
	"errors"
	"math"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1/ghhudv1connect"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
	"github.com/jflowers/gh-hud/internal/slacknotify"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// Server serves a hub.Backend as the HubService.
type Server struct {
	b hub.Backend
	// audit is the case-action attempts' record's emission half
	// (audit.go, T056): one entry per attempt, accepted or refused
	// (FR-019). Its sink is nil until a listener serves a writer —
	// Serve wires the durable one WithAuditWriter hands (T065,
	// auditfile.go) — and while it is nil the emission sites below
	// treat that as their no-op, so a server built directly
	// (NewHandler) records nothing.
	audit *auditLog
}

var _ ghhudv1connect.HubServiceHandler = (*Server)(nil)

// notifierMuter is a backend that can stop posting its own notifications
// while a client shows them natively (*hub.Hub).
type notifierMuter interface {
	MuteNotifier() (release func())
}

// NewHandler returns the HubService's path prefix and its HTTP handler,
// recording nothing: the record's sink is a listener's own wiring (Serve
// plus WithAuditWriter, T065), and every caller of NewHandler keeps the
// no-op default. Serve builds its Server the same way and hands it one.
func NewHandler(b hub.Backend, opts ...connect.HandlerOption) (string, http.Handler) {
	return newHandler(&Server{b: b}, opts...)
}

// newHandler wraps a built Server in the HubService's connect handler.
func newHandler(s *Server, opts ...connect.HandlerOption) (string, http.Handler) {
	return ghhudv1connect.NewHubServiceHandler(s, opts...)
}

// toConnect gives hub errors a code a client can act on. The message is
// the hub's own, so a client can show it as is.
func toConnect(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, hub.ErrNoDispatch), errors.Is(err, hub.ErrNoFleet), errors.Is(err, hub.ErrNoToolkit), errors.Is(err, toolkit.ErrCantFix), errors.Is(err, hub.ErrNoRestart),
		errors.Is(err, slacknotify.ErrOff), errors.Is(err, hub.ErrNoReleases), errors.Is(err, releases.ErrRefused), errors.Is(err, dispatch.ErrWrapUp):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, hub.ErrAgentRelease):
		return connect.NewError(connect.CodePermissionDenied, err)
	case errors.Is(err, model.ErrBadRef), errors.Is(err, dispatch.ErrBadFilter):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, model.ErrNotOpen):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, context.Canceled):
		return connect.NewError(connect.CodeCanceled, err)
	case errors.Is(err, context.DeadlineExceeded):
		return connect.NewError(connect.CodeDeadlineExceeded, err)
	}
	return connect.NewError(connect.CodeUnknown, err)
}

// reply wraps a response, or the hub's error.
func reply[T any](msg *T, err error) (*connect.Response[T], error) {
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(msg), nil
}

func (s *Server) GetSnapshot(context.Context, *connect.Request[pb.GetSnapshotRequest]) (*connect.Response[pb.GetSnapshotResponse], error) {
	return connect.NewResponse(&pb.GetSnapshotResponse{Snapshot: SnapshotToPB(s.b.Snapshot())}), nil
}

// heartbeatEvery is how long a subscription may go without a message
// before the hub sends a heartbeat (a variable for tests).
var heartbeatEvery = 15 * time.Second

// Subscribe streams snapshots and events until the client goes away. The
// hub publishes every second; a snapshot that differs from the last one
// sent only in Seq is skipped, so an idle hub sends only a heartbeat
// every heartbeatEvery. Without it a client can't tell an idle hub from
// a connection that died without closing (a router that lost power),
// and showed the last snapshot as current for as long as that lasted.
func (s *Server) Subscribe(ctx context.Context, req *connect.Request[pb.SubscribeRequest], stream *connect.ServerStream[pb.SubscribeResponse]) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if m, ok := s.b.(notifierMuter); ok && req.Msg.GetNativeNotifications() {
		defer m.MuteNotifier()()
	}
	snaps, events := s.b.Subscribe(ctx)
	every := heartbeatEvery
	quiet := time.NewTimer(every)
	defer quiet.Stop()
	send := func(m *pb.SubscribeResponse) error {
		quiet.Reset(every)
		return stream.Send(m)
	}
	// The first snapshot always goes out, even an empty one: over
	// HTTP/1.1 it is also what delivers the response headers.
	gate := &snapshotGate{send: send}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-quiet.C:
			if !gate.sent {
				// Nothing has gone out yet, so the headers haven't
				// either; the first snapshot comes first.
				quiet.Reset(every)
				continue
			}
			hb := &pb.Heartbeat{IntervalMs: intervalMs(every)}
			if err := send(&pb.SubscribeResponse{Msg: &pb.SubscribeResponse_Heartbeat{Heartbeat: hb}}); err != nil {
				return err
			}
		case snap, ok := <-snaps:
			if !ok {
				return nil
			}
			if err := gate.offer(snap); err != nil {
				return err
			}
		case ev, ok := <-events:
			if !ok {
				return nil
			}
			if err := send(&pb.SubscribeResponse{Msg: &pb.SubscribeResponse_Event{Event: EventToPB(ev)}}); err != nil {
				return err
			}
		}
	}
}

// snapshotGate is Subscribe's snapshot memory: whether anything has gone
// out, and the content key of the last snapshot that did. The hub
// publishes every second; a snapshot that differs from the last one sent
// only in Seq is a repeat and is skipped, so an idle hub sends only a
// heartbeat every heartbeatEvery.
type snapshotGate struct {
	last []byte
	sent bool
	send func(*pb.SubscribeResponse) error
}

// offer sends snap unless it repeats the last snapshot sent, recording
// what goes out. A content key that won't marshal is the hub's own state
// gone wrong, so it ends the subscription rather than streaming on.
func (g *snapshotGate) offer(snap hub.Snapshot) error {
	p := SnapshotToPB(snap)
	key, err := contentKey(p)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	if g.sent && bytes.Equal(key, g.last) {
		return nil
	}
	g.last, g.sent = key, true
	return g.send(&pb.SubscribeResponse{Msg: &pb.SubscribeResponse_Snapshot{Snapshot: p}})
}

// intervalMs is d in whole milliseconds, as a Heartbeat says it.
func intervalMs(d time.Duration) int32 {
	ms := d.Milliseconds()
	if ms < 0 || ms > math.MaxInt32 {
		return math.MaxInt32
	}
	return int32(ms)
}

// contentKey is a snapshot's bytes without its Seq.
func contentKey(p *pb.Snapshot) ([]byte, error) {
	seq := p.GetSeq()
	p.Seq = 0
	defer func() { p.Seq = seq }()
	return proto.MarshalOptions{Deterministic: true}.Marshal(p)
}

func (s *Server) Refresh(ctx context.Context, req *connect.Request[pb.RefreshRequest]) (*connect.Response[pb.RefreshResponse], error) {
	var err error
	switch req.Msg.GetTarget() {
	case pb.RefreshTarget_REFRESH_TARGET_GITHUB:
		err = s.b.Refresh(ctx)
	case pb.RefreshTarget_REFRESH_TARGET_AGENTS:
		err = s.b.RefreshAgents(ctx)
	case pb.RefreshTarget_REFRESH_TARGET_WORKSPACES:
		err = s.b.RefreshWorkspaces(ctx)
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("refresh target unspecified"))
	}
	return reply(&pb.RefreshResponse{}, err)
}

func (s *Server) MenuChoices(ctx context.Context, req *connect.Request[pb.MenuChoicesRequest]) (*connect.Response[pb.MenuChoicesResponse], error) {
	cs, why, err := s.b.MenuChoices(ctx, req.Msg.GetUrl())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.MenuChoicesResponse{Choices: mapSlice(cs, menuChoiceToPB), Why: why}), nil
}

func (s *Server) Dispatch(ctx context.Context, req *connect.Request[pb.DispatchRequest]) (*connect.Response[pb.DispatchResponse], error) {
	rec, err := s.b.Dispatch(ctx, dispatch.Task(req.Msg.GetTask()), req.Msg.GetUrl())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(recordToPB(rec)), nil
}

func (s *Server) Start(ctx context.Context, req *connect.Request[pb.StartRequest]) (*connect.Response[pb.StartResponse], error) {
	expires, err := s.b.Start(ctx, dispatch.Task(req.Msg.GetTask()), req.Msg.GetUrl())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.StartResponse{Expires: ts(expires)}), nil
}

func (s *Server) ItemChoices(ctx context.Context, req *connect.Request[pb.ItemChoicesRequest]) (*connect.Response[pb.ItemChoicesResponse], error) {
	it, cs, why, err := s.b.ItemChoices(ctx, req.Msg.GetRef())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.ItemChoicesResponse{Item: ItemToPB(it), Choices: mapSlice(cs, menuChoiceToPB), Why: why}), nil
}

func (s *Server) CommentChoices(ctx context.Context, req *connect.Request[pb.CommentChoicesRequest]) (*connect.Response[pb.CommentChoicesResponse], error) {
	it, cs, err := s.b.CommentChoices(ctx, req.Msg.GetRef())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.CommentChoicesResponse{Item: ItemToPB(it), Choices: mapSlice(cs, CommentChoiceToPB)}), nil
}

func (s *Server) PostComment(ctx context.Context, req *connect.Request[pb.PostCommentRequest]) (*connect.Response[pb.PostCommentResponse], error) {
	ev, err := s.b.PostComment(ctx, req.Msg.GetName(), req.Msg.GetUrl())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.PostCommentResponse{Event: CommentEventToPB(ev)}), nil
}

func (s *Server) ExplainItem(ctx context.Context, req *connect.Request[pb.ExplainItemRequest]) (*connect.Response[pb.ExplainItemResponse], error) {
	it, ex, err := s.b.ExplainItem(ctx, req.Msg.GetRef())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(explanationToPB(it, ex)), nil
}

func (s *Server) Reinspect(ctx context.Context, req *connect.Request[pb.ReinspectRequest]) (*connect.Response[pb.ReinspectResponse], error) {
	run, err := s.b.Reinspect(ctx, req.Msg.GetRunId())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.ReinspectResponse{Run: RunToPB(run)}), nil
}

func (s *Server) PruneBranches(ctx context.Context, req *connect.Request[pb.PruneBranchesRequest]) (*connect.Response[pb.PruneBranchesResponse], error) {
	sweep, err := s.b.PruneBranches(ctx, req.Msg.GetApply())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(sweepToPB(sweep)), nil
}

func (s *Server) CheckoutAction(ctx context.Context, req *connect.Request[pb.CheckoutActionRequest]) (*connect.Response[pb.CheckoutActionResponse], error) {
	a, ok := checkoutActionFromPB(req.Msg.GetAction())
	if !ok {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unknown checkout action "+req.Msg.GetAction().String()))
	}
	started, err := s.b.CheckoutAction(ctx, req.Msg.GetMachine(), req.Msg.GetDir(), a)
	return reply(&pb.CheckoutActionResponse{Started: started}, err)
}

func (s *Server) QueueChoices(ctx context.Context, req *connect.Request[pb.QueueChoicesRequest]) (*connect.Response[pb.QueueChoicesResponse], error) {
	tasks, err := s.b.QueueChoices(ctx, req.Msg.GetUrl())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.QueueChoicesResponse{
		Tasks: mapSlice(tasks, func(t dispatch.Task) string { return string(t) }),
	}), nil
}

func (s *Server) Enqueue(ctx context.Context, req *connect.Request[pb.EnqueueRequest]) (*connect.Response[pb.EnqueueResponse], error) {
	pos, err := s.b.Enqueue(ctx, dispatch.Task(req.Msg.GetTask()), req.Msg.GetUrl())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.EnqueueResponse{Position: int64(pos)}), nil
}

func (s *Server) CancelRun(ctx context.Context, req *connect.Request[pb.CancelRunRequest]) (*connect.Response[pb.CancelRunResponse], error) {
	return reply(&pb.CancelRunResponse{}, s.b.CancelRun(ctx, req.Msg.GetRunId()))
}

func (s *Server) SkipAuto(ctx context.Context, req *connect.Request[pb.SkipAutoRequest]) (*connect.Response[pb.SkipAutoResponse], error) {
	err := s.b.SkipAuto(ctx, dispatch.Task(req.Msg.GetTask()), req.Msg.GetUrl(), req.Msg.GetUndo())
	return reply(&pb.SkipAutoResponse{}, err)
}

func (s *Server) Unqueue(ctx context.Context, req *connect.Request[pb.UnqueueRequest]) (*connect.Response[pb.UnqueueResponse], error) {
	err := s.b.Unqueue(ctx, dispatch.Task(req.Msg.GetTask()), req.Msg.GetRef())
	return reply(&pb.UnqueueResponse{}, err)
}

func (s *Server) ApproveProposal(ctx context.Context, req *connect.Request[pb.ApproveProposalRequest]) (*connect.Response[pb.ApproveProposalResponse], error) {
	return reply(&pb.ApproveProposalResponse{}, s.b.ApproveProposal(ctx, req.Msg.GetId()))
}

func (s *Server) RejectProposal(ctx context.Context, req *connect.Request[pb.RejectProposalRequest]) (*connect.Response[pb.RejectProposalResponse], error) {
	return reply(&pb.RejectProposalResponse{}, s.b.RejectProposal(ctx, req.Msg.GetId()))
}

func (s *Server) EnrollEpic(ctx context.Context, req *connect.Request[pb.EnrollEpicRequest]) (*connect.Response[pb.EnrollEpicResponse], error) {
	ref, err := s.b.EnrollEpic(ctx, req.Msg.GetTarget())
	return reply(&pb.EnrollEpicResponse{Ref: ref}, err)
}

func (s *Server) ApproveEpic(ctx context.Context, req *connect.Request[pb.ApproveEpicRequest]) (*connect.Response[pb.ApproveEpicResponse], error) {
	return reply(&pb.ApproveEpicResponse{}, s.b.ApproveEpic(ctx, req.Msg.GetRef(), req.Msg.GetPlanId()))
}

func (s *Server) DropEpic(ctx context.Context, req *connect.Request[pb.DropEpicRequest]) (*connect.Response[pb.DropEpicResponse], error) {
	return reply(&pb.DropEpicResponse{}, s.b.DropEpic(ctx, req.Msg.GetRef()))
}

func (s *Server) RereadEpic(ctx context.Context, req *connect.Request[pb.RereadEpicRequest]) (*connect.Response[pb.RereadEpicResponse], error) {
	return reply(&pb.RereadEpicResponse{}, s.b.RereadEpic(ctx, req.Msg.GetRef()))
}

func (s *Server) ClearEpicGate(ctx context.Context, req *connect.Request[pb.ClearEpicGateRequest]) (*connect.Response[pb.ClearEpicGateResponse], error) {
	return reply(&pb.ClearEpicGateResponse{}, s.b.ClearEpicGate(ctx, req.Msg.GetRef(), req.Msg.GetPiece()))
}

func (s *Server) FinishEpic(ctx context.Context, req *connect.Request[pb.FinishEpicRequest]) (*connect.Response[pb.FinishEpicResponse], error) {
	return reply(&pb.FinishEpicResponse{}, s.b.FinishEpic(ctx, req.Msg.GetRef(), req.Msg.GetPlanId()))
}

// windowCode says which gRPC code a window guard sentinel takes, the
// floor contracts/hub-api.md fixes for the window exits (specs/259): a
// malformed id is INVALID_ARGUMENT (the bounds CheckCaseID's discipline
// keeps), an unknown window NOT_FOUND, and a window past its exits —
// elapsed, approved, objected — FAILED_PRECONDITION, first act wins. ok
// is false for everything else, and toConnect keeps the judgment there,
// so the apply's own errors — a plan that changed, an epic that went
// stale — keep the words the dispatcher gave them.
func windowCode(err error) (code connect.Code, ok bool) {
	switch {
	case errors.Is(err, dispatch.ErrBadWindowID):
		return connect.CodeInvalidArgument, true
	case errors.Is(err, dispatch.ErrUnknownWindow):
		return connect.CodeNotFound, true
	case errors.Is(err, dispatch.ErrWindowNotOpen):
		return connect.CodeFailedPrecondition, true
	}
	return connect.CodeUnknown, false
}

// replyWindow wraps a window act's response or maps its error through
// the window's code floor.
func replyWindow[T any](msg *T, err error) (*connect.Response[T], error) {
	if err != nil {
		if code, mapped := windowCode(err); mapped {
			return nil, connect.NewError(code, err)
		}
		return nil, toConnect(err)
	}
	return connect.NewResponse(msg), nil
}

// ApproveObjectionWindow applies the plan an open window holds
// (specs/259, FR-012). The gate is requireOwnerFor with the window's
// act named: the council that agreed on the plan can never be the one
// to apply it — the agent token is denied twice over, the listener's
// partition and this gate — and a caller no listener vouched for is
// denied too. Thin by design (AP-002) past the gate: the dispatcher
// owns the window, the apply and the settlement; the verified caller
// rides the context into the backend, where the window's Decision
// record names it.
func (s *Server) ApproveObjectionWindow(ctx context.Context, req *connect.Request[pb.ApproveObjectionWindowRequest]) (*connect.Response[pb.ApproveObjectionWindowResponse], error) {
	if err := requireOwnerFor(ctx,
		"the agent token can't settle an objection window: the window settles as you — the owner approves or objects",
		"no caller this hub verified: only the owner may settle an objection window"); err != nil {
		return nil, err
	}
	return replyWindow(&pb.ApproveObjectionWindowResponse{}, s.b.ApproveObjectionWindow(ctx, req.Msg.GetId()))
}

// ObjectObjectionWindow closes an open window without applying
// (specs/259, FR-012): gated and attributed as its twin, the map aside
// — nothing applies, so nothing settles into the decision log; the
// window's own record is the whole of it.
func (s *Server) ObjectObjectionWindow(ctx context.Context, req *connect.Request[pb.ObjectObjectionWindowRequest]) (*connect.Response[pb.ObjectObjectionWindowResponse], error) {
	if err := requireOwnerFor(ctx,
		"the agent token can't settle an objection window: the window settles as you — the owner approves or objects",
		"no caller this hub verified: only the owner may settle an objection window"); err != nil {
		return nil, err
	}
	return replyWindow(&pb.ObjectObjectionWindowResponse{}, s.b.ObjectObjectionWindow(ctx, req.Msg.GetId()))
}

// PauseDelegation pulls the delegation brake (specs/259, FR-019): gated
// like its lift — the agent token can never touch the brake in either
// direction, and a caller no listener vouched for can't either. Thin
// past the gate (AP-002): the dispatcher owns the flag, the record and
// the guards, the freeze the pull stamps included (FR-020). The errors
// keep toConnect's judgment — a follower's refusal and a failed persist
// are the hub's own words, the same floor the lift takes.
func (s *Server) PauseDelegation(ctx context.Context, _ *connect.Request[pb.PauseDelegationRequest]) (*connect.Response[pb.PauseDelegationResponse], error) {
	if err := requireOwnerFor(ctx,
		"the agent token can't pull the delegation brake: the brake pulls as you — the owner pauses",
		"no caller this hub verified: only the owner may pull the delegation brake"); err != nil {
		return nil, err
	}
	return reply(&pb.PauseDelegationResponse{}, s.b.PauseDelegation(ctx))
}

// ResumeDelegation lifts the delegation brake (specs/259, FR-021): gated
// like the window's exits — the agent token can never lift the brake that
// stops it, and a caller no listener vouched for can't either. Thin past
// the gate (AP-002): the dispatcher owns the flag, the record and the
// guards. The errors keep toConnect's judgment — a follower's refusal and
// a failed persist are the hub's own words, the same floor the window's
// non-sentinel errors take.
func (s *Server) ResumeDelegation(ctx context.Context, _ *connect.Request[pb.ResumeDelegationRequest]) (*connect.Response[pb.ResumeDelegationResponse], error) {
	if err := requireOwnerFor(ctx,
		"the agent token can't lift the delegation brake: the brake lifts as you — the owner resumes",
		"no caller this hub verified: only the owner may lift the delegation brake"); err != nil {
		return nil, err
	}
	return reply(&pb.ResumeDelegationResponse{}, s.b.ResumeDelegation(ctx))
}

func (s *Server) MoveQueued(ctx context.Context, req *connect.Request[pb.MoveQueuedRequest]) (*connect.Response[pb.MoveQueuedResponse], error) {
	i, err := s.b.MoveQueued(ctx, dispatch.Task(req.Msg.GetTask()), req.Msg.GetRef(), int(req.Msg.GetDelta()))
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.MoveQueuedResponse{Index: int64(i)}), nil
}

func (s *Server) Watch(ctx context.Context, req *connect.Request[pb.WatchRequest]) (*connect.Response[pb.WatchResponse], error) {
	return reply(&pb.WatchResponse{}, s.b.Watch(ctx, req.Msg.GetSessionId()))
}

func (s *Server) WatchRun(ctx context.Context, req *connect.Request[pb.WatchRunRequest]) (*connect.Response[pb.WatchRunResponse], error) {
	return reply(&pb.WatchRunResponse{}, s.b.WatchRun(ctx, req.Msg.GetRunId()))
}

func (s *Server) OpenTranscript(ctx context.Context, req *connect.Request[pb.OpenTranscriptRequest]) (*connect.Response[pb.OpenTranscriptResponse], error) {
	return reply(&pb.OpenTranscriptResponse{}, s.b.OpenTranscript(ctx, req.Msg.GetRunId()))
}

func (s *Server) ReadPane(ctx context.Context, req *connect.Request[pb.ReadPaneRequest]) (*connect.Response[pb.ReadPaneResponse], error) {
	text, err := s.b.ReadPane(ctx, req.Msg.GetRunId(), req.Msg.GetSessionId(), int(req.Msg.GetLines()))
	return reply(&pb.ReadPaneResponse{Text: text}, err)
}

func (s *Server) Transcript(ctx context.Context, req *connect.Request[pb.TranscriptRequest]) (*connect.Response[pb.TranscriptResponse], error) {
	t, err := s.b.Transcript(ctx, req.Msg.GetRunId(), int(req.Msg.GetLast()))
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(transcriptToPB(t)), nil
}

func (s *Server) FleetControl(ctx context.Context, req *connect.Request[pb.FleetControlRequest]) (*connect.Response[pb.FleetControlResponse], error) {
	var err error
	switch req.Msg.GetAction() {
	case pb.FleetAction_FLEET_ACTION_PAUSE:
		err = s.b.FleetPause(ctx, true)
	case pb.FleetAction_FLEET_ACTION_RESUME:
		err = s.b.FleetPause(ctx, false)
	case pb.FleetAction_FLEET_ACTION_APPLY_NOW:
		err = s.b.FleetApplyNow(ctx)
	case pb.FleetAction_FLEET_ACTION_SKIP_WAIT:
		err = s.b.FleetSkipWait(ctx)
	case pb.FleetAction_FLEET_ACTION_RETRY:
		err = s.b.FleetRetry(ctx)
	case pb.FleetAction_FLEET_ACTION_RETRY_HELD:
		err = s.b.FleetRetryHeld(ctx)
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fleet action unspecified"))
	}
	return reply(&pb.FleetControlResponse{}, err)
}

func (s *Server) DeweyReindex(ctx context.Context, req *connect.Request[pb.DeweyReindexRequest]) (*connect.Response[pb.DeweyReindexResponse], error) {
	machine, all := req.Msg.GetMachine(), req.Msg.GetAll()
	if all == (machine != "") {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("name a machine, or all"))
	}
	if req.Msg.GetCancel() {
		got, err := s.b.DeweyReindexCancel(ctx, machine)
		return reply(&pb.DeweyReindexResponse{Machines: got}, err)
	}
	st, err := s.b.DeweyReindex(ctx, machine, req.Msg.GetForce())
	return reply(&pb.DeweyReindexResponse{Machines: st.Started, Refused: st.Refused}, err)
}

func (s *Server) ToolkitRollout(ctx context.Context, req *connect.Request[pb.ToolkitRolloutRequest]) (*connect.Response[pb.ToolkitRolloutResponse], error) {
	id, err := s.b.ToolkitRollout(ctx, req.Msg.GetTool(), req.Msg.GetVersion())
	return reply(&pb.ToolkitRolloutResponse{Id: id}, err)
}

func (s *Server) ToolkitControl(ctx context.Context, req *connect.Request[pb.ToolkitControlRequest]) (*connect.Response[pb.ToolkitControlResponse], error) {
	var action hub.ToolkitAction
	switch req.Msg.GetAction() {
	case pb.ToolkitAction_TOOLKIT_ACTION_CANCEL:
		action = hub.ToolkitCancel
	case pb.ToolkitAction_TOOLKIT_ACTION_RETRY:
		action = hub.ToolkitRetry
	case pb.ToolkitAction_TOOLKIT_ACTION_DISMISS:
		action = hub.ToolkitDismiss
	case pb.ToolkitAction_TOOLKIT_ACTION_CHECK:
		action = hub.ToolkitCheck
	case pb.ToolkitAction_TOOLKIT_ACTION_DRIFT:
		action = hub.ToolkitDrift
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("unknown toolkit action"))
	}
	return reply(&pb.ToolkitControlResponse{}, s.b.ToolkitControl(ctx, action, req.Msg.GetId()))
}

func (s *Server) ToolkitFixDrift(ctx context.Context, req *connect.Request[pb.ToolkitFixDriftRequest]) (*connect.Response[pb.ToolkitFixDriftResponse], error) {
	return reply(&pb.ToolkitFixDriftResponse{}, s.b.ToolkitFixDrift(ctx, req.Msg.GetTarget()))
}

func (s *Server) RestartHub(ctx context.Context, req *connect.Request[pb.RestartHubRequest]) (*connect.Response[pb.RestartHubResponse], error) {
	msg, err := s.b.RestartHub(ctx, req.Msg.GetNow())
	return reply(&pb.RestartHubResponse{Message: msg}, err)
}

func (s *Server) NudgeStatus(ctx context.Context, req *connect.Request[pb.NudgeStatusRequest]) (*connect.Response[pb.NudgeStatusResponse], error) {
	st, err := s.b.NudgeStatus(ctx, req.Msg.GetRef())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(NudgeStatusToPB(st)), nil
}

func (s *Server) Nudge(ctx context.Context, req *connect.Request[pb.NudgeRequest]) (*connect.Response[pb.NudgeResponse], error) {
	r, err := s.b.Nudge(ctx, req.Msg.GetRef())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(NudgeResultToPB(r)), nil
}

// requireOwner is the case-action handlers' half of the hub's
// single-owner trust boundary (FR-018). The listeners hold the other
// half, done before a request reaches here: the unix socket sits in a
// 0700 directory, the tailnet listener answers only the hub's own
// tailnet user, both token files are 0600 and holder-is-owner, and the
// agent-token partition refuses these procedures outright
// (agentDenied). What the handler adds is independence from that
// bookkeeping: it runs the action as whichever caller the listener
// vouched into the context (hub.Caller) — the agent is denied twice
// over (the agent that proposed an action can never be the one to run
// it, FR-009), and a caller no listener vouched for is denied too, so
// a check added without vouching fails closed, not open.
func requireOwner(ctx context.Context) error {
	return requireOwnerFor(ctx,
		"the agent token can't run case actions: a case action runs as you — the owner taps, or calls the MCP tool",
		"no caller this hub verified: only the owner may run case actions")
}

// requireOwnerFor is requireOwner with both denial lines named by the
// caller, so another owner-only act — an objection window's exits
// (specs/259) — says what it is in its refusal instead of borrowing the
// case actions' words. Same gate, same fail-closed shape: the owner
// passes, the agent token is refused whatever the listener's partition
// already said, and a caller no listener vouched for is refused too.
func requireOwnerFor(ctx context.Context, agentDenied, unverified string) error {
	switch hub.Caller(ctx) {
	case hub.CallerOwner:
		return nil
	case hub.CallerAgent:
		return connect.NewError(connect.CodePermissionDenied, errors.New(agentDenied))
	}
	return connect.NewError(connect.CodePermissionDenied, errors.New(unverified))
}

// ExecuteCaseAction runs one of a decision's actions (#322). Thin by
// design (AP-002): the dispatcher decides everything. What the handler
// owns is the who, the mapping, and the record. The who is requireOwner —
// the FR-018 gate above, whose verified caller also rides the context into
// the backend, where the attempt's audit lines name it
// (hub.ExecuteCaseAction). The mapping: each guard sentinel takes the
// gRPC code contracts/hub-api.md fixes for it, and anything else keeps
// toConnect's judgment. The record is FR-019's: every attempt leaves one
// audit entry (auditTap below, through audit.go's sink) — gate refusals
// too (auditGate) — naming who the boundary vouched for, what the live
// snapshot can still resolve, and how the attempt ended.
func (s *Server) ExecuteCaseAction(ctx context.Context, req *connect.Request[pb.ExecuteCaseActionRequest]) (*connect.Response[pb.ExecuteCaseActionResponse], error) {
	if err := requireOwner(ctx); err != nil {
		s.auditGate(ctx, "", req.Msg.GetCaseId(), int(req.Msg.GetActionIndex()), err)
		return nil, err
	}
	caseID, index := req.Msg.GetCaseId(), int(req.Msg.GetActionIndex())
	res, err := s.b.ExecuteCaseAction(ctx, caseID, index)
	s.auditTap(ctx, caseID, index, res, err)
	if err != nil {
		if code, mapped := caseActionCode(err); mapped {
			return nil, connect.NewError(code, err)
		}
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.ExecuteCaseActionResponse{Result: res.Result, Status: string(res.Status)}), nil
}

// caseActionCode says which gRPC code a case-action guard sentinel
// takes — both handlers share this floor (contracts/hub-api.md), though
// an execution meets every guard and a cancel only the id's bounds: a
// malformed case id is
// INVALID_ARGUMENT (FR-006), an unknown case NOT_FOUND, an index
// outside the decision's actions OUT_OF_RANGE, and a superseded
// decision or an action already claimed FAILED_PRECONDITION (FR-015,
// FR-019). ErrNotWired — a kind routed to a tier whose backend has
// not landed (a kind added later, FR-001) — shows as Unimplemented.
// ok is false for everything else, and toConnect keeps the judgment
// there.
func caseActionCode(err error) (code connect.Code, ok bool) {
	switch {
	case errors.Is(err, dispatch.ErrBadCaseID):
		return connect.CodeInvalidArgument, true
	case errors.Is(err, dispatch.ErrUnknownCase):
		return connect.CodeNotFound, true
	case errors.Is(err, dispatch.ErrIndexOutOfRange):
		return connect.CodeOutOfRange, true
	case errors.Is(err, dispatch.ErrSuperseded), errors.Is(err, dispatch.ErrInFlight), errors.Is(err, dispatch.ErrReleaseAction):
		return connect.CodeFailedPrecondition, true
	case errors.Is(err, dispatch.ErrNotWired):
		return connect.CodeUnimplemented, true
	}
	return connect.CodeUnknown, false
}

// CancelPendingAction stops a case action's open undo window (#322). Thin
// like its twin (AP-002): the dispatcher decides everything the window's
// state can say, answering inside the result — cancelled, or why nothing
// stood to stop (FR-014). What the handler owns is the who, the mapping,
// and the record, the execute handler's both. The who is requireOwner
// (FR-018): the gate's verified caller rides the context into the backend,
// where the attempt's audit lines name it (hub.CancelPendingAction) — an
// accepted cancellation is attributed like an execution. The mapping is
// caseActionCode's floor: the id's bounds (FR-006) are the only sentinel
// a cancel can raise, and it takes the INVALID_ARGUMENT an execution's
// id takes; anything else keeps toConnect's judgment. The record is
// FR-019's, one entry per attempt here too (auditCancelAttempt — the kind
// spelled cancel, data-model.md — gate refusals included, auditGate).
func (s *Server) CancelPendingAction(ctx context.Context, req *connect.Request[pb.CancelPendingActionRequest]) (*connect.Response[pb.CancelPendingActionResponse], error) {
	if err := requireOwner(ctx); err != nil {
		s.auditGate(ctx, auditKindCancel, req.Msg.GetCaseId(), int(req.Msg.GetActionIndex()), err)
		return nil, err
	}
	caseID, index := req.Msg.GetCaseId(), int(req.Msg.GetActionIndex())
	res, err := s.b.CancelPendingAction(ctx, caseID, index)
	s.auditCancelAttempt(ctx, caseID, index, res, err)
	if err != nil {
		if code, mapped := caseActionCode(err); mapped {
			return nil, connect.NewError(code, err)
		}
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.CancelPendingActionResponse{Result: res.Result, Status: string(res.Status)}), nil
}

// The attempt record's emission sites (T056, FR-019): one AuditEntry per
// attempt — accepted or refused — through audit.go's sink, which the
// hub's listeners wire to the durable writer (Serve plus WithAuditWriter,
// T065, auditfile.go). What these sites own is the who, the what and the
// how-it-ended; the stamp, the bounds and the rejection window are
// audit.go's, with the type. Every site is a no-op on a server built
// without a sink — the record is a duty of the hub that has one.
//
// These sites put three duties on the one handler — Connect mapping
// (caseActionCode), the owner gate (requireOwner), and this record — by
// design, not drift: #322's design document assigns audit emission to the
// handler, the only place every attempt reaches before a reply runs, so
// keeping Server a pure translator would strand refusals (a gate refusal
// never touches the backend, which is the record FR-019 still owes). The
// snapshot read inside auditedAction stays best-effort by the same token:
// a target that resolves decorates the entry, one that doesn't leaves it
// blank — liveness stays the dispatcher's to own, and the record never
// depends on it.

// auditGate records who the gate refused (requireOwner above): the entry
// FR-019 owes a refusal that never reached the backend. It carries no
// kind and no target — no lookup happens before any bounds verdict would
// (FR-006's floor), so the record stays as cheap as the refusal itself:
// a flood of gate refusals is coalesced by the caller's window in
// audit.go without a single snapshot read. What it does carry is who was
// refused, the sanitized id they named, and the gate's own sentence.
// kind is "" for an execution's tap — nothing resolved — and
// auditKindCancel for a cancel's.
func (s *Server) auditGate(ctx context.Context, kind, caseID string, index int, err error) {
	if s.audit == nil {
		return
	}
	s.audit.emit(AuditEntry{
		Caller:      auditCaller(ctx),
		CaseID:      auditCaseID(caseID),
		ActionIndex: index,
		Kind:        kind,
		Outcome:     auditRejected,
		Detail:      err.Error(),
	})
}

// auditTap records an execution attempt's ending — the outcome and the
// result's or refusal's text, the kind and target resolved best-effort
// from the live snapshot (auditedAction): a refusal that still names its
// action (in flight, not wired) reads as what it was; one that resolved
// nothing (an unknown case, a malformed id) says so by carrying neither.
// The record happens before the mapping runs, whatever the backend
// answered — result or error: the record owes the attempt, not the code
// the client sees.
func (s *Server) auditTap(ctx context.Context, caseID string, index int, res *dispatch.ExecutionResult, err error) {
	if s.audit == nil {
		return
	}
	e := AuditEntry{
		Caller:      auditCaller(ctx),
		CaseID:      auditCaseID(caseID),
		ActionIndex: index,
		Outcome:     auditTapOutcome(res, err),
		Detail:      auditDetail(res, err),
	}
	if a, ok := s.auditedAction(caseID, index); ok {
		e.Kind = string(a.Kind)
		e.Target = auditTarget(a)
	}
	s.audit.emit(e)
}

// auditCancelAttempt records a cancellation attempt's ending — the same
// shape auditTap gives an execution, with the kind spelled rather than
// resolved: a cancel is not an action of a decision, so its record
// carries the literal cancel (data-model.md), its target still the
// window's action read best-effort from the live snapshot.
func (s *Server) auditCancelAttempt(ctx context.Context, caseID string, index int, res *dispatch.ExecutionResult, err error) {
	if s.audit == nil {
		return
	}
	e := AuditEntry{
		Caller:      auditCaller(ctx),
		CaseID:      auditCaseID(caseID),
		ActionIndex: index,
		Kind:        auditKindCancel,
		Outcome:     auditCancelOutcome(res, err),
		Detail:      auditDetail(res, err),
	}
	if a, ok := s.auditedAction(caseID, index); ok {
		e.Target = auditTarget(a)
	}
	s.audit.emit(e)
}

// auditedAction is the action the record's kind and target come from,
// resolved from the same live snapshot a client's card reads. Best-effort
// by design: the attempt's own truth is the backend's answer, and a
// snapshot that has moved on — or never held the case, or holds it
// without the decision, or past the index named — resolves nothing,
// leaving the entry to say what it can.
func (s *Server) auditedAction(caseID string, index int) (dispatch.CaseAction, bool) {
	for _, c := range s.b.Snapshot().Cases {
		if c.ID != caseID || c.Decision == nil || index < 0 || index >= len(c.Decision.Actions) {
			continue
		}
		return c.Decision.Actions[index], true
	}
	return dispatch.CaseAction{}, false
}

// ReleasePlan reads what releasing a repo would be (#549). It only reads.
func (s *Server) ReleasePlan(ctx context.Context, req *connect.Request[pb.ReleasePlanRequest]) (*connect.Response[pb.ReleasePlanResponse], error) {
	p, err := s.b.ReleasePlan(ctx, req.Msg.GetRepo(), req.Msg.GetTag())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(ReleasePlanToPB(p)), nil
}

// SnoozeRelease holds a repo's release_due case (#550).
func (s *Server) SnoozeRelease(ctx context.Context, req *connect.Request[pb.SnoozeReleaseRequest]) (*connect.Response[pb.SnoozeReleaseResponse], error) {
	sn, err := s.b.SnoozeRelease(ctx, req.Msg.GetRepo(), int(req.Msg.GetDays()))
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(&pb.SnoozeReleaseResponse{Repo: sn.Repo, Until: ts(sn.Until), Latest: sn.Latest}), nil
}

// WrapUpRelease opens and enrolls a due release's wrap-up epic (#558).
// Owner only, as CutRelease: it opens issues in your name.
func (s *Server) WrapUpRelease(ctx context.Context, req *connect.Request[pb.WrapUpReleaseRequest]) (*connect.Response[pb.WrapUpReleaseResponse], error) {
	switch hub.Caller(ctx) {
	case hub.CallerOwner:
	case hub.CallerAgent:
		return nil, connect.NewError(connect.CodePermissionDenied, hub.ErrAgentRelease)
	default:
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("no caller this hub verified: only the owner may open a wrap-up epic"))
	}
	ref, err := s.b.WrapUpRelease(ctx, req.Msg.GetCaseId())
	if err != nil && ref == "" {
		return nil, toConnect(err)
	}
	out := &pb.WrapUpReleaseResponse{Epic: ref}
	if err != nil {
		out.Note = err.Error()
	}
	return connect.NewResponse(out), nil
}

// ApproveReleaseRun gives the deployment review a release run waits on
// (#829). Owner only, as CutRelease: the agent token is refused here as
// well as at its partition, and an unvouched caller fails closed.
func (s *Server) ApproveReleaseRun(ctx context.Context, req *connect.Request[pb.ApproveReleaseRunRequest]) (*connect.Response[pb.ApproveReleaseRunResponse], error) {
	w, err := s.reviewRelease(ctx, req.Msg.GetRepo(), req.Msg.GetRunId(), true)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.ApproveReleaseRunResponse{Run: WaitingToPB(w)}), nil
}

// RejectReleaseRun rejects the deployment review a release run waits on
// (#829). Owner only, as ApproveReleaseRun.
func (s *Server) RejectReleaseRun(ctx context.Context, req *connect.Request[pb.RejectReleaseRunRequest]) (*connect.Response[pb.RejectReleaseRunResponse], error) {
	w, err := s.reviewRelease(ctx, req.Msg.GetRepo(), req.Msg.GetRunId(), false)
	if err != nil {
		return nil, err
	}
	return connect.NewResponse(&pb.RejectReleaseRunResponse{Run: WaitingToPB(w)}), nil
}

// reviewRelease lets only the vouched owner review a release run.
func (s *Server) reviewRelease(ctx context.Context, repo string, runID int64, approve bool) (releases.Waiting, error) {
	switch hub.Caller(ctx) {
	case hub.CallerOwner:
	case hub.CallerAgent:
		return releases.Waiting{}, connect.NewError(connect.CodePermissionDenied, hub.ErrAgentRelease)
	default:
		return releases.Waiting{}, connect.NewError(connect.CodePermissionDenied, errors.New("no caller this hub verified: only the owner may approve or reject a release"))
	}
	w, err := s.b.ReviewRelease(ctx, repo, runID, approve)
	if err != nil {
		return w, toConnect(err)
	}
	return w, nil
}

// CutRelease runs a repo's release workflow (#549). Like the case
// actions, only a caller the listener vouched for as the owner gets
// through: the agent token is refused here as well as at its partition,
// and an unvouched caller fails closed.
func (s *Server) CutRelease(ctx context.Context, req *connect.Request[pb.CutReleaseRequest]) (*connect.Response[pb.CutReleaseResponse], error) {
	switch hub.Caller(ctx) {
	case hub.CallerOwner:
	case hub.CallerAgent:
		return nil, connect.NewError(connect.CodePermissionDenied, hub.ErrAgentRelease)
	default:
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("no caller this hub verified: only the owner may cut a release"))
	}
	res, err := s.b.CutRelease(ctx, req.Msg.GetRepo(), req.Msg.GetTag(), req.Msg.GetHead(), req.Msg.GetSha())
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(CutResultToPB(res)), nil
}

// ListDecisions reads the durable decision log (#1032, specs/258): every
// settled case's record, newest first inside the request's window. Thin
// by design (AP-002), like the reads it matches: the dispatcher owns the
// log and the filtering semantics (T013), so the handler only translates —
// the request into the one Filter every reader reduces to (FR-014), the
// page back into the response — and never resolves the filter itself: the
// terms cross as given, a repo and a case id that disagree included,
// because the empty set they select is the reader's answer, never an
// error here (research.md Decision 7). The bounds verdict the reader
// raises, ErrBadFilter, takes INVALID_ARGUMENT through toConnect, the
// code a malformed case id takes. Reading asks for no dispatch ownership
// — a hub that follows another serves the owner's log as-is, the follower
// read Snapshot serves (FR-013) — so no caller gate stands here: the
// listener's own boundary decides who may ask, and the agent partition
// carries the procedure as a read (lan.go).
func (s *Server) ListDecisions(ctx context.Context, req *connect.Request[pb.ListDecisionsRequest]) (*connect.Response[pb.ListDecisionsResponse], error) {
	page, err := s.b.ListDecisions(ctx, FilterFromPB(req.Msg))
	if err != nil {
		return nil, toConnect(err)
	}
	return connect.NewResponse(ListDecisionsResponseToPB(page.Entries, page.Total, page.Warnings)), nil
}

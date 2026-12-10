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
	"github.com/jflowers/gh-hud/internal/slacknotify"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// Server serves a hub.Backend as the HubService.
type Server struct {
	b hub.Backend
}

var _ ghhudv1connect.HubServiceHandler = (*Server)(nil)

// notifierMuter is a backend that can stop posting its own notifications
// while a client shows them natively (*hub.Hub).
type notifierMuter interface {
	MuteNotifier() (release func())
}

// NewHandler returns the HubService's path prefix and its HTTP handler.
func NewHandler(b hub.Backend, opts ...connect.HandlerOption) (string, http.Handler) {
	return ghhudv1connect.NewHubServiceHandler(&Server{b: b}, opts...)
}

// toConnect gives hub errors a code a client can act on. The message is
// the hub's own, so a client can show it as is.
func toConnect(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, hub.ErrNoDispatch), errors.Is(err, hub.ErrNoFleet), errors.Is(err, hub.ErrNoToolkit), errors.Is(err, toolkit.ErrCantFix), errors.Is(err, hub.ErrNoRestart),
		errors.Is(err, slacknotify.ErrOff):
		return connect.NewError(connect.CodeFailedPrecondition, err)
	case errors.Is(err, model.ErrBadRef):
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
	var last []byte
	sent := false
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-quiet.C:
			if !sent {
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
			p := SnapshotToPB(snap)
			key, err := contentKey(p)
			if err != nil {
				return connect.NewError(connect.CodeInternal, err)
			}
			if sent && bytes.Equal(key, last) {
				continue
			}
			last, sent = key, true
			if err := send(&pb.SubscribeResponse{Msg: &pb.SubscribeResponse_Snapshot{Snapshot: p}}); err != nil {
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

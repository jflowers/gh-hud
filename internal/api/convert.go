// Package api puts hub.Backend on the wire: Connect-RPC (proto in
// proto/ghhud/v1) served from a hub, and a client that is itself a
// hub.Backend, so the TUI works the same against a hub in another
// process.
package api

import (
	"errors"
	"math"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
	"github.com/jflowers/gh-hud/internal/slacknotify"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// Conversions between the hub's Go types and the wire types, both ways.
// TestRoundTrip fills every field of the Go types and checks they survive
// Go → wire → Go, so a field added in Go without a wire mapping fails it.
//
// Zero times and nil slices and maps stay zero and nil. Enums whose Go
// zero value means something (model.Kind, model.CIState, hub.EventKind,
// hub.AlertType) go on the wire as Go value + 1, keeping 0 for the proto
// UNSPECIFIED value.

func ts(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t)
}

func fromTS(t *timestamppb.Timestamp) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.AsTime()
}

func tsPtr(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}
	return timestamppb.New(*t)
}

func fromTSPtr(t *timestamppb.Timestamp) *time.Time {
	if t == nil {
		return nil
	}
	v := t.AsTime()
	return &v
}

func dur(d time.Duration) *durationpb.Duration {
	if d == 0 {
		return nil
	}
	return durationpb.New(d)
}

func fromDur(d *durationpb.Duration) time.Duration {
	if d == nil {
		return 0
	}
	return d.AsDuration()
}

// mapSlice converts a slice element-wise, keeping nil (and empty) as nil.
func mapSlice[T, U any](in []T, f func(T) U) []U {
	if len(in) == 0 {
		return nil
	}
	out := make([]U, len(in))
	for i, v := range in {
		out[i] = f(v)
	}
	return out
}

func strs(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	return append([]string(nil), in...)
}

// ---------------------------------------------------------------------------
// snapshot

// SnapshotToPB converts a hub snapshot for the wire.
func SnapshotToPB(s hub.Snapshot) *pb.Snapshot {
	out := &pb.Snapshot{
		Seq:               s.Seq,
		FetchedAt:         ts(s.FetchedAt),
		Fetching:          s.Fetching,
		FetchError:        s.FetchErr,
		Dispatch:          s.Dispatch,
		Follower:          s.Follower,
		Sessions:          mapSlice(s.Sessions, SessionToPB),
		Runs:              mapSlice(s.Runs, RunToPB),
		Usage:             mapSlice(s.Usage, usageToPB),
		AgentsAt:          ts(s.AgentsAt),
		Plan:              mapSlice(s.Plan, planRowToPB),
		Queue:             mapSlice(s.Queue, queueEntryToPB),
		Cases:             mapSlice(s.Cases, caseToPB),
		Epics:             mapSlice(s.Epics, epicToPB),
		ConfigWarnings:    s.ConfigWarnings,
		Nudge:             s.Nudge,
		Workspaces:        mapSlice(s.Workspaces, checkoutToPB),
		WorkspacesAt:      ts(s.WorkspacesAt),
		WorkspacesLoading: s.WorkspacesLoading,
		CheckoutHistory:   mapSlice(s.CheckoutHistory, checkoutEventToPB),
		CommentHistory:    mapSlice(s.CommentHistory, CommentEventToPB),
		WrappingUpRepos:   s.WrappingUp,
		ObjectionWindows:  mapSlice(s.ObjectionWindows, objectionWindowToPB),
	}
	// The hub vouches the brake's state outright (FR-024): presence
	// tells a client this hub knows the brake at all, and an older
	// hub's absence reads as running.
	paused := s.DelegationPaused
	out.DelegationPause = &paused
	if s.Res != nil {
		out.Result = fetchResultToPB(s.Res)
	}
	if len(s.Stages) > 0 {
		out.Stages = make(map[string]*pb.Stage, len(s.Stages))
		for url, st := range s.Stages {
			out.Stages[url] = stageToPB(st)
		}
	}
	if s.Toolkit != nil {
		out.Toolkit = toolkitToPB(*s.Toolkit)
	}
	if s.Releases != nil {
		out.Releases = releasesToPB(*s.Releases)
	}
	if s.Fleet != nil {
		out.Fleet = fleetToPB(*s.Fleet)
	}
	return out
}

// SnapshotFromPB converts a wire snapshot back.
func SnapshotFromPB(p *pb.Snapshot) hub.Snapshot {
	s := hub.Snapshot{
		Seq:               p.GetSeq(),
		FetchedAt:         fromTS(p.GetFetchedAt()),
		Fetching:          p.GetFetching(),
		FetchErr:          p.GetFetchError(),
		Dispatch:          p.GetDispatch(),
		Follower:          p.GetFollower(),
		Sessions:          mapSlice(p.GetSessions(), SessionFromPB),
		Runs:              mapSlice(p.GetRuns(), RunFromPB),
		Usage:             mapSlice(p.GetUsage(), usageFromPB),
		AgentsAt:          fromTS(p.GetAgentsAt()),
		Plan:              mapSlice(p.GetPlan(), planRowFromPB),
		Queue:             mapSlice(p.GetQueue(), queueEntryFromPB),
		Cases:             mapSlice(p.GetCases(), caseFromPB),
		Epics:             mapSlice(p.GetEpics(), epicFromPB),
		ConfigWarnings:    p.GetConfigWarnings(),
		Nudge:             p.GetNudge(),
		Workspaces:        mapSlice(p.GetWorkspaces(), checkoutFromPB),
		WorkspacesAt:      fromTS(p.GetWorkspacesAt()),
		WorkspacesLoading: p.GetWorkspacesLoading(),
		CheckoutHistory:   mapSlice(p.GetCheckoutHistory(), checkoutEventFromPB),
		CommentHistory:    mapSlice(p.GetCommentHistory(), CommentEventFromPB),
		WrappingUp:        p.GetWrappingUpRepos(),
		ObjectionWindows:  mapSlice(p.GetObjectionWindows(), objectionWindowFromPB),
		DelegationPaused:  p.GetDelegationPause(),
	}
	if p.GetResult() != nil {
		s.Res = fetchResultFromPB(p.GetResult())
	}
	if len(p.GetStages()) > 0 {
		s.Stages = make(map[string]dispatch.Stage, len(p.GetStages()))
		for url, st := range p.GetStages() {
			s.Stages[url] = stageFromPB(st)
		}
	}
	if p.GetToolkit() != nil {
		t := toolkitFromPB(p.GetToolkit())
		s.Toolkit = &t
	}
	if p.GetReleases() != nil {
		r := releasesFromPB(p.GetReleases())
		s.Releases = &r
	}
	if p.GetFleet() != nil {
		f := fleetFromPB(p.GetFleet())
		s.Fleet = &f
	}
	return s
}

// objectionWindowToPB and objectionWindowFromPB carry the open hold whole
// (specs/259): every field the record keeps, so the id the supervisor CLI
// takes and the state words the state file pins survive the wire. Only
// open windows ride the snapshot — the conversion maps what it is handed
// and filters nothing, keeping it the same mapping a future surface can
// reuse for the settled records.
func objectionWindowToPB(w dispatch.ObjectionWindow) *pb.ObjectionWindow {
	return &pb.ObjectionWindow{
		Id:              w.ID,
		EpicRef:         w.EpicRef,
		Repo:            w.Repo,
		PlanHash:        w.PlanHash,
		OpenedAt:        ts(w.OpenedAt),
		CountedDuration: dur(w.CountedDuration),
		State:           string(w.State),
		TzFallbackUtc:   w.TZFallbackUTC,
		BankedCount:     dur(w.BankedCount),
		CountFrom:       tsPtr(w.CountFrom),
		FrozenAt:        tsPtr(w.FrozenAt),
		Decision:        w.Decision,
	}
}

func objectionWindowFromPB(p *pb.ObjectionWindow) dispatch.ObjectionWindow {
	return dispatch.ObjectionWindow{
		ID:              p.GetId(),
		EpicRef:         p.GetEpicRef(),
		Repo:            p.GetRepo(),
		PlanHash:        p.GetPlanHash(),
		OpenedAt:        fromTS(p.GetOpenedAt()),
		CountedDuration: fromDur(p.GetCountedDuration()),
		State:           dispatch.WindowState(p.GetState()),
		TZFallbackUTC:   p.GetTzFallbackUtc(),
		BankedCount:     fromDur(p.GetBankedCount()),
		CountFrom:       fromTSPtr(p.GetCountFrom()),
		FrozenAt:        fromTSPtr(p.GetFrozenAt()),
		Decision:        p.GetDecision(),
	}
}

func fetchResultToPB(r *model.FetchResult) *pb.FetchResult {
	return &pb.FetchResult{
		Items: mapSlice(r.Items, ItemToPB),
		Errors: mapSlice(r.Errors, func(e model.SectionError) *pb.SectionError {
			msg := ""
			if e.Err != nil {
				msg = e.Err.Error()
			}
			return &pb.SectionError{Section: e.Section, Message: msg}
		}),
		CutShort: mapSlice(r.CutShort, func(c model.SectionCut) *pb.SectionCut {
			return &pb.SectionCut{Section: c.Section, Shown: int64(c.Shown), Total: int64(c.Total)}
		}),
		Took:      dur(r.Took),
		FetchedAt: ts(r.FetchedAt),
		User:      r.User,
	}
}

func fetchResultFromPB(p *pb.FetchResult) *model.FetchResult {
	return &model.FetchResult{
		Items: mapSlice(p.GetItems(), ItemFromPB),
		Errors: mapSlice(p.GetErrors(), func(e *pb.SectionError) model.SectionError {
			return model.SectionError{Section: e.GetSection(), Err: errors.New(e.GetMessage())}
		}),
		CutShort: mapSlice(p.GetCutShort(), func(c *pb.SectionCut) model.SectionCut {
			return model.SectionCut{Section: c.GetSection(), Shown: int(c.GetShown()), Total: int(c.GetTotal())}
		}),
		Took:      fromDur(p.GetTook()),
		FetchedAt: fromTS(p.GetFetchedAt()),
		User:      p.GetUser(),
	}
}

// ---------------------------------------------------------------------------
// items

// ItemToPB converts a dashboard item for the wire.
func ItemToPB(it model.Item) *pb.Item {
	return &pb.Item{
		Kind:              pb.ItemKind(it.Kind) + 1,
		Categories:        uint32(it.Cats),
		Url:               it.URL,
		Repo:              it.Repo,
		Num:               int64(it.Num),
		Title:             it.Title,
		Author:            it.Author,
		Draft:             it.Draft,
		CreatedAt:         ts(it.CreatedAt),
		UpdatedAt:         ts(it.UpdatedAt),
		Ci:                pb.CIState(it.CI) + 1,
		Codecov:           pb.CIState(it.CC) + 1,
		Review:            it.Review,
		BotReview:         it.Bot,
		Merge:             it.Merge,
		RebaseConflict:    it.RebaseConflict,
		Threads:           int64(it.Thread),
		BotThreads:        int64(it.BotThread),
		ThreadsMore:       it.ThreadsMore,
		ThreadsOpen:       int64(it.ThreadOpen),
		BotThreadsOpen:    int64(it.BotThreadOpen),
		BotChanges:        it.BotChanges,
		ThreadsRequired:   it.ThreadsRequired,
		DoneThreads:       it.DoneThreads,
		NeedsHumanThreads: it.NeedsHumanThreads,
		ReviewReplyStamp:  it.ReviewReplyStamp,
		LastActor:         it.LastActor,
		WaitingOn:         it.WaitingOn,
		Tagged:            it.Tagged,
		OtherApproved:     it.OtherAppr,
		MyApproval:        it.MyAppr,
		BotReviewDue:      it.BotReviewDue,
		Reasons:           strs(it.Reasons),
		NodeId:            it.NodeID,
		HeadOid:           it.HeadOID,
		MergeState:        it.MergeState,
		ReviewDecision:    it.ReviewDecision,
		RequiredReviews:   int64(it.RequiredReviews),
		AutoMergeOn:       it.AutoMergeOn,
		AutoMergeBy:       it.AutoMergeBy,
		AutoMergeAllowed:  it.AutoMergeAllowed,
		MergeQueue:        it.MergeQueue,
		QueueMethod:       it.QueueMethod,
		InMergeQueue:      it.InMergeQueue,
		QueuePosition:     int64(it.QueuePosition),
		QueueLeft:         it.QueueLeft,
		Labels:            strs(it.Labels),
		FailingChecks:     strs(it.FailingChecks),
		CancelledChecks:   strs(it.CancelledChecks),
		ChecksRequired:    it.ChecksRequired,
		RequiredFails:     strs(it.RequiredFails),
		RequiredCi:        pb.CIState(it.RequiredCI) + 1,
		MissingChecks:     strs(it.MissingChecks),
		ChecksRunning:     int64(it.ChecksRunning),
		MyChangesAt:       it.MyChangesAt,
		MyApprovedAt:      it.MyApprovedAt,
		BaseFailing:       strs(it.BaseFailing),
		BasePassing:       strs(it.BasePassing),
		BaseOid:           it.BaseOID,
		Size:              int64(it.Size),
		Files:             strs(it.Files),
		HeadBranch:        it.HeadBranch,
		BaseBranch:        it.BaseBranch,
		RunBranch:         it.RunBranch,
		RunEvent:          it.RunEvent,
		Fork:              it.Fork,
		AuthorBot:         it.AuthorBot,
		AuthorAssociation: it.AuthorAssoc,
		RanChecks:         strs(it.RanChecks),
		Reviews: mapSlice(it.Reviews, func(r model.Review) *pb.ItemReview {
			return &pb.ItemReview{Author: r.Author, State: r.State, Commit: r.Commit}
		}),
		Comments: mapSlice(it.Comments, func(c model.Comment) *pb.ItemComment {
			return &pb.ItemComment{Author: c.Author, At: ts(c.At)}
		}),
		ReviewAsk: reviewAskToPB(it.ReviewAsk),
	}
}

func reviewAskToPB(a *model.ReviewAsk) *pb.ItemReviewAsk {
	if a == nil {
		return nil
	}
	return &pb.ItemReviewAsk{By: a.By, Role: a.Role, At: ts(a.At), Url: a.URL, Requested: a.Requested}
}

func reviewAskFromPB(p *pb.ItemReviewAsk) *model.ReviewAsk {
	if p == nil {
		return nil
	}
	return &model.ReviewAsk{By: p.GetBy(), Role: p.GetRole(), At: fromTS(p.GetAt()), URL: p.GetUrl(), Requested: p.GetRequested()}
}

// enumFromPB undoes the +1 offset (an unspecified value reads as zero).
func enumFromPB[T ~uint8, P ~int32](p P) T {
	if p <= 0 {
		return 0
	}
	return T(p - 1)
}

// ItemFromPB converts a wire item back.
func ItemFromPB(p *pb.Item) model.Item {
	return model.Item{
		Kind:              enumFromPB[model.Kind](p.GetKind()),
		Cats:              model.Cats(p.GetCategories() & 0xff), //nolint:gosec // an 8-bit mask, masked
		URL:               p.GetUrl(),
		Repo:              p.GetRepo(),
		Num:               int(p.GetNum()),
		Title:             p.GetTitle(),
		Author:            p.GetAuthor(),
		Draft:             p.GetDraft(),
		CreatedAt:         fromTS(p.GetCreatedAt()),
		UpdatedAt:         fromTS(p.GetUpdatedAt()),
		CI:                enumFromPB[model.CIState](p.GetCi()),
		CC:                enumFromPB[model.CIState](p.GetCodecov()),
		Review:            p.GetReview(),
		Bot:               p.GetBotReview(),
		Merge:             p.GetMerge(),
		RebaseConflict:    p.GetRebaseConflict(),
		Thread:            int(p.GetThreads()),
		BotThread:         int(p.GetBotThreads()),
		ThreadOpen:        int(p.GetThreadsOpen()),
		BotThreadOpen:     int(p.GetBotThreadsOpen()),
		BotChanges:        p.GetBotChanges(),
		ThreadsRequired:   p.GetThreadsRequired(),
		DoneThreads:       p.GetDoneThreads(),
		NeedsHumanThreads: p.GetNeedsHumanThreads(),
		ThreadsMore:       p.GetThreadsMore(),
		ReviewReplyStamp:  p.GetReviewReplyStamp(),
		LastActor:         p.GetLastActor(),
		WaitingOn:         p.GetWaitingOn(),
		Tagged:            p.GetTagged(),
		OtherAppr:         p.GetOtherApproved(),
		MyAppr:            p.GetMyApproval(),
		BotReviewDue:      p.GetBotReviewDue(),
		Reasons:           strs(p.GetReasons()),
		NodeID:            p.GetNodeId(),
		HeadOID:           p.GetHeadOid(),
		MergeState:        p.GetMergeState(),
		ReviewDecision:    p.GetReviewDecision(),
		RequiredReviews:   int(p.GetRequiredReviews()),
		AutoMergeOn:       p.GetAutoMergeOn(),
		AutoMergeBy:       p.GetAutoMergeBy(),
		AutoMergeAllowed:  p.GetAutoMergeAllowed(),
		MergeQueue:        p.GetMergeQueue(),
		QueueMethod:       p.GetQueueMethod(),
		InMergeQueue:      p.GetInMergeQueue(),
		QueuePosition:     int(p.GetQueuePosition()),
		QueueLeft:         p.GetQueueLeft(),
		Labels:            strs(p.GetLabels()),
		FailingChecks:     strs(p.GetFailingChecks()),
		CancelledChecks:   strs(p.GetCancelledChecks()),
		ChecksRequired:    p.GetChecksRequired(),
		RequiredFails:     strs(p.GetRequiredFails()),
		RequiredCI:        enumFromPB[model.CIState](p.GetRequiredCi()),
		MissingChecks:     strs(p.GetMissingChecks()),
		ChecksRunning:     int(p.GetChecksRunning()),
		MyChangesAt:       p.GetMyChangesAt(),
		MyApprovedAt:      p.GetMyApprovedAt(),
		BaseFailing:       strs(p.GetBaseFailing()),
		BasePassing:       strs(p.GetBasePassing()),
		BaseOID:           p.GetBaseOid(),
		Size:              int(p.GetSize()),
		Files:             strs(p.GetFiles()),
		HeadBranch:        p.GetHeadBranch(),
		BaseBranch:        p.GetBaseBranch(),
		RunBranch:         p.GetRunBranch(),
		RunEvent:          p.GetRunEvent(),
		Fork:              p.GetFork(),
		AuthorBot:         p.GetAuthorBot(),
		AuthorAssoc:       p.GetAuthorAssociation(),
		RanChecks:         strs(p.GetRanChecks()),
		Reviews: mapSlice(p.GetReviews(), func(r *pb.ItemReview) model.Review {
			return model.Review{Author: r.GetAuthor(), State: r.GetState(), Commit: r.GetCommit()}
		}),
		Comments: mapSlice(p.GetComments(), func(c *pb.ItemComment) model.Comment {
			return model.Comment{Author: c.GetAuthor(), At: fromTS(c.GetAt())}
		}),
		ReviewAsk: reviewAskFromPB(p.GetReviewAsk()),
	}
}

// ---------------------------------------------------------------------------
// agents

// SessionToPB converts an agent session for the wire.
func SessionToPB(s dispatch.Session) *pb.Session {
	return &pb.Session{
		Id:           s.ID,
		Title:        s.Title,
		Directory:    s.Directory,
		UpdatedAt:    ts(s.UpdatedAt),
		Running:      s.Running,
		Failed:       s.Failed,
		Unknown:      s.Unknown,
		Note:         s.Note,
		Task:         string(s.Task),
		Log:          s.Log,
		Workspace:    s.Workspace,
		Ref:          s.Ref,
		Machine:      s.Machine,
		State:        s.State,
		PaneId:       s.PaneID,
		WsId:         s.WSID,
		Blocked:      s.Blocked,
		BlockedSince: ts(s.BlockedSince),
		RunId:        s.RunID,
	}
}

// SessionFromPB converts a wire session back.
func SessionFromPB(p *pb.Session) dispatch.Session {
	return dispatch.Session{
		ID:           p.GetId(),
		Title:        p.GetTitle(),
		Directory:    p.GetDirectory(),
		UpdatedAt:    fromTS(p.GetUpdatedAt()),
		Running:      p.GetRunning(),
		Failed:       p.GetFailed(),
		Unknown:      p.GetUnknown(),
		Note:         p.GetNote(),
		Task:         dispatch.Task(p.GetTask()),
		Log:          p.GetLog(),
		Workspace:    p.GetWorkspace(),
		Ref:          p.GetRef(),
		Machine:      p.GetMachine(),
		State:        p.GetState(),
		PaneID:       p.GetPaneId(),
		WSID:         p.GetWsId(),
		Blocked:      p.GetBlocked(),
		BlockedSince: fromTS(p.GetBlockedSince()),
		RunID:        p.GetRunId(),
	}
}

// RunToPB converts a dispatch run for the wire.
func RunToPB(r dispatch.Run) *pb.Run {
	return &pb.Run{
		Id:                  r.ID,
		Task:                string(r.Task),
		Ref:                 r.Ref,
		Repo:                r.Repo,
		Num:                 int64(r.Num),
		Machine:             r.Machine,
		Workspace:           r.Workspace,
		Dir:                 r.Dir,
		Status:              string(r.Status),
		Auto:                r.Auto,
		StartedAt:           ts(r.StartedAt),
		FinishedAt:          tsPtr(r.FinishedAt),
		SessionId:           r.SessionID,
		PaneId:              r.PaneID,
		WsId:                r.WSID,
		Log:                 r.Log,
		Reason:              r.Reason,
		Summary:             r.Summary,
		Left:                strs(r.Left),
		Pushed:              strs(r.Pushed),
		Branch:              r.Branch,
		Cleaned:             r.Cleaned,
		Fingerprint:         r.Fingerprint,
		HumanNeeded:         r.HumanNeeded,
		Moot:                r.Moot,
		IndexHealth:         r.IndexHealth,
		Opencode:            r.Opencode,
		Agent:               r.Agent,
		Arm:                 r.Arm,
		Ripwire:             r.Ripwire,
		LegendSeen:          r.LegendSeen,
		Usage:               runUsageToPB(r.Usage),
		Trial:               trialToPB(r.Trial),
		Harness:             r.Harness,
		Model:               r.Model,
		Result:              r.Result,
		Pr:                  int64(r.PR),
		EndHead:             r.EndHead,
		Round:               int64(r.Round),
		DispatchCorrelation: r.DispatchCorrelation,
		Epic:                r.Epic,
		Pipeline:            r.Pipeline,
		PipelineReason:      r.PipelineReason,
		Prompt:              r.Prompt,
		PieceVerdict:        r.PieceVerdict,
		PieceVerdictWhy:     r.PieceVerdictWhy,
		Finding:             findingToPB(r.Finding),
		FindingNote:         r.FindingNote,
		FindingPending:      r.FindingPending,
	}
}

// RunFromPB converts a wire run back.
func RunFromPB(p *pb.Run) dispatch.Run {
	return dispatch.Run{
		ID:                  p.GetId(),
		Task:                dispatch.Task(p.GetTask()),
		Ref:                 p.GetRef(),
		Repo:                p.GetRepo(),
		Num:                 int(p.GetNum()),
		Machine:             p.GetMachine(),
		Workspace:           p.GetWorkspace(),
		Dir:                 p.GetDir(),
		Status:              dispatch.RunStatus(p.GetStatus()),
		Auto:                p.GetAuto(),
		StartedAt:           fromTS(p.GetStartedAt()),
		FinishedAt:          fromTSPtr(p.GetFinishedAt()),
		SessionID:           p.GetSessionId(),
		PaneID:              p.GetPaneId(),
		WSID:                p.GetWsId(),
		Log:                 p.GetLog(),
		Reason:              p.GetReason(),
		Summary:             p.GetSummary(),
		Left:                strs(p.GetLeft()),
		Pushed:              strs(p.GetPushed()),
		Branch:              p.GetBranch(),
		Cleaned:             p.GetCleaned(),
		Fingerprint:         p.GetFingerprint(),
		HumanNeeded:         p.GetHumanNeeded(),
		Moot:                p.GetMoot(),
		IndexHealth:         p.GetIndexHealth(),
		Opencode:            p.GetOpencode(),
		Agent:               p.GetAgent(),
		Arm:                 p.GetArm(),
		Ripwire:             p.GetRipwire(),
		LegendSeen:          p.GetLegendSeen(),
		Usage:               runUsageFromPB(p.GetUsage()),
		Trial:               trialFromPB(p.GetTrial()),
		Harness:             p.GetHarness(),
		Model:               p.GetModel(),
		Result:              p.GetResult(),
		PR:                  int(p.GetPr()),
		EndHead:             p.GetEndHead(),
		Round:               int(p.GetRound()),
		DispatchCorrelation: p.GetDispatchCorrelation(),
		Epic:                p.GetEpic(),
		Pipeline:            p.GetPipeline(),
		PipelineReason:      p.GetPipelineReason(),
		Prompt:              p.GetPrompt(),
		PieceVerdict:        p.GetPieceVerdict(),
		PieceVerdictWhy:     p.GetPieceVerdictWhy(),
		Finding:             findingFromPB(p.GetFinding()),
		FindingNote:         p.GetFindingNote(),
		FindingPending:      p.GetFindingPending(),
	}
}

func findingToPB(f *dispatch.Finding) *pb.Finding {
	if f == nil {
		return nil
	}
	return &pb.Finding{Kind: string(f.Kind), Check: f.Check, Pr: int64(f.PR), Why: f.Why, By: f.By,
		Head: f.Facts.Head, Base: f.Facts.Base, Checks: strs(f.Facts.Checks)}
}

func findingFromPB(p *pb.Finding) *dispatch.Finding {
	if p == nil {
		return nil
	}
	return &dispatch.Finding{Kind: dispatch.FindingKind(p.GetKind()), Check: p.GetCheck(), PR: int(p.GetPr()), Why: p.GetWhy(), By: p.GetBy(),
		Facts: dispatch.FindingBasis{Head: p.GetHead(), Base: p.GetBase(), Checks: strs(p.GetChecks())}}
}

func usageToPB(u dispatch.MachineUsage) *pb.MachineUsage {
	return &pb.MachineUsage{Name: u.Name, Used: int64(u.Used), Max: int64(u.Max), Ok: u.OK, Opencode: u.Opencode, Role: u.Role, Off: u.Off}
}

func usageFromPB(p *pb.MachineUsage) dispatch.MachineUsage {
	return dispatch.MachineUsage{Name: p.GetName(), Used: int(p.GetUsed()), Max: int(p.GetMax()), OK: p.GetOk(), Opencode: p.GetOpencode(), Role: p.GetRole(), Off: p.GetOff()}
}

// ---------------------------------------------------------------------------
// pipeline and queue

func stageToPB(s dispatch.Stage) *pb.Stage {
	return &pb.Stage{Kind: string(s.Kind), Task: string(s.Task), Reason: s.Reason}
}

func stageFromPB(p *pb.Stage) dispatch.Stage {
	return dispatch.Stage{Kind: dispatch.StageKind(p.GetKind()), Task: dispatch.Task(p.GetTask()), Reason: p.GetReason()}
}

func planRowToPB(r dispatch.PlanRow) *pb.PlanRow {
	return &pb.PlanRow{
		Item:           ItemToPB(r.Item),
		Task:           string(r.Task),
		Stage:          stageToPB(r.Stage),
		Queued:         int64(r.Queued),
		Note:           r.Note,
		Missing:        r.Missing,
		Epic:           r.Epic,
		Rule:           r.Rule,
		Expires:        ts(r.Expires),
		Pipeline:       r.Pipeline,
		PipelineReason: r.PipelineReason,
	}
}

func planRowFromPB(p *pb.PlanRow) dispatch.PlanRow {
	r := dispatch.PlanRow{
		Task:           dispatch.Task(p.GetTask()),
		Queued:         int(p.GetQueued()),
		Note:           p.GetNote(),
		Missing:        p.GetMissing(),
		Epic:           p.GetEpic(),
		Rule:           p.GetRule(),
		Expires:        fromTS(p.GetExpires()),
		Pipeline:       p.GetPipeline(),
		PipelineReason: p.GetPipelineReason(),
	}
	if p.GetItem() != nil {
		r.Item = ItemFromPB(p.GetItem())
	}
	if p.GetStage() != nil {
		r.Stage = stageFromPB(p.GetStage())
	}
	return r
}

func caseToPB(c dispatch.Case) *pb.Case {
	out := &pb.Case{Id: c.ID, Kind: string(c.Kind), Repo: c.Repo, Check: c.Check, Pr: int64(c.PR),
		Facts: factsToPB(c.CaseFacts), Supervising: c.Supervising, Note: c.Note,
		Waiting: c.Waiting, WaitReason: c.WaitReason, WaitCode: c.WaitCode, WaitKind: c.WaitKind,
		WaitRetryAt: ts(c.WaitRetryAt), CouncilVerdict: councilVerdictToPB(c.CouncilVerdict)}
	if c.Decision != nil {
		out.Decision = decisionToPB(*c.Decision)
	}
	if c.Proposal != nil {
		out.Proposal = proposalToPB(*c.Proposal)
	}
	return out
}

func caseFromPB(p *pb.Case) dispatch.Case {
	c := dispatch.Case{ID: p.GetId(), Kind: dispatch.CaseKind(p.GetKind()), Repo: p.GetRepo(), Check: p.GetCheck(), PR: int(p.GetPr()),
		CaseFacts: factsFromPB(p.GetFacts()), Supervising: p.GetSupervising(), Note: p.GetNote(),
		Waiting: p.GetWaiting(), WaitReason: p.GetWaitReason(), WaitCode: p.GetWaitCode(), WaitKind: p.GetWaitKind(),
		WaitRetryAt: fromTS(p.GetWaitRetryAt()), CouncilVerdict: councilVerdictFromPB(p.GetCouncilVerdict())}
	if p.GetDecision() != nil {
		d := decisionFromPB(p.GetDecision())
		c.Decision = &d
	}
	if p.GetProposal() != nil {
		pr := proposalFromPB(p.GetProposal())
		c.Proposal = &pr
	}
	return c
}

func factsToPB(f dispatch.CaseFacts) *pb.CaseFacts {
	return &pb.CaseFacts{Prs: mapSlice(f.PRs, func(n int) int64 { return int64(n) }), OnBase: f.OnBase, BaseOid: f.BaseOID, Stamp: f.Stamp}
}

func factsFromPB(p *pb.CaseFacts) dispatch.CaseFacts {
	return dispatch.CaseFacts{PRs: mapSlice(p.GetPrs(), func(n int64) int { return int(n) }), OnBase: p.GetOnBase(), BaseOID: p.GetBaseOid(), Stamp: p.GetStamp()}
}

// caseActionKindToPB is an action kind's wire value (contracts/hub-api.md);
// a kind this build doesn't know rides the enum's zero, the same value the
// package map this replaced answered on a miss — the closed enum's
// behavior, kept. It and caseActionKindFromPB are switches, not a shared
// table (CS-007 kept no mutable package state here), so adding a kind
// (FR-001's open extension) is now one line in each — and
// TestCaseActionKinds_RoundTripBothDirections pins the pair against each
// other, failing the build that lets the two directions drift.
func caseActionKindToPB(k dispatch.CaseActionKind) pb.CaseActionKind {
	switch k {
	case dispatch.CaseActionRerunWorkflow:
		return pb.CaseActionKind_CASE_ACTION_KIND_RERUN_WORKFLOW
	case dispatch.CaseActionRerunCheck:
		return pb.CaseActionKind_CASE_ACTION_KIND_RERUN_CHECK
	case dispatch.CaseActionReinspect:
		return pb.CaseActionKind_CASE_ACTION_KIND_REINSPECT
	case dispatch.CaseActionPostComment:
		return pb.CaseActionKind_CASE_ACTION_KIND_POST_COMMENT
	case dispatch.CaseActionNoopPush:
		return pb.CaseActionKind_CASE_ACTION_KIND_NOOP_PUSH
	case dispatch.CaseActionDispatch:
		return pb.CaseActionKind_CASE_ACTION_KIND_DISPATCH
	case dispatch.CaseActionRelease:
		return pb.CaseActionKind_CASE_ACTION_KIND_RELEASE
	case dispatch.CaseActionWrapUp:
		return pb.CaseActionKind_CASE_ACTION_KIND_WRAP_UP
	}
	return pb.CaseActionKind(0)
}

// caseActionKindFromPB is the kind a wire value means; "" when it isn't one
// this build knows, UNSPECIFIED included: a value ahead of this build reads
// as a kindless action that fails Validate, never a silent kind swap.
func caseActionKindFromPB(k pb.CaseActionKind) dispatch.CaseActionKind {
	switch k {
	case pb.CaseActionKind_CASE_ACTION_KIND_RERUN_WORKFLOW:
		return dispatch.CaseActionRerunWorkflow
	case pb.CaseActionKind_CASE_ACTION_KIND_RERUN_CHECK:
		return dispatch.CaseActionRerunCheck
	case pb.CaseActionKind_CASE_ACTION_KIND_REINSPECT:
		return dispatch.CaseActionReinspect
	case pb.CaseActionKind_CASE_ACTION_KIND_POST_COMMENT:
		return dispatch.CaseActionPostComment
	case pb.CaseActionKind_CASE_ACTION_KIND_NOOP_PUSH:
		return dispatch.CaseActionNoopPush
	case pb.CaseActionKind_CASE_ACTION_KIND_DISPATCH:
		return dispatch.CaseActionDispatch
	case pb.CaseActionKind_CASE_ACTION_KIND_RELEASE:
		return dispatch.CaseActionRelease
	case pb.CaseActionKind_CASE_ACTION_KIND_WRAP_UP:
		return dispatch.CaseActionWrapUp
	}
	return ""
}

func caseActionToPB(a dispatch.CaseAction) *pb.CaseAction {
	return &pb.CaseAction{
		Kind:      caseActionKindToPB(a.Kind),
		Label:     a.Label,
		Repo:      a.Repo,
		PrNumbers: a.PRNumbers, // int64 both sides, per data-model.md: no lossy conversion
		RunId:     a.RunID,
		JobName:   a.JobName,
		Comment:   a.Comment,
		Branch:    a.Branch,
		Check:     a.Check,
		Tag:       a.Tag,
	}
}

func caseActionFromPB(p *pb.CaseAction) dispatch.CaseAction {
	return dispatch.CaseAction{
		Kind:      caseActionKindFromPB(p.GetKind()),
		Label:     p.GetLabel(),
		Repo:      p.GetRepo(),
		PRNumbers: p.GetPrNumbers(),
		RunID:     p.GetRunId(),
		JobName:   p.GetJobName(),
		Comment:   p.GetComment(),
		Branch:    p.GetBranch(),
		Check:     p.GetCheck(),
		Tag:       p.GetTag(),
	}
}

func decisionToPB(d dispatch.Decision) *pb.Decision {
	return &pb.Decision{CaseId: d.Case, Kind: string(d.Kind), FixPr: int64(d.FixPR), Summary: d.Summary,
		Options: d.Options, By: d.By, Facts: factsToPB(d.Facts), Decided: ts(d.Decided), Replies: mapSlice(d.Replies, replyToPB), Command: d.Command,
		Actions: mapSlice(d.Actions, caseActionToPB)}
}

func replyToPB(r dispatch.Reply) *pb.ReviewReply {
	return &pb.ReviewReply{Thread: r.Thread, LastComment: r.LastComment, Path: r.Path, Line: int64(r.Line),
		Author: r.Author, Quote: r.Quote, Url: r.URL, Body: r.Body, Resolve: r.Resolve}
}

func replyFromPB(p *pb.ReviewReply) dispatch.Reply {
	return dispatch.Reply{Thread: p.GetThread(), LastComment: p.GetLastComment(), Path: p.GetPath(), Line: int(p.GetLine()),
		Author: p.GetAuthor(), Quote: p.GetQuote(), URL: p.GetUrl(), Body: p.GetBody(), Resolve: p.GetResolve()}
}

func decisionFromPB(p *pb.Decision) dispatch.Decision {
	return dispatch.Decision{Case: p.GetCaseId(), Kind: dispatch.DecisionKind(p.GetKind()), FixPR: int(p.GetFixPr()),
		Summary: p.GetSummary(), Options: p.GetOptions(), By: p.GetBy(), Facts: factsFromPB(p.GetFacts()), Decided: fromTS(p.GetDecided()),
		Replies: mapSlice(p.GetReplies(), replyFromPB), Command: p.GetCommand(), Actions: mapSlice(p.GetActions(), caseActionFromPB)}
}

// decisionToPBPtr converts an optional decision — the entry's applied —
// for the wire; nil, nothing applied, stays nil.
func decisionToPBPtr(d *dispatch.Decision) *pb.Decision {
	if d == nil {
		return nil
	}
	return decisionToPB(*d)
}

// decisionFromPBPtr converts an optional wire decision back; nil stays
// nil.
func decisionFromPBPtr(p *pb.Decision) *dispatch.Decision {
	if p == nil {
		return nil
	}
	dec := decisionFromPB(p)
	return &dec
}

func proposalToPB(p dispatch.Proposal) *pb.Proposal {
	return &pb.Proposal{Id: p.ID, Decision: decisionToPB(p.Decision), Status: string(p.Status), Created: ts(p.Created),
		NoAnswer: p.NoAnswer, Note: p.Note, Log: p.Log, Usage: runUsageToPB(p.Usage), Harness: p.Harness,
		CouncilVerdict: councilVerdictToPB(p.CouncilVerdict)}
}

func proposalFromPB(p *pb.Proposal) dispatch.Proposal {
	return dispatch.Proposal{ID: p.GetId(), Decision: decisionFromPB(p.GetDecision()), Status: dispatch.ProposalStatus(p.GetStatus()),
		Created: fromTS(p.GetCreated()), NoAnswer: p.GetNoAnswer(), Note: p.GetNote(), Log: p.GetLog(),
		Usage: runUsageFromPB(p.GetUsage()), Harness: p.GetHarness(),
		CouncilVerdict: councilVerdictFromPB(p.GetCouncilVerdict())}
}

// councilVerdictToPB converts the council's verdict over a proposal
// (supervisor-council FR-006); nil — no council was convened — stays
// nil, so an old hub's or client's empty state round-trips empty.
func councilVerdictToPB(v *dispatch.CouncilVerdict) *pb.CouncilVerdict {
	if v == nil {
		return nil
	}
	return &pb.CouncilVerdict{Kind: string(v.Kind), Choice: v.Choice, Summary: v.Summary}
}

// councilVerdictFromPB converts a wire verdict back; unset is nil.
func councilVerdictFromPB(p *pb.CouncilVerdict) *dispatch.CouncilVerdict {
	if p == nil {
		return nil
	}
	return &dispatch.CouncilVerdict{Kind: dispatch.CouncilVerdictKind(p.GetKind()), Choice: p.GetChoice(), Summary: p.GetSummary()}
}

func epicPlanToPB(p *epic.Plan) *pb.EpicPlan {
	if p == nil {
		return nil
	}
	return &pb.EpicPlan{Id: p.ID, Sources: p.Sources, Nodes: mapSlice(p.Nodes, epicNodeToPB), Rules: p.Rules,
		Skipped: p.Skipped, Created: ts(p.Created), BodyHash: p.BodyHash, Stale: p.Stale, SubIssues: p.SubIssues,
		Outcome: string(p.Outcome)}
}

func epicPlanFromPB(pp *pb.EpicPlan) *epic.Plan {
	if pp == nil {
		return nil
	}
	oc := epic.Outcome(pp.GetOutcome())
	if !epic.Valid(oc) {
		// The wire is validated, not trusted: an outcome that isn't one
		// of the three the epic package knows reads as merged — the
		// fail-safe the absent outcome already has (issue #1036,
		// FR-006) — never as a value a hub might act on.
		oc = epic.OutcomeMerged
	}
	return &epic.Plan{ID: pp.GetId(), Sources: pp.GetSources(), Nodes: mapSlice(pp.GetNodes(), epicNodeFromPB),
		Rules: pp.GetRules(), Skipped: pp.GetSkipped(), Created: fromTS(pp.GetCreated()), BodyHash: pp.GetBodyHash(), Stale: pp.GetStale(),
		SubIssues: pp.GetSubIssues(), Outcome: oc}
}

func epicToPB(e epic.Epic) *pb.Epic {
	out := &pb.Epic{Ref: e.Ref, Url: e.URL, Title: e.Title, Enrolled: ts(e.Enrolled), State: string(e.State),
		Error: e.Error, Approved: tsPtr(e.Approved), ApprovedPlan: e.ApprovedPlan, CheckedAt: ts(e.CheckedAt), Log: e.Log,
		Plan: epicPlanToPB(e.Plan), ApprovedSnapshot: epicPlanToPB(e.ApprovedSnapshot), Changes: e.Changes,
		StatusComment: e.StatusComment, StatusHash: e.StatusHash,
		Complete: tsPtr(e.Complete), Summary: e.Summary, SummaryComment: e.SummaryComment,
		Closed: tsPtr(e.Closed), ClosedNote: e.ClosedNote, Held: e.Held,
		Labels: strs(e.Labels), LabelsKnown: e.LabelsKnown,
		Pipeline: e.Pipeline, PipelineReason: e.PipelineReason,
		Runs: int64(e.Runs), RunBudget: int64(e.RunBudget),
		Replans: mapSlice(e.Replans, replanToPB), ApprovedAdds: strs(e.ApprovedAdds),
		PiecesDone: tsPtr(e.PiecesDone), WaitsOn: e.WaitsOn, WaitingSince: tsPtr(e.WaitingSince)}
	if r := e.Release; r != nil {
		out.Release = &pb.EpicRelease{Repo: r.Repo, Tag: r.Tag, Piece: r.Piece, Released: r.Released, Commented: r.Commented}
	}
	out.Reports = mapSlice(e.Reports, func(r epic.Report) *pb.EpicReport {
		return &pb.EpicReport{Piece: r.Piece, RunId: r.RunID, On: r.On, Status: r.Status, Finished: ts(r.Finished),
			Summary: r.Summary, Reason: r.Reason, Verdict: r.Verdict, Why: r.Why, Hint: r.Hint, Log: r.Log}
	})
	return out
}

func epicFromPB(p *pb.Epic) epic.Epic {
	e := epic.Epic{Ref: p.GetRef(), URL: p.GetUrl(), Title: p.GetTitle(), Enrolled: fromTS(p.GetEnrolled()),
		State: epic.State(p.GetState()), Error: p.GetError(), Approved: fromTSPtr(p.GetApproved()),
		ApprovedPlan: p.GetApprovedPlan(), CheckedAt: fromTS(p.GetCheckedAt()), Log: p.GetLog(),
		Plan: epicPlanFromPB(p.GetPlan()), ApprovedSnapshot: epicPlanFromPB(p.GetApprovedSnapshot()), Changes: p.GetChanges(),
		StatusComment: p.GetStatusComment(), StatusHash: p.GetStatusHash(),
		Complete: fromTSPtr(p.GetComplete()), Summary: p.GetSummary(), SummaryComment: p.GetSummaryComment(),
		Closed: fromTSPtr(p.GetClosed()), ClosedNote: p.GetClosedNote(), Held: p.GetHeld(),
		Labels: strs(p.GetLabels()), LabelsKnown: p.GetLabelsKnown(),
		Pipeline: p.GetPipeline(), PipelineReason: p.GetPipelineReason(),
		Runs: int(p.GetRuns()), RunBudget: int(p.GetRunBudget()),
		Replans: mapSlice(p.GetReplans(), replanFromPB), ApprovedAdds: strs(p.GetApprovedAdds()),
		Wait: epic.Wait{PiecesDone: fromTSPtr(p.GetPiecesDone()), WaitsOn: p.GetWaitsOn(), WaitingSince: fromTSPtr(p.GetWaitingSince())}}
	if r := p.GetRelease(); r != nil {
		e.Release = &epic.Release{Repo: r.GetRepo(), Tag: r.GetTag(), Piece: r.GetPiece(), Released: r.GetReleased(),
			Commented: r.GetCommented()}
	}
	e.Reports = mapSlice(p.GetReports(), func(r *pb.EpicReport) epic.Report {
		return epic.Report{Piece: r.GetPiece(), RunID: r.GetRunId(), On: r.GetOn(), Status: r.GetStatus(), Finished: fromTS(r.GetFinished()),
			Summary: r.GetSummary(), Reason: r.GetReason(), Verdict: r.GetVerdict(), Why: r.GetWhy(), Hint: r.GetHint(), Log: r.GetLog()}
	})
	return e
}

func epicNodeToPB(n epic.Node) *pb.EpicNode {
	return &pb.EpicNode{Ref: n.Ref, Title: n.Title, Phase: n.Phase, After: n.After, Gate: n.Gate, Source: n.Source,
		State: string(n.State), Note: n.Note, Pr: int64(n.PR), Cleared: n.Cleared,
		Labels: strs(n.Labels), LabelsKnown: n.LabelsKnown, Area: strs(n.Area)}
}

func epicNodeFromPB(p *pb.EpicNode) epic.Node {
	return epic.Node{Ref: p.GetRef(), Title: p.GetTitle(), Phase: p.GetPhase(), After: p.GetAfter(), Gate: p.GetGate(),
		Source: p.GetSource(), State: epic.NodeState(p.GetState()), Note: p.GetNote(), PR: int(p.GetPr()), Cleared: p.GetCleared(),
		Labels: strs(p.GetLabels()), LabelsKnown: p.GetLabelsKnown(), Area: strs(p.GetArea())}
}

func queueEntryToPB(e dispatch.QueueEntry) *pb.QueueEntry {
	return &pb.QueueEntry{Ref: e.Ref, Task: string(e.Task), Title: e.Title, Added: ts(e.Added), LastError: e.LastErr, Expires: ts(e.Expires)}
}

func queueEntryFromPB(p *pb.QueueEntry) dispatch.QueueEntry {
	return dispatch.QueueEntry{
		Ref: p.GetRef(), Task: dispatch.Task(p.GetTask()), Title: p.GetTitle(),
		Added: fromTS(p.GetAdded()), LastErr: p.GetLastError(), Expires: fromTS(p.GetExpires()),
	}
}

// ---------------------------------------------------------------------------
// workspaces

func checkoutToPB(h dispatch.CheckoutHealth) *pb.CheckoutHealth {
	return &pb.CheckoutHealth{
		Machine:       h.Machine,
		Workspace:     h.Workspace,
		Repo:          h.Repo,
		Dir:           h.Dir,
		Branch:        h.Branch,
		DefaultBranch: h.Default,
		Ahead:         int64(h.Ahead),
		Behind:        int64(h.Behind),
		Dirty:         strs(h.Dirty),
		Learnings:     int64(h.Learnings),
		LocalOnly:     strs(h.LocalOnly),
		Stashes:       int64(h.Stashes),
		Busy:          h.Busy,
		NoUpstream:    h.NoUpstream,
		Error:         h.Err,

		Index:             h.Index,
		IndexBuilt:        ts(h.IndexBuilt),
		IndexPages:        int64(h.IndexPages),
		IndexBlocks:       int64(h.IndexBlocks),
		IndexEmbeddings:   int64(h.IndexEmbeddings),
		IndexStatusAt:     ts(h.IndexStatusAt),
		IndexDeweyVersion: h.IndexDeweyVersion,
		IndexReasons:      strs(h.IndexReasons),
		IndexFormat:       int64(h.IndexFormat),
		Reindexing:        h.Reindexing,
		LastReindex:       reindexToPB(h.LastReindex),
		Upkeeping:         h.Upkeeping,
		LastUpkeep:        upkeepToPB(h.LastUpkeep),
		Unmanaged:         h.Unmanaged,
		UpkeepOnly:        h.UpkeepOnly,
		Overlay:           h.Overlay,
		Action:            checkoutActionToPB(h.Action),
		ActionStarted:     ts(h.ActionStarted),
	}
}

func upkeepToPB(u *dispatch.UpkeepResult) *pb.UpkeepResult {
	if u == nil {
		return nil
	}
	return &pb.UpkeepResult{
		At: ts(u.At), Report: u.Report, DefaultBranch: u.Default,
		Behind: int64(u.Behind), Ahead: int64(u.Ahead),
		Did: strs(u.Did), Left: strs(u.Left), Skipped: u.Skipped, Error: u.Err,
		Backlog: int64(u.Backlog),
	}
}

func upkeepFromPB(p *pb.UpkeepResult) *dispatch.UpkeepResult {
	if p == nil {
		return nil
	}
	return &dispatch.UpkeepResult{
		At: fromTS(p.GetAt()), Report: p.GetReport(), Default: p.GetDefaultBranch(),
		Behind: int(p.GetBehind()), Ahead: int(p.GetAhead()),
		Did: strs(p.GetDid()), Left: strs(p.GetLeft()), Skipped: p.GetSkipped(), Err: p.GetError(),
		Backlog: int(p.GetBacklog()),
	}
}

func reindexToPB(r *dispatch.ReindexResult) *pb.ReindexResult {
	if r == nil {
		return nil
	}
	return &pb.ReindexResult{
		At: ts(r.At), Duration: dur(r.Duration), Binary: r.Binary,
		Reasons: strs(r.Reasons), Skipped: r.Skipped, Error: r.Err,
		DeweyVersion: r.DeweyVersion, IndexFormat: int64(r.IndexFormat),
	}
}

func reindexFromPB(p *pb.ReindexResult) *dispatch.ReindexResult {
	if p == nil {
		return nil
	}
	return &dispatch.ReindexResult{
		At: fromTS(p.GetAt()), Duration: fromDur(p.GetDuration()), Binary: p.GetBinary(),
		Reasons: strs(p.GetReasons()), Skipped: p.GetSkipped(), Err: p.GetError(),
		DeweyVersion: p.GetDeweyVersion(), IndexFormat: int(p.GetIndexFormat()),
	}
}

func checkoutFromPB(p *pb.CheckoutHealth) dispatch.CheckoutHealth {
	return dispatch.CheckoutHealth{
		Machine:           p.GetMachine(),
		Workspace:         p.GetWorkspace(),
		Repo:              p.GetRepo(),
		Dir:               p.GetDir(),
		Branch:            p.GetBranch(),
		Default:           p.GetDefaultBranch(),
		Ahead:             int(p.GetAhead()),
		Behind:            int(p.GetBehind()),
		Dirty:             strs(p.GetDirty()),
		Learnings:         int(p.GetLearnings()),
		LocalOnly:         strs(p.GetLocalOnly()),
		Stashes:           int(p.GetStashes()),
		Busy:              p.GetBusy(),
		NoUpstream:        p.GetNoUpstream(),
		Err:               p.GetError(),
		Reindexing:        p.GetReindexing(),
		LastReindex:       reindexFromPB(p.GetLastReindex()),
		Upkeeping:         p.GetUpkeeping(),
		LastUpkeep:        upkeepFromPB(p.GetLastUpkeep()),
		Unmanaged:         p.GetUnmanaged(),
		UpkeepOnly:        p.GetUpkeepOnly(),
		Overlay:           p.GetOverlay(),
		Action:            checkoutActionOrNone(p.GetAction()),
		ActionStarted:     fromTS(p.GetActionStarted()),
		Index:             p.GetIndex(),
		IndexBuilt:        fromTS(p.GetIndexBuilt()),
		IndexPages:        int(p.GetIndexPages()),
		IndexBlocks:       int(p.GetIndexBlocks()),
		IndexEmbeddings:   int(p.GetIndexEmbeddings()),
		IndexStatusAt:     fromTS(p.GetIndexStatusAt()),
		IndexDeweyVersion: p.GetIndexDeweyVersion(),
		IndexReasons:      strs(p.GetIndexReasons()),
		IndexFormat:       int(p.GetIndexFormat()),
	}
}

// ---------------------------------------------------------------------------
// fleet

func fleetToPB(f fleet.Snapshot) *pb.FleetSnapshot {
	return &pb.FleetSnapshot{
		Target:      f.Target,
		TargetShort: f.TargetShort,
		Ci:          string(f.CI),
		CiDetail:    f.CIDetail,
		Blocked:     f.Blocked,
		Paused:      f.Paused,
		Active:      f.Active,
		Failed:      f.Failed,
		Banner:      f.Banner,
		LastError:   f.LastError,
		Rolling:     rollingToPB(f.Rolling),
		Held:        strs(f.Held),
		Machines: mapSlice(f.Machines, func(m fleet.MachineStatus) *pb.FleetMachine {
			return &pb.FleetMachine{
				Name: m.Name, State: string(m.State), Reachable: m.Reachable,
				Applied: m.Applied, AppliedShort: m.AppliedShort,
				Waited: dur(m.Waited), LastError: m.LastErr,
				ReindexDone: int32(m.Reindex.Done), ReindexTotal: int32(m.Reindex.Total), //nolint:gosec // G115: vault counts
				ReindexFailures: m.Reindex.Failed, ReindexNote: m.Reindex.Note,
				ReindexCurrent: strs(m.Reindex.Current),
				DeweyPass:      passToPB(m.Pass),
				PruneNote:      m.Pruned,
				ReindexRunning: m.ReindexRunning,
				NoDrain:        m.NoDrain,
				DrainWhy:       m.DrainWhy,
				AnsibleNote:    m.Ansible,
				Patch:          patchToPB(m.Patch, m.PatchSummary),
			}
		}),
	}
}

func fleetFromPB(p *pb.FleetSnapshot) fleet.Snapshot {
	return fleet.Snapshot{
		Target:      p.GetTarget(),
		TargetShort: p.GetTargetShort(),
		CI:          fleet.CIStatus(p.GetCi()),
		CIDetail:    p.GetCiDetail(),
		Blocked:     p.GetBlocked(),
		Paused:      p.GetPaused(),
		Active:      p.GetActive(),
		Failed:      p.GetFailed(),
		Banner:      p.GetBanner(),
		LastError:   p.GetLastError(),
		Rolling:     rollingFromPB(p.GetRolling()),
		Held:        strs(p.GetHeld()),
		Machines: mapSlice(p.GetMachines(), func(m *pb.FleetMachine) fleet.MachineStatus {
			return fleet.MachineStatus{
				Name: m.GetName(), State: fleet.State(m.GetState()), Reachable: m.GetReachable(),
				Applied: m.GetApplied(), AppliedShort: m.GetAppliedShort(),
				Waited: fromDur(m.GetWaited()), LastErr: m.GetLastError(),
				Reindex: fleet.ReindexProgress{
					Done: int(m.GetReindexDone()), Total: int(m.GetReindexTotal()),
					Failed: m.GetReindexFailures(), Note: m.GetReindexNote(),
					Current: strs(m.GetReindexCurrent()),
				},
				ReindexRunning: m.GetReindexRunning(),
				Pass:           passFromPB(m.GetDeweyPass()),
				Pruned:         m.GetPruneNote(),
				NoDrain:        m.GetNoDrain(),
				DrainWhy:       m.GetDrainWhy(),
				Ansible:        m.GetAnsibleNote(),
				Patch:          patchFromPB(m.GetPatch()),
				PatchSummary:   m.GetPatch().GetSummary(),
			}
		}),
	}
}

// patchToPB is a machine's patch state; nil before its first read.
func patchToPB(p fleet.PatchState, summary string) *pb.PatchState {
	if p.Read.IsZero() {
		return nil
	}
	return &pb.PatchState{
		Os: p.OS, Pending: int32(p.Pending), Security: int32(p.Security), Macos: int32(p.MacOS), //nolint:gosec // G115: update counts
		Reboot: p.Reboot, LastPatched: ts(p.LastPatched), Epoch: p.Epoch,
		RunFailed: p.RunFailed, RollbackFailed: p.RollbackFailed, Held: int32(p.Held), //nolint:gosec // G115: version counts
		Read: ts(p.Read), Error: p.Err, Concerns: strs(p.Concerns), Summary: summary,
	}
}

func patchFromPB(p *pb.PatchState) fleet.PatchState {
	if p == nil {
		return fleet.PatchState{}
	}
	return fleet.PatchState{
		OS: p.GetOs(), Pending: int(p.GetPending()), Security: int(p.GetSecurity()), MacOS: int(p.GetMacos()),
		Reboot: p.GetReboot(), LastPatched: fromTS(p.GetLastPatched()), Epoch: p.GetEpoch(),
		RunFailed: p.GetRunFailed(), RollbackFailed: p.GetRollbackFailed(), Held: int(p.GetHeld()),
		Read: fromTS(p.GetRead()), Err: p.GetError(), Concerns: strs(p.GetConcerns()),
	}
}

// rollingToPB is what a rollout rolls out; nil before its range is read.
func rollingToPB(r fleet.Rolling) *pb.FleetRolling {
	if r.Target == "" {
		return nil
	}
	return &pb.FleetRolling{
		Target: r.Target, Base: r.Base, BaseShort: fleet.ShortSHA(r.Base),
		Commits: mapSlice(r.Commits, func(k fleet.Commit) *pb.FleetCommit {
			return &pb.FleetCommit{Sha: k.SHA, Short: fleet.ShortSHA(k.SHA), Subject: k.Subject(), Message: k.Message}
		}),
		More:    int32(r.More), //nolint:gosec // G115: a commit count
		Files:   strs(r.Files),
		Summary: r.Summary, Pending: r.Pending, Error: r.Error,
	}
}

// rollingFromPB is rollingToPB's inverse.
func rollingFromPB(p *pb.FleetRolling) fleet.Rolling {
	if p == nil {
		return fleet.Rolling{}
	}
	return fleet.Rolling{
		Target: p.GetTarget(), Base: p.GetBase(),
		Commits: mapSlice(p.GetCommits(), func(k *pb.FleetCommit) fleet.Commit {
			return fleet.Commit{SHA: k.GetSha(), Message: k.GetMessage()}
		}),
		More: int(p.GetMore()), Files: strs(p.GetFiles()),
		Summary: p.GetSummary(), Pending: p.GetPending(), Error: p.GetError(),
	}
}

// passToPB is a machine's Dewey reindex pass; nil when none was asked for.
func passToPB(p fleet.DeweyPass) *pb.DeweyPass {
	if p.Started.IsZero() {
		return nil
	}
	return &pb.DeweyPass{
		Running: p.Running,
		Done:    int32(p.Done), Total: int32(p.Total), Reindexed: int32(p.Reindexed), //nolint:gosec // G115: vault counts
		Skipped: strs(p.Skipped), Failed: strs(p.Failed), Note: p.Note,
		Current: strs(p.Current), Forced: p.Forced,
		Started: ts(p.Started), Ended: ts(p.Ended),
	}
}

func passFromPB(p *pb.DeweyPass) fleet.DeweyPass {
	if p == nil {
		return fleet.DeweyPass{}
	}
	return fleet.DeweyPass{
		ReindexProgress: fleet.ReindexProgress{
			Done: int(p.GetDone()), Total: int(p.GetTotal()), Failed: strs(p.GetFailed()), Note: p.GetNote(),
			Current: strs(p.GetCurrent()),
		},
		Reindexed: int(p.GetReindexed()), Skipped: strs(p.GetSkipped()), Forced: p.GetForced(), Running: p.GetRunning(),
		Started: fromTS(p.GetStarted()), Ended: fromTS(p.GetEnded()),
	}
}

// ---------------------------------------------------------------------------
// toolkit

func toolkitToPB(t toolkit.Snapshot) *pb.ToolkitSnapshot {
	return &pb.ToolkitSnapshot{
		CheckedAt:     ts(t.CheckedAt),
		Checking:      t.Checking,
		Error:         t.Err,
		DriftAt:       ts(t.DriftAt),
		DriftChecking: t.DriftChecking,
		DriftError:    t.DriftErr,
		Drift: mapSlice(t.Drift, func(d toolkit.Drift) *pb.ToolkitDrift {
			return &pb.ToolkitDrift{
				Target: d.Target, Status: string(d.Status), Detail: d.Detail, Behind: d.Behind, Files: d.Files,
				Added: int64(d.Added), Deleted: int64(d.Deleted), Held: d.Held, Stale: d.Stale, Checked: ts(d.Checked),
				Fix: d.Fix, FixError: d.FixErr, Fixing: d.Fixing, Summary: d.Summary(), Fixable: d.Fixable(),
				Accepted: d.Accepted,
			}
		}),
		Tools: mapSlice(t.Tools, func(x toolkit.ToolStatus) *pb.ToolkitTool {
			return &pb.ToolkitTool{
				Name: x.Name, Release: x.Release, Pin: x.Pin, Applied: x.Applied, Latest: x.Latest,
				Scaffolds: x.Scaffolds, Error: x.Err,
				Repos: mapSlice(x.Repos, func(r toolkit.RepoVersion) *pb.ToolkitRepo {
					return &pb.ToolkitRepo{Target: r.Target, Version: r.Version, Error: r.Err}
				}),
			}
		}),
		Rollouts: mapSlice(t.Rollouts, func(r toolkit.Rollout) *pb.ToolkitRolloutState {
			return &pb.ToolkitRolloutState{
				Id: r.ID, Tool: r.Tool, Version: r.Version, From: r.From, Stage: string(r.Stage),
				Started: ts(r.Started), Updated: ts(r.Updated), PinPr: r.PinPR, PinState: r.PinState,
				Applied: r.Applied, Error: r.Error, Summary: r.Summary(), Notes: r.Notes, NotesUrl: r.NotesURL,
				Targets: mapSlice(r.Targets, func(x toolkit.TargetRun) *pb.ToolkitTarget {
					return &pb.ToolkitTarget{
						Target: x.Target, Status: string(x.Status), Detail: x.Detail, Url: x.URL,
						Branch: x.Branch, Base: x.Base, Held: x.Held, PrState: x.PRState, Ci: x.CI,
						Files: int32(min(x.Files, 1<<30)), NeedsYou: x.NeedsYou(), //nolint:gosec // clamped
					}
				}),
			}
		}),
	}
}

func toolkitFromPB(p *pb.ToolkitSnapshot) toolkit.Snapshot {
	return toolkit.Snapshot{
		CheckedAt:     fromTS(p.GetCheckedAt()),
		Checking:      p.GetChecking(),
		Err:           p.GetError(),
		DriftAt:       fromTS(p.GetDriftAt()),
		DriftChecking: p.GetDriftChecking(),
		DriftErr:      p.GetDriftError(),
		Drift: mapSlice(p.GetDrift(), func(d *pb.ToolkitDrift) toolkit.Drift {
			return toolkit.Drift{
				Target: d.GetTarget(), Status: toolkit.DriftStatus(d.GetStatus()), Detail: d.GetDetail(),
				Behind: strs(d.GetBehind()), Files: strs(d.GetFiles()), Added: int(d.GetAdded()), Deleted: int(d.GetDeleted()),
				Held: d.GetHeld(), Stale: strs(d.GetStale()), Checked: fromTS(d.GetChecked()),
				Fix: d.GetFix(), FixErr: d.GetFixError(), Fixing: d.GetFixing(), Accepted: strs(d.GetAccepted()),
			}
		}),
		Tools: mapSlice(p.GetTools(), func(x *pb.ToolkitTool) toolkit.ToolStatus {
			return toolkit.ToolStatus{
				Name: x.GetName(), Release: x.GetRelease(), Pin: x.GetPin(), Applied: x.GetApplied(),
				Latest: x.GetLatest(), Scaffolds: x.GetScaffolds(), Err: x.GetError(),
				Repos: mapSlice(x.GetRepos(), func(r *pb.ToolkitRepo) toolkit.RepoVersion {
					return toolkit.RepoVersion{Target: r.GetTarget(), Version: r.GetVersion(), Err: r.GetError()}
				}),
			}
		}),
		Rollouts: mapSlice(p.GetRollouts(), func(r *pb.ToolkitRolloutState) toolkit.Rollout {
			return toolkit.Rollout{
				ID: r.GetId(), Tool: r.GetTool(), Version: r.GetVersion(), From: r.GetFrom(),
				Stage: toolkit.Stage(r.GetStage()), Started: fromTS(r.GetStarted()), Updated: fromTS(r.GetUpdated()),
				PinPR: r.GetPinPr(), PinState: r.GetPinState(), Applied: r.GetApplied(), Error: r.GetError(), Notes: r.GetNotes(), NotesURL: r.GetNotesUrl(),
				Targets: mapSlice(r.GetTargets(), func(x *pb.ToolkitTarget) toolkit.TargetRun {
					return toolkit.TargetRun{
						Target: x.GetTarget(), Status: toolkit.Status(x.GetStatus()), Detail: x.GetDetail(),
						URL: x.GetUrl(), Branch: x.GetBranch(), Base: x.GetBase(), Held: x.GetHeld(),
						PRState: x.GetPrState(), CI: x.GetCi(), Files: int(x.GetFiles()),
					}
				}),
			}
		}),
	}
}

// ---------------------------------------------------------------------------
// releases

func releasesToPB(r releases.Snapshot) *pb.ReleasesSnapshot {
	return &pb.ReleasesSnapshot{
		Manifest:  r.Manifest,
		CheckedAt: ts(r.CheckedAt),
		Checking:  r.Checking,
		Error:     r.Err,
		Repos: mapSlice(r.Repos, func(x releases.Repo) *pb.ReleaseRepo {
			out := &pb.ReleaseRepo{
				Repo: x.Repo, Kinds: x.Kinds, Workflow: x.Workflow, Ship: x.Ship,
				Latest: x.Latest, ReleasedAt: ts(x.ReleasedAt), ReleaseUrl: x.ReleaseURL,
				Ahead:      int32(max(min(x.Ahead, math.MaxInt32), -1)), //nolint:gosec // clamped
				CompareUrl: x.CompareURL, Error: x.Err,
				Rules: &pb.ReleaseRules{Off: x.Rules.Off, MaxAhead: clamp32(x.Rules.MaxAhead), MaxAge: dur(x.Rules.MaxAge),
					MinChanges: clamp32(x.Rules.MinChanges)},
				Pending: &pb.ReleasePending{Feats: clamp32(x.Pending.Feats), Fixes: clamp32(x.Pending.Fixes),
					Breaking: clamp32(x.Pending.Breaking), Oldest: ts(x.Pending.Oldest)},
				Environments: x.Environments,
				Waiting:      mapSlice(x.Waiting, WaitingToPB),
			}
			if run := x.LastRun; run != nil {
				out.LastRun = &pb.ReleaseRun{
					Workflow: run.Workflow, Title: run.Title, Status: run.Status,
					Conclusion: run.Conclusion, Url: run.URL, At: ts(run.At),
				}
			}
			return out
		}),
	}
}

func releasesFromPB(p *pb.ReleasesSnapshot) releases.Snapshot {
	return releases.Snapshot{
		Manifest:  p.GetManifest(),
		CheckedAt: fromTS(p.GetCheckedAt()),
		Checking:  p.GetChecking(),
		Err:       p.GetError(),
		Repos: mapSlice(p.GetRepos(), func(x *pb.ReleaseRepo) releases.Repo {
			out := releases.Repo{
				Repo: x.GetRepo(), Kinds: x.GetKinds(), Workflow: x.GetWorkflow(), Ship: x.GetShip(),
				Latest: x.GetLatest(), ReleasedAt: fromTS(x.GetReleasedAt()), ReleaseURL: x.GetReleaseUrl(),
				Ahead: int(x.GetAhead()), CompareURL: x.GetCompareUrl(), Err: x.GetError(),
				Rules: releases.Rules{Off: x.GetRules().GetOff(), MaxAhead: int(x.GetRules().GetMaxAhead()),
					MaxAge: fromDur(x.GetRules().GetMaxAge()), MinChanges: int(x.GetRules().GetMinChanges())},
				Pending: releases.Pending{Feats: int(x.GetPending().GetFeats()), Fixes: int(x.GetPending().GetFixes()),
					Breaking: int(x.GetPending().GetBreaking()), Oldest: fromTS(x.GetPending().GetOldest())},
				Environments: x.GetEnvironments(),
				Waiting:      mapSlice(x.GetWaiting(), WaitingFromPB),
			}
			if run := x.GetLastRun(); run != nil {
				out.LastRun = &releases.Run{
					Workflow: run.GetWorkflow(), Title: run.GetTitle(), Status: run.GetStatus(),
					Conclusion: run.GetConclusion(), URL: run.GetUrl(), At: fromTS(run.GetAt()),
				}
			}
			return out
		}),
	}
}

// WaitingToPB converts a run waiting on a deployment review for the wire.
func WaitingToPB(w releases.Waiting) *pb.ReleaseWaiting {
	return &pb.ReleaseWaiting{
		Repo: w.Repo, RunId: w.RunID, Attempt: clamp32(w.Attempt), Workflow: w.Workflow, Title: w.Title, Tag: w.Tag,
		HeadSha: w.Head, Actor: w.Actor, TriggeredBy: w.TriggeredBy, Url: w.URL, CreatedAt: ts(w.CreatedAt), Reason: w.Reason,
		Environments: mapSlice(w.Environments, func(e releases.PendingEnv) *pb.ReleaseEnvironment {
			return &pb.ReleaseEnvironment{Id: e.ID, Name: e.Name, CanApprove: e.CanApprove}
		}),
	}
}

// WaitingFromPB is WaitingToPB's inverse.
func WaitingFromPB(w *pb.ReleaseWaiting) releases.Waiting {
	return releases.Waiting{
		Repo: w.GetRepo(), RunID: w.GetRunId(), Attempt: int(w.GetAttempt()), Workflow: w.GetWorkflow(), Title: w.GetTitle(),
		Tag: w.GetTag(), Head: w.GetHeadSha(), Actor: w.GetActor(), TriggeredBy: w.GetTriggeredBy(), URL: w.GetUrl(),
		CreatedAt: fromTS(w.GetCreatedAt()), Reason: w.GetReason(),
		Environments: mapSlice(w.GetEnvironments(), func(e *pb.ReleaseEnvironment) releases.PendingEnv {
			return releases.PendingEnv{ID: e.GetId(), Name: e.GetName(), CanApprove: e.GetCanApprove()}
		}),
	}
}

// ---------------------------------------------------------------------------
// events

// EventToPB converts a hub event for the wire.
func EventToPB(e hub.Event) *pb.Event {
	out := &pb.Event{Kind: pb.EventKind(e.Kind) + 1, Text: e.Text} //nolint:gosec // a small enum
	if a := e.Alert; a != nil {
		out.Alert = &pb.Alert{Type: pb.AlertType(a.Type) + 1, Ref: a.Ref, Text: a.Text} //nolint:gosec // a small enum
		if a.Run != nil {
			out.Alert.Run = RunToPB(*a.Run)
		}
		if a.Session != nil {
			out.Alert.Session = SessionToPB(*a.Session)
		}
	}
	return out
}

// EventFromPB converts a wire event back.
func EventFromPB(p *pb.Event) hub.Event {
	e := hub.Event{Kind: hub.EventKind(max(p.GetKind()-1, 0)), Text: p.GetText()}
	if a := p.GetAlert(); a != nil {
		e.Alert = &hub.Alert{Type: hub.AlertType(max(a.GetType()-1, 0)), Ref: a.GetRef(), Text: a.GetText()}
		if a.GetRun() != nil {
			r := RunFromPB(a.GetRun())
			e.Alert.Run = &r
		}
		if a.GetSession() != nil {
			s := SessionFromPB(a.GetSession())
			e.Alert.Session = &s
		}
	}
	return e
}

// ---------------------------------------------------------------------------
// commands

func menuChoiceToPB(c dispatch.MenuChoice) *pb.MenuChoice {
	return &pb.MenuChoice{Task: string(c.Task), Cmd: c.Cmd, Target: c.Target, Suggested: c.Suggested}
}

func menuChoiceFromPB(p *pb.MenuChoice) dispatch.MenuChoice {
	return dispatch.MenuChoice{Task: dispatch.Task(p.GetTask()), Cmd: p.GetCmd(), Target: p.GetTarget(), Suggested: p.GetSuggested()}
}

// recordToPB keeps the part of a dispatch record a client shows: where
// the run started.
func recordToPB(r dispatch.Record) *pb.DispatchResponse {
	return &pb.DispatchResponse{
		Task: string(r.Task), Ref: r.Ref, Workspace: r.Workspace,
		Machine: r.Machine, Runner: r.Runner, Dir: r.Dir,
	}
}

func recordFromPB(p *pb.DispatchResponse) dispatch.Record {
	return dispatch.Record{
		Task: dispatch.Task(p.GetTask()), Ref: p.GetRef(), Workspace: p.GetWorkspace(),
		Machine: p.GetMachine(), Runner: p.GetRunner(), Dir: p.GetDir(),
	}
}

var checkoutActions = map[dispatch.CheckoutAction]pb.CheckoutActionKind{
	dispatch.CheckoutPull:      pb.CheckoutActionKind_CHECKOUT_ACTION_KIND_PULL,
	dispatch.CheckoutLearnings: pb.CheckoutActionKind_CHECKOUT_ACTION_KIND_LEARNINGS,
	dispatch.CheckoutSave:      pb.CheckoutActionKind_CHECKOUT_ACTION_KIND_SAVE,
	dispatch.CheckoutUpkeep:    pb.CheckoutActionKind_CHECKOUT_ACTION_KIND_UPKEEP,
	dispatch.CheckoutReindex:   pb.CheckoutActionKind_CHECKOUT_ACTION_KIND_REINDEX,
	dispatch.CheckoutDiscard:   pb.CheckoutActionKind_CHECKOUT_ACTION_KIND_DISCARD,
}

func checkoutActionToPB(a dispatch.CheckoutAction) pb.CheckoutActionKind {
	return checkoutActions[a]
}

func checkoutActionFromPB(k pb.CheckoutActionKind) (dispatch.CheckoutAction, bool) {
	for a, v := range checkoutActions {
		if v == k {
			return a, true
		}
	}
	return "", false
}

func sweepToPB(s dispatch.BranchSweep) *pb.PruneBranchesResponse {
	return &pb.PruneBranchesResponse{
		Local:     mapSlice(s.Local, branchPruneToPB),
		Remote:    mapSlice(s.Remote, branchPruneToPB),
		Kept:      int32(s.Kept), //nolint:gosec // a branch count
		Errors:    s.Errors,
		Forks:     mapSlice(s.Forks, forkSyncToPB),
		Worktrees: s.Worktrees,
	}
}

func sweepFromPB(p *pb.PruneBranchesResponse) dispatch.BranchSweep {
	return dispatch.BranchSweep{
		Local:     mapSlice(p.GetLocal(), branchPruneFromPB),
		Remote:    mapSlice(p.GetRemote(), branchPruneFromPB),
		Kept:      int(p.GetKept()),
		Errors:    p.GetErrors(),
		Forks:     mapSlice(p.GetForks(), forkSyncFromPB),
		Worktrees: p.GetWorktrees(),
	}
}

func branchPruneToPB(b dispatch.BranchPrune) *pb.BranchPrune {
	return &pb.BranchPrune{
		Machine: b.Machine, Workspace: b.Workspace, Repo: b.Repo, Branch: b.Branch,
		Pr: b.PR, State: b.State, Action: b.Action,
	}
}

func branchPruneFromPB(p *pb.BranchPrune) dispatch.BranchPrune {
	return dispatch.BranchPrune{
		Machine: p.GetMachine(), Workspace: p.GetWorkspace(), Repo: p.GetRepo(), Branch: p.GetBranch(),
		PR: p.GetPr(), State: p.GetState(), Action: p.GetAction(),
	}
}

func forkSyncToPB(f dispatch.ForkSync) *pb.ForkSync {
	return &pb.ForkSync{
		Repo: f.Repo, Branch: f.Branch, Action: f.Action,
		Behind: int32(f.Behind), Ahead: int32(f.Ahead), //nolint:gosec // commit counts
	}
}

func forkSyncFromPB(p *pb.ForkSync) dispatch.ForkSync {
	return dispatch.ForkSync{
		Repo: p.GetRepo(), Branch: p.GetBranch(), Action: p.GetAction(),
		Behind: int(p.GetBehind()), Ahead: int(p.GetAhead()),
	}
}

func transcriptToPB(t hub.Transcript) *pb.TranscriptResponse {
	out := &pb.TranscriptResponse{Omitted: clamp32(t.Omitted)}
	for _, m := range t.Messages {
		pm := &pb.TranscriptMessage{Role: m.Role, Created: ts(m.Created)}
		for _, p := range m.Parts {
			pm.Parts = append(pm.Parts, &pb.TranscriptPart{Text: p.Text, Tool: p.Tool, Failed: p.Failed})
		}
		out.Messages = append(out.Messages, pm)
	}
	return out
}

func transcriptFromPB(r *pb.TranscriptResponse) hub.Transcript {
	t := hub.Transcript{Omitted: int(r.GetOmitted())}
	for _, pm := range r.GetMessages() {
		m := hub.TranscriptMessage{Role: pm.GetRole(), Created: fromTS(pm.GetCreated())}
		for _, p := range pm.GetParts() {
			m.Parts = append(m.Parts, hub.TranscriptPart{Text: p.GetText(), Tool: p.GetTool(), Failed: p.GetFailed()})
		}
		t.Messages = append(t.Messages, m)
	}
	return t
}

// clamp32 is n as an int32, held to its range.
func clamp32(n int) int32 {
	return int32(max(min(n, math.MaxInt32), math.MinInt32)) //nolint:gosec // clamped on this line
}

// checkoutActionOrNone is k's action, "" for none.
func checkoutActionOrNone(k pb.CheckoutActionKind) dispatch.CheckoutAction {
	a, _ := checkoutActionFromPB(k)
	return a
}

func checkoutEventToPB(e dispatch.CheckoutEvent) *pb.CheckoutEvent {
	return &pb.CheckoutEvent{
		Kind: e.Kind, Action: checkoutActionToPB(e.Action),
		Machine: e.Machine, Workspace: e.Workspace, Repo: e.Repo, Dir: e.Dir,
		Started: ts(e.Started), Ended: ts(e.Ended),
		Outcome: e.Outcome, Did: strs(e.Did), Left: strs(e.Left), Error: e.Err,
	}
}

func checkoutEventFromPB(p *pb.CheckoutEvent) dispatch.CheckoutEvent {
	return dispatch.CheckoutEvent{
		Kind: p.GetKind(), Action: checkoutActionOrNone(p.GetAction()),
		Machine: p.GetMachine(), Workspace: p.GetWorkspace(), Repo: p.GetRepo(), Dir: p.GetDir(),
		Started: fromTS(p.GetStarted()), Ended: fromTS(p.GetEnded()),
		Outcome: p.GetOutcome(), Did: strs(p.GetDid()), Left: strs(p.GetLeft()), Err: p.GetError(),
	}
}

func replanToPB(r epic.Replan) *pb.EpicReplan {
	return &pb.EpicReplan{Id: r.ID, Kind: r.Kind, Piece: r.Piece, Title: r.Title, Body: r.Body, Why: r.Why,
		Created: ts(r.Created), Status: r.Status, Note: r.Note, Issue: r.Issue}
}

func replanFromPB(p *pb.EpicReplan) epic.Replan {
	return epic.Replan{ID: p.GetId(), Kind: p.GetKind(), Piece: p.GetPiece(), Title: p.GetTitle(), Body: p.GetBody(), Why: p.GetWhy(),
		Created: fromTS(p.GetCreated()), Status: p.GetStatus(), Note: p.GetNote(), Issue: p.GetIssue()}
}

func explanationToPB(it model.Item, ex dispatch.Explanation) *pb.ExplainItemResponse {
	return &pb.ExplainItemResponse{
		Item:     ItemToPB(it),
		Tasks:    mapSlice(ex.Tasks, taskRulesToPB),
		Stage:    stageToPB(ex.Stage),
		Blockers: ex.Blockers,
		Comments: mapSlice(ex.Comments, commentRulesToPB),
	}
}

func commentRulesToPB(c dispatch.CommentRules) *pb.CommentRules {
	return &pb.CommentRules{Name: c.Name, Text: c.Text, Suggested: c.Suggested, Rules: mapSlice(c.Rules, ruleToPB)}
}

func commentRulesFromPB(p *pb.CommentRules) dispatch.CommentRules {
	return dispatch.CommentRules{Name: p.GetName(), Text: p.GetText(), Suggested: p.GetSuggested(), Rules: mapSlice(p.GetRules(), ruleFromPB)}
}

func explanationFromPB(p *pb.ExplainItemResponse) (model.Item, dispatch.Explanation, error) {
	return ItemFromPB(p.GetItem()), dispatch.Explanation{
		Tasks:    mapSlice(p.GetTasks(), taskRulesFromPB),
		Stage:    stageFromPB(p.GetStage()),
		Blockers: p.GetBlockers(),
		Comments: mapSlice(p.GetComments(), commentRulesFromPB),
	}, nil
}

func taskRulesToPB(t dispatch.TaskRules) *pb.TaskRules {
	return &pb.TaskRules{
		Task: string(t.Task), Meets: t.Meets,
		Rules: mapSlice(t.Rules, ruleToPB), Auto: mapSlice(t.Auto, ruleToPB),
		Cmd: t.Cmd, Target: t.Target, NoTarget: t.NoTarget,
	}
}

func taskRulesFromPB(p *pb.TaskRules) dispatch.TaskRules {
	return dispatch.TaskRules{
		Task: dispatch.Task(p.GetTask()), Meets: p.GetMeets(),
		Rules: mapSlice(p.GetRules(), ruleFromPB), Auto: mapSlice(p.GetAuto(), ruleFromPB),
		Cmd: p.GetCmd(), Target: p.GetTarget(), NoTarget: p.GetNoTarget(),
	}
}

func ruleToPB(r model.Rule) *pb.Rule {
	return &pb.Rule{Text: r.Text, Met: r.Met, Detail: r.Detail}
}

func ruleFromPB(p *pb.Rule) model.Rule {
	return model.Rule{Text: p.GetText(), Met: p.GetMet(), Detail: p.GetDetail()}
}

// ---------------------------------------------------------------------------
// comment commands

// CommentChoiceToPB converts a comment command choice for the wire.
func CommentChoiceToPB(c dispatch.CommentChoice) *pb.CommentChoice {
	return &pb.CommentChoice{Name: c.Name, Text: c.Text, Suggested: c.Suggested, Reason: c.Reason, Confirm: c.Confirm}
}

// CommentChoiceFromPB converts a wire comment command choice back.
func CommentChoiceFromPB(p *pb.CommentChoice) dispatch.CommentChoice {
	return dispatch.CommentChoice{Name: p.GetName(), Text: p.GetText(), Suggested: p.GetSuggested(), Reason: p.GetReason(), Confirm: p.GetConfirm()}
}

// CommentEventToPB converts a posted comment command for the wire.
func CommentEventToPB(e dispatch.CommentEvent) *pb.CommentEvent {
	return &pb.CommentEvent{Name: e.Name, Ref: e.Ref, Text: e.Text, Url: e.URL, At: ts(e.At), Suggested: e.Suggested, Error: e.Err, Epic: e.Epic, AssignError: e.AssignErr}
}

// CommentEventFromPB converts a wire comment event back.
func CommentEventFromPB(p *pb.CommentEvent) dispatch.CommentEvent {
	return dispatch.CommentEvent{Name: p.GetName(), Ref: p.GetRef(), Text: p.GetText(), URL: p.GetUrl(), At: fromTS(p.GetAt()), Suggested: p.GetSuggested(), Err: p.GetError(), Epic: p.GetEpic(), AssignErr: p.GetAssignError()}
}

// ---------------------------------------------------------------------------
// nudges

// NudgeStatusToPB converts gh-slack-notify's answer for the wire.
func NudgeStatusToPB(st slacknotify.Status) *pb.NudgeStatusResponse {
	return &pb.NudgeStatusResponse{
		Ref: st.Ref, Routes: st.Routes, Unrouted: st.Unrouted,
		LastNudged: tsPtr(st.LastNudged), LastRoutes: st.LastRoutes, LastByHand: st.LastByHand,
		Nudges: int32(st.Nudges), HistoryDays: int32(st.HistoryDays), //nolint:gosec // G115: small counts
		Requested: st.Requested, Queued: st.Queued, QueuedError: st.QueuedError,
		NextReminder: tsPtr(st.NextReminder), RemindAfter: st.RemindAfter, ConfigError: st.ConfigError,
	}
}

// NudgeStatusFromPB is NudgeStatusToPB's inverse.
func NudgeStatusFromPB(p *pb.NudgeStatusResponse) slacknotify.Status {
	return slacknotify.Status{
		Ref: p.GetRef(), Routes: p.GetRoutes(), Unrouted: p.GetUnrouted(),
		LastNudged: fromTSPtr(p.GetLastNudged()), LastRoutes: p.GetLastRoutes(), LastByHand: p.GetLastByHand(),
		Nudges: int(p.GetNudges()), HistoryDays: int(p.GetHistoryDays()),
		Requested: p.GetRequested(), Queued: p.GetQueued(), QueuedError: p.GetQueuedError(),
		NextReminder: fromTSPtr(p.GetNextReminder()), RemindAfter: p.GetRemindAfter(), ConfigError: p.GetConfigError(),
	}
}

// NudgeResultToPB converts how a nudge went for the wire.
func NudgeResultToPB(r slacknotify.Result) *pb.NudgeResponse {
	return &pb.NudgeResponse{Ref: r.Ref, State: r.State, Error: r.Error, SentAt: tsPtr(r.SentAt), Routes: r.Routes}
}

// NudgeResultFromPB is NudgeResultToPB's inverse.
func NudgeResultFromPB(p *pb.NudgeResponse) slacknotify.Result {
	return slacknotify.Result{Ref: p.GetRef(), State: p.GetState(), Error: p.GetError(),
		SentAt: fromTSPtr(p.GetSentAt()), Routes: p.GetRoutes()}
}

// ReleasePlanToPB converts a release plan (#549).
func ReleasePlanToPB(p *releases.Plan) *pb.ReleasePlanResponse {
	if p == nil {
		return &pb.ReleasePlanResponse{}
	}
	out := &pb.ReleasePlanResponse{Repo: p.Repo, Branch: p.Branch, Head: p.Head, Latest: p.Latest, Tag: p.Tag,
		Suggested: p.Suggested, Workflow: p.Workflow, Ahead: clamp32(p.Ahead), Ready: p.Ready(),
		Sha: p.SHA, PassedOver: p.PassedOver}
	for _, c := range p.Commits {
		out.Commits = append(out.Commits, &pb.ReleaseCommit{Sha: c.SHA, Subject: c.Subject, Type: c.Type, Breaking: c.Breaking})
	}
	for _, c := range p.Checks {
		out.Checks = append(out.Checks, &pb.ReleaseCheck{Name: c.Name, Ok: c.OK, Detail: c.Detail})
	}
	return out
}

// ReleasePlanFromPB is ReleasePlanToPB's inverse; Ready comes from the
// checks.
func ReleasePlanFromPB(m *pb.ReleasePlanResponse) *releases.Plan {
	p := &releases.Plan{Repo: m.GetRepo(), Branch: m.GetBranch(), Head: m.GetHead(), Latest: m.GetLatest(), Tag: m.GetTag(),
		Suggested: m.GetSuggested(), Workflow: m.GetWorkflow(), Ahead: int(m.GetAhead()),
		SHA: m.GetSha(), PassedOver: m.GetPassedOver()}
	for _, c := range m.GetCommits() {
		p.Commits = append(p.Commits, releases.Commit{SHA: c.GetSha(), Subject: c.GetSubject(), Type: c.GetType(), Breaking: c.GetBreaking()})
	}
	for _, c := range m.GetChecks() {
		p.Checks = append(p.Checks, releases.Check{Name: c.GetName(), OK: c.GetOk(), Detail: c.GetDetail()})
	}
	return p
}

// CutResultToPB converts a cut release (#549).
func CutResultToPB(r *releases.CutResult) *pb.CutReleaseResponse {
	if r == nil {
		return &pb.CutReleaseResponse{}
	}
	return &pb.CutReleaseResponse{Plan: ReleasePlanToPB(r.Plan), RunUrl: r.RunURL, WorkflowUrl: r.WorkflowURL, RunError: r.RunErr,
		Ref: r.Ref, CleanupError: r.CleanupErr}
}

// CutResultFromPB is CutResultToPB's inverse.
func CutResultFromPB(m *pb.CutReleaseResponse) *releases.CutResult {
	return &releases.CutResult{Plan: ReleasePlanFromPB(m.GetPlan()), RunURL: m.GetRunUrl(), WorkflowURL: m.GetWorkflowUrl(), RunErr: m.GetRunError(),
		Ref: m.GetRef(), CleanupErr: m.GetCleanupError()}
}

// trialToPB converts a run's ripwire trial check; nil stays unset.
func trialToPB(t *dispatch.TrialCheck) *pb.TrialCheck {
	if t == nil {
		return nil
	}
	p := &pb.TrialCheck{Verdict: t.Verdict, Pr: int64(t.PR), Landed: t.Landed, Rounds: int64(t.Rounds), SettledAt: tsPtr(t.SettledAt)}
	if t.Findings != nil {
		n := int64(*t.Findings)
		p.Findings = &n
	}
	return p
}

// trialFromPB converts a wire trial check back; unset is nil.
func trialFromPB(p *pb.TrialCheck) *dispatch.TrialCheck {
	if p == nil {
		return nil
	}
	t := &dispatch.TrialCheck{Verdict: p.GetVerdict(), PR: int(p.GetPr()), Landed: p.GetLanded(), Rounds: int(p.GetRounds()), SettledAt: fromTSPtr(p.GetSettledAt())}
	if p.Findings != nil {
		n := int(p.GetFindings())
		t.Findings = &n
	}
	return t
}

// runUsageToPB converts a run's usage; nil stays unset.
func runUsageToPB(u *dispatch.RunUsage) *pb.RunUsage {
	if u == nil {
		return nil
	}
	return &pb.RunUsage{
		Input: u.Input, Output: u.Output, Reasoning: u.Reasoning,
		CacheRead: u.CacheRead, CacheWrite: u.CacheWrite, Cost: u.Cost,
		Steps: int64(u.Steps), ToolCalls: int64(u.ToolCalls), RipwireCalls: int64(u.RipwireCalls),
		Sessions: int64(u.Sessions), Partial: u.Partial,
	}
}

// runUsageFromPB converts a wire usage back; unset is nil.
func runUsageFromPB(p *pb.RunUsage) *dispatch.RunUsage {
	if p == nil {
		return nil
	}
	return &dispatch.RunUsage{
		Input: p.GetInput(), Output: p.GetOutput(), Reasoning: p.GetReasoning(),
		CacheRead: p.GetCacheRead(), CacheWrite: p.GetCacheWrite(), Cost: p.GetCost(),
		Steps: int(p.GetSteps()), ToolCalls: int(p.GetToolCalls()), RipwireCalls: int(p.GetRipwireCalls()),
		Sessions: int(p.GetSessions()), Partial: p.GetPartial(),
	}
}

// ---------------------------------------------------------------------------
// decision log

// Conversions for the durable decision log (#1032, specs/258): the entry a
// settled case leaves behind, the proposal snapshot and council opinions it
// froze, the Filter every reader reduces to, and the page the ListDecisions
// RPC answers with. The wire also carries settlement and applied — the
// verdict the settlement capture records (FR-004) and the decision that was
// applied, when one was (FR-005) — and a nil applied stays nil, the entry's
// explicit record that nothing was; the round-trip test holds every mapping
// the same way it holds the rest.

// DecisionLogEntryToPB converts a settled decision log entry for the wire.
func DecisionLogEntryToPB(e dispatch.DecisionLogEntry) *pb.DecisionLogEntry {
	return &pb.DecisionLogEntry{
		Id:         e.ID,
		CaseId:     e.CaseID,
		Kind:       string(e.Kind),
		Repo:       e.Repo,
		Check:      e.Check,
		Facts:      factsToPB(e.Facts),
		Brief:      e.Brief,
		Proposal:   ProposalSnapshotToPB(e.Proposal),
		Opinions:   mapSlice(e.Opinions, OpinionToPB),
		SettledBy:  e.SettledBy,
		Settlement: e.Settlement,
		Applied:    decisionToPBPtr(e.Applied),
		RunIds:     strs(e.RunIDs),
		Outcome:    e.Outcome,
		DecidedAt:  ts(e.DecidedAt),
		ObservedAt: tsPtr(e.ObservedAt),
	}
}

// DecisionLogEntryFromPB converts a wire entry back.
func DecisionLogEntryFromPB(p *pb.DecisionLogEntry) dispatch.DecisionLogEntry {
	return dispatch.DecisionLogEntry{
		ID:         p.GetId(),
		CaseID:     p.GetCaseId(),
		Kind:       dispatch.CaseKind(p.GetKind()),
		Repo:       p.GetRepo(),
		Check:      p.GetCheck(),
		Facts:      factsFromPB(p.GetFacts()),
		Brief:      p.GetBrief(),
		Proposal:   ProposalSnapshotFromPB(p.GetProposal()),
		Opinions:   mapSlice(p.GetOpinions(), OpinionFromPB),
		SettledBy:  p.GetSettledBy(),
		Settlement: p.GetSettlement(),
		Applied:    decisionFromPBPtr(p.GetApplied()),
		RunIDs:     strs(p.GetRunIds()),
		Outcome:    p.GetOutcome(),
		DecidedAt:  fromTS(p.GetDecidedAt()),
		ObservedAt: fromTSPtr(p.GetObservedAt()),
	}
}

// ProposalSnapshotToPB converts a frozen proposal for the wire; nil, an
// entry that settled without one, stays nil.
func ProposalSnapshotToPB(s *dispatch.ProposalSnapshot) *pb.ProposalSnapshot {
	if s == nil {
		return nil
	}
	return &pb.ProposalSnapshot{
		Id:      s.ID,
		Summary: s.Summary,
		Options: strs(s.Options),
		Actions: mapSlice(s.Actions, caseActionToPB),
		Kind:    string(s.Kind),
		By:      s.By,
	}
}

// ProposalSnapshotFromPB converts a wire snapshot back; nil stays nil.
func ProposalSnapshotFromPB(p *pb.ProposalSnapshot) *dispatch.ProposalSnapshot {
	if p == nil {
		return nil
	}
	return &dispatch.ProposalSnapshot{
		ID:      p.GetId(),
		Summary: p.GetSummary(),
		Options: strs(p.GetOptions()),
		Actions: mapSlice(p.GetActions(), caseActionFromPB),
		Kind:    dispatch.DecisionKind(p.GetKind()),
		By:      p.GetBy(),
	}
}

// OpinionToPB converts a council opinion for the wire.
func OpinionToPB(o dispatch.Opinion) *pb.Opinion {
	return &pb.Opinion{
		Model:     o.Model,
		Text:      o.Text,
		CreatedAt: ts(o.CreatedAt),
	}
}

// OpinionFromPB converts a wire opinion back.
func OpinionFromPB(p *pb.Opinion) dispatch.Opinion {
	return dispatch.Opinion{
		Model:     p.GetModel(),
		Text:      p.GetText(),
		CreatedAt: fromTS(p.GetCreatedAt()),
	}
}

// FilterToPB converts a decision log filter into its request. Values cross
// as given, bounds and all: the reader's validate is the gate that refuses
// an out-of-bounds one, never a clamp here that would mask it.
func FilterToPB(f dispatch.Filter) *pb.ListDecisionsRequest {
	return &pb.ListDecisionsRequest{
		Repo:      f.Repo,
		CaseId:    f.CaseID,
		Since:     tsPtr(f.Since),
		Until:     tsPtr(f.Until),
		SettledBy: f.SettledBy,
		Outcome:   f.Outcome,
		Limit:     int32(f.Limit),  //nolint:gosec // G115: a page bound; Filter.validate refuses what is past it
		Offset:    int32(f.Offset), //nolint:gosec // G115: a page offset; Filter.validate refuses the negative
	}
}

// FilterFromPB converts a wire request back into a filter.
func FilterFromPB(p *pb.ListDecisionsRequest) dispatch.Filter {
	return dispatch.Filter{
		Repo:      p.GetRepo(),
		CaseID:    p.GetCaseId(),
		Since:     fromTSPtr(p.GetSince()),
		Until:     fromTSPtr(p.GetUntil()),
		SettledBy: p.GetSettledBy(),
		Outcome:   p.GetOutcome(),
		Limit:     int(p.GetLimit()),
		Offset:    int(p.GetOffset()),
	}
}

// ListDecisionsResponseToPB builds the page a filter answered with: the
// entries it matched, newest first; the total as it stood before limit and
// offset carved the page; and the corrupt-line warnings the read skipped.
func ListDecisionsResponseToPB(entries []dispatch.DecisionLogEntry, total int, warnings []string) *pb.ListDecisionsResponse {
	return &pb.ListDecisionsResponse{
		Entries:  mapSlice(entries, DecisionLogEntryToPB),
		Total:    int32(total), //nolint:gosec // G115: an entry count within the 180-day window
		Warnings: strs(warnings),
	}
}

// ListDecisionsResponseFromPB converts a wire page back into its pieces.
func ListDecisionsResponseFromPB(p *pb.ListDecisionsResponse) (entries []dispatch.DecisionLogEntry, total int, warnings []string) {
	return mapSlice(p.GetEntries(), DecisionLogEntryFromPB), int(p.GetTotal()), strs(p.GetWarnings())
}

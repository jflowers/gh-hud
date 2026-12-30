package api

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
)

// The case-action RPCs run as the owner alone (FR-018): the handler
// gates on the caller the listener's trust boundary vouched into the
// context. The first tests below hold that gate; the shape tests after
// them — T013's for an execution's tap, T022's for its cancel — hold
// each RPC's shape: what a tap sends, what comes back with which
// spelling, and which gRPC code each guard refusal takes.

// callAs is the request context of a caller the boundary vouched for as
// who; "" is a caller no listener stamped.
func callAs(ctx context.Context, who string) context.Context {
	if who == "" {
		return ctx
	}
	return hub.WithCaller(ctx, who)
}

func TestExecuteCaseAction_RunsOnlyAsTheVouchedOwner(t *testing.T) {
	const caseID = "case|acme/r#1|run1"
	for _, tc := range []struct {
		who  string
		code connect.Code // 0: the call goes through
	}{
		{hub.CallerOwner, 0},
		{hub.CallerAgent, connect.CodePermissionDenied},
		{"", connect.CodePermissionDenied},
	} {
		fake := &hubtest.Fake{}
		s := &Server{b: fake}
		req := connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: caseID, ActionIndex: 1})
		res, err := s.ExecuteCaseAction(callAs(t.Context(), tc.who), req)
		if tc.code == 0 {
			if err != nil {
				t.Fatalf("owner: %v", err)
			}
			// The owner's run reached the backend, and its canned
			// answer came back whole.
			if res.Msg.GetStatus() != "ok" || res.Msg.GetResult() != "ran" {
				t.Errorf("owner: status %q, result %q", res.Msg.GetStatus(), res.Msg.GetResult())
			}
			if fake.Called("ExecuteCaseAction "+caseID+" 1") != 1 {
				t.Errorf("owner: backend calls = %v", fake.Calls)
			}
			continue
		}
		if got := connect.CodeOf(err); got != tc.code {
			t.Errorf("caller %q: code %v, want %v (%v)", tc.who, got, tc.code, err)
		}
		if fake.Called("ExecuteCaseAction") != 0 {
			t.Errorf("caller %q: the denied call reached the hub: %v", tc.who, fake.Calls)
		}
	}
}

// TestCancelPendingAction_GatesBeforeItAnswers holds the order the handler
// owes: the owner's verdict (FR-018) decides first, and only an owner's
// cancel reaches the window it means to stop. Index zero is a real pick,
// as it is for an execution.
func TestCancelPendingAction_GatesBeforeItAnswers(t *testing.T) {
	const caseID = "case|acme/r#1|run1"
	for _, tc := range []struct {
		who  string
		code connect.Code // 0: the call goes through
	}{
		{hub.CallerOwner, 0},
		{hub.CallerAgent, connect.CodePermissionDenied},
		{"", connect.CodePermissionDenied},
	} {
		fake := &hubtest.Fake{}
		s := &Server{b: fake}
		res, err := s.CancelPendingAction(callAs(t.Context(), tc.who), connect.NewRequest(&pb.CancelPendingActionRequest{CaseId: caseID, ActionIndex: 0}))
		if tc.code == 0 {
			if err != nil {
				t.Fatalf("owner: %v", err)
			}
			if res.Msg.GetStatus() != "cancelled" || res.Msg.GetResult() != "nothing ran" {
				t.Errorf("owner: status %q, result %q", res.Msg.GetStatus(), res.Msg.GetResult())
			}
			if fake.Called("CancelPendingAction "+caseID+" 0") != 1 {
				t.Errorf("owner: backend calls = %v", fake.Calls)
			}
			continue
		}
		if got := connect.CodeOf(err); got != tc.code {
			t.Errorf("caller %q: code %v, want %v (%v)", tc.who, got, tc.code, err)
		}
		if fake.Called("CancelPendingAction") != 0 {
			t.Errorf("caller %q: the denied call reached the hub: %v", tc.who, fake.Calls)
		}
	}
}

// TestExecuteCaseAction_FailsClosedOnAnUnverifiedListener covers the
// gate a listener added without vouching runs into: no caller stamped,
// so the handler denies the call rather than letting it pass as no one
// in particular.
func TestExecuteCaseAction_FailsClosedOnAnUnverifiedListener(t *testing.T) {
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake)
	_, err := c.ExecuteCaseAction(t.Context(), "case|acme/r#1|run1", 0)
	if err == nil || !strings.Contains(err.Error(), "only the owner may run case actions") {
		t.Errorf("case action over an unstamped listener: %v, want the owner-only refusal", err)
	}
	if fake.Called("ExecuteCaseAction") != 0 {
		t.Errorf("the refused call reached the hub: %v", fake.Calls)
	}
}

// TestExecuteCaseAction_TheOwnerOnTheSocketRuns covers the hub's own
// front door: the socket vouches the owner (WithOwnerCaller), and the
// action runs with its audit attribution.
func TestExecuteCaseAction_TheOwnerOnTheSocketRuns(t *testing.T) {
	const caseID = "case|acme/r#1|run1"
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	res, err := c.ExecuteCaseAction(t.Context(), caseID, 2)
	if err != nil {
		t.Fatalf("owner on the socket: %v", err)
	}
	// The canned outcome came back whole (the case id and index are the
	// client's own echo: the response carries status and result).
	if res.Status != "ok" || res.Result != "ran" || res.CaseID != caseID || res.ActionIndex != 2 {
		t.Errorf("owner on the socket: %+v", res)
	}
	if fake.Called("ExecuteCaseAction "+caseID+" 2") != 1 {
		t.Errorf("owner on the socket: backend calls = %v", fake.Calls)
	}
}

// TestExecuteCaseAction_IndexZeroIsARealTap holds the request shape's
// one hazard (FR-006, FR-014): action_index 0 is the decision's first
// action, not an empty pick. Proto3 cannot tell a zero from unset, so
// the handler owes the backend the zero itself — reading it as nothing
// chosen would refuse the most common tap there is, the first button.
func TestExecuteCaseAction_IndexZeroIsARealTap(t *testing.T) {
	const caseID = "shared_failure|acme/r|OSV-Scanner"
	fake := &hubtest.Fake{}
	s := &Server{b: fake}
	res, err := s.ExecuteCaseAction(callAs(t.Context(), hub.CallerOwner),
		connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: caseID, ActionIndex: 0}))
	if err != nil {
		t.Fatal(err)
	}
	if fake.Called("ExecuteCaseAction "+caseID+" 0") != 1 {
		t.Errorf("backend calls = %v, want the first action to reach the hub", fake.Calls)
	}
	if res.Msg.GetStatus() != "ok" || res.Msg.GetResult() != "ran" {
		t.Errorf("response = %q, %q", res.Msg.GetStatus(), res.Msg.GetResult())
	}
}

// TestExecuteCaseAction_AnswersEveryStatusAsSpelled holds the
// response's shape (FR-014): the wire status is one of the four
// spellings — ok, pending_undo, superseded, error — each crossing as
// exactly the string a client branches on, its result text whole.
// cancelled is not among them: it is CancelPendingAction's alone.
func TestExecuteCaseAction_AnswersEveryStatusAsSpelled(t *testing.T) {
	for _, tc := range []struct {
		status dispatch.ExecutionStatus
		wire   string
	}{
		{dispatch.ExecutionOK, "ok"},
		{dispatch.ExecutionPendingUndo, "pending_undo"},
		{dispatch.ExecutionSuperseded, "superseded"},
		{dispatch.ExecutionError, "error"},
	} {
		fake := &hubtest.Fake{Exec: &dispatch.ExecutionResult{
			Status: tc.status,
			Result: "the hub's own one-line account",
		}}
		s := &Server{b: fake}
		res, err := s.ExecuteCaseAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: "shared_failure|acme/r|OSV-Scanner", ActionIndex: 1}))
		if err != nil {
			t.Fatalf("%s: %v", tc.wire, err)
		}
		if got := res.Msg.GetStatus(); got != tc.wire {
			t.Errorf("status = %q, want the spelling %q", got, tc.wire)
		}
		if got := res.Msg.GetResult(); got != "the hub's own one-line account" {
			t.Errorf("result = %q, want the hub's text whole", got)
		}
	}
}

// TestExecuteCaseAction_MapsEachGuardToItsCode holds the refusals'
// shape (contracts/hub-api.md, FR-015/FR-019): each guard sentinel the
// dispatcher answers takes the gRPC code the contract fixes for it.
// The guards come wrapped with the case's evidence — the bounds
// verdict carries its echo, the range verdict its numbers — so the
// mapping reads identity through the wrap, never equality. ErrNotWired
// rides along as the undo window's staging seam (T023): what no tier
// has wired answers Unimplemented, not a pretend run. Everything the
// guards don't own keeps toConnect's judgment (CodeUnknown).
func TestExecuteCaseAction_MapsEachGuardToItsCode(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code connect.Code
	}{
		{fmt.Errorf("%w: it's empty (id: \"\")", dispatch.ErrBadCaseID), connect.CodeInvalidArgument},
		{dispatch.ErrUnknownCase, connect.CodeNotFound},
		{fmt.Errorf("%w: 9 isn't among the decision's 2 actions", dispatch.ErrIndexOutOfRange), connect.CodeOutOfRange},
		{fmt.Errorf("%w: no escalation to act on", dispatch.ErrSuperseded), connect.CodeFailedPrecondition},
		{dispatch.ErrInFlight, connect.CodeFailedPrecondition},
		{dispatch.ErrNotWired, connect.CodeUnimplemented},
		{errors.New("the hub's own message"), connect.CodeUnknown},
	} {
		fake := &hubtest.Fake{Err: tc.err}
		s := &Server{b: fake}
		_, err := s.ExecuteCaseAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: "shared_failure|acme/r|OSV-Scanner", ActionIndex: 0}))
		if got := connect.CodeOf(err); got != tc.code {
			t.Errorf("%v: code %v, want %v", err, got, tc.code)
		}
	}
}

// TestExecuteCaseAction_KeepsItsMeaningOverTheWire holds the shape
// where a surface reads it — over the hub's own front door, the
// socket: every status arrives typed as its spelled self, and the two
// refusals a client might act on — the case moved under the tap, the
// action already in flight — keep their identity across the wire,
// evidence and all (client.go's fromConnect). Every other guard
// arrives as the hub's message alone: a client can show it, nothing
// more.
func TestExecuteCaseAction_KeepsItsMeaningOverTheWire(t *testing.T) {
	const caseID = "shared_failure|acme/r|OSV-Scanner"
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())

	// Every spelling crosses as itself (FR-014), its index with it.
	for _, tc := range []struct {
		status dispatch.ExecutionStatus
		wire   string
		index  int
	}{
		{dispatch.ExecutionOK, "ok", 0},
		{dispatch.ExecutionPendingUndo, "pending_undo", 1},
		{dispatch.ExecutionSuperseded, "superseded", 2},
		{dispatch.ExecutionError, "error", 3},
	} {
		fake.Exec = &dispatch.ExecutionResult{
			Status: tc.status,
			Result: "what happened",
		}
		res, err := c.ExecuteCaseAction(t.Context(), caseID, tc.index)
		if err != nil {
			t.Fatalf("%s: %v", tc.wire, err)
		}
		if fake.Called(fmt.Sprintf("ExecuteCaseAction %s %d", caseID, tc.index)) != 1 {
			t.Errorf("%s: the tap didn't reach the hub whole: %v", tc.wire, fake.Calls)
		}
		if res.Status != dispatch.ExecutionStatus(tc.wire) || res.Result != "what happened" ||
			res.CaseID != caseID || res.ActionIndex != tc.index {
			t.Errorf("%s = %+v, want the spelling, its text and the echo", tc.wire, res)
		}
	}

	// The actionable guards keep their identity — wrapped, in the
	// superseded case, the way the dispatcher answers.
	fake.Err = fmt.Errorf("%w: no escalation to act on", dispatch.ErrSuperseded)
	if _, err := c.ExecuteCaseAction(t.Context(), caseID, 0); !errors.Is(err, dispatch.ErrSuperseded) {
		t.Errorf("superseded = %v, want the sentinel with its evidence", err)
	}
	fake.Err = dispatch.ErrInFlight
	if _, err := c.ExecuteCaseAction(t.Context(), caseID, 0); !errors.Is(err, dispatch.ErrInFlight) {
		t.Errorf("in flight = %v, want the sentinel", err)
	}
	// The rest arrive as the hub's own message, ready to show.
	fake.Err = dispatch.ErrUnknownCase
	if _, err := c.ExecuteCaseAction(t.Context(), caseID, 0); err == nil || err.Error() != "unknown case" {
		t.Errorf("unknown case = %v, want the hub's message alone", err)
	}
}

// TestCancelPendingAction_AnswersEveryStatusAsSpelled holds the
// response's shape (FR-014, contracts/hub-api.md): a cancel answers
// inside the result, in one of the two spellings a cancel can carry —
// cancelled, or error saying why nothing stood to stop — each crossing
// as exactly the string a client branches on, its result text whole.
// Nothing else rides a cancel: the tap's spellings (ok, pending_undo,
// superseded) are ExecuteCaseAction's alone, and which of the two a
// window's state answers is the dispatcher's to decide (T021's tests
// hold the choice); the handler owes only the crossing, and this
// holds it.
func TestCancelPendingAction_AnswersEveryStatusAsSpelled(t *testing.T) {
	for _, tc := range []struct {
		status dispatch.ExecutionStatus
		wire   string
	}{
		{dispatch.ExecutionCancelled, "cancelled"},
		{dispatch.ExecutionError, "error"},
	} {
		fake := &hubtest.Fake{Cancel: &dispatch.ExecutionResult{
			Status: tc.status,
			Result: "the hub's own one-line account",
		}}
		s := &Server{b: fake}
		res, err := s.CancelPendingAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.CancelPendingActionRequest{CaseId: "shared_failure|acme/r|OSV-Scanner", ActionIndex: 0}))
		if err != nil {
			t.Fatalf("%s: %v", tc.wire, err)
		}
		if got := res.Msg.GetStatus(); got != tc.wire {
			t.Errorf("status = %q, want the spelling %q", got, tc.wire)
		}
		if got := res.Msg.GetResult(); got != "the hub's own one-line account" {
			t.Errorf("result = %q, want the hub's text whole", got)
		}
	}
}

// TestCancelPendingAction_MapsTheBoundsRefusalToItsCode holds the
// refusal's shape (contracts/hub-api.md, FR-006): a cancel meets one
// guard only — the case id's bounds, checked before anything is looked
// up — and its refusal takes the INVALID_ARGUMENT an execution's id
// takes, the sentinel read through the evidence it's wrapped with
// (the cause and the sanitized echo, never the raw bytes). The guards
// an execution meets — unknown case, index, superseded, in flight —
// never ride a cancel: a window's miss is answered inside the result
// (FR-014), so everything the bounds don't own keeps toConnect's
// judgment (CodeUnknown).
func TestCancelPendingAction_MapsTheBoundsRefusalToItsCode(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code connect.Code
	}{
		{fmt.Errorf("%w: it's empty (id: \"\")", dispatch.ErrBadCaseID), connect.CodeInvalidArgument},
		{errors.New("the hub's own message"), connect.CodeUnknown},
	} {
		fake := &hubtest.Fake{Err: tc.err}
		s := &Server{b: fake}
		_, err := s.CancelPendingAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.CancelPendingActionRequest{CaseId: "shared_failure|acme/r|OSV-Scanner", ActionIndex: 0}))
		if got := connect.CodeOf(err); got != tc.code {
			t.Errorf("%v: code %v, want %v", err, got, tc.code)
		}
	}
}

// TestCancelPendingAction_KeepsItsMeaningOverTheWire holds the shape
// where a surface reads it — over the hub's own front door, the
// socket: both spellings arrive typed as their spelled selves, with
// the caller's case id and index echoed back for correlation
// (client.go's echo), and the bounds refusal — the one guard a cancel
// meets — arrives as the hub's whole message, evidence and all, ready
// to show. The sentinels a client might act on elsewhere never ride a
// cancel: nothing reconstructs them here because nothing raising them
// crosses (client.go), so the text is the whole of what crossed.
func TestCancelPendingAction_KeepsItsMeaningOverTheWire(t *testing.T) {
	const caseID = "shared_failure|acme/r|OSV-Scanner"
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())

	// Every spelling crosses as itself (FR-014), its index with it.
	for _, tc := range []struct {
		status dispatch.ExecutionStatus
		wire   string
		index  int
	}{
		{dispatch.ExecutionCancelled, "cancelled", 0},
		{dispatch.ExecutionError, "error", 1},
	} {
		fake.Cancel = &dispatch.ExecutionResult{
			Status: tc.status,
			Result: "what happened",
		}
		res, err := c.CancelPendingAction(t.Context(), caseID, tc.index)
		if err != nil {
			t.Fatalf("%s: %v", tc.wire, err)
		}
		if fake.Called(fmt.Sprintf("CancelPendingAction %s %d", caseID, tc.index)) != 1 {
			t.Errorf("%s: the cancel didn't reach the hub whole: %v", tc.wire, fake.Calls)
		}
		if res.Status != dispatch.ExecutionStatus(tc.wire) || res.Result != "what happened" ||
			res.CaseID != caseID || res.ActionIndex != tc.index {
			t.Errorf("%s = %+v, want the spelling, its text and the echo", tc.wire, res)
		}
	}

	// The bounds refusal keeps its text whole — the cause and the
	// sanitized echo — the way the dispatcher wraps it.
	fake.Err = fmt.Errorf("%w: it's empty (id: \"\")", dispatch.ErrBadCaseID)
	if _, err := c.CancelPendingAction(t.Context(), caseID, 0); err == nil ||
		err.Error() != "invalid case id: it's empty (id: \"\")" {
		t.Errorf("bounds = %v, want the hub's whole message", err)
	}
}

// decisionsBackend answers ListDecisions from a canned page while
// capturing the filter it was asked with — every term, where the
// hubtest.Fake records only the two a consumer asserts on — so a
// handler test can hold the whole ask against what crossed. The
// embedded Fake supplies the rest of the interface; nothing else is
// called.
type decisionsBackend struct {
	*hubtest.Fake
	got  dispatch.Filter
	page dispatch.DecisionLogPage
}

// ListDecisions records the filter and answers from the canned page.
func (b *decisionsBackend) ListDecisions(_ context.Context, f dispatch.Filter) (dispatch.DecisionLogPage, error) {
	b.got = f
	return b.page, nil
}

// TestListDecisions_ServesThePageAndCarriesTheFilter holds the read's
// shape (contracts/hub-api.md): the request crosses into the one Filter
// every reader reduces to — every term as given, a repo and a case id
// that disagree included, because the empty set they select is the
// reader's answer, never an error the handler raises (research.md
// Decision 7) — and the page crosses back whole: the entries in the
// reader's newest-first order, the total as it stood before the page was
// carved, and the corrupt-line warnings the read skipped riding along.
func TestListDecisions_ServesThePageAndCarriesTheFilter(t *testing.T) {
	since := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	until := time.Date(2026, 12, 28, 9, 30, 0, 0, time.UTC)
	b := &decisionsBackend{Fake: &hubtest.Fake{}, page: dispatch.DecisionLogPage{
		Entries: []dispatch.DecisionLogEntry{
			{ID: "e-0002", CaseID: "shared_failure|acme/app|ci"},
			{ID: "e-0001", CaseID: "shared_failure|acme/lib|lint"},
		},
		Total:    7,
		Warnings: []string{"decisions-log: skipping corrupt entry line 3: not json"},
	}}
	s := &Server{b: b}
	res, err := s.ListDecisions(t.Context(), connect.NewRequest(&pb.ListDecisionsRequest{
		Repo:      "acme/app",
		CaseId:    "shared_failure|acme/app|ci",
		Since:     timestamppb.New(since),
		Until:     timestamppb.New(until),
		SettledBy: dispatch.SettledByOwner,
		Outcome:   dispatch.OutcomeCheckPassed,
		Limit:     2,
		Offset:    4,
	}))
	if err != nil {
		t.Fatalf("ListDecisions: %v", err)
	}
	// The ask crossed whole: every term the request carried reached the
	// backend as the filter, nothing dropped, nothing clamped.
	want := dispatch.Filter{
		Repo:      "acme/app",
		CaseID:    "shared_failure|acme/app|ci",
		Since:     &since,
		Until:     &until,
		SettledBy: dispatch.SettledByOwner,
		Outcome:   dispatch.OutcomeCheckPassed,
		Limit:     2,
		Offset:    4,
	}
	if d := diff(reflect.ValueOf(want), reflect.ValueOf(b.got), "filter"); d != "" {
		t.Errorf("the ask crossed wrong at %s: got %+v, want %+v", d, b.got, want)
	}
	// The page crossed whole: the entries in the reader's order, the
	// total, the warnings.
	if len(res.Msg.GetEntries()) != 2 ||
		res.Msg.GetEntries()[0].GetId() != "e-0002" ||
		res.Msg.GetEntries()[0].GetCaseId() != "shared_failure|acme/app|ci" ||
		res.Msg.GetEntries()[1].GetId() != "e-0001" {
		t.Errorf("entries = %+v, want the page's two, newest first", res.Msg.GetEntries())
	}
	if res.Msg.GetTotal() != 7 {
		t.Errorf("total = %d, want the page's 7", res.Msg.GetTotal())
	}
	if w := res.Msg.GetWarnings(); len(w) != 1 || w[0] != "decisions-log: skipping corrupt entry line 3: not json" {
		t.Errorf("warnings = %q, want the read's carried back", w)
	}
}

// TestListDecisions_ServesEveryCallerTheWaySnapshotDoes holds the read's
// gate shape (contracts/hub-api.md): ListDecisions is a read, not a case
// action — reading the log asks for no dispatch ownership, so a hub that
// follows another gh-hud serves the owner's log as-is, the follower read
// Snapshot serves (FR-013) — and no caller gate stands in the handler.
// The listener's own boundary decides who may ask: the socket vouches
// the owner, the agent partition carries the procedure as a read
// (lan.go), and a caller no listener stamped reads too, where a case
// action would refuse (FR-018). An empty log answers an empty page with
// no error, the shape US3's fourth scenario pins at every surface.
func TestListDecisions_ServesEveryCallerTheWaySnapshotDoes(t *testing.T) {
	for _, who := range []string{hub.CallerOwner, hub.CallerAgent, ""} {
		fake := &hubtest.Fake{}
		s := &Server{b: fake}
		res, err := s.ListDecisions(callAs(t.Context(), who),
			connect.NewRequest(&pb.ListDecisionsRequest{Repo: "acme/app", CaseId: "shared_failure|acme/app|ci"}))
		if err != nil {
			t.Fatalf("caller %q: %v", who, err)
		}
		if fake.Called("ListDecisions acme/app shared_failure|acme/app|ci") != 1 {
			t.Errorf("caller %q: the read never reached the hub: %v", who, fake.Calls)
		}
		if len(res.Msg.GetEntries()) != 0 || res.Msg.GetTotal() != 0 || len(res.Msg.GetWarnings()) != 0 {
			t.Errorf("caller %q: the empty page came back as %+v", who, res.Msg)
		}
	}
}

// TestListDecisions_MapsTheBoundsRefusalToItsCode holds the refusals'
// shape (contracts/hub-api.md): the reader's bounds verdict — ErrBadFilter,
// wrapped the way the dispatcher answers it, "list decisions" and all —
// takes INVALID_ARGUMENT, the code a malformed case id takes, read
// through the wrap; a hub with no dispatcher keeps toConnect's
// FAILED_PRECONDITION, the ErrNoDispatch a hub answers when nothing
// holds the log; everything else keeps toConnect's judgment
// (CodeUnknown).
func TestListDecisions_MapsTheBoundsRefusalToItsCode(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code connect.Code
	}{
		{fmt.Errorf("list decisions: %w", fmt.Errorf("%w: limit 2000 is outside 1..1000 (0 means the default 100)", dispatch.ErrBadFilter)), connect.CodeInvalidArgument},
		{hub.ErrNoDispatch, connect.CodeFailedPrecondition},
		{errors.New("the hub's own message"), connect.CodeUnknown},
	} {
		fake := &hubtest.Fake{Err: tc.err}
		s := &Server{b: fake}
		_, err := s.ListDecisions(callAs(t.Context(), hub.CallerOwner), connect.NewRequest(&pb.ListDecisionsRequest{}))
		if got := connect.CodeOf(err); got != tc.code {
			t.Errorf("%v: code %v, want %v", err, got, tc.code)
		}
	}
}

// TestWindowExits_RunOnlyAsTheVouchedOwner holds the gate both window
// exits owe (specs/259, FR-012): the owner's verdict decides first —
// the agent token that read the hub can never settle a window, and a
// caller no listener vouched for is denied too — so a refused call
// never reaches the backend. First act wins the same floor the case
// actions gate on (FR-018).
func TestWindowExits_RunOnlyAsTheVouchedOwner(t *testing.T) {
	const id = "epicPlan|acme/r|p1"
	for _, act := range []struct {
		name string
		call string // the line the Fake records
		run  func(*Server, context.Context) error
	}{
		{"approve", "ApproveObjectionWindow", func(s *Server, ctx context.Context) error {
			_, err := s.ApproveObjectionWindow(ctx, connect.NewRequest(&pb.ApproveObjectionWindowRequest{Id: id}))
			return err
		}},
		{"object", "ObjectObjectionWindow", func(s *Server, ctx context.Context) error {
			_, err := s.ObjectObjectionWindow(ctx, connect.NewRequest(&pb.ObjectObjectionWindowRequest{Id: id}))
			return err
		}},
	} {
		for _, tc := range []struct {
			who  string
			code connect.Code // 0: the call goes through
		}{
			{hub.CallerOwner, 0},
			{hub.CallerAgent, connect.CodePermissionDenied},
			{"", connect.CodePermissionDenied},
		} {
			fake := &hubtest.Fake{}
			s := &Server{b: fake}
			err := act.run(s, callAs(t.Context(), tc.who))
			if tc.code == 0 {
				if err != nil {
					t.Fatalf("%s owner: %v", act.name, err)
				}
				if fake.Called(act.call+" "+id) != 1 {
					t.Errorf("%s owner: backend calls = %v", act.name, fake.Calls)
				}
				continue
			}
			if got := connect.CodeOf(err); got != tc.code {
				t.Errorf("%s caller %q: code %v, want %v (%v)", act.name, tc.who, got, tc.code, err)
			}
			if fake.Called(act.call) != 0 {
				t.Errorf("%s caller %q: the denied call reached the hub: %v", act.name, tc.who, fake.Calls)
			}
		}
	}
}

// TestWindowExits_MapEachGuardToItsCode holds the floor each window
// sentinel takes (contracts/hub-api.md, specs/259): a malformed id
// INVALID_ARGUMENT, an unknown window NOT_FOUND, a window past its
// exits FAILED_PRECONDITION — and the apply's own refusal keeps the
// dispatcher's words under the Unknown a client can only show.
func TestWindowExits_MapEachGuardToItsCode(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code connect.Code
	}{
		{fmt.Errorf("%w: want epicPlan|<repo>|<planHash> (id: \"acme/app#7\")", dispatch.ErrBadWindowID), connect.CodeInvalidArgument},
		{dispatch.ErrUnknownWindow, connect.CodeNotFound},
		{fmt.Errorf("%w: it's objected", dispatch.ErrWindowNotOpen), connect.CodeFailedPrecondition},
		{errors.New("acme/app#7's plan changed (now deadbeef): look at it again"), connect.CodeUnknown},
	} {
		fake := &hubtest.Fake{Err: tc.err}
		s := &Server{b: fake}
		for _, act := range []struct {
			name string
			run  func(context.Context) error
		}{
			{"approve", func(ctx context.Context) error {
				_, err := s.ApproveObjectionWindow(ctx, connect.NewRequest(&pb.ApproveObjectionWindowRequest{Id: "epicPlan|acme/r|p1"}))
				return err
			}},
			{"object", func(ctx context.Context) error {
				_, err := s.ObjectObjectionWindow(ctx, connect.NewRequest(&pb.ObjectObjectionWindowRequest{Id: "epicPlan|acme/r|p1"}))
				return err
			}},
		} {
			if err := act.run(callAs(t.Context(), hub.CallerOwner)); connect.CodeOf(err) != tc.code {
				t.Errorf("%s %v: code %v, want %v", act.name, err, connect.CodeOf(err), tc.code)
			}
		}
	}
}

// TestWindowExits_ReachTheHubOverTheSocket covers the hub's own front
// door: the socket vouches the owner, both acts reach the backend
// whole, and the client methods carry them (client.go).
func TestWindowExits_ReachTheHubOverTheSocket(t *testing.T) {
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	const id = "epicPlan|acme/r|p1"
	if err := c.ApproveObjectionWindow(t.Context(), id); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if err := c.ObjectObjectionWindow(t.Context(), id); err != nil {
		t.Fatalf("object: %v", err)
	}
	for _, want := range []string{"ApproveObjectionWindow " + id, "ObjectObjectionWindow " + id} {
		if fake.Called(want) != 1 {
			t.Errorf("no %q in %v", want, fake.Calls)
		}
	}
}

// TestPauseDelegation_RunOnlyAsTheVouchedOwner holds the brake's pull to
// its owner (specs/259, FR-019): the agent token is denied twice over —
// the listener's partition and this gate, an agent that could touch the
// brake holding the hub's settlements hostage with it — and a caller no
// listener vouched for is denied too, so a refused call never reaches
// the backend.
func TestPauseDelegation_RunOnlyAsTheVouchedOwner(t *testing.T) {
	for _, tc := range []struct {
		who  string
		code connect.Code // 0: the call goes through
	}{
		{hub.CallerOwner, 0},
		{hub.CallerAgent, connect.CodePermissionDenied},
		{"", connect.CodePermissionDenied},
	} {
		fake := &hubtest.Fake{}
		s := &Server{b: fake}
		_, err := s.PauseDelegation(callAs(t.Context(), tc.who), connect.NewRequest(&pb.PauseDelegationRequest{}))
		if tc.code == 0 {
			if err != nil {
				t.Fatalf("owner: %v", err)
			}
			if fake.Called("PauseDelegation") != 1 {
				t.Errorf("owner: backend calls = %v", fake.Calls)
			}
			continue
		}
		if got := connect.CodeOf(err); got != tc.code {
			t.Errorf("caller %q: code %v, want %v (%v)", tc.who, got, tc.code, err)
		}
		if fake.Called("PauseDelegation") != 0 {
			t.Errorf("caller %q: the denied call reached the hub: %v", tc.who, fake.Calls)
		}
	}
}

// TestPauseDelegation_KeepsTheHubsErrorWords pins the judgment the pull
// keeps: like its lift, the brake's refusals — a follower's, a persist
// that failed — ride Unknown with the hub's own sentence, so a client
// can only show it, never branch on it.
func TestPauseDelegation_KeepsTheHubsErrorWords(t *testing.T) {
	follower := errors.New("another gh-hud owns dispatch (pid 4242): dispatch from that one")
	fake := &hubtest.Fake{Err: follower}
	s := &Server{b: fake}
	_, err := s.PauseDelegation(callAs(t.Context(), hub.CallerOwner), connect.NewRequest(&pb.PauseDelegationRequest{}))
	if got := connect.CodeOf(err); got != connect.CodeUnknown {
		t.Errorf("code = %v, want Unknown keeping the hub's words (%v)", got, err)
	}
	if !strings.Contains(err.Error(), "another gh-hud owns dispatch") {
		t.Errorf("error = %v, want the hub's own sentence kept", err)
	}
}

// TestPauseDelegation_ReachTheHubOverTheSocket covers the hub's own
// front door: the socket vouches the owner, the pull reaches the backend
// whole, and the client method carries it (client.go).
func TestPauseDelegation_ReachTheHubOverTheSocket(t *testing.T) {
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	if err := c.PauseDelegation(t.Context()); err != nil {
		t.Fatalf("pause: %v", err)
	}
	if fake.Called("PauseDelegation") != 1 {
		t.Errorf("no %q in %v", "PauseDelegation", fake.Calls)
	}
}

// TestResumeDelegation_RunOnlyAsTheVouchedOwner holds the brake's lift
// to its owner (specs/259, FR-021): the agent token is denied twice
// over — the listener's partition and this gate, the brake being what
// stops delegated agents — and a caller no listener vouched for is
// denied too, so a refused call never reaches the backend.
func TestResumeDelegation_RunOnlyAsTheVouchedOwner(t *testing.T) {
	for _, tc := range []struct {
		who  string
		code connect.Code // 0: the call goes through
	}{
		{hub.CallerOwner, 0},
		{hub.CallerAgent, connect.CodePermissionDenied},
		{"", connect.CodePermissionDenied},
	} {
		fake := &hubtest.Fake{}
		s := &Server{b: fake}
		_, err := s.ResumeDelegation(callAs(t.Context(), tc.who), connect.NewRequest(&pb.ResumeDelegationRequest{}))
		if tc.code == 0 {
			if err != nil {
				t.Fatalf("owner: %v", err)
			}
			if fake.Called("ResumeDelegation") != 1 {
				t.Errorf("owner: backend calls = %v", fake.Calls)
			}
			continue
		}
		if got := connect.CodeOf(err); got != tc.code {
			t.Errorf("caller %q: code %v, want %v (%v)", tc.who, got, tc.code, err)
		}
		if fake.Called("ResumeDelegation") != 0 {
			t.Errorf("caller %q: the denied call reached the hub: %v", tc.who, fake.Calls)
		}
	}
}

// TestResumeDelegation_KeepsTheHubsErrorWords pins the judgment the lift
// keeps: unlike the window's sentinel floor, the brake's refusals — a
// follower's, a persist that failed — ride Unknown with the hub's own
// sentence, so a client can only show it, never branch on it.
func TestResumeDelegation_KeepsTheHubsErrorWords(t *testing.T) {
	follower := errors.New("another gh-hud owns dispatch (pid 4242): dispatch from that one")
	fake := &hubtest.Fake{Err: follower}
	s := &Server{b: fake}
	_, err := s.ResumeDelegation(callAs(t.Context(), hub.CallerOwner), connect.NewRequest(&pb.ResumeDelegationRequest{}))
	if got := connect.CodeOf(err); got != connect.CodeUnknown {
		t.Errorf("code = %v, want Unknown keeping the hub's words (%v)", got, err)
	}
	if !strings.Contains(err.Error(), "another gh-hud owns dispatch") {
		t.Errorf("error = %v, want the hub's own sentence kept", err)
	}
}

// TestResumeDelegation_ReachTheHubOverTheSocket covers the hub's own
// front door: the socket vouches the owner, the lift reaches the backend
// whole, and the client method carries it (client.go).
func TestResumeDelegation_ReachTheHubOverTheSocket(t *testing.T) {
	fake := &hubtest.Fake{}
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	if err := c.ResumeDelegation(t.Context()); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if fake.Called("ResumeDelegation") != 1 {
		t.Errorf("no %q in %v", "ResumeDelegation", fake.Calls)
	}
}

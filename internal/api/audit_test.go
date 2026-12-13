package api

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
)

// The attempt record's tests (T056, FR-019): every attempt — accepted or
// refused, refused at the gate or beneath it — leaves exactly the entry
// the data model draws, attributed to the caller the trust boundary
// vouched for; the flood a hostile caller can mint is coalesced per
// caller, bounded by the window and the repeat count; and the free text
// a payload could reach is capped on a rune boundary. The clock is the
// injected one throughout (auditWhen below), advanced by hand, so the
// window math is exact — nothing here sleeps.

// auditWhen is the moment every entry in these tests is stamped at, in
// UTC already, so what the entry carries needs no translation.
var auditWhen = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

// fixtureCaseID is the case the audit fixtures carry: a well-formed
// shared_failure id, so a gate or bounds refusal echoes it raw.
const fixtureCaseID = "shared_failure|acme/r|OSV-Scanner"

// auditSnap is the snapshot auditedAction reads: one case with a
// two-action escalation — index 0 a workflow re-run, index 1 an undoable
// no-op push — so a refusal that still knows its action resolves one,
// and an index outside them resolves nothing.
func auditSnap() hub.Snapshot {
	return hub.Snapshot{Cases: []dispatch.Case{{
		ID:    fixtureCaseID,
		Kind:  dispatch.CaseSharedFailure,
		Repo:  "acme/r",
		Check: "OSV-Scanner",
		Decision: &dispatch.Decision{
			Kind: dispatch.DecideEscalate,
			Actions: []dispatch.CaseAction{
				{Kind: dispatch.CaseActionRerunWorkflow, Repo: "acme/r", RunID: 123456, Label: "Re-run the scan"},
				{Kind: dispatch.CaseActionNoopPush, Repo: "acme/r", Branch: "tide", PRNumbers: []int64{7}, Label: "Nudge the checks"},
			},
		},
	}}}
}

// fakeClock is the clock an auditLog takes here: now() answered by hand,
// advanced between calls, so a window's math runs on chosen instants.
type fakeClock struct {
	at time.Time
}

func (c *fakeClock) now() time.Time { return c.at }

// auditRecorder is the sink an auditLog writes to here: every entry
// kept, in order, for the assertions to read.
type auditRecorder struct {
	entries []AuditEntry
}

// WriteAudit records one attempt's entry.
func (r *auditRecorder) WriteAudit(e AuditEntry) {
	r.entries = append(r.entries, e)
}

// auditServer wires a Server around the fake whose every attempt lands
// in rec, stamped at the clock's moment.
func auditServer(fake *hubtest.Fake, rec *auditRecorder, clk *fakeClock) *Server {
	return &Server{b: fake, audit: newAuditLog(rec, clk.now)}
}

// oneEntry is the record the caller expects exactly one of.
func oneEntry(t *testing.T, rec *auditRecorder) AuditEntry {
	t.Helper()
	if len(rec.entries) != 1 {
		t.Fatalf("audit entries = %d, want one: %+v", len(rec.entries), rec.entries)
	}
	return rec.entries[0]
}

// TestExecuteCaseAction_AuditsEveryAttemptAsItsOutcome holds FR-019's
// duty — every attempt recorded, by how it ended — for the execution's
// half: each backend answer lands as its spelled outcome (executed,
// rejected, error), its text the entry's detail, its kind and target the
// best-effort read of the live snapshot — resolved when the snapshot
// still holds what was tapped, empty when it doesn't (an unknown case, a
// malformed id, an index outside the decision). A loud result proves the
// entry's own bound end to end.
func TestExecuteCaseAction_AuditsEveryAttemptAsItsOutcome(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fake        *hubtest.Fake
		caseID      string
		index       int32
		wantCaseID  string
		wantOutcome string
		wantKind    string
		wantTarget  string
		wantDetail  string // exact when !capped
		capped      bool   // detail capped at the bound instead of exact
	}{
		{"ok", &hubtest.Fake{Snap: auditSnap(), Exec: &dispatch.ExecutionResult{Status: dispatch.ExecutionOK, Result: "the hub's own one-line account"}},
			fixtureCaseID, 0, fixtureCaseID, auditExecuted, "rerun_workflow", "acme/r/123456", "the hub's own one-line account", false},
		{"pending_undo", &hubtest.Fake{Snap: auditSnap(), Exec: &dispatch.ExecutionResult{Status: dispatch.ExecutionPendingUndo, Result: "the window's own text"}},
			fixtureCaseID, 1, fixtureCaseID, auditExecuted, "noop_push", "acme/r:tide", "the window's own text", false},
		{"superseded in the result", &hubtest.Fake{Snap: auditSnap(), Exec: &dispatch.ExecutionResult{Status: dispatch.ExecutionSuperseded, Result: "rerun_workflow on acme/r run 123456: the case closed — nothing ran"}},
			fixtureCaseID, 0, fixtureCaseID, auditRejected, "rerun_workflow", "acme/r/123456", "rerun_workflow on acme/r run 123456: the case closed — nothing ran", false},
		{"error in the result", &hubtest.Fake{Snap: auditSnap(), Exec: &dispatch.ExecutionResult{Status: dispatch.ExecutionError, Result: "rerun_workflow on acme/r run 123456: GitHub says not found — the target may have been deleted"}},
			fixtureCaseID, 0, fixtureCaseID, auditError, "rerun_workflow", "acme/r/123456", "rerun_workflow on acme/r run 123456: GitHub says not found — the target may have been deleted", false},
		{"unknown case", &hubtest.Fake{Err: dispatch.ErrUnknownCase},
			fixtureCaseID, 0, fixtureCaseID, auditRejected, "", "", "unknown case", false},
		{"index out of range", &hubtest.Fake{Snap: auditSnap(), Err: fmt.Errorf("%w: 9 isn't among the decision's 2 actions", dispatch.ErrIndexOutOfRange)},
			fixtureCaseID, 9, fixtureCaseID, auditRejected, "", "", "action index out of range: 9 isn't among the decision's 2 actions", false},
		{"already in flight", &hubtest.Fake{Snap: auditSnap(), Err: dispatch.ErrInFlight},
			fixtureCaseID, 0, fixtureCaseID, auditRejected, "rerun_workflow", "acme/r/123456", "action already in flight", false},
		{"malformed case id", &hubtest.Fake{Err: fmt.Errorf("%w: it's empty (id: %s)", dispatch.ErrBadCaseID, dispatch.AuditEcho(""))},
			"", 0, `""`, auditRejected, "", "", "invalid case id: it's empty (id: \"\")", false},
		{"kind not wired", &hubtest.Fake{Snap: auditSnap(), Err: dispatch.ErrNotWired},
			fixtureCaseID, 1, fixtureCaseID, auditRejected, "noop_push", "acme/r:tide", "action kind not wired up yet", false},
		{"unmapped failure", &hubtest.Fake{Snap: auditSnap(), Err: errors.New("the hub's own message")},
			fixtureCaseID, 0, fixtureCaseID, auditError, "rerun_workflow", "acme/r/123456", "the hub's own message", false},
		{"a loud result capped at the bound", &hubtest.Fake{Snap: auditSnap(), Exec: &dispatch.ExecutionResult{Status: dispatch.ExecutionOK, Result: strings.Repeat("é", 3000)}},
			fixtureCaseID, 0, fixtureCaseID, auditExecuted, "rerun_workflow", "acme/r/123456", "", true},
	} {
		rec, clk := &auditRecorder{}, &fakeClock{at: auditWhen}
		s := auditServer(tc.fake, rec, clk)
		_, _ = s.ExecuteCaseAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: tc.caseID, ActionIndex: tc.index}))
		e := oneEntry(t, rec)
		if e.Caller != hub.CallerOwner || e.CaseID != tc.wantCaseID || e.ActionIndex != int(tc.index) ||
			e.Kind != tc.wantKind || e.Target != tc.wantTarget || e.Outcome != tc.wantOutcome {
			t.Errorf("%s: entry = %+v, want %s/%s on %q index %d as %s",
				tc.name, e, tc.wantOutcome, tc.wantKind, tc.wantCaseID, tc.index, hub.CallerOwner)
		}
		if !e.TS.Equal(auditWhen) {
			t.Errorf("%s: ts = %v, want the injected %v", tc.name, e.TS, auditWhen)
		}
		if tc.capped {
			if len(e.Detail) > maxAuditField || !strings.HasSuffix(e.Detail, auditEllipsis) || !utf8.ValidString(e.Detail) {
				t.Errorf("%s: detail = %d bytes, want it capped at %d with the %q marker and whole runes",
					tc.name, len(e.Detail), maxAuditField, auditEllipsis)
			}
			continue
		}
		if e.Detail != tc.wantDetail {
			t.Errorf("%s: detail = %q, want %q", tc.name, e.Detail, tc.wantDetail)
		}
	}
}

// TestCancelPendingAction_AuditsEveryAttemptAsItsOutcome holds the
// cancel's half of FR-019: every attempt recorded, the kind spelled
// cancel — a cancel is not an action of a decision, whatever it meant to
// stop — its target still the window's action read best-effort, and its
// ending one of the two a cancel can take: cancelled, or error saying
// why nothing stood to stop. The bounds refusal rejects like any refusal.
func TestCancelPendingAction_AuditsEveryAttemptAsItsOutcome(t *testing.T) {
	for _, tc := range []struct {
		name        string
		fake        *hubtest.Fake
		caseID      string
		wantCaseID  string
		wantOutcome string
		wantTarget  string
		wantDetail  string
	}{
		{"cancelled", &hubtest.Fake{Snap: auditSnap(), Cancel: &dispatch.ExecutionResult{Status: dispatch.ExecutionCancelled, Result: "Cancelled noop_push on acme/r:tide — nothing ran"}},
			fixtureCaseID, fixtureCaseID, auditCancelled, "acme/r/123456", "Cancelled noop_push on acme/r:tide — nothing ran"},
		{"nothing stood to stop", &hubtest.Fake{Snap: auditSnap(), Cancel: &dispatch.ExecutionResult{Status: dispatch.ExecutionError, Result: "Nothing to cancel: no undo window is open for that case action"}},
			fixtureCaseID, fixtureCaseID, auditError, "acme/r/123456", "Nothing to cancel: no undo window is open for that case action"},
		{"malformed case id", &hubtest.Fake{Err: fmt.Errorf("%w: it's empty (id: %s)", dispatch.ErrBadCaseID, dispatch.AuditEcho(""))},
			"", `""`, auditRejected, "", "invalid case id: it's empty (id: \"\")"},
		{"unmapped failure", &hubtest.Fake{Snap: auditSnap(), Err: errors.New("the hub's own message")},
			fixtureCaseID, fixtureCaseID, auditError, "acme/r/123456", "the hub's own message"},
	} {
		rec, clk := &auditRecorder{}, &fakeClock{at: auditWhen}
		s := auditServer(tc.fake, rec, clk)
		_, _ = s.CancelPendingAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.CancelPendingActionRequest{CaseId: tc.caseID, ActionIndex: 0}))
		e := oneEntry(t, rec)
		if e.Caller != hub.CallerOwner || e.CaseID != tc.wantCaseID || e.ActionIndex != 0 ||
			e.Kind != auditKindCancel || e.Target != tc.wantTarget || e.Outcome != tc.wantOutcome ||
			e.Detail != tc.wantDetail {
			t.Errorf("%s: entry = %+v, want %s as the owner on %q, kind %s, target %q, detail %q",
				tc.name, e, tc.wantOutcome, tc.wantCaseID, auditKindCancel, tc.wantTarget, tc.wantDetail)
		}
		if !e.TS.Equal(auditWhen) {
			t.Errorf("%s: ts = %v, want the injected %v", tc.name, e.TS, auditWhen)
		}
	}
}

// TestAuditGate_RecordsWhoWasRefused holds the record's other half: the
// refusal that never reached the backend still leaves its entry — who
// the gate refused (the boundary's verdict, or unverified when no
// listener stamped one), the id they named (raw while it passes its
// bounds), and the gate's own sentence — with no kind or target, nothing
// resolved before any lookup could run, and no snapshot read spent on
// the refusal: the fake's Calls stay empty, so a flood stays cheap to
// refuse.
func TestAuditGate_RecordsWhoWasRefused(t *testing.T) {
	for _, tc := range []struct {
		who  string
		want string
	}{
		{hub.CallerAgent, hub.CallerAgent},
		{"", auditCallerUnverified},
	} {
		for _, rpc := range []struct {
			name string
			kind string
			call func(*Server) error
		}{
			{"execute", "", func(s *Server) error {
				_, err := s.ExecuteCaseAction(callAs(t.Context(), tc.who),
					connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: fixtureCaseID, ActionIndex: 0}))
				return err
			}},
			{"cancel", auditKindCancel, func(s *Server) error {
				_, err := s.CancelPendingAction(callAs(t.Context(), tc.who),
					connect.NewRequest(&pb.CancelPendingActionRequest{CaseId: fixtureCaseID, ActionIndex: 0}))
				return err
			}},
		} {
			fake := &hubtest.Fake{Snap: auditSnap()}
			rec, clk := &auditRecorder{}, &fakeClock{at: auditWhen}
			s := auditServer(fake, rec, clk)
			if err := rpc.call(s); connect.CodeOf(err) != connect.CodePermissionDenied {
				t.Fatalf("%s as %q: %v, want the gate's refusal", rpc.name, tc.who, err)
			}
			if n := fake.Called("ExecuteCaseAction") + fake.Called("CancelPendingAction"); n != 0 {
				t.Errorf("%s as %q: the refusal reached the hub: %v", rpc.name, tc.who, fake.Calls)
			}
			e := oneEntry(t, rec)
			if e.Caller != tc.want || e.CaseID != fixtureCaseID || e.ActionIndex != 0 ||
				e.Kind != rpc.kind || e.Target != "" || e.Outcome != auditRejected {
				t.Errorf("%s as %q: entry = %+v, want %s refused on %q, kind %q, target empty",
					rpc.name, tc.who, e, auditRejected, fixtureCaseID, rpc.kind)
			}
			if !strings.Contains(e.Detail, "permission_denied") {
				t.Errorf("%s as %q: detail = %q, want the gate's own sentence with its code", rpc.name, tc.who, e.Detail)
			}
		}
	}
}

// TestAuditLog_CoalescesRepeatsPerCaller holds the flood's bound: a
// caller's rejections coalesce to one entry per window — a minute — no
// matter how many ids they cycle through, because the window is keyed by
// the caller alone (the id is attacker-chosen payload; a caller+case key
// would hand the flood a fresh bucket per tap). The entry that next
// surfaces carries the count it stands for.
func TestAuditLog_CoalescesRepeatsPerCaller(t *testing.T) {
	fake := &hubtest.Fake{Err: dispatch.ErrUnknownCase} // every tap refused
	rec, clk := &auditRecorder{}, &fakeClock{at: auditWhen}
	s := auditServer(fake, rec, clk)
	tap := func(id string) {
		t.Helper()
		_, _ = s.ExecuteCaseAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: id, ActionIndex: 0}))
	}
	tap("shared_failure|acme/one|OSV-Scanner")
	clk.at = clk.at.Add(10 * time.Second)
	tap("shared_failure|acme/two|OSV-Scanner")
	clk.at = clk.at.Add(10 * time.Second)
	tap("shared_failure|acme/three|OSV-Scanner")
	if len(rec.entries) != 1 {
		t.Fatalf("entries after three refusals inside the window = %d, want one: %+v", len(rec.entries), rec.entries)
	}
	clk.at = clk.at.Add(auditWindow)
	tap("shared_failure|acme/four|OSV-Scanner")
	if len(rec.entries) != 2 {
		t.Fatalf("entries after the window passed = %d, want two: %+v", len(rec.entries), rec.entries)
	}
	last := rec.entries[1]
	if last.CaseID != "shared_failure|acme/four|OSV-Scanner" {
		t.Errorf("the surfaced entry names %q, want the tap that opened the window", last.CaseID)
	}
	if last.Detail != "unknown case; repeated 2 more times" {
		t.Errorf("detail = %q, want the carried count", last.Detail)
	}
}

// TestAuditLog_AcceptedAttemptsPassUnthrottled holds what the window
// never touches: an accepted tap always earns its own line — inside a
// live rejection window or out — and it neither opens, resets, nor
// drains one: the rejection held after it stays held, and it surfaces
// with the count it owed all along. The backend flips between refusal
// and acceptance by hand (fake.Err), one caller throughout.
func TestAuditLog_AcceptedAttemptsPassUnthrottled(t *testing.T) {
	fake := &hubtest.Fake{Snap: auditSnap()}
	rec, clk := &auditRecorder{}, &fakeClock{at: auditWhen}
	s := auditServer(fake, rec, clk)
	tap := func() {
		t.Helper()
		_, _ = s.ExecuteCaseAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: fixtureCaseID, ActionIndex: 0}))
	}
	fake.Err = dispatch.ErrUnknownCase
	tap() // the first refusal opens the window with its entry
	fake.Err = nil
	clk.at = clk.at.Add(10 * time.Second)
	tap() // the accepted tap lands its own line inside the live window
	fake.Err = dispatch.ErrUnknownCase
	clk.at = clk.at.Add(10 * time.Second)
	tap() // held — the accepted entry reset nothing
	fake.Err = nil
	clk.at = clk.at.Add(10 * time.Second)
	tap() // and still never touches the window
	fake.Err = dispatch.ErrUnknownCase
	clk.at = clk.at.Add(auditWindow)
	tap() // the window passed, so the held refusal surfaces with its count
	want := []string{auditRejected, auditExecuted, auditExecuted, auditRejected}
	if len(rec.entries) != len(want) {
		t.Fatalf("entries = %d, want %d: %+v", len(rec.entries), len(want), rec.entries)
	}
	for i, out := range want {
		if rec.entries[i].Outcome != out {
			t.Errorf("entry %d outcome = %q, want %q", i, rec.entries[i].Outcome, out)
		}
	}
	if last := rec.entries[len(want)-1]; last.Detail != "unknown case; repeated 1 more times" {
		t.Errorf("last detail = %q, want the count the accepted entries left standing", last.Detail)
	}
}

// TestAuditLog_TwoCallersKeepSeparateWindows holds the window's key: each
// caller's bucket is their own. The two refusal-only callers here — the
// agent, and a caller no listener vouched for — never reach the backend
// (the gate holds them), so the test also holds the gate refusals'
// coalescing: one window per caller, each carrying its own count.
func TestAuditLog_TwoCallersKeepSeparateWindows(t *testing.T) {
	fake := &hubtest.Fake{}
	rec, clk := &auditRecorder{}, &fakeClock{at: auditWhen}
	s := auditServer(fake, rec, clk)
	tap := func(who string) {
		t.Helper()
		_, _ = s.ExecuteCaseAction(callAs(t.Context(), who),
			connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: fixtureCaseID, ActionIndex: 0}))
	}
	tap(hub.CallerAgent) // the agent's window opens
	clk.at = clk.at.Add(10 * time.Second)
	tap("") // and the stranger's, unmixed
	clk.at = clk.at.Add(10 * time.Second)
	tap(hub.CallerAgent) // held by the agent's window
	clk.at = clk.at.Add(10 * time.Second)
	tap("")                          // held by its own
	clk.at = clk.at.Add(time.Minute) // a minute past each opening
	tap(hub.CallerAgent)
	tap("")
	if len(rec.entries) != 4 {
		t.Fatalf("entries = %d, want one per caller per window: %+v", len(rec.entries), rec.entries)
	}
	for i, want := range []string{hub.CallerAgent, auditCallerUnverified, hub.CallerAgent, auditCallerUnverified} {
		if rec.entries[i].Caller != want {
			t.Errorf("entry %d caller = %q, want %q", i, rec.entries[i].Caller, want)
		}
	}
	for _, i := range []int{2, 3} {
		if !strings.HasSuffix(rec.entries[i].Detail, "; repeated 1 more times") {
			t.Errorf("entry %d detail = %q, want the one refusal it stood for carried", i, rec.entries[i].Detail)
		}
	}
}

// TestAuditLog_CounterSaturatesAtItsBound holds the counter's own bound —
// the flood can't mint a loud line out of the count itself: however many
// rejections the window swallows, the entry that surfaces says at most
// maxAuditRepeat of them.
func TestAuditLog_CounterSaturatesAtItsBound(t *testing.T) {
	rec, clk := &auditRecorder{}, &fakeClock{at: auditWhen}
	log := newAuditLog(rec, clk.now)
	for range maxAuditRepeat + 50 {
		log.emit(AuditEntry{Caller: hub.CallerOwner, Outcome: auditRejected, Detail: "unknown case"})
	}
	if len(rec.entries) != 1 {
		t.Fatalf("entries inside the window = %d, want one: %+v", len(rec.entries), rec.entries)
	}
	clk.at = clk.at.Add(auditWindow)
	log.emit(AuditEntry{Caller: hub.CallerOwner, Outcome: auditRejected, Detail: "unknown case"})
	if len(rec.entries) != 2 {
		t.Fatalf("entries after the window = %d, want two: %+v", len(rec.entries), rec.entries)
	}
	if last := rec.entries[1]; last.Detail != fmt.Sprintf("unknown case; repeated %d more times", maxAuditRepeat) {
		t.Errorf("detail = %q, want the count saturated at its bound", last.Detail)
	}
}

// TestAuditCaseID_EchoesRawOnlyPastTheBounds holds FR-006's stance at the
// record: a well-formed id crosses raw — it has passed its bounds — and
// one that hasn't crosses as the sanitized echo (dispatch.AuditEcho:
// control characters folded into escapes, the rest cut short), so the
// raw bytes never ride the log past the bounds.
func TestAuditCaseID_EchoesRawOnlyPastTheBounds(t *testing.T) {
	for _, tc := range []struct {
		id   string
		want string
	}{
		{fixtureCaseID, fixtureCaseID},
		{"review_reply|acme/r|#7", "review_reply|acme/r|#7"},
		{"", `""`},
		{"bad\nid", `"bad\nid"`},
		{strings.Repeat("x", 600), `"` + strings.Repeat("x", 30) + `…`},
	} {
		if got := auditCaseID(tc.id); got != tc.want {
			t.Errorf("auditCaseID(%q) = %q, want %q", tc.id, got, tc.want)
		}
	}
}

// TestAuditBounded_CapsFreeTextOnRuneBoundaries holds the entry's own
// bound (data-model.md: beyond 4 KiB, truncated with ellipsis marker): a
// field that fits crosses whole, a longer one is cut just under the
// bound on a rune boundary — a multibyte character never split — and the
// cut is marked.
func TestAuditBounded_CapsFreeTextOnRuneBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{"fits whole", strings.Repeat("a", maxAuditField), strings.Repeat("a", maxAuditField)},
		{"one byte over", strings.Repeat("a", maxAuditField+1), strings.Repeat("a", maxAuditField-len(auditEllipsis)) + auditEllipsis},
		{"multibyte cut on the boundary", strings.Repeat("é", 3000), strings.Repeat("é", 2046) + auditEllipsis},
	} {
		got := auditBounded(tc.in)
		if got != tc.want {
			t.Errorf("%s: got %q…, want %q…", tc.name, got[:min(32, len(got))], tc.want[:min(32, len(tc.want))])
		}
		if len(got) > maxAuditField {
			t.Errorf("%s: %d bytes, over the %d bound", tc.name, len(got), maxAuditField)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%s: the cut left invalid UTF-8", tc.name)
		}
	}
}

// TestAuditTarget_SpellsTheDataModelShapes holds the target's three
// canonical forms (data-model.md, AuditEntry) — repo/run_id for a
// workflow re-run, repo:branch for a no-op push with its branch, and
// repo#pr (or the repo alone) for everything else — the
// machine-joinable spellings, not dispatch's prose ones.
func TestAuditTarget_SpellsTheDataModelShapes(t *testing.T) {
	for _, tc := range []struct {
		name string
		a    dispatch.CaseAction
		want string
	}{
		{"a workflow re-run names its run", dispatch.CaseAction{Kind: dispatch.CaseActionRerunWorkflow, Repo: "acme/r", RunID: 123456}, "acme/r/123456"},
		{"a check re-run names its PRs", dispatch.CaseAction{Kind: dispatch.CaseActionRerunCheck, Repo: "acme/r", JobName: "OSV-Scanner", PRNumbers: []int64{7, 9}}, "acme/r#7, acme/r#9"},
		{"a reinspection names its repo", dispatch.CaseAction{Kind: dispatch.CaseActionReinspect, Repo: "acme/r"}, "acme/r"},
		{"a comment names its PR", dispatch.CaseAction{Kind: dispatch.CaseActionPostComment, Repo: "acme/r", PRNumbers: []int64{7}}, "acme/r#7"},
		{"a no-op push names its branch", dispatch.CaseAction{Kind: dispatch.CaseActionNoopPush, Repo: "acme/r", Branch: "tide"}, "acme/r:tide"},
		{"a branch-less no-op push falls back to its PR", dispatch.CaseAction{Kind: dispatch.CaseActionNoopPush, Repo: "acme/r", PRNumbers: []int64{7}}, "acme/r#7"},
		{"a dispatch names its PR", dispatch.CaseAction{Kind: dispatch.CaseActionDispatch, Repo: "acme/r", PRNumbers: []int64{7}}, "acme/r#7"},
	} {
		if got := auditTarget(tc.a); got != tc.want {
			t.Errorf("%s: auditTarget = %q, want %q", tc.name, got, tc.want)
		}
	}
}

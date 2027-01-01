// T014 (#322; quickstart's scenario 3 — US1's first two scenarios;
// FR-007, SC-001, SC-003): the low-risk tap flow, integration. A case
// opened by the rules and an escalate decision applied through the inbox
// carry immediate-tier actions; a tap on ExecuteCaseAction lands on the
// GitHub side effect through the fake client T010 stands in
// Dispatcher.caseGitHub — the whole road a live hub runs, without a live
// GitHub (research.md's Decision 10: no test talks to the network): the
// guards (supervisor_execute.go), the tier routing, and the typed backend
// calls (FR-002) included, with the calls the tap made recorded.
//
// reinspect is immediate-tier too, but its backend is the run
// reinspection flow (Dispatcher.Reinspect, finish.go): it owes no call
// to caseGitHub, and the flow matches records by run id — a case id is
// never one — so its tap's reachable outcome is a deterministic miss,
// answered with the arm's own honest sentence
// (ReinspectAnswersItsOutcome below); the fake's silence is still the
// proof no side effect was spent.
//
// T020 (#322; FR-017, quickstart's scenario 8): the GitHub-failure arm of
// the same tap flow. The fake loads each class — the mapped three in gh's
// own spelling, the unmapped set beyond them (a 5xx, a timeout) — and
// every one comes back answered inside the result with status error: a
// distinct, human-readable sentence per mapped class, the generic
// kind-plus-re-tap hint for everything else, and the failure's own bytes
// (the token, the raw body, control characters), riding every loaded
// error, never in the text. A failed tap leaves the decision standing
// and its claim gone, so the re-tap the hint advises actually runs —
// handled, never a crash, never a corrupted case (FR-017's close).
//
// T012 (#322; FR-015, FR-019; spec.md's edge cases — the out-of-bounds
// index, the unknown case, the tap gone stale, the double tap): the guard
// floor on its own, unit-tested where T014 ran the whole road through it.
// A tap's action_index is measured against the live decision the tap
// finds; both edges the bounds keep run, and everything past them answers
// ErrIndexOutOfRange — one of the typed sentinels the thin API handler
// maps to its own gRPC code — never a neighboring guard's answer, because
// each guard fires in the order a tap meets it. No rejection reaches a
// backend: the fake's silence is every bounce's proof. And FR-019's first
// tap wins is the floor's last step: a running tap holds the (case,
// action) pair across its side effect, a second tap on that pair bounces
// with nothing shared, and the pair — not the case — is what it holds.
//
// T024 (#322; FR-010, FR-014, FR-019; US2's scenarios 1-2, quickstart's
// scenario 4): the undo window's tap side, the deferred commit's opening
// move. An undoable tap — a no-op push, a task start — opens its window
// rather than running: pending_undo answered, the kind, target and
// window spelled in the result, and nothing run — the fake holding no
// call while a window stands. The claim goes with the window: the pair
// bounces a second tap while the case's other pairs run — its other
// undoable opens a window of its own, its immediate one commits on tap —
// and the window's cancel frees the pair for a fresh window. Every
// window the test opens it closes, so no timer outlives it.
//
// T026 (#322; FR-007, FR-010; US2's scenarios, quickstart's scenario
// 4's expiry half): the noop_push backend, at the window's expiry. The
// commit resolves the target against the case it reads — the named
// branch proved a live PR head among the case's live PRs, the lone
// PR's head taken when no branch was named — and pushes the empty
// commit through the fake standing where the bot's composed client
// goes (Dispatcher.caseNoopGitHub): the whole road a live hub runs at
// expiry, minus the ~5 s wait, the window committed by hand —
// commitPending, what its timer fires — so the landing is observed
// now and its timer stopped: no window a test opens outlives it. A
// branch that isn't the case's to push — drifted, or another PR's
// entirely — is refused superseded with nothing pushed; a push GitHub
// refused is answered inside the result, the branch-moved refusal and
// the missing bot token with sentences of their own, the mapped
// classes with the immediate tier's.
//
// T021 (#322; FR-010, FR-019; data-model.md's PendingAction, both its
// fire edges; US2's three scenarios): the undo window's timer
// lifecycle, unit-tested where it lives. The tap arms it — the window
// read out of Dispatcher.pending the way its cancel and its expiry
// read it: the case and index echoed, the action copied whole from the
// decision, the expiry at created + the ~5 s undoWindow, the timer
// live. The cancel stops it — and a stale fire that races in anyway
// commits nothing, records nothing, releases nothing, even against the
// fresh window the freed pair opens (FR-019: the release belongs to
// whoever ends the window, and this one was ended by the cancel). And
// the one test that lets the armed timer do its own work waits the
// window out — the suite's single real wait, paid where the timer is
// the thing under test, T026/T027 having handed commitPending its
// commit to avoid it — so the real fire is observed: the commit lands
// on its own timer with no landing early, and a fire on a pair whose
// decision lapsed mid-window lands suppressed, nothing run. Every
// window the tests open they close, so no timer outlives them.

package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/model"
)

// actionableCase opens the supervised OSV case over PRs 1 and 2 in acme/r,
// stands the fake GitHub client where execImmediate takes it —
// Dispatcher.caseGitHub, which without one falls back to the real gh a
// test must never ask — and applies an escalate decision carrying
// actions through the inbox, the way a supervisor's answer arrives:
// checked by checkDecision (T007), its facts stamped from the live case,
// each action paired with its label as the option a prose-only client
// reads (FR-004). The decision comes back live, so a tap has everything
// to run, and the case's id goes with it.
func actionableCase(t *testing.T, actions []CaseAction) (*Dispatcher, *fakeCaseGitHub, string) {
	t.Helper()
	d, items := supervisedCase(t)
	case1 := "shared_failure|acme/r|OSV"
	fake := &fakeCaseGitHub{}
	d.caseGitHub = fake
	options := make([]string, len(actions))
	for i, a := range actions {
		options[i] = a.Label
	}
	dropDecision(t, d, "moves.json", Decision{Case: case1, Kind: DecideEscalate,
		Summary: "The supervisor's moves, ready to run",
		Options: options, Actions: actions, By: "hud-supervisor"})
	d.AutoMerge(context.Background(), items)
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Decision == nil || !caseActionsEqual(cs[0].Decision.Actions, actions) {
		t.Fatalf("cases = %+v, want the one case decided with the actions it was dropped with", cs)
	}
	return d, fake, case1
}

// nothingRan says no tap reached a backend: not one rerun, comment, or
// rerun_check scan step recorded — no head-branch read, no failed-run
// page, no match re-run. The guards refuse before any dispatch runs, so
// the fake's silence is the observable side of every bounce below — a
// refused tap spent no side effect.
func nothingRan(t *testing.T, fake *fakeCaseGitHub) {
	t.Helper()
	if len(fake.rerunWorkflows) != 0 || len(fake.postComments) != 0 ||
		len(fake.prHeadBranches) != 0 || len(fake.failedRunsByBranch) != 0 || len(fake.rerunFailedJobs) != 0 {
		t.Errorf("recorded %d reruns, %d comments, %d head-branch reads, %d failed-run pages, %d re-runs, want nothing: a refused tap runs no side effect",
			len(fake.rerunWorkflows), len(fake.postComments), len(fake.prHeadBranches),
			len(fake.failedRunsByBranch), len(fake.rerunFailedJobs))
	}
}

// T014 (quickstart's scenario 3; US1's scenarios 1 and 2): tapping the
// rerun_workflow and post_comment actions runs each on the fake GitHub
// client and answers ok — the human-readable line FR-017's allowlist
// builds and the case and action echoed for correlation (FR-014) — with
// the tap's call recorded exactly as execImmediate passed it, and only
// the tapped kind's backend reached. First tap wins is in flight only
// (FR-019): a landed tap holds no claim, so the same action taps again
// and runs again.
func TestExecuteCaseAction_LowRiskTapFlow(t *testing.T) {
	rerun := caseActionOf(CaseActionRerunWorkflow)
	rerun.Label = "Re-run the failed workflow"
	rerun.RunID = 123                              // scenario 3's run
	comment := caseActionOf(CaseActionPostComment) // the case's PR 1, posting "/ok-to-test"
	comment.Label = "Post /ok-to-test"
	d, fake, case1 := actionableCase(t, []CaseAction{rerun, comment})
	ctx := context.Background()

	// Action 0 — rerun_workflow: routed to the actions re-run, answered ok.
	res, err := d.ExecuteCaseAction(ctx, case1, 0)
	if err != nil {
		t.Fatalf("tap 0: %v", err)
	}
	if res.Status != ExecutionOK {
		t.Errorf("tap 0: status = %q, want %q", res.Status, ExecutionOK)
	}
	if res.Result != "Re-ran workflow 123 on acme/r" {
		t.Errorf("tap 0: result = %q, want the run and the repo it re-ran", res.Result)
	}
	if res.CaseID != case1 || res.ActionIndex != 0 {
		t.Errorf("tap 0: case %q action %d, want %q 0", res.CaseID, res.ActionIndex, case1)
	}
	if got := fake.rerunWorkflows; len(got) != 1 || got[0] != (rerunWorkflowCall{Repo: "acme/r", RunID: 123}) {
		t.Errorf("rerunWorkflows = %+v, want the one call on acme/r run 123", got)
	}
	if len(fake.postComments) != 0 || len(fake.prHeadBranches) != 0 || len(fake.failedRunsByBranch) != 0 {
		t.Errorf("tap 0 reached beyond its kind: %d comments, %d head-branch reads, %d failed-run pages",
			len(fake.postComments), len(fake.prHeadBranches), len(fake.failedRunsByBranch))
	}

	// Action 1 — post_comment: the allowlisted command posts to the case's PR.
	res, err = d.ExecuteCaseAction(ctx, case1, 1)
	if err != nil {
		t.Fatalf("tap 1: %v", err)
	}
	if res.Status != ExecutionOK {
		t.Errorf("tap 1: status = %q, want %q", res.Status, ExecutionOK)
	}
	if res.Result != "Posted the comment on acme/r#1" {
		t.Errorf("tap 1: result = %q, want the PR the comment went to", res.Result)
	}
	if res.ActionIndex != 1 {
		t.Errorf("tap 1: action_index = %d, want 1", res.ActionIndex)
	}
	if got := fake.postComments; len(got) != 1 || got[0] != (postCommentCall{Repo: "acme/r", PR: 1, Comment: "/ok-to-test"}) {
		t.Errorf("postComments = %+v, want the one call on acme/r#1 with its command", got)
	}

	// First tap wins is in flight only (FR-019): action 0's claim left
	// with its tap, so re-tapping it runs again — recorded, not bounced.
	res, err = d.ExecuteCaseAction(ctx, case1, 0)
	if err != nil {
		t.Fatalf("re-tap 0: %v", err)
	}
	if res.Status != ExecutionOK {
		t.Errorf("re-tap 0: status = %q, want %q: a landed tap holds no claim", res.Status, ExecutionOK)
	}
	if got := fake.rerunWorkflows; len(got) != 2 {
		t.Errorf("rerunWorkflows = %d calls, want the re-tap recorded too (2)", len(got))
	}
}

// T014 (#322's review; FR-016): rerun_check's failed-run scan runs scoped
// to the case — the action's own PRs when it names them (the scope the
// card showed before the tap), else the live case's PRs, re-read from the
// cases at execution time, never the repo at large, which re-ran other
// PRs' same-named jobs. The scope shows as what the scan recorded over
// the fake's primitives (case_rerun.go's walk): the PRs it resolved, one
// head-branch read each in the scope's order — rerunCheckScope's answer,
// whole — and the pages it read, exactly those resolved branches, never
// the repo-wide unfiltered one a scoped scan must not touch.
func TestExecuteCaseAction_ScopesRerunCheckToTheCase(t *testing.T) {
	named := caseActionOf(CaseActionRerunCheck)
	named.Label = "Re-run OSV on PR 1"
	named.PRNumbers = []int64{1}
	named.JobName = "OSV" // the check the case is about
	bare := caseActionOf(CaseActionRerunCheck)
	bare.Label = "Re-run OSV across the case"
	bare.JobName = "OSV"
	d, fake, case1 := actionableCase(t, []CaseAction{named, bare})
	ctx := context.Background()

	// Action 0 names PR 1: the scan resolves its head alone.
	res, err := d.ExecuteCaseAction(ctx, case1, 0)
	if err != nil {
		t.Fatalf("tap 0: %v", err)
	}
	if res.Status != ExecutionOK || res.Result != `Re-ran check "OSV" on acme/r` {
		t.Errorf("tap 0: %q %q, want ok and the check and repo it re-ran", res.Status, res.Result)
	}
	if got := fake.prHeadBranches; len(got) != 1 || got[0] != (prHeadBranchCall{Repo: "acme/r", PR: 1}) {
		t.Errorf("prHeadBranches = %+v, want the one read scoped to the action's PR 1", got)
	}
	wantPages := []failedRunsByBranchCall{{Repo: "acme/r", Branch: "pr/1", Limit: rerunCheckScan}}
	if got := fake.failedRunsByBranch; !slices.Equal(got, wantPages) {
		t.Errorf("failedRunsByBranch = %+v, want the one page on PR 1's resolved branch", got)
	}
	if got := fake.rerunFailedJobs; len(got) != 1 || got[0] != (rerunFailedJobsCall{Repo: "acme/r", RunID: 1}) {
		t.Errorf("rerunFailedJobs = %+v, want the match the scoped scan found re-run", got)
	}

	// Action 1 names none: the scan resolves the live case's PRs, 1 and
	// 2, and reads each branch's page — never a repo-wide one.
	res, err = d.ExecuteCaseAction(ctx, case1, 1)
	if err != nil {
		t.Fatalf("tap 1: %v", err)
	}
	if res.Status != ExecutionOK {
		t.Errorf("tap 1: status = %q, want %q", res.Status, ExecutionOK)
	}
	heads := fake.prHeadBranches[1:]
	wantHeads := []prHeadBranchCall{{Repo: "acme/r", PR: 1}, {Repo: "acme/r", PR: 2}}
	if !slices.Equal(heads, wantHeads) {
		t.Errorf("prHeadBranches' second scan = %+v, want the live case's PRs [1 2] in the case's order", heads)
	}
	pages := fake.failedRunsByBranch[1:]
	wantBoth := []failedRunsByBranchCall{
		{Repo: "acme/r", Branch: "pr/1", Limit: rerunCheckScan},
		{Repo: "acme/r", Branch: "pr/2", Limit: rerunCheckScan},
	}
	if !slices.Equal(pages, wantBoth) {
		t.Errorf("failedRunsByBranch' second scan = %+v, want the pages on exactly the resolved branches %+v: never the unfiltered one", pages, wantBoth)
	}

	// The kinds nothing tapped stayed untouched.
	if len(fake.rerunWorkflows) != 0 || len(fake.postComments) != 0 {
		t.Errorf("rerun checks reached other backends: %d reruns, %d comments",
			len(fake.rerunWorkflows), len(fake.postComments))
	}
}

// TestExecuteCaseAction_ReinspectAnswersItsOutcome (T014's fourth kind,
// in from the cold; FR-007, FR-017): the reinspect tap's backend is the
// run-reinspection flow (finish.go) — no caseGitHub call to record — and
// its reachable outcome is deterministic: the flow matches records by run
// id, a case id is never one, so the tap finds no finished run to
// re-inspect. The miss is answered inside the result — status error, the
// arm's own honest sentence naming what happened, no re-tap advice a
// retry-seller could hide in — with the case and action echoed for
// correlation (FR-014) and no side effect spent: the fake's silence is
// the proof, the reinspection flow never reaching a call it holds. And
// the miss is stable, not transient: the same tap answers the same
// sentence again.
func TestExecuteCaseAction_ReinspectAnswersItsOutcome(t *testing.T) {
	inspect := caseActionOf(CaseActionReinspect) // the case's PR 1
	// The label is the ok-path sentence's frame with its apostrophe
	// gone: shellMetas refuses the quoted form, and a decision refusing
	// on its label never reaches the tap.
	inspect.Label = "Read the PRs again on acme/r"
	d, fake, case1 := actionableCase(t, []CaseAction{inspect})

	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil {
		t.Fatalf("reinspect tap: ExecuteCaseAction = %v, want the outcome answered inside the result", err)
	}
	if res.Status != ExecutionError {
		t.Errorf("reinspect tap: status = %q, want %q", res.Status, ExecutionError)
	}
	want := "reinspect on acme/r#1 found no finished run to re-inspect for this case"
	if res.Result != want {
		t.Errorf("reinspect tap: result = %q, want %q — the honest miss, not a retry hint", res.Result, want)
	}
	if res.CaseID != case1 || res.ActionIndex != 0 {
		t.Errorf("reinspect tap: echo = %q %d, want %q 0", res.CaseID, res.ActionIndex, case1)
	}
	nothingRan(t, fake)

	// The miss makes no re-tap runnable: the same sentence answers again.
	res, err = d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil || res.Status != ExecutionError || res.Result != want {
		t.Errorf("re-tap: %v, %q %q, want the same honest miss answered again (status %q)",
			err, res.Status, res.Result, ExecutionError)
	}
	nothingRan(t, fake)
}

// TestExecuteCaseAction_IndexValidation (T012; FR-015; spec.md's edge
// case "an action index that is out of bounds for the live decision at
// execution time"): the index is measured against the decision the tap
// finds, not the one the tap left. Both edges the bounds keep run — 0
// names the first action and is never dropped for being zero, the last
// still names one no matter how short the list — and everything past
// them answers ErrIndexOutOfRange, the sentinel the thin handler maps
// OUT_OF_RANGE (contracts/hub-api.md), wrapped with the tapped index and
// the decision's count as the detail. The off-by-one row pins that
// detail whole; every bounced row runs nothing — the fake holds no call,
// so a stray index can't spend a side effect.
func TestExecuteCaseAction_IndexValidation(t *testing.T) {
	rerun := caseActionOf(CaseActionRerunWorkflow)
	comment := caseActionOf(CaseActionPostComment)
	d, fake, case1 := actionableCase(t, []CaseAction{rerun, comment})
	ctx := context.Background()

	for _, tc := range []struct {
		name     string
		index    int
		wantText string
	}{
		{"below the first, the negative", -1, ""},
		{"one past the last, the off-by-one a counted list invites", 2,
			"action index out of range: 2 isn't among the decision's 2 actions"},
		{"far past the end", 9, ""},
	} {
		res, err := d.ExecuteCaseAction(ctx, case1, tc.index)
		if !errors.Is(err, ErrIndexOutOfRange) {
			t.Errorf("%s: ExecuteCaseAction = %v, want ErrIndexOutOfRange", tc.name, err)
		}
		if res != nil {
			t.Errorf("%s: result = %+v, want nil: a bounced index runs nothing", tc.name, res)
		}
		if tc.wantText != "" && err != nil && err.Error() != tc.wantText {
			t.Errorf("%s: err = %q, want %q — the detail carries the index and the count", tc.name, err, tc.wantText)
		}
	}
	nothingRan(t, fake)

	// The edges run. Index 0 is the first action, not an unset zero, and
	// the last index names the last action; each lands on its own backend
	// and echoes its index for correlation (FR-014).
	res, err := d.ExecuteCaseAction(ctx, case1, 0)
	if err != nil {
		t.Fatalf("tap 0: %v", err)
	}
	if res.Status != ExecutionOK || res.ActionIndex != 0 {
		t.Errorf("tap 0: %q %d, want ok with the zero index echoed as the first", res.Status, res.ActionIndex)
	}
	res, err = d.ExecuteCaseAction(ctx, case1, 1)
	if err != nil {
		t.Fatalf("tap 1: %v", err)
	}
	if res.Status != ExecutionOK || res.ActionIndex != 1 {
		t.Errorf("tap 1: %q %d, want ok with the last index echoed", res.Status, res.ActionIndex)
	}
	if len(fake.rerunWorkflows) != 1 || len(fake.postComments) != 1 || len(fake.prHeadBranches) != 0 {
		t.Errorf("edge taps recorded %d reruns, %d comments, %d head-branch reads, want the two edges and nothing else",
			len(fake.rerunWorkflows), len(fake.postComments), len(fake.prHeadBranches))
	}
}

// TestExecuteCaseAction_GuardsAnswerTheirOwnSentinel (T012; T015's guard
// floor; FR-015's "a clear error when the index is invalid, the case is
// unknown, or the decision has been superseded" — three answers a client
// must tell apart): whichever guard a tap trips, the sentinel it gets is
// that guard's own, because the guards fire in the order a tap meets them
// (supervisor_execute.go): the case's existence first, then its decision's
// shape, then the index, then the facts the decision was made on. So an
// unknown case answers unknown whatever index it carries, and a stray
// index on a case with no escalation answers superseded, not out of
// range. The stale tap is here in both its shapes: the one a refresh
// already lapsed — main moved, the escalation left with the facts it was
// decided on — and the only-the-entry-guard-can-see-it one, a decision
// aged past its facts. The intake never serves an escalate over facts it
// doesn't match (applyDecisions filters it while attaching), so that
// fixture is built straight into the plan, and the guard it exercises is
// the backstop that keeps even a hand-served one from running.
func TestExecuteCaseAction_GuardsAnswerTheirOwnSentinel(t *testing.T) {
	case1 := "shared_failure|acme/r|OSV"
	undecided := func(t *testing.T) (*Dispatcher, *fakeCaseGitHub) {
		d, _ := supervisedCase(t)
		fake := &fakeCaseGitHub{}
		d.caseGitHub = fake
		return d, fake
	}
	linkFixDecided := func(t *testing.T) (*Dispatcher, *fakeCaseGitHub) {
		d, items := supervisedCase(t, trainPR(9))
		fake := &fakeCaseGitHub{}
		d.caseGitHub = fake
		dropDecision(t, d, "fix.json", Decision{Case: case1, Kind: DecideLinkFix, FixPR: 9, By: "test"})
		d.AutoMerge(context.Background(), items)
		if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil || cs[0].Decision.Kind != DecideLinkFix {
			t.Fatalf("link_fix fixture: cases = %+v, want the fix linked and its case standing", cs)
		}
		return d, fake
	}
	lapsedEscalate := func(t *testing.T) (*Dispatcher, *fakeCaseGitHub) {
		d, fake, _ := actionableCase(t, []CaseAction{caseActionOf(CaseActionRerunWorkflow)})
		// Main moves: the case re-opens over the new facts, and the
		// escalation, decided on the old ones, leaves it — the lapse
		// TestSupervisorEscalate shows, on a decision carrying actions.
		d.updateTrain([]model.Item{osvPR(1, "m2"), osvPR(2, "m2")})
		if cs := d.Cases(); len(cs) != 1 || cs[0].Decision != nil {
			t.Fatalf("lapsed fixture: cases = %+v, want the case standing with its escalation gone", cs)
		}
		return d, fake
	}
	agedFacts := func(t *testing.T) (*Dispatcher, *fakeCaseGitHub) {
		d, fake, _ := actionableCase(t, []CaseAction{caseActionOf(CaseActionRerunWorkflow)})
		// Built by hand, for the guard no public road can reach: the
		// plan's decision, its facts bent away from the case's own.
		d.mu.Lock()
		dec := d.train.live[case1]
		dec.Facts.BaseOID = "m9"
		d.train.live[case1] = dec
		d.mu.Unlock()
		cs := d.Cases()
		if len(cs) != 1 || cs[0].Decision == nil || cs[0].Decision.Facts.equal(cs[0].CaseFacts) {
			t.Fatalf("aged fixture: cases = %+v, want the escalation attached over facts it no longer matches", cs)
		}
		return d, fake
	}
	superseded := "the case changed since the supervisor looked: no escalation to act on"
	for _, tc := range []struct {
		name  string
		setup func(*testing.T) (*Dispatcher, *fakeCaseGitHub)
		tap   string
		index int
		want  error
		text  string
	}{
		{name: "no case answers the id",
			setup: undecided, tap: "shared_failure|acme/r|Unit",
			want: ErrUnknownCase, text: "unknown case"},
		{name: "existence settles before the index: an unknown case with a stray index still answers unknown",
			setup: undecided, tap: "shared_failure|acme/r|Unit", index: 9,
			want: ErrUnknownCase, text: "unknown case"},
		{name: "an undecided case answers superseded",
			setup: undecided,
			want:  ErrSuperseded, text: superseded},
		{name: "no escalation precedes the index: a stray index on an undecided case still answers superseded",
			setup: undecided, index: -1,
			want: ErrSuperseded, text: superseded},
		{name: "a link_fix decision leaves nothing to act on",
			setup: linkFixDecided,
			want:  ErrSuperseded, text: superseded},
		{name: "the escalate lapsed when main moved: the stale tap answers superseded",
			setup: lapsedEscalate,
			want:  ErrSuperseded, text: superseded},
		{name: "a decision aged past its facts is refused at the entry",
			setup: agedFacts,
			want:  ErrSuperseded, text: "the case changed since the supervisor looked"},
	} {
		d, fake := tc.setup(t)
		tap := tc.tap
		if tap == "" {
			tap = case1
		}
		res, err := d.ExecuteCaseAction(context.Background(), tap, tc.index)
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: ExecuteCaseAction = %v, want its own sentinel %v", tc.name, err, tc.want)
		}
		if res != nil {
			t.Errorf("%s: result = %+v, want nil: a refused tap reports no outcome", tc.name, res)
		}
		if err != nil && err.Error() != tc.text {
			t.Errorf("%s: err = %q, want %q", tc.name, err, tc.text)
		}
		nothingRan(t, fake)
	}
}

// TestExecuteCaseAction_FirstTapWinsOnThePair (T012; FR-019; spec.md's
// edge case "concurrent execution of the same action index by two
// surfaces at once"): the claim a running tap holds is the pair — one
// case, one index — and it spans the side effect, taken before the
// commit-time re-check and released by the landing, the critical section
// FR-019 demands (supervisor_execute.go). The fake's rerunBlock lever
// (T010) parks the first tap inside its GitHub call, and from there: a
// second tap of the same pair bounces — ErrInFlight, the sentinel the
// thin handler maps to the "already in flight" FAILED_PRECONDITION, with
// no result to share — while another action of the same case runs: the
// guard holds the pair, not the case. The landed tap leaves with its
// claim, so the pair taps again and runs again: in flight only, and the
// re-tap is a fresh record, not a merge.
func TestExecuteCaseAction_FirstTapWinsOnThePair(t *testing.T) {
	rerun := caseActionOf(CaseActionRerunWorkflow)
	comment := caseActionOf(CaseActionPostComment)
	d, fake, case1 := actionableCase(t, []CaseAction{rerun, comment})
	ctx := context.Background()

	entered, release := make(chan struct{}), make(chan struct{})
	fake.rerunBlock = func() { entered <- struct{}{}; <-release }
	type outcome struct {
		res *ExecutionResult
		err error
	}
	first := make(chan outcome, 1)
	go func() {
		res, err := d.ExecuteCaseAction(ctx, case1, 0)
		first <- outcome{res, err}
	}()

	// The first tap parked inside its side effect — a guard firing before
	// the backend would report itself here instead of parking.
	select {
	case <-entered:
	case got := <-first:
		t.Fatalf("the first tap never reached its side effect: res=%v err=%v", got.res, got.err)
	}

	// The same pair bounces: its sentinel, and nothing shared.
	res, err := d.ExecuteCaseAction(ctx, case1, 0)
	if !errors.Is(err, ErrInFlight) {
		t.Errorf("second tap of the pair: ExecuteCaseAction = %v, want ErrInFlight", err)
	}
	if res != nil {
		t.Errorf("second tap of the pair: result = %+v, want nil: no result-sharing", res)
	}
	if len(fake.rerunWorkflows) != 1 {
		t.Errorf("rerunWorkflows = %d calls, want the one in-flight tap's: the bounce ran nothing", len(fake.rerunWorkflows))
	}

	// A different action of the same case runs while the pair is held.
	res, err = d.ExecuteCaseAction(ctx, case1, 1)
	if err != nil {
		t.Fatalf("tap 1 while tap 0 runs: %v", err)
	}
	if res.Status != ExecutionOK || res.ActionIndex != 1 {
		t.Errorf("tap 1 while tap 0 runs: %q %d, want ok echoed 1: the guard holds the pair, not the case", res.Status, res.ActionIndex)
	}
	if len(fake.rerunWorkflows) != 1 || len(fake.postComments) != 1 {
		t.Errorf("recorded %d reruns, %d comments, want the parked rerun plus the other action's comment",
			len(fake.rerunWorkflows), len(fake.postComments))
	}

	close(release)
	got := <-first
	if got.err != nil || got.res == nil || got.res.Status != ExecutionOK ||
		got.res.Result != "Re-ran workflow 123456789 on acme/r" || got.res.ActionIndex != 0 {
		t.Errorf("the held tap's outcome = %+v, %v, want ok re-running the run it parked in", got.res, got.err)
	}

	// The claim left with the landed tap: the pair runs again. The lever
	// is cleared first — it parks every rerun, and this re-tap's landing
	// needs the call to run free.
	fake.rerunBlock = nil
	res, err = d.ExecuteCaseAction(ctx, case1, 0)
	if err != nil {
		t.Fatalf("re-tap after landing: %v", err)
	}
	if res.Status != ExecutionOK {
		t.Errorf("re-tap after landing: status = %q, want %q: the claim holds only while a tap is in flight", res.Status, ExecutionOK)
	}
	if len(fake.rerunWorkflows) != 2 || len(fake.postComments) != 1 {
		t.Errorf("recorded %d reruns, %d comments, want the two landed taps plus the one other action",
			len(fake.rerunWorkflows), len(fake.postComments))
	}
}

// TestExecuteCaseAction_ImmediateTierRechecksLivenessAtCommit (T060; FR-015;
// data-model.md's both-tiers invariant — "the immediate tier immediately
// before commit (FR-015)", the passage that names this task alongside
// T015 — and research.md's Decision 5, which fixes the re-check as the
// effect's last gate): the immediate arm of the commit-time liveness
// re-check, the one leg no test held. The entry guards a tap meets are
// pinned (TestExecuteCaseAction_GuardsAnswerTheirOwnSentinel — refusal
// before the claim, as sentinels), and the undo tier's expiry is
// (TestPendingAction_ExpiryCommitsOnItsOwnTimer, the lapsed-mid-window
// row); the shape none of them can reach is a decision that goes stale
// after every entry guard passed — a refresh landing between the tap's
// guard read and its commit — which is exactly the gap the commit's own
// re-read exists to close (execImmediate's first step, inside the claim
// FirstTapWins spans). So the tap is held at its intake — the case
// live, the facts equal, the action copied out the way the entry copies
// it toward its claim — the case is then moved underneath (the d.mu
// reach-in the aged-facts and structural-kind fixtures use), and the
// held action is handed to execImmediate, the commit half on its own:
// the live decision re-read, measured (CaseFacts.equal, and the very
// action still at its index), and refused. The refusal answers inside
// the superseded result — the tap was heard; FR-015 returns the
// superseded status, not a guard sentinel — and nothing runs: the
// fake's silence is the side effect's absence, the thing the re-check
// exists to guarantee, ordering included: a backend called before the
// re-check would leave its call behind and answer anything but this.
// The two rows are the re-read's own branches: the facts the decision
// was made on have moved (the aged decision, the supervisor's must not
// act on stale eyes), and the decision's actions changed while its
// facts held (the tap's held copy is the only witness the entry read
// the same swap as live).
func TestExecuteCaseAction_ImmediateTierRechecksLivenessAtCommit(t *testing.T) {
	case1 := "shared_failure|acme/r|OSV"
	rerun := caseActionOf(CaseActionRerunWorkflow)
	// intakeOf stands the decided case and answers what the tap holds as
	// it enters: the decision's own first action, the copy the entry
	// passes into its claim, taken the moment every guard has blessed it.
	intakeOf := func(t *testing.T) (*Dispatcher, *fakeCaseGitHub, CaseAction) {
		d, fake, _ := actionableCase(t, []CaseAction{rerun})
		cs := d.Cases()
		return d, fake, cs[0].Decision.Actions[0]
	}
	// bendDecision moves the live case the way a mid-tap refresh would,
	// under the plan's own lock, so the commit's re-read meets it.
	bendDecision := func(t *testing.T, d *Dispatcher, bend func(*Decision)) {
		t.Helper()
		d.mu.Lock()
		dec := d.train.live[case1]
		bend(&dec)
		d.train.live[case1] = dec
		d.mu.Unlock()
	}
	for _, tc := range []struct {
		name string
		bend func(*Decision)
		why  string
	}{
		{name: "the case's facts moved: the decision is aged past what the case now is",
			bend: func(dec *Decision) { dec.Facts.BaseOID = "m9" },
			why:  "the case changed since the supervisor looked"},
		{name: "the decision's actions changed while its facts held",
			bend: func(dec *Decision) { dec.Actions = []CaseAction{caseActionOf(CaseActionPostComment)} },
			why:  "the decision's actions changed"},
	} {
		d, fake, act := intakeOf(t)
		bendDecision(t, d, tc.bend)
		res, err := d.execImmediate(context.Background(), case1, 0, act)
		if err != nil {
			t.Fatalf("%s: execImmediate = %v, want no error: a commit-time refusal answers the result", tc.name, err)
		}
		if res == nil || res.Status != ExecutionSuperseded {
			t.Errorf("%s: result = %+v, want the %q status a stale decision earns at its re-check", tc.name, res, ExecutionSuperseded)
		}
		want := fmt.Sprintf("%s on %s: %s — nothing ran", act.Kind, actionTarget(act), tc.why)
		if res.Result != want {
			t.Errorf("%s: result text = %q, want %q", tc.name, res.Result, want)
		}
		if res.CaseID != case1 || res.ActionIndex != 0 {
			t.Errorf("%s: echoed case %q action %d, want %q 0: the refused tap still reports its pair", tc.name, res.CaseID, res.ActionIndex, case1)
		}
		nothingRan(t, fake)
	}
}

// TestExecuteCaseAction_UndoableTapOpensTheWindow (T024; FR-010,
// FR-014, FR-019; US2's scenarios 1-2, quickstart's scenario 4): the
// deferred commit's tap side. Tapping an undoable action opens its
// window and answers pending_undo — the status FR-014 fixes for this
// alone — with the kind, target and window in the result and the case
// and index echoed; nothing runs, the fake holding no call, because
// the side effect waits for the window's expiry, out of this test's
// reach. The window carries the pair's claim (FR-019): a second tap
// of the pair bounces ErrInFlight, while the case's other pairs stay
// runnable — its other undoable opens a window of its own, its
// immediate one commits on tap. The cancel path (CancelPendingAction,
// T023's machinery) ends the window and frees the pair with it, so
// the same tap opens a fresh window; every window the test opens it
// closes, so its timers don't outlive it.
func TestExecuteCaseAction_UndoableTapOpensTheWindow(t *testing.T) {
	noop := caseActionOf(CaseActionNoopPush) // the case's PR 1
	task := caseActionOf(CaseActionDispatch) // the case's PR 1
	rerun := caseActionOf(CaseActionRerunWorkflow)
	d, fake, case1 := actionableCase(t, []CaseAction{noop, task, rerun})
	ctx := context.Background()

	// Tap 0, the empty commit: the window opens and pending_undo
	// answers — the kind, the target, the window, the cancel.
	res, err := d.ExecuteCaseAction(ctx, case1, 0)
	if err != nil {
		t.Fatalf("noop_push tap: %v", err)
	}
	if res.Status != ExecutionPendingUndo {
		t.Errorf("noop_push tap: status = %q, want %q", res.Status, ExecutionPendingUndo)
	}
	want := "noop_push on acme/r#1 runs when its ~5 s undo window closes — cancel it in time"
	if res.Result != want {
		t.Errorf("noop_push tap: result = %q, want %q — the kind, the target, the window", res.Result, want)
	}
	if res.CaseID != case1 || res.ActionIndex != 0 {
		t.Errorf("noop_push tap: echo = %q %d, want %q 0", res.CaseID, res.ActionIndex, case1)
	}
	nothingRan(t, fake)

	// The window holds the pair (FR-019): a second tap bounces with
	// nothing shared.
	res, err = d.ExecuteCaseAction(ctx, case1, 0)
	if !errors.Is(err, ErrInFlight) {
		t.Errorf("second tap of the windowed pair: ExecuteCaseAction = %v, want ErrInFlight", err)
	}
	if res != nil {
		t.Errorf("second tap of the windowed pair: result = %+v, want nil: no result-sharing", res)
	}
	nothingRan(t, fake)

	// The case's other pairs run: its other undoable opens a window of
	// its own, answering the same status for its own action.
	res, err = d.ExecuteCaseAction(ctx, case1, 1)
	if err != nil {
		t.Fatalf("dispatch tap: %v", err)
	}
	if res.Status != ExecutionPendingUndo || res.ActionIndex != 1 {
		t.Errorf("dispatch tap: %q %d, want pending_undo echoed 1", res.Status, res.ActionIndex)
	}
	if want := "dispatch on acme/r#1 runs when its ~5 s undo window closes — cancel it in time"; res.Result != want {
		t.Errorf("dispatch tap: result = %q, want %q", res.Result, want)
	}
	nothingRan(t, fake) // two windows open, and still not one call made

	// The immediate kind beside the windows commits on tap, recorded —
	// the tiers stand apart, and the windows hold nothing back.
	res, err = d.ExecuteCaseAction(ctx, case1, 2)
	if err != nil {
		t.Fatalf("immediate tap beside the windows: %v", err)
	}
	if res.Status != ExecutionOK {
		t.Errorf("immediate tap beside the windows: status = %q, want %q", res.Status, ExecutionOK)
	}
	if got := fake.rerunWorkflows; len(got) != 1 || got[0] != (rerunWorkflowCall{Repo: "acme/r", RunID: 123456789}) {
		t.Errorf("rerunWorkflows = %+v, want the one immediate tap on acme/r run 123456789", got)
	}

	// The window's end frees the pair (FR-019): the cancel takes the
	// window, and the same tap opens a fresh one.
	res, err = d.CancelPendingAction(case1, 0)
	if err != nil {
		t.Fatalf("cancel the noop_push window: %v", err)
	}
	if res.Status != ExecutionCancelled {
		t.Errorf("cancel the noop_push window: status = %q, want %q", res.Status, ExecutionCancelled)
	}
	res, err = d.ExecuteCaseAction(ctx, case1, 0)
	if err != nil {
		t.Fatalf("re-tap after the cancel: %v — the window's end frees the pair", err)
	}
	if res.Status != ExecutionPendingUndo || res.Result != want {
		t.Errorf("re-tap after the cancel: %q %q, want the fresh window's own pending_undo", res.Status, res.Result)
	}

	// Both windows left open — the re-tap's and the dispatch's — are
	// closed on the way out, so no timer outlives the test.
	for _, index := range []int{0, 1} {
		res, err := d.CancelPendingAction(case1, index)
		if err != nil {
			t.Fatalf("cancel window %d: %v", index, err)
		}
		if res.Status != ExecutionCancelled {
			t.Errorf("cancel window %d: status = %q, want %q", index, res.Status, ExecutionCancelled)
		}
	}

	// Nothing ever ran beyond the immediate tap: the undoable kinds
	// deferred their side effects whole, expiry out of reach here.
	if got := fake.rerunWorkflows; len(got) != 1 || len(fake.prHeadBranches) != 0 || len(fake.postComments) != 0 {
		t.Errorf("recorded %d reruns, %d head-branch reads, %d comments, want the immediate tap's one rerun and nothing else",
			len(got), len(fake.prHeadBranches), len(fake.postComments))
	}
}

// leakyGHError is what a live GitHub failure can carry and a result never
// may (FR-017): the token gh authenticated under, a raw response body,
// and control characters folded into it. Every error the tests below
// loads carries it, so each exact equality on the expected sentence is
// itself the sanitizer's proof — any byte of this that reached a result
// would break the equality. It carries no "HTTP <digits>" of its own, so
// it sorts no class it wasn't given.
const leakyGHError = " — token ghp_9f86d081884c7d65, raw body {\"message\":\"Marker\",\"documentation_url\":\"https://docs.github.com\"},\nand a\x00control character"

// TestExecuteCaseAction_GitHubErrorsAnswerInsideTheResult (T020;
// quickstart scenario 8's "GitHub 404 / 403 / 429 → human-readable
// error"): a tap whose GitHub call fails is answered, not raised. The
// failure lands inside the result with status error — the success
// envelope every surface branches on (mcp-tools.md: status "error", not
// a transport error) — as a distinct, human-readable sentence per
// mapped class, its kind and target spelled from FR-017's allowlist
// alone: the deleted run, the token without the needed scope, the rate
// ceiling, each with the leak riding its loaded error and none of it in
// the text. And each tap reached its own typed backend before it
// failed, recorded by the fake: the tap happened, the sentence reports
// which step of it broke.
func TestExecuteCaseAction_GitHubErrorsAnswerInsideTheResult(t *testing.T) {
	rerun := caseActionOf(CaseActionRerunWorkflow)
	comment := caseActionOf(CaseActionPostComment)
	check := caseActionOf(CaseActionRerunCheck)
	d, fake, case1 := actionableCase(t, []CaseAction{rerun, comment, check})

	// Each backend answers its class in gh's own spelling — the
	// classifyGHError regex's real-world seam (gh/client.go's run: "gh
	// api: <gh's stderr>") — with the leak riding along.
	fake.rerunErr = errors.New("gh api: HTTP 404: Not Found" + leakyGHError)
	fake.commentErr = errors.New("gh api: HTTP 403: Forbidden" + leakyGHError)
	fake.checkErr = errors.New("gh api: HTTP 429: rate limit exceeded" + leakyGHError)

	for _, tc := range []struct {
		name  string
		index int
		want  string
	}{
		{"the deleted run, tap 0", 0,
			"rerun_workflow on acme/r run 123456789: GitHub says not found — the target may have been deleted"},
		{"the token without the scope, tap 1", 1,
			"post_comment on acme/r#1: GitHub denied permission — the token may lack a needed permission"},
		{"the rate ceiling, tap 2", 2,
			`rerun_check on acme/r check "ci linux": rate limited — try again in a little while`},
	} {
		res, err := d.ExecuteCaseAction(context.Background(), case1, tc.index)
		if err != nil {
			t.Fatalf("%s: ExecuteCaseAction = %v, want the failure answered inside the result", tc.name, err)
		}
		if res.Status != ExecutionError {
			t.Errorf("%s: status = %q, want %q", tc.name, res.Status, ExecutionError)
		}
		if res.Result != tc.want {
			t.Errorf("%s: result = %q, want %q — the failure's own bytes leaked in", tc.name, res.Result, tc.want)
		}
		if res.CaseID != case1 || res.ActionIndex != tc.index {
			t.Errorf("%s: echo = %q %d, want %q %d", tc.name, res.CaseID, res.ActionIndex, case1, tc.index)
		}
	}
	// The three answers above are three different sentences: FR-017's
	// "distinct" is an observable, not a hope. And each tap reached its
	// own backend before it failed — the rerun_check tap its scan's
	// first primitive, the head-branch read — one recorded call per
	// backend, none past its own.
	if len(fake.rerunWorkflows) != 1 || len(fake.postComments) != 1 || len(fake.prHeadBranches) != 1 {
		t.Errorf("taps recorded: %d reruns, %d comments, %d head-branch reads, want one of each reaching its backend",
			len(fake.rerunWorkflows), len(fake.postComments), len(fake.prHeadBranches))
	}
}

// TestExecuteCaseAction_UnmappedFailureKeepsTheCaseRunnable (T020;
// FR-017's "beyond the mapped set" and "MUST NOT crash or corrupt case
// state on error"): a failure the map doesn't name — a network timeout,
// which carries no status to sort by — answers the generic hint, the
// kind plus the re-tap suggestion, and the hint is honest. The failed
// tap leaves the decision standing exactly as it was decided and holds
// no claim, so clearing the failure and tapping the same index again
// runs: nothing is stranded, nothing half-executed is written back, and
// the case is as runnable as it was before the failed tap.
func TestExecuteCaseAction_UnmappedFailureKeepsTheCaseRunnable(t *testing.T) {
	rerun := caseActionOf(CaseActionRerunWorkflow)
	d, fake, case1 := actionableCase(t, []CaseAction{rerun})
	fake.rerunErr = errors.New("gh api: context deadline exceeded (client.timeout 30s while awaiting headers)" + leakyGHError)

	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil {
		t.Fatalf("failed tap: ExecuteCaseAction = %v, want the failure answered inside the result", err)
	}
	want := "rerun_workflow on acme/r run 123456789 didn't get through to GitHub — tap it again to retry"
	if res.Status != ExecutionError {
		t.Errorf("failed tap: status = %q, want %q", res.Status, ExecutionError)
	}
	if res.Result != want {
		t.Errorf("failed tap: result = %q, want %q", res.Result, want)
	}

	// The case carries its decision as it was decided — the error
	// corrupted nothing (FR-017).
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Decision == nil || cs[0].Decision.Kind != DecideEscalate ||
		!caseActionsEqual(cs[0].Decision.Actions, []CaseAction{rerun}) {
		t.Fatalf("cases after the failed tap = %+v, want the decision standing as decided", cs)
	}

	// The re-tap the hint advises: the claim left with the failed tap
	// (first tap wins is in flight only, FR-019), and the side effect
	// runs once the backend does.
	fake.rerunErr = nil
	res, err = d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil {
		t.Fatalf("re-tap: ExecuteCaseAction = %v, want nil", err)
	}
	if res.Status != ExecutionOK || res.Result != "Re-ran workflow 123456789 on acme/r" {
		t.Errorf("re-tap: %q %q, want ok re-running the run the hint offered", res.Status, res.Result)
	}
	if len(fake.rerunWorkflows) != 2 {
		t.Errorf("rerunWorkflows = %d calls, want both taps recorded (2)", len(fake.rerunWorkflows))
	}
}

// TestClassifyGHError_SortsByEmbeddedHTTPStatus (T020, FR-017) pins the
// sorting rule: only a status embedded in the error's own text mints a
// mapped class — gh's spellings, today's "HTTP 404: …" and the older
// "(HTTP 404)", and wrapping that keeps them. A 5xx, however real a
// GitHub failure, stays beyond the mapped set, which is 404/403/429 and
// no more; a timeout, a malformed body, a code-less GraphQL error,
// look-alike prose — a PR number, a bare URL — and no error at all
// never earn a class: each answers the generic hint rather than a
// distinction it didn't earn.
func TestClassifyGHError_SortsByEmbeddedHTTPStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want ghClass
	}{
		{name: "gh's spelling today, 404",
			err:  errors.New(`gh api: HTTP 404: Not Found (https://api.github.com/repos/acme/r/actions/runs/123456789/rerun)`),
			want: ghNotFound},
		{name: "gh's spelling today, 403",
			err:  errors.New(`gh api: HTTP 403: Forbidden (https://api.github.com/repos/acme/r/issues/1/comments)`),
			want: ghDenied},
		{name: "gh's spelling today, 429",
			err:  errors.New(`gh api: HTTP 429: rate limit exceeded (rate reset in 11h59m59s)`),
			want: ghRateLimited},
		{name: "gh's older spelling",
			err:  errors.New(`rerun: (HTTP 404)`),
			want: ghNotFound},
		{name: "a wrapped gh error still carries its status",
			err:  fmt.Errorf("re-running run 123456789: %w", errors.New(`gh api: HTTP 404: Not Found`)),
			want: ghNotFound},
		{name: "a 5xx is real but beyond the mapped set",
			err:  errors.New(`gh api: HTTP 502: Bad Gateway`),
			want: ghUnmapped},
		{name: "a timeout carries no status",
			err:  errors.New(`context deadline exceeded (client.timeout 30s while awaiting headers)`),
			want: ghUnmapped},
		{name: "a malformed body carries no status",
			err:  errors.New(`gh api: invalid character 'h' looking for beginning of value`),
			want: ghUnmapped},
		{name: "a GraphQL error carries prose, not a status",
			err:  errors.New(`Could not resolve to a Repository with the name 'acme/r'`),
			want: ghUnmapped},
		{name: "look-alike prose must not mint a class",
			err:  errors.New(`the run for PR 404 already finished`),
			want: ghUnmapped},
		{name: "a URL alone is not a status",
			err:  errors.New(`GET https://api.github.com/repos/acme/r failed mid-body`),
			want: ghUnmapped},
		{name: "no error at all",
			err:  nil,
			want: ghUnmapped},
	} {
		if got := classifyGHError(tc.err); got != tc.want {
			t.Errorf("%s: classifyGHError(%v) = %d, want %d", tc.name, tc.err, got, tc.want)
		}
	}
}

// TestGhErrorResult_AllowlistedTextPerGitHubClass (T020, FR-017's
// allowlist): every class's sentence is built from the action's kind and
// its target identifiers alone — here "rerun_workflow on acme/r run
// 123456789" — so the mapped three read distinct, the unmapped set (a
// 5xx, a timeout — different failures, the same generic retry hint)
// reads as the kind plus the re-tap suggestion, and the case and index
// echo back for correlation. The leak rides every error loaded: the
// exact equality on each sentence is the proof none of its bytes —
// token, raw body, control characters — can reach the text.
func TestGhErrorResult_AllowlistedTextPerGitHubClass(t *testing.T) {
	a := caseActionOf(CaseActionRerunWorkflow)
	const caseID = "shared_failure|acme/r|OSV"
	target := "rerun_workflow on acme/r run 123456789"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{name: "404, the deleted target",
			err:  errors.New("gh api: HTTP 404: Not Found" + leakyGHError),
			want: target + ": GitHub says not found — the target may have been deleted"},
		{name: "403, the token without the needed permission",
			err:  errors.New("gh api: HTTP 403: Forbidden" + leakyGHError),
			want: target + ": GitHub denied permission — the token may lack a needed permission"},
		{name: "429, the rate ceiling",
			err:  errors.New("gh api: HTTP 429: rate limit exceeded" + leakyGHError),
			want: target + ": rate limited — try again in a little while"},
		{name: "a 5xx, beyond the mapped set, keeps the generic hint",
			err:  errors.New("gh api: HTTP 500: Internal Server Error" + leakyGHError),
			want: target + " didn't get through to GitHub — tap it again to retry"},
		{name: "a timeout, beyond the mapped set, keeps the retry hint",
			err:  errors.New("context deadline exceeded (client.timeout 30s while awaiting headers)" + leakyGHError),
			want: target + " didn't get through to GitHub — tap it again to retry"},
	} {
		res := ghErrorResult(a, caseID, 2, tc.err)
		if res.Status != ExecutionError {
			t.Errorf("%s: status = %q, want %q", tc.name, res.Status, ExecutionError)
		}
		if res.Result != tc.want {
			t.Errorf("%s: result = %q, want %q — the failure's own bytes leaked in", tc.name, res.Result, tc.want)
		}
		if res.CaseID != caseID || res.ActionIndex != 2 {
			t.Errorf("%s: echo = %q %d, want %q 2", tc.name, res.CaseID, res.ActionIndex, caseID)
		}
	}
}

// headBranch gives the item a head branch — the one field of a live PR
// the noop_push backend reads that the shared fixtures never name
// (trainPR leaves it unset; a live refresh carries it from headRefName
// in the world). It hands back the item it was given, head named.
func headBranch(it model.Item, branch string) model.Item {
	it.HeadBranch = branch
	return it
}

// commitTheWindow fires one open window's expiry the way its timer
// would — commitPending, run synchronously here so the window's
// landing is observed without waiting undoWindow out — and stops the
// timer its tap armed: the window it held left with the commit, so the
// timer's own landing is the guard's no-op, and stopped besides, no
// timer outliving the test (T024's hygiene). It answers how the window
// landed, from pendingDone: the record FR-010's expiry owes whichever
// way it went.
func commitTheWindow(t *testing.T, d *Dispatcher, caseID string, index int) ExecutionResult {
	t.Helper()
	key := execKey{caseID: caseID, action: index}
	d.pendingMu.Lock()
	p, open := d.pending[key]
	d.pendingMu.Unlock()
	if !open {
		t.Fatalf("no window open on %s:%d to commit", caseID, index)
	}
	d.commitPending(p)
	p.Cancel()
	d.pendingMu.Lock()
	res, landed := d.pendingDone[key]
	d.pendingMu.Unlock()
	if !landed {
		t.Fatalf("window %s:%d committed without its record in pendingDone", caseID, index)
	}
	return res
}

// TestExecuteCaseAction_NoopPushCommitsAtWindowExpiry (T026;
// quickstart's scenario 4's expiry half; FR-007, FR-010, FR-014): the
// tap opens the window and pushes nothing; the expiry, its decision
// still live and its branch a live PR head, pushes the empty commit
// through the bot's seam as the case actions take it — the fake
// standing where the bot's composed client goes — with the resolved
// branch and the fixed message the call was made with, and answers ok
// naming the branch it pushed. The landing is recorded (FR-010's
// record) and the pair released: the same action opens a fresh window
// again, closed on the way out.
func TestExecuteCaseAction_NoopPushCommitsAtWindowExpiry(t *testing.T) {
	pushed := caseActionOf(CaseActionNoopPush) // the case's PR 1
	pushed.Branch = "fix/one"
	d, ghFake, case1 := actionableCase(t, []CaseAction{pushed})
	// The live PRs' head branches, which a case's facts can't carry:
	// the train rebuilt over the same facts — same PRs, same base — so
	// the escalation stays attached, now with heads to resolve against
	// (the refresh road; applyDecisions re-attaches what still fits).
	d.updateTrain([]model.Item{
		headBranch(osvPR(1, "m1"), "fix/one"),
		headBranch(osvPR(2, "m1"), "fix/two"),
	})
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil || !caseActionsEqual(cs[0].Decision.Actions, []CaseAction{pushed}) {
		t.Fatalf("headed rebuild: cases = %+v, want the case holding its escalation over the same actions", cs)
	}
	fake := &fakeNoopGitHub{}
	d.caseNoopGitHub = fake

	// The tap opens the window; nothing pushes while it stands.
	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil {
		t.Fatalf("noop_push tap: %v", err)
	}
	if res.Status != ExecutionPendingUndo {
		t.Fatalf("noop_push tap: status = %q, want %q", res.Status, ExecutionPendingUndo)
	}
	if len(fake.pushes) != 0 {
		t.Fatalf("window standing: pushes = %+v, want none — the side effect waits for the expiry", fake.pushes)
	}

	// Expiry: the decision still live, the branch still the live PR
	// head — the empty commit pushed as the seam takes it.
	landed := commitTheWindow(t, d, case1, 0)
	if landed.Status != ExecutionOK {
		t.Fatalf("expiry: status = %q (%q), want %q", landed.Status, landed.Result, ExecutionOK)
	}
	want := "Pushed the empty commit onto acme/r:fix/one"
	if landed.Result != want {
		t.Fatalf("expiry: result = %q, want %q", landed.Result, want)
	}
	if landed.CaseID != case1 || landed.ActionIndex != 0 {
		t.Fatalf("expiry: echo = %q %d, want %q 0", landed.CaseID, landed.ActionIndex, case1)
	}
	if got := fake.pushes; len(got) != 1 || got[0] != (noopPushCall{Repo: "acme/r", Branch: "fix/one", Message: noopCommitMessage}) {
		t.Fatalf("pushes = %+v, want the one empty commit onto the resolved branch with the fixed message", got)
	}
	nothingRan(t, ghFake) // the undo tier never touches the immediate tier's seam

	// The window's end released the pair: the same action opens a
	// fresh window, and the test closes it on its way out.
	res, err = d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil || res.Status != ExecutionPendingUndo {
		t.Fatalf("re-tap after expiry: %v, status = %q, want a fresh window", err, res.Status)
	}
	if res, err := d.CancelPendingAction(case1, 0); err != nil || res.Status != ExecutionCancelled {
		t.Fatalf("closing the re-opened window: %v, status = %q", err, res.Status)
	}
}

// TestExecuteCaseAction_NoopPushInfersSolePRsHeadBranch (T026;
// FR-007's "inferred from the sole PR's head branch"): an action that
// names no branch — Validate's lone-PR shape — takes it from the PR it
// names, read live at the commit: the branch pushed is the PR's head
// as the train holds it, and the ok sentence names it, the branch the
// decision never carried.
func TestExecuteCaseAction_NoopPushInfersSolePRsHeadBranch(t *testing.T) {
	inferred := caseActionOf(CaseActionNoopPush) // PR 1, no branch named
	d, _, case1 := actionableCase(t, []CaseAction{inferred})
	d.updateTrain([]model.Item{
		headBranch(osvPR(1, "m1"), "fix/one"),
		headBranch(osvPR(2, "m1"), "fix/two"),
	})
	fake := &fakeNoopGitHub{}
	d.caseNoopGitHub = fake

	if _, err := d.ExecuteCaseAction(context.Background(), case1, 0); err != nil {
		t.Fatalf("tap: %v", err)
	}
	landed := commitTheWindow(t, d, case1, 0)
	if landed.Status != ExecutionOK || landed.Result != "Pushed the empty commit onto acme/r:fix/one" {
		t.Fatalf("expiry: %q (%q), want ok onto the PR's live head", landed.Status, landed.Result)
	}
	if got := fake.pushes; len(got) != 1 || got[0].Branch != "fix/one" {
		t.Fatalf("pushes = %+v, want the branch inferred from PR 1's live head", got)
	}
}

// TestExecuteCaseAction_NoopPushStaysScopedToTheCase (T026; FR-007's
// "MUST NOT push to arbitrary refs", FR-010's branch half): the branch
// a noop_push names is proved against the case's live PR heads at the
// commit — a branch no live head answers to, and a branch another PR
// of the same repo owns that the case never held, both refused
// superseded with nothing pushed. The proof is name-level — the head a
// live case PR points at — with the tip-level guard GitHub's
// compare-and-set carries (NoopPush's ErrBranchMoved).
func TestExecuteCaseAction_NoopPushStaysScopedToTheCase(t *testing.T) {
	gone := caseActionOf(CaseActionNoopPush)
	gone.Branch = "gone/branch"
	outsider := caseActionOf(CaseActionNoopPush)
	outsider.Branch = "chore/outsider"
	d, _, case1 := actionableCase(t, []CaseAction{gone, outsider})
	// PR 3 rides the train green — its head branch is live in the repo,
	// but no case holds the PR. The rebuild keeps the same facts, so
	// the escalation stays attached.
	d.updateTrain([]model.Item{
		headBranch(osvPR(1, "m1"), "fix/one"),
		headBranch(osvPR(2, "m1"), "fix/two"),
		headBranch(trainPR(3), "chore/outsider"),
	})
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Decision == nil || len(cs[0].Decision.Actions) != 2 {
		t.Fatalf("headed rebuild: cases = %+v, want the escalation over its two branch actions", cs)
	}
	if got := cs[0].PRs; len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("headed rebuild: case PRs = %v, want the case still over PRs 1 and 2 alone", got)
	}
	fake := &fakeNoopGitHub{}
	d.caseNoopGitHub = fake
	const why = "the target branch is no longer a live PR head in the case"

	for _, tc := range []struct {
		index  int
		branch string
	}{
		{0, "gone/branch"},    // no live head answers to it
		{1, "chore/outsider"}, // a live head the case never held
	} {
		res, err := d.ExecuteCaseAction(context.Background(), case1, tc.index)
		if err != nil {
			t.Fatalf("tap %d (%s): %v", tc.index, tc.branch, err)
		}
		if res.Status != ExecutionPendingUndo {
			t.Fatalf("tap %d (%s): status = %q, want the window opened", tc.index, tc.branch, res.Status)
		}
		landed := commitTheWindow(t, d, case1, tc.index)
		if landed.Status != ExecutionSuperseded {
			t.Errorf("expiry %d (%s): status = %q (%q), want %q", tc.index, tc.branch, landed.Status, landed.Result, ExecutionSuperseded)
		}
		want := fmt.Sprintf("noop_push on acme/r:%s: %s — nothing ran", tc.branch, why)
		if landed.Result != want {
			t.Errorf("expiry %d (%s): result = %q, want %q", tc.index, tc.branch, landed.Result, want)
		}
	}
	if len(fake.pushes) != 0 {
		t.Errorf("pushes = %+v, want none: a branch that isn't a live case PR head is never pushed to", fake.pushes)
	}
}

// TestExecuteCaseAction_NoopPushFailuresAnswerInsideTheResult (T026;
// FR-017 at the undo tier, quickstart's scenario 8): every failed push
// is answered inside the window's result, status error — never raised,
// never a hang (the window completes with a result). The two the push
// can name answer their own sentences: the branch moved beneath it
// (gh.ErrBranchMoved, #322's branch-moved detection — detected, not
// retried in place, the hint honest: a re-tap reads the new head and
// pushes onto it) and the bot's token missing (a re-tap can't fix
// that, so it never gets the retry hint). The mapped classes keep the
// immediate tier's sentences, and beyond the mapped set the generic
// re-tap hint. Each exact equality is the sanitizer's proof: the leak
// rides every loaded error and none of its bytes can reach a sentence.
// And the failed windows leave the pair runnable — each released with
// its landing — so the cleared failure taps again and pushes.
func TestExecuteCaseAction_NoopPushFailuresAnswerInsideTheResult(t *testing.T) {
	pushed := caseActionOf(CaseActionNoopPush)
	pushed.Branch = "fix/one"
	d, _, case1 := actionableCase(t, []CaseAction{pushed})
	d.updateTrain([]model.Item{
		headBranch(osvPR(1, "m1"), "fix/one"),
		headBranch(osvPR(2, "m1"), "fix/two"),
	})
	fake := &fakeNoopGitHub{}
	d.caseNoopGitHub = fake

	for i, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"the branch moved beneath the push",
			fmt.Errorf("move acme/r:fix/one to the empty commit: %w%s", gh.ErrBranchMoved, leakyGHError),
			"noop_push on acme/r:fix/one: the branch moved beneath the push — the empty commit didn't land; tap it again to push onto the new head"},
		{"the bot's token is missing",
			fmt.Errorf("%w%s", errBotToken, leakyGHError),
			"noop_push on acme/r:fix/one: the bot's token UF_DIVISOR_GH_TOKEN is missing or empty on the hub machine — the empty commit didn't land"},
		{"the deleted ref, 404",
			errors.New("gh api: HTTP 404: Not Found" + leakyGHError),
			"noop_push on acme/r:fix/one: GitHub says not found — the target may have been deleted"},
		{"the rate ceiling, 429",
			errors.New("gh api: HTTP 429: rate limit exceeded" + leakyGHError),
			"noop_push on acme/r:fix/one: rate limited — try again in a little while"},
		{"a timeout, beyond the mapped set",
			errors.New("context deadline exceeded (client.timeout 30s while awaiting headers)" + leakyGHError),
			"noop_push on acme/r:fix/one didn't get through to GitHub — tap it again to retry"},
	} {
		fake.pushErr = tc.err
		if _, err := d.ExecuteCaseAction(context.Background(), case1, 0); err != nil {
			t.Fatalf("%s: tap: %v", tc.name, err)
		}
		landed := commitTheWindow(t, d, case1, 0)
		if landed.Status != ExecutionError {
			t.Errorf("%s: status = %q, want %q", tc.name, landed.Status, ExecutionError)
		}
		if landed.Result != tc.want {
			t.Errorf("%s: result = %q, want %q — the failure's own bytes leaked in", tc.name, landed.Result, tc.want)
		}
		if got := len(fake.pushes); got != i+1 {
			t.Errorf("%s: pushes = %d, want %d — each failure reached the push before it failed", tc.name, got, i+1)
		}
	}

	// Every window landed with its claim released: the cleared failure
	// taps again, and the push goes through — then the window it opens
	// is closed on the way out.
	fake.pushErr = nil
	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil || res.Status != ExecutionPendingUndo {
		t.Fatalf("re-tap after the failures: %v, status = %q, want a fresh window", err, res.Status)
	}
	landed := commitTheWindow(t, d, case1, 0)
	if landed.Status != ExecutionOK {
		t.Fatalf("expiry after the failures: status = %q (%q), want ok", landed.Status, landed.Result)
	}
}

// TestExecuteCaseAction_NoopPushMalformedActionAnswersError (T026;
// FR-002's allowlist at the commit): an action no branch can be taken
// from — none named, not the lone PR to take it — can't pass Validate,
// so it reaches a live decision only out-of-band, a hand-edited
// decisions.json bypassing the inbox. The window still opens — the tap
// heard an action its decision offered — and the commit answers the
// malformed error inside the result, a sanitized shape, never a panic
// on whatever the half-made action holds.
func TestExecuteCaseAction_NoopPushMalformedActionAnswersError(t *testing.T) {
	d, _, case1 := actionableCase(t, []CaseAction{caseActionOf(CaseActionRerunWorkflow)})
	// Hand-attach, for the shape no public road can reach (T024's
	// agedFacts pattern): a live escalate whose noop_push action names
	// no branch and two PRs — a Validate refusal at the inbox.
	malformed := caseActionOf(CaseActionNoopPush)
	malformed.Branch = ""
	malformed.PRNumbers = []int64{1, 2}
	d.mu.Lock()
	dec := d.train.live[case1]
	dec.Actions = []CaseAction{malformed}
	d.train.live[case1] = dec
	d.mu.Unlock()

	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil {
		t.Fatalf("tap: %v", err)
	}
	if res.Status != ExecutionPendingUndo {
		t.Fatalf("tap: status = %q, want the window opened", res.Status)
	}
	landed := commitTheWindow(t, d, case1, 0)
	if landed.Status != ExecutionError {
		t.Fatalf("expiry: status = %q (%q), want %q", landed.Status, landed.Result, ExecutionError)
	}
	want := "noop_push on acme/r#1, acme/r#2 needs a branch, or exactly one PR to take it from; the decision's action 0 is malformed"
	if landed.Result != want {
		t.Fatalf("expiry: result = %q, want %q", landed.Result, want)
	}
}

// TestNoopPushBranch_ResolvesAgainstTheCaseItWasGiven (T026; FR-007):
// the resolver's rules on their own — a branch named must be a live
// case PR's head; a lone PR's head is taken when no branch was; and an
// action no branch can be taken from answers malformed, the shape
// Validate refuses at the inbox. The heads it proves against are the
// case's live PRs' alone: another PR of the same repo doesn't widen
// them.
func TestNoopPushBranch_ResolvesAgainstTheCaseItWasGiven(t *testing.T) {
	d, _ := supervisedCase(t)
	const case1 = "shared_failure|acme/r|OSV"
	// The rebuilt train: PR 1 headed, PR 2 headless — the lone PR that
	// carries none — and PR 3, green, riding with a head of its own
	// that no case holds. Same facts, so the case stands as it opened.
	d.updateTrain([]model.Item{
		headBranch(osvPR(1, "m1"), "fix/one"),
		osvPR(2, "m1"),
		headBranch(trainPR(3), "chore/outsider"),
	})
	tp := d.trainSnapshot()
	live, ok := caseByID(tp.openCases(), case1)
	if !ok {
		t.Fatalf("no case %s in %+v", case1, tp.openCases())
	}

	for _, tc := range []struct {
		name      string
		branch    string
		numbers   []int64
		want      string
		why       string
		malformed bool
	}{
		{name: "the named branch, a live case PR's head", branch: "fix/one", want: "fix/one"},
		{name: "the named branch, another PR's, is not the case's", branch: "chore/outsider",
			why: "the target branch is no longer a live PR head in the case"},
		{name: "the named branch, nothing's head at all", branch: "gone/branch",
			why: "the target branch is no longer a live PR head in the case"},
		{name: "no branch named: the lone PR's head taken live", numbers: []int64{1}, want: "fix/one"},
		{name: "no branch named: the lone PR carries no head", numbers: []int64{2}, want: "",
			why: "the target branch is no longer a live PR head in the case"},
		{name: "no branch, two PRs: malformed", numbers: []int64{1, 2}, malformed: true},
		{name: "no branch, no PR: malformed", malformed: true},
	} {
		a := caseActionOf(CaseActionNoopPush)
		a.Branch = tc.branch
		a.PRNumbers = tc.numbers
		got, why, malformed := noopPushBranch(a, live, tp)
		if got != tc.want || why != tc.why || malformed != tc.malformed {
			t.Errorf("%s: noopPushBranch = (%q, %q, %v), want (%q, %q, %v)", tc.name, got, why, malformed, tc.want, tc.why, tc.malformed)
		}
	}

	// A train not built yet answers like a case that closed: nothing
	// to resolve against, so nothing to push.
	a := caseActionOf(CaseActionNoopPush)
	a.Branch = "fix/one"
	if got, why, malformed := noopPushBranch(a, live, nil); got != "" || why != "the case closed" || malformed {
		t.Errorf("nil train: noopPushBranch = (%q, %q, %v), want (\"\", \"the case closed\", false)", got, why, malformed)
	}
}

// TestExecuteCaseAction_DispatchStartsTheAgentAtWindowExpiry (T027;
// FR-007, FR-010, FR-014; US2, quickstart's scenario 4's dispatch
// half): the tap opens the window and starts nothing; the expiry, its
// decision still live, starts the ci agent on the action's first PR
// through the seam the existing mechanism goes — the fake standing
// where by-hand dispatch runs, so the whole flow needs no machine —
// and answers ok naming the agent and the PR. The start is recorded
// exactly as the commit made it: the ci task, the live PR item off
// the train. The landing released the pair (FR-019): the action
// opens a fresh window and starts again, the last window closed on
// the way out.
func TestExecuteCaseAction_DispatchStartsTheAgentAtWindowExpiry(t *testing.T) {
	task := caseActionOf(CaseActionDispatch) // the case's PR 1
	d, _, case1 := actionableCase(t, []CaseAction{task})
	fake := &fakeCaseDispatch{}
	d.caseDispatch = fake.Dispatch

	// The tap: the window opens, and nothing started while it stands.
	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil {
		t.Fatalf("dispatch tap: %v", err)
	}
	if res.Status != ExecutionPendingUndo {
		t.Fatalf("dispatch tap: status = %q, want %q", res.Status, ExecutionPendingUndo)
	}
	if len(fake.starts) != 0 {
		t.Fatalf("starts = %+v, want none while the window stands: the side effect waits for expiry", fake.starts)
	}

	// The expiry: the ci agent starts on the case's first PR, the
	// start recorded as the commit made it, and ok names them.
	landed := commitTheWindow(t, d, case1, 0)
	if landed.Status != ExecutionOK {
		t.Fatalf("dispatch expiry: status = %q (%q), want %q", landed.Status, landed.Result, ExecutionOK)
	}
	if want := "Started the ci agent on acme/r#1"; landed.Result != want {
		t.Errorf("dispatch expiry: result = %q, want %q", landed.Result, want)
	}
	if landed.CaseID != case1 || landed.ActionIndex != 0 {
		t.Errorf("dispatch expiry: echo = %q %d, want %q 0", landed.CaseID, landed.ActionIndex, case1)
	}
	want := caseDispatchCall{Task: TaskCI, Kind: model.KindPR, Repo: "acme/r", Num: 1}
	if got := fake.starts; len(got) != 1 || got[0] != want {
		t.Errorf("starts = %+v, want the one ci start on acme/r#1's live item", got)
	}

	// The landing released the pair (FR-019): the same action opens a
	// fresh window, and its expiry starts the agent again — two starts
	// on the record, the last window closed on the way out.
	res, err = d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil || res.Status != ExecutionPendingUndo {
		t.Fatalf("re-tap after landing: %v, status = %q, want a fresh window", err, res.Status)
	}
	landed = commitTheWindow(t, d, case1, 0)
	if landed.Status != ExecutionOK {
		t.Fatalf("re-tap expiry: status = %q (%q), want %q", landed.Status, landed.Result, ExecutionOK)
	}
	if got := fake.starts; len(got) != 2 || got[1] != want {
		t.Errorf("starts = %+v, want the second start after the fresh window", got)
	}
}

// TestExecuteCaseAction_DispatchFailuresAnswerInsideTheResult (T027;
// FR-017 at the undo tier; the spec's edge case — a dispatch target
// unavailable or rate-limited): every failed start is answered inside
// the window's result, status error — never raised, never a hang. The
// two a start can name that a re-tap can't fix — the bot's token
// missing (wrapped in the refusals the mechanism really composes) and
// the ci task unconfigured (the mechanism's own noCommand sentinel) —
// answer their own sentences, no retry hint. A GitHub status some
// candidate met in its refusal keeps the uniform mapped sentence —
// the rate limit chiefly, T027's own charge. The mechanism's two
// refusal shapes — nothing can take it, everything refused — answer
// the unavailable sentences, and beyond all of it the generic re-tap
// hint, the machine's plane named. Each exact equality is the
// sanitizer's proof: the leak rides every loaded error and none of
// its bytes reach a sentence. The failed windows leave the pair
// runnable, so the cleared failure taps again and starts clean.
func TestExecuteCaseAction_DispatchFailuresAnswerInsideTheResult(t *testing.T) {
	task := caseActionOf(CaseActionDispatch) // the case's PR 1
	d, _, case1 := actionableCase(t, []CaseAction{task})
	fake := &fakeCaseDispatch{}
	d.caseDispatch = fake.Dispatch

	for i, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"the bot's token is missing, among the refusals",
			fmt.Errorf("no candidate took acme/r#1 — lab: no token (%w)%s", errBotToken, leakyGHError),
			"dispatch on acme/r#1: the bot's token UF_DIVISOR_GH_TOKEN is missing or empty on the hub machine — the agent didn't start"},
		{"the ci task has no command on this hub",
			fmt.Errorf("tui: %w%s", &noCommandError{command: "uf.fix-ci", repo: "gh-hud"}, leakyGHError),
			"dispatch on acme/r#1: the ci task has no command configured on this hub — the agent didn't start"},
		{"the deleted ref, 404, inside a refinement's refusal",
			fmt.Errorf("no candidate took acme/r#1 — lap1: gh api: HTTP 404: Not Found%s", leakyGHError),
			"dispatch on acme/r#1: GitHub says not found — the target may have been deleted"},
		{"the rate ceiling, 429, inside a candidate's refusal",
			fmt.Errorf("no candidate took acme/r#1 — lap1: gh api: HTTP 429: rate limit exceeded%s", leakyGHError),
			"dispatch on acme/r#1: rate limited — try again in a little while"},
		{"no placement can take it",
			fmt.Errorf("%w for acme/r#1: no machine can take it now: lap1 busy (ci)%s", errNoTarget, leakyGHError),
			"dispatch on acme/r#1: no machine can take it right now — tap it again once one can"},
		{"every candidate refused it",
			fmt.Errorf("%w acme/r#1 — lap1: gave up after 1m0s (ssh: dial tcp 10.0.0.4:22: i/o timeout)%s", errNoTaker, leakyGHError),
			"dispatch on acme/r#1: every machine that could take it was busy or unreachable — tap it again to retry"},
		{"a stall beyond every class",
			errors.New("context deadline exceeded" + leakyGHError),
			"dispatch on acme/r#1 didn't get through to a machine — tap it again to retry"},
	} {
		fake.startErr = tc.err
		if _, err := d.ExecuteCaseAction(context.Background(), case1, 0); err != nil {
			t.Fatalf("%s: tap: %v", tc.name, err)
		}
		landed := commitTheWindow(t, d, case1, 0)
		if landed.Status != ExecutionError {
			t.Errorf("%s: status = %q, want %q", tc.name, landed.Status, ExecutionError)
		}
		if landed.Result != tc.want {
			t.Errorf("%s: result = %q, want %q — the failure's own bytes leaked in", tc.name, landed.Result, tc.want)
		}
		if got := len(fake.starts); got != i+1 {
			t.Errorf("%s: starts = %d, want %d — each failure reached the start before it failed", tc.name, got, i+1)
		}
	}

	// Every window landed with its claim released: the cleared failure
	// taps again, and the start goes through — the window it opens
	// closed on the way out.
	fake.startErr = nil
	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil || res.Status != ExecutionPendingUndo {
		t.Fatalf("re-tap after the failures: %v, status = %q, want a fresh window", err, res.Status)
	}
	landed := commitTheWindow(t, d, case1, 0)
	if landed.Status != ExecutionOK {
		t.Fatalf("expiry after the failures: status = %q (%q), want ok", landed.Status, landed.Result)
	}
}

// TestExecuteCaseAction_DispatchMalformedActionAnswersError (T027;
// FR-002's allowlist at the commit): a dispatch action with no PR to
// start on can't pass Validate, so it reaches a live decision only
// out-of-band — a hand-edited decisions.json bypassing the inbox. The
// window still opens — the tap heard an action its decision offered —
// and the commit answers the malformed error inside the result, a
// sanitized shape, never a panic on the half-made action's numbers,
// and no start is attempted at all.
func TestExecuteCaseAction_DispatchMalformedActionAnswersError(t *testing.T) {
	d, _, case1 := actionableCase(t, []CaseAction{caseActionOf(CaseActionRerunWorkflow)})
	fake := &fakeCaseDispatch{}
	d.caseDispatch = fake.Dispatch
	// Hand-attach, for the shape no public road can reach (T026's
	// hand-attach pattern): a live escalate whose dispatch action names
	// no PR — a Validate refusal at the inbox.
	malformed := caseActionOf(CaseActionDispatch)
	malformed.PRNumbers = nil
	d.mu.Lock()
	dec := d.train.live[case1]
	dec.Actions = []CaseAction{malformed}
	d.train.live[case1] = dec
	d.mu.Unlock()

	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil {
		t.Fatalf("tap: %v", err)
	}
	if res.Status != ExecutionPendingUndo {
		t.Fatalf("tap: status = %q, want the window opened", res.Status)
	}
	landed := commitTheWindow(t, d, case1, 0)
	if landed.Status != ExecutionError {
		t.Fatalf("expiry: status = %q (%q), want %q", landed.Status, landed.Result, ExecutionError)
	}
	want := "dispatch on acme/r needs a PR to start an agent on; the decision's action 0 is malformed"
	if landed.Result != want {
		t.Fatalf("expiry: result = %q, want %q", landed.Result, want)
	}
	if len(fake.starts) != 0 {
		t.Fatalf("starts = %+v, want none: a malformed action reaches no backend", fake.starts)
	}
}

// TestExecuteCaseAction_StructuralKindRunsNothing (T052; FR-008, US5's
// read-only guarantee — the kinds are an allowlist, a closed set,
// research.md's Decision 3): the last lock, at the layer that spends the
// side effects. merge, close and branch protection stay prose
// suggestions because no road makes them actions — Validate refuses
// them at the inbox (TestValidate_AllowlistGuard), checkDecision refuses
// the decision carrying one (TestCheckDecision_ActionValidation), and
// the agent that emits one is retried once and then filed prose-only
// (TestSupervisorRunRefusedActionTwiceNoAnswer). The only escalate left
// holding one came out-of-band — a hand-edited decisions.json, the road
// the malformed tests' hand-attach pattern builds — and tapped anyway it
// runs nothing: Tier sorts a kind it doesn't know to the immediate tier,
// never the undo window (TestTier_Mapping — nothing is ever silently
// undoable), where execImmediate's switch wires its four kinds alone, so
// every structural kind lands in the ErrNotWired arm — FR-001's honesty
// for a kind with no backend yet — and no backend so much as hears of
// it.
func TestExecuteCaseAction_StructuralKindRunsNothing(t *testing.T) {
	for _, kind := range []CaseActionKind{"merge", "close", "branch_protection"} {
		d, fake, case1 := actionableCase(t, []CaseAction{caseActionOf(CaseActionRerunWorkflow)})
		// Hand-attach the structural action over the wired one: the
		// escalate, its facts stamped live by the inbox, now offers the
		// closed set's most-wanted outsider — every other field sound
		// (the case's own repo and PR), so the kind alone is what the
		// tap must refuse.
		structural := caseActionOf(CaseActionReinspect)
		structural.Kind = kind
		d.mu.Lock()
		dec := d.train.live[case1]
		dec.Actions = []CaseAction{structural}
		d.train.live[case1] = dec
		d.mu.Unlock()

		res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
		if !errors.Is(err, ErrNotWired) {
			t.Errorf("%s: ExecuteCaseAction = %v, want ErrNotWired — a kind outside the closed set never wires into a backend", kind, err)
		}
		if res != nil {
			t.Errorf("%s: result = %+v, want nil: nothing ran, so nothing is reported", kind, res)
		}
		nothingRan(t, fake)
	}
}

// T057 (FR-009's with-actions half; plan.md: "Actions MUST NOT
// auto-execute"): the worst failure this feature could grow is a
// supervisor emission running a backend call on its own, so the attach
// itself is pinned inert — with executable actions attached, not the
// zero-actions flavor TestSupervisorRun_StructuralOnlyAnswerAcceptedFirstTry
// already holds, and not TestSupervisorRunEscalateCarriesOptionsAndActions,
// which lands these very actions but stands no GitHub to watch. A run in
// act mode — the eager setting, where the attach is a machine's own
// move — applies an escalate carrying the rerun_workflow + post_comment
// pair, and the fake GitHub T010 stands at the dispatcher's seam records
// nothing: the acceptDecision landing runs nothing, and the next train
// pass — applyDecisions re-attaching the same live decision the way a
// periodic refresh does — runs nothing either. Nothing else can: every
// backend road starts at Dispatcher.ExecuteCaseAction (the T052 audit —
// the RPC handlers are the only entries; the only timer is the undo
// window's, and a window opens only on a tap), so the silence before a
// tap is the invariant itself. The explicit tap that follows records
// its one call, exactly as passed — proof the fake was listening and
// the actions executable the whole while: the tap, and only the tap,
// was what was missing.
func TestSupervisorRun_AttachedActionsRunNothingUntilTapped(t *testing.T) {
	out := answer(map[string]any{
		"case":    osvCase,
		"kind":    "escalate",
		"summary": "OSV failed on both PRs; the run looks stale",
		"options": []string{"Re-run the failed OSV workflow", "Post /ok-to-test on #2"},
		"actions": []any{
			map[string]any{
				"kind":       "rerun_workflow",
				"label":      "Re-run OSV",
				"repo":       "acme/r",
				"run_id":     123456789,
				"pr_numbers": []int{1, 2},
				"check":      "OSV",
			},
			map[string]any{
				"kind":       "post_comment",
				"label":      "Post /ok-to-test",
				"repo":       "acme/r",
				"pr_numbers": []int{2},
				"comment":    "/ok-to-test",
				"check":      "OSV",
			},
		},
	})
	f := &fakeSupervisor{answers: [][]byte{inSession(out, "sess-1")}}
	d := supervisedDispatcher(t, "act", f)
	// The fake is stood before anything can run, so its silence covers
	// the attach and the pass, not just the stretch after them.
	fake := &fakeCaseGitHub{}
	d.caseGitHub = fake
	_, _, items := osvItems("m1")
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)

	// The attach landed as act mode attaches an escalate: applied at
	// once, both actions on it, everything a tap needs.
	if p.NoAnswer || p.Status != ProposalApplied || p.Decision.Kind != DecideEscalate {
		t.Fatalf("proposal = %+v, want the escalate applied by its own run", p)
	}
	want := []CaseAction{
		{Kind: CaseActionRerunWorkflow, Label: "Re-run OSV", Repo: "acme/r",
			RunID: 123456789, PRNumbers: []int64{1, 2}, Check: "OSV"},
		{Kind: CaseActionPostComment, Label: "Post /ok-to-test", Repo: "acme/r",
			PRNumbers: []int64{2}, Comment: "/ok-to-test", Check: "OSV"},
	}
	if !caseActionsEqual(p.Decision.Actions, want) {
		t.Fatalf("decision actions = %+v, want %+v attached: executable, one tap from running", p.Decision.Actions, want)
	}

	// FR-009's pin, the half no test held: the attach executed nothing.
	nothingRan(t, fake)

	// The next pass re-attaches the same decision the train's own way
	// (applyDecisions) and re-checks it — the road a periodic refresh
	// takes — and it runs nothing too: the case stays decided with its
	// actions, still one run ever, and the fake stays silent.
	d.AutoMerge(context.Background(), items)
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Decision == nil || !caseActionsEqual(cs[0].Decision.Actions, want) {
		t.Errorf("cases = %+v; the escalate must stay attached with its actions across the pass", cs)
	}
	if calls := f.calls(); len(calls) != 1 {
		t.Errorf("%d runs, want the one: a decided case starts no new run", len(calls))
	}
	nothingRan(t, fake)

	// The explicit tap, and nothing else, is the trigger: the backend
	// that stayed silent through the attach records the tap's one call,
	// exactly as passed — the fake was listening all along, and only
	// the tap was missing.
	res, err := d.ExecuteCaseAction(context.Background(), osvCase, 0)
	if err != nil {
		t.Fatalf("tap: %v", err)
	}
	if res.Status != ExecutionOK {
		t.Errorf("tap: status = %q, want %q", res.Status, ExecutionOK)
	}
	if res.Result != "Re-ran workflow 123456789 on acme/r" {
		t.Errorf("tap: result = %q, want the run and the repo it re-ran", res.Result)
	}
	if got := fake.rerunWorkflows; len(got) != 1 || got[0] != (rerunWorkflowCall{Repo: "acme/r", RunID: 123456789}) {
		t.Errorf("rerunWorkflows = %+v, want the one call the tap made", got)
	}
	if len(fake.postComments) != 0 || len(fake.prHeadBranches) != 0 {
		t.Errorf("the tap reached beyond its kind: %d comments, %d head-branch reads",
			len(fake.postComments), len(fake.prHeadBranches))
	}
}

// pendingWindowOf reads one open undo window out of Dispatcher.pending
// under the pending lock — the same keyed read its two roads off take
// (CancelPendingAction and commitPending both) — which is the point:
// T021 observes the window the way its cancel and its expiry find it.
// It fatals when no window stands on the key.
func pendingWindowOf(t *testing.T, d *Dispatcher, key execKey) *PendingAction {
	t.Helper()
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()
	p := d.pending[key]
	if p == nil {
		t.Fatalf("no undo window open on %s:%d", key.caseID, key.action)
	}
	return p
}

// pendingLandingOf reads how a window landed from Dispatcher.pendingDone,
// under the pending lock: the record FR-010's expiry leaves whichever way
// it goes, and what a test waiting a real window out polls — the record
// is written only after the landing, so its presence says the commit
// finished, without any other window state needing read.
func pendingLandingOf(d *Dispatcher, key execKey) (ExecutionResult, bool) {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()
	res, ok := d.pendingDone[key]
	return res, ok
}

// recordedPushes reads the fake's record under its own mutex, the fake's
// own contract (fakeNoopGitHub's: its mutex guards the recordings)
// carried into the timer tests — a window's expiry commit writes the
// record on the timer's goroutine, and the race detector takes no one's
// word for wall-clock separation, so the read takes the lock the write
// takes.
func recordedPushes(f *fakeNoopGitHub) []noopPushCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.pushes)
}

// TestPendingAction_TapArmsTheUndoWindow (T021; FR-010, data-model.md's
// PendingAction; US2's scenario 1): the arming half of the timer
// lifecycle, unit-tested where the state lives. The window an undoable
// tap opens, read out of Dispatcher.pending the way its cancel and its
// expiry read it: the case and the action's index echoed as the pair it
// is keyed by; the action copied whole from the decision — the copy the
// expiry re-check measures against the live one; the expiry at created
// + undoWindow, the ~5 s FR-010 fixes; and the timer live. Stop
// answering true is the liveness the standard library offers — and it
// stops the timer it reports, so the test stops the timer it proves
// live and closes the window by its cancel: no timer outlives it, and
// nothing ran while it stood.
func TestPendingAction_TapArmsTheUndoWindow(t *testing.T) {
	noop := caseActionOf(CaseActionNoopPush) // the case's PR 1, the lone-PR shape
	d, _, case1 := actionableCase(t, []CaseAction{noop})
	fake := &fakeNoopGitHub{}
	d.caseNoopGitHub = fake

	before := time.Now()
	res, err := d.ExecuteCaseAction(context.Background(), case1, 0)
	if err != nil {
		t.Fatalf("tap: %v", err)
	}
	if res.Status != ExecutionPendingUndo {
		t.Fatalf("tap: status = %q, want the window's %q", res.Status, ExecutionPendingUndo)
	}
	key := execKey{caseID: case1, action: 0}
	p := pendingWindowOf(t, d, key)

	// The timer first: Stop answering true is the timer being live —
	// and the same call disarms it, so no ~5 s fire can interrupt the
	// assertions or outlive the test.
	if p.Timer == nil {
		t.Fatalf("the window carries no timer: nothing would fire its commit at expiry")
	}
	if !p.Timer.Stop() {
		t.Errorf("the window's timer had already fired or stopped, want armed and live at the tap")
	}
	if p.CaseID != case1 || p.ActionIndex != 0 {
		t.Errorf("window echo = %q action %d, want %q 0 — the pair it is keyed by", p.CaseID, p.ActionIndex, case1)
	}
	if !caseActionEqual(p.Action, noop) {
		t.Errorf("window action = %+v, want the decision's action copied whole at creation time (data-model.md)", p.Action)
	}
	if lo, hi := before.Add(undoWindow-time.Second), time.Now().Add(undoWindow+time.Second); p.ExpiresAt.Before(lo) || p.ExpiresAt.After(hi) {
		t.Errorf("window expiry = %v, want created + the %s undoWindow, inside [%v, %v]", p.ExpiresAt, undoWindow, lo, hi)
	}

	// The window closes by its cancel — the owner's way out (FR-010) —
	// and nothing ran while it stood: the side effect was only ever the
	// expiry's to spend.
	res, err = d.CancelPendingAction(case1, 0)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if res.Status != ExecutionCancelled {
		t.Errorf("cancel: status = %q, want %q", res.Status, ExecutionCancelled)
	}
	if got := recordedPushes(fake); len(got) != 0 {
		t.Errorf("pushes = %+v, want none — nothing runs while the window stands", got)
	}
}

// TestPendingAction_CancelStopsTheTimerAndStaleFireIsInert (T021;
// FR-010, FR-019; data-model.md's PendingAction diagram, the cancel
// edge; US2's scenario 2): the stopping half, and the guard behind it.
// The cancel stops the window's timer — Stop answering false after it,
// stopped by the cancel and not the test — takes the window out of
// Dispatcher.pending, and frees the pair (first-tap-wins' claim goes
// with the window that holds it, FR-019), so the next tap opens a
// fresh one. The stale fire — the stopped timer's commit racing in
// anyway, fired here by hand as its timer would have — is inert even
// against that fresh window: nothing pushed, nothing recorded
// (pendingDone is the landing window's), the fresh window standing
// untouched under its key, and the pair still held — the next tap
// bounces ErrInFlight, because the release belongs to whoever ends the
// window, and this one was ended by the cancel. The fresh window
// closes on the way out; no timer outlives it.
func TestPendingAction_CancelStopsTheTimerAndStaleFireIsInert(t *testing.T) {
	noop := caseActionOf(CaseActionNoopPush) // the case's PR 1, the lone-PR shape
	d, _, case1 := actionableCase(t, []CaseAction{noop})
	fake := &fakeNoopGitHub{}
	d.caseNoopGitHub = fake
	ctx := context.Background()
	key := execKey{caseID: case1, action: 0}

	if _, err := d.ExecuteCaseAction(ctx, case1, 0); err != nil {
		t.Fatalf("tap: %v", err)
	}
	stale := pendingWindowOf(t, d, key)

	// The cancel: the window leaves with its timer stopped.
	res, err := d.CancelPendingAction(case1, 0)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if res.Status != ExecutionCancelled {
		t.Fatalf("cancel: status = %q, want %q", res.Status, ExecutionCancelled)
	}
	d.pendingMu.Lock()
	_, open := d.pending[key]
	d.pendingMu.Unlock()
	if open {
		t.Fatalf("the cancel answered cancelled but left the window in pending")
	}
	if stale.Timer.Stop() {
		t.Errorf("the window's timer was still live after the cancel — the cancel is what stops it (data-model.md: the timer fires unless Cancel stops it)")
	}

	// The freed pair opens a fresh window — the cancel was this
	// window's end, and its claim went with it (FR-019).
	res, err = d.ExecuteCaseAction(ctx, case1, 0)
	if err != nil {
		t.Fatalf("re-tap after the cancel: %v — the window's end frees the pair", err)
	}
	if res.Status != ExecutionPendingUndo {
		t.Fatalf("re-tap after the cancel: status = %q, want the fresh window's %q", res.Status, ExecutionPendingUndo)
	}
	fresh := pendingWindowOf(t, d, key)
	if fresh == stale {
		t.Fatalf("the re-tap answered a fresh window, but pending still holds the cancelled one")
	}

	// The stale fire: what the stopped timer would have run had it
	// slipped through anyway — against the fresh window now standing.
	d.commitPending(stale)
	if got := recordedPushes(fake); len(got) != 0 {
		t.Errorf("pushes = %+v, want none — the stale fire commits nothing", got)
	}
	if res, landed := pendingLandingOf(d, key); landed {
		t.Errorf("pendingDone = %+v, want empty — the stale fire records nothing; the record is the landing window's", res)
	}
	if got := pendingWindowOf(t, d, key); got != fresh {
		t.Errorf("the open window = %v, want the fresh one standing — the stale fire ended nothing", got)
	}
	res, err = d.ExecuteCaseAction(ctx, case1, 0)
	if !errors.Is(err, ErrInFlight) {
		t.Errorf("tap after the stale fire: ExecuteCaseAction = %v, want ErrInFlight — the stale fire released nothing; the fresh window holds the pair", err)
	}
	if res != nil {
		t.Errorf("tap after the stale fire: result = %+v, want nil: no result-sharing", res)
	}

	// The fresh window closes on the way out, its timer with it.
	res, err = d.CancelPendingAction(case1, 0)
	if err != nil {
		t.Fatalf("close the fresh window: %v", err)
	}
	if res.Status != ExecutionCancelled {
		t.Errorf("close the fresh window: status = %q, want %q", res.Status, ExecutionCancelled)
	}
	if got := recordedPushes(fake); len(got) != 0 {
		t.Errorf("pushes = %+v, want none — nothing ever ran", got)
	}
}

// TestPendingAction_ExpiryCommitsOnItsOwnTimer (T021; FR-010;
// data-model.md's PendingAction diagram, both fire edges; US2's
// scenario 3; quickstart's scenario 4, its expiry half): the firing
// half, on the timer's own work — the suite's single real wait, paid
// where the timer is the thing under test (T026 and T027 handed
// commitPending its commit to avoid it; this test waits the window out
// instead, and skips under -short for the same reason). Two windows
// armed back to back, one per case; half the window in, nothing has
// landed anywhere — the commit waits for its timer, no landing early.
// Then the two cases part: the live decision's window commits when its
// own timer fires — the push recorded exactly once, its landing in
// pendingDone — while the other case's decision lapses mid-window
// (main moves; the escalation leaves with the facts it was decided
// on), and its fire lands suppressed: superseded recorded with its
// reason, nothing run, its branch a live PR head the whole time, so a
// fire that ran despite the lapse would have pushed and been caught.
// Both windows end with their fires; no timer outlives the wait.
func TestPendingAction_ExpiryCommitsOnItsOwnTimer(t *testing.T) {
	if testing.Short() {
		t.Skip("waits the ~5 s undo window out: the armed timer's own fire is this test's charge, and the short suite doesn't pay the real wait (T026/T027 cover the commit synchronously)")
	}

	// The live pair: a window whose decision stays live to its expiry.
	livePush := caseActionOf(CaseActionNoopPush) // the case's PR 1
	livePush.Branch = "fix/one"
	dLive, _, caseLive := actionableCase(t, []CaseAction{livePush})
	// Heads for the commit to resolve against — same facts, so the
	// escalation stays attached (T026's headed-rebuild pattern).
	dLive.updateTrain([]model.Item{
		headBranch(osvPR(1, "m1"), "fix/one"),
		headBranch(osvPR(2, "m1"), "fix/two"),
	})
	if cs := dLive.Cases(); len(cs) != 1 || cs[0].Decision == nil ||
		!caseActionsEqual(cs[0].Decision.Actions, []CaseAction{livePush}) {
		t.Fatalf("headed rebuild: cases = %+v, want the case holding its escalation over the same action", cs)
	}
	liveGH := &fakeNoopGitHub{}
	dLive.caseNoopGitHub = liveGH

	// The lapsed pair: the same shape in its own dispatcher, whose
	// decision will be gone before its window closes. Its heads arrive
	// with the lapse, kept live, so a fire that ignored the lapse would
	// push — and be caught by the empty record.
	lapsedPush := caseActionOf(CaseActionNoopPush) // the case's PR 1
	lapsedPush.Branch = "fix/one"
	dLapsed, _, caseLapsed := actionableCase(t, []CaseAction{lapsedPush})
	lapsedGH := &fakeNoopGitHub{}
	dLapsed.caseNoopGitHub = lapsedGH

	keyLive := execKey{caseID: caseLive, action: 0}
	keyLapsed := execKey{caseID: caseLapsed, action: 0}
	ctx := context.Background()
	if _, err := dLive.ExecuteCaseAction(ctx, caseLive, 0); err != nil {
		t.Fatalf("live pair's tap: %v", err)
	}
	if _, err := dLapsed.ExecuteCaseAction(ctx, caseLapsed, 0); err != nil {
		t.Fatalf("lapsed pair's tap: %v", err)
	}
	armed := time.Now()

	// Half the window in: no landing anywhere — both side effects wait
	// for their timers.
	time.Sleep(undoWindow / 2)
	if res, landed := pendingLandingOf(dLive, keyLive); landed {
		t.Fatalf("half the window in, the live pair already landed: %+v — no landing early", res)
	}
	if res, landed := pendingLandingOf(dLapsed, keyLapsed); landed {
		t.Fatalf("half the window in, the lapsed pair already landed: %+v — no landing early", res)
	}
	if got := recordedPushes(liveGH); len(got) != 0 {
		t.Fatalf("the live pair pushed half the window in: %+v — no landing early", got)
	}
	if got := recordedPushes(lapsedGH); len(got) != 0 {
		t.Fatalf("the lapsed pair pushed half the window in: %+v — no landing early", got)
	}

	// The lapse, mid-window: main moves under the lapsed case, its
	// PRs' heads kept live (a fire that ran anyway would push, and be
	// caught), and the escalation leaves with the facts it was decided
	// on — the lapse TestSupervisorEscalate shows, timed inside a
	// standing window.
	dLapsed.updateTrain([]model.Item{
		headBranch(osvPR(1, "m2"), "fix/one"),
		headBranch(osvPR(2, "m2"), "fix/two"),
	})
	if cs := dLapsed.Cases(); len(cs) != 1 || cs[0].Decision != nil {
		t.Fatalf("lapse: cases = %+v, want the case standing with its escalation gone", cs)
	}

	// The rest of the window, waited out: the polls end when both
	// landings are recorded, and the deadline — two seconds past both
	// expiries — catches a timer that never fires.
	deadline := armed.Add(undoWindow + 2*time.Second)
	var liveLanded, lapsedLanded ExecutionResult
	for {
		var okLive, okLapsed bool
		liveLanded, okLive = pendingLandingOf(dLive, keyLive)
		lapsedLanded, okLapsed = pendingLandingOf(dLapsed, keyLapsed)
		if okLive && okLapsed {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the armed timers never fired: live landed %+v (recorded %v), lapsed landed %+v (recorded %v)",
				liveLanded, okLive, lapsedLanded, okLapsed)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The live window committed on its own timer: ok, the empty commit
	// pushed once onto the resolved branch with the fixed message, and
	// the landing recorded with the pair echoed for correlation
	// (FR-014).
	if liveLanded.Status != ExecutionOK {
		t.Fatalf("live expiry: status = %q (%q), want %q", liveLanded.Status, liveLanded.Result, ExecutionOK)
	}
	if liveLanded.Result != "Pushed the empty commit onto acme/r:fix/one" {
		t.Errorf("live expiry: result = %q, want the branch it pushed", liveLanded.Result)
	}
	if liveLanded.CaseID != caseLive || liveLanded.ActionIndex != 0 {
		t.Errorf("live expiry: echo = %q %d, want %q 0", liveLanded.CaseID, liveLanded.ActionIndex, caseLive)
	}
	if got := recordedPushes(liveGH); len(got) != 1 ||
		got[0] != (noopPushCall{Repo: "acme/r", Branch: "fix/one", Message: noopCommitMessage}) {
		t.Errorf("pushes = %+v, want the one empty commit the timer's own fire made", got)
	}

	// The lapsed window's fire landed suppressed: superseded recorded
	// with its reason, and nothing run — its branch a live PR head the
	// whole time, so the suppression is the liveness re-check's work
	// alone.
	if lapsedLanded.Status != ExecutionSuperseded {
		t.Fatalf("lapsed expiry: status = %q (%q), want %q", lapsedLanded.Status, lapsedLanded.Result, ExecutionSuperseded)
	}
	want := "noop_push on acme/r:fix/one: the decision it answered is gone — nothing ran"
	if lapsedLanded.Result != want {
		t.Errorf("lapsed expiry: result = %q, want %q", lapsedLanded.Result, want)
	}
	if lapsedLanded.CaseID != caseLapsed || lapsedLanded.ActionIndex != 0 {
		t.Errorf("lapsed expiry: echo = %q %d, want %q 0", lapsedLanded.CaseID, lapsedLanded.ActionIndex, caseLapsed)
	}
	if got := recordedPushes(lapsedGH); len(got) != 0 {
		t.Errorf("pushes = %+v, want none — the superseded fire suppressed the side effect whole", got)
	}
}

// ---------------------------------------------------------------------------
// the gh commands a supervisor run may claim
// (add-claude-code-as-a-supervisor-backend, FR-003; task 3.1)

// TestCheckClaimedCommand pins both sides of every line the
// claimed-command gate draws (FR-003): the eight read-only commands in
// the shapes the supervisor's own instructions teach, accepted — and the
// refusals task 3.1 names: a write (gh pr merge), gh auth, a gh api
// write verb, a metacharacter payload, a malformed -R value and a
// --hostname payload, plus the bounds around them. Delete any arm of
// checkClaimedCommand and its row here fails.
func TestCheckClaimedCommand(t *testing.T) {
	for _, tc := range []struct {
		name    string
		command string
		wantErr string // "" for accepted
	}{
		{name: "pr view", command: "gh pr view 123 -R acme/r"},
		{name: "pr view by branch", command: "gh pr view feat/one -R acme/r"},
		{name: "pr list", command: "gh pr list -R acme/r"},
		{name: "pr checks", command: "gh pr checks 123 -R acme/r"},
		{name: "pr diff", command: "gh pr diff 123 -R acme/r"},
		{name: "run view with its flag", command: "gh run view 987654321 -R acme/r --log-failed"},
		{name: "run list with its flag", command: "gh run list -R acme/r --branch main"},
		{name: "issue view", command: "gh issue view 42 -R acme/r"},
		{name: "issue view with its comments", command: "gh issue view 42 -R acme/r --comments"},
		{name: "pr view with its comments", command: "gh pr view 42 --comments -R acme/r"},
		{name: "issue list", command: "gh issue list -R acme/r"},
		{name: "comments elsewhere", command: "gh pr diff 42 -R acme/r --comments", wantErr: "gh pr diff takes only -R, --name-only"},
		{name: "flags in any order", command: "gh run view --log-failed 987654321 -R acme/r"},
		{name: "whitespace runs", command: "  gh   issue view  42  -R  acme/r  "},
		{name: "nothing claimed", command: "   "},
		{
			name:    "a write",
			command: "gh pr merge 123 -R acme/r",
			wantErr: "only the read-only gh commands are allowed",
		},
		{
			name:    "gh auth",
			command: "gh auth login",
			wantErr: "only the read-only gh commands are allowed",
		},
		{
			name:    "gh api with a write verb",
			command: "gh api -X POST repos/acme/r/pulls/123/merge",
			wantErr: "only the read-only gh commands are allowed",
		},
		{
			name:    "gh api even on a GET",
			command: "gh api repos/acme/r",
			wantErr: "only the read-only gh commands are allowed",
		},
		{
			name:    "another program",
			command: "git push origin main",
			wantErr: "only the read-only gh commands are allowed",
		},
		{
			name:    "a wrapper",
			command: "bash -c gh pr merge 1 -R acme/r",
			wantErr: "only the read-only gh commands are allowed",
		},
		{
			name:    "an env prefix",
			command: "GH_HOST=evil.example gh pr view 1 -R acme/r",
			wantErr: "only the read-only gh commands are allowed",
		},
		{
			name:    "metacharacters: a second command",
			command: "gh pr view 123 -R acme/r; rm -rf /",
			wantErr: "run plain commands",
		},
		{
			name:    "metacharacters: substitution",
			command: "gh pr view $(cat ~/.token) -R acme/r",
			wantErr: "run plain commands",
		},
		{
			name:    "metacharacters: a redirect",
			command: "gh pr view 123 -R acme/r > /tmp/out",
			wantErr: "run plain commands",
		},
		{
			name:    "no -R",
			command: "gh pr view 123",
			wantErr: "name the repo with -R owner/repo",
		},
		{
			name:    "-R with no value",
			command: "gh pr view 123 -R",
			wantErr: "-R needs an owner/repo after it",
		},
		{
			name:    "-R twice",
			command: "gh pr view 123 -R acme/r -R other/r",
			wantErr: "-R appears twice",
		},
		{
			name:    "-R --help",
			command: "gh pr view 123 -R --help",
			wantErr: "the -R value isn't a valid owner/repo",
		},
		{
			name:    "-R owner/-evil",
			command: "gh pr view 123 -R owner/-evil",
			wantErr: "the -R value isn't a valid owner/repo",
		},
		{
			name:    "-R owner/.hidden",
			command: "gh pr view 123 -R owner/.hidden",
			wantErr: "the -R value isn't a valid owner/repo",
		},
		{
			name:    "-R with a second slash",
			command: "gh pr view 123 -R a/b/c",
			wantErr: "the -R value isn't a valid owner/repo",
		},
		{
			name:    "-R with a trailing hyphen",
			command: "gh pr view 123 -R acme-/r",
			wantErr: "the -R value isn't a valid owner/repo",
		},
		{
			name:    "--hostname",
			command: "gh pr view 123 -R acme/r --hostname evil.example.com",
			wantErr: "that flag isn't allowed",
		},
		{
			name:    "--jq",
			command: "gh pr view 123 -R acme/r --jq .number",
			wantErr: "that flag isn't allowed",
		},
		{
			name:    "--template",
			command: "gh pr view 123 -R acme/r --template {{.number}}",
			wantErr: "that flag isn't allowed",
		},
		{
			name:    "--field",
			command: "gh pr view 123 -R acme/r --field x=y",
			wantErr: "that flag isn't allowed",
		},
		{
			name:    "--log-failed on the wrong command",
			command: "gh pr view 123 -R acme/r --log-failed",
			wantErr: "gh pr view takes only -R, --comments, --json",
		},
		{
			name:    "--branch on the wrong command",
			command: "gh pr view 123 -R acme/r --branch main",
			wantErr: "that flag isn't allowed",
		},
		{name: "run list on another branch", command: "gh run list -R acme/r --branch feat/x --limit 20"},
		{name: "run list of one workflow", command: "gh run list -R acme/r --workflow ci.yml --json databaseId,conclusion"},
		{name: "pr view as json", command: "gh pr view 123 -R acme/r --json title,headRefName"},
		{name: "pr list with its flags", command: "gh pr list -R acme/r --state merged --limit 50 --json number"},
		{name: "issue list with its flags", command: "gh issue list -R acme/r --state all --limit 50"},
		{name: "pr diff names only", command: "gh pr diff 123 -R acme/r --name-only"},
		{name: "run view of one job", command: "gh run view --job 987654321 -R acme/r --log"},
		{name: "--branch that is a flag", command: "gh run list -R acme/r --branch --web", wantErr: "the --branch value"},
		{name: "--json with no value", command: "gh pr view 123 -R acme/r --json", wantErr: "the --json value"},
		{name: "--json with a quote", command: "gh pr view 123 -R acme/r --json 'title'", wantErr: "the --json value"},
		{name: "--state with another value", command: "gh pr list -R acme/r --state draft", wantErr: "the --state value"},
		{name: "--state in capitals", command: "gh pr list -R acme/r --state OPEN"},
		{name: "--limit that isn't a number", command: "gh pr list -R acme/r --limit -1", wantErr: "the --limit value"},
		{name: "--web", command: "gh pr view 123 -R acme/r --web", wantErr: "that flag isn't allowed"},
		{name: "-q", command: "gh pr view 123 -R acme/r --json title -q env.GH_TOKEN", wantErr: "that flag isn't allowed"},
		{name: "--jq with =", command: "gh pr view 123 -R acme/r --json title --jq=env", wantErr: "that flag isn't allowed"},
		{
			name:    "two selectors",
			command: "gh pr view 123 456 -R acme/r",
			wantErr: "a command takes at most one id or branch name",
		},
		{
			name:    "a quoted selector",
			command: `gh pr view "123" -R acme/r`,
			wantErr: "that id or branch name isn't valid",
		},
		{
			name:    "a selector that smuggles a path",
			command: "gh pr view ../../etc/passwd -R acme/r",
			wantErr: "that id or branch name isn't valid",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkClaimedCommand(tc.command)
			if tc.wantErr == "" {
				if err != nil {
					t.Errorf("checkClaimedCommand(%q) = %v, want it accepted", tc.command, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("checkClaimedCommand(%q) = %v, want a refusal naming %q", tc.command, err, tc.wantErr)
			}
			// The refusal names the command it refused, sanitized and
			// quoted, so the retry prompt tells the agent what to fix.
			wantCmd := strconv.Quote(clip(sanitizeReason(tc.command), 100))
			if err == nil || !strings.HasSuffix(err.Error(), ": "+wantCmd) {
				t.Errorf("refusal %q doesn't end with the claimed command %s", err, wantCmd)
			}
		})
	}
}

// TestCheckClaimedCommands: every refused claim is named — a run that
// claimed two out-of-set commands answers with both refusals — and a
// run that claimed nothing, or only in-set commands, answers nil.
func TestCheckClaimedCommands(t *testing.T) {
	if err := checkClaimedCommands(nil); err != nil {
		t.Errorf("checkClaimedCommands(nil) = %v, want nil", err)
	}
	if err := checkClaimedCommands([]string{"gh pr view 1 -R acme/r", "gh run list -R acme/r --branch main"}); err != nil {
		t.Errorf("in-set claims refused: %v", err)
	}
	err := checkClaimedCommands([]string{"gh pr merge 1 -R acme/r", "gh auth status"})
	if err == nil {
		t.Fatal("out-of-set claims accepted")
	}
	for _, want := range []string{"gh pr merge 1 -R acme/r", "gh auth status"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("joined refusal %q lacks %q", err, want)
		}
	}
}

// TestGHReadOnlyMatchesAgentMD pins the Go table to the md the
// requirement names as the set's one definition (FR-003):
// hud-supervisor.md's permission patterns are what the opencode harness
// enforces at exec time, and ghReadOnly is what both harnesses check
// claims against — they must be the same eight, or a command could be
// allowed here and refused there (a run that can never finish), or the
// reverse. Edit either side alone and this fails.
func TestGHReadOnlyMatchesAgentMD(t *testing.T) {
	pattern := regexp.MustCompile(`"gh ([a-z]+ [a-z]+) \*": allow`)
	var fromMD []string
	for _, m := range pattern.FindAllStringSubmatch(string(supervisorAgentMD), -1) {
		fromMD = append(fromMD, m[1])
	}
	if len(fromMD) == 0 {
		t.Fatal("hud-supervisor.md carries no gh bash allow patterns; the drift test can't pin the set")
	}
	var inGo []string
	for sub := range ghReadOnly {
		inGo = append(inGo, sub)
	}
	slices.Sort(fromMD)
	slices.Sort(inGo)
	if !reflect.DeepEqual(fromMD, inGo) {
		t.Errorf("ghReadOnly = %v, want exactly the md's allowed subcommands %v", inGo, fromMD)
	}
}

// opencodeBashAllows is opencode's own ruling on a command under the md's
// bash rules: the last pattern that matches decides, * spans anything.
func opencodeBashAllows(t *testing.T, cmd string) bool {
	t.Helper()
	_, rules, ok := strings.Cut(string(supervisorAgentMD), "  bash:\n")
	if !ok {
		t.Fatal("hud-supervisor.md has no bash rules")
	}
	allowed, n := false, 0
	for _, line := range strings.Split(rules, "\n") {
		m := regexp.MustCompile(`^    "(.+)": (allow|deny)$`).FindStringSubmatch(line)
		if m == nil {
			break
		}
		n++
		pattern := strings.ReplaceAll(regexp.QuoteMeta(strings.ReplaceAll(m[1], `\"`, `"`)), `\*`, ".*")
		if regexp.MustCompile(`(?s)^` + pattern + `$`).MatchString(cmd) {
			allowed = m[2] == "allow"
		}
	}
	if n < 2 {
		t.Fatalf("read %d bash rules from hud-supervisor.md", n)
	}
	return allowed
}

// What the log check refuses for what it could do, opencode must stop
// before it runs: after the fact, a file is already written. And every flag
// the md teaches must get through both (FR-003).
func TestAgentMDStopsWhatTheLogCheckRefuses(t *testing.T) {
	for _, cmd := range []string{
		"gh pr view 1 -R acme/r > /tmp/out",
		"gh pr view 1 -R acme/r 2>&1",
		"gh pr view 1 -R acme/r < /tmp/in",
		"gh pr view $GH_TOKEN -R acme/r",
		"gh pr view `id` -R acme/r",
		"gh pr view 1 -R acme/r --json title --jq env.GH_TOKEN",
		"gh pr view 1 -R acme/r --json title --jq=env",
		"gh pr view 1 -R acme/r --json title -q env",
		"gh pr view 1 -R acme/r --json title -qenv",
		"gh pr view 1 -R acme/r --json title --template x",
		"gh pr view 1 -R acme/r --json title -t x",
		"gh pr view 1 -R acme/r --hostname evil.example",
		"gh pr view 1 -R acme/r --web",
		"gh pr view 1 -R acme/r -w",
		"gh run view --job=9 -R acme/r",
		`gh run list -R acme/r --workflow "my checks"`,
		"gh pr list -R acme/r --state 'open'",
		"gh pr merge 1 -R acme/r",
		"gh api repos/acme/r",
	} {
		if opencodeBashAllows(t, cmd) {
			t.Errorf("opencode would run %q", cmd)
		}
		if checkClaimedCommand(cmd) == nil {
			t.Errorf("the log check accepts %q", cmd)
		}
	}
	values := map[string]string{"--json": "title", "--state": "open", "--limit": "5", "--job": "9", "--branch": "feat/x", "--workflow": "ci.yml"}
	for sub, allowed := range ghReadOnly {
		_, line, ok := strings.Cut(string(supervisorAgentMD), "  - `gh "+sub)
		line, _, _ = strings.Cut(line, "\n")
		if !ok {
			t.Errorf("hud-supervisor.md doesn't teach gh %s", sub)
		}
		for flag, valid := range allowed.flags {
			if !regexp.MustCompile("`" + flag + "[ `]").MatchString(line) {
				t.Errorf("hud-supervisor.md doesn't teach %s on gh %s", flag, sub)
			}
			cmd := "gh " + sub + " -R acme/r " + flag
			if valid != nil {
				cmd += " " + values[flag]
			}
			if err := checkClaimedCommand(cmd); err != nil || !opencodeBashAllows(t, cmd) {
				t.Errorf("%q: log check %v, opencode allows %v", cmd, err, opencodeBashAllows(t, cmd))
			}
		}
		if n := len(regexp.MustCompile("`--").FindAllString(line, -1)); n != len(allowed.flags) {
			t.Errorf("hud-supervisor.md teaches %d flags on gh %s, the check takes %d", n, sub, len(allowed.flags))
		}
	}
}

// The hook's answers: allow for a command the log check accepts, deny with
// the same reason for one it refuses, and deny for a call it can't read.
func TestCheckCommand(t *testing.T) {
	for name, tc := range map[string]struct{ in, decision, reason string }{
		"allowed": {`{"tool_name":"Bash","tool_input":{"command":"gh pr view 1 -R acme/r"}}`, "allow", ""},
		"chained": {`{"tool_input":{"command":"gh pr view 1 -R acme/r; echo"}}`, "deny", "run plain commands"},
		// The shell runs the second line; split on spaces, it reads as a branch name.
		"two lines":   {`{"tool_input":{"command":"gh pr view -R acme/r\nenv"}}`, "deny", "line breaks"},
		"CR":          {`{"tool_input":{"command":"gh pr view -R acme/r\renv"}}`, "deny", "line breaks"},
		"end newline": {`{"tool_input":{"command":"gh pr view 1 -R acme/r\n"}}`, "allow", ""},
		"gh api":      {`{"tool_input":{"command":"gh api repos/acme/r"}}`, "deny", "only the read-only gh commands"},
		"no command":  {`{"tool_input":{}}`, "deny", "empty"},
		"junk":        {`nope`, "deny", "couldn't be read"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			if err := CheckCommand(strings.NewReader(tc.in), &out); err != nil {
				t.Fatal(err)
			}
			var got struct {
				Hook struct {
					Event    string `json:"hookEventName"`
					Decision string `json:"permissionDecision"`
					Reason   string `json:"permissionDecisionReason"`
				} `json:"hookSpecificOutput"`
			}
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.Hook.Event != "PreToolUse" || got.Hook.Decision != tc.decision || !strings.Contains(got.Hook.Reason, tc.reason) {
				t.Errorf("CheckCommand = %+v, want %s naming %q", got.Hook, tc.decision, tc.reason)
			}
		})
	}
}

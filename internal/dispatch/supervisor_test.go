package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/model"
)

// osvPR fails the required OSV check, which main fails too.
func osvPR(num int, base string) model.Item {
	it := trainPR(num)
	it.CI = model.CIFail
	it.FailingChecks = []string{"OSV"}
	it.ChecksRequired = true
	it.RequiredFails = []string{"OSV"}
	it.BaseFailing = []string{"OSV"}
	it.BaseOID = base
	return it
}

func dropDecision(t *testing.T, d *Dispatcher, name string, dec any) {
	t.Helper()
	dir := filepath.Join(d.opts.StateDir, inboxDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(dec)
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSupervisorLinkFix(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	d.graphql = func(context.Context, string, map[string]any) error { return nil }

	a, b := osvPR(1, "m1"), osvPR(2, "m1")
	fix := trainPR(9) // the fix: green, waiting on review
	fix.ReviewDecision = "REVIEW_REQUIRED"
	small := trainPR(3) // merge-ready, would go first without the link
	items := []model.Item{a, b, fix, small}
	case1 := "shared_failure|acme/r|OSV"

	// No decision: the case is listed and the PRs stop at "needs you".
	d.AutoMerge(context.Background(), items)
	cases := d.Cases()
	if len(cases) != 1 || cases[0].ID != case1 || cases[0].Decision != nil {
		t.Fatalf("cases = %+v", cases)
	}
	if data, err := os.ReadFile(filepath.Join(d.opts.StateDir, casesName)); err != nil || !strings.Contains(string(data), case1) {
		t.Errorf("cases.json = %s %v", data, err)
	}
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou {
		t.Fatalf("before: %+v", st)
	}

	// A decision for a PR gh-hud can't see is refused, with the reason.
	dropDecision(t, d, "bad.json", Decision{Case: case1, Kind: DecideLinkFix, FixPR: 77})
	// One it can't support at all is refused too.
	dropDecision(t, d, "merge.json", map[string]any{"case": case1, "kind": "merge"})
	msgs := d.AutoMerge(context.Background(), items)
	if len(msgs) < 2 || !strings.Contains(strings.Join(msgs, "\n"), "refused") {
		t.Errorf("msgs = %v", msgs)
	}
	if _, err := os.Stat(filepath.Join(d.opts.StateDir, inboxDir, "bad.refused")); err != nil {
		t.Error("no refusal file")
	}
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou {
		t.Errorf("refused decision applied: %+v", st)
	}

	// link_fix #9: the group waits for it, #9 goes first in the train.
	dropDecision(t, d, "ok.json", Decision{Case: case1, Kind: DecideLinkFix, FixPR: 9, By: "test"})
	d.AutoMerge(context.Background(), items)
	if st := d.Stage(a, nil); st.Kind != StageWait || st.Reason != "fix in #9" {
		t.Errorf("after link: %+v", st)
	}
	if got := refs(d.trainSnapshot().order["acme/r"]); !strings.HasPrefix(got, "acme/r#9 ") {
		t.Errorf("train = %s", got)
	}
	if c := d.Cases(); c[0].Decision == nil || c[0].Decision.FixPR != 9 {
		t.Errorf("case decision = %+v", c[0].Decision)
	}

	// A follower on the same state dir sees the decision.
	f, err := New(Options{Root: t.TempDir(), StateDir: d.opts.StateDir, Tasks: queueTasks(), AutoMerge: d.opts.AutoMerge})
	if err != nil {
		t.Fatal(err)
	}
	f.updateTrain(items)
	if st := f.Stage(a, nil); st.Reason != "fix in #9" {
		t.Errorf("follower stage = %+v", st)
	}
	f.Close()

	// The fix PR closes without merging: the decision lapses.
	d.AutoMerge(context.Background(), []model.Item{a, b, small})
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, "shared:") {
		t.Errorf("after the fix closed: %+v", st)
	}
	d.mu.Lock()
	n := len(d.decisions)
	d.mu.Unlock()
	if n != 0 {
		t.Errorf("lapsed decision kept: %d", n)
	}
}

func TestSupervisorEscalate(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	d.graphql = func(context.Context, string, map[string]any) error { return nil }
	a, b := osvPR(1, "m1"), osvPR(2, "m1")
	d.AutoMerge(context.Background(), []model.Item{a, b})

	dropDecision(t, d, "e.json", Decision{Case: "shared_failure|acme/r|OSV", Kind: DecideEscalate,
		Summary: "No open PR fixes the effect advisory", Options: []string{"bump effect", "ignore advisory"}})
	d.AutoMerge(context.Background(), []model.Item{a, b})
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || st.Reason != "supervisor: No open PR fixes the effect advisory" {
		t.Errorf("escalated: %+v", st)
	}
	// Main moves: the facts changed, so the escalation lapses.
	a2, b2 := osvPR(1, "m2"), osvPR(2, "m2")
	d.updateTrain([]model.Item{a2, b2})
	if st := d.Stage(a2, nil); !strings.HasPrefix(st.Reason, "shared:") {
		t.Errorf("after main moved: %+v", st)
	}
}

func TestSuperviseRecordsTheInboxSettlement(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	d.graphql = func(context.Context, string, map[string]any) error { return nil }
	a, b := osvPR(1, "m1"), osvPR(2, "m1")
	fix := trainPR(9) // the fix: green, waiting on review
	fix.ReviewDecision = "REVIEW_REQUIRED"
	items := []model.Item{a, b, fix}
	const case1 = "shared_failure|acme/r|OSV"

	// Nothing settled: no log at all.
	d.AutoMerge(context.Background(), items)
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Fatalf("entries = %+v, want none before any settlement (FR-007)", entries)
	}

	// Refused decisions settle nothing, so they record nothing.
	dropDecision(t, d, "bad.json", Decision{Case: case1, Kind: DecideLinkFix, FixPR: 77})
	dropDecision(t, d, "merge.json", map[string]any{"case": case1, "kind": "merge"})
	d.AutoMerge(context.Background(), items)
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Fatalf("entries = %+v, want none while every decision was refused (FR-007)", entries)
	}

	// The accepted decision is the settlement: one entry, settled by the
	// rule that vetted it, recording the decision as applied (FR-004,
	// FR-007).
	dropDecision(t, d, "ok.json", Decision{Case: case1, Kind: DecideLinkFix, FixPR: 9, By: "test"})
	msgs := d.AutoMerge(context.Background(), items)
	if !strings.Contains(strings.Join(msgs, "\n"), "supervisor: link_fix acme/r/OSV → fix in #9") {
		t.Errorf("msgs = %v", msgs)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the one settlement: %+v", len(entries), entries)
	}
	got := entries[0]
	if got.CaseID != case1 || got.Kind != CaseSharedFailure || got.Repo != "acme/r" || got.Check != "OSV" {
		t.Errorf("identity = %s %s %s/%s, want %s", got.Kind, got.CaseID, got.Repo, got.Check, case1)
	}
	if !slices.Equal(got.Facts.PRs, []int{1, 2}) || got.Facts.BaseOID != "m1" {
		t.Errorf("Facts = %+v, want the case as it stood (FR-002)", got.Facts)
	}
	if got.SettledBy != SettledByRule || got.Settlement != SettlementApplied {
		t.Errorf("settled %s/%s, want %s/%s: the rule applied it (FR-004, FR-007)",
			got.SettledBy, got.Settlement, SettledByRule, SettlementApplied)
	}
	if got.Applied == nil || got.Applied.Kind != DecideLinkFix || got.Applied.FixPR != 9 || got.Applied.By != "test" {
		t.Errorf("Applied = %+v, want the applied link_fix by \"test\" (FR-005)", got.Applied)
	}
	if got.Proposal != nil || got.Brief != "" || len(got.Opinions) != 0 || len(got.RunIDs) != 0 {
		t.Errorf("the inbox settlement framed no proposal, brief, opinions or runs: %+v", got)
	}
	if got.DecidedAt.IsZero() || got.Outcome != "" || got.ObservedAt != nil {
		t.Errorf("DecidedAt = %v, Outcome = %q, ObservedAt = %v, want the settlement stamped and nothing observed (FR-008)",
			got.DecidedAt, got.Outcome, got.ObservedAt)
	}

	// The settlement is in force: the PRs wait on the fix.
	if st := d.Stage(a, nil); st.Kind != StageWait || st.Reason != "fix in #9" {
		t.Errorf("stage = %+v", st)
	}
}

func TestSuperviseSettlementSurvivesALogItCannotWrite(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	d.graphql = func(context.Context, string, map[string]any) error { return nil }
	a, b := osvPR(1, "m1"), osvPR(2, "m1")
	fix := trainPR(9)
	fix.ReviewDecision = "REVIEW_REQUIRED"
	items := []model.Item{a, b, fix}

	// A directory where the log would land: every append fails.
	if err := os.Mkdir(decisionsLogPath(d.opts.StateDir), 0o755); err != nil {
		t.Fatal(err)
	}
	dropDecision(t, d, "ok.json", Decision{Case: "shared_failure|acme/r|OSV", Kind: DecideLinkFix, FixPR: 9, By: "test"})
	msgs := d.AutoMerge(context.Background(), items)
	// The log is a record, not a gate: the decision is in force, and the
	// failure is said out loud.
	if st := d.Stage(a, nil); st.Kind != StageWait || st.Reason != "fix in #9" {
		t.Errorf("stage = %+v", st)
	}
	if !strings.Contains(strings.Join(msgs, "\n"), "didn't reach the decision log") {
		t.Errorf("msgs = %v, want the append failure among them", msgs)
	}
}

// The case closes: pruneDecisions drops the live decision and cases.json
// stops listing the case, but the log keeps the settlement with the facts
// it was settled on (FR-001, spec US1 AC1).
func TestPruneKeepsTheSettledLogWhenTheCaseCloses(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	d.graphql = func(context.Context, string, map[string]any) error { return nil }
	fix := trainPR(9) // the fix: green, waiting on review
	fix.ReviewDecision = "REVIEW_REQUIRED"
	items := []model.Item{osvPR(1, "m1"), osvPR(2, "m1"), fix}
	const case1 = "shared_failure|acme/r|OSV"

	// The case opens, the fix is linked, and the settlement lands.
	d.AutoMerge(context.Background(), items)
	dropDecision(t, d, "ok.json", Decision{Case: case1, Kind: DecideLinkFix, FixPR: 9, By: "test"})
	d.AutoMerge(context.Background(), items)
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the one settlement: %+v", len(entries), entries)
	}
	if data, err := os.ReadFile(filepath.Join(d.opts.StateDir, casesName)); err != nil || !strings.Contains(string(data), case1) {
		t.Fatalf("cases.json = %s %v, want the case listed while it's open", data, err)
	}

	// The PRs stop sharing the failure: the case closes, pruneDecisions
	// drops the live decision and cases.json stops listing the case —
	// and the log keeps the record (FR-001).
	closed := []model.Item{trainPR(1), trainPR(2)}
	d.AutoMerge(context.Background(), closed)

	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("cases = %+v, want none left open", cs)
	}
	if data, err := os.ReadFile(filepath.Join(d.opts.StateDir, casesName)); err != nil || strings.Contains(string(data), case1) {
		t.Errorf("cases.json = %s %v, want the closed case gone from the live list", data, err)
	}
	d.mu.Lock()
	live := len(d.decisions)
	d.mu.Unlock()
	if live != 0 {
		t.Errorf("%d live decisions left, want the lapsed one pruned", live)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 || entries[0].CaseID != case1 || entries[0].Facts.BaseOID != "m1" ||
		entries[0].SettledBy != SettledByRule || entries[0].Settlement != SettlementApplied {
		t.Errorf("entries = %+v, want the settlement kept with its original facts (FR-001)", entries)
	}
}

func TestDecisionOnlyForSharedOnly(t *testing.T) {
	// A PR with a failure of its own still gets its ci agent.
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	a, b := osvPR(1, "m1"), osvPR(2, "m1")
	b.FailingChecks = append(b.FailingChecks, "Unit")
	b.RequiredFails = append(b.RequiredFails, "Unit")
	fix := trainPR(9)
	d.mu.Lock()
	d.decisions = []Decision{{Case: "shared_failure|acme/r|OSV", Kind: DecideLinkFix, FixPR: 9, Decided: time.Now()}}
	d.mu.Unlock()
	d.updateTrain([]model.Item{a, b, fix})
	if st := d.Stage(a, nil); st.Reason != "fix in #9" {
		t.Errorf("shared-only PR: %+v", st)
	}
	if st := d.Stage(b, nil); st.Kind != StageNext || st.Task != TaskCI {
		t.Errorf("PR with its own failure: %+v", st)
	}
}

// caseActionOf is a well-formed action of the kind for the open acme/r
// OSV case, on the case's PR 1 — T007's tests bend one of its fields at
// a time.
func caseActionOf(kind CaseActionKind) CaseAction {
	a := actionOf(kind)
	a.Repo = "acme/r"
	if len(a.PRNumbers) > 0 {
		a.PRNumbers = []int64{1}
	}
	return a
}

// supervisedCase opens the shared OSV case over PRs 1 and 2 in acme/r,
// extra items along for the ride, and hands back the dispatcher with
// the items its refresh saw.
func supervisedCase(t *testing.T, extra ...model.Item) (*Dispatcher, []model.Item) {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.AutoMerge = config.AutoMergeConfig{Enabled: true, Method: "squash", Orgs: []string{"acme"}}
	d.graphql = func(context.Context, string, map[string]any) error { return nil }
	items := append([]model.Item{osvPR(1, "m1"), osvPR(2, "m1")}, extra...)
	d.AutoMerge(context.Background(), items)
	if cs := d.Cases(); len(cs) != 1 || cs[0].ID != "shared_failure|acme/r|OSV" || cs[0].Decision != nil {
		t.Fatalf("cases = %+v, want the OSV case open and undecided", cs)
	}
	return d, items
}

// refuseDecision drops a decision in the inbox and asserts the
// supervisor refuses it for want — the reason among its messages and a
// .refused file kept — with the case still undecided.
func refuseDecision(t *testing.T, d *Dispatcher, items []model.Item, name string, dec any, want string) {
	t.Helper()
	dropDecision(t, d, name, dec)
	msgs := d.AutoMerge(context.Background(), items)
	if !strings.Contains(strings.Join(msgs, "\n"), want) {
		t.Fatalf("%s: refusal msgs = %v, want %q among them", name, msgs, want)
	}
	refused := filepath.Join(d.opts.StateDir, inboxDir, strings.TrimSuffix(name, ".json")+".refused")
	if _, err := os.Stat(refused); err != nil {
		t.Fatalf("%s: no .refused file: %v", name, err)
	}
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision != nil {
		t.Fatalf("%s: cases = %+v, want the case still undecided", name, cs)
	}
}

// T007 (data-model.md, Decision.actions): actions ride escalate
// decisions only. A link_fix carrying any is refused with its kind
// named; the same decision without them links its fix as before — and
// an escalate whose wire says "actions": [] reads as the old shape and
// is valid.
func TestCheckDecision_ActionsOnlyOnEscalate(t *testing.T) {
	d, items := supervisedCase(t, trainPR(9))
	case1 := "shared_failure|acme/r|OSV"

	// A link_fix with an action in tow is refused whole.
	refuseDecision(t, d, items, "acts.json", Decision{Case: case1, Kind: DecideLinkFix, FixPR: 9, By: "test",
		Actions: []CaseAction{caseActionOf(CaseActionReinspect)}},
		`decision kind "link_fix" can't carry actions`)

	// Without actions the same decision links the fix, as before.
	dropDecision(t, d, "plain.json", Decision{Case: case1, Kind: DecideLinkFix, FixPR: 9, By: "test"})
	d.AutoMerge(context.Background(), items)
	if st := d.Stage(items[0], nil); st.Kind != StageWait || st.Reason != "fix in #9" {
		t.Fatalf("without actions: %+v", st)
	}

	// An empty actions list is the old shape — applied, not refused.
	dropDecision(t, d, "empty.json", map[string]any{"case": case1, "kind": "escalate",
		"summary": "Can't settle it from here", "options": []string{"wait"}, "actions": []any{}})
	d.AutoMerge(context.Background(), items)
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Decision == nil || cs[0].Decision.Kind != DecideEscalate || len(cs[0].Decision.Actions) != 0 {
		t.Fatalf("escalate over []: decision = %+v", cs[0].Decision)
	}
}

// T007 (data-model.md, Decision.actions): nine actions is a decision's
// hard ceiling — the TUI has a keybind for each (FR-012) — and an
// over-long summary no longer shadows it: supervisor-answer-FR-002 clips
// the summary, so the same decision is refused for its ten actions, not
// its verbosity.
func TestCheckDecision_ActionCeiling(t *testing.T) {
	d, items := supervisedCase(t)
	case1 := "shared_failure|acme/r|OSV"

	tooMany := make([]CaseAction, 10)
	for i := range tooMany {
		tooMany[i] = caseActionOf(CaseActionReinspect)
	}

	// The summary no longer refuses (supervisor-answer-FR-002 clips it),
	// so the ceiling leads: refused for the ten actions, not the
	// verbosity.
	refuseDecision(t, d, items, "verbose.json", Decision{Case: case1, Kind: DecideEscalate,
		Summary: strings.Repeat("no plan survives ", 20), Options: []string{"wait"}, Actions: tooMany},
		"10 actions is over the 9 the TUI has keybinds for")

	// Ten actions is over the ceiling even when each is well-formed.
	refuseDecision(t, d, items, "ten.json", Decision{Case: case1, Kind: DecideEscalate,
		Summary: "Too many moves", Options: []string{"wait"}, Actions: tooMany},
		"10 actions is over the 9 the TUI has keybinds for")

	// Nine rides through and reaches the case intact.
	dropDecision(t, d, "nine.json", Decision{Case: case1, Kind: DecideEscalate,
		Summary: "Enough moves", Options: []string{"wait"}, Actions: tooMany[:9]})
	d.AutoMerge(context.Background(), items)
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Decision == nil {
		t.Fatalf("cases = %+v", cs)
	}
	got := cs[0].Decision.Actions
	if len(got) != 9 {
		t.Fatalf("decision carries %d actions, want the 9 it was given", len(got))
	}
	if got[0].Kind != CaseActionReinspect || got[0].Repo != "acme/r" || !slices.Equal(got[0].PRNumbers, []int64{1}) {
		t.Errorf("first action = %+v, want the reinspect it was dropped with", got[0])
	}
}

// T007 (data-model.md, Decision.actions): every action runs T006's
// Validate, so a decision is refused naming the one-based place of its
// first bad action — the single supervisor retry (FR-005) gets told
// which and why.
func TestCheckDecision_ActionValidation(t *testing.T) {
	d, items := supervisedCase(t)
	case1 := "shared_failure|acme/r|OSV"

	// A structural op is not an action (FR-008): the second action fails
	// the allowlist, and the refusal says which.
	bad := caseActionOf(CaseActionReinspect)
	bad.Kind = "merge"
	bad.Label = "Merge the fix"
	refuseDecision(t, d, items, "structural.json", Decision{Case: case1, Kind: DecideEscalate,
		Summary: "Two moves", Options: []string{"re-run", "merge by hand"},
		Actions: []CaseAction{caseActionOf(CaseActionReinspect), bad}},
		`action 2: action kind "merge"`)

	// A well-formed pair applies whole.
	dropDecision(t, d, "ok.json", Decision{Case: case1, Kind: DecideEscalate,
		Summary: "Two moves", Options: []string{"re-run"},
		Actions: []CaseAction{caseActionOf(CaseActionReinspect), caseActionOf(CaseActionPostComment)}})
	d.AutoMerge(context.Background(), items)
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Decision == nil || len(cs[0].Decision.Actions) != 2 ||
		cs[0].Decision.Actions[1].Kind != CaseActionPostComment {
		t.Fatalf("decision = %+v, want both its actions", cs[0].Decision)
	}
}

// T007 (supervisor_action.go's contract; FR-002/FR-016): actions answer
// the case they ride. Against the case's live facts, Validate keeps
// them to its PRs; the repo half — the case's own is the only one — is
// checkDecision's, since CaseFacts carries PRs, not repos.
func TestCheckDecision_ActionCaseScope(t *testing.T) {
	d, items := supervisedCase(t)
	case1 := "shared_failure|acme/r|OSV"

	outsider := caseActionOf(CaseActionReinspect)
	outsider.PRNumbers = []int64{999}
	refuseDecision(t, d, items, "pr.json", Decision{Case: case1, Kind: DecideEscalate, Summary: "Try 999",
		Options: []string{"wait"},
		Actions: []CaseAction{outsider}},
		"action 1: pr 999 isn't one of the case's PRs")

	foreign := caseActionOf(CaseActionReinspect) // PR 1, but another repo's
	foreign.Repo = "octo/other"
	refuseDecision(t, d, items, "repo.json", Decision{Case: case1, Kind: DecideEscalate, Summary: "Wrong repo",
		Options: []string{"wait"},
		Actions: []CaseAction{foreign}},
		`action 1: repo "octo/other" isn't the case's repo`)

	// In scope on both halves, the same action applies.
	dropDecision(t, d, "scoped.json", Decision{Case: case1, Kind: DecideEscalate, Summary: "Re-read PR 1",
		Options: []string{"wait"},
		Actions: []CaseAction{caseActionOf(CaseActionReinspect)}})
	d.AutoMerge(context.Background(), items)
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil || len(cs[0].Decision.Actions) != 1 {
		t.Fatalf("cases = %+v, want the case still undecided", cs)
	}
}

// supervisor-answer-FR-002 (task 2.1): the summary bound clips instead
// of refusing, and the clip is a contract, not a display budget. The
// bound is 300 characters — runes, so multi-byte text measures the same
// as ASCII — and the marker sits inside it: a clipped summary keeps 289
// runes of text, ends with the marker and is exactly 300 runes, never a
// rune split. What fits passes whole, flag down — including summaries
// whose byte count runs past 300 while their rune count doesn't, which
// the byte check checkDecision used to refuse.
func TestClipSummary_BoundsSummariesAtThreeHundredRunes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		in          string
		want        string
		wantClipped bool
	}{
		{"empty passes whole", "", "", false},
		{"301 ascii runes clip to exactly 300",
			strings.Repeat("a", 301),
			strings.Repeat("a", 289) + clippedMarker, true},
		{"300 ascii runes pass whole",
			strings.Repeat("b", 300), strings.Repeat("b", 300), false},
		{"300 two-byte runes pass whole despite 600 bytes",
			strings.Repeat("é", 300), strings.Repeat("é", 300), false},
		{"299 ascii runes and one 4-byte emoji pass whole",
			strings.Repeat("c", 299) + "🎉", strings.Repeat("c", 299) + "🎉", false},
		{"a two-byte rune at the cut stays whole",
			strings.Repeat("d", 288) + strings.Repeat("é", 13),
			strings.Repeat("d", 288) + "é" + clippedMarker, true},
		{"a 4-byte emoji at the cut stays whole",
			strings.Repeat("e", 286) + strings.Repeat("🎉", 15),
			strings.Repeat("e", 286) + strings.Repeat("🎉", 3) + clippedMarker, true},
		{"all two-byte runes clip by rune count",
			strings.Repeat("é", 301),
			strings.Repeat("é", 289) + clippedMarker, true},
		{"a 400-rune summary keeps its head and marks its tail",
			strings.Repeat("OSV check fails on main. ", 16),
			strings.Repeat("OSV check fails on main. ", 11) + "OSV check fail" + clippedMarker, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, clipped := clipSummary(tc.in)
			if got != tc.want {
				t.Errorf("clipSummary = %q, want %q", got, tc.want)
			}
			if clipped != tc.wantClipped {
				t.Errorf("clipped = %v, want %v", clipped, tc.wantClipped)
			}
			if !tc.wantClipped {
				return
			}
			// The clip's own contract, pinned whatever the row: the
			// bound holds with the marker inside it, and the cut left
			// whole runes behind.
			if n := utf8.RuneCountInString(got); n != maxSummaryRunes {
				t.Errorf("clipped summary is %d runes, want exactly %d", n, maxSummaryRunes)
			}
			if !utf8.ValidString(got) {
				t.Errorf("clipped summary = %q, want whole runes, not a split one", got)
			}
		})
	}
}

// supervisor-answer-FR-002 (task 2.2): the bound clips at checkDecision,
// where the old byte count refused, and the clip lands where the caller
// keeps it — the decision supervise stores and the train replays carries
// exactly 300 runes ending in the marker. The trim comes first: the
// checker TrimSpaces the summary before the bound, so whitespace wrapped
// around an over-long body never survives into the stored text. The
// marker is the clip's whole provenance; Decision has no Note field. The
// other bounds still refuse: a decision over both bounds is refused for
// its options, with the same text as before.
func TestCheckDecision_OverLongSummaryClips(t *testing.T) {
	case1 := "shared_failure|acme/r|OSV"
	for _, tc := range []struct {
		name    string
		summary string
		want    string
	}{
		{"301 ascii runes clip to exactly 300 with the marker",
			strings.Repeat("n", 301),
			strings.Repeat("n", 289) + clippedMarker},
		{"301 two-byte runes clip by rune count, not bytes",
			strings.Repeat("é", 301),
			strings.Repeat("é", 289) + clippedMarker},
		{"300 two-byte runes pass whole where the byte count refused",
			strings.Repeat("é", 300),
			strings.Repeat("é", 300)},
		{"whitespace around an over-long body trims before the clip",
			" \n\t" + strings.Repeat("n", 301) + " \n\t",
			strings.Repeat("n", 289) + clippedMarker},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, items := supervisedCase(t)
			dropDecision(t, d, "long.json", Decision{Case: case1, Kind: DecideEscalate, By: "test",
				Summary: tc.summary, Options: []string{"decide"}})
			d.AutoMerge(context.Background(), items)
			cs := d.Cases()
			if len(cs) != 1 || cs[0].Decision == nil || cs[0].Decision.Kind != DecideEscalate {
				t.Fatalf("cases = %+v, want the over-long escalate accepted", cs)
			}
			if got := cs[0].Decision.Summary; got != tc.want {
				t.Errorf("stored summary = %q, want %q", got, tc.want)
			}
			if n := utf8.RuneCountInString(cs[0].Decision.Summary); n != maxSummaryRunes {
				t.Errorf("stored summary is %d runes, want exactly %d", n, maxSummaryRunes)
			}
			if !slices.Equal(cs[0].Decision.Options, []string{"decide"}) {
				t.Errorf("options = %v, want them untouched by the clip", cs[0].Decision.Options)
			}
		})
	}

	// The options bound still refuses even though the summary beside it
	// now clips: the refusal names the options, with the text it has
	// always carried.
	d, items := supervisedCase(t)
	refuseDecision(t, d, items, "many.json", Decision{Case: case1, Kind: DecideEscalate, By: "test",
		Summary: strings.Repeat("n", 301),
		Options: []string{"wait it out", "retest", "bump the dep", "re-run", "close", "ignore"}},
		"escalate: summary over 300 characters or more than 5 options")
}

// supervisor-answer-FR-002, scenario "Other bounds still refuse" (task
// 2.4): the clip loosened the summary bound alone, and the refusals
// ahead of it never moved. A decision whose case doesn't parse, or
// parses to a kind that isn't shared_failure, is "no such case"; one
// for a well-formed case the train doesn't hold open is "is closed";
// and a link_fix without fix_pr keeps its own refusal. Each carries a
// fix_pr the train can't see, so the pinned bound is the one that
// fires: delete it and the next refusal answers with different text.
func TestCheckDecision_CaseAndFixPRBoundsStillRefuse(t *testing.T) {
	case1 := "shared_failure|acme/r|OSV"
	for _, tc := range []struct {
		name string
		dec  Decision
		want string
	}{
		{"malformed case id", Decision{Case: "bogus", Kind: DecideLinkFix, FixPR: 77, By: "test"},
			`no such case "bogus"`},
		{"case kind isn't shared_failure", Decision{Case: "release_due|acme/r|v1.2.0", Kind: DecideLinkFix, FixPR: 77, By: "test"},
			`no such case "release_due|acme/r|v1.2.0"`},
		{"case isn't open", Decision{Case: "shared_failure|acme/r|Nope", Kind: DecideLinkFix, FixPR: 77, By: "test"},
			`case "shared_failure|acme/r|Nope" is closed`},
		{"link_fix without fix_pr", Decision{Case: case1, Kind: DecideLinkFix, By: "test"},
			"link_fix needs fix_pr"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, items := supervisedCase(t)
			refuseDecision(t, d, items, "refuse.json", tc.dec, tc.want)
		})
	}
}

// caseActionEqual says whether two actions carry the same fields, one
// by one: T011's storage tests round-trip CaseActions through JSON and
// across dispatchers, and a CaseAction holds a slice, so == can't say.
func caseActionEqual(a, b CaseAction) bool {
	return a.Kind == b.Kind && a.Label == b.Label && a.Repo == b.Repo &&
		slices.Equal(a.PRNumbers, b.PRNumbers) && a.RunID == b.RunID &&
		a.JobName == b.JobName && a.Comment == b.Comment && a.Branch == b.Branch &&
		a.Check == b.Check
}

// caseActionsEqual says whether two action lists match all the way
// down, place for place.
func caseActionsEqual(a, b []CaseAction) bool {
	return slices.EqualFunc(a, b, caseActionEqual)
}

// T011 (data-model.md, Storage): Decision marshals actions with
// omitempty, so a decision without them writes its old shape — no
// actions key at all — whether it carries the nil the old fields leave
// or the empty list an accepted "actions": [] answer leaves behind
// (FR-003: empty or absent is the old shape, and it stays that way
// once saved). A decision with them writes the list under "actions",
// its contents answering the CaseAction tags supervisor_action.go
// gives them.
func TestDecisionMarshal_OmitEmptyActions(t *testing.T) {
	two := []CaseAction{actionOf(CaseActionReinspect), actionOf(CaseActionRerunWorkflow)}
	for _, tc := range []struct {
		name    string
		actions []CaseAction
	}{
		{"nil actions", nil},
		{"empty actions", []CaseAction{}},
		{"two actions", two},
	} {
		dec := Decision{Case: "shared_failure|acme/r|OSV", Kind: DecideEscalate,
			Summary: "Two moves to try", Options: []string{"re-read", "re-run ci"},
			Actions: tc.actions, By: "hud-supervisor",
			Decided: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}
		data, err := json.Marshal(dec)
		if err != nil {
			t.Fatalf("%s: marshal: %v", tc.name, err)
		}
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(data, &keys); err != nil {
			t.Fatalf("%s: decoding %s: %v", tc.name, data, err)
		}
		raw, has := keys["actions"]
		if has != (len(tc.actions) > 0) {
			t.Errorf("%s: json = %s, want actions key %v", tc.name, data, len(tc.actions) > 0)
			continue
		}
		if !has {
			continue
		}
		var got []CaseAction
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s: decoding actions: %v", tc.name, err)
		}
		if !caseActionsEqual(got, tc.actions) {
			t.Errorf("%s: actions = %+v, want %+v", tc.name, got, tc.actions)
		}
	}
}

// T011 (data-model.md, Storage): every decisions.json written before
// actions existed still loads — no migration. The field's absence
// leaves a decision's Actions empty, and the spellings a hand-edited
// file might carry — null, or an empty list — read the same (FR-003's
// old shape). The legacy entry's own fields come through untouched.
func TestDecisionUnmarshal_ActionsAbsentIsOldShape(t *testing.T) {
	legacy := `[{"case":"shared_failure|acme/r|OSV","kind":"link_fix","fix_pr":9,` +
		`"by":"hud-supervisor","facts":{"prs":[1,2],"on_base":true,"base_oid":"m1"},` +
		`"decided":"2026-12-12T10:00:00Z"}]`
	for _, tc := range []struct{ name, file string }{
		{"field absent", legacy},
		{"field null", strings.Replace(legacy, `"fix_pr":9`, `"fix_pr":9,"actions":null`, 1)},
		{"field empty", strings.Replace(legacy, `"fix_pr":9`, `"fix_pr":9,"actions":[]`, 1)},
	} {
		var decs []Decision
		if err := json.Unmarshal([]byte(tc.file), &decs); err != nil {
			t.Fatalf("%s: unmarshal: %v", tc.name, err)
		}
		if len(decs) != 1 {
			t.Fatalf("%s: %d decisions, want the one entry", tc.name, len(decs))
		}
		dec := decs[0]
		if dec.Case != "shared_failure|acme/r|OSV" || dec.Kind != DecideLinkFix ||
			dec.FixPR != 9 || dec.By != "hud-supervisor" {
			t.Errorf("%s: decision = %+v, want the legacy link_fix as written", tc.name, dec)
		}
		if len(dec.Actions) != 0 {
			t.Errorf("%s: actions = %+v, want none: the old shape needs no migration", tc.name, dec.Actions)
		}
	}
}

// T011 (data-model.md, Storage): decisions.json round-trips a
// decision's actions. The owner that accepts them writes the list
// under "actions" beside the fields the old shape kept; the next
// gh-hud to open the state dir — a follower, a restart — loads the
// file, and the decision lands on its case with its actions intact.
func TestDecisionStorage_RoundTripsActions(t *testing.T) {
	d, items := supervisedCase(t)
	moves := []CaseAction{caseActionOf(CaseActionReinspect), caseActionOf(CaseActionRerunWorkflow)}
	dropDecision(t, d, "moves.json", Decision{Case: "shared_failure|acme/r|OSV", Kind: DecideEscalate,
		Summary: "Two moves to try", Options: []string{"re-read", "re-run"}, Actions: moves})
	d.AutoMerge(context.Background(), items)

	// On disk: the file holds the actions with the decision.
	data, err := os.ReadFile(filepath.Join(d.opts.StateDir, decisionsName))
	if err != nil {
		t.Fatalf("read decisions.json: %v", err)
	}
	if !strings.Contains(string(data), `"actions"`) {
		t.Fatalf("decisions.json = %s, want an actions key", data)
	}
	var saved []Decision
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("decoding decisions.json: %v", err)
	}
	if len(saved) != 1 || saved[0].Kind != DecideEscalate || saved[0].Summary != "Two moves to try" {
		t.Fatalf("saved = %+v, want the one escalate", saved)
	}
	if !caseActionsEqual(saved[0].Actions, moves) {
		t.Errorf("saved actions = %+v, want the two it was dropped with", saved[0].Actions)
	}

	// The next gh-hud on the state dir loads the file and the decision
	// is live, its actions with it.
	f, err := New(Options{Root: t.TempDir(), StateDir: d.opts.StateDir, Tasks: queueTasks(), AutoMerge: d.opts.AutoMerge})
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	f.updateTrain(items)
	if st := f.Stage(items[0], nil); st.Kind != StageNeedsYou || st.Reason != "supervisor: Two moves to try" {
		t.Errorf("follower stage = %+v, want the escalation live", st)
	}
	cs := f.Cases()
	if len(cs) != 1 || cs[0].Decision == nil {
		t.Fatalf("follower cases = %+v, want the decided case", cs)
	}
	if !caseActionsEqual(cs[0].Decision.Actions, moves) {
		t.Errorf("follower actions = %+v, want the two the file held", cs[0].Decision.Actions)
	}
}

// T011 (data-model.md, Storage; FR-003): a decision without actions
// writes decisions.json in the old shape — no actions key anywhere in
// the file — both when it arrives with the field unset and when it
// arrives as an empty list, the stroke T007 shows intake accepts as
// the old shape. omitempty keeps every earlier deployment's file free
// of the key, which is what "no migration" means on disk.
func TestDecisionStorage_ActionlessKeepsOldShape(t *testing.T) {
	d, items := supervisedCase(t)
	file := filepath.Join(d.opts.StateDir, decisionsName)
	case1 := "shared_failure|acme/r|OSV"

	// The field unset: a plain escalation.
	dropDecision(t, d, "plain.json", Decision{Case: case1, Kind: DecideEscalate,
		Summary: "Nothing to run here", Options: []string{"wait"}})
	d.AutoMerge(context.Background(), items)
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("read decisions.json: %v", err)
	}
	if strings.Contains(string(data), `"actions"`) {
		t.Errorf("decisions.json = %s, want no actions key on the old shape", data)
	}

	// The empty list: accepted at intake, normalized away at storage.
	dropDecision(t, d, "empty.json", map[string]any{"case": case1, "kind": "escalate",
		"summary": "Nothing to run here", "options": []string{"wait"}, "actions": []any{}})
	d.AutoMerge(context.Background(), items)
	if data, err = os.ReadFile(file); err != nil {
		t.Fatalf("re-read decisions.json: %v", err)
	}
	if strings.Contains(string(data), `"actions"`) {
		t.Errorf("decisions.json = %s, want the empty list normalized away", data)
	}
	var saved []Decision
	if err := json.Unmarshal(data, &saved); err != nil {
		t.Fatalf("decoding decisions.json: %v", err)
	}
	if len(saved) != 1 || saved[0].Kind != DecideEscalate ||
		saved[0].Summary != "Nothing to run here" || len(saved[0].Actions) != 0 {
		t.Fatalf("saved = %+v, want the escalation with its actions empty", saved)
	}
}

// T036 (data-model.md, Decision.actions and Decision.options; FR-003,
// FR-004): a decision with no actions is the old shape, and every way
// the wire can spell it — the key absent, null, an empty list — reads
// the same. The escalate a pre-feature supervisor wrote is accepted,
// its free-text options arrive verbatim (FR-004 keeps the readable
// half; it stands on its own when there are no actions), its actions
// list is empty, and stageReason says what it always said. An empty
// list on a link_fix is the old shape too: the kind guard refuses a
// non-escalate carrying actions, not one wearing the empty list a
// hand-edited old file may.
func TestCheckDecision_ActionsAbsentKeepsOldShape(t *testing.T) {
	case1 := "shared_failure|acme/r|OSV"
	for _, tc := range []struct {
		name     string
		decision map[string]any
	}{
		{
			name: "key absent",
			decision: map[string]any{
				"case": case1, "kind": "escalate", "by": "hud-supervisor",
				"summary": "No open PR fixes the effect advisory",
				"options": []string{"bump effect", "ignore advisory"},
			},
		},
		{
			name: "key null",
			decision: map[string]any{
				"case": case1, "kind": "escalate", "by": "hud-supervisor",
				"summary": "No open PR fixes the effect advisory",
				"options": []string{"bump effect", "ignore advisory"},
				"actions": nil,
			},
		},
		{
			name: "empty list",
			decision: map[string]any{
				"case": case1, "kind": "escalate", "by": "hud-supervisor",
				"summary": "No open PR fixes the effect advisory",
				"options": []string{"bump effect", "ignore advisory"},
				"actions": []any{},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, items := supervisedCase(t)
			dropDecision(t, d, "old.json", tc.decision)
			d.AutoMerge(context.Background(), items)
			cs := d.Cases()
			if len(cs) != 1 || cs[0].Decision == nil {
				t.Fatalf("cases = %+v, want the old-shape escalate accepted", cs)
			}
			dec := cs[0].Decision
			if !slices.Equal(dec.Options, []string{"bump effect", "ignore advisory"}) {
				t.Errorf("options = %v, want the free-text pair verbatim", dec.Options)
			}
			if len(dec.Actions) != 0 {
				t.Errorf("actions = %+v, want none on the old shape", dec.Actions)
			}
			// Rendered without error (FR-003): the stage carries the
			// summary the way it always did.
			if st := d.Stage(items[0], nil); st.Kind != StageNeedsYou ||
				st.Reason != "supervisor: No open PR fixes the effect advisory" {
				t.Errorf("stage = %+v, want the summary rendered the old way", st)
			}
		})
	}

	// The empty list on the other pre-existing kind is the old shape
	// as well: data-model.md's invariant is that actions are absent or
	// empty on non-escalate decisions — carrying one is what a
	// link_fix is refused for.
	d, items := supervisedCase(t, trainPR(9))
	dropDecision(t, d, "empty-on-link.json", map[string]any{
		"case": case1, "kind": "link_fix", "fix_pr": 9, "by": "hud-supervisor",
		"actions": []any{},
	})
	d.AutoMerge(context.Background(), items)
	if st := d.Stage(items[0], nil); st.Kind != StageWait || st.Reason != "fix in #9" {
		t.Fatalf("stage = %+v, want the fix linked as before", st)
	}
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil || len(cs[0].Decision.Actions) != 0 {
		t.Fatalf("cases = %+v, want the link_fix accepted with nothing to tap", cs)
	}
}

// T036 (data-model.md, Decision validation: the existing checkDecision
// limits still apply): the old refusals didn't move with the new
// field. An escalate wearing the old shape — no actions anywhere — is
// still turned away when it breaks the bounds checkDecision always
// set: more than the five options allowed, or a summary with nothing
// in it. FR-003 keeps the old shape valid only insofar as the old
// checks pass, and they pass the same as before.
func TestCheckDecision_ActionsAbsentStillMeetsOldLimits(t *testing.T) {
	case1 := "shared_failure|acme/r|OSV"
	for _, tc := range []struct {
		name string
		dec  Decision
		want string
	}{
		{
			name: "six options",
			dec: Decision{Case: case1, Kind: DecideEscalate, Summary: "Full house",
				Options: []string{"wait it out", "retest", "bump the dep", "re-run", "close", "ignore"}},
			want: "escalate: summary over 300 characters or more than 5 options",
		},
		{
			name: "blank summary",
			dec:  Decision{Case: case1, Kind: DecideEscalate, Summary: "   ", Options: []string{"wait"}},
			want: "escalate needs a summary",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, items := supervisedCase(t)
			refuseDecision(t, d, items, "old.json", tc.dec, tc.want)
		})
	}
}

// T036 (data-model.md, Decision validation: CaseFacts.equal still
// governs lapse): the old lifecycle holds underneath the new field.
// The old-shape escalate applies while its case's facts stand, and
// when main moves past the commit it was decided on it lapses as an
// escalate always did — the stage hands the PR back to the bare
// shared reason and the case reads undecided again, while the
// decision stays in decisions.json waiting on changed facts
// (pruneDecisions drops only what checkDecision refuses, as before) —
// still the old shape: options only, nothing to tap.
func TestSupervisorEscalate_ActionsAbsentStillLapsesOnFacts(t *testing.T) {
	d, items := supervisedCase(t)
	case1 := "shared_failure|acme/r|OSV"
	dropDecision(t, d, "old.json", map[string]any{
		"case": case1, "kind": "escalate", "by": "hud-supervisor",
		"summary": "No open PR fixes the effect advisory",
		"options": []string{"bump effect", "ignore advisory"},
	})
	d.AutoMerge(context.Background(), items)
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision == nil || len(cs[0].Decision.Actions) != 0 {
		t.Fatalf("cases = %+v, want the old-shape escalate live with nothing to tap", cs)
	}
	if st := d.Stage(items[0], nil); st.Kind != StageNeedsYou ||
		st.Reason != "supervisor: No open PR fixes the effect advisory" {
		t.Fatalf("before: %+v, want the summary rendered the old way", st)
	}

	// Main moves: the facts changed, so the escalation lapses as before.
	moved := []model.Item{osvPR(1, "m2"), osvPR(2, "m2")}
	d.AutoMerge(context.Background(), moved)
	if st := d.Stage(moved[0], nil); st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, "shared:") {
		t.Errorf("after main moved: %+v, want the bare shared reason back", st)
	}
	if cs := d.Cases(); len(cs) != 1 || cs[0].Decision != nil {
		t.Errorf("case = %+v, want it undecided again after the lapse", cs)
	}
	// The lapsed decision waits on changed facts, as pruneDecisions
	// always left it — and the waiting shape is the old one.
	d.mu.Lock()
	var kept []Decision
	kept = append(kept, d.decisions...)
	d.mu.Unlock()
	if len(kept) != 1 || kept[0].Kind != DecideEscalate || len(kept[0].Actions) != 0 ||
		!slices.Equal(kept[0].Options, []string{"bump effect", "ignore advisory"}) {
		t.Errorf("decisions = %+v, want the lapsed escalate waiting on changed facts, still the old shape", kept)
	}
}

// fakeCaseGitHub is the canned caseGitHub the execution tests inject on
// Dispatcher.caseGitHub (T010, #322; research.md's Decision 6): every
// call is recorded with the arguments the tap passed, and each method
// answers the error the test loaded into it — so a whole tap flow runs
// without a live GitHub (quickstart's scenario 3), and FR-017's mapped
// failures arrive with gh's own spelling ("HTTP 404: …") for the error
// classes to sort. The rerun_check half answers a scan-shaped default —
// every PR's head resolves to its own pr/N branch, every branch's page
// answers the one failed run 1, every job asked about has failed — so
// a rerun_check tap through this fake lands ok, its decision recorded
// at each seam (case_rerun_test.go's fake owns the scan's own
// scripting). Not fakeGH (learnings_test.go), which stands a fake
// gh binary on PATH: this one stands in where the dispatcher takes a
// caseGitHub (supervisor_execute.go). The mutex guards the recordings —
// first tap wins is per case and action (FR-019), so two different
// actions, or two cases, may be tapped at once. rerunBlock, when set,
// is held inside RerunWorkflow past its recording — a test's lever for
// FR-019: hold the first tap inside its side effect, and the second
// tap on the same pair must bounce.
type fakeCaseGitHub struct {
	mu sync.Mutex
	// rerunErr, checkErr and commentErr are the errors their methods
	// answer; nil lets the call land. checkErr is the rerun_check
	// scan's error: every primitive the scan walks answers it.
	rerunErr   error
	checkErr   error
	commentErr error
	// rerunBlock, when set, runs inside RerunWorkflow, outside the
	// mutex, after the call is recorded.
	rerunBlock func()
	// The calls as they came in, order kept.
	rerunWorkflows     []rerunWorkflowCall
	prHeadBranches     []prHeadBranchCall
	failedRunsByBranch []failedRunsByBranchCall
	rerunFailedJobs    []rerunFailedJobsCall
	postComments       []postCommentCall
}

// rerunWorkflowCall is one RerunWorkflow call as the dispatcher made it.
type rerunWorkflowCall struct {
	Repo  string
	RunID int64
}

// prHeadBranchCall is one PRHeadBranch call as the dispatcher made it:
// the scan's PR scope walking in, one call per PR, in the scope's own
// order — the thing #322's review scoped (repo-wide scans re-ran other
// PRs' jobs).
type prHeadBranchCall struct {
	Repo string
	PR   int64
}

// failedRunsByBranchCall is one FailedRunsByBranch call as the
// dispatcher made it: the branch whose page was read — "" only in the
// no-PR fallback — and the page bound the scan asked for.
type failedRunsByBranchCall struct {
	Repo   string
	Branch string
	Limit  int
}

// rerunFailedJobsCall is one RerunFailedJobs call as the dispatcher
// made it: a run the scan matched and decided to re-run.
type rerunFailedJobsCall struct {
	Repo  string
	RunID int64
}

// postCommentCall is one PostComment call as the dispatcher made it.
type postCommentCall struct {
	Repo    string
	PR      int64
	Comment string
}

// RerunWorkflow records the call and answers rerunErr — calling
// rerunBlock after the recording, on no lock, when the test set one.
func (f *fakeCaseGitHub) RerunWorkflow(ctx context.Context, repo string, runID int64) error {
	f.mu.Lock()
	f.rerunWorkflows = append(f.rerunWorkflows, rerunWorkflowCall{Repo: repo, RunID: runID})
	block, err := f.rerunBlock, f.rerunErr
	f.mu.Unlock()
	if block != nil {
		block()
	}
	return err
}

// PRHeadBranch records the call and answers checkErr, or the pr's
// scripted head branch — a deterministic pr/N, distinct per PR so the
// recordings tell a scope's branches apart.
func (f *fakeCaseGitHub) PRHeadBranch(ctx context.Context, repo string, pr int64) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prHeadBranches = append(f.prHeadBranches, prHeadBranchCall{Repo: repo, PR: pr})
	if f.checkErr != nil {
		return "", f.checkErr
	}
	return fmt.Sprintf("pr/%d", pr), nil
}

// FailedRunsByBranch records the call and answers checkErr, or one
// failed run — run 1 — whatever branch was asked: the branches asked
// are the decision under test; no dispatch test has needed the page's
// contents scripted (case_rerun_test.go's fake owns that).
func (f *fakeCaseGitHub) FailedRunsByBranch(ctx context.Context, repo, branch string, limit int) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failedRunsByBranch = append(f.failedRunsByBranch, failedRunsByBranchCall{Repo: repo, Branch: branch, Limit: limit})
	if f.checkErr != nil {
		return nil, f.checkErr
	}
	return []int64{1}, nil
}

// RunHasFailedJob answers checkErr, or true: every run the scan asks
// about holds its job in failure, so a scan through this fake always
// finds its matches.
func (f *fakeCaseGitHub) RunHasFailedJob(ctx context.Context, repo string, runID int64, job string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.checkErr != nil {
		return false, f.checkErr
	}
	return true, nil
}

// RerunFailedJobs records the call and answers checkErr.
func (f *fakeCaseGitHub) RerunFailedJobs(ctx context.Context, repo string, runID int64) error {
	f.mu.Lock()
	f.rerunFailedJobs = append(f.rerunFailedJobs, rerunFailedJobsCall{Repo: repo, RunID: runID})
	f.mu.Unlock()
	return f.checkErr
}

// PostComment records the call and answers commentErr.
func (f *fakeCaseGitHub) PostComment(ctx context.Context, repo string, pr int64, comment string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.postComments = append(f.postComments, postCommentCall{Repo: repo, PR: pr, Comment: comment})
	return f.commentErr
}

// The fake stands where execImmediate puts it: pinned to caseGitHub at
// compile time, so the interface and the fake can't drift apart.
var _ caseGitHub = (*fakeCaseGitHub)(nil)

// T010 (research.md's Decision 10): the fake's own contract — what
// T014's tap flow builds on. Every call records the arguments the
// dispatcher passed, each method answers the error the test loaded
// (gh's spelling, so classifyGHError can sort it, FR-017), and a call a
// loaded error refused still records, because the tap happened. It runs
// through a caseGitHub — the type execImmediate holds — and the
// rerun_check scan runs through rerunCheck (case_rerun.go), the
// function execImmediate hands the interface to, so the fake is
// exercised exactly as the dispatcher takes it: scope in, branches
// resolved one read per PR, every branch's page read, every match
// re-run.
func TestFakeCaseGitHub_RecordsCallsAndAnswersErrors(t *testing.T) {
	fake := &fakeCaseGitHub{}
	var gh caseGitHub = fake
	ctx := context.Background()

	// Nothing loaded: every call lands and is recorded with what it was
	// handed — the scan's PR scope included (#322's review).
	if err := gh.RerunWorkflow(ctx, "acme/r", 123456789); err != nil {
		t.Fatalf("RerunWorkflow = %v, want nil with no error loaded", err)
	}
	if err := rerunCheck(ctx, gh, "acme/r", "ci linux", []int64{1, 2}); err != nil {
		t.Fatalf("rerunCheck = %v, want nil with no error loaded", err)
	}
	if err := gh.PostComment(ctx, "acme/r", 1, "/ok-to-test"); err != nil {
		t.Fatalf("PostComment = %v, want nil with no error loaded", err)
	}
	wantRerun := rerunWorkflowCall{Repo: "acme/r", RunID: 123456789}
	wantComment := postCommentCall{Repo: "acme/r", PR: 1, Comment: "/ok-to-test"}
	if got := fake.rerunWorkflows; len(got) != 1 || got[0] != wantRerun {
		t.Errorf("rerunWorkflows = %+v, want %+v", got, wantRerun)
	}
	wantHeads := []prHeadBranchCall{{Repo: "acme/r", PR: 1}, {Repo: "acme/r", PR: 2}}
	if got := fake.prHeadBranches; !slices.Equal(got, wantHeads) {
		t.Errorf("prHeadBranches = %+v, want %+v: the scope's PRs in the scope's order", got, wantHeads)
	}
	wantPages := []failedRunsByBranchCall{
		{Repo: "acme/r", Branch: "pr/1", Limit: rerunCheckScan},
		{Repo: "acme/r", Branch: "pr/2", Limit: rerunCheckScan},
	}
	if got := fake.failedRunsByBranch; !slices.Equal(got, wantPages) {
		t.Errorf("failedRunsByBranch = %+v, want %+v: each resolved branch's own page", got, wantPages)
	}
	wantReRuns := []rerunFailedJobsCall{{Repo: "acme/r", RunID: 1}, {Repo: "acme/r", RunID: 1}}
	if got := fake.rerunFailedJobs; !slices.Equal(got, wantReRuns) {
		t.Errorf("rerunFailedJobs = %+v, want %+v: every branch's match re-run", got, wantReRuns)
	}
	if got := fake.postComments; len(got) != 1 || got[0] != wantComment {
		t.Errorf("postComments = %+v, want %+v", got, wantComment)
	}

	// The loaded errors are the answers, and a refused call records
	// anyway — the refused scan its fallback page: an empty scope
	// reached for the repo's runs before the error answered.
	fake.rerunErr = errors.New("gh: HTTP 404: Not Found")
	fake.checkErr = errors.New("gh: HTTP 403: Forbidden")
	fake.commentErr = errors.New("gh: HTTP 429: rate limit exceeded")
	if err := gh.RerunWorkflow(ctx, "acme/r", 123456789); !errors.Is(err, fake.rerunErr) {
		t.Errorf("RerunWorkflow = %v, want the loaded rerunErr", err)
	}
	if err := rerunCheck(ctx, gh, "acme/r", "ci linux", nil); !errors.Is(err, fake.checkErr) {
		t.Errorf("rerunCheck = %v, want the loaded checkErr", err)
	}
	if err := gh.PostComment(ctx, "acme/r", 1, "/ok-to-test"); !errors.Is(err, fake.commentErr) {
		t.Errorf("PostComment = %v, want the loaded commentErr", err)
	}
	if len(fake.rerunWorkflows) != 2 || len(fake.postComments) != 2 {
		t.Errorf("recorded %d reruns and %d comments, want two of each",
			len(fake.rerunWorkflows), len(fake.postComments))
	}
	if got := fake.rerunWorkflows[1]; got != wantRerun {
		t.Errorf("second rerun = %+v, want %+v: refused calls record too", got, wantRerun)
	}
	wantFallback := failedRunsByBranchCall{Repo: "acme/r", Branch: "", Limit: rerunCheckScan}
	if got := fake.failedRunsByBranch; len(got) != 3 || got[2] != wantFallback {
		t.Errorf("failedRunsByBranch = %+v, want the refused scan's fallback page recorded as the third (%+v)",
			got, wantFallback)
	}
}

// fakeNoopGitHub is the canned caseNoopGitHub the window-expiry tests
// inject on Dispatcher.caseNoopGitHub (T026, #322; research.md's
// Decision 6): every push is recorded with the arguments the commit
// passed — the resolved branch included, the part the action it pushed
// for may not name — and each call answers the error the test loaded,
// so the whole expiry flow runs without a live GitHub (quickstart's
// scenario 4). The mutex guards the recordings — a window's expiry
// commit may race the test reading them.
type fakeNoopGitHub struct {
	mu sync.Mutex
	// pushErr is the error NoopPush answers; nil lets the push land.
	pushErr error
	// pushes are the calls as they came in, order kept.
	pushes []noopPushCall
}

// noopPushCall is one NoopPush call as the dispatcher made it.
type noopPushCall struct {
	Repo    string
	Branch  string
	Message string
}

// NoopPush records the call and answers pushErr.
func (f *fakeNoopGitHub) NoopPush(ctx context.Context, repo, branch, message string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes = append(f.pushes, noopPushCall{Repo: repo, Branch: branch, Message: message})
	return "e55d9a5106c3b18b35df564a1234e6798d543210", f.pushErr
}

// The fake stands where execNoopPush puts it: pinned to caseNoopGitHub
// at compile time, so the interface and the fake can't drift apart.
var _ caseNoopGitHub = (*fakeNoopGitHub)(nil)

// T026 (research.md's Decision 10): the fake's own contract — what the
// expiry tests build on. A call records the arguments the dispatcher
// passed, the resolved branch named among them, and answers the error
// the test loaded; a refused call records too, because the push was
// attempted. It runs through a caseNoopGitHub — the type execNoopPush
// holds — so the fake is exercised exactly as the dispatcher takes it.
func TestFakeNoopGitHub_RecordsPushesAndAnswersErrors(t *testing.T) {
	fake := &fakeNoopGitHub{}
	var ng caseNoopGitHub = fake
	ctx := context.Background()

	// Nothing loaded: the push lands, recorded with what it was handed.
	sha, err := ng.NoopPush(ctx, "acme/r", "fix/one", noopCommitMessage)
	if err != nil || sha == "" {
		t.Fatalf("NoopPush = %q, %v, want a sha with no error loaded", sha, err)
	}
	want := noopPushCall{Repo: "acme/r", Branch: "fix/one", Message: noopCommitMessage}
	if got := fake.pushes; len(got) != 1 || got[0] != want {
		t.Errorf("pushes = %+v, want %+v", got, want)
	}

	// The loaded error is the answer, and the refused call records.
	fake.pushErr = fmt.Errorf("move acme/r:fix/one to the empty commit: %w", gh.ErrBranchMoved)
	if _, err := ng.NoopPush(ctx, "acme/r", "fix/one", noopCommitMessage); !errors.Is(err, gh.ErrBranchMoved) {
		t.Errorf("NoopPush = %v, want the loaded pushErr", err)
	}
	if len(fake.pushes) != 2 || fake.pushes[1] != want {
		t.Errorf("pushes = %+v, want the refused call recorded too", fake.pushes)
	}
}

// fakeCaseDispatch is the canned caseDispatch the window-expiry tests
// inject on Dispatcher.caseDispatch (T027, #322; research.md's
// Decision 6): every start is recorded with the task and the item the
// commit handed — the item's kind, repo and PR, the parts execDispatch
// builds for the action's target — and each call answers the error the
// test loaded, so the whole expiry flow runs with no machine to place
// anything on (quickstart's scenario 4, its dispatch half). The mutex
// guards the recordings — a window's expiry commit may race the test
// reading them.
type fakeCaseDispatch struct {
	mu sync.Mutex
	// startErr is the error Dispatch would answer; nil lets the start land.
	startErr error
	// starts are the calls as they came in, order kept.
	starts []caseDispatchCall
}

// caseDispatchCall is one caseDispatch call as the dispatcher made it:
// the task it started, and the item it handed — the kind, repo and PR
// of the action's target.
type caseDispatchCall struct {
	Task Task
	Kind model.Kind
	Repo string
	Num  int
}

// Dispatch records the call and answers startErr.
func (f *fakeCaseDispatch) Dispatch(ctx context.Context, task Task, it model.Item) (Record, error) {
	f.mu.Lock()
	f.starts = append(f.starts, caseDispatchCall{Task: task, Kind: it.Kind, Repo: it.Repo, Num: it.Num})
	err := f.startErr
	f.mu.Unlock()
	return Record{}, err
}

// The fake stands where execDispatch takes it: pinned to the seam's
// own shape at compile time, so the fake and the seam can't drift.
var _ func(context.Context, Task, model.Item) (Record, error) = (*fakeCaseDispatch)(nil).Dispatch

// T027 (research.md's Decision 10): the fake's own contract — what the
// expiry tests build on. A call records the task and the item's kind,
// repo and PR, and answers the error the test loaded; a refused call
// records too, because the start was attempted. It runs through the
// caseDispatch seam's shape, so the fake is exercised exactly as the
// dispatcher takes it.
func TestFakeCaseDispatch_RecordsCallsAndAnswersErrors(t *testing.T) {
	fake := &fakeCaseDispatch{}
	start := fake.Dispatch
	ctx := context.Background()

	// Nothing loaded: the start lands, recorded with what it was handed.
	want := caseDispatchCall{Task: TaskCI, Kind: model.KindPR, Repo: "acme/r", Num: 1}
	if _, err := start(ctx, TaskCI, model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 1}); err != nil {
		t.Fatalf("Dispatch = %v, want nil with no error loaded", err)
	}
	if got := fake.starts; len(got) != 1 || got[0] != want {
		t.Errorf("starts = %+v, want %+v", got, want)
	}

	// The loaded error is the answer, and the refused call records.
	fake.startErr = fmt.Errorf("no candidate took acme/r#1 — lap1: busy")
	if _, err := start(ctx, TaskCI, model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 1}); err == nil {
		t.Fatalf("Dispatch = nil, want the loaded startErr")
	} else if err.Error() != fake.startErr.Error() {
		t.Errorf("Dispatch = %v, want the loaded startErr verbatim", err)
	}
	if got := fake.starts; len(got) != 2 || got[1] != want {
		t.Errorf("starts = %+v, want the refused call recorded too", got)
	}
}

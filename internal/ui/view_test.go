package ui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/model"
)

// actionCase is a shared-failure case whose applied decision offers the
// given actions.
func actionCase(repo, check string, prs []int, actions ...dispatch.CaseAction) dispatch.Case {
	id := "shared_failure|" + repo + "|" + check
	return dispatch.Case{ID: id, Kind: dispatch.CaseSharedFailure, Repo: repo, Check: check,
		CaseFacts: dispatch.CaseFacts{PRs: prs},
		Decision:  &dispatch.Decision{Case: id, Kind: dispatch.DecideEscalate, By: "you", Actions: actions}}
}

// planWithCases builds a model on the plan tab over a fake carrying the
// given cases and plan rows, so a test can press keys and read the view.
func planWithCases(t *testing.T, cases []dispatch.Case, rows ...dispatch.PlanRow) (*Model, *hubtest.Fake) {
	t.Helper()
	items := make([]model.Item, len(rows))
	for i, r := range rows {
		items[i] = r.Item
	}
	fake := &hubtest.Fake{}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true,
		Res:   &model.FetchResult{Items: items},
		Plan:  rows,
		Cases: cases,
	})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30
	m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("p")})
	if !m.planMode {
		t.Fatal("p didn't open the plan")
	}
	return m, fake
}

// planKey presses a key on the plan tab and returns its command.
func planKey(m *Model, key string) tea.Cmd {
	_, cmd := m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	return cmd
}

// A case shows each of its decision's actions as a numbered keybind under
// its line, numbered from 1 per case, at most nine (the digit keybinds'
// span), and a case with no actions shows none (FR-012, FR-003).
func TestPlanCaseKeybindsRender(t *testing.T) {
	caseA := actionCase("acme/r", "ci", []int{1},
		dispatch.CaseAction{Kind: dispatch.CaseActionRerunWorkflow, Label: "Re-run ci"},
		dispatch.CaseAction{Kind: dispatch.CaseActionPostComment, Label: "Post /ok-to-test"})
	caseB := actionCase("zed/w", "lint", []int{7},
		dispatch.CaseAction{Kind: dispatch.CaseActionRerunCheck, Label: "Re-run lint"})
	caseC := dispatch.Case{ID: "shared_failure|acme/r|OSV", Kind: dispatch.CaseSharedFailure,
		Repo: "acme/r", Check: "OSV", CaseFacts: dispatch.CaseFacts{PRs: []int{3}}, Supervising: true}
	caseD := actionCase("acme/r", "Deploy", []int{2}) // a decision with no actions
	caseD.Decision.Actions = nil
	m, _ := planWithCases(t, []dispatch.Case{caseA, caseB, caseC, caseD})

	lines := m.caseLines(160)
	plain := func(i int) string { return ansiRe.ReplaceAllString(lines[i], "") }
	find := func(marker string) int {
		for i, l := range lines {
			if strings.Contains(plain(i), marker) && strings.Contains(l, "⚑") {
				return i
			}
		}
		t.Fatalf("no case head for %q in %d lines", marker, len(lines))
		return -1
	}

	// A's keybinds sit directly under its head, one line, both actions.
	iA := find("acme/r ci")
	if got := plain(iA + 1); !strings.Contains(got, "[1] Re-run ci  [2] Post /ok-to-test") {
		t.Errorf("A's keybind line = %q, want \"[1] Re-run ci  [2] Post /ok-to-test\"", got)
	}
	// B numbers from 1 again (per case), under its own head.
	if got := plain(find("zed/w lint") + 1); !strings.Contains(got, "[1] Re-run lint") {
		t.Errorf("B's keybind line = %q, want it numbered from 1", got)
	}
	// The actionless cases show no keybinds: C is followed by D's head,
	// D is the last line the cases draw.
	iC, iD := find("acme/r OSV"), find("acme/r Deploy")
	if iD != iC+1 {
		t.Errorf("case C is followed by line %d, want D's head at %d+1: %q", iD, iC, plain(iC+1))
	}
	if iD != len(lines)-1 {
		t.Errorf("D's head at %d is not the last of %d case lines: %q", iD, len(lines), plain(iD+1))
	}

	// The plan view carries the keybinds too.
	view := ansiRe.ReplaceAllString(m.View(), "")
	for _, want := range []string{"[1] Re-run ci  [2] Post /ok-to-test", "[1] Re-run lint"} {
		if !strings.Contains(view, want) {
			t.Errorf("plan view missing %q", want)
		}
	}

	// Only the first nine actions get keybinds: digits stop at 9.
	var eleven []dispatch.CaseAction
	lets := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}
	for _, l := range lets {
		eleven = append(eleven, dispatch.CaseAction{Kind: dispatch.CaseActionNoopPush, Label: "act-" + l})
	}
	m2, _ := planWithCases(t, []dispatch.Case{actionCase("acme/r", "wide", []int{4}, eleven...)})
	joined := ansiRe.ReplaceAllString(strings.Join(m2.caseLines(160), "\n"), "")
	if !strings.Contains(joined, "[9] act-i") {
		t.Error("the ninth action has no keybind")
	}
	if strings.Contains(joined, "act-j") || strings.Contains(joined, "[10]") {
		t.Error("actions past the ninth drew keybinds")
	}
}

// Digits name the keybinds a case shows: "1" runs actions[0] and "2"
// runs actions[1]; "3" past two shown keybinds keeps its tab meaning, as
// does "1" when no case has actions (FR-012).
func TestPlanCaseKeybindDispatch(t *testing.T) {
	a := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 1, Title: "one", URL: "u1"}
	m, fake := planWithCases(t, []dispatch.Case{actionCase("acme/r", "ci", []int{1},
		dispatch.CaseAction{Kind: dispatch.CaseActionRerunWorkflow, Label: "Re-run ci"},
		dispatch.CaseAction{Kind: dispatch.CaseActionPostComment, Label: "Post /ok-to-test"})},
		dispatch.PlanRow{Item: a, Task: dispatch.TaskReview})

	for _, tc := range []struct{ key, label, call string }{
		{"1", "Re-run ci", "ExecuteCaseAction shared_failure|acme/r|ci 0"},
		{"2", "Post /ok-to-test", "ExecuteCaseAction shared_failure|acme/r|ci 1"},
	} {
		before := fake.Called(tc.call)
		cmd := planKey(m, tc.key)
		if !strings.Contains(m.statusMsg, "running "+tc.label) {
			t.Errorf("%s: status = %q, want \"running %s\" first", tc.key, m.statusMsg, tc.label)
		}
		if cmd != nil {
			m.Update(cmd())
		}
		if got := fake.Called(tc.call); got != before+1 {
			t.Errorf("%s: ExecuteCaseAction call count %d, want %d", tc.key, got, before+1)
		}
	}
	if !strings.Contains(m.statusMsg, "ran") {
		t.Errorf("status = %q, want the action's result", m.statusMsg)
	}

	// A digit past the shown keybinds keeps its tab meaning.
	if cmd := planKey(m, "3"); cmd != nil {
		t.Error("3 carries a command although only two keybinds are shown")
	}
	if m.planMode {
		t.Error("3 didn't keep its tab meaning")
	}
	for _, c := range fake.Calls {
		if strings.HasPrefix(c, "ExecuteCaseAction shared_failure|acme/r|ci 2") {
			t.Error("3 ran an action it doesn't name")
		}
	}

	// With no case carrying actions, digits keep their tab meaning alone.
	b := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 2, Title: "two", URL: "u2"}
	m2, fake2 := planWithCases(t, []dispatch.Case{{
		ID: "shared_failure|acme/r|lint", Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "lint",
		CaseFacts: dispatch.CaseFacts{PRs: []int{2}}, Supervising: true}},
		dispatch.PlanRow{Item: b, Task: dispatch.TaskReview})
	if cmd := planKey(m2, "1"); cmd != nil {
		t.Error("1 carries a command with no actions anywhere")
	}
	if m2.planMode {
		t.Error("1 didn't keep its tab meaning with no actions anywhere")
	}
	for _, c := range fake2.Calls {
		if strings.HasPrefix(c, "ExecuteCaseAction") {
			t.Errorf("1 ran %q with no actions anywhere", c)
		}
	}
}

// Two cases both showing keybinds don't take a bare digit: it asks for
// the case's PR. Selecting one case's PR runs that case's action; one
// actionable case runs without a selection (the Y/N rule).
func TestPlanCaseKeybindDisambiguation(t *testing.T) {
	caseA := actionCase("acme/r", "ci", []int{1},
		dispatch.CaseAction{Kind: dispatch.CaseActionRerunWorkflow, Label: "Re-run ci"},
		dispatch.CaseAction{Kind: dispatch.CaseActionPostComment, Label: "Post /ok-to-test"})
	caseB := actionCase("zed/w", "lint", []int{7},
		dispatch.CaseAction{Kind: dispatch.CaseActionRerunCheck, Label: "Re-run lint"})
	other := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "other/x", Num: 5, Title: "five", URL: "u5"}
	a := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 1, Title: "one", URL: "u1"}
	z := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "zed/w", Num: 7, Title: "seven", URL: "u7"}

	// An unselected PR on the plan, both cases actionable: the digit is
	// claimed and answered, not turned into a tab switch.
	m, fake := planWithCases(t, []dispatch.Case{caseA, caseB},
		dispatch.PlanRow{Item: other, Task: dispatch.TaskReview})
	if cmd := planKey(m, "1"); cmd != nil {
		t.Error("1 ran while two cases show keybinds")
	}
	if !m.planMode {
		t.Error("1 left the plan tab while a case claims it")
	}
	if !strings.Contains(m.statusMsg, "select") {
		t.Errorf("status = %q, want a hint to select the case's PR", m.statusMsg)
	}
	for _, c := range fake.Calls {
		if strings.HasPrefix(c, "ExecuteCaseAction") {
			t.Errorf("ambiguous 1 ran %q", c)
		}
	}

	// Selecting case A's PR makes 1 A's first action; B stays untouched.
	m2, fake2 := planWithCases(t, []dispatch.Case{caseA, caseB},
		dispatch.PlanRow{Item: a, Task: dispatch.TaskReview},
		dispatch.PlanRow{Item: z, Task: dispatch.TaskReview})
	if cmd := planKey(m2, "1"); cmd == nil {
		t.Fatal("1 didn't run the selected case's action")
	} else {
		m2.Update(cmd())
	}
	if got := fake2.Called("ExecuteCaseAction shared_failure|acme/r|ci 0"); got != 1 {
		t.Errorf("selected 1: A call count %d, want 1", got)
	}
	for _, c := range fake2.Calls {
		if strings.HasPrefix(c, "ExecuteCaseAction shared_failure|zed/w") {
			t.Errorf("selected 1 ran the other case's %q", c)
		}
	}

	// One actionable case runs however the selection stands.
	m3, fake3 := planWithCases(t, []dispatch.Case{caseA},
		dispatch.PlanRow{Item: other, Task: dispatch.TaskReview})
	if cmd := planKey(m3, "2"); cmd == nil {
		t.Fatal("2 didn't run the only actionable case's second action")
	} else {
		m3.Update(cmd())
	}
	if got := fake3.Called("ExecuteCaseAction shared_failure|acme/r|ci 1"); got != 1 {
		t.Errorf("sole case 2: call count %d, want 1", got)
	}
}

// The status line says how the action went: the result on success, and a
// failed action in the words statusBad colors red (FR-012, FR-017).
func TestPlanCaseKeybindResults(t *testing.T) {
	action := actionCase("acme/r", "ci", []int{1},
		dispatch.CaseAction{Kind: dispatch.CaseActionRerunWorkflow, Label: "Re-run ci"})
	for _, tc := range []struct {
		name  string
		setup func(*hubtest.Fake)
		want  string
		bad   bool
	}{
		{"ok", func(*hubtest.Fake) {}, "ran", false},
		{"error", func(f *hubtest.Fake) { f.Err = errors.New("the hub is down") }, "Re-run ci failed: the hub is down", true},
		{"error status", func(f *hubtest.Fake) {
			f.Exec = &dispatch.ExecutionResult{Status: dispatch.ExecutionError, Result: "410 gone"}
		}, "Re-run ci failed: 410 gone", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, fake := planWithCases(t, []dispatch.Case{action})
			tc.setup(fake)
			cmd := planKey(m, "1")
			if cmd == nil {
				t.Fatal("1 didn't run the action")
			}
			m.Update(cmd())
			if !strings.Contains(m.statusMsg, tc.want) {
				t.Errorf("status = %q, want it to contain %q", m.statusMsg, tc.want)
			}
			if m.statusBad() != tc.bad {
				t.Errorf("statusBad = %v for %q", m.statusBad(), m.statusMsg)
			}
		})
	}
}

// A pending_undo answer opens an undo window its case draws as a status
// line under its keybinds — the cancel affordance FR-010's ~5 s window
// owes, with its u keybind and the time left — while the window stands.
// When its time is past the line goes (the hub's own window has the
// outcome from there), and no window means no line (T043, FR-003).
func TestPlanUndoLineRender(t *testing.T) {
	c := actionCase("acme/r", "ci", []int{1},
		dispatch.CaseAction{Kind: dispatch.CaseActionNoopPush, Label: "Push a no-op commit"})
	m, _ := planWithCases(t, []dispatch.Case{c})

	now := time.Now()
	m.undo = []undoEntry{{
		key:  undoKey{caseID: c.ID, index: 0},
		repo: "acme/r", prs: []int{1},
		label:  "Push a no-op commit",
		closes: now.Add(4 * time.Second),
	}}

	// An open window draws one line under its case's keybinds, counting
	// down the time its window has left.
	lines := m.undoLines(c, now, 160)
	if len(lines) != 1 {
		t.Fatalf("undoLines drew %d lines, want 1", len(lines))
	}
	if got, want := ansiRe.ReplaceAllString(lines[0], ""), "      ⏸ undo [u] Push a no-op commit · 4s"; got != want {
		t.Errorf("undo line = %q, want %q", got, want)
	}

	// It sits with the keybinds under its case's head, and the plan view
	// carries it too.
	cl := m.caseLines(160)
	iHead := -1
	for i, l := range cl {
		if strings.Contains(ansiRe.ReplaceAllString(l, ""), "⚑") {
			iHead = i
			break
		}
	}
	if iHead < 0 {
		t.Fatal("no case head among the case lines")
	}
	if got := ansiRe.ReplaceAllString(cl[iHead+2], ""); !strings.Contains(got, "⏸ undo [u] Push a no-op commit") {
		t.Errorf("the undo line didn't sit under the keybinds: %q", got)
	}
	view := ansiRe.ReplaceAllString(m.View(), "")
	if !strings.Contains(view, "⏸ undo [u] Push a no-op commit") {
		t.Error("plan view missing the undo line")
	}

	// A window past its close draws nothing, and pruneUndo sweeps it.
	m.undo[0].closes = now.Add(-time.Second)
	if lines := m.undoLines(c, now, 160); len(lines) != 0 {
		t.Errorf("a closed window still drew %d lines", len(lines))
	}
	m.pruneUndo(now)
	if len(m.undo) != 0 {
		t.Errorf("pruneUndo left %d windows, want them swept", len(m.undo))
	}

	// Another case's window doesn't draw under this one, and no window
	// draws none — the plan reads exactly as before (FR-003).
	other := actionCase("zed/w", "lint", []int{7},
		dispatch.CaseAction{Kind: dispatch.CaseActionDispatch, Label: "Dispatch agent"})
	m.undo = []undoEntry{{key: undoKey{caseID: other.ID, index: 0},
		label: "Dispatch agent", closes: now.Add(4 * time.Second)}}
	if lines := m.undoLines(c, now, 160); len(lines) != 0 {
		t.Errorf("another case's window drew under this case: %v", lines)
	}
	m.undo = nil
	if lines := m.undoLines(c, now, 160); len(lines) != 0 {
		t.Errorf("no window drew %v", lines)
	}
}

// A pending_undo answer opens the window (only that answer can: the
// status says the window stands, FR-010), u cancels it through the
// hub's CancelPendingAction and its answer closes the line, and a
// cancel that fails leaves the window — still cancellable while it
// stands. With none open, u says so and leaves the hub alone.
func TestPlanUndoKeyEvent(t *testing.T) {
	c := actionCase("acme/r", "ci", []int{1},
		dispatch.CaseAction{Kind: dispatch.CaseActionNoopPush, Label: "Push a no-op commit"})
	a := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 1, Title: "one", URL: "u1"}
	m, fake := planWithCases(t, []dispatch.Case{c}, dispatch.PlanRow{Item: a, Task: dispatch.TaskReview})
	fake.Exec = &dispatch.ExecutionResult{Status: dispatch.ExecutionPendingUndo,
		Result: "noop_push on acme/r runs when its ~5 s undo window closes — cancel it in time"}

	cmd := planKey(m, "1")
	if cmd == nil {
		t.Fatal("1 didn't run the action")
	}
	m.Update(cmd())
	if len(m.undo) != 1 {
		t.Fatalf("a pending_undo answer opened %d windows, want 1", len(m.undo))
	}
	win := m.undo[0]
	if win.key != (undoKey{caseID: c.ID, index: 0}) {
		t.Errorf("window key = %+v, want the case and the action tapped", win.key)
	}
	if win.repo != "acme/r" || len(win.prs) != 1 || win.prs[0] != 1 {
		t.Errorf("window repo/prs = %q/%v, want the case's acme/r/[1]", win.repo, win.prs)
	}
	if !strings.Contains(m.statusMsg, "undo window closes") {
		t.Errorf("status = %q, want the hub's pending sentence", m.statusMsg)
	}
	view := ansiRe.ReplaceAllString(m.View(), "")
	if !strings.Contains(view, "⏸ undo [u] Push a no-op commit") {
		t.Error("plan view missing the undo line the answer opened")
	}

	// u cancels it through the hub, and the answer settles the line.
	cmd = planKey(m, "u")
	if cmd == nil {
		t.Fatal("u didn't carry a cancel")
	}
	m.Update(cmd())
	if got := fake.Called("CancelPendingAction " + c.ID + " 0"); got != 1 {
		t.Errorf("CancelPendingAction call count %d, want 1", got)
	}
	if len(m.undo) != 0 {
		t.Errorf("the cancel's answer left %d windows open", len(m.undo))
	}
	if !strings.Contains(m.statusMsg, "nothing ran") {
		t.Errorf("status = %q, want the cancel's sentence", m.statusMsg)
	}
	if view := ansiRe.ReplaceAllString(m.View(), ""); strings.Contains(view, "undo [u]") {
		t.Error("the cancelled window's line stayed")
	}

	// A cancel that errors leaves the window: still standing, still
	// cancellable.
	fake.Cancel = &dispatch.ExecutionResult{Status: dispatch.ExecutionError,
		Result: "race: the window closed first"}
	m.openUndo(caseActionDoneMsg{label: "Push a no-op commit", caseID: c.ID, index: 0,
		res: &dispatch.ExecutionResult{Status: dispatch.ExecutionPendingUndo}}, time.Now())
	cmd = planKey(m, "u")
	if cmd == nil {
		t.Fatal("u didn't carry a cancel for the standing window")
	}
	m.Update(cmd())
	if got := fake.Called("CancelPendingAction " + c.ID + " 0"); got != 2 {
		t.Errorf("second CancelPendingAction call count %d, want 2", got)
	}
	if !strings.Contains(m.statusMsg, "undo failed") {
		t.Errorf("status = %q, want the cancel's failure to say so", m.statusMsg)
	}
	if !m.statusBad() {
		t.Errorf("statusBad = false for %q, want the failed cancel red", m.statusMsg)
	}
	if len(m.undo) != 1 {
		t.Errorf("a failed cancel dropped the window: %d stand, want 1", len(m.undo))
	}

	// With none open, u doesn't call the hub; it says so briefly.
	m.dropUndo(win.key)
	if cmd := planKey(m, "u"); cmd != nil {
		t.Error("u carried a command with no window standing")
	}
	if !strings.Contains(m.statusMsg, "no undo window to cancel") {
		t.Errorf("status = %q, want it to say no window stands", m.statusMsg)
	}
	if got := fake.Called("CancelPendingAction " + c.ID + " 0"); got != 2 {
		t.Errorf("u with nothing to cancel still called the hub: %d calls", got)
	}

	// Only a pending_undo answer opens a window: ok leaves none.
	m2, _ := planWithCases(t, []dispatch.Case{c}, dispatch.PlanRow{Item: a, Task: dispatch.TaskReview})
	cmd2 := planKey(m2, "1")
	if cmd2 == nil {
		t.Fatal("1 didn't run the action")
	}
	m2.Update(cmd2())
	if len(m2.undo) != 0 {
		t.Errorf("an ok answer opened %d windows", len(m2.undo))
	}
}

// u cancels the window the selection names — the case-finding rule the
// digits and Y/N use — and with no name, the newest standing window,
// the last line drawn. A window past its time isn't standing: u won't
// pick it.
func TestPlanUndoCancelChoice(t *testing.T) {
	caseA := actionCase("acme/r", "ci", []int{1},
		dispatch.CaseAction{Kind: dispatch.CaseActionNoopPush, Label: "Push a no-op commit"})
	caseB := actionCase("zed/w", "lint", []int{7},
		dispatch.CaseAction{Kind: dispatch.CaseActionDispatch, Label: "Dispatch agent"})
	other := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "other/x", Num: 5, Title: "five", URL: "u5"}
	z := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "zed/w", Num: 7, Title: "seven", URL: "u7"}

	open := func(m *Model, c dispatch.Case, idx int) {
		m.openUndo(caseActionDoneMsg{label: c.Decision.Actions[idx].Label, caseID: c.ID, index: idx,
			res: &dispatch.ExecutionResult{Status: dispatch.ExecutionPendingUndo}}, time.Now())
	}

	// No selection names either window: u takes the newest — the last
	// drawn, the second opened — and only it.
	m, fake := planWithCases(t, []dispatch.Case{caseA, caseB},
		dispatch.PlanRow{Item: other, Task: dispatch.TaskReview})
	open(m, caseA, 0)
	open(m, caseB, 0)
	cmd := planKey(m, "u")
	if cmd == nil {
		t.Fatal("u didn't carry a cancel")
	}
	m.Update(cmd())
	if got := fake.Called("CancelPendingAction " + caseB.ID + " 0"); got != 1 {
		t.Errorf("newest window cancel count %d, want 1", got)
	}
	if got := fake.Called("CancelPendingAction " + caseA.ID + " 0"); got != 0 {
		t.Errorf("the untouched window got cancelled: %d calls", got)
	}
	if len(m.undo) != 1 || m.undo[0].key.caseID != caseA.ID {
		t.Errorf("after the cancel %d stand, want A's window alone", len(m.undo))
	}

	// The selection names B's PR: u cancels B's window, newest or not.
	m2, fake2 := planWithCases(t, []dispatch.Case{caseA, caseB},
		dispatch.PlanRow{Item: z, Task: dispatch.TaskReview})
	open(m2, caseB, 0)
	open(m2, caseA, 0) // the newest is A's this time
	cmd = planKey(m2, "u")
	if cmd == nil {
		t.Fatal("u didn't carry a cancel")
	}
	m2.Update(cmd())
	if got := fake2.Called("CancelPendingAction " + caseB.ID + " 0"); got != 1 {
		t.Errorf("selected window cancel count %d, want 1", got)
	}
	if got := fake2.Called("CancelPendingAction " + caseA.ID + " 0"); got != 0 {
		t.Errorf("the newer but unnamed window got cancelled: %d calls", got)
	}

	// A window past its time isn't standing: u won't pick it.
	m3, fake3 := planWithCases(t, []dispatch.Case{caseA}, dispatch.PlanRow{Item: other, Task: dispatch.TaskReview})
	m3.undo = []undoEntry{{key: undoKey{caseID: caseA.ID, index: 0}, label: "Push a no-op commit",
		repo: "acme/r", prs: []int{1}, closes: time.Now().Add(-time.Second)}}
	if cmd := planKey(m3, "u"); cmd != nil {
		t.Error("u carried a cancel for a window past its time")
	}
	for _, call := range fake3.Calls {
		if strings.HasPrefix(call, "CancelPendingAction") {
			t.Errorf("u cancelled %q although no window stands", call)
		}
	}
}

// T047, FR-003: decided cases carrying no actions claim no digit, however
// many stand and however the selection sits. The older payloads' shape —
// a Decision with actions nil, an escalation with actions empty — is
// invisible to the digit keybinds: the digit keeps its tab meaning, and
// no flash asks for a case's PR (that hint is for cases with actions).
func TestPlanCaseKeybinds_ActionlessDecisionsClaimNoDigit(t *testing.T) {
	older := actionCase("acme/r", "Deploy", []int{2}) // pre-#322 wire shape
	older.Decision.Actions = nil
	escalation := actionCase("zed/w", "lint", []int{8})
	escalation.Decision.Actions = []dispatch.CaseAction{} // an action-less escalation
	d := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 2, Title: "deploy", URL: "u2"}
	m, fake := planWithCases(t, []dispatch.Case{older, escalation},
		dispatch.PlanRow{Item: d, Task: dispatch.TaskReview})

	// The selection names an actionless case's own PR: no claim anyway.
	if cmd := planKey(m, "1"); cmd != nil {
		t.Error("1 carried a command although no case has actions")
	}
	if m.planMode {
		t.Error("1 didn't keep its tab meaning: no case with actions claims it")
	}
	if m.statusMsg != "" {
		t.Errorf("1 flashed %q, want nothing: no case with actions stands", m.statusMsg)
	}
	for _, c := range fake.Calls {
		if strings.HasPrefix(c, "ExecuteCaseAction") {
			t.Errorf("1 ran %q although no case has actions", c)
		}
	}
}

// T047, FR-003: an actionless decided case draws no undo affordance even
// while another case's window stands — its head is followed by the next
// case directly, and the one ⏸ the plan draws belongs to the standing
// window under its own case's keybinds (T043).
func TestPlanUndoLine_ActionlessCaseDrawsNoneWhileAWindowStands(t *testing.T) {
	actionless := actionCase("acme/r", "Deploy", []int{2})
	actionless.Decision.Actions = nil
	stood := actionCase("zed/w", "ci", []int{7},
		dispatch.CaseAction{Kind: dispatch.CaseActionNoopPush, Label: "Push a no-op commit"})
	m, _ := planWithCases(t, []dispatch.Case{actionless, stood})
	now := time.Now()
	m.undo = []undoEntry{{key: undoKey{caseID: stood.ID, index: 0},
		repo: "zed/w", prs: []int{7}, label: "Push a no-op commit", closes: now.Add(4 * time.Second)}}

	// Directly: the standing window draws nothing under the actionless case.
	if lines := m.undoLines(actionless, now, 160); len(lines) != 0 {
		t.Errorf("another case's window drew under the actionless case: %v", lines)
	}

	// In the drawn plan the actionless case's head is followed by the
	// window case's head — no keybinds, no undo status line — and the
	// window's one line sits under its own case's keybinds.
	lines := m.caseLines(160)
	plain := func(i int) string { return ansiRe.ReplaceAllString(lines[i], "") }
	find := func(marker string) int {
		for i, l := range lines {
			if strings.Contains(plain(i), marker) && strings.Contains(l, "⚑") {
				return i
			}
		}
		t.Fatalf("no case head for %q in %d lines", marker, len(lines))
		return -1
	}
	iD, iW := find("acme/r Deploy"), find("zed/w ci")
	if iW != iD+1 {
		t.Errorf("the actionless case's head is followed by line %d, want the window case's at %d+1: %q", iW, iD, plain(iD+1))
	}
	if got := plain(iW + 1); !strings.Contains(got, "[1] Push a no-op commit") {
		t.Errorf("the window case's keybinds didn't follow its head: %q", got)
	}
	if got := plain(iW + 2); !strings.Contains(got, "⏸ undo [u] Push a no-op commit") {
		t.Errorf("the standing window didn't draw under its own case's keybinds: %q", got)
	}
	view := ansiRe.ReplaceAllString(m.View(), "")
	if n := strings.Count(view, "⏸ undo [u]"); n != 1 {
		t.Errorf("the plan drew %d undo lines, want the standing window alone", n)
	}
}

// T047, FR-003: actions whose pr_numbers is nil — the absent-field shape
// decisions may carry — keep the card's count-only scope line even though
// the decision carries actions and the plan draws their keybinds
// (FR-016 SHOULD-conditional; the render must not invent a "(#N)" suffix
// or panic either). Mirrors plan_test.go's
// TestPlanCaseCardNamesActionPRNumbers from the absent-field direction.
func TestPlanCaseCard_NilPRNumbersKeepCountLine(t *testing.T) {
	c := actionCase("acme/r", "ci", []int{4, 5},
		dispatch.CaseAction{Kind: dispatch.CaseActionRerunWorkflow, Label: "Re-run ci"},
		dispatch.CaseAction{Kind: dispatch.CaseActionPostComment, Label: "Post /ok-to-test"})
	for _, a := range c.Decision.Actions {
		if a.PRNumbers != nil {
			t.Fatal("setup: the actions must carry nil pr_numbers for the backwards-compat pin")
		}
	}
	m, _ := planWithCases(t, []dispatch.Case{c})
	view := ansiRe.ReplaceAllString(m.View(), "")
	if !strings.Contains(view, "acme/r ci  2 PRs") {
		t.Errorf("plan view missing the count-only scope line:\n%s", view)
	}
	if strings.Contains(view, "acme/r ci  2 PRs (") {
		t.Errorf("actions without pr_numbers invented a \"(#N)\" scope:\n%s", view)
	}
	if !strings.Contains(view, "[1] Re-run ci") {
		t.Errorf("the actions still draw their keybinds:\n%s", view)
	}
}

// T054, US5 (scenario 2; SC-005, FR-008, quickstart Scenario 7): the
// decision shape FR-008 leaves the supervisor — an escalate whose options
// carry only structural suggestions, actions absent — renders as the
// readable card it always did: the head with its count-only scope, the
// escalate status line as plain text, no "[N]" keybind line under the
// head, and no digit claimed for an option. T047's actionless fixtures
// carry no options; this one gives suggestions something to leak from.
// Keybinds and their digits derive from Decision.Actions alone
// (T042/T043); options are never an interaction surface. The TUI shows
// the summary as its readable text and has never drawn the options
// themselves — the pre-existing gap spec.md's References note — and this
// pins that the #322 interactive surface never changes that.
func TestPlanCaseCard_OptionsOnlyDecisionDrawsNoKeybinds(t *testing.T) {
	// Structural suggestions only: FR-008 forbids these an action, so
	// actions stays absent — the exact shape US5 scenario 2 draws.
	id := "shared_failure|acme/r|deploy"
	c := dispatch.Case{ID: id, Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "deploy",
		CaseFacts: dispatch.CaseFacts{PRs: []int{4}},
		Decision: &dispatch.Decision{Case: id, Kind: dispatch.DecideEscalate, By: "hud-supervisor",
			Summary: "main's branch protection needs a hand",
			Options: []string{"merge #9 by hand", "tighten branch protection on main"}}}
	m, fake := planWithCases(t, []dispatch.Case{c},
		dispatch.PlanRow{Item: model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 4, Title: "deploy", URL: "u4"}, Task: dispatch.TaskReview})

	// Readable text, the card it always drew (SC-004): the head names the
	// case with its count-only scope — options name no PRs the way
	// actions' pr_numbers do (FR-016) — and the status line carries the
	// supervisor's summary as prose.
	view := ansiRe.ReplaceAllString(m.View(), "")
	if !strings.Contains(view, "acme/r deploy  1 PRs") || strings.Contains(view, "acme/r deploy  1 PRs (") {
		t.Errorf("plan view's options-only card changed its head:\n%s", view)
	}
	if !strings.Contains(view, "escalated: main's branch protection needs a hand (hud-supervisor)") {
		t.Errorf("plan view lost the readable escalate status line:\n%s", view)
	}

	// Zero "[N]" lines: nothing draws under the head — no keybinds, no
	// undo — so the head is the last of the case lines (T042's positional
	// proof, now with suggestions to leak).
	lines := m.caseLines(160)
	head := -1
	for i, l := range lines {
		if strings.Contains(ansiRe.ReplaceAllString(l, ""), "acme/r deploy") {
			head = i
		}
	}
	if head == -1 {
		t.Fatalf("no case head for %q in %d lines", "acme/r deploy", len(lines))
	}
	if head != len(lines)-1 {
		t.Errorf("the options-only case's head at %d is not the last of %d case lines: %q", head, len(lines), ansiRe.ReplaceAllString(lines[head+1], ""))
	}

	// No digit claimed: "1" is not an option's button. It keeps its tab
	// meaning, flashes nothing (that hint is for cases with actions), and
	// asks the hub for nothing.
	if cmd := planKey(m, "1"); cmd != nil {
		t.Error("1 carried a command although the decision offers only options")
	}
	if m.planMode {
		t.Error("1 didn't keep its tab meaning: options are not keybinds")
	}
	if m.statusMsg != "" {
		t.Errorf("1 flashed %q, want nothing: an options-only case asks for no PR", m.statusMsg)
	}
	for _, call := range fake.Calls {
		if strings.HasPrefix(call, "ExecuteCaseAction") {
			t.Errorf("1 ran %q although options are not executable", call)
		}
	}
}

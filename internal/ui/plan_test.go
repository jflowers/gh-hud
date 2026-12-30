package ui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/model"
)

// planTestUI puts a hub serving snap into the model the plan-tab tests
// use, at the size they use, and hands back its fake and a key presser:
// press("p") shows the Plan tab.
func planTestUI(snap hub.Snapshot) (*Model, *hubtest.Fake, func(string)) {
	fake := &hubtest.Fake{}
	fake.SetSnap(snap)
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30
	return m, fake, func(k string) { m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
}

// planViewOfEpic presses p on a hub serving epics and returns the Plan
// tab it renders, ANSI stripped — for the tests that only read it.
func planViewOfEpic(t *testing.T, epics ...epic.Epic) string {
	t.Helper()
	m, _, key := planTestUI(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{}, Epics: epics})
	key("p")
	return ansiRe.ReplaceAllString(m.View(), "")
}

func TestPlanViewQueueAndReorder(t *testing.T) {
	pr := func(num int, title string) model.Item {
		return model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: num, Title: title,
			URL: fmt.Sprint("u", num)}
	}
	conflict, a, b := pr(1, "conflicted change"), pr(2, "first queued"), pr(3, "second queued")
	fake := &hubtest.Fake{}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true,
		Res: &model.FetchResult{Items: []model.Item{conflict, a, b}},
		Plan: []dispatch.PlanRow{
			{Item: a, Task: dispatch.TaskReview, Queued: 1, Note: "next free slot"},
			{Item: b, Task: dispatch.TaskReview, Queued: 2, Note: "next free slot"},
			{Item: conflict, Task: dispatch.TaskRebase, Stage: dispatch.Stage{Kind: dispatch.StageNext, Task: dispatch.TaskRebase}},
		},
	})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30

	key := func(k string) {
		var msg tea.KeyMsg
		if len(k) == 1 {
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		} else {
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		}
		m.handleKey(msg)
	}
	key("p")
	if !m.planMode {
		t.Fatal("p didn't open the plan")
	}
	view := ansiRe.ReplaceAllString(m.View(), "")
	for _, want := range []string{"your queue", "auto, next", "first queued", "second queued", "conflicted change", "Plan 3"} {
		if !strings.Contains(view, want) {
			t.Errorf("plan view missing %q:\n%s", want, view)
		}
	}
	if strings.Index(view, "first queued") > strings.Index(view, "second queued") ||
		strings.Index(view, "second queued") > strings.Index(view, "conflicted change") {
		t.Errorf("order wrong:\n%s", view)
	}

	// Move the second queued task up, then unqueue it: the hub gets each
	// change by task and ref, and the selection follows the moved row.
	key("j")
	key("K")
	if m.planSel != 0 {
		t.Errorf("after K: sel %d, want 0", m.planSel)
	}
	key("x")
	// + on the auto row queues its task, by the item's URL.
	fake.Pos = 3
	key("G")
	key("+")
	if m.planSel != 2 {
		t.Errorf("after +: sel %d, want 2", m.planSel)
	}
	want := []string{
		"MoveQueued review acme/r#3 -1",
		"Unqueue review acme/r#2",
		"Enqueue rebase u1",
	}
	if !slices.Equal(fake.Calls, want) {
		t.Errorf("calls = %q\nwant    %q", fake.Calls, want)
	}
	key("esc")
	if m.planMode {
		t.Error("esc didn't close the plan")
	}
}

func TestPlanQueueErrorFlashes(t *testing.T) {
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 1, URL: "u1"}
	fake := &hubtest.Fake{Err: errors.New("gh-hud pid 42 owns dispatch")}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{Items: []model.Item{it}},
		Plan: []dispatch.PlanRow{{Item: it, Task: dispatch.TaskCI, Stage: dispatch.Stage{Kind: dispatch.StageNext}}}})
	m := New(config.Default(), fake)
	m.width, m.height = 120, 30
	pressKey(t, m, "p")
	pressKey(t, m, "+")
	if !strings.Contains(m.statusMsg, "can't queue: gh-hud pid 42 owns dispatch") {
		t.Errorf("status = %q", m.statusMsg)
	}
}

func TestPlanRefKeepsNumber(t *testing.T) {
	it := model.Item{Kind: model.KindPR, Repo: "unbound-force/unbound-force", Num: 1006}
	if got := planRef(it, 30); got != "uf/unbound-force#1006" {
		t.Errorf("planRef = %q", got)
	}
	it.Repo = "a-very-long-organisation/an-even-longer-repository-name"
	if got := planRef(it, 20); !strings.HasSuffix(got, "#1006") || width(got) > 20 {
		t.Errorf("planRef = %q", got)
	}
}

func TestPlanShowsCasesAndSettlesProposals(t *testing.T) {
	a := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 1, Title: "feat: one", URL: "u1"}
	fake := &hubtest.Fake{}
	prop := &dispatch.Proposal{ID: "p1", Status: dispatch.ProposalPending,
		Decision: dispatch.Decision{Case: "shared_failure|acme/r|OSV", Kind: dispatch.DecideLinkFix, FixPR: 9, Summary: "#9 bumps the dependency"}}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true,
		Res: &model.FetchResult{Items: []model.Item{a}},
		Plan: []dispatch.PlanRow{{Item: a, Task: dispatch.TaskCI,
			Stage: dispatch.Stage{Kind: dispatch.StageNeedsYou, Task: dispatch.TaskCI, Reason: "approve: fix in #9?"}}},
		Cases: []dispatch.Case{
			{ID: "shared_failure|acme/r|OSV", Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "OSV",
				CaseFacts: dispatch.CaseFacts{PRs: []int{1, 2}, OnBase: true}, Proposal: prop},
			{ID: "shared_failure|acme/r|Lint", Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "Lint",
				CaseFacts: dispatch.CaseFacts{PRs: []int{3, 4}}, Supervising: true},
		},
	})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30
	key := func(k string) { m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
	key("p")
	view := ansiRe.ReplaceAllString(m.View(), "")
	for _, want := range []string{"cases", "acme/r OSV  2 PRs, main too", "supervisor proposes fix in #9: Y approve · N reject",
		"#9 bumps the dependency", "acme/r Lint  2 PRs", "supervisor looking", "Y approve"} {
		if !strings.Contains(view, want) {
			t.Errorf("plan view missing %q:\n%s", want, view)
		}
	}
	key("Y")
	if fake.Called("ApproveProposal p1") != 1 {
		t.Error("Y didn't approve p1")
	}
	key("N")
	if fake.Called("RejectProposal p1") != 1 {
		t.Error("N didn't reject p1")
	}
}

func TestPlanShowsEpicsAndApproves(t *testing.T) {
	nodes := []epic.Node{
		{Ref: "acme/app#101", Title: "first", State: epic.NodeDone},
		{Ref: "acme/app#103", Title: "third", State: epic.NodeWaiting, Note: "waits on #102"},
		{Ref: "acme/app#102", Title: "second", State: epic.NodeReady},
		{Ref: "acme/lib#5", Title: "lib piece", State: epic.NodeGated, Note: "a person signs off"},
	}
	fake := &hubtest.Fake{}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{},
		Epics: []epic.Epic{{Ref: "acme/app#100", Title: "The epic", State: epic.StatePlanned,
			Plan: &epic.Plan{ID: "p7", Sources: []string{"prose"}, Nodes: nodes}}}})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30
	key := func(k string) { m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
	key("p")
	view := ansiRe.ReplaceAllString(m.View(), "")
	for _, want := range []string{"epics", "acme/app#100  The epic", "plan waits for you: E approves · 1/4 done, 1 ready",
		"● #102 second", "⏸ lib#5 lib piece  · a person signs off", "◌ #103 third", "E approve epic plan"} {
		if !strings.Contains(view, want) {
			t.Errorf("plan view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "#101 first") {
		t.Error("done pieces are listed")
	}
	if strings.Index(view, "#102 second") > strings.Index(view, "#103 third") {
		t.Error("ready pieces don't come first")
	}
	key("E")
	if fake.Called("ApproveEpic acme/app#100 p7") != 1 {
		t.Error("E didn't approve the plan")
	}
}

// gh-hud#22: a finished epic shows the summary it closes with; D arms,
// a second D finishes it with the plan shown.
func TestPlanFinishesAnEpic(t *testing.T) {
	done := time.Now()
	m, fake, key := planTestUI(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{},
		Epics: []epic.Epic{{Ref: "acme/app#100", Title: "The epic", State: epic.StateApproved, ApprovedPlan: "p7",
			Complete: &done, Summary: "**Epic finished.** All 1 pieces of plan `p7` are closed: 1 done.\n\nDone:\n- #101 first (PR #9)\n",
			Plan: &epic.Plan{ID: "p7", Nodes: []epic.Node{{Ref: "acme/app#101", Title: "first", State: epic.NodeDone}}}}}})
	key("p")
	view := ansiRe.ReplaceAllString(m.View(), "")
	for _, want := range []string{"every piece finished: D posts the summary and closes it · 1/1 done",
		"closes with this comment, posted as you:", "- #101 first (PR #9)", "D finish epic"} {
		if !strings.Contains(view, want) {
			t.Errorf("plan view missing %q:\n%s", want, view)
		}
	}
	key("D")
	if fake.Called("FinishEpic acme/app#100 p7") != 0 {
		t.Fatal("one D finished the epic")
	}
	key("D")
	if fake.Called("FinishEpic acme/app#100 p7") != 1 {
		t.Error("D twice didn't finish the epic")
	}
}

func TestEpicStatusHeld(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	e := epic.Epic{State: epic.StateApproved, Held: "hold", Plan: &epic.Plan{Nodes: []epic.Node{{State: epic.NodeReady}}}}
	if s, c := epicStatus(e, now); s != "held by the hold label: nothing starts · 0/1 done, 1 ready, 0 in progress" || c != cOrange {
		t.Errorf("epicStatus = %q", s)
	}
}

// An epic whose pieces are done and that waits on its outcome says what
// it waits on, and for how long once the wait has a clock.
func TestEpicStatusWaitsOn(t *testing.T) {
	t.Run("clock known", func(t *testing.T) {
		// Both ends of the wait are fixed, so the rendered "for 2h" is a
		// constant the test asserts, not a race with the wall clock.
		now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		since := now.Add(-2 * time.Hour)
		e := epic.Epic{State: epic.StateApproved, Wait: epic.Wait{WaitsOn: "a release of acme/app", WaitingSince: &since},
			Plan: &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#101", Title: "first", State: epic.NodeDone}}}}
		if s, c := epicStatus(e, now); s != "pieces done · waiting on a release of acme/app for 2h · 1/1 done, 0 ready, 0 in progress" || c != cOrange {
			t.Errorf("epicStatus = %q", s)
		}
	})
	t.Run("no clock yet", func(t *testing.T) {
		now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
		e := epic.Epic{State: epic.StateApproved, Wait: epic.Wait{WaitsOn: "a release of acme/app"},
			Plan: &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#101", Title: "first", State: epic.NodeDone}}}}
		if s, c := epicStatus(e, now); s != "pieces done · waiting on a release of acme/app · 1/1 done, 0 ready, 0 in progress" || c != cOrange {
			t.Errorf("epicStatus = %q", s)
		}
	})
}

func TestPlanEpicRowStatus(t *testing.T) {
	row := dispatch.PlanRow{Item: model.Item{Kind: model.KindIssue, Repo: "acme/app", Num: 2}, Task: dispatch.TaskIssue,
		Stage: dispatch.Stage{Kind: dispatch.StageNext, Task: dispatch.TaskIssue}, Epic: "acme/app#100"}
	if s, _ := planStatus(row); s != "next free slot · epic acme/app#100" {
		t.Error(s)
	}
	row.Stage = dispatch.Stage{Kind: dispatch.StageWait, Reason: "epic: 2 active (max 2)"}
	if s, _ := planStatus(row); s != "epic: 2 active (max 2)" {
		t.Error(s)
	}
}

func TestPlanClearsAGate(t *testing.T) {
	gate := dispatch.PlanRow{Item: model.Item{Kind: model.KindIssue, Repo: "acme/lib", Num: 5}, Task: dispatch.TaskIssue,
		Stage: dispatch.Stage{Kind: dispatch.StageNeedsYou, Task: dispatch.TaskIssue, Reason: "gate: a person signs off"}, Epic: "acme/app#100"}
	fake := &hubtest.Fake{}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{}, Plan: []dispatch.PlanRow{gate}})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30
	key := func(k string) { m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
	key("p")
	if view := ansiRe.ReplaceAllString(m.View(), ""); !strings.Contains(view, "C clear gate") {
		t.Errorf("no C chip:\n%s", view)
	}
	key("C")
	if fake.Called("ClearEpicGate acme/app#100 acme/lib#5") != 1 {
		t.Error("C didn't clear the gate")
	}
}

// gh-hud#180: drafted review replies show in full under the comment each
// answers, and Y posts them.
func TestPlanShowsDraftedReplies(t *testing.T) {
	a := model.Item{Kind: model.KindPR, Cats: model.CatMy, Repo: "acme/r", Num: 12, Title: "feat: cache", URL: "u12"}
	fake := &hubtest.Fake{}
	prop := &dispatch.Proposal{ID: "p2", Status: dispatch.ProposalPending,
		Decision: dispatch.Decision{Case: "review_reply|acme/r|#12", Kind: dispatch.DecideAnswer, Summary: "Answered the LRU question.",
			Replies: []dispatch.Reply{{Thread: "PRRT_1", Path: "index/cache.go", Line: 42, Author: "alice",
				Quote: "Why a map and not an LRU here?", Body: "The index is rebuilt per run, so it never outgrows memory."}}}}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true,
		Res: &model.FetchResult{Items: []model.Item{a}},
		Plan: []dispatch.PlanRow{{Item: a, Task: dispatch.TaskFeedback,
			Stage: dispatch.Stage{Kind: dispatch.StageNeedsYou, Task: dispatch.TaskFeedback, Reason: "approve 1 drafted reply?"}}},
		Cases: []dispatch.Case{{ID: "review_reply|acme/r|#12", Kind: dispatch.CaseReviewReply, Repo: "acme/r", PR: 12,
			// The stamp the hub composes: the PR's head and its waiting
			// threads' last comments — opaque here, but shaped like the
			// real thing so the fixture doesn't outlive its format.
			CaseFacts: dispatch.CaseFacts{PRs: []int{12}, Stamp: strings.Repeat("a", 40) + "|PRRT_1:IC_1"}, Proposal: prop}},
	})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30
	key := func(k string) { m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
	key("p")
	view := ansiRe.ReplaceAllString(m.View(), "")
	for _, want := range []string{"✎ acme/r#12 review threads", "supervisor drafted 1 reply: Y post as you · N reject",
		"index/cache.go:42  @alice: Why a map and not an LRU here?", "→ The index is rebuilt per run, so it never outgrows memory."} {
		if !strings.Contains(view, want) {
			t.Errorf("plan view missing %q:\n%s", want, view)
		}
	}
	key("Y")
	if fake.Called("ApproveProposal p2") != 1 {
		t.Error("Y didn't approve p2")
	}
}

// gh-hud#22: an epic whose run budget is spent says so, and E approves it
// again.
func TestPlanEpicRunBudgetSpent(t *testing.T) {
	approved := time.Now().Add(-time.Hour)
	m, fake, key := planTestUI(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{},
		Epics: []epic.Epic{{Ref: "acme/app#100", Title: "The epic", State: epic.StateApproved, ApprovedPlan: "p7", Approved: &approved,
			Runs: 20, RunBudget: 20,
			Plan: &epic.Plan{ID: "p7", Nodes: []epic.Node{{Ref: "acme/app#101", Title: "first", State: epic.NodeReady}}}}}})
	key("p")
	view := ansiRe.ReplaceAllString(m.View(), "")
	if !strings.Contains(view, "run budget spent (20/20 runs): E approves 20 more") {
		t.Errorf("plan view:\n%s", view)
	}
	key("E")
	if fake.Called("ApproveEpic acme/app#100 p7") != 1 {
		t.Error("E didn't approve the epic again")
	}
}

// gh-hud#22: a change the supervisor proposes to a plan shows under its
// epic, and Y approves it.
func TestPlanShowsReplans(t *testing.T) {
	approved := time.Now().Add(-time.Hour)
	fake := &hubtest.Fake{}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{},
		Epics: []epic.Epic{{Ref: "acme/app#100", Title: "The epic", State: epic.StateApproved, ApprovedPlan: "p7", Approved: &approved,
			Plan: &epic.Plan{ID: "p7", Nodes: []epic.Node{{Ref: "acme/app#101", Title: "first", State: epic.NodeReady}}},
			Replans: []epic.Replan{
				{ID: "r1", Kind: epic.ReplanDrop, Piece: "acme/app#101", Why: "PR #9 did it.", Status: epic.ReplanPending},
				{ID: "r0", Kind: epic.ReplanFollowUp, Piece: "acme/app#101", Title: "old", Why: "x", Status: epic.ReplanRejected},
			}}}})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30
	key := func(k string) { m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
	key("p")
	view := ansiRe.ReplaceAllString(m.View(), "")
	if !strings.Contains(view, "? supervisor proposes: drop #101 (close it as not planned): Y approve · N reject") || !strings.Contains(view, "PR #9 did it.") || strings.Contains(view, `"old"`) {
		t.Errorf("plan view:\n%s", view)
	}
	key("Y")
	if fake.Called("ApproveProposal r1") != 1 {
		t.Error("Y didn't approve r1")
	}
}

// epic-pipeline-routing FR-008: the Plan tab names the pipeline an
// epic's pieces run under and why it was chosen — label, org or
// default — under the epic's head line.
func TestUIEpicPipelineReason(t *testing.T) {
	approved := time.Now().Add(-time.Hour)
	view := planViewOfEpic(t, epic.Epic{Ref: "acme/api#42", Title: "Lean epic", State: epic.StateApproved, ApprovedPlan: "p3", Approved: &approved,
		Pipeline: "lean-build", PipelineReason: "label:lean → lean-build",
		Plan: &epic.Plan{ID: "p3", Nodes: []epic.Node{{Ref: "acme/api#43", Title: "the piece", State: epic.NodeRunning}}}})
	if !strings.Contains(view, "pipeline lean-build (label:lean → lean-build)") {
		t.Errorf("plan view:\n%s", view)
	}
}

// epic-pipeline-routing FR-008: each row that carries a pipeline choice
// shows it — the same "pipeline <name> (<reason>)" the epic's head line
// shows — on a dim line under the row, at every stage: next, waiting and
// needs-you. A row with no choice gets no line.
func TestUIRowPipelineReason(t *testing.T) {
	iss := func(num int, title string) model.Item {
		return model.Item{Kind: model.KindIssue, Repo: "acme/app", Num: num, Title: title, URL: fmt.Sprintf("u%d", num)}
	}
	plain := iss(4, "plain row")
	rows := []dispatch.PlanRow{
		{Item: iss(1, "runs next"), Task: dispatch.TaskIssue, Stage: dispatch.Stage{Kind: dispatch.StageNext, Task: dispatch.TaskIssue},
			Pipeline: "lean-build", PipelineReason: "org:acme → lean-build"},
		{Item: iss(2, "waits on labels"), Task: dispatch.TaskIssue, Stage: dispatch.Stage{Kind: dispatch.StageWait, Task: dispatch.TaskIssue, Reason: "epic: 1 active (max 1)"},
			Pipeline: "full-build", PipelineReason: "label:full → full-build"},
		{Item: iss(3, "triage answer"), Task: dispatch.TaskIssue,
			Stage:    dispatch.Stage{Kind: dispatch.StageNeedsYou, Task: dispatch.TaskIssue, Reason: "epic: fullsend's triage asked for information"},
			Pipeline: "full-build", PipelineReason: "label:full → full-build"},
		{Item: plain, Task: dispatch.TaskReview, Stage: dispatch.Stage{Kind: dispatch.StageNext, Task: dispatch.TaskReview}},
	}
	m, _, press := planTestUI(hub.Snapshot{Seq: 1, Dispatch: true,
		Res:  &model.FetchResult{Items: []model.Item{rows[0].Item, rows[1].Item, rows[2].Item, plain}},
		Plan: rows})
	press("p")
	view := ansiRe.ReplaceAllString(m.View(), "")
	lines := strings.Split(view, "\n")
	under := func(title, want string) {
		t.Helper()
		for i, l := range lines {
			if strings.Contains(l, title) {
				if i+1 >= len(lines) || strings.TrimSpace(lines[i+1]) != want {
					t.Errorf("line under %q = %q, want %q", title, strings.TrimSpace(lines[i+1]), want)
				}
				return
			}
		}
		t.Errorf("no row %q in plan view:\n%s", title, view)
	}
	under("runs next", "pipeline lean-build (org:acme → lean-build)")
	under("waits on labels", "pipeline full-build (label:full → full-build)")
	under("triage answer", "pipeline full-build (label:full → full-build)")
	if n := strings.Count(view, "pipeline "); n != 3 {
		t.Errorf("pipeline lines = %d:\n%s", n, view)
	}
}

// The Plan tab's epic rows: an epic still reading its plan renders its head
// and nothing under it, a proposed follow-up piece shows under its epic, and
// an epic with more open pieces than epicShown lists six then counts the
// rest, each piece's areas on its line.
func TestPlanEpicShowsOpenPieces(t *testing.T) {
	approved := time.Now().Add(-time.Hour)
	nodes := make([]epic.Node, 7)
	for i := range nodes {
		nodes[i] = epic.Node{Ref: fmt.Sprintf("acme/app#%d", 100+i), Title: fmt.Sprintf("piece %d", i), State: epic.NodeWaiting}
	}
	nodes[0].Area = []string{"ui", "api"}
	view := planViewOfEpic(t,
		epic.Epic{Ref: "acme/app#300", Title: "still reading", State: epic.StateReading},
		epic.Epic{Ref: "acme/app#100", Title: "many pieces", State: epic.StateApproved, ApprovedPlan: "p1", Approved: &approved,
			Replans: []epic.Replan{{ID: "r2", Kind: epic.ReplanFollowUp, Piece: "acme/app#102", Title: "the follow-up", Why: "PR #9 did it.", Status: epic.ReplanPending}},
			Plan:    &epic.Plan{ID: "p1", Nodes: nodes}})
	for _, want := range []string{
		"still reading", "reading the plan…",
		`? supervisor proposes: new piece "the follow-up", from #102: Y approve · N reject`,
		"PR #9 did it.",
		"piece 0  [ui, api]",
		"#105", "+1 more (gh-hud epic list)",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("plan view missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "#106") {
		t.Errorf("a piece past epicShown listed:\n%s", view)
	}
}

// epic-pipeline-routing FR-008: the helper's guard keeps an epic with no
// pipeline choice silent — no "pipeline  ()" line for an epic whose choice
// failed, or whose labels no check has confirmed.
func TestEpicPipelineLines_ChoiceAndNoChoice(t *testing.T) {
	cases := []struct {
		name string
		e    epic.Epic
		want string
	}{
		{name: "chosen by label", e: epic.Epic{Pipeline: "lean-build", PipelineReason: "label:lean → lean-build"},
			want: "      pipeline lean-build (label:lean → lean-build)"},
		{name: "no choice", e: epic.Epic{}, want: ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := ansiRe.ReplaceAllString(strings.Join(epicPipelineLines(c.e, 80), "\n"), "")
			if got != c.want {
				t.Errorf("epicPipelineLines(%+v, 80) rendered %q, want %q", c.e, got, c.want)
			}
		})
	}
}

// TestPlanCaseCardNamesActionPRNumbers (#322, T018/FR-016): a case card
// names the PRs its decision's actions carry — "#N" beside the count —
// so the owner sees scope before tapping; a case whose decision carries
// no actions keeps the count-only line it always showed (FR-003, SC-004).
func TestPlanCaseCardNamesActionPRNumbers(t *testing.T) {
	fake := &hubtest.Fake{}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{},
		Cases: []dispatch.Case{
			{ID: "shared_failure|acme/r|ci", Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "ci",
				CaseFacts: dispatch.CaseFacts{PRs: []int{1, 2}, OnBase: true},
				Decision: &dispatch.Decision{Case: "shared_failure|acme/r|ci", Kind: dispatch.DecideEscalate,
					Summary: "ci fails the same way on main and both PRs",
					Options: []string{"Re-run ci run 42", "Post /ok-to-test on #1"},
					Actions: []dispatch.CaseAction{
						{Kind: dispatch.CaseActionRerunWorkflow, Label: "Re-run ci (linux)", Repo: "acme/r", RunID: 42, PRNumbers: []int64{1, 2}, Check: "ci"},
						{Kind: dispatch.CaseActionPostComment, Label: "Post /ok-to-test", Repo: "acme/r", PRNumbers: []int64{1}, Comment: "/ok-to-test"},
					},
					By: "hud-supervisor"}},
			{ID: "shared_failure|acme/r|Lint", Kind: dispatch.CaseSharedFailure, Repo: "acme/r", Check: "Lint",
				CaseFacts: dispatch.CaseFacts{PRs: []int{2}},
				Decision: &dispatch.Decision{Case: "shared_failure|acme/r|Lint", Kind: dispatch.DecideEscalate,
					Summary: "needs a hand", Options: []string{"Re-run Lint"}}},
		}})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 30
	key := func(k string) { m.handleKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
	key("p")
	view := ansiRe.ReplaceAllString(m.View(), "")
	// Both actions' PRs appear, once each: pr_numbers [1,2] and [1] name
	// #1 and #2 (FR-016).
	if !strings.Contains(view, "acme/r ci  2 PRs (#1, #2), main too") {
		t.Errorf("plan view missing the ci card's PR numbers:\n%s", view)
	}
	// The options-only decision keeps the old count, with no invented
	// scope (SC-004).
	if !strings.Contains(view, "acme/r Lint  1 PRs") || strings.Contains(view, "acme/r Lint  1 PRs (") {
		t.Errorf("plan view's actions-less card changed its line:\n%s", view)
	}
}

// A case left to you says how the supervisor's last answer ended.
func TestCaseStatusSaysWhyItNeedsYou(t *testing.T) {
	c := dispatch.Case{Kind: dispatch.CaseReviewReply, Repo: "acme/r", PR: 7}
	if got, _ := caseStatus(c); got != "needs you" {
		t.Errorf("no note: %q", got)
	}
	c.Note = "no replies drafted:\nneeds a code change"
	if got, _ := caseStatus(c); got != "needs you: no replies drafted: needs a code change" {
		t.Errorf("with a note: %q", got)
	}
}

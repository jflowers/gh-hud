package dispatch

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
)

const coderHead = "c0ffee0000000000000000000000000000000000"

// coderPR is fullsend's coder bot's PR 40 in acme/app, assigned to you.
func coderPR(mod func(*model.Item)) model.Item {
	it := model.Item{Kind: model.KindPR, Cats: model.CatRQ | model.CatQueue, Repo: "acme/app", Num: 40, URL: "https://github.com/acme/app/pull/40",
		Title: "fix: piece b", Author: "fullsend-ai-coder", AuthorBot: true, HeadOID: coderHead, NodeID: "PR_40",
		UpdatedAt: time.Now().Add(-time.Hour), Merge: " "}
	if mod != nil {
		mod(&it)
	}
	return it
}

// A conflict on fullsend's PR is answered by /fs-fix, not a rebase agent:
// once per head, then it waits for the fix, then it's yours.
func TestFullsendFixByRule(t *testing.T) {
	d, g := fullsendDispatcher(t)
	conflict := coderPR(func(it *model.Item) { it.Merge = "⚠️" })
	if st := d.Stage(conflict, nil); st.Kind != StageNext || st.Task != TaskRebase || st.Reason != "/fs-fix fix merge conflicts" {
		t.Fatalf("stage = %+v", st)
	}
	msgs := d.AutoDispatch(context.Background(), []model.Item{conflict})
	if len(msgs) != 1 || msgs[0] != "auto rebase acme/app#40 → fullsend" {
		t.Fatalf("msgs = %v", msgs)
	}
	if len(g.bodies) != 1 || g.bodies[0] != "/fs-fix fix merge conflicts" || g.ids[0] != "PR_40" {
		t.Fatalf("posted %v on %v", g.bodies, g.ids)
	}
	if h := d.CommentHistory(); len(h) != 1 || h[0].Name != "fs-fix" || h[0].Ref != "acme/app#40" {
		t.Errorf("history = %+v", h)
	}
	if st := d.Stage(conflict, nil); st.Kind != StageWait || !strings.Contains(st.Reason, "fullsend is on it") {
		t.Errorf("after the post: %+v", st)
	}
	if msgs := d.AutoDispatch(context.Background(), []model.Item{conflict}); len(msgs) != 0 || len(g.bodies) != 1 {
		t.Errorf("posted again on the same head: %v", msgs)
	}
	// An hour on, the head hasn't moved: yours.
	d.mu.Lock()
	d.fixes[0].At = time.Now().Add(-2 * time.Hour)
	d.mu.Unlock()
	if st := d.Stage(conflict, nil); st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, "fullsend's /fs-fix left the PR at c0ffee00; auto retries it once at ") {
		t.Errorf("after the wait: %+v", st)
	}
	// A new head gets a new post, up to the rounds.
	d.mu.Lock()
	d.fixes = append(d.fixes, fixPost{Ref: "acme/app#40", Task: TaskCI, Head: "h2"}, fixPost{Ref: "acme/app#40", Task: TaskRebase, Head: "h3"})
	d.mu.Unlock()
	moved := coderPR(func(it *model.Item) { it.Merge, it.HeadOID = "⚠️", "d00d000000000000000000000000000000000000" })
	if st := d.Stage(moved, nil); st.Kind != StageNeedsYou || st.Reason != "3 /fs-fix posts on this PR; it's yours now" {
		t.Errorf("after the rounds: %+v", st)
	}
}

// A red required check names the checks; nothing posts while fullsend's
// fix agent answers its own review; the feedback step is fullsend's.
func TestFullsendFixStages(t *testing.T) {
	d, _ := fullsendDispatcher(t)
	red := coderPR(func(it *model.Item) {
		it.CI, it.ChecksRequired, it.RequiredFails = model.CIFail, true, []string{"test", "lint"}
	})
	st := d.Stage(red, nil)
	if st.Kind != StageNext || st.Task != TaskCI || !strings.Contains(st.Reason, "/fs-fix the required checks fail on c0ffee00: test, lint") {
		t.Errorf("red: %+v", st)
	}
	looping := red
	looping.Reviews = []model.Review{{Author: "fullsend-ai-review", State: "CHANGES_REQUESTED", Commit: coderHead}}
	if st := d.Stage(looping, nil); st.Kind != StageWait || !strings.HasPrefix(st.Reason, "fullsend: fullsend's fix agent") {
		t.Errorf("fix loop live: %+v", st)
	}
	if st := d.fixStage(red, Stage{Kind: StageNext, Task: TaskFeedback}); st.Kind != StageWait || st.Reason != fullsendOwnsWhy {
		t.Errorf("feedback: %+v", st)
	}
	if ins := fixInstruction(TaskCI, red); !strings.Contains(ins, "say so instead of changing code") {
		t.Errorf("instruction = %q", ins)
	}
}

// fullsendCaseDispatcher has an approved epic whose piece acme/app#2 has
// PR 40 open, and a supervisor.
func fullsendCaseDispatcher(t *testing.T, mode string) (*Dispatcher, *commentGitHub) {
	t.Helper()
	d, g := fullsendDispatcher(t)
	d.opts.Supervisor = config.SupervisorConfig{Enabled: true, Mode: mode}
	piece := node(2, epic.NodeInProgress)
	piece.PR = 40
	withEpic(d, time.Now().Add(-time.Hour), piece)
	return d, g
}

// needs-human on an epic piece's PR opens a fullsend_pr case; a command
// the supervisor proposes waits for you and posts on approval.
func TestFullsendCase(t *testing.T) {
	d, g := fullsendCaseDispatcher(t, "propose")
	stuck := coderPR(func(it *model.Item) { it.Labels = []string{"needs-human"}; it.Merge = "⚠️" })
	d.updateTrain([]model.Item{stuck})
	cs := d.Cases()
	if len(cs) != 1 || cs[0].Kind != CaseFullsend || cs[0].Check != "needs-human" || cs[0].PR != 40 || cs[0].Stamp != coderHead+"|needs-human" {
		t.Fatalf("cases = %+v", cs)
	}
	// The case outranks the conflict: no /fs-fix by rule while it's open.
	if st := d.Stage(stuck, nil); st.Kind != StageNeedsYou || st.Reason != "fullsend waits for a maintainer (needs-human)" {
		t.Errorf("open case: %+v", st)
	}
	brief := fullsendBrief(cs[0], stuck, "acme/app#100", 1, "")
	for _, want := range []string{
		"a piece of the epic\nacme/app#100",
		"3. dispatch review: start gh-hud's uf review on the PR",
		`{"kind": "dispatch", "task": "review", "summary": "<why>"}`,
		"A dispatch runs at once (no approval needed",
	} {
		if !strings.Contains(brief, want) {
			t.Errorf("brief lacks %q", want)
		}
	}

	dec, err := caseAnswer{Kind: "command", Command: "fs-fix", Instruction: "drop the retry in sync.go:40", Summary: "the loop keeps retrying"}.decision(cs[0])
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.proposals = append(d.proposals, Proposal{ID: "p1", Decision: dec, Status: ProposalPending, Created: time.Now()})
	d.resupLocked()
	d.mu.Unlock()
	if st := d.Stage(stuck, nil); st.Kind != StageNeedsYou || st.Reason != "approve: /fs-fix drop the retry in sync.go:40?" {
		t.Errorf("pending: %+v", st)
	}
	if err := d.Approve("p1"); err != nil {
		t.Fatal(err)
	}
	if len(g.bodies) != 1 || g.bodies[0] != "/fs-fix drop the retry in sync.go:40" {
		t.Fatalf("posted %v", g.bodies)
	}
	if h := d.CommentHistory(); len(h) != 1 || h[0].Epic != "acme/app#100" {
		t.Errorf("history = %+v", h)
	}
	if st := d.Stage(stuck, nil); st.Kind != StageWait || st.Reason != "posted /fs-fix drop the retry in sync.go:40; fullsend is on it" {
		t.Errorf("after approval: %+v", st)
	}

	// A new head is a new case: the old answer isn't posted over it.
	moved := stuck
	moved.HeadOID = "d00d000000000000000000000000000000000000"
	d.updateTrain([]model.Item{moved})
	if err := d.postCaseCommand(context.Background(), dec); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Errorf("stale post: %v", err)
	}
}

// Only an epic piece's PR opens a case, and only with a supervisor.
func TestFullsendCaseScope(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "propose")
	other := coderPR(func(it *model.Item) { it.Num, it.Labels = 41, []string{"requires-manual-review"} })
	d.updateTrain([]model.Item{other})
	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("a PR that isn't a piece's: %+v", cs)
	}
	d.opts.Supervisor.Enabled = false
	d.updateTrain([]model.Item{coderPR(func(it *model.Item) { it.Labels = []string{"needs-human"} })})
	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("without a supervisor: %+v", cs)
	}
}

// A dispatch answer starts the owner's own review agent on the case's PR at
// once: no approval step. The guards refuse a closed case, a moved head, a
// PR gone from the latest refresh, and any task but review.
func TestFullsendCaseDispatchGuards(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "propose")
	ctx := context.Background()
	hand := Decision{Case: fullsendCaseID("acme/app", 40), Kind: DecideDispatch, Command: "review",
		Facts: CaseFacts{Stamp: coderHead + "|needs-human"}}
	if err := d.dispatchForCase(ctx, hand); err == nil || err.Error() != "no refresh yet" {
		t.Fatalf("no refresh: %v", err)
	}
	stuck := coderPR(func(it *model.Item) { it.Labels = []string{"needs-human"}; it.Merge = "⚠️" })
	d.updateTrain([]model.Item{stuck})
	cs := d.Cases()
	if len(cs) != 1 {
		t.Fatalf("cases = %+v", cs)
	}
	dec, err := caseAnswer{Kind: "dispatch", Task: "review", Summary: "s"}.decision(cs[0])
	if err != nil {
		t.Fatal(err)
	}
	// The case gone from the map is a closed case.
	d.updateTrain([]model.Item{coderPR(nil)})
	if err := d.dispatchForCase(ctx, dec); err == nil || !strings.Contains(err.Error(), `case "fullsend_pr|acme/app|#40" is closed`) {
		t.Errorf("closed: %v", err)
	}
	// Reopened on the same head: only the task is left to refuse.
	d.updateTrain([]model.Item{stuck})
	rebase := dec
	rebase.Command = "rebase"
	if err := d.dispatchForCase(ctx, rebase); err == nil || !strings.Contains(err.Error(), `dispatch task "rebase" isn't review`) {
		t.Errorf("task: %v", err)
	}
	// The PR dropped out of the latest refresh — only reachable white-box:
	// updateTrain builds the case map and the open map from one item list.
	d.mu.Lock()
	it := d.train.open["acme/app#40"]
	delete(d.train.open, "acme/app#40")
	d.mu.Unlock()
	if err := d.dispatchForCase(ctx, dec); err == nil || !strings.Contains(err.Error(), "the PR isn't in the latest refresh") {
		t.Errorf("refresh: %v", err)
	}
	d.mu.Lock()
	d.train.open["acme/app#40"] = it
	d.mu.Unlock()
	// Happy path: the guards pass and the dispatch runs — on the empty
	// index it finds no target for the PR, which is the proof it ran.
	if err := d.dispatchForCase(ctx, dec); err == nil || !strings.Contains(err.Error(), "no dispatch target for acme/app#40") {
		t.Errorf("dispatch: %v", err)
	}
	// A moved head changes the stamp: the answer was for the old PR.
	moved := stuck
	moved.HeadOID = "d00d000000000000000000000000000000000000"
	d.updateTrain([]model.Item{moved})
	if err := d.dispatchForCase(ctx, dec); err == nil || !strings.Contains(err.Error(), "the PR changed since the supervisor looked") {
		t.Errorf("stale: %v", err)
	}
}

// A dispatch answer from a live run applies at once in propose mode, where
// a command answer would wait for approval; the refusal lands in the note.
func TestFullsendCaseDispatchRun(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "propose")
	f := &fakeSupervisor{answers: [][]byte{answer(map[string]any{"kind": "dispatch", "task": "review", "summary": "only medium findings"})}}
	d.supervisorRun = f.run
	stuck := coderPR(func(it *model.Item) { it.Labels = []string{"needs-human"}; it.Merge = "⚠️" })
	d.updateTrain([]model.Item{stuck})
	if notes := d.superviseRuns(); len(notes) != 1 || notes[0] != "supervisor: looking at acme/app#40 (needs-human)" {
		t.Fatalf("notes = %v", notes)
	}
	p := settled(t, d)
	if p.Status != ProposalRefused || !strings.Contains(p.Note, "no dispatch target for acme/app#40") {
		t.Fatalf("proposal = %+v", p)
	}
	if p.Decision.Kind != DecideDispatch || p.Decision.Command != "review" {
		t.Errorf("decision = %+v", p.Decision)
	}
	if notes := d.superviseRuns(); len(notes) != 1 || !strings.Contains(notes[0], "supervisor's dispatch review on acme/app#40 (needs-human) failed: no dispatch target") {
		t.Errorf("note = %v", notes)
	}
	if st := d.Stage(stuck, nil); st.Kind != StageNeedsYou || !strings.HasPrefix(st.Reason, "needs-human: no dispatch target") {
		t.Errorf("stage: %+v", st)
	}
}

// An applied dispatch shows as the supervisor's dispatched review.
func TestFullsendCaseDispatchApplied(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "propose")
	stuck := coderPR(func(it *model.Item) { it.Labels = []string{"needs-human"}; it.Merge = "⚠️" })
	d.updateTrain([]model.Item{stuck})
	cs := d.Cases()
	if len(cs) != 1 {
		t.Fatalf("cases = %+v", cs)
	}
	dec, err := caseAnswer{Kind: "dispatch", Task: "review", Summary: "only medium findings"}.decision(cs[0])
	if err != nil {
		t.Fatal(err)
	}
	p := Proposal{ID: "p1", Decision: dec, Status: ProposalApplied, Created: time.Now()}
	d.mu.Lock()
	d.proposals = append(d.proposals, p)
	d.resupLocked()
	d.mu.Unlock()
	if st := d.Stage(stuck, nil); st.Kind != StageWait || st.Reason != "dispatched review (supervisor)" {
		t.Errorf("stage = %+v", st)
	}
	if note := proposalNote(p, cs[0]); note != "supervisor dispatched review on acme/app#40 (needs-human): only medium findings" {
		t.Errorf("note = %q", note)
	}
}

// Approving a pending dispatch dispatches it: runFullsendCase never files
// one (it dispatches at once), so the settle arm is the defensive path.
func TestFullsendCaseDispatchSettle(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "propose")
	stuck := coderPR(func(it *model.Item) { it.Labels = []string{"needs-human"}; it.Merge = "⚠️" })
	d.updateTrain([]model.Item{stuck})
	cs := d.Cases()
	if len(cs) != 1 {
		t.Fatalf("cases = %+v", cs)
	}
	dec, err := caseAnswer{Kind: "dispatch", Task: "review", Summary: "s"}.decision(cs[0])
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.proposals = append(d.proposals, Proposal{ID: "p9", Decision: dec, Status: ProposalPending, Created: time.Now()})
	d.resupLocked()
	d.mu.Unlock()
	if err := d.Approve("p9"); err == nil || !strings.Contains(err.Error(), "no dispatch target for acme/app#40") {
		t.Fatalf("approve: %v", err)
	}
	if ps := d.Proposals(); len(ps) != 1 || ps[0].Status != ProposalRefused || !strings.Contains(ps[0].Note, "no dispatch target") {
		t.Errorf("proposals = %+v", ps)
	}
}

func TestCaseAnswer(t *testing.T) {
	review := Case{ID: "fullsend_pr|acme/app|#40", Kind: CaseFullsend, Repo: "acme/app", PR: 40, Check: "requires-manual-review"}
	human := review
	human.Check = "needs-human"
	cases := []struct {
		name string
		c    Case
		a    caseAnswer
		cmd  string
		kind DecisionKind
		err  string
	}{
		{"review", review, caseAnswer{Kind: "command", Command: "fs-review", Summary: "settled"}, "/fs-review", DecideCommand, ""},
		{"review with a slash", review, caseAnswer{Kind: "command", Command: "/fs-review", Summary: "settled"}, "/fs-review", DecideCommand, ""},
		{"bare fix", human, caseAnswer{Kind: "command", Command: "fs-fix", Summary: "s"}, "/fs-fix", DecideCommand, ""},
		{"review on needs-human", human, caseAnswer{Kind: "command", Command: "fs-review", Summary: "s"}, "", "", "only answers requires-manual-review"},
		{"review with text", review, caseAnswer{Kind: "command", Command: "fs-review", Instruction: "x", Summary: "s"}, "", "", "takes no instruction"},
		{"another command", review, caseAnswer{Kind: "command", Command: "ok-to-test", Summary: "s"}, "", "", "isn't fs-review or fs-fix"},
		{"too long", human, caseAnswer{Kind: "command", Command: "fs-fix", Instruction: strings.Repeat("x", 10001), Summary: "s"}, "", "", "up to 10000"},
		{"no summary", human, caseAnswer{Kind: "escalate"}, "", "", "summary is empty"},
		{"escalate", human, caseAnswer{Kind: "escalate", Summary: "a design call", Options: []string{"a", "b"}}, "", DecideEscalate, ""},
		{"dispatch review", review, caseAnswer{Kind: "dispatch", Task: "review", Summary: "protected path needs maintainer review"}, "review", DecideDispatch, ""},
		{"dispatch on needs-human", human, caseAnswer{Kind: "dispatch", Task: "review", Summary: "s"}, "review", DecideDispatch, ""},
		{"dispatch bad task", review, caseAnswer{Kind: "dispatch", Task: "rebase", Summary: "s"}, "", "", "isn't review"},
		{"unknown kind", human, caseAnswer{Kind: "wait", Summary: "s"}, "", "", "isn't command, dispatch or escalate"},
	}
	for _, c := range cases {
		dec, err := c.a.decision(c.c)
		switch {
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err)):
			t.Errorf("%s: err = %v, want %q", c.name, err, c.err)
		case c.err == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.err == "" && dec.Command != c.cmd:
			t.Errorf("%s: command = %q, want %q", c.name, dec.Command, c.cmd)
		case c.err == "" && dec.Kind != c.kind:
			t.Errorf("%s: kind = %q, want %q", c.name, dec.Kind, c.kind)
		}
	}
	if !actsAlone(Decision{Kind: DecideCommand, Command: "/fs-review"}) || actsAlone(Decision{Kind: DecideCommand, Command: "/fs-fix x"}) {
		t.Error("only /fs-review acts alone")
	}
	if actsAlone(Decision{Kind: DecideDispatch, Command: "review"}) {
		t.Error("a dispatch never acts alone")
	}
}

// A fullsend piece whose triage asked for information needs you, rather
// than burn a run on /fs-code.
func TestFullsendPieceTriageHold(t *testing.T) {
	d, _ := fullsendDispatcher(t)
	n := node(2, epic.NodeReady)
	n.Labels, n.LabelsKnown = []string{"needs-info"}, true
	withEpic(d, time.Now().Add(-time.Hour), n)
	r := rowsByRef(d.Plan(nil, nil))["acme/app#2"]
	if r.Stage.Kind != StageNeedsYou || !strings.Contains(r.Stage.Reason, "needs-info") {
		t.Errorf("row = %+v", r.Stage)
	}
}

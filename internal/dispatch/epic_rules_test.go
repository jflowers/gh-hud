package dispatch

import (
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/epic"
)

const structuredBody = "Pieces are the sub-issues.\n\n**Rules for every piece**\n" +
	"- Keep v1 working.\n- Pin v2 exactly, and\n  name it in the PR.\n\n**Order.** Any:\n- not a rule\n\n" +
	epic.StatusOpen + "\n## Rules\n- a progress note, not a rule\n" + epic.StatusClose

var structuredRules = []string{"Keep v1 working.", "Pin v2 exactly, and name it in the PR."}

// structuredEpic enrolls an epic planned from its sub-issues alone, and
// returns it read.
func structuredEpic(t *testing.T, body string) (*Dispatcher, *fakeGitHub, *fakeSupervisor, epic.Epic) {
	t.Helper()
	d, g, f := epicSetup(t)
	g.body, g.subs = body, []string{"acme/app#102", "acme/app#103"}
	if _, err := d.EnrollEpic("acme/app#100"); err != nil {
		t.Fatal(err)
	}
	return d, g, f, epicRead(d)
}

// epicRead waits for the epic work under way and returns the one epic.
func epicRead(d *Dispatcher) epic.Epic {
	d.epicWork.Wait()
	return d.Epics()[0]
}

// An epic planned without the supervisor carries the rules its body writes
// down, and every prompt about a piece states them.
func TestEpicStructuredRules_ReachThePieces(t *testing.T) {
	_, _, f, e := structuredEpic(t, structuredBody)
	if e.State != epic.StatePlanned || e.Plan == nil {
		t.Fatalf("epic = %s %q, want it planned", e.State, e.Error)
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("supervisor calls = %d, want none", n)
	}
	if !slices.Equal(e.Plan.Rules, structuredRules) {
		t.Fatalf("rules = %q, want %q", e.Plan.Rules, structuredRules)
	}
	n := e.Plan.Nodes[0]
	for name, tc := range map[string]struct{ prompt, want string }{
		"plan file": {piecePlan(e, n, ""),
			" The epic's rules, which this change must respect: Keep v1 working; Pin v2 exactly, and name it in the PR.\n"},
		"lean note": {pieceNote(e, n, ""),
			"\n\nThe epic's rules, which this change must respect:\n- Keep v1 working\n- Pin v2 exactly, and name it in the PR"},
	} {
		if !strings.HasSuffix(tc.prompt, tc.want) {
			t.Errorf("%s:\n%s\nwant it to end\n%s", name, tc.prompt, tc.want)
		}
	}
	brief, want := pieceBrief(e, n, Record{}, epic.Report{}),
		"\n## The epic's rules\n- Keep v1 working.\n- Pin v2 exactly, and name it in the PR.\n\n"
	if !strings.Contains(brief, want) {
		t.Errorf("supervisor's brief lacks %q:\n%s", want, brief)
	}
}

// A plan approved before written rules were read has none. It keeps its
// approval until it is read again; the rules then found wait for you,
// because you approved a plan that didn't show them.
func TestEpicStructuredRules_NewRulesAskAgain(t *testing.T) {
	d, _, _, _ := structuredEpic(t, structuredBody)
	const ref = "acme/app#100"
	d.mu.Lock()
	d.epics[0].Plan.Rules = nil
	d.epics[0].Plan.ID = planID(d.epics[0].Plan)
	old := d.epics[0].Plan.ID
	d.mu.Unlock()
	if err := d.ApproveEpic(ref, old); err != nil {
		t.Fatal(err)
	}

	d.checkEpics()
	if e := epicRead(d); e.State != epic.StateApproved || e.Plan.ID != old {
		t.Fatalf("a status check moved the plan: %s, plan %s (was %s)", e.State, e.Plan.ID, old)
	}

	if err := d.RereadEpic(ref); err != nil {
		t.Fatal(err)
	}
	e := epicRead(d)
	if e.State != epic.StatePlanned || e.ApprovedPlan != old || len(d.approvedEpics()) != 0 {
		t.Errorf("state %s, approved plan %s; want it waiting, with %s the last approved", e.State, e.ApprovedPlan, old)
	}
	want := []string{"new rule: " + structuredRules[0], "new rule: " + structuredRules[1]}
	if !slices.Equal(e.Changes, want) {
		t.Errorf("changes = %q, want %q", e.Changes, want)
	}

	if err := d.ApproveEpic(ref, e.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.RereadEpic(ref); err != nil {
		t.Fatal(err)
	}
	if e := epicRead(d); e.State != epic.StateApproved || !slices.Equal(e.Plan.Rules, structuredRules) {
		t.Errorf("read again unchanged: %s %q, want it approved with its rules", e.State, e.Plan.Rules)
	}
}

// Rewording a written rule keeps the approval, as it does for a rule the
// supervisor read.
func TestEpicStructuredRules_RewordKeepsApproval(t *testing.T) {
	d, g, _, e := structuredEpic(t, structuredBody)
	if err := d.ApproveEpic(e.Ref, e.Plan.ID); err != nil {
		t.Fatal(err)
	}
	g.mu.Lock()
	g.body = strings.Replace(g.body, "Keep v1 working.", "Always keep v1 working.", 1)
	g.mu.Unlock()
	d.checkEpics()
	got := epicRead(d)
	if want := []string{"Always keep v1 working.", structuredRules[1]}; !slices.Equal(got.Plan.Rules, want) {
		t.Errorf("rules = %q, want %q", got.Plan.Rules, want)
	}
	if got.State != epic.StateApproved || got.ApprovedPlan != got.Plan.ID || len(got.Changes) != 0 {
		t.Errorf("state %s, changes %q; want it still approved", got.State, got.Changes)
	}
}

// Rules over a plan's limits fail the read and say why, rather than leave
// a rule out.
func TestEpicStructuredRules_OverTheLimit(t *testing.T) {
	_, _, f, e := structuredEpic(t, "## Rules\n"+strings.Repeat("- r\n", 25))
	if e.State != epic.StateError || e.Error != "the plan has 25 rules, more than 24" || e.Plan != nil {
		t.Errorf("epic = %s %q, plan %+v; want the read refused", e.State, e.Error, e.Plan)
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("supervisor calls = %d, want none", n)
	}
}

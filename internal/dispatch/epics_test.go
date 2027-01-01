package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
)

// fakeGitHub answers the epic queries from fixed data.
type fakeGitHub struct {
	mu     sync.Mutex
	body   string
	nodes  map[string]map[string]any // ref → issueOrPullRequest
	issues int                       // epic issue fetches
	state  string                    // the epic issue's state ("" = OPEN)
	subs   []string                  // the epic's sub-issues
	labels []string                  // the epic issue's labels
	fail   bool                      // the epic issue fetch fails; facts still answer
}

var aliasRe = regexp.MustCompile(`r(\d+): repository\(owner: "([^"]+)", name: "([^"]+)"\) \{ issueOrPullRequest\(number: (\d+)\)`)

func (g *fakeGitHub) query(_ context.Context, q string, out any) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	var data any
	if strings.Contains(q, "issue(number:") {
		g.issues++
		if g.fail {
			return errors.New("test: GitHub isn't reachable")
		}
		data = map[string]any{"repository": map[string]any{"issue": map[string]any{
			"title": "The epic", "url": "https://github.com/acme/app/issues/100", "body": g.body, "state": g.state,
			"subIssues": map[string]any{"nodes": subNodes(g.subs)}, "labels": map[string]any{"nodes": labelNodes(g.labels)}}}}
	} else {
		m := map[string]any{}
		for _, a := range aliasRe.FindAllStringSubmatch(q, -1) {
			n, _ := strconv.Atoi(a[4])
			ref := epic.Ref(a[2]+"/"+a[3], n)
			if node, ok := g.nodes[ref]; ok {
				m["r"+a[1]] = map[string]any{"issueOrPullRequest": node}
			} else {
				m["r"+a[1]] = map[string]any{"issueOrPullRequest": nil}
			}
		}
		data = m
	}
	b, _ := json.Marshal(data)
	return json.Unmarshal(b, out)
}

func labelNodes(names []string) []map[string]any {
	out := []map[string]any{}
	for _, n := range names {
		out = append(out, map[string]any{"name": n})
	}
	return out
}

func subNodes(refs []string) []map[string]any {
	out := []map[string]any{}
	for _, r := range refs {
		repo, n, _ := epic.ParseRef(r)
		out = append(out, map[string]any{"number": n, "repository": map[string]any{"nameWithOwner": repo}})
	}
	return out
}

func (g *fakeGitHub) set(ref string, node map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.nodes[ref] = node
}

func issueNode(title, state string, openPRs ...int) map[string]any {
	var prs []map[string]any
	for _, n := range openPRs {
		prs = append(prs, map[string]any{"number": n, "state": "OPEN"})
	}
	return map[string]any{"__typename": "Issue", "title": title, "state": state, "stateReason": map[bool]string{true: "COMPLETED"}[state == "CLOSED"],
		"closedByPullRequestsReferences": map[string]any{"nodes": prs}, "blockedBy": map[string]any{"nodes": []any{}}}
}

const epicBody = `Phase 1: #101 and #102. Phase 2, after #101 merges: #103.
Related: #104. Also acme/lib#5.`

// gatelessPlanAnswer is the pinned plan answer with the gate taken out:
// every piece is done or ready, so the plan a delegated council agrees
// over passes planGateless (FR-008) and its window may open.
const gatelessPlanAnswer = `{"nodes": [
	{"ref": "acme/app#101", "phase": "Phase 1"},
	{"ref": "acme/app#102", "phase": "Phase 1"},
	{"ref": "acme/app#103", "phase": "Phase 2", "after": ["acme/app#101"]},
	{"ref": "acme/lib#5", "phase": "Phase 2"}],
	"rules": ["Never weaken a guard."],
	"skipped": [{"ref": "acme/app#104", "why": "related"}]}`

const planAnswer = `{"nodes": [
	{"ref": "acme/app#101", "phase": "Phase 1"},
	{"ref": "acme/app#102", "phase": "Phase 1"},
	{"ref": "acme/app#103", "phase": "Phase 2", "after": ["acme/app#101"]},
	{"ref": "acme/lib#5", "phase": "Phase 2", "gate": "a person signs off"}],
	"rules": ["Never weaken a guard."],
	"skipped": [{"ref": "acme/app#104", "why": "related"}]}`

func epicSetup(t *testing.T, answers ...[]byte) (*Dispatcher, *fakeGitHub, *fakeSupervisor) {
	t.Helper()
	f := &fakeSupervisor{answers: answers}
	d := supervisedDispatcher(t, "propose", f)
	g := &fakeGitHub{body: epicBody, nodes: map[string]map[string]any{
		"acme/app#101": issueNode("first", "CLOSED"),
		"acme/app#102": issueNode("second", "OPEN"),
		"acme/app#103": issueNode("third", "OPEN"),
		"acme/app#104": issueNode("related", "OPEN"),
		"acme/lib#5":   issueNode("lib piece", "OPEN"),
	}}
	d.ghQuery = g.query
	return d, g, f
}

func planJSON(s string) []byte { return agentText("Read it.\n\n```json\n" + s + "\n```") }

// read waits for an epic's read to end.
func read(t *testing.T, d *Dispatcher, ref string) epic.Epic {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		d.mu.Lock()
		busy := d.epicReading[ref]
		d.mu.Unlock()
		if !busy {
			for _, e := range d.Epics() {
				if e.Ref == ref {
					return e
				}
			}
			t.Fatalf("%s not enrolled", ref)
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("epic read didn't finish")
	return epic.Epic{}
}

func TestEpicEnrollReadApprove(t *testing.T) {
	d, g, f := epicSetup(t, planJSON(planAnswer))
	ref, err := d.EnrollEpic("https://github.com/acme/app/issues/100")
	if err != nil || ref != "acme/app#100" {
		t.Fatalf("enroll: %q %v", ref, err)
	}
	if _, err := d.EnrollEpic("acme/app#100"); err == nil {
		t.Error("enrolled twice")
	}
	e := read(t, d, ref)
	if e.State != epic.StatePlanned || e.Plan == nil || e.Title != "The epic" {
		t.Fatalf("epic = %+v", e)
	}
	states := map[string]epic.NodeState{}
	for _, n := range e.Plan.Nodes {
		states[n.Ref] = n.State
	}
	want := map[string]epic.NodeState{"acme/app#101": epic.NodeDone, "acme/app#102": epic.NodeReady,
		"acme/app#103": epic.NodeReady, "acme/lib#5": epic.NodeGated}
	for r, s := range want {
		if states[r] != s {
			t.Errorf("%s = %s, want %s", r, states[r], s)
		}
	}
	brief := f.calls()[0].Prompt
	for _, s := range []string{"# Read the epic acme/app#100", epicBody, "acme/app#104 [issue, open] related", "acme/lib#5 [issue, open] lib piece"} {
		if !strings.Contains(brief, s) {
			t.Errorf("brief lacks %q", s)
		}
	}
	notes := d.AutoMerge(context.Background(), nil)
	if !strings.Contains(strings.Join(notes, "\n"), "epic acme/app#100: plan read (4 pieces: 1 done, 2 ready)") {
		t.Errorf("notes = %v", notes)
	}

	if err := d.ApproveEpic(ref, "nope"); err == nil {
		t.Error("approved a plan that isn't the current one")
	}
	if err := d.ApproveEpic(ref, e.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.ApproveEpic(ref, ""); err == nil {
		t.Error("approved twice")
	}
	if e := d.Epics()[0]; e.State != epic.StateApproved || e.ApprovedPlan != e.Plan.ID || e.Approved == nil {
		t.Errorf("approved epic = %+v", e)
	}

	// Status follows GitHub; a changed body marks the plan stale.
	g.set("acme/app#102", issueNode("second", "OPEN", 77))
	g.mu.Lock()
	g.body += "\nPhase 3: #105."
	g.mu.Unlock()
	d.mu.Lock()
	d.epics[0].CheckedAt = time.Time{}
	d.mu.Unlock()
	d.AutoMerge(context.Background(), nil)
	deadline := time.Now().Add(5 * time.Second)
	for {
		e = d.Epics()[0]
		if e.Plan.Stale || time.Now().After(deadline) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !e.Plan.Stale {
		t.Fatal("body change not noticed")
	}
	for _, n := range e.Plan.Nodes {
		if n.Ref == "acme/app#102" && (n.State != epic.NodeInProgress || n.PR != 77) {
			t.Errorf("102 = %+v", n)
		}
	}
	notes = d.AutoMerge(context.Background(), nil)
	if !strings.Contains(strings.Join(notes, "\n"), "changed since its plan was read") {
		t.Errorf("notes = %v", notes)
	}

	if err := d.DropEpic(ref); err != nil || len(d.Epics()) != 0 {
		t.Errorf("drop: %v %v", err, d.Epics())
	}
}

// TestReadEpic_DelegatedPlanOpensTheObjectionWindow pins the epic_plan
// wiring end to end (259 US3 #5, FR-007..011): a fresh read of an
// enrolled epic whose plan is gateless, over a repo the owner delegated
// epic_plan for, convenes the council through the real read path — the
// planner answers first, the two reviewers pop the queue behind it —
// and an agreement for approve opens the objection window: the record
// in the registry holds the epic, the repo and the plan hash it read,
// the owner learns it opened through the notification, and the epic is
// still planned — the window is the hold, and nothing applied (FR-010:
// a council-agreed epic_plan never applies at once). Delete the convene
// or the open and the notification this waits on never fires.
func TestReadEpic_DelegatedPlanOpensTheObjectionWindow(t *testing.T) {
	d, _, f := epicSetup(t, planJSON(gatelessPlanAnswer),
		answer(map[string]any{"choice": "approve", "reason": "the plan is sound", "evidence": []string{"issue:101"}}),
		answer(map[string]any{"choice": "approve", "reason": "the pieces are ready", "evidence": []string{"issue:102"}}),
	)
	// The delegation opts go live the way a config reload makes them:
	// SetOptions is the production path that re-derives the convene
	// allowlist, so the wiring meets the same list a reload leaves. The
	// supervisor model is a third vendor, so the two-vendor council is
	// diverse enough to convene.
	next := d.o()
	next.Supervisor.Model = "anthropic/claude-sonnet-4"
	next.Supervisor.Council = councilTwoVendors()
	next.Supervisor.Delegate = []string{delegatedKindEpicPlan}
	next.Supervisor.EpicPlanRepos = []string{"acme/app"}
	if restart := d.SetOptions(next); len(restart) != 0 {
		t.Fatalf("SetOptions = %v, want a live swap of the delegation opts", restart)
	}
	notified := make(chan ObjectionWindow, 1)
	d.SetObjectionWindowNotifier(func(w ObjectionWindow) error {
		notified <- w
		return nil
	})

	ref, err := d.EnrollEpic("https://github.com/acme/app/issues/100")
	if err != nil || ref != "acme/app#100" {
		t.Fatalf("enroll: %q %v", ref, err)
	}
	e := read(t, d, ref)
	if e.State != epic.StatePlanned || e.Plan == nil {
		t.Fatalf("epic = %+v, want the plan read and planned", e)
	}
	var w ObjectionWindow
	select {
	case w = <-notified:
	case <-time.After(5 * time.Second):
		t.Fatal("the window never opened: the convene or the open is missing")
	}
	if want := objectionWindowID("acme/app", e.Plan.ID); w.ID != want {
		t.Errorf("window id = %q, want %q", w.ID, want)
	}
	if w.EpicRef != ref || w.Repo != "acme/app" || w.PlanHash != e.Plan.ID || w.State != WindowStateOpen {
		t.Errorf("window = %+v, want the open hold over %s's plan %s", w, ref, e.Plan.ID)
	}
	if got, ok := windowInStore(d, w.ID); !ok || got.State != WindowStateOpen {
		t.Errorf("registry window = %+v (found %t), want the open hold registered", got, ok)
	}
	if fresh, _ := epicInStore(d, ref); fresh.State != epic.StatePlanned || fresh.Approved != nil {
		t.Errorf("epic = %+v, want still planned: the window is the hold, nothing applied", fresh)
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Errorf("the open settled something: %+v", entries)
	}
	// The planner's run plus one per reviewer: the two reviewer runs
	// answer on the council's models and weigh the plan alone, never the
	// planner's brief.
	calls := f.calls()
	if len(calls) != 3 {
		t.Fatalf("the dispatcher made %d runs, want the planner's plus one per reviewer (3): %+v", len(calls), calls)
	}
	byModel := map[string]supervisorSpec{}
	for _, c := range calls[1:] {
		byModel[c.Model] = c
	}
	for _, model := range []string{"openai/gpt-4o", "deepseek/deepseek-chat"} {
		spec, ok := byModel[model]
		if !ok {
			t.Fatalf("the %s reviewer never ran; specs: %+v", model, calls)
		}
		// The plan body alone, never the planner's brief: the steps and
		// the rules the answer carried, not the epic the planner read.
		if !strings.Contains(spec.Prompt, `ref: "acme/app#102"`) || !strings.Contains(spec.Prompt, "Never weaken a guard.") ||
			strings.Contains(spec.Prompt, "# Read the epic") {
			t.Errorf("the %s reviewer's prompt does not hold the plan alone; prompt:\n%s", model, spec.Prompt)
		}
	}
}

// A plan Claude Code read convenes the council too (#1179): the epic's ref
// reaches the vendor check, so it sees that Claude ran, by its bare name,
// and not opencode on [supervisor]'s model, which is unset here and would
// escalate without asking anyone.
func TestReadEpic_ClaudePlanConvenesTheCouncil(t *testing.T) {
	approve := answer(map[string]any{"choice": "approve", "reason": "the plan is sound", "evidence": []string{"issue:101"}})
	oc := &fakeSupervisor{answers: [][]byte{approve, approve}}
	f := &fakeClaudeSupervisor{answers: [][]byte{claudeResult("```json\n"+gatelessPlanAnswer+"\n```", false)}}
	d := claudeEpicSetup(t, oc, f)
	next := d.o()
	next.Supervisor.Council = councilTwoVendors()
	next.Supervisor.Delegate = []string{delegatedKindEpicPlan}
	next.Supervisor.EpicPlanRepos = []string{"acme/app"}
	if restart := d.SetOptions(next); len(restart) != 0 {
		t.Fatalf("SetOptions = %v, want a live swap of the delegation opts", restart)
	}
	notified := make(chan ObjectionWindow, 1)
	d.SetObjectionWindowNotifier(func(w ObjectionWindow) error {
		notified <- w
		return nil
	})
	ref, err := d.EnrollEpic("acme/app#100")
	if err != nil {
		t.Fatal(err)
	}
	if e := read(t, d, ref); e.State != epic.StatePlanned {
		t.Fatalf("epic = %+v, want the plan read and planned", e)
	}
	select {
	case <-notified:
	case <-time.After(5 * time.Second):
		t.Fatalf("the window never opened; %d reviewers were asked, want 2", len(oc.calls()))
	}
}

// TestReadEpic_NonDelegatedPlanConvenesNothing pins the wiring's other
// half: an owner who delegates nothing keeps today's owner-decides
// behavior. The read runs the planner alone — no reviewer is asked, so
// no reviewer run lands in the fake's record — and no window opens and
// no notification fires; the plan waits for the owner exactly as it did
// before delegation existed. epicWork drains before the asserts read,
// so a convene that wrongly ran would have left its reviewer runs
// behind by then.
func TestReadEpic_NonDelegatedPlanConvenesNothing(t *testing.T) {
	d, _, f := epicSetup(t, planJSON(gatelessPlanAnswer))
	notified := make(chan ObjectionWindow, 1)
	d.SetObjectionWindowNotifier(func(w ObjectionWindow) error {
		notified <- w
		return nil
	})

	ref, err := d.EnrollEpic("https://github.com/acme/app/issues/100")
	if err != nil || ref != "acme/app#100" {
		t.Fatalf("enroll: %q %v", ref, err)
	}
	e := read(t, d, ref)
	d.epicWork.Wait() // the convene, were it wrongly wired, runs in the read's goroutine

	if calls := f.calls(); len(calls) != 1 {
		t.Fatalf("the dispatcher made %d runs, want the planner's alone (1): %+v", len(calls), calls)
	}
	d.mu.Lock()
	windows := len(d.delegation.windows)
	d.mu.Unlock()
	if windows != 0 {
		t.Errorf("the registry holds %d windows, want none", windows)
	}
	select {
	case w := <-notified:
		t.Errorf("a window opened: %+v", w)
	default:
	}
	if e.State != epic.StatePlanned || e.Plan == nil {
		t.Errorf("epic = %+v, want the plan read and waiting for the owner", e)
	}
}

func TestEpicReadRetriesInSession(t *testing.T) {
	bad := planJSON(`{"nodes": [{"ref": "acme/app#999"}]}`)
	bad = append([]byte(`{"type":"step_start","sessionID":"ses_abc"}`+"\n"), bad...)
	d, _, f := epicSetup(t, bad, planJSON(planAnswer))
	ref, _ := d.EnrollEpic("acme/app#100")
	if e := read(t, d, ref); e.State != epic.StatePlanned {
		t.Fatalf("epic = %+v", e)
	}
	calls := f.calls()
	if len(calls) != 2 || calls[1].Session != "ses_abc" || strings.Contains(calls[1].Prompt, "# Read the epic") ||
		!strings.Contains(calls[1].Prompt, "acme/app#999 isn't mentioned in the epic") {
		t.Errorf("retry = %+v", calls[len(calls)-1])
	}
}

func TestEpicReadFails(t *testing.T) {
	d, _, _ := epicSetup(t, agentText("no idea"), agentText("still no idea"))
	ref, _ := d.EnrollEpic("acme/app#100")
	e := read(t, d, ref)
	if e.State != epic.StateError || !strings.Contains(e.Error, "no fenced json block") || e.Plan != nil {
		t.Fatalf("epic = %+v", e)
	}
	if err := d.ApproveEpic(ref, ""); err == nil {
		t.Error("approved an epic with no plan")
	}
	// Rereading gets a plan.
	d.supervisorRun = (&fakeSupervisor{answers: [][]byte{planJSON(planAnswer)}}).run
	if err := d.RereadEpic(ref); err != nil {
		t.Fatal(err)
	}
	if e := read(t, d, ref); e.State != epic.StatePlanned || e.Error != "" {
		t.Errorf("after reread: %+v", e)
	}
}

func TestFetchFactsFallsBackPerRef(t *testing.T) {
	d, g, _ := epicSetup(t)
	calls := 0
	d.ghQuery = func(ctx context.Context, q string, out any) error {
		calls++
		if strings.Contains(q, `name: "gone"`) {
			return fmt.Errorf("Could not resolve to a Repository")
		}
		return g.query(ctx, q, out)
	}
	facts := d.fetchFacts(context.Background(), []string{"acme/app#101", "acme/gone#1", "acme/app#102"})
	if len(facts) != 2 || facts["acme/app#101"].State != "CLOSED" || calls != 4 {
		t.Errorf("facts = %v, calls = %d", facts, calls)
	}
}

// reread waits for an epic's plan to come from a body other than oldHash,
// and returns it with the notes said meanwhile.
func reread(t *testing.T, d *Dispatcher, ref, oldHash string) (epic.Epic, string) {
	t.Helper()
	var notes []string
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		notes = append(notes, d.AutoMerge(context.Background(), nil)...)
		d.mu.Lock()
		busy := d.epicReading[ref]
		d.mu.Unlock()
		if e := d.Epics()[0]; !busy && e.Plan != nil && e.Plan.BodyHash != oldHash {
			notes = append(notes, d.AutoMerge(context.Background(), nil)...)
			return e, strings.Join(notes, "\n")
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("no reread")
	return epic.Epic{}, ""
}

func editBody(d *Dispatcher, g *fakeGitHub, more string) string {
	g.mu.Lock()
	g.body += more
	g.mu.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.epics[0].CheckedAt = time.Time{}
	return d.epics[0].Plan.BodyHash
}

func TestEpicRereadsAnEditedEpic(t *testing.T) {
	changed := strings.Replace(planAnswer, `"Never weaken a guard."`, `"Never weaken a guard.", "Keep it small."`, 1)
	d, g, f := epicSetup(t, planJSON(planAnswer), planJSON(planAnswer), planJSON(changed))
	ref, _ := d.EnrollEpic("acme/app#100")
	e := read(t, d, ref)
	if err := d.ApproveEpic(ref, e.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.ClearEpicGate(ref, "acme/lib#5"); err != nil {
		t.Fatal(err)
	}
	if err := d.ClearEpicGate(ref, "#102"); err == nil || !strings.Contains(err.Error(), "no gate") {
		t.Errorf("cleared a piece with no gate: %v", err)
	}
	if err := d.ClearEpicGate(ref, "acme/lib#5"); err == nil {
		t.Error("cleared twice")
	}
	if n := d.Epics()[0].Plan.Nodes[3]; !n.Cleared || n.State != epic.NodeReady {
		t.Errorf("cleared node = %+v", n)
	}

	// An edit that leaves the plan as it was keeps the approval and the
	// cleared gate.
	e, notes := reread(t, d, ref, editBody(d, g, "\nA typo fixed."))
	if e.State != epic.StateApproved || e.ApprovedPlan != e.Plan.ID || e.Plan.Stale || !e.Plan.Nodes[3].Cleared {
		t.Fatalf("after a same-plan reread: %+v", e)
	}
	brief := f.calls()[1].Prompt
	if !strings.Contains(brief, "## The plan you read last time") || !strings.Contains(brief, `"Never weaken a guard."`) {
		t.Errorf("reread brief lacks the previous plan:\n%s", brief)
	}
	if !strings.Contains(notes, "changed since its plan was read: reading it again") || !strings.Contains(notes, "the plan is the same, so it stays approved") {
		t.Errorf("notes = %s", notes)
	}

	// An edit that changes it waits for you again.
	e, notes = reread(t, d, ref, editBody(d, g, "\nKeep it small."))
	if e.State != epic.StatePlanned || e.ApprovedPlan == e.Plan.ID || len(d.approvedEpics()) != 0 {
		t.Fatalf("after a changed-plan reread: %+v", e)
	}
	if !strings.Contains(notes, "the plan changed: new rule: Keep it small.") {
		t.Errorf("notes = %s", notes)
	}
	if strings.Join(e.Changes, "|") != "new rule: Keep it small." {
		t.Errorf("changes = %q, want the added rule", e.Changes)
	}
	if err := d.ApproveEpic(ref, e.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if e := d.Epics()[0]; len(e.Changes) != 0 || e.ApprovedSnapshot == nil || e.ApprovedSnapshot.ID != e.Plan.ID {
		t.Errorf("after approving: changes %q, snapshot %+v", e.Changes, e.ApprovedSnapshot)
	}
}

func TestEpicsWithRuns(t *testing.T) {
	at := time.Now().Add(-time.Hour)
	es := []epic.Epic{{Ref: "acme/app#100", State: epic.StateApproved, Approved: &at, ApprovedPlan: "p",
		Plan: &epic.Plan{ID: "p", Nodes: []epic.Node{
			{Ref: "acme/app#1", State: epic.NodeReady},
			{Ref: "acme/app#2", State: epic.NodeReady},
			{Ref: "acme/app#3", State: epic.NodeReady},
			{Ref: "acme/app#4", State: epic.NodeWaiting},
		}}}}
	done := time.Now().Add(-time.Minute)
	runs := []Run{
		{Ref: "acme/app#1", Task: TaskIssue, Machine: "chai", Status: RunRunning, StartedAt: time.Now()},
		{Ref: "acme/app#2", Task: TaskIssue, Status: RunOK, StartedAt: done, FinishedAt: &done},
		{Ref: "acme/app#3", Task: TaskIssue, Status: RunRunning, StartedAt: at.Add(-time.Hour)}, // before approval: still running
	}
	n := EpicsWithRuns(es, runs)[0].Plan.Nodes
	if n[0].State != epic.NodeRunning || n[0].Note != "on chai" {
		t.Errorf("running: %+v", n[0])
	}
	if n[1].State != epic.NodeReady || n[1].Note != "ran once, no PR" {
		t.Errorf("ran: %+v", n[1])
	}
	if n[2].State != epic.NodeRunning || n[2].Note != "on the hub" {
		t.Errorf("running since before the approval: %+v", n[2])
	}
	if n[3].State != epic.NodeWaiting || n[3].Note != "" {
		t.Errorf("waiting: %+v", n[3])
	}
}

func TestBodyHashIgnoresCheckboxes(t *testing.T) {
	a := "Phase 1\n- [ ] #1 one\n  * [x] #2 two\r\n"
	b := "Phase 1\n- [x] #1 one\n  * [ ] #2 two\n"
	if bodyHash(a) != bodyHash(b) {
		t.Error("ticking a box changed the hash")
	}
	if bodyHash(a) == bodyHash(a+"- [ ] #3 three\n") {
		t.Error("a new piece didn't change the hash")
	}
}

// claudeEpicSetup wires an epic-read dispatcher whose epic kind runs on
// the claude harness: oc records any opencode run (there must be none), f
// answers the claude runs, and GitHub serves the epic issue and its
// pieces.
func claudeEpicSetup(t *testing.T, oc *fakeSupervisor, f *fakeClaudeSupervisor) *Dispatcher {
	t.Helper()
	d := claudeSupervisedKind(t, supKindEpic, "propose", "m", oc, f)
	g := &fakeGitHub{body: epicBody, nodes: map[string]map[string]any{
		"acme/app#101": issueNode("first", "CLOSED"),
		"acme/app#102": issueNode("second", "OPEN"),
		"acme/app#103": issueNode("third", "OPEN"),
		"acme/app#104": issueNode("related", "OPEN"),
		"acme/lib#5":   issueNode("lib piece", "OPEN"),
	}}
	d.ghQuery = g.query
	return d
}

// supervisor-claude-backend-FR-005/FR-006: a Claude harness failure on an
// epic's read waits on the epic's ref — no opencode read starts, the epic
// holds the reason in StateError, and the wait is what the hub's alert
// pass sees, keyed (item, kind, code) for its hourly dedup. The wait's
// note names the run's log so the owner can read what the CLI said.
func TestEpicReadClaudeFailureWaits(t *testing.T) {
	oc := &fakeSupervisor{}
	f := &fakeClaudeSupervisor{answers: [][]byte{claudeResult("Please /login to continue", true)}}
	d := claudeEpicSetup(t, oc, f)
	ref, err := d.EnrollEpic("acme/app#100")
	if err != nil || ref != "acme/app#100" {
		t.Fatalf("enroll: %q %v", ref, err)
	}
	c := itemWaiting(t, d)

	reason := "claude isn't logged in: the run failed: Please /login to continue"
	if c.ID != "acme/app#100" || c.Kind != CaseSupervisorWait || c.Repo != "acme/app" || c.PR != 100 {
		t.Errorf("wait = %+v, want acme/app#100's supervisor wait", c)
	}
	if !c.Waiting || c.WaitKind != supKindEpic || c.WaitCode != "logged-out" || c.WaitReason != reason || !c.WaitRetryAt.IsZero() {
		t.Errorf("wait = %+v, want a waiting epic with %q", c, reason)
	}
	e := d.Epics()[0]
	if e.State != epic.StateError || e.Plan != nil || e.Error != reason {
		t.Errorf("epic = %+v, want StateError holding %q", e, reason)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	if n := len(f.calls()); n != 1 {
		t.Errorf("%d claude runs, want the one failed read", n)
	}

	// The wait's note names the run's log.
	logs := filepath.Join(d.o().StateDir, supervisorDir, "runs")
	matches, err := filepath.Glob(filepath.Join(logs, "*.jsonl"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("run logs = %v (%v), want the one failed run's", matches, err)
	}
	d.mu.Lock()
	notes := append([]string(nil), d.supNotes...)
	d.mu.Unlock()
	want := "supervisor: acme/app#100 waits: " + reason + " (log: " + matches[0] + ")"
	if !strings.Contains(strings.Join(notes, "\n"), want) {
		t.Errorf("notes = %q, want %q", notes, want)
	}
}

// The wait FR-005 records on an epic lifts on the next pass when it's
// ready (supervisor-claude-backend-FR-005: anything but a rate limit
// retries at once): the epic leaves StateError with the error cleared
// and its read restarts.
func TestEpicPassOneLocked_RetriesReadyWait(t *testing.T) {
	oc := &fakeSupervisor{}
	f := &fakeClaudeSupervisor{}
	d := claudeEpicSetup(t, oc, f)
	if _, err := d.EnrollEpic("acme/app#100"); err != nil {
		t.Fatalf("enroll: %v", err)
	}
	ref := "acme/app#100"
	d.mu.Lock()
	d.epics[0].State = epic.StateError
	d.epics[0].Error = "claude isn't logged in"
	delete(d.epicReading, ref) // the failed read finished; only the wait holds
	if d.supItemWaiting == nil {
		d.supItemWaiting = map[string]supItemWait{}
	}
	d.supItemWaiting[supItemKey(supKindEpic, ref)] = supItemWait{supWait: supWait{code: failLoggedOut, kind: supKindEpic}}
	due := d.epicPassOneLocked(&d.epics[0])
	state, errText, reading := d.epics[0].State, d.epics[0].Error, d.epicReading[ref]
	d.mu.Unlock()
	if due {
		t.Error("a retrying epic reported a status refresh due")
	}
	if state != epic.StateReading || errText != "" {
		t.Errorf("epic = %s holding %q, want StateReading with the error cleared", state, errText)
	}
	if !reading {
		t.Error("the ready wait didn't restart the read")
	}
}

// A reading epic the dispatcher no longer marks as reading — a restart
// lost the memory-only map — starts its read again on the next pass.
func TestEpicPassOneLocked_RestartsStalledRead(t *testing.T) {
	oc := &fakeSupervisor{}
	f := &fakeClaudeSupervisor{}
	d := claudeEpicSetup(t, oc, f)
	if _, err := d.EnrollEpic("acme/app#100"); err != nil {
		t.Fatalf("enroll: %v", err)
	}
	ref := "acme/app#100"
	d.mu.Lock()
	d.epics[0].State = epic.StateReading
	delete(d.epicReading, ref)
	due := d.epicPassOneLocked(&d.epics[0])
	reading := d.epicReading[ref]
	d.mu.Unlock()
	if due {
		t.Error("a restarting read reported a status refresh due")
	}
	if !reading {
		t.Error("the stalled read didn't restart")
	}
}

// A GitHub failure on the read is not a harness failure (FR-005): the
// epic keeps its own error path — the error is the record, no wait is
// recorded, nothing alerts, and no claude run ever started. A pass
// retries nothing: an error with no wait keeps today's behavior.
func TestEpicReadGitHubFailureWaitsNot(t *testing.T) {
	oc := &fakeSupervisor{}
	f := &fakeClaudeSupervisor{}
	d := claudeSupervisedKind(t, supKindEpic, "propose", "m", oc, f)
	// ghQuery stays the dispatcher's default: GitHub isn't reachable.
	ref, _ := d.EnrollEpic("acme/app#100")
	e := read(t, d, ref)
	if e.State != epic.StateError || e.Plan != nil || e.Error != "test: GitHub isn't reachable" {
		t.Fatalf("epic = %+v, want StateError with GitHub's error", e)
	}
	if ws := d.SupervisorWaits(); len(ws) != 0 {
		t.Errorf("waits = %+v, want none: a GitHub failure isn't the harness's", ws)
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("%d claude runs, want none", n)
	}
	if n := len(oc.calls()); n != 0 {
		t.Errorf("%d opencode runs, want none", n)
	}
	notes := d.AutoMerge(context.Background(), nil)
	if !strings.Contains(strings.Join(notes, "\n"), "epic acme/app#100: can't read it: test: GitHub isn't reachable") {
		t.Errorf("notes = %v, want the read's error recorded", notes)
	}
	if n := len(f.calls()); n != 0 {
		t.Errorf("%d claude runs after a pass, want none: nothing retries a wait-less error", n)
	}
}

package dispatch

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/releases"
)

const releasedPlanAnswer = `{"nodes": [
	{"ref": "acme/app#101"},
	{"ref": "acme/app#102"}],
	"outcome": "released"}`

// outcomeSetup is an approved, released-outcome epic whose pieces are
// all closed, with the releases watcher watching acme/app at oldRelease
// and the finish's GitHub side wired as finishSetup wires it.
func outcomeSetup(t *testing.T, answer string, oldRelease releases.Repo) (*Dispatcher, *fakeRelSrc, string) {
	t.Helper()
	d, g, _ := epicSetup(t, planJSON(answer))
	src := &fakeRelSrc{snap: releases.Snapshot{Repos: []releases.Repo{oldRelease}}}
	d.SetReleases(src)
	base := d.ghQuery
	d.ghQuery = func(ctx context.Context, q string, out any) error {
		if strings.Contains(q, "issue(number: 100) { id }") {
			return json.Unmarshal([]byte(`{"repository":{"issue":{"id":"I_epic"}}}`), out)
		}
		return base(ctx, q, out)
	}
	d.ghMutate = (&finishGitHub{}).mutate
	ref, err := d.EnrollEpic("acme/app#100")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.ApproveEpic(ref, read(t, d, ref).Plan.ID); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"acme/app#101", "acme/app#102"} {
		g.set(r, issueNode("piece "+r, "CLOSED"))
	}
	return d, src, ref
}

// waitOut is a repo whose latest release predates the pieces: v1.0.0
// yesterday, one unreleased feature calling for v1.1.0.
func waitOut() releases.Repo {
	return releases.Repo{Repo: "acme/app", Latest: "v1.0.0", ReleasedAt: time.Now().Add(-24 * time.Hour),
		Pending: releases.Pending{Feats: 1}}
}

// setStall swaps in an [epics] outcome_stall of dur.
func setStall(t *testing.T, d *Dispatcher, dur string) {
	t.Helper()
	o := d.o()
	o.Epics = config.EpicsConfig{OutcomeStall: dur}
	if restart := d.SetOptions(o); len(restart) != 0 {
		t.Fatalf("outcome_stall needs a restart: %v", restart)
	}
}

// backdateWait moves the epic's wait clock back by dur, as if the wait
// had been running that long.
func backdateWait(t *testing.T, d *Dispatcher, ref string, dur time.Duration) {
	t.Helper()
	d.setEpic(ref, func(e *epic.Epic) {
		since := time.Now().Add(-dur)
		e.WaitingSince = &since
	})
}

// A merged plan's ID is what it always was; a released plan is a
// different plan you approve again (issue #1036).
func TestPlanIDOutcome(t *testing.T) {
	base := &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#101"}}}
	merged := &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#101"}}, Outcome: epic.OutcomeMerged}
	if planID(base) != planID(merged) {
		t.Error("an absent and a merged outcome must name the same plan")
	}
	released := &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#101"}}, Outcome: epic.OutcomeReleased}
	if planID(released) == planID(base) {
		t.Error("a released outcome must change the plan's ID")
	}
}

// A reread's brief carries the outcome the last plan had, so an edit
// that doesn't touch it keeps it.
func TestPrevSectionOutcome(t *testing.T) {
	prev := &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#101"}}, Outcome: epic.OutcomeReleased}
	if s := prevSection(prev, []string{"acme/app#101"}); !strings.Contains(s, `"outcome": "released"`) {
		t.Errorf("prevSection dropped the outcome:\n%s", s)
	}
}

// A released epic whose pieces are done stays open while no release
// postdates them, showing what it waits on, and finishes once one does
// (issue #1036).
func TestEpicOutcomeWaitsOnRelease(t *testing.T) {
	d, src, ref := outcomeSetup(t, releasedPlanAnswer, waitOut())
	d.checkEpics()
	e := d.Epics()[0]
	if e.Complete != nil || e.PiecesDone == nil || e.WaitingSince == nil {
		t.Fatalf("complete %v piecesDone %v waitingSince %v, want a wait", e.Complete, e.PiecesDone, e.WaitingSince)
	}
	if e.WaitsOn != "a release of acme/app (latest v1.0.0 predates the pieces)" {
		t.Errorf("waitsOn = %q", e.WaitsOn)
	}
	if err := d.FinishEpic(ref, ""); err == nil || !strings.Contains(err.Error(), "isn't finished") {
		t.Fatalf("finish over a wait: %v", err)
	}
	if notes := strings.Join(d.epicPass(), "\n"); !strings.Contains(notes, "it now waits on a release of acme/app") {
		t.Errorf("notes = %q, want the wait noted once", notes)
	}
	d.checkEpics()
	if notes := d.epicPass(); len(notes) != 0 {
		t.Errorf("wait note repeated: %q", notes)
	}

	src.mu.Lock()
	src.snap = releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/app", Latest: "v1.1.0", ReleasedAt: time.Now()}}}
	src.mu.Unlock()
	d.checkEpics()
	e = d.Epics()[0]
	if e.Complete == nil || e.WaitsOn != "" || e.WaitingSince != nil {
		t.Fatalf("complete %v waitsOn %q waitingSince %v, want the wait cleared", e.Complete, e.WaitsOn, e.WaitingSince)
	}
	if !strings.Contains(e.Summary, "Epic finished") {
		t.Errorf("summary:\n%s", e.Summary)
	}
}

// A rolled-out epic waits on the release's rollout once the release is
// out, and finishes when the rollout is done; with no rollout source
// wired, the wait says so instead of guessing (issue #1036).
func TestEpicOutcomeRolledOut(t *testing.T) {
	answer := strings.Replace(releasedPlanAnswer, `"released"`, `"rolled-out"`, 1)
	// The release is out: published after the pieces finish (checkEpics
	// stamps PiecesDone later than this test line runs, so the hour of
	// headroom keeps it after).
	released := releases.Repo{Repo: "acme/app", Latest: "v1.1.0", ReleasedAt: time.Now().Add(time.Hour)}
	d, _, ref := outcomeSetup(t, answer, released)

	roll := &fakeRollSrc{state: "its rollout is pin"}
	d.SetRollouts(roll)
	d.checkEpics()
	e := d.Epics()[0]
	if e.Complete != nil || e.WaitsOn != "the rollout of v1.1.0 (its rollout is pin)" {
		t.Fatalf("waitsOn = %q, complete %v", e.WaitsOn, e.Complete)
	}

	d.SetRollouts(nil)
	d.checkEpics()
	if e = d.Epics()[0]; e.WaitsOn != "the rollout of v1.1.0 (the toolkit is off)" {
		t.Errorf("no-source waitsOn = %q", e.WaitsOn)
	}

	roll.done = true
	d.SetRollouts(roll)
	d.checkEpics()
	if e = d.Epics()[0]; e.Complete == nil || e.WaitsOn != "" {
		t.Fatalf("complete %v waitsOn %q, want the rollout to finish it", e.Complete, e.WaitsOn)
	}
	if err := d.FinishEpic(ref, e.Plan.ID); err != nil {
		t.Fatalf("finish: %v", err)
	}
}

// fakeRollSrc is a RolloutSource a test drives.
type fakeRollSrc struct {
	done  bool
	state string
}

func (f *fakeRollSrc) RolloutDone(repo, tag string) (bool, string) { return f.done, f.state }

// A wait that has run past [epics] outcome_stall opens a case; one still
// under it doesn't; "0" turns the case off (issue #1036).
func TestEpicStallCase(t *testing.T) {
	d, _, ref := outcomeSetup(t, releasedPlanAnswer, waitOut())
	setStall(t, d, "1h")
	d.checkEpics()

	backdateWait(t, d, ref, 30*time.Minute)
	d.updateTrain(nil)
	if cases := d.Cases(); len(cases) != 0 {
		t.Fatalf("cases = %v, want none under the threshold", cases)
	}

	backdateWait(t, d, ref, 2*time.Hour)
	d.updateTrain(nil)
	cases := d.Cases()
	if len(cases) != 1 {
		t.Fatalf("cases = %v, want the stall", cases)
	}
	c := cases[0]
	if c.Kind != CaseEpicStall || c.Repo != "acme/app" || c.Check != "epic #100" {
		t.Errorf("case = %+v", c)
	}
	want := "a release of acme/app (latest v1.0.0 predates the pieces)|"
	if !strings.HasPrefix(c.Stamp, want) {
		t.Errorf("stamp = %q, want the wait", c.Stamp)
	}
	if !strings.Contains(c.Stamp, "|v1.1.0") {
		t.Errorf("stamp = %q, want the next tag in it", c.Stamp)
	}

	setStall(t, d, "0")
	d.updateTrain(nil)
	if cases := d.Cases(); len(cases) != 0 {
		t.Errorf("cases = %v, want outcome_stall \"0\" to turn the case off", cases)
	}
}

// gh-hud answers its own stall case with an applied proposal — the wait,
// and the Cut Release action when the release is what's waited on —
// never the supervisor's, and the answer goes when the wait does
// (issue #1036).
func TestEpicStallProposal(t *testing.T) {
	d, _, ref := outcomeSetup(t, releasedPlanAnswer, waitOut())
	setStall(t, d, "1h")
	d.checkEpics()
	backdateWait(t, d, ref, 2*time.Hour)
	d.updateTrain(nil)

	if notes := d.superviseRuns(); !strings.Contains(strings.Join(notes, "\n"), "epic acme/app#100 stalled") {
		t.Fatalf("notes = %v, want the stall noted", notes)
	}
	ps := d.Proposals()
	if len(ps) != 1 {
		t.Fatalf("proposals = %d, want gh-hud's answer", len(ps))
	}
	p := ps[0]
	if p.Status != ProposalApplied || p.Decision.By != stallProposer || p.Decision.Kind != DecideEscalate {
		t.Errorf("proposal = %+v", p)
	}
	if p.Decision.Summary != "finished pieces have waited less than a day on a release of acme/app (latest v1.0.0 predates the pieces)" {
		t.Errorf("summary = %q", p.Decision.Summary)
	}
	if len(p.Decision.Actions) != 1 {
		t.Fatalf("actions = %v, want Cut Release", p.Decision.Actions)
	}
	if a := p.Decision.Actions[0]; a.Kind != CaseActionRelease || a.Tag != "v1.1.0" || a.Repo != "acme/app" ||
		a.Label != "Cut Release v1.1.0…" {
		t.Errorf("action = %+v", a)
	}
	cases := d.Cases()
	if len(cases) != 1 || cases[0].Decision == nil || cases[0].Decision.Summary != p.Decision.Summary {
		t.Fatalf("the answer doesn't stand on the case: %+v", cases)
	}

	// Stable facts: the answer isn't filed twice.
	d.superviseRuns()
	if ps = d.Proposals(); len(ps) != 1 {
		t.Errorf("proposals = %d, want the one answer", len(ps))
	}

	// The wait ends: the case closes and the answer goes with it.
	src := &fakeRelSrc{snap: releases.Snapshot{Repos: []releases.Repo{{Repo: "acme/app", Latest: "v1.1.0", ReleasedAt: time.Now()}}}}
	src.mu.Lock()
	d.SetReleases(src)
	src.mu.Unlock()
	d.checkEpics()
	d.updateTrain(nil)
	d.superviseRuns()
	if cases = d.Cases(); len(cases) != 0 {
		t.Errorf("cases = %v, want the stall gone", cases)
	}
	if ps = d.Proposals(); len(ps) != 0 {
		t.Errorf("proposals = %v, want the answer dropped with its case", ps)
	}
}

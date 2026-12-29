package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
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
	// The watcher has read: Repos only fills inside a read, which
	// stamps CheckedAt (releases.go).
	src := &fakeRelSrc{snap: releases.Snapshot{CheckedAt: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC), Repos: []releases.Repo{oldRelease}}}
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
	// And what it always was: the graph and rules alone, spelled out
	// here so an outcome line can never reach a merged plan's ID —
	// that would re-ask every plan approved before outcomes (D-02).
	var legacy strings.Builder
	for _, n := range merged.Nodes {
		fmt.Fprintf(&legacy, "%s|%s|%v|%s\n", n.Ref, n.Phase, n.After, n.Gate)
	}
	for _, r := range merged.Rules {
		legacy.WriteString(r + "\n")
	}
	if id, want := planID(merged), shortHash(legacy.String())[:8]; id != want {
		t.Errorf("a merged plan's ID = %s, want the pre-outcome %s", id, want)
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

// The unknown wait says its cause: a watched repo that published none
// waits on the first release, a failed latest read on the watcher's
// fetch, an unwatched repo on the manifest — one remedy per cause,
// never another's (issue #1036 review).
func TestEpicOutcomeWaitNamesItsCause(t *testing.T) {
	for _, tc := range []struct {
		name string
		repo releases.Repo // what the watcher holds; another repo means acme/app isn't covered
		want string
	}{
		{"never released", releases.Repo{Repo: "acme/app"},
			"a release of acme/app (none published yet)"},
		{"unreadable latest", releases.Repo{Repo: "acme/app", Err: "latest release: gh repos: HTTP 502"},
			"a release of acme/app (its latest release couldn't be read)"},
		{"unwatched", releases.Repo{Repo: "other/lib"},
			"a release of acme/app (the releases watcher isn't watching it)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, ref := outcomeSetup(t, releasedPlanAnswer, tc.repo)
			d.checkEpics()
			e := read(t, d, ref)
			if e.Complete != nil || e.WaitsOn != tc.want {
				t.Errorf("epic = complete %v, waits on %q; want it waiting on %q", e.Complete != nil, e.WaitsOn, tc.want)
			}
		})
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
	src := &fakeRelSrc{snap: releases.Snapshot{CheckedAt: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC), Repos: []releases.Repo{{Repo: "acme/app", Latest: "v1.1.0", ReleasedAt: time.Now()}}}}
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

// The stall case's Cut Release action needs the latest read (issue
// #1036 review): a never-released repo gets the v0.1.0 a first release
// is, while a repo whose latest couldn't be read gets no action at
// all — NextTagFor off the empty Latest would name v0.1.0 into a
// collision with the real latest behind the error.
func TestEpicStallCutReleaseNeedsTheLatest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		repo    releases.Repo
		want    string // the wait, as the case's facts and answer name it
		next    string // the tag the Cut Release action carries; "" for none
		actions int
	}{
		{"never released", releases.Repo{Repo: "acme/app"},
			"a release of acme/app (none published yet)", "v0.1.0", 1},
		{"unreadable latest", releases.Repo{Repo: "acme/app", Err: "latest release: gh repos: HTTP 502"},
			"a release of acme/app (its latest release couldn't be read)", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _, ref := outcomeSetup(t, releasedPlanAnswer, tc.repo)
			setStall(t, d, "1h")
			d.checkEpics()
			backdateWait(t, d, ref, 2*time.Hour)
			d.updateTrain(nil)
			cases := d.Cases()
			if len(cases) != 1 {
				t.Fatalf("cases = %v, want the stall", cases)
			}
			if fields := strings.Split(cases[0].Stamp, "|"); len(fields) != 3 || fields[0] != tc.want || fields[2] != tc.next {
				t.Errorf("stamp = %q, want the wait %q with next %q", cases[0].Stamp, tc.want, tc.next)
			}
			if notes := d.superviseRuns(); !strings.Contains(strings.Join(notes, "\n"), "epic acme/app#100 stalled") {
				t.Fatalf("notes = %v, want the stall noted", notes)
			}
			ps := d.Proposals()
			if len(ps) != 1 {
				t.Fatalf("proposals = %d, want gh-hud's answer", len(ps))
			}
			if p := ps[0]; p.Decision.Summary != "finished pieces have waited less than a day on "+tc.want ||
				len(p.Decision.Actions) != tc.actions {
				t.Errorf("answer = %q, actions = %v; want %d action(s) on that wait",
					p.Decision.Summary, p.Decision.Actions, tc.actions)
			}
			if tc.actions == 1 {
				if a := ps[0].Decision.Actions[0]; a.Kind != CaseActionRelease || a.Tag != tc.next ||
					a.Label != "Cut Release "+tc.next+"…" || a.Repo != "acme/app" {
					t.Errorf("action = %+v", a)
				}
			}
		})
	}
}

// The stall summary renders the wait as data (FR-004): markdown-active
// characters in it are escaped — the same escape the progress comment
// uses — and a wait with nothing active reads verbatim.
func TestStallSummaryEscapesTheWait(t *testing.T) {
	since := time.Date(2026, 12, 27, 9, 0, 0, 0, time.UTC)
	sc := epicStallCase{WaitsOn: "a release of acme/*app* `v1.0.0`", Since: since}
	if s, want := stallSummary(sc, since.Add(48*time.Hour)),
		"finished pieces have waited 2d on a release of acme/\\*app\\* \\`v1.0.0\\`"; s != want {
		t.Errorf("stallSummary = %q, want %q", s, want)
	}
	sc.WaitsOn, sc.Since = "a plain wait", since.Add(48*time.Hour)
	if s := stallSummary(sc, since.Add(48*time.Hour)); s != "finished pieces have waited less than a day on a plain wait" {
		t.Errorf("stallSummary = %q, want the plain wait verbatim", s)
	}
}

// A wait left on an epic with no plan — a state file restored without
// one — passes through the stall scan and the wait check without a
// panic, and nothing finishes it or re-stamps it on the unknown:
// unknown is never done (issue #1036 review).
func TestOutcomeWaitWithoutPlan(t *testing.T) {
	d, _, ref := outcomeSetup(t, releasedPlanAnswer, waitOut())
	setStall(t, d, "1h")
	since := time.Now().Add(-2 * time.Hour)
	d.setEpic(ref, func(e *epic.Epic) {
		e.Plan = nil
		e.ApprovedPlan = ""
		e.Complete = nil
		e.Summary = ""
		e.WaitsOn = "a release of acme/app"
		e.WaitingSince = &since
	})

	// The wait check keeps the wait the epic already carries.
	e := read(t, d, ref)
	d.mu.Lock()
	wait, kind, _, watched := d.outcomeWait(e)
	d.mu.Unlock()
	if wait != "a release of acme/app" || kind != "" || watched {
		t.Errorf("outcomeWait = (%q, %q, watched %t), want the carried wait", wait, kind, watched)
	}

	// The stall scan skips a planless epic past the threshold: no case,
	// and the epic keeps its wait, its clock and its state.
	d.updateTrain(nil)
	if cases := d.Cases(); len(cases) != 0 {
		t.Fatalf("cases = %v, want none for an epic with no plan", cases)
	}
	e = read(t, d, ref)
	if e.WaitsOn != "a release of acme/app" || e.WaitingSince == nil || !e.WaitingSince.Equal(since) || e.Complete != nil {
		t.Fatalf("the scan changed the epic: waitsOn %q waitingSince %v complete %v",
			e.WaitsOn, e.WaitingSince, e.Complete)
	}
}

// A finish that already holds survives the startup window: the hub comes
// back before the releases watcher's first read, and the empty snapshot
// must not reopen the wait (issue #1036 review).
func TestUnreadReleasesHoldAFinish(t *testing.T) {
	d, src, ref := outcomeSetup(t, releasedPlanAnswer, waitOut())
	d.checkEpics()
	e := read(t, d, ref)
	if e.Complete != nil || e.WaitsOn == "" {
		t.Fatalf("epic = complete %v, waits on %q; want it waiting on the old release", e.Complete != nil, e.WaitsOn)
	}

	// The release lands after the pieces: the epic finishes.
	readIn := releases.Snapshot{CheckedAt: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC),
		Repos: []releases.Repo{{Repo: "acme/app", Latest: "v1.1.0", ReleasedAt: time.Now()}}}
	src.mu.Lock()
	src.snap = readIn
	src.mu.Unlock()
	d.checkEpics()
	e = read(t, d, ref)
	if e.Complete == nil || e.WaitsOn != "" {
		t.Fatalf("epic = complete %v, waits on %q; want it finished", e.Complete != nil, e.WaitsOn)
	}

	// Restart: the watcher's first read hasn't finished. The finish
	// holds — nothing is reopened or filed on the empty snapshot.
	src.mu.Lock()
	src.snap = releases.Snapshot{}
	src.mu.Unlock()
	d.checkEpics()
	d.updateTrain(nil)
	e = read(t, d, ref)
	if e.Complete == nil || e.WaitsOn != "" {
		t.Errorf("epic = complete %v, waits on %q; want the finish held through the window",
			e.Complete != nil, e.WaitsOn)
	}
	if cases := d.Cases(); len(cases) != 0 {
		t.Errorf("cases = %v, want nothing churned out of the window", cases)
	}

	// The read lands: the finish still holds.
	src.mu.Lock()
	src.snap = readIn
	src.mu.Unlock()
	d.checkEpics()
	e = read(t, d, ref)
	if e.Complete == nil || e.WaitsOn != "" {
		t.Errorf("epic = complete %v, waits on %q; want the finish to survive the read",
			e.Complete != nil, e.WaitsOn)
	}
}

// A wait the epic already carries survives the startup window with its
// text and its clock: the unread snapshot churns neither (issue #1036
// review).
func TestUnreadReleasesHoldTheWait(t *testing.T) {
	d, src, ref := outcomeSetup(t, releasedPlanAnswer, waitOut())
	d.checkEpics()
	e := read(t, d, ref)
	if e.WaitsOn == "" || e.WaitingSince == nil {
		t.Fatalf("epic waits on %q since %v; want it waiting on the old release", e.WaitsOn, e.WaitingSince)
	}
	want, since := e.WaitsOn, *e.WaitingSince

	// The hub restarts before the watcher's first read.
	src.mu.Lock()
	src.snap = releases.Snapshot{}
	src.mu.Unlock()
	d.checkEpics()
	e = read(t, d, ref)
	if e.WaitsOn != want || e.WaitingSince == nil || !e.WaitingSince.Equal(since) {
		t.Errorf("epic waits on %q since %v through the window; want %q since %v",
			e.WaitsOn, e.WaitingSince, want, since)
	}

	// The carried wait is what outcomeWait says, not a fresh "isn't
	// watching it".
	d.mu.Lock()
	wait, kind, _, _ := d.outcomeWait(e)
	d.mu.Unlock()
	if wait != want || kind != "" {
		t.Errorf("outcomeWait = (%q, %q), want the carried wait %q with no kind", wait, kind, want)
	}

	// The read lands: the wait resolves as it would have.
	src.mu.Lock()
	src.snap = releases.Snapshot{CheckedAt: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC), Repos: []releases.Repo{waitOut()}}
	src.mu.Unlock()
	d.checkEpics()
	e = read(t, d, ref)
	if e.WaitsOn != want || e.WaitingSince == nil || !e.WaitingSince.Equal(since) {
		t.Errorf("epic waits on %q since %v after the read; want %q since %v",
			e.WaitsOn, e.WaitingSince, want, since)
	}
}

// A fresh epic — no finish, no wait yet — first checked in the startup
// window falls through to the read: the empty snapshot can't claim the
// watcher isn't covering the repo. Once the read lands the wait says
// the true cause, keeping its clock (issue #1036 review).
func TestUnreadReleasesNameTheReadForAFreshEpic(t *testing.T) {
	d, src, ref := outcomeSetup(t, releasedPlanAnswer, waitOut())
	// The hub restarts before the watcher's first read, with nothing
	// yet checked: the epic carries neither a finish nor a wait.
	src.mu.Lock()
	src.snap = releases.Snapshot{}
	src.mu.Unlock()
	d.checkEpics()
	e := read(t, d, ref)
	if e.Complete != nil || e.WaitsOn != "a release of acme/app (the releases watcher hasn't read it yet)" {
		t.Fatalf("epic = complete %v, waits on %q; want the read named, not non-coverage",
			e.Complete != nil, e.WaitsOn)
	}
	since := e.WaitingSince

	// The read lands on a repo that published none: the wait says so,
	// keeping the clock the window stamped.
	src.mu.Lock()
	src.snap = releases.Snapshot{CheckedAt: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC), Repos: []releases.Repo{{Repo: "acme/app"}}}
	src.mu.Unlock()
	d.checkEpics()
	e = read(t, d, ref)
	if e.Complete != nil || e.WaitsOn != "a release of acme/app (none published yet)" ||
		e.WaitingSince == nil || !e.WaitingSince.Equal(*since) {
		t.Errorf("epic = complete %v, waits on %q since %v; want the never-released cause on the window's clock",
			e.Complete != nil, e.WaitsOn, e.WaitingSince)
	}
}

// The startup window churns no stall case: while the releases watcher
// hasn't read, a stalled epic's case — its wait, its clock, its Cut
// Release tag, its answer — stands as the last read built it (issue
// #1036 review).
func TestUnreadReleasesChurnNoStallCase(t *testing.T) {
	d, src, ref := outcomeSetup(t, releasedPlanAnswer, waitOut())
	setStall(t, d, "1h")
	d.checkEpics()
	backdateWait(t, d, ref, 2*time.Hour)
	d.updateTrain(nil)
	d.superviseRuns()

	cases := d.Cases()
	if len(cases) != 1 {
		t.Fatalf("cases = %v, want the stall", cases)
	}
	stamp := cases[0].Stamp
	if ps := d.Proposals(); len(ps) != 1 {
		t.Fatalf("proposals = %d, want gh-hud's answer", len(ps))
	}

	// The hub restarts before the watcher's first read: the case and
	// its answer stand untouched.
	src.mu.Lock()
	src.snap = releases.Snapshot{}
	src.mu.Unlock()
	d.checkEpics()
	d.updateTrain(nil)
	d.superviseRuns()
	cases = d.Cases()
	if len(cases) != 1 || cases[0].Stamp != stamp {
		t.Errorf("cases = %+v (stamp %q), want the case held at %q through the window", cases, cases[0].Stamp, stamp)
	}
	if ps := d.Proposals(); len(ps) != 1 {
		t.Errorf("proposals = %d, want the one answer held through the window", len(ps))
	}

	// The read lands: the case resumes as it was.
	src.mu.Lock()
	src.snap = releases.Snapshot{CheckedAt: time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC), Repos: []releases.Repo{waitOut()}}
	src.mu.Unlock()
	d.checkEpics()
	d.updateTrain(nil)
	d.superviseRuns()
	if cases = d.Cases(); len(cases) != 1 || cases[0].Stamp != stamp {
		t.Errorf("cases = %+v (stamp %q), want the case back as it was (%q)", cases, cases[0].Stamp, stamp)
	}
	if ps := d.Proposals(); len(ps) != 1 {
		t.Errorf("proposals = %d, want the one answer", len(ps))
	}
}

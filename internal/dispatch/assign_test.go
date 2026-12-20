package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
)

func TestIsFsCode(t *testing.T) {
	for body, want := range map[string]bool{
		"/fs-code":               true,
		"/fs-code\n\nthe epic":   true,
		"  /fs-code please":      true,
		"/fs-codex":              false,
		"/fs-fix /fs-code":       false,
		"please run /fs-code":    false,
		"":                       false,
		"/fs-review\n/fs-code\n": false,
	} {
		if got := isFsCode(body); got != want {
			t.Errorf("isFsCode(%q) = %v, want %v", body, got, want)
		}
	}
}

// A piece's /fs-code goes out even when GitHub won't assign the issue to
// you: the run starts, and the epic notes why the issue isn't yours.
func TestFullsendPieceAssignRefused(t *testing.T) {
	d, g := fullsendDispatcher(t)
	g.assignErr = errors.New("Resource not accessible")
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
	msgs := d.AutoDispatch(context.Background(), nil)
	if len(msgs) != 1 || msgs[0] != "epic acme/app#100: started acme/app#2 → fullsend" {
		t.Fatalf("msgs = %v", msgs)
	}
	if rs := d.fullsendRuns(); len(rs) != 1 || rs[0].Status != RunRunning {
		t.Errorf("runs = %+v", rs)
	}
	notes := d.epicPass()
	if len(notes) != 1 || !strings.Contains(notes[0], "posted /fs-code on acme/app#2 but couldn't assign it to you: Resource not accessible") {
		t.Errorf("notes = %v", notes)
	}
	// History keeps why, after the note is gone.
	if h := d.CommentHistory(); len(h) != 1 || h[0].Err != "" || h[0].AssignErr != "Resource not accessible" {
		t.Errorf("history = %+v", h)
	}
}

// prGitHub answers PR reads from authors by number and counts them.
func prGitHub(d *Dispatcher, authors map[int]string, reads *int) {
	d.ghQuery = func(_ context.Context, q string, out any) error {
		if q == "query { viewer { id } }" {
			return json.Unmarshal([]byte(`{"viewer":{"id":"U_me"}}`), out)
		}
		*reads++
		for num, author := range authors {
			if strings.Contains(q, fmt.Sprintf("pullRequest(number: %d)", num)) {
				return json.Unmarshal([]byte(fmt.Sprintf(`{"repository":{"pullRequest":{"id":"PR_%d","author":{"login":%q}}}}`, num, author)), out)
			}
		}
		return errors.New("test: GitHub isn't reachable")
	}
}

func inProgress(num, pr int) epic.Node {
	n := node(num, epic.NodeInProgress)
	n.PR = pr
	return n
}

// The PR fullsend's code agent opened for a piece is assigned to you once,
// whether its run is still live or already over. A PR someone else opened
// for the piece is left alone. Unassigning yourself sticks; a new PR on
// the piece is assigned in turn.
func TestAssignFullsendPRs(t *testing.T) {
	d, g := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Hour),
		inProgress(2, 20),         // fullsend's PR, run still live
		inProgress(3, 30),         // a person's PR closes it
		inProgress(4, 40),         // fullsend's PR, run over
		node(5, epic.NodeRunning), // no PR yet
		inProgress(6, 60),         // the run failed: not fullsend's PR
		inProgress(7, 70),         // no run of gh-hud's
	)
	start := time.Now().Add(-time.Hour)
	done := start.Add(time.Minute)
	d.mu.Lock()
	d.fullsend = []fullsendRun{
		{Epic: "acme/app#100", Piece: "acme/app#2", Started: start, Status: RunRunning},
		{Epic: "acme/app#100", Piece: "acme/app#3", Started: start, Status: RunOK, Finished: &done},
		{Epic: "acme/app#100", Piece: "acme/app#4", Started: start, Status: RunOK, Finished: &done, PR: 40},
		{Epic: "acme/app#100", Piece: "acme/app#5", Started: start, Status: RunRunning},
		{Epic: "acme/app#100", Piece: "acme/app#6", Started: start, Status: RunFailed, Finished: &done},
	}
	d.mu.Unlock()
	reads := 0
	prGitHub(d, map[int]string{20: "fullsend-ai-coder[bot]", 30: "alice", 40: "acme-coder", 60: "fullsend-ai-coder", 70: "fullsend-ai-coder"}, &reads)

	d.assignFullsendPRs(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_20→U_me PR_40→U_me" {
		t.Errorf("assigned %s", got)
	}
	if reads != 3 {
		t.Errorf("read %d PRs, want #20, #30 and #40", reads)
	}
	d.mu.Lock()
	for _, f := range d.fullsend {
		want := map[string]int{"acme/app#2": 20, "acme/app#3": 30, "acme/app#4": 40}[f.Piece]
		if f.AssignedPR != want {
			t.Errorf("%s: assigned_pr = %d, want %d", f.Piece, f.AssignedPR, want)
		}
	}
	d.mu.Unlock()

	// Each PR is handled once: you can unassign yourself.
	g.assigned, reads = nil, 0
	d.assignFullsendPRs(context.Background())
	if len(g.assigned) != 0 || reads != 0 {
		t.Errorf("second pass: assigned %v, read %d", g.assigned, reads)
	}

	// fullsend opens a new PR for #2: it's assigned in turn, and the
	// choice survives a restart.
	d.mu.Lock()
	d.epics[0].Plan.Nodes[0].PR = 21
	d.mu.Unlock()
	prGitHub(d, map[int]string{21: "fullsend-ai-coder"}, &reads)
	d.assignFullsendPRs(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_21→U_me" {
		t.Errorf("new PR: assigned %s", got)
	}
	d2, err := New(Options{Root: t.TempDir(), StateDir: d.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	d2.mu.Lock()
	defer d2.mu.Unlock()
	if f := d2.fullsend[0]; f.Piece != "acme/app#2" || f.AssignedPR != 21 {
		t.Errorf("reloaded = %+v", f)
	}
}

// A PR GitHub can't read now is asked about again on the next check. An
// assignment GitHub refuses is tried on assignTries checks, then left
// alone with one note. A check its deadline cuts off counts no try.
func TestAssignFullsendPRsFailures(t *testing.T) {
	d, g := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Hour), inProgress(2, 20))
	d.mu.Lock()
	d.fullsend = []fullsendRun{{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunRunning}}
	d.mu.Unlock()
	run := func() fullsendRun {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.fullsend[0]
	}
	reads := 0
	prGitHub(d, nil, &reads) // GitHub doesn't know #20 yet
	d.assignFullsendPRs(context.Background())
	if f := run(); f.AssignedPR != 0 || f.AssignTries != 0 {
		t.Errorf("unread PR marked: %+v", f)
	}

	// Cut off by the check's deadline: not a try.
	prGitHub(d, map[int]string{20: "fullsend-ai-coder"}, &reads)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d.assignFullsendPRs(ctx)
	if f := run(); f.AssignedPR != 0 || f.AssignTries != 0 {
		t.Errorf("a cancelled check counted: %+v", f)
	}

	g.assignErr = errors.New("Resource not accessible")
	for i := 1; i < assignTries; i++ {
		d.assignFullsendPRs(context.Background())
		if f := run(); f.AssignedPR != 0 || f.AssignTries != i {
			t.Fatalf("try %d: %+v", i, f)
		}
		if notes := d.epicPass(); len(notes) != 0 {
			t.Fatalf("try %d noted %v", i, notes)
		}
	}
	d.assignFullsendPRs(context.Background())
	if f := run(); f.AssignedPR != 20 || f.AssignTries != 0 {
		t.Errorf("after %d tries: %+v", assignTries, f)
	}
	notes := d.epicPass()
	if len(notes) != 1 || !strings.Contains(notes[0], "couldn't assign acme/app#20, fullsend's PR for acme/app#2, to you after 3 tries: Resource not accessible") {
		t.Errorf("notes = %v", notes)
	}
	reads = 0
	d.assignFullsendPRs(context.Background())
	if reads != 0 {
		t.Errorf("a PR given up on was read again")
	}
}

// A blip passes: the next check assigns the PR.
func TestAssignFullsendPRsRetries(t *testing.T) {
	d, g := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Hour), inProgress(2, 20))
	d.mu.Lock()
	d.fullsend = []fullsendRun{{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunRunning}}
	d.mu.Unlock()
	reads := 0
	prGitHub(d, map[int]string{20: "fullsend-ai-coder"}, &reads)
	g.assignErr = errors.New("502 Bad Gateway")
	d.assignFullsendPRs(context.Background())
	g.assignErr = nil
	d.assignFullsendPRs(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_20→U_me" {
		t.Errorf("assigned %s", got)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if f := d.fullsend[0]; f.AssignedPR != 20 || f.AssignTries != 0 {
		t.Errorf("run = %+v", f)
	}
}

// A piece run again goes by its newest run: an older failed run doesn't
// keep the new run's PR from you. A piece of an epic that isn't approved
// is left alone.
func TestAssignFullsendPRsNewestRun(t *testing.T) {
	d, g := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Hour), inProgress(2, 20))
	d.mu.Lock()
	d.epics = append(d.epics, epic.Epic{Ref: "acme/app#200", State: epic.StateReading,
		Plan: &epic.Plan{ID: "p2", Nodes: []epic.Node{inProgress(9, 90)}}})
	old, done := time.Now().Add(-2*time.Hour), time.Now().Add(-90*time.Minute)
	d.fullsend = []fullsendRun{
		{Epic: "acme/app#100", Piece: "acme/app#2", Started: old, Status: RunFailed, Finished: &done},
		{Epic: "acme/app#200", Piece: "acme/app#9", Started: old, Status: RunRunning},
		{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunRunning},
	}
	d.mu.Unlock()
	reads := 0
	prGitHub(d, map[int]string{20: "fullsend-ai-coder", 90: "fullsend-ai-coder"}, &reads)
	d.assignFullsendPRs(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_20→U_me" {
		t.Errorf("assigned %s", got)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fullsend[0].AssignedPR != 0 || d.fullsend[2].AssignedPR != 20 {
		t.Errorf("runs = %+v", d.fullsend)
	}
}

// Who you are is read once. A read that fails, or says no one, is an
// assignment GitHub refused; a PR GitHub doesn't know is read again.
func TestViewerID(t *testing.T) {
	d, g := fullsendDispatcher(t)
	viewer, answer := 0, `{"viewer":{"id":"U_me"}}`
	d.ghQuery = func(_ context.Context, q string, out any) error {
		switch {
		case q == "query { viewer { id } }":
			viewer++
			if answer == "" {
				return errors.New("502 Bad Gateway")
			}
			return json.Unmarshal([]byte(answer), out)
		case strings.Contains(q, "pullRequest(number: 5)"):
			return json.Unmarshal([]byte(`{"repository":{"pullRequest":null}}`), out)
		}
		return errors.New("test: unexpected query " + q)
	}
	ctx := context.Background()
	if err := d.assignMe(ctx, "I_1"); err != nil {
		t.Fatal(err)
	}
	if err := d.assignMe(ctx, "I_2"); err != nil {
		t.Fatal(err)
	}
	if viewer != 1 || strings.Join(g.assigned, " ") != "I_1→U_me I_2→U_me" {
		t.Errorf("viewer read %d times, assigned %v", viewer, g.assigned)
	}

	d.mu.Lock()
	d.viewer = ""
	d.mu.Unlock()
	answer = ""
	if err := d.assignMe(ctx, "I_3"); err == nil || !strings.Contains(err.Error(), "read who you are: 502 Bad Gateway") {
		t.Errorf("err = %v", err)
	}
	answer = `{"viewer":{"id":""}}`
	if err := d.assignMe(ctx, "I_3"); err == nil || err.Error() != "GitHub didn't say who you are" {
		t.Errorf("err = %v", err)
	}
	if _, _, err := d.prAuthor(ctx, "acme/app", 5); err == nil || err.Error() != "acme/app#5 isn't a PR GitHub knows" {
		t.Errorf("err = %v", err)
	}
	if _, _, err := d.prAuthor(ctx, "acme", 5); err == nil || !strings.Contains(err.Error(), "bad repo") {
		t.Errorf("err = %v", err)
	}
}

// trackFullsend assigns PRs even when no run is live.
func TestTrackFullsendAssigns(t *testing.T) {
	d, g := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Hour), inProgress(2, 20))
	done := time.Now()
	d.mu.Lock()
	d.fullsend = []fullsendRun{{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunOK, Finished: &done, PR: 20}}
	d.mu.Unlock()
	reads := 0
	prGitHub(d, map[int]string{20: "fullsend-ai-coder"}, &reads)
	d.trackFullsend(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_20→U_me" {
		t.Errorf("assigned %s", got)
	}
}

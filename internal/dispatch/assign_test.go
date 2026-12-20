package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jflowers/gh-hud/internal/epic"
)

func TestIsFsCode(t *testing.T) {
	for _, c := range []struct {
		body string
		want bool
	}{
		{"/fs-code", true},
		{"/fs-code\n\nthe epic", true},
		{"  /fs-code please", true},
		{"/fs-codex", false},
		{"/fs-fix /fs-code", false},
		{"please run /fs-code", false},
		{"", false},
		{"/fs-review\n/fs-code\n", false},
	} {
		if got := isFsCode(c.body); got != c.want {
			t.Errorf("isFsCode(%q) = %v, want %v", c.body, got, c.want)
		}
	}
}

// savedRuns are the fullsend runs as the owner saved them, the file a
// restart and the followers read.
func savedRuns(t *testing.T, d *Dispatcher) []fullsendRun {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(d.o().StateDir, fullsendRunsName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var fs []fullsendRun
	if err := json.Unmarshal(raw, &fs); err != nil {
		t.Fatal(err)
	}
	return fs
}

// seedRuns gives the dispatcher fullsend runs, as a restart loading them
// would.
func seedRuns(d *Dispatcher, fs ...fullsendRun) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.fullsend = fs
	d.saveFullsendLocked()
}

// errLong is a GitHub error longer than History keeps.
var errLong = errors.New("Resource not accessible by integration: " + strings.Repeat("x", 300))

// clipped reports whether s is errLong as History keeps it: 200
// characters, the last an ellipsis.
func clipped(s string) bool {
	return utf8.RuneCountInString(s) == 200 && strings.HasSuffix(s, "…") && strings.HasPrefix(s, "Resource not accessible by integration: xxx")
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

// A long refusal is clipped to what History keeps, in History and in the
// note alike.
func TestFullsendPieceAssignRefusedClipped(t *testing.T) {
	d, g := fullsendDispatcher(t)
	g.assignErr = errLong
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
	d.AutoDispatch(context.Background(), nil)
	if h := d.CommentHistory(); len(h) != 1 || !clipped(h[0].AssignErr) {
		t.Errorf("history = %+v", h)
	}
	if notes := d.epicPass(); len(notes) != 1 || !strings.HasSuffix(notes[0], "…") {
		t.Errorf("notes = %v", notes)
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
	seedRuns(d,
		fullsendRun{Epic: "acme/app#100", Piece: "acme/app#2", Started: start, Status: RunRunning},
		fullsendRun{Epic: "acme/app#100", Piece: "acme/app#3", Started: start, Status: RunOK, Finished: &done},
		fullsendRun{Epic: "acme/app#100", Piece: "acme/app#4", Started: start, Status: RunOK, Finished: &done, PR: 40},
		fullsendRun{Epic: "acme/app#100", Piece: "acme/app#5", Started: start, Status: RunRunning},
		fullsendRun{Epic: "acme/app#100", Piece: "acme/app#6", Started: start, Status: RunFailed, Finished: &done},
	)
	reads := 0
	prGitHub(d, map[int]string{20: "fullsend-ai-coder[bot]", 30: "alice", 40: "acme-coder", 60: "fullsend-ai-coder", 70: "fullsend-ai-coder"}, &reads)

	d.assignFullsendPRs(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_20→U_me PR_40→U_me" {
		t.Errorf("assigned %s", got)
	}
	if reads != 3 {
		t.Errorf("read %d PRs, want #20, #30 and #40", reads)
	}
	for _, f := range savedRuns(t, d) {
		want := map[string]int{"acme/app#2": 20, "acme/app#3": 30, "acme/app#4": 40}[f.Piece]
		if f.AssignedPR != want {
			t.Errorf("%s: assigned_pr = %d, want %d", f.Piece, f.AssignedPR, want)
		}
	}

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
	if f := savedRuns(t, d)[0]; f.Piece != "acme/app#2" || f.AssignedPR != 21 {
		t.Errorf("saved = %+v", f)
	}
}

// A PR GitHub can't read now is asked about again on the next check. An
// assignment GitHub refuses is tried on assignTries checks, then left
// alone with one note. A check its deadline cuts off counts no try.
func TestAssignFullsendPRsFailures(t *testing.T) {
	d, g := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Hour), inProgress(2, 20))
	seedRuns(d, fullsendRun{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunRunning})
	run := func() fullsendRun { return savedRuns(t, d)[0] }
	reads := 0
	prGitHub(d, nil, &reads) // GitHub doesn't know #20 yet
	d.assignFullsendPRs(context.Background())
	if f := run(); f.AssignedPR != 0 || f.AssignTries != 0 {
		t.Errorf("unread PR marked: %+v", f)
	}

	// Cut off by the check's deadline before the PR is read: not a try.
	prGitHub(d, map[int]string{20: "fullsend-ai-coder"}, &reads)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d.assignFullsendPRs(ctx)
	if f := run(); f.AssignedPR != 0 || f.AssignTries != 0 {
		t.Errorf("a cancelled check counted: %+v", f)
	}

	// Cut off by the deadline while GitHub is assigning: not a try either,
	// and the next check assigns it.
	ctx, cancel = context.WithCancel(context.Background())
	g.onAssign = func() error { cancel(); return context.Canceled }
	d.assignFullsendPRs(ctx)
	if f := run(); f.AssignedPR != 0 || f.AssignTries != 0 {
		t.Errorf("a check cut off mid-assignment counted: %+v", f)
	}
	if notes := d.epicPass(); len(notes) != 0 {
		t.Errorf("a cut-off noted %v", notes)
	}
	g.onAssign = nil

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
	seedRuns(d, fullsendRun{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunRunning})
	reads := 0
	prGitHub(d, map[int]string{20: "fullsend-ai-coder"}, &reads)
	g.assignErr = errors.New("502 Bad Gateway")
	d.assignFullsendPRs(context.Background())
	g.assignErr = nil
	d.assignFullsendPRs(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_20→U_me" {
		t.Errorf("assigned %s", got)
	}
	if f := savedRuns(t, d)[0]; f.AssignedPR != 20 || f.AssignTries != 0 {
		t.Errorf("saved = %+v", f)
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
	d.mu.Unlock()
	old, done := time.Now().Add(-2*time.Hour), time.Now().Add(-90*time.Minute)
	seedRuns(d,
		fullsendRun{Epic: "acme/app#100", Piece: "acme/app#2", Started: old, Status: RunFailed, Finished: &done},
		fullsendRun{Epic: "acme/app#200", Piece: "acme/app#9", Started: old, Status: RunRunning},
		fullsendRun{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunRunning},
	)
	reads := 0
	prGitHub(d, map[int]string{20: "fullsend-ai-coder", 90: "fullsend-ai-coder"}, &reads)
	d.assignFullsendPRs(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_20→U_me" {
		t.Errorf("assigned %s", got)
	}
	if fs := savedRuns(t, d); fs[0].AssignedPR != 0 || fs[1].AssignedPR != 0 || fs[2].AssignedPR != 20 {
		t.Errorf("saved = %+v", fs)
	}
}

// Who you are is read once. A read that fails, or says no one, is an
// assignment GitHub refused; a PR GitHub doesn't know is read again.
func TestViewerID(t *testing.T) {
	viewer, answer := 0, `{"viewer":{"id":"U_me"}}`
	github := func(d *Dispatcher) {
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
	}
	d, g := fullsendDispatcher(t)
	github(d)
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

	// A dispatcher that hasn't read who you are yet.
	d, _ = fullsendDispatcher(t)
	github(d)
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
	seedRuns(d, fullsendRun{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunOK, Finished: &done, PR: 20})
	reads := 0
	prGitHub(d, map[int]string{20: "fullsend-ai-coder"}, &reads)
	d.trackFullsend(context.Background())
	if got := strings.Join(g.assigned, " "); got != "PR_20→U_me" {
		t.Errorf("assigned %s", got)
	}
}

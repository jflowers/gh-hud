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

// A PR GitHub can't read now is asked about again on the next check; an
// assignment GitHub refuses is noted once, not retried every check.
func TestAssignFullsendPRsFailures(t *testing.T) {
	d, g := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Hour), inProgress(2, 20))
	d.mu.Lock()
	d.fullsend = []fullsendRun{{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-time.Hour), Status: RunRunning}}
	d.mu.Unlock()
	reads := 0
	prGitHub(d, nil, &reads)
	d.assignFullsendPRs(context.Background())
	d.mu.Lock()
	if f := d.fullsend[0]; f.AssignedPR != 0 {
		t.Errorf("unread PR marked handled: %+v", f)
	}
	d.mu.Unlock()

	prGitHub(d, map[int]string{20: "fullsend-ai-coder"}, &reads)
	g.assignErr = errors.New("Resource not accessible")
	d.assignFullsendPRs(context.Background())
	notes := d.epicPass()
	if len(notes) != 1 || !strings.Contains(notes[0], "couldn't assign acme/app#20, fullsend's PR for acme/app#2, to you: Resource not accessible") {
		t.Errorf("notes = %v", notes)
	}
	reads = 0
	d.assignFullsendPRs(context.Background())
	if reads != 0 {
		t.Errorf("a refused assignment was retried")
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

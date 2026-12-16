package dispatch

import (
	"context"
	"encoding/json"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/model"
)

func TestMootReason(t *testing.T) {
	pr := func(head, merge string, ci model.CIState, other bool) model.Item {
		return model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 1, HeadOID: head, Merge: merge, CI: ci, OtherAppr: other}
	}
	start := func(head, merge string, ci model.CIState, other bool) *StartState {
		return &StartState{Head: head, Merge: merge, CI: ci, OtherAppr: other}
	}
	for _, tc := range []struct {
		name  string
		task  Task
		start *StartState
		now   model.Item
		want  string
	}{
		{"review, head moved", TaskReview, start("a", " ", model.CIOK, false), pr("b", " ", model.CIOK, false), "new commits since the review started"},
		{"review, approved by another", TaskReview, start("a", " ", model.CIOK, false), pr("a", " ", model.CIOK, true), "approved by someone else"},
		{"review, already approved at start", TaskReview, start("a", " ", model.CIOK, true), pr("a", " ", model.CIOK, true), ""},
		{"review, head unknown now", TaskReview, start("a", " ", model.CIOK, false), pr("", " ", model.CIOK, false), ""},
		{"rebase, conflict cleared on same head", TaskRebase, start("a", "⚠️", model.CIOK, false), pr("a", " ", model.CIOK, false), "the conflict cleared without this run"},
		{"rebase, the run pushed", TaskRebase, start("a", "⚠️", model.CIOK, false), pr("b", " ", model.CIOK, false), ""},
		{"rebase, mergeability unknown", TaskRebase, start("a", "⚠️", model.CIOK, false), pr("a", "?", model.CIOK, false), ""},
		{"ci, green on same head", TaskCI, start("a", " ", model.CIFail, false), pr("a", " ", model.CIOK, false), "checks pass without this run"},
		{"ci, still pending", TaskCI, start("a", " ", model.CIFail, false), pr("a", " ", model.CIPending, false), ""},
		{"ci, the run pushed", TaskCI, start("a", " ", model.CIFail, false), pr("b", " ", model.CIOK, false), ""},
		{"feedback never on signals", TaskFeedback, start("a", " ", model.CIOK, false), pr("b", " ", model.CIOK, true), ""},
		{"no start state (older record)", TaskReview, nil, pr("b", " ", model.CIOK, false), ""},
		// A start from a notification-only row: empty, so an approval that
		// was there all along mustn't look new (fullsend-ai/fullsend#9265).
		{"review, start had no head", TaskReview, &StartState{}, pr("b", " ", model.CIOK, true), ""},
		{"ci, start had no head", TaskCI, &StartState{}, pr("b", " ", model.CIOK, false), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := mootReason(Record{Task: tc.task, Start: tc.start}, tc.now)
			if got != tc.want {
				t.Errorf("mootReason = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMootClosed(t *testing.T) {
	for _, tc := range []struct{ kind, state, want string }{
		{"PullRequest", "MERGED", "PR merged"},
		{"PullRequest", "CLOSED", "PR closed"},
		{"Issue", "CLOSED", "issue closed"},
		{"PullRequest", "OPEN", ""},
		{"Issue", "OPEN", ""},
	} {
		if got := mootClosed(tc.kind, tc.state); got != tc.want {
			t.Errorf("mootClosed(%s, %s) = %q, want %q", tc.kind, tc.state, got, tc.want)
		}
	}
}

// startSleeper starts a local "agent" the test can cancel.
func startSleeper(t *testing.T) *exec.Cmd {
	t.Helper()
	cmd := exec.Command("sleep", "60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	return cmd
}

// waitStopped waits for cmd to be stopped by a cancel.
func waitStopped(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cmd.Process.Signal(syscall.Signal(0)) != nil {
			return
		}
		var ws syscall.WaitStatus
		if pid, _ := syscall.Wait4(cmd.Process.Pid, &ws, syscall.WNOHANG, nil); pid == cmd.Process.Pid {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("process not stopped")
}

// A review run whose PR got new commits is cancelled on the second pass
// that finds it moot, and finishes with the moot reason, not as a run you
// cancelled.
func TestCancelMootReview(t *testing.T) {
	_, work := setupClone(t)
	start := strings.TrimSpace(gitRun(t, work, "rev-parse", "HEAD"))
	d := newTestDispatcher(t, "refuse")
	d.export = func(context.Context, Machine, string, string) (string, error) {
		return `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[{"type":"text","text":"reviewing"}]}]}`, nil
	}
	cmd := startSleeper(t)
	rec := Record{Task: TaskReview, Ref: "acme/r#1", Repo: "acme/r", Num: 1, Dir: work, PID: cmd.Process.Pid,
		StartedAt: time.Now().UTC(), StartHead: start, SessionID: "ses_1", Runner: "local",
		Start: &StartState{Head: "aaa", Merge: " ", CI: model.CIOK}}
	d.records = []Record{rec}
	runs := []Run{{ID: runID(rec), Ref: rec.Ref, Task: rec.Task, Status: RunRunning}}
	items := []model.Item{{Kind: model.KindPR, Repo: "acme/r", Num: 1, HeadOID: "bbb", Merge: " ", CI: model.CIOK}}

	if msgs := d.cancelMoot(context.Background(), items, runs); len(msgs) != 0 {
		t.Fatalf("first pass = %q, want nothing cancelled yet", msgs)
	}
	if d.snapshot()[0].Cancelled {
		t.Fatal("cancelled on the first pass")
	}
	msgs := d.cancelMoot(context.Background(), items, runs)
	if len(msgs) != 1 || !strings.Contains(msgs[0], "no longer needed: new commits since the review started") {
		t.Fatalf("second pass = %q, want the run cancelled as moot", msgs)
	}
	waitStopped(t, cmd)
	code := -1
	d.finishRecord(rec, &code, false)
	got := d.snapshot()[0]
	if !got.Cancelled || got.Moot == "" || got.FailReason != mootPrefix+"new commits since the review started" {
		t.Errorf("record = cancelled %v moot %q reason %q, want cancelled as moot", got.Cancelled, got.Moot, got.FailReason)
	}
	if r := d.Runs(context.Background())[0]; r.Moot == "" || r.Status != RunSuperseded || runHold(r.Ref, []Run{r}) != "" {
		t.Errorf("run moot %q hold %q, want moot and no merge hold", r.Moot, runHold(r.Ref, []Run{r}))
	}
}

// A pass that no longer finds the run moot starts the count over.
func TestCancelMootNeedsTwoInARow(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	rec := Record{Task: TaskCI, Ref: "acme/r#1", Repo: "acme/r", Num: 1, PID: 1 << 30,
		StartedAt: time.Now().UTC(), Runner: "local", Start: &StartState{Head: "aaa", Merge: " ", CI: model.CIFail}}
	d.records = []Record{rec}
	runs := []Run{{ID: runID(rec), Ref: rec.Ref, Task: rec.Task, Status: RunRunning}}
	green := []model.Item{{Kind: model.KindPR, Repo: "acme/r", Num: 1, HeadOID: "aaa", Merge: " ", CI: model.CIOK}}
	pending := []model.Item{{Kind: model.KindPR, Repo: "acme/r", Num: 1, HeadOID: "aaa", Merge: " ", CI: model.CIPending}}
	for i, items := range [][]model.Item{green, pending, green} {
		if msgs := d.cancelMoot(context.Background(), items, runs); len(msgs) != 0 {
			t.Fatalf("pass %d = %q, want nothing cancelled", i+1, msgs)
		}
	}
	if d.snapshot()[0].Cancelled {
		t.Error("cancelled without two moot passes in a row")
	}
}

// A run whose PR left the items is looked up on GitHub: merged cancels it.
func TestCancelMootMerged(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	cmd := startSleeper(t)
	rec := Record{Task: TaskFeedback, Ref: "acme/r#7", Repo: "acme/r", Num: 7, PID: cmd.Process.Pid,
		StartedAt: time.Now().UTC(), Runner: "local"}
	d.records = []Record{rec}
	asked := 0
	d.ghQuery = func(_ context.Context, q string, out any) error {
		asked++
		if !strings.Contains(q, `owner: "acme", name: "r"`) || !strings.Contains(q, "issueOrPullRequest(number: 7)") {
			t.Errorf("query = %s", q)
		}
		return json.Unmarshal([]byte(`{"repository":{"issueOrPullRequest":{"__typename":"PullRequest","state":"MERGED"}}}`), out)
	}
	runs := []Run{{ID: runID(rec), Ref: rec.Ref, Task: rec.Task, Status: RunRunning}}
	if msgs := d.cancelMoot(context.Background(), nil, runs); len(msgs) != 0 {
		t.Fatalf("first pass = %q", msgs)
	}
	msgs := d.cancelMoot(context.Background(), nil, runs)
	if len(msgs) != 1 || !strings.Contains(msgs[0], "no longer needed: PR merged") {
		t.Fatalf("second pass = %q, want cancelled as merged", msgs)
	}
	if asked != 2 {
		t.Errorf("asked GitHub %d times, want 2 (once per pass while confirming)", asked)
	}
	if got := d.snapshot()[0]; !got.Cancelled || got.Moot != "PR merged" {
		t.Errorf("record cancelled %v moot %q", got.Cancelled, got.Moot)
	}
}

// An open item missing from the items is looked up at most every
// mootLookupEvery.
func TestMootLookupThrottled(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	rec := Record{Task: TaskIssue, Ref: "acme/r#3", Repo: "acme/r", Num: 3, PID: 1 << 30,
		StartedAt: time.Now().UTC(), Runner: "local"}
	d.records = []Record{rec}
	asked := 0
	d.ghQuery = func(_ context.Context, _ string, out any) error {
		asked++
		return json.Unmarshal([]byte(`{"repository":{"issueOrPullRequest":{"__typename":"Issue","state":"OPEN"}}}`), out)
	}
	runs := []Run{{ID: runID(rec), Ref: rec.Ref, Task: rec.Task, Status: RunRunning}}
	for range 3 {
		if msgs := d.cancelMoot(context.Background(), nil, runs); len(msgs) != 0 {
			t.Fatalf("cancelled an open issue's run: %q", msgs)
		}
	}
	if asked != 1 {
		t.Errorf("asked GitHub %d times, want 1", asked)
	}
}

// Finished runs, and runs you're already cancelling, are left alone.
func TestCancelMootSkipsDoneRuns(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	code := 0
	done := Record{Task: TaskReview, Ref: "acme/r#1", Repo: "acme/r", Num: 1, ExitCode: &code,
		StartedAt: time.Now().UTC(), Start: &StartState{Head: "aaa"}}
	going := Record{Task: TaskReview, Ref: "acme/r#2", Repo: "acme/r", Num: 2, Cancelled: true,
		StartedAt: time.Now().UTC().Add(time.Second), Start: &StartState{Head: "aaa"}}
	d.records = []Record{done, going}
	runs := []Run{{ID: runID(done), Status: RunRunning}, {ID: runID(going), Status: RunRunning}}
	items := []model.Item{
		{Kind: model.KindPR, Repo: "acme/r", Num: 1, HeadOID: "bbb"},
		{Kind: model.KindPR, Repo: "acme/r", Num: 2, HeadOID: "bbb"},
	}
	for range 2 {
		if msgs := d.cancelMoot(context.Background(), items, runs); len(msgs) != 0 {
			t.Fatalf("cancelMoot = %q, want nothing", msgs)
		}
	}
}

// A moot run holds no merge unless it left commits behind, and doesn't
// count as a round.
func TestMootRunHold(t *testing.T) {
	now := time.Now()
	r := Run{Ref: "acme/r#1", Task: TaskCI, Status: RunSuperseded, Moot: "checks pass without this run", FinishedAt: &now}
	if h := runHold(r.Ref, []Run{r}); h != "" {
		t.Errorf("hold = %q, want none", h)
	}
	r.Status, r.Left = RunLeftWork, []string{"1 unpushed commit"}
	if h := runHold(r.Ref, []Run{r}); !strings.Contains(h, "left work") {
		t.Errorf("hold = %q, want left work", h)
	}
}

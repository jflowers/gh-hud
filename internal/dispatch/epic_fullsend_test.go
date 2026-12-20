package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// fullsendDispatcher runs acme's epic pieces through fullsend, with a hub
// checkout index (auto-dispatch needs a machine) and a GitHub that knows
// issue numbers and records comments.
func fullsendDispatcher(t *testing.T) (*Dispatcher, *commentGitHub) {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	d.opts.Tasks = queueTasks()
	d.opts.Tasks["issue"] = config.TaskConfig{Command: "/uf.run-pipeline-plan #{num}"}
	d.opts.Epics = config.EpicsConfig{MaxActive: 1, MaxRuns: 2, Runner: map[string]string{"acme": config.RunnerFullsend}}
	ix, err := ghws.Discover(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d.opts.LocalIndex = ix
	g := &commentGitHub{}
	d.ghMutate = g.mutate
	d.ghQuery = func(_ context.Context, q string, out any) error {
		if q == "query { viewer { id } }" {
			return json.Unmarshal([]byte(`{"viewer":{"id":"U_me"}}`), out)
		}
		if !strings.Contains(q, "issueOrPullRequest") {
			return errors.New("test: GitHub isn't reachable")
		}
		return json.Unmarshal([]byte(`{"repository":{"issueOrPullRequest":{"id":"I_1"}}}`), out)
	}
	return d, g
}

// A ready piece in a fullsend org starts by posting /fs-code with the
// epic's context, on no machine and in no checkout. The post is a run: it
// holds the epic's one active slot, shows in History, and marks the piece
// running on fullsend.
func TestFullsendPieceStarts(t *testing.T) {
	d, g := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady), node(3, epic.NodeReady))
	msgs := d.AutoDispatch(context.Background(), nil)
	if len(msgs) != 1 || msgs[0] != "epic acme/app#100: started acme/app#2 → fullsend" {
		t.Fatalf("msgs = %v", msgs)
	}
	if len(g.bodies) != 1 {
		t.Fatalf("posted %d comments", len(g.bodies))
	}
	body := g.bodies[0]
	for _, want := range []string{"/fs-code\n\n", "piece of epic acme/app#100 (The epic)", "- Never weaken a guard.", "- Keep promotion human"} {
		if !strings.Contains(body, want) {
			t.Errorf("body lacks %q:\n%s", want, body)
		}
	}
	if !strings.HasPrefix(body, "/fs-code\n") {
		t.Errorf("the command isn't the first word of the first line:\n%s", body)
	}
	// fullsend works the piece for you: the issue is assigned to you.
	if strings.Join(g.assigned, " ") != "I_1→U_me" {
		t.Errorf("assigned %v, want the piece's issue", g.assigned)
	}
	hist := d.CommentHistory()
	if len(hist) != 1 || hist[0].Name != "fs-code" || hist[0].Epic != "acme/app#100" || hist[0].Ref != "acme/app#2" || hist[0].URL == "" {
		t.Errorf("history = %+v", hist)
	}
	rows := rowsByRef(d.Plan(nil, nil))
	if r := rows["acme/app#2"]; r.Stage.Kind != StageRunning {
		t.Errorf("acme/app#2: %+v, want running", r.Stage)
	}
	if r := rows["acme/app#3"]; r.Stage.Kind != StageWait || r.Stage.Reason != "epic: 1 active (max 1)" {
		t.Errorf("acme/app#3: %+v, want waiting for the slot", r.Stage)
	}
	es := d.EpicsWithRuns(nil)
	if n := es[0].Plan.Nodes[0]; n.State != epic.NodeRunning || n.Note != "on fullsend" {
		t.Errorf("piece = %s %q, want running on fullsend", n.State, n.Note)
	}
	if es := d.Epics(); es[0].Runs != 1 {
		t.Errorf("runs = %d, want the post counted", es[0].Runs)
	}
	// Nothing else posts while it runs.
	if msgs := d.AutoDispatch(context.Background(), nil); len(msgs) != 0 || len(g.bodies) != 1 {
		t.Errorf("second pass: %v, %d posts", msgs, len(g.bodies))
	}
	// The runs survive a restart.
	d2, err := New(Options{Root: t.TempDir(), StateDir: d.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	if rs := d2.fullsendRuns(); len(rs) != 1 || rs[0].Status != RunRunning || rs[0].Machine != fullsendMachine {
		t.Errorf("reloaded = %+v", rs)
	}
}

// A post GitHub refuses is no run: the piece pauses like a start that
// failed, and History has the failure.
func TestFullsendPieceStartFails(t *testing.T) {
	d, g := fullsendDispatcher(t)
	g.err = errors.New("Resource not accessible")
	withEpic(d, time.Now().Add(-time.Minute), node(2, epic.NodeReady))
	msgs := d.AutoDispatch(context.Background(), nil)
	if len(msgs) != 1 || !strings.Contains(msgs[0], "post /fs-code on acme/app#2: Resource not accessible") {
		t.Fatalf("msgs = %v", msgs)
	}
	if rs := d.fullsendRuns(); len(rs) != 0 {
		t.Errorf("runs = %+v", rs)
	}
	if h := d.CommentHistory(); len(h) != 1 || h[0].Err == "" {
		t.Errorf("history = %+v", h)
	}
}

func statusComment(line string, terminal bool, at time.Time) issueComment {
	body := "<!-- fullsend:agent-status:123 -->\n"
	if terminal {
		body += "<!-- fullsend:status:terminal -->\n"
	}
	return issueComment{Author: "fullsend-ai-coder", Bot: true, Body: body + line + "\n\n[View workflow run →](u)", Created: at, Updated: at}
}

func TestFullsendRunAdvance(t *testing.T) {
	start := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	ready := node(2, epic.NodeReady)
	started := statusComment("🤖 Code · Started 12:01 PM UTC", false, start.Add(time.Minute))
	failed := statusComment("🤖 Finished Code · ❌ Failure (tests failed) · Started 12:01 PM UTC · Completed 12:20 PM UTC", true, start.Add(time.Minute))
	ok := statusComment("🤖 Finished Code · ✅ Success · Started 12:01 PM UTC · Completed 12:20 PM UTC", true, start.Add(time.Minute))
	killed := statusComment("🤖 Code · ❌ Terminated · Started 12:01 PM UTC · Ended 12:30 PM UTC", true, start.Add(time.Minute))
	notice := issueComment{Author: "fullsend-ai-coder", Bot: true, Body: "No PR created — agent determined no changes needed", Created: start.Add(20 * time.Minute)}
	older := statusComment("🤖 Finished Code · ❌ Failure · Started 9:00 AM UTC", true, start.Add(-3*time.Hour))
	triage := statusComment("🤖 Finished Triage · ❌ Failure · Started 12:01 PM UTC", true, start.Add(time.Minute))
	human := issueComment{Author: "jflowers", Body: "<!-- fullsend:agent-status:9 -->\n🤖 Finished Code · ❌ Failure", Created: start.Add(time.Minute)}
	withPR := node(2, epic.NodeInProgress)
	withPR.PR = 40

	cases := []struct {
		name     string
		n        epic.Node
		cs       []issueComment
		after    time.Duration
		status   RunStatus
		reason   string // a part of it
		agent    string
		summary  string
		changed  bool
		prMarked int
	}{
		{"just posted", ready, nil, time.Minute, RunRunning, "", "", "", false, 0},
		{"started", ready, []issueComment{started}, 5 * time.Minute, RunRunning, "", started.Body[strings.Index(started.Body, "🤖"):strings.Index(started.Body, "\n\n")], "", true, 0},
		{"failed", ready, []issueComment{started, failed}, 25 * time.Minute, RunFailed, "❌ Failure (tests failed)", "", "", true, 0},
		{"terminated", ready, []issueComment{killed}, 35 * time.Minute, RunFailed, "❌ Terminated", "", "", true, 0},
		{"success waits for its PR", ready, []issueComment{ok, notice}, 25 * time.Minute, RunRunning, "", "", "", true, 0},
		{"its PR ends it", withPR, []issueComment{ok}, 25 * time.Minute, RunOK, "", "", "", true, 40},
		{"no status at all", ready, nil, 31 * time.Minute, RunUnknown, "posted no status", "", "", true, 0},
		{"an older run's status isn't this one's", ready, []issueComment{older}, 31 * time.Minute, RunUnknown, "posted no status", "", "", true, 0},
		{"triage's status isn't the code agent's", ready, []issueComment{triage}, 10 * time.Minute, RunRunning, "", "", "", false, 0},
		{"a person's comment isn't fullsend's", ready, []issueComment{human}, 10 * time.Minute, RunRunning, "", "", "", false, 0},
		{"started, never finished", ready, []issueComment{started}, 5 * time.Hour, RunUnknown, "hasn't finished", "", "", true, 0},
		{"the issue closed", node(2, epic.NodeDropped), nil, 10 * time.Minute, RunOK, "the issue was closed", "", "", true, 0},
		{"a failure keeps fullsend's notice", ready, []issueComment{failed, notice}, 25 * time.Minute, RunFailed, "Failure", "", "No PR created", true, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := fullsendRun{Epic: "acme/app#100", Piece: "acme/app#2", Started: start, Status: RunRunning}
			changed := f.advance(c.n, c.cs, start.Add(c.after))
			if f.Status != c.status || !strings.Contains(f.Reason, c.reason) || changed != c.changed || f.PR != c.prMarked {
				t.Errorf("got %s %q changed=%v pr=%d", f.Status, f.Reason, changed, f.PR)
			}
			if c.agent != "" && f.Agent != c.agent {
				t.Errorf("agent = %q, want %q", f.Agent, c.agent)
			}
			if !strings.Contains(f.Summary, c.summary) {
				t.Errorf("summary = %q, want %q", f.Summary, c.summary)
			}
			if f.live() != (f.Finished == nil) {
				t.Errorf("live %v, finished %v", f.live(), f.Finished)
			}
		})
	}

	// A success with no PR ends an hour on.
	f := fullsendRun{Piece: "acme/app#2", Started: start, Status: RunRunning}
	f.advance(ready, []issueComment{ok, notice}, start.Add(25*time.Minute))
	f.advance(ready, []issueComment{ok, notice}, start.Add(85*time.Minute))
	if f.Status != RunOK || f.Finished == nil || !strings.Contains(f.Summary, "No PR created") {
		t.Errorf("after the PR wait: %+v", f)
	}
}

// A fullsend run that ends without a PR gets the run report an agent run
// gets, and then the usual wait before the piece's next run.
func TestFullsendRunReport(t *testing.T) {
	d, _ := fullsendDispatcher(t)
	approved := time.Now().Add(-time.Hour)
	withEpic(d, approved, node(2, epic.NodeReady))
	ended := time.Now().Add(-2 * time.Minute)
	d.mu.Lock()
	d.fullsend = []fullsendRun{{Epic: "acme/app#100", Piece: "acme/app#2", Started: time.Now().Add(-30 * time.Minute),
		Status: RunFailed, Finished: &ended, Reason: "fullsend's code agent: 🤖 Finished Code · ❌ Failure", Summary: "tests failed"}}
	d.epicReviewsLocked()
	e := d.epics[0]
	d.mu.Unlock()
	rep, ok := e.Report("acme/app#2")
	if !ok || rep.On != "fullsend" || rep.Status != string(RunFailed) || rep.Verdict != epic.VerdictNone ||
		!strings.Contains(rep.Reason, "❌ Failure") || rep.Summary != "tests failed" {
		t.Fatalf("report = %+v (ok %v)", rep, ok)
	}
	if r := rowsByRef(d.Plan(nil, nil))["acme/app#2"]; r.Stage.Kind != StageWait || r.Stage.Reason != "epic: ran, no PR yet" {
		t.Errorf("after the run: %+v", r.Stage)
	}
	brief := pieceBrief(e, e.Plan.Nodes[0], d.fullsend[0].record(), rep)
	if !strings.Contains(brief, "gh-hud posted /fs-code on the issue") || strings.Contains(brief, "one-item plan file") {
		t.Errorf("brief:\n%s", brief)
	}
}

// gh-hud's agents leave the coder bot's PRs to fullsend in an org whose
// pieces run through fullsend; elsewhere they don't.
func TestFullsendOwnsCoderPRs(t *testing.T) {
	d, _ := fullsendDispatcher(t)
	conflict := model.Item{Kind: model.KindPR, Cats: model.CatMy | model.CatQueue, Repo: "acme/app", Num: 40,
		Merge: "⚠️", Author: "fullsend-ai-coder", UpdatedAt: time.Now().Add(-time.Hour)}
	// fullsend fixes it: /fs-fix stands in for the rebase agent
	// (fullsend_cases.go).
	if st := d.Stage(conflict, nil); st.Kind != StageNext || st.Task != TaskRebase || st.Reason != "/fs-fix fix merge conflicts" {
		t.Errorf("coder PR: %+v", st)
	}
	mine := conflict
	mine.Author = "jflowers"
	if st := d.Stage(mine, nil); st.Kind != StageNext || st.Task != TaskRebase {
		t.Errorf("my PR: %+v", st)
	}
	elsewhere := conflict
	elsewhere.Repo = "other/app"
	if st := d.Stage(elsewhere, nil); st.Kind != StageNext || st.Task != TaskRebase {
		t.Errorf("another org's coder PR: %+v", st)
	}
}

// The context is cut to its bound and keeps the command first.
func TestFullsendContextBound(t *testing.T) {
	e := epic.Epic{Ref: "acme/app#100", Title: "T", Plan: &epic.Plan{Rules: []string{strings.Repeat("x", 3*fullsendContextMax)}}}
	s := fullsendContext(e, node(2, epic.NodeReady))
	if len(s) > fullsendContextMax+200 || !strings.Contains(s, "[… cut]") {
		t.Errorf("context is %d bytes", len(s))
	}
}

// After a status check, a live run's issue is read and the run moved on;
// one that ends without a PR is a notice.
func TestTrackFullsend(t *testing.T) {
	d, _ := fullsendDispatcher(t)
	withEpic(d, time.Now().Add(-time.Hour), node(2, epic.NodeReady))
	start := time.Now().Add(-20 * time.Minute)
	d.mu.Lock()
	d.fullsend = []fullsendRun{{Epic: "acme/app#100", Piece: "acme/app#2", Started: start, Status: RunRunning}}
	d.mu.Unlock()
	var asked string
	d.ghQuery = func(_ context.Context, q string, out any) error {
		asked = q
		body, _ := json.Marshal("<!-- fullsend:agent-status:5 -->\n<!-- fullsend:status:terminal -->\n🤖 Finished Code · ❌ Failure · Started x")
		at := start.Add(time.Minute).UTC().Format(time.RFC3339)
		return json.Unmarshal([]byte(`{"repository":{"issue":{"comments":{"nodes":[
  {"author":{"__typename":"Bot","login":"fullsend-ai-coder"},"body":`+string(body)+`,"createdAt":"`+at+`","updatedAt":"`+at+`"}]}}}}`), out)
	}
	d.trackFullsend(context.Background())
	if !strings.Contains(asked, `repository(owner: "acme", name: "app") { issue(number: 2)`) {
		t.Errorf("query = %s", asked)
	}
	rs := d.fullsendRuns()
	if len(rs) != 1 || rs[0].Status != RunFailed || !strings.Contains(rs[0].Reason, "❌ Failure") {
		t.Fatalf("runs = %+v", rs)
	}
	if notes := d.epicPass(); len(notes) != 1 || !strings.Contains(notes[0], "fullsend's run on acme/app#2 ended without a PR") {
		t.Errorf("notes = %v", notes)
	}
}

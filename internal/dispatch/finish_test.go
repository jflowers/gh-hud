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

	"github.com/jflowers/gh-hud/internal/model"
)

func TestJudgeSession(t *testing.T) {
	out := `{"messages":[
		{"info":{"role":"user"},"parts":[{"type":"text","text":"/uf.fix-ci 9"}]},
		{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[{"type":"text","text":"Fixed the build."},{"type":"tool"}]},
		{"info":{"role":"assistant","error":{"name":"UnknownError","data":{"message":"APIConnectionError"}}},"parts":[{"type":"reasoning","text":"hm"},{"type":"text","text":""}]}
	]}`
	o, err := judgeSession(out)
	if err != nil {
		t.Fatal(err)
	}
	if o.code == nil || *o.code != 1 {
		t.Fatalf("code = %v, want 1", o.code)
	}
	if o.reason != "UnknownError: APIConnectionError" {
		t.Errorf("reason = %q", o.reason)
	}
	// The last message has no text: the summary comes from the last
	// assistant message that does.
	if o.summary != "Fixed the build." {
		t.Errorf("summary = %q", o.summary)
	}

	o, _ = judgeSession(`{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[{"type":"text","text":" Done: pushed 2 commits. "}]}]}`)
	if *o.code != 0 || o.reason != "" || o.summary != "Done: pushed 2 commits." {
		t.Errorf("ok session = %+v", o)
	}
}

func TestRunStatus(t *testing.T) {
	zero, one := 0, 1
	cases := []struct {
		name          string
		r             Record
		live, blocked bool
		want          RunStatus
	}{
		{"running", Record{}, true, false, RunRunning},
		{"blocked", Record{}, true, true, RunBlocked},
		{"ok", Record{ExitCode: &zero}, false, false, RunOK},
		{"failed outranks leftovers", Record{ExitCode: &one, Left: []string{"x"}}, false, false, RunFailed},
		{"left work", Record{ExitCode: &zero, Left: []string{"x"}}, false, false, RunLeftWork},
		{"unknown", Record{FinishedAt: &time.Time{}}, false, false, RunUnknown},
		{"superseded", Record{ExitCode: &one, Moot: "PR merged"}, false, false, RunSuperseded},
		{"superseded, still stopping", Record{Moot: "PR merged"}, true, false, RunRunning},
		{"superseded but left work", Record{ExitCode: &one, Moot: "PR merged", Left: []string{"x"}}, false, false, RunLeftWork},
	}
	for _, tc := range cases {
		if got := runStatus(tc.r, tc.live, tc.blocked); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestParseInspect(t *testing.T) {
	in := parseInspect("branch\tfeat/x\ndirty\t?? wip.txt\nunpushed\tabc123 wip commit\npushed\tdef456 fix\n" +
		"odirty\t/h/p/acme@oak/.uf/fullsend\t M openspec/x.md\nounpushed\t/h/p/acme@oak/.uf/fullsend\t0a1b2c spec\n")
	if in.branch != "feat/x" {
		t.Errorf("branch = %q", in.branch)
	}
	want := []string{
		"uncommitted ?? wip.txt",
		"unpushed abc123 wip commit",
		"overlay .uf/fullsend: uncommitted M openspec/x.md",
		"overlay .uf/fullsend: unpushed 0a1b2c spec",
	}
	if strings.Join(in.left, "|") != strings.Join(want, "|") {
		t.Errorf("left = %q, want %q", in.left, want)
	}
	if len(in.pushed) != 1 || in.pushed[0] != "def456 fix" {
		t.Errorf("pushed = %q", in.pushed)
	}
}

// setupOverlay gives work a stealth overlay the way ghws does: a separate
// clone next to the repo, linked in by an excluded top-level symlink.
func setupOverlay(t *testing.T, work string) (overlayUp, overlay string) {
	t.Helper()
	base := filepath.Dir(work)
	overlayUp = filepath.Join(base, "overlay-up")
	if err := os.MkdirAll(filepath.Join(overlayUp, ".opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, overlayUp, "init", "-b", "main")
	writeFile(t, filepath.Join(overlayUp, ".opencode", "cmd.md"), "v1\n")
	gitRun(t, overlayUp, "add", ".")
	gitRun(t, overlayUp, "commit", "-m", "o1")
	overlay = filepath.Join(base, ".uf", "work")
	if err := os.MkdirAll(filepath.Dir(overlay), 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, base, "clone", "-q", overlayUp, overlay)
	if err := os.Symlink("../.uf/work/.opencode", filepath.Join(work, ".opencode")); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(work, ".git", "info", "exclude"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(".opencode\n")
	f.Close()
	return overlayUp, overlay
}

func TestInspectCleanReturnsToDefault(t *testing.T) {
	upstream, work := setupClone(t)
	setupOverlay(t, work)
	start := strings.TrimSpace(gitRun(t, work, "rev-parse", "HEAD"))
	// The run worked on a PR branch and pushed it (simulated: the branch
	// tip is also on the remote).
	gitRun(t, work, "checkout", "-q", "-b", "pr-head")
	writeFile(t, filepath.Join(work, "fix.txt"), "fix\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-q", "-m", "the fix")
	gitRun(t, work, "push", "-q", "-u", "upstream", "pr-head")
	_ = upstream

	d := newTestDispatcher(t, "refuse")
	in := d.inspect(context.Background(), d.localMachine(), Record{Dir: work, StartHead: start, StartedAt: time.Now()})
	if in.err != "" || len(in.left) != 0 {
		t.Fatalf("inspection = %+v, want clean", in)
	}
	if !in.cleaned || in.branch != "main" {
		t.Errorf("branch = %q cleaned = %v, want back on main", in.branch, in.cleaned)
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "HEAD")); got != "main" {
		t.Errorf("checkout on %q, want main", got)
	}
	if len(in.pushed) != 1 || !strings.HasSuffix(in.pushed[0], "the fix") {
		t.Errorf("pushed = %q, want the fix", in.pushed)
	}
}

// The uf pipeline pushes a feature branch, opens its PR, and checks out
// the default branch again (and pulls it): the run still pushed the
// feature's commits, and only those (#272).
func TestInspectPushedThenBackOnDefault(t *testing.T) {
	upstream, work := setupClone(t)
	// An earlier run's branch, pushed two hours ago.
	gitRun(t, work, "checkout", "-q", "-b", "old")
	writeFile(t, filepath.Join(work, "old.txt"), "old\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-q", "-m", "earlier run")
	t.Setenv("GIT_COMMITTER_DATE", time.Now().Add(-2*time.Hour).Format(time.RFC3339))
	gitRun(t, work, "push", "-q", "upstream", "old")
	os.Unsetenv("GIT_COMMITTER_DATE")
	gitRun(t, work, "checkout", "-q", "main")

	started := time.Now()
	start := strings.TrimSpace(gitRun(t, work, "rev-parse", "HEAD"))
	gitRun(t, work, "checkout", "-q", "-b", "feat")
	writeFile(t, filepath.Join(work, "fix.txt"), "fix\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-q", "-m", "the fix")
	gitRun(t, work, "push", "-q", "-u", "upstream", "feat")
	// Someone else lands on main meanwhile; the run pulls it.
	writeFile(t, filepath.Join(upstream, "b.txt"), "b\n")
	gitRun(t, upstream, "add", ".")
	gitRun(t, upstream, "commit", "-q", "-m", "someone else")
	gitRun(t, work, "checkout", "-q", "main")
	gitRun(t, work, "pull", "-q", "--ff-only")

	d := newTestDispatcher(t, "refuse")
	in := d.inspect(context.Background(), d.localMachine(), Record{Dir: work, StartHead: start, StartedAt: started})
	if in.err != "" || len(in.left) != 0 || in.branch != "main" {
		t.Fatalf("inspection = %+v, want clean on main", in)
	}
	if len(in.pushed) != 1 || !strings.HasSuffix(in.pushed[0], " the fix") {
		t.Errorf("pushed = %q, want just the fix", in.pushed)
	}

	// Started after every push: nothing pushed.
	in = d.inspect(context.Background(), d.localMachine(), Record{Dir: work, StartHead: start, StartedAt: time.Now().Add(time.Hour)})
	if len(in.pushed) != 0 {
		t.Errorf("pushed = %q, want none", in.pushed)
	}
}

func TestInspectLeftWork(t *testing.T) {
	_, work := setupClone(t)
	_, overlay := setupOverlay(t, work)
	gitRun(t, work, "checkout", "-q", "-b", "pr-head")
	writeFile(t, filepath.Join(work, "local.txt"), "x\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-q", "-m", "never pushed")
	writeFile(t, filepath.Join(work, "wip.txt"), "wip\n")
	writeFile(t, filepath.Join(overlay, ".opencode", "cmd.md"), "v2\n")

	d := newTestDispatcher(t, "refuse")
	in := d.inspect(context.Background(), d.localMachine(), Record{Dir: work})
	joined := strings.Join(in.left, "\n")
	for _, want := range []string{"uncommitted ?? wip.txt", "never pushed", "overlay .uf/work: uncommitted M .opencode/cmd.md"} {
		if !strings.Contains(joined, want) {
			t.Errorf("left missing %q:\n%s", want, joined)
		}
	}
	if in.cleaned || in.branch != "pr-head" {
		t.Errorf("left work must stay in place: branch %q cleaned %v", in.branch, in.cleaned)
	}
}

func TestSyncOverlays(t *testing.T) {
	_, work := setupClone(t)
	overlayUp, overlay := setupOverlay(t, work)
	writeFile(t, filepath.Join(overlayUp, ".opencode", "cmd.md"), "v2\n")
	gitRun(t, overlayUp, "commit", "-q", "-am", "o2")

	d := newTestDispatcher(t, "refuse")
	ctx := context.Background()
	if err := d.syncOverlays(ctx, d.localMachine(), work); err != nil {
		t.Fatalf("syncOverlays: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(work, ".opencode", "cmd.md")); string(b) != "v2\n" {
		t.Errorf("overlay not fast-forwarded: %q", b)
	}

	// A dirty overlay refuses, naming the run that left it.
	writeFile(t, filepath.Join(overlay, ".opencode", "new.md"), "x\n")
	zero := 0
	d.records = []Record{{Task: TaskFeedback, Ref: "acme/r#5", Dir: work, StartedAt: time.Now(), ExitCode: &zero, Left: []string{"overlay .uf/work: uncommitted ?? .opencode/new.md"}}}
	err := d.syncOverlays(ctx, d.localMachine(), work)
	if err == nil || !strings.Contains(err.Error(), "overlay .uf/work: uncommitted changes") || !strings.Contains(err.Error(), "left by feedback acme/r#5") {
		t.Fatalf("want refusal naming the run, got %v", err)
	}
}

func TestCheckoutPRRefusesUnpushedBranch(t *testing.T) {
	_, work := setupClone(t)
	gitRun(t, work, "checkout", "-q", "-b", "pr-head")
	writeFile(t, filepath.Join(work, "local.txt"), "x\n")
	gitRun(t, work, "add", ".")
	gitRun(t, work, "commit", "-q", "-m", "never pushed")
	gitRun(t, work, "checkout", "-q", "main")

	d := newTestDispatcher(t, "refuse")
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 957, HeadBranch: "pr-head"}
	_, err := d.checkoutPR(context.Background(), d.localMachine(), work, it)
	if err == nil || !strings.Contains(err.Error(), "local branch pr-head in work has 1 unpushed commit(s)") {
		t.Fatalf("want unpushed refusal, got %v", err)
	}
}

func TestObserveAgentsFinishesHeadless(t *testing.T) {
	d, err := New(Options{Root: "/tmp/ghws", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	d.export = func(context.Context, Machine, string, string) (string, error) {
		return `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[{"type":"text","text":"all done"}]}]}`, nil
	}
	_, work := setupClone(t)
	old := time.Now().UTC().Add(-5 * time.Minute)
	d.records = []Record{
		{Runner: "herdr", Machine: "lap1", PaneID: "w1:p1", StartedAt: old, SessionID: "ses_1", Dir: work},                      // gone: finish
		{Runner: "herdr", Machine: "lap1", PaneID: "w1:p2", StartedAt: time.Now().UTC(), SessionID: "ses_2", Dir: work},         // registering
		{Runner: "herdr", Machine: "lap1", PaneID: "w1:p3", StartedAt: old.Add(-48 * time.Hour), SessionID: "ses_3", Dir: work}, // legacy
		{Runner: "herdr", Machine: "lap1", PaneID: "w1:p4", StartedAt: old, SessionID: "ses_4", Dir: work},                      // still running
	}
	d.observeAgents(map[string]agentSnapshot{"lap1": {ok: true, agents: []herdrAgent{{PaneID: "w1:p4", Status: "idle"}}}})
	deadline := time.Now().Add(20 * time.Second)
	for {
		recs := d.snapshot()
		if recs[0].FinishedAt != nil {
			if recs[0].ExitCode == nil || *recs[0].ExitCode != 0 || recs[0].Summary != "all done" {
				t.Errorf("finished record = %+v", recs[0])
			}
			for _, r := range recs[1:] {
				if finished(r) {
					t.Errorf("record %s finished, want untouched", r.PaneID)
				}
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("headless record never finished")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestInspectSkipsBusyCheckout(t *testing.T) {
	_, work := setupClone(t)
	gitRun(t, work, "checkout", "-q", "-b", "pr-head")
	d := newTestDispatcher(t, "refuse")
	old := Record{Dir: work, StartedAt: time.Now().Add(-time.Hour), PID: 1}
	live := Record{Dir: work, StartedAt: time.Now(), PID: os.Getpid()} // local runner: live while the pid runs
	d.records = []Record{old, live}
	in := d.inspect(context.Background(), d.localMachine(), old)
	if !strings.Contains(in.err, "another agent") {
		t.Fatalf("inspection = %+v, want skipped", in)
	}
	if got := strings.TrimSpace(gitRun(t, work, "rev-parse", "--abbrev-ref", "HEAD")); got != "pr-head" {
		t.Errorf("branch switched to %q under a live run", got)
	}
}

// A session whose last headless question was handed to a person failed,
// however cleanly it ended; an answered question afterwards clears it, and
// an unknown contract version is ignored.
func TestJudgeSessionHumanNeeded(t *testing.T) {
	q := func(meta string) string {
		return `{"type":"tool","tool":"question","state":{"status":"completed","metadata":{"autoQuestion":` + meta + `}}}`
	}
	gated := q(`{"v":1,"outcome":"gated","answered":0,"total":2,"humanGate":true,"humanNeeded":true}`)
	partial := q(`{"v":1,"outcome":"partial","answered":1,"total":3,"humanGate":false,"humanNeeded":true}`)
	answered := q(`{"v":1,"outcome":"answered","answered":1,"total":1,"humanGate":false,"humanNeeded":false}`)
	session := func(parts ...string) string {
		return `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[` +
			strings.Join(parts, ",") + `,{"type":"text","text":"Commented on #7 and stopped."}]}]}`
	}
	for _, c := range []struct {
		name, out string
		human     bool
		reason    string
	}{
		{"human gate", session(gated), true, "a person must decide: a human gate (see the agent's comment)"},
		{"unanswered", session(partial), true, "a person must decide: 2 of 3 questions unanswered (see the agent's comment)"},
		{"answered later", session(gated, answered), false, ""},
		{"no question", session(`{"type":"tool","tool":"bash","state":{}}`), false, ""},
		{"unknown version", session(q(`{"v":2,"humanNeeded":true}`)), false, ""},
	} {
		o, err := judgeSession(c.out)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		want := 0
		if c.human {
			want = 1
		}
		if o.humanNeeded != c.human || *o.code != want || o.reason != c.reason {
			t.Errorf("%s: human %v code %d reason %q, want %v %d %q", c.name, o.humanNeeded, *o.code, o.reason, c.human, want, c.reason)
		}
	}
}

// A question handed to a person inside a subagent (or a subagent's
// subagent) lands in that session; the run still needs you. Background
// tasks, unreadable sessions and cycles are skipped. The session ids
// match the ses_ shape: childSessions refuses anything else (FR-007).
func TestReadOutcomeSubagentHumanNeeded(t *testing.T) {
	task := func(id string, background bool) string {
		return fmt.Sprintf(`{"type":"tool","tool":"task","state":{"status":"completed","metadata":{"sessionId":%q,"background":%v}}}`, id, background)
	}
	session := func(parts ...string) string {
		parts = append(parts, `{"type":"text","text":"Done."}`)
		return `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[` + strings.Join(parts, ",") + `]}]}`
	}
	gated := `{"type":"tool","tool":"question","state":{"status":"completed","metadata":{"autoQuestion":{"v":1,"outcome":"gated","answered":0,"total":1,"humanGate":true,"humanNeeded":true}}}}`
	for _, c := range []struct {
		name     string
		sessions map[string]string
		human    bool
	}{
		{"child", map[string]string{"ses_p": session(task("ses_a", false), task("ses_b", false)), "ses_a": session(), "ses_b": session(gated)}, true},
		{"grandchild", map[string]string{"ses_p": session(task("ses_a", false)), "ses_a": session(task("ses_g", false)), "ses_g": session(gated)}, true},
		{"background", map[string]string{"ses_p": session(task("ses_b", true)), "ses_b": session(gated)}, false},
		{"unreadable and cycle", map[string]string{"ses_p": session(task("ses_x", false), task("ses_a", false)), "ses_a": session(task("ses_p", false))}, false},
	} {
		d := newTestDispatcher(t, "refuse")
		var asked []string
		d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
			asked = append(asked, id)
			if s, ok := c.sessions[id]; ok {
				return s, nil
			}
			return "", fmt.Errorf("no session %s", id)
		}
		o := d.readOutcome(context.Background(), Machine{Local: true, Enabled: true}, "/w", "ses_p")
		want := 0
		if c.human {
			want = 1
		}
		if o.humanNeeded != c.human || o.code == nil || *o.code != want {
			t.Errorf("%s: human %v code %v reason %q (asked %v)", c.name, o.humanNeeded, o.code, o.reason, asked)
		}
		if c.human && o.reason != "a person must decide (in a subagent): a human gate (see the agent's comment)" {
			t.Errorf("%s: reason %q", c.name, o.reason)
		}
	}
}

// #9: a feedback run ended on a question tool call written as text. It was
// recorded as a success and its pane closed; it never asked anyone.
func TestJudgeSessionTextToolCall(t *testing.T) {
	session := func(text string) string {
		b, _ := json.Marshal(text)
		return `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"},"parts":[{"type":"text","text":` + string(b) + `}]}]}`
	}
	for _, c := range []struct {
		name, text, reason string
	}{
		{"question as text", "Item 3 of 7 needs a call.\n\n<invoke name=\"question\">\n<parameter name=\"questions\">[…]</parameter>\n</invoke>\n",
			"stopped on a question tool call written as text, never run"},
		{"namespaced block", "Next:\n<function_calls>\n<x:invoke name=\"bash\"><x:parameter name=\"command\">git push</x:parameter></x:invoke>\n</function_calls>",
			"stopped on a bash tool call written as text, never run"},
		{"unnamed", "<tool_call>{\"name\":\"question\"}</tool_call>", "stopped on a tool call written as text, never run"},
		{"quoted mid-message", "The agent wrote `<invoke name=\"question\">…</invoke>` instead of calling it. Fixed and pushed.", ""},
		{"plain summary", "Pushed 2 commits and replied to every thread.", ""},
	} {
		o, err := judgeSession(session(c.text))
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		want := 0
		if c.reason != "" {
			want = 1
		}
		if *o.code != want || o.reason != c.reason {
			t.Errorf("%s: code %d reason %q, want %d %q", c.name, *o.code, o.reason, want, c.reason)
		}
	}
}

func TestOpenTranscriptCmd(t *testing.T) {
	// A lean run on the hub opens a local claude --resume.
	got, err := openTranscriptCmd(Run{Agent: "claude", Dir: "/a dir b", SessionID: "s1"},
		Machine{Name: "hub", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := termCmd + " sh -c " + shellQuote(`cd -- '/a dir b' && exec claude --resume 's1'`); got != want {
		t.Errorf("local lean:\n got %q\nwant %q", got, want)
	}
	// A lean run on a worker goes over ssh, with ~ left alone for the
	// login shell and the whole inner command nested in bash -lc.
	got, err = openTranscriptCmd(Run{Agent: "claude", Dir: "~/a dir b", SessionID: "s'1"},
		Machine{Name: "fakew", SSH: "fakew"})
	if err != nil {
		t.Fatal(err)
	}
	inner := shellQuote(`cd -- ` + shellQuoteTilde("~/a dir b") + ` && exec claude --resume ` + shellQuote("s'1"))
	want := termCmd + " ssh -t " + shellQuote("fakew") + " " + shellQuote("bash -lc "+inner)
	if got != want {
		t.Errorf("remote lean:\n got %q\nwant %q", got, want)
	}
	if !strings.Contains(got, `ssh -t 'fakew'`) {
		t.Errorf("remote lean: ssh host not quoted: %q", got)
	}
	// No session yet: refuse instead of opening a blank transcript.
	if _, err := openTranscriptCmd(Run{Agent: "claude"}, Machine{Local: true}); !errors.Is(err, errNoTranscript) {
		t.Errorf("no session: %v, want errNoTranscript", err)
	}
	// An opencode run on the hub names the binary opencodeBinary found.
	got, err = openTranscriptCmd(Run{Dir: "/a dir b", SessionID: "s1"}, Machine{Name: "hub", Local: true})
	if err != nil {
		t.Fatal(err)
	}
	want = termCmd + " sh -c " + shellQuote(`cd -- '/a dir b' && exec `+shellQuote(opencodeBinary())+` -s 's1'`)
	if got != want {
		t.Errorf("local opencode:\n got %q\nwant %q", got, want)
	}
	// An opencode run on a worker keeps opencode -s inside bash -lc.
	got, err = openTranscriptCmd(Run{Dir: "~/a dir b", SessionID: "s1"}, Machine{Name: "fakew", SSH: "fakew"})
	if err != nil {
		t.Fatal(err)
	}
	want = termCmd + " ssh -t " + shellQuote("fakew") + " " +
		shellQuote("bash -lc "+shellQuote(`cd -- `+shellQuoteTilde("~/a dir b")+` && exec opencode -s 's1'`))
	if got != want {
		t.Errorf("remote opencode:\n got %q\nwant %q", got, want)
	}
}

// TestFindSession pins the lookup path (task 2.2): findSession resolves the
// dispatched session through the dispatcher's default listing hook, which
// reads the principal's opencode major at the point of use (majorFor) and
// decodes with the decoder that major demands — so a session created on a
// host running either opencode major is found, and an id outside the ses_
// shape elsewhere in the list is ignored. The probe ran exactly once: the
// wiring did the version dispatch, not a test's bypass.
func TestFindSession(t *testing.T) {
	v2Fixture, err := os.ReadFile(filepath.Join("testdata", "opencode-v2-sessions.json"))
	if err != nil {
		t.Fatalf("read v2 session fixture: %v", err)
	}
	for _, c := range []struct {
		name   string
		probe  string // what the machine's version probe answers
		list   string // what `opencode session list` prints
		record Record
		wantID string
	}{
		{
			name:  "v2 fixture",
			probe: "OPENCODE 2.6.7\n",
			list:  string(v2Fixture),
			record: Record{Mode: modeRun, Dir: "/tmp/opencode/env/work", Title: "opencode v2 fixture ok",
				StartedAt: time.UnixMilli(1798582510019)},
			wantID: "ses_d3c20de3fffeBkcDpiav7z4p1g",
		},
		{
			name:  "v1 list",
			probe: "OPENCODE 1.14.2\n",
			list:  `[{"id":"ses_1","title":"write tests","updated":1700000000123,"created":1700000000000,"directory":"/w/acme"}]`,
			record: Record{Mode: modeRun, Dir: "/w/acme", Title: "write tests",
				StartedAt: time.UnixMilli(1700000000000)},
			wantID: "ses_1",
		},
		{
			name:  "bad id on a non-matching session",
			probe: "OPENCODE 2.6.7\n",
			list: `[{"id":"evil","title":"someone else","created":1700000000000,"directory":"/w/acme"},` +
				`{"id":"ses_good","title":"write tests","created":1700000000500,"directory":"/w/acme"}]`,
			record: Record{Mode: modeRun, Dir: "/w/acme", Title: "write tests",
				StartedAt: time.UnixMilli(1700000000500)},
			wantID: "ses_good",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			probes := 0
			d.ocRemote = func(context.Context, Machine) (string, error) {
				probes++
				return c.probe, nil
			}
			d.sessionListOut = func(context.Context, Machine, string) (string, error) {
				return c.list, nil
			}
			got, err := d.findSession(context.Background(), remoteM("lap1", 2), c.record)
			if err != nil {
				t.Fatalf("findSession: %v", err)
			}
			if got != c.wantID {
				t.Errorf("findSession = %q, want %q", got, c.wantID)
			}
			if probes != 1 {
				t.Errorf("version probes = %d, want 1: the listing must read the major at the point of use", probes)
			}
		})
	}
}

// TestFindSession_FailClosed pins the lookup's refusal contract (FR-001,
// FR-002, FR-004): a listing that cannot be read — a probe that fails, a
// major no decoder knows, a shape the decoder rejects — or one whose
// match carries an id outside the ses_ shape is an error carrying no id,
// never an empty or partial list treated as fact and never a bad id
// handed to `opencode export`.
func TestFindSession_FailClosed(t *testing.T) {
	for _, c := range []struct {
		name    string
		probe   func(context.Context, Machine) (string, error)
		list    string
		record  Record
		wantErr string
	}{
		{
			name:    "probe fails",
			probe:   func(context.Context, Machine) (string, error) { return "", errors.New("ssh lap1: no route to host") },
			list:    "[]",
			record:  Record{Mode: modeRun, Dir: "/w/acme", StartedAt: time.UnixMilli(1700000000000)},
			wantErr: "opencode version probe on lap1",
		},
		{
			name:    "major neither decoder knows",
			probe:   func(context.Context, Machine) (string, error) { return "OPENCODE 3.0.0\n", nil },
			list:    "[]",
			record:  Record{Mode: modeRun, Dir: "/w/acme", StartedAt: time.UnixMilli(1700000000000)},
			wantErr: "opencode session list: unsupported opencode major 3",
		},
		{
			name:    "unknown shape",
			probe:   func(context.Context, Machine) (string, error) { return "OPENCODE 2.6.7\n", nil },
			list:    `{"sessions":[]}`,
			record:  Record{Mode: modeRun, Dir: "/w/acme", StartedAt: time.UnixMilli(1700000000000)},
			wantErr: "opencode session list",
		},
		{
			name:  "matching id outside the ses_ shape",
			probe: func(context.Context, Machine) (string, error) { return "OPENCODE 2.6.7\n", nil },
			list:  `[{"id":"x'; rm -rf /","title":"write tests","created":1700000000000,"directory":"/w/acme"}]`,
			record: Record{Mode: modeRun, Dir: "/w/acme", Title: "write tests",
				StartedAt: time.UnixMilli(1700000000000)},
			wantErr: `find session: bad session id "x'; rm -rf /"`,
		},
		{
			name:  "older match carries the bad id",
			probe: func(context.Context, Machine) (string, error) { return "OPENCODE 2.6.7\n", nil },
			list: `[{"id":"ses_good","title":"write tests","created":1700000000500,"directory":"/w/acme"},` +
				`{"id":"evil","title":"write tests","created":1700000000000,"directory":"/w/acme"}]`,
			record: Record{Mode: modeRun, Dir: "/w/acme", Title: "write tests",
				StartedAt: time.UnixMilli(1700000000500)},
			wantErr: `find session: bad session id "evil"`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.ocRemote = c.probe
			d.sessionListOut = func(context.Context, Machine, string) (string, error) { return c.list, nil }
			got, err := d.findSession(context.Background(), remoteM("lap1", 2), c.record)
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Fatalf("findSession = %q, %v; want an error containing %q", got, err, c.wantErr)
			}
			if got != "" {
				t.Errorf("findSession = %q: a refused lookup returns no id", got)
			}
		})
	}
}

// TestFinishUnknownSessionList is FR-002's run-level read: when a run's
// session listing cannot be read — the machine's version probe failed, or
// the list came back in a shape the decoder doesn't know — the run records
// unknown with the listing's reason, never "no session found" invented
// from a list that was never parsed, nothing is exported, and the run is
// not unread: the machine answered, the list didn't parse.
func TestFinishUnknownSessionList(t *testing.T) {
	for _, c := range []struct {
		name    string
		probe   func(context.Context) (string, error)
		list    string
		wantErr string
	}{
		{
			name:    "failed probe",
			probe:   func(context.Context) (string, error) { return "", errors.New("ssh: connection refused") },
			list:    "[]",
			wantErr: "opencode version probe on",
		},
		{
			name:    "unknown shape",
			probe:   func(context.Context) (string, error) { return "2.6.7", nil },
			list:    `{"sessions":[]}`,
			wantErr: "opencode session list",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.ocLocal = c.probe
			d.sessionListOut = func(context.Context, Machine, string) (string, error) { return c.list, nil }
			exports := 0
			d.export = func(context.Context, Machine, string, string) (string, error) {
				exports++
				return "", errors.New("no session")
			}
			// machineFor falls back to the local machine for a name no
			// config defines, so the probe fake above is ocLocal's.
			r := Record{Runner: "herdr", Machine: "lap1", PaneID: "w1:p1",
				StartedAt: time.Now().Add(-time.Hour), Dir: t.TempDir()}
			d.records = []Record{r}
			d.finishRecord(r, nil, false)
			got := d.snapshot()[0]
			if got.ExitCode != nil || got.Result != "" {
				t.Errorf("outcome = code %v result %q, want unknown", got.ExitCode, got.Result)
			}
			if s := runStatus(got, false, false); s != RunUnknown {
				t.Errorf("status = %v, want unknown", s)
			}
			if !strings.Contains(got.FinishError, c.wantErr) {
				t.Errorf("finish error = %q, want it to mention %q", got.FinishError, c.wantErr)
			}
			if strings.Contains(got.FinishError, "no opencode session found") {
				t.Errorf("finish error = %q: a list that couldn't be read is not a missing session", got.FinishError)
			}
			if got.Unread {
				t.Error("unread: the machine answered; the list didn't parse")
			}
			if exports != 0 {
				t.Errorf("exports = %d, want none from a listing that failed", exports)
			}
		})
	}
}

// TestFinishBadSessionID is FR-004 on the record's own id: a stored id
// outside the ses_ shape is refused before `opencode export` runs — at
// finish and at reread — with the refusal as the run's reason, while the
// record keeps the id it had.
func TestFinishBadSessionID(t *testing.T) {
	const badID = `x'; rm -rf /`
	for _, c := range []struct {
		name string
		run  func(d *Dispatcher, r Record)
	}{
		{"finish", func(d *Dispatcher, r Record) { d.finishRecord(r, nil, false) }},
		{"reread", func(d *Dispatcher, r Record) { d.rereadRecord(r, "reread|test") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.sessionListOut = func(context.Context, Machine, string) (string, error) {
				t.Error("listing ran: the record already names its session")
				return "[]", nil
			}
			exports := 0
			d.export = func(context.Context, Machine, string, string) (string, error) {
				exports++
				return "", errors.New("no session")
			}
			r := Record{Runner: "herdr", Machine: "lap1", PaneID: "w1:p1",
				StartedAt: time.Now().Add(-time.Hour), SessionID: badID, Dir: t.TempDir()}
			d.records = []Record{r}
			c.run(d, r)
			got := d.snapshot()[0]
			if exports != 0 {
				t.Errorf("exports = %d: a bad session id must never reach opencode export", exports)
			}
			if want := fmt.Sprintf("bad session id %q", badID); got.FinishError != want {
				t.Errorf("finish error = %q, want %q", got.FinishError, want)
			}
			if got.ExitCode != nil || got.Result != "" {
				t.Errorf("outcome = %v %q, want unknown", got.ExitCode, got.Result)
			}
			if got.SessionID != badID {
				t.Errorf("session id = %q, want the record's own kept", got.SessionID)
			}
		})
	}
}

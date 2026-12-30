package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch/testutil"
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
			d.sessionListOut = func(context.Context, Machine, string, int) (string, error) {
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
			d.sessionListOut = func(context.Context, Machine, string, int) (string, error) { return c.list, nil }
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

// TestFindSession_PinnedBinary runs the whole lookup against the real
// pinned binary (task 4.1, FR-001): findSession reads the major at the
// point of use, lists through the pinned binary in an isolated XDG state,
// and matches the imported session by directory and title. v1's empty
// listing fails closed (FR-010), so its lookup reports the unknown
// listing — never "no session found" invented from a list that never
// parsed.
func TestFindSession_PinnedBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns the pinned opencode binary")
	}
	bin, ok := testutil.PinnedBinary()
	if !ok {
		t.Skip("OPENCODE_BIN not set: no pinned binary to find sessions with")
	}
	defer testutil.IsolatedXDG(t)()
	_, work := setupClone(t)
	d := newTestDispatcher(t, "refuse")
	local := d.localMachine()
	d.ocLocal = testutil.VersionProbe(bin)
	major, err := d.majorFor(context.Background(), local)
	if err != nil {
		t.Fatalf("majorFor: %v", err)
	}
	d.sessionListOut = pinnedSessionListOut(bin, major == 2)
	ctx := context.Background()
	if major == 1 {
		_, err := d.findSession(ctx, local, Record{Dir: work, Mode: modeRun, Title: "unused", StartedAt: time.Now()})
		if err == nil || !strings.Contains(err.Error(), "unexpected end of JSON input") {
			t.Fatalf("v1 findSession on an empty state = %v; want the fail-closed listing error", err)
		}
		return
	}
	if major != 2 {
		t.Fatalf("pinned binary reports major %d, want 1 or 2", major)
	}
	importPinnedSession(t, bin, work, filepath.Join("testdata", "opencode-v2-export-ok.json"))
	rs, err := d.listSessions(ctx, local, work)
	if err != nil || len(rs) != 1 {
		t.Fatalf("listing after import = (%d sessions, %v); want 1, nil", len(rs), err)
	}
	// The dispatch's record — started when the session was created, with
	// the title the run carried, the fixture's, as a dispatch record
	// holds it from dispatch time — is the match findSession must make
	// against the listing the real binary produced.
	r := Record{Dir: work, Mode: modeRun, Title: "opencode v2 fixture ok", StartedAt: time.UnixMilli(rs[0].Created)}
	id, err := d.findSession(ctx, local, r)
	if err != nil {
		t.Fatalf("findSession: %v", err)
	}
	if id != rs[0].ID {
		t.Errorf("findSession = %q, want %q", id, rs[0].ID)
	}
	// A title no session carries finds none: no id, no error — the
	// lookup miss, distinct from a listing that could not be read.
	id, err = d.findSession(ctx, local, Record{Dir: work, Mode: modeRun, Title: "no such dispatch title", StartedAt: r.StartedAt})
	if id != "" || err != nil {
		t.Errorf("findSession with a wrong title = (%q, %v); want none, nil", id, err)
	}
}

// TestJudgeSession_PinnedBinary runs the export read against the real
// pinned binary (task 4.2, FR-001): production's judge path — export
// through the seam, the discriminators, judgeSession, the usage walk —
// over sessions the pinned binary itself exported from isolated state.
// The v2 leg imports each captured scenario, exports it for real, and
// judges the live bytes against the same absolute values the fixture
// tests pin for the corpus's decode — one canonical view both read — so
// a change the fixtures cannot see — a renamed command, a moved flag, a
// changed state layout — fails here instead of at dispatch time. v1
// 1.14.51 has no session import, so the corpus cannot enter its state;
// its leg pins the contract production's argv actually meets there: the
// export of an id the state never held fails closed with the binary's own
// not-found error, never bytes a parser might guess at.
func TestJudgeSession_PinnedBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns the pinned opencode binary")
	}
	bin, ok := testutil.PinnedBinary()
	if !ok {
		t.Skip("OPENCODE_BIN not set: no pinned binary to export sessions with")
	}
	defer testutil.IsolatedXDG(t)()
	_, work := setupClone(t)
	d := newTestDispatcher(t, "refuse")
	local := d.localMachine()
	d.ocLocal = testutil.VersionProbe(bin)
	major, err := d.majorFor(context.Background(), local)
	if err != nil {
		t.Fatalf("majorFor: %v", err)
	}
	if major != 1 && major != 2 {
		t.Fatalf("pinned binary reports major %d, want 1 or 2", major)
	}
	d.export = pinnedExportOut(bin, major == 2)
	ctx := context.Background()
	const okID = "ses_d3c20de3fffeBkcDpiav7z4p1g" // the ok fixture's session
	if major == 1 {
		out, err := d.export(ctx, local, work, okID)
		if err == nil || !strings.Contains(err.Error(), "opencode export:") ||
			!strings.Contains(err.Error(), "Session not found: "+okID) {
			t.Fatalf("v1 export of an id its state never held = (%d bytes, %v); want the fail-closed not-found error", len(out), err)
		}
		if out != "" {
			t.Errorf("v1 export returned %d bytes alongside its error; a refused export carries none", len(out))
		}
		return
	}
	const cancelled = "a person must decide: the non-interactive run cancelled its question"
	for _, c := range []struct {
		name        string
		fixture     string
		code        int
		reason      string
		summary     string
		human       bool
		humanReason string
		children    []string
		drops       []string
		usage       RunUsage
	}{
		{
			name: "ok", fixture: "opencode-v2-export-ok.json", code: 0,
			summary: "The mock task finished: all three checks passed and nothing was left undone.",
			usage:   RunUsage{Input: 120, Output: 30, Steps: 1, Sessions: 1},
		},
		{
			name: "provider error", fixture: "opencode-v2-export-error.json", code: 1,
			reason: "provider.internal: mock provider exploded",
			usage:  RunUsage{Steps: 1, Sessions: 1},
		},
		{
			name: "cancelled question", fixture: "opencode-v2-export-question.json", code: 1,
			reason: cancelled, human: true, humanReason: cancelled,
			summary: "The question could not be answered, so the run stops here for a person to decide.",
			usage:   RunUsage{Input: 90, Output: 25, Steps: 2, ToolCalls: 1, Sessions: 1},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			importPinnedSession(t, bin, work, filepath.Join("testdata", c.fixture))
			id := loadV2Export(t, c.fixture).Info.ID
			out, err := d.export(ctx, local, work, id)
			if err != nil {
				t.Fatalf("export the imported %s: %v", c.fixture, err)
			}
			// Live bytes, not the fixture's: the binary exported with its
			// working directory at work, so its session says so — the
			// committed fixture's captured directory can never equal this
			// test's temp checkout, so a stub that replayed fixture bytes
			// would fail right here.
			var live v2Export
			if err := json.Unmarshal([]byte(out), &live); err != nil {
				t.Fatalf("decode the real export: %v", err)
			}
			if live.Info.Location.Directory != work {
				t.Errorf("export says its directory is %q, want the work dir %q the binary ran in", live.Info.Location.Directory, work)
			}
			// Parse level on live bytes: the real export is v2 at the
			// wire, never v1 and never unknown (FR-009's discriminators).
			isV1, isV2, derr := exportDiscriminators([]byte(out))
			if derr != nil || isV1 || !isV2 {
				t.Errorf("discriminators on the real export = (v1 %v, v2 %v, err %v); want v2 only", isV1, isV2, derr)
			}
			o, err := judgeSession(out)
			if err != nil {
				t.Fatalf("judgeSession(real export): %v", err)
			}
			// The absolute values TestJudgeSession_V2Exports and its kin
			// pin for the fixture's decode — so the real export judging
			// to them is the fixture still decoding to exactly what the
			// binary produces, and a decoder regression cannot hide
			// behind a fixture that moved with it.
			if o.code == nil || *o.code != c.code {
				t.Errorf("code = %v, want %d", o.code, c.code)
			}
			if o.reason != c.reason {
				t.Errorf("reason = %q, want %q", o.reason, c.reason)
			}
			if o.summary != c.summary {
				t.Errorf("summary = %q, want %q", o.summary, c.summary)
			}
			if o.humanNeeded != c.human || o.humanReason != c.humanReason {
				t.Errorf("human = %v (%q), want %v (%q)", o.humanNeeded, o.humanReason, c.human, c.humanReason)
			}
			if o.model != "mock/mock-model" {
				t.Errorf("model = %q, want the pinned capture's mock/mock-model", o.model)
			}
			if !slices.Equal(o.children, c.children) {
				t.Errorf("children = %v, want %v", o.children, c.children)
			}
			if !slices.Equal(o.droppedChildren, c.drops) {
				t.Errorf("droppedChildren = %v, want %v", o.droppedChildren, c.drops)
			}
			// The usage walk sums live bytes exactly as
			// TestUsageSession_V2Exports sums the fixture.
			u := &RunUsage{}
			if _, _, err := u.add(out); err != nil {
				t.Fatalf("usage add(real export): %v", err)
			}
			if *u != c.usage {
				t.Errorf("usage = %+v, want %+v", *u, c.usage)
			}
		})
	}
	// The composed read on live state: the subagent fixture's export names
	// its child, and the walk must export that child from the pinned
	// binary's state too — escalate its cancelled question (FR-008) and sum
	// both sessions — exactly as TestV2EndToEnd's stubbed row pins it.
	t.Run("subagent walk", func(t *testing.T) {
		importPinnedSession(t, bin, work, filepath.Join("testdata", "opencode-v2-export-subagent.json"))
		importPinnedSession(t, bin, work, filepath.Join("testdata", "opencode-v2-export-child.json"))
		o := d.readOutcome(ctx, local, work, "ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl")
		const inSub = "a person must decide (in a subagent): the non-interactive run cancelled its question"
		if o.code == nil || *o.code != 1 || !o.humanNeeded {
			t.Fatalf("outcome = code %v human %v; want a failed run needing a person", o.code, o.humanNeeded)
		}
		if o.reason != inSub || o.humanReason != inSub {
			t.Errorf("reason %q / humanReason %q, want %q", o.reason, o.humanReason, inSub)
		}
		if o.summary != "The background subagent reported completion and the parent run is complete." {
			t.Errorf("summary = %q", o.summary)
		}
		if o.model != "mock/mock-model" {
			t.Errorf("model = %q, want the pinned capture's mock/mock-model", o.model)
		}
		if want := []string{"ses_d3c1f73d4ffe2Ro1CMxYoMMxxd"}; !slices.Equal(o.children, want) {
			t.Errorf("children = %v, want %v", o.children, want)
		}
		if len(o.droppedChildren) != 0 {
			t.Errorf("droppedChildren = %v, want none", o.droppedChildren)
		}
		wantUsage := RunUsage{Input: 300, Output: 70, Steps: 5, ToolCalls: 2, Sessions: 2}
		if o.usage == nil || *o.usage != wantUsage {
			t.Errorf("usage = %+v, want %+v", o.usage, wantUsage)
		}
	})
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
			d.sessionListOut = func(context.Context, Machine, string, int) (string, error) { return c.list, nil }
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
			d.sessionListOut = func(context.Context, Machine, string, int) (string, error) {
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

// TestV2EndToEnd drives the whole read on the pinned v2 corpus (task
// 5.1): findSession locates the dispatched session through the
// version-aware listing, and readOutcome judges its export — code,
// reason, summary, model — escalates a question cancelled inside a
// subagent, and the usage walk sums parent and child. One row per
// captured scenario, so the composed path is pinned, not each piece in
// isolation.
func TestV2EndToEnd(t *testing.T) {
	sessions, err := os.ReadFile(filepath.Join("testdata", "opencode-v2-sessions.json"))
	if err != nil {
		t.Fatalf("read v2 session fixture: %v", err)
	}
	const (
		dir       = "/tmp/opencode/env/work"
		cancelled = "a person must decide: the non-interactive run cancelled its question"
		inSub     = "a person must decide (in a subagent): the non-interactive run cancelled its question"
	)
	for _, c := range []struct {
		name        string
		title       string
		started     int64
		exports     map[string]string
		wantID      string
		code        int
		reason      string
		summary     string
		human       bool
		humanReason string
		children    []string
		drops       []string
		usage       RunUsage
		lastQ       *autoQuestionMeta
	}{
		{
			name: "ok", title: "opencode v2 fixture ok", started: 1798582510019,
			exports: map[string]string{"ses_d3c20de3fffeBkcDpiav7z4p1g": v2ExportText(t, "opencode-v2-export-ok.json")},
			wantID:  "ses_d3c20de3fffeBkcDpiav7z4p1g",
			summary: "The mock task finished: all three checks passed and nothing was left undone.",
			usage:   RunUsage{Input: 120, Output: 30, Steps: 1, Sessions: 1},
		},
		{
			name: "provider error", title: "opencode v2 fixture error", started: 1798582514521,
			exports: map[string]string{"ses_d3c20cca8ffeRt9BGh2K2NOp2j": v2ExportText(t, "opencode-v2-export-error.json")},
			wantID:  "ses_d3c20cca8ffeRt9BGh2K2NOp2j", code: 1,
			reason: "provider.internal: mock provider exploded",
			usage:  RunUsage{Steps: 1, Sessions: 1},
		},
		{
			name: "cancelled question", title: "opencode v2 fixture question", started: 1798582612550,
			exports: map[string]string{"ses_d3c1f4dbcffeJ19e6CoxbjUMtN": v2ExportText(t, "opencode-v2-export-question.json")},
			wantID:  "ses_d3c1f4dbcffeJ19e6CoxbjUMtN", code: 1,
			reason: cancelled, human: true, humanReason: cancelled,
			summary: "The question could not be answered, so the run stops here for a person to decide.",
			usage:   RunUsage{Input: 90, Output: 25, Steps: 2, ToolCalls: 1, Sessions: 1},
			lastQ:   &autoQuestionMeta{V: 1, HumanNeeded: true, Cancelled: true},
		},
		{
			name: "subagent with a cancelled question", title: "opencode v2 fixture subagent", started: 1798582602715,
			exports: map[string]string{
				"ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl": v2ExportText(t, "opencode-v2-export-subagent.json"),
				"ses_d3c1f73d4ffe2Ro1CMxYoMMxxd": v2ExportText(t, "opencode-v2-export-child.json"),
			},
			wantID: "ses_d3c1f7428ffe7Nhz4kU5fVQ3Gl", code: 1,
			reason: inSub, human: true, humanReason: inSub,
			summary:  "The background subagent reported completion and the parent run is complete.",
			children: []string{"ses_d3c1f73d4ffe2Ro1CMxYoMMxxd"},
			usage:    RunUsage{Input: 300, Output: 70, Steps: 5, ToolCalls: 2, Sessions: 2},
		},
		{
			name: "invalid child id", title: "opencode v2 fixture invalid id", started: 1798582607315,
			exports:  map[string]string{"ses_d3c1f622effehxkjPS9ygPfXa6": v2ExportText(t, "opencode-v2-export-invalid-id.json")},
			wantID:   "ses_d3c1f622effehxkjPS9ygPfXa6",
			summary:  "The background subagent reported completion and the parent run is complete.",
			children: []string{"ses_d3c1f61b3ffe7H32KIHCLBr437"},
			drops:    []string{`bad subagent session id "ses_bad-id!"`},
			usage:    RunUsage{Input: 250, Output: 57, Steps: 4, ToolCalls: 2, Sessions: 1, Partial: true},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.ocRemote = func(context.Context, Machine) (string, error) { return "OPENCODE 2.6.7\n", nil }
			d.sessionListOut = func(context.Context, Machine, string, int) (string, error) {
				return string(sessions), nil
			}
			d.export = func(_ context.Context, _ Machine, _, id string) (string, error) {
				if out, ok := c.exports[id]; ok {
					return out, nil
				}
				return "", fmt.Errorf("no session %s", id)
			}
			record := Record{Mode: modeRun, Dir: dir, Title: c.title, StartedAt: time.UnixMilli(c.started)}
			id, err := d.findSession(context.Background(), remoteM("lap1", 2), record)
			if err != nil {
				t.Fatalf("findSession: %v", err)
			}
			if id != c.wantID {
				t.Fatalf("findSession = %q, want %q", id, c.wantID)
			}
			o := d.readOutcome(context.Background(), remoteM("lap1", 2), dir, id)
			if o.code == nil || *o.code != c.code {
				t.Errorf("code = %v, want %d", o.code, c.code)
			}
			if o.reason != c.reason {
				t.Errorf("reason = %q, want %q", o.reason, c.reason)
			}
			if o.humanNeeded != c.human || o.humanReason != c.humanReason {
				t.Errorf("human = %v (%q), want %v (%q)", o.humanNeeded, o.humanReason, c.human, c.humanReason)
			}
			if o.summary != c.summary {
				t.Errorf("summary = %q, want %q", o.summary, c.summary)
			}
			if o.model != "mock/mock-model" {
				t.Errorf("model = %q, want the pinned capture's mock/mock-model", o.model)
			}
			if !slices.Equal(o.children, c.children) {
				t.Errorf("children = %v, want %v", o.children, c.children)
			}
			if !slices.Equal(o.droppedChildren, c.drops) {
				t.Errorf("droppedChildren = %v, want %v", o.droppedChildren, c.drops)
			}
			if o.usage == nil || *o.usage != c.usage {
				t.Errorf("usage = %+v, want %+v", o.usage, c.usage)
			}
			q := decodeExport(t, c.exports[c.wantID]).lastQuestion()
			if q == nil || c.lastQ == nil {
				if q != nil || c.lastQ != nil {
					t.Errorf("lastQuestion = %+v, want %+v", q, c.lastQ)
				}
			} else if *q != *c.lastQ {
				t.Errorf("lastQuestion = %+v, want %+v", *q, *c.lastQ)
			}
		})
	}
}

// TestV1Fixtures guards the v1 contract the way TestPinFixtureIntegrity
// pins the v2 corpus (task 5.2): every testdata/opencode-*.json fixture
// pin.json does not claim must be v1 at the wire — every message nesting
// its role under info and carrying no top-level type — and must decode
// through the shared decoder, the one the outcome and the usage walk
// both read. The shape check runs on the raw bytes: the shared decoder
// folds v2 into the v1 view, so after the fold no field says which
// major an export came from. Today no v1 fixture is committed (v1
// exports live inline in the tests), so an empty corpus passes with a
// note; the guard bites the day one lands (FR-010).
func TestV1Fixtures(t *testing.T) {
	var pin struct {
		Fixtures map[string]string `json:"fixtures"`
	}
	b, err := os.ReadFile("testdata/pin.json")
	if err != nil {
		t.Fatalf("read pin.json: %v", err)
	}
	if err := json.Unmarshal(b, &pin); err != nil {
		t.Fatalf("parse pin.json: %v", err)
	}
	files, err := filepath.Glob("testdata/opencode-*.json")
	if err != nil {
		t.Fatalf("glob fixtures: %v", err)
	}
	var v1 []string
	for _, f := range files {
		if _, ok := pin.Fixtures[filepath.Base(f)]; ok {
			continue // the pinned v2 corpus: TestPinFixtureIntegrity's
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Errorf("read fixture %s: %v", f, err)
			continue
		}
		var probe struct {
			Messages []struct {
				Info *struct {
					Role string `json:"role"`
				} `json:"info"`
				Type string `json:"type"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(b, &probe); err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		bad := false
		for i, m := range probe.Messages {
			role := ""
			if m.Info != nil {
				role = m.Info.Role
			}
			if role == "" || m.Type != "" {
				t.Errorf("%s: message %d is not v1 (info.role %q, type %q), want the role nested under info and no top-level type", f, i, role, m.Type)
				bad = true
			}
		}
		if bad {
			continue
		}
		var s exportedSession
		if err := json.Unmarshal(b, &s); err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		v1 = append(v1, filepath.Base(f))
	}
	if len(v1) == 0 {
		t.Log("no v1 opencode-*.json fixtures committed yet; the v1 corpus lives inline in the tests")
	}
}

package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

const leanTask Task = "issue@claude"

func leanItem() model.Item {
	return model.Item{Kind: model.KindIssue, Repo: "acme/r", Num: 7, URL: "https://github.com/acme/r/issues/7"}
}

// leanDispatcher has [agents.claude] on acme/r and a fake claude on PATH
// that runs script. GitHub says PR 12 is mine and just updated.
func leanDispatcher(t *testing.T, script string) (*Dispatcher, ghws.Checkout) {
	t.Helper()
	_, work := setupClone(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	d := newTestDispatcher(t, "refuse")
	d.opts.Runner = "local"
	d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Repos: []string{"acme/r"}, PermissionMode: "auto"}}
	d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) { return nil, nil }
	d.leanReady = func(context.Context) error { return nil }
	d.leanPull = func(context.Context, string, int) (leanPull, string, error) {
		p := leanPull{State: "open", UpdatedAt: time.Now()}
		p.User.Login = "me"
		return p, "me", nil
	}
	return d, ghws.Checkout{Dir: work, Workspace: "acme@a", Repo: "r"}
}

// waitRun waits for the only record to finish.
func waitRun(t *testing.T, d *Dispatcher) Record {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if recs := d.snapshot(); len(recs) == 1 && finished(recs[0]) {
			return recs[0]
		}
	}
	t.Fatal("the run never finished")
	return Record{}
}

const leanDone = `{"type":"result","is_error":false,"result":"Opened it.\nrun-result: {\"status\":\"done\",\"pr\":12}"}`

func TestLean_RunsAndFinishes(t *testing.T) {
	out := t.TempDir()
	t.Setenv("ANTHROPIC_API_KEY", "x")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv(botTokenVar, "x")
	d, co := leanDispatcher(t, `for a in "$@"; do printf '%s\n' "$a"; done >`+out+`/argv
env >`+out+`/env
pwd -P >`+out+`/pwd
printf '%s\n' '`+leanDone+`'
`)
	rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), d.localMachine(), co, false)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Task != TaskIssue || rec.Agent != "claude" {
		t.Errorf("recorded as %q by %q, want issue by claude", rec.Task, rec.Agent)
	}
	got := waitRun(t, d)
	if got.ExitCode == nil || *got.ExitCode != 0 || !strings.HasPrefix(got.Summary, "Opened it.") {
		t.Errorf("outcome = %v %q %q, want ok", got.ExitCode, got.Summary, got.FailReason)
	}
	argv, _ := os.ReadFile(out + "/argv")
	for _, want := range []string{"--model\nopus\n", "--permission-mode\nauto\n", "--permission-prompts\nnone\n", "--strict-mcp-config\n", "--session-id\n" + rec.SessionID + "\n", "Resolve https://github.com/acme/r/issues/7 and", `"Closes #7"`} {
		if !strings.Contains(string(argv), want) {
			t.Errorf("argv lacks %q:\n%s", want, argv)
		}
	}
	env, _ := os.ReadFile(out + "/env")
	for _, bad := range []string{"ANTHROPIC_API_KEY=", "CLAUDECODE=", botTokenVar + "="} {
		if strings.Contains(string(env), bad) {
			t.Errorf("the agent sees %s", bad)
		}
	}
	if pwd, _ := os.ReadFile(out + "/pwd"); !samePath(strings.TrimSpace(string(pwd)), co.Dir) {
		t.Errorf("ran in %s, want %s", pwd, co.Dir)
	}
}

func TestLean_CancelWaitsForAgent(t *testing.T) {
	d, co := leanDispatcher(t, `trap 'sleep 1; echo late >late.txt; exit 1' TERM
echo up >started.txt
while :; do sleep 0.1; done
`)
	if _, err := d.DispatchIn(context.Background(), leanTask, leanItem(), d.localMachine(), co, false); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(co.Dir, "started.txt")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the agent never started")
		}
	}
	if err := d.CancelRun(context.Background(), runID(d.snapshot()[0])); err != nil {
		t.Fatal(err)
	}
	got := waitRun(t, d)
	if got.FailReason != cancelReason {
		t.Errorf("reason = %q, want %q", got.FailReason, cancelReason)
	}
	if _, err := os.Stat(filepath.Join(co.Dir, "late.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("late.txt: %v; the checkout was cleaned up before the agent was gone", err)
	}
}

func TestLean_FinishedAfterHubRestart(t *testing.T) {
	d, co := leanDispatcher(t, "")
	log := filepath.Join(t.TempDir(), "run.jsonl")
	writeFile(t, log, leanDone+"\n")
	writeFile(t, leanExit(log), "0\n")
	// A child nobody waits for, as after the hub replaced itself: it
	// stays a zombie, which kill(pid, 0) reports as alive.
	pid, err := syscall.ForkExec("/bin/sh", []string{"sh", "-c", "exit 0"}, &syscall.ProcAttr{Sys: &syscall.SysProcAttr{Setpgid: true}})
	if err != nil {
		t.Fatal(err)
	}
	d.records = []Record{{Task: TaskIssue, Agent: "claude", Ref: "acme/r#7", Repo: "acme/r", Num: 7, Dir: co.Dir, PID: pid, Log: log, Runner: "local", StartedAt: time.Now().UTC()}}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline) && !finished(d.snapshot()[0]); time.Sleep(50 * time.Millisecond) {
		d.observeAgents(nil)
	}
	got := waitRun(t, d)
	if got.ExitCode == nil || *got.ExitCode != 0 {
		t.Errorf("outcome = %v %q, want ok", got.ExitCode, got.FailReason)
	}
}

func TestJudgeLean(t *testing.T) {
	n := func(i int) *int { return &i }
	res := func(text string) string { return `{"type":"result","result":"` + text + `"}` }
	for _, tc := range []struct {
		name, log string
		exit      *int
		code, pr  int
		reason    string
	}{
		{"done", "noise on stderr\n" + leanDone, n(0), 0, 12, ""},
		{"failed", res(`run-result: {\"status\":\"failed\",\"why\":\"no access\"}`), n(0), 1, 0, "the agent couldn't finish: no access"},
		{"done without a pr", res(`run-result: {\"status\":\"done\"}`), n(0), 1, 0, "the agent's run-result: line names no pull request"},
		{"no line", res("All good."), n(0), 1, 0, "the agent ended without a run-result: line"},
		{"cli error", `{"type":"result","is_error":true,"result":"Not logged in"}`, n(1), 1, 0, "Not logged in"},
		{"no result", `{"type":"system"}`, n(3), 1, 0, "claude exited 3 without a result"},
		{"killed", `{"type":"assi`, nil, 1, 0, "the agent was stopped before it finished"},
	} {
		o, pr := judgeLean([]byte(tc.log), tc.exit)
		if o.code == nil || *o.code != tc.code || pr != tc.pr || o.reason != tc.reason {
			t.Errorf("%s: code %v pr %d reason %q, want %d %d %q", tc.name, o.code, pr, o.reason, tc.code, tc.pr, tc.reason)
		}
	}
}

func TestReadLean_ChecksThePull(t *testing.T) {
	start := time.Now()
	merged := start
	for _, tc := range []struct {
		name, state, by string
		merged          *time.Time
		updated         time.Time
		err             error
		code            int // -1: unknown
	}{
		{"open", "open", "Me", nil, start, nil, 0},
		{"merged", "closed", "me", &merged, start, nil, 0},
		{"closed", "closed", "me", nil, start, nil, 1},
		{"someone else's", "open", "you", nil, start, nil, 1},
		{"old", "open", "me", nil, start.Add(-time.Hour), nil, 1},
		{"unreachable", "", "", nil, start, errors.New("offline"), -1},
	} {
		d := newTestDispatcher(t, "refuse")
		d.leanPull = func(_ context.Context, repo string, pr int) (leanPull, string, error) {
			if repo != "acme/r" || pr != 12 {
				t.Errorf("asked for %s#%d", repo, pr)
			}
			p := leanPull{State: tc.state, MergedAt: tc.merged, UpdatedAt: tc.updated}
			p.User.Login = tc.by
			return p, "me", tc.err
		}
		log := filepath.Join(t.TempDir(), "log")
		writeFile(t, log, leanDone)
		writeFile(t, leanExit(log), "0")
		o := d.readLean(context.Background(), Record{Repo: "acme/r", Log: log, StartedAt: start})
		got := -1
		if o.code != nil {
			got = *o.code
		}
		if got != tc.code {
			t.Errorf("%s: code %d (%s), want %d", tc.name, got, o.reason, tc.code)
		}
	}
}

func TestLean_OfferedOnlyWhereConfigured(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	it := leanItem()
	if got := d.QueueChoices(it); slices.Contains(got, leanTask) {
		t.Errorf("offered with no config: %v", got)
	}
	if err := d.canQueue(leanTask, it, KindTasks(it.Kind)); err == nil {
		t.Error("queued with no config")
	}
	d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Repos: []string{"acme/r"}}}
	d.opts.Tasks = config.DefaultDispatch()
	if got, want := d.QueueChoices(it), []Task{TaskIssue, leanTask}; !slices.Equal(got, want) {
		t.Errorf("choices = %v, want %v", got, want)
	}
	other := it
	other.Repo = "acme/other"
	if err := d.canQueue(leanTask, other, KindTasks(it.Kind)); err == nil {
		t.Error("queued in a repo the agent doesn't cover")
	}
	pr := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 8}
	if err := d.canQueue("review@claude", pr, KindTasks(pr.Kind)); err == nil {
		t.Error("queued a review")
	}
}

func TestLean_HubOnly(t *testing.T) {
	v := testView()
	for _, m := range pickMachines(v, leanTask, leanItem()) {
		if !m.Local {
			t.Errorf("placed on %s", m.Name)
		}
	}
	if len(pickMachines(v, leanTask, leanItem())) != 1 {
		t.Error("the hub doesn't take it")
	}
}

func TestLeanTranscript(t *testing.T) {
	got, err := leanTranscript([]byte(`{"type":"system"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Looking"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test"}}]}}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true}]}}
`))
	want := `{"messages":[{"info":{"role":"assistant"},"parts":[{"text":"Looking","type":"text"},{"state":{"input":{"command":"go test"},"status":"error"},"tool":"Bash","type":"tool"}]}]}`
	if err != nil || got != want {
		t.Errorf("transcript = %s, %v\nwant %s", got, err, want)
	}
}

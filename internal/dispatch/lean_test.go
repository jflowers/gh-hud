package dispatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/lean"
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
	d.leanReady = func(context.Context, Machine) error { return nil }
	d.leanPull = func(context.Context, string, int) (lean.Pull, string, error) {
		p := lean.Pull{State: "open", UpdatedAt: time.Now()}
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
	if got.PID <= 0 || got.PID == syscall.Getpgrp() {
		t.Errorf("pid %d is not its own process group", got.PID)
	}
	if fi, err := os.Stat(got.Log); err != nil || fi.Mode().Perm() != 0o600 || !strings.HasPrefix(got.Log, filepath.Join(d.o().StateDir, "logs")) {
		t.Errorf("log = %q (%v), want a 0600 file under StateDir/logs", got.Log, err)
	}
	if got.Title != "gh-hud ▸ issue@claude acme/r#7" {
		t.Errorf("title = %q, want the taskCommand title", got.Title)
	}
	if got.SessionID == "" {
		t.Error("no session ID")
	}
	argv, _ := os.ReadFile(out + "/argv")
	for _, want := range []string{"--model\nopus\n", "--permission-mode\nauto\n", "--permission-prompts\nnone\n", "--strict-mcp-config\n", "--append-system-prompt\n" + lean.Boundary + "\n", "--session-id\n" + rec.SessionID + "\n", "Resolve https://github.com/acme/r/issues/7 and", `"Closes #7"`} {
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

func TestLean_RefusedWhenNotReady(t *testing.T) {
	d, co := leanDispatcher(t, "")
	var asked Machine
	d.leanReady = func(_ context.Context, m Machine) error {
		asked = m
		return errors.New("claude isn't logged in on hub: run `claude auth login` there")
	}
	_, err := d.DispatchIn(context.Background(), leanTask, leanItem(), d.localMachine(), co, false)
	if err == nil || !strings.Contains(err.Error(), "claude isn't logged in on hub") {
		t.Fatalf("Dispatch = %v, want the readiness refusal", err)
	}
	if !asked.Local {
		t.Errorf("asked %q, want the hub", asked.Name)
	}
	if recs := d.snapshot(); len(recs) != 0 {
		t.Fatalf("refusal left %d records, want none", len(recs))
	}
}

func TestLean_RefusedOffItsMachines(t *testing.T) {
	d, co := leanDispatcher(t, "")
	cfg := d.opts.Agents["claude"]
	cfg.Machines = []string{"mini2"}
	d.opts.Agents["claude"] = cfg
	_, err := d.DispatchIn(context.Background(), leanTask, leanItem(), d.localMachine(), co, false)
	if err == nil || !strings.Contains(err.Error(), "claude doesn't run on hub") {
		t.Fatalf("Dispatch = %v, want a refusal naming the hub", err)
	}
}

func TestLean_LaunchFailures(t *testing.T) {
	launch := func(t *testing.T, d *Dispatcher, co ghws.Checkout) error {
		t.Helper()
		_, err := d.dispatchLean(context.Background(), leanTask, leanItem(), d.localMachine(), co, "title", "", false, runStart{})
		if recs := d.snapshot(); len(recs) != 0 {
			t.Fatalf("failure left %d records, want none", len(recs))
		}
		return err
	}
	t.Run("no agent configured", func(t *testing.T) {
		d, co := leanDispatcher(t, "")
		d.opts.Agents = nil
		err := launch(t, d, co)
		if err == nil || !strings.HasPrefix(err.Error(), "no [agents.claude] configured") {
			t.Fatalf("dispatchLean = %v, want the no-agent error", err)
		}
	})
	t.Run("claude missing", func(t *testing.T) {
		d, co := leanDispatcher(t, "")
		t.Setenv("PATH", "/nonexistent")
		err := launch(t, d, co)
		if err == nil || !strings.HasPrefix(err.Error(), "claude isn't installed on the hub:") {
			t.Fatalf("dispatchLean = %v, want the missing-claude error", err)
		}
	})
	t.Run("log creation", func(t *testing.T) {
		d, co := leanDispatcher(t, "")
		logs := filepath.Join(d.o().StateDir, "logs")
		os.RemoveAll(logs)
		writeFile(t, logs, "in the way") // a regular file where the logs dir belongs
		err := launch(t, d, co)
		if err == nil || !strings.HasPrefix(err.Error(), "create log:") {
			t.Fatalf("dispatchLean = %v, want the create-log error", err)
		}
	})
	t.Run("logs directory vanished", func(t *testing.T) {
		d, co := leanDispatcher(t, "")
		logs := filepath.Join(d.o().StateDir, "logs")
		if err := os.RemoveAll(logs); err != nil {
			t.Fatal(err)
		}
		err := launch(t, d, co)
		want := fmt.Sprintf("logs directory %s is missing: stat %s: no such file or directory", logs, logs)
		if err == nil || err.Error() != want {
			t.Fatalf("dispatchLean = %v, want %q", err, want)
		}
	})
	t.Run("start", func(t *testing.T) {
		d, co := leanDispatcher(t, "")
		co.Dir = filepath.Join(t.TempDir(), "gone")
		err := launch(t, d, co)
		if err == nil || !strings.HasPrefix(err.Error(), "start claude:") {
			t.Fatalf("dispatchLean = %v, want the start-claude error", err)
		}
	})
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
	writeFile(t, lean.ExitFile(log), "0\n")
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

func TestLean_StopsRunsPastFourHours(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, co := leanDispatcher(t, "")
	// The record below is aged past the cap; the hub that started it has
	// been up longer still, so the run is this incarnation's and the cap
	// kill passes no identity gate (FR-002).
	d.hubStartTime = time.Now().UTC().Add(-6 * time.Hour)
	trap := filepath.Join(t.TempDir(), "termed")
	log := filepath.Join(t.TempDir(), "run.jsonl")
	writeFile(t, log, leanDone+"\n") // no .exit file: the supervisor's stop is the story
	script := "trap 'echo termed >" + trap + "; exit 143' TERM\nwhile :; do sleep 1; done"
	pid, err := syscall.ForkExec("/bin/sh", []string{"sh", "-c", script}, &syscall.ProcAttr{Sys: &syscall.SysProcAttr{Setpgid: true}})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // let sh install the trap before the TERM
	d.records = []Record{{Task: TaskIssue, Agent: "claude", Ref: "acme/r#7", Repo: "acme/r", Num: 7, Dir: co.Dir, PID: pid, Log: log, Runner: "local", StartedAt: time.Now().UTC().Add(-5 * time.Hour)}}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline) && !finished(d.snapshot()[0]); time.Sleep(50 * time.Millisecond) {
		d.observeAgents(nil)
	}
	got := waitRun(t, d)
	if got.FailReason != "stopped after 4h0m0s" {
		t.Errorf("reason = %q, want the four-hour stop", got.FailReason)
	}
	if _, err := os.Stat(trap); err != nil {
		t.Errorf("the child never saw the TERM: %v", err)
	}
}

// A cap below the default stops a run at the configured age, and the
// reason names the configured cap, not the four-hour default (#682).
func TestLean_StopsRunsPastTheConfiguredMaxRun(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a live child")
	}
	d, co := leanDispatcher(t, "")
	d.opts.LeanMaxRun = 2 * time.Hour
	// The record below is aged past the configured cap; the hub that
	// started it has been up longer still, so the run is this
	// incarnation's and the cap kill passes no identity gate (FR-002).
	d.hubStartTime = time.Now().UTC().Add(-6 * time.Hour)
	dir := t.TempDir()
	trap, ready := filepath.Join(dir, "termed"), filepath.Join(dir, "ready")
	log := filepath.Join(dir, "run.jsonl")
	writeFile(t, log, leanDone+"\n") // no .exit file: the supervisor's stop is the story
	script := "trap 'echo termed >" + trap + "; exit 143' TERM\necho ready >" + ready + "\nwhile :; do sleep 1; done"
	pid, err := syscall.ForkExec("/bin/sh", []string{"sh", "-c", script}, &syscall.ProcAttr{Sys: &syscall.SysProcAttr{Setpgid: true}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) { // let sh install its TERM trap first
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the child never started")
		}
	}
	d.records = []Record{{Task: TaskIssue, Agent: "claude", Ref: "acme/r#7", Repo: "acme/r", Num: 7, Dir: co.Dir, PID: pid, Log: log, Runner: "local", StartedAt: time.Now().UTC().Add(-3 * time.Hour)}}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline) && !finished(d.snapshot()[0]); time.Sleep(50 * time.Millisecond) {
		d.observeAgents(nil)
	}
	got := waitRun(t, d)
	if got.FailReason != "stopped after 2h0m0s" {
		t.Errorf("reason = %q, want the two-hour stop", got.FailReason)
	}
	if _, err := os.Stat(trap); err != nil {
		t.Errorf("the child never saw the TERM: %v", err)
	}
}

// judgeLean's rows live in internal/lean (TestJudgeLean), next to the
// protocol code they exercise.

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
		d.leanPull = func(_ context.Context, repo string, pr int) (lean.Pull, string, error) {
			if repo != "acme/r" || pr != 12 {
				t.Errorf("asked for %s#%d", repo, pr)
			}
			p := lean.Pull{State: tc.state, MergedAt: tc.merged, UpdatedAt: tc.updated}
			p.User.Login = tc.by
			return p, "me", tc.err
		}
		log := filepath.Join(t.TempDir(), "log")
		writeFile(t, log, leanDone)
		writeFile(t, lean.ExitFile(log), "0")
		o := readLean(context.Background(), Record{Repo: "acme/r", Log: log, StartedAt: start}, d.leanMaxRun(), readLocal, d.leanPull)
		got := -1
		if o.code != nil {
			got = *o.code
		}
		if got != tc.code {
			t.Errorf("%s: code %d (%s), want %d", tc.name, got, o.reason, tc.code)
		}
	}
}

func TestReadLean_StopsRunsPastFourHours(t *testing.T) {
	d, _ := leanDispatcher(t, "")
	start := time.Now().Add(-5 * time.Hour)
	for _, tc := range []struct {
		name, exit string
		code       int
		reason     string
	}{
		{"no exit file", "", 1, "stopped after 4h0m0s"},
		{"termed", "143\n", 1, "stopped after 4h0m0s"},
		{"clean exit", "0\n", 0, ""},
	} {
		log := filepath.Join(t.TempDir(), "log")
		writeFile(t, log, leanDone)
		if tc.exit != "" {
			writeFile(t, lean.ExitFile(log), tc.exit)
		}
		o := readLean(context.Background(), Record{Repo: "acme/r", Log: log, StartedAt: start}, d.leanMaxRun(), readLocal, d.leanPull)
		got := -1
		if o.code != nil {
			got = *o.code
		}
		if got != tc.code || o.reason != tc.reason {
			t.Errorf("%s: code %d (%s), want %d (%s)", tc.name, got, o.reason, tc.code, tc.reason)
		}
	}
}

// The "stopped after" verdict names the configured cap, not the
// four-hour default (#682).
func TestReadLean_StopsRunsPastTheConfiguredMaxRun(t *testing.T) {
	d, _ := leanDispatcher(t, "")
	d.opts.LeanMaxRun = 2 * time.Hour
	log := filepath.Join(t.TempDir(), "log")
	writeFile(t, log, leanDone) // no .exit file: a stop leaves none
	o := readLean(context.Background(), Record{Repo: "acme/r", Log: log, StartedAt: time.Now().Add(-3 * time.Hour)}, d.leanMaxRun(), readLocal, d.leanPull)
	got := -1
	if o.code != nil {
		got = *o.code
	}
	if got != 1 || o.reason != "stopped after 2h0m0s" {
		t.Errorf("outcome = %d (%s), want the two-hour stop", got, o.reason)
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

// A PR task is offered only when [agents.claude] lists it (FR-001); the
// default list is issues alone.
func TestLean_PRTasksOfferedOnlyWhenListed(t *testing.T) {
	pr := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 8, Merge: "⚠️", CI: model.CIFail}
	for _, tc := range []struct {
		name  string
		tasks []string
		want  []Task
	}{
		{"default", nil, []Task{TaskRebase, TaskCI}},
		{"ci listed", []string{"issue", "ci"}, []Task{TaskRebase, TaskCI, "ci@claude"}},
		{"both listed", []string{"rebase", "ci"}, []Task{TaskRebase, TaskCI, "rebase@claude", "ci@claude"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Repos: []string{"acme/r"}, Tasks: tc.tasks}}
			d.opts.Tasks = config.DefaultDispatch()
			if got := d.QueueChoices(pr); !slices.Equal(got, tc.want) {
				t.Errorf("choices = %v, want %v", got, tc.want)
			}
		})
	}
	d := newTestDispatcher(t, "refuse")
	d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Repos: []string{"acme/r"}}}
	if err := d.canQueue("ci@claude", pr, KindTasks(pr.Kind)); err == nil || err.Error() != "[agents.claude] doesn't take ci" {
		t.Errorf("canQueue = %v, want [agents.claude] doesn't take ci", err)
	}
}

func TestLean_PlacedOnItsMachines(t *testing.T) {
	for _, tc := range []struct {
		machines []string
		want     []string
	}{
		{nil, []string{config.HubMachine}},
		{[]string{"lap2"}, []string{"lap2"}},
		{[]string{config.HubMachine, "lap1"}, []string{config.HubMachine, "lap1"}},
	} {
		v := testView()
		ac := config.AgentConfig{Machines: tc.machines}
		v.runsOn = func(agent, machine string) bool { return agent == "claude" && ac.RunsOn(machine) }
		if got := machineNames(pickMachines(v, leanTask, leanItem())); !equalNames(got, tc.want...) {
			t.Errorf("machines %q: placed on %q, want %q", tc.machines, got, tc.want)
		}
		if tc.machines == nil {
			if b := machineBlock(v, leanTask, leanItem(), v.remotes[0]); b != "doesn't run claude" {
				t.Errorf("lap1 says %q, want doesn't run claude", b)
			}
		}
	}
}

// The transcript rendering's exactness test lives in internal/lean
// (TestLeanTranscript), next to the protocol code it exercises.

// readLocal streams a lean run's files on the hub.
func readLocal(ctx context.Context, path string, w io.Writer) error {
	return leanStream(ctx, Machine{Local: true}, path, w)
}

// leanPgid must never hand back a group of 1 or less. The worker writes
// the pgid file, so a corrupt or planted one can read as 1, and a probe
// that stops that group sends kill -TERM -1, which reaches every process
// the worker user owns. With no wait left, the first read decides.
func TestLeanPgid_RejectsInitGroup(t *testing.T) {
	m := Machine{Name: "hub", Local: true}
	for _, tc := range []struct {
		name, content string
		want          int // 0: refused
	}{
		{"launcher group", "4242\n", 4242},
		{"init group", "1\n", 0},
		{"zero", "0\n", 0},
		{"negative", "-7\n", 0},
		{"not a number", "abc\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "run.jsonl")
			if err := os.WriteFile(lean.PgidFile(log), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := leanPgid(context.Background(), m, log, 0)
			if tc.want != 0 {
				if err != nil || got != tc.want {
					t.Fatalf("leanPgid = %d, %v; want %d", got, err, tc.want)
				}
				return
			}
			wantErr := "the launcher on hub didn't start (no " + lean.PgidFile(log) + ")"
			if got != 0 || err == nil || err.Error() != wantErr {
				t.Fatalf("leanPgid = %d, %v; want 0, %q", got, err, wantErr)
			}
		})
	}
}

// A dispatch whose context ends while leanPgid waits must say so, not
// report a launcher that failed to start: the error wraps ctx.Err(), so
// a cancelled dispatch and a worker launch failure read differently in
// logs and to errors.Is.
func TestLeanPgid_ContextEndIsNotLaunchFailure(t *testing.T) {
	m := Machine{Name: "hub", Local: true}
	for _, tc := range []struct {
		name string
		ctx  func(t *testing.T) (context.Context, context.CancelFunc)
		want error
	}{
		{"cancelled before the first read", func(*testing.T) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, cancel
		}, context.Canceled},
		{"its own deadline passed", func(*testing.T) (context.Context, context.CancelFunc) {
			return context.WithDeadline(context.Background(), time.Unix(0, 0))
		}, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "run.jsonl")
			ctx, cancel := tc.ctx(t)
			defer cancel()
			// A wait far longer than the test: only ctx can end it.
			got, err := leanPgid(ctx, m, log, time.Hour)
			wantMsg := "stopped waiting for the launcher on hub (no " + lean.PgidFile(log) + "): " + tc.want.Error()
			if got != 0 || err == nil || err.Error() != wantMsg || !errors.Is(err, tc.want) {
				t.Fatalf("leanPgid = %d, %v; want 0, %q wrapping %v", got, err, wantMsg, tc.want)
			}
		})
	}
	t.Run("cancelled while waiting", func(t *testing.T) {
		log := filepath.Join(t.TempDir(), "run.jsonl")
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			_, err := leanPgid(ctx, m, log, time.Hour)
			done <- err
		}()
		cancel()
		err := <-done
		wantMsg := "stopped waiting for the launcher on hub (no " + lean.PgidFile(log) + "): context canceled"
		if err == nil || err.Error() != wantMsg || !errors.Is(err, context.Canceled) {
			t.Fatalf("leanPgid err = %v; want %q wrapping context.Canceled", err, wantMsg)
		}
	})
}

// A run under bypassPermissions is logged as it launches, naming the run
// and the machine; one under auto logs nothing.
func TestLeanArgs_LogsBypassPermissions(t *testing.T) {
	if testing.Short() {
		t.Skip("sets up git checkouts")
	}
	for _, tc := range []struct {
		mode string
		want []string
	}{
		{"bypassPermissions", []string{"dispatch: lean run with bypassPermissions, no permission checks: task=issue@claude ref=acme/r#7 machine=hub"}},
		{"auto", nil},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			d, co := leanDispatcher(t, "")
			d.opts.Agents = map[string]config.AgentConfig{"claude": {Model: "opus", Repos: []string{"acme/r"}, PermissionMode: tc.mode}}
			var logs []string
			d.logf = func(format string, args ...any) {
				logs = append(logs, fmt.Sprintf(format, args...))
			}
			args, _, _, err := d.leanArgs(leanTask, leanItem(), d.localMachine(), co, "title", runStart{})
			if err != nil {
				t.Fatal(err)
			}
			if i := slices.Index(args, "--permission-mode"); i < 0 || i+1 >= len(args) || args[i+1] != tc.mode {
				t.Errorf("argv %q, want --permission-mode %s", args, tc.mode)
			}
			if !slices.Equal(logs, tc.want) {
				t.Errorf("logged %q, want %q", logs, tc.want)
			}
		})
	}
}

package dispatch

// Lean runs: a frontier model in its own CLI, given a short prompt
// (internal/lean's prompts/) instead of a uf command. A task names its
// agent after an @: "issue@claude" is the issue task run by Claude Code.
// The run is recorded as the plain task with Record.Agent set, so epics,
// resumes and slots treat it like any other.
//
// A lean run is headless. It runs on the machines [agents.<name>] names:
// on the hub as a child of gh-hud, on a worker in a herdr pane, where a
// launcher script (lean.Launcher) runs it and leaves its process group,
// log and exit status on the worker's disk for the hub to read over ssh.
// It gets no MCP servers (the user's include gh-hud's own, which can
// dispatch) and none of the machine's model API keys, which would bill the
// run to the key instead of the CLI's login. A small shell wrapper writes
// the exit status beside the log, so a hub that restarted mid-run can
// still finish the record (reapLeanLocked). herdr can only guess at a
// headless agent's state from its pane, which shows the log, so a remote
// run's liveness and stop go by its process group.
//
// The agent ends with a run-result line. "done" is checked against GitHub:
// the run succeeded only if the pull request it names is there.
//
// The claude protocol — prompt, argv, env, auth, judging, transcripts —
// lives in internal/lean; this file is dispatch's side of it.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/lean"
	"github.com/jflowers/gh-hud/internal/model"
)

// TaskBase is the task without its agent: "issue" for "issue@claude".
func TaskBase(t Task) Task {
	base, _, _ := strings.Cut(string(t), "@")
	return Task(base)
}

// taskAgent is the lean agent the task names, "" for opencode.
func taskAgent(t Task) string {
	_, agent, _ := strings.Cut(string(t), "@")
	return agent
}

// leanFor is the config of the agent task names, or why it can't take it.
func (d *Dispatcher) leanFor(task Task, it model.Item) (config.AgentConfig, error) {
	agent := taskAgent(task)
	cfg, ok := d.o().Agents[agent]
	switch {
	case !ok:
		return cfg, fmt.Errorf("no [agents.%s] configured", agent)
	case TaskBase(task) != TaskIssue:
		return cfg, fmt.Errorf("%s only takes issues, not %s", agent, TaskBase(task))
	case !cfg.Covers(it.Repo):
		return cfg, fmt.Errorf("[agents.%s] doesn't cover %s", agent, it.Repo)
	}
	return cfg, nil
}

// commandFor is what task runs on it, as the menus show it; ok is false
// when nothing is configured.
func (d *Dispatcher) commandFor(task Task, it model.Item) (cmd string, ok bool) {
	if agent := taskAgent(task); agent != "" {
		cfg, err := d.leanFor(task, it)
		return agent + " (" + cfg.Model + ")", err == nil
	}
	tc, _, ok := taskConfig(d.o().Tasks, task, it)
	return tc.Command, ok
}

// withLean adds, after the tasks opencode runs, the ones a lean agent can
// take on it.
func (d *Dispatcher) withLean(it model.Item, tasks []Task) []Task {
	out := slices.Clone(tasks)
	for name := range d.o().Agents {
		for _, t := range tasks {
			lean := Task(string(t) + "@" + name)
			if _, err := d.leanFor(lean, it); err == nil {
				out = append(out, lean)
			}
		}
	}
	return out
}

// leanShell runs scripts on m for internal/lean.
func leanShell(m Machine) lean.Shell {
	return func(ctx context.Context, script string) (string, error) {
		out, _, err := m.RunFull(ctx, "", "sh", "-c", script)
		return out, err
	}
}

// leanReadyOn refuses a lean run on m when claude isn't installed or
// logged in there.
func (d *Dispatcher) leanReadyOn(ctx context.Context, m Machine) error {
	if d.leanReady != nil {
		return d.leanReady(ctx, m)
	}
	return lean.Ready(ctx, machineLabel(m), leanShell(m), botTokenVar)
}

// leanFile reads a lean run's file on the machine that ran it.
func leanFile(ctx context.Context, m Machine, path string) ([]byte, error) {
	if m.Local {
		return os.ReadFile(path)
	}
	out, err := m.Run(ctx, "", "cat", path)
	return []byte(out), err
}

// leanArgs is the run's claude argv, and its session.
func (d *Dispatcher) leanArgs(task Task, it model.Item, m Machine, co ghws.Checkout, title string) ([]string, string, error) {
	cfg, err := d.leanFor(task, it)
	if err != nil {
		return nil, "", err
	}
	rules := ""
	if wantsOrgRules(it) {
		rules = string(orgRulesMD)
	}
	session := lean.NewSessionID()
	prompt := lean.Prompt(it, d.resumeNote(m, co.Dir, it.Ref()))
	return lean.Args(cfg, session, title, rules, prompt), session, nil
}

// leanLogName is the file name of a new run's log.
func leanLogName(task Task, it model.Item) string {
	return fmt.Sprintf("%d-%s-%s.jsonl", time.Now().UnixNano(), sanitize(string(task)), sanitize(it.Ref()))
}

// leanRecord is the record of a lean run that just started.
func leanRecord(task Task, it model.Item, co ghws.Checkout, title, stash, session, log string, auto bool) Record {
	base := TaskBase(task)
	return Record{
		Task:        base,
		Agent:       taskAgent(task),
		Ref:         it.Ref(),
		Repo:        it.Repo,
		Num:         it.Num,
		Dir:         co.Dir,
		Workspace:   co.Workspace,
		Log:         log,
		Title:       title,
		SessionID:   session,
		StartedAt:   time.Now().UTC(),
		Stash:       stash,
		Fingerprint: fingerprint(base, it),
		Auto:        auto,
		Start:       startState(it),
	}
}

// dispatchLean starts the agent task names in the checkout, detached, and
// records the run.
func (d *Dispatcher) dispatchLean(ctx context.Context, task Task, it model.Item, m Machine, co ghws.Checkout, title, stash string, auto bool) (Record, error) {
	if !m.Local {
		return d.dispatchLeanRemote(ctx, task, it, m, co, title, stash, auto)
	}
	args, session, err := d.leanArgs(task, it, m, co, title)
	if err != nil {
		return Record{}, err
	}
	bin, err := lean.Binary()
	if err != nil {
		return Record{}, err
	}
	logsDir := filepath.Join(d.o().StateDir, "logs")
	if _, err := os.Stat(logsDir); errors.Is(err, os.ErrNotExist) {
		// logs is created in New; it can vanish before the run. The
		// open below would only blame the log file's path, so say
		// what's gone.
		return Record{}, fmt.Errorf("logs directory %s is missing: %w", logsDir, err)
	}
	logPath := filepath.Join(logsDir, leanLogName(task, it))
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Record{}, fmt.Errorf("create log: %w", err)
	}
	defer f.Close() //nolint:errcheck // the child holds its own descriptor
	argv := append([]string{"-c", lean.Script, "sh", lean.ExitFile(logPath), bin}, args...)
	cmd := exec.Command("sh", argv...) //nolint:gosec // G204: a fixed script; the arguments are never parsed by the shell
	cmd.Dir = co.Dir
	cmd.Env = lean.Env(os.Environ(), botTokenVar)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		return Record{}, fmt.Errorf("start claude: %w", err)
	}
	rec := leanRecord(task, it, co, title, stash, session, logPath, auto)
	rec.PID, rec.Runner = cmd.Process.Pid, "local"
	d.mu.Lock()
	d.records = append(d.records, rec)
	if d.leanOwned == nil {
		d.leanOwned = map[string]bool{}
	}
	d.leanOwned[runID(rec)] = true
	d.saveStateLocked()
	d.mu.Unlock()
	go func() {
		_ = cmd.Wait() // the status is in lean.ExitFile
		d.finishRecord(rec, nil, false)
	}()
	return rec, nil
}

// dispatchLeanRemote starts the agent in a herdr pane on the worker m: it
// writes the launcher beside the run's log there, has a fresh tab's shell
// run it, and records the run once the launcher has written its process
// group.
func (d *Dispatcher) dispatchLeanRemote(ctx context.Context, task Task, it model.Item, m Machine, co ghws.Checkout, title, stash string, auto bool) (Record, error) {
	args, session, err := d.leanArgs(task, it, m, co, title)
	if err != nil {
		return Record{}, err
	}
	if err := ensureHerdrServer(ctx, m); err != nil {
		return Record{}, err
	}
	out, err := m.Run(ctx, "", "sh", "-c", lean.WriteScript(leanLogName(task, it)+".sh", lean.Launcher(co.Dir, args, botTokenVar)))
	if err != nil {
		return Record{}, fmt.Errorf("write the launcher on %s: %w", m.Name, err)
	}
	script := strings.TrimSpace(out)
	logPath := strings.TrimSuffix(script, ".sh")
	wsID, err := herdrWorkspaceFor(ctx, m, co.Workspace, filepath.Dir(co.Dir))
	if err != nil {
		leanRemove(ctx, m, logPath)
		return Record{}, fmt.Errorf("herdr workspace: %w", err)
	}
	paneID, err := herdrNewTab(ctx, m, wsID, co.Dir, fmt.Sprintf("%s %s#%d", task, shortRepo(it.Repo), it.Num))
	if err != nil {
		leanRemove(ctx, m, logPath)
		return Record{}, fmt.Errorf("herdr tab: %w", err)
	}
	if err := herdrPaneReady(ctx, m, paneID, false, agentSetup{}); err != nil {
		closePane(ctx, m, paneID)
		leanRemove(ctx, m, logPath)
		return Record{}, fmt.Errorf("herdr pane ready: %w", err)
	}
	if err := herdrPaneRun(ctx, m, paneID, "sh "+shellQuote(script)); err != nil {
		closePane(ctx, m, paneID)
		leanRemove(ctx, m, logPath)
		return Record{}, fmt.Errorf("start %s in herdr pane %s: %w", taskAgent(task), paneID, err)
	}
	pgid, err := leanPgid(ctx, m, logPath, d.leanStartWait)
	if err != nil {
		closePane(ctx, m, paneID)
		leanRemove(ctx, m, logPath)
		return Record{}, err
	}
	rec := leanRecord(task, it, co, title, stash, session, logPath, auto)
	rec.Machine, rec.PID = m.key(), pgid
	rec.Runner, rec.WSID, rec.PaneID = "herdr", wsID, paneID
	d.mu.Lock()
	d.records = append(d.records, rec)
	d.saveStateLocked()
	d.mu.Unlock()
	d.invalidateAgents()
	return rec, nil
}

// leanPgid waits for the launcher of the run logging to log on m to write
// its process group. A group of 1 or less is init's, never a launcher's,
// so it keeps waiting until wait runs out.
func leanPgid(ctx context.Context, m Machine, log string, wait time.Duration) (int, error) {
	deadline := time.Now().Add(wait)
	for {
		out, err := m.Run(ctx, "", "cat", lean.PgidFile(log))
		if n, perr := strconv.Atoi(strings.TrimSpace(out)); err == nil && perr == nil && n > 1 {
			return n, nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return 0, fmt.Errorf("the launcher on %s didn't start (no %s)", m.Name, lean.PgidFile(log))
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, fmt.Errorf("the launcher on %s didn't start (no %s)", m.Name, lean.PgidFile(log))
		case <-timer.C:
		}
	}
}

// leanRemove best-effort removes a run's remote files: the launcher
// script and the log with its process-group and exit-status siblings. A
// dispatch that fails after writing the launcher leaves nothing behind.
func leanRemove(ctx context.Context, m Machine, log string) {
	paths := []string{log, log + ".sh", lean.PgidFile(log), lean.PgidFile(log) + ".tmp", lean.ExitFile(log), lean.ExitFile(log) + ".tmp"}
	for i, p := range paths {
		paths[i] = shellQuote(p)
	}
	_, _ = m.Run(ctx, "", "sh", "-c", "rm -f "+strings.Join(paths, " "))
}

// leanMaxRun is the configured cap on how long a lean run may take.
func (d *Dispatcher) leanMaxRun() time.Duration {
	if m := d.o().LeanMaxRun; m > 0 {
		return m
	}
	return config.DefaultLeanMaxRun
}

// reapLeanLocked stops lean runs past the configured cap (leanMaxRun),
// and finishes the ones whose process ended with nobody waiting for it:
// on the hub, because the hub that started them has restarted since; on
// a worker, always (a probe over ssh asks). d.mu is held.
func (d *Dispatcher) reapLeanLocked(now time.Time) {
	maxRun := d.leanMaxRun()
	for _, r := range d.records {
		if r.Agent == "" || finished(r) {
			continue
		}
		id := runID(r)
		if r.Machine != "" {
			if d.leanOwned[id] || d.leanProbing[id] || now.Sub(d.leanProbed[id]) < d.leanProbeEvery {
				continue
			}
			if d.leanProbing == nil {
				d.leanProbing, d.leanProbed = map[string]bool{}, map[string]time.Time{}
			}
			d.leanProbing[id], d.leanProbed[id] = true, now
			go d.probeLean(r, d.leanStopLocked(id, now, now.Sub(r.StartedAt) > maxRun))
			continue
		}
		// A pid of 1 or less is state corruption, not a child: never
		// signal it.
		if now.Sub(r.StartedAt) > maxRun && r.PID > 1 {
			_ = syscall.Kill(-r.PID, syscall.SIGTERM)
		}
		if d.leanOwned[id] {
			continue
		}
		// A hub that restarted in place is still the parent, and an
		// unreaped child looks alive.
		if r.PID > 0 {
			var ws syscall.WaitStatus
			_, _ = syscall.Wait4(r.PID, &ws, syscall.WNOHANG, nil)
		}
		if pidAlive(r.PID) {
			continue
		}
		d.ownLeanLocked(id)
		go d.finishRecord(r, nil, false)
	}
}

// ownLeanLocked claims finishing the run: false when another goroutine
// already has. d.mu is held.
func (d *Dispatcher) ownLeanLocked(id string) bool {
	if d.leanOwned[id] {
		return false
	}
	if d.leanOwned == nil {
		d.leanOwned = map[string]bool{}
	}
	d.leanOwned[id] = true
	return true
}

// bgCtx is the parent for work that outlives a request (a remote lean
// probe, the cancel watcher): the dispatcher's own background context
// when New built it, the ambient background for a zero-value one.
func (d *Dispatcher) bgCtx() context.Context {
	if d.bgctx != nil {
		return d.bgctx
	}
	return context.Background()
}

// leanGrace is how long a remote lean run has between SIGTERM and
// SIGKILL: leanKillGrace, or cancelGone on a dispatcher New didn't build.
func (d *Dispatcher) leanGrace() time.Duration {
	if d.leanKillGrace > 0 {
		return d.leanKillGrace
	}
	return cancelGone
}

// leanStopLocked is what the probe of remote run id sends: nothing while
// the run is under its cap, SIGTERM once it's over, and SIGKILL once the
// first SIGTERM is leanGrace old, for a run that traps or ignores it. The
// first SIGTERM is remembered here, so a hub that restarted sends SIGTERM
// again before it kills. d.mu is held.
func (d *Dispatcher) leanStopLocked(id string, now time.Time, over bool) lean.Stop {
	if !over {
		return lean.Look
	}
	if t, ok := d.leanTermed[id]; ok {
		if now.Sub(t) >= d.leanGrace() {
			return lean.Kill
		}
		return lean.Term
	}
	if d.leanTermed == nil {
		d.leanTermed = map[string]time.Time{}
	}
	d.leanTermed[id] = now
	return lean.Term
}

// probeLean asks a remote lean run's machine whether it's still going,
// sending it stop first, and finishes it once it isn't. An unreachable
// machine leaves it for the next probe.
func (d *Dispatcher) probeLean(r Record, stop lean.Stop) {
	ctx, cancel := context.WithTimeout(d.bgCtx(), 30*time.Second)
	defer cancel()
	state, err := leanState(ctx, d.machineFor(r.Machine), r, stop)
	id := runID(r)
	d.mu.Lock()
	delete(d.leanProbing, id)
	if err == nil && state != lean.ProbeLive {
		delete(d.leanTermed, id)
	}
	mine := err == nil && state != lean.ProbeLive && d.ownLeanLocked(id)
	d.mu.Unlock()
	if mine {
		d.finishRecord(r, nil, true)
	}
}

// leanState is what a remote lean run's probe answers.
func leanState(ctx context.Context, m Machine, r Record, stop lean.Stop) (string, error) {
	if r.PID <= 0 {
		return lean.ProbeGone, nil
	}
	out, err := m.Run(ctx, "", "sh", "-c", lean.ProbeScript(r.Log, r.PID, stop))
	return strings.TrimSpace(out), err
}

// cancelLeanRemote stops a remote lean run's process group with SIGTERM,
// then finishes the record once nothing of it is left. A run still there
// after leanGrace traps or ignores SIGTERM: its group gets SIGKILL, so it
// isn't left running on the worker after the record says it's done.
func (d *Dispatcher) cancelLeanRemote(ctx context.Context, rec Record) error {
	m := d.machineFor(rec.Machine)
	if _, err := leanState(ctx, m, rec, lean.Term); err != nil {
		return fmt.Errorf("stop %s on %s: %w", rec.Agent, m.Name, err)
	}
	grace := d.leanGrace()
	go func() { //nolint:gosec // G118: finishes after the request, on its own timeout
		bg, cancel := context.WithTimeout(d.bgCtx(), grace+35*time.Second)
		defer cancel()
		deadline := time.Now().Add(grace)
		for {
			if st, err := leanState(bg, m, rec, lean.Look); err == nil && st != lean.ProbeLive {
				break
			}
			if !time.Now().Before(deadline) {
				kctx, kcancel := context.WithTimeout(bg, 30*time.Second)
				if _, err := leanState(kctx, m, rec, lean.Kill); err != nil {
					d.logger()("SIGKILL %s on %s, still there %s after SIGTERM, failed: %v", rec.Agent, m.Name, grace, err)
				}
				kcancel()
				break
			}
			time.Sleep(min(time.Second, time.Until(deadline)))
		}
		d.mu.Lock()
		mine := d.ownLeanLocked(runID(rec))
		d.mu.Unlock()
		if mine {
			d.finishRecord(rec, nil, true)
		}
	}()
	return nil
}

// leanFailed is a failed outcome.
func leanFailed(summary, reason string) outcome {
	one := 1
	return outcome{code: &one, summary: summary, reason: truncateRunes(reason, 300)}
}

// readLean is a finished lean run's outcome; maxRun is the cap the run
// was stopped under (Options.LeanMaxRun). file reads the run's files
// where it ran. read overrides how the pull request a run claims is
// checked; nil uses GitHub.
func readLean(ctx context.Context, r Record, maxRun time.Duration, file func(context.Context, string) ([]byte, error), read func(context.Context, string, int) (lean.Pull, string, error)) outcome {
	log, err := file(ctx, r.Log)
	if err != nil {
		return outcome{reason: "read the run's log: " + err.Error()}
	}
	var exit *int
	if b, err := file(ctx, lean.ExitFile(r.Log)); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			exit = &n
		}
	}
	v, pr := lean.Judge(log, exit)
	o := outcome{code: v.Code, summary: truncateRunes(v.Summary, summaryMax), reason: truncateRunes(v.Reason, 300)}
	stopped := exit == nil || *exit == 128+int(syscall.SIGTERM)
	if stopped && time.Since(r.StartedAt) > maxRun {
		return leanFailed(o.summary, "stopped after "+maxRun.String())
	}
	if pr == 0 {
		return o
	}
	if read == nil {
		read = lean.ReadPull
	}
	p, me, err := read(ctx, r.Repo, pr)
	switch {
	case err != nil:
		return outcome{summary: o.summary, reason: fmt.Sprintf("couldn't check pull request #%d: %v", pr, err)}
	case p.State != "open" && p.MergedAt == nil:
		return leanFailed(o.summary, fmt.Sprintf("the agent named pull request #%d, which is closed", pr))
	case !strings.EqualFold(p.User.Login, me) || p.UpdatedAt.Before(r.StartedAt.Add(-tuiSessionSkew)):
		return leanFailed(o.summary, fmt.Sprintf("the agent named pull request #%d, which this run didn't open or update", pr))
	}
	return o
}

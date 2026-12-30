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
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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
	case !cfg.Takes(string(TaskBase(task))):
		return cfg, fmt.Errorf("[agents.%s] doesn't take %s", agent, TaskBase(task))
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

// leanStream copies a lean run's file on the machine that ran it to w as
// it reads it, so a log of any size is never held whole (#671).
func leanStream(ctx context.Context, m Machine, path string, w io.Writer) error {
	if !m.Local {
		return m.streamScript(ctx, machineScript("", []string{"cat", path}), w)
	}
	f, err := os.Open(path) //nolint:gosec // G304: a run's own log, named by leanLogName
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read-only
	_, err = io.Copy(w, f)
	return err
}

// leanKeepLogs is how many lean run logs the hub's logs directory keeps,
// with their exit-status files; a run still going keeps its log however
// old it is.
const leanKeepLogs = 50

// pruneLeanLogs removes the oldest lean run logs in dir, beyond the
// newest leanKeepLogs, with the exit-status files beside them; a log in
// live, a run not finished, stays. The opencode logs sharing dir aren't
// lean's to prune. Names start with the time in nanoseconds, so their
// order is the runs'.
func pruneLeanLogs(dir string, live map[string]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var logs []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") && e.Type().IsRegular() {
			logs = append(logs, filepath.Join(dir, e.Name()))
		}
	}
	if len(logs) <= leanKeepLogs {
		return
	}
	for _, log := range logs[:len(logs)-leanKeepLogs] {
		if live[log] {
			continue
		}
		for _, p := range []string{log, lean.ExitFile(log), lean.ExitFile(log) + ".tmp"} {
			_ = os.Remove(p)
		}
	}
}

// liveLeanLogsLocked is the logs of the lean runs not finished yet.
// d.mu is held.
func (d *Dispatcher) liveLeanLogsLocked() map[string]bool {
	live := map[string]bool{}
	for _, r := range d.records {
		if r.Agent != "" && !finished(r) {
			live[r.Log] = true
		}
	}
	return live
}

// leanArgs is the run's claude argv, its session, and its prompt's id
// (leanPromptID). The prompt's note is start.note, a piece's context,
// when set, else the resume note for the checkout.
func (d *Dispatcher) leanArgs(task Task, it model.Item, m Machine, co ghws.Checkout, title string, start runStart) ([]string, string, string, error) {
	cfg, err := d.leanFor(task, it)
	if err != nil {
		return nil, "", "", err
	}
	rules := ""
	if wantsOrgRules(it) {
		rules = string(orgRulesMD)
	}
	note := start.note
	if note == "" {
		note = d.resumeNote(m, co.Dir, it.Ref())
	}
	prompt, err := lean.Prompt(string(TaskBase(task)), it, note)
	if err != nil {
		return nil, "", "", err
	}
	if cfg.PermissionMode == config.PermissionModeBypass {
		// Nothing checks what this run does, so say so where an audit
		// of the hub's log would look.
		d.logger()("dispatch: lean run with %s, no permission checks: task=%s ref=%s machine=%s", config.PermissionModeBypass, task, it.Ref(), machineLabel(m))
	}
	session := lean.NewSessionID()
	return lean.Args(cfg, session, title, rules, prompt), session, leanPromptID(TaskBase(task), start.note != "", prompt), nil
}

// leanPromptID names the prompt a lean run got: its prompt file, "+piece"
// when it carried a piece's context, and a short hash of the full text,
// so runs on different prompts can be told apart later (#1010).
func leanPromptID(base Task, piece bool, prompt string) string {
	sum := sha256.Sum256([]byte(prompt))
	id := string(base) + ".md"
	if piece {
		id += "+piece"
	}
	return id + "@" + hex.EncodeToString(sum[:4])
}

// leanLogName is the file name of a new run's log.
func leanLogName(task Task, it model.Item) string {
	return fmt.Sprintf("%d-%s-%s.jsonl", time.Now().UnixNano(), sanitize(string(task)), sanitize(it.Ref()))
}

// runStart is what a run's record holds from its launch: the commit it
// started on and, for feedback, the review dispatch it answers. note is a
// lean run's prompt note in place of the resume note (a piece's context,
// pipelines.go), and prompt the id of the prompt it got.
type runStart struct {
	head, corr   string
	note, prompt string
}

// leanRecord is the record of a lean run that just started. It holds
// start from the outset, so a run that ends at once is still judged
// against its start head.
func leanRecord(task Task, it model.Item, co ghws.Checkout, title, stash, session, log string, auto bool, start runStart) Record {
	base := TaskBase(task)
	return Record{
		Harness:             HarnessLean,
		StartHead:           start.head,
		DispatchCorrelation: start.corr,
		Prompt:              start.prompt,
		Task:                base,
		Agent:               taskAgent(task),
		Ref:                 it.Ref(),
		Repo:                it.Repo,
		Num:                 it.Num,
		Dir:                 co.Dir,
		Workspace:           co.Workspace,
		Log:                 log,
		Title:               title,
		SessionID:           session,
		StartedAt:           time.Now().UTC(),
		Stash:               stash,
		Fingerprint:         fingerprint(base, it),
		Auto:                auto,
		Start:               startState(it),
	}
}

// dispatchLean starts the agent task names in the checkout, detached, and
// records the run. On the hub it also captures the child's process
// identity with its pid: a failed capture is only logged (FR-003 governs
// the zero token), while a failed save is the dispatch's error — the
// record stays in memory either way and is reaped when the child ends.
func (d *Dispatcher) dispatchLean(ctx context.Context, task Task, it model.Item, m Machine, co ghws.Checkout, title, stash string, auto bool, start runStart) (Record, error) {
	if !m.Local {
		return d.dispatchLeanRemote(ctx, task, it, m, co, title, stash, auto, start)
	}
	args, session, prompt, err := d.leanArgs(task, it, m, co, title, start)
	if err != nil {
		return Record{}, err
	}
	start.prompt = prompt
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
	rec := leanRecord(task, it, co, title, stash, session, logPath, auto, start)
	rec.PID, rec.Runner = cmd.Process.Pid, "local"
	// Capture the process identity while the pid is live, before the run
	// is recorded: ProcStart then persists atomically with PID and
	// StartedAt in the same save (FR-001). A failed capture leaves it
	// zero and only says why — the run is still recorded, and FR-003's
	// fail-closed rule governs a zero token when the run is reaped.
	if start, err := procStartToken(rec.PID); err != nil {
		d.logger()("dispatch: lean identity capture failed: ref=%s pid=%d: %v", rec.Ref, rec.PID, err)
	} else {
		rec.ProcStart = start
	}
	d.mu.Lock()
	d.records = append(d.records, rec)
	if d.leanOwned == nil {
		d.leanOwned = map[string]bool{}
	}
	d.leanOwned[runID(rec)] = true
	// A dispatch must not lose its run to a failed save (FR-001): the
	// error becomes the dispatch's, while the record above stays in
	// memory for the reaper.
	saveErr := d.saveStateLocked()
	live := d.liveLeanLogsLocked()
	d.mu.Unlock()
	pruneLeanLogs(logsDir, live)
	// The child runs on both paths, and the in-memory record must be
	// reaped when it ends, so exactly one goroutine waits on it whether
	// the save worked or not.
	go func() {
		_ = cmd.Wait() // the status is in lean.ExitFile
		d.finishRecord(rec, nil, false)
	}()
	if saveErr != nil {
		return Record{}, fmt.Errorf("record the run: %w", saveErr)
	}
	return rec, nil
}

// dispatchLeanRemote starts the agent in a herdr pane on the worker m: it
// writes the launcher beside the run's log there, has a fresh tab's shell
// run it, and records the run once the launcher has written its process
// group.
func (d *Dispatcher) dispatchLeanRemote(ctx context.Context, task Task, it model.Item, m Machine, co ghws.Checkout, title, stash string, auto bool, start runStart) (Record, error) {
	args, session, prompt, err := d.leanArgs(task, it, m, co, title, start)
	if err != nil {
		return Record{}, err
	}
	start.prompt = prompt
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
	// The lean pane runs Claude Code, not opencode: the v1 pane line
	// (agent-env, no bot token) is all it needs.
	line, err := paneSetupForMajor(1, false, agentSetup{}, "")
	if err != nil {
		leanRemove(ctx, m, logPath)
		return Record{}, fmt.Errorf("herdr pane setup: %w", err)
	}
	if err := herdrPaneReady(ctx, m, paneID, line); err != nil {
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
	rec := leanRecord(task, it, co, title, stash, session, logPath, auto, start)
	rec.Machine, rec.PID = m.key(), pgid
	rec.Runner, rec.WSID, rec.PaneID = "herdr", wsID, paneID
	d.mu.Lock()
	d.records = append(d.records, rec)
	_ = d.saveStateLocked()
	d.mu.Unlock()
	d.invalidateAgents()
	return rec, nil
}

// leanPgid waits for the launcher of the run logging to log on m to write
// its process group. A group of 1 or less is init's, never a launcher's,
// so it keeps waiting until wait runs out. If ctx ends first, the error
// wraps ctx.Err() instead of saying the launcher didn't start.
func leanPgid(ctx context.Context, m Machine, log string, wait time.Duration) (int, error) {
	deadline := time.Now().Add(wait)
	// A cancelled dispatch is not a launcher that failed to start: the
	// error wraps ctx's so logs and errors.Is can tell them apart.
	stopped := func() error {
		return fmt.Errorf("stopped waiting for the launcher on %s (no %s): %w", m.Name, lean.PgidFile(log), ctx.Err())
	}
	for {
		out, err := m.Run(ctx, "", "cat", lean.PgidFile(log))
		if n, perr := strconv.Atoi(strings.TrimSpace(out)); err == nil && perr == nil && n > 1 {
			return n, nil
		}
		if ctx.Err() != nil {
			return 0, stopped()
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("the launcher on %s didn't start (no %s)", m.Name, lean.PgidFile(log))
		}
		timer := time.NewTimer(500 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, stopped()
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
// SIGKILLs a stopped or cancelled one that outlasts leanGrace after its
// SIGTERM, and finishes the ones whose process ended with nobody waiting for it:
// on the hub, because the hub that started them has restarted since; on
// a worker, always (a probe over ssh asks). A run from before this hub
// started is killed only once its pid's identity verifies (FR-002) —
// or, on a platform that cannot supply identity at all, while FR-004's
// window after the hub's start is still open; one that doesn't finishes
// unsigalled. d.mu is held.
func (d *Dispatcher) reapLeanLocked(now time.Time) {
	maxRun := d.leanMaxRun()
	for _, r := range d.records {
		if r.Agent == "" {
			continue
		}
		id := runID(r)
		if finished(r) {
			delete(d.leanTermed, id)
			continue
		}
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
		if d.stopLocalLeanLocked(r, id, now, now.Sub(r.StartedAt) > maxRun) {
			continue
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

// stopLocalLeanLocked signals local run r what leanLocalStopLocked says
// it's owed, over when it's past the cap; it reports whether it finished
// the run instead. A pid of 1 or less is state corruption, not a child:
// never signal it. A run this hub started is its own child; one from
// before hubStartTime is a previous incarnation's, and its pid may have
// been reused by another process since, so identity gates the signal
// (FR-002/FR-003) — except where the platform cannot supply identity at
// all, where FR-004's bounded window gates it instead. A run past the cap
// that fails the gate finishes unsignalled; a cancelled one under the cap
// gets no SIGKILL and is left to end as before. d.mu is held.
func (d *Dispatcher) stopLocalLeanLocked(r Record, id string, now time.Time, over bool) bool {
	stop := d.leanLocalStopLocked(id, now, over, r.Cancelled)
	if stop == lean.Look || r.PID <= 1 {
		return false
	}
	if reason := d.leanSuppressReason(r, now); reason != "" {
		if over {
			d.suppressLeanKillLocked(r, id, reason, now)
		}
		return over
	}
	sig := syscall.SIGTERM
	if stop == lean.Kill {
		sig = syscall.SIGKILL
	}
	_ = killLeanGroup(-r.PID, sig)
	return false
}

// killLeanGroup sends sig to the process group a lean run was started
// in: pgid arrives already negative, because Setpgid made the child its
// own group leader, so the group is -pid. A package-level hook following
// procStartToken: production never overrides it, and tests swap it to
// observe the exact target and signal without touching a real group.
var killLeanGroup = syscall.Kill

// leanSuppressReason returns "" when the reaper may send its cap kill to
// a run past leanMaxRun, and otherwise why it must not (FR-002/FR-003,
// FR-004). now is the reap time; only the window consults it:
//
//   - A run this hub started — StartedAt on or after hubStartTime — is its
//     own child, trusted with no identity check.
//   - On a platform that cannot supply process identity at all (the
//     proc_other.go build), FR-004's bounded window replaces the gate
//     for a previous incarnation's run: the cap kill still goes out
//     while the hub is younger than min(2·leanMaxRun, 30 minutes) — it
//     started recently enough that a stale pid is unlikely to have been
//     reused — and past that the run suppresses as window-expiry. The
//     window is a platform-wide fallback of last resort: it never
//     applies where identity can be read, and never to one unreadable
//     pid.
//   - A previous incarnation's run must verify its pid's identity
//     first. A record that stored none (FR-003) suppresses without
//     consulting the platform hook, and an unreadable or mismatched pid
//     never verifies: never license to kill it.
func (d *Dispatcher) leanSuppressReason(r Record, now time.Time) string {
	if !r.StartedAt.Before(d.hubStartTime) {
		return ""
	}
	if !procIdentitySupported {
		// FR-004: no pid read can ever verify here, so the hub's own
		// age decides instead. The window is min(2·leanMaxRun,
		// 30 minutes), computed at reap time and never one bound alone:
		// a short cap tightens it below 30 minutes, a long one cannot
		// stretch it past them.
		if window := min(2*d.leanMaxRun(), 30*time.Minute); now.Sub(d.hubStartTime) < window {
			return ""
		}
		return "window-expiry"
	}
	if r.ProcStart == 0 {
		return "missing-stored-identity"
	}
	ok, err := verifyPID(r.PID, r.ProcStart)
	if err != nil {
		// Fail closed: errProcUnsupported and one unreadable pid alike
		// mean the identity is unknown, and unknown never kills.
		return "unreadable-identity"
	}
	if !ok {
		return "identity-mismatch"
	}
	return ""
}

// suppressLeanKillLocked ends a run whose cap kill the identity gate
// refused: without a verified identity the hub can neither signal the
// process nor claim to know how it ended, so the run finishes here, gone
// with the hub that started it. It mirrors the dead-run finish in
// reapLeanLocked — the run is claimed so nothing else finishes it, the
// record reaches a terminal state, and the state is saved — but inline:
// d.mu is held, so nothing here may take it again. d.mu is held.
func (d *Dispatcher) suppressLeanKillLocked(r Record, id, reason string, now time.Time) {
	d.logger()("dispatch: lean reap suppressed kill: ref=%s runID=%s pid=%d reason=%s", r.Ref, runID(r), r.PID, reason)
	d.ownLeanLocked(id)
	for i := range d.records {
		if !sameRecord(d.records[i], r) {
			continue
		}
		rec := &d.records[i]
		at := now.UTC()
		rec.FinishedAt = &at
		rec.FinishError = "identity unverified after restart and process gone"
	}
	_ = d.saveStateLocked()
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

// leanGrace is how long a lean run has between SIGTERM and SIGKILL:
// leanKillGrace, or cancelGone on a dispatcher New didn't build.
func (d *Dispatcher) leanGrace() time.Duration {
	if d.leanKillGrace > 0 {
		return d.leanKillGrace
	}
	return cancelGone
}

// leanStopLocked is what the reaper sends lean run id, by the probe on a
// worker or straight to the process group on the hub: nothing while the
// run is under its cap, SIGTERM once it's over, and SIGKILL once the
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
	d.noteLeanTermLocked(id, now)
	return lean.Term
}

// noteLeanTermLocked records that run id was sent SIGTERM at, the start
// of its grace before SIGKILL. d.mu is held.
func (d *Dispatcher) noteLeanTermLocked(id string, at time.Time) {
	if d.leanTermed == nil {
		d.leanTermed = map[string]time.Time{}
	}
	d.leanTermed[id] = at
}

// leanLocalStopLocked is what the reaper sends a local run id: what
// leanStopLocked sends once the run is over its cap, and otherwise, for
// a cancelled run, SIGKILL once the cancel's SIGTERM is leanGrace old,
// for a run that traps or ignores it, and nothing before that. cancelRun
// records when it sent the SIGTERM; a hub that restarted since starts
// the grace on its first pass. d.mu is held.
func (d *Dispatcher) leanLocalStopLocked(id string, now time.Time, over, cancelled bool) lean.Stop {
	if over {
		return d.leanStopLocked(id, now, true)
	}
	if !cancelled {
		return lean.Look
	}
	t, ok := d.leanTermed[id]
	if !ok {
		d.noteLeanTermLocked(id, now)
		return lean.Look
	}
	if now.Sub(t) >= d.leanGrace() {
		return lean.Kill
	}
	return lean.Look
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
// was stopped under (Options.LeanMaxRun). stream copies the run's files
// where it ran, so the log is judged as it comes, never held whole. read overrides how the pull request a run claims is
// checked; nil uses GitHub.
func readLean(ctx context.Context, r Record, maxRun time.Duration, stream func(context.Context, string, io.Writer) error, read func(context.Context, string, int) (lean.Pull, string, error)) outcome {
	var scan lean.Scan
	if err := stream(ctx, r.Log, &scan); err != nil {
		return outcome{reason: "read the run's log: " + err.Error()}
	}
	var exit *int
	var b bytes.Buffer
	if err := stream(ctx, lean.ExitFile(r.Log), &b); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(b.String())); err == nil {
			exit = &n
		}
	}
	v, pr := scan.Judge(exit)
	o := outcome{
		code: v.Code, summary: truncateRunes(v.Summary, summaryMax), reason: truncateRunes(v.Reason, 300),
		status: v.Status, pr: pr, threads: v.Threads, model: v.Model, usage: leanUsage(v.Usage),
	}
	stopped := exit == nil || *exit == 128+int(syscall.SIGTERM)
	if stopped && time.Since(r.StartedAt) > maxRun {
		return leanFailedAs(o, "stopped after "+maxRun.String())
	}
	if pr == 0 {
		return o
	}
	return checkLeanPR(ctx, r, o, read)
}

// checkLeanPR checks the pull request a successful run named: a PR task
// must name its own (what it pushed is judged once the checkout is
// inspected, judgeLeanAfter); an issue run's must be open or merged, the
// operator's, and updated by the run. read nil uses GitHub.
func checkLeanPR(ctx context.Context, r Record, o outcome, read func(context.Context, string, int) (lean.Pull, string, error)) outcome {
	pr := o.pr
	switch {
	case r.Task.onPRHead() && pr != r.Num:
		return leanFailedAs(o, fmt.Sprintf("the agent named pull request #%d, not this run's #%d", pr, r.Num))
	case r.Task.onPRHead():
		return o
	case o.status == lean.StatusNothing:
		return leanFailedAs(o, "the agent reported nothing to do, but an issue run must open a pull request")
	}
	if read == nil {
		read = lean.ReadPull
	}
	p, me, err := read(ctx, r.Repo, pr)
	switch {
	case err != nil:
		return outcome{summary: o.summary, reason: fmt.Sprintf("couldn't check pull request #%d: %v", pr, err), model: o.model, usage: o.usage}
	case p.State != "open" && p.MergedAt == nil:
		return leanFailedAs(o, fmt.Sprintf("the agent named pull request #%d, which is closed", pr))
	case !strings.EqualFold(p.User.Login, me) || p.UpdatedAt.Before(r.StartedAt.Add(-tuiSessionSkew)):
		return leanFailedAs(o, fmt.Sprintf("the agent named pull request #%d, which this run didn't open or update", pr))
	}
	return o
}

// leanUsage is a lean run's usage as a RunUsage; nil stays nil.
func leanUsage(u *lean.Usage) *RunUsage {
	if u == nil {
		return nil
	}
	return &RunUsage{
		Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheWrite: u.CacheWrite,
		Cost: u.Cost, Steps: u.Turns, ToolCalls: u.ToolCalls, Sessions: 1,
	}
}

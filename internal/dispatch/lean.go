package dispatch

// Lean runs: a frontier model in its own CLI, given a short prompt
// (internal/lean's prompts/) instead of a uf command. A task names its
// agent after an @: "issue@claude" is the issue task run by Claude Code.
// The run is recorded as the plain task with Record.Agent set, so epics,
// resumes and slots treat it like any other.
//
// A lean run is headless and local to the hub. It gets no MCP servers (the
// user's include gh-hud's own, which can dispatch) and none of the hub's
// model API keys, which would bill the run to the key instead of the CLI's
// login. Its output is the run's log; a small shell wrapper writes the
// exit status beside it, so a hub that restarted mid-run can still finish
// the record (reapLeanLocked).
//
// The agent ends with a run-result line. "done" is checked against GitHub:
// the run succeeded only if the pull request it names is there.
//
// The claude protocol — prompt, argv, env, auth, judging, transcripts —
// lives in internal/lean; this file is dispatch's side of it.

import (
	"context"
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

// dispatchLean starts the agent task names in the checkout, detached, and
// records the run.
func (d *Dispatcher) dispatchLean(task Task, it model.Item, m Machine, co ghws.Checkout, title, stash string, auto bool) (Record, error) {
	cfg, err := d.leanFor(task, it)
	if err != nil {
		return Record{}, err
	}
	bin, err := lean.Binary()
	if err != nil {
		return Record{}, err
	}
	rules := ""
	if wantsOrgRules(it) {
		rules = string(orgRulesMD)
	}
	base, session := TaskBase(task), lean.NewSessionID()
	prompt := lean.Prompt(it, d.resumeNote(m, co.Dir, it.Ref()))
	logPath := filepath.Join(d.o().StateDir, "logs", fmt.Sprintf("%d-%s-%s.jsonl", time.Now().UnixNano(), sanitize(string(task)), sanitize(it.Ref())))
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Record{}, fmt.Errorf("create log: %w", err)
	}
	defer f.Close() //nolint:errcheck // the child holds its own descriptor
	argv := append([]string{"-c", lean.Script, "sh", lean.ExitFile(logPath), bin}, lean.Args(cfg, session, title, rules, prompt)...)
	cmd := exec.Command("sh", argv...) //nolint:gosec // G204: a fixed script; the arguments are never parsed by the shell
	cmd.Dir = co.Dir
	cmd.Env = lean.Env(os.Environ(), botTokenVar)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		return Record{}, fmt.Errorf("start claude: %w", err)
	}
	rec := Record{
		Task:        base,
		Agent:       taskAgent(task),
		Ref:         it.Ref(),
		Repo:        it.Repo,
		Num:         it.Num,
		Dir:         co.Dir,
		Workspace:   co.Workspace,
		PID:         cmd.Process.Pid,
		Log:         logPath,
		Title:       title,
		SessionID:   session,
		StartedAt:   time.Now().UTC(),
		Stash:       stash,
		Fingerprint: fingerprint(base, it),
		Auto:        auto,
		Start:       startState(it),
		Runner:      "local",
	}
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

// reapLeanLocked stops lean runs past lean.MaxRun, and finishes the ones
// whose process ended with nobody waiting for it: the hub that started
// them has restarted since. d.mu is held.
func (d *Dispatcher) reapLeanLocked(now time.Time) {
	for _, r := range d.records {
		if r.Agent == "" || finished(r) {
			continue
		}
		if now.Sub(r.StartedAt) > lean.MaxRun && r.PID > 0 {
			_ = syscall.Kill(-r.PID, syscall.SIGTERM)
		}
		if d.leanOwned[runID(r)] {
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
		if d.leanOwned == nil {
			d.leanOwned = map[string]bool{}
		}
		d.leanOwned[runID(r)] = true
		go d.finishRecord(r, nil, false)
	}
}

// leanFailed is a failed outcome.
func leanFailed(summary, reason string) outcome {
	one := 1
	return outcome{code: &one, summary: summary, reason: truncateRunes(reason, 300)}
}

// readLean is a finished lean run's outcome. read overrides how the pull
// request a run claims is checked; nil uses GitHub.
func readLean(ctx context.Context, r Record, read func(context.Context, string, int) (lean.Pull, string, error)) outcome {
	log, err := os.ReadFile(r.Log)
	if err != nil {
		return outcome{reason: "read the run's log: " + err.Error()}
	}
	var exit *int
	if b, err := os.ReadFile(lean.ExitFile(r.Log)); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			exit = &n
		}
	}
	v, pr := lean.Judge(log, exit)
	o := outcome{code: v.Code, summary: truncateRunes(v.Summary, summaryMax), reason: truncateRunes(v.Reason, 300)}
	stopped := exit == nil || *exit == 128+int(syscall.SIGTERM)
	if stopped && time.Since(r.StartedAt) > lean.MaxRun {
		return leanFailed(o.summary, "stopped after "+lean.MaxRun.String())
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

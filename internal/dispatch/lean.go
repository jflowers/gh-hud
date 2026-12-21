package dispatch

// Lean runs: a frontier model in its own CLI, given a short prompt
// (prompts/) instead of a uf command. A task names its agent after an @:
// "issue@claude" is the issue task run by Claude Code. The run is recorded
// as the plain task with Record.Agent set, so epics, resumes and slots
// treat it like any other.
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

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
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
	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

//go:embed prompts/issue.md
var leanIssuePrompt string

const (
	// leanResultLine starts the line a lean agent ends its run with.
	leanResultLine = "run-result:"
	// leanMaxRun is how long a lean run may take before it is stopped.
	leanMaxRun = 4 * time.Hour
	// leanScript runs "$@" and leaves its exit status in the file $1.
	// The trap has it outlive a cancel's SIGTERM until the agent is gone,
	// so nothing is still writing when the checkout is cleaned up.
	leanScript = `trap : TERM; f=$1; shift; "$@"; rc=$?; echo "$rc" >"$f.tmp" && mv "$f.tmp" "$f"; exit "$rc"`
)

// Base is the task without its agent: "issue" for "issue@claude".
func (t Task) Base() Task {
	base, _, _ := strings.Cut(string(t), "@")
	return Task(base)
}

// Agent is the lean agent the task names, "" for opencode.
func (t Task) Agent() string {
	_, agent, _ := strings.Cut(string(t), "@")
	return agent
}

// leanFor is the config of the agent task names, or why it can't take it.
func (d *Dispatcher) leanFor(task Task, it model.Item) (config.AgentConfig, error) {
	cfg, ok := d.o().Agents[task.Agent()]
	switch {
	case !ok:
		return cfg, fmt.Errorf("no [agents.%s] configured", task.Agent())
	case task.Base() != TaskIssue:
		return cfg, fmt.Errorf("%s only takes issues, not %s", task.Agent(), task.Base())
	case !cfg.Covers(it.Repo):
		return cfg, fmt.Errorf("[agents.%s] doesn't cover %s", task.Agent(), it.Repo)
	}
	return cfg, nil
}

// commandFor is what task runs on it, as the menus show it; ok is false
// when nothing is configured.
func (d *Dispatcher) commandFor(task Task, it model.Item) (cmd string, ok bool) {
	if task.Agent() != "" {
		cfg, err := d.leanFor(task, it)
		return task.Agent() + " (" + cfg.Model + ")", err == nil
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

// leanPrompt is the prompt for an issue; note says what an earlier run
// left, "" for nothing.
func leanPrompt(it model.Item, note string) string {
	p := strings.NewReplacer("{url}", it.URL, "{repo}", it.Repo, "{num}", strconv.Itoa(it.Num)).Replace(leanIssuePrompt)
	if note = strings.TrimSpace(note); note != "" {
		p += "\n" + note + "\n"
	}
	return p
}

// leanArgs is Claude Code's argv. The prompt comes last.
func leanArgs(cfg config.AgentConfig, session, title, rules, prompt string) []string {
	args := []string{
		"-p", "--output-format", "stream-json", "--verbose",
		"--model", cfg.Model,
		"--permission-mode", cfg.PermissionMode, "--permission-prompts", "none",
		"--strict-mcp-config",
		"--session-id", session, "--name", title,
	}
	if rules != "" {
		args = append(args, "--append-system-prompt", rules)
	}
	return append(args, prompt)
}

// leanEnv is env without what would change who the run is or who pays for
// it: model API keys and endpoints, the settings of a Claude session the
// hub may have been started from, and the review bot's token. The CLI's
// own login, and where it is kept, stay.
func leanEnv(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN":
			return false
		case botTokenVar:
			return true
		}
		return strings.HasPrefix(k, "ANTHROPIC_") || strings.HasPrefix(k, "CLAUDE")
	})
}

// claudeBinary finds Claude Code on the hub.
func claudeBinary() (string, error) {
	p, err := exec.LookPath("claude")
	if err != nil {
		return "", fmt.Errorf("claude isn't installed on the hub: %w", err)
	}
	return p, nil
}

// leanReady refuses a lean run before any checkout is touched when the
// agent isn't installed or logged in.
func leanReady(ctx context.Context) error {
	bin, err := claudeBinary()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "auth", "status")
	cmd.Env = leanEnv(os.Environ())
	out, err := cmd.Output() // exits non-zero when logged out, and still answers
	var st struct {
		LoggedIn bool `json:"loggedIn"`
	}
	if jerr := json.Unmarshal(out, &st); jerr != nil {
		return fmt.Errorf("claude auth status: %w", errors.Join(err, jerr))
	}
	if !st.LoggedIn {
		return errors.New("claude isn't logged in on the hub: run `claude auth login` there")
	}
	return nil
}

// newSessionID is a random (version 4) UUID.
func newSessionID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand)
	b[6], b[8] = b[6]&0x0f|0x40, b[8]&0x3f|0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

// leanExit is where a lean run's exit status is written.
func leanExit(log string) string { return log + ".exit" }

// dispatchLean starts the agent task names in the checkout, detached, and
// records the run.
func (d *Dispatcher) dispatchLean(task Task, it model.Item, m Machine, co ghws.Checkout, title, stash string, auto bool) (Record, error) {
	cfg, err := d.leanFor(task, it)
	if err != nil {
		return Record{}, err
	}
	bin, err := claudeBinary()
	if err != nil {
		return Record{}, err
	}
	rules := ""
	if wantsOrgRules(it) {
		rules = string(orgRulesMD)
	}
	base, session := task.Base(), newSessionID()
	prompt := leanPrompt(it, d.resumeNote(m, co.Dir, it.Ref()))
	logPath := filepath.Join(d.o().StateDir, "logs", fmt.Sprintf("%d-%s-%s.jsonl", time.Now().UnixNano(), sanitize(string(task)), sanitize(it.Ref())))
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return Record{}, fmt.Errorf("create log: %w", err)
	}
	defer f.Close() //nolint:errcheck // the child holds its own descriptor
	argv := append([]string{"-c", leanScript, "sh", leanExit(logPath), bin}, leanArgs(cfg, session, title, rules, prompt)...)
	cmd := exec.Command("sh", argv...) //nolint:gosec // G204: a fixed script; the arguments are never parsed by the shell
	cmd.Dir = co.Dir
	cmd.Env = leanEnv(os.Environ())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stdout, cmd.Stderr = f, f
	if err := cmd.Start(); err != nil {
		return Record{}, fmt.Errorf("start claude: %w", err)
	}
	rec := Record{
		Task:        base,
		Agent:       task.Agent(),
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
		_ = cmd.Wait() // the status is in leanExit
		d.finishRecord(rec, nil, false)
	}()
	return rec, nil
}

// reapLeanLocked stops lean runs past leanMaxRun, and finishes the ones
// whose process ended with nobody waiting for it: the hub that started
// them has restarted since. d.mu is held.
func (d *Dispatcher) reapLeanLocked(now time.Time) {
	for _, r := range d.records {
		if r.Agent == "" || finished(r) {
			continue
		}
		if now.Sub(r.StartedAt) > leanMaxRun && r.PID > 0 {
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

// leanEvent is the slice of a stream-json line gh-hud reads.
type leanEvent struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	// Of the closing "result" event.
	IsError bool   `json:"is_error"`
	Result  string `json:"result"`
	Message struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// leanBlock is one content block of a message.
type leanBlock struct {
	Type      string         `json:"type"`
	Text      string         `json:"text"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	Input     map[string]any `json:"input"`
	ToolUseID string         `json:"tool_use_id"`
	IsError   bool           `json:"is_error"`
}

// leanEvents reads a run's log, skipping lines that aren't events (what
// the CLI wrote to stderr, a line cut off by a kill).
func leanEvents(log []byte) []leanEvent {
	var out []leanEvent
	r := bufio.NewReader(bytes.NewReader(log))
	for {
		line, err := r.ReadBytes('\n')
		var e leanEvent
		if json.Unmarshal(line, &e) == nil && e.Type != "" {
			out = append(out, e)
		}
		if err != nil {
			return out
		}
	}
}

// leanResult is the run-result line.
type leanResult struct {
	Status string `json:"status"`
	PR     int    `json:"pr"`
	Why    string `json:"why"`
}

// parseLeanResult reads the run-result line that ends text.
func parseLeanResult(text string) (leanResult, error) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	last := strings.Trim(strings.TrimSpace(lines[len(lines)-1]), "`")
	body, ok := strings.CutPrefix(last, leanResultLine)
	if !ok {
		return leanResult{}, errors.New("the agent ended without a " + leanResultLine + " line")
	}
	var r leanResult
	if err := json.Unmarshal([]byte(strings.TrimSpace(body)), &r); err != nil {
		return leanResult{}, fmt.Errorf("the agent's %s line doesn't parse: %w", leanResultLine, err)
	}
	return r, nil
}

// leanFailed is a failed outcome.
func leanFailed(summary, reason string) outcome {
	one := 1
	return outcome{code: &one, summary: summary, reason: truncateRunes(reason, 300)}
}

// judgeLean reads what a run's log and exit status (nil when none was
// written) say. A run that claims a pull request returns its number, for
// the caller to check.
func judgeLean(log []byte, exit *int) (o outcome, pr int) {
	var res *leanEvent
	for _, e := range leanEvents(log) {
		if e.Type == "result" {
			res = &e
		}
	}
	if res == nil {
		why := "the agent was stopped before it finished"
		if exit != nil {
			why = fmt.Sprintf("claude exited %d without a result", *exit)
		}
		return leanFailed("", why), 0
	}
	summary := truncateRunes(strings.TrimSpace(res.Result), summaryMax)
	if res.IsError || (exit != nil && *exit != 0) {
		why := summary
		if why == "" {
			why = "claude reported an error"
		}
		return leanFailed(summary, why), 0
	}
	r, err := parseLeanResult(res.Result)
	switch {
	case err != nil:
		return leanFailed(summary, err.Error()), 0
	case r.Status == "failed":
		return leanFailed(summary, "the agent couldn't finish: "+r.Why), 0
	case r.Status != "done" || r.PR <= 0:
		return leanFailed(summary, "the agent's "+leanResultLine+" line names no pull request"), 0
	}
	zero := 0
	return outcome{code: &zero, summary: summary}, r.PR
}

// leanPull is the slice of a pull request a run's claim is checked by.
type leanPull struct {
	State     string     `json:"state"`
	MergedAt  *time.Time `json:"merged_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
}

// readLeanPull reads a pull request and who is asking.
func readLeanPull(ctx context.Context, repo string, pr int) (leanPull, string, error) {
	c := gh.New()
	me, err := c.User(ctx)
	if err != nil {
		return leanPull{}, "", err
	}
	var p leanPull
	err = c.REST(ctx, fmt.Sprintf("repos/%s/pulls/%d", repo, pr), &p)
	return p, me, err
}

// readLean is a finished lean run's outcome.
func (d *Dispatcher) readLean(ctx context.Context, r Record) outcome {
	log, err := os.ReadFile(r.Log)
	if err != nil {
		return outcome{reason: "read the run's log: " + err.Error()}
	}
	var exit *int
	if b, err := os.ReadFile(leanExit(r.Log)); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(b))); err == nil {
			exit = &n
		}
	}
	o, pr := judgeLean(log, exit)
	stopped := exit == nil || *exit == 128+int(syscall.SIGTERM)
	if stopped && time.Since(r.StartedAt) > leanMaxRun {
		return leanFailed(o.summary, "stopped after "+leanMaxRun.String())
	}
	if pr == 0 {
		return o
	}
	read := d.leanPull
	if read == nil {
		read = readLeanPull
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

// leanTranscript renders a run's log in the shape of `opencode export`,
// which is what every viewer reads.
func leanTranscript(log []byte) (string, error) {
	type m = map[string]any
	msgs := []m{}
	tools := map[string]m{} // tool call id → its state
	for _, e := range leanEvents(log) {
		if e.Type != "assistant" && e.Type != "user" {
			continue
		}
		var blocks []leanBlock
		if json.Unmarshal(e.Message.Content, &blocks) != nil {
			continue
		}
		parts := []m{}
		for _, b := range blocks {
			switch b.Type {
			case "text":
				parts = append(parts, m{"type": "text", "text": b.Text})
			case "tool_use":
				st := m{"status": "completed", "input": b.Input}
				tools[b.ID] = st
				parts = append(parts, m{"type": "tool", "tool": b.Name, "state": st})
			case "tool_result":
				if st := tools[b.ToolUseID]; st != nil && b.IsError {
					st["status"] = "error"
				}
			}
		}
		if len(parts) == 0 {
			continue
		}
		info := m{"role": e.Message.Role}
		if !e.Timestamp.IsZero() {
			info["time"] = m{"created": e.Timestamp.UnixMilli()}
		}
		msgs = append(msgs, m{"info": info, "parts": parts})
	}
	out, err := json.Marshal(m{"messages": msgs})
	return string(out), err
}

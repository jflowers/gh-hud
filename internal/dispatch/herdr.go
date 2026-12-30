package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// herdr runner: dispatches agents into herdr-managed terminal workspaces so
// they stay visible and attachable. Workspaces mirror ghws workspaces (stable,
// reused, never closed by gh-hud); each dispatch opens one tab in the target
// workspace whose root pane hosts the agent process. Remote machines run
// their own herdr server; every CLI call targets it with --machine <label>.

// herdrBinary is the herdr CLI to call, resolved on every call so a test
// can put a fake on PATH.
func herdrBinary() string {
	if p, err := exec.LookPath("herdr"); err == nil {
		return p
	}
	for _, p := range []string{"/opt/homebrew/bin/herdr", "/usr/local/bin/herdr"} {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return "herdr"
}

type herdrError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *herdrError) Error() string {
	if e.Code == "" {
		return e.Message
	}
	return e.Code + ": " + e.Message
}

type herdrEnvelope struct {
	Result json.RawMessage `json:"result"`
	Error  *herdrError     `json:"error"`
}

type herdrWorkspaceSummary struct {
	WorkspaceID string `json:"workspace_id"`
	Label       string `json:"label"`
}

type herdrWorkspaceList struct {
	Workspaces []herdrWorkspaceSummary `json:"workspaces"`
}

type herdrWorkspaceCreated struct {
	Workspace struct {
		WorkspaceID string `json:"workspace_id"`
	} `json:"workspace"`
}

type herdrTabCreated struct {
	RootPane struct {
		PaneID string `json:"pane_id"`
	} `json:"root_pane"`
}

type herdrAgent struct {
	Name          string `json:"name"`
	Status        string `json:"agent_status"`
	PaneID        string `json:"pane_id"`
	WorkspaceID   string `json:"workspace_id"`
	Cwd           string `json:"cwd"`
	TerminalTitle string `json:"terminal_title"`
}

type herdrAgentList struct {
	Agents []herdrAgent `json:"agents"`
}

// herdrOutput parses a herdr CLI JSON envelope, returning the raw result or
// the error payload when the CLI answered with an error envelope.
func herdrOutput(out string) (json.RawMessage, error) {
	var env herdrEnvelope
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &env); err != nil {
		return nil, fmt.Errorf("herdr: unparseable response: %w", err)
	}
	if env.Error != nil {
		return nil, env.Error
	}
	return env.Result, nil
}

// herdrErrorIn extracts a JSON error envelope from an arbitrary output
// string, best effort; nil when none is present.
func herdrErrorIn(s string) *herdrError {
	var env struct {
		Error *herdrError `json:"error"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(s)), &env) == nil {
		return env.Error
	}
	return nil
}

// herdrArgv prepends the machine selector for remote machines; local
// calls run unchanged. This is the single place --machine is injected.
func herdrArgv(m Machine, args []string) []string {
	if m.Local {
		return args
	}
	out := make([]string, 0, len(args)+2)
	out = append(out, "--machine", m.Name)
	out = append(out, args...)
	return out
}

// errHerdrSilent is in herdrRun's error when herdr exited 0 and printed no
// reply. Most commands answer, so it is a failure except to a caller of one
// that doesn't (herdrPaneRun).
var errHerdrSilent = errors.New("no reply")

// herdrRun invokes the herdr CLI against m's server and returns the parsed
// result payload. herdr prints JSON error envelopes sometimes on stdout
// (exit 0) and sometimes on stderr (non-zero exit); both are accepted.
func herdrRun(ctx context.Context, m Machine, args ...string) (json.RawMessage, error) {
	argv := herdrArgv(m, args)
	cmd := exec.CommandContext(ctx, herdrBinary(), argv...)
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	runErr := cmd.Run()

	if raw, err := herdrOutput(out.String()); err == nil {
		return raw, nil
	}
	if raw, err := herdrOutput(errb.String()); err == nil {
		return raw, nil
	}
	if e := herdrErrorIn(out.String()); e != nil {
		return nil, e
	}
	if e := herdrErrorIn(errb.String()); e != nil {
		return nil, e
	}
	detail := strings.TrimSpace(errb.String())
	if runErr == nil && strings.TrimSpace(out.String()) == "" {
		if detail == "" {
			return nil, fmt.Errorf("herdr %s: %w", strings.Join(argv, " "), errHerdrSilent)
		}
		return nil, fmt.Errorf("herdr %s: %w: %s", strings.Join(argv, " "), errHerdrSilent, detail)
	}
	if detail == "" && runErr != nil {
		detail = runErr.Error()
	}
	if detail == "" {
		detail = "unparseable response"
	}
	return nil, fmt.Errorf("herdr %s: %s", strings.Join(argv, " "), detail)
}

// herdrPaneRun types line into a pane's shell. `pane run` prints nothing
// when it worked, and an error envelope (non-zero exit) when it didn't.
func herdrPaneRun(ctx context.Context, m Machine, paneID, line string) error {
	_, err := herdrRun(ctx, m, "pane", "run", paneID, line)
	if errors.Is(err, errHerdrSilent) {
		return nil
	}
	return err
}

func herdrServerUp(ctx context.Context, m Machine) bool {
	_, err := herdrRun(ctx, m, "workspace", "list")
	return err == nil
}

// herdrStatusServer probes m's herdr server via `status server` (plain
// text; exit 0 with "running" only when the server answers).
func herdrStatusServer(ctx context.Context, m Machine) error {
	out, err := herdrRunText(ctx, m, "status", "server")
	if err != nil {
		return err
	}
	if !strings.Contains(out, "running") {
		return fmt.Errorf("herdr server not running on %s", m.Name)
	}
	return nil
}

// ensureHerdrServer starts the local herdr server if it is not already
// running. Remote servers are managed on their machines: gh-hud only
// probes them and reports unreachable machines, never starts one.
func ensureHerdrServer(ctx context.Context, m Machine) error {
	if !m.Local {
		if err := herdrStatusServer(ctx, m); err != nil {
			return fmt.Errorf("%w: %w", errMachineUnreachable, err)
		}
		return nil
	}
	if herdrServerUp(ctx, m) {
		return nil
	}
	cmd := exec.Command(herdrBinary(), "server")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if devnull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil {
		cmd.Stdin = devnull
		cmd.Stdout = devnull
		cmd.Stderr = devnull
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if herdrServerUp(ctx, m) {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return fmt.Errorf("herdr server did not come up")
}

// herdrWorkspaceFor returns the workspace id for a stable ghws-mirrored
// workspace, creating it on first use. Workspaces are never closed.
func herdrWorkspaceFor(ctx context.Context, m Machine, name, dir string) (string, error) {
	raw, err := herdrRun(ctx, m, "workspace", "list")
	if err != nil {
		return "", err
	}
	var list herdrWorkspaceList
	if err := json.Unmarshal(raw, &list); err != nil {
		return "", err
	}
	for _, ws := range list.Workspaces {
		if ws.Label == name {
			return ws.WorkspaceID, nil
		}
	}
	raw, err = herdrRun(ctx, m, "workspace", "create", "--cwd", dir, "--label", name, "--no-focus")
	if err != nil {
		return "", err
	}
	var created herdrWorkspaceCreated
	if err := json.Unmarshal(raw, &created); err != nil {
		return "", err
	}
	if created.Workspace.WorkspaceID == "" {
		return "", fmt.Errorf("workspace create returned no workspace_id")
	}
	return created.Workspace.WorkspaceID, nil
}

// herdrNewTab opens one tab per dispatch; its root pane hosts the agent.
func herdrNewTab(ctx context.Context, m Machine, wsID, dir, label string) (string, error) {
	raw, err := herdrRun(ctx, m, "tab", "create", "--workspace", wsID, "--cwd", dir, "--label", label, "--no-focus")
	if err != nil {
		return "", err
	}
	var tab herdrTabCreated
	if err := json.Unmarshal(raw, &tab); err != nil {
		return "", err
	}
	if tab.RootPane.PaneID == "" {
		return "", fmt.Errorf("tab create returned no pane_id")
	}
	return tab.RootPane.PaneID, nil
}

// herdrAgentStart launches a named agent in a pane. tail is the opencode
// argv after "--" (see agentArgs), passed verbatim to the pane's shell:
// a headless `run` invocation, or TUI flags.
func herdrAgentStart(ctx context.Context, m Machine, name, paneID string, tail []string) error {
	argv := append([]string{
		"agent", "start", name, "--kind", "opencode", "--pane", paneID, "--timeout", "8000", "--",
	}, tail...)
	_, err := herdrRun(ctx, m, argv...)
	return err
}

// herdrRunText invokes the herdr CLI expecting plain-text output (e.g.
// `status server`, `pane read`), which does not use the JSON envelope
// protocol.
func herdrRunText(ctx context.Context, m Machine, args ...string) (string, error) {
	argv := herdrArgv(m, args)
	cmd := exec.CommandContext(ctx, herdrBinary(), argv...) //nolint:gosec // G702: argv reaches exec as separate strings with no shell between, so a config-derived element cannot break out of its argument
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("herdr %s: %s", strings.Join(argv, " "), strings.TrimSpace(errb.String()))
	}
	return out.String(), nil
}

// dispatchPermission is exported as OPENCODE_PERMISSION in every dispatch
// pane. opencode merges it over the config files, so dispatched agents and
// the subagents they start (e.g. review-council reviewers, which do not
// inherit the autonomy agent's rules) get an error for paths outside the
// checkout instead of a prompt no one answers (a headless run rejects the
// prompt and ends). Sessions started by hand keep the config's "ask".
const dispatchPermission = `{"external_directory":{"*":"deny","/tmp/**":"allow","/private/tmp/**":"allow","/var/tmp/**":"allow","/private/var/tmp/**":"allow","/var/folders/**":"allow","/private/var/folders/**":"allow"}}`

// herdrPaneReady waits until a fresh tab's shell executes commands end to
// end, and types the pre-built setup line (paneSetupForMajor) there. herdr
// rejects `agent start` against a pane it considers not yet shell-ready,
// so dispatch probes the shell before starting the agent. The literal
// $RANDOM is typed into the pane and only the shell-evaluated output can
// match the wait regex. A bot line answers errBotToken when it can't
// switch account; a v2 line answers errV2Confinement when its
// confinement-carrying half cannot verify (paneSetupResult).
func herdrPaneReady(ctx context.Context, m Machine, paneID, line string) error {
	_ = herdrPaneRun(ctx, m, paneID, line) // wait-output below tells
	raw, err := herdrRun(ctx, m, "pane", "wait-output", paneID, "--regex", "ghhud-[0-9]+-(ready|notoken|noconfine)", "--timeout", "15000")
	if err != nil {
		return err
	}
	return paneSetupResult(raw)
}

// paneSetupResult reads the wait-output result of the setup line.
func paneSetupResult(raw json.RawMessage) error {
	var res struct {
		MatchedLine string `json:"matched_line"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return err
	}
	line := strings.TrimSpace(res.MatchedLine)
	if strings.HasSuffix(line, "-notoken") {
		return errBotToken
	}
	if strings.HasSuffix(line, "-noconfine") {
		return errV2Confinement
	}
	return nil
}

// headlessQuestions turns on the auto-question plugin's headless mode in a
// dispatch pane (jflowers/opencode-auto-question#32): questions are answered
// inside the tool call and no form is ever shown. When a person must
// decide, the agent follows gh-hud's escalation playbook (deployed by
// dotfiles to every machine): comment with the decision, push WIP to a
// draft, stop. The run then ends as needing you (see autoQuestionMeta).
// Plugin versions without headless mode ignore both variables.
const headlessQuestions = `export AUTO_QUESTION_HEADLESS=1 AUTO_QUESTION_ESCALATION="$HOME/.config/opencode/auto-question/escalation-gh-hud.md"`

// supervisorRepairOnly keeps opencode-agent-supervisor to its tool-arg
// repair pass in a dispatch pane. In full mode its audit critiques abort
// and steer the delegated child sessions an unattended pipeline spawns,
// which surfaces as MessageAbortedError or model_mismatch in the parent
// (unbound-force/unbound-force#1199, fixed in jflowers/opencode-supervisor#86).
// The environment variable outranks the supervisor's project and global
// config files, so sessions started by hand keep full mode. Drop this once
// the fleet pins a supervisor release with that fix.
const supervisorRepairOnly = `export OPENCODE_SUPERVISOR_MODE=repair-only`

// paneSetup is the shell line typed into a fresh v1 dispatch pane. Every
// pane loads agent-env first, so its current keys win over the herdr
// server's (#119); a plain pane then drops the bot token. A bot pane
// prints -notoken instead of the ready probe when it can't switch account,
// so the agent never starts as the operator. The line names the variable
// and never holds its value, so the pane transcript stays clean. The
// dispatch's setup (instructions, trial variables; agentsetup.go) is
// exported after agent-env, so nothing there drops it. v2 dispatches get
// v2PaneSetup instead — this line is v1's, byte-for-byte (FR-009).
func paneSetup(bot bool, setup agentSetup) string {
	line := "export OPENCODE_PERMISSION=" + shellQuote(dispatchPermission) + " && " + headlessQuestions + "; " + supervisorRepairOnly + "; " + agentEnvLoad
	if x := setup.paneExports(); x != "" {
		line += "; " + x
	}
	return line + "; " + paneTail(bot)
}

// paneTail is the end of every pane setup line: a plain pane drops the
// bot token after agent-env has loaded (agent-env carries it too; a plain
// pane runs as you), a bot pane switches account or prints -notoken so
// the agent never starts as the operator. Both tails always succeed —
// every branch ends in an echo — so a v2 line's verdict reflects only
// the confinement-carrying parts before them.
func paneTail(bot bool) string {
	if !bot {
		return "unset " + botTokenVar + " && echo ghhud-$RANDOM-ready"
	}
	return `if [ -n "$` + botTokenVar + `" ] && [ -x "` + botGuardDir + `/gh" ]; then ` + botExport + ` && echo ghhud-$RANDOM-ready; else echo ghhud-$RANDOM-notoken; fi`
}

// paneSetupForMajor branches the pane setup line on the opencode major the
// dispatch will run (design D2/D4). v1 keeps paneSetup byte-for-byte
// (FR-009); v2 gets the config-file confinement line. Building the line
// before the tab opens means a v2 setup that cannot be built — an
// unscannable checkout, a payload without its deny rule — refuses the
// dispatch with no tab or pane to clean up (FR-007). Unknown majors fail
// closed; supportedMajor rejects them earlier, and this seam fail-closes
// on its own.
func paneSetupForMajor(major int, bot bool, setup agentSetup, checkoutDir string) (string, error) {
	switch major {
	case 1:
		return paneSetup(bot, setup), nil
	case 2:
		return v2PaneSetup(bot, setup, checkoutDir)
	default:
		return "", fmt.Errorf("opencode major %d: no pane setup defined", major)
	}
}

// herdrPaneText reads the tail of a pane's transcript (plain text).
func herdrPaneText(ctx context.Context, m Machine, paneID string, lines int) (string, error) {
	return herdrRunText(ctx, m, "pane", "read", paneID, "--lines", strconv.Itoa(lines))
}

// herdrAgentLaunched reports whether an agent is actually running (or at
// least its command, recognized by marker, was typed) in the given pane.
// Used to recover from herdr agent-start registration timeouts: herdr's
// name registration races its process detection and can time out even
// though the dispatched command runs fine.
func herdrAgentLaunched(ctx context.Context, m Machine, paneID, marker string) bool {
	if agents, _, err := herdrAgents(ctx, m); err == nil {
		for _, a := range agents {
			if a.PaneID == paneID {
				return true
			}
		}
	}
	text, err := herdrPaneText(ctx, m, paneID, 100)
	if err != nil {
		return false
	}
	return strings.Contains(text, marker)
}

// herdrAgents lists live agents on m's server plus a workspace-id → label
// map (labels are best effort; an empty map is fine).
func herdrAgents(ctx context.Context, m Machine) ([]herdrAgent, map[string]string, error) {
	raw, err := herdrRun(ctx, m, "agent", "list")
	if err != nil {
		return nil, nil, err
	}
	var list herdrAgentList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, nil, err
	}
	labels := map[string]string{}
	if raw, err := herdrRun(ctx, m, "workspace", "list"); err == nil {
		var wl herdrWorkspaceList
		if json.Unmarshal(raw, &wl) == nil {
			for _, ws := range wl.Workspaces {
				labels[ws.WorkspaceID] = ws.Label
			}
		}
	}
	return list.Agents, labels, nil
}

func herdrAgentName(task Task, num int) string {
	return fmt.Sprintf("gh-%s-%d", task, num)
}

func shortRepo(repo string) string {
	if i := strings.LastIndex(repo, "/"); i >= 0 {
		return repo[i+1:]
	}
	return repo
}

// normPath canonicalizes a path for comparison (macOS /var vs /private/var).
// Remote paths simply survive unchanged: EvalSymlinks fails locally and
// the cleaned path is returned.
func normPath(p string) string {
	p = filepath.Clean(p)
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func samePath(a, b string) bool {
	return normPath(a) == normPath(b)
}

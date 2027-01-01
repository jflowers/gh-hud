package dispatch

// A Claude Code supervisor run (add-claude-code-as-a-supervisor-backend)
// is askAgent's loop pointed at the claude CLI instead of opencode: the
// same briefs, the same checks, the same one retry for a refused
// answer — with the two differences the harness itself sets. The CLI
// validates its reply against the shared answer schema
// (supervisor.schema.json, passed through --json-schema), so a
// malformed answer fails closed with no retry: the CLI already had the
// schema, and a second try at the same broken shape buys nothing
// (FR-002, design D11). And a retry resumes the session the first run
// reported (FR-004), so its prompt is the refusal alone — a run that
// reported no session, or one that fails validation, starts over with
// the whole brief.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/lean"
)

// prepareClaudeSupervisor lays out the Claude supervisor's config dir,
// makes the work and runs dirs, and resolves the run seam. The gate runs once per ask, not once per
// attempt: SupervisorBinary pins the version and verifies what the
// distribution ships (FR-002), and both attempts — the run and its one
// retry — exec the same gated binary, so a binary swapped on disk
// mid-ask is a question for the next ask, not a hole in this one. A
// gate failure rides every run call as its error, so it reaches
// classifyClaudeFail like any other failure and nothing is ever exec'd
// ungated. Behind the seam a fake stands in for the whole run, gate
// included, so fake-seam tests never trigger it. Every fail-closed
// exit is a claudeFail (FR-005).
func (d *Dispatcher) prepareClaudeSupervisor(ctx context.Context, kind string) (cfgDir, work, logs string, run func(ctx context.Context, spec claudeSupervisorSpec) ([]byte, error), err error) {
	cfgDir, err = lean.SupervisorConfigDir(d.o().StateDir)
	if err != nil {
		return "", "", "", nil, &claudeFail{code: failIsolation, kind: kind, detail: err.Error()}
	}
	base := filepath.Join(d.o().StateDir, supervisorDir)
	work = filepath.Join(base, "work")
	logs = filepath.Join(base, "runs")
	for _, dir := range []string{work, logs} {
		if merr := os.MkdirAll(dir, 0o700); merr != nil {
			return "", "", "", nil, &claudeFail{code: failIsolation, kind: kind, detail: merr.Error()}
		}
	}
	run = d.supervisorClaudeRun
	if run == nil {
		bin, _, gerr := lean.SupervisorBinary(ctx, d.o().Agents[config.AgentClaude].AllowUnverified)
		run = func(ctx context.Context, spec claudeSupervisorSpec) ([]byte, error) {
			if gerr != nil {
				return nil, gerr
			}
			return execClaudeSupervisor(ctx, spec, bin)
		}
	}
	return cfgDir, work, logs, run, nil
}

// joinClaudeAttemptErr carries a malformed answer's company into its
// error: the Bash claims the run made beside it, and the run's own
// error wrapped exactly as a refused check's is below.
func joinClaudeAttemptErr(aerr, claims, err error) error {
	if claims != nil {
		aerr = errors.Join(aerr, claims)
	}
	if err != nil {
		aerr = fmt.Errorf("%w (run: %w)", aerr, err)
	}
	return aerr
}

// askClaudeAgent is askAgent's Claude half: the same shape — run, check,
// one retry for a refused answer, both refusals kept (#1030) — pointed
// at the gated claude exec through the supervisorClaudeRun seam, with
// prepareClaudeSupervisor laying out the config dir and the
// gate before any attempt runs. A malformed answer — no
// result event, a failed run, a reply that isn't one JSON object, or —
// where useSchema carried the Decision schema — one that doesn't match
// it — ends the run with no retry (FR-002), and
// every fail-closed exit is a claudeFail (FR-005): the case waits for
// the owner with the reason and no opencode run starts — the one
// fallback this change exists to forbid. The run's claimed Bash tool
// calls are held to the read-only gh set (checkClaimedCommands, FR-003)
// beside the check — the same function askAgent's opencode half runs,
// so the set can't drift between harnesses. A well-formed answer check
// refuses gets the one retry in the session the run reported (FR-004): its
// prompt the refusal alone, the agent keeping what it found; a run
// that reported no session — or an id that fails validation — starts
// a fresh one, and only a prompt carrying the whole brief, refusal
// ahead, reaches the agent.
func (d *Dispatcher) askClaudeAgent(ctx context.Context, kind, model, title, brief, id string, useSchema bool, check func(out []byte) error) (agentRun, error) {
	if model == "" {
		return agentRun{}, &claudeFail{code: failGenericExec, kind: kind,
			detail: fmt.Sprintf("the %s supervisor is set to the claude harness but has no model: set [supervisor.kinds.%s] model or [supervisor] model", kind, kind)}
	}
	cfgDir, work, logs, run, err := d.prepareClaudeSupervisor(ctx, kind)
	if err != nil {
		return agentRun{}, err
	}
	logPath := filepath.Join(logs, time.Now().UTC().Format("20060102T150405")+"-"+id+".jsonl")
	defer pruneLogs(logs)
	prompt, session, resume := brief, lean.NewSessionID(), false
	var firstErr, lastErr error
	var spent *RunUsage
	for attempt := 1; attempt <= 2; attempt++ {
		spec := claudeSupervisorSpec{
			Dir:             work,
			ConfigDir:       cfgDir,
			Model:           model,
			Title:           title,
			Prompt:          prompt,
			Session:         session,
			Resume:          resume,
			Guard:           supervisorGuard(),
			AllowUnverified: d.o().Agents[config.AgentClaude].AllowUnverified,
		}
		// Only the case kind's Decision answer is a schema answer
		// (FR-002): the other kinds' answers have their own shapes and
		// their own checks, so their runs carry no --json-schema and
		// skip the schema validation — parity with the opencode half.
		if useSchema {
			spec.Schema = string(supervisorSchemaJSON)
		}
		out, err := run(ctx, spec)
		appendLog(logPath, out)
		// The stream is parsed once per concern, not once per run: what
		// the run spent (FR-010), what Bash it claims (FR-003), and the
		// answer itself (FR-002) each have their own reader with their
		// own validation and their own tests. One pass would couple
		// three fail-closed rules to one decoder — a reshape of any
		// would touch the others — and the streams are log-bounded and
		// small, so the extra passes cost nothing measurable. The
		// opencode half of askAgent makes the same call.
		// supervisor-claude-backend-FR-010: what the result event said
		// the run spent, in dispatch's record (D9: lean's internal
		// shape converts at the seam and never reaches persistence).
		v, _ := lean.Judge(out, nil)
		spent = runUsageFromLean(v.Usage)
		// supervisor-claude-backend-FR-003: the run's claimed Bash tool
		// calls are held to the read-only gh set beside the answer —
		// checkClaimedCommands, the same check the opencode half runs,
		// so the set can't drift between harnesses. A refusal joins the
		// check's below and takes the same single retry; on a malformed
		// answer it rides that error named, and the no-retry rule
		// (FR-002) stands unchanged.
		claims := checkClaimedCommands(claudeBashCommands(out))
		answer, aerr := claudeAnswer(out, useSchema)
		if aerr != nil {
			// FR-002: a malformed answer fails closed. A schema'd run
			// had the schema and still answered wrong, so a retry would
			// spend a run on the same broken shape; a schema-less one
			// didn't parse as its own answer's shape. FR-005: this
			// fail-closed exit
			// is a harness failure — the error classifies into one of
			// FR-006's canonical codes and the case waits on it; opencode
			// never takes over. A run error rides along wrapped, exactly
			// as a refused check's does below.
			return agentRun{log: logPath, usage: spent, harness: HarnessLean},
				classifyClaudeFail(kind, logPath, joinClaudeAttemptErr(aerr, claims, err))
		}
		perr := check(claudeAnswerStream(answer))
		if claims != nil {
			perr = errors.Join(perr, claims)
		}
		if perr == nil {
			return agentRun{log: logPath, usage: spent, harness: HarnessLean}, nil
		}
		if err != nil {
			perr = fmt.Errorf("%w (run: %w)", perr, err)
		}
		if attempt == 1 {
			firstErr = perr
		} else {
			lastErr = perr
		}
		if ctx.Err() != nil {
			break
		}
		// supervisor-claude-backend-FR-004: the retry resumes the session
		// the run reported — validated by SupervisorSession, because the
		// stream is untrusted output. A reported session keeps the run's
		// context, so the retry's prompt is the refusal alone; no session
		// reported — or one that fails the shape — starts a fresh one, and
		// only a prompt carrying the whole brief would reach an agent with
		// none of the run's context behind it.
		if reported := lean.SupervisorSession(out); reported != "" {
			session, resume, prompt = reported, true, retryPrompt(brief, perr, reported)
		} else {
			session, resume, prompt = lean.NewSessionID(), false, retryPrompt(brief, perr, "")
		}
	}
	return agentRun{log: logPath, usage: spent, harness: HarnessLean}, joinRefusals(firstErr, lastErr)
}

// claudeSupervisorSpec is one Claude supervisor run: supervisorSpec's
// shape plus what the claude harness adds. Schema is the answer schema's
// JSON text, empty for the kinds whose answers have their own shapes
// (only the case kind's Decision uses it), and AllowUnverified carries
// [agents.claude] allow_unverified to the binary gate (FR-002).
type claudeSupervisorSpec struct {
	Dir             string // working directory (empty)
	ConfigDir       string // CLAUDE_CONFIG_DIR, holding any login stored there
	Model           string // --model; required, never the CLI's default
	Title           string
	Prompt          string // -p's prompt, last
	Schema          string // --json-schema's JSON text; "" omits the flag (FR-002)
	Session         string // fresh for the first run, the reported id for a retry (FR-004)
	Resume          bool   // Session exists already: --resume, not --session-id
	Guard           string // the hook command that rules on each Bash call (FR-003)
	AllowUnverified bool
}

// claudeSupervisorShell starts the claude CLI the way supervisorShell
// starts opencode: agent-env's token in, the wrapper's own GH_TOKEN
// export, then the binary. The binary is $1 and the argv follows —
// both built in Go (runClaudeSupervisor), because the gate names the
// path at run time. Unlike supervisorShell it sources agent-env
// without set -a: opencode needs every key exported to its process,
// but this run may see only what its allowlist needs — the token as a
// shell variable for SupervisorTokenExport's line, and nothing else
// leaves the shell for the CLI to inherit (FR-002): its model
// credentials are the CLI's own login (CLAUDE_CODE_OAUTH_TOKEN from the
// hub's environment, or one stored in ConfigDir), never the hub's
// agent-env. A var rather than a const because SupervisorTokenExport
// builds its lines; the value never changes at run time.
var claudeSupervisorShell = `if [ -r "$HOME/.config/agent-env" ]; then . "$HOME/.config/agent-env"; fi
bin=$1
shift
` + lean.SupervisorTokenExport(botTokenVar) + `
exec "$bin" "$@"
`

// runClaudeSupervisor gates the binary and runs one attempt: the shape a
// direct caller needs. askClaudeAgent doesn't come through here — it
// resolves the gate once per ask, so both attempts exec the same verified
// binary, and calls execClaudeSupervisor itself — but the seam's contract
// holds either way: the gate runs before the exec, because exec is the
// point of no return (SupervisorBinary refuses anything it can't trust,
// FR-002).
func runClaudeSupervisor(ctx context.Context, spec claudeSupervisorSpec) ([]byte, error) {
	bin, _, err := lean.SupervisorBinary(ctx, spec.AllowUnverified)
	if err != nil {
		return nil, err
	}
	return execClaudeSupervisor(ctx, spec, bin)
}

// supervisorRules is hud-supervisor.md without its frontmatter, which is
// opencode's: what the supervisor is for, how to work, which commands it
// may run and how to answer.
func supervisorRules() string {
	s := string(supervisorAgentMD)
	if rest, ok := strings.CutPrefix(s, "---\n"); ok {
		if _, body, ok := strings.Cut(rest, "\n---\n"); ok {
			s = body
		}
	}
	return strings.TrimSpace(s)
}

// supervisorGuard is the hook command that rules on a Claude run's Bash
// calls: this binary's own `supervisor check-command`, so the rule that
// stops a command is the one that checks the log. "" when the binary
// can't name itself; then nothing allows a command.
func supervisorGuard() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return shellQuote(exe) + " supervisor check-command"
}

// execClaudeSupervisor runs the claude CLI headless through
// claudeSupervisorShell, the gated binary already resolved. The argv is
// lean's supervisor seam (SupervisorArgs), with hud-supervisor.md's
// instructions in the system prompt: the same ones an opencode run gets. The env is lean's
// supervisor scrubbing (SupervisorEnv): the CLI's config isolated in
// ConfigDir, no hub credential riding along implicitly, the token handed
// over only by the wrapper's own export line.
func execClaudeSupervisor(ctx context.Context, spec claudeSupervisorSpec, bin string) ([]byte, error) {
	argv, err := lean.SupervisorArgs(lean.SupervisorRun{
		Model: spec.Model, Session: spec.Session, Resume: spec.Resume, Title: spec.Title,
		Rules: supervisorRules(), Schema: spec.Schema, Guard: spec.Guard, Prompt: spec.Prompt,
	})
	if err != nil {
		return nil, err
	}
	args := append([]string{"-c", claudeSupervisorShell, "sh", bin}, argv...)
	cmd := exec.CommandContext(ctx, "sh", args...) //nolint:gosec // fixed script; the binary passed the gate and the argv is built here
	cmd.Dir = spec.Dir
	cmd.Env = lean.SupervisorEnv(os.Environ(), spec.ConfigDir, botTokenVar)
	cmd.WaitDelay = 5 * time.Second
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err = cmd.Run()
	if ctx.Err() != nil {
		err = fmt.Errorf("timed out: %w", ctx.Err())
	}
	return out.Bytes(), err
}

// claudeAnswer pulls the answer out of a `claude -p --output-format
// stream-json` run: the last result event's text, which the CLI
// validated against the schema before it printed. The last one wins —
// a stream that somehow carries two result events answers with its
// latest word, the same rule agentJSON holds fenced blocks to. What
// comes back must hold one JSON object (soleJSONObject); when useSchema says the answer is
// a Decision, it is also validated against the same schema here
// (validateAnswerSchema): a CLI that skips or botches its own
// --json-schema validation must not land an answer opencode's parser
// would refuse (FR-002, D11). A schema-less run stops at the object —
// its own check is the validator, exactly like the opencode half. The
// error paths never quote the reply
// raw — it is untrusted output; sanitizeReason makes what must be
// named safe to put in a case's wait reason, and the stream itself
// went to the run log whole, which is the owner's record.
func claudeAnswer(out []byte, useSchema bool) ([]byte, error) {
	var (
		result    string
		failed    bool
		sawResult bool
	)
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			Type    string `json:"type"`
			IsError bool   `json:"is_error"`
			Result  string `json:"result"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		if ev.Type == "result" {
			result, failed, sawResult = ev.Result, ev.IsError, true
		}
	}
	if !sawResult || (!failed && strings.TrimSpace(result) == "") {
		return nil, errors.New("the run gave no answer")
	}
	if failed {
		return nil, fmt.Errorf("the run failed: %s", clip(sanitizeReason(result), 160))
	}
	answer, err := soleJSONObject(result)
	if err != nil {
		return nil, err
	}
	if useSchema {
		if err := validateAnswerSchema([]byte(answer)); err != nil {
			return nil, err
		}
	}
	return []byte(answer), nil
}

// soleJSONObject is the one JSON object a reply holds: the whole reply, or
// its one fenced block that is an object, with or without prose around it
// (#1166: Opus explains its answer first). Two such blocks are refused,
// because nothing says which is the answer. The fences are whole lines, so
// backticks inside a JSON string never open or close a block.
func soleJSONObject(reply string) (string, error) {
	trimmed := strings.TrimSpace(reply)
	if isSingleJSONObject(trimmed) {
		return trimmed, nil
	}
	var found []string
	lines := strings.Split(trimmed, "\n")
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(strings.TrimSpace(lines[i]), "```") {
			continue
		}
		end := i + 1
		for end < len(lines) && strings.TrimSpace(lines[end]) != "```" {
			end++
		}
		if end == len(lines) {
			break
		}
		if block := strings.TrimSpace(strings.Join(lines[i+1:end], "\n")); isSingleJSONObject(block) {
			found = append(found, block)
		}
		i = end
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", fmt.Errorf("the answer isn't a JSON object: %s", clip(sanitizeReason(trimmed), 80))
	default:
		return "", fmt.Errorf("the answer isn't a JSON object: it holds %d, and only one can be the answer", len(found))
	}
}

// unfenceJSON strips one markdown fence from around a reply: ```json
// (or a bare ```) on the first line, ``` on the last. ok is false when
// s isn't fenced — the caller keeps s as it was.
func unfenceJSON(s string) (string, bool) {
	lines := strings.Split(s, "\n")
	if len(lines) < 3 {
		return "", false
	}
	if !strings.HasPrefix(strings.TrimSpace(lines[0]), "```") || strings.TrimSpace(lines[len(lines)-1]) != "```" {
		return "", false
	}
	return strings.TrimSpace(strings.Join(lines[1:len(lines)-1], "\n")), true
}

// claudeAnswerStream wraps a validated Claude answer in the one
// opencode-stream event the check functions already parse: a text part
// holding the answer in a fenced json block, the same shape agentJSON
// extracts. The harnesses' framing differs (D11); the answer type
// doesn't, so the checks stay single-format — askSupervisor's
// parseProposal reads this wrap exactly as it reads opencode's own
// text events. One event, one line: agentJSON reads line-delimited
// events, and Marshal escapes the newlines inside the text.
func claudeAnswerStream(answer []byte) []byte {
	ev := struct {
		Type string `json:"type"`
		Part struct {
			Text string `json:"text"`
		} `json:"part"`
	}{Type: "text", Part: struct {
		Text string `json:"text"`
	}{Text: "```json\n" + string(answer) + "\n```"}}
	b, _ := json.Marshal(ev) // can't fail: the event is a struct of strings
	return b
}

// maxReasonRunes bounds a sanitized reason: wait reasons land in state
// files and the TUI, and a malformed run's reply can be any length;
// 500 runes is the note's whole budget (refusalNoteBound sizes the
// pieces of a joined refusal, this sizes the raw excerpt a failure
// reason quotes).
const maxReasonRunes = 500

// reasonControl matches the characters a reason can't carry: C0
// controls, DEL, and CR/LF/TAB — an agent's reply can embed terminal
// escapes or newlines, and a reason is one line of prose (FR-002).
var reasonControl = regexp.MustCompile(`[\x00-\x1f\x7f]`)

// reasonToken matches the credential shapes a run's reply could carry:
// GitHub token prefixes (ghp_ and kin), provider sk- keys, JWTs, bare
// 40-hex (a classic GitHub token with its prefix stripped — which is
// also a git SHA, and redacting one is the cheaper error: the run log
// keeps the original), and name=value spellings of the keys agent-env
// and the hub's own environment hold. Over-broad is the safe side
// here: a reason that says [redacted] where nothing secret stood costs
// a little clarity; the reverse is the leak FR-002 exists to prevent.
var reasonToken = regexp.MustCompile(`(?i)(?:gh[pousr]_[A-Za-z0-9]{16,}|sk-[A-Za-z0-9_-]{16,}|eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{4,}|[0-9a-f]{40}|(?:api[_-]?key|token|password|secret)[a-z0-9_]*\s*[:=]\s*[^\s"']{8,})`)

// sanitizeReason makes untrusted run output safe to carry in a case's
// wait reason (FR-002): credential shapes redacted to [redacted],
// control characters out, whitespace folded to single spaces, the
// whole thing rune-bounded at maxReasonRunes. It runs before any
// truncation, so a clip can't split a credential out of the redactor's
// reach. The run log keeps the raw stream — logs are the owner's
// record; only what surfaces as a reason is sanitized.
func sanitizeReason(s string) string {
	s = reasonToken.ReplaceAllString(s, "[redacted]")
	s = reasonControl.ReplaceAllString(s, " ")
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) > maxReasonRunes {
		s = string([]rune(s)[:maxReasonRunes-1]) + "…"
	}
	return s
}

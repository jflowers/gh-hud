package dispatch

// Run outcomes and after-run cleanup. When a dispatch ends (TUI done,
// headless agent gone from its pane, local process exited) finishRecord
// reads the outcome and the agent's final message from the opencode
// transcript, then inspects the checkout and the stealth overlays it
// links to. A run that left nothing behind is returned to the default
// branch; anything left (uncommitted files, unpushed commits) is recorded
// on the run and reported, never cleaned up silently. Preflight later
// refuses a checkout with leftovers and names the run that left them.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/lean"
)

// RunStatus is a dispatch's state as the dashboard shows it.
type RunStatus string

const (
	RunRunning  RunStatus = "running"
	RunBlocked  RunStatus = "blocked"
	RunOK       RunStatus = "ok"
	RunFailed   RunStatus = "failed"
	RunLeftWork RunStatus = "left-work" // finished, but left uncommitted or unpushed work
	RunUnknown  RunStatus = "unknown"   // finished, outcome unreadable
	// RunSuperseded: gh-hud cancelled the run as no longer needed (new
	// commits, the PR merged…; moot.go) and it left nothing behind. Not a
	// failure to act on.
	RunSuperseded RunStatus = "superseded"
)

// Run is one dispatch for the dashboard: its status plus the detail the
// run view shows.
type Run struct {
	ID         string
	Task       Task
	Ref        string
	Repo       string
	Num        int
	Machine    string // "" = local hub
	Workspace  string
	Dir        string
	Status     RunStatus
	Auto       bool
	StartedAt  time.Time
	FinishedAt *time.Time
	SessionID  string
	PaneID     string
	WSID       string
	Log        string
	Reason     string   // why it failed or why the outcome is unknown
	Summary    string   // the agent's final message
	Left       []string // leftovers found after the run
	Pushed     []string // commits that reached the remote during the run
	Branch     string   // branch the run left checked out
	Cleaned    bool     // returned to the default branch after the run
	// Fingerprint is the PR/issue state the run started from (task, ref,
	// updated-at); the auto pipeline compares it to the current state.
	Fingerprint string

	// start is the PR state the run started from (Record.Start); nil for
	// an issue. Only the hub works out stages, so clients aren't sent it.
	start *StartState
	// HumanNeeded: the agent handed a decision to a person (auto-question's
	// escalation) and stopped; the run counts as failed.
	HumanNeeded bool
	// Moot is why gh-hud cancelled the run as no longer needed (moot.go).
	// Its status is superseded, or left-work when it left work behind.
	Moot string
	// Finding is what the ci run found, while it's recorded (findings.go);
	// FindingNote says why there is none (refused, or the supervisor found
	// nothing), and FindingPending that the supervisor is reading the run.
	Finding        *Finding
	FindingNote    string
	FindingPending bool
	// IndexHealth is the checkout's Dewey index health after the run (see
	// Record.IndexHealth).
	IndexHealth string
	// Arm, Ripwire and LegendSeen are the run's ripwire trial arm, the
	// machine's ripwire version and whether its legend-seen plugin was
	// installed (Record.Arm, ripwire.go); "" when it wasn't in the trial.
	Arm        string
	Ripwire    string
	LegendSeen bool
	// Usage is what the run and its subagents spent (Record.Usage); nil
	// until it's read.
	Usage *RunUsage
	// Trial is the ripwire trial's check on the run's work (Record.Trial).
	Trial *TrialCheck
	// Opencode is the machine's opencode version when the run started
	// (Record.Opencode); "" when unknown.
	Opencode string
	// Agent is the lean agent that ran it (Record.Agent); "" is opencode.
	Agent string
	// Harness, Model, Result, PR, EndHead, Round and DispatchCorrelation
	// are the Record's (run-record-harness).
	Harness             string
	Model               string
	Result              string
	PR                  int
	EndHead             string
	Round               int
	DispatchCorrelation string
	// Epic, Pipeline, PipelineReason, Prompt, PieceVerdict and
	// PieceVerdictWhy are the Record's (pipelines.go).
	Epic            string
	Pipeline        string
	PipelineReason  string
	Prompt          string
	PieceVerdict    string
	PieceVerdictWhy string
}

// runID identifies a record across snapshots.
func runID(r Record) string {
	return r.Machine + "|" + r.PaneID + "|" + r.StartedAt.Format(time.RFC3339Nano)
}

// finished reports whether a record has ended (outcome known or not).
func finished(r Record) bool {
	return r.FinishedAt != nil || r.ExitCode != nil
}

// runStatus derives a record's status; live/blocked come from the agent
// list. A failure outranks leftovers (the detail lists both).
func runStatus(r Record, live, blocked bool) RunStatus {
	switch {
	case live && blocked:
		return RunBlocked
	case live:
		return RunRunning
	case r.Moot != "" && len(r.Left) > 0:
		return RunLeftWork
	case r.Moot != "" && (r.FinishedAt != nil || r.ExitCode != nil):
		return RunSuperseded
	case r.ExitCode != nil && *r.ExitCode != 0:
		return RunFailed
	case len(r.Left) > 0:
		return RunLeftWork
	case r.ExitCode != nil:
		return RunOK
	}
	return RunUnknown
}

// Runs lists every dispatch, newest first, with live state from the agent
// snapshot.
func (d *Dispatcher) Runs(ctx context.Context) []Run {
	recs := d.snapshot()
	d.mu.Lock()
	reviewing := maps.Clone(d.findingReviewing)
	d.mu.Unlock()
	snaps := d.agentsSnapshot(ctx)
	out := make([]Run, 0, len(recs))
	for i := len(recs) - 1; i >= 0; i-- {
		r := recs[i]
		agents := snaps[r.Machine].agents
		live := recordLive(r, agents)
		blocked := false
		if live && r.Runner == "herdr" && r.Agent == "" { // a lean run asks nothing
			for _, a := range agents {
				if a.PaneID == r.PaneID {
					blocked = a.Status == "blocked"
				}
			}
		}
		reason := r.FinishError
		if reason == "" {
			reason = r.FailReason
		}
		out = append(out, Run{
			ID: runID(r), Task: r.Task, Ref: r.Ref, Repo: r.Repo, Num: r.Num,
			Machine: r.Machine, Workspace: r.Workspace, Dir: r.Dir,
			Status: runStatus(r, live, blocked), Auto: r.Auto,
			StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
			SessionID: r.SessionID, PaneID: r.PaneID, WSID: r.WSID, Log: r.Log,
			Reason: reason, Summary: r.Summary, Left: r.Left, Pushed: r.Pushed,
			Branch: r.Branch, Cleaned: r.Cleaned, Fingerprint: r.Fingerprint, start: r.Start,
			HumanNeeded: r.HumanNeeded, Moot: r.Moot, IndexHealth: r.IndexHealth, Opencode: r.Opencode, Agent: r.Agent,
			Arm: r.Arm, Ripwire: r.Ripwire, LegendSeen: r.LegendSeen, Usage: r.Usage, Trial: r.Trial,
			Harness: r.Harness, Model: r.Model, Result: r.Result, PR: r.PR, EndHead: r.EndHead,
			Round: r.Round, DispatchCorrelation: r.DispatchCorrelation,
			Epic: r.Epic, Pipeline: r.Pipeline, PipelineReason: r.PipelineReason, Prompt: r.Prompt, PieceVerdict: r.PieceVerdict, PieceVerdictWhy: r.PieceVerdictWhy,
			Finding: r.Finding, FindingNote: r.FindingNote, FindingPending: reviewing[runID(r)],
		})
	}
	return out
}

// ---------------------------------------------------------------------------
// outcome

// outcome is what a transcript says about a run.
type outcome struct {
	code            *int        // 0 ok / 1 failed; nil when unreadable
	reason          string      // failure detail, or why the outcome is unknown
	summary         string      // last assistant text
	unreachable     bool        // unread because the machine didn't answer
	humanNeeded     bool        // auto-question handed a decision to a person
	humanReason     string      // why, when humanNeeded
	children        []string    // subagent sessions the run started (task/subagent tool)
	droppedChildren []string    // subagent ids refused at extraction, with reasons (FR-007)
	finding         *Finding    // the agent's finding line, unchecked (findings.go)
	findingErr      error       // why its finding line doesn't parse
	usage           *RunUsage   // what the run and its subagents spent (usage.go)
	posted          *postedMark // what a review run posted (reviewposted.go)
	model           string      // the model the run used; "" when unknown
	// Of a lean run (lean.go, lean_pr.go): its run-result status, the PR
	// it named, and a feedback run's thread decisions (unchecked).
	status  string
	pr      int
	threads []lean.Thread
	// round is the feedback-triage round the hub wrote for the run.
	round int
}

// errUnknownShape is an `opencode export` that parses as JSON but matches
// neither decoder: judgeSession turns it into an unknown outcome — never
// ok (FR-009).
var errUnknownShape = errors.New("unknown export shape")

// exportedSession is the `opencode export` payload the outcome and the
// usage walk need, in the v1 shape. A v2 export decodes through the same
// struct — UnmarshalJSON picks the decoder and normalizeV2 folds the v2
// fields into the v1 view (design D3) — so judgeSession, the methods
// under it, and (*RunUsage).add read one shape whatever the host runs.
type exportedSession struct {
	Messages []exportedMessage `json:"messages"`
}

// exportedInfo is a message's info in the v1 shape: how the turn ended,
// what it cost, and the error that stopped it. normalizeV2 folds v2's
// top-level copies of the same fields here so both majors judge and sum
// one shape (design D3).
type exportedInfo struct {
	Role   string          `json:"role"`
	Error  json.RawMessage `json:"error"`
	Finish string          `json:"finish"`
	// The model an assistant message came from.
	ProviderID string `json:"providerID"`
	ModelID    string `json:"modelID"`
	// What the turn cost and spent.
	Cost   float64         `json:"cost"`
	Tokens *exportedTokens `json:"tokens"`
}

// exportedMessage is one message of an export, in the v1 shape. The v2
// wire shape — type at the top level, content for parts — has its own
// types (v2WireSession and below); what lands here has already been
// folded, so these tags stay exactly v1's.
type exportedMessage struct {
	Info  exportedInfo   `json:"info"`
	Parts []exportedPart `json:"parts"`
}

// exportedModel is the model a v2 message names.
type exportedModel struct {
	ID         string `json:"id"`
	ProviderID string `json:"providerID"`
}

// exportedTokens is the token accounting a message reports: v1 nested it
// under info, v2 carries it at the top level; both decode here, and
// normalizeV2 puts v2's under info so the usage walk sums one shape.
type exportedTokens struct {
	Input     int64 `json:"input"`
	Output    int64 `json:"output"`
	Reasoning int64 `json:"reasoning"`
	Cache     struct {
		Read  int64 `json:"read"`
		Write int64 `json:"write"`
	} `json:"cache"`
}

// exportedPart is one part of a message, in the v1 shape: text carries
// its text; a tool call carries its name under tool and its state. v2's
// part shape — name, capital-D metadata keys — lives in v2WirePart and
// folds into this view (v2WireMessage.canonical).
type exportedPart struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Tool  string `json:"tool"`
	State struct {
		Status string `json:"status"`
		// A follow-up subagent call addresses an existing child here —
		// a failed first call leaves its id nowhere else. Both majors
		// key it sessionID.
		Input struct {
			SessionID string `json:"sessionID"`
			// The command a bash tool call ran; the usage walk counts
			// ripwire calls from it.
			Command string `json:"command"`
		} `json:"input"`
		Metadata struct {
			AutoQuestion *autoQuestionMeta `json:"autoQuestion"`
			// task/subagent tool: the child session. v1 wrote sessionId,
			// lowercase d; v2WirePart carries v2's capital-D copy.
			SessionID  string `json:"sessionId"`
			Background bool   `json:"background"`
		} `json:"metadata"`
		// v2 nests a tool error under state; v1 carried errors flat.
		Error json.RawMessage `json:"error"`
	} `json:"state"`
}

// v2WireSession is a v2 export as it arrives on the wire. It exists only
// to be folded into the canonical v1 view, so its types carry the v2
// tags alone — type at the top level, content for parts, capital-D
// metadata keys — and share no field with exportedMessage/exportedPart.
type v2WireSession struct {
	Messages []v2WireMessage `json:"messages"`
}

// v2WireMessage is one v2 message: type replaces info.role; finish,
// error, model, cost and tokens sit at the top level; content holds
// what v1 called parts.
type v2WireMessage struct {
	Type    string          `json:"type"`
	Finish  string          `json:"finish"`
	Error   json.RawMessage `json:"error"`
	Model   *exportedModel  `json:"model"`
	Cost    float64         `json:"cost"`
	Tokens  *exportedTokens `json:"tokens"`
	Content []v2WirePart    `json:"content"`
}

// v2WirePart is one part of a v2 message: a tool call carries its name
// under name, and state.metadata keys the child session with a
// capital-D sessionID — v1 wrote it lowercase-d. The auto-question
// plugin's metadata rides along unchanged, for the day a v2 plugin
// writes it.
type v2WirePart struct {
	Type  string `json:"type"`
	Text  string `json:"text"`
	Name  string `json:"name"`
	State struct {
		Status string `json:"status"`
		Input  struct {
			SessionID string `json:"sessionID"`
			// The command a bash tool call ran; the usage walk counts
			// ripwire calls from it.
			Command string `json:"command"`
		} `json:"input"`
		Metadata struct {
			AutoQuestion *autoQuestionMeta `json:"autoQuestion"`
			SessionID    string            `json:"sessionID"`
			Background   bool              `json:"background"`
		} `json:"metadata"`
		// v2 nests a tool error under state; v1 carried errors flat.
		Error json.RawMessage `json:"error"`
	} `json:"state"`
}

// canonical folds a v2 wire message into the v1-shaped view judgeSession
// and the usage walk read. The assignments are field by field: v2's
// state.metadata carries the same keys with different case, so its
// struct is identical in shape but not in tag, and Go will not assign
// the two wholesale.
func (m v2WireMessage) canonical() exportedMessage {
	info := exportedInfo{
		Role:   m.Type,
		Error:  m.Error,
		Finish: m.Finish,
		Cost:   m.Cost,
		Tokens: m.Tokens,
	}
	if m.Model != nil {
		info.ProviderID, info.ModelID = m.Model.ProviderID, m.Model.ID
	}
	out := exportedMessage{Info: info}
	for _, p := range m.Content {
		cp := exportedPart{Type: p.Type, Text: p.Text, Tool: p.Name}
		cp.State.Status = p.State.Status
		cp.State.Input.SessionID = p.State.Input.SessionID
		cp.State.Input.Command = p.State.Input.Command
		cp.State.Metadata.AutoQuestion = p.State.Metadata.AutoQuestion
		cp.State.Metadata.SessionID = p.State.Metadata.SessionID
		cp.State.Metadata.Background = p.State.Metadata.Background
		cp.State.Error = p.State.Error
		out.Parts = append(out.Parts, cp)
	}
	return out
}

// UnmarshalJSON decodes an `opencode export` from v1 or v2 into the
// canonical v1-shaped view. The majors share no message keys — v1 nests
// role under info, v2 carries type at the top level — so
// exportDiscriminators picks the decoder: an export with neither, or a
// mix of both, is errUnknownShape (FR-009), never a silently misparsed
// shape. An empty message list stays decodable: v1 judged it an empty
// session and still does (FR-010). The usage walk sums through this same
// view (design D3): what judgeSession reads, add reads.
func (s *exportedSession) UnmarshalJSON(b []byte) error {
	v1, v2, err := exportDiscriminators(b)
	if err != nil {
		return err
	}
	if !v1 && !v2 {
		return errUnknownShape
	}
	if !v1 { // v2: decode the wire shape and fold it into the view
		var raw v2WireSession
		if err := json.Unmarshal(b, &raw); err != nil {
			return err
		}
		s.Messages = normalizeV2(raw.Messages)
		return nil
	}
	var raw struct {
		Messages []exportedMessage `json:"messages"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	s.Messages = raw.Messages
	return nil
}

// exportDiscriminators reports whether b parses as a v1 export, a v2
// export, or neither. The one decoder the outcome and the usage walk
// share goes through it, so a shape is judged and summed by the same
// rule (FR-009): v1 nests role under info, v2 carries type at the top
// level, and an export mixing the two matches neither. An empty message
// list matches both, and stays v1 (FR-010).
func exportDiscriminators(b []byte) (v1, v2 bool, err error) {
	var probe struct {
		Messages []struct {
			Info *struct {
				Role string `json:"role"`
			} `json:"info"`
			Type string `json:"type"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(b, &probe); err != nil {
		return false, false, err
	}
	v1, v2 = true, true
	for _, m := range probe.Messages {
		v1 = v1 && m.Info != nil && m.Info.Role != ""
		v2 = v2 && m.Type != ""
	}
	return v1, v2, nil
}

// parseExport decodes an `opencode export` into the canonical view,
// tolerating login-shell noise before the JSON. judgeSession and the
// usage walk both go through it — one decode, so a shape is judged and
// summed by the same rule — and the wrap keeps errUnknownShape
// checkable with errors.Is.
func parseExport(out string) (exportedSession, error) {
	if i := strings.Index(out, "{"); i > 0 {
		out = out[i:] // tolerate login-shell noise before the JSON
	}
	var s exportedSession
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		return exportedSession{}, fmt.Errorf("opencode export: %w", err)
	}
	return s, nil
}

// normalizeV2 folds a decoded v2 export into the canonical v1 view:
// role, finish, error, model, cost and tokens move under info, content
// becomes parts with the tool name under tool, and metadata.sessionID
// (capital D) becomes the canonical sessionId (v2WireMessage.canonical).
// v2 also ends every session with an idle bookkeeping message that is
// no conversational turn; those are dropped so the last-message logic
// reads the last real turn — but a session-level error an idle message
// carries lands on the turn before it, where the existing error branch
// fails the run (FR-005). An idle error with no turn before it is the
// session itself — a run that died before its first message — so it
// folds into an assistant message carrying the error rather than
// dropping to "empty session" and hiding why (FR-005).
func normalizeV2(msgs []v2WireMessage) []exportedMessage {
	var out []exportedMessage
	for _, m := range msgs {
		if m.Type != "idle" {
			out = append(out, m.canonical())
			continue
		}
		if e := strings.TrimSpace(string(m.Error)); e == "" || e == "null" {
			continue
		}
		if len(out) == 0 {
			m.Type = "assistant"
			out = append(out, m.canonical())
			continue
		}
		last := &out[len(out)-1]
		if le := strings.TrimSpace(string(last.Info.Error)); le == "" || le == "null" {
			last.Info.Error = m.Error
		}
	}
	return out
}

// autoQuestionMeta is the auto-question plugin's stable contract (v1) in a
// headless question tool part's metadata.
type autoQuestionMeta struct {
	V           int    `json:"v"`
	Outcome     string `json:"outcome"`
	Answered    int    `json:"answered"`
	Total       int    `json:"total"`
	HumanGate   bool   `json:"humanGate"`
	HumanNeeded bool   `json:"humanNeeded"`
	// Cancelled marks v2's signal: a headless run cancelled its question
	// (FR-006). cancelledQuestion synthesizes it; no plugin writes it.
	Cancelled bool `json:"-"`
}

// lastQuestion is the session's last headless question result, if any:
// the auto-question plugin's metadata — v1 today, v2 when a plugin writes
// it into part state — or, the signal a v2 headless run actually produces,
// a question part cancelled with a tool.execution error (FR-006).
func (s exportedSession) lastQuestion() *autoQuestionMeta {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		parts := s.Messages[i].Parts
		for j := len(parts) - 1; j >= 0; j-- {
			p := parts[j]
			if p.Type != "tool" || p.Tool != "question" {
				continue
			}
			if p.State.Metadata.AutoQuestion != nil {
				return p.State.Metadata.AutoQuestion
			}
			if q := cancelledQuestion(p.State.Status, p.State.Error); q != nil {
				return q
			}
		}
	}
	return nil
}

// cancelledQuestion reads v2's needs-a-human signal out of a question
// part's state: a headless run cancels its question with a
// tool.execution error, and no v2 plugin writes the auto-question
// metadata. The synthesized metadata stands in for the plugin's, with V 1
// and Cancelled set so the reason says what happened.
func cancelledQuestion(status string, raw json.RawMessage) *autoQuestionMeta {
	if status != "error" {
		return nil
	}
	var e struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &e) != nil || e.Type != "tool.execution" {
		return nil
	}
	return &autoQuestionMeta{V: 1, HumanNeeded: true, Cancelled: true}
}

// isTaskTool reports whether a tool part starts a subagent the outcome
// reads: v1 called the tool task, v2 renames it subagent (design D4 —
// one predicate for finish.go and the usage walk).
func isTaskTool(tool string) bool {
	return tool == "task" || tool == "subagent"
}

// childSessions are the sessions of the foreground subagents the session
// started, through the task (v1) or subagent (v2) tool, in order. An id
// outside the ses_ shape is refused at extraction — reported in drops,
// never handed to an export (FR-007).
func (s exportedSession) childSessions() (ids, drops []string) {
	for _, m := range s.Messages {
		for _, p := range m.Parts {
			if p.Type != "tool" || !isTaskTool(p.Tool) {
				continue
			}
			md := p.State.Metadata
			id := md.SessionID
			if id == "" {
				id = p.State.Input.SessionID
			}
			if id == "" || md.Background {
				continue
			}
			if err := validateSessionID("subagent session", id); err != nil {
				drops = append(drops, err.Error())
				continue
			}
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	return ids, drops
}

// humanNeededReason is why a run whose agent handed a decision to a person
// counts as failed.
func humanNeededReason(q *autoQuestionMeta) string {
	if q.HumanGate {
		return "a person must decide: a human gate (see the agent's comment)"
	}
	if q.Cancelled {
		return "a person must decide: the non-interactive run cancelled its question"
	}
	return fmt.Sprintf("a person must decide: %d of %d questions unanswered (see the agent's comment)", q.Total-q.Answered, q.Total)
}

// summaryMax caps the stored final message.
const summaryMax = 4000

// sessionModel is the model the run used: the newest assistant message
// that names one ("" when none does).
func sessionModel(s exportedSession) string {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if info := s.Messages[i].Info; info.Role == "assistant" && info.ModelID != "" {
			return strings.TrimPrefix(info.ProviderID+"/"+info.ModelID, "/")
		}
	}
	return ""
}

// sessionSummary is the session's last non-empty assistant text part,
// truncated for storage, with the finding line it may end on parsed out
// (findings.go): finding when it parsed, findingErr when it didn't.
func sessionSummary(s exportedSession) (summary string, finding *Finding, findingErr error) {
	for i := len(s.Messages) - 1; i >= 0 && summary == ""; i-- {
		if s.Messages[i].Info.Role != "assistant" {
			continue
		}
		for j := len(s.Messages[i].Parts) - 1; j >= 0; j-- {
			if p := s.Messages[i].Parts[j]; p.Type == "text" && strings.TrimSpace(p.Text) != "" {
				summary = truncateRunes(strings.TrimSpace(p.Text), summaryMax)
				if f, ok, err := parseFindingLine(p.Text); ok {
					findingErr = err
					if err == nil {
						finding = &f
					}
				}
				return summary, finding, findingErr
			}
		}
	}
	return "", nil, nil
}

// sessionFailReason is why the session counts as failed ("" when it
// ended cleanly): it failed unless it ends in an assistant message that
// carries no error.
func sessionFailReason(s exportedSession) string {
	if len(s.Messages) == 0 {
		return "empty session"
	}
	last := s.Messages[len(s.Messages)-1].Info
	if last.Role != "assistant" {
		return "session ended on a " + last.Role + " message"
	}
	if e := strings.TrimSpace(string(last.Error)); e != "" && e != "null" {
		return errorText(last.Error)
	}
	if last.Finish == "error" {
		return "assistant finished with an error"
	}
	return ""
}

// judgeSession reads an exported session: it failed unless it ends in an
// assistant message that carries no error. The summary is the last
// non-empty assistant text part.
func judgeSession(out string) (outcome, error) {
	s, err := parseExport(out)
	if err != nil {
		if errors.Is(err, errUnknownShape) {
			// Fail closed (FR-009): an export in a shape neither decoder
			// knows is unknown — never ok, and not worth a retry — so it
			// comes back as an outcome, not an error.
			return outcome{reason: "unknown export shape: the messages match neither the v1 nor the v2 export layout"}, nil
		}
		return outcome{}, err
	}
	var o outcome
	o.model = sessionModel(s)
	o.summary, o.finding, o.findingErr = sessionSummary(s)
	reason := sessionFailReason(s)
	failed := reason != ""
	// A run that stopped on a tool call it wrote out as text never ran it
	// (#9): it ends cleanly while waiting on, say, a question nobody was
	// asked. The supervisor plugin nudges most of these back; one that
	// still ends this way needs you.
	if !failed && len(s.Messages) > 0 {
		if tool, ok := textToolCall(s.lastText()); ok {
			failed, reason = true, "stopped on "+tool+" tool call written as text, never run"
		}
	}
	o.reason = reason
	// A run whose last question was handed to a person didn't finish its
	// job, however cleanly it ended: it needs you, not a success.
	if q := s.lastQuestion(); q != nil && q.V == 1 && q.HumanNeeded {
		o.humanNeeded, o.humanReason = true, humanNeededReason(q)
		if !failed {
			failed, o.reason = true, o.humanReason
		}
	}
	o.children, o.droppedChildren = s.childSessions()
	c := 0
	if failed {
		c = 1
	}
	o.code = &c
	return o, nil
}

// lastText is the last message's final text part ("" when it has none).
func (s exportedSession) lastText() string {
	parts := s.Messages[len(s.Messages)-1].Parts
	for j := len(parts) - 1; j >= 0; j-- {
		if parts[j].Type == "text" && strings.TrimSpace(parts[j].Text) != "" {
			return parts[j].Text
		}
	}
	return ""
}

var (
	// textCallEnd matches a written-out tool call that ends the text.
	textCallEnd  = regexp.MustCompile(`</(?:[\w-]+:)?(?:invoke|function_calls|tool_call)>\s*$`)
	textCallName = regexp.MustCompile(`<(?:[\w-]+:)?invoke name="([^"]+)"`)
)

// textToolCall reports whether text ends on a tool call the model wrote
// as text instead of making it, and names it ("a question", or "a" when
// the tool isn't named).
// Only a call that ends the text counts: one quoted mid-message is talk.
func textToolCall(text string) (string, bool) {
	if !textCallEnd.MatchString(text) {
		return "", false
	}
	names := textCallName.FindAllStringSubmatch(text, -1)
	if len(names) == 0 {
		return "a", true
	}
	return "a " + names[len(names)-1][1], true
}

// errorText renders an opencode message error: v1 carried
// {name, data:{message}}; v2 nests {type, message}.
func errorText(raw json.RawMessage) string {
	var v1 struct {
		Name string `json:"name"`
		Data struct {
			Message string `json:"message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &v1); err == nil && v1.Name != "" {
		if v1.Data.Message != "" {
			return v1.Name + ": " + truncateRunes(v1.Data.Message, 300)
		}
		return v1.Name
	}
	var v2 struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &v2); err == nil && v2.Type != "" {
		if v2.Message != "" {
			return v2.Type + ": " + truncateRunes(v2.Message, 300)
		}
		return v2.Type
	}
	return truncateRunes(string(raw), 300)
}

// sessionFailed judges an exported session (see judgeSession); an unknown
// shape reports an error rather than guessing at a missing code.
func sessionFailed(out string) (bool, error) {
	o, err := judgeSession(out)
	if err != nil {
		return false, err
	}
	if o.code == nil {
		return false, errors.New(o.reason)
	}
	return *o.code != 0, nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// readOutcome exports the session and judges it; a failed export or parse
// is retried once.
func (d *Dispatcher) readOutcome(ctx context.Context, m Machine, dir, id string) outcome {
	if id == "" {
		return outcome{reason: "no opencode session found for the dispatch"}
	}
	var last error
	for attempt := 0; attempt < 2; attempt++ {
		out, err := d.export(ctx, m, dir, id)
		if err == nil {
			var o outcome
			if o, err = judgeSession(out); err == nil {
				d.subagentQuestions(ctx, m, dir, &o)
				// The usage walk is enrichment: it gets its own slice of
				// the envelope (usageContext) so a subagent-heavy run
				// can't spend what the phases after readOutcome still
				// need.
				uctx, ucancel := d.usageContext(ctx)
				defer ucancel()
				o.usage = d.readUsage(uctx, m, dir, id, out)
				return o
			}
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	return outcome{reason: last.Error(), unreachable: errors.Is(last, errUnreachable)}
}

// maxSubagentSessions bounds the subagent sessions read for one run.
const maxSubagentSessions = 12

// subagentQuestions looks in the run's subagent sessions (and theirs) for
// a question auto-question handed to a person: it lands in the subagent's
// own session, so a parent that carried on, or ended without escalating,
// would otherwise count as a success. Best effort: a session that can't be
// read is skipped.
func (d *Dispatcher) subagentQuestions(ctx context.Context, m Machine, dir string, o *outcome) {
	if o.humanNeeded {
		return
	}
	queue, seen := slices.Clone(o.children), map[string]bool{}
	for len(queue) > 0 && len(seen) < maxSubagentSessions && ctx.Err() == nil {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		seen[id] = true
		out, err := d.export(ctx, m, dir, id)
		if err != nil {
			continue
		}
		c, err := judgeSession(out)
		if err != nil {
			continue
		}
		if c.humanNeeded {
			o.humanNeeded = true
			o.humanReason = strings.Replace(c.humanReason, "a person must decide:", "a person must decide (in a subagent):", 1)
			if o.code != nil && *o.code == 0 {
				one := 1
				o.code, o.reason = &one, o.humanReason
			}
			return
		}
		queue = append(queue, c.children...)
	}
}

// findSession finds the opencode session a dispatch created: the oldest
// session in its checkout created at or after the dispatch, with the
// dispatch title when the runner set one (headless runs). TUI runs record
// their session at dispatch; this matches older TUI records, untitled.
// The listing runs through the dispatcher's version-aware hook (majorFor
// at the listing site, task 2.2), and the id it settles on is validated
// before it is returned (FR-004): an id outside the ses_ shape is refused
// — never handed to `opencode export` — so a listing with a broken id
// fails closed instead of finding the wrong session.
func (d *Dispatcher) findSession(ctx context.Context, m Machine, r Record) (string, error) {
	rs, err := d.listSessions(ctx, m, r.Dir)
	if err != nil {
		return "", err
	}
	after := r.StartedAt.Add(-tuiSessionSkew).UnixMilli()
	id, best := "", int64(0)
	for _, s := range rs {
		if !samePath(s.Directory, r.Dir) || s.Created < after {
			continue
		}
		if r.Mode != modeTUI && r.Title != "" && s.Title != r.Title {
			continue
		}
		if id == "" || s.Created < best {
			id, best = s.ID, s.Created
		}
	}
	if id != "" {
		if err := validateSessionID("session", id); err != nil {
			return "", fmt.Errorf("find session: %w", err)
		}
	}
	return id, nil
}

// sessionIDFor is the session id a finished run's outcome is read from:
// the record's when it carries one, else the listing's oldest match.
// lookupMiss is why none came out of the record or the listing (""
// when one did): a record id outside the ses_ shape is refused before
// it reaches `opencode export` (FR-004) — and stays on the record, so
// the refusal can be seen — and a listing that could not be read —
// failed probe, unknown shape — fails closed with its own reason
// (FR-002), so the run records unknown instead of reporting "no session
// found" from a list that was never parsed. missUnreachable marks the
// one miss that also leaves the record unread for a later reread.
// skipFind skips the listing: a lean run asks nothing of it.
func (d *Dispatcher) sessionIDFor(ctx context.Context, m Machine, r Record, skipFind bool) (id, lookupMiss string, missUnreachable bool) {
	id = r.SessionID
	if id != "" {
		if err := validateSessionID("session", id); err != nil {
			return id, err.Error(), false
		}
		return id, "", false
	}
	if skipFind {
		return "", "", false
	}
	var err error
	if id, err = d.findSession(ctx, m, r); err != nil {
		return "", err.Error(), errors.Is(err, errUnreachable)
	}
	return id, "", false
}

// mergeExitCode folds the runner's process exit status into the outcome:
// a non-zero exit is a failure whatever the transcript says, and a
// runner-reported status outranks an unreadable transcript.
func mergeExitCode(o outcome, exitCode *int) outcome {
	if exitCode == nil {
		return o
	}
	if *exitCode != 0 || o.code == nil {
		o.code = exitCode
		if *exitCode != 0 && o.reason == "" {
			o.reason = fmt.Sprintf("opencode exited %d", *exitCode)
		}
	}
	return o
}

// settleOutcome folds what happened around the run into its outcome: a
// cancelled run takes the moot reason and reports what its cleanup left
// (moot.go); a live one keeps its posted-review check (reviewposted.go).
// It returns the settled outcome, whether the run was cancelled, and the
// discard note.
func (d *Dispatcher) settleOutcome(ctx context.Context, m Machine, r Record, o outcome) (outcome, bool, string) {
	cancelled, moot := d.cancelledRecord(r)
	if !cancelled {
		d.checkReviewPosted(ctx, r, &o)
		return o, false, ""
	}
	o = cancelOutcome(o, moot)
	return o, true, d.discardCancelled(ctx, m, r)
}

// finishRecord records a finished dispatch: outcome and final message from
// the transcript, then the after-run inspection and cleanup. exitCode is
// the process exit status when the runner has one (local runner); a
// non-zero exit is a failure whatever the transcript says. closePane
// closes a TUI's pane (and so its tab).
func (d *Dispatcher) finishRecord(r Record, exitCode *int, closePane bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	m := d.machineFor(r.Machine)
	id, lookupMiss, missUnreachable := d.sessionIDFor(ctx, m, r, r.Agent != "")
	var o outcome
	switch {
	case r.Agent != "":
		o = readLean(ctx, r, d.leanMaxRun(), func(ctx context.Context, path string, w io.Writer) error { return leanStream(ctx, m, path, w) }, d.leanPull)
	case lookupMiss == "":
		o = d.readOutcome(ctx, m, r.Dir, id)
	default:
		o = outcome{reason: lookupMiss, unreachable: missUnreachable}
	}
	o = mergeExitCode(o, exitCode)
	if closePane {
		_, _ = herdrRun(ctx, m, "pane", "close", r.PaneID)
	}
	o, cancelled, discard := d.settleOutcome(ctx, m, r, o)
	failed := ""
	if o.code != nil && *o.code != 0 {
		failed = o.reason
	}
	d.readGateResult(ctx, m, r, cancelled, failed)
	insp := d.inspect(ctx, m, r)
	if discard != "" {
		insp.err = strings.TrimPrefix(insp.err+"; "+discard, "; ")
	}
	if r.Agent != "" && !cancelled {
		o = d.judgeLeanAfter(ctx, m, r, o, insp)
	}
	d.applyFinished(r, o, id, insp)
	d.invalidateAgents()
	if r.Machine == "" {
		d.invalidateScan(r.Dir)
	}
}

// applyFinished writes a finished run's outcome onto its record, saves
// state and frees the pane's busy slot. The record keeps the session id
// as sessionIDFor resolved it — a refused shape included, so the refusal
// is visible in the record (FR-004).
func (d *Dispatcher) applyFinished(r Record, o outcome, id string, insp inspection) {
	now := time.Now().UTC()
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.records {
		if !sameRecord(d.records[i], r) {
			continue
		}
		rec := &d.records[i]
		rec.FinishedAt = &now
		rec.SessionID = id
		rec.ExitCode = o.code
		rec.Summary = o.summary
		if o.code == nil {
			rec.FinishError = o.reason
		} else if *o.code != 0 {
			rec.FailReason = o.reason
		}
		rec.Unread = o.unreachable
		rec.HumanNeeded = o.humanNeeded
		if o.usage != nil {
			rec.Usage = o.usage
		}
		if o.model != "" {
			rec.Model = o.model
		}
		rec.Result = runResult(*rec, o)
		rec.PR = runPR(*rec, o, insp)
		rec.Round = o.round
		insp.apply(rec)
		applyFinding(rec, o)
		applyTrialReview(rec, o)
	}
	_ = d.saveStateLocked()
	delete(d.tuiBusy, paneKey(r.Machine, r.PaneID))
	d.clearSubagentGate(paneKey(r.Machine, r.PaneID))
}

// ---------------------------------------------------------------------------
// after-run inspection

// inspection is the after-run state of a checkout.
type inspection struct {
	branch string
	// head is HEAD after the run, before any cleanup moved it.
	head string
	left []string
	// pushed lists the run's own pushes, then any learnings PR the
	// cleanup opened; runPushed is the run's own alone.
	pushed    []string
	runPushed []string
	// runBranch is the branch the run left, before any cleanup.
	runBranch string
	cleaned   bool
	err       string
	// indexHealth is the Dewey index health check's result ("" when it
	// didn't run or the checkout isn't a vault).
	indexHealth string
}

func (in inspection) apply(rec *Record) {
	rec.Branch = in.branch
	if in.head != "" {
		rec.EndHead = in.head
	}
	rec.Left = in.left
	rec.Pushed = in.pushed
	rec.Cleaned = in.cleaned
	rec.InspectError = in.err
	rec.IndexHealth = in.indexHealth
	now := time.Now().UTC()
	rec.InspectedAt = &now
}

// overlayScan resolves the checkout's top-level symlinks to the git repos
// they point into (the stealth uf overlays) and prints each overlay's
// top-level path once.
const overlayScan = `top=$(git rev-parse --show-toplevel) || exit 1
find . -maxdepth 1 -type l | while IFS= read -r l; do
  t=$(readlink -f "$l") || continue
  [ -d "$t" ] || t=$(dirname "$t")
  o=$(git -C "$t" rev-parse --show-toplevel 2>/dev/null) || continue
  [ "$o" = "$top" ] || printf '%s\n' "$o"
done | sort -u`

// pushSlack widens the run's start when reading push times from a
// machine's reflogs, for clock skew between it and the hub.
const pushSlack = time.Minute

// inspectScript prints the checkout's after-run state as tab-separated
// lines: branch, dirty files, commits on HEAD that no remote has, commits
// pushed since start, and the same dirty/unpushed lines for every overlay.
//
// Pushed commits are those on any remote-tracking branch a push updated
// since the run started (its reflog says "update by push") that neither
// start nor any other remote branch has. So a run that pushes a feature
// branch and checks out the default branch again (the uf pipeline) still
// counts what it pushed, and commits a pull brought in don't count (#272).
// A run with no start time falls back to start..HEAD's upstream.
func inspectScript(dir, start string, started time.Time) string {
	s := "cd -- " + shellQuoteTilde(dir) + " || exit 1\n" +
		restoreSiblingScript("", "") + "\n" +
		"printf 'branch\\t%s\\n' \"$(git rev-parse --abbrev-ref HEAD)\"\n" +
		"printf 'head\\t%s\\n' \"$(git rev-parse HEAD)\"\n" +
		"git status --porcelain --untracked-files=all | " + churnGrep + " | sed 's/^/dirty\\t/'\n" +
		"git log HEAD --not --remotes --format='unpushed%x09%h %s' | head -20\n"
	switch {
	case start != "" && started.IsZero():
		s += "git rev-parse -q --verify '@{u}' >/dev/null && git log --format='pushed%x09%h %s' " + shellQuote(start) + "..'@{u}' | head -20\n"
	case start != "":
		// git log --stdin takes the pushed branches and ^ the rest; with
		// none pushed it prints nothing.
		s += "{ printf '^%s\\n' " + shellQuote(start) + "\n" +
			"  git for-each-ref --format='%(if)%(symref)%(then)%(else)%(refname)%(end)' refs/remotes | while IFS= read -r r; do\n" +
			"    [ -n \"$r\" ] || continue\n" +
			"    if git reflog show --date=unix --format='%gd %gs' \"$r\" 2>/dev/null |\n" +
			"      awk -v s=" + strconv.FormatInt(started.Add(-pushSlack).Unix(), 10) + " '/ update by push/ { t = substr($1, index($1, \"@{\") + 2); sub(/}.*/, \"\", t); if (t + 0 >= s) f = 1 } END { exit !f }'; then\n" +
			"      printf '%s\\n' \"$r\"\n" +
			"    else\n" +
			"      printf '^%s\\n' \"$r\"\n" +
			"    fi\n" +
			"  done\n" +
			"} | git log --stdin --format='pushed%x09%h %s' | head -20\n"
	}
	s += "for o in $(" + overlayScan + "); do\n" +
		"  " + restoreSiblingScript(`-C "$o" `, siblingDidOverlay) + "\n" +
		"  git -C \"$o\" status --porcelain --untracked-files=all | " + churnGrep + " | sed \"s|^|odirty\\t$o\\t|\"\n" +
		"  git -C \"$o\" log HEAD --not --remotes --format=\"ounpushed%x09$o%x09%h %s\" | head -10\n" +
		"done\n"
	return s
}

// parseInspect turns inspectScript output into an inspection (leftovers
// as display lines).
func parseInspect(out string) inspection {
	var in inspection
	for _, line := range strings.Split(out, "\n") {
		kind, rest, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		switch kind {
		case "branch":
			in.branch = rest
		case "head":
			if validSHA(rest) {
				in.head = rest
			}
		case "dirty":
			in.left = append(in.left, "uncommitted "+strings.TrimSpace(rest))
		case "unpushed":
			in.left = append(in.left, "unpushed "+rest)
		case "pushed":
			in.pushed = append(in.pushed, rest)
		case "odirty", "ounpushed":
			path, what, _ := strings.Cut(rest, "\t")
			label := "uncommitted "
			if kind == "ounpushed" {
				label = "unpushed "
			}
			in.left = append(in.left, "overlay "+overlayName(path)+": "+label+strings.TrimSpace(what))
		}
	}
	return in
}

// overlayName shortens an overlay path to its last two elements
// (".uf/fullsend").
func overlayName(path string) string {
	parts := strings.Split(strings.TrimRight(path, "/"), "/")
	if len(parts) >= 2 {
		return parts[len(parts)-2] + "/" + parts[len(parts)-1]
	}
	return path
}

// inspect reads the checkout after a run and, when nothing was left
// behind, returns it to the upstream default branch (local refs only) and
// moves its and its overlays' untracked learnings into chore PRs
// (learnings.go).
func (d *Dispatcher) inspect(ctx context.Context, m Machine, r Record) inspection {
	if d.busyElsewhere(ctx, r) {
		in := inspection{err: busySkip}
		if d.o().DeweyReindex != config.DeweyReindexOff {
			in.indexHealth = d.busyIndexHealth(ctx, m, r)
		}
		return in
	}
	// A gitlink the run's own commits moved (a rebase onto upstream, say)
	// leaves the submodule at the commit it started from (#13). That isn't
	// work the run left; anything the agent did in a submodule still is.
	if r.StartHead != "" {
		if _, err := d.syncSubmodules(ctx, m, r.Dir, r.StartHead); err != nil {
			return inspection{err: err.Error()}
		}
	}
	out, err := m.shell(ctx, inspectScript(r.Dir, r.StartHead, r.StartedAt))
	if err != nil {
		return inspection{err: err.Error()}
	}
	in := parseInspect(out)
	in.runPushed, in.runBranch = slices.Clone(in.pushed), in.branch
	if len(in.left) > 0 {
		return in
	}
	git := func(args ...string) (string, error) {
		return m.Run(ctx, r.Dir, append([]string{"git"}, args...)...)
	}
	def := strings.TrimSpace(orEmpty(git("symbolic-ref", "--short", "refs/remotes/upstream/HEAD")))
	def = strings.TrimPrefix(def, "upstream/")
	for _, cand := range []string{"main", "master"} {
		if def != "" {
			break
		}
		if _, err := git("rev-parse", "--verify", "--quiet", "upstream/"+cand); err == nil {
			def = cand
		}
	}
	if def == "" {
		return in
	}
	if in.branch != def {
		before := headOf(ctx, m, r.Dir)
		if _, err := git("checkout", "-q", def); err != nil {
			in.err = "return to " + def + ": " + err.Error()
			return in
		}
		// The switch moves gitlinks, not submodules (#13).
		if s, err := d.syncSubmodules(ctx, m, r.Dir, before); err != nil {
			in.err = "return to " + def + ": " + err.Error()
		} else if len(s.kept) > 0 {
			in.err = "return to " + def + ": submodules left as they were: " + strings.Join(s.kept, "; ")
		}
	}
	in.branch, in.cleaned = def, true
	if line, err := d.learningsPR(ctx, m, r, def); err != nil {
		in.err = "learnings PR: " + err.Error()
	} else if line != "" {
		in.pushed = append(in.pushed, line)
	}
	lines, err := d.overlayLearningsPRs(ctx, m, r)
	in.pushed = append(in.pushed, lines...)
	if err != nil {
		in.err = strings.TrimPrefix(in.err+"; overlay learnings PR: "+err.Error(), "; ")
	}
	// Last, with the run's opencode (and its dewey serve) gone: the index
	// as the next dispatch will find it. Read-only; never marks the run.
	// With dewey_reindex = "auto" a flagged index is reindexed in the
	// background (deweyreindex.go).
	in.indexHealth = d.indexCheck(ctx, m, r)
	return in
}

// busySkip is why an inspection, and the index check, didn't run.
const busySkip = "skipped: another agent is active in the checkout"

// busyElsewhere reports whether another run or herdr agent is live in r's
// checkout: its state belongs to that run, so this one must not inspect
// or clean it. It asks herdr directly (not the snapshot cache, whose
// refresh would re-enter observeAgents); without herdr only records count.
func (d *Dispatcher) busyElsewhere(ctx context.Context, r Record) bool {
	agents, _, err := herdrAgents(ctx, d.machineFor(r.Machine))
	if err != nil {
		agents = nil
	}
	for _, o := range d.snapshot() {
		if !sameRecord(o, r) && o.Machine == r.Machine && samePath(o.Dir, r.Dir) && recordLive(o, agents) {
			return true
		}
	}
	for _, a := range agents {
		if a.PaneID != r.PaneID && samePath(a.Cwd, r.Dir) {
			return true
		}
	}
	return false
}

// Reinspect re-runs the after-run inspection of a finished run, e.g. after
// its leftovers were committed, pushed or discarded by hand.
func (d *Dispatcher) Reinspect(ctx context.Context, id string) (Run, error) {
	if !d.owns() {
		return Run{}, d.followerErr()
	}
	var rec Record
	found := false
	for _, r := range d.snapshot() {
		if runID(r) == id {
			rec, found = r, true
		}
	}
	if !found {
		return Run{}, fmt.Errorf("run not found")
	}
	if !finished(rec) {
		return Run{}, fmt.Errorf("run is still going")
	}
	insp := d.inspect(ctx, d.machineFor(rec.Machine), rec)
	d.mu.Lock()
	for i := range d.records {
		if sameRecord(d.records[i], rec) {
			insp.apply(&d.records[i])
		}
	}
	_ = d.saveStateLocked()
	d.mu.Unlock()
	for _, r := range d.Runs(ctx) {
		if r.ID == id {
			return r, nil
		}
	}
	return Run{}, fmt.Errorf("run not found")
}

// leftBy names the most recent finished run in dir on m that left work
// behind ("feedback acme/r#5 2h ago"), or "".
func (d *Dispatcher) leftBy(m Machine, dir string) string {
	r, ok := d.lastFinished(m, dir)
	if !ok || len(r.Left) == 0 {
		return ""
	}
	return fmt.Sprintf("%s %s %s ago", r.Task, r.Ref, time.Since(r.StartedAt).Round(time.Minute))
}

// leftNote appends the run that left work to a refusal message.
func (d *Dispatcher) leftNote(m Machine, dir, msg string) string {
	if by := d.leftBy(m, dir); by != "" {
		return msg + "; left by " + by
	}
	return msg
}

// ---------------------------------------------------------------------------
// overlays before a run

// overlaySyncScript fast-forwards every clean overlay the checkout links
// to onto its upstream. It never pushes (overlays are pushed only by the
// learnings PR after a clean run, overlayLearningsPRScript) and discards
// nothing but Dewey's cache churn, which it restores first (#156): an
// overlay with other uncommitted changes or unpushed commits is reported
// for refusal.
func overlaySyncScript(dir string) string {
	return "cd -- " + shellQuoteTilde(dir) + " || exit 1\n" +
		"for o in $(" + overlayScan + "); do\n" +
		"  " + restoreCacheScript(`-C "$o" `) + "\n" +
		"  " + restoreSiblingScript(`-C "$o" `, siblingDidOverlay) + "\n" +
		"  if [ -n \"$(git -C \"$o\" status --porcelain --untracked-files=all | " + churnGrep + ")\" ]; then printf 'refuse\\t%s\\tuncommitted changes\\n' \"$o\"; continue; fi\n" +
		"  u=$(git -C \"$o\" rev-parse --abbrev-ref '@{u}' 2>/dev/null) || { printf 'skip\\t%s\\tno upstream\\n' \"$o\"; continue; }\n" +
		"  git -C \"$o\" fetch -q \"${u%%/*}\" 2>/dev/null || { printf 'refuse\\t%s\\tfetch %s failed\\n' \"$o\" \"${u%%/*}\"; continue; }\n" +
		"  n=$(git -C \"$o\" rev-list --count '@{u}..HEAD')\n" +
		"  if [ \"$n\" -gt 0 ]; then printf 'refuse\\t%s\\t%s unpushed commit(s)\\n' \"$o\" \"$n\"; continue; fi\n" +
		"  if git -C \"$o\" merge -q --ff-only '@{u}' >/dev/null 2>&1; then printf 'synced\\t%s\\n' \"$o\"; else printf 'refuse\\t%s\\tfast-forward failed\\n' \"$o\"; fi\n" +
		"done\n"
}

// syncOverlays runs overlaySyncScript and turns refusals into an error.
func (d *Dispatcher) syncOverlays(ctx context.Context, m Machine, dir string) error {
	out, err := m.shell(ctx, overlaySyncScript(dir))
	if err != nil {
		return fmt.Errorf("overlay sync: %w", err)
	}
	var refusals []string
	for _, line := range nonEmptyLines(out) {
		f := strings.SplitN(line, "\t", 3)
		if len(f) == 3 && f[0] == "refuse" {
			refusals = append(refusals, "overlay "+overlayName(f[1])+": "+f[2])
		}
	}
	if len(refusals) > 0 {
		return &overlayRefusedError{d.leftNote(m, dir, strings.Join(refusals, "; "))}
	}
	return nil
}

// overlayRefusedError is an overlay sync that refused a dispatch: work in
// an overlay, not a failure to read it.
type overlayRefusedError struct{ msg string }

func (e *overlayRefusedError) Error() string { return e.msg }

// shell runs a POSIX script on the machine: bash -c locally, a login
// shell over ssh remotely.
func (m Machine) shell(ctx context.Context, script string) (string, error) {
	if !m.Local {
		return m.runScript(ctx, script)
	}
	// G702 is a false positive: its taint source is the smoke test's
	// GHHUD_TUI_SMOKE_DIR env var, and the path it walks to this line
	// crosses a call-graph edge gosec's class-hierarchy analysis invents
	// for calls through function fields. listSessionsVersioned never
	// calls followRename, whose script it taints; a pass over production
	// code alone reports no flow; and the dir on the flagged path travels
	// quoted (shellQuoteTilde), which gosec does not model as a sanitizer.
	cmd := exec.CommandContext(ctx, "bash", "-c", script) //nolint:gosec // G702: false positive, see above
	inGroup(cmd)
	var out, errb strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s", msg)
	}
	return out.String(), nil
}

// ---------------------------------------------------------------------------
// run view actions

// WatchRun attaches to a live run's herdr pane (or tails a local run's
// log). A finished TUI's pane is closed; its transcript is the record.
func (d *Dispatcher) WatchRun(r Run) error {
	if r.PaneID != "" {
		s, err := runPane(r)
		if err != nil {
			return fmt.Errorf("%w (t opens the transcript)", err) // the TUI's key
		}
		return d.watchHerdr(s)
	}
	return d.Watch(Session{ID: r.SessionID, Log: r.Log, Directory: r.Dir})
}

// runPane is the herdr pane a run's viewers use: Watch here, the apps'
// pane text. A finished run's pane is closed; its transcript is the record.
// Its errors are plain words: WatchRun adds the TUI's key hint.
func runPane(r Run) (Session, error) {
	if r.PaneID == "" {
		return Session{}, errors.New("no herdr pane for this run")
	}
	if r.Status != RunRunning && r.Status != RunBlocked {
		return Session{}, errors.New("run finished and its pane is closed")
	}
	return Session{Machine: r.Machine, PaneID: r.PaneID, WSID: r.WSID}, nil
}

// maxPaneLines caps PaneText: plenty for a phone, cheap for herdr.
const maxPaneLines = 2000

// PaneText reads the end of a session's herdr pane as plain text: what
// Watch shows, for the apps that can't open a terminal here. lines is
// clamped to 1..2000. Read-only, so a follower serves it too.
func (d *Dispatcher) PaneText(ctx context.Context, s Session, lines int) (string, error) {
	if s.PaneID == "" {
		return "", errors.New("no herdr pane for this session")
	}
	return herdrPaneText(ctx, d.machineFor(s.Machine), s.PaneID, min(max(lines, 1), maxPaneLines))
}

// RunPaneText is PaneText for a run's pane, while the run is live.
func (d *Dispatcher) RunPaneText(ctx context.Context, r Run, lines int) (string, error) {
	s, err := runPane(r)
	if err != nil {
		return "", err
	}
	return d.PaneText(ctx, s, lines)
}

// errNoTranscript is how every viewer says a run has no opencode session.
var errNoTranscript = errors.New("no opencode session linked to this run")

// Transcript returns the run's opencode session as `opencode export`
// writes it (JSON), read on the run's machine. It can run to megabytes:
// callers keep what they show. Read-only, so a follower serves it too.
func (d *Dispatcher) Transcript(ctx context.Context, r Run) (string, error) {
	if r.SessionID == "" {
		return "", errNoTranscript
	}
	if r.Agent != "" {
		log, err := leanFile(ctx, d.machineFor(r.Machine), r.Log)
		if err != nil {
			return "", fmt.Errorf("read the run's log: %w", err)
		}
		return lean.Transcript(log)
	}
	if err := validateSessionID("session", r.SessionID); err != nil {
		// FR-004: the record's session id reaches `opencode export` argv;
		// one outside the ses_ shape is refused before any command runs.
		return "", err
	}
	return d.export(ctx, d.machineFor(r.Machine), r.Dir, r.SessionID)
}

// termCmd opens a command in a new terminal window.
const termCmd = "/Applications/Ghostty.app/Contents/MacOS/ghostty -e"

// openTranscriptCmd builds the terminal command that opens the run's
// transcript on its machine in a new window: claude --resume for a lean
// run, opencode -s otherwise. m is the machine the run is on.
func openTranscriptCmd(r Run, m Machine) (string, error) {
	if r.SessionID == "" {
		return "", errNoTranscript
	}
	if r.Agent != "" && m.Local {
		inner := "cd -- " + shellQuote(r.Dir) + " && exec claude --resume " + shellQuote(r.SessionID)
		return termCmd + " sh -c " + shellQuote(inner), nil
	}
	if r.Agent != "" {
		inner := "cd -- " + shellQuoteTilde(r.Dir) + " && exec claude --resume " + shellQuote(r.SessionID)
		return termCmd + " ssh -t " + shellQuote(m.SSH) + " " + shellQuote("bash -lc "+shellQuote(inner)), nil
	}
	if m.Local {
		inner := "cd -- " + shellQuote(r.Dir) + " && exec " + shellQuote(opencodeBinary()) + " -s " + shellQuote(r.SessionID)
		return termCmd + " sh -c " + shellQuote(inner), nil
	}
	inner := "cd -- " + shellQuoteTilde(r.Dir) + " && exec opencode -s " + shellQuote(r.SessionID)
	return termCmd + " ssh -t " + shellQuote(m.SSH) + " " + shellQuote("bash -lc "+shellQuote(inner)), nil
}

// OpenTranscript opens the run's opencode session (opencode -s <id>) on
// its machine in a new terminal window.
func (d *Dispatcher) OpenTranscript(r Run) error {
	cmd, err := openTranscriptCmd(r, d.machineFor(r.Machine))
	if err != nil {
		return err
	}
	return detachLaunch(cmd)
}

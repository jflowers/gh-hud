package main

// gh-hud mcp: the hub as an MCP server on stdio, so an agent (Claude Code,
// Claude Desktop, opencode) can read the dashboard, watch runs and drive
// dispatch. It reaches the hub as every other subcommand does (hubconn.go)
// and offers the same views as gh-hud status/runs/choices/… (ctl.go).
//
// It never offers what stays with you: approving epic plans or supervisor
// proposals, clearing gates, merging. Reached with the hub's agent-token,
// the hub refuses those anyway; on this machine's socket, leaving them out
// here is what keeps them yours.

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
)

const mcpUsage = `usage: gh-hud mcp [-read-only] [-hub ADDR -token-file F]

Serves the hub as an MCP server on stdin/stdout. Register it with an agent,
for example:

  claude mcp add gh-hud -- gh-hud mcp

It reaches the hub on this machine's socket, or with -hub one on another
machine (use the hub's agent-token there). The hub needn't be up when the
agent starts: each tool call dials it.
`

const mcpInstructions = `gh-hud is Jay's GitHub attention HUD and agent dispatcher. Its hub refreshes GitHub, runs coding agents in checkouts across a fleet of machines, auto-merges, and keeps a plan and a queue of agent work.

Start with hud_status (machines, live agents, plan, queue, epics) and hud_attention (the ranked list of PRs, issues and CI failures). Use hud_runs and hud_run to see how agent runs ended (failed, left-work and unknown need a look), hud_transcript and hud_pane to see what a run did or is doing, hud_cases for the questions the rules can't settle, hud_decisions for the history of the ones they did — who settled each, what was applied, what came of it — hud_workspaces for checkouts in trouble, and hud_rollout for how far a gh-hud or toolkit release has got across the fleet.

The tools that act (dispatch, queue, cancel, reinspect, refresh, rollout control, case actions, epic enroll) change real work: dispatch starts an agent that may push to a PR; epic enroll enrolls an issue as an epic the hub then plans (hud_epic_enroll); rollout control pauses, resumes, retries or hurries a rollout that upgrades the fleet's machines; hud_case_action runs one of the executable actions a supervisor case carries, as hud_cases lists them, and hud_cancel_action stops it inside its undo window. Approvals stay with Jay: there are no tools to approve supervisor proposals or epic plans, clear gates, approve or reject a release's deployment review, or merge. When something needs one, say so and leave it to him.

Refs are owner/repo#N or an issue or PR URL.`

// hubCaller is what the MCP tools call on the hub: *api.Client.
type hubCaller interface {
	Fetch(ctx context.Context) (hub.Snapshot, error)
	Refresh(ctx context.Context) error
	ItemChoices(ctx context.Context, ref string) (model.Item, []dispatch.MenuChoice, string, error)
	// CommentChoices only reads: there is no tool that posts a comment
	// command, which speaks for Jay (the agent token can't).
	CommentChoices(ctx context.Context, ref string) (model.Item, []dispatch.CommentChoice, error)
	Start(ctx context.Context, task dispatch.Task, url string) (time.Time, error)
	Enqueue(ctx context.Context, task dispatch.Task, url string) (int, error)
	Unqueue(ctx context.Context, task dispatch.Task, ref string) error
	CancelRun(ctx context.Context, runID string) error
	Reinspect(ctx context.Context, runID string) (dispatch.Run, error)
	ReadPane(ctx context.Context, runID, sessionID string, lines int) (string, error)
	Transcript(ctx context.Context, runID string, last int) (hub.Transcript, error)
	// ListDecisions reads the durable decision log (#1032, specs/258): the
	// filter crosses as given — the hub's validate is the gate, never a
	// clamp here, a repo and case id that disagree included, because the
	// empty set they select is the reader's answer — and the page answers
	// whole: the entries the filter matched, the total as it stood before
	// limit and offset carved them, and the corrupt-line warnings the
	// hub's read skipped (FR-015). Read-only, like Fetch: a follower
	// serves its own log, and hud_decisions below offers nothing beyond
	// it (FR-012).
	ListDecisions(ctx context.Context, filter dispatch.Filter) (dispatch.DecisionLogPage, error)
	// ExecuteCaseAction runs one of a case decision's actions (#322) and
	// answers how it went; CancelPendingAction stops the undo window an
	// undoable one opened. Both are the owner's move (FR-018), and the
	// two case-action tools below are thin delegations to them (FR-013).
	ExecuteCaseAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error)
	CancelPendingAction(ctx context.Context, caseID string, actionIndex int) (*dispatch.ExecutionResult, error)
	// EnrollEpic adds an epic (a URL or owner/repo#N) and starts the
	// supervisor reading it; it answers with the epic's canonical ref,
	// and the "already enrolled" refusal carries that ref alongside the
	// error (#916). Approving the plan it grows, and clearing its gates,
	// stay with Jay: ApproveEpic and ClearEpicGate are deliberately
	// absent here.
	EnrollEpic(ctx context.Context, target string) (string, error)
	rolloutCaller
}

var _ hubCaller = (*api.Client)(nil)

// lazyHub dials the hub on first use and again after a call fails to
// reach it, so the server outlives hub restarts and can start before one.
type lazyHub struct {
	dial func() (hubCaller, error)
	mu   sync.Mutex
	c    hubCaller
}

func (l *lazyHub) get() (hubCaller, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.c != nil {
		return l.c, nil
	}
	c, err := l.dial()
	if err != nil {
		return nil, err
	}
	l.c = c
	return c, nil
}

// drop forgets the client after err, when err says the hub wasn't there.
func (l *lazyHub) drop(err error) {
	if err == nil || !unreachable(err) {
		return
	}
	l.mu.Lock()
	l.c = nil
	l.mu.Unlock()
}

func unreachable(err error) bool {
	s := err.Error()
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOENT) ||
		strings.Contains(s, "connection refused") || strings.Contains(s, "no such file") ||
		strings.Contains(s, "unavailable")
}

func runMCP(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	hf := addHubFlags(fs)
	readOnly := fs.Bool("read-only", false, "offer only the tools that read")
	fs.Usage = func() {
		fmt.Fprint(stderr, mcpUsage)
		fmt.Fprintln(stderr, "\nflags:")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return 2
	}
	// Resolve now so a bad -hub or token file fails at start, not per call.
	if _, err := resolveHub(hf, realOS); err != nil {
		fmt.Fprintf(stderr, "gh-hud mcp: %v\n", err)
		return 1
	}
	lh := &lazyHub{dial: func() (hubCaller, error) { return dialHub(hf) }}
	s := newMCPServer(lh, *readOnly)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	t := &mcp.IOTransport{Reader: io.NopCloser(stdin), Writer: nopWriteCloser{stdout}}
	if err := s.Run(ctx, t); err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, io.EOF) {
		fmt.Fprintf(stderr, "gh-hud mcp: %v\n", err)
		return 1
	}
	return 0
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// --- tool inputs and outputs (object roots: MCP's structured content) ---

type noArgs struct{}

type refArg struct {
	Ref string `json:"ref" jsonschema:"the item: owner/repo#N or its URL"`
}

type attentionArgs struct {
	Section string `json:"section,omitempty" jsonschema:"only this section: review, mine, issues, ci, inbox, ready, queue, fleet or releases (default: all)"`
	Limit   int    `json:"limit,omitempty" jsonschema:"at most this many items, highest attention first (default 30)"`
}

type attentionItem struct {
	Ref       string    `json:"ref"`
	URL       string    `json:"url"`
	Kind      string    `json:"kind"`
	Title     string    `json:"title"`
	Sections  []string  `json:"sections"`
	Author    string    `json:"author,omitempty"`
	Draft     bool      `json:"draft,omitempty"`
	CI        string    `json:"ci,omitempty"`
	Review    string    `json:"review,omitempty"`
	Conflict  bool      `json:"conflict,omitempty"`
	Threads   int       `json:"open_threads,omitempty"`
	WaitingOn string    `json:"waiting_on,omitempty"`
	Reasons   []string  `json:"notification_reasons,omitempty"`
	Labels    []string  `json:"labels,omitempty"`
	Updated   time.Time `json:"updated"`
	Stage     string    `json:"stage,omitempty"`
	StageWhy  string    `json:"stage_reason,omitempty"`
	LastRun   *runBrief `json:"last_run,omitempty"`
	Score     int       `json:"score"`
}

type runBrief struct {
	ID     string `json:"id"`
	Task   string `json:"task"`
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
}

type attentionOut struct {
	FetchedAt time.Time       `json:"fetched_at"`
	User      string          `json:"user,omitempty"`
	Total     int             `json:"total"`
	Items     []attentionItem `json:"items"`
	CutShort  []string        `json:"cut_short,omitempty"`
	Errors    []string        `json:"errors,omitempty"`
	// Fleet is the machines past a patch threshold and a stopped fleet
	// rollout (gh-hud#259): the "fleet" section.
	Fleet []fleetAttention `json:"fleet,omitempty"`
	// Releases is the release runs waiting on Jay's deployment review,
	// which gh-hud didn't give (gh-hud#829): the "releases" section. Only
	// Jay approves or rejects them; there's no tool for it.
	Releases []releaseAttention `json:"releases,omitempty"`
}

// releaseAttention is a release run waiting on Jay's review, and why
// gh-hud didn't approve it.
type releaseAttention struct {
	Repo         string    `json:"repo"`
	Run          int64     `json:"run"`
	Tag          string    `json:"tag,omitempty"`
	Environments []string  `json:"environments"`
	Actor        string    `json:"actor"`
	TriggeredBy  string    `json:"triggered_by,omitempty"`
	URL          string    `json:"url"`
	Waiting      time.Time `json:"waiting_since"`
	Why          string    `json:"why"`
}

// releasesAttentionOf is the release runs waiting on a review.
func releasesAttentionOf(rs *releases.Snapshot) []releaseAttention {
	if rs == nil {
		return nil
	}
	var out []releaseAttention
	for _, r := range rs.Repos {
		for _, w := range r.Waiting {
			a := releaseAttention{Repo: w.Repo, Run: w.RunID, Tag: w.Tag, Environments: w.EnvNames(), Actor: w.Actor,
				URL: w.URL, Waiting: w.CreatedAt, Why: w.Reason}
			if w.TriggeredBy != w.Actor {
				a.TriggeredBy = w.TriggeredBy
			}
			out = append(out, a)
		}
	}
	return out
}

// fleetAttention is a machine that needs a look: past patch thresholds
// ("3 security updates pending for 9 days"), or where the fleet rollout
// stopped.
type fleetAttention struct {
	Machine string   `json:"machine"`
	Why     []string `json:"why"`
}

type runsArgs struct {
	N      int    `json:"n,omitempty" jsonschema:"how many, newest first (default 20)"`
	Ref    string `json:"ref,omitempty" jsonschema:"only this item's runs"`
	Status string `json:"status,omitempty" jsonschema:"only runs in this state: running, blocked, ok, failed, left-work, superseded or unknown"`
}

type runsOut struct {
	Runs []runView `json:"runs"`
}

type runArg struct {
	Run string `json:"run" jsonschema:"a run ID, or an item ref for its newest run"`
}

type transcriptArgs struct {
	Run  string `json:"run" jsonschema:"a run ID, or an item ref for its newest run"`
	Last int    `json:"last,omitempty" jsonschema:"only the last N messages (default: the hub's)"`
}

type paneArgs struct {
	Run   string `json:"run" jsonschema:"a run ID, or an item ref for its newest run"`
	Lines int    `json:"lines,omitempty" jsonschema:"how many lines of the screen (default 60)"`
}

type textOut struct {
	Run  string `json:"run"`
	Text string `json:"text"`
}

type transcriptOut struct {
	Run runView        `json:"run"`
	Tr  hub.Transcript `json:"transcript"`
}

type casesOut struct {
	Cases []dispatch.Case `json:"cases"`
}

// decisionsArgs is what hud_decisions takes: the eight filter terms
// contracts/mcp.md fixes, one per ListDecisions RPC field, all optional —
// an ask crosses whole as one dispatch.Filter. decisionsInputSchema below
// is the shape a model sees; this is the shape its arguments land in once
// that schema has blessed them.
type decisionsArgs struct {
	Repo      string `json:"repo,omitempty"`
	CaseID    string `json:"case_id,omitempty"`
	Since     string `json:"since,omitempty"`
	Until     string `json:"until,omitempty"`
	SettledBy string `json:"settled_by,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	Limit     int    `json:"limit,omitempty"`
	Offset    int    `json:"offset,omitempty"`
}

// decisionsInputSchema is hud_decisions' input schema: contracts/mcp.md's
// Tool Definition made concrete. The eight properties map 1:1 onto the
// ListDecisions RPC's request fields — same names, same enums
// (settled_by owner|council|rule, outcome unknown|check_passed, the hub's
// own constants), same bounds (limit 1..1000 with the hub's default page
// at 100, offset from 0) — none required, and additionalProperties: false
// refusing an argument nobody accepts, the way every tool here does. The
// SDK validates arguments against it before the handler runs, so a
// malformed ask is answered as a tool error and never becomes a hub call.
const decisionsInputSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "repo":       {"type": "string", "description": "only entries from this owner/name"},
    "case_id":    {"type": "string", "description": "only this case, as hud_cases lists it (kind|owner/name|check)"},
    "since":      {"type": "string", "description": "inclusive lower bound on decided_at: a duration back from now (7d, 24h), an RFC3339 time (2026-01-02T09:30:00Z), or a bare date (2026-01-02, UTC midnight); unset: 180d ago"},
    "until":      {"type": "string", "description": "inclusive upper bound on decided_at, same forms as since; unset: now"},
    "settled_by": {"type": "string", "enum": ["owner", "council", "rule"], "description": "only entries settled by the owner, the council or a rule"},
    "outcome":    {"type": "string", "enum": ["unknown", "check_passed"], "description": "only entries with this outcome"},
    "limit":      {"type": "integer", "minimum": 1, "maximum": 1000, "description": "how many entries one page carries; unset: 100"},
    "offset":     {"type": "integer", "minimum": 0, "description": "how many matched entries the page skips first"}
  }
}`

// caseActionArgs is what both case-action tools take
// (contracts/mcp-tools.md): the case hud_cases lists, and which of its
// decision's actions. Both are required, as the contract's input schema
// has them — the pair the hub's ExecuteCaseAction and CancelPendingAction
// each ask for by the same names.
type caseActionArgs struct {
	CaseID      string `json:"case_id" jsonschema:"the case's id, as hud_cases lists it (e.g. shared_failure|owner/repo|check)"`
	ActionIndex int    `json:"action_index" jsonschema:"which of the case's decision.actions, 0-based, in the order hud_cases lists them"`
}

// caseActionOut is what both answer with (data-model.md,
// ExecutionResult): the result a person reads and the status a caller
// branches on — ok, pending_undo, superseded, cancelled, error — the
// hub's answer passed on whole, since sanitization is the hub's by
// FR-017 and the tool decides nothing.
type caseActionOut struct {
	Result string                   `json:"result"`
	Status dispatch.ExecutionStatus `json:"status"`
}

type workspacesArgs struct {
	Machine string `json:"machine,omitempty" jsonschema:"only this machine's checkouts"`
	All     bool   `json:"all,omitempty" jsonschema:"every checkout, not only those with a problem or leftovers"`
}

type taskArgs struct {
	Ref  string `json:"ref" jsonschema:"the item: owner/repo#N or its URL"`
	Task string `json:"task,omitempty" jsonschema:"the task (issue, review, ci, feedback, rebase, …; issue@claude runs Claude Code where it is set up); default: the one hud_choices suggests"`
}

type unqueueArgs struct {
	Ref  string `json:"ref" jsonschema:"the item: owner/repo#N or its URL"`
	Task string `json:"task" jsonschema:"the queued task"`
}

type queuedOut struct {
	Ref      string `json:"ref"`
	Task     string `json:"task"`
	Position int    `json:"position"`
}

type rolloutArgs struct {
	All bool `json:"all,omitempty" jsonschema:"every toolkit rollout the hub keeps, not only those worth a look and the newest few finished"`
}

type rolloutControlArgs struct {
	Action string `json:"action" jsonschema:"pause, resume, apply-now (take the next step now instead of at the next poll), skip-wait (stop waiting for a draining machine's agents to exit), retry, retry-held (let held machines' changes through once their person moved them by hand), or cancel"`
	ID     string `json:"id,omitempty" jsonschema:"a toolkit rollout's ID (tool@version) for retry or cancel; leave it out for the fleet rollout"`
}

type doneOut struct {
	Done string `json:"done"`
}

// epicEnrollArgs is what hud_epic_enroll takes (#916): the epic, as
// `gh-hud epic` takes it — owner/repo#N or its GitHub issue or PR URL.
type epicEnrollArgs struct {
	Ref string `json:"ref" jsonschema:"the epic: owner/repo#N or its issue URL"`
}

// enrollOut is hud_epic_enroll's one answer shape, the same for a new
// and a repeat enrollment (mcp-epic-enroll-FR-005): the canonical ref,
// whether the epic was already enrolled, its current state, the plan id
// and the error detail when either exists, and a human-readable summary.
// plan_id and error are pointers so a missing plan or error reads as
// absent, never as "".
type enrollOut struct {
	Ref             string  `json:"ref"`
	AlreadyEnrolled bool    `json:"already_enrolled"`
	State           string  `json:"state"`
	PlanID          *string `json:"plan_id"`
	Error           *string `json:"error"`
	Message         string  `json:"message"`
}

// --- the server ---

func newMCPServer(lh *lazyHub, readOnly bool) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "gh-hud", Title: "gh-hud hub", Version: version},
		&mcp.ServerOptions{Instructions: mcpInstructions})

	ro := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: new(false)}
	acts := func(destructive bool) *mcp.ToolAnnotations {
		return &mcp.ToolAnnotations{DestructiveHint: new(destructive), OpenWorldHint: new(true)}
	}
	// call runs f with the hub, forgetting the client when the hub is gone.
	call := func(ctx context.Context, timeout time.Duration, f func(context.Context, hubCaller) error) error {
		c, err := lh.get()
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		err = f(ctx, c)
		lh.drop(err)
		return err
	}
	snapshot := func(ctx context.Context) (hub.Snapshot, error) {
		var snap hub.Snapshot
		err := call(ctx, 30*time.Second, func(ctx context.Context, c hubCaller) (err error) {
			snap, err = c.Fetch(ctx)
			return err
		})
		return snap, err
	}

	mcp.AddTool(s, &mcp.Tool{Name: "hud_status", Annotations: ro,
		Description: "The hub's state: machines and their agent slots, live agents, the plan (what starts next and why the rest waits), your queue, enrolled epics, and config warnings."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, statusView, error) {
			snap, err := snapshot(ctx)
			if err != nil {
				return nil, statusView{}, err
			}
			return nil, statusOf(snap), nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_attention", Annotations: ro,
		Description: "The dashboard: PRs, issues, CI failures and notifications that need attention, highest first, with each item's pipeline stage and latest agent run. Sections: review (PRs awaiting my review), mine (my PRs), issues, ci, inbox (unread notifications), ready (my PRs waiting only on a maintainer), queue (PRs ready for an agent review), fleet (machines past a patch threshold, and a stopped fleet rollout), releases (release runs waiting on Jay's deployment review that gh-hud didn't approve, with why; only Jay approves or rejects them)."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in attentionArgs) (*mcp.CallToolResult, attentionOut, error) {
			fleetOnly := strings.EqualFold(strings.TrimSpace(in.Section), "fleet")
			releasesOnly := strings.EqualFold(strings.TrimSpace(in.Section), "releases")
			var cat model.Cats
			if !fleetOnly && !releasesOnly {
				c, err := sectionCat(in.Section)
				if err != nil {
					return nil, attentionOut{}, err
				}
				cat = c
			}
			snap, err := snapshot(ctx)
			if err != nil {
				return nil, attentionOut{}, err
			}
			if fleetOnly {
				return nil, attentionOut{FetchedAt: snap.FetchedAt, Items: []attentionItem{}, Fleet: fleetAttentionOf(snap.Fleet)}, nil
			}
			if releasesOnly {
				return nil, attentionOut{FetchedAt: snap.FetchedAt, Items: []attentionItem{}, Releases: releasesAttentionOf(snap.Releases)}, nil
			}
			out := attentionOf(snap, cat, in.Limit)
			if cat == 0 {
				out.Fleet = fleetAttentionOf(snap.Fleet)
				out.Releases = releasesAttentionOf(snap.Releases)
			}
			return nil, out, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_runs", Annotations: ro,
		Description: "Recent agent runs, newest first: task, item, where it ran, status (running, blocked, ok, failed, left-work, superseded, unknown), the failure reason, what it pushed and what it left behind."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in runsArgs) (*mcp.CallToolResult, runsOut, error) {
			want := ""
			if in.Ref != "" {
				r, err := normalizeRef(in.Ref)
				if err != nil {
					return nil, runsOut{}, err
				}
				want = r
			}
			snap, err := snapshot(ctx)
			if err != nil {
				return nil, runsOut{}, err
			}
			return nil, runsOut{Runs: runsOf(snap.Runs, want, in.Status, in.N)}, nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_run", Annotations: ro,
		Description: "One agent run in full, including the agent's final message (summary)."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in runArg) (*mcp.CallToolResult, runView, error) {
			snap, err := snapshot(ctx)
			if err != nil {
				return nil, runView{}, err
			}
			r, err := findRun(snap.Runs, in.Run)
			if err != nil {
				return nil, runView{}, err
			}
			return nil, runOf(r), nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_transcript", Annotations: ro,
		Description: "A run's conversation: the agent's messages and tool calls (failed ones marked)."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in transcriptArgs) (*mcp.CallToolResult, transcriptOut, error) {
			var out transcriptOut
			err := call(ctx, time.Minute, func(ctx context.Context, c hubCaller) error {
				snap, err := c.Fetch(ctx)
				if err != nil {
					return err
				}
				r, err := findRun(snap.Runs, in.Run)
				if err != nil {
					return err
				}
				tr, err := c.Transcript(ctx, r.ID, in.Last)
				out = transcriptOut{Run: runOf(r), Tr: tr}
				return err
			})
			return nil, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_pane", Annotations: ro,
		Description: "The screen of a live run's terminal pane: what the agent shows right now."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in paneArgs) (*mcp.CallToolResult, textOut, error) {
			lines := in.Lines
			if lines <= 0 {
				lines = 60
			}
			var out textOut
			err := call(ctx, 30*time.Second, func(ctx context.Context, c hubCaller) error {
				snap, err := c.Fetch(ctx)
				if err != nil {
					return err
				}
				r, err := findRun(snap.Runs, in.Run)
				if err != nil {
					return err
				}
				text, err := c.ReadPane(ctx, r.ID, r.SessionID, lines)
				out = textOut{Run: r.ID, Text: text}
				return err
			})
			return nil, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_choices", Annotations: ro,
		Description: "The agent tasks that can run on an item now, where each would run, and which one is suggested; or why nothing can. comments lists the comment commands (such as fullsend's /fs-* and /ok-to-test) that apply, with the ones the item's state calls for marked suggested. Only Jay posts those (they speak for him): suggest one to him rather than asking for a tool."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in refArg) (*mcp.CallToolResult, choicesView, error) {
			var out choicesView
			err := call(ctx, time.Minute, func(ctx context.Context, c hubCaller) error {
				it, cs, why, err := c.ItemChoices(ctx, in.Ref)
				out = choicesOf(it, cs, why)
				if err != nil {
					return err
				}
				if _, comments, err := c.CommentChoices(ctx, it.URL); err == nil {
					out.Comments = commentsOf(comments)
				}
				return nil
			})
			return nil, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_cases", Annotations: ro,
		Description: "Open supervisor cases: situations the rules can't settle (a check failing on main or across several PRs, review replies), with the live decision — summary, options, and the executable actions it may carry, each with kind, label and the parameters to run it — whether a supervisor run is looking, and any proposal waiting for Jay's approval. When a decision has actions, hud_case_action runs one by the case's id and its 0-based index in the list here; hud_cancel_action stops one while its undo window is open."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, casesOut, error) {
			snap, err := snapshot(ctx)
			if err != nil {
				return nil, casesOut{}, err
			}
			cs := snap.Cases
			if cs == nil {
				cs = []dispatch.Case{}
			}
			return nil, casesOut{Cases: cs}, nil
		})

	// hud_decisions is the history hud_cases leaves behind (specs/258,
	// FR-012): registered by addDecisionsTool below, read-only and
	// mapping 1:1 onto the hub's ListDecisions RPC. Nothing it answers
	// writes: a log entry is settled by the owner, a rule or the
	// council — never by a tool.
	addDecisionsTool(s, ro, call)

	mcp.AddTool(s, &mcp.Tool{Name: "hud_workspaces", Annotations: ro,
		Description: "The fleet's checkouts with a problem or leftovers (dirty files, local-only branches, stashes, unreadable, behind upstream, index health) and each one's last run; all=true for every checkout."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in workspacesArgs) (*mcp.CallToolResult, workspacesView, error) {
			snap, err := snapshot(ctx)
			if err != nil {
				return nil, workspacesView{}, err
			}
			return nil, workspacesOf(snap, in.Machine, !in.All), nil
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_rollout", Annotations: ro,
		Description: "How far the rollouts have got. fleet: the dotfiles commit rolling out across the machines, one at a time (each drains its agents, applies, verifies), with what it rolls out (rolling: the commit range, an agent's summary of it once ready, and its commits), its state (rolling, paused, blocked on CI, failed, waiting on CI, done), how many machines are on it, and each machine's step and, while it drains, why it has to. toolkit: tool releases on their way out (pin PR, fleet, scaffold PRs to the repos), with what waits on Jay: those running, proposed, failed or with a repo still open, and the newest few finished (all=true for every one the hub keeps). Poll it to follow a release out."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in rolloutArgs) (*mcp.CallToolResult, rolloutView, error) {
			snap, err := snapshot(ctx)
			if err != nil {
				return nil, rolloutView{}, err
			}
			return nil, rolloutOf(snap, in.All), nil
		})

	if readOnly {
		return s
	}

	mcp.AddTool(s, &mcp.Tool{Name: "hud_rollout_control", Annotations: acts(false),
		Description: "Steer a rollout, as the F and T panes do. Fleet rollout (no id): pause stops machines starting their next step (one mid-step finishes it); resume; apply-now takes the next step without waiting for the poll; skip-wait lets a draining machine apply with its agents still running (they are interrupted); retry sets failed machines back to pending and resumes; retry-held lets held machines' changes through once their person moved them by hand (the fleet view's second r press). Toolkit rollout (id tool@version): retry a failed or cancelled one, or cancel a running one. Check hud_rollout before and after. Starting a toolkit rollout or declining a proposed one stays with Jay."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in rolloutControlArgs) (*mcp.CallToolResult, doneOut, error) {
			var msg string
			err := call(ctx, 30*time.Second, func(ctx context.Context, c hubCaller) (err error) {
				msg, err = rolloutControl(ctx, c, in.Action, in.ID)
				return err
			})
			return nil, doneOut{Done: msg}, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_refresh", Annotations: acts(false),
		Description: "Ask the hub to refresh from GitHub now instead of waiting for its next poll."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ noArgs) (*mcp.CallToolResult, doneOut, error) {
			err := call(ctx, 30*time.Second, func(ctx context.Context, c hubCaller) error { return c.Refresh(ctx) })
			return nil, doneOut{Done: "refresh started"}, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_dispatch", Annotations: acts(false),
		Description: "Start an agent task on an item, as pressing `a` on the dashboard does. The agent works in a checkout of the repo and may push to the PR. Check hud_choices first; task defaults to the suggested one. The hub answers once it has the request and does the starting: it tries at once, then every minute, until the task starts or an hour has passed. Meanwhile the task waits first in hud_status's queue with why it hasn't started (hud_queue_remove stops it); once started, the run shows in hud_runs."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in taskArgs) (*mcp.CallToolResult, startingView, error) {
			var out startingView
			err := call(ctx, 2*time.Minute, func(ctx context.Context, c hubCaller) error {
				it, cs, why, err := c.ItemChoices(ctx, in.Ref)
				if err != nil {
					return err
				}
				pick, err := pickTask(choicesOf(it, cs, why), in.Task)
				if err != nil {
					return err
				}
				until, err := c.Start(ctx, dispatch.Task(pick.Task), it.URL)
				out = startingOf(pick.Task, it.Ref(), until)
				return err
			})
			return nil, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_queue_add", Annotations: acts(false),
		Description: "Put an agent task on an item at the end of Jay's queue; it starts when a slot frees. Task defaults to the suggested one."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in taskArgs) (*mcp.CallToolResult, queuedOut, error) {
			var out queuedOut
			err := call(ctx, time.Minute, func(ctx context.Context, c hubCaller) error {
				it, cs, why, err := c.ItemChoices(ctx, in.Ref)
				if err != nil {
					return err
				}
				t := in.Task
				if t == "" {
					pick, err := pickTask(choicesOf(it, cs, why), "")
					if err != nil {
						return err
					}
					t = pick.Task
				}
				at, err := c.Enqueue(ctx, dispatch.Task(t), it.URL)
				out = queuedOut{Ref: it.Ref(), Task: t, Position: at}
				return err
			})
			return nil, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_queue_remove", Annotations: acts(true),
		Description: "Take a task off Jay's queue."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in unqueueArgs) (*mcp.CallToolResult, doneOut, error) {
			ref, err := normalizeRef(in.Ref)
			if err != nil {
				return nil, doneOut{}, err
			}
			if in.Task == "" {
				return nil, doneOut{}, errors.New("task is required")
			}
			err = call(ctx, 30*time.Second, func(ctx context.Context, c hubCaller) error {
				return c.Unqueue(ctx, dispatch.Task(in.Task), ref)
			})
			return nil, doneOut{Done: in.Task + " on " + ref + " taken off the queue"}, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_cancel_run", Annotations: acts(true),
		Description: "Stop a running agent run. Its checkout is inspected as for any finished run; nothing it left is discarded."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in runArg) (*mcp.CallToolResult, doneOut, error) {
			var id string
			err := call(ctx, time.Minute, func(ctx context.Context, c hubCaller) error {
				snap, err := c.Fetch(ctx)
				if err != nil {
					return err
				}
				r, err := findRun(snap.Runs, in.Run)
				if err != nil {
					return err
				}
				id = r.ID
				return c.CancelRun(ctx, r.ID)
			})
			return nil, doneOut{Done: "cancelled run " + id}, err
		})

	// hud_reinspect_run re-checks a finished run's checkout; registered
	// by addReinspectRunTool below, alongside the tools that read what a
	// run left behind.
	addReinspectRunTool(s, acts, call)

	// hud_epic_enroll is the MCP analogue of `gh-hud epic <url>` (#916):
	// the dispatcher owns enrollment — duplicate checks, the follower
	// guard, state transitions — and the tool validates the ask, forwards
	// the canonical ref, and resolves the answer. The hub's duplicate
	// refusal ("… is already enrolled") is success here with
	// already_enrolled set (mcp-epic-enroll-FR-002); every other refusal
	// comes back as a tool error naming the ref
	// (mcp-epic-enroll-FR-004). The state is read once from the snapshot
	// the enrollment just published, never by waiting on the supervisor;
	// a state that can't be read is an error, not a partial answer
	// (mcp-epic-enroll-FR-005).
	mcp.AddTool(s, &mcp.Tool{Name: "hud_epic_enroll", Annotations: acts(false),
		Description: "Enroll a GitHub issue as an epic, as `gh-hud epic <url>` does: owner/repo#N or its issue or PR URL. Enrolling only starts planning — the hub reads the issue and grows a plan over the next few minutes; this answers the epic's state now, and hud_status carries it after. Enrolling an already-enrolled epic changes nothing (already_enrolled says so). Approving the plan and clearing its gates stay with Jay: there is no MCP tool for either; tell him and leave them to him."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in epicEnrollArgs) (*mcp.CallToolResult, enrollOut, error) {
			target, err := enrollTarget(in.Ref)
			if err != nil {
				return nil, enrollOut{}, err
			}
			var out enrollOut
			err = call(ctx, 30*time.Second, func(ctx context.Context, c hubCaller) error {
				if _, err := c.EnrollEpic(ctx, target); err != nil {
					if !strings.Contains(err.Error(), "is already enrolled") {
						return fmt.Errorf("enrolling %s: %w", target, err)
					}
					out.AlreadyEnrolled = true
				}
				snap, ferr := c.Fetch(ctx)
				if ferr != nil {
					return fmt.Errorf("%s: the enrollment succeeded but its state could not be read: %w", target, ferr)
				}
				i := slices.IndexFunc(snap.Epics, func(e epic.Epic) bool { return e.Ref == target })
				if i < 0 {
					return fmt.Errorf("%s: the enrollment succeeded but its state could not be read: the hub's snapshot doesn't list it", target)
				}
				out = enrollState(target, out.AlreadyEnrolled, snap.Epics[i])
				return nil
			})
			return nil, out, err
		})

	// caseAction is both case-action tools' shared delegation (FR-013,
	// contracts/mcp-tools.md): the ask is validated once — the two
	// contracts are one — then run on the hub, and the hub's result and
	// status come back whole. A refusal is wrapped with the pair the
	// model asked for, so even "unknown case" names its case.
	caseAction := func(ctx context.Context, in caseActionArgs, run func(context.Context, hubCaller) (*dispatch.ExecutionResult, error)) (caseActionOut, error) {
		if err := checkCaseActionArgs(in); err != nil {
			return caseActionOut{}, err
		}
		var out caseActionOut
		err := call(ctx, 30*time.Second, func(ctx context.Context, c hubCaller) error {
			res, err := run(ctx, c)
			if err != nil {
				return err
			}
			out = caseActionOut{Result: res.Result, Status: res.Status}
			return nil
		})
		if err != nil {
			return caseActionOut{}, fmt.Errorf("case %s, action %d: %w", in.CaseID, in.ActionIndex, err)
		}
		return out, nil
	}

	// The pair speaks for the owner's own tap (FR-009, FR-018: the hub
	// refuses anything but the owner either way), so neither is marked
	// destructive — no more than hud_dispatch is, which starts the same
	// pushes — and the cancel least of all: it is the undo affordance
	// itself, and a destructive hint would put friction on the one call
	// that exists to be quick (FR-010).
	mcp.AddTool(s, &mcp.Tool{Name: "hud_case_action", Annotations: acts(false),
		Description: "Run one executable action on a supervisor case, as its dashboard chips and keybinds do. hud_cases lists each decision's actions in order with kind, label and parameters (rerun_workflow, rerun_check, reinspect, post_comment, noop_push, dispatch); pass the case's id and the action's 0-based index from that list. Immediate kinds answer ok once run; noop_push and dispatch open a ~5 s undo window and answer pending_undo — call hud_cancel_action before it closes — and answer superseded instead when the case moved on first. An error status means the attempt failed; result says what the hub made of it."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in caseActionArgs) (*mcp.CallToolResult, caseActionOut, error) {
			out, err := caseAction(ctx, in, func(ctx context.Context, c hubCaller) (*dispatch.ExecutionResult, error) {
				return c.ExecuteCaseAction(ctx, in.CaseID, in.ActionIndex)
			})
			return nil, out, err
		})

	mcp.AddTool(s, &mcp.Tool{Name: "hud_cancel_action", Annotations: acts(false),
		Description: "Stop a supervisor case action while its ~5 s undo window is open — the one hud_case_action answered pending_undo with. Pass the same case_id and action_index. Answers cancelled, nothing side-effecting, or a result saying why nothing stood to stop (the window had already closed, or none was ever open on that pair). Once a window has closed and committed, there is no undo."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in caseActionArgs) (*mcp.CallToolResult, caseActionOut, error) {
			out, err := caseAction(ctx, in, func(ctx context.Context, c hubCaller) (*dispatch.ExecutionResult, error) {
				return c.CancelPendingAction(ctx, in.CaseID, in.ActionIndex)
			})
			return nil, out, err
		})

	return s
}

// hubCall runs f with the hub, forgetting the client when the hub is
// gone — newMCPServer's call closure as a type, so a tool registration
// lifted out of it takes the same hub access the inline handlers have.
type hubCall func(ctx context.Context, timeout time.Duration, f func(context.Context, hubCaller) error) error

// addDecisionsTool registers hud_decisions, the history hud_cases leaves
// behind (specs/258, FR-012): every case the supervisor settled, durable
// past case close and hub restart — read-only like the reads around it,
// and mapping 1:1 onto the hub's ListDecisions RPC: the eight filter
// terms decisionsInputSchema fixes cross as one Filter, the hub's
// validate stays the gate, and the page answers as the envelope
// decisionsEnvelope builds. Nothing here writes: a log entry is settled
// by the owner, a rule or the council — never by a tool.
func addDecisionsTool(s *mcp.Server, ro *mcp.ToolAnnotations, call hubCall) {
	mcp.AddTool(s, &mcp.Tool{Name: "hud_decisions", Annotations: ro,
		Description: "The durable decision log: every case the supervisor settled — approved or rejected by Jay, applied by a rule or the council, or overridden with a different choice — with the case's facts as they stood, the proposal as emitted, what was applied, and what came of it once observable. Newest first, kept 180 days. Filters: repo, case_id (kind|owner/name|check), since/until as inclusive bounds on decided_at (a duration back from now like 7d, an RFC3339 time, or a bare date), settled_by (owner|council|rule), outcome (unknown|check_passed), then limit (1..1000, default 100) and offset to page. Answers {entries, total, warnings}; a filter that matches nothing answers entries: [] with no error. Read-only.",
		InputSchema: json.RawMessage(decisionsInputSchema)},
		func(ctx context.Context, _ *mcp.CallToolRequest, in decisionsArgs) (*mcp.CallToolResult, decisionsView, error) {
			// since and until name moments as strings, so they are
			// parsed here — before any dial — against the one now, in
			// the forms the CLI takes (parseDecisionBound); a malformed
			// bound is answered as a tool error that names it.
			now := time.Now()
			since, err := parseDecisionBound("since", in.Since, now)
			if err != nil {
				return nil, decisionsView{}, err
			}
			until, err := parseDecisionBound("until", in.Until, now)
			if err != nil {
				return nil, decisionsView{}, err
			}
			filter := dispatch.Filter{
				Repo:      strings.TrimSpace(in.Repo),
				CaseID:    strings.TrimSpace(in.CaseID),
				Since:     since,
				Until:     until,
				SettledBy: in.SettledBy,
				Outcome:   in.Outcome,
				Limit:     in.Limit,
				Offset:    in.Offset,
			}
			var page dispatch.DecisionLogPage
			err = call(ctx, 30*time.Second, func(ctx context.Context, c hubCaller) error {
				var err error
				page, err = c.ListDecisions(ctx, filter)
				return err
			})
			if err != nil {
				return nil, decisionsView{}, err
			}
			return nil, decisionsEnvelope(page), nil
		})
}

// addReinspectRunTool registers hud_reinspect_run: a finished run's
// checkout re-checked after its leftovers were committed, pushed or
// discarded, so the checkout takes work again.
func addReinspectRunTool(s *mcp.Server, acts func(destructive bool) *mcp.ToolAnnotations, call hubCall) {
	mcp.AddTool(s, &mcp.Tool{Name: "hud_reinspect_run", Annotations: acts(false),
		Description: "Re-check a finished run's checkout, after its leftovers were committed, pushed or discarded, so the checkout takes work again."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in runArg) (*mcp.CallToolResult, runView, error) {
			var out runView
			err := call(ctx, 2*time.Minute, func(ctx context.Context, c hubCaller) error {
				snap, err := c.Fetch(ctx)
				if err != nil {
					return err
				}
				r, err := findRun(snap.Runs, in.Run)
				if err != nil {
					return err
				}
				nr, err := c.Reinspect(ctx, r.ID)
				out = runOf(nr)
				return err
			})
			return nil, out, err
		})
}

// checkCaseActionArgs holds the input floor both case-action tools share
// (contracts/mcp-tools.md): the case id meets FR-006's bounds, and the
// index is 0-based. Both are checked before any lookup — the dispatcher
// owns the same checks for every surface (dispatch.CheckCaseID, so the
// bound has one home; the hub runs it again), and this is the tool's own
// answer for the ask that shouldn't even become a hub call.
func checkCaseActionArgs(in caseActionArgs) error {
	if err := dispatch.CheckCaseID(in.CaseID); err != nil {
		return err
	}
	if in.ActionIndex < 0 {
		return fmt.Errorf("action_index must be 0-based (hud_cases lists the case's actions in order); got %d", in.ActionIndex)
	}
	return nil
}

// maxEpicRef is the longest ref hud_epic_enroll takes, mirroring the
// case-action bound (specs/001-supervisor-case-actions): a ref past it
// is junk, not an epic, and refusing it here keeps it from ever
// becoming a hub call.
const maxEpicRef = 512

// enrollTarget validates hud_epic_enroll's ref and answers the canonical
// owner/repo#N the hub takes. The bounds — non-empty, at most maxEpicRef
// characters, no control characters — run before any parsing, so the
// error names the defect rather than the parser's complaint, and all of
// it runs before any hub call (mcp-epic-enroll-FR-003). epic.ParseRef is
// the same parser `gh-hud epic` and the dispatcher's EnrollEpic rely on;
// its full-match rule already refuses other hosts, embedded credentials
// and trailing junk, so what's left is canonical.
func enrollTarget(ref string) (string, error) {
	switch {
	case ref == "":
		return "", errors.New("ref is empty: pass owner/repo#N or its issue URL")
	case utf8.RuneCountInString(ref) > maxEpicRef:
		return "", fmt.Errorf("ref is %d characters long; the bound is %d", utf8.RuneCountInString(ref), maxEpicRef)
	case strings.ContainsFunc(ref, unicode.IsControl):
		return "", errors.New("ref has control characters in it")
	}
	repo, num, ok := epic.ParseRef(ref)
	if !ok {
		return "", fmt.Errorf("%q isn't owner/repo#N or an issue URL", ref)
	}
	return epic.Ref(repo, num), nil
}

// enrollState resolves hud_epic_enroll's answer from the epic the
// snapshot carries (mcp-epic-enroll-FR-005): state and plan id as they
// are, the error detail when the epic's state is error, and the summary
// a person reads. The tool never waits for the supervisor to finish
// planning; callers poll hud_status for the plan.
func enrollState(ref string, already bool, e epic.Epic) enrollOut {
	out := enrollOut{Ref: ref, AlreadyEnrolled: already, State: string(e.State)}
	if e.Plan != nil && e.Plan.ID != "" {
		id := e.Plan.ID
		out.PlanID = &id
	}
	if e.Error != "" {
		why := e.Error
		out.Error = &why
	}
	switch {
	case e.State == epic.StateError:
		// The epic's own reason, where a person reads it
		// (mcp-epic-enroll-FR-004).
		out.Message = ref + "'s last read failed"
		if e.Error != "" {
			out.Message += ": " + e.Error
		}
	case already:
		out.Message = ref + " is already enrolled"
	default:
		out.Message = ref + " enrolled; reading its plan takes a few minutes (hud_status carries the plan once it's ready)"
	}
	return out
}

// sections maps hud_attention's section names to dashboard sections.
var sections = []struct {
	name string
	cat  model.Cats
}{
	{"review", model.CatRQ}, {"mine", model.CatMy}, {"issues", model.CatISS}, {"ci", model.CatCI},
	{"inbox", model.CatNT}, {"ready", model.CatReady}, {"queue", model.CatQueue},
}

func sectionCat(name string) (model.Cats, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == "all" {
		return 0, nil
	}
	var names []string
	for _, s := range sections {
		if s.name == name {
			return s.cat, nil
		}
		names = append(names, s.name)
	}
	return 0, fmt.Errorf("no section %q (want one of %s)", name, strings.Join(names, ", "))
}

func sectionNames(c model.Cats) []string {
	out := []string{}
	for _, s := range sections {
		if c&s.cat != 0 {
			out = append(out, s.name)
		}
	}
	return out
}

func ciText(s model.CIState) string {
	switch s {
	case model.CIOK:
		return "pass"
	case model.CIPending:
		return "pending"
	case model.CIFail:
		return "fail"
	case model.CINone:
		return "none"
	default:
		return ""
	}
}

// fleetAttentionOf is the fleet's machines that need a look: where the
// rollout failed or is paused, and those past a patch threshold.
func fleetAttentionOf(f *fleet.Snapshot) []fleetAttention {
	if f == nil {
		return nil
	}
	var out []fleetAttention
	byName := map[string]int{}
	add := func(machine, why string) {
		if i, ok := byName[machine]; ok {
			out[i].Why = append(out[i].Why, why)
			return
		}
		byName[machine] = len(out)
		out = append(out, fleetAttention{Machine: machine, Why: []string{why}})
	}
	for _, m := range f.Machines {
		if m.State == fleet.StateFailed {
			why := "fleet rollout failed here"
			if m.LastErr != "" {
				why += ": " + firstLine(m.LastErr)
			}
			add(m.Name, why)
		}
		for _, c := range m.Patch.Concerns {
			add(m.Name, c)
		}
	}
	if f.Paused && f.Failed == "" {
		add("fleet", "fleet rollout paused")
	}
	return out
}

// attentionOf is the dashboard's items in cat (0: all), highest score
// first, at most limit (default 30).
func attentionOf(s hub.Snapshot, cat model.Cats, limit int) attentionOut {
	if limit <= 0 {
		limit = 30
	}
	out := attentionOut{FetchedAt: s.FetchedAt, Items: []attentionItem{}}
	if s.Res == nil {
		out.Errors = []string{"the hub hasn't finished its first fetch"}
		if s.FetchErr != "" {
			out.Errors = []string{s.FetchErr}
		}
		return out
	}
	out.User = s.Res.User
	for _, e := range s.Res.Errors {
		out.Errors = append(out.Errors, fmt.Sprint(e))
	}
	for _, c := range s.Res.CutShort {
		out.CutShort = append(out.CutShort, fmt.Sprint(c))
	}
	latest := map[string]dispatch.Run{}
	for _, r := range s.Runs { // newest first
		if _, ok := latest[r.Ref]; !ok {
			latest[r.Ref] = r
		}
	}
	var items []model.Item
	for _, it := range s.Res.Items {
		if cat == 0 || it.Cats&cat != 0 {
			items = append(items, it)
		}
	}
	slices.SortStableFunc(items, func(a, b model.Item) int { return b.Score() - a.Score() })
	out.Total = len(items)
	for _, it := range items {
		if len(out.Items) == limit {
			break
		}
		ai := attentionItem{Ref: it.Ref(), URL: it.URL, Kind: it.Kind.String(), Title: it.Title,
			Sections: sectionNames(it.Cats), Author: it.Author, Draft: it.Draft, CI: ciText(it.CI),
			Review: strings.TrimSpace(it.Review), Conflict: it.Merge == "⚠️", Threads: it.ThreadOpen,
			WaitingOn: it.WaitingOn, Reasons: it.Reasons, Labels: it.Labels, Updated: it.UpdatedAt, Score: it.Score()}
		if st, ok := s.Stages[it.URL]; ok {
			ai.Stage, ai.StageWhy = string(st.Kind), st.Reason
		}
		if r, ok := latest[ai.Ref]; ok && it.Num > 0 {
			ai.LastRun = &runBrief{ID: r.ID, Task: string(r.Task), Status: string(r.Status), Reason: r.Reason}
		}
		out.Items = append(out.Items, ai)
	}
	return out
}

// runsOf is runs on ref ("" any) in status ("" any), at most n (default
// 20), newest first.
func runsOf(runs []dispatch.Run, ref, status string, n int) []runView {
	if n <= 0 {
		n = 20
	}
	out := []runView{}
	for _, r := range runs {
		if ref != "" && r.Ref != ref || status != "" && string(r.Status) != status {
			continue
		}
		out = append(out, runOf(r))
		if len(out) == n {
			break
		}
	}
	return out
}

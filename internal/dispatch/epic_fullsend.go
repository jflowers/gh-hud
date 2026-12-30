package dispatch

// The fullsend runner for epic pieces (PLAN-fullsend.md, phase 2). In an
// org [epics] runner names "fullsend", a ready piece starts by gh-hud
// posting /fs-code on its issue, as you, instead of an issue agent in a
// checkout. fullsend's code agent writes the PR; fullsend's review and fix
// agents take it from there.
//
//   - The post takes no slot or checkout. max_active, max_runs and the run
//     budget still apply: each post is a run of the piece.
//   - The comment is "/fs-code", a blank line, then the epic's context
//     (its goal, the piece's phase, the rules, and the supervisor's hint on
//     a retry). fullsend reads the command from the comment's first word;
//     its code agent reads every comment on the issue.
//   - The run lasts until a PR closes the issue. fullsend's code agent
//     reports its start and end in a status comment on the issue
//     (fullsend:agent-status); gh-hud reads it after each epic status
//     check. A failure, a success with no PR an hour on, or no status
//     comment at all ends the run, and the piece gets the run report the
//     supervisor reads (epic_report.go), as an agent run's does.
//   - gh-hud's rebase, ci and feedback agents leave a coder-bot PR in such
//     an org alone: fullsend's code agent refuses to push over anyone
//     else's commits, and its fix agent answers its review.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
)

const (
	// fullsendMachine is where a fullsend run "runs", for listings.
	fullsendMachine  = "fullsend"
	fullsendRunsName = "fullsend-runs.json"
	// fullsendRunsCap bounds the runs kept (the newest).
	fullsendRunsCap = 500
	// fullsendStartWait is how long a post waits for the code agent's
	// status comment before the run counts as never started.
	fullsendStartWait = 30 * time.Minute
	// fullsendMaxRun is how long a started run may go without finishing.
	fullsendMaxRun = 4 * time.Hour
	// fullsendPRWait is how long a successful run's PR may take to show.
	fullsendPRWait = time.Hour
	// fullsendContextMax bounds the epic context in the /fs-code comment.
	fullsendContextMax = 8000
	// fullsendCommentsLast is how many of the issue's latest comments a
	// check reads.
	fullsendCommentsLast = 40
)

// fullsendRun is one /fs-code post on a piece: a run by fullsend's code
// agent, as gh-hud follows it.
type fullsendRun struct {
	Epic  string `json:"epic"`
	Piece string `json:"piece"` // owner/repo#N
	// Pipeline is the pipeline that routed the piece here — the label-
	// aware choice the start made — and PipelineReason why it was
	// chosen: "label:<label> → <pipeline>", "org:<org> → <pipeline>" or
	// "default". The run's record names both, like the lean and opencode
	// arms' (lean-epic-runner FR-011). Additive json: a state file from
	// before the fields reads with neither.
	Pipeline       string    `json:"pipeline,omitempty"`
	PipelineReason string    `json:"pipeline_reason,omitempty"`
	Started        time.Time `json:"started"`
	URL            string    `json:"url,omitempty"` // the /fs-code comment
	// Status: running until it ends; then ok, failed or unknown.
	Status   RunStatus  `json:"status"`
	Finished *time.Time `json:"finished,omitempty"`
	// Agent is the code agent's status line, as of the last check.
	Agent string `json:"agent,omitempty"`
	// Succeeded is when the code agent reported success; the run ends when
	// its PR shows, or fullsendPRWait later without one.
	Succeeded *time.Time `json:"succeeded,omitempty"`
	Reason    string     `json:"reason,omitempty"`  // why it failed, or why the outcome is unknown
	Summary   string     `json:"summary,omitempty"` // fullsend's last comment on the issue since the post
	PR        int        `json:"pr,omitempty"`      // the PR that ended it
	// AssignedPR is the piece's PR gh-hud last assigned to you, or left
	// alone as not fullsend's (assign.go): each PR is handled once.
	AssignedPR int `json:"assigned_pr,omitempty"`
	// AssignTries counts the checks in a row GitHub refused to assign the
	// piece's PR (assign.go).
	AssignTries int `json:"assign_tries,omitempty"`
}

func (f fullsendRun) live() bool { return f.Status == RunRunning }

// record is the run as a dispatch record, for the epic's run counts and
// reports. It's never stored with the records; the epic, the pipeline
// and its reason come from the run itself — the fields tagRun sets on a
// stored record (lean-epic-runner FR-011).
func (f fullsendRun) record() Record {
	repo, num, _ := epic.ParseRef(f.Piece)
	r := Record{Task: TaskIssue, Ref: f.Piece, Repo: repo, Num: num, Machine: fullsendMachine,
		PaneID: f.Piece, Runner: fullsendMachine, StartedAt: f.Started, Auto: true,
		Epic: f.Epic, Pipeline: f.Pipeline, PipelineReason: f.PipelineReason,
		FinishedAt: f.Finished, FailReason: f.Reason, Summary: f.Summary}
	switch f.Status {
	case RunOK:
		r.ExitCode = new(int)
	case RunFailed:
		one := 1
		r.ExitCode = &one
	}
	return r
}

// run is the run as the epic rows and the Runs listing count it, with
// the epic, the pipeline and its reason the record carries
// (lean-epic-runner FR-011).
func (f fullsendRun) run() Run {
	rec := f.record()
	st := runStatus(rec, f.live(), false)
	return Run{ID: runID(rec), Task: TaskIssue, Ref: f.Piece, Repo: rec.Repo, Num: rec.Num,
		Machine: fullsendMachine, Status: st, Auto: true, StartedAt: f.Started, FinishedAt: f.Finished,
		Epic: f.Epic, Pipeline: f.Pipeline, PipelineReason: f.PipelineReason,
		Reason: f.Reason, Summary: f.Summary}
}

// pieceRunner is who works pieces in repo by the org's choice alone —
// the epic's labels aren't in play. Only fullsendOwnsPR still uses it,
// as the fallback for a PR no approved epic answers to; a piece's own
// gates and start are label-aware (epic-pipeline-routing FR-006).
func (d *Dispatcher) pieceRunner(repo string) string {
	return d.o().Epics.PieceRunner(repo)
}

// fullsendRuns are the fullsend runs as Runs, newest first.
func (d *Dispatcher) fullsendRuns() []Run {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]Run, 0, len(d.fullsend))
	for i := len(d.fullsend) - 1; i >= 0; i-- {
		out = append(out, d.fullsend[i].run())
	}
	return out
}

// withFullsendRuns adds the fullsend runs to runs, newest first.
func (d *Dispatcher) withFullsendRuns(runs []Run) []Run {
	fs := d.fullsendRuns()
	if len(fs) == 0 {
		return runs
	}
	out := append(slices.Clone(runs), fs...)
	slices.SortStableFunc(out, func(a, b Run) int { return b.StartedAt.Compare(a.StartedAt) })
	return out
}

// startFullsendPiece posts /fs-code, with the epic's context, on a piece's
// issue and records the run, tagged with the epic, the pipeline that
// routed it here and why it was chosen — like every piece start
// (lean-epic-runner FR-011). The post is a comment command in History.
func (d *Dispatcher) startFullsendPiece(ctx context.Context, e epic.Epic, n epic.Node, it model.Item, pipeline, reason string) (Record, error) {
	body := "/fs-code\n\n" + fullsendContext(e, n)
	now := time.Now()
	url, err := d.addComment(ctx, it, body)
	ev := CommentEvent{Name: "fs-code", Ref: it.Ref(), Text: body, URL: url, At: now, Epic: e.Ref}
	if err != nil {
		ev.Err = err.Error()
	} else if aerr := d.assignItem(ctx, it); aerr != nil {
		ev.AssignErr = clip(aerr.Error(), 200) // History keeps it; the note says it once
	}
	d.recordCommentEvent(ev)
	if err != nil {
		return Record{}, fmt.Errorf("post /fs-code on %s: %w", it.Ref(), err)
	}
	f := fullsendRun{Epic: e.Ref, Piece: it.Ref(), Started: now, URL: url, Status: RunRunning,
		Pipeline: pipeline, PipelineReason: reason}
	d.mu.Lock()
	if ev.AssignErr != "" {
		d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: posted /fs-code on %s but couldn't assign it to you: %s", e.Ref, it.Ref(), ev.AssignErr))
	}
	d.fullsend = append(d.fullsend, f)
	d.saveFullsendLocked()
	d.mu.Unlock()
	return f.record(), nil
}

// fullsendContext is the epic's context for fullsend's code agent: what
// the piece is part of, and what it must respect.
func fullsendContext(e epic.Epic, n epic.Node) string {
	f := pieceContext(e, n)
	var b strings.Builder
	fmt.Fprintf(&b, "This issue is a piece of epic %s (%s)", f.epic, f.title)
	if f.phase != "" {
		fmt.Fprintf(&b, ", %s", f.phase)
	}
	b.WriteString(". Do only this issue; the epic's other pieces are separate issues.\n")
	if f.retry {
		fmt.Fprintf(&b, "\nA previous run ended without a PR. %s", f.retryWhy+".")
		if f.hint != "" {
			fmt.Fprintf(&b, " This time: %s", f.hint+".")
		}
		b.WriteString("\n")
	}
	if len(f.rules) > 0 {
		b.WriteString("\nThe epic's rules, which this change must respect:\n")
		for _, r := range f.rawRules {
			b.WriteString("- " + r + "\n")
		}
	}
	s := b.String()
	if len(s) > fullsendContextMax {
		s = strings.TrimSpace(s[:fullsendContextMax]) + "\n[… cut]\n"
	}
	return s + "\n<sub>Posted automatically: this epic's pieces run through fullsend.</sub>\n"
}

// ---------------------------------------------------------------------------
// following a run

// issueComment is a comment on a piece's issue, as a check reads it.
type issueComment struct {
	Author  string
	Bot     bool
	Body    string
	Created time.Time
	Updated time.Time
}

const (
	fsStatusMarker   = "<!-- fullsend:agent-status:"
	fsTerminalMarker = "<!-- fullsend:status:terminal -->"
)

// codeStatus is the code agent's status comment on the issue since the run
// started (the newest), if any: its visible line, and whether it's final
// and a success.
func codeStatus(cs []issueComment, since time.Time) (line string, final, ok, found bool) {
	for i := len(cs) - 1; i >= 0; i-- {
		c := cs[i]
		if !c.Bot || c.Created.Before(since.Add(-time.Minute)) || !strings.Contains(c.Body, fsStatusMarker) {
			continue
		}
		l := statusLine(c.Body)
		// "🤖 Code · Started …", "🤖 Finished Code · ✅ Success · …", or an
		// interrupted run's "🤖 Code · ❌ Terminated · …".
		if !strings.HasPrefix(l, "🤖 Code ·") && !strings.HasPrefix(l, "🤖 Finished Code ·") {
			continue
		}
		final = strings.Contains(c.Body, fsTerminalMarker)
		return l, final, final && strings.Contains(l, "✅"), true
	}
	return "", false, false, false
}

// statusLine is the visible line of a status comment.
func statusLine(body string) string {
	for l := range strings.SplitSeq(body, "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "🤖") {
			return l
		}
	}
	return ""
}

// fullsendSummary is fullsend's newest comment on the issue since the run
// started that isn't a status comment: its no-PR or failure notice.
func fullsendSummary(cs []issueComment, since time.Time) string {
	for i := len(cs) - 1; i >= 0; i-- {
		c := cs[i]
		if c.Bot && !c.Created.Before(since) && !strings.Contains(c.Body, fsStatusMarker) {
			return clipKeep(c.Body, reportSummaryMax)
		}
	}
	return ""
}

// advance moves a live run on from its piece's state and the issue's
// comments. It reports whether the run changed.
func (f *fullsendRun) advance(n epic.Node, cs []issueComment, now time.Time) bool {
	if !f.live() {
		return false
	}
	before := *f
	end := func(st RunStatus, reason string) {
		f.Status, f.Reason, f.Finished = st, reason, &now
		if f.Summary == "" {
			f.Summary = fullsendSummary(cs, f.Started)
		}
	}
	line, final, success, found := codeStatus(cs, f.Started)
	if found {
		f.Agent = line
	}
	switch {
	case n.State == epic.NodeInProgress || n.State == epic.NodeDone:
		f.PR = n.PR
		end(RunOK, "")
	case n.State == epic.NodeDropped:
		end(RunOK, "the issue was closed")
	case found && final && success:
		if f.Succeeded == nil {
			f.Succeeded = &now
		}
		if now.Sub(*f.Succeeded) >= fullsendPRWait {
			end(RunOK, "")
		}
	case found && final:
		end(RunFailed, "fullsend's code agent: "+line)
	case !found && now.Sub(f.Started) >= fullsendStartWait:
		end(RunUnknown, fmt.Sprintf("fullsend's code agent posted no status on the issue in %s after /fs-code (did the workflow run?)", fullsendStartWait))
	case found && now.Sub(f.Started) >= fullsendMaxRun:
		end(RunUnknown, fmt.Sprintf("fullsend's code agent hasn't finished %s after /fs-code: %s", fullsendMaxRun, line))
	}
	return !equalRun(before, *f)
}

func equalRun(a, b fullsendRun) bool {
	ja, _ := json.Marshal(a)
	jb, _ := json.Marshal(b)
	return string(ja) == string(jb)
}

// trackFullsend moves the live fullsend runs on and assigns you the PRs
// they opened. It runs after an epic status check, so the pieces' states
// are fresh.
func (d *Dispatcher) trackFullsend(ctx context.Context) {
	d.advanceFullsend(ctx)
	d.assignFullsendPRs(ctx)
}

// advanceFullsend reads each live fullsend run's issue and moves the run
// on.
func (d *Dispatcher) advanceFullsend(ctx context.Context) {
	d.mu.Lock()
	nodes := map[string]epic.Node{}
	var live []fullsendRun
	for _, f := range d.fullsend {
		if !f.live() {
			continue
		}
		live = append(live, f)
		for _, e := range d.epics {
			if e.Ref != f.Epic || e.Plan == nil {
				continue
			}
			for _, n := range e.Plan.Nodes {
				if n.Ref == f.Piece {
					nodes[f.Piece] = n
				}
			}
		}
	}
	d.mu.Unlock()
	if len(live) == 0 {
		return
	}
	comments := map[string][]issueComment{}
	for _, f := range live {
		if _, done := comments[f.Piece]; done {
			continue
		}
		cs, err := d.issueComments(ctx, f.Piece)
		if err != nil {
			continue // asked again after the next check
		}
		comments[f.Piece] = cs
	}
	now := time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	changed := false
	for i := range d.fullsend {
		f := &d.fullsend[i]
		cs, read := comments[f.Piece]
		n, known := nodes[f.Piece]
		if !f.live() || !read || !known {
			continue
		}
		if f.advance(n, cs, now) {
			changed = true
			if !f.live() && f.Status != RunOK {
				d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: fullsend's run on %s ended without a PR: %s", f.Epic, f.Piece, clip(f.Reason, 200)))
			}
		}
	}
	if changed {
		d.saveFullsendLocked()
	}
}

// issueComments are an issue's latest comments, oldest first.
func (d *Dispatcher) issueComments(ctx context.Context, ref string) ([]issueComment, error) {
	repo, num, ok := epic.ParseRef(ref)
	if !ok {
		return nil, fmt.Errorf("bad ref %q", ref)
	}
	owner, name, _ := strings.Cut(repo, "/")
	q := fmt.Sprintf(`query { repository(owner: %q, name: %q) { issue(number: %d) {
  comments(last: %d) { nodes { author { __typename login } body createdAt updatedAt } } } } }`,
		owner, name, num, fullsendCommentsLast)
	var data struct {
		Repository *struct {
			Issue *struct {
				Comments struct {
					Nodes []struct {
						Author *struct {
							Type  string `json:"__typename"`
							Login string `json:"login"`
						} `json:"author"`
						Body      string    `json:"body"`
						CreatedAt time.Time `json:"createdAt"`
						UpdatedAt time.Time `json:"updatedAt"`
					} `json:"nodes"`
				} `json:"comments"`
			} `json:"issue"`
		} `json:"repository"`
	}
	if err := d.query(ctx, q, &data); err != nil {
		return nil, err
	}
	if data.Repository == nil || data.Repository.Issue == nil {
		return nil, fmt.Errorf("%s isn't an issue GitHub knows", ref)
	}
	var out []issueComment
	for _, c := range data.Repository.Issue.Comments.Nodes {
		ic := issueComment{Body: c.Body, Created: c.CreatedAt, Updated: c.UpdatedAt}
		if c.Author != nil {
			ic.Author, ic.Bot = c.Author.Login, c.Author.Type == "Bot"
		}
		out = append(out, ic)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// coder-bot PRs

// coderBotPR is the cheap front half of fullsendOwnsPR: whether the item
// is a PR fullsend's coder bot wrote. fullsendCasesLocked asks this
// itself — fullsendOwnsPR would re-lock the mu it holds — before its own
// label-aware runner gate.
func coderBotPR(it model.Item) bool {
	return it.Kind == model.KindPR && isLogin(it.Author, fullsendBot(it.Repo, "coder"))
}

// fullsendOwnsPR reports whether fullsend, not gh-hud's agents, keeps a PR
// going: a PR by fullsend's coder bot for a piece whose epic's pipeline
// runs the issue step through fullsend. Its code agent won't push over
// anyone else's commits, and its fix agent answers its review.
//
// The piece's epic resolves that choice label-aware, the same way the
// start did (epic-pipeline-routing FR-006), and fails closed when it
// can't be made. A PR no approved epic answers to — not a piece's PR, or
// its epic mid-reread — falls back to the org's, so a coder-bot PR an
// org-fullsend epic opened stays fullsend's. The cheap checks come
// first: stage asks this of every item, most aren't the bot's.
func (d *Dispatcher) fullsendOwnsPR(it model.Item) bool {
	if !coderBotPR(it) {
		return false
	}
	e, ok := d.piecePR(it)
	if !ok {
		return d.pieceRunner(it.Repo) == config.RunnerFullsend
	}
	return d.pieceRunsFullsend(e, it.Repo)
}

// fullsendOwnsWhy is why such a PR's rebase, ci and feedback steps wait.
const fullsendOwnsWhy = "fullsend's PR: its fix agent answers its review, and gh-hud's agents don't push to it"

// ---------------------------------------------------------------------------
// the runs file

// saveFullsendLocked writes the runs, owner only. mu held.
func (d *Dispatcher) saveFullsendLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if !owner {
		return
	}
	if n := len(d.fullsend); n > fullsendRunsCap {
		d.fullsend = slices.Clone(d.fullsend[n-fullsendRunsCap:])
	}
	data, err := json.MarshalIndent(d.fullsend, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, fullsendRunsName)
	if writeAtomic(path, data) {
		if st, err := os.Stat(path); err == nil {
			d.fullsendMod = st.ModTime()
		}
	}
}

// loadFullsendLocked reads the runs when the file changed since the last
// load or save. mu held.
func (d *Dispatcher) loadFullsendLocked() {
	path := filepath.Join(d.o().StateDir, fullsendRunsName)
	st, err := os.Stat(path)
	if err != nil || st.ModTime().Equal(d.fullsendMod) {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var fs []fullsendRun
	if json.Unmarshal(data, &fs) == nil {
		d.fullsend, d.fullsendMod = fs, st.ModTime()
	}
}

// followFullsend is trackFullsend with its own deadline.
func (d *Dispatcher) followFullsend() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	d.trackFullsend(ctx)
}

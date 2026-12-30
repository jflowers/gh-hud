package ui

// The Plan tab (p): what agents work on next, in the order they start —
// your queue first, then the auto steps due in merge-train order — and
// below that what's running, waiting, stopped and merging. It draws the
// same plan the auto pass walks (dispatch.Plan), so the order shown is the
// order things start.
//
// Above the rows are the open cases (a check failing on several of your
// PRs) with what the supervisor is doing about them, and the enrolled
// epics with their pieces still to do.
//
// Keys: + queues the row's task, J/K move a queued task later/earlier,
// x removes it, a opens the agent menu, enter opens the PR, Y/N approve or
// reject the supervisor's proposal for the selected PR's case, E approves
// the epic plan waiting for approval.

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
)

// plan table column widths (the title column takes the rest)
const (
	plPosW    = 3
	plTaskW   = 9
	plRefW    = 30
	plStatusW = 38
)

// planRows is the current plan, from the hub (nil without dispatch or a
// fetch).
func (m *Model) planRows() []dispatch.PlanRow { return m.plan }

// planStarting counts the rows the next pass tries to start, for the tab.
func (m *Model) planStarting() int {
	n := 0
	for _, r := range m.planRows() {
		if r.Starts() {
			n++
		}
	}
	return n
}

// planGroup is the heading a row sits under.
func planGroup(r dispatch.PlanRow) string {
	if r.Queued > 0 {
		return "your queue"
	}
	switch r.Stage.Kind {
	case dispatch.StageNext:
		return "auto, next"
	case dispatch.StageRunning:
		return "running"
	case dispatch.StageWait:
		return "waiting"
	case dispatch.StageNeedsYou:
		return "needs you"
	case dispatch.StageMerge:
		return "merging"
	}
	return ""
}

// planStatus is a row's status text and color.
func planStatus(r dispatch.PlanRow) (string, lipgloss.Color) {
	if r.Queued > 0 {
		switch {
		case r.Missing:
			return r.Note, cDim
		case r.Stage.Kind == dispatch.StageRunning:
			return r.Note, cDim
		case r.Note == "next free slot", r.Note == "starting":
			return r.Note, cGreen
		default:
			return r.Note, cRed
		}
	}
	if r.Epic != "" && (r.Stage.Kind == dispatch.StageNext || r.Stage.Kind == dispatch.StageRunning) {
		what := map[dispatch.StageKind]string{dispatch.StageNext: "next free slot", dispatch.StageRunning: "running"}[r.Stage.Kind]
		return what + " · epic " + r.Epic, map[dispatch.StageKind]lipgloss.Color{dispatch.StageNext: cGreen, dispatch.StageRunning: cTeal}[r.Stage.Kind]
	}
	switch r.Stage.Kind {
	case dispatch.StageNext:
		return "next free slot", cGreen
	case dispatch.StageRunning:
		return "running", cTeal
	case dispatch.StageWait:
		return r.Stage.Reason, cDim
	case dispatch.StageNeedsYou:
		return r.Stage.Reason, cOrange
	case dispatch.StageMerge:
		if r.Stage.Reason != "" {
			return r.Stage.Reason, cGreen
		}
		return "auto-merge on", cGreen
	}
	return "", cDim
}

// planLine is one line of the plan tab's body: the text it renders, and
// the row it belongs to.
type planLine struct {
	text string
	row  int // -1 for a heading or a filler line
}

// rowPipelineLines is the dim line a plan row's pipeline choice renders
// on, under the row itself (epic-pipeline-routing FR-008): the status
// column is too narrow to hold it, and every piece of a cross-org epic
// carries its own choice, not the epic's. A row that made no choice
// renders no line.
func rowPipelineLines(r dispatch.PlanRow, i, w int) []planLine {
	p := epic.PipelineText(r.Pipeline, r.PipelineReason)
	if p == "" {
		return nil
	}
	return []planLine{{lipgloss.NewStyle().Foreground(cDim).Render(truncatePlain("      "+p, max(w-2, 10))), i}}
}

func (m *Model) planView() string {
	fg := lipgloss.NewStyle().Foreground(cFg)
	dim := lipgloss.NewStyle().Foreground(cDim)
	comment := lipgloss.NewStyle().Foreground(cComment)
	w := m.width
	titleW := w - (2 + plPosW + 1 + plTaskW + 1 + plRefW + 1 + 1 + plStatusW)
	if titleW < 12 {
		titleW = 12
	}

	rows := m.planRows()
	if m.planSel >= len(rows) {
		m.planSel = max(len(rows)-1, 0)
	}

	p := paint{}
	summary := fmt.Sprintf("    %d start next", m.planStarting())
	if u := machineUsageText(p, m.machineUsage); u != "" {
		summary += "  ·  slots " + u
	}
	if m.follower != "" {
		summary += "  ·  read-only"
	}
	lines := []string{m.headerBar(), comment.Render(summary), dim.Render(
		"  " + padPlain("#", plPosW, true) + " " + padPlain("task", plTaskW, false) + " " +
			padPlain("item", plRefW, false) + " " + padPlain("title", titleW, false) + " " + "status")}

	cases := append(m.caseLines(w), m.epicLines(w)...)

	// Lay the rows out with group headings, then scroll to keep the
	// selection in view.
	var body []planLine
	group, pos := "", 0
	for i, r := range rows {
		if g := planGroup(r); g != group {
			group = g
			body = append(body, planLine{dim.Render("  ── " + g + " " + strings.Repeat("─", max(w-8-width(g), 0))), -1})
		}
		num := ""
		if r.Queued > 0 || r.Stage.Kind == dispatch.StageNext {
			pos++
			num = fmt.Sprint(pos)
		}
		status, sc := planStatus(r)
		if r.Rule != "" {
			status += " · " + r.Rule // a label rule's command runs, not the task's
		}
		task := string(r.Task)
		if task == "" {
			task = "—"
		}
		cells := padPlain(num, plPosW, true) + " " + padPlain(task, plTaskW, false) + " " +
			padPlain(planRef(r.Item, plRefW), plRefW, false) + " " +
			padPlain(truncatePlain(r.Item.Title, titleW), titleW, false) + " "
		st := truncatePlain(status, plStatusW)
		marker := "  "
		rowStyle, stStyle := fg, lipgloss.NewStyle().Foreground(sc)
		if r.Stage.Kind == dispatch.StageWait || r.Stage.Kind == dispatch.StageMerge || r.Missing {
			rowStyle = comment
		}
		if i == m.planSel {
			marker = "▶ "
			rowStyle = rowStyle.Background(cSel).Bold(true)
			stStyle = stStyle.Background(cSel)
		}
		body = append(body, planLine{marker + rowStyle.Render(cells) + stStyle.Render(st), i})
		body = append(body, rowPipelineLines(r, i, w)...)
	}
	if len(rows) == 0 {
		body = append(body, planLine{comment.Render("    nothing queued, due, running or waiting"), -1})
	}

	lines = append(lines, cases...)
	avail := max(m.height-len(lines)-1, 1)
	start := 0
	if len(body) > avail {
		selAt := 0
		for j, l := range body {
			if l.row == m.planSel {
				selAt = j
			}
		}
		start = min(max(selAt-avail/2, 0), len(body)-avail)
	}
	for j := start; j < len(body) && j < start+avail; j++ {
		lines = append(lines, body[j].text)
	}
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, m.planFooter())
	return strings.Join(lines, "\n")
}

func (m *Model) planFooter() string {
	if m.statusMsg != "" && time.Since(m.statusAt) < 4*time.Second {
		if m.statusBad() {
			return lipgloss.NewStyle().Foreground(cRed).Render(" ✗ " + m.statusMsg)
		}
		return lipgloss.NewStyle().Foreground(cGreen).Render(" ✓ " + m.statusMsg)
	}
	if rows := m.planRows(); m.planSel < len(rows) && rows[m.planSel].Epic != "" && strings.HasPrefix(rows[m.planSel].Stage.Reason, "gate: ") {
		return chips(m.width, "C", "clear gate", "j/k", "move", "+", "queue", "a", "agent", "enter", "open", "esc", "dashboard")
	}
	if e := m.epicFinished(); e != nil {
		label := "finish epic: post its summary and close it"
		if m.epicFinishArmed == e.Ref && time.Since(m.epicFinishAt) < epicFinishWindow {
			label = "again to post the summary as you and close " + e.Ref
		}
		return chips(m.width, "D", label, "j/k", "move", "+", "queue", "a", "agent", "enter", "open", "esc", "dashboard")
	}
	if m.epicWaiting() != nil {
		return chips(m.width, "E", "approve epic plan", "j/k", "move", "+", "queue", "x", "unqueue",
			"a", "agent", "enter", "open", "esc", "dashboard")
	}
	if m.pendingCount() > 0 {
		return chips(m.width, "Y", "approve", "N", "reject", "j/k", "move", "+", "queue", "x", "unqueue",
			"a", "agent", "enter", "open", "esc", "dashboard")
	}
	return chips(m.width, "j/k", "move", "+", "queue", "J/K", "later/earlier", "x", "unqueue",
		"a", "agent", "enter", "open", "0-9", "tabs", "esc", "dashboard")
}

// planRef fits an item's ref in w columns, shortening the owner to its
// initials before cutting anything, so the number always shows.
func planRef(it model.Item, w int) string {
	ref := displayRef(it)
	if width(ref) <= w {
		return ref
	}
	if owner, rest, ok := strings.Cut(ref, "/"); ok {
		ref = initials(owner) + "/" + rest
	}
	if width(ref) <= w {
		return ref
	}
	if name, num, ok := strings.Cut(ref, "#"); ok {
		return truncatePlain(name, w-width(num)-1) + "#" + num
	}
	return truncatePlain(ref, w)
}

// planItemURL is a row's link; a queued PR missing from the refresh only
// has its ref, and GitHub redirects /issues/N to a PR.
func planItemURL(r dispatch.PlanRow) string {
	if r.Item.URL != "" {
		return r.Item.URL
	}
	if r.Item.Repo == "" || r.Item.Num == 0 {
		return ""
	}
	return fmt.Sprintf("https://github.com/%s/issues/%d", r.Item.Repo, r.Item.Num)
}

func (m *Model) handlePlanKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	rows := m.planRows()
	var cur dispatch.PlanRow
	have := m.planSel < len(rows)
	if have {
		cur = rows[m.planSel]
	}
	switch msg.String() {
	case "esc", "q", "p":
		m.planMode = false
	case "ctrl+c":
		return m, tea.Quit
	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
		// a case's keybinds answer first (FR-012); the digit keeps its
		// tab meaning when no case keybind claims it.
		if cmd, claimed := m.caseActionForKey(msg.String(), cur, have); claimed {
			return m, cmd
		}
		return m, m.switchTab(msg.String())
	case "u":
		// an open window's keybind — the undo status line a case draws
		// under its keybinds (T043, FR-010).
		return m, m.cancelOpenUndo(cur, have)
	case "?":
		m.help = true
	case "j", "down":
		if m.planSel < len(rows)-1 {
			m.planSel++
		}
	case "k", "up":
		if m.planSel > 0 {
			m.planSel--
		}
	case "g", "home":
		m.planSel = 0
	case "G", "end":
		m.planSel = max(len(rows)-1, 0)
	case "enter", "o":
		if have {
			it := cur.Item
			it.URL = planItemURL(cur)
			if it.URL != "" {
				m.open(it)
			}
		}
	case "a":
		if have && !cur.Missing {
			m.openActionFor(cur.Item, false)
		}
	case "+":
		if !have {
			break
		}
		if cur.Queued > 0 {
			m.flash("already queued")
			break
		}
		if cur.Task == "" {
			m.openActionFor(cur.Item, true)
			break
		}
		if pos := m.queueTask(cur.Task, cur.Item); pos > 0 {
			m.planSel = pos - 1
		}
	case "J", "K":
		if !have || cur.Queued == 0 {
			m.flash("only your queued tasks move: + queues this one")
			break
		}
		delta := 1
		if msg.String() == "K" {
			delta = -1
		}
		if i, err := m.backend.MoveQueued(ctx(), cur.Task, cur.Item.Ref(), delta); err != nil {
			m.flash("move failed: " + err.Error())
		} else {
			m.sync()
			m.planSel = i
		}
	case "Y", "N":
		c, ok := m.proposalFor(cur, have)
		if r, one := m.replanWaiting(); !ok && one {
			var err error
			if msg.String() == "Y" {
				err = m.backend.ApproveProposal(ctx(), r.ID)
			} else {
				err = m.backend.RejectProposal(ctx(), r.ID)
			}
			switch {
			case err != nil:
				m.flash("failed: " + err.Error())
			case msg.String() == "Y":
				m.sync()
				m.flash("approved: the change is made on GitHub as you")
			default:
				m.sync()
				m.flash("rejected the proposed change")
			}
			break
		}
		if !ok {
			m.flash("no proposal to settle: select a PR that says approve")
			break
		}
		id := c.Proposal.ID
		if msg.String() == "Y" {
			if err := m.backend.ApproveProposal(ctx(), id); err != nil {
				m.flash("approve failed: " + err.Error())
			} else {
				m.sync()
				if c.Kind == dispatch.CaseReviewReply {
					m.flash(fmt.Sprintf("approved: %s posted to %s#%d as you", caseReason(c.Proposal.Decision), c.Repo, c.PR))
				} else {
					m.flash("approved: " + c.Proposal.Decision.Summary)
				}
			}
			break
		}
		if err := m.backend.RejectProposal(ctx(), id); err != nil {
			m.flash("reject failed: " + err.Error())
		} else {
			m.sync()
			m.flash("rejected; " + caseTitle(c) + " stays with you")
		}
	case "E":
		e := m.epicWaiting()
		if e == nil {
			m.flash("no epic plan waits for approval (gh-hud epic list)")
			break
		}
		if err := m.backend.ApproveEpic(ctx(), e.Ref, e.Plan.ID); err != nil {
			m.flash("approve failed: " + err.Error())
		} else {
			m.sync()
			if e.BudgetSpent() {
				m.flash(fmt.Sprintf("approved %s again: %d more runs", e.Ref, e.RunBudget))
			} else {
				m.flash("approved the plan for " + e.Ref)
			}
		}
	case "D":
		e := m.epicFinished()
		if e == nil {
			m.flash("no finished epic to close (gh-hud epic finish <ref> picks among several)")
			break
		}
		if m.epicFinishArmed != e.Ref || time.Since(m.epicFinishAt) >= epicFinishWindow {
			m.epicFinishArmed, m.epicFinishAt = e.Ref, time.Now()
			m.flash("D again posts the summary shown, as you, and closes " + e.Ref)
			break
		}
		m.epicFinishArmed = ""
		if err := m.backend.FinishEpic(ctx(), e.Ref, e.Plan.ID); err != nil {
			m.flash("finish failed: " + err.Error())
		} else {
			m.sync()
			m.flash("summary posted; closed " + e.Ref)
		}
	case "C":
		if !have || cur.Epic == "" || !strings.HasPrefix(cur.Stage.Reason, "gate: ") {
			m.flash("no gate to clear: select an epic piece that says gate")
			break
		}
		if err := m.backend.ClearEpicGate(ctx(), cur.Epic, cur.Item.Ref()); err != nil {
			m.flash("clear failed: " + err.Error())
		} else {
			m.sync()
			m.flash("gate cleared on " + cur.Item.Ref())
		}
	case "x", "delete", "backspace":
		if !have || cur.Queued == 0 {
			break
		}
		if err := m.backend.Unqueue(ctx(), cur.Task, cur.Item.Ref()); err != nil {
			m.flash("unqueue failed: " + err.Error())
		} else {
			m.sync()
			m.flash("unqueued " + string(cur.Task) + " " + cur.Item.Ref())
		}
	}
	return m, nil
}

// queueTask adds a task to your queue, says so, and returns its position
// (0 when it failed).
func (m *Model) queueTask(task dispatch.Task, it model.Item) int {
	pos, err := m.backend.Enqueue(ctx(), task, it.URL)
	if err != nil {
		m.flash("can't queue: " + err.Error())
		return 0
	}
	m.sync()
	m.flash(fmt.Sprintf("queued %s %s (#%d): p shows the plan", task, it.Ref(), pos))
	return pos
}

// pendingCount is how many supervisor proposals wait for you.
func (m *Model) pendingCount() int {
	n := 0
	for _, c := range m.cases {
		if c.Proposal != nil {
			n++
		}
	}
	for _, e := range m.epics {
		n += len(e.PendingReplans())
	}
	return n
}

// replanWaiting is the one proposed change to an epic's plan that waits
// for you, or none when none or several do (gh-hud epic accept picks).
func (m *Model) replanWaiting() (epic.Replan, bool) {
	var found []epic.Replan
	for _, e := range m.epics {
		found = append(found, e.PendingReplans()...)
	}
	if len(found) != 1 {
		return epic.Replan{}, false
	}
	return found[0], true
}

// proposalFor is the case whose proposal Y/N settle: the selected PR's,
// else the only one waiting.
func (m *Model) proposalFor(cur dispatch.PlanRow, have bool) (dispatch.Case, bool) {
	var only []dispatch.Case
	for _, c := range m.cases {
		if c.Proposal == nil {
			continue
		}
		only = append(only, c)
		if have && cur.Item.Repo == c.Repo && (slices.Contains(c.PRs, cur.Item.Num) || cur.Item.Num == c.Proposal.Decision.FixPR) {
			return c, true
		}
	}
	if len(only) == 1 {
		return only[0], true
	}
	return dispatch.Case{}, false
}

// caseLines draws the open cases above the plan rows; none when there
// are none.
func (m *Model) caseLines(w int) []string {
	if len(m.cases) == 0 {
		return nil
	}
	dim := lipgloss.NewStyle().Foreground(cDim)
	fg := lipgloss.NewStyle().Foreground(cFg)
	out := []string{dim.Render("  ── cases " + strings.Repeat("─", max(w-12, 0)))}
	for _, c := range m.cases {
		where := model.CaseCardScope(c.PRs, caseActionPRs(c.Decision))
		if c.OnBase {
			where += ", main too"
		}
		head := "  ⚑ " + truncatePlain(caseTitle(c), 44) + "  " + where
		if c.Kind == dispatch.CaseReviewReply {
			head = "  ✎ " + truncatePlain(caseTitle(c), 44)
		}
		status, color := caseStatus(c)
		room := max(w-width(head)-3, 10)
		out = append(out, fg.Render(head)+"   "+lipgloss.NewStyle().Foreground(color).Render(truncatePlain(status, room)))
		out = append(out, actionKeyLines(c, w)...)
		out = append(out, m.undoLines(c, time.Now(), w)...)
		if c.Proposal != nil && c.Proposal.Decision.Summary != "" {
			out = append(out, dim.Render("      "+truncatePlain(strings.Join(strings.Fields(c.Proposal.Decision.Summary), " "), max(w-8, 10))))
		}
		if c.Proposal != nil {
			out = append(out, replyLines(c.Proposal.Decision.Replies, w)...)
		}
	}
	return out
}

// caseTitle names a case: "acme/r lint", "acme/r#12 review threads", or
// "acme/r#40 needs-human".
func caseTitle(c dispatch.Case) string {
	switch c.Kind {
	case dispatch.CaseReviewReply:
		return fmt.Sprintf("%s#%d review threads", c.Repo, c.PR)
	case dispatch.CaseFullsend:
		return fmt.Sprintf("%s#%d %s", c.Repo, c.PR, c.Check)
	}
	return c.Repo + " " + c.Check
}

// replyLines shows drafted replies in full, each under the comment it
// answers: what Y would post.
func replyLines(rs []dispatch.Reply, w int) []string {
	dim := lipgloss.NewStyle().Foreground(cDim)
	fg := lipgloss.NewStyle().Foreground(cFg)
	var out []string
	for _, r := range rs {
		where := r.Path
		if r.Line > 0 {
			where = fmt.Sprintf("%s:%d", r.Path, r.Line)
		}
		out = append(out, dim.Render("      "+truncatePlain(fmt.Sprintf("%s  @%s: %s", where, r.Author, strings.Join(strings.Fields(r.Quote), " ")), max(w-8, 10))))
		for i, l := range wrapText(r.Body, max(w-12, 20)) {
			lead := "        "
			if i == 0 {
				lead = "      → "
			}
			out = append(out, fg.Render(lead+l))
		}
	}
	return out
}

// caseStatus is what a case's supervisor line says.
func caseStatus(c dispatch.Case) (string, lipgloss.Color) {
	switch {
	case c.Proposal != nil && c.Kind == dispatch.CaseReviewReply:
		return "supervisor drafted " + caseReason(c.Proposal.Decision) + ": Y post as you · N reject", cOrange
	case c.Proposal != nil:
		return "supervisor proposes " + caseReason(c.Proposal.Decision) + ": Y approve · N reject", cOrange
	case c.Decision != nil:
		return caseReason(*c.Decision) + " (" + c.Decision.By + ")", cDim
	case c.Supervising && c.Kind == dispatch.CaseReviewReply:
		return "supervisor drafting replies…", cTeal
	case c.Supervising:
		return "supervisor looking…", cTeal
	}
	if c.Note != "" {
		return "needs you: " + strings.Join(strings.Fields(c.Note), " "), cOrange
	}
	return "needs you", cOrange
}

func caseReason(d dispatch.Decision) string {
	if d.Kind == dispatch.DecideAnswer {
		r := fmt.Sprintf("%d replies", len(d.Replies))
		if len(d.Replies) == 1 {
			r = "1 reply"
		}
		if len(d.Replies) > 0 && d.Replies[0].Resolve {
			r += ", resolving their threads"
		}
		if d.Command != "" {
			r += ", then /fs-fix for the rest"
		}
		return r
	}
	if d.Kind == dispatch.DecideLinkFix {
		return fmt.Sprintf("fix in #%d", d.FixPR)
	}
	if d.Kind == dispatch.DecideCommand {
		return "posting " + strings.Join(strings.Fields(d.Command), " ") + " as you"
	}
	return "escalated: " + strings.Join(strings.Fields(d.Summary), " ")
}

// caseActionPRs flattens the PR numbers a decision's actions carry
// (CaseAction.pr_numbers, data-model.md) in decision order, for the
// card's scope line: nil with no decision or no actions, which keeps
// the count-only line the card has always shown (FR-003).
func caseActionPRs(d *dispatch.Decision) []int64 {
	if d == nil {
		return nil
	}
	var prs []int64
	for _, a := range d.Actions {
		prs = append(prs, a.PRNumbers...)
	}
	return prs
}

// epicWaiting is the one epic whose plan waits for approval, or nil when
// none or several do (gh-hud epic approve picks among several).
func (m *Model) epicWaiting() *epic.Epic {
	var found *epic.Epic
	for i := range m.epics {
		e := &m.epics[i]
		if (e.State == epic.StatePlanned || e.BudgetSpent()) && e.Plan != nil && !e.Plan.Stale {
			if found != nil {
				return nil
			}
			found = e
		}
	}
	return found
}

// epicFinishWindow is how long a first D stays armed.
const epicFinishWindow = 10 * time.Second

// epicFinished is the one epic whose pieces are all finished and that
// isn't closed yet, or nil when none or several are (gh-hud epic finish
// picks among several).
func (m *Model) epicFinished() *epic.Epic {
	var found *epic.Epic
	for i := range m.epics {
		e := &m.epics[i]
		if e.Complete != nil && e.State != epic.StateClosed && e.Plan != nil && e.Summary != "" {
			if found != nil {
				return nil
			}
			found = e
		}
	}
	return found
}

// epicShown is how many open pieces an epic lists before "+N more".
const epicShown = 6

var epicMark = map[epic.NodeState]string{
	epic.NodeDone: "✓", epic.NodeDropped: "✗", epic.NodeInProgress: "▸", epic.NodeRunning: "▶", epic.NodeReady: "●",
	epic.NodeWaiting: "◌", epic.NodeGated: "⏸", epic.NodeBlocked: "!", epic.NodeUnknown: "?",
}

// epicLines draws the enrolled epics: a line each, then their pieces still
// to do, ready and in progress first.
func (m *Model) epicLines(w int) []string {
	if len(m.epics) == 0 {
		return nil
	}
	dim := lipgloss.NewStyle().Foreground(cDim)
	fg := lipgloss.NewStyle().Foreground(cFg)
	out := []string{dim.Render("  ── epics " + strings.Repeat("─", max(w-12, 0)))}
	for _, e := range m.epics {
		head := "  ◆ " + truncatePlain(e.Ref+"  "+e.Title, max(w/2, 30))
		status, color := epicStatus(e, time.Now())
		out = append(out, fg.Render(head)+"   "+lipgloss.NewStyle().Foreground(color).Render(truncatePlain(status, max(w-width(head)-3, 10))))
		out = append(out, epicPipelineLines(e, w)...)
		if e.Plan == nil {
			continue
		}
		out = append(out, epicChangeLines(e, w)...)
		out = append(out, epicSummaryLines(e, w)...)
		repo, _, _ := epic.ParseRef(e.Ref)
		for _, r := range e.PendingReplans() {
			what := "drop " + epic.Short(repo, r.Piece) + " (close it as not planned)"
			if r.Kind == epic.ReplanFollowUp {
				what = fmt.Sprintf("new piece %q, from %s", r.Title, epic.Short(repo, r.Piece))
			}
			out = append(out, lipgloss.NewStyle().Foreground(cOrange).Render(truncatePlain("      ? supervisor proposes: "+what+": Y approve · N reject", max(w-2, 10))))
			out = append(out, dim.Render(truncatePlain("        "+r.Why, max(w-2, 10))))
		}
		var open []epic.Node
		for _, n := range e.Plan.Nodes {
			if n.State != epic.NodeDone && n.State != epic.NodeDropped {
				open = append(open, n)
			}
		}
		rank := map[epic.NodeState]int{epic.NodeRunning: 0, epic.NodeReady: 1, epic.NodeInProgress: 2, epic.NodeGated: 3, epic.NodeBlocked: 4, epic.NodeWaiting: 5, epic.NodeUnknown: 6}
		slices.SortStableFunc(open, func(a, b epic.Node) int { return rank[a.State] - rank[b.State] })
		for i, n := range open {
			if i == epicShown {
				out = append(out, dim.Render(fmt.Sprintf("      +%d more (gh-hud epic list)", len(open)-epicShown)))
				break
			}
			line := fmt.Sprintf("      %s %s %s", epicMark[n.State], epic.Short(repo, n.Ref), n.Title)
			if n.Note != "" {
				line += "  · " + n.Note
			}
			if len(n.Area) > 0 {
				line += "  [" + strings.Join(n.Area, ", ") + "]"
			}
			style := dim
			if n.State == epic.NodeReady || n.State == epic.NodeInProgress || n.State == epic.NodeRunning {
				style = fg
			}
			out = append(out, style.Render(truncatePlain(line, max(w-2, 10))))
		}
	}
	return out
}

// epicPipelineLines renders the dim line naming the pipeline an epic's
// pieces run under, and why it was chosen — label, org or default — under
// its head line; an epic with no pipeline choice renders no line.
func epicPipelineLines(e epic.Epic, w int) []string {
	p := epic.PipelineText(e.Pipeline, e.PipelineReason)
	if p == "" {
		return nil
	}
	dim := lipgloss.NewStyle().Foreground(cDim)
	return []string{dim.Render(truncatePlain("      "+p, max(w-2, 10)))}
}

// epicSummaryLines show the comment a finished epic closes with, so D
// posts what you read.
func epicSummaryLines(e epic.Epic, w int) []string {
	if e.Complete == nil || e.State == epic.StateClosed || e.Summary == "" {
		return nil
	}
	dim := lipgloss.NewStyle().Foreground(cDim)
	out := []string{dim.Render("      closes with this comment, posted as you:")}
	lines := strings.Split(strings.TrimRight(e.Summary, "\n"), "\n")
	for i, l := range lines {
		if i == 2*epicShown {
			out = append(out, dim.Render(fmt.Sprintf("        +%d more lines (gh-hud epic finish %s)", len(lines)-i, e.Ref)))
			break
		}
		out = append(out, dim.Render(truncatePlain("        "+l, max(w-2, 10))))
	}
	return out
}

// epicChangeLines show what a plan waiting for approval again changed
// from the one you approved (gh-hud#118), so E is an informed yes.
func epicChangeLines(e epic.Epic, w int) []string {
	if e.State != epic.StatePlanned || len(e.Changes) == 0 {
		return nil
	}
	orange := lipgloss.NewStyle().Foreground(cOrange)
	dim := lipgloss.NewStyle().Foreground(cDim)
	out := []string{dim.Render("      changed since you approved it:")}
	for i, c := range e.Changes {
		if i == epicShown {
			out = append(out, dim.Render(fmt.Sprintf("      +%d more (gh-hud epic list)", len(e.Changes)-epicShown)))
			break
		}
		out = append(out, orange.Render(truncatePlain("      ± "+c, max(w-2, 10))))
	}
	return out
}

// epicStatus is an epic's line: where its plan stands and its counts.
// now is the moment the wait's elapsed time is measured against.
func epicStatus(e epic.Epic, now time.Time) (string, lipgloss.Color) {
	switch e.State {
	case epic.StateReading:
		return "reading the plan…", cTeal
	case epic.StateError:
		return "can't read it: " + e.Error, cRed
	}
	if e.Plan == nil {
		return string(e.State), cDim
	}
	return planNote(e, now)
}

// planNote is the status line for an epic whose plan is loaded: what its
// pieces are doing, or — once they are done — what the epic waits on
// before its outcome holds. The clock is passed in, so a rendered line
// is a function of the epic and the moment, not of when it happens to
// run.
func planNote(e epic.Epic, now time.Time) (string, lipgloss.Color) {
	c := e.Counts()
	counts := fmt.Sprintf("%d/%d done, ", c[epic.NodeDone], len(e.Plan.Nodes))
	if c[epic.NodeRunning] > 0 {
		counts += fmt.Sprintf("%d running, ", c[epic.NodeRunning])
	}
	counts += fmt.Sprintf("%d ready, %d in progress", c[epic.NodeReady], c[epic.NodeInProgress])
	switch {
	case e.State == epic.StateClosed:
		return e.ClosedNote + " · " + counts, cDim
	case e.Complete != nil:
		return "every piece finished: D posts the summary and closes it · " + counts, cOrange
	case e.Held != "" && e.State == epic.StateApproved:
		return "held by the " + e.Held + " label: nothing starts · " + counts, cOrange
	case e.Plan.Stale:
		return "the epic changed: reread it · " + counts, cOrange
	case e.BudgetSpent():
		return fmt.Sprintf("run budget spent (%d/%d runs): E approves %d more · ", e.Runs, e.RunBudget, e.RunBudget) + counts, cOrange
	case e.State == epic.StatePlanned:
		return "plan waits for you: E approves · " + counts, cOrange
	case e.WaitsOn != "":
		return waitingLine(e, counts, now), cOrange
	}
	if e.RunBudget > 0 && e.State == epic.StateApproved {
		counts += fmt.Sprintf(" · %d/%d runs", e.Runs, e.RunBudget)
	}
	return "approved · " + counts, cGreen
}

// waitingLine is the status an epic whose pieces are done shows while it
// waits on what its outcome needs: what it waits on, how long it has
// waited when the wait has a clock, and its counts.
func waitingLine(e epic.Epic, counts string, now time.Time) string {
	waited := ""
	if e.WaitingSince != nil {
		waited = " for " + shortDur(now.Sub(*e.WaitingSince))
	}
	return "pieces done · waiting on " + e.WaitsOn + waited + " · " + counts
}

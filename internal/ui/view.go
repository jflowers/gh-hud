package ui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/fleet"
	"github.com/jflowers/gh-hud/internal/model"
)

// rowsStartY is the screen line of the first item row (header bar + column
// header precede it). app.go uses it for mouse hit-testing.
const rowsStartY = 2

const (
	kindW  = 6
	stateW = 5
	numW   = 6
	ageW   = 4
	thW    = 4
)

// layout holds the column widths for a given terminal width.
type layout struct {
	termW   int
	repoW   int
	whoW    int // 0 = hidden
	threads bool
	titleW  int
}

func layoutFor(termW int) layout {
	l := layout{termW: termW, threads: true}
	switch {
	case termW >= 140:
		l.repoW, l.whoW = 26, 12
	case termW >= 120:
		l.repoW, l.whoW = 22, 12
	case termW >= 100:
		l.repoW, l.whoW = 20, 10
	case termW >= 80:
		l.repoW = 18
	default:
		l.repoW, l.threads = 14, false
	}
	// gutter+sp, kind+sp, attn+sp, state+sp, num+2sp, repo+sp, title, age+trailing
	fixed := 2 + kindW + 1 + 2 + stateW + 1 + numW + 2 + l.repoW + 1 + 1 + ageW + 1
	if l.threads {
		fixed += 1 + thW
	}
	if l.whoW > 0 {
		fixed += 1 + l.whoW
	}
	l.titleW = termW - fixed
	if l.titleW < 10 {
		l.titleW = 10
	}
	return l
}

// ---------------------------------------------------------------------------
// rows

type rowCtx struct {
	me   string
	bots *model.BotFilter
	now  time.Time
	runs map[string]dispatch.Run // ref → latest run
	// stage is the row's place in the auto pipeline (nil without dispatch).
	stage func(model.Item) dispatch.Stage
}

// titleTag is one colored tag after a row's title.
type titleTag struct {
	text  string
	color lipgloss.Color
}

// stageTag renders a pipeline stage as a row tag: "▸ci" next up, "▸ci
// wait" in cooldown, "▸you: review 2/2 rounds" stopped for a human,
// "▸merge" armed. Running steps already show as the run tag.
func stageTag(st dispatch.Stage) (titleTag, bool) {
	switch st.Kind {
	case dispatch.StageNext:
		return titleTag{"▸" + string(st.Task), cComment}, true
	case dispatch.StageWait:
		if st.Task == "" {
			return titleTag{"▸" + st.Reason, cDim}, true
		}
		if st.Reason != "" && st.Reason != "cooldown" {
			return titleTag{"▸" + string(st.Task) + " " + st.Reason, cDim}, true
		}
		return titleTag{"▸" + string(st.Task) + " wait", cDim}, true
	case dispatch.StageNeedsYou:
		return titleTag{"▸you: " + string(st.Task) + " " + st.Reason, cOrange}, true
	case dispatch.StageMerge:
		if st.Reason != "" {
			return titleTag{"▸merge " + st.Reason, cGreen}, true
		}
		return titleTag{"▸merge", cGreen}, true
	}
	return titleTag{}, false
}

func renderRepo(p paint, repo string, w int) string {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return p.text(cSubtle, padPlain(repo, w, false))
	}
	if width(repo) > w {
		owner = initials(owner)
	}
	if room := w - width(owner) - 1; width(name) > room {
		name = truncatePlain(name, room)
	}
	used := width(owner) + 1 + width(name)
	return p.text(cDim, owner) + p.text(cDim, "/") + p.text(cSubtle, name) + p.space(w-used)
}

func renderTitle(p paint, it model.Item, w int, lead []titleTag) string {
	var tags []string
	tagW := 0
	for _, t := range lead {
		tags = append(tags, p.text(t.color, t.text))
		tagW += width(t.text) + 1
	}
	for _, r := range visibleReasons(it) {
		tags = append(tags, p.text(reasonColor(r), r))
		tagW += width(r) + 1
	}
	if it.Kind == model.KindRun && it.RunBranch != "" {
		s := it.RunBranch
		if it.RunEvent != "" {
			s += " · " + it.RunEvent
		}
		tags = append(tags, p.text(cComment, s))
		tagW += width(s) + 1
	}
	if tagW > w/2 {
		tags, tagW = nil, 0
	}
	if tagW > 0 {
		tagW++ // extra gap between title and tags
	}

	title := truncatePlain(it.Title, w-tagW)
	ts := p.fg(cFg)
	switch {
	case it.Draft:
		ts = p.fg(cDim).Italic(true)
	case it.OtherAppr, it.Quiet():
		ts = p.fg(cComment)
	}
	out := ts.Render(title)
	used := width(title)
	if len(tags) > 0 {
		out += p.space(2) + strings.Join(tags, p.space(1))
		used += tagW + 1
	}
	return out + p.space(w-used)
}

func ageColor(age string) lipgloss.Color {
	switch {
	case age == "now", strings.HasSuffix(age, "m") && !strings.HasSuffix(age, "mo"):
		return cCyan
	case strings.HasSuffix(age, "h"):
		return cSubtle
	default:
		return cDim
	}
}

func renderRow(it model.Item, l layout, rc rowCtx, selected, hover bool) string {
	p := paint{}
	switch {
	case selected:
		p.bg = cSel
	case hover:
		p.bg = cHover
	}
	sp := p.space(1)
	var b strings.Builder

	// gutter
	if selected {
		b.WriteString(p.text(cBlue, "▌"))
	} else {
		b.WriteString(sp)
	}
	b.WriteString(sp)

	// kind badge
	label, color := kindBadge(it)
	if it.Quiet() {
		label, color = "later", cDim
	}
	b.WriteString(p.fg(color).Bold(selected).Render(padPlain(label, kindW, false)))
	b.WriteString(sp)

	// attention marker: the row's own run outranks ready and
	// waiting-on-you (agent state is per row, never per repo)
	run, hasRun := rc.runs[it.Ref()]
	var st dispatch.Stage
	if rc.stage != nil {
		st = rc.stage(it)
	}
	switch {
	case hasRun && showRunTag(run, rc.now) && (run.Status == dispatch.RunBlocked || run.Status == dispatch.RunRunning ||
		run.Status == dispatch.RunFailed || run.Status == dispatch.RunLeftWork):
		g, c := runGlyph(run.Status)
		b.WriteString(p.text(c, g))
	case st.Kind == dispatch.StageNeedsYou:
		b.WriteString(p.text(cOrange, "◆"))
	case it.Cats&model.CatReady != 0:
		b.WriteString(p.text(cGreen, "◆"))
	case it.WaitingOn == "me":
		b.WriteString(p.text(cYellow, "◆"))
	default:
		b.WriteString(sp)
	}
	b.WriteString(sp)

	// state cluster: ci review merge
	if it.Kind == model.KindPR || it.Kind == model.KindRun {
		g, c := ciGlyph(it.CI)
		b.WriteString(p.text(c, g))
		b.WriteString(sp)
		g, c = reviewGlyph(it.Review)
		b.WriteString(p.text(c, g))
		b.WriteString(sp)
		g, c = mergeGlyph(it.Merge)
		b.WriteString(p.text(c, g))
	} else {
		b.WriteString(p.space(stateW))
	}
	b.WriteString(sp)

	// #N — the only hyperlinked cell (Cmd+click in iTerm2)
	if it.Num > 0 {
		num := fmt.Sprintf("#%d", it.Num)
		if width(num) > numW {
			num = truncatePlain(num, numW)
		}
		b.WriteString(p.space(numW - width(num)))
		b.WriteString(hyperlink(it.URL, p.text(cDim, "#")+p.text(cSubtle, num[1:])))
	} else {
		b.WriteString(p.space(numW))
	}
	b.WriteString(p.space(2))

	b.WriteString(renderRepo(p, it.Repo, l.repoW))
	b.WriteString(sp)
	var lead []titleTag
	if hasRun && showRunTag(run, rc.now) {
		tag, tagColor := runTag(run, rc.now)
		lead = append(lead, titleTag{tag, tagColor})
	}
	if t, ok := stageTag(st); ok {
		lead = append(lead, t)
	}
	b.WriteString(renderTitle(p, it, l.titleW, lead))

	if l.threads {
		b.WriteString(sp)
		// Human threads are what need a reply; bot-only threads show dim.
		n, c := it.Thread, cYellow
		if n == 0 {
			n, c = it.BotThread, cDim
		}
		t := ""
		switch {
		case n > 9:
			t = "✎9+"
		case n > 0:
			t = fmt.Sprintf("✎%d", n)
		}
		b.WriteString(p.text(c, padPlain(t, thW, false)))
	}

	if l.whoW > 0 {
		b.WriteString(sp)
		who := rc.bots.Mask(it.LastActor)
		switch who {
		case "":
			b.WriteString(p.space(l.whoW))
		case rc.me:
			b.WriteString(p.text(cDim, padPlain("you", l.whoW, false)))
		default:
			b.WriteString(p.text(cTeal, padPlain(who, l.whoW, false)))
		}
	}

	b.WriteString(sp)
	age := model.RelativeTime(it.UpdatedAt, rc.now)
	b.WriteString(p.text(ageColor(age), padPlain(age, ageW, true)))
	b.WriteString(sp)

	out := b.String()
	if pad := l.termW - width(out); pad > 0 {
		out += p.space(pad)
	}
	return out
}

func headerRow(l layout) string {
	d := lipgloss.NewStyle().Foreground(cDim)
	var b strings.Builder
	b.WriteString("  ")
	b.WriteString(d.Render(padPlain("kind", kindW, false)))
	b.WriteString("   ")
	b.WriteString(d.Render(padPlain("state", stateW, false)))
	b.WriteString(" ")
	b.WriteString(d.Render(padPlain("#", numW, true)))
	b.WriteString("  ")
	b.WriteString(d.Render(padPlain("repo", l.repoW, false)))
	b.WriteString(" ")
	b.WriteString(d.Render(padPlain("title", l.titleW, false)))
	if l.threads {
		b.WriteString(" ")
		b.WriteString(d.Render(padPlain("✎", thW, false)))
	}
	if l.whoW > 0 {
		b.WriteString(" ")
		b.WriteString(d.Render(padPlain("who", l.whoW, false)))
	}
	b.WriteString(" ")
	b.WriteString(d.Render(padPlain("age", ageW, true)))
	return b.String()
}

// ---------------------------------------------------------------------------
// header bar

type tab struct {
	label string
	cat   model.Cats
	color lipgloss.Color
	key   string
	view  string // "agents" or "workspaces": a tab of its own, not a filter
}

var tabs = []tab{
	{"All", 0, cFg, "0", ""},
	{"Review", model.CatRQ, cYellow, "1", ""},
	{"Mine", model.CatMy, cBlue, "2", ""},
	{"Issues", model.CatISS, cGreen, "3", ""},
	{"CI", model.CatCI, cRed, "4", ""},
	{"Inbox", model.CatNT, cMagenta, "5", ""},
	{"Agents", 0, cTeal, "6", "agents"},
	{"Ready", model.CatReady, cGreen, "7", ""},
	{"Queue", model.CatQueue, cCyan, "8", ""},
	{"Workspaces", 0, cGreen, "9", "workspaces"},
	{"Plan", 0, cMagenta, "p", "plan"},
}

func shortDur(d time.Duration) string {
	s := int(d.Seconds())
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm", s/60)
	default:
		return fmt.Sprintf("%dh", s/3600)
	}
}

// machineUsageText renders the per-machine slot line, each machine's
// opencode version after its slots when known:
// "local 1/2 oc 1.14.2 · lap1 0/2 oc 2.0.0 · lap2 — · mini1 services"
// (— = unreachable; off = taken out of dispatch; services = a services
// box, which runs no agents).
func machineUsageText(p paint, usage []dispatch.MachineUsage) string {
	parts := make([]string, 0, len(usage))
	for _, u := range usage {
		oc := ""
		if u.Opencode != "" {
			oc = p.text(cComment, " oc "+u.Opencode)
		}
		if !u.OK {
			parts = append(parts, p.text(cDim, u.Name+" "+machineOffText(u))+oc)
			continue
		}
		parts = append(parts, p.text(cDim, u.Name+" ")+p.text(cSubtle, fmt.Sprintf("%d/%d", u.Used, u.Max))+oc)
	}
	return strings.Join(parts, p.text(cDim, " · "))
}

// machineVersionsText is the Agents view's machine line: each machine's
// opencode version, "local opencode 1.14.2 · lap1 opencode 2.0.0-beta.3 ·
// lap2 opencode ?" (? = not known yet, or opencode didn't answer).
func machineVersionsText(usage []dispatch.MachineUsage) string {
	parts := make([]string, 0, len(usage))
	for _, u := range usage {
		v := u.Opencode
		if v == "" {
			v = "?"
		}
		parts = append(parts, u.Name+" opencode "+v)
	}
	return strings.Join(parts, " · ")
}

// fleetIndicatorText is the compact header chip: shown only while a rollout
// is active, a machine has failed or a machine is held for you.
func fleetIndicatorText(p paint, snap fleet.Snapshot) string {
	if !snap.Active && snap.Failed == "" && len(snap.Held) == 0 {
		return ""
	}
	done := 0
	for _, ms := range snap.Machines {
		if ms.State == fleet.StateCurrent {
			done++
		}
	}
	switch {
	case len(snap.Held) > 0:
		return p.text(cYellow, "fleet ! "+snap.Held[0]+" needs you")
	case snap.Failed != "":
		return p.text(cRed, "fleet ✗ "+snap.Failed)
	case snap.Paused:
		return p.text(cYellow, "fleet ⏸ "+snap.TargetShort)
	case snap.Blocked:
		return p.text(cOrange, "fleet ⊘ "+snap.TargetShort)
	default:
		return p.text(cTeal, fmt.Sprintf("fleet ● %s %d/%d", snap.TargetShort, done, len(snap.Machines)))
	}
}

func (m *Model) headerBar() string {
	p := paint{bg: cSurface}
	sp := p.space(1)

	var left strings.Builder
	left.WriteString(lipgloss.NewStyle().Background(cBlue).Foreground(cInk).Bold(true).Render(" gh-hud "))
	left.WriteString(sp)
	if u := m.me(); u != "" {
		left.WriteString(p.text(cSubtle, u))
		left.WriteString(p.space(3))
	}

	var items []model.Item
	if m.res != nil {
		items = m.res.Items
	}
	for _, t := range tabs {
		if t.view != "" && !m.dispatchOn {
			continue
		}
		n := 0
		for _, it := range items {
			if t.cat == 0 || it.Cats&t.cat != 0 {
				n++
			}
		}
		active := !m.agentsMode && !m.wsMode && !m.planMode && m.filter == t.cat
		switch t.view {
		case "plan":
			n, active = m.planStarting(), m.planMode
		case "agents":
			n, active = m.runningAgents(), m.agentsMode
		case "workspaces":
			n, active = m.readyCheckouts(), m.wsMode
		}
		tp := p
		if active {
			tp = paint{bg: cTab}
		}
		labelColor := lipgloss.TerminalColor(cComment)
		if active {
			labelColor = cFg
		}
		countColor := lipgloss.TerminalColor(t.color)
		if n == 0 {
			countColor = cDim
		}
		left.WriteString(tp.space(1))
		left.WriteString(tp.fg(labelColor).Bold(active).Render(t.label))
		left.WriteString(tp.space(1))
		left.WriteString(tp.text(countColor, fmt.Sprint(n)))
		left.WriteString(tp.space(1))
		left.WriteString(sp)
	}

	var right []string
	if m.searchText != "" && !m.searchMode {
		right = append(right, p.text(cCyan, "/"+m.searchText))
	}
	if m.res != nil && len(m.res.Errors) > 0 {
		right = append(right, p.text(cRed, fmt.Sprintf("⚠ %d failed", len(m.res.Errors))))
	}
	if m.res != nil && len(m.res.CutShort) > 0 {
		right = append(right, p.text(cYellow, fmt.Sprintf("⚠ %d cut short", len(m.res.CutShort))))
	}
	if s := toolkitIndicatorText(p, m.toolkitSnap); s != "" {
		right = append(right, s)
	}
	if s := fleetIndicatorText(p, m.fleetSnap); s != "" {
		right = append(right, s)
	}
	if m.follower != "" {
		right = append(right, p.text(cOrange, "read-only: dispatch owned by gh-hud pid "+m.follower))
	}
	if len(m.machineUsage) > 0 {
		right = append(right, machineUsageText(p, m.machineUsage))
	}
	every := shortDur(time.Duration(m.cfg.RefreshSecs) * time.Second)
	switch {
	case m.fetching:
		right = append(right, p.text(cYellow, "⟳ refreshing"))
	case !m.lastFetch.IsZero():
		right = append(right, p.text(cComment,
			fmt.Sprintf("updated %s ago · every %s", shortDur(time.Since(m.lastFetch)), every)))
	}
	r := strings.Join(right, p.text(cDim, "  ·  "))
	if r != "" {
		r += sp
	}

	l := left.String()
	gap := m.width - width(l) - width(r)
	if gap < 1 {
		r, gap = "", m.width-width(l)
	}
	if gap < 0 {
		return lipgloss.NewStyle().MaxWidth(m.width).Render(l)
	}
	return l + p.space(gap) + r
}

// ---------------------------------------------------------------------------
// footer

func chips(maxW int, pairs ...string) string {
	key := lipgloss.NewStyle().Foreground(cBlue)
	lbl := lipgloss.NewStyle().Foreground(cDim)
	out := " "
	for i := 0; i+1 < len(pairs); i += 2 {
		c := key.Render(pairs[i]) + " " + lbl.Render(pairs[i+1])
		if width(out)+width(c)+3 > maxW {
			break
		}
		if i > 0 {
			out += "   "
		}
		out += c
	}
	return out
}

func (m *Model) footer() string {
	if m.searchMode {
		return lipgloss.NewStyle().Foreground(cCyan).Render(" /"+m.searchText+"█") +
			lipgloss.NewStyle().Foreground(cDim).Render("   enter keeps · esc clears")
	}
	if m.statusMsg != "" && time.Since(m.statusAt) < 4*time.Second {
		if m.statusBad() {
			return lipgloss.NewStyle().Foreground(cRed).Render(" ✗ " + m.statusMsg)
		}
		return lipgloss.NewStyle().Foreground(cGreen).Render(" ✓ " + m.statusMsg)
	}
	if len(m.cfgWarn) > 0 {
		return lipgloss.NewStyle().Foreground(cYellow).Render(
			truncatePlain(" ⚠ "+strings.Join(m.cfgWarn, " · "), max(m.width, 20)))
	}
	pairs := []string{
		"click", "open",
		gestureLabel(m.cfg.URLClick), "copy url",
		gestureLabel(m.cfg.RefClick), "copy ref",
		"y/Y", "ref/url",
		"r", "refresh",
		"a", "agent",
		"+", "queue",
		"p", "plan",
		"i", "run",
		"6", "agents",
	}
	if m.toolkitOn {
		pairs = append(pairs, "T", "toolkit")
	}
	if m.fleetOn {
		pairs = append(pairs, "F", "fleet")
	}
	pairs = append(pairs,
		"0-9", "tabs",
		"/", "find",
		"?", "help",
		"q", "quit",
	)
	return chips(m.width, pairs...)
}

// ---------------------------------------------------------------------------
// help

func (m *Model) helpView() string {
	k := lipgloss.NewStyle().Foreground(cBlue).Width(18)
	d := lipgloss.NewStyle().Foreground(cFg)
	h := lipgloss.NewStyle().Foreground(cMagenta).Bold(true)
	g := func(glyph string, c lipgloss.Color, desc string) string {
		return lipgloss.NewStyle().Foreground(c).Width(7).Render(glyph) + d.Render(desc)
	}
	line := func(key, desc string) string { return k.Render(key) + d.Render(desc) }

	left := []string{
		h.Render("Mouse"),
		line("click", "open in browser"),
		line(gestureLabel(m.cfg.URLClick), "copy URL"),
		line(gestureLabel(m.cfg.RefClick), "copy owner/repo#N"),
		line("wheel", "scroll"),
		"",
		h.Render("Keys"),
		line("j k ↑ ↓", "move"),
		line("g G", "top / bottom"),
		line("enter o", "open"),
		line("y  Y", "copy ref / URL"),
		line("0-9", "All Review Mine Issues CI Inbox Agents Ready Queue Workspaces"),
		line("/", "find (esc clears)"),
		line("r", "refresh now"),
		line("a", "agent actions for row"),
		line("+", "queue an agent task for row"),
		line("p", "plan: what starts next; J K reorder, x unqueue"),
		line("i", "last agent run for row"),
		line("6", "agent sessions"),
		line("9", "workspaces: which checkouts a run can use"),
	}
	if m.toolkitOn {
		left = append(left, line("T", "toolkit: tool releases and rollouts"))
	}
	if m.fleetOn {
		left = append(left, line("F", "fleet rollout (GitOps)"))
	}
	left = append(left, line("q", "quit"))
	right := []string{
		h.Render("Glyphs"),
		g("◆", cYellow, "waiting on you"),
		g("◆", cGreen, "your PR ready for maintainer review"),
		g("◆", cCyan, "queued for agent review"),
		g("●", cTeal, "row's agent running"),
		g("◆", cOrange, "row's agent blocked (needs input)"),
		g("✗", cRed, "row's agent run failed (i for detail)"),
		g("!", cOrange, "row's agent run left work behind"),
		g("✓", cGreen, "CI passing / approved"),
		g("✗", cRed, "CI failing / changes requested"),
		g("●", cYellow, "CI running / mixed reviews"),
		g("!", cOrange, "you requested changes"),
		g("○", cDim, "no checks"),
		g("⊘", cOrange, "merge conflict"),
		g("✎", cYellow, "unresolved human review threads"),
		g("✎", cDim, "unresolved bot threads only"),
		g("later", cDim, "quiet issue (no recent activity)"),
	}
	if m.res != nil && len(m.res.Errors) > 0 {
		right = append(right, "", h.Foreground(cRed).Render("Errors"))
		for _, e := range m.res.Errors {
			right = append(right, lipgloss.NewStyle().Foreground(cRed).Render(
				truncatePlain(e.Error(), 60)))
		}
	}
	if m.res != nil && len(m.res.CutShort) > 0 {
		right = append(right, "", h.Foreground(cYellow).Render("Cut short (older matches not shown)"))
		for _, c := range m.res.CutShort {
			right = append(right, lipgloss.NewStyle().Foreground(cYellow).Render(c.String()))
		}
	}

	// Stack the sections when they fit; otherwise put them side by side.
	stacked := strings.Join(append(append(append([]string{}, left...), ""), right...), "\n")
	body := stacked
	padV := 1
	if lipgloss.Height(stacked)+4 > m.height {
		body = lipgloss.JoinHorizontal(lipgloss.Top,
			strings.Join(left, "\n"), "      ", strings.Join(right, "\n"))
		if lipgloss.Height(body)+4 > m.height {
			padV = 0
		}
	}
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cBlue).
		Padding(padV, 3).
		Render(body)
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// ---------------------------------------------------------------------------
// agent modals

func (m *Model) actionView() string {
	title := lipgloss.NewStyle().Foreground(cMagenta).Bold(true)
	key := lipgloss.NewStyle().Foreground(cBlue).Width(10)
	sel := lipgloss.NewStyle().Foreground(cFg).Bold(true)
	comment := lipgloss.NewStyle().Foreground(cComment)

	ref := m.actionItem.Ref()
	if ref == "" {
		ref = m.actionItem.URL
	}
	heading, hint := " dispatch agent ", "enter dispatch · + queue · j/k move · esc cancel"
	if m.actionQueue {
		heading, hint = " queue agent ", "enter queue · j/k move · esc cancel"
	}
	lines := []string{
		title.Render(heading) + comment.Render(ref+" · "+truncatePlain(m.actionItem.Title, 48)),
		"",
	}
	headed := false
	for i, a := range m.actions {
		marker := "  "
		name := string(a.task)
		if a.comment != nil {
			name = a.comment.Name
			if !headed {
				lines = append(lines, "", title.Render(" post as you "))
				headed = true
			}
		}
		label := key.Render(name)
		if i == m.actionSel {
			marker = sel.Render("▶ ")
			label = sel.Render(name)
		}
		detail := a.target
		switch {
		case a.comment != nil:
			detail = truncatePlain(a.comment.Text, 60)
			if a.comment.Suggested {
				detail = "★ " + detail + "  ·  " + a.comment.Reason
			}
		case a.cmd != "":
			detail = a.cmd + "  ·  " + a.target
		}
		lines = append(lines, marker+label+comment.Render(" "+detail))
	}
	lines = append(lines, "", comment.Render(hint))

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cBlue).
		Padding(1, 3).
		Render(strings.Join(lines, "\n"))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// commentConfirmView asks once more before a comment command posts as you.
func (m *Model) commentConfirmView() string {
	title := lipgloss.NewStyle().Foreground(cMagenta).Bold(true)
	sel := lipgloss.NewStyle().Foreground(cFg).Bold(true)
	comment := lipgloss.NewStyle().Foreground(cComment)
	c := m.confirmComment
	lines := []string{
		title.Render(" post as you ") + comment.Render(m.actionItem.Ref()+" · "+truncatePlain(m.actionItem.Title, 48)),
		"",
		sel.Render(c.Text),
	}
	if c.Confirm != c.Text {
		lines = append(lines, "", c.Confirm)
	}
	lines = append(lines, "", comment.Render("y post · any other key cancels"))
	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cBlue).
		Padding(1, 3).
		Render(strings.Join(lines, "\n"))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// ---------------------------------------------------------------------------
// fleet modal

// fleetCIGlyph maps the target's CI verdict to a glyph.
func fleetCIGlyph(s fleet.CIStatus) (string, lipgloss.Color) {
	switch s {
	case fleet.CIGreen:
		return "✓", cGreen
	case fleet.CIPending:
		return "●", cYellow
	case fleet.CIFailed:
		return "✗", cRed
	case fleet.CINoChecks:
		return "○", cOrange
	default:
		return "?", cDim
	}
}

// fleetStateGlyph maps a rollout state to a glyph and color.
func fleetStateGlyph(s fleet.State) (string, lipgloss.Color) {
	switch s {
	case fleet.StateCurrent:
		return "✓", cGreen
	case fleet.StatePending:
		return "·", cDim
	case fleet.StateDraining:
		return "◍", cYellow
	case fleet.StatePatching, fleet.StateApplying, fleet.StateReindexing, fleet.StateVerifying:
		return "●", cCyan
	case fleet.StateFailed:
		return "✗", cRed
	case fleet.StateHeld:
		return "!", cYellow
	default: // unreachable, skipped
		return "⊘", cOrange
	}
}

// fleetSlotsText renders "used/max" from the dispatch machine usage line.
func fleetSlotsText(name string, usage []dispatch.MachineUsage) string {
	for _, u := range usage {
		if u.Name != name {
			continue
		}
		if !u.OK {
			return machineOffText(u)
		}
		return fmt.Sprintf("%d/%d", u.Used, u.Max)
	}
	return ""
}

// machineOffText is what stands for the slots of a machine that takes no
// dispatch: "services" for a services box, "off" for an agent machine
// taken out of dispatch, "—" for one that didn't answer.
func machineOffText(u dispatch.MachineUsage) string {
	switch {
	case u.Services():
		return "services"
	case u.Off:
		return "off"
	}
	return "—"
}

// fleetAppliedText renders "applied → target" (just applied when current).
func fleetAppliedText(ms fleet.MachineStatus, target string) string {
	applied := ms.AppliedShort
	if applied == "" {
		applied = "—"
	}
	if ms.State == fleet.StateCurrent || target == "" || ms.AppliedShort == target {
		return applied
	}
	return applied + " → " + target
}

func (m *Model) fleetView() string {
	title := lipgloss.NewStyle().Foreground(cMagenta).Bold(true)
	comment := lipgloss.NewStyle().Foreground(cComment)
	dim := lipgloss.NewStyle().Foreground(cDim)
	fg := lipgloss.NewStyle().Foreground(cFg)
	bad := lipgloss.NewStyle().Foreground(cRed)

	snap := m.fleetSnap
	lines := []string{
		title.Render(" fleet rollout ") + comment.Render(m.cfg.Fleet.Repo+"@"+m.cfg.Fleet.Branch),
		"",
	}

	// Target line: sha, CI verdict, paused/blocked flags.
	var target strings.Builder
	if snap.TargetShort == "" {
		target.WriteString(dim.Render("no target yet"))
	} else {
		target.WriteString(comment.Render("target "))
		target.WriteString(fg.Render(snap.TargetShort))
	}
	g, c := fleetCIGlyph(snap.CI)
	target.WriteString(comment.Render("  ·  CI "))
	target.WriteString(lipgloss.NewStyle().Foreground(c).Render(g))
	if snap.CIDetail != "" {
		target.WriteString(comment.Render(" " + truncatePlain(snap.CIDetail, 40)))
	}
	if snap.Paused {
		target.WriteString(lipgloss.NewStyle().Foreground(cYellow).Render("  ·  paused"))
	}
	if snap.Blocked {
		target.WriteString(lipgloss.NewStyle().Foreground(cOrange).Render("  ·  blocked"))
	}
	lines = append(lines, target.String())
	lines = append(lines, fleetRollingLines(snap, comment, fg, dim)...)
	if snap.Banner != "" {
		lines = append(lines, lipgloss.NewStyle().Foreground(cYellow).Render("⚠ "+snap.Banner))
	}
	if snap.LastError != "" {
		lines = append(lines, bad.Render("⚠ "+truncatePlain(snap.LastError, 64)))
	}
	lines = append(lines, "")

	// Table: machine, reachable, slots, applied vs target, state, waited, error.
	nameW, okW, slotsW, shaW, stateW, waitW := 10, 3, 8, 17, 16, 6
	head := "   " + padPlain("machine", nameW, false) + " " + padPlain("ok", okW, false) + " " +
		padPlain("slots", slotsW, false) + " " + padPlain("applied", shaW, false) + " " +
		padPlain("state", stateW, false) + " " + padPlain("waited", waitW, true) + " last error"
	lines = append(lines, dim.Render(head))
	sel := max(0, min(m.fleetSel, len(snap.Machines)-1))
	for i, ms := range snap.Machines {
		g, c := fleetStateGlyph(ms.State)
		slots := fleetSlotsText(ms.Name, m.machineUsage)
		if slots == "" {
			slots = "—"
		}
		waited := ""
		if ms.State == fleet.StateDraining && ms.Waited > 0 {
			waited = shortDur(ms.Waited)
		}
		row := " " +
			padPlain(ms.Name, nameW, false) + " " +
			padPlain(fleetReachGlyph(ms), okW, false) + " " +
			padPlain(slots, slotsW, false) + " " +
			padPlain(fleetAppliedText(ms, snap.TargetShort), shaW, false) + " " +
			padPlain(ms.StateText(), stateW, false) + " " +
			padPlain(waited, waitW, true)
		mark := " "
		if i == sel {
			mark = lipgloss.NewStyle().Foreground(cMagenta).Render("›")
		}
		line := mark + lipgloss.NewStyle().Foreground(c).Render(g) + fg.Render(row)
		held := ms.State == fleet.StateHeld
		if ms.LastErr != "" && !held {
			line += " " + bad.Render(truncatePlain(strings.ReplaceAll(ms.LastErr, "\n", " "), 40))
		}
		lines = append(lines, line)
		if held {
			lines = append(lines,
				lipgloss.NewStyle().Foreground(cYellow).Render("    held: "+truncatePlain(ms.LastErr, 76)),
				comment.Render("    move it by hand (dotfiles#171), then r twice to apply"))
		}
		if ms.State == fleet.StateDraining && ms.DrainWhy != "" {
			lines = append(lines, comment.Render("    drains: "+truncatePlain(ms.DrainWhy, 74)))
		}
		lines = append(lines, fleetReindexLines(ms.Reindex, comment, bad)...)
		lines = append(lines, fleetPassLines(ms.Pass, time.Now(), comment, bad)...)
		if ms.Ansible != "" {
			st := comment
			if strings.HasPrefix(ms.Ansible, "FAIL") {
				st = bad
			}
			lines = append(lines, st.Render("    ansible: "+truncatePlain(ms.Ansible, 82)))
		}
		if ms.PatchSummary != "" || len(ms.Patch.Concerns) > 0 {
			st, text := comment, "    patch: "+ms.PatchSummary
			if len(ms.Patch.Concerns) > 0 {
				st, text = bad, text+" — "+strings.Join(ms.Patch.Concerns, "; ")
			}
			lines = append(lines, st.Render(truncatePlain(text, 86)))
		}
		if ms.Pruned != "" {
			st := comment
			if strings.Contains(ms.Pruned, "failed") {
				st = bad
			}
			lines = append(lines, st.Render("    "+truncatePlain(ms.Pruned, 82)))
		}
	}

	lines = append(lines, "")
	if m.statusMsg != "" && time.Since(m.statusAt) < 4*time.Second {
		lines = append(lines, comment.Render(" "+m.statusMsg))
	}
	hint := "s skip wait"
	if m.skipWaitArmed && time.Since(m.skipWaitAt) < skipWaitWindow {
		hint = "s again! skipping drain wait"
	}
	lines = append(lines, comment.Render("p pause/resume · a apply now · "+hint+" · r retry · F/esc close"))
	deweyHint := "↑↓ machine · d reindex its Dewey vaults that need it · D every machine's · x cancel"
	if m.deweyArmed != "" && time.Since(m.deweyArmedAt) < skipWaitWindow {
		if m.deweyArmed == "*" {
			deweyHint = "D again! reindex the Dewey vaults that need it on every machine · f every vault"
		} else {
			deweyHint = "d again! reindex the Dewey vaults that need it on " + m.deweyArmed + " · f every vault"
		}
	}
	lines = append(lines, comment.Render(deweyHint))

	box := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(cBlue).
		Padding(1, 3).
		Render(strings.Join(lines, "\n"))
	return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, box)
}

// fleetRollingMax caps the commit subjects listed when there's no
// summary.
const fleetRollingMax = 5

// fleetRollingLines say what the rollout rolls out: "rolling out 3
// commits from 1a2b3c4", then the agent's summary, else the commits.
func fleetRollingLines(snap fleet.Snapshot, note, fg, dim lipgloss.Style) []string {
	r := snap.Rolling
	if r.Target == "" {
		return nil
	}
	verb := "rolled out "
	if snap.Active || snap.Paused || snap.Blocked || snap.Failed != "" {
		verb = "rolling out "
	}
	head := note.Render(verb + r.Headline())
	switch {
	case r.Pending && r.Summary == "":
		head += dim.Render("  ·  summarizing…")
	case r.Error != "" && r.Summary == "":
		head += dim.Render("  ·  " + truncatePlain(r.Error, 50))
	}
	out := []string{head}
	if r.Summary != "" {
		for _, l := range wrapText(r.Summary, 80) {
			out = append(out, fg.Render("  "+l))
		}
		return out
	}
	for i, k := range r.Commits {
		if i == fleetRollingMax {
			out = append(out, dim.Render(fmt.Sprintf("  … %d more", len(r.Commits)-i+r.More)))
			return out
		}
		out = append(out, note.Render("  "+fleet.ShortSHA(k.SHA)+" ")+fg.Render(truncatePlain(k.Subject(), 70)))
	}
	if r.More > 0 {
		out = append(out, dim.Render(fmt.Sprintf("  … %d more", r.More)))
	}
	return out
}

// fleetReindexMax caps the failed vaults listed under a machine's row.
const fleetReindexMax = 5

// fleetReindexLines are the indented lines under a machine's row for its
// Dewey reindex: the summary, then each vault that failed or was skipped.
func fleetReindexLines(p fleet.ReindexProgress, note, bad lipgloss.Style) []string {
	if p.Note == "" && len(p.Failed) == 0 {
		return nil
	}
	var out []string
	if p.Note != "" {
		out = append(out, note.Render("    dewey: "+truncatePlain(p.Note, 76)))
	}
	for i, f := range p.Failed {
		if i == fleetReindexMax {
			out = append(out, bad.Render(fmt.Sprintf("      ✗ %d more", len(p.Failed)-i)))
			break
		}
		out = append(out, bad.Render("      ✗ "+truncatePlain(strings.ReplaceAll(f, "\n", " "), 74)))
	}
	return out
}

// fleetPassLines are the indented lines under a machine's row for the
// latest Dewey reindex pass you asked for (#139): "reindexing 3/12" or
// its summary, then each vault that failed (✗) or was skipped (–).
func fleetPassLines(p fleet.DeweyPass, now time.Time, note, bad lipgloss.Style) []string {
	if p.Started.IsZero() {
		return nil
	}
	head := "    dewey pass: " + p.Text()
	if p.Running {
		head += " · started " + shortDur(now.Sub(p.Started)) + " ago"
	} else if !p.Ended.IsZero() {
		head += " · " + shortDur(now.Sub(p.Ended)) + " ago"
	}
	out := []string{note.Render(truncatePlain(head, 80))}
	n := 0
	for _, list := range []struct {
		glyph string
		items []string
	}{{"✗", p.Failed}, {"–", p.Skipped}} {
		for _, f := range list.items {
			if n == fleetReindexMax {
				out = append(out, bad.Render(fmt.Sprintf("      %d more", len(p.Failed)+len(p.Skipped)-n)))
				return out
			}
			n++
			out = append(out, bad.Render("      "+list.glyph+" "+truncatePlain(strings.ReplaceAll(f, "\n", " "), 74)))
		}
	}
	return out
}

// fleetReachGlyph renders the machine's reachability column.
func fleetReachGlyph(ms fleet.MachineStatus) string {
	switch ms.State {
	case fleet.StateUnreachable, fleet.StateSkipped:
		return "✗"
	case fleet.StatePending:
		if !ms.Reachable {
			return "·"
		}
	}
	if ms.Reachable {
		return "✓"
	}
	return "·"
}

// ---------------------------------------------------------------------------
// View

func (m *Model) View() string {
	if m.width == 0 || m.height == 0 {
		return "starting gh-hud…"
	}
	if m.fetchErr != "" {
		msg := lipgloss.NewStyle().Foreground(cRed).Bold(true).Render("gh-hud could not reach GitHub") +
			"\n\n" + lipgloss.NewStyle().Foreground(cFg).Render(m.fetchErr) +
			"\n\n" + lipgloss.NewStyle().Foreground(cDim).Render("check `gh auth status` · press q to quit")
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, msg)
	}
	if m.help {
		return m.helpView()
	}
	if m.runView != nil {
		return m.runViewText()
	}
	if m.confirmComment != nil {
		return m.commentConfirmView()
	}
	if m.actionMode {
		return m.actionView()
	}
	if m.planMode {
		return m.planView()
	}
	if m.agentsMode {
		return m.agentsView()
	}
	if m.wsMode {
		return m.workspacesView()
	}
	if m.fleetMode {
		return m.fleetView()
	}
	if m.toolkitMode {
		return m.toolkitView()
	}

	l := layoutFor(m.width)
	lines := []string{m.headerBar(), headerRow(l)}
	maxRows := m.rowsFit()

	switch m.res {
	case nil:
		lines = append(lines, "", lipgloss.NewStyle().Foreground(cComment).Render("   fetching from GitHub…"))
	default:
		vis := m.visible()
		if len(vis) == 0 {
			msg := "✓ nothing needs your attention"
			if m.filter != 0 || m.searchText != "" {
				msg = "nothing matches this filter"
			}
			lines = append(lines, "", lipgloss.NewStyle().Foreground(cGreen).Render("   "+msg))
		}
		rc := rowCtx{me: m.me(), bots: m.bots, now: time.Now(), runs: latestRuns(m.runs)}
		if m.stages != nil {
			stages := m.stages
			rc.stage = func(it model.Item) dispatch.Stage { return stages[it.URL] }
		}
		end := m.offset + maxRows
		if end > len(vis) {
			end = len(vis)
		}
		for i := m.offset; i < end; i++ {
			lines = append(lines, renderRow(vis[i], l, rc, i == m.cursor, i == m.hover))
		}
	}
	for len(lines) < m.height-1 {
		lines = append(lines, "")
	}
	lines = append(lines, m.footer())
	return strings.Join(lines, "\n")
}

// PlainTable renders every item once, for --once (no selection, no paging).
func PlainTable(res *model.FetchResult, cfg *config.Config, termW int, now time.Time) string {
	l := layoutFor(termW)
	rc := rowCtx{me: res.User, bots: model.NewBotFilter(cfg.KnownBots), now: now}
	var b strings.Builder
	b.WriteString(headerRow(l))
	b.WriteString("\n")
	if len(res.Items) == 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(cGreen).Render("  ✓ nothing needs your attention"))
		b.WriteString("\n")
	}
	for _, it := range res.Items {
		b.WriteString(strings.TrimRight(renderRow(it, l, rc, false, false), " "))
		b.WriteString("\n")
	}
	for _, e := range res.Errors {
		b.WriteString(lipgloss.NewStyle().Foreground(cRed).Render("⚠ " + e.Error()))
		b.WriteString("\n")
	}
	for _, c := range res.CutShort {
		b.WriteString(lipgloss.NewStyle().Foreground(cYellow).Render("⚠ cut short: " + c.String()))
		b.WriteString("\n")
	}
	return b.String()
}

// actionKeyLines draws a decided case's actions as numbered keybinds under
// its line — "[1] Re-run ci  [2] Post /ok-to-test" — packing whole entries
// onto as few lines as the width allows (FR-012). A case with no actions
// draws none, exactly as before actions existed (FR-003). Only the first
// nine number: the digit keybinds span 1-9, so a decision over the ceiling
// keeps nine (data-model.md).
//
// The packing is greedy entry-at-a-time rather than wrapText — a keybind
// split across a break, "[2] Post /ok-to-\ntest", wouldn't read as one
// pressable thing.
func actionKeyLines(c dispatch.Case, w int) []string {
	if c.Decision == nil || len(c.Decision.Actions) == 0 {
		return nil
	}
	acts := c.Decision.Actions
	if len(acts) > 9 {
		acts = acts[:9]
	}
	room := max(w-6, 12) // the indent ("      ") spends six columns
	var out []string
	line, used := "", 0
	for i, a := range acts {
		entry := fmt.Sprintf("[%d] %s", i+1, a.Label)
		if used > 0 && used+len("  ")+width(entry) > room {
			out = append(out, line)
			line, used = "", 0
		}
		if used == 0 {
			entry = truncatePlain(entry, room)
		}
		if used > 0 {
			line += "  "
		}
		line += entry
		used += width(entry)
	}
	if line != "" {
		out = append(out, line)
	}
	fg := lipgloss.NewStyle().Foreground(cFg)
	for i, l := range out {
		out[i] = fg.Render("      " + l)
	}
	return out
}

// caseActionForKey is the command a digit runs when it names one of the
// keybinds a case line shows ("1" the case's first action, FR-012).
// claimed says the digit was spent on case intent — true with a command,
// and also when several cases show the same digit and the flash says to
// pick one, so the digit doesn't also switch tabs behind it. An unclaimed
// digit keeps its tab meaning.
func (m *Model) caseActionForKey(key string, cur dispatch.PlanRow, have bool) (cmd tea.Cmd, claimed bool) {
	if len(key) != 1 || key[0] < '1' || key[0] > '9' {
		return nil, false // "0" and longer keys stay tab keys
	}
	idx := int(key[0] - '1')
	c, ok := m.actionCaseFor(cur, have)
	if !ok {
		if m.anyCaseActions() {
			m.flash("several cases have actions: select the case's PR first")
			return nil, true
		}
		return nil, false
	}
	if idx >= len(c.Decision.Actions) {
		return nil, false // digits past the shown keybinds keep their meaning
	}
	a := c.Decision.Actions[idx]
	m.flash("running " + a.Label + "…")
	b, caseID := m.backend, c.ID
	return func() tea.Msg {
		res, err := b.ExecuteCaseAction(ctx(), caseID, idx)
		return caseActionDoneMsg{label: a.Label, caseID: caseID, index: idx, res: res, err: err}
	}, true
}

// actionCaseFor is the case whose keybinds digits run: the selected PR's
// case, else the only decided case with actions — the same rule Y/N use
// for proposals, so one selection rule serves both.
func (m *Model) actionCaseFor(cur dispatch.PlanRow, have bool) (dispatch.Case, bool) {
	var only []dispatch.Case
	for _, c := range m.cases {
		if c.Decision == nil || len(c.Decision.Actions) == 0 {
			continue
		}
		only = append(only, c)
		if have && cur.Item.Repo == c.Repo && (slices.Contains(c.PRs, cur.Item.Num) ||
			(c.Decision.Kind == dispatch.DecideLinkFix && cur.Item.Num == c.Decision.FixPR)) {
			return c, true
		}
	}
	if len(only) == 1 {
		return only[0], true
	}
	return dispatch.Case{}, false
}

// anyCaseActions says whether any open case shows action keybinds.
func (m *Model) anyCaseActions() bool {
	for _, c := range m.cases {
		if c.Decision != nil && len(c.Decision.Actions) > 0 {
			return true
		}
	}
	return false
}

// undoWindow is how long a window stands once its answer says
// pending_undo — FR-010's ~5 s. The hub's own window (dispatch's
// undoWindow, never on the wire: the answer carries result and status
// alone, FR-014) is the authority; this copy only draws the countdown
// and decides when the line goes.
const undoWindow = 5 * time.Second

// undoKey names one window by the pair it hangs on — its case and the
// action's index within the decision — the pair a tap addresses
// (FR-019) and a cancel addresses back (CancelPendingAction).
type undoKey struct {
	caseID string
	index  int
}

// undoEntry is one window the TUI knows is open (T043): the pair it
// hangs on, the label it ran under, its case's repo and PRs (how a
// cancel's selection matches it), and when it closes.
type undoEntry struct {
	key    undoKey
	repo   string
	prs    []int
	label  string
	closes time.Time
}

// openUndo records the window a pending_undo answer opened (FR-010).
// Only the answer can: the tap alone can't know its claim will win
// (FR-019) or that the action's tier opens a window at all. The repo
// and PRs come from the case as this snapshot sees it — what a
// cancel's selection matches by, worth holding even if a fresh
// snapshot drops the case before the window closes.
func (m *Model) openUndo(msg caseActionDoneMsg, now time.Time) {
	e := undoEntry{
		key:    undoKey{caseID: msg.caseID, index: msg.index},
		label:  msg.label,
		closes: now.Add(undoWindow),
	}
	for _, c := range m.cases {
		if c.ID == msg.caseID {
			e.repo, e.prs = c.Repo, append([]int(nil), c.PRs...)
			break
		}
	}
	m.undo = append(m.undo, e)
}

// undoLines draws a case's open windows (T043, FR-010, research
// decision 7): one status line under its keybinds per pending_undo
// answer still standing — "⏸ undo [u] Push a no-op commit · 3s" — the
// affordance the window owes: u cancels it (through the hub, whose
// timer is the authority), and the count is the time its window has
// left. A closed window draws nothing — the hub's own outcome is its
// business from there — and a case with no window draws none, exactly
// as before (FR-003).
func (m *Model) undoLines(c dispatch.Case, now time.Time, w int) []string {
	st := lipgloss.NewStyle().Foreground(cYellow)
	room := max(w-6, 12) // the indent ("      ") spends six columns
	var out []string
	for _, u := range m.undo {
		if u.key.caseID != c.ID || !now.Before(u.closes) {
			continue
		}
		line := fmt.Sprintf("⏸ undo [u] %s · %s", u.label, shortDur(u.closes.Sub(now)))
		out = append(out, st.Render("      "+truncatePlain(line, room)))
	}
	return out
}

// cancelOpenUndo is what u runs on the Plan tab: cancel the open window
// whose case the selection names — the same case-finding rule the
// digits and Y/N use — else the newest standing window, the last line
// drawn. A 5 s window can't wait on the selection round trip the digits
// ask for, and a cancel is only ever safe: it stops a side effect, it
// never starts one, so taking the newest costs at most another press.
// Nothing standing, u says so and leaves the hub alone. The cancel goes
// back through the hub (CancelPendingAction) — the window is the hub's
// to close — and its answer lands as undoDoneMsg.
func (m *Model) cancelOpenUndo(cur dispatch.PlanRow, have bool) tea.Cmd {
	now := time.Now()
	var picked *undoEntry
	for i := range m.undo {
		u := &m.undo[i]
		if !now.Before(u.closes) {
			continue // past its time: not standing, not cancellable here
		}
		if have && cur.Item.Repo == u.repo && slices.Contains(u.prs, cur.Item.Num) {
			picked = u
			break // the selection names one; it wins over the newest
		}
		picked = u
	}
	if picked == nil {
		m.flash("no undo window to cancel")
		return nil
	}
	m.flash("cancelling " + picked.label + "…")
	b, key := m.backend, picked.key
	return func() tea.Msg {
		res, err := b.CancelPendingAction(ctx(), key.caseID, key.index)
		return undoDoneMsg{key: key, res: res, err: err}
	}
}

// dropUndo takes a window out of the list; the cancel's own answer is
// the only caller, so the line goes exactly when the hub says the
// window did.
func (m *Model) dropUndo(key undoKey) {
	kept := m.undo[:0]
	for _, u := range m.undo {
		if u.key != key {
			kept = append(kept, u)
		}
	}
	m.undo = kept
}

// pruneUndo sweeps the windows past their time: their lines can't draw
// and u can't cancel them, so the list shouldn't hold them. The clock's
// tick calls it.
func (m *Model) pruneUndo(now time.Time) {
	kept := m.undo[:0]
	for _, u := range m.undo {
		if now.Before(u.closes) {
			kept = append(kept, u)
		}
	}
	m.undo = kept
}

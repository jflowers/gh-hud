// Package hub is gh-hud's engine: it fetches, dispatches, and decides what
// deserves an alert, independent of any one client. The TUI is its first
// client (see PLAN-hub.md).
package hub

import (
	"fmt"
	"strings"
	"time"

	"github.com/mattn/go-runewidth"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/notify"
	"github.com/jflowers/gh-hud/internal/releases"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// AlertTitle is the title every gh-hud desktop alert carries.
const AlertTitle = "gh-hud"

// AlertType says what an alert is about.
type AlertType int

const (
	// AlertReady: one of my PRs became ready for a human maintainer.
	AlertReady AlertType = iota
	// AlertBlocked: a dispatched agent has waited on a human too long.
	AlertBlocked
	// AlertRunFinished: a dispatched run ended.
	AlertRunFinished
	// AlertToolRelease: a tool released, and its rollout waits for you.
	AlertToolRelease
	// AlertToolkitTarget: a repo in a tool rollout waits for you: its
	// scaffold was held for a look, refused, failed, or fails CI.
	AlertToolkitTarget
	// AlertReindexFailed: an automatic Dewey reindex of a checkout failed.
	AlertReindexFailed
	// AlertUpkeepFailed: a fleet checkout's upkeep failed, e.g. pushing
	// leftovers to the fork; the checkout is as it was.
	AlertUpkeepFailed
	// AlertReleaseDue: the supervisor answered a release_due case: a
	// release, or what to wrap up first, waits for you (#550).
	AlertReleaseDue
	// AlertToolkit: a tool rollout moved on: its pin PR opened or merged,
	// a step failed, it finished, or scaffolds drifted from the pins.
	AlertToolkit
	// AlertReleaseWaiting: a release run waits on your review, which
	// gh-hud didn't give (#829).
	AlertReleaseWaiting
	// AlertRunnerUnavailable: a runner can't run — a pipeline step's, so
	// the step didn't start and gh-hud won't run it another way, or a
	// case's supervisor kind (the Claude harness failed: logged out,
	// rate-limited, missing, its isolated setup, or any other failure)
	// — and the case waits on you (#1011, supervisor-claude-backend
	// FR-006).
	AlertRunnerUnavailable
	// AlertObjectionWindow: a delegated epic_plan opened its objection
	// window (specs/259 FR-011) — the plan applies when the window's
	// counted hours elapse, unless you object first (ref is the epic's
	// owner/repo#N).
	AlertObjectionWindow
)

// Alert is one thing worth interrupting the operator for. It stays
// structured so each client can present it natively; Text is the
// plain-text rendering desktop notifications use.
type Alert struct {
	Type    AlertType
	Ref     string
	Run     *dispatch.Run     // AlertRunFinished
	Session *dispatch.Session // AlertBlocked
	Text    string
}

// Alerter turns successive refreshes into alerts, each at most once. It
// remembers what it has seen between calls and is not safe for concurrent
// use.
type Alerter struct {
	notify       bool
	blockedAfter time.Duration // 0 disables blocked alerts

	// ready: refs of my maintainer-ready PRs (nil until seeded).
	ready map[string]bool
	// blocked: session IDs already alerted for the current block.
	blocked map[string]bool
	// finished: IDs of runs seen finished (nil until seeded).
	finished map[string]bool
	// proposed: IDs of proposed toolkit rollouts (nil until seeded).
	proposed map[string]bool
	// targets: toolkit targets waiting on you, by ToolkitTargetKey (nil
	// until seeded).
	targets map[string]bool
	// reindexFails: failed reindexes already alerted, by checkout and time.
	reindexFails map[string]bool
	// upkeepFails: failed upkeeps already alerted, by checkout and error.
	upkeepFails map[string]bool
	// releaseDue: release_due answers already seen, by case and decision
	// time (nil until seeded).
	releaseDue map[string]bool
	// waiting: release runs waiting on you already alerted, by repo, run
	// and attempt (nil until seeded).
	waiting map[string]bool
	// runnersDown: steps whose runner can't run already alerted, by ref,
	// step and reason.
	runnersDown map[string]bool
	// runnerFails: runner-unavailable alerts already raised, by case,
	// supervisor kind and canonical reason code — the time each last
	// alerted, so the dedup window can age. Each pass prunes entries
	// past the hour the window gives a key, so the map holds live
	// episodes only: a case that stops waiting and fails again within
	// the hour stays the one episode FR-006 silences, and a closed
	// case's key doesn't outlive its window.
	runnerFails map[string]time.Time
}

// ReleasesWaiting alerts once per release run attempt that starts
// waiting on your review. The first call only seeds, so runs that waited
// when gh-hud started stay quiet (the Releases view lists them).
func (a *Alerter) ReleasesWaiting(rs releases.Snapshot) []Alert {
	seen := map[string]bool{}
	var fresh []releases.Waiting
	for _, r := range rs.Repos {
		for _, w := range r.Waiting {
			key := fmt.Sprintf("%s|%d|%d", w.Repo, w.RunID, w.Attempt)
			seen[key] = true
			if a.waiting != nil && !a.waiting[key] {
				fresh = append(fresh, w)
			}
		}
	}
	first := a.waiting == nil
	a.waiting = seen
	if first || !a.notify || len(fresh) == 0 {
		return nil
	}
	out := make([]Alert, 0, len(fresh))
	for _, w := range fresh {
		what := w.Repo
		if w.Tag != "" {
			what += " " + w.Tag
		}
		out = append(out, Alert{Type: AlertReleaseWaiting, Ref: w.Repo,
			Text: clipText(fmt.Sprintf("%s waits on your review (%s), started by %s: %s", what, strings.Join(w.EnvNames(), ", "), w.Actor, w.Reason), 200)})
	}
	return out
}

// ReleaseDue alerts once per answer the supervisor gives a release_due
// case. The first call only seeds, so answers that stood when gh-hud
// started stay quiet.
func (a *Alerter) ReleaseDue(cases []dispatch.Case) []Alert {
	seen := map[string]bool{}
	var fresh []dispatch.Case
	for _, c := range cases {
		if c.Kind != dispatch.CaseReleaseDue || c.Decision == nil {
			continue
		}
		key := c.ID + "|" + c.Decision.Decided.String()
		seen[key] = true
		if a.releaseDue != nil && !a.releaseDue[key] {
			fresh = append(fresh, c)
		}
	}
	first := a.releaseDue == nil
	a.releaseDue = seen
	if first || !a.notify || len(fresh) == 0 {
		return nil
	}
	out := make([]Alert, 0, len(fresh))
	for _, c := range fresh {
		out = append(out, Alert{Type: AlertReleaseDue, Ref: c.Repo,
			Text: fmt.Sprintf("A release of %s is due: %s", c.Repo, clipText(c.Decision.Summary, 160))})
	}
	return out
}

// clipText is s on one line, cut to n runes with an ellipsis.
func clipText(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// RunnersDown alerts once per item, step and reason for a pipeline step
// that didn't start because its runner can't run, or because its
// pipeline couldn't be chosen (a choice that failed names no runner,
// and none is invented). It isn't seeded: the dispatcher keeps these
// in memory, so after a restart a step that still can't run fails
// again and alerts once more.
func (a *Alerter) RunnersDown(downs []dispatch.RunnerDown) []Alert {
	seen := map[string]bool{}
	var out []Alert
	for _, r := range downs {
		key := r.Ref + "|" + r.Step + "|" + r.Why
		seen[key] = true
		if a.runnersDown[key] || !a.notify {
			continue
		}
		// A choice that failed names no runner; an empty one here
		// would read as a runner literally named "".
		cause := r.Runner + " can't run"
		if r.Runner == "" {
			cause = "its pipeline can't be chosen"
		}
		out = append(out, Alert{Type: AlertRunnerUnavailable, Ref: r.Ref,
			Text: fmt.Sprintf("%s: the %s step didn't start: %s: %s", r.Ref, r.Step, cause, clipText(r.Why, 200))})
	}
	a.runnersDown = seen
	return out
}

// noteRunnerFail records one sighting of a runner-failure key and
// reports whether it is news. The seen set is the Alerter's memory of
// the last hour of failures — one sighting per (item, kind, code) —
// so a sighting inside the hour's dedup window is old news, while a
// fresh key, or one the hour has released, starts its window now.
func (a *Alerter) noteRunnerFail(key string, now time.Time) bool {
	if last, ok := a.runnerFails[key]; ok && now.Sub(last) < time.Hour {
		return false
	}
	if a.runnerFails == nil {
		a.runnerFails = map[string]time.Time{}
	}
	a.runnerFails[key] = now
	return true
}

// RunnerUnavailable raises #1011's runner-unavailable alert
// (supervisor-claude-backend-FR-006): a case's supervisor kind can't
// run at all — the Claude harness failed (FR-005) — and the case waits
// on you. One alert per (item, kind, canonical reason code) an hour:
// the key is the case, the supervisor kind and FR-006's code — never
// the raw sanitized detail, which rides in the body clipped to 200
// chars; a different code is a separate key. No first-call seeding:
// waits live in the dispatcher's memory, so any wait the first pass
// sees began after gh-hud started and is news. The seen set stays
// current even with alerts off, so turning them on can't replay the
// hour that already passed.
func (a *Alerter) RunnerUnavailable(cases []dispatch.Case, now time.Time) []Alert {
	var out []Alert
	// The window is also each key's life: an entry past the hour can
	// never silence a future alert again — the dedup check below would
	// let it through — so the pass that walks the cases prunes it, and
	// the map stays bounded by the failures of the last hour.
	for k, last := range a.runnerFails {
		if now.Sub(last) >= time.Hour {
			delete(a.runnerFails, k)
		}
	}
	for _, c := range cases {
		if !c.Waiting {
			continue
		}
		key := c.ID + "|" + c.WaitKind + "|" + c.WaitCode
		if !a.noteRunnerFail(key, now) {
			continue
		}
		if !a.notify {
			continue
		}
		out = append(out, Alert{Type: AlertRunnerUnavailable, Ref: runnerRef(c),
			Text: "the supervisor can't run " + runnerRef(c) + ": " + clipText(c.WaitReason, 200)})
	}
	return out
}

// runnerRef names a waiting case for its alert: the repo and check a
// shared group carries, the repo#PR the case kinds that have one.
func runnerRef(c dispatch.Case) string {
	if c.PR > 0 {
		return fmt.Sprintf("%s#%d", c.Repo, c.PR)
	}
	if c.Check != "" {
		return c.Repo + " " + c.Check
	}
	return c.Repo
}

// NewAlerter builds an Alerter from the notify settings in cfg.
func NewAlerter(cfg *config.Config) *Alerter {
	return &Alerter{
		notify:       cfg.Notify,
		blockedAfter: time.Duration(cfg.BlockedNotifySecs) * time.Second,
	}
}

// SetConfig takes on reloaded notify settings, keeping what it has seen.
func (a *Alerter) SetConfig(cfg *config.Config) {
	a.notify = cfg.Notify
	a.blockedAfter = time.Duration(cfg.BlockedNotifySecs) * time.Second
}

// Items alerts for each of my PRs that just became ready for a human
// maintainer review. The first fetch after startup only seeds the seen
// set, so pre-existing ready PRs stay quiet.
func (a *Alerter) Items(user string, items []model.Item) []Alert {
	if !a.notify || user == "" {
		return nil
	}
	ready := map[string]bool{}
	for _, it := range items {
		if it.Cats&model.CatReady != 0 {
			if ref := it.Ref(); ref != "" {
				ready[ref] = true
			}
		}
	}
	prev := a.ready
	a.ready = ready
	if prev == nil {
		return nil
	}
	var out []Alert
	for _, it := range items {
		ref := it.Ref()
		if !ready[ref] || prev[ref] {
			continue
		}
		prev[ref] = true // one alert per ref even if it appears twice
		out = append(out, Alert{Type: AlertReady, Ref: ref, Text: ref + " ready for maintainer review"})
	}
	return out
}

// Sessions alerts once per block when a gh-hud-dispatched agent has been
// blocked longer than the configured limit. Shorter blocks are the
// auto-question plugin deciding; a long one means the question went to a
// human.
func (a *Alerter) Sessions(sessions []dispatch.Session, now time.Time) []Alert {
	if !a.notify || a.blockedAfter <= 0 {
		return nil
	}
	still := map[string]bool{}
	var out []Alert
	for _, s := range sessions {
		if !s.Blocked || s.Task == "" || s.BlockedSince.IsZero() {
			continue
		}
		still[s.ID] = a.blocked[s.ID]
		blockedFor := now.Sub(s.BlockedSince)
		if still[s.ID] || blockedFor < a.blockedAfter {
			continue
		}
		still[s.ID] = true
		where := config.HubMachine
		if s.Machine != "" {
			where = s.Machine
		}
		sess := s
		out = append(out, Alert{
			Type:    AlertBlocked,
			Ref:     s.Ref,
			Session: &sess,
			Text: fmt.Sprintf("%s %s needs input (blocked %s on %s, pane %s)",
				s.Task, s.Ref, blockedFor.Round(time.Minute), where, s.PaneID),
		})
	}
	a.blocked = still
	return out
}

// Runs alerts once per run that finished since the previous call (runs as
// Dispatcher.Runs returns them). The first call only seeds the seen set,
// so runs that ended before gh-hud started stay quiet. The seen set is
// kept current even with alerts off.
func (a *Alerter) Runs(runs []dispatch.Run) []Alert {
	seen := map[string]bool{}
	for _, r := range runs {
		if r.Status != dispatch.RunRunning && r.Status != dispatch.RunBlocked {
			seen[r.ID] = true
		}
	}
	prev := a.finished
	a.finished = seen
	if prev == nil || !a.notify {
		return nil
	}
	var out []Alert
	for _, r := range runs {
		if !seen[r.ID] || prev[r.ID] {
			continue
		}
		run := r
		out = append(out, Alert{Type: AlertRunFinished, Ref: r.Ref, Run: &run, Text: finishedText(r)})
	}
	return out
}

// Toolkit alerts once per toolkit rollout newly proposed since the
// previous call, and once per repo in a rollout that newly waits on you
// (again when it gets a PR to look at). The first call only seeds, so
// what already waited when gh-hud started stays quiet.
func (a *Alerter) Toolkit(snap toolkit.Snapshot) []Alert {
	seen := map[string]bool{}
	waiting := map[string]bool{}
	for _, r := range snap.Rollouts {
		if r.Stage == toolkit.StageProposed {
			seen[r.ID] = true
		}
		for _, t := range ToolkitWaiting(r) {
			waiting[ToolkitTargetKey(r, t)] = true
		}
	}
	prev, prevWaiting := a.proposed, a.targets
	a.proposed, a.targets = seen, waiting
	if prev == nil || !a.notify {
		return nil
	}
	var out []Alert
	for _, r := range snap.Rollouts {
		if !seen[r.ID] || prev[r.ID] {
			continue
		}
		text := fmt.Sprintf("%s %s released (the fleet runs %s): its rollout waits for your go-ahead", r.Tool, r.Version, r.From)
		out = append(out, Alert{Type: AlertToolRelease, Ref: r.ID, Text: text})
	}
	for _, r := range snap.Rollouts {
		for _, t := range ToolkitWaiting(r) {
			if prevWaiting[ToolkitTargetKey(r, t)] {
				continue
			}
			ref := r.ID
			if repo, num, err := model.ParseItemRef(t.URL); err == nil {
				ref = fmt.Sprintf("%s#%d", repo, num)
			}
			out = append(out, Alert{Type: AlertToolkitTarget, Ref: ref, Text: toolkitTargetText(r, t)})
		}
	}
	return out
}

// Workspaces alerts once per failed automatic Dewey reindex that ended
// after since (the hub's start: a reindex runs in the hub, so one that
// ended before it was announced by the hub that ran it). It doesn't
// retry: a reindex that fails again later is a new alert.
func (a *Alerter) Workspaces(ws []dispatch.CheckoutHealth, since time.Time) []Alert {
	if a.reindexFails == nil {
		a.reindexFails = map[string]bool{}
	}
	var out []Alert
	for _, h := range ws {
		r := h.LastReindex
		if r == nil || !r.Failed() || r.At.Before(since) {
			continue
		}
		key := h.Machine + "|" + h.Dir + "|" + r.At.String()
		if a.reindexFails[key] {
			continue
		}
		a.reindexFails[key] = true
		if !a.notify {
			continue
		}
		where := h.Workspace
		if h.Machine != "" {
			where = h.Machine + ":" + where
		}
		out = append(out, Alert{Type: AlertReindexFailed, Ref: where,
			Text: "Dewey reindex failed in " + where + ": " + truncate(r.Err, 120)})
	}
	return append(out, a.upkeepAlerts(ws, since)...)
}

// upkeepAlerts alerts once per checkout and error when its upkeep fails
// (ended after since). Upkeep retries every hour, so the same failure
// again isn't news; a different one, or one after a success, is.
func (a *Alerter) upkeepAlerts(ws []dispatch.CheckoutHealth, since time.Time) []Alert {
	if a.upkeepFails == nil {
		a.upkeepFails = map[string]bool{}
	}
	var out []Alert
	for _, h := range ws {
		u := h.LastUpkeep
		where := h.Workspace + "/" + repoName(h.Repo)
		if h.Machine != "" {
			where = h.Machine + ":" + where
		}
		if u == nil || !u.Failed() {
			if u != nil {
				for k := range a.upkeepFails {
					if strings.HasPrefix(k, h.Machine+"|"+h.Dir+"|") {
						delete(a.upkeepFails, k)
					}
				}
			}
			continue
		}
		key := h.Machine + "|" + h.Dir + "|" + u.Err
		if u.At.Before(since) || a.upkeepFails[key] {
			continue
		}
		a.upkeepFails[key] = true
		if !a.notify {
			continue
		}
		text := "Upkeep failed in " + where + ": " + truncate(u.Err, 120)
		switch {
		case h.IsOverlays():
			where = h.Machine + ":" + h.Dir
			text = "Overlay sync failed on " + h.Machine + ": " + truncate(u.Err, 160)
		case h.Unmanaged:
			where = h.Machine + ":" + h.Dir
			text = "Removing what isn't the fleet's on " + h.Machine + ": " + truncate(u.Err, 160)
		}
		out = append(out, Alert{Type: AlertUpkeepFailed, Ref: where, Text: text})
	}
	return out
}

// repoName is the name part of an owner/name repo.
func repoName(repo string) string {
	if _, name, ok := strings.Cut(repo, "/"); ok {
		return name
	}
	return repo
}

// ToolkitWaiting is a rollout's repos that wait on you. A cancelled
// rollout's don't: you stopped it.
func ToolkitWaiting(r toolkit.Rollout) []toolkit.TargetRun {
	if r.Stage == toolkit.StageCancelled || r.Stage == toolkit.StageProposed {
		return nil
	}
	var out []toolkit.TargetRun
	for _, t := range r.Targets {
		if t.NeedsYou() != "" {
			out = append(out, t)
		}
	}
	return out
}

// ToolkitTargetKey names a waiting repo by why it waits and where to
// look, so a held branch that gets a PR is news again.
func ToolkitTargetKey(r toolkit.Rollout, t toolkit.TargetRun) string {
	return r.ID + " " + t.Target + " " + t.NeedsYou() + " " + t.URL
}

func toolkitTargetText(r toolkit.Rollout, t toolkit.TargetRun) string {
	head := fmt.Sprintf("%s %s on %s", r.Tool, r.Version, t.Target)
	switch why := t.NeedsYou(); why {
	case "held":
		if t.URL != "" {
			return head + " is held for a look: merge its PR once it looks right"
		}
		return head + " is held on " + t.Branch + ": merge it after a look"
	case "CI failing":
		return head + ": the scaffold PR's CI fails"
	default:
		if t.Detail != "" {
			return head + " " + why + ": " + truncate(t.Detail, 120)
		}
		return head + " " + why
	}
}

func finishedText(r dispatch.Run) string {
	text := fmt.Sprintf("%s %s %s %s on %s", r.Status.Glyph(), r.Task, r.Ref, r.Status.Words(), r.Where())
	switch {
	case (r.Status == dispatch.RunFailed || r.Status == dispatch.RunSuperseded) && r.Reason != "":
		text += ": " + truncate(r.Reason, 80)
	case r.Status == dispatch.RunLeftWork:
		text += fmt.Sprintf(": %d item(s) — press i on the row", len(r.Left))
	case r.Status == dispatch.RunUnknown && r.Reason != "":
		text += ": " + truncate(r.Reason, 80)
	}
	return text
}

// truncate cuts s to at most w display columns, ending in an ellipsis
// when cut.
func truncate(s string, w int) string {
	return runewidth.Truncate(s, w, "…")
}

// Post sends each alert to n.
func Post(n notify.Notifier, alerts []Alert) {
	if n == nil {
		return
	}
	for _, a := range alerts {
		n.Notify(AlertTitle, a.Text)
	}
}

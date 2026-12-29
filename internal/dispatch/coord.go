package dispatch

// Coordination: what keeps two agents off one PR, and what moves a PR
// toward merge one step at a time.
//
//   - One dispatcher per state dir. The first gh-hud to start holds an
//     exclusive lock on dispatch.lock and owns dispatch; any other gh-hud
//     on the same state dir follows: it shows runs from state.json but
//     never dispatches, finishes runs, merges or writes state. A follower
//     takes over when the owner exits.
//   - Reservations. A dispatch reserves its PR/issue and its checkout
//     before the slow preflight and holds them until the run is recorded,
//     so a second dispatch can't slip in between the busy checks and the
//     launch.
//   - One auto pass at a time. A refresh that lands while the previous
//     pass is still placing agents skips its pass.
//   - One step per PR. The auto pipeline runs only a PR's most urgent
//     automated task (rebase, ci, feedback, review), and merge comes last.
//     A step that can't run (out of rounds, or a run that changed nothing)
//     holds the PR at "needs you" instead of letting a later step run on a
//     PR that isn't ready for it.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

// ---------------------------------------------------------------------------
// one dispatcher per state dir

// errFollower refuses work in a gh-hud that doesn't own dispatch.
var errFollower = errors.New("another gh-hud owns dispatch")

// errClosing refuses a launch in a gh-hud that is quitting or restarting:
// the agent would outlive the hub with no record of it.
var errClosing = errors.New("gh-hud is stopping, so it starts no agents")

const lockName = "dispatch.lock"

// acquireOwnership takes the dispatch lock without blocking. It returns
// false (and leaves the dispatcher a follower) when another process holds
// it, or once this one is closing: a loop still running after Close must
// not take the lock back from the next gh-hud.
func (d *Dispatcher) acquireOwnership() bool {
	d.ownMu.Lock()
	defer d.ownMu.Unlock()
	if d.lock != nil {
		return true
	}
	if d.closing {
		return false
	}
	path := filepath.Join(d.o().StateDir, lockName)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return false
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return false
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)
	d.lock = f
	// Dewey records what built each index itself now (#138): the old
	// binary-path baselines are dead weight.
	_ = os.Remove(filepath.Join(d.o().StateDir, deweyLegacyBasesName))
	return true
}

// owns reports whether this process owns dispatch, taking ownership over
// when the previous owner has exited. A new owner reloads state.json,
// which the old owner kept current.
func (d *Dispatcher) owns() bool {
	d.ownMu.Lock()
	held := d.lock != nil
	d.ownMu.Unlock()
	if held {
		return true
	}
	if !d.acquireOwnership() {
		return false
	}
	d.mu.Lock()
	d.loadState()
	d.loadQueueLocked()
	d.loadSkipsLocked()
	d.loadDecisionsLocked()
	d.loadProposalsLocked()
	d.loadEpicsLocked()
	d.mu.Unlock()
	return true
}

// Owner reports whether this gh-hud owns dispatch and, when it doesn't,
// the pid of the one that does ("" when unknown).
func (d *Dispatcher) Owner() (bool, string) {
	if d.owns() {
		return true, ""
	}
	data, err := os.ReadFile(filepath.Join(d.o().StateDir, lockName))
	if err != nil {
		return false, ""
	}
	return false, strings.TrimSpace(string(data))
}

// followerErr names the owning process for a refusal.
func (d *Dispatcher) followerErr() error {
	if _, pid := d.Owner(); pid != "" {
		return fmt.Errorf("%w (pid %s): dispatch from that one", errFollower, pid)
	}
	return errFollower
}

// drainPoll is how often Drain looks for launches still in progress.
const drainPoll = 20 * time.Millisecond

// Drain refuses new launches from here on and waits for the ones in
// progress, so each is either on record or undone before Close releases
// the lock: agents are detached, and one that outlives the hub unrecorded
// can be dispatched again by the next. It returns what was still
// launching when ctx ended, nil when nothing was. Cancel the launches'
// own context first, or this waits for them to finish by themselves.
func (d *Dispatcher) Drain(ctx context.Context) []string {
	d.setClosing()
	t := time.NewTicker(drainPoll)
	defer t.Stop()
	for {
		launching := d.launching()
		if len(launching) == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
			return launching
		case <-t.C:
		}
	}
}

func (d *Dispatcher) setClosing() {
	d.ownMu.Lock()
	defer d.ownMu.Unlock()
	d.closing = true
}

func (d *Dispatcher) isClosing() bool {
	d.ownMu.Lock()
	defer d.ownMu.Unlock()
	return d.closing
}

// launching lists the PRs and issues with a launch in progress, sorted.
// Not claims: upkeep and reindexes hold those too, for up to hours, and
// they start no agent.
func (d *Dispatcher) launching() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for _, refs := range d.starting {
		out = append(out, refs...)
	}
	slices.Sort(out)
	return out
}

// Close stops the dispatcher's background work and releases the dispatch
// lock for good: this dispatcher never takes it again. Drain first, so
// no launch loses its record.
func (d *Dispatcher) Close() {
	d.ownMu.Lock()
	defer d.ownMu.Unlock()
	d.closing = true
	if d.bgcancel != nil {
		d.bgcancel()
	}
	if d.lock != nil {
		d.lock.Close()
		d.lock = nil
	}
}

// DrainAndClose composes the quit path: it waits for the launches in
// progress, at most timeout, reports the ones still unfinished, and
// releases the dispatch lock for good. The report is the operator's only
// trace of an agent that may run unrecorded: the next gh-hud doesn't know
// of it, so it can dispatch another. Cancel the hub's context first: with
// the launches' own context cancelled they end by themselves, long before
// a timeout this long.
func (d *Dispatcher) DrainAndClose(timeout time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if left := d.Drain(ctx); len(left) > 0 {
		d.logger()("stopping with launches unfinished after %s, so their agents may run unrecorded: %s", timeout, strings.Join(left, ", "))
	}
	d.Close()
}

// refreshFollowerLocked reloads state.json in a follower when the owner
// has written it since the last read. Caller holds d.mu.
func (d *Dispatcher) refreshFollowerLocked() {
	d.ownMu.Lock()
	owner := d.lock != nil
	d.ownMu.Unlock()
	if owner {
		return
	}
	if st, err := os.Stat(filepath.Join(d.o().StateDir, queueName)); err == nil && !st.ModTime().Equal(d.queueMod) {
		d.loadQueueLocked()
	}
	if st, err := os.Stat(filepath.Join(d.o().StateDir, skipsName)); err == nil && !st.ModTime().Equal(d.skipsMod) {
		d.loadSkipsLocked()
	}
	if st, err := os.Stat(filepath.Join(d.o().StateDir, decisionsName)); err == nil && !st.ModTime().Equal(d.decisionsMod) {
		d.loadDecisionsLocked()
	}
	if st, err := os.Stat(filepath.Join(d.o().StateDir, proposalsName)); err == nil && !st.ModTime().Equal(d.proposalsMod) {
		d.loadProposalsLocked()
	}
	if st, err := os.Stat(filepath.Join(d.o().StateDir, epicsName)); err == nil && !st.ModTime().Equal(d.epicsMod) {
		d.loadEpicsLocked()
	}
	d.loadFullsendLocked()
	d.loadFixesLocked()
	d.loadGateLocked()
	d.loadRecoveriesLocked()
	st, err := os.Stat(filepath.Join(d.o().StateDir, "state.json"))
	if err != nil || st.ModTime().Equal(d.stateMod) {
		return
	}
	d.loadState()
}

// ---------------------------------------------------------------------------
// reservations

// reserve claims a PR/issue and a checkout for one dispatch until release
// is called. It fails when either is already claimed by a dispatch still
// in preflight or launch, or when gh-hud is stopping. It also lines the dispatch up among the starts
// on m, so the slot check counts those claimed before it (startsAhead).
func (d *Dispatcher) reserve(task Task, ref string, m Machine, dir string) (func(), error) {
	refKey := "ref|" + ref
	dirKey := "dir|" + m.key() + "|" + dir
	d.mu.Lock()
	defer d.mu.Unlock()
	// Checked under mu, so Drain sees every launch that got past this.
	if d.isClosing() {
		return nil, errClosing
	}
	if d.claims == nil {
		d.claims = map[string]string{}
	}
	if by, ok := d.claims[refKey]; ok {
		return nil, fmt.Errorf("%s already being dispatched (%s)", ref, by)
	}
	if by, ok := d.claims[dirKey]; ok {
		return nil, fmt.Errorf("checkout %s already being dispatched (%s)", filepath.Base(dir), by)
	}
	d.claims[refKey] = string(task) + " " + ref
	d.claims[dirKey] = string(task) + " " + ref
	if d.starting == nil {
		d.starting = map[string][]string{}
	}
	d.starting[m.key()] = append(d.starting[m.key()], ref)
	return func() {
		d.mu.Lock()
		delete(d.claims, refKey)
		delete(d.claims, dirKey)
		d.starting[m.key()] = slices.DeleteFunc(d.starting[m.key()], func(r string) bool { return r == ref })
		if len(d.starting[m.key()]) == 0 {
			delete(d.starting, m.key())
		}
		d.mu.Unlock()
	}, nil
}

// startsAhead lists the dispatches to machine key that reserved before
// ref: each is in preflight or launch and will take a slot that the run
// records may not show yet. Only those ahead count, so of starts racing
// for the last slot the first to reserve gets it, rather than each
// refusing for the others. Read it before the records: a start goes on
// record before it releases, so one missing here is there.
func (d *Dispatcher) startsAhead(key, ref string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	starts := d.starting[key]
	if i := slices.Index(starts, ref); i >= 0 {
		starts = starts[:i]
	}
	return slices.Clone(starts)
}

// slotFree refuses a dispatch to m when the agents live there and the
// starts ahead of it (startsAhead) fill m's slots. recs and agents are
// the run records, read after ahead, and m's agent list.
func slotFree(m Machine, ahead []string, recs []Record, agents []herdrAgent) error {
	live := map[string]bool{}
	running := 0
	for _, r := range recs {
		if r.Machine == m.key() && recordLive(r, agents) {
			live[r.Ref] = true
			running++
		}
	}
	if m.Max == 0 {
		return fmt.Errorf("%s takes no dispatch (max_concurrent = 0)", machineLabel(m))
	}
	starting := 0
	for _, r := range ahead {
		if !live[r] { // on record and live already: counted above
			starting++
		}
	}
	if running+starting < m.Max {
		return nil
	}
	if starting == 0 {
		return fmt.Errorf("max_concurrent reached on %s (%d agents running)", machineLabel(m), m.Max)
	}
	return fmt.Errorf("max_concurrent reached on %s (%d agents running, %d starting, %d slots)", machineLabel(m), running, starting, m.Max)
}

// reserved reports whether a dispatch for ref is in preflight or launch.
func (d *Dispatcher) reserved(ref string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.claims["ref|"+ref]
	return ok
}

// ---------------------------------------------------------------------------
// one step per PR

// StageKind is where a PR stands in the auto pipeline.
type StageKind string

const (
	StageNone     StageKind = ""        // nothing automated applies
	StageRunning  StageKind = "running" // an agent is working on it
	StageNext     StageKind = "next"    // the next step will start when a slot frees
	StageWait     StageKind = "wait"    // the step ran recently, or waits for another PR's merge
	StageNeedsYou StageKind = "you"     // the pipeline stopped; a human decides
	StageMerge    StageKind = "merge"   // auto-merge is on, or it's in the merge queue; GitHub merges when the rules pass
)

// Stage is a PR's position in the auto pipeline.
type Stage struct {
	Kind   StageKind
	Task   Task   // the step (empty for merge/none)
	Reason string // why it needs you or waits, in a few words
}

// The stops a run's outcome makes, which the stall sweep may retry
// (recover.go).
const (
	reasonRunFailed  = "last run failed"
	reasonRunUnclear = "last run unclear"
)

// reasonAwaitsTrigger is a labelled issue's wait after a run that went
// well: the issue's workflow starts the next run.
const reasonAwaitsTrigger = "ran; waits for its next trigger"

// AwaitsTrigger reports whether the stage is a labelled issue's wait for
// its next trigger after a run that went well.
func (s Stage) AwaitsTrigger() bool {
	return s.Kind == StageWait && s.Reason == reasonAwaitsTrigger
}

// autoCooldown is how long a task waits before running again on the same
// PR, even when the PR changed.
const autoCooldown = 30 * time.Minute

// pipelineTasks is InferTasks narrowed to the tasks auto-dispatch handles
// for this item, most urgent first.
func pipelineTasks(it model.Item, tasks map[string]config.TaskConfig) []Task {
	var out []Task
	for _, t := range InferTasks(it) {
		tc, _, ok := taskConfig(tasks, t, it)
		if !ok || !autoWants(tc, t, it) {
			continue
		}
		out = append(out, t)
	}
	return out
}

// feedbackDue reports whether a PR has review feedback still to answer:
// an unresolved human thread whose last comment isn't mine, a reviewer
// acting after me, an open thread a review bot left on current code, or
// a bot's changes-requested on the head that I haven't answered. A
// changes-requested decision whose threads are all answered waits for
// the reviewer: that's the state a finished feedback run leaves, and the
// review step's job, not feedback's.
func feedbackDue(it model.Item) bool {
	return it.ThreadOpen > 0 || it.WaitingOn == "me" || it.BotThreadOpen > 0 || it.BotChanges
}

// mergeBlocker says why GitHub won't merge an armed PR when the reason is
// one no pipeline step addresses (an approval, a reviewer's answer), or ""
// while it's on its way in: mergeable, behind, or waiting on its checks.
func mergeBlocker(it model.Item) string {
	if it.MergeState != "BLOCKED" {
		return ""
	}
	switch {
	case it.ReviewDecision == "CHANGES_REQUESTED":
		return "changes requested"
	case it.ReviewDecision == "REVIEW_REQUIRED":
		return "needs approval"
	case it.CI == model.CIPending:
		return "" // required checks still running
	}
	return "blocked by the branch rules"
}

// waitingOnYouLabel is the label a repo's own review bot puts on a PR it may
// never approve (jflowers/dotfiles' reviewer, on changes to CI or secrets).
// I can't approve my own PR either, so only a merge by hand lands it.
const waitingOnYouLabel = "waiting on you"

// mergeByHand says why my PR needs me to act on it, or "" when it doesn't:
// it carries waitingOnYouLabel, isn't on hold, and a required approval is all
// that blocks it (MyMaintainerReady). A PR without the label may still get
// that approval, so it waits (mergeBlocker).
func mergeByHand(it model.Item, am config.AutoMergeConfig) string {
	if !hasLabel(it, waitingOnYouLabel) || holdLabelled(it, am) ||
		it.ReviewDecision != "REVIEW_REQUIRED" || !it.MyMaintainerReady() {
		return ""
	}
	if it.CI == model.CIFail {
		// A check the rules don't require failed. It may be the reviewer
		// itself, which wants a re-run, not a merge; the PR says which.
		return "waiting on you: see the PR's comment"
	}
	return "merge by hand: the reviewer can't approve this"
}

// restingStage is the stage of an item no pipeline step is due for.
func restingStage(it model.Item, am config.AutoMergeConfig, tp *trainPlan) Stage {
	owned := it.Kind == model.KindPR && mergeOwned(it) && am.Covers(it.Repo)
	if owned && it.MergeQueue && it.QueueLeft != "" {
		// Left the queue on this commit, and no ci or rebase step is due
		// to move it on: a person decides.
		return Stage{Kind: StageNeedsYou, Reason: "left the merge queue: " + it.QueueLeftReason()}
	}
	if why := mergeByHand(it, am); why != "" {
		return Stage{Kind: StageNeedsYou, Reason: why}
	}
	if owned && it.AutoMergeOn {
		// Armed but blocked on something no step fixes: it waits on
		// that, not on GitHub to merge it.
		if why := mergeBlocker(it); why != "" {
			return Stage{Kind: StageWait, Reason: why}
		}
		return Stage{Kind: StageMerge, Reason: tp.mergeReason(it)}
	}
	return Stage{}
}

// stageOf works out a PR's stage from its signals and its runs (newest
// first, any refs). Pure: no I/O, so the UI can call it while rendering.
func stageOf(it model.Item, runs []Run, tasks map[string]config.TaskConfig, am config.AutoMergeConfig, tp *trainPlan, now time.Time) Stage {
	ref := it.Ref()
	if ref == "" || (it.Kind != model.KindPR && it.Kind != model.KindIssue) {
		return Stage{}
	}
	var ofRef []Run
	for _, r := range runs {
		if r.Ref == ref {
			ofRef = append(ofRef, r)
		}
	}
	for _, r := range ofRef {
		// A run that isn't live but hasn't been finished yet (the owner is
		// still reading its outcome, or its machine stopped answering)
		// counts as running for as long as a run can last.
		pending := r.Status == RunUnknown && r.FinishedAt == nil && now.Sub(r.StartedAt) < headlessMaxAge
		if r.Status == RunRunning || r.Status == RunBlocked || pending {
			return Stage{Kind: StageRunning, Task: r.Task}
		}
	}
	// A PR in the merge queue is merging: any push (a rebase, a fix) would
	// take it out, so no step starts while it's queued.
	if it.Kind == model.KindPR && it.InMergeQueue {
		return Stage{Kind: StageMerge, Reason: queueReason(it)}
	}
	steps := pipelineTasks(it, tasks)
	if len(steps) == 0 {
		return restingStage(it, am, tp)
	}
	task := steps[0]
	if task == TaskCI {
		if fixed := tp.rearmFor(it); len(fixed) > 0 {
			return Stage{Kind: StageWait, Task: task, Reason: rearmReason(fixed)}
		}
		if g, ok := tp.sharedOnly(it); ok {
			if dec, ok := tp.decided(it); ok {
				if dec.Kind == DecideLinkFix {
					return Stage{Kind: StageWait, Task: task, Reason: dec.stageReason()}
				}
				return Stage{Kind: StageNeedsYou, Task: task, Reason: dec.stageReason()}
			}
			if st, ok := tp.supervising(it); ok {
				return st
			}
			return Stage{Kind: StageNeedsYou, Task: task, Reason: g.reason()}
		}
	}
	tc, rule, _ := taskConfig(tasks, task, it)
	n := 0
	var last *Run
	for i := range ofRef {
		if ofRef[i].Task != task {
			continue
		}
		if isRound(ofRef[i]) {
			n++
		}
		if last == nil {
			last = &ofRef[i]
		}
	}
	// A ci run's finding that still holds: the PR waits on the base branch
	// or the fix, or needs a person to act on GitHub (findings.go).
	if task == TaskCI {
		if f, ok := tp.liveFinding(it, last); ok {
			return f.stage(task)
		}
	}
	// Some rounds run for as long as they take (noRoundLimit): my PR's
	// feedback in a review-app org, a review in a reviewer-bound org,
	// a review someone asked for.
	if limit := tc.RoundLimit(string(task)); limit > 0 && n >= limit && !noRoundLimit(task, it) {
		return Stage{Kind: StageNeedsYou, Task: task, Reason: fmt.Sprintf("%d/%d rounds", n, limit)}
	}
	if last != nil {
		// A finding that lapsed (the base, the checks or the fix PR moved
		// on) no longer explains the run, so the step can run again.
		lapsed := task == TaskCI && last.Finding != nil
		// A review can hold its verdict on a check main doesn't require,
		// which no ci step is due for. Once the checks pass on the same
		// commit the review is worth another go. The new run starts from
		// passing checks, so this can't repeat.
		if task == TaskReview && last.Status == RunOK && checksCleared(last.start, it) {
			lapsed = true
		}
		if task == TaskCI && last.FindingPending && last.Fingerprint == fingerprint(task, it) {
			return Stage{Kind: StageWait, Task: task, Reason: "supervisor reading the run"}
		}
		if last.Fingerprint == fingerprint(task, it) && !lapsed && last.Moot == "" {
			switch last.Status {
			case RunFailed:
				if last.HumanNeeded {
					return Stage{Kind: StageNeedsYou, Task: task, Reason: "a person must decide (see the agent's comment)"}
				}
				return Stage{Kind: StageNeedsYou, Task: task, Reason: reasonRunFailed}
			case RunLeftWork:
				return Stage{Kind: StageNeedsYou, Task: task, Reason: "last run left work"}
			case RunUnknown:
				return Stage{Kind: StageNeedsYou, Task: task, Reason: reasonRunUnclear}
			default:
				// A labelled issue (a by_label rule, such as the weekly
				// dewey-distill trigger) stays open between runs: its
				// workflow comments on it to start the next one, which
				// changes the fingerprint. A run that finished well is
				// done until then, not stuck on you.
				if task == TaskIssue && rule != "" && last.Status == RunOK {
					return Stage{Kind: StageWait, Task: task, Reason: reasonAwaitsTrigger}
				}
				return Stage{Kind: StageNeedsYou, Task: task, Reason: "ran, nothing changed"}
			}
		}
	}
	if reason, ok := tp.hold(it, task); ok {
		return Stage{Kind: StageWait, Task: task, Reason: reason}
	}
	if last != nil {
		if now.Sub(last.StartedAt) < autoCooldown {
			return Stage{Kind: StageWait, Task: task, Reason: "cooldown"}
		}
	}
	return Stage{Kind: StageNext, Task: task}
}

// queueReason is a queued PR's place in the merge queue.
func queueReason(it model.Item) string {
	if it.QueuePosition > 0 {
		return fmt.Sprintf("queued (position %d)", it.QueuePosition)
	}
	return "queued"
}

// Stage reports a PR's stage in the auto pipeline from the given runs
// (as Runs returns them). No I/O.
func (d *Dispatcher) Stage(it model.Item, runs []Run) Stage {
	st := d.stage(it, runs)
	if st.Kind == StageNeedsYou {
		st = d.stallNote(it, st, runs)
	}
	return st
}

// stage is Stage without the stall sweep's note.
func (d *Dispatcher) stage(it model.Item, runs []Run) Stage {
	tp := d.trainSnapshot()
	st := tp.reviewOverlay(it, stageOf(it, runs, d.o().Tasks, d.o().AutoMerge, tp, time.Now()))
	if humanGated(it, d.o().HumanGate) && st.Kind != StageRunning && (it.Kind == model.KindPR || it.Kind == model.KindIssue) {
		return Stage{Kind: StageNeedsYou, Reason: "human gate"}
	}
	if st.Kind != StageRunning && d.fullsendOwnsPR(it) {
		if cs, ok := d.fullsendCaseStage(it); ok {
			return cs
		}
		if st.Kind == StageNext && st.Task.onPRHead() {
			return d.fixStage(it, st)
		}
		if gs, _, ok := d.gateStage(it); ok {
			return gs
		}
	}
	if st.Kind == StageNext && d.skipped(st.Task, it) {
		return Stage{Kind: StageNeedsYou, Task: st.Task, Reason: SkippedReason}
	}
	if st.Kind == StageNext {
		if why := d.labelWhy(it); why != "" {
			return Stage{Kind: StageWait, Task: st.Task, Reason: why}
		}
		// A step whose auto dispatch keeps failing waits out its pause; a
		// hard stop (the repo lacks the command) waits on you.
		if why, hard, ok := d.autoPaused(it.Ref(), fingerprint(st.Task, it), time.Now()); ok {
			if hard {
				return Stage{Kind: StageNeedsYou, Task: st.Task, Reason: why}
			}
			return Stage{Kind: StageWait, Task: st.Task, Reason: why}
		}
	}
	return st
}

// labelWhy says why no machine's label rules take the item (see
// labelRefusal), or "" when one does.
func (d *Dispatcher) labelWhy(it model.Item) string {
	return labelRefusal(d.placementMachines(), it.Labels)
}

// placementMachines are the machines placement may use: the hub, and the
// enabled remotes under the herdr runner.
func (d *Dispatcher) placementMachines() []Machine {
	ms := []Machine{d.localMachine()}
	if d.o().Runner == "herdr" {
		ms = append(ms, d.remoteMachines()...)
	}
	return ms
}

// placesByLabel reports whether any machine placement may use has label
// rules, so an item's labels matter.
func (d *Dispatcher) placesByLabel() bool {
	for _, m := range d.placementMachines() {
		if len(m.Labels) > 0 || len(m.ExcludeLabels) > 0 {
			return true
		}
	}
	return false
}

// humanGated reports whether the item carries the human-gate label
// (case-insensitive): a person handles it, so no agent is sent and it is
// never merged automatically.
func humanGated(it model.Item, label string) bool {
	if label == "" {
		return false
	}
	for _, l := range it.Labels {
		if strings.EqualFold(l, label) {
			return true
		}
	}
	return false
}

// Holds reports whether a PR has an agent step running or still to come,
// so a merge waits for it. Arming auto-merge may go ahead of a review
// (armsAheadOfReview).
func (s Stage) Holds() bool {
	return s.Kind == StageRunning || s.Kind == StageNext || s.Kind == StageWait
}

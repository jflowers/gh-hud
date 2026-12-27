// Package fleet implements the GitOps fleet coordinator: it watches a
// dotfiles repo branch and rolls every machine (workers first, hub last)
// forward to green commits, one machine at a time, draining live agents
// before each apply and pausing the rollout on failure.
package fleet

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/selfrestart"
)

// State is one machine's rollout state.
type State string

const (
	StateCurrent  State = "current"  // applied sha == target
	StatePending  State = "pending"  // waiting for its turn
	StateDraining State = "draining" // marked draining, waiting for agents to exit
	// StatePatching is fleet-ansible running for the machine, on the hub,
	// before its apply (ansible.go).
	StatePatching State = "patching"
	StateApplying State = "applying" // fleet-apply <sha> running
	// StateReindexing is shown, never held: a current machine whose
	// rollout Dewey reindex is still running (dewey.go).
	StateReindexing  State = "reindexing"
	StateVerifying   State = "verifying"   // --check/--status confirmation
	StateFailed      State = "failed"      // apply or verify failed; rollout paused
	StateUnreachable State = "unreachable" // last probe failed
	StateSkipped     State = "skipped"     // bypassed this round (was unreachable)
	// StateHeld is a machine whose range changes its static IP
	// (staticip.go): bypassed until a person moves it and lets the
	// change through (RetryHeld).
	StateHeld State = "held"
)

const (
	drainCheckEvery = 5 * time.Second  // drain gate re-check cadence
	applyTimeout    = 30 * time.Minute // fleet-apply can install toolchains
	verifyTimeout   = 2 * time.Minute
	errTailLines    = 20 // last output lines kept for a failure
	errTailMax      = 2000
)

// Scheduler is the dispatch surface the coordinator needs: draining a
// machine removes it from agent placement, and LiveOn reports the live
// load the drain gate waits on. *dispatch.Dispatcher implements it.
type Scheduler interface {
	SetDraining(names ...string)
	LiveOn(ctx context.Context, machine string) (records, agents int, ok bool)
}

// Options configures a Coordinator. Everything but Config and Machines has
// a production default and exists for tests.
type Options struct {
	Config    config.FleetConfig
	Machines  []dispatch.Machine // rollout targets in order, local hub last
	StateDir  string             // default ~/.local/state/gh-hud (fleet.json)
	Scheduler Scheduler          // dispatch drain gate + placement (optional)
	// Dewey reindexes a machine's vaults when its apply changes the Dewey
	// binary, per dewey_reindex (dewey.go). Optional: nil does nothing.
	Dewey    Dewey
	GH       GH       // target/CI source (default: gh CLI)
	Runner   Runner   // fleet-apply runner (default: ssh/local exec)
	Notifier Notifier // alerts (default: herdr notification)
	Clock    Clock    // default: wall clock
	// BinaryChanged says how the gh-hud binary differs from the running
	// one after a local apply ("" for unchanged); the restart banner shows
	// only then. Default: compare PATH's gh-hud with the start-time binary.
	BinaryChanged func() string
	// SelfRestart says the hub restarts itself into a replaced binary, so
	// the banner says it will instead of asking for a restart.
	SelfRestart bool
	// Summarize asks an agent what a rollout's commit range changes
	// (summary.go). Optional: nil lists the commits only.
	Summarize Summarizer
	// Dotfiles is the hub's clone of Config.Repo that fleet-ansible is
	// exported from (ansible.go); "" is the chezmoi source.
	Dotfiles string
	// PatchEvery overrides the patch-metrics read cadence (patchstate.go);
	// 0 means the default. Tests set it so Run reads fast.
	PatchEvery time.Duration
}

// Coordinator runs the GitOps rollout. All state mutation happens on the
// Run goroutine (or synchronously inside a poll); Snapshot and the controls
// are thread-safe.
type Coordinator struct {
	opts       Options
	pollEvery  time.Duration
	patchEvery time.Duration
	maxWait    time.Duration
	isLocal    map[string]bool

	mu              sync.Mutex
	target          string
	ci              CIResult
	blocked         bool
	paused          bool
	banner          string
	lastErr         string
	skipWait        bool
	rolloutDone     bool
	notifiedBlocked string
	// done is this rollout's record for its completion notification
	// (done.go): when it started, the machines it applied to, and which
	// notices went out. Kept in fleet.json so a hub restart neither loses
	// it nor sends a notice twice.
	done     rolloutRecord
	machines []*machineState

	wake chan struct{}
	// passWork counts the running Dewey reindex passes (deweypass.go).
	passWork sync.WaitGroup
	// rolling is what the rollout rolls out (summary.go); rollingWork
	// counts its read.
	rolling     Rolling
	rollingWork sync.WaitGroup
	// announceWork counts the completion notices being posted to
	// Alertmanager (done.go).
	announceWork sync.WaitGroup
}

// machineState is one machine's rollout progress.
type machineState struct {
	Name         string
	State        State
	Applied      string // last probed fleet-apply --status sha
	AppliedAt    time.Time
	Reachable    bool
	LastErr      string
	DrainStart   time.Time
	WaitNotified bool // max_wait notification sent for this drain
	// NoDrain is a rollout to a commit range that only bumps pins
	// (pinonly.go): the machine applies with its agents running.
	// DrainWhy is why it drains instead ("" when it doesn't).
	NoDrain  bool
	DrainWhy string
	// DeweyBefore is the machine's Dewey binary before this rollout's
	// apply ("" = not read); kept until the machine is current, so a retry
	// or a resumed rollout still sees the change. deweyBeforeErr is why it
	// couldn't be read.
	DeweyBefore    string
	deweyBeforeErr string
	Reindex        ReindexProgress // this rollout's Dewey reindex
	// Pass is the latest Dewey reindex pass a person asked for
	// (deweypass.go); passCancel stops it while it runs.
	Pass       DeweyPass
	passCancel context.CancelFunc
	// ReindexRunning is the rollout's Dewey reindex still going (it runs
	// after the apply verifies); reindexCancel stops it.
	ReindexRunning bool
	reindexCancel  context.CancelFunc
	// Pruned is what pruning unused tool versions after the machine's
	// last verified apply did (prune.go); "" before one ran.
	Pruned string
	// AnsibleWhy is why this rollout runs fleet-ansible for the machine
	// before its apply ("" when it doesn't); Ansible is the last
	// fleet-ansible verdict (ansible.go).
	AnsibleWhy string
	Ansible    string
	// Patch is what the machine's patch metrics said when last read
	// (patchstate.go); PatchSince is when each patch condition was first
	// seen, for the thresholds (kept in fleet.json). patchReadOK is
	// whether a read has ever succeeded this run; until one does, a
	// failed read leaves the counts unknown (-1).
	Patch       PatchState
	PatchSince  map[string]time.Time
	patchReadOK bool
	// Held is the static IP change the machine is held for, HoldOK the
	// one a person let through with Retry, HoldNotified the last one they
	// were told of (staticip.go). All three clear once it's current.
	Held, HoldOK, HoldNotified string
	// ahead is what a probe said while the machine waited behind a busy
	// one (ahead.go), kept until it drains or the target changes.
	ahead *probeResult
}

// New builds a Coordinator, defaulting unset options and loading
// fleet.json so a restart resumes where the last run left off.
func New(opts Options) (*Coordinator, error) {
	if len(opts.Machines) == 0 {
		return nil, fmt.Errorf("fleet: no machines configured")
	}
	def := config.DefaultFleet()
	poll, err := time.ParseDuration(opts.Config.Poll)
	if err != nil || poll <= 0 {
		poll, _ = time.ParseDuration(def.Poll)
	}
	maxWait, err := time.ParseDuration(opts.Config.MaxWait)
	if err != nil || maxWait <= 0 {
		maxWait, _ = time.ParseDuration(def.MaxWait)
	}
	patchEvery := opts.PatchEvery
	if patchEvery <= 0 {
		patchEvery = patchReadEvery
	}
	if opts.Config.Repo == "" {
		opts.Config.Repo = def.Repo
	}
	if opts.Config.Branch == "" {
		opts.Config.Branch = def.Branch
	}
	if opts.StateDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		opts.StateDir = filepath.Join(home, ".local", "state", "gh-hud")
	}
	if err := os.MkdirAll(opts.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("fleet state dir: %w", err)
	}
	if opts.GH == nil {
		opts.GH = NewGHClient(gh.New())
	}
	if opts.Runner == nil {
		opts.Runner = newMachineRunner(opts.Machines)
	}
	if opts.Notifier == nil {
		opts.Notifier = herdrNotifier{}
	}
	if opts.Clock == nil {
		opts.Clock = wallClock{}
	}
	if opts.BinaryChanged == nil {
		w := selfrestart.New()
		opts.BinaryChanged = func() string {
			what, _ := w.Changed()
			return what
		}
	}
	c := &Coordinator{
		opts:       opts,
		pollEvery:  poll,
		patchEvery: patchEvery,
		maxWait:    maxWait,
		isLocal:    map[string]bool{},
		ci:         CIResult{Status: CIUnknown, Detail: "target not polled yet"},
		wake:       make(chan struct{}, 1),
	}
	for _, m := range opts.Machines {
		c.isLocal[m.Name] = m.Local
		c.machines = append(c.machines, &machineState{Name: m.Name, State: StatePending})
	}
	c.loadPersisted()
	c.mu.Lock()
	c.syncDrainLocked()
	c.mu.Unlock()
	return c, nil
}

// Run drives the coordinator until ctx is canceled: it polls the target
// every poll interval, re-checks drain gates every few seconds, and reacts
// to control wakes immediately.
func (c *Coordinator) Run(ctx context.Context) {
	c.resumeRange(ctx)
	c.poll(ctx)
	pollT := time.NewTicker(c.pollEvery)
	drainT := time.NewTicker(drainCheckEvery)
	patchT := time.NewTicker(c.patchEvery)
	defer pollT.Stop()
	defer drainT.Stop()
	defer patchT.Stop()
	// Patch metrics are read on their own goroutine, one pass at a time,
	// so a slow machine never holds up a rollout step (patchstate.go).
	patchBusy := make(chan struct{}, 1)
	readPatches := func() {
		select {
		case patchBusy <- struct{}{}:
		default:
			return // the last pass is still reading
		}
		go func() {
			defer func() { <-patchBusy }()
			c.readPatchStates(ctx)
		}()
	}
	readPatches()
	for {
		select {
		case <-ctx.Done():
			return
		case <-patchT.C:
			readPatches()
		case <-c.wake:
			c.poll(ctx)
		case <-pollT.C:
			c.poll(ctx)
		case <-drainT.C:
			c.step(ctx)
		}
	}
}

// poll fetches the branch head and CI verdict, updates the rollout target,
// and steps the rollout when the gate is open. Unreachable machines are
// retried here (once per poll).
func (c *Coordinator) poll(ctx context.Context) {
	c.mu.Lock()
	for _, ms := range c.machines {
		if ms.State == StateUnreachable || ms.State == StateSkipped {
			ms.State = StatePending // retry on the next poll
		}
	}
	c.mu.Unlock()

	sha, err := c.opts.GH.HeadSHA(ctx, c.opts.Config.Repo, c.opts.Config.Branch)
	if err != nil {
		c.mu.Lock()
		c.lastErr = err.Error()
		c.mu.Unlock()
	} else {
		ci := c.ciResult(ctx, sha)
		c.mu.Lock()
		c.lastErr = ""
		if sha != c.target {
			c.newTargetLocked(sha)
		}
		c.ci = ci
		switch ci.Status {
		case CIGreen:
			c.blocked = false
		case CIPending, CIUnknown:
			// wait; not a failure
		case CIFailed, CINoChecks:
			c.blocked = true
			if c.notifiedBlocked != sha {
				c.notifiedBlocked = sha
				c.notifyLocked("fleet target blocked: "+shortSHA(sha), ci.Detail)
			}
		}
		c.persistLocked()
		c.mu.Unlock()
	}
	c.step(ctx)
}

// ciResult evaluates the CI gate for sha (green when require_ci is off).
func (c *Coordinator) ciResult(ctx context.Context, sha string) CIResult {
	if !c.opts.Config.RequireCI {
		return CIResult{CIGreen, "CI gate off (require_ci = false)"}
	}
	runs, err := c.opts.GH.CheckRuns(ctx, c.opts.Config.Repo, sha)
	if err != nil {
		return CIResult{CIUnknown, err.Error()}
	}
	return evaluateCheckRuns(runs)
}

// op is the rollout's next action for the active machine.
type op int

const (
	opNone  op = iota // nothing to do (waiting, paused, or complete)
	opProbe           // fleet-apply --status
	opDrain           // check the drain gate (may lead into apply)
)

// step advances the rollout until it must wait. The CI/pause gate is
// checked here so the drain ticker never probes machines on its own.
// State mutation happens under c.mu; I/O runs without it so Snapshot
// never blocks on ssh.
func (c *Coordinator) step(ctx context.Context) {
	if !c.gateOpen() {
		return
	}
	for {
		c.mu.Lock()
		name, next := c.planLocked()
		c.mu.Unlock()
		switch next {
		case opNone:
			return
		case opProbe:
			if c.doProbe(ctx, name) {
				return
			}
		case opDrain:
			if c.doDrain(ctx, name, false) && !c.rollAhead(ctx, name) {
				return
			}
		}
	}
}

// gateOpen reports whether the rollout may touch a machine: a target with
// green CI, not paused or blocked.
func (c *Coordinator) gateOpen() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.paused && !c.blocked && c.target != "" && c.ci.Status == CIGreen
}

// planLocked picks the first machine that still needs work and what to do
// with it. Machines earlier in the order complete first; unreachable
// machines are bypassed for the rest of the round.
func (c *Coordinator) planLocked() (string, op) {
	for _, ms := range c.machines {
		switch ms.State {
		case StateCurrent:
			continue
		case StatePending:
			return ms.Name, opProbe
		case StateDraining:
			return ms.Name, opDrain
		case StateFailed, StatePatching, StateApplying, StateVerifying:
			// Failed machines wait for Retry; patching, applying and
			// verifying only exist transiently inside doDrain.
			return ms.Name, opNone
		case StateUnreachable, StateSkipped, StateHeld:
			continue
		}
	}
	c.finishRolloutLocked()
	// The round is over (nothing else can progress): machines that stayed
	// unreachable were bypassed — mark them skipped until the next poll.
	for _, ms := range c.machines {
		if ms.State == StateUnreachable {
			ms.State = StateSkipped
		}
	}
	c.notifyRoundLocked()
	return "", opNone
}

// finishRolloutLocked records completion once every machine is at target
// and clears the drain set.
func (c *Coordinator) finishRolloutLocked() {
	if c.rolloutDone {
		return
	}
	for _, ms := range c.machines {
		if ms.State != StateCurrent {
			return
		}
	}
	c.rolloutDone = true
	c.syncDrainLocked()
	c.persistLocked()
}

// newTargetLocked starts a fresh rollout for sha: every machine is pending
// again (a failed machine gets a fresh chance on a new commit).
func (c *Coordinator) newTargetLocked(sha string) {
	c.target = sha
	c.banner = ""
	c.blocked = false
	c.rolloutDone = false
	c.skipWait = false
	c.done = rolloutRecord{Target: sha, Started: c.opts.Clock.Now()}
	for _, ms := range c.machines {
		ms.State = StatePending
		ms.LastErr = ""
		ms.WaitNotified = false
		ms.NoDrain, ms.DrainWhy = false, ""
		ms.AnsibleWhy = ""
		ms.ahead = nil
		if !ms.ReindexRunning {
			ms.Reindex = ReindexProgress{}
		}
	}
	c.syncDrainLocked()
	c.persistLocked()
}

// probeResult is what a probe found out about rolling a machine to target:
// its applied sha, or why it couldn't be read (err), and why the range
// needs a drain, runs fleet-ansible, or needs a person ("" for each it
// doesn't).
type probeResult struct {
	target, applied               string
	err                           error
	drainWhy, ansibleWhy, holdWhy string
}

// noDrain reports whether the machine can apply with its agents running.
func (p probeResult) noDrain() bool { return p.drainWhy == "" && p.ansibleWhy == "" }

// probe reads the machine's applied sha, and what the range from it to the
// target means for the machine (pinonly.go, ansible.go, plan.go,
// staticip.go). It changes no machine's state.
func (c *Coordinator) probe(ctx context.Context, name string) probeResult {
	c.mu.Lock()
	p := probeResult{target: c.target}
	c.mu.Unlock()
	out, _, err := c.opts.Runner.Run(ctx, name, "fleet-apply", "--status")
	p.applied, p.err = parseStatus(out), err
	if err != nil || p.applied == p.target {
		return p
	}
	// One compare serves the drain reason, the ansible reason and the
	// range summary: they all read applied...target.
	var cmp Comparison
	var cmpErr error
	if p.applied != "" {
		cmp, cmpErr = c.opts.GH.Compare(ctx, c.opts.Config.Repo, p.applied, p.target)
	}
	p.drainWhy = c.drainReason(ctx, name, p.applied, p.target, cmp, cmpErr)
	p.ansibleWhy = c.ansibleReason(ctx, name, p.applied, p.target, cmp, cmpErr)
	p.holdWhy = c.holdReason(ctx, name, p.applied, p.target, p.ansibleWhy, cmp, cmpErr)
	if c.needsRange(p.applied, p.target) {
		c.recordRange(ctx, p.applied, p.target, cmp, cmpErr)
	}
	return p
}

// settleProbeLocked records a probe's outcome when the machine doesn't roll
// out now: unreachable or held (both bypassed; later machines still roll
// out), already current, or probed for a target that has since changed. It
// reports whether the machine is still to be rolled out.
func (c *Coordinator) settleProbeLocked(ms *machineState, p probeResult) bool {
	ms.Applied = p.applied
	ms.AppliedAt = c.opts.Clock.Now()
	if p.err != nil {
		ms.State = StateUnreachable
		ms.Reachable = false
		ms.LastErr = p.err.Error()
		c.persistLocked()
		return false
	}
	ms.Reachable = true
	ms.LastErr = ""
	if p.applied == c.target {
		ms.State = StateCurrent
		ms.DeweyBefore = ""
		ms.Held, ms.HoldOK, ms.HoldNotified = "", "", ""
		c.syncDrainLocked()
		c.persistLocked()
		return false
	}
	if p.target != c.target {
		return false // a new target came in meanwhile: probe again
	}
	if p.holdWhy != "" && p.holdWhy != ms.HoldOK {
		c.holdLocked(ms, p.holdWhy)
		return false
	}
	ms.Held = ""
	return true
}

// startDrainLocked takes the machine out of placement for its rollout.
func (c *Coordinator) startDrainLocked(ms *machineState, p probeResult) {
	ms.State = StateDraining
	ms.DrainStart = c.opts.Clock.Now()
	ms.WaitNotified = false
	ms.NoDrain, ms.DrainWhy = p.noDrain(), p.drainWhy
	if p.drainWhy == "" && p.ansibleWhy != "" {
		ms.DrainWhy = "runs Ansible: " + p.ansibleWhy
	}
	ms.AnsibleWhy = p.ansibleWhy
	ms.ahead = nil
	c.syncDrainLocked()
	c.persistLocked()
}

// doProbe probes the machine and starts its drain, unless the probe settles
// it. The drain is skipped when nothing agents use changes (pinonly.go).
// Returns true when the rollout should wait.
func (c *Coordinator) doProbe(ctx context.Context, name string) bool {
	p := c.probe(ctx, name)
	c.mu.Lock()
	defer c.mu.Unlock()
	ms := c.machineLocked(name)
	if ms == nil {
		return true
	}
	if c.settleProbeLocked(ms, p) {
		c.startDrainLocked(ms, p)
	}
	return false
}

// doDrain waits for the machine to have zero live agents (gh-hud records
// plus working/blocked herdr agents), then applies. max_wait only
// notifies — the gate keeps waiting; SkipWait (explicit user action) is
// the only way past a busy machine. A pin-only range (NoDrain) doesn't
// wait. ahead is a machine going ahead of a waiting one (ahead.go), which
// SkipWait doesn't mean. Returns true when the rollout should wait.
func (c *Coordinator) doDrain(ctx context.Context, name string, ahead bool) bool {
	c.mu.Lock()
	noDrain := false
	if ms := c.machineLocked(name); ms != nil {
		noDrain = ms.NoDrain
	}
	c.mu.Unlock()
	var records, agents int
	var ok bool
	if c.opts.Scheduler != nil && !noDrain {
		records, agents, ok = c.opts.Scheduler.LiveOn(ctx, name)
	}
	c.mu.Lock()
	ms := c.machineLocked(name)
	if ms == nil {
		c.mu.Unlock()
		return true
	}
	if !noDrain && (!ok || records != 0 || agents != 0) && (ahead || !c.skipWait) {
		if waited := c.opts.Clock.Now().Sub(ms.DrainStart); waited > c.maxWait && !ms.WaitNotified {
			ms.WaitNotified = true
			c.notifyLocked("fleet drain still waiting on "+name,
				fmt.Sprintf("live agents after %s; continuing to wait (skip with s in the fleet view)", shortDur(waited)))
		}
		c.mu.Unlock()
		return true
	}
	if !noDrain && !ahead {
		c.skipWait = false
	}
	target := c.target
	runAnsible := ms.AnsibleWhy != ""
	ms.State = StateApplying
	if runAnsible {
		ms.State = StatePatching
	}
	c.persistLocked()
	c.mu.Unlock()
	if runAnsible {
		return c.doAnsible(ctx, name, target)
	}
	return c.doApply(ctx, name, target, noDrain)
}

// doApply runs `fleet-apply <sha>` (long timeout, cancellable via ctx;
// with FLEET_APPLY_UNDRAINED=1 when the machine wasn't drained) and
// verifies the result. Failure pauses the rollout, keeps the machine out
// of placement, and notifies once. Returns true when the rollout should
// wait.
func (c *Coordinator) doApply(ctx context.Context, name, target string, undrained bool) bool {
	actx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	c.deweyBefore(actx, name)
	argv := []string{"fleet-apply", target}
	if undrained {
		argv = append([]string{"env", undrainedEnv + "=1"}, argv...)
	}
	out, errOut, err := c.opts.Runner.Run(actx, name, argv...)
	c.mu.Lock()
	ms := c.machineLocked(name)
	if ms == nil {
		c.mu.Unlock()
		return true
	}
	if okSHA, ok := parseApplyOK(out); err != nil || !ok || okSHA != target {
		ms.State = StateFailed
		ms.LastErr = failureDetail(out, errOut, err)
		c.paused = true
		c.persistLocked()
		c.syncDrainLocked() // stays drained
		c.notifyLocked("fleet rollout failed on "+name, ms.LastErr)
		c.mu.Unlock()
		return true
	}
	ms.State = StateVerifying
	c.persistLocked()
	c.mu.Unlock()
	return c.doVerify(ctx, name, target)
}

// doVerify confirms `fleet-apply --check` passes and --status reports the
// target sha. Success marks the machine current, undrains it, starts its
// Dewey reindex when the apply changed Dewey (dewey.go), and moves the
// rollout to the next machine. Returns true when the rollout should wait.
func (c *Coordinator) doVerify(ctx context.Context, name, target string) bool {
	vctx, cancel := context.WithTimeout(ctx, verifyTimeout)
	defer cancel()
	checkOut, _, checkErr := c.opts.Runner.Run(vctx, name, "fleet-apply", "--check")
	statusOut, _, statusErr := c.opts.Runner.Run(vctx, name, "fleet-apply", "--status")
	verified := checkErr == nil && statusErr == nil && applyOKLine(checkOut, target) && parseStatus(statusOut) == target
	pruned := ""
	if verified {
		// No new agent is placed meanwhile; a running one keeps its
		// versions (mise keeps what a live process was started from).
		pruned = c.pruneTools(ctx, name)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ms := c.machineLocked(name)
	if ms == nil {
		return true
	}
	ms.Applied = parseStatus(statusOut)
	ms.AppliedAt = c.opts.Clock.Now()
	if !verified {
		ms.State = StateFailed
		ms.LastErr = failureDetail(checkOut+statusOut, "", firstErr(checkErr, statusErr))
		c.paused = true
		c.persistLocked()
		c.syncDrainLocked()
		c.notifyLocked("fleet rollout failed on "+name, ms.LastErr)
		return true
	}
	ms.State = StateCurrent
	ms.Reachable = true
	ms.LastErr = ""
	ms.Held, ms.HoldOK, ms.HoldNotified = "", "", ""
	c.done.appliedLocked(target, name)
	c.startRolloutReindexLocked(name, ms.DeweyBefore, ms.deweyBeforeErr)
	ms.DeweyBefore, ms.deweyBeforeErr = "", ""
	ms.Pruned = pruned
	if !ms.NoDrain && !c.drainingLocked() {
		// A skip pressed while this one went ahead (ahead.go) is for the
		// machine still waiting.
		c.skipWait = false
	}
	if c.isLocal[name] {
		// Only when the apply changed gh-hud itself: tools the agents run
		// come fresh from mise each session and need no hub restart.
		if what := c.opts.BinaryChanged(); what != "" {
			c.banner = "fleet applied locally: " + what + "; restart gh-hud to run it"
			if c.opts.SelfRestart {
				c.banner = "fleet applied locally: " + what + "; gh-hud restarts into it once idle"
			}
		}
	}
	c.syncDrainLocked()
	c.persistLocked()
	return false
}

// SetMachines puts a reloaded fleet order in effect: machines, in rollout
// order. A machine kept keeps its progress; a new one is pending, so it
// gets the current target on the next step. It refuses, changing nothing,
// when a machine it would drop is mid-step (draining, applying,
// reindexing, verifying) or running a Dewey pass: that waits for the
// step to end, or for a hub restart.
func (c *Coordinator) SetMachines(machines []dispatch.Machine) error {
	if len(machines) == 0 {
		return errors.New("fleet: no machines configured")
	}
	want := make(map[string]bool, len(machines))
	for _, m := range machines {
		want[m.Name] = true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	have := make(map[string]*machineState, len(c.machines))
	for _, ms := range c.machines {
		have[ms.Name] = ms
		if want[ms.Name] {
			continue
		}
		switch {
		case ms.State == StateDraining || ms.State == StatePatching || ms.State == StateApplying || ms.State == StateVerifying:
			return fmt.Errorf("fleet: %s is %s; it leaves the rollout once that ends", ms.Name, ms.State)
		case ms.passCancel != nil || ms.reindexCancel != nil:
			return fmt.Errorf("fleet: %s is running a Dewey reindex pass; it leaves the rollout once that ends", ms.Name)
		}
	}
	next := make([]*machineState, 0, len(machines))
	isLocal := make(map[string]bool, len(machines))
	for _, m := range machines {
		isLocal[m.Name] = m.Local
		ms := have[m.Name]
		if ms == nil {
			ms = &machineState{Name: m.Name, State: StatePending}
			c.rolloutDone = false // the new machine still needs the target
		}
		next = append(next, ms)
	}
	if mr, ok := c.opts.Runner.(*machineRunner); ok {
		mr.set(machines)
	}
	c.machines, c.isLocal = next, isLocal
	c.syncDrainLocked()
	c.persistLocked()
	select {
	case c.wake <- struct{}{}:
	default:
	}
	return nil
}

// Busy reports whether a machine is patching, applying or verifying a rollout, or
// running a Dewey reindex (a rollout's or a pass), which a hub restart
// would cut short.
func (c *Coordinator) Busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.passRunningLocked() {
		return true
	}
	for _, ms := range c.machines {
		if ms.State == StatePatching || ms.State == StateApplying || ms.State == StateVerifying || ms.ReindexRunning {
			return true
		}
	}
	return false
}

// machineLocked finds a machine by name.
func (c *Coordinator) machineLocked(name string) *machineState {
	name = config.HubName(name)
	for _, ms := range c.machines {
		if ms.Name == name {
			return ms
		}
	}
	return nil
}

// syncDrainLocked mirrors the machines that must receive no new agents
// (draining, mid-apply, or failed) into the dispatch scheduler.
func (c *Coordinator) syncDrainLocked() {
	if c.opts.Scheduler == nil {
		return
	}
	var names []string
	for _, ms := range c.machines {
		switch ms.State {
		case StateDraining, StatePatching, StateApplying, StateVerifying, StateFailed:
			names = append(names, ms.Name)
		}
	}
	c.opts.Scheduler.SetDraining(names...)
}

func (c *Coordinator) notifyLocked(title, body string) {
	if !c.opts.Config.Notify || c.opts.Notifier == nil {
		return
	}
	c.opts.Notifier.Notify(title, body)
}

// ---------------------------------------------------------------------------
// controls

// SetPaused pauses or resumes rollout progression. A paused rollout keeps
// polling targets but touches no machine.
func (c *Coordinator) SetPaused(paused bool) {
	c.mu.Lock()
	c.paused = paused
	c.persistLocked()
	c.mu.Unlock()
}

// Paused reports the pause flag.
func (c *Coordinator) Paused() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.paused
}

// ApplyNow forces an immediate poll, bypassing the poll interval.
func (c *Coordinator) ApplyNow() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

// SkipWait lets the next drain check proceed even though the machine still
// has live agents — only on this explicit user action.
func (c *Coordinator) SkipWait() {
	c.mu.Lock()
	c.skipWait = true
	c.mu.Unlock()
	c.ApplyNow()
}

// Retry clears failed machines back to pending and resumes the rollout.
// A held machine (staticip.go) stays held: its change needs the person to
// confirm the release, which is RetryHeld's job — one key press must not
// do both.
func (c *Coordinator) Retry() {
	c.mu.Lock()
	for _, ms := range c.machines {
		if ms.State == StateFailed {
			ms.State = StatePending
			ms.LastErr = ""
		}
	}
	c.paused = false
	c.persistLocked()
	c.mu.Unlock()
	c.ApplyNow()
}

// RetryHeld lets a held machine's change through: the person has moved it
// by hand and confirmed the release. The hold reason moves to HoldOK, kept
// in fleet.json, so a later probe (also after a restart) lets that same
// change through instead of holding the machine again.
func (c *Coordinator) RetryHeld() {
	c.mu.Lock()
	for _, ms := range c.machines {
		if ms.State == StateHeld {
			ms.State = StatePending
			ms.LastErr = ""
			ms.HoldOK, ms.Held = ms.Held, ""
		}
	}
	c.paused = false
	c.persistLocked()
	c.mu.Unlock()
	c.ApplyNow()
}

// ---------------------------------------------------------------------------
// snapshot

// MachineStatus is one machine's rollout state for the view.
type MachineStatus struct {
	Name         string
	State        State
	Reachable    bool
	Applied      string
	AppliedShort string
	Waited       time.Duration // draining duration
	LastErr      string
	Reindex      ReindexProgress // Dewey reindex after a pin change (dewey.go)
	Pass         DeweyPass       // the latest Dewey reindex pass you asked for (deweypass.go)
	Pruned       string          // unused tool versions pruned after the last verified apply (prune.go)
	// ReindexRunning is the rollout's Dewey reindex still going.
	ReindexRunning bool
	// NoDrain is a machine rolling out a pin-only range with its agents
	// running; DrainWhy is why a draining one drains (pinonly.go).
	NoDrain  bool
	DrainWhy string
	// Ansible is the machine's last fleet-ansible verdict (ansible.go):
	// what it did, or its FAIL line; "" before one ran since the hub
	// started.
	Ansible string
	// Patch is the machine's patch state (patchstate.go); its Read is
	// zero before the first read attempt since the hub started.
	// PatchSummary is it in a few words, as of the snapshot
	// (PatchState.Summary).
	Patch        PatchState
	PatchSummary string
}

// StateText is the state as the fleet view shows it: "reindexing 7/15"
// while the machine reindexes its Dewey vaults, "applying (pins)" while
// it applies a pin-only range undrained.
func (ms MachineStatus) StateText() string {
	if ms.State == StateReindexing && ms.Reindex.Total > 0 {
		return fmt.Sprintf("%s %d/%d", ms.State, ms.Reindex.Done, ms.Reindex.Total)
	}
	if ms.NoDrain {
		return string(ms.State) + " (pins)"
	}
	return string(ms.State)
}

// Snapshot is the coordinator's thread-safe view state.
type Snapshot struct {
	Target      string
	TargetShort string
	CI          CIStatus
	CIDetail    string
	Blocked     bool // CI gate blocked the target
	Paused      bool
	Active      bool // a rollout is progressing
	Failed      string
	// Held are the machines held for a static IP change (staticip.go).
	Held      []string
	Banner    string
	LastError string
	Machines  []MachineStatus
	// Rolling is what the rollout to Target rolls out (summary.go); its
	// Target is "" before the range is known.
	Rolling Rolling
}

// Snapshot copies the coordinator's state for rendering.
func (c *Coordinator) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	snap := Snapshot{
		Target:      c.target,
		TargetShort: shortSHA(c.target),
		CI:          c.ci.Status,
		CIDetail:    c.ci.Detail,
		Blocked:     c.blocked,
		Paused:      c.paused,
		Banner:      c.banner,
		LastError:   c.lastErr,
	}
	if c.rolling.Target == c.target {
		snap.Rolling = c.rolling.clone()
	}
	for _, ms := range c.machines {
		st := MachineStatus{
			Name:           ms.Name,
			State:          ms.State,
			Reachable:      ms.Reachable,
			Applied:        ms.Applied,
			AppliedShort:   shortSHA(ms.Applied),
			LastErr:        ms.LastErr,
			Reindex:        ms.Reindex.clone(),
			Pass:           ms.Pass.clone(),
			Pruned:         ms.Pruned,
			ReindexRunning: ms.ReindexRunning,
			NoDrain:        ms.NoDrain && ms.State != StateCurrent,
			DrainWhy:       ms.DrainWhy,
			Ansible:        ms.Ansible,
			Patch:          ms.Patch.clone(),
			PatchSummary:   ms.Patch.Summary(c.opts.Clock.Now()),
		}
		if ms.State == StateDraining && !ms.DrainStart.IsZero() {
			st.Waited = c.opts.Clock.Now().Sub(ms.DrainStart)
		}
		if ms.State == StateCurrent && ms.ReindexRunning {
			st.State = StateReindexing
		}
		switch ms.State {
		case StateDraining, StatePatching, StateApplying, StateVerifying:
			snap.Active = true
		case StatePending:
			if !c.paused && !c.blocked && c.ci.Status == CIGreen {
				snap.Active = true
			}
		case StateFailed:
			if snap.Failed == "" {
				snap.Failed = ms.Name
			}
		case StateHeld:
			snap.Held = append(snap.Held, ms.Name)
		}
		snap.Machines = append(snap.Machines, st)
	}
	return snap
}

// ---------------------------------------------------------------------------
// fleet-apply output parsing

// parseStatus reads `fleet-apply --status` output: the applied full sha,
// empty when the machine never applied.
func parseStatus(out string) string {
	line := lastNonEmptyLine(out)
	if line == "" {
		return ""
	}
	fields := strings.Fields(line)
	return fields[len(fields)-1]
}

// parseApplyOK returns the sha from a trailing "fleet-apply: ok <sha>" line.
func parseApplyOK(out string) (string, bool) {
	line := lastNonEmptyLine(out)
	const prefix = "fleet-apply: ok "
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	sha := strings.TrimSpace(line[len(prefix):])
	return sha, sha != ""
}

// applyOKLine reports whether out ends with "fleet-apply: ok <sha>".
func applyOKLine(out, sha string) bool {
	line := lastNonEmptyLine(out)
	return line == "fleet-apply: ok "+sha
}

// failureDetail keeps the failing output tail for the view: the command's
// own output (its FAIL line) plus stderr and the exec error. Every client
// flattens it to one line and shows the start, so it leads with the
// headline (failureHeadline): the FAIL reason and the lines that say what
// went wrong. The raw tail follows, then the exec error ("exit status 1"
// says nothing on its own). Output is command output only — environment
// or secrets are never captured.
func failureDetail(out, errOut string, err error) string {
	combined := strings.TrimSpace(out)
	if e := strings.TrimSpace(errOut); e != "" {
		if combined != "" {
			combined += "\n"
		}
		combined += e
	}
	var parts []string
	if h := failureHeadline(out, errOut); h != "" {
		parts = append(parts, h)
	}
	if combined != "" {
		parts = append(parts, strings.Join(tailLines(combined, errTailLines), "\n"))
	}
	if err != nil {
		parts = append(parts, err.Error())
	}
	if len(parts) == 0 {
		return "fleet-apply failed"
	}
	s := strings.Join(parts, "\n")
	if len(s) > errTailMax {
		return s[:errTailMax]
	}
	return s
}

// failureHeadline picks the lines that explain a fleet-apply failure out
// of its output: the "fleet-apply: FAIL <reason>" line, its "health: ..."
// findings, git's "error:"/"fatal:" lines (with the tab-indented paths git
// lists under them), and chezmoi's last "chezmoi: <target>: ..." line,
// which names what it was applying. Empty when none are present.
func failureHeadline(out, errOut string) string {
	var fail string
	var picked []string
	for _, l := range strings.Split(out, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case strings.HasPrefix(t, "fleet-apply: FAIL"):
			fail = strings.TrimPrefix(t, "fleet-apply: ")
		case strings.HasPrefix(t, ansibleFail):
			fail = strings.TrimPrefix(t, "fleet-ansible: ")
		case strings.HasPrefix(t, "health: "):
			picked = append(picked, t)
		}
	}
	var chezmoi string
	lines := strings.Split(errOut, "\n")
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(t, "error:"), strings.HasPrefix(t, "fatal:"):
			msg := t
			for i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\t") {
				i++
				msg += " " + strings.TrimSpace(lines[i])
			}
			picked = append(picked, msg)
		case strings.HasPrefix(t, "chezmoi: "):
			chezmoi = t
		}
	}
	if chezmoi != "" {
		picked = append(picked, chezmoi)
	}
	if fail != "" {
		picked = append([]string{fail}, picked...)
	}
	return strings.Join(picked, "\n")
}

func firstErr(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return ""
}

func tailLines(s string, n int) []string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}

// shortSHA renders a commit sha for humans.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

// shortDur renders a duration compactly (5s, 12m, 3h, 2d).
func shortDur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

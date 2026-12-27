package fleet

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
)

const (
	targetSHA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	nextSHA   = "cccccccccccccccccccccccccccccccccccccccc"
	oldSHA    = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

// --- fakes -------------------------------------------------------------

type fakeGH struct {
	sha      string
	runs     []CheckRun
	headErr  error
	checkErr error
	// compare is base...head → comparison; a range missing here fails,
	// so the machine drains. compareCalls counts Compare calls, so tests
	// can pin doProbe's one-compare-per-probe contract (fleet.go).
	compare      map[string]Comparison
	compareCalls int
	files        map[string]string // "ref:path" → contents
	fileErrs     map[string]error  // ref → fails FileAt at that ref
	fileErr      error             // fails every FileAt
}

func (f *fakeGH) Compare(ctx context.Context, repo, base, head string) (Comparison, error) {
	f.compareCalls++
	if c, ok := f.compare[base+"..."+head]; ok {
		return c, nil
	}
	return Comparison{}, errors.New("compare: not found")
}

func (f *fakeGH) FileAt(ctx context.Context, repo, ref, path string) ([]byte, error) {
	if err := f.fileErrs[ref]; err != nil {
		return nil, err
	}
	if f.fileErr != nil {
		return nil, f.fileErr
	}
	if s, ok := f.files[ref+":"+path]; ok {
		return []byte(s), nil
	}
	return nil, errors.New("HTTP 404: Not Found")
}

func (f *fakeGH) HeadSHA(ctx context.Context, repo, branch string) (string, error) {
	if f.headErr != nil {
		return "", f.headErr
	}
	return f.sha, nil
}

func (f *fakeGH) CheckRuns(ctx context.Context, repo, sha string) ([]CheckRun, error) {
	if f.checkErr != nil {
		return nil, f.checkErr
	}
	return f.runs, nil
}

type fakeRunner struct {
	applied    map[string]string // machine → applied sha ("" = never)
	statusErr  map[string]error  // machine → --status failure
	applyErr   map[string]error  // machine → apply exec failure
	applyFail  map[string]string // machine → failure output printed on apply
	checkErr   map[string]error  // machine → --check failure
	applyCalls []string          // "machine sha"
	checkCalls int
	pruneOut   map[string]string // machine → prune script report (default nothing to prune)
	pruneErr   map[string]error  // machine → prune exec failure
	pruneCalls []string          // machines pruned, in order
	envCalls   []string          // "machine NAME=value" for each env-prefixed command
	// ansibleOut is machine → fleet-ansible output (default: the real
	// bootstrap's no-fleet-ansible ok verdict); ansibleCalls is
	// "runs-on machine sha hub-flag" for each run (ansible.go).
	// ansibleErr is machine → exec failure, independent of the verdict;
	// ansibleDotfiles records the clone path ($3) each run handed the
	// bootstrap.
	ansibleOut      map[string]string
	ansibleCalls    []string
	ansibleErr      map[string]error
	ansibleDotfiles []string
	// planOut is machine → `fleet-apply --plan` output, planErr its exec
	// failure; planCalls is "machine sha" for each (plan.go). Without
	// either a plan fails, so the machine drains.
	planOut   map[string]string
	planErr   map[string]error
	planCalls []string
	// ansiblePlanOut is machine → fleet-ansible-plan output; missing, it
	// fails. ansiblePlanCalls is "runs-on applied sha machine clone flag".
	ansiblePlanOut   map[string]string
	ansiblePlanCalls []string
	// onApply runs at the start of each machine's apply.
	onApply func(machine string)
	// calls is every rollout command in order — "ansible <runs-on>
	// <machine> <sha> <flag>" and "apply <machine> <sha>" — so tests can
	// pin fleet-ansible ahead of each apply (#258).
	calls []string
	// metricsOut is machine → its node_exporter's /metrics (patchstate.go);
	// metricsErr is machine → the read failing.
	metricsOut map[string]string
	metricsErr map[string]error
	// announce is each Alertmanager post as "machine payload" (done.go);
	// announceErr fails them. announceMu guards both: posts run on their
	// own goroutine.
	announceMu  sync.Mutex
	announce    []string
	announceErr error
}

func (f *fakeRunner) announced() []string {
	f.announceMu.Lock()
	defer f.announceMu.Unlock()
	return append([]string(nil), f.announce...)
}

func newFakeRunner(applied map[string]string) *fakeRunner {
	return &fakeRunner{
		applied:    applied,
		statusErr:  map[string]error{},
		applyErr:   map[string]error{},
		applyFail:  map[string]string{},
		checkErr:   map[string]error{},
		ansibleErr: map[string]error{},
	}
}

func (f *fakeRunner) Run(ctx context.Context, machine string, argv ...string) (string, string, error) {
	if len(argv) == 3 && argv[0] == "bash" && argv[1] == "-c" && argv[2] == pruneScript {
		f.pruneCalls = append(f.pruneCalls, machine)
		if err := f.pruneErr[machine]; err != nil {
			return "", "ssh: connection reset\n", err
		}
		if out, ok := f.pruneOut[machine]; ok {
			return out, "", nil
		}
		return "MP 0 100 100\n", "", nil
	}
	if len(argv) == 8 && argv[0] == "bash" && argv[1] == "-c" && argv[2] == ansibleBootstrap {
		sha, name, flag := argv[4], argv[5], argv[7]
		f.ansibleCalls = append(f.ansibleCalls, strings.Join([]string{machine, name, sha, flag}, " "))
		f.calls = append(f.calls, "ansible "+strings.Join([]string{machine, name, sha, flag}, " "))
		f.ansibleDotfiles = append(f.ansibleDotfiles, argv[6])
		out, hasOut := f.ansibleOut[name]
		if err := f.ansibleErr[name]; err != nil {
			return out, "", err
		}
		if hasOut {
			if strings.Contains(out, ansibleFail) {
				return out, "", errors.New("exit status 1")
			}
			return out, "", nil
		}
		// The default mirrors the real bootstrap's silent-skip verdict,
		// so tests assert the production contract (ansible.go).
		return ansibleOK + name + ": no ansible/fleet-ansible at this commit\n", "", nil
	}
	if len(argv) == 9 && argv[0] == "bash" && argv[1] == "-c" && argv[2] == ansiblePlanBootstrap {
		f.ansiblePlanCalls = append(f.ansiblePlanCalls, machine+" "+strings.Join(argv[4:], " "))
		if out, ok := f.ansiblePlanOut[argv[6]]; ok {
			return out, "", nil
		}
		return "", "", errors.New("exit status 1")
	}
	if len(argv) == 3 && argv[0] == "fleet-apply" && argv[1] == "--plan" {
		f.planCalls = append(f.planCalls, machine+" "+argv[2])
		out, ok := f.planOut[machine]
		err := f.planErr[machine]
		if !ok && err == nil {
			err = errors.New("exit status 1")
		}
		return out, "", err
	}
	if len(argv) > 0 && argv[0] == "curl" && argv[len(argv)-1] == alertmanagerAPI {
		f.announceMu.Lock()
		defer f.announceMu.Unlock()
		f.announce = append(f.announce, machine+" "+argv[len(argv)-2])
		if f.announceErr != nil {
			return "", "curl: (7) Failed to connect to 127.0.0.1 port 9093\n", f.announceErr
		}
		return "", "", nil
	}
	if len(argv) > 0 && argv[0] == "curl" && argv[len(argv)-1] == patchMetricsURL {
		if err := f.metricsErr[machine]; err != nil {
			return "", "curl: (7) Failed to connect to 127.0.0.1 port 9100\n", err
		}
		return f.metricsOut[machine], "", nil
	}
	if len(argv) > 0 && argv[0] == "env" {
		i := 1
		for ; i < len(argv) && strings.Contains(argv[i], "="); i++ {
			f.envCalls = append(f.envCalls, machine+" "+argv[i])
		}
		argv = argv[i:]
	}
	if len(argv) != 2 || argv[0] != "fleet-apply" {
		return "", "", fmt.Errorf("unexpected argv %v", argv)
	}
	switch argv[1] {
	case "--status":
		if err := f.statusErr[machine]; err != nil {
			return "", "", err
		}
		return f.applied[machine], "", nil
	case "--check":
		f.checkCalls++
		if err := f.checkErr[machine]; err != nil {
			return "", "", err
		}
		sha := f.applied[machine]
		if sha == "" {
			return "fleet-apply: FAIL never applied\n", "", errors.New("exit status 1")
		}
		return "fleet-apply: ok " + sha + "\n", "", nil
	default:
		sha := argv[1]
		if f.onApply != nil {
			f.onApply(machine)
		}
		f.applyCalls = append(f.applyCalls, machine+" "+sha)
		f.calls = append(f.calls, "apply "+machine+" "+sha)
		if out, ok := f.applyFail[machine]; ok {
			return out, "", errors.New("exit status 1")
		}
		if err := f.applyErr[machine]; err != nil {
			return "", "", err
		}
		f.applied[machine] = sha
		return "fetching…\nchezmoi apply…\nfleet-apply: ok " + sha + "\n", "", nil
	}
}

type liveCount struct {
	records int
	agents  int
	ok      bool
}

type fakeScheduler struct {
	mu         sync.Mutex
	drain      []string
	drainCalls int
	drained    map[string]bool // every machine ever taken out of placement
	live       map[string]liveCount
	// onLive runs after each LiveOn reads its answer.
	onLive func(machine string)
}

func (f *fakeScheduler) SetDraining(names ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drain = append([]string(nil), names...)
	f.drainCalls++
	for _, n := range names {
		if f.drained == nil {
			f.drained = map[string]bool{}
		}
		f.drained[n] = true
	}
}

func (f *fakeScheduler) LiveOn(ctx context.Context, machine string) (int, int, bool) {
	lc := f.live[machine]
	if f.onLive != nil {
		f.onLive(machine)
	}
	return lc.records, lc.agents, lc.ok
}

type fakeNotifier struct {
	mu    sync.Mutex
	notes []string
}

func (f *fakeNotifier) Notify(title, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notes = append(f.notes, title+" | "+body)
}

func (f *fakeNotifier) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.notes)
}

// others is the notes besides a rollout's completion notice (done.go).
func (f *fakeNotifier) others() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, n := range f.notes {
		if !strings.HasPrefix(n, "fleet rollout done: ") {
			out = append(out, n)
		}
	}
	return out
}

// done is the completion notices.
func (f *fakeNotifier) done() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, n := range f.notes {
		if strings.HasPrefix(n, "fleet rollout done: ") {
			out = append(out, n)
		}
	}
	return out
}

type fakeClock struct{ now time.Time }

func (f *fakeClock) Now() time.Time { return f.now }

// --- harness -----------------------------------------------------------

type harness struct {
	gh    *fakeGH
	run   *fakeRunner
	sched *fakeScheduler
	notes *fakeNotifier
	clock *fakeClock
	coord *Coordinator
	bin   string // what BinaryChanged reports ("" = gh-hud unchanged)
}

func machines() []dispatch.Machine {
	return []dispatch.Machine{
		{Name: "lap1", SSH: "lap1", Max: 2, Enabled: true},
		{Name: "lap2", SSH: "lap2", Max: 2, Enabled: true},
		{Name: "hub", Max: 2, Enabled: true, Local: true},
	}
}

func newHarness(t *testing.T, stateDir string, applied map[string]string) *harness {
	t.Helper()
	return newHarnessWith(t, stateDir, applied, nil)
}

// newHarnessWith is newHarness with a last say over the options.
func newHarnessWith(t *testing.T, stateDir string, applied map[string]string, edit func(*harness, *Options)) *harness {
	t.Helper()
	h := &harness{
		gh:    &fakeGH{sha: targetSHA, runs: []CheckRun{{Status: "completed", Conclusion: "success"}}},
		run:   newFakeRunner(applied),
		sched: &fakeScheduler{live: map[string]liveCount{}},
		notes: &fakeNotifier{},
		clock: &fakeClock{now: time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)},
	}
	for _, m := range machines() {
		h.sched.live[m.Name] = liveCount{ok: true}
	}
	cfg := config.FleetConfig{
		Enabled: true, Repo: "acme/dotfiles", Branch: "main",
		Poll: "5m", RequireCI: true, MaxWait: "1h", Notify: true,
	}
	opts := Options{
		Config:        cfg,
		Machines:      machines(),
		StateDir:      stateDir,
		Scheduler:     h.sched,
		GH:            h.gh,
		Runner:        h.run,
		Notifier:      h.notes,
		Clock:         h.clock,
		BinaryChanged: func() string { return h.bin },
	}
	if edit != nil {
		edit(h, &opts)
	}
	c, err := New(opts)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	h.coord = c
	return h
}

func stateOf(t *testing.T, snap Snapshot, name string) MachineStatus {
	t.Helper()
	for _, ms := range snap.Machines {
		if ms.Name == name {
			return ms
		}
	}
	t.Fatalf("machine %q missing from snapshot", name)
	return MachineStatus{}
}

// Run reads each machine's patch metrics on its own cadence, without a
// poll or a rollout having to happen first (patchstate.go).
func TestCoordinatorRunReadsPatchStates(t *testing.T) {
	h := newHarnessWith(t, t.TempDir(), map[string]string{"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA},
		func(h *harness, opts *Options) {
			opts.PatchEvery = 5 * time.Millisecond
			h.run.metricsOut = map[string]string{"lap1": workerMetrics}
			h.clock.now = time.Unix(1797800800, 0)
		})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		h.coord.Run(ctx)
		close(done)
	}()
	deadline := time.Now().Add(5 * time.Second)
	var lap1 MachineStatus
	for {
		lap1 = stateOf(t, h.coord.Snapshot(), "lap1")
		if !lap1.Patch.Read.IsZero() {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("Run never read lap1's patch metrics: %+v", lap1.Patch)
		}
		time.Sleep(2 * time.Millisecond)
	}
	if lap1.Patch.Pending != 12 || lap1.Patch.Security != 3 || lap1.Patch.OS != "Fedora Linux 44" {
		t.Errorf("lap1 patch = %+v, want the worker metrics", lap1.Patch)
	}
	if want := "12 pending (3 security) · reboot · patched just now"; lap1.PatchSummary != want {
		t.Errorf("lap1 summary = %q, want %q", lap1.PatchSummary, want)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
}

// --- CI gate ------------------------------------------------------------

func TestEvaluateCheckRuns(t *testing.T) {
	cases := []struct {
		name string
		runs []CheckRun
		want CIStatus
	}{
		{"zero checks", nil, CINoChecks},
		{"all green", []CheckRun{
			{Status: "completed", Conclusion: "success"},
			{Status: "completed", Conclusion: "skipped"},
			{Status: "completed", Conclusion: "neutral"},
		}, CIGreen},
		{"pending", []CheckRun{
			{Status: "completed", Conclusion: "success"},
			{Status: "in_progress", Conclusion: ""},
			{Status: "queued", Conclusion: ""},
		}, CIPending},
		{"failure", []CheckRun{
			{Status: "completed", Conclusion: "success"},
			{Status: "completed", Conclusion: "failure"},
		}, CIFailed},
		// GitHub left a concluded run's status at in_progress: it's done.
		{"stale in_progress with a conclusion", []CheckRun{
			{Status: "completed", Conclusion: "success"},
			{Status: "in_progress", Conclusion: "success"},
		}, CIGreen},
		{"stale in_progress that failed", []CheckRun{
			{Status: "completed", Conclusion: "success"},
			{Status: "in_progress", Conclusion: "failure"},
		}, CIFailed},
	}
	for _, tc := range cases {
		if got := evaluateCheckRuns(tc.runs); got.Status != tc.want {
			t.Errorf("%s: status = %q (%s), want %q", tc.name, got.Status, got.Detail, tc.want)
		}
	}
}

// --- output parsing ----------------------------------------------------

func TestParseFleetApplyOutput(t *testing.T) {
	if got := parseStatus(""); got != "" {
		t.Errorf("status empty = %q", got)
	}
	if got := parseStatus("\n"); got != "" {
		t.Errorf("status blank = %q", got)
	}
	if got := parseStatus(targetSHA + "\n"); got != targetSHA {
		t.Errorf("status = %q", got)
	}
	if got := parseStatus("warning: something\n" + targetSHA + "\n"); got != targetSHA {
		t.Errorf("status with noise = %q", got)
	}
	sha, ok := parseApplyOK("one\ntwo\nfleet-apply: ok " + targetSHA + "\n")
	if !ok || sha != targetSHA {
		t.Errorf("applyOK = %q %v", sha, ok)
	}
	if _, ok := parseApplyOK("fleet-apply: FAIL dirty source\n"); ok {
		t.Error("FAIL line parsed as ok")
	}
	if !applyOKLine("x\nfleet-apply: ok "+targetSHA+"\n", targetSHA) {
		t.Error("applyOKLine mismatch on matching sha")
	}
	if applyOKLine("fleet-apply: ok "+oldSHA+"\n", targetSHA) {
		t.Error("applyOKLine matched wrong sha")
	}
	detail := failureDetail("chezmoi: conflict\nfleet-apply: FAIL dirty source\n", "ssh: eof", errors.New("exit status 1"))
	if !strings.Contains(detail, "fleet-apply: FAIL dirty source") || !strings.Contains(detail, "exit status 1") {
		t.Errorf("failureDetail = %q", detail)
	}
}

// --- state machine -----------------------------------------------------

func TestMachinesAtTargetAreCurrent(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA,
	})
	h.coord.poll(context.Background())
	snap := h.coord.Snapshot()
	for _, ms := range snap.Machines {
		if ms.State != StateCurrent {
			t.Errorf("%s state = %s, want current (already at target)", ms.Name, ms.State)
		}
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applyCalls = %v, want none", h.run.applyCalls)
	}
	if snap.Active {
		t.Error("snapshot Active at target, want false")
	}
}

func TestBannerWhenTheHubRestartsItself(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.coord.opts.SelfRestart = true
	h.bin = "gh-hud at /x/gh-hud was replaced"
	h.coord.poll(context.Background())
	snap := h.coord.Snapshot()
	if !strings.Contains(snap.Banner, "restarts into it once idle") || strings.Contains(snap.Banner, "restart gh-hud") {
		t.Errorf("banner = %q, want it to say the hub restarts itself", snap.Banner)
	}
}

func TestBusyWhileApplying(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA})
	if h.coord.Busy() {
		t.Fatal("Busy before any rollout")
	}
	for _, st := range []State{StatePatching, StateApplying, StateVerifying} {
		h.coord.mu.Lock()
		h.coord.machineLocked("lap1").State = st
		h.coord.mu.Unlock()
		if !h.coord.Busy() {
			t.Errorf("Busy = false with lap1 %s", st)
		}
	}
	h.coord.mu.Lock()
	h.coord.machineLocked("lap1").State = StateCurrent
	h.coord.mu.Unlock()
	if h.coord.Busy() {
		t.Error("Busy with every machine settled")
	}
}

func TestRolloutHappyPath(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.bin = "gh-hud at /x/gh-hud was replaced"
	h.coord.poll(context.Background())

	snap := h.coord.Snapshot()
	for _, ms := range snap.Machines {
		if ms.State != StateCurrent {
			t.Fatalf("%s state = %s, want current", ms.Name, ms.State)
		}
		if ms.Applied != targetSHA {
			t.Errorf("%s applied = %q, want target", ms.Name, ms.Applied)
		}
	}
	// Sequential rollout: lap1 → lap2 → local (local last).
	want := []string{"lap1 " + targetSHA, "lap2 " + targetSHA, "hub " + targetSHA}
	if len(h.run.applyCalls) != len(want) {
		t.Fatalf("applyCalls = %v, want %v", h.run.applyCalls, want)
	}
	for i := range want {
		if h.run.applyCalls[i] != want[i] {
			t.Errorf("applyCalls[%d] = %q, want %q", i, h.run.applyCalls[i], want[i])
		}
	}
	if !strings.Contains(snap.Banner, "restart gh-hud") || !strings.Contains(snap.Banner, h.bin) {
		t.Errorf("banner = %q, want hub restart advice", snap.Banner)
	}
	if len(h.sched.drain) != 0 {
		t.Errorf("drain set = %v, want empty after completion", h.sched.drain)
	}
	if n := h.notes.others(); len(n) != 0 {
		t.Errorf("notifications = %v, want only the completion notice on a clean rollout", n)
	}
	if d := h.notes.done(); len(d) != 1 || d[0] != "fleet rollout done: "+shortSHA(targetSHA)+" | 3/3 machines current; applied on lap1, lap2, hub." {
		t.Errorf("completion notices = %q", d)
	}

	// A new target restarts the rollout: every machine is pending again.
	h.gh.sha = nextSHA
	h.gh.runs = []CheckRun{{Status: "completed", Conclusion: "success"}}
	h.coord.poll(context.Background())
	snap = h.coord.Snapshot()
	for _, ms := range snap.Machines {
		if ms.State != StateCurrent {
			t.Errorf("after next target, %s state = %s, want current", ms.Name, ms.State)
		}
	}
	if snap.Banner == "" {
		t.Error("banner should be set again after the second hub apply")
	}
}

// A rollout that leaves gh-hud alone (a tool bump the agents get from mise)
// asks for no restart.
func TestRolloutNoBannerWhenGhHudUnchanged(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.coord.poll(context.Background())
	snap := h.coord.Snapshot()
	if got := stateOf(t, snap, "hub").State; got != StateCurrent {
		t.Fatalf("hub state = %s, want current", got)
	}
	if snap.Banner != "" {
		t.Errorf("banner = %q, want none: gh-hud did not change", snap.Banner)
	}
}

func TestRolloutDrainWaitsForAgents(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	// Everyone is busy: the rollout drains but never applies.
	for _, m := range machines() {
		h.sched.live[m.Name] = liveCount{records: 1, agents: 2, ok: true}
	}
	h.coord.poll(context.Background())
	snap := h.coord.Snapshot()
	if ms := stateOf(t, snap, "lap1"); ms.State != StateDraining {
		t.Fatalf("lap1 state = %s, want draining", ms.State)
	}
	if ms := stateOf(t, snap, "lap2"); ms.State != StatePending {
		t.Errorf("lap2 state = %s, want pending (one machine at a time)", ms.State)
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applyCalls = %v, want none while agents are live", h.run.applyCalls)
	}
	if len(h.sched.drain) != 1 || h.sched.drain[0] != "lap1" {
		t.Errorf("drain set = %v, want [lap1]", h.sched.drain)
	}
	if !h.coord.Snapshot().Active {
		t.Error("snapshot Active while draining, want true")
	}

	// lap1 goes idle: it applies and completes; lap2 then starts draining.
	h.sched.live["lap1"] = liveCount{ok: true}
	h.coord.step(context.Background())
	snap = h.coord.Snapshot()
	if ms := stateOf(t, snap, "lap1"); ms.State != StateCurrent {
		t.Errorf("lap1 state = %s, want current after drain cleared", ms.State)
	}
	if ms := stateOf(t, snap, "lap2"); ms.State != StateDraining {
		t.Errorf("lap2 state = %s, want draining next", ms.State)
	}
	if len(h.run.applyCalls) != 1 || h.run.applyCalls[0] != "lap1 "+targetSHA {
		t.Errorf("applyCalls = %v, want [lap1 target]", h.run.applyCalls)
	}
}

func TestRolloutFailurePausesNotifiesStaysDrained(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.run.applyFail["lap1"] = "chezmoi: conflict\nfleet-apply: FAIL dirty source\n"
	h.coord.poll(context.Background())

	snap := h.coord.Snapshot()
	ms := stateOf(t, snap, "lap1")
	if ms.State != StateFailed {
		t.Fatalf("lap1 state = %s, want failed", ms.State)
	}
	if !strings.Contains(ms.LastErr, "fleet-apply: FAIL dirty source") {
		t.Errorf("lap1 LastErr = %q, want the FAIL tail", ms.LastErr)
	}
	if !snap.Paused {
		t.Error("rollout not paused after failure")
	}
	if n := h.notes.count(); n != 1 || !strings.Contains(h.notes.notes[0], "failed on lap1") {
		t.Errorf("notifications = %v, want one failure note", h.notes.notes)
	}
	drained := false
	for _, n := range h.sched.drain {
		if n == "lap1" {
			drained = true
		}
	}
	if !drained {
		t.Errorf("drain set = %v, want lap1 to stay drained", h.sched.drain)
	}
	if ms := stateOf(t, snap, "lap2"); ms.State != StatePending {
		t.Errorf("lap2 state = %s, want pending (rollout paused before it)", ms.State)
	}
	if snap.Failed != "lap1" {
		t.Errorf("snapshot Failed = %q, want lap1", snap.Failed)
	}

	// Stepping while paused must not touch the failed machine.
	h.coord.step(context.Background())
	if got := stateOf(t, h.coord.Snapshot(), "lap1").State; got != StateFailed {
		t.Errorf("lap1 state = %s after paused step, want failed", got)
	}

	// Retry resumes: the machine applies cleanly and the rollout completes.
	delete(h.run.applyFail, "lap1")
	h.coord.Retry()
	h.coord.poll(context.Background())
	for _, ms := range h.coord.Snapshot().Machines {
		if ms.State != StateCurrent {
			t.Errorf("after retry, %s state = %s, want current", ms.Name, ms.State)
		}
	}
	if h.coord.Paused() {
		t.Error("retry should resume the rollout")
	}
}

func TestRolloutUnreachableSkipped(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.run.statusErr["lap1"] = errors.New("ssh lap1: connect timed out")
	h.coord.poll(context.Background())

	snap := h.coord.Snapshot()
	if ms := stateOf(t, snap, "lap1"); ms.State != StateUnreachable && ms.State != StateSkipped {
		t.Fatalf("lap1 state = %s, want unreachable/skipped", ms.State)
	}
	// lap1 was skipped without blocking the others.
	for _, call := range h.run.applyCalls {
		if strings.HasPrefix(call, "lap1 ") {
			t.Errorf("applyCalls = %v, want lap1 skipped", h.run.applyCalls)
		}
	}
	if ms := stateOf(t, snap, "lap2"); ms.State != StateCurrent {
		t.Errorf("lap2 state = %s, want current (unreachable lap1 skipped)", ms.State)
	}
	if ms := stateOf(t, snap, "hub"); ms.State != StateCurrent {
		t.Errorf("hub state = %s, want current", ms.State)
	}

	// The next poll retries lap1.
	delete(h.run.statusErr, "lap1")
	h.coord.poll(context.Background())
	if ms := stateOf(t, h.coord.Snapshot(), "lap1"); ms.State != StateCurrent {
		t.Errorf("lap1 state = %s after recovery, want current", ms.State)
	}
	if len(h.run.applyCalls) != 3 {
		t.Errorf("applyCalls = %v, want all three machines applied", h.run.applyCalls)
	}
}

func TestRolloutMaxWaitNotifiesOnce(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.sched.live["lap1"] = liveCount{records: 3, agents: 1, ok: true}
	h.coord.poll(context.Background())

	h.clock.now = h.clock.now.Add(2 * time.Hour) // past max_wait (1h)
	h.coord.step(context.Background())
	h.coord.step(context.Background())
	if n := h.notes.count(); n != 1 {
		t.Fatalf("notifications = %d, want exactly one max_wait note", n)
	}
	if !strings.Contains(h.notes.notes[0], "still waiting on lap1") {
		t.Errorf("note = %q, want drain wait note", h.notes.notes[0])
	}
	if ms := stateOf(t, h.coord.Snapshot(), "lap1"); ms.State != StateDraining {
		t.Errorf("lap1 state = %s, want still draining (never forced)", ms.State)
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applyCalls = %v, want none (max_wait must not force)", h.run.applyCalls)
	}
}

func TestRolloutSkipWait(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.sched.live["lap1"] = liveCount{records: 2, agents: 1, ok: true}
	h.sched.live["lap2"] = liveCount{records: 1, agents: 0, ok: true}
	h.coord.poll(context.Background())
	if ms := stateOf(t, h.coord.Snapshot(), "lap1"); ms.State != StateDraining {
		t.Fatalf("lap1 state = %s, want draining", ms.State)
	}

	h.coord.SkipWait()
	h.coord.step(context.Background())
	if ms := stateOf(t, h.coord.Snapshot(), "lap1"); ms.State != StateCurrent {
		t.Errorf("lap1 state = %s after skip wait, want current", ms.State)
	}
	if len(h.run.applyCalls) != 1 || h.run.applyCalls[0] != "lap1 "+targetSHA {
		t.Errorf("applyCalls = %v, want lap1 applied despite live agents", h.run.applyCalls)
	}
	// The skip must not leak into the next machine's drain.
	if ms := stateOf(t, h.coord.Snapshot(), "lap2"); ms.State != StateDraining {
		t.Errorf("lap2 state = %s, want draining (skip consumed)", ms.State)
	}
}

func TestTargetBlockedByCI(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.gh.runs = []CheckRun{{Status: "completed", Conclusion: "failure"}}
	h.coord.poll(context.Background())

	snap := h.coord.Snapshot()
	if !snap.Blocked {
		t.Error("snapshot not blocked on failing CI")
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applyCalls = %v, want none while blocked", h.run.applyCalls)
	}
	if n := h.notes.count(); n != 1 || !strings.Contains(h.notes.notes[0], "blocked") {
		t.Errorf("notifications = %v, want one blocked note", h.notes.notes)
	}
	// Once per sha: another poll stays quiet.
	h.coord.poll(context.Background())
	if n := h.notes.count(); n != 1 {
		t.Errorf("notifications = %d, want still one", n)
	}
}

func TestTargetPendingCIWaits(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.gh.runs = []CheckRun{{Status: "in_progress"}}
	h.coord.poll(context.Background())
	snap := h.coord.Snapshot()
	if snap.Blocked {
		t.Error("pending CI must not block")
	}
	if snap.Active {
		t.Error("pending CI must not start a rollout")
	}
	if len(h.run.applyCalls) != 0 {
		t.Errorf("applyCalls = %v, want none while CI pending", h.run.applyCalls)
	}
	// CI goes green: the rollout proceeds.
	h.gh.runs = []CheckRun{{Status: "completed", Conclusion: "success"}}
	h.coord.poll(context.Background())
	for _, ms := range h.coord.Snapshot().Machines {
		if ms.State != StateCurrent {
			t.Errorf("%s state = %s, want current after CI cleared", ms.Name, ms.State)
		}
	}
}

func TestPersistenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, dir, map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.run.applyFail["lap1"] = "fleet-apply: FAIL dirty source\n"
	h.coord.poll(context.Background())
	if ms := stateOf(t, h.coord.Snapshot(), "lap1"); ms.State != StateFailed {
		t.Fatalf("setup: lap1 state = %s, want failed", ms.State)
	}

	// A fresh coordinator over the same state dir resumes sanely: paused,
	// lap1 still failed with its error, and the drain set restored.
	h2 := newHarness(t, dir, h.run.applied)
	h2.gh.sha = targetSHA
	h2.run.applyFail["lap1"] = "fleet-apply: FAIL dirty source\n"
	snap := h2.coord.Snapshot()
	if !snap.Paused {
		t.Error("paused flag not restored")
	}
	ms := stateOf(t, snap, "lap1")
	if ms.State != StateFailed {
		t.Errorf("lap1 state = %s, want failed restored", ms.State)
	}
	if !strings.Contains(ms.LastErr, "FAIL dirty source") {
		t.Errorf("lap1 LastErr = %q, want persisted error", ms.LastErr)
	}
	if snap.Target != targetSHA {
		t.Errorf("target = %q, want persisted target", snap.Target)
	}
	if len(h2.sched.drain) != 1 || h2.sched.drain[0] != "lap1" {
		t.Errorf("drain set = %v, want [lap1] restored at startup", h2.sched.drain)
	}

	// Retrying on the restarted coordinator completes the rollout.
	delete(h2.run.applyFail, "lap1")
	h2.coord.Retry()
	h2.coord.poll(context.Background())
	for _, ms := range h2.coord.Snapshot().Machines {
		if ms.State != StateCurrent {
			t.Errorf("after retry, %s state = %s, want current", ms.Name, ms.State)
		}
	}
}

func TestPersistenceDrainingRestored(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, dir, map[string]string{
		"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA,
	})
	h.sched.live["lap1"] = liveCount{records: 1, agents: 0, ok: true}
	h.coord.poll(context.Background())
	if ms := stateOf(t, h.coord.Snapshot(), "lap1"); ms.State != StateDraining {
		t.Fatalf("setup: lap1 state = %s, want draining", ms.State)
	}

	h2 := newHarness(t, dir, h.run.applied)
	h2.gh.sha = targetSHA
	// lap1 still busy on the restored coordinator: it keeps draining.
	h2.sched.live["lap1"] = liveCount{records: 1, agents: 0, ok: true}
	if ms := stateOf(t, h2.coord.Snapshot(), "lap1"); ms.State != StateDraining {
		t.Fatalf("lap1 state = %s, want draining restored", ms.State)
	}
	h2.sched.live["lap1"] = liveCount{ok: true}
	h2.coord.poll(context.Background())
	if ms := stateOf(t, h2.coord.Snapshot(), "lap1"); ms.State != StateCurrent {
		t.Errorf("lap1 state = %s, want current after agents exited", ms.State)
	}
}

func TestShortSHADuration(t *testing.T) {
	if got := shortSHA(targetSHA); got != "aaaaaaa" {
		t.Errorf("shortSHA = %q", got)
	}
	if got := shortDur(90 * time.Minute); got != "1h" {
		t.Errorf("shortDur = %q", got)
	}
}

func TestNewRequiresMachines(t *testing.T) {
	_, err := New(Options{Config: config.FleetConfig{}, StateDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "no machines") {
		t.Errorf("New without machines: err = %v, want no-machines error", err)
	}
}

// TestFailureDetailLeadsWithReason: clients show only the start of the
// detail, so the FAIL reason and git's error come before the diffstat
// noise a chezmoi git-repo pull prints (the lap1 failure that hid behind
// "exit status 1 Fast-forward .github/workflows/ci.yml | 35 +++").
func TestFailureDetailLeadsWithReason(t *testing.T) {
	out := "Updating e0c8914..278a469\nFast-forward\n .github/workflows/ci.yml | 35 +++++\n 1 file changed\nfleet-apply: FAIL chezmoi apply\n"
	errOut := "From github.com:jflowers/opencode-session-search\n   e0c8914..278a469  main       -> origin/main\n" +
		"error: The following untracked working tree files would be overwritten by merge:\n\tAGENTS.md\n" +
		"Please move or remove them before you merge.\nAborting\n" +
		"chezmoi: Projects/github/jflowers/opencode-session-search: exit status 1\n"
	detail := failureDetail(out, errOut, errors.New("exit status 1"))
	want := "FAIL chezmoi apply\n" +
		"error: The following untracked working tree files would be overwritten by merge: AGENTS.md\n" +
		"chezmoi: Projects/github/jflowers/opencode-session-search: exit status 1\n"
	if !strings.HasPrefix(detail, want) {
		t.Errorf("failureDetail headline:\n%s\nwant prefix:\n%s", detail, want)
	}
	if !strings.HasSuffix(detail, "\nexit status 1") {
		t.Errorf("failureDetail should end with the exec error: %q", detail)
	}

	health := failureDetail("health: missing herdr\nhealth: gh not authenticated\nfleet-apply: FAIL health check after apply\n", "", errors.New("exit status 1"))
	if !strings.HasPrefix(health, "FAIL health check after apply\nhealth: missing herdr\nhealth: gh not authenticated\n") {
		t.Errorf("health failure headline: %q", health)
	}

	if got := failureDetail("", "", nil); got != "fleet-apply failed" {
		t.Errorf("empty failureDetail = %q", got)
	}
}

// A machine added on a config reload joins the rollout pending, in order.
func TestSetMachinesAddsAMachine(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{
		"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA,
	})
	h.coord.poll(context.Background())
	ms := append([]dispatch.Machine{{Name: "mini2", SSH: "mini2", Max: 4, Enabled: true}}, machines()...)
	if err := h.coord.SetMachines(ms); err != nil {
		t.Fatal(err)
	}
	snap := h.coord.Snapshot()
	var names []string
	for _, m := range snap.Machines {
		names = append(names, m.Name)
	}
	if strings.Join(names, " ") != "mini2 lap1 lap2 hub" {
		t.Errorf("order %v", names)
	}
	if st := stateOf(t, snap, "mini2").State; st != StatePending {
		t.Errorf("mini2 %s, want pending", st)
	}
	if st := stateOf(t, snap, "lap1").State; st != StateCurrent {
		t.Errorf("lap1 %s, want it kept current", st)
	}
	h.coord.mu.Lock()
	done := h.coord.rolloutDone
	h.coord.mu.Unlock()
	if done {
		t.Error("rollout done with mini2 still to apply")
	}
}

// A machine mid-step can't leave the rollout: nothing changes.
func TestSetMachinesKeepsAMachineMidStep(t *testing.T) {
	for _, st := range []State{StatePatching, StateApplying} {
		h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA})
		h.coord.mu.Lock()
		h.coord.machineLocked("lap1").State = st
		h.coord.mu.Unlock()
		err := h.coord.SetMachines(machines()[1:])
		if err == nil || !strings.Contains(err.Error(), "lap1 is "+string(st)) {
			t.Fatalf("%s: err = %v, want lap1 %s", st, err, st)
		}
		if n := len(h.coord.Snapshot().Machines); n != 3 {
			t.Errorf("%s: %d machines, want the 3 kept", st, n)
		}
	}
}

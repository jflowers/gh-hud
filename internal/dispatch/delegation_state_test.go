package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
)

func TestDelegationStatePaths_LiveInTheStateDir(t *testing.T) {
	// FR-023: all four delegation state files live in the hub's state
	// dir, beside cases.json and decisions.json, under the exact names
	// data-model.md's Storage Layout fixes. The names are the durable
	// contract: renaming one would orphan every operator's existing
	// state on upgrade, so the layout is asserted whole (SC-012).
	for _, tc := range []struct {
		desc string
		got  string
		want string
	}{
		{"counters", delegationCountersPath("/state/hub"), "/state/hub/delegation_counters.json"},
		{"cases", delegationCasesPath("/state/hub"), "/state/hub/delegation_cases.json"},
		{"pause", delegationPausePath("/state/hub"), "/state/hub/delegation_pause.json"},
		{"windows", delegationWindowsPath("/state/hub"), "/state/hub/delegation_windows.json"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: path = %q, want %q", tc.desc, tc.got, tc.want)
		}
	}
}

func TestDelegationStatePaths_JoinNeverConcatenate(t *testing.T) {
	// SC-003 discipline, proved on one helper for the family: the
	// state dir arrives cleaned by the join — a trailing separator is
	// never doubled into the path.
	if got := delegationCountersPath("/state/hub/"); got != "/state/hub/delegation_counters.json" {
		t.Errorf("counters path = %q, want %q", got, "/state/hub/delegation_counters.json")
	}
}

// delegationTestZone is the fixed zone the delegated-apply tests count
// days in: a pinned zone keeps the day key off the machine a test runs
// on (constitution VI) — the same discipline tzLoader's own tests hold —
// and gives the rollover case a midnight to cross on purpose.
func delegationTestZone() (tzLoader, *time.Location) {
	zone := time.FixedZone("delegation-test", -5*3600)
	return tzLoader{
		Local:           func() *time.Location { return zone },
		LocaltimeExists: func() bool { return true },
	}, zone
}

// recordLedger drives recordDelegatedApplyLocked the way both apply
// paths do — under d.mu, with the zone pinned — so a unit case reads as
// one line.
func recordLedger(d *Dispatcher, tz tzLoader, repo, caseID string, facts CaseFacts, now time.Time) error {
	d.delegation.tz = tz
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.recordDelegatedApplyLocked(repo, caseID, facts, now)
}

// assertDelegationCounters pins the counters file whole — content and
// mode — because the durability contract (FR-023) is about what a
// restart would load, not what the memory holds: the file is read back
// and compared exactly, so a persist that never ran, or wrote another
// shape, fails here.
func assertDelegationCounters(t *testing.T, stateDir string, want map[string]DailyCounter) {
	t.Helper()
	path := delegationCountersPath(stateDir)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := st.Mode().Perm(); got != 0o600 {
		t.Errorf("%s mode = %o, want 0600 (FR-023)", path, got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var got map[string]DailyCounter
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("%s doesn't parse: %v", path, err)
	}
	if !maps.Equal(got, want) {
		t.Errorf("counters = %s, want %v", data, want)
	}
}

// assertDelegationStamps pins the stamps file whole, the same read-back
// contract as the counters above.
func assertDelegationStamps(t *testing.T, stateDir string, want map[string]Fingerprint) {
	t.Helper()
	path := delegationCasesPath(stateDir)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := st.Mode().Perm(); got != 0o600 {
		t.Errorf("%s mode = %o, want 0600 (FR-023)", path, got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var got map[string]Fingerprint
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("%s doesn't parse: %v", path, err)
	}
	if !maps.Equal(got, want) {
		t.Errorf("stamps = %s, want %v", data, want)
	}
}

// assertNoDelegationLedgers pins the refusal half of the recording: a
// case that never applied spends nothing, so neither ledger file
// exists yet.
func assertNoDelegationLedgers(t *testing.T, stateDir string) {
	t.Helper()
	for _, tc := range []struct{ path, name string }{
		{delegationCountersPath(stateDir), delegationCountersName},
		{delegationCasesPath(stateDir), delegationCasesName},
	} {
		if _, err := os.Stat(tc.path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s exists, want none: nothing applied, so nothing was spent (FR-023)", tc.name)
		}
	}
}

// sameInstant reports whether two optional instants agree: both absent,
// or the same moment. The freeze fields are *time.Time — the house shape
// for an instant that may not have happened — and the == a struct
// compare leans on would compare addresses, never the moments.
func sameInstant(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

// windowsEqual compares two registries window by window, instants by
// value: sameInstant for the freeze fields, == for the rest.
func windowsEqual(got, want []ObjectionWindow) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		g, w := got[i], want[i]
		gf, wf := g.FrozenAt, w.FrozenAt
		gc, wc := g.CountFrom, w.CountFrom
		g.FrozenAt, w.FrozenAt = nil, nil
		g.CountFrom, w.CountFrom = nil, nil
		if g != w || !sameInstant(gf, wf) || !sameInstant(gc, wc) {
			return false
		}
	}
	return true
}

// assertDelegationWindows pins the windows file whole — content and
// mode — the same read-back contract the ledgers hold: what a restart
// would load is what the file says, so a persist that never ran, or
// wrote another shape, fails here.
func assertDelegationWindows(t *testing.T, stateDir string, want []ObjectionWindow) {
	t.Helper()
	path := delegationWindowsPath(stateDir)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := st.Mode().Perm(); got != 0o600 {
		t.Errorf("%s mode = %o, want 0600 (FR-023)", path, got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var got []ObjectionWindow
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("%s doesn't parse: %v", path, err)
	}
	if !windowsEqual(got, want) {
		t.Errorf("windows = %s, want %+v", data, want)
	}
}

// TestRecordDelegatedApply_TicksTheReposDailyCounter pins the counter
// half of the record (FR-023, FR-017): every delegated apply ticks the
// repo's daily count, a new local day starts the tick at one again,
// and each repo keeps its own count — all durable, mode 0600. Delete
// the tick and the counts fail; delete the persist and the read-back
// fails; delete the rollover reset and the third case fails.
func TestRecordDelegatedApply_TicksTheReposDailyCounter(t *testing.T) {
	tz, zone := delegationTestZone()
	noon := time.Date(2026, 12, 30, 12, 0, 0, 0, zone)

	t.Run("the first apply starts the count at one", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", CaseFacts{}, noon); err != nil {
			t.Fatalf("record: %v", err)
		}
		assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
			"acme/r": {Day: "2026-12-30", Count: 1},
		})
	})

	t.Run("a same-day second apply ticks to two", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		evening := time.Date(2026, 12, 30, 20, 0, 0, 0, zone)
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", CaseFacts{}, noon); err != nil {
			t.Fatalf("record: %v", err)
		}
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", CaseFacts{}, evening); err != nil {
			t.Fatalf("record again: %v", err)
		}
		assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
			"acme/r": {Day: "2026-12-30", Count: 2},
		})
	})

	t.Run("a new local day resets the count", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		afterMidnight := time.Date(2026, 12, 31, 0, 30, 0, 0, zone)
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", CaseFacts{}, noon); err != nil {
			t.Fatalf("record: %v", err)
		}
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", CaseFacts{}, afterMidnight); err != nil {
			t.Fatalf("record across midnight: %v", err)
		}
		assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
			"acme/r": {Day: "2026-12-31", Count: 1},
		})
	})

	t.Run("a second repo keeps its own count", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", CaseFacts{}, noon); err != nil {
			t.Fatalf("record: %v", err)
		}
		if err := recordLedger(d, tz, "acme/tool", "release_due|acme/tool|v1.2.0", CaseFacts{}, noon); err != nil {
			t.Fatalf("record the second repo: %v", err)
		}
		assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
			"acme/r":    {Day: "2026-12-30", Count: 1},
			"acme/tool": {Day: "2026-12-30", Count: 1},
		})
	})
}

// TestRecordDelegatedApply_StampsTheCasesFacts pins the stamp half: the
// file holds the facts' Fingerprint — the identity FR-016's cap compares
// — folded by the same fingerprint() the guard uses, order-insensitive
// over the PRs, and a later apply over changed facts replaces it: on
// facts change, the case may apply once more (FR-018).
func TestRecordDelegatedApply_StampsTheCasesFacts(t *testing.T) {
	tz, zone := delegationTestZone()
	noon := time.Date(2026, 12, 30, 12, 0, 0, 0, zone)

	t.Run("the stamp is the facts' fingerprint", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		listed := CaseFacts{PRs: []int{2, 1}, OnBase: true, BaseOID: "m1"}
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", listed, noon); err != nil {
			t.Fatalf("record: %v", err)
		}
		// The same facts the other way around fold to the same
		// Fingerprint (delegation.go pins the preimage); asserting
		// against the re-ordered facts proves the stamp is the
		// order-insensitive hash, never the listing handed in.
		want := CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m1"}.fingerprint()
		assertDelegationStamps(t, d.opts.StateDir, map[string]Fingerprint{
			"shared_failure|acme/r|OSV": want,
		})
	})

	t.Run("changed facts replace the stamp", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		before := CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m1"}
		after := CaseFacts{PRs: []int{1, 2, 3}, OnBase: true, BaseOID: "m2"}
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", before, noon); err != nil {
			t.Fatalf("record: %v", err)
		}
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", after, noon); err != nil {
			t.Fatalf("record the changed facts: %v", err)
		}
		assertDelegationStamps(t, d.opts.StateDir, map[string]Fingerprint{
			"shared_failure|acme/r|OSV": after.fingerprint(),
		})
	})
}

// TestRecordDelegatedApply_FollowerNeverWrites pins the ownership half
// of the recording (FR-023's "when hub owns dispatch"): a second gh-hud
// on the same state dir never took the lock, so its record returns nil
// and writes neither ledger — a follower's tick must never reach the
// owner's files.
func TestRecordDelegatedApply_FollowerNeverWrites(t *testing.T) {
	tz, _ := delegationTestZone()
	noon := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	opts := Options{Root: t.TempDir(), Dirty: "refuse", StateDir: dir}
	if _, err := New(opts); err != nil {
		t.Fatal(err)
	}
	follower, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	follower.ownMu.Lock()
	held := follower.lock != nil
	follower.ownMu.Unlock()
	if held {
		t.Fatalf("the second dispatcher took ownership of %s; the test wants a follower", dir)
	}
	if err := recordLedger(follower, tz, "acme/r", "shared_failure|acme/r|OSV", CaseFacts{}, noon); err != nil {
		t.Fatalf("record: %v", err)
	}
	assertNoDelegationLedgers(t, dir)
}

// TestLoadDelegationState_BootsFromTheOwnersLedgers pins the durability
// half of FR-023 from both ends: what recordDelegatedApplyLocked wrote
// is what a dispatcher built after it loads — a restart mid-day keeps
// spending the same daily budget, and a case whose facts already
// applied once carries its stamp. Delete the persist in the record and
// the read-back fails; delete the load in New and the second
// dispatcher's ledgers stay empty.
func TestLoadDelegationState_BootsFromTheOwnersLedgers(t *testing.T) {
	tz, zone := delegationTestZone()
	noon := time.Date(2026, 12, 30, 12, 0, 0, 0, zone)
	dir := t.TempDir()
	opts := Options{Root: t.TempDir(), Dirty: "refuse", StateDir: dir}
	d1, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	facts := CaseFacts{PRs: []int{1}, OnBase: true, BaseOID: "m1"}
	if err := recordLedger(d1, tz, "acme/r", "shared_failure|acme/r|OSV", facts, noon); err != nil {
		t.Fatalf("record: %v", err)
	}
	if err := recordLedger(d1, tz, "acme/r", "shared_failure|acme/r|OSV", facts, noon); err != nil {
		t.Fatalf("record again: %v", err)
	}
	// The second dispatcher loses the ownership race — a follower —
	// but the boot pass still loads, because it only reads.
	d2, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d2.mu.Lock()
	daily, stamps := maps.Clone(d2.delegation.daily), maps.Clone(d2.delegation.stamps)
	d2.mu.Unlock()
	if want := map[string]DailyCounter{"acme/r": {Day: "2026-12-30", Count: 2}}; !maps.Equal(daily, want) {
		t.Errorf("daily = %v, want %v: a restart keeps the day's count", daily, want)
	}
	if want := map[string]Fingerprint{"shared_failure|acme/r|OSV": facts.fingerprint()}; !maps.Equal(stamps, want) {
		t.Errorf("stamps = %v, want %v: a restart keeps the case's stamp", stamps, want)
	}
}

// TestDelegationState_SurvivesTheRestartWhole (T049, specs/259 SC-012,
// FR-023): every delegation ledger — the day's counters, the cases'
// stamps, the pulled brake, the open window — is written through its
// real act, and a dispatcher booted over the same state dir loads them
// all back unchanged. Each ledger has its own restart test; this one
// pins the boot pass whole, because the four ride one state dir and one
// load: a boot that brought three back and dropped the fourth would
// pass every single-ledger test and still lose state. The booted
// dispatcher is the one that was left, behaving: the brake's refusal
// holds without another pull, the window still there to answer.
func TestDelegationState_SurvivesTheRestartWhole(t *testing.T) {
	tz, _ := delegationTestZone()
	// The window's clock runs UTC — what JSON round trips whole — while
	// the ledger keeps the zone its day key counts in.
	opened := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	opts := windowTestOptions(t, dir)
	d1, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	// The order a day of delegation would leave behind: the window
	// opens while delegation runs, an applied decision ticks the day,
	// then the owner pulls the brake — the window freezes but stays.
	d1.delegation.clock = fixedClock{now: opened}
	w, ok := d1.openObjectionWindow("acme/app#7",
		&epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}},
		CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove})
	if !ok {
		t.Fatal("openObjectionWindow = _, false, want the window opened")
	}
	facts := CaseFacts{PRs: []int{1}, OnBase: true, BaseOID: "m1"}
	if err := recordLedger(d1, tz, "acme/app", "shared_failure|acme/app|OSV", facts, pulled); err != nil {
		t.Fatalf("record: %v", err)
	}
	d1.delegation.clock = fixedClock{now: pulled}
	if err := d1.PauseDelegation(); err != nil {
		t.Fatalf("pause: %v", err)
	}
	d1.Close()

	// The restarted dispatcher is the one that was left: every ledger
	// back whole, in memory and on disk.
	d2, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	d2.mu.Lock()
	daily, stamps := maps.Clone(d2.delegation.daily), maps.Clone(d2.delegation.stamps)
	booted := slices.Clone(d2.delegation.windows)
	paused, pausedAt := d2.delegation.paused, d2.delegation.pausedAt
	d2.mu.Unlock()
	if want := map[string]DailyCounter{"acme/app": {Day: "2026-12-30", Count: 1}}; !maps.Equal(daily, want) {
		t.Errorf("daily = %v, want %v: the restart keeps the day's count", daily, want)
	}
	if want := map[string]Fingerprint{"shared_failure|acme/app|OSV": facts.fingerprint()}; !maps.Equal(stamps, want) {
		t.Errorf("stamps = %v, want %v: the restart keeps the case's stamp", stamps, want)
	}
	if !paused || !pausedAt.Equal(pulled) {
		t.Errorf("pause = %t at %v, want the brake still pulled at %v", paused, pausedAt, pulled)
	}
	if !slices.Equal(booted, []ObjectionWindow{w}) {
		t.Errorf("windows = %+v, want the open hold whole: %+v", booted, w)
	}
	assertDelegationCounters(t, dir, map[string]DailyCounter{"acme/app": {Day: "2026-12-30", Count: 1}})
	assertDelegationStamps(t, dir, map[string]Fingerprint{"shared_failure|acme/app|OSV": facts.fingerprint()})
	assertDelegationPause(t, dir, delegationPauseRecord{Paused: true, At: pulled})
	assertDelegationWindows(t, dir, []ObjectionWindow{w})
	// And it behaves as the one that was left: the brake's refusal
	// holds without another pull.
	if refusal := d2.delegatedPauseRefusal(); refusal != delegationPausedReason {
		t.Errorf("refusal after the restart = %q, want %q", refusal, delegationPausedReason)
	}
}

// TestLoadDelegationState_UnreadableStateWarnsAndStartsFresh pins the
// tolerant half of the boot pass: a torn file must not block the hub's
// whole auto pass (SC-012), so one that doesn't parse leaves its state
// empty — the daily cap counts from zero, every case may apply once
// more, and the objection windows are gone, which fails closed: a lost
// window's plan waits for the owner — and the log says which file and
// why, the cause kept, never swallowed. A hub that starts over a state
// dir holding none of the files logs nothing at all.
func TestLoadDelegationState_UnreadableStateWarnsAndStartsFresh(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(delegationCountersPath(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(delegationCasesPath(dir), []byte("["), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(delegationWindowsPath(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	var logs []string
	opts := Options{Root: t.TempDir(), Dirty: "refuse", StateDir: dir,
		Logf: func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }}
	d, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	daily, stamps := maps.Clone(d.delegation.daily), maps.Clone(d.delegation.stamps)
	windows := slices.Clone(d.delegation.windows)
	d.mu.Unlock()
	if len(daily) != 0 || len(stamps) != 0 {
		t.Errorf("ledgers = %v/%v, want both empty: an unreadable ledger counts from nothing", daily, stamps)
	}
	if len(windows) != 0 {
		t.Errorf("windows = %+v, want none: an unreadable file leaves no window to apply off", windows)
	}
	if len(logs) != 3 {
		t.Fatalf("logs = %q, want one warning per unreadable file", logs)
	}
	for i, name := range []string{delegationCountersName, delegationCasesName, delegationWindowsName} {
		if !strings.Contains(logs[i], name) {
			t.Errorf("log %d = %q, want it to name %s with the parse cause", i, logs[i], name)
		}
	}
}

// TestRecordDelegatedApply_AFailedPersistStillTicksAndReports pins the
// failure stance SC-012 fixes for the record: when a ledger's write
// fails, the error comes back naming the file with its cause — never
// swallowed the way writeAtomic swallows — the other ledger still
// writes (each file stands alone), and the in-memory tick stands,
// because the apply it records already happened.
func TestRecordDelegatedApply_AFailedPersistStillTicksAndReports(t *testing.T) {
	tz, zone := delegationTestZone()
	noon := time.Date(2026, 12, 30, 12, 0, 0, 0, zone)
	d := newTestDispatcher(t, "refuse")
	// A directory where the counters file would be makes its write
	// fail (the rename lands on a directory) while the stamps write
	// beside it still succeeds.
	if err := os.Mkdir(delegationCountersPath(d.opts.StateDir), 0o700); err != nil {
		t.Fatal(err)
	}
	err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|OSV", CaseFacts{}, noon)
	if err == nil {
		t.Fatalf("record = nil, want the counters write to fail")
	}
	if !strings.Contains(err.Error(), delegationCountersName) {
		t.Errorf("error = %v, want it to name %s", err, delegationCountersName)
	}
	assertDelegationStamps(t, d.opts.StateDir, map[string]Fingerprint{
		"shared_failure|acme/r|OSV": CaseFacts{}.fingerprint(),
	})
	d.mu.Lock()
	count := d.delegation.daily["acme/r"].Count
	d.mu.Unlock()
	if count != 1 {
		t.Errorf("count = %d, want 1: the apply happened, so the memory keeps its tick", count)
	}
}

// ---------------------------------------------------------------------------
// the windows' persistence (T032, FR-023, SC-012)
//
// windowTestOptions are the options every window persist test boots a
// dispatcher with: delegation opts that allow epic_plan over acme/app —
// the same shape the open guards read — and the caller's state dir,
// which the restart test shares across dispatchers and every other test
// takes fresh.
func windowTestOptions(t *testing.T, dir string) Options {
	t.Helper()
	return Options{
		Root:     t.TempDir(),
		Dirty:    "refuse",
		StateDir: dir,
		Supervisor: config.SupervisorConfig{DelegationConfig: config.DelegationConfig{
			Delegate:        []string{delegatedKindEpicPlan},
			EpicPlanRepos:   []string{"acme/app"},
			ObjectionWindow: 4 * time.Hour,
		}},
	}
}

// windowDispatcher builds an owner dispatcher the window paths can
// drive: New takes the lock, so the dispatcher owns its dir and every
// mutation of the registry persists. The zone and the clock are pinned
// (constitution VI), so no test reads the machine it runs on; no
// gh-query probes are needed — no window path asks GitHub.
func windowDispatcher(t *testing.T, dir string, at time.Time) *Dispatcher {
	t.Helper()
	d, err := New(windowTestOptions(t, dir))
	if err != nil {
		t.Fatal(err)
	}
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	d.delegation.clock = fixedClock{now: at}
	return d
}

// TestObjectionWindowPersist_EveryMutationRewritesTheFile pins the
// write half of FR-023 (T032): every way the window registry can move —
// a window opening, the owner's approve, the owner's object, a tick's
// elapse, the brake's freeze, the resume's thaw — rewrites
// delegation_windows.json whole through atomicfile, mode 0600, holding
// exactly the registry the memory holds. Delete the persist at any exit
// and that leg's read-back fails; delete the flip and the state assert
// fails.
func TestObjectionWindowPersist_EveryMutationRewritesTheFile(t *testing.T) {
	t.Run("open", func(t *testing.T) {
		opened := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
		d := windowDispatcher(t, t.TempDir(), opened)
		if _, ok := d.openObjectionWindow("acme/app#7",
			&epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}},
			CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove}); !ok {
			t.Fatal("openObjectionWindow = _, false, want the window opened")
		}
		assertDelegationWindows(t, d.opts.StateDir, []ObjectionWindow{{
			ID:              "epicPlan|acme/app|1a2b3c4d",
			EpicRef:         "acme/app#7",
			Repo:            "acme/app",
			PlanHash:        "1a2b3c4d",
			OpenedAt:        opened,
			CountedDuration: 4 * time.Hour,
			State:           WindowStateOpen,
		}})
	})

	t.Run("approve", func(t *testing.T) {
		at := time.Date(2026, 12, 31, 9, 15, 0, 0, time.UTC)
		d := windowDispatcher(t, t.TempDir(), at)
		w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
		if err := d.ApproveObjectionWindow(w.ID, "owner"); err != nil {
			t.Fatalf("approve %s: %v", w.ID, err)
		}
		want := w
		want.State = WindowStateApproved
		want.Decision = "approve by owner at " + at.Format(time.RFC3339)
		assertDelegationWindows(t, d.opts.StateDir, []ObjectionWindow{want})
	})

	t.Run("object", func(t *testing.T) {
		at := time.Date(2026, 12, 31, 8, 15, 0, 0, time.UTC)
		d := windowDispatcher(t, t.TempDir(), at)
		w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
		if err := d.ObjectObjectionWindow(w.ID, "jflowers"); err != nil {
			t.Fatalf("object %s: %v", w.ID, err)
		}
		want := w
		want.State = WindowStateObjected
		want.Decision = "object by jflowers at " + at.Format(time.RFC3339)
		assertDelegationWindows(t, d.opts.StateDir, []ObjectionWindow{want})
	})

	t.Run("elapsed", func(t *testing.T) {
		// 11:00 the next morning: 4h counted after the seeded 19:00
		// open, the same arithmetic the elapse tests pin.
		at := time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)
		d := windowDispatcher(t, t.TempDir(), at)
		w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
		if msgs := d.EvaluateObjectionWindows(); len(msgs) != 1 {
			t.Fatalf("lines = %q, want the one apply", msgs)
		}
		want := w
		want.State = WindowStateElapsed
		assertDelegationWindows(t, d.opts.StateDir, []ObjectionWindow{want})
	})

	t.Run("frozen by the brake", func(t *testing.T) {
		pulled := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
		d := windowDispatcher(t, t.TempDir(), pulled)
		w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
		if err := d.PauseDelegation(); err != nil {
			t.Fatalf("pause: %v", err)
		}
		// A tick hours past the brake: the freeze banks the counted
		// hours at the brake's instant — the evening hour plus the
		// morning's 08:00→09:00, 2h of 4 — and the count stands there.
		d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)}
		if msgs := d.EvaluateObjectionWindows(); len(msgs) != 0 {
			t.Fatalf("lines = %q, want none: 2h of 4 banked", msgs)
		}
		frozen := w
		frozen.BankedCount = 2 * time.Hour
		frozen.FrozenAt = &pulled
		assertDelegationWindows(t, d.opts.StateDir, []ObjectionWindow{frozen})
	})

	t.Run("thawed by the resume", func(t *testing.T) {
		pulled := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
		d := windowDispatcher(t, t.TempDir(), pulled)
		w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
		if err := d.PauseDelegation(); err != nil {
			t.Fatalf("pause: %v", err)
		}
		d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
		if msgs := d.EvaluateObjectionWindows(); len(msgs) != 0 {
			t.Fatalf("lines = %q, want none while frozen", msgs)
		}
		// The owner's resume (FR-021) through ResumeDelegation itself:
		// the flag lifts and the lift is stamped.
		lifted := time.Date(2026, 12, 31, 13, 0, 0, 0, time.UTC)
		d.delegation.clock = fixedClock{now: lifted}
		if err := d.ResumeDelegation(); err != nil {
			t.Fatalf("resume: %v", err)
		}
		// 14:00: the bank (2h) plus [13:00, 14:00) — 3h of 4, still
		// quiet, and the thaw is what the registry now holds.
		d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)}
		if msgs := d.EvaluateObjectionWindows(); len(msgs) != 0 {
			t.Fatalf("lines = %q, want none: 3h of 4 counted", msgs)
		}
		resumed := w
		resumed.BankedCount = 2 * time.Hour
		resumed.CountFrom = &lifted
		assertDelegationWindows(t, d.opts.StateDir, []ObjectionWindow{resumed})
	})
}

// TestObjectionWindowPersist_SurvivesTheRestart holds SC-012 for the
// windows whole: a hub that stops with a window open leaves one on
// disk, and a hub that starts over the same state dir boots it back
// exactly — still open, opened at the same instant, counting toward the
// same duration — with its exits live: the owner's object closes the
// booted window, and the closure survives a restart of its own, so a
// window the owner closed can never apply off a reloaded file. Delete
// the persist in the open path and the first boot holds nothing;
// delete the load and the restarted hub's registry stays empty.
func TestObjectionWindowPersist_SurvivesTheRestart(t *testing.T) {
	dir := t.TempDir()
	opts := windowTestOptions(t, dir)

	opened := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	d1, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d1.delegation.clock = fixedClock{now: opened}
	w, ok := d1.openObjectionWindow("acme/app#7",
		&epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}},
		CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove})
	if !ok {
		t.Fatal("openObjectionWindow = _, false, want the window opened")
	}
	d1.Close()

	// The hub over the same state dir boots the window back whole
	// (SC-012): the restarted registry is the one that was left.
	d2, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d2.mu.Lock()
	booted := slices.Clone(d2.delegation.windows)
	d2.mu.Unlock()
	if !slices.Equal(booted, []ObjectionWindow{w}) {
		t.Fatalf("the restarted hub holds %+v, want the window it loaded whole: %+v", booted, w)
	}

	// The booted window is live: its exits still answer, and the
	// owner's object reaches the file with the act recorded.
	at := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	d2.delegation.clock = fixedClock{now: at}
	if err := d2.ObjectObjectionWindow(w.ID, "jflowers"); err != nil {
		t.Fatalf("object %s after the restart: %v", w.ID, err)
	}
	want := w
	want.State = WindowStateObjected
	want.Decision = "object by jflowers at " + at.Format(time.RFC3339)
	assertDelegationWindows(t, dir, []ObjectionWindow{want})
	d2.Close()

	// And the settled window survives its own restart: the objection is
	// as durable as the open was.
	d3, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d3.mu.Lock()
	bootedAgain := slices.Clone(d3.delegation.windows)
	d3.mu.Unlock()
	if !slices.Equal(bootedAgain, []ObjectionWindow{want}) {
		t.Errorf("the second restart holds %+v, want the objected window whole: %+v", bootedAgain, want)
	}
}

// TestObjectionWindowPersist_FailedWriteWarnsAndKeepsTheAct pins the
// failure stance the exits take (SC-012): when delegation_windows.json
// cannot be written, the act already stands — the window is objected in
// memory, with its decision recorded — and the warning names the file
// with its cause, never an error the CLI would read as the object
// having failed. Only a restart loses what the file never got.
func TestObjectionWindowPersist_FailedWriteWarnsAndKeepsTheAct(t *testing.T) {
	at := time.Date(2026, 12, 31, 8, 15, 0, 0, time.UTC)
	dir := t.TempDir()
	opts := windowTestOptions(t, dir)
	var logs []string
	opts.Logf = func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }
	d, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	d.delegation.clock = fixedClock{now: at}
	w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
	// A directory where the windows file would be makes its write fail
	// (the rename lands on a directory) — the same blockage the counters
	// failure test uses.
	if err := os.Mkdir(delegationWindowsPath(d.opts.StateDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := d.ObjectObjectionWindow(w.ID, "jflowers"); err != nil {
		t.Fatalf("object %s: %v, want the act to stand", w.ID, err)
	}
	got, ok := windowInStore(d, w.ID)
	if !ok || got.State != WindowStateObjected || got.Decision != "object by jflowers at "+at.Format(time.RFC3339) {
		t.Fatalf("window = %+v, want objected with the act recorded", got)
	}
	if len(logs) != 1 || !strings.Contains(logs[0], delegationWindowsName) {
		t.Errorf("logs = %q, want the one warning naming %s with the cause", logs, delegationWindowsName)
	}
}

// TestObjectionWindowPersist_FollowerNeverWrites pins the ownership
// half of the windows' persist (FR-023's "when hub owns dispatch"): a
// second gh-hud on the same state dir never took the lock, so its
// window opens in its own memory alone and writes nothing — a
// follower's tick must never reach a file the owner would overwrite.
// Delete the guard and the follower's persist creates the file.
func TestObjectionWindowPersist_FollowerNeverWrites(t *testing.T) {
	dir := t.TempDir()
	opts := windowTestOptions(t, dir)
	owner, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := owner.Owner(); !ok {
		t.Fatal("the first dispatcher does not own dispatch")
	}
	opened := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	follower, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	follower.delegation.clock = fixedClock{now: opened}
	w, ok := follower.openObjectionWindow("acme/app#7",
		&epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}},
		CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove})
	if !ok {
		t.Fatal("openObjectionWindow = _, false, want the follower's own window registered in memory")
	}
	follower.mu.Lock()
	registry := slices.Clone(follower.delegation.windows)
	follower.mu.Unlock()
	if !slices.Equal(registry, []ObjectionWindow{w}) {
		t.Errorf("the follower's registry = %+v, want the window it opened", registry)
	}
	if _, err := os.Stat(delegationWindowsPath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s exists, want none: a follower never writes the owner's state (FR-023)", delegationWindowsName)
	}
}

// ---------------------------------------------------------------------------
// the brake's durability (T040, FR-019, FR-023, SC-012)
//

// assertDelegationPause pins the brake's file whole — content and mode — the
// same read-back contract the ledgers hold: what a restart would load is what
// the file says, so a persist that never ran, or wrote another shape, fails
// here.
func assertDelegationPause(t *testing.T, stateDir string, want delegationPauseRecord) {
	t.Helper()
	path := delegationPausePath(stateDir)
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	if got := st.Mode().Perm(); got != 0o600 {
		t.Errorf("%s mode = %o, want 0600 (FR-023)", path, got)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var got delegationPauseRecord
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatalf("%s doesn't parse: %v", path, err)
	}
	if got.Paused != want.Paused || !got.At.Equal(want.At) {
		t.Errorf("pause = %s, want {paused:%t at:%v}", data, want.Paused, want.At)
	}
}

// TestPauseDelegation_WritesTheBrakeDurable pins the write half of the
// brake's durability (T040, FR-019, FR-023): a pull sets the flag the
// refusal leg reads, stamps the moment off the injected Clock, and writes
// {paused, at} whole through atomicfile, mode 0600. Delete the flag set and
// the refusal assert fails; delete the persist and the read-back fails; move
// the stamp off the Clock and the at assert fails.
func TestPauseDelegation_WritesTheBrakeDurable(t *testing.T) {
	t.Run("a pull writes {paused, at} whole", func(t *testing.T) {
		pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		d := newTestDispatcher(t, "refuse")
		d.delegation.clock = fixedClock{now: pulled}
		if refusal := d.delegatedPauseRefusal(); refusal != "" {
			t.Fatalf("refusal before the pull = %q, want none", refusal)
		}
		if err := d.PauseDelegation(); err != nil {
			t.Fatalf("pause: %v", err)
		}
		assertDelegationPause(t, d.opts.StateDir, delegationPauseRecord{Paused: true, At: pulled})
		if refusal := d.delegatedPauseRefusal(); refusal != delegationPausedReason {
			t.Errorf("refusal after the pull = %q, want %q", refusal, delegationPausedReason)
		}
	})

	t.Run("a second pull re-stamps the brake", func(t *testing.T) {
		first := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		second := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
		d := newTestDispatcher(t, "refuse")
		d.delegation.clock = fixedClock{now: first}
		if err := d.PauseDelegation(); err != nil {
			t.Fatalf("pause: %v", err)
		}
		d.delegation.clock = fixedClock{now: second}
		if err := d.PauseDelegation(); err != nil {
			t.Fatalf("pause again: %v", err)
		}
		assertDelegationPause(t, d.opts.StateDir, delegationPauseRecord{Paused: true, At: second})
	})
}

// TestPauseDelegation_SurvivesTheRestart holds SC-012 for the brake (FR-019,
// spec Assumptions: a restart does not clear pause): a hub that stops paused
// leaves {paused, at} on disk, and a hub that starts over the same state dir
// boots the brake back — still held, pulled at the same instant — with the
// refusal leg reading it. Delete the persist and the restarted hub boots
// unpaused; delete the load and the flag never comes back. A record saying
// paused:false boots unpaused: the file's word, never its existence, is what
// holds the brake.
func TestPauseDelegation_SurvivesTheRestart(t *testing.T) {
	dir := t.TempDir()
	opts := Options{Root: t.TempDir(), Dirty: "refuse", StateDir: dir}
	pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	d1, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d1.delegation.clock = fixedClock{now: pulled}
	if err := d1.PauseDelegation(); err != nil {
		t.Fatalf("pause: %v", err)
	}
	assertDelegationPause(t, dir, delegationPauseRecord{Paused: true, At: pulled})
	d1.Close()

	// The hub over the same state dir boots the brake back whole (SC-012):
	// the restarted flag is the one that was left, and the guard reads it.
	d2, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d2.mu.Lock()
	paused, at := d2.delegation.paused, d2.delegation.pausedAt
	d2.mu.Unlock()
	if !paused || !at.Equal(pulled) {
		t.Fatalf("the restarted hub = paused:%t at:%v, want the brake held at %v", paused, at, pulled)
	}
	if refusal := d2.delegatedPauseRefusal(); refusal != delegationPausedReason {
		t.Errorf("refusal after the restart = %q, want %q: a restart never clears the brake", refusal, delegationPausedReason)
	}
	d2.Close()

	// A record the owner's resume would leave — paused:false — boots
	// unpaused: the load reads the record, never assumes the brake.
	if err := os.WriteFile(delegationPausePath(dir),
		[]byte(`{"paused":false,"at":"`+pulled.Format(time.RFC3339)+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	d3, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d3.mu.Lock()
	paused = d3.delegation.paused
	d3.mu.Unlock()
	if paused {
		t.Error("paused = true over {paused:false}, want the record's word: only a paused record holds the brake")
	}
	d3.Close()
}

// TestPauseDelegation_AFailedWriteStillSetsTheBrakeAndReports pins the
// failure stance the pull takes (SC-012's discipline, the record's stance):
// when delegation_pause.json cannot be written, the brake still holds for the
// running hub — the flag was set before the write and is never undone — and
// the error comes back saying what still holds — the brake holds in this
// hub, a restart loses it — with the file and its cause kept inside, so the
// owner learns the disk state alone, never that the pause failed. Only the
// restart loses what the file never got.
func TestPauseDelegation_AFailedWriteStillSetsTheBrakeAndReports(t *testing.T) {
	pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	d := newTestDispatcher(t, "refuse")
	d.delegation.clock = fixedClock{now: pulled}
	// A directory on the pause file's temp path makes the write fail at
	// the temp write itself — the same blockage the decision log's
	// compaction failure test uses, and the one whose errno holds across
	// filesystems: opening a directory to write is EISDIR everywhere,
	// where the rename onto a directory is not (EEXIST on btrfs).
	if err := os.Mkdir(delegationPausePath(d.opts.StateDir)+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	err := d.PauseDelegation()
	if err == nil {
		t.Fatalf("pause = nil, want the write to fail")
	}
	if !strings.Contains(err.Error(), "the brake holds in this hub; a restart loses it") {
		t.Errorf("error = %v, want it to say %q", err, "the brake holds in this hub; a restart loses it")
	}
	if !strings.Contains(err.Error(), delegationPauseName) {
		t.Errorf("error = %v, want it to name %s", err, delegationPauseName)
	}
	if !errors.Is(err, syscall.EISDIR) {
		t.Errorf("error = %v, want the persist's cause kept: opening the temp path's directory to write is EISDIR", err)
	}
	if refusal := d.delegatedPauseRefusal(); refusal != delegationPausedReason {
		t.Errorf("refusal after the failed write = %q, want %q: the brake holds whatever the disk did", refusal, delegationPausedReason)
	}
	// The snapshot's read of the brake (DelegationPaused) agrees: the
	// running hub stays paused after a failed pause persist.
	if !d.DelegationPaused() {
		t.Error("DelegationPaused = false after the failed write, want true: the brake holds whatever the disk did")
	}
}

// TestPauseDelegation_FollowerNeverPauses pins the ownership half of the
// brake's write (FR-023's "when hub owns dispatch"): a second gh-hud on the
// same state dir never took the lock, so its pull answers errFollower, sets
// no flag in its own memory, and writes nothing — a follower must not reach a
// file the owner would overwrite, nor brake a delegation it cannot apply.
// Delete the guard and the follower's pull creates the file.
func TestPauseDelegation_FollowerNeverPauses(t *testing.T) {
	dir := t.TempDir()
	opts := Options{Root: t.TempDir(), Dirty: "refuse", StateDir: dir}
	owner, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := owner.Owner(); !ok {
		t.Fatal("the first dispatcher does not own dispatch")
	}
	pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	follower, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	follower.delegation.clock = fixedClock{now: pulled}
	if err := follower.PauseDelegation(); !errors.Is(err, errFollower) {
		t.Fatalf("pause = %v, want errFollower: a follower never pulls the owner's brake", err)
	}
	follower.mu.Lock()
	paused := follower.delegation.paused
	follower.mu.Unlock()
	if paused {
		t.Error("the follower's flag = true, want none: a refused pull sets nothing")
	}
	if _, err := os.Stat(delegationPausePath(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s exists, want none: a follower never writes the owner's state (FR-023)", delegationPauseName)
	}
}

// TestResumeDelegation_LiftsTheBrakeDurable is FR-021's write half: a
// resume rewrites the brake's record with paused:false and the lift's own
// instant, stamped off the injected Clock, whole through atomicfile at
// mode 0600 (FR-023) — the same record the pull wrote, so the file's
// word, never its existence, is what a restart reads. The gate reads the
// flag live: the refusal that held every delegated kind is gone the
// moment the lift lands. Delete the persist and the file keeps the
// pull's word; delete the assignments and the flag never lifts.
func TestResumeDelegation_LiftsTheBrakeDurable(t *testing.T) {
	t.Run("a lift writes {paused, at} whole, the brake off", func(t *testing.T) {
		pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		lifted := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
		d := newTestDispatcher(t, "refuse")
		d.delegation.clock = fixedClock{now: pulled}
		if err := d.PauseDelegation(); err != nil {
			t.Fatalf("pause: %v", err)
		}
		if refusal := d.delegatedPauseRefusal(); refusal != delegationPausedReason {
			t.Fatalf("refusal after the pull = %q, want %q", refusal, delegationPausedReason)
		}
		d.delegation.clock = fixedClock{now: lifted}
		if err := d.ResumeDelegation(); err != nil {
			t.Fatalf("resume: %v", err)
		}
		assertDelegationPause(t, d.opts.StateDir, delegationPauseRecord{Paused: false, At: lifted})
		if refusal := d.delegatedPauseRefusal(); refusal != "" {
			t.Errorf("refusal after the lift = %q, want none", refusal)
		}
	})

	t.Run("a second lift re-stamps the record", func(t *testing.T) {
		first := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
		second := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
		d := newTestDispatcher(t, "refuse")
		d.delegation.clock = fixedClock{now: first}
		if err := d.ResumeDelegation(); err != nil {
			t.Fatalf("resume: %v", err)
		}
		d.delegation.clock = fixedClock{now: second}
		if err := d.ResumeDelegation(); err != nil {
			t.Fatalf("resume again: %v", err)
		}
		assertDelegationPause(t, d.opts.StateDir, delegationPauseRecord{Paused: false, At: second})
	})
}

// TestResumeDelegation_SurvivesTheRestart holds SC-012 for the lift
// (FR-021): the restart that must not clear a pause must not lose a
// resume either. A hub that stops resumed leaves {paused:false, at} on
// disk and boots resumed — the refusal stays gone — the pull's record
// overwritten by the lift's, so the next hub reads the lift. Delete the
// lift's persist and the restarted hub boots paused: only the owner's
// resume clears the brake, and only durably.
func TestResumeDelegation_SurvivesTheRestart(t *testing.T) {
	dir := t.TempDir()
	opts := Options{Root: t.TempDir(), Dirty: "refuse", StateDir: dir}
	pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	lifted := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	d1, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d1.delegation.clock = fixedClock{now: pulled}
	if err := d1.PauseDelegation(); err != nil {
		t.Fatalf("pause: %v", err)
	}
	d1.delegation.clock = fixedClock{now: lifted}
	if err := d1.ResumeDelegation(); err != nil {
		t.Fatalf("resume: %v", err)
	}
	assertDelegationPause(t, dir, delegationPauseRecord{Paused: false, At: lifted})
	d1.Close()

	// The hub over the same state dir boots resumed (SC-012): the
	// restart keeps what only the owner's resume could write.
	d2, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	d2.mu.Lock()
	paused, at := d2.delegation.paused, d2.delegation.pausedAt
	d2.mu.Unlock()
	if paused || !at.Equal(lifted) {
		t.Fatalf("the restarted hub = paused:%t at:%v, want resumed at %v", paused, at, lifted)
	}
	if refusal := d2.delegatedPauseRefusal(); refusal != "" {
		t.Errorf("refusal after the restart = %q, want none: a restart never re-holds a lifted brake", refusal)
	}
	d2.Close()
}

// TestResumeDelegation_AFailedWriteStillLiftsAndReports pins the lift's
// failure stance (SC-012's discipline, the record's stance): when
// delegation_pause.json cannot be written, the hub still runs resumed —
// the flag was cleared before the write and is never re-set — and the
// error comes back saying what still holds — delegation runs in this hub,
// a restart boots it paused again — with the file and its cause kept
// inside, so the owner learns the disk state alone, never that the resume
// failed. Only the restart loses what the file never got.
func TestResumeDelegation_AFailedWriteStillLiftsAndReports(t *testing.T) {
	pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	lifted := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	d := newTestDispatcher(t, "refuse")
	d.delegation.clock = fixedClock{now: pulled}
	if err := d.PauseDelegation(); err != nil {
		t.Fatalf("pause: %v", err)
	}
	// A directory on the pause file's temp path makes the rewrite fail at
	// the temp write itself — the same blockage the pause failure test
	// uses, placed after a successful pull so the lift has a held brake
	// to fail on, and the one whose errno holds across filesystems
	// (opening a directory to write is EISDIR everywhere).
	if err := os.Mkdir(delegationPausePath(d.opts.StateDir)+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	d.delegation.clock = fixedClock{now: lifted}
	err := d.ResumeDelegation()
	if err == nil {
		t.Fatalf("resume = nil, want the write to fail")
	}
	if !strings.Contains(err.Error(), "delegation runs in this hub; a restart boots it paused again") {
		t.Errorf("error = %v, want it to say %q", err, "delegation runs in this hub; a restart boots it paused again")
	}
	if !strings.Contains(err.Error(), delegationPauseName) {
		t.Errorf("error = %v, want it to name %s", err, delegationPauseName)
	}
	if !errors.Is(err, syscall.EISDIR) {
		t.Errorf("error = %v, want the persist's cause kept: opening the temp path's directory to write is EISDIR", err)
	}
	if refusal := d.delegatedPauseRefusal(); refusal != "" {
		t.Errorf("refusal after the failed write = %q, want none: the hub runs resumed whatever the disk did", refusal)
	}
	// The snapshot's read of the brake (DelegationPaused) agrees: the
	// running hub stays resumed after a failed resume persist.
	if d.DelegationPaused() {
		t.Error("DelegationPaused = true after the failed write, want false: the hub runs resumed whatever the disk did")
	}
}

// TestResumeDelegation_FollowerNeverResumes pins the ownership half of
// the lift (FR-023's "when hub owns dispatch"): a second gh-hud on the
// same state dir never took the lock, so its resume answers errFollower,
// clears no flag in its own memory, and writes nothing — a follower must
// not lift a brake the owner holds, nor reach a file the owner would
// overwrite. Delete the guard and the follower's resume rewrites the
// owner's record.
func TestResumeDelegation_FollowerNeverResumes(t *testing.T) {
	dir := t.TempDir()
	opts := Options{Root: t.TempDir(), Dirty: "refuse", StateDir: dir}
	owner, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := owner.Owner(); !ok {
		t.Fatal("the first dispatcher does not own dispatch")
	}
	pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	owner.delegation.clock = fixedClock{now: pulled}
	if err := owner.PauseDelegation(); err != nil {
		t.Fatalf("pause: %v", err)
	}
	assertDelegationPause(t, dir, delegationPauseRecord{Paused: true, At: pulled})
	lifted := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	follower, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	follower.delegation.clock = fixedClock{now: lifted}
	if err := follower.ResumeDelegation(); !errors.Is(err, errFollower) {
		t.Fatalf("resume = %v, want errFollower: a follower never lifts the owner's brake", err)
	}
	follower.mu.Lock()
	paused := follower.delegation.paused
	follower.mu.Unlock()
	if !paused {
		t.Error("the follower's flag = false, want held: a refused resume clears nothing")
	}
	// The owner's record still says the brake is held at the pull's
	// instant: the follower's refused resume reached no file (FR-023).
	assertDelegationPause(t, dir, delegationPauseRecord{Paused: true, At: pulled})
}

// TestParseDelegationPause_OnlyAPlainRecordLiftsTheBrake pins the parse's
// strictness (the load's fail-closed stance, FR-019): the brake lifts only
// on a record that plainly says paused:false; a record that never names
// paused, bytes that don't parse, or an at that doesn't parse all refuse,
// leaving the load to hold the brake. Pure on purpose — the discipline is
// the seam, not the disk.
func TestParseDelegationPause_OnlyAPlainRecordLiftsTheBrake(t *testing.T) {
	pulled := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	held := `{"paused":true,"at":"` + pulled.Format(time.RFC3339) + `"}`
	lifted := `{"paused":false,"at":"` + pulled.Format(time.RFC3339) + `"}`
	for _, tc := range []struct {
		desc string
		data string
		want delegationPauseRecord
		err  bool
	}{
		{"a held brake round-trips", held, delegationPauseRecord{Paused: true, At: pulled}, false},
		{"a lifted brake round-trips", lifted, delegationPauseRecord{At: pulled}, false},
		{"a record that never says paused refuses", `{"at":"` + pulled.Format(time.RFC3339) + `"}`, delegationPauseRecord{}, true},
		{"an empty record refuses", `{}`, delegationPauseRecord{}, true},
		{"bytes that don't parse refuse", `{`, delegationPauseRecord{}, true},
		{"an at that doesn't parse refuses", `{"paused":false,"at":"not-a-time"}`, delegationPauseRecord{}, true},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			got, err := parseDelegationPause([]byte(tc.data))
			if tc.err {
				if err == nil {
					t.Fatalf("parse(%s) = %+v, nil, want the refusal", tc.data, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parse(%s): %v", tc.data, err)
			}
			if got.Paused != tc.want.Paused || !got.At.Equal(tc.want.At) {
				t.Errorf("parse(%s) = %+v, want %+v", tc.data, got, tc.want)
			}
		})
	}
}

// TestLoadDelegationState_TheBrakeHoldsWhenItsRecordCannotBeRead pins the
// one stance the brake takes that the ledgers don't (FR-019, spec
// Assumptions): a hub boots unpaused only over a plain {paused:false}
// record — or no file at all, a first run that logs nothing. A pause file
// that cannot be read, or doesn't plainly say paused, boots the hub with the
// brake held and a warning naming the file, because an unreadable pause read
// as clear is a restart clearing the brake — exactly what the emergency
// brake exists to prevent. Delete a fail-closed set and its case boots
// unpaused.
func TestLoadDelegationState_TheBrakeHoldsWhenItsRecordCannotBeRead(t *testing.T) {
	newOver := func(t *testing.T, dir string) (*Dispatcher, []string) {
		t.Helper()
		var logs []string
		opts := Options{Root: t.TempDir(), Dirty: "refuse", StateDir: dir,
			Logf: func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) }}
		d, err := New(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d, logs
	}

	t.Run("a first run over no file starts unpaused, quietly", func(t *testing.T) {
		d, logs := newOver(t, t.TempDir())
		d.mu.Lock()
		paused := d.delegation.paused
		d.mu.Unlock()
		if paused {
			t.Error("paused = true over no file, want a first run unpaused")
		}
		if len(logs) != 0 {
			t.Errorf("logs = %q, want none: nothing was ever pulled, nothing went wrong", logs)
		}
	})

	t.Run("a plain lifted record starts unpaused", func(t *testing.T) {
		dir := t.TempDir()
		lifted := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
		if err := os.WriteFile(delegationPausePath(dir),
			[]byte(`{"paused":false,"at":"`+lifted.Format(time.RFC3339)+`"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		d, logs := newOver(t, dir)
		d.mu.Lock()
		paused, at := d.delegation.paused, d.delegation.pausedAt
		d.mu.Unlock()
		if paused {
			t.Error("paused = true over {paused:false}, want the record's word")
		}
		if !at.Equal(lifted) {
			t.Errorf("at = %v, want the record whole: %v", at, lifted)
		}
		if len(logs) != 0 {
			t.Errorf("logs = %q, want none: the record is what the load expects", logs)
		}
	})

	t.Run("a record that doesn't parse holds the brake, with the warning", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(delegationPausePath(dir), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		d, logs := newOver(t, dir)
		d.mu.Lock()
		paused := d.delegation.paused
		d.mu.Unlock()
		if !paused {
			t.Error("paused = false over an unparsable record, want the brake held")
		}
		if len(logs) != 1 || !strings.Contains(logs[0], delegationPauseName) {
			t.Errorf("logs = %q, want the one warning naming %s", logs, delegationPauseName)
		}
	})

	t.Run("a record that cannot be read holds the brake, with the warning", func(t *testing.T) {
		dir := t.TempDir()
		// A directory where the pause file would be makes its read fail
		// (the read lands on a directory) — the same blockage the
		// failed-write tests use on the write end.
		if err := os.Mkdir(delegationPausePath(dir), 0o700); err != nil {
			t.Fatal(err)
		}
		d, logs := newOver(t, dir)
		d.mu.Lock()
		paused := d.delegation.paused
		d.mu.Unlock()
		if !paused {
			t.Error("paused = false over an unreadable record, want the brake held")
		}
		if len(logs) != 1 || !strings.Contains(logs[0], delegationPauseName) {
			t.Errorf("logs = %q, want the one warning naming %s", logs, delegationPauseName)
		}
	})
}

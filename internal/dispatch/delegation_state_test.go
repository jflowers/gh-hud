package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"
	"time"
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
// on (constitution VI) — the same discipline TzLoader's own tests hold —
// and gives the rollover case a midnight to cross on purpose.
func delegationTestZone() (TzLoader, *time.Location) {
	zone := time.FixedZone("delegation-test", -5*3600)
	return TzLoader{
		Local:           func() *time.Location { return zone },
		LocaltimeExists: func() bool { return true },
	}, zone
}

// recordLedger drives recordDelegatedApplyLocked the way both apply
// paths do — under d.mu, with the zone pinned — so a unit case reads as
// one line.
func recordLedger(d *Dispatcher, tz TzLoader, repo, caseID string, facts CaseFacts, now time.Time) error {
	d.delegationTz = tz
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
	daily, stamps := maps.Clone(d2.delegationDaily), maps.Clone(d2.delegationStamps)
	d2.mu.Unlock()
	if want := map[string]DailyCounter{"acme/r": {Day: "2026-12-30", Count: 2}}; !maps.Equal(daily, want) {
		t.Errorf("daily = %v, want %v: a restart keeps the day's count", daily, want)
	}
	if want := map[string]Fingerprint{"shared_failure|acme/r|OSV": facts.fingerprint()}; !maps.Equal(stamps, want) {
		t.Errorf("stamps = %v, want %v: a restart keeps the case's stamp", stamps, want)
	}
}

// TestLoadDelegationState_UnreadableLedgersWarnAndCountFresh pins the
// tolerant half of the boot pass: a torn ledger must not block the
// hub's whole auto pass (SC-012), so a file that doesn't parse leaves
// the ledgers empty and the log says which file and why — the cause is
// kept, never swallowed. A hub that starts over a state dir holding
// neither file logs nothing at all.
func TestLoadDelegationState_UnreadableLedgersWarnAndCountFresh(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(delegationCountersPath(dir), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(delegationCasesPath(dir), []byte("["), 0o600); err != nil {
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
	daily, stamps := maps.Clone(d.delegationDaily), maps.Clone(d.delegationStamps)
	d.mu.Unlock()
	if len(daily) != 0 || len(stamps) != 0 {
		t.Errorf("ledgers = %v/%v, want both empty: an unreadable ledger counts from nothing", daily, stamps)
	}
	if len(logs) != 2 {
		t.Fatalf("logs = %q, want one warning per unreadable ledger", logs)
	}
	for i, name := range []string{delegationCountersName, delegationCasesName} {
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
	count := d.delegationDaily["acme/r"].Count
	d.mu.Unlock()
	if count != 1 {
		t.Errorf("count = %d, want 1: the apply happened, so the memory keeps its tick", count)
	}
}

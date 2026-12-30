package dispatch

import (
	"encoding/json"
	"slices"
	"testing"
	"time"
)

// TestDailyCounterJSON_PinsTheRecordShape pins the on-disk shape of the
// per-repo daily ledger: delegation_counters.json holds
// map[repo]DailyCounter (FR-023), and a renamed tag or a dropped field
// would orphan every operator's counters on upgrade (SC-012), so the
// exact keys are asserted, then round-tripped.
func TestDailyCounterJSON_PinsTheRecordShape(t *testing.T) {
	raw, err := json.Marshal(map[string]DailyCounter{
		"acme/app": {Day: "2026-12-29", Count: 3},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if want := `{"acme/app":{"day":"2026-12-29","count":3}}`; string(raw) != want {
		t.Errorf("json = %s, want %s", raw, want)
	}
	var back map[string]DailyCounter
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got, want := back["acme/app"], (DailyCounter{Day: "2026-12-29", Count: 3}); got != want {
		t.Errorf("round trip = %+v, want %+v", got, want)
	}
}

// TestFingerprint_PinsThePreimage pins the durable half of the
// fingerprint: the exact digest one fixed set of facts folds to. The
// Fingerprints in delegation_cases.json outlive the process that wrote
// them — the once-per-case cap compares what an upgrade computes
// against what the last run stored — so the preimage
// sorted(prs)|on_base|base_oid|stamp (data-model.md) is a format
// contract, not an implementation detail: a silent change would make
// every stored fingerprint look stale and loosen the cap (FR-016,
// SC-012). The PRs arrive unsorted to prove the sort feeds the hash,
// and the stamp carries a `|` the way real review-reply stamps do
// (replies.go) — it is the last component, so free text there is safe.
func TestFingerprint_PinsThePreimage(t *testing.T) {
	f := CaseFacts{
		PRs:     []int{12, 10, 11},
		OnBase:  true,
		BaseOID: "5d5b3d421e68d0e0c1a53a1c2f5e8f7a9b3c4d5e",
		Stamp:   "head-1|needs-human",
	}
	// sha256("[10 11 12]|true|5d5b3d421e68d0e0c1a53a1c2f5e8f7a9b3c4d5e|head-1|needs-human")
	want := Fingerprint("f4c5b5dfc06cd82c48ce740836912927179acc386f37c148a83ca214d126a794")
	if got := f.fingerprint(); got != want {
		t.Errorf("fingerprint(%+v) = %q, want %q", f, got, want)
	}
}

// TestFingerprint_OrderOfPRsIsIrrelevant pins the ordering rule the
// spec's edge case demands: the PRs are sorted before the hash, so two
// proposals carrying the same PR set in different orders — a
// shared-failure group re-derived between refreshes can list them
// either way — fold to one fingerprint, and a differing fingerprint
// always means the facts changed, never the listing order (FR-014,
// FR-018). Nil and empty PRs are the same no-PRs facts, the way
// CaseFacts.equal already reads them.
func TestFingerprint_OrderOfPRsIsIrrelevant(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b CaseFacts
	}{
		{
			name: "same set, listed differently",
			a:    CaseFacts{PRs: []int{10, 11, 12}, OnBase: true, BaseOID: "aaaa", Stamp: "s1"},
			b:    CaseFacts{PRs: []int{12, 10, 11}, OnBase: true, BaseOID: "aaaa", Stamp: "s1"},
		},
		{
			name: "no PRs at all: nil and empty are the same facts",
			a:    CaseFacts{},
			b:    CaseFacts{PRs: []int{}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, want := tc.a.fingerprint(), tc.b.fingerprint(); got != want {
				t.Errorf("fingerprint(%+v) = %q, want %q (fingerprint of %+v)", tc.a, got, want, tc.b)
			}
		})
	}
}

// TestFingerprint_DoesNotReorderTheCallersPRs pins the copy discipline:
// the sort happens on a clone, so fingerprinting leaves the facts' PRs
// in the order they arrived. The guards re-derive CaseFacts from live
// state and proposals carry their own; mutating a shared slice here
// would ripple sorting into code that never asked for it.
func TestFingerprint_DoesNotReorderTheCallersPRs(t *testing.T) {
	f := CaseFacts{PRs: []int{12, 10, 11}, OnBase: true, BaseOID: "aaaa", Stamp: "s1"}
	f.fingerprint()
	if want := []int{12, 10, 11}; !slices.Equal(f.PRs, want) {
		t.Errorf("PRs after fingerprint() = %v, want the caller's order %v", f.PRs, want)
	}
}

// TestFingerprint_EveryFactFlipsTheHash pins that all four components
// are in the preimage: change any one fact — the PR set, on-base, the
// base commit, the stamp — and the fingerprint must change, because the
// facts re-check refuses exactly on a fingerprint difference (FR-014)
// and the once-per-case cap re-enables exactly on one (FR-018). A
// dropped component would make two genuinely different facts collide.
func TestFingerprint_EveryFactFlipsTheHash(t *testing.T) {
	base := CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa", Stamp: "s1"}
	for _, tc := range []struct {
		name string
		next CaseFacts
	}{
		{
			name: "prs gain one",
			next: CaseFacts{PRs: []int{10, 11, 12}, OnBase: true, BaseOID: "aaaa", Stamp: "s1"},
		},
		{
			name: "prs lose one",
			next: CaseFacts{PRs: []int{10}, OnBase: true, BaseOID: "aaaa", Stamp: "s1"},
		},
		{
			name: "on base flips",
			next: CaseFacts{PRs: []int{10, 11}, OnBase: false, BaseOID: "aaaa", Stamp: "s1"},
		},
		{
			name: "base oid moves",
			next: CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "bbbb", Stamp: "s1"},
		},
		{
			name: "stamp moves",
			next: CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa", Stamp: "s2"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if base.fingerprint() == tc.next.fingerprint() {
				t.Errorf("fingerprint unchanged after %s: %q both for %+v and %+v", tc.name, base.fingerprint(), base, tc.next)
			}
		})
	}
}

// TestDelegationDayKey_ReadsTheLocalCalendarDay pins FR-017's day key:
// the YYYY-MM-DD string for the local calendar day t falls on in the
// owner's zone, read from t.In(loc) date components — never a
// Truncate(24h), which slices absolute time at UTC-aligned instants
// and reads a whole day early anywhere whose midnight is not UTC
// midnight (research.md R-08). FixedZone keeps every row off the
// machine's tzdata: the split row proves the zone conversion happens,
// the mid-local-day row is the one a Truncate implementation gets
// wrong, the pair across local midnight is the rollover that resets a
// repo's count (spec US4 #5), and the January row pins the
// zero-padded shape data-model.md fixes.
func TestDelegationDayKey_ReadsTheLocalCalendarDay(t *testing.T) {
	for _, tc := range []struct {
		name string
		at   time.Time
		loc  *time.Location
		want string
	}{
		{
			name: "23:30 UTC is the 29th in UTC but already the 30th two hours east",
			at:   time.Date(2026, 12, 29, 23, 30, 0, 0, time.UTC),
			loc:  time.FixedZone("Test/East", 2*60*60),
			want: "2026-12-30",
		},
		{
			name: "the same instant in UTC",
			at:   time.Date(2026, 12, 29, 23, 30, 0, 0, time.UTC),
			loc:  time.UTC,
			want: "2026-12-29",
		},
		{
			name: "mid-local-day instant a UTC-day truncation would misread",
			at:   time.Date(2026, 12, 30, 10, 30, 0, 0, time.UTC),
			loc:  time.FixedZone("Test/West", -7*60*60),
			want: "2026-12-30",
		},
		{
			name: "one second before local midnight is still yesterday",
			at:   time.Date(2026, 12, 30, 6, 59, 59, 0, time.UTC),
			loc:  time.FixedZone("Test/West", -7*60*60),
			want: "2026-12-29",
		},
		{
			name: "local midnight rolls the key",
			at:   time.Date(2026, 12, 30, 7, 0, 0, 0, time.UTC),
			loc:  time.FixedZone("Test/West", -7*60*60),
			want: "2026-12-30",
		},
		{
			name: "single-digit month and day stay zero-padded",
			at:   time.Date(2027, 1, 5, 9, 0, 0, 0, time.UTC),
			loc:  time.UTC,
			want: "2027-01-05",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := delegationDayKey(tc.at, tc.loc); got != tc.want {
				t.Errorf("delegationDayKey(%v, %v) = %q, want %q", tc.at, tc.loc, got, tc.want)
			}
		})
	}
}

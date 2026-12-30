package dispatch

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// TestIsDelegable_OnlyTheKindsTheOwnerListed pins the delegation gate
// (FR-001, FR-002): IsDelegable answers exactly the membership of the
// [supervisor] delegate set the owner configured, read through the
// dispatcher's live options with no hub state behind it — the config
// arrives injected the way a hub hands the dispatcher its [supervisor]
// table. The default is the point of the feature: an absent or empty
// list delegates nothing at all, so no council proposal auto-applies
// until the owner opts its kind in (spec US1 #1, SC-001). Matching is
// exact and case-sensitive (research.md R-04), and a kind Load would
// refuse — the never-delegable release among them — is never in the
// set, so it is as undelegable as one the owner left unlisted.
func TestIsDelegable_OnlyTheKindsTheOwnerListed(t *testing.T) {
	for _, tc := range []struct {
		name     string
		delegate []string
		kind     string
		want     bool
	}{
		{
			name:     "no delegate entry is the default and delegates nothing",
			delegate: nil,
			kind:     "link_fix",
			want:     false,
		},
		{
			name:     "no delegate entry leaves every kind with the owner",
			delegate: nil,
			kind:     "epic_plan",
			want:     false,
		},
		{
			name:     "an empty delegate list delegates nothing",
			delegate: []string{},
			kind:     "wrap_up",
			want:     false,
		},
		{
			name:     "a listed kind is delegable",
			delegate: []string{"link_fix", "wrap_up"},
			kind:     "link_fix",
			want:     true,
		},
		{
			name:     "the other listed kind is delegable",
			delegate: []string{"link_fix", "wrap_up"},
			kind:     "wrap_up",
			want:     true,
		},
		{
			name:     "the kind the list leaves out stays with the owner",
			delegate: []string{"link_fix", "wrap_up"},
			kind:     "epic_plan",
			want:     false,
		},
		{
			name:     "a list of one delegates exactly that kind",
			delegate: []string{"epic_plan"},
			kind:     "epic_plan",
			want:     true,
		},
		{
			name:     "a list of one delegates nothing else",
			delegate: []string{"epic_plan"},
			kind:     "link_fix",
			want:     false,
		},
		{
			name:     "the wrap_up the one-kind list leaves out stays with the owner",
			delegate: []string{"epic_plan"},
			kind:     "wrap_up",
			want:     false,
		},
		{
			name:     "matching is exact: a cased variant never listed never delegates",
			delegate: []string{"link_fix"},
			kind:     "Link_Fix",
			want:     false,
		},
		{
			name:     "a kind Load refuses is never delegable",
			delegate: []string{"wrap_up"},
			kind:     "release",
			want:     false,
		},
		{
			name:     "the empty kind is never delegable",
			delegate: []string{"link_fix"},
			kind:     "",
			want:     false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Dispatcher{opts: Options{Supervisor: config.SupervisorConfig{
				DelegationConfig: config.DelegationConfig{Delegate: tc.delegate},
			}}}
			if got := d.IsDelegable(tc.kind); got != tc.want {
				t.Errorf("IsDelegable(%q) over delegate %v = %t, want %t",
					tc.kind, tc.delegate, got, tc.want)
			}
		})
	}
}

// TestIsDelegable_ReadsTheLiveOptions pins the half of the gate a
// reload owns: supervisor settings are live-swappable (#35), so a
// config reload that edits [supervisor] delegate must be what the next
// proposal sees — IsDelegable reads the options as they stand, never a
// copy taken when the dispatcher was built. Without that, an owner who
// emptied the list would keep delegating until a restart, and FR-002's
// "no proposal auto-applies" would hold only until the process died.
// The swap below is what SetOptions does on a reload: options change
// under the lock.
func TestIsDelegable_ReadsTheLiveOptions(t *testing.T) {
	d := &Dispatcher{opts: Options{Supervisor: config.SupervisorConfig{
		DelegationConfig: config.DelegationConfig{Delegate: []string{"link_fix"}},
	}}}
	if !d.IsDelegable("link_fix") {
		t.Fatalf("IsDelegable(link_fix) over delegate [link_fix] = false, want true")
	}
	d.optsMu.Lock()
	d.opts.Supervisor.Delegate = nil
	d.optsMu.Unlock()
	if d.IsDelegable("link_fix") {
		t.Errorf("IsDelegable(link_fix) after a reload cleared delegate = true, want false")
	}
	d.optsMu.Lock()
	d.opts.Supervisor.Delegate = []string{"wrap_up"}
	d.optsMu.Unlock()
	if !d.IsDelegable("wrap_up") {
		t.Errorf("IsDelegable(wrap_up) after a reload listed it = false, want true")
	}
	if d.IsDelegable("link_fix") {
		t.Errorf("IsDelegable(link_fix) after the reload replaced the list = true, want false")
	}
}

// TestShouldDelegate_OnlyAgreementForTheProposalsChoice pins FR-006's
// routing: the verdict half of the delegation gate, stacked on the
// IsDelegable opt-in the tables above pin. True needs all three legs
// at once, and every false row isolates exactly one. The IsDelegable
// leg: a kind the owner left out of delegate escalates even when the
// council agreed on it — the spec's edge case about a case of a new
// kind arriving over a full delegate list, answered fail closed — and
// the default-empty list settles nothing at all (FR-002). The verdict
// leg: an escalate — the dissent, timeout, invalid reply or short
// council councilVerdict folds into one Kind — leaves the case with
// the owner (spec US2 #4), proved with a choice string that would
// otherwise match. The choice leg: an agreed verdict names what the
// council unanimously picked from the options it was shown, and a
// case council is shown link_fix beside escalate (runCase), so it can
// be unanimous about escalating — an agreement, but not for the
// proposal's choice; agreement on another kind's name settles nothing
// for this proposal either, and unanimous agreement on the
// never-delegable release action a wrap_up proposal carries beside it
// fails closed on the same leg. The two true rows are the feature: the
// applicable kinds FR-006 names, settled by the one verdict shape
// that may settle them without the owner.
func TestShouldDelegate_OnlyAgreementForTheProposalsChoice(t *testing.T) {
	for _, tc := range []struct {
		name     string
		delegate []string
		kind     string
		verdict  CouncilVerdictKind
		choice   string
		want     bool
	}{
		{
			name:     "a delegated link_fix agreed for its own choice settles without the owner",
			delegate: []string{"link_fix"},
			kind:     "link_fix",
			verdict:  councilVerdictAgreed,
			choice:   "link_fix",
			want:     true,
		},
		{
			name:     "a delegated wrap_up agreed for its own choice settles without the owner",
			delegate: []string{"wrap_up"},
			kind:     "wrap_up",
			verdict:  councilVerdictAgreed,
			choice:   "wrap_up",
			want:     true,
		},
		{
			name:     "a kind the list leaves out escalates even when the council agreed on it",
			delegate: []string{"link_fix", "wrap_up"},
			kind:     "epic_plan",
			verdict:  councilVerdictAgreed,
			choice:   "epic_plan",
			want:     false,
		},
		{
			name:     "an empty delegate list settles no agreement",
			delegate: nil,
			kind:     "link_fix",
			verdict:  councilVerdictAgreed,
			choice:   "link_fix",
			want:     false,
		},
		{
			name:     "an escalate verdict leaves the case with the owner",
			delegate: []string{"link_fix"},
			kind:     "link_fix",
			verdict:  councilVerdictEscalate,
			choice:   "link_fix",
			want:     false,
		},
		{
			name:     "a council unanimous about escalating agreed, but not for the proposal's choice",
			delegate: []string{"link_fix"},
			kind:     "link_fix",
			verdict:  councilVerdictAgreed,
			choice:   "escalate",
			want:     false,
		},
		{
			name:     "agreement on another kind's choice settles nothing for this proposal",
			delegate: []string{"link_fix", "wrap_up"},
			kind:     "link_fix",
			verdict:  councilVerdictAgreed,
			choice:   "wrap_up",
			want:     false,
		},
		{
			name:     "unanimous agreement on the release action never delegates",
			delegate: []string{"wrap_up"},
			kind:     "wrap_up",
			verdict:  councilVerdictAgreed,
			choice:   "release",
			want:     false,
		},
		{
			name:     "the empty kind never delegates",
			delegate: []string{"link_fix"},
			kind:     "",
			verdict:  councilVerdictAgreed,
			choice:   "",
			want:     false,
		},
		{
			name:     "a verdict this build does not know never delegates",
			delegate: []string{"link_fix"},
			kind:     "link_fix",
			verdict:  CouncilVerdictKind("deferred"),
			choice:   "link_fix",
			want:     false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Dispatcher{opts: Options{Supervisor: config.SupervisorConfig{
				DelegationConfig: config.DelegationConfig{Delegate: tc.delegate},
			}}}
			if got := d.ShouldDelegate(tc.kind, tc.verdict, tc.choice); got != tc.want {
				t.Errorf("ShouldDelegate(%q, %q, %q) over delegate %v = %t, want %t",
					tc.kind, tc.verdict, tc.choice, tc.delegate, got, tc.want)
			}
		})
	}
}

// TestDelegateSupKinds_MapsTheOwnersList pins the translation the convene
// gate runs on: every name the config vocabulary allows maps onto the
// supervisor kind whose run settles its decisions, and nothing else does —
// a name the owner could never have listed (Load refuses it) convenes
// nothing, the same fail-closed default an empty list gives. Delete a case
// arm and a delegating config silently loses the council it asked for.
func TestDelegateSupKinds_MapsTheOwnersList(t *testing.T) {
	for _, tc := range []struct {
		name     string
		delegate []string
		want     []string
	}{
		{
			name:     "no delegate entry convenes no kind",
			delegate: nil,
			want:     nil,
		},
		{
			name:     "an empty delegate list convenes no kind",
			delegate: []string{},
			want:     nil,
		},
		{
			name:     "link_fix maps onto the case kind",
			delegate: []string{"link_fix"},
			want:     []string{supKindCase},
		},
		{
			name:     "wrap_up maps onto the release kind",
			delegate: []string{"wrap_up"},
			want:     []string{supKindRelease},
		},
		{
			name:     "epic_plan maps onto the epic kind",
			delegate: []string{"epic_plan"},
			want:     []string{supKindEpic},
		},
		{
			name:     "the whole list maps in order",
			delegate: []string{"link_fix", "wrap_up", "epic_plan"},
			want:     []string{supKindCase, supKindRelease, supKindEpic},
		},
		{
			name:     "a name Load refuses stays untranslated",
			delegate: []string{"link_fix", "release", "gibberish"},
			want:     []string{supKindCase},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := delegateSupKinds(tc.delegate); !slices.Equal(got, tc.want) {
				t.Errorf("delegateSupKinds(%v) = %v, want %v", tc.delegate, got, tc.want)
			}
		})
	}
}

// TestDelegableKinds_FollowTheDelegateList pins where the convene
// allowlist comes from (US2): New derives it from the delegate list the
// options carry, SetOptions re-derives it on a reload, and the read shares
// the reload's mutex — the same live-options contract o() gives every
// other supervisor setting. Without the derivation at New a delegating
// config never convenes a council; without the re-derivation an owner who
// edited delegate would have to restart for the edit to matter.
func TestDelegableKinds_FollowTheDelegateList(t *testing.T) {
	d, err := New(Options{Root: t.TempDir(), Dirty: "refuse", StateDir: t.TempDir(),
		Supervisor: config.SupervisorConfig{
			DelegationConfig: config.DelegationConfig{Delegate: []string{"link_fix"}},
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.epicWork.Wait)
	if want := []string{supKindCase}; !slices.Equal(d.liveDelegableKinds(), want) {
		t.Fatalf("New derived delegableKinds = %v, want %v", d.liveDelegableKinds(), want)
	}
	next := d.o()
	next.Supervisor.Delegate = []string{"link_fix", "wrap_up", "epic_plan"}
	if restart := d.SetOptions(next); len(restart) != 0 {
		t.Fatalf("SetOptions = %v, want a live swap of the delegate list", restart)
	}
	if want := []string{supKindCase, supKindRelease, supKindEpic}; !slices.Equal(d.liveDelegableKinds(), want) {
		t.Errorf("delegableKinds after the reload widened the list = %v, want %v", d.liveDelegableKinds(), want)
	}
	next = d.o()
	next.Supervisor.Delegate = nil
	d.SetOptions(next)
	if kinds := d.liveDelegableKinds(); len(kinds) != 0 {
		t.Errorf("delegableKinds after the reload emptied the list = %v, want none", kinds)
	}
}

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

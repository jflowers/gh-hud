package dispatch

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	// The DST rows load America/New_York from the tz database Go embeds,
	// so they read the same transitions on a host with no zoneinfo of its
	// own (constitution VI) — FixedZone cannot draw a transition to pin.
	_ "time/tzdata"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/releases"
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
			if got := d.shouldDelegate(tc.kind, tc.verdict, tc.choice); got != tc.want {
				t.Errorf("shouldDelegate(%q, %q, %q) over delegate %v = %t, want %t",
					tc.kind, tc.verdict, tc.choice, tc.delegate, got, tc.want)
			}
		})
	}
}

// TestShouldDelegate_ThePausedBrakeHoldsEveryKind pins FR-019's gate leg:
// while the emergency brake holds, no verdict settles anything, so the
// strongest grant the owner can give — every delegable kind listed, the
// council unanimous for the proposal's own choice — waits for the owner
// exactly as a kind the list leaves out does. That is what "every
// delegated kind behaves as non-delegated" means at the gate (spec
// US5 #1): the council may still convene and its agreement may still be
// recorded, but shouldDelegate answers false, so the apply never routes
// (FR-020's first half). The brake is read live under its mutex — the
// same flag PauseDelegation pulls and a restart reloads — and the
// control row proves the hold is the brake alone: the same grant
// settles the moment it lifts. The scope row holds FR-021's promise
// from the gate's side: the lift restores exactly the kinds the
// delegate list names, so a kind the owner never listed stays the
// owner's once the brake lifts too. Delete the leg and every paused
// row answers true.
func TestShouldDelegate_ThePausedBrakeHoldsEveryKind(t *testing.T) {
	for _, tc := range []struct {
		name     string
		paused   bool
		kind     string
		delegate []string
		want     bool
	}{
		{
			name:   "the brake holds the strongest link_fix grant",
			paused: true,
			kind:   "link_fix",
			want:   false,
		},
		{
			name:   "the brake holds the strongest wrap_up grant",
			paused: true,
			kind:   "wrap_up",
			want:   false,
		},
		{
			name:   "the brake holds the strongest epic_plan grant",
			paused: true,
			kind:   "epic_plan",
			want:   false,
		},
		{
			name:   "the same grant settles once the brake lifts",
			paused: false,
			kind:   "link_fix",
			want:   true,
		},
		{
			name:     "the lift restores only the kinds the list names",
			paused:   false,
			kind:     "epic_plan",
			delegate: []string{"link_fix", "wrap_up"},
			want:     false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			listed := tc.delegate
			if listed == nil {
				listed = []string{"link_fix", "wrap_up", "epic_plan"}
			}
			d := &Dispatcher{opts: Options{Supervisor: config.SupervisorConfig{
				DelegationConfig: config.DelegationConfig{Delegate: listed},
			}}}
			d.mu.Lock()
			d.delegation.paused = tc.paused
			d.mu.Unlock()
			got := d.shouldDelegate(tc.kind, councilVerdictAgreed, tc.kind)
			if got != tc.want {
				t.Errorf("shouldDelegate(%q, agreed, %q) while paused=%t = %t, want %t",
					tc.kind, tc.kind, tc.paused, got, tc.want)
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

// TestFactsRecheck_RefusesWhenAnyFactMoved is quickstart §9's first
// command, and the seam's own battery: the flow tests pin that each
// delegated apply runs the re-check and leaves the case for the owner
// (TestSupervisorWithCouncil_DelegatedApplyRefusesWhenFactsMoved,
// TestRunReleaseCase_DelegatedWrapUpRefusesWhenFactsMoved); these rows
// pin the comparison itself (FR-014, spec US4 #1, SC-007). The live
// facts come from a raised train — the same re-derivation a refresh
// performs — so every row runs through caseByID(d.Cases(), …) the way
// the apply paths do. The pass rows matter as much as the refusals:
// the reorder row pins that the compare is the sorted Fingerprint,
// never CaseFacts.equal — a re-derived group can list the same PRs
// either way, and the spec's edge case says that is the same facts,
// not a refusal.
func TestFactsRecheck_RefusesWhenAnyFactMoved(t *testing.T) {
	d := supervisedDispatcher(t, "propose", &fakeSupervisor{})
	_, _, items := osvItems("m1")
	d.updateTrain(items)
	live, ok := caseByID(d.Cases(), osvCase)
	if !ok {
		t.Fatalf("case %s missing from the raised train: %+v", osvCase, d.Cases())
	}
	// The facts the refresh derived: PRs 1 and 2 fail the required OSV
	// check, which the base branch fails too, over base commit m1.
	wantLive := CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m1"}
	if !live.equal(wantLive) {
		t.Fatalf("live facts = %+v, want %+v", live.CaseFacts, wantLive)
	}
	for _, tc := range []struct {
		name     string
		proposal CaseFacts
		want     string
	}{
		{
			name:     "the facts as the case holds them pass",
			proposal: live.CaseFacts,
			want:     "",
		},
		{
			name:     "the same PRs listed the other way pass: the compare sorts",
			proposal: CaseFacts{PRs: []int{2, 1}, OnBase: true, BaseOID: "m1"},
			want:     "",
		},
		{
			name:     "a proposal that adds a PR refuses",
			proposal: CaseFacts{PRs: []int{1, 2, 3}, OnBase: true, BaseOID: "m1"},
			want:     factsChangedReason,
		},
		{
			name:     "a proposal that loses a PR refuses",
			proposal: CaseFacts{PRs: []int{1}, OnBase: true, BaseOID: "m1"},
			want:     factsChangedReason,
		},
		{
			name:     "a proposal over the other base state refuses",
			proposal: CaseFacts{PRs: []int{1, 2}, OnBase: false, BaseOID: "m1"},
			want:     factsChangedReason,
		},
		{
			name:     "a proposal over a moved base commit refuses",
			proposal: CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m2"},
			want:     factsChangedReason,
		},
		{
			name:     "a proposal over a moved stamp refuses",
			proposal: CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m1", Stamp: "s2"},
			want:     factsChangedReason,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := d.recheckDelegatedFacts(osvCase, tc.proposal); got != tc.want {
				t.Errorf("recheckDelegatedFacts(%q, %+v) = %q, want %q", osvCase, tc.proposal, got, tc.want)
			}
		})
	}
}

// TestFactsRecheck_CaseGoneFromTheRefreshRefuses pins the fail-closed
// half of the re-check: a proposal can never apply over facts the
// refresh no longer shows, and the sharpest form is the case itself
// gone — the fix merged, the group dissolved, so the next refresh
// derives no case at all. The missing-case branch refuses before any
// facts compare; delete it and the lookup falls through to the zero
// Case's facts, which an empty proposal would fingerprint-match, so
// the empty-facts row is the one that fails (constitution VI: every
// early return gets a test that fails without it). The real-facts row
// pins the semantics for a proposal carrying the case's own facts; the
// wrap-up flow test walks the same refusal end-to-end over a release
// whose latest moved.
func TestFactsRecheck_CaseGoneFromTheRefreshRefuses(t *testing.T) {
	d := supervisedDispatcher(t, "propose", &fakeSupervisor{})
	_, _, items := osvItems("m1")
	d.updateTrain(items)
	live, ok := caseByID(d.Cases(), osvCase)
	if !ok {
		t.Fatalf("case %s missing from the raised train", osvCase)
	}
	if got := d.recheckDelegatedFacts(osvCase, live.CaseFacts); got != "" {
		t.Fatalf("recheck with the facts holding = %q, want \"\"", got)
	}
	// The refresh lands with nothing failing: the case the proposal
	// was built on is gone from it.
	d.updateTrain(nil)
	if got := d.recheckDelegatedFacts(osvCase, CaseFacts{}); got != factsChangedReason {
		t.Errorf("recheck over a case the refresh no longer shows, empty facts = %q, want %q", got, factsChangedReason)
	}
	if got := d.recheckDelegatedFacts(osvCase, live.CaseFacts); got != factsChangedReason {
		t.Errorf("recheck over a case the refresh no longer shows, the case's own facts = %q, want %q", got, factsChangedReason)
	}
}

// TestDailyCapFivePerRepo_TheSixthForTheRepoOnTheDayRefuses is
// quickstart §9's second command, and the cap's own battery: the flow
// tests pin that each delegated apply runs the cap and leaves the case
// for the owner
// (TestSupervisorWithCouncil_DelegatedApplyRefusesWhenDailyCapSpent,
// TestRunReleaseCase_DelegatedWrapUpRefusesWhenDailyCapSpent); these
// rows pin the decision itself (FR-015, spec US4 #2, SC-008). The
// clock and zone are the test's own — the day the cap counts is never
// the machine's (constitution VI) — and the pass rows matter as much
// as the refusals: a repo that spent four may still apply, another
// repo's spend never counts against this one, and a ledger from
// yesterday counts as zero, because the refusal must agree with the
// reset the record performs when the day changes (FR-017). The
// over-cap row fails closed: a corrupt count past five refuses rather
// than granting a sixth.
func TestDailyCapFivePerRepo_TheSixthForTheRepoOnTheDayRefuses(t *testing.T) {
	tz, zone := delegationTestZone()
	noon := time.Date(2026, 6, 15, 12, 0, 0, 0, zone)
	day := delegationDayKey(noon, zone)
	for _, tc := range []struct {
		name  string
		daily map[string]DailyCounter
		repo  string
		want  string
	}{
		{
			name:  "no ledger at all: the first applies pass",
			daily: nil,
			repo:  "acme/r",
			want:  "",
		},
		{
			name:  "four spent today still apply",
			daily: map[string]DailyCounter{"acme/r": {Day: day, Count: 4}},
			repo:  "acme/r",
			want:  "",
		},
		{
			name:  "five spent today is the cap",
			daily: map[string]DailyCounter{"acme/r": {Day: day, Count: 5}},
			repo:  "acme/r",
			want:  dailyCapReason,
		},
		{
			name:  "a count past the cap fails closed",
			daily: map[string]DailyCounter{"acme/r": {Day: day, Count: 6}},
			repo:  "acme/r",
			want:  dailyCapReason,
		},
		{
			name:  "another repo's five never counts against this one",
			daily: map[string]DailyCounter{"acme/other": {Day: day, Count: 5}},
			repo:  "acme/r",
			want:  "",
		},
		{
			name:  "yesterday's five counts from zero again",
			daily: map[string]DailyCounter{"acme/r": {Day: "2026-06-14", Count: 5}},
			repo:  "acme/r",
			want:  "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Dispatcher{
				delegation: delegation{
					daily: tc.daily,
					clock: fixedClock{now: noon},
					tz:    tz,
				},
			}
			if got := d.delegatedDailyCapRefusal(tc.repo); got != tc.want {
				t.Errorf("delegatedDailyCapRefusal(%q) = %q, want %q", tc.repo, got, tc.want)
			}
		})
	}
}

// TestDailyCapFivePerRepo_TheRolledOverDayCountsFromZero pins spec US4
// #5 end to end through the ledger: five applies spent on the day the
// clock pins refuse the sixth, and the same repo's count starts over
// once the local calendar day rolls — an assignment to the injected
// clock, never a sleep (constitution VI). The record is the one both
// apply paths share (recordLedger drives it the way they do), so the
// Day the counter holds and the day the check computes are the same
// derivation, and the zone's local midnight — UTC-5, so not UTC
// midnight — is the boundary the rollover crosses (research.md R-08).
func TestDailyCapFivePerRepo_TheRolledOverDayCountsFromZero(t *testing.T) {
	tz, zone := delegationTestZone()
	dayOne := time.Date(2026, 6, 15, 23, 0, 0, 0, zone)
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tz
	d.delegation.clock = fixedClock{now: dayOne}
	for i := 0; i < delegationDailyCap; i++ {
		if err := recordLedger(d, tz, "acme/r", fmt.Sprintf("shared_failure|acme/r|deps%d", i), CaseFacts{}, dayOne); err != nil {
			t.Fatalf("seed %d: %v", i, err)
		}
	}
	if got := d.delegatedDailyCapRefusal("acme/r"); got != dailyCapReason {
		t.Fatalf("the sixth apply of the day = %q, want %q: five are already spent", got, dailyCapReason)
	}
	// 23:00 local plus ninety minutes is past the owner's midnight:
	// the new day's count starts at zero, so the same repo applies.
	d.delegation.clock = fixedClock{now: time.Date(2026, 6, 16, 0, 30, 0, 0, zone)}
	if got := d.delegatedDailyCapRefusal("acme/r"); got != "" {
		t.Errorf("the first apply of the next day = %q, want \"\": the rolled-over day counts from zero (US4 #5)", got)
	}
}

// TestDailyCapFivePerRepo_DSTKeepsTheDayOnTheCalendar pins the spec's edge
// case — the per-repo daily counter crossing a daylight-saving transition
// (FR-015, FR-017, research.md R-08): the day the cap counts is the owner's
// local calendar day, read per tick through In(loc) the same way R-07's
// window count reads its hours, so a transition inside the day never shifts
// the budget's boundaries. Fall back (America/New_York, 2026-11-01, the
// 25-hour day): the 01:00 wall hour happens twice — once EDT, once EST —
// and both passes are one calendar day, so applies in each spend the one
// day's budget; the sixth still refuses at 23:30 local, an instant past
// UTC midnight that a Truncate(24h) day key would already call tomorrow,
// and the budget rolls over only at the owner's local midnight. Spring
// forward (2026-03-08, the 23-hour day): the 02:00 wall hour never happens
// — no tick lands in it, it creates no day and moves no boundary — so
// applies before and after the skip spend the same day's budget, and the
// rollover still lands on local midnight, never an absolute 24-hour step
// past it. The transitions come off the tz database Go embeds — FixedZone
// cannot draw one — pinned the same way the window's DST rows are
// (objection_window_test.go).
func TestDailyCapFivePerRepo_DSTKeepsTheDayOnTheCalendar(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	tz := tzLoader{
		Local:           func() *time.Location { return ny },
		LocaltimeExists: func() bool { return true },
	}

	t.Run("fall back: the hour that repeats spends one budget", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		// Five applies across the 25-hour local day 2026-11-01, one in
		// each pass of the repeated 01:00 wall hour: 05:30 UTC is 01:30
		// EDT, the hour's first pass, and 06:30 UTC is 01:30 EST, its
		// second — the same wall hour twice, one calendar day.
		for i, at := range []time.Time{
			time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC),
			time.Date(2026, 11, 1, 6, 30, 0, 0, time.UTC),
			time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
			time.Date(2026, 11, 1, 18, 0, 0, 0, time.UTC),
			time.Date(2026, 11, 1, 22, 0, 0, 0, time.UTC),
		} {
			if err := recordLedger(d, tz, "acme/r", fmt.Sprintf("shared_failure|acme/r|deps%d", i), CaseFacts{}, at); err != nil {
				t.Fatalf("seed %d: %v", i, err)
			}
		}
		assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
			"acme/r": {Day: "2026-11-01", Count: 5},
		})
		// The sixth, at 23:30 local — 04:30 UTC on the 2nd, so a day key
		// sliced at absolute 24-hour boundaries would already call it
		// tomorrow. The calendar day hasn't rolled: the fall-back day is
		// 25 hours long, and the whole of it is one day's budget (spec
		// US4 #2, SC-008).
		d.delegation.clock = fixedClock{now: time.Date(2026, 11, 2, 4, 30, 0, 0, time.UTC)}
		if got := d.delegatedDailyCapRefusal("acme/r"); got != dailyCapReason {
			t.Fatalf("the sixth apply of the fall-back day = %q, want %q: the local day is 25 hours long and all of it is one budget", got, dailyCapReason)
		}
		// Local midnight crossed — 00:30 EST on the 2nd — and the count
		// starts over (spec US4 #5), the reset the record performs
		// agreeing with the refusal above (FR-017).
		nextDay := time.Date(2026, 11, 2, 5, 30, 0, 0, time.UTC)
		d.delegation.clock = fixedClock{now: nextDay}
		if got := d.delegatedDailyCapRefusal("acme/r"); got != "" {
			t.Fatalf("the first apply of the next day = %q, want \"\": the rolled-over day counts from zero across the transition", got)
		}
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|fresh", CaseFacts{}, nextDay); err != nil {
			t.Fatalf("record the next day's apply: %v", err)
		}
		assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
			"acme/r": {Day: "2026-11-02", Count: 1},
		})
	})

	t.Run("spring forward: the hour that never happened moves no boundary", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		// Five applies across the 23-hour local day 2026-03-08,
		// bracketing the skip: 06:30 UTC is 01:30 EST, before it, and
		// 07:30 UTC is 03:30 EDT, after it — the 02:30 between them never
		// happened on the wall. The last seed sits past UTC midnight:
		// 01:00 UTC on the 9th is still 21:00 EDT on the 8th.
		for i, at := range []time.Time{
			time.Date(2026, 3, 8, 6, 30, 0, 0, time.UTC),
			time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC),
			time.Date(2026, 3, 8, 16, 0, 0, 0, time.UTC),
			time.Date(2026, 3, 8, 22, 0, 0, 0, time.UTC),
			time.Date(2026, 3, 9, 1, 0, 0, 0, time.UTC),
		} {
			if err := recordLedger(d, tz, "acme/r", fmt.Sprintf("shared_failure|acme/r|deps%d", i), CaseFacts{}, at); err != nil {
				t.Fatalf("seed %d: %v", i, err)
			}
		}
		assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
			"acme/r": {Day: "2026-03-08", Count: 5},
		})
		// The sixth at 22:30 EDT — 02:30 UTC on the 9th, still the local
		// day — refuses: the skipped hour didn't split the day or grant a
		// fresh budget for the tail of it.
		d.delegation.clock = fixedClock{now: time.Date(2026, 3, 9, 2, 30, 0, 0, time.UTC)}
		if got := d.delegatedDailyCapRefusal("acme/r"); got != dailyCapReason {
			t.Fatalf("the sixth apply of the spring-forward day = %q, want %q: the local day is 23 hours long and the skip split nothing", got, dailyCapReason)
		}
		// And the rollover still lands on local midnight: 00:30 EDT on
		// the 9th — 04:30 UTC, 23.5 absolute hours after the day began —
		// is the next day, never a continuation of the one the skip
		// shortened (FR-017).
		nextDay := time.Date(2026, 3, 9, 4, 30, 0, 0, time.UTC)
		d.delegation.clock = fixedClock{now: nextDay}
		if got := d.delegatedDailyCapRefusal("acme/r"); got != "" {
			t.Fatalf("the first apply after the spring-forward rollover = %q, want \"\": the shortened day still ends at local midnight", got)
		}
		if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|fresh", CaseFacts{}, nextDay); err != nil {
			t.Fatalf("record the next day's apply: %v", err)
		}
		assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
			"acme/r": {Day: "2026-03-09", Count: 1},
		})
	})
}

// TestPerCaseOnceUntilFactsChange_TheSameFactsSecondApplyRefuses is
// quickstart §9's third command, and the cap's own battery: the flow
// tests pin that each delegated apply runs the cap and leaves the case
// for the owner
// (TestSupervisorWithCouncil_DelegatedApplyRefusesWhenSameFactsAlreadyApplied,
// TestRunReleaseCase_DelegatedWrapUpRefusesWhenSameFactsAlreadyApplied);
// these rows pin the decision itself (FR-016, FR-018, spec US4 #3-4,
// SC-009). The pass rows matter as much as the refusals: a case with no
// stamp applies as its first, a stamp whose facts differ — the spec's
// own prs [10, 11] → [10, 11, 12], and the stamp-only move its edge case
// asks about — re-enables exactly one apply, and another case's stamp
// never counts against this one. The reorder row pins that the compare
// is the sorted Fingerprint: the same PRs listed either way are the same
// facts, so the second apply of them refuses (the edge case data-model
// pins).
func TestPerCaseOnceUntilFactsChange_TheSameFactsSecondApplyRefuses(t *testing.T) {
	for _, tc := range []struct {
		name     string
		stamps   map[string]Fingerprint
		caseID   string
		proposal CaseFacts
		want     string
	}{
		{
			name:     "no ledger at all: the first apply passes",
			stamps:   nil,
			caseID:   "shared_failure|acme/r|ci",
			proposal: CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa"},
			want:     "",
		},
		{
			name: "the same facts a second time refuses",
			stamps: map[string]Fingerprint{
				"shared_failure|acme/r|ci": CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa"}.fingerprint(),
			},
			caseID:   "shared_failure|acme/r|ci",
			proposal: CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa"},
			want:     caseCapReason,
		},
		{
			name: "the same facts listed the other way still refuse: the compare sorts",
			stamps: map[string]Fingerprint{
				"shared_failure|acme/r|ci": CaseFacts{PRs: []int{11, 10}, OnBase: true, BaseOID: "aaaa"}.fingerprint(),
			},
			caseID:   "shared_failure|acme/r|ci",
			proposal: CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa"},
			want:     caseCapReason,
		},
		{
			name: "changed facts — the prs gain one — may apply once more",
			stamps: map[string]Fingerprint{
				"shared_failure|acme/r|ci": CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa"}.fingerprint(),
			},
			caseID:   "shared_failure|acme/r|ci",
			proposal: CaseFacts{PRs: []int{10, 11, 12}, OnBase: true, BaseOID: "aaaa"},
			want:     "",
		},
		{
			name: "a stamp-only change re-enables one apply too",
			stamps: map[string]Fingerprint{
				"shared_failure|acme/r|ci": CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa", Stamp: "s1"}.fingerprint(),
			},
			caseID:   "shared_failure|acme/r|ci",
			proposal: CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa", Stamp: "s2"},
			want:     "",
		},
		{
			name: "another case's stamp never counts against this one",
			stamps: map[string]Fingerprint{
				"shared_failure|acme/other|ci": CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa"}.fingerprint(),
			},
			caseID:   "shared_failure|acme/r|ci",
			proposal: CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa"},
			want:     "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Dispatcher{delegation: delegation{stamps: tc.stamps}}
			if got := d.delegatedCaseCapRefusal(tc.caseID, tc.proposal); got != tc.want {
				t.Errorf("delegatedCaseCapRefusal(%q, %+v) = %q, want %q", tc.caseID, tc.proposal, got, tc.want)
			}
		})
	}
}

// TestPerCaseOnceUntilFactsChange_TheRecordedStampBindsTheNextApply pins
// the cap against the ledger the record itself writes: what
// recordDelegatedApplyLocked stamped — the fingerprint of the facts the
// apply spent — is what the cap compares, so a case that already settled
// its facts refuses until they change (FR-016), and the change
// re-enables exactly one apply (FR-018, spec US4 #4). Delete the stamp
// write in the record and the refusal flips to permitted — the cap would
// read a ledger nothing maintains; delete the cap's compare and the
// first assertion fails.
func TestPerCaseOnceUntilFactsChange_TheRecordedStampBindsTheNextApply(t *testing.T) {
	tz, zone := delegationTestZone()
	noon := time.Date(2026, 12, 30, 12, 0, 0, 0, zone)
	d := newTestDispatcher(t, "refuse")
	settled := CaseFacts{PRs: []int{10, 11}, OnBase: true, BaseOID: "aaaa"}
	if err := recordLedger(d, tz, "acme/r", "shared_failure|acme/r|ci", settled, noon); err != nil {
		t.Fatalf("record the case's first apply: %v", err)
	}
	if got := d.delegatedCaseCapRefusal("shared_failure|acme/r|ci", settled); got != caseCapReason {
		t.Fatalf("the same facts a second time = %q, want %q: the case already settled them (FR-016)", got, caseCapReason)
	}
	// The facts changed — prs [10, 11] → [10, 11, 12] — so the case may
	// apply once more (spec US4 #4).
	changed := CaseFacts{PRs: []int{10, 11, 12}, OnBase: true, BaseOID: "aaaa"}
	if got := d.delegatedCaseCapRefusal("shared_failure|acme/r|ci", changed); got != "" {
		t.Errorf("changed facts = %q, want \"\": a facts change re-enables one apply (FR-018)", got)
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

// delegationSeamSetup builds the dispatcher T038's seam battery runs on: a
// live train holding the OSV case (so the facts re-check derives real live
// facts the way a refresh would), the clock and zone pinned so the day the
// caps count is never the machine's (constitution VI), and the ledgers
// seeded under mu the way a restart would have loaded them. The case's
// live facts come back for the rows that must match them.
func delegationSeamSetup(t *testing.T, daily map[string]DailyCounter, stamps map[string]Fingerprint, paused bool) (*Dispatcher, CaseFacts) {
	t.Helper()
	tz, zone := delegationTestZone()
	noon := time.Date(2026, 6, 15, 12, 0, 0, 0, zone)
	d := supervisedDispatcher(t, "propose", &fakeSupervisor{})
	_, _, items := osvItems("m1")
	d.updateTrain(items)
	live, ok := caseByID(d.Cases(), osvCase)
	if !ok {
		t.Fatalf("case %s missing from the raised train: %+v", osvCase, d.Cases())
	}
	wantLive := CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m1"}
	if !live.equal(wantLive) {
		t.Fatalf("live facts = %+v, want %+v", live.CaseFacts, wantLive)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.delegation.tz = tz
	d.delegation.clock = fixedClock{now: noon}
	d.delegation.paused = paused
	d.delegation.daily = daily
	d.delegation.stamps = stamps
	return d, live.CaseFacts
}

// delegationNoonDay is the pinned day the seam battery counts, derived the
// way the cap and the record both do, so a seeded ledger and a recorded
// tick land in the same bucket.
func delegationNoonDay() string {
	_, zone := delegationTestZone()
	noon := time.Date(2026, 6, 15, 12, 0, 0, 0, zone)
	return delegationDayKey(noon, zone)
}

// TestApplyDelegated_RefusesInEvaluationOrder is T038's own battery over
// the serialized seam, pinning what the legs' own batteries (which prove
// each comparison alone) cannot: the evaluation order data-model.md fixes
// — paused? then the facts re-check, then the per-repo daily cap, then the
// once-per-case cap, then the apply — is the order the seam actually runs.
// Every refusing row seeds a dispatcher where several legs would refuse;
// the answer is the first leg's reason alone, and the apply closure never
// ran behind a refusal (constitution VI: delete a leg from the seam and
// its row fails with the next leg's reason). The last row is the pass
// half: every leg holding lets the apply through, and the spend is
// success's tail — the ledger ticks exactly once, under the clock the cap
// reads, never the wall, and the case is stamped with the facts'
// fingerprint. Refused rows never spend: the files a restart would load
// stay absent.
func TestApplyDelegated_RefusesInEvaluationOrder(t *testing.T) {
	day := delegationNoonDay()
	liveFacts := CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m1"}
	for _, tc := range []struct {
		name     string
		paused   bool
		proposal CaseFacts
		daily    map[string]DailyCounter
		stamped  bool
		want     string
		apply    bool
	}{
		{
			name:     "pause outranks moved facts, a spent day and a stamped case",
			paused:   true,
			proposal: CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m2"},
			daily:    map[string]DailyCounter{"acme/r": {Day: day, Count: delegationDailyCap}},
			stamped:  true,
			want:     delegationPausedReason,
		},
		{
			name:     "moved facts outrank both caps",
			proposal: CaseFacts{PRs: []int{1, 2}, OnBase: true, BaseOID: "m2"},
			daily:    map[string]DailyCounter{"acme/r": {Day: day, Count: delegationDailyCap}},
			stamped:  true,
			want:     factsChangedReason,
		},
		{
			name:     "a spent day outranks the case cap",
			proposal: liveFacts,
			daily:    map[string]DailyCounter{"acme/r": {Day: day, Count: delegationDailyCap}},
			stamped:  true,
			want:     dailyCapReason,
		},
		{
			name:     "a stamped case refuses while the day still has room",
			proposal: liveFacts,
			daily:    map[string]DailyCounter{"acme/r": {Day: day, Count: delegationDailyCap - 1}},
			stamped:  true,
			want:     caseCapReason,
		},
		{
			name:     "every leg holding applies and spends once",
			proposal: liveFacts,
			daily:    map[string]DailyCounter{"acme/r": {Day: day, Count: delegationDailyCap - 1}},
			want:     "",
			apply:    true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stamps map[string]Fingerprint
			if tc.stamped {
				stamps = map[string]Fingerprint{osvCase: liveFacts.fingerprint()}
			}
			d, live := delegationSeamSetup(t, tc.daily, stamps, tc.paused)
			ran := false
			refusal, err := d.applyDelegated("acme/r", osvCase, tc.proposal, func() error {
				ran = true
				return nil
			})
			if refusal != tc.want {
				t.Errorf("applyDelegated refusal = %q, want %q", refusal, tc.want)
			}
			if err != nil {
				t.Errorf("applyDelegated err = %v, want none: a refusal is not a failure", err)
			}
			if ran != tc.apply {
				t.Errorf("the apply closure ran = %t, want %t: a refused apply never runs", ran, tc.apply)
			}
			if tc.apply {
				// The spend is the success's tail, counted on the pinned
				// day the cap compared against: one tick, one stamp.
				assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
					"acme/r": {Day: day, Count: delegationDailyCap},
				})
				assertDelegationStamps(t, d.opts.StateDir, map[string]Fingerprint{osvCase: live.fingerprint()})
			} else {
				assertNoDelegationLedgers(t, d.opts.StateDir)
			}
		})
	}
}

// TestApplyDelegated_TwoRacingAppliesSeeEachOthersSpend is the race the
// data model's edge case names (research.md R-08): two delegated applies
// for the same repo arriving in the same second. The seam runs the whole
// sequence — guards, apply, spend — under delegationApplyMu, so the two
// cannot interleave: whichever wins parks mid-apply inside the shared
// closure (the same parked handshake the wrap-up race test holds #630's
// marker with), holding the sequence open while the other is still
// outside. The loser cannot pass its guards until the winner's record has
// landed, so its daily leg reads the spent count — or its case leg the
// stamped fingerprint — and it refuses while the winner is still
// mid-apply. The assertions hold whichever goroutine wins, because the
// mutex makes the outcome scheduling-independent: exactly one applied,
// exactly one refused with the leg's own reason, and the ledger holds the
// cap exactly — never six. The TryLock probe over the held mutex — the
// same white-box occupancy check wrapUpInFlight makes over #630's marker
// — is the check that fails when the serialization is deleted: without
// the mutex the parked winner holds nothing, the probe slips in, and the
// unfixed sequence lets the loser's guards read the unspent ledgers
// while the winner parks, so both apply (constitution VI: delete the
// mutex and the test goes red).
func TestApplyDelegated_TwoRacingAppliesSeeEachOthersSpend(t *testing.T) {
	day := delegationNoonDay()
	for _, tc := range []struct {
		name        string
		spent       int
		wantRefusal string
		wantCount   int
	}{
		{
			name:        "the daily cap's last slot",
			spent:       delegationDailyCap - 1,
			wantRefusal: dailyCapReason,
			wantCount:   delegationDailyCap,
		},
		{
			name:        "the once-per-case stamp",
			spent:       2,
			wantRefusal: caseCapReason,
			wantCount:   3,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, live := delegationSeamSetup(t,
				map[string]DailyCounter{"acme/r": {Day: day, Count: tc.spent}}, nil, false)
			// The once-parked closure: whichever racing apply wins the
			// mutex runs its apply and parks mid-flight; the other
			// caller of the closure passes the Do through.
			var parked sync.Once
			entered := make(chan struct{})
			release := make(chan struct{})
			type outcome struct {
				refusal string
				err     error
			}
			outcomes := make(chan outcome, 2)
			apply := func() error { //nolint:unparam // applyDelegated's contract takes func() error; this test's apply never fails
				parked.Do(func() { close(entered); <-release })
				return nil
			}
			for range 2 {
				go func() {
					refusal, err := d.applyDelegated("acme/r", osvCase, live, apply)
					outcomes <- outcome{refusal, err}
				}()
			}
			// The winner is mid-apply, holding the sequence open; the
			// loser is held outside it. The probe is the check that makes
			// deleting the serialization deterministically red: while an
			// apply is in flight the seam holds delegationApplyMu — the
			// same white-box occupancy check wrapUpInFlight makes over
			// #630's marker — and TryLock is a probe here, never a gate.
			// Letting the winner go is the only move left, and the
			// loser's guards run strictly after the winner's spend lands.
			<-entered
			if d.delegation.applyMu.TryLock() {
				d.delegation.applyMu.Unlock()
				t.Fatal("the delegated sequence isn't held while an apply is in flight")
			}
			close(release)

			applied, refused := 0, 0
			for range 2 {
				got := <-outcomes
				switch {
				case got.refusal == tc.wantRefusal && got.err == nil:
					refused++
				case got.refusal == "" && got.err == nil:
					applied++
				default:
					t.Errorf("one of the racing applies: refusal %q, err %v", got.refusal, got.err)
				}
			}
			if applied != 1 || refused != 1 {
				t.Fatalf("the racing applies: %d applied, %d refused with %q, want exactly one of each",
					applied, refused, tc.wantRefusal)
			}
			// Both calls have returned, so the sequence is free again.
			if !d.delegation.applyMu.TryLock() {
				t.Fatal("the delegated sequence is still held after both applies are done")
			}
			d.delegation.applyMu.Unlock()
			// The ledger holds the cap exactly: the winner spent, the
			// loser never did, and the stamp is the facts' one identity.
			assertDelegationCounters(t, d.opts.StateDir, map[string]DailyCounter{
				"acme/r": {Day: day, Count: tc.wantCount},
			})
			assertDelegationStamps(t, d.opts.StateDir, map[string]Fingerprint{osvCase: live.fingerprint()})
		})
	}
}

// appCase is the US2 #1 acceptance scenario's case: a shared OSV failure in
// acme/app whose linked fix is #42 — the exact values quickstart §4 names,
// kept apart from the wiring tests' acme/r fixtures so each layer owns its
// own numbers.
const appCase = "shared_failure|acme/app|OSV"

// specLinkFixItems builds the US2 #1 scenario's train: two PRs failing the
// required OSV check on base m1 in acme/app, and the green fix #42 waiting
// on review.
func specLinkFixItems() (a, b model.Item, items []model.Item) {
	a, b = osvPR(1, "m1"), osvPR(2, "m1")
	a.Repo, b.Repo = "acme/app", "acme/app"
	a.Title = "feat: one"
	fix := trainPR(42)
	fix.Repo = "acme/app"
	fix.Title = "fix: override the vulnerable dependency"
	fix.ReviewDecision = "REVIEW_REQUIRED"
	return a, b, []model.Item{a, b, fix}
}

// specReleaseSetup builds the US2 #2 scenario at the values the acceptance
// criteria name: acme/app's release is due — 25 commits since v0.8.0 with a
// feature among them, so the conventional commits call for v0.9.0 — issues
// 10 and 11 open in it, wrap_up delegated through the production SetOptions
// path, and a fake GitHub serving the wrap-up's reads and posts. The run
// seam is the caller's; the case comes back parked as running so the test
// may drive runReleaseCase over it.
func specReleaseSetup(t *testing.T, run func(context.Context, supervisorSpec) ([]byte, error)) (*Dispatcher, *wrapGitHub, Case, releaseCase) {
	t.Helper()
	d, _ := releaseDispatcher(t, releases.Repo{
		Repo: "acme/app", Latest: "v0.8.0", Ahead: 25, Rules: releases.DefaultRules(),
		Pending:    releases.Pending{Feats: 1, Fixes: 2, Oldest: time.Now().Add(-48 * time.Hour)},
		CompareURL: "https://github.com/acme/app/compare/v0.8.0...main",
		LastRun:    &releases.Run{Status: "completed", Conclusion: "success"},
	})
	d.opts.HumanGate = "human-gate"
	d.opts.Supervisor = config.SupervisorConfig{Enabled: true, Mode: "propose", TimeoutSecs: 30,
		Model: "anthropic/claude-sonnet-4", Council: councilTwoVendors()}
	g := &wrapGitHub{issues: map[string]string{
		"user":                     `{"login": "you"}`,
		"repos/acme/app/issues/10": openIssue(10),
		"repos/acme/app/issues/11": openIssue(11),
		fmt.Sprintf("repos/acme/app/issues?state=open&per_page=%d&page=1", wrapUpScanPageSize): `[]`,
	}}
	d.ghREST, d.ghPost, d.ghMutate = g.rest, g.post, g.mutate
	d.supervisorRun = run
	next := d.o()
	next.Supervisor.Delegate = []string{string(CaseActionWrapUp)}
	if restart := d.SetOptions(next); len(restart) != 0 {
		t.Fatalf("SetOptions = %v, want a live swap of the delegate list", restart)
	}
	c := releaseCases(d)[0]
	d.mu.Lock()
	d.supRunning = map[string]bool{c.ID: true}
	rc := d.train.release[c.ID]
	d.mu.Unlock()
	return d, g, c, rc
}

// TestLinkFixDelegatedApplies is quickstart §4, the US2 #1 acceptance
// scenario whole, at the values the spec names: a shared_failure case in
// acme/app whose linked fix is #42, the owner delegating link_fix, and a
// council that agrees for that choice. Propose mode is the point — no owner
// input exists anywhere in the run, so the delegation is the only authority
// that could have applied the link — and the apply's observables are exact:
// both failing PRs wait on fix in #42, the decision links the case to #42,
// and the 258 decision log carries the settlement as the council's applied.
// Delete the shouldDelegate leg of the gate and the proposal waits; delete
// the settlement capture and the apply leaves no record.
func TestLinkFixDelegatedApplies(t *testing.T) {
	// The reviewer answers agree with each other, so which parallel run
	// pops which queued answer cannot change the outcome.
	f := &fakeSupervisor{answers: [][]byte{
		answer(map[string]any{"case": appCase, "kind": "link_fix", "fix_pr": 42, "summary": "#42 bumps the dependency; its OSV run passes"}),
		answer(map[string]any{"choice": "link_fix", "reason": "the linked fix passes the check", "evidence": []string{"pr:42"}}),
		answer(map[string]any{"choice": "link_fix", "reason": "no declarative source, no in-flight work", "evidence": []string{"issue:1"}}),
	}}
	d := councilRunSetup(t, "propose", f.run)
	delegate(t, d, string(DecideLinkFix))
	a, b, items := specLinkFixItems()
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)
	if p.Status != ProposalApplied {
		t.Fatalf("proposal = %+v, want applied: the delegated link_fix settles on the council's agreement (US2 #1)", p)
	}
	if p.CouncilVerdict == nil || p.CouncilVerdict.Kind != councilVerdictAgreed || p.CouncilVerdict.Choice != "link_fix" {
		t.Fatalf("council verdict = %+v, want agreed on link_fix", p.CouncilVerdict)
	}
	// The exact decision: the link to #42 on the acme/app case.
	if p.Decision.Case != appCase || p.Decision.Kind != DecideLinkFix || p.Decision.FixPR != 42 {
		t.Fatalf("decision = %+v, want link_fix to #42 on %s", p.Decision, appCase)
	}
	// US2 #1's observable, on every PR the case holds: fix in #42.
	for _, it := range []model.Item{a, b} {
		if st := d.Stage(it, nil); st.Kind != StageWait || st.Reason != "fix in #42" {
			t.Errorf("stage of %s = %+v, want the fix in front of the failing PR", it.Ref(), st)
		}
	}
	// The settlement says who settled it (258 FR-004): the council, on
	// this exact case, as an applied.
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the council's settlement: %+v", len(entries), entries)
	}
	if got := entries[0]; got.CaseID != appCase || got.SettledBy != SettledByCouncil || got.Settlement != SettlementApplied {
		t.Errorf("entry = %+v, want %s settled by %s as applied", got, appCase, SettledByCouncil)
	}
}

// TestLinkFixDelegatedRefusalSurfacesOnTheProposal pins the refusal's
// own surface (259-US4): a delegated apply the ApplyGuard refuses —
// here the repo's day already spent, the cap leg — fails closed. The
// agreement spends nothing: the ledger holds what the restart loaded,
// the PR waits for the owner with the exact fix ref in front of them,
// and the proposal itself carries the refusal as its own status and
// note. The guard's legs have their own battery
// (TestApplyDelegated_RefusesInEvaluationOrder); this test is the one
// that runs the refusal through runCase's settlement, so deleting the
// mapping fails it (constitution VI).
func TestLinkFixDelegatedRefusalSurfacesOnTheProposal(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{
		answer(map[string]any{"case": appCase, "kind": "link_fix", "fix_pr": 42, "summary": "#42 bumps the dependency; its OSV run passes"}),
		answer(map[string]any{"choice": "link_fix", "reason": "the linked fix passes the check", "evidence": []string{"pr:42"}}),
		answer(map[string]any{"choice": "link_fix", "reason": "no declarative source, no in-flight work", "evidence": []string{"issue:1"}}),
	}}
	d := councilRunSetup(t, "propose", f.run)
	delegate(t, d, string(DecideLinkFix))
	// The repo's day is spent the way a restart would have loaded it —
	// five already applied, under the clock and zone the cap reads
	// (never the machine's, constitution VI).
	tz, zone := delegationTestZone()
	noon := time.Date(2026, 6, 15, 12, 0, 0, 0, zone)
	d.mu.Lock()
	d.delegation.tz = tz
	d.delegation.clock = fixedClock{now: noon}
	d.delegation.daily = map[string]DailyCounter{"acme/app": {Day: delegationDayKey(noon, zone), Count: delegationDailyCap}}
	d.mu.Unlock()
	a, _, items := specLinkFixItems()
	d.AutoMerge(context.Background(), items)
	p := settled(t, d)
	if p.Status != ProposalRefused {
		t.Fatalf("proposal = %+v, want refused: the spent day stops the delegated apply (US4 #1)", p)
	}
	if p.Note != dailyCapReason {
		t.Errorf("note = %q, want the cap's own reason %q", p.Note, dailyCapReason)
	}
	if p.CouncilVerdict == nil || p.CouncilVerdict.Kind != councilVerdictAgreed || p.CouncilVerdict.Choice != "link_fix" {
		t.Fatalf("council verdict = %+v, want agreed on link_fix: the refusal is the guard's, not the council's", p.CouncilVerdict)
	}
	// The agreement spent nothing: the files a restart would load stay
	// absent — the seeded spend lives in memory alone, and a refused
	// apply never writes its own.
	assertNoDelegationLedgers(t, d.opts.StateDir)
	// The PR waits for the owner on the shared failure itself, the
	// stage it held before the run: a refused apply links no fix, so
	// the "fix in #42" wait never lands (the applied twin's state).
	if st := d.Stage(a, nil); st.Kind != StageNeedsYou || st.Task != TaskCI || st.Reason != "shared: OSV (main too)" {
		t.Errorf("stage = %+v, want the shared OSV wait", st)
	}
	// Nothing settled: a refusal writes no record (FR-007).
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Fatalf("entries = %+v, want none: a refused apply settles nothing", entries)
	}
}

// TestWrapUpDelegatedApplies is US2 #2's acceptance scenario whole, at the
// values the spec names: a release_due case in acme/app whose wrap_up names
// PRs [10, 11] toward the v0.9.0 the conventional commits call for, wrap_up
// delegated, and a council that agrees for that choice. The agreement opens
// the wrap-up epic through the owner's own path — the piece and the two
// issues enrolled, leading to that exact tag — and the 258 decision log
// carries the settlement as the council's applied. The bound's other half,
// quickstart §5's 0-or-6 refusal, is TestWrapUpBound_* beside Validate.
// Delete the convene, the shouldDelegate gate, the WrapUpRelease hand-off
// or the settlement capture and a check fails.
func TestWrapUpDelegatedApplies(t *testing.T) {
	f := &fakeSupervisor{answers: [][]byte{
		answer(map[string]any{"kind": "wrap_up", "issues": []int{10, 11}, "summary": "they finish what v0.9.0 needs"}),
		answer(map[string]any{"choice": "wrap_up", "reason": "the issues finish what the release needs", "evidence": []string{"issue:10"}}),
		answer(map[string]any{"choice": "wrap_up", "reason": "nothing else is in flight", "evidence": []string{"issue:11"}}),
	}}
	d, g, c, rc := specReleaseSetup(t, f.run)
	d.runReleaseCase(c, rc)

	d.mu.Lock()
	ps := append([]Proposal(nil), d.proposals...)
	notes := append([]string(nil), d.supNotes...)
	d.mu.Unlock()
	if len(ps) != 1 {
		t.Fatalf("proposals = %+v, want the one wrap-up proposal", ps)
	}
	p := ps[0]
	if p.Status != ProposalApplied || p.CouncilVerdict == nil ||
		p.CouncilVerdict.Kind != councilVerdictAgreed || p.CouncilVerdict.Choice != string(CaseActionWrapUp) {
		t.Fatalf("proposal = %+v, want applied carrying the council's agreement on wrap_up", p)
	}
	// The exact refs the scenario names: wrap up #10 and #11 first, then
	// cut v0.9.0.
	if p.Decision.Case != c.ID || len(p.Decision.Actions) != 2 {
		t.Fatalf("decision = %+v, want the wrap-up and release actions on %s", p.Decision, c.ID)
	}
	if wrap := p.Decision.Actions[0]; wrap.Kind != CaseActionWrapUp || wrap.Label != "Wrap Up First…" ||
		wrap.Repo != "acme/app" || !slices.Equal(wrap.PRNumbers, []int64{10, 11}) || wrap.Tag != "v0.9.0" {
		t.Errorf("wrap-up action = %+v, want #10 and #11 wrapped up first toward v0.9.0", wrap)
	}
	if cut := p.Decision.Actions[1]; cut.Kind != CaseActionRelease || cut.Tag != "v0.9.0" || cut.Repo != "acme/app" {
		t.Errorf("release action = %+v, want the v0.9.0 cut the wrap-up leads to", cut)
	}
	// The epic: opened through the owner's own path, leading to that tag.
	e := d.Epics()
	if len(e) != 1 || e[0].Ref != "acme/app#202" || e[0].Release == nil ||
		*e[0].Release != (epic.Release{Repo: "acme/app", Tag: "v0.9.0", Piece: "acme/app#201"}) {
		t.Fatalf("epics = %+v, want the wrap-up epic leading to v0.9.0", e)
	}
	if len(g.posts) != 2 ||
		!strings.Contains(g.posts[0], `"title":"Cut release v0.9.0 of acme/app"`) ||
		!strings.Contains(g.posts[1], `"title":"Release acme/app v0.9.0"`) {
		t.Errorf("posts = %q, want the release piece and the epic", g.posts)
	}
	// The settlement says who settled it (258 FR-004): the council, on
	// this exact case, as an applied.
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the council's settlement: %+v", len(entries), entries)
	}
	if got := entries[0]; got.CaseID != c.ID || got.SettledBy != SettledByCouncil || got.Settlement != SettlementApplied {
		t.Errorf("entry = %+v, want %s settled by %s as applied", got, c.ID, SettledByCouncil)
	}
	// The notes say what happened, in order: the filing, then the open.
	if len(notes) != 2 ||
		notes[0] != "release due for acme/app: Wrap up #10, #11 first, then release: they finish what v0.9.0 needs" ||
		notes[1] != "release due for acme/app: the council's wrap-up opened acme/app#202" {
		t.Errorf("notes = %q, want the filing then the opened epic", notes)
	}
}

// TestDelegatedEscalateStaysWithOwner is quickstart §6, US2 #4's acceptance
// scenario over both delegated kinds at the values the spec names: the
// strongest grants the owner can give — link_fix on the acme/app#42 case,
// wrap_up on the acme/app release — and a council that splits either way.
// Neither split is authority: the link_fix case waits for the owner with
// the exact fix ref in front of them, the wrap-up epic never opens and Wrap
// Up First… stays the owner's to tap, and the 258 decision log carries
// nothing in either run — no apply happened, so nothing settled.
func TestDelegatedEscalateStaysWithOwner(t *testing.T) {
	t.Run("a split link_fix council leaves acme/app#42 with the owner", func(t *testing.T) {
		// The seated fake keeps the dissenter's lens deterministic
		// against the parallel fan-out.
		f := &councilSeatedFake{by: map[string][]byte{
			"anthropic/claude-sonnet-4": answer(map[string]any{"case": appCase, "kind": "link_fix", "fix_pr": 42, "summary": "#42 bumps the dependency; its OSV run passes"}),
			"openai/gpt-4o":             answer(map[string]any{"choice": "link_fix", "reason": "the linked fix passes the check", "evidence": []string{"pr:42"}}),
			"deepseek/deepseek-chat":    answer(map[string]any{"choice": "escalate", "reason": "a declarative source owns this", "evidence": []string{"issue:1"}}),
		}}
		d := councilRunSetup(t, "propose", f.run)
		delegate(t, d, string(DecideLinkFix))
		a, _, items := specLinkFixItems()
		d.AutoMerge(context.Background(), items)
		p := settled(t, d)
		if p.Status != ProposalPending {
			t.Fatalf("proposal = %+v, want pending: an escalate over a delegated kind never applies (US2 #4)", p)
		}
		if p.CouncilVerdict == nil || p.CouncilVerdict.Kind != councilVerdictEscalate ||
			p.CouncilVerdict.Summary != "process: chose escalate (a declarative source owns this)" {
			t.Fatalf("council verdict = %+v, want the process dissent with its one-line summary", p.CouncilVerdict)
		}
		if st := d.Stage(a, nil); st.Kind != StageNeedsYou || st.Reason != "approve: fix in #42?" {
			t.Errorf("stage = %+v, want the owner asked", st)
		}
		if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
			t.Fatalf("entries = %+v, want none: a held proposal settles nothing", entries)
		}
	})
	t.Run("a split wrap_up council leaves the epic unopened", func(t *testing.T) {
		f := &councilSeatedFake{by: map[string][]byte{
			"anthropic/claude-sonnet-4": answer(map[string]any{"kind": "wrap_up", "issues": []int{10, 11}, "summary": "they finish what v0.9.0 needs"}),
			"openai/gpt-4o":             answer(map[string]any{"choice": "wrap_up", "reason": "the issues finish what the release needs", "evidence": []string{"issue:10"}}),
			"deepseek/deepseek-chat":    answer(map[string]any{"choice": "release", "reason": "the feature is already complete", "evidence": []string{"compare:v0.8.0...main"}}),
		}}
		d, g, c, rc := specReleaseSetup(t, f.run)
		d.runReleaseCase(c, rc)
		d.mu.Lock()
		ps := append([]Proposal(nil), d.proposals...)
		d.mu.Unlock()
		if len(ps) != 1 || ps[0].Status != ProposalApplied {
			t.Fatalf("proposals = %+v, want the one wrap-up proposal filed as release proposals always are", ps)
		}
		p := ps[0]
		if p.CouncilVerdict == nil || p.CouncilVerdict.Kind != councilVerdictEscalate ||
			p.CouncilVerdict.Summary != "process: chose release (the feature is already complete)" {
			t.Fatalf("council verdict = %+v, want the process dissent with its one-line summary", p.CouncilVerdict)
		}
		// Nothing applied: no epic, no posts, nothing settled, and the
		// wrap-up action still stands for the owner to tap.
		if e := d.Epics(); len(e) != 0 {
			t.Errorf("epics = %+v, want none: the held wrap-up opened nothing", e)
		}
		if len(g.posts) != 0 {
			t.Errorf("posts = %q, want none: the held wrap-up posted nothing", g.posts)
		}
		if len(p.Decision.Actions) != 2 {
			t.Fatalf("decision = %+v, want the wrap-up and release actions still standing", p.Decision)
		}
		if act := p.Decision.Actions[0]; act.Kind != CaseActionWrapUp ||
			!slices.Equal(act.PRNumbers, []int64{10, 11}) || act.Tag != "v0.9.0" {
			t.Errorf("wrap-up action = %+v, want Wrap Up First… still the owner's to tap", act)
		}
		if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
			t.Fatalf("entries = %+v, want none: a held proposal settles nothing", entries)
		}
	})
}

// TestPauseStopsAll is quickstart §10, US5 #4's acceptance scenario over
// both delegated kinds at the values the spec names, with the brake
// pulled through the production path (PauseDelegation) before the run
// and the council unanimous for the proposal's own choice — the
// strongest grant the owner can give, held by the brake. While it
// holds, the gate answers false, so every delegated kind behaves as
// non-delegated (FR-019): the link_fix case waits for the owner with
// the exact fix ref in front of them — pending, the agreement recorded,
// nothing settled, nothing spent — and the wrap-up epic never opens
// while Wrap Up First… stays the owner's to tap, the filing note alone
// in the feed. An agreement is not authority while paused: the verdict
// rides the proposal and causes no apply (FR-020's first half). Delete
// the gate's brake leg and both arms flip: the link_fix proposal comes
// back refused carrying the pause reason, and the wrap-up feed grows
// the didn't-open note.
func TestPauseStopsAll(t *testing.T) {
	t.Run("a paused unanimous link_fix council leaves acme/app#42 with the owner", func(t *testing.T) {
		// The reviewer answers agree with each other, so which parallel
		// run pops which queued answer cannot change the outcome.
		f := &fakeSupervisor{answers: [][]byte{
			answer(map[string]any{"case": appCase, "kind": "link_fix", "fix_pr": 42, "summary": "#42 bumps the dependency; its OSV run passes"}),
			answer(map[string]any{"choice": "link_fix", "reason": "the linked fix passes the check", "evidence": []string{"pr:42"}}),
			answer(map[string]any{"choice": "link_fix", "reason": "no declarative source, no in-flight work", "evidence": []string{"issue:1"}}),
		}}
		d := councilRunSetup(t, "propose", f.run)
		delegate(t, d, string(DecideLinkFix))
		if err := d.PauseDelegation(); err != nil {
			t.Fatalf("pause: %v", err)
		}
		a, _, items := specLinkFixItems()
		d.AutoMerge(context.Background(), items)
		p := settled(t, d)
		if p.Status != ProposalPending {
			t.Fatalf("proposal = %+v, want pending: an agreement the brake holds behaves as a non-delegated kind and never applies (US5 #1, #4)", p)
		}
		if p.CouncilVerdict == nil || p.CouncilVerdict.Kind != councilVerdictAgreed || p.CouncilVerdict.Choice != "link_fix" {
			t.Fatalf("council verdict = %+v, want the agreement recorded on the proposal", p.CouncilVerdict)
		}
		if st := d.Stage(a, nil); st.Kind != StageNeedsYou || st.Reason != "approve: fix in #42?" {
			t.Errorf("stage = %+v, want the owner asked", st)
		}
		if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
			t.Fatalf("entries = %+v, want none: a held proposal settles nothing", entries)
		}
		assertNoDelegationLedgers(t, d.opts.StateDir)
	})
	t.Run("a paused unanimous wrap_up council leaves the epic unopened", func(t *testing.T) {
		f := &fakeSupervisor{answers: [][]byte{
			answer(map[string]any{"kind": "wrap_up", "issues": []int{10, 11}, "summary": "they finish what v0.9.0 needs"}),
			answer(map[string]any{"choice": "wrap_up", "reason": "the issues finish what the release needs", "evidence": []string{"issue:10"}}),
			answer(map[string]any{"choice": "wrap_up", "reason": "nothing else is in flight", "evidence": []string{"issue:11"}}),
		}}
		d, g, c, rc := specReleaseSetup(t, f.run)
		if err := d.PauseDelegation(); err != nil {
			t.Fatalf("pause: %v", err)
		}
		d.runReleaseCase(c, rc)

		d.mu.Lock()
		ps := append([]Proposal(nil), d.proposals...)
		notes := append([]string(nil), d.supNotes...)
		d.mu.Unlock()
		if len(ps) != 1 || ps[0].Status != ProposalApplied {
			t.Fatalf("proposals = %+v, want the one wrap-up proposal filed as release proposals always are", ps)
		}
		p := ps[0]
		if p.CouncilVerdict == nil || p.CouncilVerdict.Kind != councilVerdictAgreed || p.CouncilVerdict.Choice != string(CaseActionWrapUp) {
			t.Fatalf("council verdict = %+v, want the agreement recorded on the proposal", p.CouncilVerdict)
		}
		// Nothing applied: no epic, no posts, nothing spent, nothing
		// settled, and the wrap-up action still stands for the owner
		// to tap.
		if e := d.Epics(); len(e) != 0 {
			t.Errorf("epics = %+v, want none: the held wrap-up opened nothing", e)
		}
		if len(g.posts) != 0 {
			t.Errorf("posts = %q, want none: the held wrap-up posted nothing", g.posts)
		}
		if len(p.Decision.Actions) != 2 {
			t.Fatalf("decision = %+v, want the wrap-up and release actions still standing", p.Decision)
		}
		if act := p.Decision.Actions[0]; act.Kind != CaseActionWrapUp ||
			!slices.Equal(act.PRNumbers, []int64{10, 11}) || act.Tag != "v0.9.0" {
			t.Errorf("wrap-up action = %+v, want Wrap Up First… still the owner's to tap", act)
		}
		if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
			t.Fatalf("entries = %+v, want none: a held proposal settles nothing", entries)
		}
		assertNoDelegationLedgers(t, d.opts.StateDir)
		// The feed says the filing alone: the didn't-open note a
		// refused apply appends is what the gate's brake leg prevents,
		// so one note is the brake holding at the gate.
		if len(notes) != 1 ||
			notes[0] != "release due for acme/app: Wrap up #10, #11 first, then release: they finish what v0.9.0 needs" {
			t.Errorf("notes = %q, want the filing alone: the brake held the apply at the gate", notes)
		}
	})
}

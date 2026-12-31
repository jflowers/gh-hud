package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	// The DST rows load America/New_York from the tz database Go embeds,
	// so they read the same transitions on a host with no zoneinfo of its
	// own (constitution VI) — FixedZone cannot draw a transition to pin.
	_ "time/tzdata"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/epic"
)

// TestObjectionWindowJSON_PinsTheRecordShape pins the on-disk shape of
// an objection window: delegation_windows.json holds []ObjectionWindow
// (FR-023), and a renamed tag or a dropped field would orphan every
// operator's open windows on upgrade (SC-012), so the exact keys are
// asserted — decision omitted while the window only counts — then
// round-tripped.
func TestObjectionWindowJSON_PinsTheRecordShape(t *testing.T) {
	w := ObjectionWindow{
		ID:              "epicPlan|acme/app|1a2b3c4d",
		EpicRef:         "acme/epic#7",
		Repo:            "acme/app",
		PlanHash:        "1a2b3c4d",
		OpenedAt:        time.Date(2026, 12, 29, 19, 0, 0, 0, time.UTC),
		CountedDuration: 4 * time.Hour,
		State:           WindowStateOpen,
		TZFallbackUTC:   true,
	}
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":"epicPlan|acme/app|1a2b3c4d","epic_ref":"acme/epic#7","repo":"acme/app","plan_hash":"1a2b3c4d","opened_at":"2026-12-29T19:00:00Z","counted_duration":14400000000000,"state":"open","tz_fallback_utc":true}`
	if string(raw) != want {
		t.Errorf("json = %s, want %s", raw, want)
	}
	var back ObjectionWindow
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if back != w {
		t.Errorf("round trip = %+v, want %+v", back, w)
	}
}

// TestObjectionWindowJSON_DecisionRecordsTheOwnersAct covers the other
// shape the record takes: once the owner has acted, Decision carries
// the act with actor and timestamp (FR-012, FR-013), the state names
// the outcome, and the TZ audit flag still writes as false rather than
// vanishing — the record always shows which zone counted.
func TestObjectionWindowJSON_DecisionRecordsTheOwnersAct(t *testing.T) {
	w := ObjectionWindow{
		ID:              "epicPlan|acme/app|1a2b3c4d",
		EpicRef:         "acme/epic#7",
		Repo:            "acme/app",
		PlanHash:        "1a2b3c4d",
		OpenedAt:        time.Date(2026, 12, 29, 19, 0, 0, 0, time.UTC),
		CountedDuration: 4 * time.Hour,
		State:           WindowStateObjected,
		Decision:        "object by jflowers at 2026-12-30T08:15:00Z",
	}
	raw, err := json.Marshal(w)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"id":"epicPlan|acme/app|1a2b3c4d","epic_ref":"acme/epic#7","repo":"acme/app","plan_hash":"1a2b3c4d","opened_at":"2026-12-29T19:00:00Z","counted_duration":14400000000000,"state":"objected","tz_fallback_utc":false,"decision":"object by jflowers at 2026-12-30T08:15:00Z"}`
	if string(raw) != want {
		t.Errorf("json = %s, want %s", raw, want)
	}
}

// TestObjectionWindowJSON_FreezeFieldsAppearOnlyOnceUsed pins the brake's
// half of the record's shape (FR-020, T042): the three freeze fields omit
// while they hold nothing — the open shape above marshals exactly as it
// did before the brake existed — and appear the moment the brake touched
// the window. A frozen window carries its bank and the instant it froze
// (banked_count, frozen_at; count_from still nil: it never resumed); a
// resumed one carries the bank and the instant the brake came off
// (count_from; frozen_at nil again). Both round-trip whole — the instants
// compared by moment, == being an address compare on the pointers — so a
// restart loads the freeze exactly as the tick wrote it (SC-012).
func TestObjectionWindowJSON_FreezeFieldsAppearOnlyOnceUsed(t *testing.T) {
	froze := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	lifted := time.Date(2026, 12, 31, 13, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name string
		w    ObjectionWindow
		want string
	}{
		{
			name: "frozen carries the bank and the freeze instant",
			w: ObjectionWindow{
				ID:              "epicPlan|acme/app|1a2b3c4d",
				EpicRef:         "acme/epic#7",
				Repo:            "acme/app",
				PlanHash:        "1a2b3c4d",
				OpenedAt:        time.Date(2026, 12, 30, 19, 0, 0, 0, time.UTC),
				CountedDuration: 4 * time.Hour,
				State:           WindowStateOpen,
				TZFallbackUTC:   true,
				BankedCount:     2 * time.Hour,
				FrozenAt:        &froze,
			},
			want: `{"id":"epicPlan|acme/app|1a2b3c4d","epic_ref":"acme/epic#7","repo":"acme/app","plan_hash":"1a2b3c4d","opened_at":"2026-12-30T19:00:00Z","counted_duration":14400000000000,"state":"open","tz_fallback_utc":true,"banked_count":7200000000000,"frozen_at":"2026-12-31T09:00:00Z"}`,
		},
		{
			name: "resumed carries the bank and the lift instant",
			w: ObjectionWindow{
				ID:              "epicPlan|acme/app|1a2b3c4d",
				EpicRef:         "acme/epic#7",
				Repo:            "acme/app",
				PlanHash:        "1a2b3c4d",
				OpenedAt:        time.Date(2026, 12, 30, 19, 0, 0, 0, time.UTC),
				CountedDuration: 4 * time.Hour,
				State:           WindowStateOpen,
				TZFallbackUTC:   true,
				BankedCount:     2 * time.Hour,
				CountFrom:       &lifted,
			},
			want: `{"id":"epicPlan|acme/app|1a2b3c4d","epic_ref":"acme/epic#7","repo":"acme/app","plan_hash":"1a2b3c4d","opened_at":"2026-12-30T19:00:00Z","counted_duration":14400000000000,"state":"open","tz_fallback_utc":true,"banked_count":7200000000000,"count_from":"2026-12-31T13:00:00Z"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.w)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			if string(raw) != tc.want {
				t.Errorf("json = %s, want %s", raw, tc.want)
			}
			var back ObjectionWindow
			if err := json.Unmarshal(raw, &back); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			plain, plainWant := back, tc.w
			plain.FrozenAt, plain.CountFrom = nil, nil
			plainWant.FrozenAt, plainWant.CountFrom = nil, nil
			if plain != plainWant || !sameInstant(back.FrozenAt, tc.w.FrozenAt) || !sameInstant(back.CountFrom, tc.w.CountFrom) {
				t.Errorf("round trip = %+v, want %+v", back, tc.w)
			}
		})
	}
}

// TestWindowState_PersistedWords pins the four state words the record,
// the supervisor CLI and the hub's snapshot share: open, elapsed,
// approved, objected (data-model.md ObjectionWindow.state). Renaming
// one would strand every window already on disk (SC-012).
func TestWindowState_PersistedWords(t *testing.T) {
	for _, tc := range []struct {
		state WindowState
		word  string
	}{
		{WindowStateOpen, "open"},
		{WindowStateElapsed, "elapsed"},
		{WindowStateApproved, "approved"},
		{WindowStateObjected, "objected"},
	} {
		if string(tc.state) != tc.word {
			t.Errorf("WindowState = %q, want %q", tc.state, tc.word)
		}
	}
}

// TestSystemClock_NowReadsTheWallClock pins the production Clock's
// reading: Now returns the current instant — a reading ordered between
// two successive time.Now() calls — never a fixed or zero time. The
// comparisons ride Go's monotonic clock readings, so no slow or -race
// runner can flake the sandwich, and nothing sleeps (constitution VI).
func TestSystemClock_NowReadsTheWallClock(t *testing.T) {
	before := time.Now()
	got := systemClock{}.Now()
	after := time.Now()
	if got.Before(before) || got.After(after) {
		t.Errorf("Now() = %v, want a reading between %v and %v", got, before, after)
	}
}

// TestSystemClock_InConvertsTheCurrentInstant pins the other half of
// the production Clock: In returns the current instant in the zone it
// is handed — the reading the 08:00–20:00 count takes each tick
// (research.md R-07) — not the local zone's reading and not a stale
// one. FixedZone keeps the test off the machine's tzdata.
func TestSystemClock_InConvertsTheCurrentInstant(t *testing.T) {
	zone := time.FixedZone("Test/Kappa", -7*60*60)
	before := time.Now()
	got := systemClock{}.In(zone)
	after := time.Now()
	if got.Location() != zone {
		t.Errorf("In(zone) location = %v, want %v", got.Location(), zone)
	}
	if got.Before(before) || got.After(after) {
		t.Errorf("In(zone) = %v, want a reading between %v and %v", got, before, after)
	}
}

// TestTzLoader_LoadResolvesTheZoneWithUTCFallback pins R-07's rule
// with both probes injected, so the outcome never depends on the
// machine the test runs on: a zone Go actually resolved returns as-is
// with no fallback flag, and only Go's UTC fallback with no
// /etc/localtime behind it reports the UTC fallback the window records
// in TZFallbackUTC. An OS that set UTC on purpose — the file is there —
// is a choice, not an undetermined zone, so it reports no fallback.
func TestTzLoader_LoadResolvesTheZoneWithUTCFallback(t *testing.T) {
	for _, tc := range []struct {
		name            string
		local           *time.Location
		localtimeExists bool
		wantFallbackUTC bool
	}{
		{
			name:            "zone Go loaded from /etc/localtime",
			local:           time.FixedZone("Local", -8*60*60),
			localtimeExists: true,
			wantFallbackUTC: false,
		},
		{
			name:            "zone $TZ named on a machine without /etc/localtime",
			local:           time.FixedZone("Test/Kappa", -7*60*60),
			localtimeExists: false,
			wantFallbackUTC: false,
		},
		{
			name:            "Go fell back to UTC and no /etc/localtime: undetermined",
			local:           time.UTC,
			localtimeExists: false,
			wantFallbackUTC: true,
		},
		{
			name:            "UTC with /etc/localtime present: UTC was chosen",
			local:           time.UTC,
			localtimeExists: true,
			wantFallbackUTC: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := tzLoader{
				Local:           func() *time.Location { return tc.local },
				LocaltimeExists: func() bool { return tc.localtimeExists },
			}
			got, gotFallbackUTC := l.Load()
			if gotFallbackUTC != tc.wantFallbackUTC {
				t.Errorf("Load() fallbackUTC = %v, want %v", gotFallbackUTC, tc.wantFallbackUTC)
			}
			if tc.wantFallbackUTC && got != time.UTC {
				t.Errorf("Load() loc = %v, want UTC", got)
			}
			if !tc.wantFallbackUTC && got != tc.local {
				t.Errorf("Load() loc = %v, want the resolved zone %v", got, tc.local)
			}
		})
	}
}

// TestNewSystemTzLoader_ReadsTheOSZone pins the production loader's
// wiring without consulting the machine: the Local closure hands back
// time.Local as Go resolved it — identity holds whatever the machine's
// zone is, so the test runs anywhere — both probes are set, and the
// presence probe stays on the path R-07 names. What that probe answers
// on a given machine is the machine's to say; the rule that consumes
// the answer is pinned above.
func TestNewSystemTzLoader_ReadsTheOSZone(t *testing.T) {
	l := newSystemTzLoader()
	if l.Local == nil {
		t.Fatal("newSystemTzLoader(): Local probe unset")
	}
	if l.LocaltimeExists == nil {
		t.Fatal("newSystemTzLoader(): LocaltimeExists probe unset")
	}
	if got := l.Local(); got != time.Local {
		t.Errorf("Local() = %v, want time.Local (%v)", got, time.Local)
	}
	if localtimePath != "/etc/localtime" {
		t.Errorf("localtimePath = %q, want %q (research.md R-07)", localtimePath, "/etc/localtime")
	}
}

// TestShouldOpenObjectionWindow_OnlyWhenEveryGuardHolds pins the open
// gate (FR-008, FR-009, spec US3 #5): a council verdict over an epic
// plan may open the objection window only when every leg holds — the
// owner delegated epic_plan, the plan carries no gate that still holds
// a piece, the plan's repo is in the epic_plan_repos allowlist, and
// the council agreed for the plan, which for the epic kind means the
// approve stance — the same choice match shouldDelegate runs for the
// applicable kinds. Each false row breaks exactly one leg, so deleting
// a leg from the guard fails the row that pins it (constitution: a
// test must fail when the line it covers is removed).
func TestShouldOpenObjectionWindow_OnlyWhenEveryGuardHolds(t *testing.T) {
	gateless := &epic.Plan{Nodes: []epic.Node{
		{Ref: "acme/app#1"},
		{Ref: "acme/app#2"},
	}}
	gated := &epic.Plan{Nodes: []epic.Node{
		{Ref: "acme/app#1"},
		{Ref: "acme/app#2", Gate: "the owner verifies the counts"},
	}}
	cleared := &epic.Plan{Nodes: []epic.Node{
		{Ref: "acme/app#1", Gate: "the owner verifies the counts", Cleared: true},
		{Ref: "acme/app#2"},
	}}
	approved := CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove}
	for _, tc := range []struct {
		name     string
		delegate []string
		repos    []string
		repo     string
		plan     *epic.Plan
		verdict  CouncilVerdict
		want     bool
	}{
		{
			name:     "every guard holds opens the window",
			delegate: []string{delegatedKindEpicPlan},
			repos:    []string{"acme/app"},
			repo:     "acme/app",
			plan:     gateless,
			verdict:  approved,
			want:     true,
		},
		{
			name:     "a delegate list without epic_plan opens no window",
			delegate: []string{"link_fix", "wrap_up"},
			repos:    []string{"acme/app"},
			repo:     "acme/app",
			plan:     gateless,
			verdict:  approved,
			want:     false,
		},
		{
			name:    "the default-empty delegate list opens no window",
			repos:   []string{"acme/app"},
			repo:    "acme/app",
			plan:    gateless,
			verdict: approved,
			want:    false,
		},
		{
			name:     "a plan a gate still holds opens no window",
			delegate: []string{delegatedKindEpicPlan},
			repos:    []string{"acme/app"},
			repo:     "acme/app",
			plan:     gated,
			verdict:  approved,
			want:     false,
		},
		{
			name:     "a nil plan opens no window",
			delegate: []string{delegatedKindEpicPlan},
			repos:    []string{"acme/app"},
			repo:     "acme/app",
			plan:     nil,
			verdict:  approved,
			want:     false,
		},
		{
			name:     "a plan whose only gate the owner cleared is gateless",
			delegate: []string{delegatedKindEpicPlan},
			repos:    []string{"acme/app"},
			repo:     "acme/app",
			plan:     cleared,
			verdict:  approved,
			want:     true,
		},
		{
			name:     "a repo the allowlist leaves out opens no window",
			delegate: []string{delegatedKindEpicPlan},
			repos:    []string{"acme/app"},
			repo:     "acme/other",
			plan:     gateless,
			verdict:  approved,
			want:     false,
		},
		{
			name:     "the default-empty allowlist leaves no repo eligible",
			delegate: []string{delegatedKindEpicPlan},
			repo:     "acme/app",
			plan:     gateless,
			verdict:  approved,
			want:     false,
		},
		{
			name:     "an escalate verdict opens no window",
			delegate: []string{delegatedKindEpicPlan},
			repos:    []string{"acme/app"},
			repo:     "acme/app",
			plan:     gateless,
			verdict:  CouncilVerdict{Kind: councilVerdictEscalate, Summary: "evidence: reviewer 2 chose escalate (gut)"},
			want:     false,
		},
		{
			name:     "a council unanimous about escalating agreed, but not for the plan",
			delegate: []string{delegatedKindEpicPlan},
			repos:    []string{"acme/app"},
			repo:     "acme/app",
			plan:     gateless,
			verdict:  CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceEscalate},
			want:     false,
		},
		{
			name:     "a verdict kind this build does not know opens no window",
			delegate: []string{delegatedKindEpicPlan},
			repos:    []string{"acme/app"},
			repo:     "acme/app",
			plan:     gateless,
			verdict:  CouncilVerdict{Kind: CouncilVerdictKind("deferred"), Choice: councilPlanChoiceApprove},
			want:     false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Dispatcher{opts: Options{Supervisor: config.SupervisorConfig{
				DelegationConfig: config.DelegationConfig{Delegate: tc.delegate, EpicPlanRepos: tc.repos},
			}}}
			if got := d.ShouldOpenObjectionWindow(tc.repo, tc.plan, tc.verdict); got != tc.want {
				nodes := 0
				if tc.plan != nil {
					nodes = len(tc.plan.Nodes)
				}
				t.Errorf("ShouldOpenObjectionWindow(%q, %d-node plan, %q/%q) over delegate %v and repos %v = %t, want %t",
					tc.repo, nodes, tc.verdict.Kind, tc.verdict.Choice, tc.delegate, tc.repos, got, tc.want)
			}
		})
	}
}

// TestPlanGateless_OnlyWhileNoGateHolds pins FR-008's gate scan on its
// own, apart from the guard's conjunction: "a plan with no gates" means
// no node carries a gate that still holds its piece, which is epic's
// own gated test (epic.Refresh marks a node gated on
// n.Gate != "" && !n.Cleared) — so a gate the owner cleared no longer
// holds anything, an empty gate is no gate at all, and a nil plan fails
// closed rather than passing vacuously: there is no plan to hold a
// window for.
func TestPlanGateless_OnlyWhileNoGateHolds(t *testing.T) {
	for _, tc := range []struct {
		name string
		plan *epic.Plan
		want bool
	}{
		{"a nil plan is not a gateless plan", nil, false},
		{"a plan with no steps carries no gate", &epic.Plan{}, true},
		{"steps with no gates", &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#1"}, {Ref: "acme/app#2"}}}, true},
		{"a gate that still holds its piece", &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#1"}, {Ref: "acme/app#2", Gate: "sign-off"}}}, false},
		{"a gate the owner cleared no longer holds", &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#1", Gate: "sign-off", Cleared: true}}}, true},
		{"a cleared gate beside a holding one still gates the plan", &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#1", Gate: "cleared", Cleared: true}, {Ref: "acme/app#2", Gate: "sign-off"}}}, false},
		{"an empty gate is no gate", &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#1", Gate: ""}}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := planGateless(tc.plan); got != tc.want {
				t.Errorf("planGateless(%+v) = %t, want %t", tc.plan, got, tc.want)
			}
		})
	}
}

// TestShouldOpenObjectionWindow_ReadsTheLiveOptions pins that the guard
// consults the live options, never a snapshot taken at construction: a
// config reload (#35) empties epic_plan_repos or drops epic_plan from
// delegate, and the very next convene must see the new list — the same
// live read IsDelegable and shouldDelegate do through o().
func TestShouldOpenObjectionWindow_ReadsTheLiveOptions(t *testing.T) {
	d := &Dispatcher{opts: Options{Supervisor: config.SupervisorConfig{
		DelegationConfig: config.DelegationConfig{
			Delegate:      []string{delegatedKindEpicPlan},
			EpicPlanRepos: []string{"acme/app"},
		},
	}}}
	gateless := &epic.Plan{Nodes: []epic.Node{{Ref: "acme/app#1"}}}
	approved := CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove}
	if !d.ShouldOpenObjectionWindow("acme/app", gateless, approved) {
		t.Fatal(`ShouldOpenObjectionWindow("acme/app", gateless, approved) = false, want true`)
	}
	d.optsMu.Lock()
	d.opts.Supervisor.EpicPlanRepos = nil
	d.optsMu.Unlock()
	if d.ShouldOpenObjectionWindow("acme/app", gateless, approved) {
		t.Error("ShouldOpenObjectionWindow after a reload emptied epic_plan_repos = true, want false")
	}
	d.optsMu.Lock()
	d.opts.Supervisor.EpicPlanRepos = []string{"acme/app"}
	d.opts.Supervisor.Delegate = nil
	d.optsMu.Unlock()
	if d.ShouldOpenObjectionWindow("acme/app", gateless, approved) {
		t.Error("ShouldOpenObjectionWindow after a reload dropped epic_plan from delegate = true, want false")
	}
}

// fixedClock is the Clock a test pins an instant with: Now and In read
// the one time it holds, so the moment a window opens at is the moment
// the test chose — never the machine's — and moving the clock is an
// assignment, not a sleep (constitution VI).
type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time                  { return c.now }
func (c fixedClock) In(loc *time.Location) time.Time { return c.now.In(loc) }

var _ Clock = fixedClock{}

// TestObjectionWindowID_TheShapeTheCLIHandles pins the window ID
// data-model.md fixes — epicPlan|<repo>|<planHash> — as the durable
// contract it is: the record, the CLI's approve and object, and the
// window list all read the one shape, and a renamed prefix or
// separator would strand every operator's open windows on upgrade
// (SC-012).
func TestObjectionWindowID_TheShapeTheCLIHandles(t *testing.T) {
	if got := objectionWindowID("acme/app", "1a2b3c4d"); got != "epicPlan|acme/app|1a2b3c4d" {
		t.Errorf("objectionWindowID(%q, %q) = %q, want %q",
			"acme/app", "1a2b3c4d", got, "epicPlan|acme/app|1a2b3c4d")
	}
	if objectionWindowIDPrefix != "epicPlan" {
		t.Errorf("objectionWindowIDPrefix = %q, want %q (data-model.md ObjectionWindow.id)",
			objectionWindowIDPrefix, "epicPlan")
	}
}

// TestNewObjectionWindow_BuildsTheOpenRecord pins the record creation
// builds, field for field (FR-010, data-model.md ObjectionWindow): the
// ID is the shape the CLI takes, the repo is read off the epic ref, the
// plan hash is the plan's own ID, the open instant is the injected
// Clock's — never the wall's, carried exactly as the clock read it in a
// zone of the test's choosing — and the duration is the config's
// objection_window. The whole-struct compare leaves no field unpinned:
// TZFallbackUTC and Decision are the zero values a counting window
// carries, and any field creation stopped setting fails this test.
func TestNewObjectionWindow_BuildsTheOpenRecord(t *testing.T) {
	opened := time.Date(2026, 12, 30, 19, 0, 0, 0, time.FixedZone("window-test", -5*3600))
	d := &Dispatcher{
		opts: Options{Supervisor: config.SupervisorConfig{
			DelegationConfig: config.DelegationConfig{
				Delegate:        []string{delegatedKindEpicPlan},
				EpicPlanRepos:   []string{"acme/app"},
				ObjectionWindow: 2*time.Hour + 30*time.Minute,
			},
		}},
		delegation: delegation{clock: fixedClock{now: opened}},
	}
	w, ok := d.newObjectionWindow("acme/app#7", &epic.Plan{ID: "1a2b3c4d"})
	if !ok {
		t.Fatal(`newObjectionWindow("acme/app#7", plan) = _, false, want the record`)
	}
	want := ObjectionWindow{
		ID:              "epicPlan|acme/app|1a2b3c4d",
		EpicRef:         "acme/app#7",
		Repo:            "acme/app",
		PlanHash:        "1a2b3c4d",
		OpenedAt:        opened,
		CountedDuration: 2*time.Hour + 30*time.Minute,
		State:           WindowStateOpen,
	}
	if w != want {
		t.Errorf("newObjectionWindow = %+v, want %+v", w, want)
	}
}

// TestNewObjectionWindow_CountsTheConfiguredWindow pins where
// CountedDuration comes from: the objection_window the options carry,
// and the config package's 4h default when they carry none — a
// dispatcher built by hand, since Load always sets one — never a zero
// or negative duration a window would elapse on the spot (FR-010).
func TestNewObjectionWindow_CountsTheConfiguredWindow(t *testing.T) {
	for _, tc := range []struct {
		name   string
		window time.Duration
		want   time.Duration
	}{
		{"the configured objection_window", 90 * time.Minute, 90 * time.Minute},
		{"options that carry none default to 4h", 0, config.DefaultObjectionWindow},
		{"a negative one nothing can produce also defaults", -time.Hour, config.DefaultObjectionWindow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Dispatcher{
				opts: Options{Supervisor: config.SupervisorConfig{
					DelegationConfig: config.DelegationConfig{ObjectionWindow: tc.window},
				}},
				delegation: delegation{clock: fixedClock{now: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}},
			}
			w, ok := d.newObjectionWindow("acme/app#7", &epic.Plan{ID: "1a2b3c4d"})
			if !ok {
				t.Fatal("newObjectionWindow = _, false, want the record")
			}
			if w.CountedDuration != tc.want {
				t.Errorf("CountedDuration = %s, want %s", w.CountedDuration, tc.want)
			}
		})
	}
}

// TestNewObjectionWindow_ReadsTheLiveOptions pins that creation
// consults the live options, never a snapshot taken at construction: a
// config reload that shortens objection_window is what the next window
// counts — the same live read IsDelegable and the open guard do
// through o().
func TestNewObjectionWindow_ReadsTheLiveOptions(t *testing.T) {
	d := &Dispatcher{
		opts: Options{Supervisor: config.SupervisorConfig{
			DelegationConfig: config.DelegationConfig{ObjectionWindow: 4 * time.Hour},
		}},
		delegation: delegation{clock: fixedClock{now: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}},
	}
	w, ok := d.newObjectionWindow("acme/app#7", &epic.Plan{ID: "1a2b3c4d"})
	if !ok || w.CountedDuration != 4*time.Hour {
		t.Fatalf("newObjectionWindow before the reload = %+v, %t; want a 4h window", w, ok)
	}
	d.optsMu.Lock()
	d.opts.Supervisor.ObjectionWindow = 90 * time.Minute
	d.optsMu.Unlock()
	w, ok = d.newObjectionWindow("acme/app#7", &epic.Plan{ID: "1a2b3c4d"})
	if !ok || w.CountedDuration != 90*time.Minute {
		t.Errorf("newObjectionWindow after the reload shortened objection_window = %+v, %t; want a 90m window", w, ok)
	}
}

// TestNewObjectionWindow_FailsClosedWithoutAPlanToHold pins the
// creation legs that open no window: an epic ref that doesn't parse —
// so no repo to key the ID with — a nil plan, and a plan with no ID,
// which has no content hash to hold and no handle ApproveEpic could
// compare. Each row breaks exactly one leg, so deleting a leg from the
// guard fails the row that pins it, and every refusal returns the zero
// record beside its false (FR-010's fail-closed half).
func TestNewObjectionWindow_FailsClosedWithoutAPlanToHold(t *testing.T) {
	named := &epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}}
	for _, tc := range []struct {
		name    string
		epicRef string
		plan    *epic.Plan
	}{
		{"an epic ref that doesn't parse", "not-a-ref", named},
		{"a repo with no issue number", "acme/app", named},
		{"a zero issue number", "acme/app#0", named},
		{"a nil plan", "acme/app#7", nil},
		{"a plan with no ID", "acme/app#7", &epic.Plan{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &Dispatcher{
				opts: Options{Supervisor: config.SupervisorConfig{
					DelegationConfig: config.DelegationConfig{ObjectionWindow: 4 * time.Hour},
				}},
				delegation: delegation{clock: fixedClock{now: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}},
			}
			w, ok := d.newObjectionWindow(tc.epicRef, tc.plan)
			if ok {
				t.Errorf("newObjectionWindow(%q, …) = %+v, want no window", tc.epicRef, w)
			}
			if w != (ObjectionWindow{}) {
				t.Errorf("newObjectionWindow(%q, …) = %+v over false, want the zero record", tc.epicRef, w)
			}
		})
	}
}

// TestWindowClock_TheSystemClockStandsInForADispatcherBuiltWithoutOne
// pins the nil-Clock guard: a hand-built dispatcher — the shape every
// unit test in this file builds — reads the wall clock through the
// stand-in rather than panicking, while a dispatcher with a Clock set
// reads that Clock's instant and no other. The stand-in's reading is
// ordered between two successive time.Now() calls, so a slow or -race
// runner cannot flake the sandwich and nothing sleeps (constitution
// VI); the set clock's reading is the fixed instant, which is the whole
// point of the seam.
func TestWindowClock_TheSystemClockStandsInForADispatcherBuiltWithoutOne(t *testing.T) {
	var d Dispatcher
	c := d.windowClock()
	before := time.Now()
	got := c.Now()
	after := time.Now()
	if got.Before(before) || got.After(after) {
		t.Errorf("windowClock().Now() = %v, want a reading between %v and %v", got, before, after)
	}
	pinned := time.Date(2026, 12, 30, 19, 0, 0, 0, time.UTC)
	d.delegation.clock = fixedClock{now: pinned}
	if got := d.windowClock().Now(); got != pinned {
		t.Errorf("windowClock().Now() after the clock was set = %v, want %v", got, pinned)
	}
}

// TestWindowCountedHours_OffHoursDoNotAdvance pins FR-010's counting rule
// on the pure measure (spec US3 #2): only local hours 08:00–20:00 count —
// the span opens at 08:00 inclusive and closes at 20:00 exclusive — the
// night never advances a window, and a window opened at 19:00 reaches its
// 4 hours only across the next morning, spanning the off-hours between
// (SC-006). The far-zone rows prove the count follows the zone handed in,
// never UTC: an 08:00 that is 23:00 UTC still counts, and a 20:00 that is
// 08:00 UTC still does not. Delete any leg of the span logic and the row
// that pins it fails.
func TestWindowCountedHours_OffHoursDoNotAdvance(t *testing.T) {
	east := time.FixedZone("window-east", -5*3600)
	for _, tc := range []struct {
		name  string
		zone  *time.Location
		start time.Time
		end   time.Time
		want  time.Duration
	}{
		{
			name:  "a window opened at 08:00 counts from the hour it opens in",
			zone:  east,
			start: time.Date(2026, 12, 28, 8, 0, 0, 0, east),
			end:   time.Date(2026, 12, 28, 12, 0, 0, 0, east),
			want:  4 * time.Hour,
		},
		{
			name:  "the 20:00 hour does not count",
			zone:  east,
			start: time.Date(2026, 12, 28, 19, 0, 0, 0, east),
			end:   time.Date(2026, 12, 28, 21, 0, 0, 0, east),
			want:  1 * time.Hour,
		},
		{
			name:  "the night counts nothing",
			zone:  east,
			start: time.Date(2026, 12, 28, 20, 0, 0, 0, east),
			end:   time.Date(2026, 12, 29, 8, 0, 0, 0, east),
			want:  0,
		},
		{
			name:  "the small hours count nothing",
			zone:  east,
			start: time.Date(2026, 12, 28, 5, 0, 0, 0, east),
			end:   time.Date(2026, 12, 28, 9, 0, 0, 0, east),
			want:  1 * time.Hour,
		},
		{
			name:  "an evening window reaches 4h only across the next morning",
			zone:  east,
			start: time.Date(2026, 12, 28, 19, 0, 0, 0, east),
			end:   time.Date(2026, 12, 29, 11, 0, 0, 0, east),
			want:  4 * time.Hour,
		},
		{
			name:  "the same window at 10:00 the next morning is an hour short",
			zone:  east,
			start: time.Date(2026, 12, 28, 19, 0, 0, 0, east),
			end:   time.Date(2026, 12, 29, 10, 0, 0, 0, east),
			want:  3 * time.Hour,
		},
		{
			name:  "a window held over three nights counts each day's span",
			zone:  east,
			start: time.Date(2026, 12, 28, 19, 0, 0, 0, east),
			end:   time.Date(2026, 12, 31, 11, 0, 0, 0, east),
			want:  28 * time.Hour,
		},
		{
			name:  "minute precision carries across the night",
			zone:  east,
			start: time.Date(2026, 12, 28, 19, 30, 0, 0, east),
			end:   time.Date(2026, 12, 29, 8, 15, 0, 0, east),
			want:  45 * time.Minute,
		},
		{
			name:  "the year boundary walks the calendar, not an absolute day count",
			zone:  east,
			start: time.Date(2026, 12, 31, 19, 0, 0, 0, east),
			end:   time.Date(2027, 1, 2, 11, 0, 0, 0, east),
			want:  16 * time.Hour,
		},
		{
			name:  "end before start counts nothing",
			zone:  east,
			start: time.Date(2026, 12, 29, 12, 0, 0, 0, east),
			end:   time.Date(2026, 12, 28, 12, 0, 0, 0, east),
			want:  0,
		},
		{
			name:  "an empty interval counts nothing",
			zone:  east,
			start: time.Date(2026, 12, 29, 12, 0, 0, 0, east),
			end:   time.Date(2026, 12, 29, 12, 0, 0, 0, east),
			want:  0,
		},
		{
			name:  "08:00 local counts where UTC would say 23:00",
			zone:  time.FixedZone("window-far-east", 9*3600),
			start: time.Date(2026, 12, 29, 8, 0, 0, 0, time.FixedZone("window-far-east", 9*3600)),
			end:   time.Date(2026, 12, 29, 10, 0, 0, 0, time.FixedZone("window-far-east", 9*3600)),
			want:  2 * time.Hour,
		},
		{
			name:  "20:00 local does not count where UTC would say 08:00",
			zone:  time.FixedZone("window-odd", 12*3600),
			start: time.Date(2026, 12, 29, 20, 0, 0, 0, time.FixedZone("window-odd", 12*3600)),
			end:   time.Date(2026, 12, 29, 21, 0, 0, 0, time.FixedZone("window-odd", 12*3600)),
			want:  0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := countedBetween(tc.start, tc.end, tc.zone); got != tc.want {
				t.Errorf("countedBetween(%v, %v, %v) = %s, want %s",
					tc.start, tc.end, tc.zone, got, tc.want)
			}
		})
	}
}

// TestWindowCountedHours_DSTKeepsTheDaysOnTheirOwnWalls pins R-07's DST
// claim with real transition days: the count rides Go's location
// arithmetic, and the walk rebuilds each day's boundaries from that day's
// own calendar — never an absolute Add(24h), which drifts an hour off
// across a transition and miscounts every day after it. The transition
// hours themselves (2 AM in America/New_York) sit outside the counted
// span, so each day still counts 08:00–20:00 whole; the weekends that
// span one prove the hop over the short and long nights lands on the
// next day's walls.
func TestWindowCountedHours_DSTKeepsTheDaysOnTheirOwnWalls(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	for _, tc := range []struct {
		name  string
		start time.Time
		end   time.Time
		want  time.Duration
	}{
		{
			// The Saturday before spring forward, EST, to the Monday
			// after, EDT: 19–20 Saturday, 08–20 Sunday, 08–11 Monday.
			name:  "the spring-forward weekend counts each day's span",
			start: time.Date(2026, 3, 7, 19, 0, 0, 0, ny),
			end:   time.Date(2026, 3, 9, 11, 0, 0, 0, ny),
			want:  16 * time.Hour,
		},
		{
			// The Saturday before fall back, EDT, to the Monday after,
			// EST — the night between is 13 absolute hours long.
			name:  "the fall-back weekend counts each day's span",
			start: time.Date(2026, 10, 31, 19, 0, 0, 0, ny),
			end:   time.Date(2026, 11, 2, 11, 0, 0, 0, ny),
			want:  16 * time.Hour,
		},
		{
			name:  "the spring-forward day itself counts 08:00–20:00 whole",
			start: time.Date(2026, 3, 8, 8, 0, 0, 0, ny),
			end:   time.Date(2026, 3, 8, 20, 0, 0, 0, ny),
			want:  12 * time.Hour,
		},
		{
			name:  "the fall-back day itself counts 08:00–20:00 whole",
			start: time.Date(2026, 11, 1, 8, 0, 0, 0, ny),
			end:   time.Date(2026, 11, 1, 20, 0, 0, 0, ny),
			want:  12 * time.Hour,
		},
		{
			name:  "the fall-back night before 08:00 counts nothing",
			start: time.Date(2026, 10, 31, 20, 0, 0, 0, ny),
			end:   time.Date(2026, 11, 1, 8, 0, 0, 0, ny),
			want:  0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := countedBetween(tc.start, tc.end, ny); got != tc.want {
				t.Errorf("countedBetween(%v, %v, %v) = %s, want %s",
					tc.start, tc.end, ny, got, tc.want)
			}
		})
	}
}

// TestWindowCountedHours_CountsInTheZoneTheLoaderResolved pins the
// dispatcher-level evaluation (FR-010, spec US3 #2, quickstart §8):
// countedElapsed resolves the owner's zone through the injected tzLoader
// and its instant from the injected Clock, so moving the clock — never
// sleeping toward it — is what advances the count (constitution VI). The
// SC-006 window runs whole: opened 19:00 local, it has counted 3h at the
// next morning's 10:00 tick and reaches its 4h duration only at 11:00.
// A tick that lands before the window opened counts nothing, and a nil
// window counts nothing without reaching for a record that isn't there.
func TestWindowCountedHours_CountsInTheZoneTheLoaderResolved(t *testing.T) {
	zone := time.FixedZone("window-test", -5*3600)
	d := &Dispatcher{
		delegation: delegation{
			tz: tzLoader{
				Local:           func() *time.Location { return zone },
				LocaltimeExists: func() bool { return true },
			},
			clock: fixedClock{now: time.Date(2026, 12, 29, 10, 0, 0, 0, zone)},
		},
	}
	w := &ObjectionWindow{
		OpenedAt:        time.Date(2026, 12, 28, 19, 0, 0, 0, zone),
		CountedDuration: 4 * time.Hour,
		State:           WindowStateOpen,
	}
	if got := d.countedElapsed(w); got != 3*time.Hour {
		t.Errorf("countedElapsed at the 10:00 tick = %s, want 3h: the evening hour plus the morning so far", got)
	}
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 29, 11, 0, 0, 0, zone)}
	if got := d.countedElapsed(w); got != 4*time.Hour {
		t.Errorf("countedElapsed at the 11:00 tick = %s, want 4h: the window reached its counted duration across the night (SC-006)", got)
	}
	if w.TZFallbackUTC {
		t.Error("TZFallbackUTC = true, want false: the zone resolved, so the count never fell back")
	}
	d.delegation.clock = fixedClock{now: w.OpenedAt.Add(-time.Hour)}
	if got := d.countedElapsed(w); got != 0 {
		t.Errorf("countedElapsed at a tick before the window opened = %s, want 0", got)
	}
	if got := d.countedElapsed(nil); got != 0 {
		t.Errorf("countedElapsed(nil) = %s, want 0: no record to measure", got)
	}
}

// TestWindowCountedHours_UndeterminedZoneCountsInUTCAndRecordsIt pins
// R-07's undetermined-zone rule at the evaluation (FR-010, data-model.md
// ObjectionWindow.tzFallbackUTC): a machine whose zone could not be
// determined does not stall the window — counting proceeds in UTC — and
// the record carries the fallback so it stays auditable. The flag is
// sticky: once a window counted under UTC it keeps saying so, and a later
// evaluation whose zone resolved counts in that zone without erasing the
// audit.
func TestWindowCountedHours_UndeterminedZoneCountsInUTCAndRecordsIt(t *testing.T) {
	d := &Dispatcher{
		delegation: delegation{
			tz: tzLoader{
				Local:           func() *time.Location { return time.UTC },
				LocaltimeExists: func() bool { return false },
			},
			clock: fixedClock{now: time.Date(2026, 12, 29, 11, 0, 0, 0, time.UTC)},
		},
	}
	w := &ObjectionWindow{OpenedAt: time.Date(2026, 12, 28, 19, 0, 0, 0, time.UTC)}
	if got := d.countedElapsed(w); got != 4*time.Hour {
		t.Errorf("countedElapsed under an undetermined zone = %s, want 4h: counting proceeds in UTC", got)
	}
	if !w.TZFallbackUTC {
		t.Error("TZFallbackUTC = false, want true: the count fell back to UTC and the record must say so")
	}
	// A later evaluation whose zone resolved counts in that zone — read
	// live each tick, like every other supervisor setting — and the flag
	// stays: the window did count hours under UTC, and the audit of that
	// is not the next evaluation's to erase.
	zone := time.FixedZone("window-test", -5*3600)
	d.delegation.tz = tzLoader{
		Local:           func() *time.Location { return zone },
		LocaltimeExists: func() bool { return true },
	}
	if got := d.countedElapsed(w); got != 6*time.Hour {
		t.Errorf("countedElapsed after the zone resolved = %s, want 6h: the same interval read in the resolved zone", got)
	}
	if !w.TZFallbackUTC {
		t.Error("TZFallbackUTC = false after the zone resolved, want true: the fallback already counted and stays recorded")
	}
}

// tickClock pins the Clock's two readings apart: what Now hands back and
// what In returns in loc. The count ends on In's — the per-tick reading
// whose Hour() names the local hour being counted (R-07) — so a count
// that reached for Now instead lands on the wrong instant and fails.
type tickClock struct {
	now time.Time
	in  time.Time
}

func (c tickClock) Now() time.Time                  { return c.now }
func (c tickClock) In(loc *time.Location) time.Time { return c.in.In(loc) }

var _ Clock = tickClock{}

// TestWindowCountedHours_ReadsTheClocksTickReading pins which Clock
// reading the count ends on: In's, never Now's — the seam T007 left for
// exactly this reading — so the two halves of the Clock contract stay
// distinct and a refactor that quietly swaps them fails here.
func TestWindowCountedHours_ReadsTheClocksTickReading(t *testing.T) {
	zone := time.FixedZone("window-test", -5*3600)
	d := &Dispatcher{
		delegation: delegation{
			tz: tzLoader{
				Local:           func() *time.Location { return zone },
				LocaltimeExists: func() bool { return true },
			},
			clock: tickClock{
				now: time.Date(2026, 12, 28, 19, 30, 0, 0, zone), // 30 minutes of evening
				in:  time.Date(2026, 12, 29, 11, 0, 0, 0, zone),  // 4 hours counted
			},
		},
	}
	w := &ObjectionWindow{OpenedAt: time.Date(2026, 12, 28, 19, 0, 0, 0, zone)}
	if got := d.countedElapsed(w); got != 4*time.Hour {
		t.Errorf("countedElapsed = %s, want 4h: the count ends on In's tick reading, not Now's 30 minutes", got)
	}
}

// TestWindowZone_TheSystemLoaderStandsInForADispatcherBuiltWithoutOne
// pins the loader's nil guard, the same stand-in windowClock gives the
// Clock: a hand-built dispatcher — the shape every window unit test
// builds — reads the OS zone through the system loader rather than
// panicking on a zero tzLoader, and a loader with either probe unset
// gets the same stand-in, the guard reading each probe. A fully-set
// loader is used as-is, zone and flag together, and the day key reads
// the zone half of the same answer.
func TestWindowZone_TheSystemLoaderStandsInForADispatcherBuiltWithoutOne(t *testing.T) {
	var d Dispatcher
	if loc, _ := d.windowZone(); loc == nil {
		t.Error("windowZone() on a hand-built dispatcher = nil zone, want the system loader's answer")
	}
	zone := time.FixedZone("window-test", -5*3600)
	d.delegation.tz = tzLoader{Local: func() *time.Location { return zone }}
	if loc, _ := d.windowZone(); loc == nil {
		t.Error("windowZone() over a half-set loader = nil, want the system stand-in, not a nil-probe panic")
	}
	d.delegation.tz = tzLoader{
		Local:           func() *time.Location { return time.UTC },
		LocaltimeExists: func() bool { return false },
	}
	loc, fallback := d.windowZone()
	if loc != time.UTC || !fallback {
		t.Errorf("windowZone() = %v, %t, want UTC, true: the undetermined zone counts in UTC (R-07)", loc, fallback)
	}
	if got := d.delegationZone(); got != time.UTC {
		t.Errorf("delegationZone() = %v, want the same zone the window counts in", got)
	}
}

// TestOpenObjectionWindow_OpensRegistersAndNotifies pins the open path
// whole (FR-008..011): every guard holding, one call opens the window,
// registers it, and hands the notification the exact record — the same
// one the registry holds and the caller gets back. Delete the
// registration and the registry assert fails; delete the notify call
// and the hook assert fails; delete any guard leg and the open never
// happens.
func TestOpenObjectionWindow_OpensRegistersAndNotifies(t *testing.T) {
	opened := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	var notified []ObjectionWindow
	d := &Dispatcher{
		opts: Options{Supervisor: config.SupervisorConfig{
			DelegationConfig: config.DelegationConfig{
				Delegate:        []string{delegatedKindEpicPlan},
				EpicPlanRepos:   []string{"acme/app"},
				ObjectionWindow: 4 * time.Hour,
			},
		}},
		delegation: delegation{
			clock: fixedClock{now: opened},
			notify: func(w ObjectionWindow) error {
				notified = append(notified, w)
				return nil
			},
		},
	}
	w, ok := d.openObjectionWindow("acme/app#7",
		&epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}},
		CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove})
	if !ok {
		t.Fatal(`openObjectionWindow("acme/app#7", gateless, agreed) = _, false, want the window opened`)
	}
	want := ObjectionWindow{
		ID:              "epicPlan|acme/app|1a2b3c4d",
		EpicRef:         "acme/app#7",
		Repo:            "acme/app",
		PlanHash:        "1a2b3c4d",
		OpenedAt:        opened,
		CountedDuration: 4 * time.Hour,
		State:           WindowStateOpen,
	}
	if w != want {
		t.Errorf("openObjectionWindow = %+v, want %+v", w, want)
	}
	if len(notified) != 1 || notified[0] != want {
		t.Errorf("the notification carried %+v, want the exact window once", notified)
	}
	if len(d.delegation.windows) != 1 || d.delegation.windows[0] != want {
		t.Errorf("the registry holds %+v, want the window registered once", d.delegation.windows)
	}
}

// TestOpenObjectionWindow_NoWindowWhenTheGuardsRefuse pins the seam's
// own guard pass-through (FR-008, FR-009, spec US3 #5): an open the
// guards refuse leaves no window, no registration and no notification —
// the plan waits for the owner exactly as it does without delegation.
// Each row removes one leg the open needs; delete the guard call and
// the first row's window opens.
func TestOpenObjectionWindow_NoWindowWhenTheGuardsRefuse(t *testing.T) {
	gateless := &epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}}
	gated := &epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1", Gate: "ci green"}}}
	approved := CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove}
	for _, tc := range []struct {
		name     string
		delegate []string
		repos    []string
		plan     *epic.Plan
		verdict  CouncilVerdict
	}{
		{"a kind the owner never delegated", nil, []string{"acme/app"}, gateless, approved},
		{"a repo the owner never listed", []string{delegatedKindEpicPlan}, nil, gateless, approved},
		{"a plan still holding a gate", []string{delegatedKindEpicPlan}, []string{"acme/app"}, gated, approved},
		{"a council that escalates", []string{delegatedKindEpicPlan}, []string{"acme/app"}, gateless,
			CouncilVerdict{Kind: councilVerdictEscalate}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var notified int
			d := &Dispatcher{
				opts: Options{Supervisor: config.SupervisorConfig{
					DelegationConfig: config.DelegationConfig{Delegate: tc.delegate, EpicPlanRepos: tc.repos},
				}},
				delegation: delegation{
					clock:  fixedClock{now: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)},
					notify: func(ObjectionWindow) error { notified++; return nil },
				},
			}
			if w, ok := d.openObjectionWindow("acme/app#7", tc.plan, tc.verdict); ok {
				t.Fatalf("openObjectionWindow = (%+v, true), want no window", w)
			}
			if notified != 0 {
				t.Errorf("the hook ran %d times, want 0: a refused open notifies nobody", notified)
			}
			if len(d.delegation.windows) != 0 {
				t.Errorf("the registry holds %+v, want nothing", d.delegation.windows)
			}
		})
	}
}

// TestOpenObjectionWindow_OneWindowPerPlan pins the dedup the ID buys
// (FR-010, data-model.md ObjectionWindow.id): a second agreement over
// the same plan meets the hold the first opened — the same record back,
// no second registration, no second notification — because the ID names
// the one hold that plan content can sit in and the state's exits are
// one-way. Delete the dedup leg and the second call registers and
// notifies again, failing both asserts.
func TestOpenObjectionWindow_OneWindowPerPlan(t *testing.T) {
	var notified []ObjectionWindow
	d := &Dispatcher{
		opts: Options{Supervisor: config.SupervisorConfig{
			DelegationConfig: config.DelegationConfig{
				Delegate:      []string{delegatedKindEpicPlan},
				EpicPlanRepos: []string{"acme/app"},
			},
		}},
		delegation: delegation{
			clock: fixedClock{now: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)},
			notify: func(w ObjectionWindow) error {
				notified = append(notified, w)
				return nil
			},
		},
	}
	plan := &epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}}
	approved := CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove}
	first, opened := d.openObjectionWindow("acme/app#7", plan, approved)
	if !opened {
		t.Fatal("the first open = _, false, want it to open")
	}
	second, reopened := d.openObjectionWindow("acme/app#7", plan, approved)
	if reopened {
		t.Error("the second open = _, true, want the hold the first opened to answer it")
	}
	if second != first {
		t.Errorf("the second open returned %+v, want the hold it met: %+v", second, first)
	}
	if len(notified) != 1 {
		t.Errorf("the hook ran %d times, want 1: the owner was told when the window opened, once (FR-011)", len(notified))
	}
	if len(d.delegation.windows) != 1 {
		t.Errorf("the registry holds %d windows, want the one", len(d.delegation.windows))
	}
}

// TestOpenObjectionWindow_NotifyFailureKeepsTheWindowCounting pins the
// spec's edge case whole: a window whose notification failed to deliver
// still opened, still registered, still counts — the warning is logged,
// and nothing else changes, because the hold is the delegation's
// promise to wait, not a courtesy the delivery could revoke. The
// morning tick after a 19:00 open reads 3h counted (SC-006's span), so
// delete the warning and the log assert fails; make the failure cancel
// the open and the state and count asserts fail.
func TestOpenObjectionWindow_NotifyFailureKeepsTheWindowCounting(t *testing.T) {
	zone := time.FixedZone("window-test", -5*3600)
	var logs []string
	d := &Dispatcher{
		opts: Options{Supervisor: config.SupervisorConfig{
			DelegationConfig: config.DelegationConfig{
				Delegate:      []string{delegatedKindEpicPlan},
				EpicPlanRepos: []string{"acme/app"},
			},
		}},
		delegation: delegation{
			tz:    tzLoader{Local: func() *time.Location { return zone }, LocaltimeExists: func() bool { return true }},
			clock: fixedClock{now: time.Date(2026, 12, 29, 19, 0, 0, 0, zone)},
			notify: func(ObjectionWindow) error {
				return errors.New("the desktop channel is down")
			},
		},
		logf: func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	}
	w, ok := d.openObjectionWindow("acme/app#7",
		&epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}},
		CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove})
	if !ok {
		t.Fatal("openObjectionWindow = _, false, want the window opened despite the failed delivery")
	}
	if w.State != WindowStateOpen || len(d.delegation.windows) != 1 {
		t.Errorf("state = %q, registry = %+v, want the window open and registered", w.State, d.delegation.windows)
	}
	want := "dispatch: telling the owner that objection window epicPlan|acme/app|1a2b3c4d opened failed: the desktop channel is down; the window stays open and counts"
	if len(logs) != 1 || logs[0] != want {
		t.Errorf("logs = %q, want the one warning:\n%s", logs, want)
	}
	// The count ran on: opened 19:00, the tick at the next morning's
	// 10:00 has counted the evening hour plus the morning's two.
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 30, 10, 0, 0, 0, zone)}
	if got := d.countedElapsed(&d.delegation.windows[0]); got != 3*time.Hour {
		t.Errorf("countedElapsed after the failed delivery = %s, want 3h: the window kept counting (spec edge case)", got)
	}
}

// TestOpenObjectionWindow_NoHookLogsTheWarning pins the other half of
// the edge case: a dispatcher nobody wired a notification path into
// still opens the window — the hold never depends on the delivery —
// and logs exactly that, so an unwired hub says so instead of staying
// quiet about FR-011 going unmet. Delete the nil leg and the call
// panics; delete the warning and the log assert fails.
func TestOpenObjectionWindow_NoHookLogsTheWarning(t *testing.T) {
	var logs []string
	d := &Dispatcher{
		opts: Options{Supervisor: config.SupervisorConfig{
			DelegationConfig: config.DelegationConfig{
				Delegate:      []string{delegatedKindEpicPlan},
				EpicPlanRepos: []string{"acme/app"},
			},
		}},
		delegation: delegation{clock: fixedClock{now: time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)}},
		logf:       func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	}
	w, ok := d.openObjectionWindow("acme/app#7",
		&epic.Plan{ID: "1a2b3c4d", Nodes: []epic.Node{{Ref: "acme/app#1"}}},
		CouncilVerdict{Kind: councilVerdictAgreed, Choice: councilPlanChoiceApprove})
	if !ok {
		t.Fatal("openObjectionWindow = _, false, want the window to open without a path too")
	}
	if w.ID != "epicPlan|acme/app|1a2b3c4d" || len(d.delegation.windows) != 1 {
		t.Errorf("window = %+v, registry = %+v, want the open registered", w, d.delegation.windows)
	}
	want := "dispatch: objection window epicPlan|acme/app|1a2b3c4d opened with no notification path wired: the owner was not told it opened"
	if len(logs) != 1 || logs[0] != want {
		t.Errorf("logs = %q, want the one warning:\n%s", logs, want)
	}
}

// The exits (FR-012): what the fixtures every exit test builds on look
// like — an enrolled epic whose plan waits for approval, a window over
// that plan in the state the test names — and the live copies the
// assertions read back. No epic is reading and no clock is moving: the
// seeds go straight in under the dispatcher's mutex, so nothing here
// waits on time.

// withWindowAndEpic seeds what the exits act on: an enrolled epic whose
// plan waits for approval (StatePlanned — nothing applied yet), and a
// window over that plan in the state the test names. The window is the
// pinned example every window test shares (epicPlan|acme/app|1a2b3c4d);
// planHash names the plan the epic actually carries, so a test that
// wants the two apart — a plan that changed underneath the window —
// passes a different hash than the window holds.
func withWindowAndEpic(d *Dispatcher, state WindowState, planHash string) ObjectionWindow {
	w := ObjectionWindow{
		ID:              objectionWindowID("acme/app", "1a2b3c4d"),
		EpicRef:         "acme/app#7",
		Repo:            "acme/app",
		PlanHash:        "1a2b3c4d",
		OpenedAt:        time.Date(2026, 12, 30, 19, 0, 0, 0, time.UTC),
		CountedDuration: 4 * time.Hour,
		State:           state,
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.epics = append(d.epics, epic.Epic{
		Ref:       w.EpicRef,
		Title:     "The epic",
		State:     epic.StatePlanned,
		CheckedAt: time.Now(),
		Plan:      &epic.Plan{ID: planHash, Nodes: []epic.Node{node(1, epic.NodeReady)}},
	})
	d.delegation.windows = append(d.delegation.windows, w)
	return w
}

// windowInStore returns the registered window's live copy.
func windowInStore(d *Dispatcher, id string) (ObjectionWindow, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, w := range d.delegation.windows {
		if w.ID == id {
			return w, true
		}
	}
	return ObjectionWindow{}, false
}

// epicInStore returns the enrolled epic's live copy, without waiting on
// a read: the window tests seed epics directly, so none are reading.
func epicInStore(d *Dispatcher, ref string) (epic.Epic, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, e := range d.epics {
		if e.Ref == ref {
			return e, true
		}
	}
	return epic.Epic{}, false
}

// TestWindowDecision_RendersTheOwnersAct pins the Decision field's
// shape (data-model.md ObjectionWindow.decision): "<verb> by <actor>
// at <RFC3339 UTC>" — the act, who did it, and when, in the one form
// every reader of the record parses. The moment is the example the JSON
// round-trip test carries, so builder and round-trip agree on the same
// string, and a zone off UTC still records the same instant in UTC.
func TestWindowDecision_RendersTheOwnersAct(t *testing.T) {
	at := time.Date(2026, 12, 30, 8, 15, 0, 0, time.UTC)
	if got := windowDecision("object", "jflowers", at); got != "object by jflowers at 2026-12-30T08:15:00Z" {
		t.Errorf("windowDecision = %q, want %q", got, "object by jflowers at 2026-12-30T08:15:00Z")
	}
	if got := windowDecision("approve", "owner", at.In(time.FixedZone("behind", -5*3600))); got != "approve by owner at 2026-12-30T08:15:00Z" {
		t.Errorf("windowDecision in a zone = %q, want the UTC rendering %q", got, "approve by owner at 2026-12-30T08:15:00Z")
	}
}

// TestApproveObjectionWindow_AppliesThePlanAtOnce holds FR-012's first
// exit whole: an open window the owner approves applies its plan
// immediately — counted hours or not — and every record the act touches
// says so, in one motion. The zone is pinned (the count reads it, and a
// test never reads the machine's), so the fixture means the same thing
// everywhere: the window opened 19:00 the evening before, and the
// approve lands at 9:15 the next morning with 2h15m counted — short of
// the 4h — pinning spec US3 #3's even-though leg before the act. An
// approve that waited for the elapse fails the count assert before it
// ever applies. The epic is the apply's target (ApproveEpic's own path:
// the plan approved, the epic set going); the window is the hold being
// lifted (state approved, the act recorded with who and when); the
// settlement is the 258 entry the apply owes — the council settled it,
// as an applied, on the case the window's plan names, with the applied
// decision carrying the delegated kind — and all three commit together.
// Delete the apply, the flip or the settlement and a check fails.
func TestApproveObjectionWindow_AppliesThePlanAtOnce(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	at := time.Date(2026, 12, 31, 9, 15, 0, 0, time.UTC) // 2h15m counted: the evening hour plus the morning so far
	d.delegation.clock = fixedClock{now: at}
	w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")

	// Spec US3 #3's even-though leg, pinned before the act: the window has
	// not yet counted its duration at this tick, and the approve applies
	// anyway — immediately, not once the count ran out.
	if got := d.countedElapsed(&w); got >= w.CountedDuration {
		t.Fatalf("countedElapsed at the approve = %s, want short of the window's %s: the plan applies before the elapse (spec US3 #3)", got, w.CountedDuration)
	}

	if err := d.ApproveObjectionWindow(w.ID, "owner"); err != nil {
		t.Fatalf("approve %s: %v", w.ID, err)
	}
	got, ok := windowInStore(d, w.ID)
	if !ok || got.State != WindowStateApproved {
		t.Fatalf("window = %+v, want approved", got)
	}
	if want := "approve by owner at " + at.Format(time.RFC3339); got.Decision != want {
		t.Errorf("Decision = %q, want %q", got.Decision, want)
	}
	e, ok := epicInStore(d, w.EpicRef)
	if !ok || e.Approved == nil || e.ApprovedPlan != w.PlanHash || e.State != epic.StateApproved {
		t.Errorf("epic = %+v, want plan %s approved", e, w.PlanHash)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the window's settlement: %+v", len(entries), entries)
	}
	e0 := entries[0]
	if want := caseID(CaseKind(delegatedKindEpicPlan), w.Repo, w.PlanHash); e0.CaseID != want || e0.Kind != CaseKind(delegatedKindEpicPlan) {
		t.Errorf("entry case = %s (%s), want %s: the window's plan under the delegated kind, not the window's own id", e0.CaseID, e0.Kind, want)
	}
	if e0.SettledBy != SettledByCouncil || e0.Settlement != SettlementApplied {
		t.Errorf("entry = settled by %s as %s, want %s as %s", e0.SettledBy, e0.Settlement, SettledByCouncil, SettlementApplied)
	}
	if e0.Proposal != nil {
		t.Errorf("entry proposal = %+v, want none: no proposal framed the window", e0.Proposal)
	}
	if e0.Applied == nil || e0.Applied.Kind != DecisionKind(delegatedKindEpicPlan) || e0.Applied.Case != e0.CaseID {
		t.Errorf("applied = %+v, want the %s decision on %s", e0.Applied, delegatedKindEpicPlan, e0.CaseID)
	}
	if e0.Applied != nil && !e0.Applied.Decided.Equal(at) {
		t.Errorf("applied decided at %s, want the clock's %s", e0.Applied.Decided, at)
	}
	// The apply spends the ledgers every delegated apply spends (FR-015,
	// FR-016, FR-026): the repo's daily counter ticks to one on the
	// clock's day, and the window's case — windowCaseID, the same
	// identity the settlement above logged — takes the facts' stamp.
	d.mu.Lock()
	daily := d.delegation.daily[w.Repo]
	stamp, stamped := d.delegation.stamps[windowCaseID(w)]
	d.mu.Unlock()
	if daily.Day != "2026-12-31" || daily.Count != 1 {
		t.Errorf("daily counter = %+v, want the repo's first spend on 2026-12-31", daily)
	}
	if !stamped || stamp != windowFacts(w).fingerprint() {
		t.Errorf("stamp = %q (found %t), want the window's facts fingerprint %q", stamp, stamped, windowFacts(w).fingerprint())
	}
}

// TestApproveObjectionWindow_FailsClosedLeavesTheWindowOpen holds the
// approve's fail-closed half: the apply runs the same ApplyGuard
// sequence every delegated apply runs, and a guard that refuses settles
// nothing — the window stays open with no decision recorded, the epic
// stays unapproved, the ledgers stay unspent and the log stays empty,
// so the owner can reread, retry or object; nothing half-applied. Two
// refusers pin the two layers the apply passes through: a plan that
// changed underneath the window, which the guard's facts re-check
// refuses (recheckWindowFacts, the leg the spec pins the vocabulary
// of), and a stale plan the re-check cannot see — the plan hash still
// matches, but the epic's read no longer vouches for it — which
// ApproveEpic's own guard refuses inside the guarded apply, the race
// catch the re-check cannot close.
func TestApproveObjectionWindow_FailsClosedLeavesTheWindowOpen(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, d *Dispatcher) ObjectionWindow
		want  string
	}{
		{
			name: "facts changed",
			setup: func(t *testing.T, d *Dispatcher) ObjectionWindow {
				return withWindowAndEpic(d, WindowStateOpen, "deadbeef") // the plan changed underneath
			},
			want: factsChangedReason,
		},
		{
			name: "stale plan",
			setup: func(t *testing.T, d *Dispatcher) ObjectionWindow {
				w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
				d.mu.Lock()
				defer d.mu.Unlock()
				if i := slices.IndexFunc(d.epics, func(e epic.Epic) bool { return e.Ref == w.EpicRef }); i >= 0 {
					d.epics[i].Plan.Stale = true
				}
				return w
			},
			want: "changed since its plan was read",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 9, 15, 0, 0, time.UTC)}
			w := tc.setup(t, d)

			err := d.ApproveObjectionWindow(w.ID, "owner")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("refused approve: %v, want the refusal naming %q", err, tc.want)
			}
			if got, _ := windowInStore(d, w.ID); got.State != WindowStateOpen || got.Decision != "" {
				t.Errorf("window = %+v, want still open with no decision", got)
			}
			if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
				t.Errorf("the refused approve applied anyway: %+v", e)
			}
			d.mu.Lock()
			daily, stamped := d.delegation.daily, d.delegation.stamps
			d.mu.Unlock()
			if len(daily) != 0 || len(stamped) != 0 {
				t.Errorf("the refused approve spent the ledgers: daily = %v, stamps = %v", daily, stamped)
			}
			if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
				t.Errorf("the refused approve settled something: %+v", entries)
			}
		})
	}
}

// TestApproveObjectionWindow_TheCapsRefuseTheApply pins FR-015 and
// FR-016 for the window's exit: a window's apply is a delegated apply
// like any other — it spends the per-repo daily counter and the
// per-case stamp — so it also refuses under the same caps. A repo
// whose day is spent refuses the window's apply with the daily-cap
// reason, and a case that already applied for exactly these facts —
// the stamp the window's facts fold to, under the window's case id —
// refuses with the case-cap reason; each refusal settles nothing: the
// window stays open, the epic stays unapproved and the ledgers the
// seeds held stand exactly as they were.
func TestApproveObjectionWindow_TheCapsRefuseTheApply(t *testing.T) {
	for _, tc := range []struct {
		name  string
		seed  func(t *testing.T, d *Dispatcher, w ObjectionWindow)
		want  string
		check func(t *testing.T, d *Dispatcher, w ObjectionWindow)
	}{
		{
			name: "daily cap",
			seed: func(t *testing.T, d *Dispatcher, w ObjectionWindow) {
				d.mu.Lock()
				defer d.mu.Unlock()
				d.delegation.daily = map[string]DailyCounter{w.Repo: {Day: "2026-12-31", Count: delegationDailyCap}}
			},
			want: dailyCapReason,
			check: func(t *testing.T, d *Dispatcher, w ObjectionWindow) {
				d.mu.Lock()
				defer d.mu.Unlock()
				if got := d.delegation.daily[w.Repo]; got.Day != "2026-12-31" || got.Count != delegationDailyCap {
					t.Errorf("daily counter = %+v, want the spent one untouched", got)
				}
				if len(d.delegation.stamps) != 0 {
					t.Errorf("the refused apply stamped the cases: %v", d.delegation.stamps)
				}
			},
		},
		{
			name: "case cap",
			seed: func(t *testing.T, d *Dispatcher, w ObjectionWindow) {
				d.mu.Lock()
				defer d.mu.Unlock()
				d.delegation.stamps = map[string]Fingerprint{windowCaseID(w): windowFacts(w).fingerprint()}
			},
			want: caseCapReason,
			check: func(t *testing.T, d *Dispatcher, w ObjectionWindow) {
				d.mu.Lock()
				defer d.mu.Unlock()
				if got, ok := d.delegation.stamps[windowCaseID(w)]; !ok || got != windowFacts(w).fingerprint() {
					t.Errorf("stamp = %q (found %t), want the seeded one untouched", got, ok)
				}
				if len(d.delegation.daily) != 0 {
					t.Errorf("the refused apply ticked the daily counters: %v", d.delegation.daily)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
			d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 9, 15, 0, 0, time.UTC)}
			w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
			tc.seed(t, d, w)

			err := d.ApproveObjectionWindow(w.ID, "owner")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("capped approve: %v, want the refusal naming %q", err, tc.want)
			}
			if got, _ := windowInStore(d, w.ID); got.State != WindowStateOpen || got.Decision != "" {
				t.Errorf("window = %+v, want still open with no decision", got)
			}
			if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
				t.Errorf("the capped approve applied anyway: %+v", e)
			}
			if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
				t.Errorf("the capped approve settled something: %+v", entries)
			}
			tc.check(t, d, w)
		})
	}
}

// TestWindowExits_GuardsRefuseClean holds the guard floor both exits
// run before anything settles: the id's bounds first — a malformed id
// never reads a record — then the window's existence, then its open
// state, each refusal with its own sentinel, and none of them touching
// the window, the epic or the log. A window past its exits answers its
// state — first act wins, the same rule a case action's claim takes.
func TestWindowExits_GuardsRefuseClean(t *testing.T) {
	for _, act := range []struct {
		name string
		run  func(d *Dispatcher, id string) error
	}{
		{"approve", func(d *Dispatcher, id string) error { return d.ApproveObjectionWindow(id, "owner") }},
		{"object", func(d *Dispatcher, id string) error { return d.ObjectObjectionWindow(id, "owner") }},
	} {
		t.Run(act.name, func(t *testing.T) {
			for _, tc := range []struct {
				name  string
				id    string
				state WindowState // the seeded window's state; "" is open
				want  error
			}{
				{"empty id", "", "", ErrBadWindowID},
				{"an epic ref, not a window id", "acme/app#7", "", ErrBadWindowID},
				{"the kind's case id, not the window id", "epic_plan|acme/app|1a2b3c4d", "", ErrBadWindowID},
				{"the prefix lower-cased", "epicplan|acme/app|1a2b3c4d", "", ErrBadWindowID},
				{"missing the plan hash", "epicPlan|acme/app|", "", ErrBadWindowID},
				{"a control character in it", "epicPlan|acme/app|1a2b\n3c4d", "", ErrBadWindowID},
				{"a window this hub never opened", "epicPlan|acme/other|ffff", "", ErrUnknownWindow},
				{"already objected", "epicPlan|acme/app|1a2b3c4d", WindowStateObjected, ErrWindowNotOpen},
				{"already approved", "epicPlan|acme/app|1a2b3c4d", WindowStateApproved, ErrWindowNotOpen},
				{"already elapsed", "epicPlan|acme/app|1a2b3c4d", WindowStateElapsed, ErrWindowNotOpen},
			} {
				t.Run(tc.name, func(t *testing.T) {
					d := newTestDispatcher(t, "refuse")
					state := tc.state
					if state == "" {
						state = WindowStateOpen
					}
					w := withWindowAndEpic(d, state, "1a2b3c4d")
					if err := act.run(d, tc.id); !errors.Is(err, tc.want) {
						t.Fatalf("%s %q: %v, want %v", act.name, tc.id, err, tc.want)
					}
					if got, ok := windowInStore(d, w.ID); !ok || got != w {
						t.Errorf("the refusal touched the window: %+v, want %+v", got, w)
					}
					if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
						t.Errorf("the refusal applied the plan anyway: %+v", e)
					}
					if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
						t.Errorf("the refusal settled something: %+v", entries)
					}
				})
			}
		})
	}
}

// TestObjectObjectionWindow_ClosesWithoutApplying holds FR-012's second
// exit whole: the owner objects, and the window closes with nothing
// applied — FR-013's promise kept on the owner's side of it. The act is
// the window's own record (who objected, when), the epic never hears
// about it (the plan still waits), and the decision log stays empty: an
// object settles nothing (T034).
func TestObjectObjectionWindow_ClosesWithoutApplying(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	at := time.Date(2026, 12, 31, 8, 15, 0, 0, time.UTC)
	d.delegation.clock = fixedClock{now: at}
	w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")

	if err := d.ObjectObjectionWindow(w.ID, "jflowers"); err != nil {
		t.Fatalf("object %s: %v", w.ID, err)
	}
	got, ok := windowInStore(d, w.ID)
	if !ok || got.State != WindowStateObjected {
		t.Fatalf("window = %+v, want objected", got)
	}
	if want := "object by jflowers at " + at.Format(time.RFC3339); got.Decision != want {
		t.Errorf("Decision = %q, want %q", got.Decision, want)
	}
	if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil || e.State == epic.StateApproved {
		t.Errorf("the object applied something: %+v", e)
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Errorf("the log holds %+v, want nothing: an object settles nothing", entries)
	}
}

// TestWindowExits_FollowerRefuses holds the ownership half of the
// exits: a gh-hud that doesn't own dispatch never settles a window,
// whatever id it's handed — the refusal names the owner, and nothing
// the follower holds moves. The windows live in the owner's process
// alone, so a follower's act can only ever be a refusal.
func TestWindowExits_FollowerRefuses(t *testing.T) {
	dir := t.TempDir()
	owner, err := New(Options{Root: t.TempDir(), StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := owner.Owner(); !ok {
		t.Fatal("the first dispatcher does not own dispatch")
	}
	follower, err := New(Options{Root: t.TempDir(), StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	w := withWindowAndEpic(follower, WindowStateOpen, "1a2b3c4d")
	for name, run := range map[string]func(string) error{
		"approve": func(id string) error { return follower.ApproveObjectionWindow(id, "owner") },
		"object":  func(id string) error { return follower.ObjectObjectionWindow(id, "owner") },
	} {
		if err := run(w.ID); !errors.Is(err, errFollower) {
			t.Errorf("follower %s: %v, want the follower refusal", name, err)
		}
	}
	if got, _ := windowInStore(follower, w.ID); got != w {
		t.Errorf("the follower's window moved: %+v, want %+v", got, w)
	}
}

// The elapse evaluation (FR-013, spec US3 #6): the tick every hub refresh
// runs over the open windows — EvaluateObjectionWindows, wired into the
// hub's fetch — is the window's third exit, the one nobody has to ask
// for. The exits' fixture seeds the window open at 19:00 UTC, so on the
// injected clock a tick at 11:00 the next morning has counted the
// evening hour plus the morning's three: 4h, the window's whole
// duration. The zone is pinned per test — the count reads it, and a
// test never reads the machine's (constitution VI) — UTC and determined,
// so no fallback flag and the arithmetic stays legible.

// TestOpenObjectionWindows_ListsTheOpenHolds pins the read the
// snapshot's windows ride (T033): only the holds still counting answer,
// oldest opened first — the list is what still waits for the owner,
// never the history the registry also keeps — and the answer is a copy,
// so what a caller does to it never reaches the registry. Two holds
// opened at the same instant order by id, so the list is deterministic
// for every registry that can exist.
func TestOpenObjectionWindows_ListsTheOpenHolds(t *testing.T) {
	older := ObjectionWindow{
		ID: "epicPlan|acme/app|1a2b3c4d", EpicRef: "acme/app#7", Repo: "acme/app", PlanHash: "1a2b3c4d",
		OpenedAt:        time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC),
		CountedDuration: 4 * time.Hour,
		State:           WindowStateOpen,
	}
	newer := older
	newer.ID, newer.EpicRef, newer.Repo, newer.PlanHash = "epicPlan|acme/lib|2b3c4d5e", "acme/lib#4", "acme/lib", "2b3c4d5e"
	newer.OpenedAt = older.OpenedAt.Add(time.Hour)
	settled := older
	settled.ID, settled.EpicRef, settled.Repo, settled.PlanHash = "epicPlan|acme/old|3d4e5f6a", "acme/old#2", "acme/old", "3d4e5f6a"
	settled.State = WindowStateApproved
	settled.Decision = "approve by jay at 2026-12-30T10:00:00Z"
	d := &Dispatcher{
		delegation: delegation{
			windows: []ObjectionWindow{newer, settled, older},
			clock:   fixedClock{now: newer.OpenedAt},
		},
	}
	got := d.OpenObjectionWindows()
	if len(got) != 2 || got[0].ID != older.ID || got[1].ID != newer.ID {
		t.Fatalf("OpenObjectionWindows = %+v, want the two open holds oldest first", got)
	}
	if got[0] != older || got[1] != newer {
		t.Errorf("the holds came back changed: %+v", got)
	}
	// The answer is a copy: closing one through it never touches the registry.
	got[0].State = WindowStateObjected
	if w, ok := windowInStore(d, older.ID); !ok || w.State != WindowStateOpen {
		t.Errorf("the registry's hold = %+v (found %v), want still open", w, ok)
	}
	// Empty answers nil, the shape every caller of an empty list reads.
	if got := (&Dispatcher{}).OpenObjectionWindows(); got != nil {
		t.Errorf("no registry = %+v, want nil", got)
	}
}

// TestEvaluateObjectionWindows_AppliesTheElapsedPlan holds FR-013 whole:
// a window whose counted time has run its duration with no objection
// applies its plan on the tick that observes it, in one motion — the
// open ──► elapsed ──► applied leg of data-model.md's state transitions.
// The epic is the apply's target (ApproveEpic's own path); the window is
// the hold expiring — state elapsed, Decision empty, the elapse not the
// owner's act and the state itself the record; the settlement is the 258
// entry every delegated apply owes — the council settled it, as an
// applied, on the case the window's plan names, with the applied
// decision carrying the delegated kind and a summary that says the
// window elapsed, not that anyone approved. The tick answers the one
// line the hub logs. Delete the compare, the apply, the flip or the
// settlement and a check fails.
func TestEvaluateObjectionWindows_AppliesTheElapsedPlan(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	at := time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC) // 4h counted: 19→20 the evening before, 08→11 the morning after
	d.delegation.clock = fixedClock{now: at}
	w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")

	msgs := d.EvaluateObjectionWindows()
	wantLine := "applied acme/app#7's plan 1a2b3c4d: objection window epicPlan|acme/app|1a2b3c4d elapsed with no objection"
	if !slices.Equal(msgs, []string{wantLine}) {
		t.Errorf("lines = %q, want the one apply", msgs)
	}
	got, ok := windowInStore(d, w.ID)
	if !ok || got.State != WindowStateElapsed {
		t.Fatalf("window = %+v, want elapsed", got)
	}
	if got.Decision != "" {
		t.Errorf("Decision = %q, want empty: the elapse is not the owner's act", got.Decision)
	}
	e, ok := epicInStore(d, w.EpicRef)
	if !ok || e.Approved == nil || e.ApprovedPlan != w.PlanHash || e.State != epic.StateApproved {
		t.Errorf("epic = %+v, want plan %s approved", e, w.PlanHash)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want the window's settlement: %+v", len(entries), entries)
	}
	e0 := entries[0]
	if want := caseID(CaseKind(delegatedKindEpicPlan), w.Repo, w.PlanHash); e0.CaseID != want || e0.Kind != CaseKind(delegatedKindEpicPlan) {
		t.Errorf("entry case = %s (%s), want %s: the window's plan under the delegated kind, not the window's own id", e0.CaseID, e0.Kind, want)
	}
	if e0.SettledBy != SettledByCouncil || e0.Settlement != SettlementApplied {
		t.Errorf("entry = settled by %s as %s, want %s as %s", e0.SettledBy, e0.Settlement, SettledByCouncil, SettlementApplied)
	}
	if e0.Proposal != nil {
		t.Errorf("entry proposal = %+v, want none: no proposal framed the window", e0.Proposal)
	}
	if e0.Applied == nil || e0.Applied.Kind != DecisionKind(delegatedKindEpicPlan) || e0.Applied.Case != e0.CaseID {
		t.Errorf("applied = %+v, want the %s decision on %s", e0.Applied, delegatedKindEpicPlan, e0.CaseID)
	}
	if want := fmt.Sprintf("applied epic %s's plan %s after its objection window elapsed (window %s)", w.EpicRef, w.PlanHash, w.ID); e0.Applied != nil && e0.Applied.Summary != want {
		t.Errorf("applied summary = %q, want %q", e0.Applied.Summary, want)
	}
	if e0.Applied != nil && !e0.Applied.Decided.Equal(at) {
		t.Errorf("applied decided at %s, want the clock's %s", e0.Applied.Decided, at)
	}
	// The elapse spends the ledgers every delegated apply spends (FR-015,
	// FR-016, FR-026): the repo's daily counter ticks to one on the
	// clock's day, and the window's case — windowCaseID, the same
	// identity the settlement above logged — takes the facts' stamp.
	d.mu.Lock()
	daily := d.delegation.daily[w.Repo]
	stamp, stamped := d.delegation.stamps[windowCaseID(w)]
	d.mu.Unlock()
	if daily.Day != "2026-12-31" || daily.Count != 1 {
		t.Errorf("daily counter = %+v, want the repo's first spend on 2026-12-31", daily)
	}
	if !stamped || stamp != windowFacts(w).fingerprint() {
		t.Errorf("stamp = %q (found %t), want the window's facts fingerprint %q", stamp, stamped, windowFacts(w).fingerprint())
	}
}

// TestEvaluateObjectionWindows_UnelapsedWindowKeepsCounting pins the
// tick's quiet half: a window still short of its duration — 3h counted
// of 4, the morning tick before the last hour — applies nothing, settles
// nothing, says nothing, and moves not a field: the hold stands exactly
// as it opened, waiting for the owner or the next hour.
func TestEvaluateObjectionWindows_UnelapsedWindowKeepsCounting(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")

	msgs := d.EvaluateObjectionWindows()
	if len(msgs) != 0 {
		t.Errorf("lines = %q, want none: 3h of 4 counted", msgs)
	}
	if got, ok := windowInStore(d, w.ID); !ok || got != w {
		t.Errorf("window = %+v, want the seeded one untouched: %+v", got, w)
	}
	if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
		t.Errorf("the tick applied the plan anyway: %+v", e)
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Errorf("the tick settled something: %+v", entries)
	}
}

// TestEvaluateObjectionWindows_SettledWindowsNeverApply holds FR-013's
// other half from the tick's side: the walk reads open windows alone, so
// a window past its exits — objected above all, the owner's answer the
// elapse must never override, but approved and elapsed too, both already
// applied — is never applied again. Nothing moves, nothing settles, and
// the tick has no line for a settled window.
func TestEvaluateObjectionWindows_SettledWindowsNeverApply(t *testing.T) {
	for _, state := range []WindowState{WindowStateObjected, WindowStateApproved, WindowStateElapsed} {
		t.Run(string(state), func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
			d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)}
			w := withWindowAndEpic(d, state, "1a2b3c4d")

			if msgs := d.EvaluateObjectionWindows(); len(msgs) != 0 {
				t.Errorf("lines = %q, want none: a settled window is not the tick's to take", msgs)
			}
			if got, ok := windowInStore(d, w.ID); !ok || got != w {
				t.Errorf("window = %+v, want the seeded one untouched: %+v", got, w)
			}
			if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
				t.Errorf("the tick applied a settled window's plan: %+v", e)
			}
			if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
				t.Errorf("the tick settled something: %+v", entries)
			}
		})
	}
}

// TestEvaluateObjectionWindows_FailsClosedLeavesTheWindowOpen holds the
// tick's fail-closed half: the apply runs the same ApplyGuard sequence
// every delegated apply runs — here over a plan that changed underneath
// the window, which the guard's facts re-check refuses
// (recheckWindowFacts) — and a guard that refuses settles nothing. The
// window stays open with no decision recorded, the epic stays
// unapproved and the log stays empty; the tick answers the refusal so
// the owner can reread, object, or let the next refresh try again —
// which it does, the count standing met: the retry is the evaluation's
// own, one line per refresh until someone answers.
func TestEvaluateObjectionWindows_FailsClosedLeavesTheWindowOpen(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)}
	w := withWindowAndEpic(d, WindowStateOpen, "deadbeef") // the plan changed underneath

	wantLine := "objection window epicPlan|acme/app|1a2b3c4d elapsed with no objection but its apply was refused: " + factsChangedReason
	for tick := 1; tick <= 2; tick++ {
		if msgs := d.EvaluateObjectionWindows(); !slices.Equal(msgs, []string{wantLine}) {
			t.Fatalf("tick %d lines = %q, want the one refusal", tick, msgs)
		}
	}
	if got, _ := windowInStore(d, w.ID); got.State != WindowStateOpen || got.Decision != "" {
		t.Errorf("window = %+v, want still open with no decision", got)
	}
	if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
		t.Errorf("the refused tick applied anyway: %+v", e)
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Errorf("the refused tick settled something: %+v", entries)
	}
}

// TestEvaluateObjectionWindows_OneRefusalDoesNotStopTheWalk pins the
// walk's independence: each window evaluates on its own, so a window
// whose apply refuses — the guard's facts re-check, over a plan that
// changed underneath it — cannot hold the ones behind it. The registry
// order puts the refused window first, so a walk that returned on the
// refusal instead of continuing would leave the second window's plan
// unapplied and its line unsaid.
func TestEvaluateObjectionWindows_OneRefusalDoesNotStopTheWalk(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)}
	stuck := withWindowAndEpic(d, WindowStateOpen, "deadbeef") // the plan changed underneath

	// A second window over a second epic, after the stuck one in the
	// registry, whose plan still matches what it holds.
	d.mu.Lock()
	d.epics = append(d.epics, epic.Epic{
		Ref:       "acme/app#8",
		Title:     "The other epic",
		State:     epic.StatePlanned,
		CheckedAt: time.Now(),
		Plan:      &epic.Plan{ID: "f00dcafe", Nodes: []epic.Node{node(1, epic.NodeReady)}},
	})
	free := ObjectionWindow{
		ID:              objectionWindowID("acme/app", "f00dcafe"),
		EpicRef:         "acme/app#8",
		Repo:            "acme/app",
		PlanHash:        "f00dcafe",
		OpenedAt:        time.Date(2026, 12, 30, 19, 0, 0, 0, time.UTC),
		CountedDuration: 4 * time.Hour,
		State:           WindowStateOpen,
	}
	d.delegation.windows = append(d.delegation.windows, free)
	d.mu.Unlock()

	want := []string{
		"objection window epicPlan|acme/app|1a2b3c4d elapsed with no objection but its apply was refused: " + factsChangedReason,
		"applied acme/app#8's plan f00dcafe: objection window epicPlan|acme/app|f00dcafe elapsed with no objection",
	}
	if msgs := d.EvaluateObjectionWindows(); !slices.Equal(msgs, want) {
		t.Fatalf("lines = %q, want the refusal then the apply", msgs)
	}
	if got, _ := windowInStore(d, stuck.ID); got.State != WindowStateOpen {
		t.Errorf("the stuck window = %s, want still open", got.State)
	}
	if got, _ := windowInStore(d, free.ID); got.State != WindowStateElapsed {
		t.Errorf("the free window = %s, want elapsed", got.State)
	}
	if e, _ := epicInStore(d, stuck.EpicRef); e.Approved != nil {
		t.Errorf("the stuck window's epic applied: %+v", e)
	}
	if e, _ := epicInStore(d, free.EpicRef); e.Approved == nil || e.ApprovedPlan != "f00dcafe" {
		t.Errorf("the free window's epic = %+v, want plan f00dcafe approved", e)
	}
	entries := decisionLogEntries(t, d.opts.StateDir)
	if len(entries) != 1 {
		t.Fatalf("the log holds %d entries, want only the free window's settlement: %+v", len(entries), entries)
	}
	if want := caseID(CaseKind(delegatedKindEpicPlan), free.Repo, free.PlanHash); entries[0].CaseID != want {
		t.Errorf("entry case = %s, want %s", entries[0].CaseID, want)
	}
}

// TestEvaluateObjectionWindows_FollowerNeverApplies holds the tick's
// ownership half: a gh-hud that doesn't own dispatch never settles a
// window on its own tick — the windows live in the owner's process
// alone, so the follower's evaluation answers nothing and moves nothing,
// even with its clock sitting past the window's elapse.
func TestEvaluateObjectionWindows_FollowerNeverApplies(t *testing.T) {
	dir := t.TempDir()
	owner, err := New(Options{Root: t.TempDir(), StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := owner.Owner(); !ok {
		t.Fatal("the first dispatcher does not own dispatch")
	}
	follower, err := New(Options{Root: t.TempDir(), StateDir: dir})
	if err != nil {
		t.Fatal(err)
	}
	follower.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	follower.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 11, 0, 0, 0, time.UTC)}
	w := withWindowAndEpic(follower, WindowStateOpen, "1a2b3c4d")

	if msgs := follower.EvaluateObjectionWindows(); len(msgs) != 0 {
		t.Errorf("the follower's tick answered %q, want nothing", msgs)
	}
	if got, _ := windowInStore(follower, w.ID); got != w {
		t.Errorf("the follower's window moved: %+v, want %+v", got, w)
	}
	if e, _ := epicInStore(follower, w.EpicRef); e.Approved != nil {
		t.Errorf("the follower's tick applied something: %+v", e)
	}
}

// ---------------------------------------------------------------------------
// the brake's freeze over the windows (T042, FR-019, FR-020)
//

// TestEvaluateObjectionWindows_TheBrakeFreezesAnOpenWindow holds FR-020's
// first half from the tick's side: the brake pulled mid-count banks the
// counted hours at the brake's instant, and the count stands there —
// whatever the clock does next advances nothing, the window stays open,
// and nothing applies or settles. The reading is pinned directly too: at
// a clock six counted hours past the brake the count still reads the
// bank, so a countedElapsed that measured live would have read 9h,
// applied, and failed the tick's silence. Delete the freeze's bank and
// the count assert reads the live measure; delete the frozen branch and
// the elapse fires.
func TestEvaluateObjectionWindows_TheBrakeFreezesAnOpenWindow(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	pulled := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	d.delegation.clock = fixedClock{now: pulled}
	w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
	if err := d.PauseDelegation(); err != nil {
		t.Fatalf("pause: %v", err)
	}

	// 15:00 the same morning — six counted hours past the brake, four
	// past the window's 4h — and the tick still says nothing: the bank
	// is the evening hour plus 08:00→09:00, 2h, short of the duration.
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 15, 0, 0, 0, time.UTC)}
	if msgs := d.EvaluateObjectionWindows(); len(msgs) != 0 {
		t.Errorf("lines = %q, want none: the frozen count is 2h of 4", msgs)
	}
	got, ok := windowInStore(d, w.ID)
	if !ok {
		t.Fatal("the frozen window left the registry")
	}
	if got.State != WindowStateOpen || got.Decision != "" || got.CountFrom != nil || got.BankedCount != 2*time.Hour || !sameInstant(got.FrozenAt, &pulled) {
		t.Errorf("window = %+v, want open, frozen at %s with 2h banked", got, pulled)
	}
	if got := d.countedElapsed(&d.delegation.windows[0]); got != 2*time.Hour {
		t.Errorf("countedElapsed = %s, want the banked 2h: the paused hours advance nothing (FR-020)", got)
	}
	if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
		t.Errorf("the frozen tick applied anyway: %+v", e)
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Errorf("the frozen tick settled something: %+v", entries)
	}

	// A later tick over the same brake changes nothing: one bank, one
	// instant, however many refreshes pass while the brake holds.
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 18, 0, 0, 0, time.UTC)}
	if msgs := d.EvaluateObjectionWindows(); len(msgs) != 0 {
		t.Errorf("lines = %q, want none: a frozen window has nothing left to say", msgs)
	}
	if got, _ := windowInStore(d, w.ID); got.State != WindowStateOpen || got.BankedCount != 2*time.Hour || !sameInstant(got.FrozenAt, &pulled) {
		t.Errorf("window = %+v, want the same frozen one: open at %s with 2h banked", got, pulled)
	}
}

// TestEvaluateObjectionWindows_TheResumeContinuesTheFrozenCount holds
// FR-020's second half: the window resumes where the freeze stopped it,
// never re-counting the paused interval. The resumed tick before the
// elapse applies nothing — 3h of 4: the bank plus the one hour since
// the lift, where a window that re-counted the paused morning would
// read 7h and have applied — and the hours after apply as the elapse's
// own. The resume here is FR-021's own act, ResumeDelegation: the flag
// lifted, the lift stamped, the record written.
func TestEvaluateObjectionWindows_TheResumeContinuesTheFrozenCount(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	pulled := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)
	d.delegation.clock = fixedClock{now: pulled}
	w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
	if err := d.PauseDelegation(); err != nil {
		t.Fatalf("pause: %v", err)
	}

	// The tick while the brake holds freezes the window: 2h banked.
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)}
	if msgs := d.EvaluateObjectionWindows(); len(msgs) != 0 {
		t.Fatalf("lines = %q, want none: 2h of 4 banked", msgs)
	}

	// The owner resumes at 13:00 — ResumeDelegation, the act FR-021
	// names: the flag lifted, the lift stamped, the record written.
	lifted := time.Date(2026, 12, 31, 13, 0, 0, 0, time.UTC)
	d.delegation.clock = fixedClock{now: lifted}
	if err := d.ResumeDelegation(); err != nil {
		t.Fatalf("resume: %v", err)
	}

	// 14:00: the bank (2h) plus [13:00, 14:00) — 3h of 4, so nothing
	// applies and the window stands thawed, anchored at the lift.
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)}
	if msgs := d.EvaluateObjectionWindows(); len(msgs) != 0 {
		t.Errorf("lines = %q, want none: the resumed count is 3h of 4", msgs)
	}
	if got, ok := windowInStore(d, w.ID); !ok || got.State != WindowStateOpen || got.FrozenAt != nil || got.BankedCount != 2*time.Hour || !sameInstant(got.CountFrom, &lifted) {
		t.Errorf("window = %+v, want open, resumed from %s with the 2h bank", got, lifted)
	}
	if got := d.countedElapsed(&d.delegation.windows[0]); got != 3*time.Hour {
		t.Errorf("countedElapsed = %s, want 3h: the bank plus the hour since the lift, never the paused morning", got)
	}
	if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
		t.Errorf("the resumed tick applied short of the duration: %+v", e)
	}

	// 16:00: the bank (2h) plus [13:00, 16:00) — 5h, past the 4h — and
	// the apply is the elapse's own.
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 16, 0, 0, 0, time.UTC)}
	wantLine := "applied acme/app#7's plan 1a2b3c4d: objection window epicPlan|acme/app|1a2b3c4d elapsed with no objection"
	if msgs := d.EvaluateObjectionWindows(); !slices.Equal(msgs, []string{wantLine}) {
		t.Errorf("lines = %q, want the one apply", msgs)
	}
	if got, _ := windowInStore(d, w.ID); got.State != WindowStateElapsed {
		t.Errorf("window = %s, want elapsed", got.State)
	}
	if e, _ := epicInStore(d, w.EpicRef); e.Approved == nil || e.ApprovedPlan != w.PlanHash {
		t.Errorf("epic = %+v, want plan %s approved", e, w.PlanHash)
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 1 {
		t.Errorf("the log holds %d entries, want the settlement: %+v", len(entries), entries)
	}
}

// TestEvaluateObjectionWindows_AMetWindowWaitsForTheResume pins the brake
// over a window whose count had already run out when the brake caught it:
// the apply is a delegated act, and the brake refuses every delegated act
// (FR-019), so the tick leaves the window open and says so — one line per
// refresh, the visibility the wait owes the owner — and the first
// evaluation after the owner resumes applies, exactly as the line said.
func TestEvaluateObjectionWindows_AMetWindowWaitsForTheResume(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.delegation.tz = tzLoader{Local: func() *time.Location { return time.UTC }, LocaltimeExists: func() bool { return true }}
	// 11:30: the count already stands at 4h30m — the evening hour, the
	// morning's 3h30m — when the brake comes down.
	pulled := time.Date(2026, 12, 31, 11, 30, 0, 0, time.UTC)
	d.delegation.clock = fixedClock{now: pulled}
	w := withWindowAndEpic(d, WindowStateOpen, "1a2b3c4d")
	if err := d.PauseDelegation(); err != nil {
		t.Fatalf("pause: %v", err)
	}

	wantLine := "objection window epicPlan|acme/app|1a2b3c4d reached its counted duration but delegation is paused: it applies when the owner resumes"
	for tick := 1; tick <= 2; tick++ {
		d.delegation.clock = fixedClock{now: pulled.Add(time.Duration(tick) * time.Hour)}
		if msgs := d.EvaluateObjectionWindows(); !slices.Equal(msgs, []string{wantLine}) {
			t.Fatalf("tick %d lines = %q, want the one held line", tick, msgs)
		}
	}
	if got, _ := windowInStore(d, w.ID); got.State != WindowStateOpen || got.Decision != "" || got.BankedCount != 4*time.Hour+30*time.Minute || !sameInstant(got.FrozenAt, &pulled) {
		t.Errorf("window = %+v, want still open, frozen at %s with the met count banked", got, pulled)
	}
	if e, _ := epicInStore(d, w.EpicRef); e.Approved != nil {
		t.Errorf("the held tick applied anyway: %+v", e)
	}
	if entries := decisionLogEntries(t, d.opts.StateDir); len(entries) != 0 {
		t.Errorf("the held tick settled something: %+v", entries)
	}

	// The owner resumes at 14:00 — ResumeDelegation, as the thaw above —
	// and the first evaluation after applies, the promise the held line
	// made.
	lifted := time.Date(2026, 12, 31, 14, 0, 0, 0, time.UTC)
	d.delegation.clock = fixedClock{now: lifted}
	if err := d.ResumeDelegation(); err != nil {
		t.Fatalf("resume: %v", err)
	}
	d.delegation.clock = fixedClock{now: time.Date(2026, 12, 31, 14, 30, 0, 0, time.UTC)}
	wantApply := "applied acme/app#7's plan 1a2b3c4d: objection window epicPlan|acme/app|1a2b3c4d elapsed with no objection"
	if msgs := d.EvaluateObjectionWindows(); !slices.Equal(msgs, []string{wantApply}) {
		t.Fatalf("lines = %q, want the apply the resume owed", msgs)
	}
	if got, _ := windowInStore(d, w.ID); got.State != WindowStateElapsed {
		t.Errorf("window = %s, want elapsed", got.State)
	}
	if e, _ := epicInStore(d, w.EpicRef); e.Approved == nil || e.ApprovedPlan != w.PlanHash {
		t.Errorf("epic = %+v, want plan %s approved", e, w.PlanHash)
	}
}

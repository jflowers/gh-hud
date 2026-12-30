package dispatch

import (
	"encoding/json"
	"testing"
	"time"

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
			l := TzLoader{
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
	l := NewSystemTzLoader()
	if l.Local == nil {
		t.Fatal("NewSystemTzLoader(): Local probe unset")
	}
	if l.LocaltimeExists == nil {
		t.Fatal("NewSystemTzLoader(): LocaltimeExists probe unset")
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
// approve stance — the same choice match ShouldDelegate runs for the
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
// live read IsDelegable and ShouldDelegate do through o().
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

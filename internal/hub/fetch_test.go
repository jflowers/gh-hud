package hub

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/model"
)

// fetchHub builds a hub whose fetches come from f and whose dispatcher is d
// (nil when dispatch is off), capturing the hub's log the way dispatchHub
// does. The hub isn't running: the test calls h.fetch itself, so a fetch and
// its log lines are one synchronous step — nothing to poll, no loop to wait
// for. The fetch results carry no User, so fetch spawns no auto pass and the
// whole test stays on one goroutine.
func fetchHub(t *testing.T, f *fakeFetcher, d Dispatcher) (*Hub, *logLines) {
	t.Helper()
	opts := Options{Config: testCfg(), Fetch: f.fetch}
	if d != nil {
		opts.Dispatcher = d
	}
	h := New(opts)
	l := &logLines{}
	h.opts.Logf = l.logf
	return h, l
}

// TestHubFetch_LogsSectionErrors pins FR-001's scenarios for one fetch's
// failed sections: each error is one log line naming its section and its
// error, and a line break in the error text can't forge a second line — the
// break reaches the log as a space.
func TestHubFetch_LogsSectionErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  model.SectionError
		want string
	}{
		{
			name: "one section fails",
			err:  model.SectionError{Section: "assigned-prs", Err: errors.New("rate limited")},
			want: `refresh section "assigned-prs" failed: rate limited`,
		},
		{
			name: "error text containing a line break",
			err:  model.SectionError{Section: "assigned-prs", Err: errors.New("rate limited\nquota exhausted")},
			want: `refresh section "assigned-prs" failed: rate limited quota exhausted`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeFetcher{res: func(int32) *model.FetchResult {
				return &model.FetchResult{Errors: []model.SectionError{tc.err}}
			}}
			h, l := fetchHub(t, f, &fakeDisp{})
			h.fetch(t.Context())
			if got := l.logged(); !slices.Equal(got, []string{tc.want}) {
				t.Errorf("log lines = %q, want exactly [%q]", got, tc.want)
			}
		})
	}
}

// TestHubFetch_LogsCutShort pins FR-002's "Queue sweep cut short": a section
// that showed fewer items than it matched is one line naming the section,
// its shown count and its total. No dispatcher here — the refresh's report
// is the hub's own, so it must not depend on dispatch being on.
func TestHubFetch_LogsCutShort(t *testing.T) {
	f := &fakeFetcher{res: func(int32) *model.FetchResult {
		return &model.FetchResult{CutShort: []model.SectionCut{{Section: "queue-sweep", Shown: 50, Total: 87}}}
	}}
	h, l := fetchHub(t, f, nil)
	h.fetch(t.Context())
	want := []string{`refresh section "queue-sweep" cut short: shown 50 total 87`}
	if got := l.logged(); !slices.Equal(got, want) {
		t.Errorf("log lines = %q, want %q", got, want)
	}
}

// TestHubFetch_NoDiagnosticsNoLog pins FR-001's "All sections succeed" and
// FR-002's "Nothing cut short": a clean fetch after a clean one logs
// nothing. The failed fetch and the recovery before it prove the capture
// was live — the silence is the fetch's, not a dead seam.
func TestHubFetch_NoDiagnosticsNoLog(t *testing.T) {
	f := &fakeFetcher{res: func(n int32) *model.FetchResult {
		if n > 1 {
			return &model.FetchResult{} // the clean fetch: nothing failed, nothing cut short
		}
		return &model.FetchResult{
			Errors:   []model.SectionError{{Section: "assigned-prs", Err: errors.New("rate limited")}},
			CutShort: []model.SectionCut{{Section: "queue-sweep", Shown: 50, Total: 87}},
		}
	}}
	h, l := fetchHub(t, f, &fakeDisp{})
	h.fetch(t.Context())
	dirty := []string{
		`refresh section "assigned-prs" failed: rate limited`,
		`refresh section "queue-sweep" cut short: shown 50 total 87`,
	}
	if got := l.logged(); !slices.Equal(got, dirty) {
		t.Fatalf("after the failed fetch, log lines = %q, want %q", got, dirty)
	}
	recovered := append(slices.Clone(dirty),
		`refresh section "assigned-prs" no longer failing`,
		`refresh section "queue-sweep" no longer cut short`,
	)
	h.fetch(t.Context()) // the first clean fetch says what recovered
	if got := l.logged(); !slices.Equal(got, recovered) {
		t.Fatalf("log after the first clean fetch = %q, want %q", got, recovered)
	}
	h.fetch(t.Context()) // the next one has nothing to say
	if got := l.logged(); !slices.Equal(got, recovered) {
		t.Errorf("log after the second clean fetch = %q, want it still %q", got, recovered)
	}
}

// TestHubFetch_TwoFailuresBothLogged pins FR-001's "Two failures in one
// fetch": every failed section is named, each exactly once, in the order the
// fetch reported them.
func TestHubFetch_TwoFailuresBothLogged(t *testing.T) {
	f := &fakeFetcher{res: func(int32) *model.FetchResult {
		return &model.FetchResult{Errors: []model.SectionError{
			{Section: "user", Err: errors.New("gh: not logged in")},
			{Section: "my-prs", Err: errors.New("rate limited")},
		}}
	}}
	h, l := fetchHub(t, f, &fakeDisp{})
	h.fetch(t.Context())
	want := []string{
		`refresh section "user" failed: gh: not logged in`,
		`refresh section "my-prs" failed: rate limited`,
	}
	if got := l.logged(); !slices.Equal(got, want) {
		t.Errorf("log lines = %q, want %q", got, want)
	}
}

// TestHubFetch_NilResultGuardsDiagnostics pins fetch's nil guard: a Fetch
// that returns nil (tests do; the real FetchAll never does) has no
// diagnostics to hand off and none to log, so fetch records nothing on the
// dispatcher, logs nothing, and returns the way the cancelled-context guard
// does instead of panicking in the handoff and taking the fetch loop down.
func TestHubFetch_NilResultGuardsDiagnostics(t *testing.T) {
	f := &fakeFetcher{res: func(int32) *model.FetchResult { return nil }}
	d := &fakeDisp{owner: true}
	h, l := fetchHub(t, f, d)
	h.fetch(t.Context()) // must return, not panic, on the nil result
	if n := d.get(func(d *fakeDisp) int { return d.diagRecs }); n != 0 {
		t.Errorf("RecordRefreshDiagnostics calls = %d, want 0", n)
	}
	if calls, _, _ := d.observed(); calls != 0 {
		t.Errorf("ObserveDecisionOutcomes calls = %d, want 0", calls)
	}
	if got := l.logged(); len(got) != 0 {
		t.Errorf("log lines = %q, want none", got)
	}
}

// TestHubFetch_ObservesDecisionOutcomes pins the wiring FR-008 (specs/258)
// fixes: a fetch that resolves the user hands the dispatcher its items and
// the hub's clock, and the lines the observation answers reach the hub's
// log, one per entry, as arguments. A fetch that cannot resolve the user
// hands nothing over: the refresh it couldn't do has no evidence to
// observe.
func TestHubFetch_ObservesDecisionOutcomes(t *testing.T) {
	t.Run("a fetch that resolves the user hands over its evidence", func(t *testing.T) {
		items := []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 40, BaseOID: "def456abc"}}
		f := &fakeFetcher{res: func(int32) *model.FetchResult {
			return &model.FetchResult{User: "me", Items: items}
		}}
		line := "decision shared_failure|acme/app|ci observed check_passed"
		d := &fakeDisp{owner: true, obsMsgs: []string{line}}
		h, l := fetchHub(t, f, d)
		at := time.Unix(1_800_000_000, 0).UTC()
		h.opts.Now = func() time.Time { return at }
		h.fetch(t.Context())
		calls, got, gotAt := d.observed()
		if calls != 1 {
			t.Fatalf("ObserveDecisionOutcomes calls = %d, want 1", calls)
		}
		if !reflect.DeepEqual(got, items) {
			t.Errorf("the observation saw items %+v, want the fetch's %+v", got, items)
		}
		if !slices.Equal(gotAt, []time.Time{at}) {
			t.Errorf("the observation was clocked %v, want the hub's [%v]", gotAt, at)
		}
		if got := l.logged(); !slices.Equal(got, []string{line}) {
			t.Errorf("log lines = %q, want exactly [%q]", got, line)
		}
	})
	t.Run("a fetch that cannot resolve the user observes nothing", func(t *testing.T) {
		f := &fakeFetcher{res: func(int32) *model.FetchResult {
			return &model.FetchResult{Items: []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 40}}}
		}}
		d := &fakeDisp{owner: true}
		h, l := fetchHub(t, f, d)
		h.fetch(t.Context())
		if calls, _, _ := d.observed(); calls != 0 {
			t.Errorf("ObserveDecisionOutcomes calls = %d, want 0: a fetch without a user resolved nothing", calls)
		}
		if got := l.logged(); len(got) != 0 {
			t.Errorf("log lines = %q, want none", got)
		}
	})
}

// TestHubFetch_ObservationFailureIsLoggedNotFatal pins the observation's
// error path: a dispatcher that cannot observe answers the error, the hub
// logs it and moves on — the fetch's flow, the auto pass included, is
// held up by nothing — and the lines a failed call would have answered
// never reach the log.
func TestHubFetch_ObservationFailureIsLoggedNotFatal(t *testing.T) {
	f := &fakeFetcher{res: func(int32) *model.FetchResult {
		return &model.FetchResult{User: "me", Items: []model.Item{{Kind: model.KindPR, Repo: "acme/app", Num: 40}}}
	}}
	failure := errors.New("observe decision outcomes: read decision log: not a directory")
	d := &fakeDisp{owner: true, obsErr: failure, obsMsgs: []string{"decision shared_failure|acme/app|ci observed check_passed"}}
	h, l := fetchHub(t, f, d)
	h.fetch(t.Context())
	if got := l.logged(); !slices.Equal(got, []string{failure.Error()}) {
		t.Errorf("log lines = %q, want exactly the failure [%q]", got, failure)
	}
	waitFor(t, "the auto pass to run after the failure", func() bool {
		return d.get(func(d *fakeDisp) int { return d.autoMerges }) >= 1
	})
}

// TestHubFetch_EvaluatesObjectionWindows pins the wiring FR-013 (specs/259)
// fixes: a fetch that resolves the user runs the dispatcher's window
// evaluation — the hub's refresh is the elapse tick, no timer goroutine —
// and the lines the evaluation answers reach the hub's log, one per
// elapsed window, logged the way the observation's lines are. A fetch
// that cannot resolve the user runs no tick: its refresh settled
// nothing, and the open windows keep counting for the next one that
// does.
func TestHubFetch_EvaluatesObjectionWindows(t *testing.T) {
	t.Run("a fetch that resolves the user runs the tick", func(t *testing.T) {
		f := &fakeFetcher{res: func(int32) *model.FetchResult {
			return &model.FetchResult{User: "me"}
		}}
		line := "applied acme/app#7's plan 1a2b3c4d: objection window epicPlan|acme/app|1a2b3c4d elapsed with no objection"
		d := &fakeDisp{owner: true, evalMsgs: []string{line}}
		h, l := fetchHub(t, f, d)
		h.fetch(t.Context())
		if calls := d.get(func(d *fakeDisp) int { return d.evalCalls }); calls != 1 {
			t.Fatalf("EvaluateObjectionWindows calls = %d, want 1", calls)
		}
		if got := l.logged(); !slices.Equal(got, []string{line}) {
			t.Errorf("log lines = %q, want exactly [%q]", got, line)
		}
	})
	t.Run("a fetch that cannot resolve the user runs no tick", func(t *testing.T) {
		f := &fakeFetcher{res: func(int32) *model.FetchResult {
			return &model.FetchResult{Items: []model.Item{{Kind: model.KindPR, Repo: "acme/r", Num: 40}}}
		}}
		d := &fakeDisp{owner: true, evalMsgs: []string{"a line the evaluation would answer"}}
		h, l := fetchHub(t, f, d)
		h.fetch(t.Context())
		if calls := d.get(func(d *fakeDisp) int { return d.evalCalls }); calls != 0 {
			t.Errorf("EvaluateObjectionWindows calls = %d, want 0: a fetch without a user resolved nothing", calls)
		}
		if got := l.logged(); len(got) != 0 {
			t.Errorf("log lines = %q, want none", got)
		}
	})
}

package hub

import (
	"errors"
	"slices"
	"testing"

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
	if got := l.logged(); len(got) != 0 {
		t.Errorf("log lines = %q, want none", got)
	}
}

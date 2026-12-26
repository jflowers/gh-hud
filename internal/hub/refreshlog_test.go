package hub

import (
	"errors"
	"slices"
	"testing"

	"github.com/jflowers/gh-hud/internal/model"
)

// TestRefreshLog_SaysOnlyChanges feeds each case's refreshes to one
// refreshLog in order and checks the exact lines each one adds.
func TestRefreshLog_SaysOnlyChanges(t *testing.T) {
	type step struct {
		res  model.FetchResult
		want []string
	}
	fail := func(section, text string) model.SectionError {
		return model.SectionError{Section: section, Err: errors.New(text)}
	}
	failing := func(errs ...model.SectionError) model.FetchResult { return model.FetchResult{Errors: errs} }
	cut := func(cuts ...model.SectionCut) model.FetchResult { return model.FetchResult{CutShort: cuts} }
	skipping := func(section string, errs ...model.SectionError) model.FetchResult {
		res := failing(errs...)
		res.Skip(section)
		return res
	}
	sweep := func(shown, total int) model.SectionCut {
		return model.SectionCut{Section: "queue-sweep", Shown: shown, Total: total}
	}
	const (
		limited   = `refresh section "my-prs" failed: rate limited`
		okAgain   = `refresh section "my-prs" no longer failing`
		sweepCut  = `refresh section "queue-sweep" cut short: shown 50 total 87`
		sweepFull = `refresh section "queue-sweep" no longer cut short`
		userDown  = `refresh section "user" failed: HTTP 502`
		userBack  = `refresh section "user" no longer failing`
	)

	for _, tc := range []struct {
		name  string
		steps []step
	}{
		{"a lasting failure is said once, and again after it recovers", []step{
			{failing(fail("my-prs", "rate limited")), []string{limited}},
			{failing(fail("my-prs", "rate limited")), nil},
			{failing(), []string{okAgain}},
			{failing(), nil},
			{failing(fail("my-prs", "rate limited")), []string{limited}},
		}},
		{"a new reason is said, without a recovery between", []step{
			{failing(fail("my-prs", "HTTP 502")), []string{`refresh section "my-prs" failed: HTTP 502`}},
			{failing(fail("my-prs", "HTTP 403")), []string{`refresh section "my-prs" failed: HTTP 403`}},
		}},
		{"a new request ID is not a new reason", []step{
			{failing(fail("my-prs", "went wrong, include `E5A2:1F:3C09`")), []string{"refresh section \"my-prs\" failed: went wrong, include `E5A2:1F:3C09`"}},
			{failing(fail("my-prs", "went wrong, include `0B71:22:9D4E`")), nil},
		}},
		{"a moving count is not a change", []step{
			{cut(sweep(50, 87)), []string{sweepCut}},
			{cut(sweep(50, 91)), nil},
			{cut(), []string{sweepFull}},
			{cut(), nil},
			{cut(sweep(50, 87)), []string{sweepCut}},
		}},
		{"one section failing while another lasts", []step{
			{failing(fail("runs", "timeout")), []string{`refresh section "runs" failed: timeout`}},
			{failing(fail("runs", "timeout"), fail("my-prs", "rate limited")), []string{limited}},
			{failing(fail("runs", "timeout")), []string{okAgain}},
		}},
		{"several recoveries come in name order", []step{
			{failing(fail("b", "x"), fail("a", "x"), fail("c", "x")), []string{
				`refresh section "b" failed: x`, `refresh section "a" failed: x`, `refresh section "c" failed: x`}},
			{failing(), []string{
				`refresh section "a" no longer failing`, `refresh section "b" no longer failing`, `refresh section "c" no longer failing`}},
		}},
		{"a failed user lookup says nothing about the other sections", []step{
			{model.FetchResult{
				Errors:   []model.SectionError{fail("my-prs", "rate limited")},
				CutShort: []model.SectionCut{sweep(50, 87)},
			}, []string{limited, sweepCut}},
			{failing(fail("user", "HTTP 502")), []string{userDown}},
			{model.FetchResult{
				Errors:   []model.SectionError{fail("my-prs", "rate limited")},
				CutShort: []model.SectionCut{sweep(50, 87)},
			}, []string{userBack}},
			{failing(), []string{okAgain, sweepFull}},
		}},
		{"a failing section may still be cut short", []step{
			{cut(sweep(50, 87)), []string{sweepCut}},
			{failing(fail("queue-sweep", "timeout")), []string{`refresh section "queue-sweep" failed: timeout`}},
			{cut(sweep(50, 87)), []string{`refresh section "queue-sweep" no longer failing`}},
		}},
		{"a skipped check hasn't recovered", []step{
			{failing(fail("base-checks", "rate limited")), []string{`refresh section "base-checks" failed: rate limited`}},
			{skipping("base-checks", fail("my-prs", "rate limited")), []string{limited}},
			{failing(fail("base-checks", "rate limited")), []string{okAgain}},
			{failing(), []string{`refresh section "base-checks" no longer failing`}},
		}},
		{"a skipped check that wasn't failing says nothing", []step{
			{skipping("base-checks"), nil},
			{failing(), nil},
		}},
		{"one name covering several searches", []step{
			{failing(fail("label-issues", "timeout"), fail("label-issues", "timeout")), []string{`refresh section "label-issues" failed: timeout`}},
			{failing(fail("label-issues", "timeout"), fail("label-issues", "HTTP 502")), []string{`refresh section "label-issues" failed: HTTP 502`}},
			{failing(fail("label-issues", "HTTP 502")), nil},
			{failing(), []string{`refresh section "label-issues" no longer failing`}},
		}},
		{"a second search under one name is cut short too", []step{
			{cut(sweep(50, 87)), []string{sweepCut}},
			{cut(sweep(50, 87), sweep(50, 60)), []string{sweepCut, `refresh section "queue-sweep" cut short: shown 50 total 60`}},
			{cut(sweep(50, 87)), nil},
		}},
		{"a section name can't forge a line when it recovers", []step{
			{model.FetchResult{
				Errors:   []model.SectionError{fail("a\nb", "x")},
				CutShort: []model.SectionCut{{Section: "c\nd", Shown: 1, Total: 2}},
			}, []string{`refresh section "a b" failed: x`, `refresh section "c d" cut short: shown 1 total 2`}},
			{failing(), []string{`refresh section "a b" no longer failing`, `refresh section "c d" no longer cut short`}},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var l refreshLog
			for i, s := range tc.steps {
				if got := l.lines(&s.res); !slices.Equal(got, s.want) {
					t.Errorf("refresh %d logged %q, want %q", i+1, got, s.want)
				}
			}
		})
	}
}

// TestHubFetch_LastingFailureLoggedOnce checks the hub keeps its refreshLog
// from one fetch to the next, while the dispatcher still gets every fetch's
// diagnostics.
func TestHubFetch_LastingFailureLoggedOnce(t *testing.T) {
	f := &fakeFetcher{res: func(n int32) *model.FetchResult {
		if n > 2 {
			return &model.FetchResult{}
		}
		return &model.FetchResult{Errors: []model.SectionError{{Section: "my-prs", Err: errors.New("rate limited")}}}
	}}
	d := &fakeDisp{}
	h, l := fetchHub(t, f, d)
	for range 3 {
		h.fetch(t.Context())
	}
	want := []string{
		`refresh section "my-prs" failed: rate limited`,
		`refresh section "my-prs" no longer failing`,
	}
	if got := l.logged(); !slices.Equal(got, want) {
		t.Errorf("log lines = %q, want %q", got, want)
	}
	if n := d.get(func(d *fakeDisp) int { return d.diagRecs }); n != 3 {
		t.Errorf("RecordRefreshDiagnostics calls = %d, want 3", n)
	}
}

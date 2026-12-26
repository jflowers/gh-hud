package hub

import (
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/jflowers/gh-hud/internal/model"
)

// refreshLog remembers what the log last said about each refresh section,
// so a section that stays broken is said once, not on every refresh. Only
// the fetch loop uses it, and it is memory-only: a restarted hub says a
// lasting problem once more.
type refreshLog struct {
	// failed is each failing section's reasons (reasonOf). One name can
	// cover several searches (label-issues), so it can have several.
	failed map[string]map[string]bool
	// cut is how many of a section's searches were cut short.
	cut map[string]int
}

// changingID matches what differs between two reports of one failure: the
// request ID GitHub puts in some errors, and a time of day.
var changingID = regexp.MustCompile(`[0-9A-F]+(:[0-9A-F]+)+`)

// reasonOf is e's error text without the parts that change every time.
func reasonOf(e model.SectionError) string {
	return changingID.ReplaceAllString(fmt.Sprintf("%v", e.Err), "#")
}

// lines returns what res changes: a section that starts failing or fails
// for a new reason, one that starts being cut short, and one that stops
// being either. A cut-short section's counts move all the time, so a new
// count alone is no change.
//
// A section that didn't get to report keeps its state, since nothing says
// it recovered: every other section when the user lookup fails (FetchAll
// stops there), a check the refresh skipped, and whether a section is cut
// short while it is failing.
func (l *refreshLog) lines(res *model.FetchResult) []string {
	failed := map[string]map[string]bool{}
	var newErrs []model.SectionError
	for _, e := range res.Errors {
		reason := reasonOf(e)
		if failed[e.Section] == nil {
			failed[e.Section] = map[string]bool{}
		}
		if !l.failed[e.Section][reason] && !failed[e.Section][reason] {
			newErrs = append(newErrs, e)
		}
		failed[e.Section][reason] = true
	}
	cut := map[string]int{}
	for _, c := range res.CutShort {
		cut[c.Section]++
	}
	stopped := failed["user"] != nil
	for s, reasons := range l.failed {
		if failed[s] == nil && (stopped || res.Skipped(s)) {
			failed[s] = reasons
		}
	}
	for s, n := range l.cut {
		if stopped || failed[s] != nil {
			cut[s] = max(cut[s], n)
		}
	}
	var newCuts []model.SectionCut
	for _, c := range res.CutShort {
		if cut[c.Section] > l.cut[c.Section] {
			newCuts = append(newCuts, c)
		}
	}

	out := model.FormatDiagnostics(newErrs, newCuts).Lines
	for _, s := range slices.Sorted(maps.Keys(l.failed)) {
		if failed[s] == nil {
			out = append(out, fmt.Sprintf("refresh section %q no longer failing", model.LogSafeText(s)))
		}
	}
	for _, s := range slices.Sorted(maps.Keys(l.cut)) {
		if cut[s] == 0 {
			out = append(out, fmt.Sprintf("refresh section %q no longer cut short", model.LogSafeText(s)))
		}
	}
	l.failed, l.cut = failed, cut
	return out
}

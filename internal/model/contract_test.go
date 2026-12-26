package model

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// These tests each call one function and assert on its result with a
// comparison or cmp.Diff, the forms gaze maps to a function's contract.

func TestKindString(t *testing.T) {
	cases := map[Kind]string{KindPR: "PR", KindIssue: "ISS", KindRun: "RUN", KindNote: "NT", Kind(99): "NT"}
	for k, want := range cases {
		got := k.String()
		if got != want {
			t.Errorf("Kind(%d).String() = %q, want %q", k, got, want)
		}
	}
}

func TestCIStateEmoji(t *testing.T) {
	cases := map[CIState]string{CIOK: "✅", CIPending: "🔄", CIFail: "❌", CINone: "⏳", CIBlank: " "}
	for s, want := range cases {
		got := s.Emoji()
		if got != want {
			t.Errorf("CIState(%d).Emoji() = %q, want %q", s, got, want)
		}
	}
}

// PassingChecks names each passing check once, skipping failures, the
// dispatch check and entries with no state.
func TestPassingChecksNamesEachOnce(t *testing.T) {
	checks := []checkContext{
		{Name: "build", Status: "COMPLETED", Conclusion: "SUCCESS"},
		{Name: "lint", Status: "COMPLETED", Conclusion: "FAILURE"},
		{Name: "dispatch / dispatch", Status: "COMPLETED", Conclusion: "SUCCESS"},
		{Name: "blank"},
		{Context: "travis", State: "SUCCESS"},
		{Name: "build", Status: "COMPLETED", Conclusion: "SKIPPED"},
	}
	got := PassingChecks(checks)
	want := []string{"build", "travis"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("PassingChecks (-want +got):\n%s", diff)
	}
}

// Quiet is an issue nobody's waiting on me for, untouched a day, with
// no loud reason.
func TestItemQuiet(t *testing.T) {
	old := time.Now().Add(-48 * time.Hour)
	cases := []struct {
		name string
		it   Item
		want bool
	}{
		{"old issue, quiet reason", Item{Kind: KindIssue, UpdatedAt: old, Reasons: []string{"subscribed"}}, true},
		{"a PR", Item{Kind: KindPR, UpdatedAt: old}, false},
		{"waiting on me", Item{Kind: KindIssue, UpdatedAt: old, WaitingOn: "me"}, false},
		{"updated today", Item{Kind: KindIssue, UpdatedAt: time.Now()}, false},
		{"mentioned", Item{Kind: KindIssue, UpdatedAt: old, Reasons: []string{"subscribed", "mention"}}, false},
	}
	for _, c := range cases {
		got := c.it.Quiet()
		if got != c.want {
			t.Errorf("%s: Quiet = %v, want %v", c.name, got, c.want)
		}
	}
}

// SortItems puts the higher score first, then the most recently
// updated, then the lower URL.
func TestSortItemsOrdersInPlace(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	low := Item{URL: "u/low", UpdatedAt: now.Add(time.Hour)}
	high := Item{URL: "u/high", Cats: CatRQ, UpdatedAt: now}
	newer := Item{URL: "u/b", UpdatedAt: now.Add(2 * time.Hour)}
	tieB := Item{URL: "u/d", UpdatedAt: now}
	tieA := Item{URL: "u/c", UpdatedAt: now}
	items := []Item{low, tieB, high, tieA, newer}
	SortItems(items)
	want := []Item{high, newer, low, tieA, tieB}
	if diff := cmp.Diff(want, items); diff != "" {
		t.Errorf("SortItems (-want +got):\n%s", diff)
	}
}

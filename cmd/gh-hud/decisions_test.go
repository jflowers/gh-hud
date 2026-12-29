package main

// Tests for gh-hud decisions: the filter the flags build crosses to the
// hub whole — the hub's validate stays the gate for what this command
// misses — the page prints as contracts/cli.md fixes it (text blocks, the
// JSON envelope quickstart.md's jq examples read, the empty page's stderr
// line), and the bounds refuse bad values before the dial.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
)

// decisions runs the command against buffers, the way ctl's tests do.
func decisions(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = runDecisions(args, &o, &e)
	return code, o.String(), e.String()
}

// decisionFilterHub records the whole filter the command sent and answers
// from the Fake's page, the shape decisionsHub serves the client's half
// with (client_decisions_test.go). The Fake's own recording carries only
// the repo and case id; the hub RPC takes the full filter, and these tests
// assert all of it crossed — the parsed bounds, the enums, the page
// window. The mutex is the test's synchronization: the handler runs on
// the server's goroutine, the assertion on the test's.
type decisionFilterHub struct {
	*hubtest.Fake

	mu  sync.Mutex
	got dispatch.Filter
}

// ListDecisions records the ask — the whole filter — and answers from the
// Fake's page. It ignores the Fake's Err: the error path's tests use the
// plain Fake, where ListDecisions still runs its own gate.
func (h *decisionFilterHub) ListDecisions(_ context.Context, f dispatch.Filter) (dispatch.DecisionLogPage, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.got = f
	return h.Decisions, nil
}

// filter hands back the filter the command sent.
func (h *decisionFilterHub) filter() dispatch.Filter {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.got
}

// sameFilter compares two filters, times as instants: Since and Until cross
// the wire as new pointers, so identity compares nothing.
func sameFilter(a, b dispatch.Filter) bool {
	if a.Repo != b.Repo || a.CaseID != b.CaseID || a.SettledBy != b.SettledBy ||
		a.Outcome != b.Outcome || a.Limit != b.Limit || a.Offset != b.Offset {
		return false
	}
	if (a.Since == nil) != (b.Since == nil) || (a.Until == nil) != (b.Until == nil) {
		return false
	}
	return (a.Since == nil || a.Since.Equal(*b.Since)) && (a.Until == nil || a.Until.Equal(*b.Until))
}

func decisionPageFixture() (dispatch.DecisionLogPage, time.Time, time.Time) {
	decidedAt := time.Date(2026, 12, 27, 9, 30, 0, 0, time.UTC)
	observedAt := time.Date(2026, 12, 28, 8, 0, 0, 0, time.UTC)
	return dispatch.DecisionLogPage{
		Entries: []dispatch.DecisionLogEntry{
			{
				ID:     "entry-2",
				CaseID: "shared_failure|acme/app|lint",
				Kind:   dispatch.CaseSharedFailure,
				Repo:   "acme/app",
				Check:  "lint",
				Facts: dispatch.CaseFacts{
					PRs:     []int{42},
					OnBase:  true,
					BaseOID: "abc123",
				},
				Brief: "lint fails the same way on the fix and base",
				Proposal: &dispatch.ProposalSnapshot{
					ID:      "prop-2",
					Summary: "link the fix to PR 42",
					Options: []string{"link it", "escalate"},
					Kind:    dispatch.DecideLinkFix,
					By:      "supervisor",
				},
				SettledBy:  dispatch.SettledByOwner,
				Settlement: dispatch.SettlementApproved,
				Applied: &dispatch.Decision{
					Case:  "shared_failure|acme/app|lint",
					Kind:  dispatch.DecideLinkFix,
					FixPR: 42,
				},
				RunIDs:     []string{"run-2"},
				DecidedAt:  decidedAt,
				Outcome:    dispatch.OutcomeCheckPassed,
				ObservedAt: &observedAt,
			},
			{
				ID:     "entry-1",
				CaseID: "shared_failure|acme/lib|ci",
				Kind:   dispatch.CaseSharedFailure,
				Repo:   "acme/lib",
				Check:  "ci",
				Facts: dispatch.CaseFacts{
					PRs: []int{7, 8},
				},
				Proposal: &dispatch.ProposalSnapshot{
					ID:      "prop-1",
					Summary: "escalate to you",
					Options: []string{"escalate"},
					Kind:    dispatch.DecideEscalate,
					By:      "supervisor",
				},
				SettledBy:  dispatch.SettledByOwner,
				Settlement: dispatch.SettlementRejected,
				DecidedAt:  decidedAt.Add(-2 * 24 * time.Hour),
			},
		},
		Total: 2,
	}, decidedAt, observedAt
}

func TestRunDecisions_SendsTheFilterWhole(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want dispatch.Filter
	}{
		{
			name: "defaults",
			args: nil,
			want: dispatch.Filter{Limit: decisionsDefaultLimit},
		},
		{
			name: "match terms and enums",
			args: []string{"-repo", "acme/app", "-case-id", "shared_failure|acme/app|ci",
				"-settled-by", "owner", "-outcome", "check_passed", "-limit", "7", "-offset", "3"},
			want: dispatch.Filter{Repo: "acme/app", CaseID: "shared_failure|acme/app|ci",
				SettledBy: dispatch.SettledByOwner, Outcome: dispatch.OutcomeCheckPassed, Limit: 7, Offset: 3},
		},
		{
			name: "whitespace around match terms is trimmed",
			args: []string{"-repo", "  acme/app  "},
			want: dispatch.Filter{Repo: "acme/app", Limit: decisionsDefaultLimit},
		},
		{
			name: "absolute bounds",
			args: []string{"-since", "2026-01-02", "-until", "2026-01-03T04:05:06Z"},
			want: dispatch.Filter{
				Since: ptrTime(time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)),
				Until: ptrTime(time.Date(2026, 1, 3, 4, 5, 6, 0, time.UTC)),
				Limit: decisionsDefaultLimit,
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &decisionFilterHub{Fake: &hubtest.Fake{}}
			code, _, errOut := decisions(t, append(lanHub(t, h), tc.args...)...)
			if code != 0 {
				t.Fatalf("code = %d, want 0: %s", code, errOut)
			}
			if got := h.filter(); !sameFilter(got, tc.want) {
				t.Errorf("filter = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestRunDecisions_DurationBoundsCountBackFromNow(t *testing.T) {
	h := &decisionFilterHub{Fake: &hubtest.Fake{}}
	before := time.Now()
	code, _, errOut := decisions(t, append(lanHub(t, h), "-since", "7d", "-until", "24h")...)
	after := time.Now()
	if code != 0 {
		t.Fatalf("code = %d, want 0: %s", code, errOut)
	}
	f := h.filter()
	if f.Since == nil || f.Until == nil {
		t.Fatalf("bounds = %v, %v, want both set", f.Since, f.Until)
	}
	if lo, hi := before.Add(-7*24*time.Hour), after.Add(-7*24*time.Hour); f.Since.Before(lo) || f.Since.After(hi) {
		t.Errorf("since = %s, want it within [%s, %s]", f.Since, lo, hi)
	}
	if lo, hi := before.Add(-24*time.Hour), after.Add(-24*time.Hour); f.Until.Before(lo) || f.Until.After(hi) {
		t.Errorf("until = %s, want it within [%s, %s]", f.Until, lo, hi)
	}
}

func TestRunDecisions_TextPageMatchesTheContract(t *testing.T) {
	page, decidedAt, observedAt := decisionPageFixture()
	f := &hubtest.Fake{Decisions: page}
	code, out, errOut := decisions(t, lanHub(t, f)...)
	if code != 0 {
		t.Fatalf("code = %d, want 0: %s", code, errOut)
	}
	want := strings.Join([]string{
		fmt.Sprintf("%s shared_failure|acme/app|lint owner/approved link_fix#42 [check_passed]",
			decidedAt.Local().Format(decidedAtDisplay)),
		"repo=acme/app check=lint prs=42 on_base=true base_oid=abc123",
		"  brief: lint fails the same way on the fix and base",
		"  proposal: link the fix to PR 42 options=[link it escalate]",
		fmt.Sprintf("  outcome: check_passed %s", observedAt.Local().Format(decidedAtDisplay)),
		"",
		fmt.Sprintf("%s shared_failure|acme/lib|ci owner/rejected no decision [unknown]",
			decidedAt.Add(-2*24*time.Hour).Local().Format(decidedAtDisplay)),
		"repo=acme/lib check=ci prs=7,8 on_base=false",
		"  proposal: escalate to you options=[escalate]",
		"  outcome: unknown",
	}, "\n") + "\n"
	if out != want {
		t.Errorf("stdout =\n%s\nwant\n%s", out, want)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want empty: a clean page spills nothing", errOut)
	}
}

func TestRunDecisions_JSONPageCarriesTheEnvelope(t *testing.T) {
	page, _, observedAt := decisionPageFixture()
	f := &hubtest.Fake{Decisions: page}
	code, out, errOut := decisions(t, append(lanHub(t, f), "-json")...)
	if code != 0 {
		t.Fatalf("code = %d, want 0: %s", code, errOut)
	}
	var got decisionsView
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("unmarshal %q: %v", out, err)
	}
	if got.Total != 2 || len(got.Entries) != 2 {
		t.Fatalf("total = %d, entries = %d, want 2 and 2", got.Total, len(got.Entries))
	}
	first := got.Entries[0]
	if first.CaseID != "shared_failure|acme/app|lint" {
		t.Errorf("entries[0].case_id = %q, want the settled case", first.CaseID)
	}
	if first.Applied == nil || string(first.Applied.Kind) != string(dispatch.DecideLinkFix) || first.Applied.FixPR != 42 {
		t.Errorf("entries[0].applied = %+v, want a link_fix on PR 42", first.Applied)
	}
	if first.ObservedAt == nil || !first.ObservedAt.Equal(observedAt) {
		t.Errorf("entries[0].observed_at = %v, want %v", first.ObservedAt, observedAt)
	}
	if got.Entries[1].Applied != nil {
		t.Errorf("entries[1].applied = %+v, want nil — a rejection records no decision", got.Entries[1].Applied)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want empty: JSON mode carries the warnings in the envelope", errOut)
	}
}

func TestRunDecisions_EmptyPage(t *testing.T) {
	t.Run("text says so on stderr", func(t *testing.T) {
		f := &hubtest.Fake{}
		code, out, errOut := decisions(t, lanHub(t, f)...)
		if code != 0 || out != "" {
			t.Fatalf("code = %d, stdout %q, want 0 and empty", code, out)
		}
		if errOut != "no decisions matched\n" {
			t.Errorf("stderr = %q, want the no-match line", errOut)
		}
	})
	t.Run("json is an empty envelope", func(t *testing.T) {
		f := &hubtest.Fake{}
		code, out, errOut := decisions(t, append(lanHub(t, f), "-json")...)
		if code != 0 {
			t.Fatalf("code = %d, want 0: %s", code, errOut)
		}
		var got decisionsView
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("unmarshal %q: %v", out, err)
		}
		if got.Entries == nil || len(got.Entries) != 0 {
			t.Errorf("entries = %#v, want an empty slice, never null — quickstart's {\"entries\":[]}", got.Entries)
		}
		if got.Warnings == nil || len(got.Warnings) != 0 {
			t.Errorf("warnings = %#v, want an empty slice, never null", got.Warnings)
		}
		if got.Total != 0 {
			t.Errorf("total = %d, want 0", got.Total)
		}
	})
}

func TestRunDecisions_WarningsRideBothOutputs(t *testing.T) {
	warn := "decisions-log: skipping corrupt entry line 3: invalid decision log entry: id is empty"
	page, _, _ := decisionPageFixture()
	page.Warnings = []string{warn}
	t.Run("text prints them on stderr", func(t *testing.T) {
		f := &hubtest.Fake{Decisions: page}
		code, _, errOut := decisions(t, lanHub(t, f)...)
		if code != 0 {
			t.Fatalf("code = %d, want 0: %s", code, errOut)
		}
		if !strings.Contains(errOut, warn) {
			t.Errorf("stderr %q, want it to carry the warning", errOut)
		}
	})
	t.Run("json carries them in the envelope", func(t *testing.T) {
		f := &hubtest.Fake{Decisions: page}
		code, out, _ := decisions(t, append(lanHub(t, f), "-json")...)
		if code != 0 {
			t.Fatalf("code = %d, want 0", code)
		}
		var got decisionsView
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if len(got.Warnings) != 1 || got.Warnings[0] != warn {
			t.Errorf("warnings = %#v, want the corrupt-line warning", got.Warnings)
		}
	})
}

func TestRunDecisions_HubErrorExitsOne(t *testing.T) {
	f := &hubtest.Fake{Err: errors.New("boom")}
	code, _, errOut := decisions(t, append(lanHub(t, f), "-repo", "acme/app")...)
	if code != 1 {
		t.Fatalf("code = %d, want 1: %s", code, errOut)
	}
	if !strings.Contains(errOut, "boom") {
		t.Errorf("stderr %q, want it to mention the hub's error", errOut)
	}
}

// TestRunDecisions_RefusesBadFlagsBeforeTheDial needs no hub behind it:
// every case returns before dialHub, so the bounds hold even on a machine
// with no hub state.
func TestRunDecisions_RefusesBadFlagsBeforeTheDial(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"limit zero", []string{"-limit", "0"}, "-limit 0 is outside 1..1000"},
		{"limit past max", []string{"-limit", "1001"}, "-limit 1001 is outside 1..1000"},
		{"limit not a number", []string{"-limit", "abc"}, "invalid value"},
		{"negative offset", []string{"-offset", "-1"}, "-offset -1 is negative"},
		{"settled-by typo", []string{"-settled-by", "boss"}, "-settled-by boss is not owner, council or rule"},
		{"outcome typo", []string{"-outcome", "fixed"}, "-outcome fixed is not unknown or check_passed"},
		{"since garbage", []string{"-since", "yesterday"}, `-since "yesterday"`},
		{"since not whole days", []string{"-since", "1.5d"}, "want a whole number of days"},
		{"until garbage", []string{"-until", "never"}, `-until "never"`},
		{"positional argument", []string{"acme/app"}, "usage: gh-hud decisions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, _, errOut := decisions(t, tc.args...)
			if code != 2 {
				t.Fatalf("code = %d, want 2: %s", code, errOut)
			}
			if !strings.Contains(errOut, tc.want) {
				t.Errorf("stderr %q, want it to contain %q", errOut, tc.want)
			}
		})
	}
}

func TestParseDecisionBound(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		value   string
		want    time.Time // meaningful unless wantNil or wantErr
		wantNil bool
		wantErr bool
	}{
		{name: "empty names nil", value: "", wantNil: true},
		{name: "whole days", value: "7d", want: now.Add(-7 * 24 * time.Hour)},
		{name: "zero days is now", value: "0d", want: now},
		{name: "hours", value: "24h", want: now.Add(-24 * time.Hour)},
		{name: "compound duration", value: "1h30m", want: now.Add(-90 * time.Minute)},
		{name: "rfc3339", value: "2026-01-02T03:04:05Z", want: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
		{name: "rfc3339 with fraction", value: "2026-01-02T03:04:05.5Z", want: time.Date(2026, 1, 2, 3, 4, 5, 500000000, time.UTC)},
		{name: "rfc3339 with offset", value: "2026-01-02T05:04:05+02:00", want: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)},
		{name: "bare date is UTC midnight", value: "2026-01-02", want: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)},
		{name: "unitless", value: "7", wantErr: true},
		{name: "fractional days", value: "1.5d", wantErr: true},
		{name: "garbage", value: "yesterday", wantErr: true},
		{name: "bad date", value: "2026-13-45", wantErr: true},
		{name: "day count past its bound", value: "999999999999d", wantErr: true},
		{name: "day count over a century", value: "36600d", wantErr: true},
		{name: "negative days", value: "-7d", wantErr: true},
		{name: "negative duration", value: "-24h", wantErr: true},
		{name: "oversized value", value: strings.Repeat("7", 65), wantErr: true},
		{name: "overflowing digits", value: "99999999999999999999d", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseDecisionBound("-since", tc.value, now)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("parseDecisionBound(%q) = %v, want an error", tc.value, got)
				}
				if !strings.Contains(err.Error(), "-since") {
					t.Errorf("error %q, want it to name the flag", err)
				}
				if !errors.Is(err, dispatch.ErrBadFilter) {
					t.Errorf("error %q, want it wrapped in dispatch.ErrBadFilter so a caller maps it to INVALID_ARGUMENT, not a crash", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("parseDecisionBound(%q): %v", tc.value, err)
			}
			if tc.wantNil {
				if got != nil {
					t.Errorf("got %v, want nil", got)
				}
				return
			}
			if got == nil || !got.Equal(tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func ptrTime(t time.Time) *time.Time {
	return &t
}

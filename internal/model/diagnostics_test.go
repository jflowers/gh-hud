package model

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// A failed section renders one line naming the section and its error
// (FR-001), and feeds the compact cause (FR-005).
func TestFormatDiagnostics_FailedSection(t *testing.T) {
	got := FormatDiagnostics([]SectionError{{Section: "assigned-prs", Err: errors.New("rate limited")}}, nil)
	if len(got.Lines) != 1 || got.Lines[0] != `refresh section "assigned-prs" failed: rate limited` {
		t.Errorf("lines = %q", got.Lines)
	}
	if got.Cause != " (refresh: assigned-prs failed)" {
		t.Errorf("cause = %q", got.Cause)
	}
}

// A cut-short section renders one line naming the section, its shown
// count and its total (FR-002), and feeds the compact cause.
func TestFormatDiagnostics_CutShortSection(t *testing.T) {
	got := FormatDiagnostics(nil, []SectionCut{{Section: "queue-sweep", Shown: 50, Total: 87}})
	if len(got.Lines) != 1 || got.Lines[0] != `refresh section "queue-sweep" cut short: shown 50 total 87` {
		t.Errorf("lines = %q", got.Lines)
	}
	if got.Cause != " (refresh: queue-sweep cut short 50/87)" {
		t.Errorf("cause = %q", got.Cause)
	}
}

// Both shapes come from one call (design D6): failed sections render
// before cut-short ones, and the cause joins them with FR-005's exact
// wording.
func TestFormatDiagnostics_BothSections(t *testing.T) {
	got := FormatDiagnostics(
		[]SectionError{{Section: "assigned-prs", Err: errors.New("rate limited")}},
		[]SectionCut{{Section: "queue-sweep", Shown: 50, Total: 87}})
	if len(got.Lines) != 2 ||
		got.Lines[0] != `refresh section "assigned-prs" failed: rate limited` ||
		got.Lines[1] != `refresh section "queue-sweep" cut short: shown 50 total 87` {
		t.Errorf("lines = %q", got.Lines)
	}
	if got.Cause != " (refresh: assigned-prs failed, queue-sweep cut short 50/87)" {
		t.Errorf("cause = %q", got.Cause)
	}
}

// Every failure in one fetch gets its line (FR-001's two-failure
// scenario), each naming its own section and error.
func TestFormatDiagnostics_TwoFailuresBothRender(t *testing.T) {
	got := FormatDiagnostics([]SectionError{
		{Section: "user", Err: errors.New("token expired")},
		{Section: "my-prs", Err: errors.New("HTTP 502")},
	}, nil)
	if len(got.Lines) != 2 ||
		got.Lines[0] != `refresh section "user" failed: token expired` ||
		got.Lines[1] != `refresh section "my-prs" failed: HTTP 502` {
		t.Errorf("lines = %q", got.Lines)
	}
	if got.Cause != " (refresh: user failed, my-prs failed)" {
		t.Errorf("cause = %q", got.Cause)
	}
}

// A complete refresh renders nothing at all, in either shape: empty
// slices MUST NOT log (FR-001, FR-002), and no cause may be invented
// (FR-005).
func TestFormatDiagnostics_EmptyEmitsNothing(t *testing.T) {
	for _, errs := range [][]SectionError{nil, {}} {
		for _, cuts := range [][]SectionCut{nil, {}} {
			got := FormatDiagnostics(errs, cuts)
			if len(got.Lines) != 0 || got.Cause != "" {
				t.Errorf("FormatDiagnostics(%#v, %#v) = %+v, want nothing", errs, cuts, got)
			}
		}
	}
}

// A line break in the error text can't forge a second log line, and a
// broken section name is defused the same way: control characters become
// spaces before the text is interpolated (FR-001).
func TestFormatDiagnostics_LineBreaksBecomeSpaces(t *testing.T) {
	got := FormatDiagnostics([]SectionError{{Section: "assigned-prs", Err: errors.New("rate\nlimited\x07now")}}, nil)
	if len(got.Lines) != 1 || got.Lines[0] != `refresh section "assigned-prs" failed: rate limited now` {
		t.Errorf("lines = %q", got.Lines)
	}
	got = FormatDiagnostics([]SectionError{{Section: "my\nprs", Err: errors.New("boom")}}, nil)
	if len(got.Lines) != 1 || got.Lines[0] != `refresh section "my prs" failed: boom` {
		t.Errorf("lines = %q", got.Lines)
	}
}

// External text over the cap is cut at a rune boundary and marked, so
// one huge error can't flood the journal and the cut stays visible
// (FR-001) — in the line, in the quoted section name, and in the cause.
func TestFormatDiagnostics_TruncatesAtCap(t *testing.T) {
	// The "x" offsets the two-byte run so a cut at exactly the byte cap
	// would split the α straddling it; the cut must back off to whole
	// runes.
	oversized := "x" + strings.Repeat("α", 600)
	got := FormatDiagnostics([]SectionError{{Section: "assigned-prs", Err: errors.New(oversized)}}, nil)
	if len(got.Lines) != 1 {
		t.Fatalf("lines = %q", got.Lines)
	}
	text := strings.TrimPrefix(got.Lines[0], `refresh section "assigned-prs" failed: `)
	if !strings.HasSuffix(text, truncationMark) {
		t.Fatalf("truncated error text lacks the marker: %q…", text[:40])
	}
	body := strings.TrimSuffix(text, truncationMark)
	if !utf8.ValidString(body) {
		t.Errorf("the cut split a rune: %q", body)
	}
	if len(body) > maxLogText {
		t.Errorf("body is %d bytes, want at most %d", len(body), maxLogText)
	}
	if len(body) < maxLogText-3 {
		t.Errorf("body is %d bytes, want the cap minus at most one rune", len(body))
	}
	if !strings.HasPrefix(body, "xαα") {
		t.Errorf("body lost its head: %q", body)
	}

	big := FormatDiagnostics([]SectionError{{Section: strings.Repeat("s", 600), Err: errors.New("boom")}}, nil)
	wantLine := `refresh section "` + strings.Repeat("s", maxLogText) + truncationMark + `" failed: boom`
	if len(big.Lines) != 1 || big.Lines[0] != wantLine {
		t.Errorf("lines = %q, want %q", big.Lines, wantLine)
	}
	if wantCause := " (refresh: " + strings.Repeat("s", maxLogText) + truncationMark + " failed)"; big.Cause != wantCause {
		t.Errorf("cause = %q, want %q", big.Cause, wantCause)
	}
}

// A SectionError carrying no error still renders instead of panicking:
// the fetch records sections it couldn't read, whatever they carry.
func TestFormatDiagnostics_NilErrorRenders(t *testing.T) {
	got := FormatDiagnostics([]SectionError{{Section: "user"}}, nil)
	if len(got.Lines) != 1 || got.Lines[0] != `refresh section "user" failed: <nil>` {
		t.Errorf("lines = %q", got.Lines)
	}
	if got.Cause != " (refresh: user failed)" {
		t.Errorf("cause = %q", got.Cause)
	}
}

// Unicode separators and bidi controls are as hostile as ASCII controls
// in a journal — U+2028/U+2029 render as line breaks, the bidi overrides
// as visual spoofs — so LogSafeText neutralizes each the way it has
// always treated a control character: one becomes one space, and the
// text stays a single line (#902 review hardening).
func TestLogSafeText_UnicodeSeparatorsAndBidiBecomeSpaces(t *testing.T) {
	for _, tc := range []struct{ name, in, want string }{
		{"line separator", "rate\u2028limited", "rate limited"},
		{"paragraph separator", "rate\u2029limited", "rate limited"},
		{"arabic letter mark", "rate\u061climited", "rate limited"},
		{"left-to-right mark", "rate\u200elimited", "rate limited"},
		{"right-to-left mark", "rate\u200flimited", "rate limited"},
		{"right-to-left override and pop", "rate\u202e dlrow\u202c", "rate  dlrow "},
		{"left-to-right isolate and pop", "rate\u2066 dlrow\u2069", "rate  dlrow "},
		{"mixed with ASCII controls", "rate\n\u2028limited\r\u202e", "rate  limited  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := LogSafeText(tc.in); got != tc.want {
				t.Errorf("LogSafeText(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

// Section names and error text carrying U+2028/U+2029 and a bidi
// override render as one single-line entry with the hostile runes spaced
// (FR-001): the journal sees one line per failed section, reading the
// way it was written, and the cause says the same.
func TestFormatDiagnostics_UnicodeHostilityStaysOneLine(t *testing.T) {
	got := FormatDiagnostics([]SectionError{{
		Section: "assigned\u2028prs",
		Err:     errors.New("rate\u2029limited \u202edlrow"),
	}}, nil)
	want := `refresh section "assigned prs" failed: rate limited  dlrow`
	if len(got.Lines) != 1 || got.Lines[0] != want {
		t.Errorf("lines = %q, want exactly one line %q", got.Lines, want)
	}
	if strings.Contains(got.Lines[0], "\n") || strings.ContainsAny(got.Lines[0], "\u2028\u2029\u202e") {
		t.Errorf("line %q still carries a hostile rune", got.Lines[0])
	}
	if wantCause := " (refresh: assigned prs failed)"; got.Cause != wantCause {
		t.Errorf("cause = %q, want %q", got.Cause, wantCause)
	}
}

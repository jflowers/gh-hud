package model

// Rendering one refresh's diagnostics for the logs
// (log-queued-item-missing-from-refresh): the hub's per-section fetch
// lines and the dispatcher's queued-missing cause suffix both come from
// here, so the wording cannot drift between them (design D6).

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// maxLogText caps one piece of external text in a diagnostics line at 512
// bytes (FR-001): section names and error text come from GitHub responses,
// and one huge error must not flood the journal. Text over the cap is cut
// at the last rune boundary within it; the marker that follows rides
// outside the cap.
const maxLogText = 512

// truncationMark ends text cut at maxLogText, so a reader can tell gh-hud
// shortened it: the source's own ellipsis can't be mistaken for the cut.
const truncationMark = "…[truncated]"

// LogSafeText readies one piece of external text for a log line: the
// runes logUnsafeRune rejects — control characters, line breaks, and the
// bidi controls that bend how text reads — become spaces, the hub's
// logSafe pattern (internal/hub/release.go), extended to the Unicode
// hostility GitHub error text can carry and restated here because model
// cannot import hub (hub imports model) — then anything over maxLogText
// bytes is cut at a rune boundary and marked. Sanitizing before capping
// keeps the result single-line and bounded even when strings.Map widens
// invalid bytes to replacement runes. FormatDiagnostics uses it for
// section names and error text, and the dispatcher for the task and ref
// of its queued-missing line (FR-001, FR-003): one definition, so the
// single-line rule cannot drift between callers.
func LogSafeText(s string) string {
	clean := strings.Map(func(r rune) rune {
		if logUnsafeRune(r) {
			return ' '
		}
		return r
	}, s)
	if len(clean) <= maxLogText {
		return clean
	}
	cut := maxLogText
	for cut > 0 && !utf8.RuneStart(clean[cut]) {
		cut--
	}
	return clean[:cut] + truncationMark
}

// logUnsafeRune reports whether r must not reach a log line verbatim:
// the C0 controls and DEL the hub's logSafe pattern always filtered,
// plus the Unicode characters that break a line or spoof its reading —
// the U+2028/U+2029 line and paragraph separators, and the bidi
// controls (U+061C, U+200E/U+200F, U+202A–U+202E, U+2066–U+2069).
// Error text from GitHub can carry any of them; in a journal the
// separators render as line breaks and the overrides as visual spoofs,
// so each goes the way of an ASCII control: replaced with a space.
func logUnsafeRune(r rune) bool {
	switch {
	case r < 0x20 || r == 0x7f: // C0 controls and DEL
		return true
	case r == 0x2028 || r == 0x2029: // line and paragraph separators
		return true
	case r == 0x061c: // Arabic letter mark
		return true
	case r >= 0x200e && r <= 0x200f: // left-to-right and right-to-left marks
		return true
	case r >= 0x202a && r <= 0x202e: // embeddings, overrides, pop
		return true
	case r >= 0x2066 && r <= 0x2069: // isolates and their pop
		return true
	}
	return false
}

// RenderedDiagnostics is one refresh's diagnostics as log text, in every
// form gh-hud writes (design D6): Lines for the hub's fetch log, Cause for
// the dispatcher's queued-missing line.
type RenderedDiagnostics struct {
	// Lines is one log line per failed section and per cut-short section
	// (FR-001, FR-002), failed sections first then cut-short ones, each
	// logged once per fetch. Empty when the refresh was complete — an
	// empty log is the success story.
	Lines []string
	// Cause is the compact refresh context a queued-missing line appends
	// (FR-005), " (refresh: assigned-prs failed, queue-sweep cut short
	// 50/87)": the last fetch's correlational context at transition time,
	// never a per-item causal proof, with its leading space so a caller
	// appends it verbatim. Empty when the refresh was complete, so no
	// caller can append a cause that wasn't there.
	Cause string
}

// FormatDiagnostics renders errs (the sections whose fetch failed) and
// cutShort (the sections that showed fewer items than they matched) into
// the hub's per-section log lines and the dispatcher's compact cause
// suffix, from one renderer so the wording cannot drift between the two
// (design D6). Section names and error text are external data: each is
// made single-line and capped at maxLogText bytes with a visible marker
// before it reaches the rendered text (FR-001). Empty inputs render
// empty — no lines, no cause.
func FormatDiagnostics(errs []SectionError, cutShort []SectionCut) RenderedDiagnostics {
	var out RenderedDiagnostics
	var parts []string
	for _, e := range errs {
		section := LogSafeText(e.Section)
		out.Lines = append(out.Lines, fmt.Sprintf("refresh section %q failed: %s", section, LogSafeText(fmt.Sprintf("%v", e.Err))))
		parts = append(parts, section+" failed")
	}
	for _, c := range cutShort {
		section := LogSafeText(c.Section)
		out.Lines = append(out.Lines, fmt.Sprintf("refresh section %q cut short: shown %d total %d", section, c.Shown, c.Total))
		parts = append(parts, fmt.Sprintf("%s cut short %d/%d", section, c.Shown, c.Total))
	}
	if len(parts) > 0 {
		out.Cause = " (refresh: " + strings.Join(parts, ", ") + ")"
	}
	return out
}

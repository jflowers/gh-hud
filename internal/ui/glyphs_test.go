package ui

import (
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

// These tests each call one function and assert on its result with a
// comparison, the form gaze maps to a function's contract.

func TestReasonColor(t *testing.T) {
	cases := map[string]lipgloss.Color{
		"mention": cMagenta, "team": cMagenta, "review": cYellow, "ci": cRed,
		"security": cRed, "comment": cCyan, "subscribed": cComment,
	}
	for r, want := range cases {
		got := reasonColor(r)
		if got != want {
			t.Errorf("reasonColor(%q) = %v, want %v", r, got, want)
		}
	}
}

func TestReviewGlyph(t *testing.T) {
	cases := []struct {
		in    string
		glyph string
		color lipgloss.Color
	}{
		{"✅", "✓", cGreen}, {"❌", "✗", cRed}, {"‼️", "!", cRed},
		{"❗", "!", cOrange}, {"🟡", "●", cYellow}, {"", " ", cDim},
	}
	for _, c := range cases {
		glyph, color := reviewGlyph(c.in)
		if glyph != c.glyph {
			t.Errorf("reviewGlyph(%q) glyph = %q, want %q", c.in, glyph, c.glyph)
		}
		if color != c.color {
			t.Errorf("reviewGlyph(%q) color = %v, want %v", c.in, color, c.color)
		}
	}
}

func TestDriftGlyph(t *testing.T) {
	cases := []struct {
		name  string
		d     toolkit.Drift
		glyph string
		color lipgloss.Color
	}{
		{"fixing", toolkit.Drift{Fixing: true, Status: toolkit.DriftFound}, "●", cTeal},
		{"fix open", toolkit.Drift{Fix: "acme/app#3", Status: toolkit.DriftFailed}, "●", cTeal},
		{"matches", toolkit.Drift{Status: toolkit.DriftNone}, "✓", cGreen},
		{"failed", toolkit.Drift{Status: toolkit.DriftFailed}, "✗", cRed},
		{"fix failed", toolkit.Drift{Status: toolkit.DriftFound, FixErr: "boom", Files: []string{"a"}}, "✗", cRed},
		{"drifted", toolkit.Drift{Status: toolkit.DriftFound, Files: []string{"a"}}, "≠", cYellow},
		{"missed rollout only", toolkit.Drift{Status: toolkit.DriftFound}, "~", cComment},
		{"unknown", toolkit.Drift{}, "·", cDim},
	}
	for _, c := range cases {
		glyph, color := driftGlyph(c.d)
		if glyph != c.glyph {
			t.Errorf("%s: glyph = %q, want %q", c.name, glyph, c.glyph)
		}
		if color != c.color {
			t.Errorf("%s: color = %v, want %v", c.name, color, c.color)
		}
	}
}

func TestPlanItemURL(t *testing.T) {
	cases := []struct {
		name string
		row  dispatch.PlanRow
		want string
	}{
		{"its URL", dispatch.PlanRow{Item: model.Item{URL: "https://x/1", Repo: "acme/app", Num: 1}}, "https://x/1"},
		{"built from the ref", dispatch.PlanRow{Item: model.Item{Repo: "acme/app", Num: 7}}, "https://github.com/acme/app/issues/7"},
		{"no number", dispatch.PlanRow{Item: model.Item{Repo: "acme/app"}}, ""},
		{"no repo", dispatch.PlanRow{Item: model.Item{Num: 7}}, ""},
	}
	for _, c := range cases {
		got := planItemURL(c.row)
		if got != c.want {
			t.Errorf("%s: planItemURL = %q, want %q", c.name, got, c.want)
		}
	}
}

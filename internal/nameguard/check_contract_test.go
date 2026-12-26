package nameguard

import (
	"errors"
	"testing"
)

// Check refuses a guarded repo's text that names the tool, and passes
// everything else. The comparisons are the form gaze maps to Check's
// contract.
func TestCheckRefusesOnlyGuardedNamedText(t *testing.T) {
	err := Check("unbound-force/website", "fine", "made by GH_HUD")
	if errors.Is(err, ErrNamed) != true {
		t.Errorf("guarded repo, named: err = %v, want ErrNamed", err)
	}
	clean := Check("zero-dot-force/bump-bot", "fine", "also fine")
	if clean != nil {
		t.Errorf("guarded repo, clean: err = %v, want nil", clean)
	}
	own := Check("jflowers/gh-hud", "made by gh-hud")
	if own != nil {
		t.Errorf("unguarded repo: err = %v, want nil", own)
	}
}

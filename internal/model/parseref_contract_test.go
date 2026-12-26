package model

import (
	"errors"
	"testing"
)

// ParseItemRef reads owner/repo#N and GitHub issue and PR URLs, asserted
// on all three results with comparisons, the form gaze maps to a
// function's contract.
func TestParseItemRefResults(t *testing.T) {
	cases := []struct {
		in   string
		repo string
		num  int
		bad  bool
	}{
		{"acme/app#12", "acme/app", 12, false},
		{"  acme/app#12 ", "acme/app", 12, false},
		{"https://github.com/acme/app/pull/7", "acme/app", 7, false},
		{"github.com/acme/app/issues/8/", "acme/app", 8, false},
		{"https://www.github.com/acme/app/issues/9#issuecomment-1", "acme/app", 9, false},
		{"https://gitlab.com/acme/app/issues/9", "", 0, true},
		{"https://github.com/acme/app/commits/9", "", 0, true},
		{"https://github.com/acme/app/pull/zero", "", 0, true},
		{"https://github.com/acme/app/pull/0", "", 0, true},
		{"https://github.com/acme/app", "", 0, true},
		{"not a ref", "", 0, true},
	}
	for _, c := range cases {
		repo, num, err := ParseItemRef(c.in)
		if repo != c.repo {
			t.Errorf("%q: repo = %q, want %q", c.in, repo, c.repo)
		}
		if num != c.num {
			t.Errorf("%q: num = %d, want %d", c.in, num, c.num)
		}
		if errors.Is(err, ErrBadRef) != c.bad {
			t.Errorf("%q: err = %v, want bad ref %v", c.in, err, c.bad)
		}
	}
}

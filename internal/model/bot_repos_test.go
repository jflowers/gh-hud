package model

import "testing"

func TestInBotOrgRepos(t *testing.T) {
	t.Cleanup(func() { SetBotRepos(nil) })
	SetBotRepos([]string{"jflowers/Get-Out"})
	for _, c := range []struct {
		repo string
		want bool
	}{
		{"unbound-force/dewey", true},
		{"Zero-Dot-Force/vibe-check", true},
		{"jflowers/get-out", true}, // names ignore case
		{"jflowers/gh-hud", false},
		{"get-out", false},
		{"", false},
	} {
		if got := (Item{Repo: c.repo}).InBotOrg(); got != c.want {
			t.Errorf("InBotOrg(%q) = %v, want %v", c.repo, got, c.want)
		}
	}
	SetBotRepos(nil)
	if (Item{Repo: "jflowers/get-out"}).InBotOrg() {
		t.Error("InBotOrg after SetBotRepos(nil) still covers jflowers/get-out")
	}
}

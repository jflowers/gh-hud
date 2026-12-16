package nameguard

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGuarded(t *testing.T) {
	for repo, want := range map[string]bool{
		"unbound-force/website":   true,
		"Unbound-Force/dewey":     true,
		"zero-dot-force/anything": true,
		"zero-dot-force":          true,
		"jflowers/gh-hud":         false,
		"fullsend-ai/fullsend":    false,
		"":                        false,
	} {
		if got := Guarded(repo); got != want {
			t.Errorf("Guarded(%q) = %v, want %v", repo, got, want)
		}
	}
}

func TestPatternSpellings(t *testing.T) {
	for _, s := range []string{"gh-hud", "GH-HUD", "gh_hud", "gh hud", "ghhud", "Posted by Gh-Hud."} {
		if !Names(s) {
			t.Errorf("Names(%q) = false", s)
		}
	}
	for _, s := range []string{"github", "gh hu d", "the dispatcher", "hud"} {
		if Names(s) {
			t.Errorf("Names(%q) = true", s)
		}
	}
}

func TestCheck(t *testing.T) {
	if err := Check("unbound-force/website", "fine", "made by gh-hud"); !errors.Is(err, ErrNamed) {
		t.Fatalf("guarded repo, named: err = %v, want ErrNamed", err)
	}
	if err := Check("unbound-force/website", "fine", "also fine"); err != nil {
		t.Fatalf("guarded repo, clean: err = %v", err)
	}
	if err := Check("jflowers/gh-hud", "made by gh-hud"); err != nil {
		t.Fatalf("own repo: err = %v, want nil", err)
	}
}

func TestScrub(t *testing.T) {
	in := "See https://github.com/jflowers/gh-hud/issues/12 and jflowers/gh-hud#40; gh-hud's queue and GHHUD."
	got := Scrub(in)
	if Names(got) || strings.Contains(got, "jflowers/") {
		t.Fatalf("Scrub left a mention: %q", got)
	}
	want := "See the dispatcher and the dispatcher; the dispatcher's queue and the dispatcher."
	if got != want {
		t.Fatalf("Scrub = %q, want %q", got, want)
	}
}

// TestScrubPerl runs the shell-side rewrite and checks it agrees with
// Scrub and renames a file whose name carries the tool's name.
func TestScrubPerl(t *testing.T) {
	perl, err := exec.LookPath("perl")
	if err != nil {
		t.Skip("no perl")
	}
	dir := t.TempDir()
	body := "Use jflowers/gh-hud#40 via gh-hud; see https://github.com/jflowers/gh-hud/pull/3.\n"
	if err := os.WriteFile(filepath.Join(dir, "gh-hud-dispatch-1.md"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "clean.md"), []byte("nothing here\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(perl, "-e", ScrubPerl)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("gh-hud-dispatch-1.md\x00clean.md\x00")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("perl: %v", err)
	}
	if got := string(out); got != "dispatcher-dispatch-1.md\x00clean.md\x00" {
		t.Fatalf("paths = %q", got)
	}
	b, err := os.ReadFile(filepath.Join(dir, "dispatcher-dispatch-1.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != Scrub(body) {
		t.Fatalf("perl wrote %q, Scrub says %q", b, Scrub(body))
	}
	if strings.Contains(ScrubPerl, "'") {
		t.Fatal("ScrubPerl holds a single quote")
	}
}

// TestScrubPerl_RefusesSymlinks: the rewrite never follows a link out of
// the learnings directory. A symlink in the list refuses the run, and a
// target whose content matches the pattern (the write fires only on
// content change) stays untouched.
func TestScrubPerl_RefusesSymlinks(t *testing.T) {
	perl, err := exec.LookPath("perl")
	if err != nil {
		t.Skip("no perl")
	}
	dir := t.TempDir()
	outside := filepath.Join(dir, "outside.md")
	if err := os.WriteFile(outside, []byte("made by gh-hud\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "link.md")); err != nil {
		t.Skip(err) // a platform without symlinks never follows one either
	}
	cmd := exec.Command(perl, "-e", ScrubPerl)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("link.md\x00")
	if out, err := cmd.Output(); err == nil {
		t.Fatalf("perl accepted a symlink: output %q", out)
	}
	b, err := os.ReadFile(outside)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != "made by gh-hud\n" {
		t.Fatalf("target rewritten through the link: %q", b)
	}
}

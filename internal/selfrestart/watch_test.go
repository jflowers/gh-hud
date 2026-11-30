package selfrestart

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWatch(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir()) // macOS: /var -> /private/var
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "gh-hud")
	if err := os.WriteFile(bin, []byte("v1"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	fi, err := os.Stat(bin)
	if err != nil {
		t.Fatal(err)
	}
	w := &Watch{exe: bin, size: fi.Size(), modTime: fi.ModTime(), ok: true}
	if got := changedWhat(w); got != "" {
		t.Errorf("unchanged binary: changed() = %q, want empty", got)
	}

	// Replaced in place (go install, a mise upgrade).
	if err := os.WriteFile(bin, []byte("v2-longer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := changedWhat(w); !strings.Contains(got, "was replaced") {
		t.Errorf("replaced binary: changed() = %q, want replaced", got)
	}

	// Another gh-hud now first on PATH.
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, "gh-hud"), []byte("v3"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", other+string(os.PathListSeparator)+dir)
	w.size, w.modTime = int64(len("v2-longer")), time.Time{}
	if got := changedWhat(w); !strings.Contains(got, "on PATH is now") {
		t.Errorf("other binary on PATH: changed() = %q, want PATH change", got)
	}

	// No start-time stat: stay quiet.
	if got := changedWhat(&Watch{}); got != "" {
		t.Errorf("unknown start binary: changed() = %q, want empty", got)
	}
}

func changedWhat(w *Watch) string {
	what, _ := w.Changed()
	return what
}

// The hub as a mise-activated shell started it: the running version's
// mise install dir is on its PATH for good, and mise keeps that version
// after the pin moves on. Only mise's own answer shows the new release.
func TestWatchMisePin(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	install := func(v string) string {
		dir := filepath.Join(root, "mise", "installs", "go-github-com-jflowers-gh-hud-cmd-gh-hud", v, "bin")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		bin := filepath.Join(dir, "gh-hud")
		if err := os.WriteFile(bin, []byte(v), 0o755); err != nil {
			t.Fatal(err)
		}
		return bin
	}
	running, next := install("0.3.29"), install("0.3.30")
	if !miseInstall(running) || miseInstall(filepath.Join(root, "go", "bin", "gh-hud")) {
		t.Fatal("miseInstall misreads the install paths")
	}
	t.Setenv("PATH", filepath.Dir(running))
	fi, err := os.Stat(running)
	if err != nil {
		t.Fatal(err)
	}
	pinned := running
	w := &Watch{exe: running, size: fi.Size(), modTime: fi.ModTime(), ok: true, pinned: func() string { return pinned }}
	if got := changedWhat(w); got != "" {
		t.Errorf("pin unchanged: changed() = %q, want empty", got)
	}

	pinned = next
	what, path := w.Changed()
	if !strings.Contains(what, "mise now pins") || path != next {
		t.Errorf("pin moved on: changed() = %q %q, want mise pin %s", what, path, next)
	}
	if got := Recheck(t.Context(), Options{Watch: w, Verify: func(context.Context, string) error { return nil }}, next); got != next {
		t.Errorf("Recheck = %q, want %q", got, next)
	}
	if fb := w.Fallbacks("/nowhere"); len(fb) != 2 || fb[0] != next || fb[1] != running {
		// The pin first, then PATH's gh-hud (the running one here).
		t.Errorf("Fallbacks = %q", fb)
	}

	// A pin whose install isn't there (yet), or mise not answering: quiet.
	pinned = filepath.Join(root, "mise", "installs", "x", "9.9.9", "bin", "gh-hud")
	if got := changedWhat(w); got != "" {
		t.Errorf("missing pinned install: changed() = %q, want empty", got)
	}
	pinned = ""
	if got := changedWhat(w); got != "" {
		t.Errorf("mise silent: changed() = %q, want empty", got)
	}

	// After restarting into the pin, PATH still has the old version's
	// install dir first. The pin decides: no restart back into the old
	// one, which made the hub trade versions every minute.
	fi, err = os.Stat(next)
	if err != nil {
		t.Fatal(err)
	}
	pinned = next
	w2 := &Watch{exe: next, size: fi.Size(), modTime: fi.ModTime(), ok: true, pinned: func() string { return pinned }}
	if got := changedWhat(w2); got != "" {
		t.Errorf("running the pin, old version on PATH: changed() = %q, want empty", got)
	}
	if err := os.WriteFile(next, []byte("0.3.30-rebuilt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if what, path := w2.Changed(); !strings.Contains(what, "was replaced") || path != next {
		t.Errorf("pinned binary replaced: changed() = %q %q", what, path)
	}
	// mise silent: PATH decides as before.
	pinned = ""
	if what, path := w2.Changed(); !strings.Contains(what, "on PATH") || path != running {
		t.Errorf("mise silent, other gh-hud on PATH: changed() = %q %q", what, path)
	}
}

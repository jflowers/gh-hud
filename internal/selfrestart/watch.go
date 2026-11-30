// Package selfrestart lets gh-hud serve notice that its binary was replaced
// (go install, a fleet apply) and restart into the new one in place.
package selfrestart

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Watch notes the running gh-hud binary at start so the hub can tell
// whether a different one has been installed since. A dotfiles rollout
// that only bumps tools the agents run (dewey, opencode) leaves gh-hud
// alone, and a restart then would be for nothing.
type Watch struct {
	exe     string    // resolved path of the running binary
	size    int64     // its size at start
	modTime time.Time // its mtime at start
	ok      bool      // the start stat worked
	// pinned is the gh-hud mise pins now ("" when unknown). Set when the
	// running binary is a mise install, see New.
	pinned func() string
}

// New notes the running binary.
func New() *Watch {
	w := &Watch{}
	exe, err := os.Executable()
	if err != nil {
		return w
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	fi, err := os.Stat(exe)
	if err != nil {
		return w
	}
	w.exe, w.size, w.modTime, w.ok = exe, fi.Size(), fi.ModTime(), true
	if miseInstall(exe) {
		w.pinned = misePinned
	}
	return w
}

// miseInstall reports whether exe is one of mise's installs
// (…/mise/installs/<tool>/<version>/…).
func miseInstall(exe string) bool {
	sep := string(filepath.Separator)
	return strings.Contains(exe, sep+"mise"+sep+"installs"+sep)
}

// misePinned is the gh-hud mise resolves now from the global config, ""
// when it can't tell. A hub started from a mise-activated shell has that
// version's install dir on its PATH for good, and mise keeps the old
// version after a pin bump, so PATH alone never shows the new release.
func misePinned() string {
	mise, err := exec.LookPath("mise")
	if err != nil {
		for _, p := range []string{"/opt/homebrew/bin/mise", "/usr/local/bin/mise", "/usr/bin/mise"} {
			if _, err := os.Stat(p); err == nil {
				mise = p
				break
			}
		}
	}
	if mise == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, mise, "which", "gh-hud")
	cmd.Dir, _ = os.UserHomeDir() // the global pin, not a checkout's mise.toml
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	p := strings.TrimSpace(string(out))
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	return p
}

// pin is the gh-hud mise pins now when it differs from the running one
// and exists, else "".
func (w *Watch) pin() string {
	if w.pinned == nil {
		return ""
	}
	p := w.pinned()
	if p == "" || p == w.exe {
		return ""
	}
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

// Changed reports how the gh-hud a fresh start would run differs from the
// running one (another version pinned in mise when the running one is a
// mise install, else another binary first on PATH, or the running
// binary's file replaced since start) and that binary's path. "" means no
// restart is needed, or there is no way to tell (then it stays quiet
// rather than guess).
//
// When mise answers, its pin decides and PATH is not consulted: a hub
// started from a mise-activated shell keeps the version it started with
// on its PATH for good, so after restarting into a newer pin, PATH would
// name the old install as "changed" and the two would trade places every
// minute.
func (w *Watch) Changed() (what, path string) {
	if !w.ok {
		return "", ""
	}
	if w.pinned != nil {
		if p := w.pinned(); p != "" {
			if p == w.exe {
				return w.replaced()
			}
			if _, err := os.Stat(p); err != nil {
				return "", "" // the pinned version isn't installed (yet)
			}
			return "mise now pins " + p, p
		}
	}
	path, err := exec.LookPath("gh-hud")
	if err != nil {
		path = w.exe
	} else if r, err := filepath.EvalSymlinks(path); err == nil {
		path = r
	}
	if path != w.exe {
		return "gh-hud on PATH is now " + path, path
	}
	return w.replaced()
}

// replaced reports whether the running binary's file changed since start.
func (w *Watch) replaced() (what, path string) {
	fi, err := os.Stat(w.exe)
	if err != nil {
		return "", ""
	}
	if fi.Size() != w.size || !fi.ModTime().Equal(w.modTime) {
		return "gh-hud at " + w.exe + " was replaced", w.exe
	}
	return "", ""
}

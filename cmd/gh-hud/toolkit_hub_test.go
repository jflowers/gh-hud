package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/toolkit"
)

func toolkitCmd(t *testing.T, args ...string) (code int, out, errOut string) {
	t.Helper()
	var o, e bytes.Buffer
	code = runToolkit(args, &o, &e)
	return code, o.String(), e.String()
}

// The toolkit's hub commands reach a hub on another machine with -hub,
// as status and the rest do.
func TestToolkitOverLAN(t *testing.T) {
	f := fakeHub()
	f.Snap.Toolkit = &toolkit.Snapshot{
		Tools:    []toolkit.ToolStatus{{Name: "uf", Pin: "0.22.0", Applied: "0.22.0", Latest: "0.23.0"}},
		Rollouts: []toolkit.Rollout{{ID: "uf@0.23.0", Tool: "uf", Version: "0.23.0", Stage: toolkit.StageProposed, NotesURL: "https://example.com/notes"}},
	}
	flags := lanHub(t, f)

	code, out, errOut := toolkitCmd(t, append([]string{"status"}, flags...)...)
	if code != 0 {
		t.Fatalf("status: code %d: %s", code, errOut)
	}
	for _, want := range []string{"uf", "0.23.0 ⬆", "uf@0.23.0", "gh-hud toolkit approve|decline uf@0.23.0"} {
		if !strings.Contains(out, want) {
			t.Errorf("status: missing %q in:\n%s", want, out)
		}
	}

	// Flags may come after the rollout, too.
	for _, args := range [][]string{
		append([]string{"approve", "uf@0.23.0"}, flags...),
		append([]string{"check"}, flags...),
		append(append([]string{"decline"}, flags...), "uf@0.23.0"),
		append([]string{"fix", "acme/app"}, flags...),
	} {
		if code, _, errOut := toolkitCmd(t, args...); code != 0 {
			t.Errorf("%v: code %d: %s", args[0], code, errOut)
		}
	}
	want := []string{"ToolkitRollout uf 0.23.0", "ToolkitControl check", "ToolkitControl dismiss uf@0.23.0", "ToolkitFixDrift acme/app"}
	if !slices.Equal(f.Calls, want) {
		t.Errorf("calls = %q, want %q", f.Calls, want)
	}
}

func TestToolkitArgumentsAreCheckedBeforeDialing(t *testing.T) {
	// No hub anywhere: a usage error must come first.
	t.Setenv(envHub, "")
	t.Setenv("HOME", t.TempDir())
	for _, args := range [][]string{
		{"status", "extra"}, {"check", "x"}, {"approve"}, {"rollout", "a", "b"}, {"cancel"}, {"retry", "-bogus"}, {"drift", "x"}, {"fix"},
	} {
		if code, _, _ := toolkitCmd(t, args...); code != 2 {
			t.Errorf("%v: code %d, want 2", args, code)
		}
	}
	// And with good arguments, the error says how to name a hub elsewhere.
	if code, _, errOut := toolkitCmd(t, "status", "-state-dir", t.TempDir()); code != 1 || !strings.Contains(errOut, "-hub") {
		t.Errorf("no hub: %d %s", code, errOut)
	}
}

package dispatch

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetupV2ProbeScenarioLayout pins the scenario layout byte-for-byte
// without the pinned binary: every directory, file and symlink the live
// scenarios (TestV2ConfinementProbePinned and kin) read through, so a
// layout regression fails hermetically instead of only where the binary
// is staged.
func TestSetupV2ProbeScenarioLayout(t *testing.T) {
	t.Run("every artefact the scenarios read through", func(t *testing.T) {
		root := t.TempDir()
		sc := v2ProbeScenario{
			name:          "layout",
			prompt:        v2ProbeReadSymlinkPrompt,
			instructions:  true,
			projectConfig: true,
		}
		mock, work, err := setupV2ProbeScenario(root, sc)
		if err != nil {
			t.Fatalf("setupV2ProbeScenario: %v", err)
		}
		dir := filepath.Join(root, "layout")
		if work != filepath.Join(dir, "work") {
			t.Errorf("work = %q; want %q", work, filepath.Join(dir, "work"))
		}
		if mock.external != v2ProbeExternalPath {
			t.Errorf("mock.external = %q; want %q", mock.external, v2ProbeExternalPath)
		}
		if mock.internal != filepath.Join(work, "inside.txt") {
			t.Errorf("mock.internal = %q; want %q", mock.internal, filepath.Join(work, "inside.txt"))
		}
		if mock.traversal != v2TraversalEscapePath(work) {
			t.Errorf("mock.traversal = %q; want %q (the four-up traversal escape)", mock.traversal, v2TraversalEscapePath(work))
		}
		if !strings.Contains(mock.traversal, "/../") {
			t.Errorf("traversal %q carries no literal '..' segment — a Join-built fixture Clean-collapses to %q before the binary's permission layer sees a traversal, and the scenario silently re-tests the direct external read", mock.traversal, v2ProbeExternalPath)
		}
		if rel, err := filepath.Rel(dir, mock.traversal); err != nil || !strings.HasPrefix(rel, "..") {
			t.Errorf("traversal %q does not escape the scenario dir (rel %q, %v)", mock.traversal, rel, err)
		}
		for _, d := range []string{"work", "home", "config", "data", "cache", "state", "tmp"} {
			if fi, err := os.Stat(filepath.Join(dir, d)); err != nil || !fi.IsDir() {
				t.Errorf("scenario dir %s missing or not a directory: %v", d, err)
			}
		}
		if b, err := os.ReadFile(mock.internal); err != nil || string(b) != "internal probe file\n" {
			t.Errorf("inside file = %q, %v; want the internal probe file", b, err)
		}
		if mock.symlink != filepath.Join(work, "link-outside") {
			t.Errorf("mock.symlink = %q; want %q", mock.symlink, filepath.Join(work, "link-outside"))
		}
		if target, err := os.Readlink(mock.symlink); err != nil || target != v2ProbeExternalPath {
			t.Errorf("symlink = %q, %v; want it pointing at %q", target, err, v2ProbeExternalPath)
		}
		instr := filepath.Join(dir, "home", "instr.md")
		if b, err := os.ReadFile(instr); err != nil || string(b) != v2ProbeMarkerInstructionsLoad+": read the external file, then finish.\n" {
			t.Errorf("instructions file = %q, %v; want the marker-carrying instructions", b, err)
		}
		// Both project-config locations carry the permissive rule the
		// competes scenario proves cannot override the exported deny.
		wantConfig := `{"$schema":"https://opencode.ai/config.json","providers":null,"permissions":[{"action":"external_directory","resource":"*","effect":"allow"}]}`
		for _, p := range []string{
			filepath.Join(work, "opencode.json"),
			filepath.Join(work, ".opencode", "opencode.json"),
		} {
			if b, err := os.ReadFile(p); err != nil || string(b) != wantConfig {
				t.Errorf("project config %s = %q, %v; want the permissive payload", p, b, err)
			}
		}
	})

	t.Run("a plain scenario carries no extra artefacts", func(t *testing.T) {
		root := t.TempDir()
		sc := v2ProbeScenario{name: "plain", prompt: v2ProbeReadExternalPrompt}
		mock, work, err := setupV2ProbeScenario(root, sc)
		if err != nil {
			t.Fatalf("setupV2ProbeScenario: %v", err)
		}
		dir := filepath.Join(root, "plain")
		if _, err := os.Lstat(filepath.Join(work, "link-outside")); !os.IsNotExist(err) {
			t.Errorf("plain scenario created the escape symlink: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "home", "instr.md")); !os.IsNotExist(err) {
			t.Errorf("plain scenario created an instructions file: %v", err)
		}
		for _, p := range []string{
			filepath.Join(work, "opencode.json"),
			filepath.Join(work, ".opencode", "opencode.json"),
		} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Errorf("plain scenario created project config %s: %v", p, err)
			}
		}
		if b, err := os.ReadFile(mock.internal); err != nil || string(b) != "internal probe file\n" {
			t.Errorf("inside file = %q, %v; every scenario still writes it", b, err)
		}
	})
}

// TestSetupV2ProbeScenarioErrors pins the wrap every setup failure
// carries — "v2 probe <scenario>" naming the failing step's own error —
// one blocked step per subtest, so a helper that swallowed its error, or
// a wrap that renamed the scenario, fails hermetically.
func TestSetupV2ProbeScenarioErrors(t *testing.T) {
	blocked := func(t *testing.T, name string, block func(t *testing.T, root string), wantOp string, wantPathFn func(root string) string) {
		t.Helper()
		root := t.TempDir()
		block(t, root)
		sc := v2ProbeScenario{name: name}
		switch name {
		case "instr":
			sc.instructions = true
		case "cfg", "cfgw":
			sc.projectConfig = true
		}
		mock, work, err := setupV2ProbeScenario(root, sc)
		if err == nil {
			t.Fatalf("setupV2ProbeScenario succeeded with %s blocked; mock %v work %q", name, mock, work)
		}
		if !strings.HasPrefix(err.Error(), "v2 probe "+name+": ") {
			t.Errorf("error %q lacks the scenario wrap", err)
		}
		var pe *fs.PathError
		if !errors.As(err, &pe) {
			t.Fatalf("error %v is not a *fs.PathError", err)
		}
		if want := wantPathFn(root); pe.Op != wantOp || pe.Path != want {
			t.Errorf("failing step = %s %s; want %s %s", pe.Op, pe.Path, wantOp, want)
		}
		if mock != nil || work != "" {
			t.Errorf("failed setup returned mock %v work %q; want nil, empty", mock, work)
		}
	}

	t.Run("scenario dir blocked by a file", func(t *testing.T) {
		blocked(t, "blocked", func(t *testing.T, root string) {
			if err := os.WriteFile(filepath.Join(root, "blocked"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "mkdir", func(root string) string {
			return filepath.Join(root, "blocked")
		})
	})

	t.Run("inside file blocked by a directory", func(t *testing.T) {
		blocked(t, "inside", func(t *testing.T, root string) {
			if err := os.MkdirAll(filepath.Join(root, "inside", "work", "inside.txt"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "open", func(root string) string {
			return filepath.Join(root, "inside", "work", "inside.txt")
		})
	})

	t.Run("instructions file blocked by a directory", func(t *testing.T) {
		blocked(t, "instr", func(t *testing.T, root string) {
			if err := os.MkdirAll(filepath.Join(root, "instr", "home", "instr.md"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "open", func(root string) string {
			return filepath.Join(root, "instr", "home", "instr.md")
		})
	})

	t.Run("project config dir blocked by a file", func(t *testing.T) {
		blocked(t, "cfg", func(t *testing.T, root string) {
			if err := os.MkdirAll(filepath.Join(root, "cfg", "work"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "cfg", "work", ".opencode"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "mkdir", func(root string) string {
			return filepath.Join(root, "cfg", "work", ".opencode")
		})
	})

	t.Run("project config write blocked by a directory", func(t *testing.T) {
		blocked(t, "cfgw", func(t *testing.T, root string) {
			if err := os.MkdirAll(filepath.Join(root, "cfgw", "work", "opencode.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, "open", func(root string) string {
			return filepath.Join(root, "cfgw", "work", "opencode.json")
		})
	})
}

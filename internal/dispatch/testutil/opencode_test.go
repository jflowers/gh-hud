package testutil

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestPinnedBinary pins the OPENCODE_BIN contract: set (and non-empty)
// is the binary to run; unset or empty means no pinned binary, so the
// caller skips its real-binary paths instead of finding one on PATH.
func TestPinnedBinary(t *testing.T) {
	t.Setenv("OPENCODE_BIN", "")
	if bin, ok := PinnedBinary(); ok || bin != "" {
		t.Errorf("PinnedBinary() with empty OPENCODE_BIN = %q, %v; want \"\", false", bin, ok)
	}
	t.Setenv("OPENCODE_BIN", "/ci/opencode-2.6.7/bin/opencode")
	if bin, ok := PinnedBinary(); !ok || bin != "/ci/opencode-2.6.7/bin/opencode" {
		t.Errorf("PinnedBinary() = %q, %v; want the env value", bin, ok)
	}
}

// TestVersionProbe runs the probe's subprocess path end to end: a
// real executable's --version output comes back verbatim, and a
// binary that cannot run reports an error instead of empty success.
func TestVersionProbe(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a subprocess")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "opencode")
	script := "#!/bin/sh\nprintf 'opencode 9.9.7\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := VersionProbe(bin)(context.Background())
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if out != "opencode 9.9.7\n" {
		t.Errorf("probe output = %q, want the binary's --version line", out)
	}
	if _, err := VersionProbe(filepath.Join(dir, "missing"))(context.Background()); err == nil {
		t.Error("missing binary: want an error")
	}
}

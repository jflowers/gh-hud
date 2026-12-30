//go:build linux

package dispatch

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestV2ConfinementProbePinned is the live confinement proof against the
// real pinned binary (task 1.2, FR-001/FR-002): every scenario the
// dispatch payload must hold — primary and subagent deny, the
// instructions-file load, the checkout's own config competing with the
// exported one, and the controls — runs against opencode v2 itself with
// the config mechanism a dispatch ships (OPENCODE_CONFIG, task 2.1). The
// pinned binary is linux-x64, so this file builds only on linux; an
// absent binary is a failure, never a skip, because confinement cannot be
// proven without it.
func TestV2ConfinementProbePinned(t *testing.T) {
	if testing.Short() {
		t.Skip("probes the real pinned v2 binary; skipped in -short mode")
	}
	bin := v2PinnedBinary(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	verdict, err := probeV2Confinement(ctx, bin)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	if !verdict.Confined {
		t.Fatalf("pinned opencode v%s is not confined: %s", v2PinnedVersion, verdict.Reason)
	}
	if verdict.EnvPermissionHonoured {
		t.Errorf("pinned opencode v%s honours OPENCODE_PERMISSION; design D2 expects it not to — re-check the design note and the task 2.1 mechanism choice together", v2PinnedVersion)
	}
}

// v2PinnedBinary locates the pinned v2 binary for the live probe: an
// explicit override first (CI's v2 container sets it), then task 1.1's
// staging directory, then an opencode-v2 wrapper on PATH. No candidate is
// a test failure, never a skip: an absent binary means confinement cannot
// be proven on this machine (fail closed, FR-002). Whatever is found is
// checksum-verified by the probe itself before anything runs, so a stale
// or wrong wrapper cannot slip through.
func v2PinnedBinary(t *testing.T) string {
	t.Helper()
	var p string
	if env := os.Getenv("GH_HUD_OPENCODE_V2_BINARY"); env != "" {
		p = env
	} else {
		const staged = "/tmp/opencode/v2-6-7-pin/opencode"
		if st, err := os.Stat(staged); err == nil && !st.IsDir() {
			p = staged
		} else if found, err := exec.LookPath("opencode-v2"); err == nil {
			p = found
		} else {
			t.Fatalf("pinned opencode v%s binary not found: set GH_HUD_OPENCODE_V2_BINARY, stage %s (AGENTS.md: Tests has the staging recipe), or put an opencode-v2 wrapper on PATH", v2PinnedVersion, staged)
			return ""
		}
	}
	if err := verifyV2Binary(p); err != nil {
		t.Fatalf("pinned opencode v%s binary at %s failed checksum verification: %v", v2PinnedVersion, filepath.Base(p), err)
	}
	return p
}

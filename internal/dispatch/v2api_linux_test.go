//go:build linux

package dispatch

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestV2SessionAPIStandalonePinned pins the subagent gate's api argv
// against the real pinned binary (FR-008): `opencode --standalone api`
// must answer with no background service, no credentials, and no state
// beyond a fresh HOME — measured: without the flag the api command
// starts and waits on the shared background service (a lasting side
// effect a dispatch machine must not grow), while --standalone spins an
// ephemeral private server and leaves nothing behind. The sandboxed
// HOME proves the hermetic part: no config, auth, or service of the
// developer's own session can be reached for. A wrong argv that hangs
// fails the per-call bound instead of the test suite. The pinned binary
// is linux-x64, so this file builds only on linux; an absent binary is
// a failure, never a skip.
func TestV2SessionAPIStandalonePinned(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the real pinned v2 binary; skipped in -short mode")
	}
	bin := v2PinnedBinary(t)
	// A sandboxed HOME: no background service, no auth, no session
	// storage — the emptiest dispatch machine that can still run the
	// pinned binary.
	home := t.TempDir()
	env := append(os.Environ(),
		"HOME="+home,
		"XDG_DATA_HOME="+home+"/.local/share",
		"XDG_CONFIG_HOME="+home+"/.config",
		"XDG_CACHE_HOME="+home+"/.cache",
		"XDG_STATE_HOME="+home+"/.local/state",
	)
	run := func(t *testing.T, args ...string) (string, error) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = t.TempDir()
		cmd.Env = env
		out, err := cmd.Output()
		return string(out), err
	}
	t.Run("session listing answers standalone without a service", func(t *testing.T) {
		out, err := run(t, "--standalone", "api", "GET", "/api/session")
		if err != nil {
			t.Fatalf("standalone api GET /api/session: %v (out: %s)", err, out)
		}
		if _, err := parseV2Sessions(out); err != nil {
			t.Errorf("listing %q does not parse: %v", out, err)
		}
	})
	t.Run("interrupt endpoint validates the session id", func(t *testing.T) {
		out, err := run(t, "--standalone", "api", "POST", "/api/session/ses_pinnedtestnotreal/interrupt")
		if err == nil {
			t.Fatalf("interrupt of a session that does not exist exited 0; want a refusal (out: %s)", out)
		}
		if !strings.Contains(out, "ses_pinnedtestnotreal") {
			t.Errorf("refusal %q does not name the refused session id", out)
		}
	})
}

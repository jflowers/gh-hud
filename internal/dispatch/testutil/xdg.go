package testutil

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// envState is one environment variable's pre-isolation state: its
// value, and whether it was set at all — the cleanup restores both.
type envState struct {
	val string
	set bool
}

// IsolatedXDG points HOME and the four XDG_* directories at fresh
// temp dirs under one root, so a test's opencode reads and writes
// only throwaway state: never the developer's real ~/.config, and
// never another CI leg's (FR-001). It returns the cleanup that
// restores the previous environment — including variables that were
// unset — and removes the root. The cleanup is idempotent and is
// also registered with t.Cleanup as a safety net, so a test that
// forgets to call it cannot leak the isolation into later tests.
//
// The process environment is global state: a test that uses
// IsolatedXDG must not run in parallel with other env-touching
// tests, the same restriction t.Setenv carries.
func IsolatedXDG(t *testing.T) func() {
	t.Helper()
	root, err := os.MkdirTemp("", "gh-hud-test-xdg-")
	if err != nil {
		t.Fatalf("make the XDG root: %v", err)
	}
	// The four XDG_* dirs (FR-001), each a subdirectory of the root.
	// A slice, not a map, so the setup order — HOME first, then the
	// four — is fixed and visible.
	prev := map[string]envState{}
	setEnvDir(t, prev, "HOME", root)
	for _, p := range []struct{ env, sub string }{
		{"XDG_CONFIG_HOME", "config"},
		{"XDG_DATA_HOME", "data"},
		{"XDG_CACHE_HOME", "cache"},
		{"XDG_STATE_HOME", "state"},
	} {
		setEnvDir(t, prev, p.env, filepath.Join(root, p.sub))
	}
	var once sync.Once
	restore := func() { once.Do(func() { restoreEnv(prev, root) }) }
	t.Cleanup(restore)
	return restore
}

// setEnvDir points key at dir — creating dir first (0o700; a no-op
// when it exists, as with HOME) — and records key's pre-isolation
// state in prev for the cleanup to restore.
func setEnvDir(t *testing.T, prev map[string]envState, key, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("make %s: %v", dir, err)
	}
	old, ok := os.LookupEnv(key)
	prev[key] = envState{val: old, set: ok}
	if err := os.Setenv(key, dir); err != nil {
		t.Fatalf("set %s: %v", key, err)
	}
}

// restoreEnv is the cleanup core: it puts every recorded variable
// back — set ones to their values, unset ones to unset — and removes
// the root. Best-effort by necessity: a cleanup has no error channel,
// and the values are restored or the test environment is already
// broken.
func restoreEnv(prev map[string]envState, root string) {
	for key, e := range prev {
		if e.set {
			_ = os.Setenv(key, e.val)
		} else {
			_ = os.Unsetenv(key)
		}
	}
	_ = os.RemoveAll(root)
}

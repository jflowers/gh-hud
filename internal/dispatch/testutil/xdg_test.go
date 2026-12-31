package testutil

// IsolatedXDG's contract (FR-001, task 3.2): during isolation HOME and
// the four XDG_* dirs point inside one throwaway root, the stdlib
// getters follow them, and nothing written under the isolated dirs
// reaches the pre-isolation config dir. The cleanup restores the
// exact pre-state — set variables to their values, unset ones to
// unset — and removes the root. The test sets sentinel pre-states
// (a HOME that was set, XDG vars that were not) so both restore
// branches are pinned, and it never touches the developer's real
// config: the pre-isolation HOME is a sentinel, not the real one.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestIsolatedXDG(t *testing.T) {
	// Restore the true environment after the test. Registered first,
	// so LIFO runs it after IsolatedXDG's own cleanup.
	keys := []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_STATE_HOME"}
	for _, key := range keys {
		v, wasSet := os.LookupEnv(key)
		t.Cleanup(func() {
			if wasSet {
				_ = os.Setenv(key, v)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	// Sentinel pre-states: HOME set, the XDG vars unset.
	const sentinelHome = "/gh-hud-test-sentinel-home"
	if err := os.Setenv("HOME", sentinelHome); err != nil {
		t.Fatal(err)
	}
	for _, key := range keys[1:] {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	// The pre-isolation config dir the probe must stay out of. With
	// HOME the sentinel and no XDG override, this is a sentinel path,
	// never the developer's real one.
	realConfig, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}

	cleanup := IsolatedXDG(t)

	home := os.Getenv("HOME")
	cfg := os.Getenv("XDG_CONFIG_HOME")
	if filepath.Dir(cfg) != home {
		t.Errorf("XDG_CONFIG_HOME = %q, want a subdir of HOME %q", cfg, home)
	}
	for _, want := range []struct{ env, sub string }{
		{"XDG_DATA_HOME", "data"},
		{"XDG_CACHE_HOME", "cache"},
		{"XDG_STATE_HOME", "state"},
	} {
		if got := os.Getenv(want.env); got != filepath.Join(home, want.sub) {
			t.Errorf("%s = %q, want %q", want.env, got, filepath.Join(home, want.sub))
		}
	}
	// Go reads the XDG_* variables on Linux only; on macOS both dirs
	// are under HOME's Library, which is isolated too.
	wantConfig, wantCache := cfg, os.Getenv("XDG_CACHE_HOME")
	if runtime.GOOS == "darwin" {
		wantConfig = filepath.Join(home, "Library", "Application Support")
		wantCache = filepath.Join(home, "Library", "Caches")
	}
	if dir, err := os.UserConfigDir(); err != nil || dir != wantConfig {
		t.Errorf("UserConfigDir() = %q, %v; want the isolated %q", dir, err, wantConfig)
	}
	if dir, err := os.UserCacheDir(); err != nil || dir != wantCache {
		t.Errorf("UserCacheDir() = %q, %v; want the isolated %q", dir, err, wantCache)
	}
	// A file written under the isolated config dir stays inside the
	// root — the pre-isolation config dir is untouched.
	probe := filepath.Join(cfg, "gh-hud-probe")
	if err := os.WriteFile(probe, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if cfg == realConfig {
		t.Fatalf("isolated config dir = the pre-isolation %q", cfg)
	}
	if _, err := os.Stat(filepath.Join(realConfig, "gh-hud-probe")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("probe reached the pre-isolation config dir %q (stat err = %v)", realConfig, err)
	}

	cleanup()

	if got := os.Getenv("HOME"); got != sentinelHome {
		t.Errorf("HOME after cleanup = %q, want the sentinel %q restored", got, sentinelHome)
	}
	if _, ok := os.LookupEnv("XDG_STATE_HOME"); ok {
		t.Error("XDG_STATE_HOME after cleanup is set; want it unset, as it was")
	}
	if _, err := os.Stat(cfg); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("isolated root still there (stat %q err = %v), want it removed", cfg, err)
	}
	// Idempotent: the t.Cleanup safety net runs after this too.
	cleanup()
}

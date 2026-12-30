package dispatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestV2SupervisorConfig verifies supervisor config mapping is version-dispatched
// (design D4, FR-004): v1 keeps legacy env byte-for-byte; v2 uses v2 equivalents
// for the project-config disable flag and keeps the config dir; unknown majors
// fail closed with a redacted reason. It also proves the supervisor agent is
// discoverable via the v2 config dir and that the v2 project-config flag is
// respected.
func TestV2SupervisorConfig(t *testing.T) {
	t.Run("v1 keeps legacy env unchanged", func(t *testing.T) {
		cfg := "/tmp/test-cfg"
		env, err := supervisorEnvForMajor(1, cfg)
		if err != nil {
			t.Fatalf("supervisorEnvForMajor(1): %v", err)
		}
		if want := "OPENCODE_CONFIG_DIR=" + cfg; !containsEnv(env, want) {
			t.Errorf("v1 env = %v, want to contain %q", env, want)
		}
		if want := "OPENCODE_DISABLE_PROJECT_CONFIG=1"; !containsEnv(env, want) {
			t.Errorf("v1 env = %v, want to contain %q", env, want)
		}
		if containsPrefix(env, "OPENCODE_CONFIG_PROJECT_DISABLE=") {
			t.Errorf("v1 env = %v, must not contain v2 flag", env)
		}
		if len(env) != 2 {
			t.Errorf("v1 env has %d entries, want 2: %v", len(env), env)
		}
	})

	t.Run("v2 uses v2 project-config flag", func(t *testing.T) {
		cfg := "/tmp/test-cfg"
		env, err := supervisorEnvForMajor(2, cfg)
		if err != nil {
			t.Fatalf("supervisorEnvForMajor(2): %v", err)
		}
		if want := "OPENCODE_CONFIG_DIR=" + cfg; !containsEnv(env, want) {
			t.Errorf("v2 env = %v, want to contain %q", env, want)
		}
		if want := "OPENCODE_CONFIG_PROJECT_DISABLE=1"; !containsEnv(env, want) {
			t.Errorf("v2 env = %v, want to contain %q", env, want)
		}
		if containsPrefix(env, "OPENCODE_DISABLE_PROJECT_CONFIG=") {
			t.Errorf("v2 env = %v, must not contain legacy flag", env)
		}
		if len(env) != 2 {
			t.Errorf("v2 env has %d entries, want 2: %v", len(env), env)
		}
	})

	t.Run("v2 legacy absent when both honoured", func(t *testing.T) {
		// FR-004: when v2 honours both legacy and replacement, v2 mechanism
		// takes precedence and legacy MUST NOT be exported alongside it.
		env, err := supervisorEnvForMajor(2, "/tmp/cfg")
		if err != nil {
			t.Fatalf("supervisorEnvForMajor(2): %v", err)
		}
		for _, kv := range env {
			if strings.HasPrefix(kv, "OPENCODE_DISABLE_PROJECT_CONFIG=") {
				t.Errorf("v2 env contains legacy %q, want absent: %v", kv, env)
			}
		}
		if !containsPrefix(env, "OPENCODE_CONFIG_PROJECT_DISABLE=") {
			t.Errorf("v2 env = %v, want v2 flag", env)
		}
	})

	t.Run("unknown major fails closed redacted", func(t *testing.T) {
		_, err := supervisorEnvForMajor(3, "/tmp/secret/home/user/cfg")
		if err == nil {
			t.Fatal("supervisorEnvForMajor(3) succeeded, want error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "no config export defined") {
			t.Errorf("error = %q, want to contain %q", msg, "no config export defined")
		}
		if strings.Contains(msg, "/tmp") || strings.Contains(msg, "/home") {
			t.Errorf("error = %q, must not leak absolute host path (FR-007)", msg)
		}
	})

	t.Run("agent loads via v2 config dir", func(t *testing.T) {
		// Prepare supervisor config and verify the agent file is discoverable
		// via the config dir for both majors; fresh state per subtest.
		for _, tc := range []struct {
			name  string
			major int
		}{
			{"v1", 1},
			{"v2", 2},
		} {
			t.Run(tc.name, func(t *testing.T) {
				d := newTestDispatcher(t, "refuse")
				work, cfgDir, _, _, err := d.prepareOpencodeSupervisor()
				if err != nil {
					t.Fatalf("prepareOpencodeSupervisor: %v", err)
				}
				if work == "" || cfgDir == "" {
					t.Fatalf("prepare returned empty work %q cfgDir %q", work, cfgDir)
				}
				agentFile := filepath.Join(cfgDir, "agents", supervisorAgentName+".md")
				if _, err := os.Stat(agentFile); err != nil {
					t.Fatalf("agent file %q not created: %v", agentFile, err)
				}
				env, err := supervisorEnvForMajor(tc.major, cfgDir)
				if err != nil {
					t.Fatalf("supervisorEnvForMajor(%d): %v", tc.major, err)
				}
				want := "OPENCODE_CONFIG_DIR=" + cfgDir
				if !containsEnv(env, want) {
					t.Errorf("major %d env = %v, want %q", tc.major, env, want)
				}
			})
		}
	})

	t.Run("v2 project-config flag respected", func(t *testing.T) {
		cfg := t.TempDir()
		env, err := supervisorEnvForMajor(2, cfg)
		if err != nil {
			t.Fatalf("supervisorEnvForMajor(2): %v", err)
		}
		if !containsEnv(env, "OPENCODE_CONFIG_PROJECT_DISABLE=1") {
			t.Errorf("v2 env = %v, want project-config disable flag", env)
		}
		if containsPrefix(env, "OPENCODE_DISABLE_PROJECT_CONFIG=") {
			t.Errorf("v2 env = %v, legacy flag must be absent", env)
		}
		// Pure-function assertion: env mapping is deterministic and
		// version-dispatched; no sleep/poll, fresh state per subtest.
		env2, err := supervisorEnvForMajor(2, cfg)
		if err != nil {
			t.Fatalf("second call: %v", err)
		}
		if !equalEnvs(env, env2) {
			t.Errorf("determinism: first %v second %v", env, env2)
		}
	})
}

func containsEnv(env []string, want string) bool {
	for _, kv := range env {
		if kv == want {
			return true
		}
	}
	return false
}

func containsPrefix(env []string, prefix string) bool {
	for _, kv := range env {
		if strings.HasPrefix(kv, prefix) {
			return true
		}
	}
	return false
}

func equalEnvs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

package dispatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestV2AgentSetup verifies the v2 pane and local config mapping in
// agentsetup.go is version-dispatched (task 2.3, FR-004, design D4): the v2
// pane fragment writes the instructions JSON straight into a mktemp'd 0600
// file — single-stage, no predictable .tmp second file — and exports
// OPENCODE_CONFIG, the legacy config env names map to their v2 equivalents
// with the legacy absent when both are honoured, v1 setup stays
// byte-for-byte unchanged, and unknown majors fail closed without leaking
// absolute paths. It is the pane/local sibling of TestV2SupervisorConfig's
// supervisor mapping.
func TestV2AgentSetup(t *testing.T) {
	t.Run("v2 pane exports write instructions file and export v2 env", func(t *testing.T) {
		s := agentSetup{
			Instructions: []string{
				"$HOME/.config/gh-hud/instructions.md",
				"/opt/shared/instructions.md",
			},
			Env: []string{
				"OPENCODE_DISABLE_PROJECT_CONFIG=1",
				"OPENCODE_CONFIG_DIR=/custom",
			},
		}
		frag, err := s.paneExportsForMajor(2)
		if err != nil {
			t.Fatalf("paneExportsForMajor(2): %v", err)
		}
		// mktemp'd file (created 0600, unpredictable name), written in
		// place — no predictable .tmp second stage — verified in-pane
		// before the agent starts, then exported.
		for _, want := range []string{
			"mktemp",
			"grep -q instructions",
			"export OPENCODE_CONFIG=",
		} {
			if !strings.Contains(frag, want) {
				t.Errorf("fragment missing %q: %q", want, frag)
			}
		}
		// The write stays single-stage: reverting to a predictable
		// "$f.tmp" second file (chmod+rename) would reintroduce the
		// symlink-race window the mktemp'd name exists to avoid.
		if strings.Contains(frag, "$f.tmp") {
			t.Errorf("fragment writes a predictable .tmp stage: %q", frag)
		}
		if strings.Contains(frag, "chmod 0600") {
			t.Errorf("fragment chmods a second stage: %q", frag)
		}
		// The shell-quoted instructions payload: $HOME/ stays literal for
		// the pane (opencode expands it), per v2InstructionsFilePayload.
		wantPayload := `'{"instructions":["$HOME/.config/gh-hud/instructions.md","/opt/shared/instructions.md"]}'`
		if !strings.Contains(frag, wantPayload) {
			t.Errorf("fragment missing quoted payload %s: %q", wantPayload, frag)
		}
		// Env entries ride the same translation: v2 names, shell-quoted.
		if want := `export OPENCODE_CONFIG_PROJECT_DISABLE='1'`; !strings.Contains(frag, want) {
			t.Errorf("fragment missing %q: %q", want, frag)
		}
		if want := `export OPENCODE_CONFIG_DIR='/custom'`; !strings.Contains(frag, want) {
			t.Errorf("fragment missing %q: %q", want, frag)
		}
		// FR-004: the legacy mechanism is absent when v2 honours both —
		// the pane/agent parity of TestV2SupervisorConfig's "v2 legacy
		// absent when both honoured" case.
		if strings.Contains(frag, "OPENCODE_CONFIG_CONTENT") {
			t.Errorf("fragment exports legacy OPENCODE_CONFIG_CONTENT, want absent: %q", frag)
		}
		if strings.Contains(frag, "OPENCODE_DISABLE_PROJECT_CONFIG") {
			t.Errorf("fragment exports legacy OPENCODE_DISABLE_PROJECT_CONFIG, want absent: %q", frag)
		}
	})

	t.Run("v2TranslateEnv maps legacy names and passes the rest through", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			in   []string
			want []string
		}{
			{
				name: "legacy disable maps to v2 name",
				in:   []string{"OPENCODE_DISABLE_PROJECT_CONFIG=1"},
				want: []string{"OPENCODE_CONFIG_PROJECT_DISABLE=1"},
			},
			{
				name: "v2 name wins when both appear, last value wins",
				in:   []string{"OPENCODE_DISABLE_PROJECT_CONFIG=0", "OPENCODE_CONFIG_PROJECT_DISABLE=1"},
				want: []string{"OPENCODE_CONFIG_PROJECT_DISABLE=1"},
			},
			{
				name: "config dir and unrelated vars pass through unchanged",
				in:   []string{"OPENCODE_CONFIG_DIR=/custom", "UNRELATED=keep me"},
				want: []string{"OPENCODE_CONFIG_DIR=/custom", "UNRELATED=keep me"},
			},
			{
				name: "entry without equals passes through",
				in:   []string{"NOVALUE"},
				want: []string{"NOVALUE"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got := v2TranslateEnv(tc.in)
				if !equalEnvs(got, tc.want) {
					t.Errorf("v2TranslateEnv(%v) = %v, want %v", tc.in, got, tc.want)
				}
				for _, kv := range got {
					if strings.HasPrefix(kv, "OPENCODE_DISABLE_PROJECT_CONFIG") {
						t.Errorf("output keeps legacy %q, want absent (FR-004): %v", kv, got)
					}
				}
			})
		}
	})

	t.Run("v2 local env writes 0600 config and expands home", func(t *testing.T) {
		// Scope temp files and home so assertions are exact and hermetic.
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		home := t.TempDir()
		t.Setenv("HOME", home)
		s := agentSetup{
			Instructions: []string{
				"$HOME/.config/gh-hud/instructions.md",
				"/opt/shared/instructions.md",
			},
			Env: []string{
				"OPENCODE_DISABLE_PROJECT_CONFIG=1",
				"OPENCODE_CONFIG_DIR=/custom",
			},
		}
		env, err := s.localEnvForMajor(2)
		if err != nil {
			t.Fatalf("localEnvForMajor(2): %v", err)
		}
		var cfgPath string
		for _, kv := range env {
			if val, ok := strings.CutPrefix(kv, "OPENCODE_CONFIG="); ok {
				cfgPath = val
			}
		}
		if cfgPath == "" {
			t.Fatalf("env = %v, want an OPENCODE_CONFIG entry", env)
		}
		if dir := filepath.Dir(cfgPath); dir != tmp {
			t.Errorf("OPENCODE_CONFIG = %q, want a file directly under TMPDIR %q", cfgPath, tmp)
		}
		st, err := os.Stat(cfgPath)
		if err != nil {
			t.Fatalf("stat config: %v", err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("config mode = %v, want 0600", st.Mode().Perm())
		}
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("read config: %v", err)
		}
		// $HOME/-prefixed instructions expand to the real home (os
		// expands them here, not the pane's shell); absolute paths stay
		// as they are.
		want := `{"instructions":["` + filepath.Join(home, ".config/gh-hud/instructions.md") + `","/opt/shared/instructions.md"]}`
		if string(data) != want {
			t.Errorf("config contents = %s, want %s", data, want)
		}
		if !containsEnv(env, "OPENCODE_CONFIG_PROJECT_DISABLE=1") {
			t.Errorf("env = %v, want translated disable entry", env)
		}
		if !containsEnv(env, "OPENCODE_CONFIG_DIR=/custom") {
			t.Errorf("env = %v, want passed-through config dir entry", env)
		}
		if containsPrefix(env, "OPENCODE_CONFIG_CONTENT=") {
			t.Errorf("env = %v, legacy content must be absent (FR-004)", env)
		}
		if containsPrefix(env, "OPENCODE_DISABLE_PROJECT_CONFIG=") {
			t.Errorf("env = %v, legacy disable must be absent (FR-004)", env)
		}
		if len(env) != 3 {
			t.Errorf("env has %d entries, want 3 (two translated plus OPENCODE_CONFIG): %v", len(env), env)
		}
	})

	t.Run("v2 local env without instructions returns translated env only", func(t *testing.T) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		s := agentSetup{
			Env: []string{
				"OPENCODE_DISABLE_PROJECT_CONFIG=1",
				"OPENCODE_CONFIG_DIR=/custom",
			},
		}
		env, err := s.localEnvForMajor(2)
		if err != nil {
			t.Fatalf("localEnvForMajor(2): %v", err)
		}
		want := []string{
			"OPENCODE_CONFIG_PROJECT_DISABLE=1",
			"OPENCODE_CONFIG_DIR=/custom",
		}
		if !equalEnvs(env, want) {
			t.Errorf("env = %v, want exactly %v", env, want)
		}
		// No instructions means no config file: TMPDIR stays empty.
		entries, err := os.ReadDir(tmp)
		if err != nil {
			t.Fatalf("read TMPDIR: %v", err)
		}
		if len(entries) != 0 {
			t.Errorf("TMPDIR has %d entries, want none: %v", len(entries), entries)
		}
	})

	t.Run("v1 setup unchanged", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		s := agentSetup{
			Instructions: []string{
				"$HOME/.config/gh-hud/instructions.md",
				"/opt/shared/instructions.md",
			},
			Env: []string{
				"OPENCODE_DISABLE_PROJECT_CONFIG=1",
				"OPENCODE_CONFIG_DIR=/custom",
			},
		}
		pane, err := s.paneExportsForMajor(1)
		if err != nil {
			t.Fatalf("paneExportsForMajor(1): %v", err)
		}
		if want := s.paneExports(); pane != want {
			t.Errorf("paneExportsForMajor(1) = %q, want paneExports() %q", pane, want)
		}
		// Pin the v1 mechanism so a paneExports change cannot slip past
		// the comparison: v1 keeps the legacy exports untranslated.
		if !strings.Contains(pane, "OPENCODE_CONFIG_CONTENT=") {
			t.Errorf("v1 pane export = %q, want legacy OPENCODE_CONFIG_CONTENT", pane)
		}
		if want := `OPENCODE_DISABLE_PROJECT_CONFIG='1'`; !strings.Contains(pane, want) {
			t.Errorf("v1 pane export = %q, want untranslated legacy disable export %q", pane, want)
		}

		local, err := s.localEnvForMajor(1)
		if err != nil {
			t.Fatalf("localEnvForMajor(1): %v", err)
		}
		wantLocal, err := s.localEnv()
		if err != nil {
			t.Fatalf("localEnv(): %v", err)
		}
		if !equalEnvs(local, wantLocal) {
			t.Errorf("localEnvForMajor(1) = %v, want localEnv() %v", local, wantLocal)
		}
		if !containsPrefix(local, "OPENCODE_CONFIG_CONTENT=") {
			t.Errorf("v1 local env = %v, want legacy OPENCODE_CONFIG_CONTENT", local)
		}
	})

	t.Run("unknown major fails closed without leaking paths", func(t *testing.T) {
		s := agentSetup{
			Instructions: []string{"/home/secret/instructions.md"},
			Env:          []string{"OPENCODE_CONFIG_DIR=/tmp/secret"},
		}
		_, err := s.paneExportsForMajor(3)
		if err == nil {
			t.Fatal("paneExportsForMajor(3) succeeded, want error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "no config export defined") {
			t.Errorf("pane error = %q, want to contain %q", msg, "no config export defined")
		}
		if strings.Contains(msg, "/tmp") || strings.Contains(msg, "/home") {
			t.Errorf("pane error = %q, must not leak absolute host path (FR-007)", msg)
		}
		_, err = s.localEnvForMajor(3)
		if err == nil {
			t.Fatal("localEnvForMajor(3) succeeded, want error")
		}
		msg = err.Error()
		if !strings.Contains(msg, "no config export defined") {
			t.Errorf("local error = %q, want to contain %q", msg, "no config export defined")
		}
		if strings.Contains(msg, "/tmp") || strings.Contains(msg, "/home") {
			t.Errorf("local error = %q, must not leak absolute host path (FR-007)", msg)
		}
	})
}

// TestWriteV2LocalConfig is the local config contract: the payload
// lands in a temp file readable only by the owner, byte-for-byte, and
// the verification the agent setup depends on passes for it.
func TestWriteV2LocalConfig(t *testing.T) {
	payload := []byte(`{"instructions":["do the thing"]}`)
	path, err := writeV2LocalConfig(payload)
	if err != nil {
		t.Fatalf("writeV2LocalConfig: %v", err)
	}
	defer os.Remove(path)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read the written config: %v", err)
	}
	if string(data) != string(payload) {
		t.Errorf("config = %q, want %q verbatim", data, payload)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat the written config: %v", err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600 (owner-only, FR-004)", st.Mode().Perm())
	}
	if filepath.Base(path) == path {
		t.Errorf("path %q is not under the temp directory", path)
	}
	t.Run("unwritable temp dir refuses", func(t *testing.T) {
		t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "does-not-exist"))
		_, err := writeV2LocalConfig(payload)
		if err == nil {
			t.Fatal("writeV2LocalConfig succeeded with no temp dir; want a refusal")
		}
		if !strings.Contains(err.Error(), "create temp config") {
			t.Errorf("refusal = %q; want it to name the temp config", err)
		}
	})
}

// TestVerifyV2LocalConfig is the verification contract: a config
// carrying the instructions marker passes and one without it — or a
// missing file — refuses without naming the path.
func TestVerifyV2LocalConfig(t *testing.T) {
	t.Run("config carrying instructions passes", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"instructions":["x"]}`), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		if err := verifyV2LocalConfig(path); err != nil {
			t.Errorf("verifyV2LocalConfig = %v; want nil", err)
		}
	})
	t.Run("config without instructions refuses", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"other":[]}`), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		err := verifyV2LocalConfig(path)
		if err == nil {
			t.Fatal("verifyV2LocalConfig accepted a config without instructions; want a refusal")
		}
		if strings.Contains(err.Error(), path) {
			t.Errorf("refusal = %q; must not leak the path (FR-007)", err)
		}
	})
	t.Run("missing file refuses", func(t *testing.T) {
		err := verifyV2LocalConfig(filepath.Join(t.TempDir(), "absent.json"))
		if err == nil {
			t.Fatal("verifyV2LocalConfig accepted a missing file; want a refusal")
		}
	})
}

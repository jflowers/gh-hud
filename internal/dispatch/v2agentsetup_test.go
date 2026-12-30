package dispatch

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestV2AgentSetup verifies the v2 pane and local config mapping in
// agentsetup.go is version-dispatched (task 2.3, FR-004, design D4): the
// hub writes the merged config — deny list plus instructions — outside the
// checkout, the pane line only verifies and exports OPENCODE_CONFIG (the
// payload never rides a shell), the legacy config env names map to their
// v2 equivalents with the legacy absent when both are honoured, v1 setup
// stays byte-for-byte unchanged, and unknown majors fail closed without
// leaking absolute paths. It is the pane/local sibling of
// TestV2SupervisorConfig's supervisor mapping.
func TestV2AgentSetup(t *testing.T) {
	t.Run("v2 pane line exports the hub-written config, not a payload", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("TMPDIR", t.TempDir())
		checkout := t.TempDir()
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
		line, err := v2PaneSetup(false, s, checkout)
		if err != nil {
			t.Fatalf("v2PaneSetup: %v", err)
		}
		// The pane verifies the hub-written file, then exports the v2
		// mechanism — nothing else touches the file.
		for _, want := range []string{
			"grep -qF -- ",
			"export OPENCODE_CONFIG=",
		} {
			if !strings.Contains(line, want) {
				t.Errorf("line missing %q: %q", want, line)
			}
		}
		// Env entries ride the same translation: v2 names, shell-quoted.
		if want := `export OPENCODE_CONFIG_PROJECT_DISABLE='1'`; !strings.Contains(line, want) {
			t.Errorf("line missing %q: %q", want, line)
		}
		if want := `export OPENCODE_CONFIG_DIR='/custom'`; !strings.Contains(line, want) {
			t.Errorf("line missing %q: %q", want, line)
		}
		// The pane writes nothing: no mktemp, no chmod, no second stage —
		// the config file exists before the line is ever typed.
		for _, gone := range []string{"mktemp", "chmod", "$f.tmp"} {
			if strings.Contains(line, gone) {
				t.Errorf("line writes a file in-pane (%q): %q", gone, line)
			}
		}
		// FR-004: the legacy mechanisms are absent when v2 honours both —
		// the pane/agent parity of TestV2SupervisorConfig's "v2 legacy
		// absent when both honoured" case.
		for _, gone := range []string{
			"OPENCODE_CONFIG_CONTENT",
			"OPENCODE_DISABLE_PROJECT_CONFIG",
			"OPENCODE_PERMISSION",
		} {
			if strings.Contains(line, gone) {
				t.Errorf("line exports %q, want absent: %q", gone, line)
			}
		}
		// The instructions ride the file, never the line: neither the
		// literal instruction paths nor the expanded home path may reach
		// the pane transcript (FR-007).
		if strings.Contains(line, "instructions.md") {
			t.Errorf("line carries instruction paths: %q", line)
		}
		if strings.Contains(line, home) {
			t.Errorf("line carries the expanded home path (FR-007): %q", line)
		}
		// The config the line points at carries the setup's instructions,
		// home-expanded, plus the deny list — one file for both (FR-004).
		const marker = "export OPENCODE_CONFIG="
		i := strings.Index(line, marker)
		if i < 0 {
			t.Fatalf("line missing %q: %q", marker, line)
		}
		rest := line[i+len(marker):]
		end := strings.Index(rest, " && ")
		if end < 0 {
			t.Fatalf("line ends at the export: %q", line)
		}
		cfgPath := strings.Trim(rest[:end], "'") // shellQuote single-quotes the path
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("read the config the line exports: %v", err)
		}
		var cfg struct {
			Schema       string             `json:"$schema"`
			Permissions  []v2PermissionRule `json:"permissions"`
			Instructions []string           `json:"instructions"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatalf("config json: %v", err)
		}
		wantInstr := []string{
			filepath.Join(home, ".config/gh-hud/instructions.md"),
			"/opt/shared/instructions.md",
		}
		if len(cfg.Instructions) != len(wantInstr) {
			t.Fatalf("instructions = %v, want %v", cfg.Instructions, wantInstr)
		}
		for i := range wantInstr {
			if cfg.Instructions[i] != wantInstr[i] {
				t.Errorf("instruction %d = %q, want %q", i, cfg.Instructions[i], wantInstr[i])
			}
		}
		if len(cfg.Permissions) == 0 {
			t.Errorf("config = %s, want the deny list beside the instructions", data)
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
		env, err := s.localEnvForMajor(2, t.TempDir())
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
		var cfg struct {
			Permissions  []v2PermissionRule `json:"permissions"`
			Instructions []string           `json:"instructions"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatalf("config json: %v", err)
		}
		// $HOME/-prefixed instructions expand to the real home (os
		// expands them here, not a shell); absolute paths stay as they
		// are; and the deny list rides the same file (one file, FR-004).
		wantInstr := []string{
			filepath.Join(home, ".config/gh-hud/instructions.md"),
			"/opt/shared/instructions.md",
		}
		if len(cfg.Instructions) != len(wantInstr) {
			t.Fatalf("instructions = %v, want %v", cfg.Instructions, wantInstr)
		}
		for i := range wantInstr {
			if cfg.Instructions[i] != wantInstr[i] {
				t.Errorf("instruction %d = %q, want %q", i, cfg.Instructions[i], wantInstr[i])
			}
		}
		if len(cfg.Permissions) == 0 {
			t.Errorf("config = %s, want the deny list beside the instructions", data)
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

	t.Run("v2 local env without instructions still writes the config", func(t *testing.T) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		s := agentSetup{
			Env: []string{
				"OPENCODE_DISABLE_PROJECT_CONFIG=1",
				"OPENCODE_CONFIG_DIR=/custom",
			},
		}
		env, err := s.localEnvForMajor(2, t.TempDir())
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
			t.Fatalf("env = %v, want an OPENCODE_CONFIG entry: without instructions the deny list still needs the file", env)
		}
		data, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("read config: %v", err)
		}
		var cfg struct {
			Permissions  []v2PermissionRule `json:"permissions"`
			Instructions []string           `json:"instructions"`
		}
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatalf("config json: %v", err)
		}
		if len(cfg.Permissions) == 0 {
			t.Errorf("config = %s, want the deny list", data)
		}
		if cfg.Instructions != nil {
			t.Errorf("instructions = %v, want none (omitempty keeps the file pure confinement)", cfg.Instructions)
		}
		// Exactly one file: the config, nothing else.
		entries, err := os.ReadDir(tmp)
		if err != nil {
			t.Fatalf("read TMPDIR: %v", err)
		}
		if len(entries) != 1 {
			t.Errorf("TMPDIR has %d entries, want the single config: %v", len(entries), entries)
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
		pane, err := paneSetupForMajor(1, false, s, "")
		if err != nil {
			t.Fatalf("paneSetupForMajor(1): %v", err)
		}
		if want := paneSetup(false, s); pane != want {
			t.Errorf("paneSetupForMajor(1) = %q, want paneSetup() %q", pane, want)
		}
		// Pin the v1 mechanism so a paneSetup change cannot slip past
		// the comparison: v1 keeps the legacy exports untranslated.
		if !strings.Contains(pane, "OPENCODE_CONFIG_CONTENT=") {
			t.Errorf("v1 pane line = %q, want legacy OPENCODE_CONFIG_CONTENT", pane)
		}
		if want := `OPENCODE_DISABLE_PROJECT_CONFIG='1'`; !strings.Contains(pane, want) {
			t.Errorf("v1 pane line = %q, want untranslated legacy disable export %q", pane, want)
		}

		local, err := s.localEnvForMajor(1, t.TempDir())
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
		_, err := paneSetupForMajor(3, false, s, "")
		if err == nil {
			t.Fatal("paneSetupForMajor(3) succeeded, want error")
		}
		msg := err.Error()
		if !strings.Contains(msg, "no pane setup defined") {
			t.Errorf("pane error = %q, want to contain %q", msg, "no pane setup defined")
		}
		if strings.Contains(msg, "/tmp") || strings.Contains(msg, "/home") {
			t.Errorf("pane error = %q, must not leak absolute host path (FR-007)", msg)
		}
		_, err = s.localEnvForMajor(3, "")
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

// TestWriteV2DispatchConfig is the dispatch config contract: the payload
// lands in a temp file readable only by the owner, byte-for-byte, and a
// payload that fails verification leaves no file behind.
func TestWriteV2DispatchConfig(t *testing.T) {
	payload := []byte(`{"$schema":"https://opencode.ai/config.json","permissions":[` + v2DenyAllNeedle + `]}`)
	path, err := writeV2DispatchConfig(payload, v2DenyAllNeedle)
	if err != nil {
		t.Fatalf("writeV2DispatchConfig: %v", err)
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
		_, err := writeV2DispatchConfig(payload, v2DenyAllNeedle)
		if err == nil {
			t.Fatal("writeV2DispatchConfig succeeded with no temp dir; want a refusal")
		}
		if !strings.Contains(err.Error(), "create temp config") {
			t.Errorf("refusal = %q; want it to name the temp config", err)
		}
	})
	t.Run("payload without the needle refuses and leaves no file", func(t *testing.T) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		bare := []byte(`{"$schema":"https://opencode.ai/config.json","permissions":[]}`)
		_, err := writeV2DispatchConfig(bare, v2DenyAllNeedle)
		if err == nil {
			t.Fatal("writeV2DispatchConfig accepted a payload without the deny-all needle; want a refusal")
		}
		if want := "v2 config not verified"; !strings.Contains(err.Error(), want) {
			t.Errorf("refusal = %q; want it to name the verification (%q)", err, want)
		}
		if strings.Contains(err.Error(), tmp) {
			t.Errorf("refusal = %q; must not leak the path (FR-007)", err)
		}
		entries, err := os.ReadDir(tmp)
		if err != nil {
			t.Fatalf("read TMPDIR: %v", err)
		}
		if len(entries) != 0 {
			t.Errorf("TMPDIR has %d entries after a failed verification, want none: %v", len(entries), entries)
		}
	})
}

// TestVerifyV2DispatchConfig is the verification contract: a config
// carrying the deny-all needle passes and one without it — or a missing
// file — refuses without naming the path.
func TestVerifyV2DispatchConfig(t *testing.T) {
	t.Run("config carrying the needle passes", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"permissions":[`+v2DenyAllNeedle+`]}`), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		if err := verifyV2DispatchConfig(path, v2DenyAllNeedle); err != nil {
			t.Errorf("verifyV2DispatchConfig = %v; want nil", err)
		}
	})
	t.Run("config without the needle refuses", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		if err := os.WriteFile(path, []byte(`{"permissions":[]}`), 0o600); err != nil {
			t.Fatalf("write: %v", err)
		}
		err := verifyV2DispatchConfig(path, v2DenyAllNeedle)
		if err == nil {
			t.Fatal("verifyV2DispatchConfig accepted a config without the needle; want a refusal")
		}
		if strings.Contains(err.Error(), path) {
			t.Errorf("refusal = %q; must not leak the path (FR-007)", err)
		}
	})
	t.Run("missing file refuses", func(t *testing.T) {
		err := verifyV2DispatchConfig(filepath.Join(t.TempDir(), "absent.json"), v2DenyAllNeedle)
		if err == nil {
			t.Fatal("verifyV2DispatchConfig accepted a missing file; want a refusal")
		}
	})
}

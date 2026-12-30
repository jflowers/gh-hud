package dispatch

// agentSetup is what a dispatch adds to the opencode run it starts: the
// files opencode adds to its system prompt (OPENCODE_CONFIG_CONTENT's
// instructions, which opencode adds to those of the user's own config, and
// which the subagents a run starts read too) and plain environment
// variables. The org-names rule (orgrules.go) and the ripwire trial
// (ripwire.go) both ride on it, so a dispatch that carries both sets one
// instructions array.

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// homePrefix starts an instructions path that lives under the machine's
// home: it is expanded where the run starts (the pane's shell, or the
// local runner).
const homePrefix = "$HOME/"

type agentSetup struct {
	// Instructions are instruction files, absolute or starting with
	// homePrefix.
	Instructions []string
	// Env are NAME=value pairs; the values are plain (no expansion).
	Env []string
	// Arm, Ripwire and LegendSeen go on the run record (ripwire.go).
	Arm        string
	Ripwire    string
	LegendSeen bool
}

// paneExports is the setup as shell for a dispatch pane, "" when there is
// nothing to set. It runs after agent-env is loaded, so nothing there
// drops it.
func (s agentSetup) paneExports() string {
	var parts []string
	if len(s.Instructions) > 0 {
		elems := make([]string, len(s.Instructions))
		for i, p := range s.Instructions {
			rest, home := strings.CutPrefix(p, homePrefix)
			e := dqEscape(jsonInner(rest))
			if home {
				e = homePrefix + e
			}
			elems[i] = `\"` + e + `\"`
		}
		parts = append(parts, `OPENCODE_CONFIG_CONTENT="{\"instructions\":[`+strings.Join(elems, ",")+`]}"`)
	}
	for _, kv := range s.Env {
		name, val, _ := strings.Cut(kv, "=")
		parts = append(parts, name+"="+shellQuote(val))
	}
	if len(parts) == 0 {
		return ""
	}
	return "export " + strings.Join(parts, " ")
}

// localEnv is the setup as environment entries for the local runner,
// which starts opencode without a shell.
func (s agentSetup) localEnv() ([]string, error) {
	env := append([]string(nil), s.Env...)
	if len(s.Instructions) == 0 {
		return env, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(s.Instructions))
	for i, p := range s.Instructions {
		if rest, ok := strings.CutPrefix(p, homePrefix); ok {
			p = filepath.Join(home, filepath.FromSlash(rest))
		}
		paths[i] = p
	}
	raw, err := json.Marshal(struct {
		Instructions []string `json:"instructions"`
	}{paths})
	if err != nil {
		return nil, err
	}
	return append(env, "OPENCODE_CONFIG_CONTENT="+string(raw)), nil
}

// jsonInner is s as the inside of a JSON string.
func jsonInner(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw[1 : len(raw)-1])
}

// dqEscape makes s literal inside a double-quoted shell word, and escapes
// its double quotes for the JSON around it.
func dqEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`, "`", "\\`").Replace(s)
}

// --- v2 config env mapping (task 2.3, FR-004, design D4) -------------------
//
// v2 still honours OPENCODE_CONFIG_CONTENT as a virtual document, but its
// documented mechanism is OPENCODE_CONFIG (a file path) whose JSON is merged
// like a project config. The pane must verify the file before the agent
// starts, and the file must be written atomically 0600 and never logged.
// OPENCODE_CONFIG_DIR is still honoured, but branched so a future rename
// stays isolated. OPENCODE_DISABLE_PROJECT_CONFIG maps to
// OPENCODE_CONFIG_PROJECT_DISABLE with v2 taking precedence via ??.

func v2InstructionsFilePayload(instructions []string) string {
	// Keep $HOME/ literal for the pane (opencode expands it); this is the
	// same payload paneExports() used to embed in OPENCODE_CONFIG_CONTENT,
	// but now written to a file and pointed at by OPENCODE_CONFIG.
	raw, _ := json.Marshal(struct {
		Instructions []string `json:"instructions"`
	}{instructions})
	return string(raw)
}

func v2InstructionsFilePayloadExpanded(instructions []string) ([]byte, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	paths := make([]string, len(instructions))
	for i, p := range instructions {
		if rest, ok := strings.CutPrefix(p, homePrefix); ok {
			p = filepath.Join(home, filepath.FromSlash(rest))
		}
		paths[i] = p
	}
	return json.Marshal(struct {
		Instructions []string `json:"instructions"`
	}{paths})
}

func v2TranslateEnv(env []string) []string {
	// When v2 honours both the legacy and its replacement, the v2
	// mechanism takes precedence and the legacy is not exported.
	out := make([]string, 0, len(env))
	seenDisable := false
	for _, kv := range env {
		name, _, ok := strings.Cut(kv, "=")
		if !ok {
			out = append(out, kv)
			continue
		}
		switch name {
		case "OPENCODE_DISABLE_PROJECT_CONFIG":
			// Legacy disable maps to v2's OPENCODE_CONFIG_PROJECT_DISABLE.
			// Drop legacy; the v2 name will be emitted instead.
			_, val, _ := strings.Cut(kv, "=")
			if seenDisable {
				// Already emitted v2 disable from an earlier entry; keep
				// last wins by replacing.
				for i, e := range out {
					if strings.HasPrefix(e, "OPENCODE_CONFIG_PROJECT_DISABLE=") {
						out[i] = "OPENCODE_CONFIG_PROJECT_DISABLE=" + val
						break
					}
				}
				continue
			}
			out = append(out, "OPENCODE_CONFIG_PROJECT_DISABLE="+val)
			seenDisable = true
		case "OPENCODE_CONFIG_PROJECT_DISABLE":
			// v2 name takes precedence; replace any earlier legacy mapping.
			if seenDisable {
				for i, e := range out {
					if strings.HasPrefix(e, "OPENCODE_CONFIG_PROJECT_DISABLE=") {
						_, val, _ := strings.Cut(kv, "=")
						out[i] = "OPENCODE_CONFIG_PROJECT_DISABLE=" + val
						goto next
					}
				}
			}
			out = append(out, kv)
			seenDisable = true
		default:
			out = append(out, kv)
		}
	next:
	}
	return out
}

func (s agentSetup) v2PaneExports() string {
	var cmds []string
	if len(s.Instructions) > 0 {
		payload := v2InstructionsFilePayload(s.Instructions)
		qJSON := shellQuote(payload)
		// mktemp creates the file O_EXCL with an unpredictable name and
		// mode 0600; writing it in place is safe (the /tmp sticky bit
		// blocks an unlink+symlink race against a file we own) and keeps
		// the write single-stage — no predictable "$f.tmp" second file
		// for an attacker to pre-place. The grep verifies the payload
		// before the agent loads the config. The reason is never logged;
		// a failed verification routes to refuse-dispatch via
		// errV2Confinement without leaking paths (FR-007).
		frag := "f=$(mktemp /tmp/opencode-config-XXXXXX.json) && printf '%s' " + qJSON + " > \"$f\" && grep -q instructions \"$f\" && export OPENCODE_CONFIG=\"$f\""
		cmds = append(cmds, frag)
	}
	for _, kv := range v2TranslateEnv(s.Env) {
		name, val, _ := strings.Cut(kv, "=")
		cmds = append(cmds, "export "+name+"="+shellQuote(val))
	}
	if len(cmds) == 0 {
		return ""
	}
	return strings.Join(cmds, " && ")
}

func (s agentSetup) v2LocalEnv() ([]string, error) {
	env := make([]string, 0, len(s.Env)+1)
	env = append(env, v2TranslateEnv(s.Env)...)
	if len(s.Instructions) == 0 {
		return env, nil
	}
	raw, err := v2InstructionsFilePayloadExpanded(s.Instructions)
	if err != nil {
		return nil, err
	}
	configPath, err := writeV2LocalConfig(raw)
	if err != nil {
		return nil, err
	}
	return append(env, "OPENCODE_CONFIG="+configPath), nil
}

// writeV2LocalConfig writes the expanded config payload to a temp file
// and returns its path, mirroring the pane fragment's semantics without
// a shell: mode 0600, and the file is verified to contain instructions
// before the agent loads it. A failed verification routes to
// refuse-dispatch via errV2Confinement without leaking paths (FR-007).
func writeV2LocalConfig(raw []byte) (string, error) {
	tmp, err := os.CreateTemp("", "opencode-config-*.json")
	if err != nil {
		return "", fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return "", fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	if err := verifyV2LocalConfig(tmpName); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	return tmpName, nil
}

// verifyV2LocalConfig confirms the written config carries the
// instructions marker the pane fragment's grep checks for, without
// logging the path in errors — a failed verification routes to
// refuse-dispatch via errV2Confinement without leaking paths (FR-007).
func verifyV2LocalConfig(path string) error {
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "instructions") {
		return fmt.Errorf("v2 config not verified")
	}
	return nil
}

// paneExportsForMajor branches the pane exports on major (design D4, FR-004).
// v1 keeps paneExports() byte-for-byte; v2 uses the file-based equivalents.
// Unknown majors fail closed without leaking absolute paths.
//
// Design note on the *ForMajor seams (D4/D5): version dispatch lives in
// one small function per concern — this one, localEnvForMajor, tuiAuth,
// sessionPath, v2CommandBody and their kin — rather than behind a
// version-strategy interface. Two majors exist and supportedMajor
// fail-closes every other version before these seams are reached, so a
// strategy interface would couple a dozen heterogeneous concerns (env
// translation, pane fragments, HTTP paths, auth, payloads) behind one
// type no caller implements: each seam stays single-concern and
// test-pinned on its own. A third major is the point to revisit.
func (s agentSetup) paneExportsForMajor(major int) (string, error) {
	switch major {
	case 1:
		return s.paneExports(), nil
	case 2:
		return s.v2PaneExports(), nil
	default:
		return "", fmt.Errorf("opencode major %d: no config export defined", major)
	}
}

// localEnvForMajor branches the local env on major (design D4, FR-004).
func (s agentSetup) localEnvForMajor(major int) ([]string, error) {
	switch major {
	case 1:
		return s.localEnv()
	case 2:
		return s.v2LocalEnv()
	default:
		return nil, fmt.Errorf("opencode major %d: no config export defined", major)
	}
}

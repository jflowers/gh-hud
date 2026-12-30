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
// v2's documented config mechanism is OPENCODE_CONFIG (a file path) whose
// JSON is merged like a project config, so a v2 dispatch carries its deny
// list and its instructions in ONE such file — written outside the
// checkout, mode 0600, never logged, and verified before the agent starts
// (the pane greps it in its setup line; the local runner reads it back).
// OPENCODE_CONFIG_CONTENT is not exported alongside it: when v2 honours
// both the legacy env and its replacement, the v2 mechanism takes
// precedence (FR-004). OPENCODE_CONFIG_DIR is still honoured, but branched
// so a future rename stays isolated. OPENCODE_DISABLE_PROJECT_CONFIG maps
// to OPENCODE_CONFIG_PROJECT_DISABLE in v2TranslateEnv (last one wins).

// v2ExpandInstructions expands homePrefix to the real home directory: the
// v2 config file is written by the hub for both the pane and the local
// runner — neither carries the payload through a shell — so instruction
// paths are absolute by the time opencode reads them, and no pane line or
// transcript ever sees the expanded home path (FR-007).
func v2ExpandInstructions(instructions []string) ([]string, error) {
	if len(instructions) == 0 {
		return nil, nil
	}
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
	return paths, nil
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

// v2PaneEnv is the setup's plain environment as export commands for a v2
// pane, "" when there is nothing to set. Instructions are not here: they
// ride the merged config file OPENCODE_CONFIG points at (v2PaneSetup) —
// two files would clobber each other, and OPENCODE_CONFIG_CONTENT is never
// exported alongside the v2 mechanism (FR-004).
func (s agentSetup) v2PaneEnv() string {
	var cmds []string
	for _, kv := range v2TranslateEnv(s.Env) {
		name, val, _ := strings.Cut(kv, "=")
		cmds = append(cmds, "export "+name+"="+shellQuote(val))
	}
	return strings.Join(cmds, " && ")
}

// v2LocalEnv is the setup as environment entries for the local v2 runner,
// which starts opencode without a shell: the same merged config file the
// pane gets — deny list plus instructions, written outside the checkout
// and verified — is handed over as OPENCODE_CONFIG (FR-004).
func (s agentSetup) v2LocalEnv(checkoutDir string) ([]string, error) {
	env := v2TranslateEnv(s.Env)
	configPath, _, err := v2DispatchConfigFile(checkoutDir, s.Instructions)
	if err != nil {
		return nil, err
	}
	return append(env, "OPENCODE_CONFIG="+configPath), nil
}

// writeV2DispatchConfig writes the merged v2 dispatch config to a temp
// file outside the checkout and returns its path: created O_EXCL with an
// unpredictable name, mode 0600, and verified to still carry the deny-all
// needle before anyone points OPENCODE_CONFIG at it. A failed verification
// routes to refuse-dispatch via errV2Confinement without leaking paths
// (FR-007); a succeeded write is never logged.
func writeV2DispatchConfig(raw []byte, needle string) (string, error) {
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
	if err := verifyV2DispatchConfig(tmpName, needle); err != nil {
		os.Remove(tmpName)
		return "", err
	}
	return tmpName, nil
}

// verifyV2DispatchConfig confirms the written config still carries the
// deny-all needle — the same byte sequence the pane line greps for —
// without logging the path or payload in errors; a failed verification
// routes to refuse-dispatch via errV2Confinement without leaking paths
// (FR-007).
func verifyV2DispatchConfig(path, needle string) error {
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), needle) {
		return &v2ConfinementError{reason: "v2 config not verified"}
	}
	return nil
}

// Design note on the *ForMajor seams (D4/D5): version dispatch lives in
// one small function per concern — paneSetupForMajor, localEnvForMajor,
// tuiAuth, sessionPath, v2CommandBody and their kin — rather than behind
// a version-strategy interface. Two majors exist and supportedMajor
// fail-closes every other version before these seams are reached, so a
// strategy interface would couple a dozen heterogeneous concerns (env
// translation, pane lines, HTTP paths, auth, payloads) behind one type no
// caller implements: each seam stays single-concern and test-pinned on its
// own. A third major is the point to revisit.

// localEnvForMajor branches the local env on major (design D4, FR-004). v2
// needs the checkout dir: its config file carries the checkout's
// symlink-escape deny rules (FR-001).
func (s agentSetup) localEnvForMajor(major int, checkoutDir string) ([]string, error) {
	switch major {
	case 1:
		return s.localEnv()
	case 2:
		return s.v2LocalEnv(checkoutDir)
	default:
		return nil, fmt.Errorf("opencode major %d: no config export defined", major)
	}
}

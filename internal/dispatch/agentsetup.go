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

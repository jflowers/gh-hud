package dispatch

// The org-names rule. The owner ruled (2026-12-16) that gh-hud is never
// named in the unbound-force or zero-dot-force orgs (nameguard). Most
// new mentions came from the agents gh-hud dispatches there: a Dewey
// learning that cites gh-hud#N, a PR body that says gh-hud started the
// run, a website documentation tracker filed for a gh-hud feature. So
// every dispatch to a repo of those orgs carries the rule
// (opencode/instructions/org-names.md) into the agent's system prompt:
// the file is written on the machine before the run starts, and the pane
// (or the local runner) points opencode at it through
// OPENCODE_CONFIG_CONTENT, whose instructions opencode adds to those of
// the user's own config. The subagents a run starts (review councils)
// read the same config, so they get it too.
//
// The rule asks; nameguard's checks enforce what gh-hud itself posts, and
// the learnings PRs scrub what the agents wrote (learnings.go). The org
// repos' Name guard CI is the last line.

import (
	"context"
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/nameguard"
)

//go:embed opencode/instructions/org-names.md
var orgRulesMD []byte

const (
	// orgRulesRel is where the rule lives on every machine, under $HOME.
	orgRulesRel = ".local/share/gh-hud/instructions/org-names.md"

	// orgRulesFile is orgRulesRel for the shell: $HOME is expanded
	// where the line runs.
	orgRulesFile = `$HOME/` + orgRulesRel

	// orgRulesExport points opencode at the rule in a dispatch pane.
	orgRulesExport = `export OPENCODE_CONFIG_CONTENT="{\"instructions\":[\"` + orgRulesFile + `\"]}"`

	// orgRulesEOF ends the rule's heredoc.
	orgRulesEOF = "GHHUD_ORG_RULES"
)

// wantsOrgRules reports whether a dispatch on it carries the rule: its
// repo is one of nameguard.Orgs.
func wantsOrgRules(it model.Item) bool {
	return nameguard.Guarded(it.Repo)
}

// orgRulesScript writes the rule to orgRulesFile when it differs and
// prints "ok".
func orgRulesScript() string {
	body := string(orgRulesMD)
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return `f="` + orgRulesFile + `"
mkdir -p "${f%/*}" || exit 1
cat >"$f.$$" <<'` + orgRulesEOF + `' || exit 1
` + body + orgRulesEOF + `
if cmp -s "$f.$$" "$f"; then rm -f "$f.$$"; else mv -f "$f.$$" "$f" || exit 1; fi
echo ok
`
}

// prepareOrgRules writes the rule on machine m before a dispatch to a
// guarded repo. A machine that can't take it refuses the dispatch, and
// placement moves on: an agent there without the rule is what this is
// for.
func prepareOrgRules(ctx context.Context, m Machine) error {
	out, err := m.Run(ctx, "", "sh", "-c", orgRulesScript())
	if err != nil {
		if !m.Local {
			return fmt.Errorf("%w: %w", errMachineUnreachable, err)
		}
		return fmt.Errorf("write the org-names rule: %w", err)
	}
	if strings.TrimSpace(out) != "ok" {
		return fmt.Errorf("write the org-names rule on %s: %q", machineLabel(m), strings.TrimSpace(out))
	}
	return nil
}

// orgRulesEnv is the OPENCODE_CONFIG_CONTENT entry for the local runner,
// which starts opencode without a shell.
func orgRulesEnv() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(home, filepath.FromSlash(orgRulesRel))
	return fmt.Sprintf(`OPENCODE_CONFIG_CONTENT={"instructions":[%q]}`, path), nil
}

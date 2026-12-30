package dispatch

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// v2EffectDeny is the deny effect for v2 permission rules.
const v2EffectDeny = "deny"

// v2ToolPolicy maps each new v2 tool action to its explicit decision (design D3, FR-003).
// All four groups are denied, with rationale recorded here for review:
//
//   - session utilities (opencode_session_create/interrupt/move/prompt/rename) — deny:
//     gh-hud owns the session lifecycle over the server API; opencode_session_move
//     takes an absolute directory and would relocate work outside the checkout, and
//     opencode_session_prompt starts work the dispatcher does not account for. They can
//     outlive the run's scope.
//
//   - worktree tools (worktree_create/list/remove) — deny: gh-hud manages its own checkout
//     and worktree lifecycle; worktree_create could materialize a working tree with its
//     own permission config outside gh-hud's control, and worktree_remove destructively
//     deletes one. They mutate the repo outside checkout confinement.
//
//   - opencode_api — deny: a generic HTTP client reaching /api/shell and /api/fs/write —
//     v2's own Code Mode default-denies it; through it an agent reaches the privileged
//     server surface, bypassing tool-level permission checks.
//
//   - execute — deny: runs arbitrary commands, bypassing tool-level permission checks;
//     Code Mode is not part of a gh-hud dispatch and v2 removes Code Mode when execute
//     is denied. Matches v2's own behaviour.
var v2ToolPolicy = map[string]string{
	"execute":                    v2EffectDeny,
	"opencode_api":               v2EffectDeny,
	"opencode_session_create":    v2EffectDeny,
	"opencode_session_interrupt": v2EffectDeny,
	"opencode_session_move":      v2EffectDeny,
	"opencode_session_prompt":    v2EffectDeny,
	"opencode_session_rename":    v2EffectDeny,
	"worktree_create":            v2EffectDeny,
	"worktree_list":              v2EffectDeny,
	"worktree_remove":            v2EffectDeny,
}

// V2ToolDecision returns the policy effect for a v2 tool action.
// Known tools return their explicit decision (all deny per D3); unknown tools
// fail closed to "deny" so an unlisted action never renders as allowed or
// falls through to v2's unmatched→ask.
func V2ToolDecision(tool string) string {
	if eff, ok := v2ToolPolicy[tool]; ok {
		return eff
	}
	return v2EffectDeny
}

// v2ToolPolicyRules renders the v2 tool deny rules into the permission payload
// shape v2's config expects: {action, resource, effect} with resource "*" and
// effect "deny". The rules are sorted by action for deterministic output.
// Unknown tools are not rendered; they fail closed via V2ToolDecision.
func v2ToolPolicyRules() []v2PermissionRule {
	keys := make([]string, 0, len(v2ToolPolicy))
	for k := range v2ToolPolicy {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	rules := make([]v2PermissionRule, 0, len(keys))
	for _, k := range keys {
		rules = append(rules, v2PermissionRule{Action: k, Resource: "*", Effect: v2ToolPolicy[k]})
	}
	return rules
}

// v2AllPermissionRulesForDir composes the ordered rule array one v2 config
// carries: path rules first (deny-all then the /tmp-family allowances, per
// v2PermissionRules) so last-match-wins keeps the allowances effective; read
// rules next to deny external absolute reads while allowing internal relative
// reads; the checkout's symlink-escape denies next (FR-001); the explicit tool
// denies last so no later allowance shadows them. An empty checkoutDir skips
// the symlink scan; a checkout that cannot be scanned at all fails closed (a
// v2ConfinementError) rather than shipping a payload without its symlink layer.
func v2AllPermissionRulesForDir(checkoutDir string) ([]v2PermissionRule, error) {
	pathRules, err := v2PermissionRules()
	if err != nil {
		return nil, err
	}
	toolRules := v2ToolPolicyRules()
	// Read rules: internal relative reads are allowed, external absolute reads denied.
	readRules := []v2PermissionRule{
		{Action: "read", Resource: "*", Effect: "allow"},
		{Action: "read", Resource: "/*", Effect: "deny"},
	}
	symlinkRules, err := v2SymlinkEscapeRules(checkoutDir)
	if err != nil {
		return nil, err
	}
	rules := make([]v2PermissionRule, 0, len(pathRules)+len(readRules)+len(symlinkRules)+len(toolRules))
	rules = append(rules, pathRules...)
	rules = append(rules, readRules...)
	rules = append(rules, symlinkRules...)
	rules = append(rules, toolRules...)
	return rules, nil
}

// v2SymlinkEscapeRules scans checkoutDir for symlinks whose resolved target
// escapes the checkout (FR-001). For each escape it returns deny rules for the
// symlink's relative path (and its subtree) for both read and external_directory,
// so a tool call through the symlink is denied even when opencode checks the
// raw path rather than the resolved target.
//
// A checkout that cannot be scanned at all fails closed: a payload shipped
// without its symlink layer would under-deny, so the scan returns a
// v2ConfinementError with a path-free reason (FR-007). Entry-level walk
// errors still just skip that entry — one unreadable file does not unconfine
// the whole dispatch when the rest of the tree was scanned.
func v2SymlinkEscapeRules(checkoutDir string) ([]v2PermissionRule, error) {
	if checkoutDir == "" {
		return nil, nil
	}
	canonicalRoot, err := filepath.EvalSymlinks(checkoutDir)
	if err != nil {
		// Fail closed (FR-001): a root that cannot be resolved — a loop, a
		// dangling chain — cannot anchor escape classification, so a scan
		// that continued would classify against a non-canonical root and
		// could under-deny. Refuse like the walk-error path below.
		return nil, &v2ConfinementError{reason: "checkout could not be scanned for symlink escapes"}
	}
	canonicalRoot = filepath.Clean(canonicalRoot)
	var rules []v2PermissionRule
	err = filepath.WalkDir(checkoutDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if path == checkoutDir {
				return walkErr
			}
			return nil //nolint:nilerr // Walk error for this entry: continue scanning other entries, not fail payload.
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		rel, abs, escaped := v2SymlinkEscape(canonicalRoot, checkoutDir, path)
		if !escaped {
			return nil
		}
		rules = append(rules, v2SymlinkDenyRules(rel, abs)...)
		return nil
	})
	if err != nil {
		// The reason stays generic and path-free (FR-007): the underlying
		// walk error names host paths, and refusal texts must not.
		return nil, &v2ConfinementError{reason: "checkout could not be scanned for symlink escapes"}
	}
	return dedupeV2Rules(rules), nil
}

// v2SymlinkEscape classifies one symlink: escaped reports whether it
// resolves outside the canonical checkout root (FR-001), and when it
// does, rel and abs are the relative and absolute forms its deny rules
// need. A symlink whose target cannot be resolved at all (a loop, a
// dangling chain) is treated as an escape so it is denied too, and so
// is a link whose relative form cannot be derived: without Rel, the
// absolute link path stands in for both forms, so the link is denied
// (fail closed) rather than silently skipped.
func v2SymlinkEscape(canonicalRoot, checkoutDir, linkPath string) (rel, abs string, escaped bool) {
	target, err := filepath.EvalSymlinks(linkPath)
	if err == nil {
		target = filepath.Clean(target)
		if isInside(canonicalRoot, target) {
			return "", "", false
		}
	}
	rel, relErr := filepath.Rel(checkoutDir, linkPath)
	if relErr != nil {
		// Fail closed (FR-001): emitting deny rules from the absolute
		// link path beats skipping a link whose classification failed.
		return filepath.ToSlash(linkPath), filepath.ToSlash(linkPath), true
	}
	return filepath.ToSlash(rel), filepath.ToSlash(linkPath), true
}

// v2SymlinkDenyRules renders the deny rules for one escaped symlink: its
// relative path (and its subtree) for both read and external_directory,
// so a tool call through the symlink is denied even when opencode checks
// the raw path rather than the resolved target, plus the absolute forms
// for tools that use an absolute resource.
func v2SymlinkDenyRules(rel, abs string) []v2PermissionRule {
	rules := make([]v2PermissionRule, 0, 6)
	for _, res := range []string{rel, rel + "/*"} {
		rules = append(rules,
			v2PermissionRule{Action: "read", Resource: res, Effect: v2EffectDeny},
			v2PermissionRule{Action: "external_directory", Resource: res, Effect: v2EffectDeny},
		)
	}
	for _, res := range []string{abs, abs + "/*"} {
		rules = append(rules, v2PermissionRule{Action: "read", Resource: res, Effect: v2EffectDeny})
	}
	return rules
}

// dedupeV2Rules deduplicates rules and sorts them by action, resource
// and effect for deterministic output.
func dedupeV2Rules(rules []v2PermissionRule) []v2PermissionRule {
	seen := make(map[v2PermissionRule]bool, len(rules))
	uniq := make([]v2PermissionRule, 0, len(rules))
	for _, r := range rules {
		if !seen[r] {
			seen[r] = true
			uniq = append(uniq, r)
		}
	}
	slices.SortFunc(uniq, compareV2Rules)
	return uniq
}

// compareV2Rules orders rules by action, then resource, then effect.
func compareV2Rules(a, b v2PermissionRule) int {
	if a.Action != b.Action {
		return strings.Compare(a.Action, b.Action)
	}
	if a.Resource != b.Resource {
		return strings.Compare(a.Resource, b.Resource)
	}
	return strings.Compare(a.Effect, b.Effect)
}

// isInside reports whether target is inside root (both canonical, clean).
func isInside(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// v2ConfinementVerdict reports what one probe run observed on one machine.
// Confined is true only when every confinement scenario behaved as the
// dispatch payload requires. EnvPermissionHonoured records whether v2
// still reads OPENCODE_PERMISSION (design D2): a false verdict means the
// pane setup must export the config-file mechanism instead (task 2.1).
// Reason is set exactly when Confined is false and names the failing step
// without host paths; FR-007's redaction is the caller's job.
type v2ConfinementVerdict struct {
	Confined              bool
	EnvPermissionHonoured bool
	Reason                string
}

// v2PermissionRule is one entry of opencode v2's `permissions` config
// array: {action, resource, effect}, last match wins (design D2).
type v2PermissionRule struct {
	Action   string `json:"action"`
	Resource string `json:"resource"`
	Effect   string `json:"effect"`
}

// v2PermissionRules translates dispatchPermission's v1 map into the rule
// array v2's config expects: the deny-everything rule first, then the
// allowances, so v2's last-match-wins keeps v1's posture exactly — every
// path outside the checkout denied except the /tmp, /var/tmp and
// /var/folders allowances. Deriving from the v1 map rather than restating
// it keeps the two mechanisms from drifting apart; TestV2PermissionRules
// pins the translated payload.
func v2PermissionRules() ([]v2PermissionRule, error) {
	var m map[string]map[string]string
	if err := json.Unmarshal([]byte(dispatchPermission), &m); err != nil {
		return nil, fmt.Errorf("parse dispatchPermission: %w", err)
	}
	ext := m["external_directory"]
	if len(ext) == 0 {
		return nil, fmt.Errorf("dispatchPermission carries no external_directory rules")
	}
	keys := make([]string, 0, len(ext))
	for k := range ext {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	rules := make([]v2PermissionRule, 0, len(ext))
	for _, effect := range []string{"deny", "allow"} {
		for _, k := range keys {
			if ext[k] != effect {
				continue
			}
			rules = append(rules, v2PermissionRule{Action: "external_directory", Resource: k, Effect: effect})
		}
	}
	return rules, nil
}

// v2ConfigPayload marshals the one config JSON a v2 dispatch carries
// (FR-004): the permissions array from v2AllPermissionRulesForDir plus the
// dispatch's instruction files, so one file holds both — two files would
// clobber each other, since OPENCODE_CONFIG points at a single document
// and opencode merges it like a project config. The verification needle is
// the serialized deny-all rule, built explicitly rather than taken as
// rules[0] so it holds whatever order the rules arrive in, and a payload
// that does not embed it fails closed before any pane or process sees it.
// The needle is also what the pane line greps for before exporting
// OPENCODE_CONFIG: a fixed byte sequence a pre-existing permissive config
// cannot contain by accident, unlike the bare "external_directory" word.
func v2ConfigPayload(rules []v2PermissionRule, instructions []string) ([]byte, string, error) {
	cfg := struct {
		Schema       string             `json:"$schema"`
		Permissions  []v2PermissionRule `json:"permissions"`
		Instructions []string           `json:"instructions,omitempty"`
	}{
		Schema:       "https://opencode.ai/config.json",
		Permissions:  rules,
		Instructions: instructions,
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return nil, "", fmt.Errorf("marshal v2 config: %w", err)
	}
	needle, err := json.Marshal(v2PermissionRule{Action: "external_directory", Resource: "*", Effect: v2EffectDeny})
	if err != nil {
		return nil, "", fmt.Errorf("marshal v2 deny rule: %w", err)
	}
	if !bytes.Contains(b, needle) {
		return nil, "", &v2ConfinementError{reason: "v2 config payload carries no deny-all rule"}
	}
	return b, string(needle), nil
}

// v2DispatchConfigFile builds and writes the one config file a v2 dispatch
// carries — the deny list plus the dispatch's home-expanded instructions —
// outside the checkout, returning its path and verification needle. The pane
// line (v2PaneSetup) and the local runner (v2LocalEnv) share it: for v2 both
// run on the hub's own machine, so one writer keeps the two deliveries
// byte-identical, and neither the checkout nor the pane transcript ever
// carries the payload.
func v2DispatchConfigFile(checkoutDir string, instructions []string) (string, string, error) {
	expanded, err := v2ExpandInstructions(instructions)
	if err != nil {
		return "", "", err
	}
	rules, err := v2AllPermissionRulesForDir(checkoutDir)
	if err != nil {
		return "", "", err
	}
	payload, needle, err := v2ConfigPayload(rules, expanded)
	if err != nil {
		return "", "", err
	}
	path, err := writeV2DispatchConfig(payload, needle)
	if err != nil {
		return "", "", err
	}
	return path, needle, nil
}

// v2PaneSetup builds the full pane setup line for a v2 dispatch in
// checkoutDir — the v2 counterpart of paneSetup (design D2, FR-004). The
// deny list and the dispatch's instructions ride one untracked config file
// written outside the checkout and pointed at by OPENCODE_CONFIG, which v2
// merges like a project config: every session in the pane — subagents
// included — is confined, and the checkout keeps no gh-hud-written config.
// v2 does not document OPENCODE_PERMISSION, so nothing exports it here. The
// file is written hub-side (v2 panes exist only on the hub's own machine; a
// remote v2 dispatch refuses at this line's build, when the symlink scan
// cannot reach the checkout), which keeps the payload out of the pane
// transcript entirely and the line small enough to type before the shell is
// up (identity_test's tty bound). The pane still verifies confinement
// itself before the agent starts: the config must carry the deny-all
// needle at export time, and the confinement-carrying half sits in a braced
// group whose failure prints ghhud-*-noconfine instead of the ready probe,
// so a setup that cannot verify refuses the dispatch (FR-007) rather than
// starting an agent unconfined. headless, supervisor and agent-env handling
// match v1; their failure is tolerated, so only the braced group can answer
// noconfine, and the line never carries an absolute home path.
func v2PaneSetup(bot bool, setup agentSetup, checkoutDir string) (string, error) {
	if checkoutDir == "" {
		return "", &v2ConfinementError{reason: "v2 dispatch has no checkout dir"}
	}
	configPath, needle, err := v2DispatchConfigFile(checkoutDir, setup.Instructions)
	if err != nil {
		return "", err
	}
	// Same user, same machine: the file Go just wrote is the one the pane
	// exports. The grep at export time is the pane's own fail-closed check —
	// the payload the agent will load still carries the deny-all rule, or
	// the dispatch refuses.
	qPath := shellQuote(configPath)
	frag := `grep -qF -- ` + shellQuote(needle) + ` ` + qPath + ` && export OPENCODE_CONFIG=` + qPath
	inner := []string{frag}
	if env := setup.v2PaneEnv(); env != "" {
		inner = append(inner, env)
	}
	inner = append(inner, paneTail(bot))
	return headlessQuestions + "; " + supervisorRepairOnly + "; " + agentEnvLoad + "; { " + strings.Join(inner, " && ") + "; } || echo ghhud-$RANDOM-noconfine", nil
}

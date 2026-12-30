package dispatch

import (
	"context"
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

// v2AllPermissionRules composes the path rules (v2PermissionRules) and the tool
// policy rules into one ordered payload. Path rules come first (deny-all then
// six allowances, per v2PermissionRules) so last-match-wins keeps the tmp
// allowances effective; read rules are next to deny external absolute paths
// (FR-001 symlink/traversal via canonical external path) while allowing internal
// relative reads; symlink-escape rules are next (FR-001) to deny any checkout-internal
// symlink that resolves outside the checkout; tool denies are appended last so they
// are not shadowed by any later allowance — a deny that is last for its action stays enforced.
func v2AllPermissionRules() ([]v2PermissionRule, error) {
	return v2AllPermissionRulesForDir("")
}

// v2AllPermissionRulesForDir is the checkout-aware variant that also denies
// any symlink escapes found under checkoutDir (FR-001). When checkoutDir is
// empty it behaves like v2AllPermissionRules; a checkout that cannot be
// scanned at all fails closed (a v2ConfinementError) rather than shipping a
// payload without its symlink layer.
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

// v2PermissionPayload marshals the v2 config JSON that carries the
// dispatch confinement. It is small and self-contained: $schema plus the
// permissions array derived from dispatchPermission and the explicit v2 tool
// policy (design D3, FR-003). Opencode v2 loads it from the project config
// file (.opencode/opencode.json) for every session — primary and subagent
// alike — so inheritance is via the file, not via env (design D2, FR-001).
// The payload composes path rules (deny-all then allowances) and tool denies
// (appended last so last-match-wins keeps them enforced); the JSON is the
// security-critical artifact TestV2PermissionRules and TestV2ToolPolicy pin.
func v2PermissionPayload() ([]byte, error) {
	rules, err := v2AllPermissionRules()
	if err != nil {
		return nil, err
	}
	cfg := struct {
		Schema      string             `json:"$schema"`
		Permissions []v2PermissionRule `json:"permissions"`
	}{
		Schema:      "https://opencode.ai/config.json",
		Permissions: rules,
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal v2 permissions: %w", err)
	}
	return b, nil
}
func v2PermissionPayloadForDir(checkoutDir string) ([]byte, error) {
	rules, err := v2AllPermissionRulesForDir(checkoutDir)
	if err != nil {
		return nil, err
	}
	cfg := struct {
		Schema      string             `json:"$schema"`
		Permissions []v2PermissionRule `json:"permissions"`
	}{
		Schema:      "https://opencode.ai/config.json",
		Permissions: rules,
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshal v2 permissions: %w", err)
	}
	return b, nil
}

// v2PermissionExport returns the shell fragment that confines a v2 dispatch
// in checkoutDir. It is the v2 equivalent of the v1
// `export OPENCODE_PERMISSION=...` line (design D2, FR-001/FR-002): it
// writes the permissions payload atomically — temp file then rename, mode
// 0600, as FR-004 requires — and verifies it in-pane with a fixed-string
// grep for the payload's exact deny-all rule before the agent starts;
// a failed verification exits non-zero so the agent never runs
// unconfined. The verification needle is a byte sequence derived from
// this payload, not a bare "external_directory" substring — any
// pre-existing config with a permissive rule contains that word and
// would spoof both the skip decision and the final checks. The
// fragment is self-contained and redacted: on failure it prints a
// generic reason without absolute paths (FR-007), and it never logs
// the payload.
//
// For the local test harness the file is also written directly via Go
// (os) before the shell verification runs, so an isolated temp dir that
// never had a config still gets confined without relying on jq/python.
// When a config already exists (e.g. the probe's providers), the existing
// JSON is merged — permissions replaced, other keys preserved — so the
// provider/mock setup is not clobbered.
//
// Subagents inherit via the file: every opencode session in the project
// reads .opencode/opencode.json (and opencode.json at the root, which the
// probe proved), so the primary's deny list confines subagents too
// (design D2, probe 1.2 subagent-deny).
func v2PermissionExport(checkoutDir string) (string, error) {
	if checkoutDir == "" {
		return "", fmt.Errorf("v2 permission export: checkout dir is empty")
	}
	payload, err := v2PermissionPayloadForDir(checkoutDir)
	if err != nil {
		return "", err
	}
	// Go-side write for the test harness / local machine: merge into any
	// existing config so providers are not lost, write atomically 0600.
	// For a remote checkout the same dir is not local, so the shell
	// fallback below also writes the payload.
	if err := writeV2ConfigFile(checkoutDir, payload); err != nil {
		// A remote path will fail locally (no such dir) — the shell
		// fallback will handle it. For the test harness a local temp dir
		// always succeeds, so only remote failures reach here.
		_ = err
	}
	// The verification needle is the serialized deny-all rule from this
	// payload: a distinctive exact byte sequence (grep -F) that a
	// permissive pre-existing config cannot contain by accident, unlike
	// the bare "external_directory" word. shellQuote keeps it one
	// argument; the first rule is the deny-all by the payload's
	// deny-first construction (TestV2ToolPolicy pins it).
	var p struct {
		Permissions []v2PermissionRule `json:"permissions"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return "", fmt.Errorf("parse v2 payload: %w", err)
	}
	if len(p.Permissions) == 0 {
		return "", fmt.Errorf("v2 permission payload carries no rules")
	}
	needle, err := json.Marshal(p.Permissions[0])
	if err != nil {
		return "", fmt.Errorf("marshal v2 deny rule: %w", err)
	}
	qDir := shellQuote(checkoutDir)
	qJSON := shellQuote(string(payload))
	qNeedle := shellQuote(string(needle))
	// In-pane write+verification: if the file already contains the deny
	// rule (Go-side write succeeded for a local checkout) skip the printf;
	// otherwise write the payload atomically (tmp then mv, 0600) for a
	// remote checkout. Then mirror to .opencode and grep both; a failed
	// verification exits non-zero so the agent never starts unconfined.
	fragment := "cd -- " + qDir + " && (grep -qF -- " + qNeedle + " opencode.json 2>/dev/null || { printf '%s' " + qJSON + " > opencode.json.tmp && chmod 0600 opencode.json.tmp && mv -f opencode.json.tmp opencode.json; }) && mkdir -p .opencode && cp opencode.json .opencode/opencode.json && { grep -qF -- " + qNeedle + " opencode.json && grep -qF -- " + qNeedle + " .opencode/opencode.json; } || exit 1"
	return fragment, nil
}

// writeV2ConfigFile merges payload (which carries $schema+permissions) into
// any existing opencode.json at checkoutDir, preserving providers/agents,
// and writes it atomically 0600 to both opencode.json and
// .opencode/opencode.json (both locations opencode v2 reads).
func writeV2ConfigFile(checkoutDir string, payload []byte) error {
	// payload is {"$schema":..., "permissions":[...]}. Extract permissions.
	var p struct {
		Permissions []v2PermissionRule `json:"permissions"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return fmt.Errorf("parse v2 payload: %w", err)
	}
	// Read existing config if present.
	target := filepath.Join(checkoutDir, "opencode.json")
	existing := map[string]json.RawMessage{}
	if b, err := os.ReadFile(target); err == nil && len(b) != 0 {
		_ = json.Unmarshal(b, &existing)
	}
	// Set/replace permissions and $schema.
	permsRaw, _ := json.Marshal(p.Permissions)
	existing["permissions"] = permsRaw
	schemaRaw, _ := json.Marshal("https://opencode.ai/config.json")
	existing["$schema"] = schemaRaw
	merged, err := json.MarshalIndent(existing, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal v2 config: %w", err)
	}
	// Atomic write to opencode.json.
	if err := atomicWriteFile(target, merged, 0o600); err != nil {
		return err
	}
	// Mirror to .opencode/opencode.json.
	dotDir := filepath.Join(checkoutDir, ".opencode")
	if err := os.MkdirAll(dotDir, 0o700); err != nil {
		return fmt.Errorf("mkdir .opencode: %w", err)
	}
	dotTarget := filepath.Join(dotDir, "opencode.json")
	if err := atomicWriteFile(dotTarget, merged, 0o600); err != nil {
		return err
	}
	return nil
}

// atomicWriteFile writes data to path atomically — temp file then rename,
// mode 0600, as FR-004 requires.
func atomicWriteFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Chmod(tmpName, mode); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		os.Remove(tmpName)
		return err
	}
	return nil
}

// permissionExportForMajor branches the permission export on major, as
// ocversion.go detects it (design D2, D4). v1 keeps OPENCODE_PERMISSION
// byte-for-byte; v2 uses the config-file mechanism. Unknown majors fail
// closed (FR-007).
func permissionExportForMajor(major int, checkoutDir string) (string, error) {
	switch major {
	case 1:
		return "export OPENCODE_PERMISSION=" + shellQuote(dispatchPermission), nil
	case 2:
		return v2PermissionExport(checkoutDir)
	default:
		return "", fmt.Errorf("opencode major %d: no permission export defined", major)
	}
}

// permissionExport is the Dispatcher entry that version-dispatches the
// permission export on the machine's detected major (ocversion.go's
// majorFor, design D1). It fails closed when the version cannot be
// determined, and its error is redacted (FR-007).
func (d *Dispatcher) permissionExport(ctx context.Context, m Machine, checkoutDir string) (string, error) {
	major, err := d.majorFor(ctx, m)
	if err != nil {
		return "", fmt.Errorf("v2 permission: opencode version on %s: %w", principalDesc(m), err)
	}
	s, err := permissionExportForMajor(major, checkoutDir)
	if err != nil {
		return "", err
	}
	return s, nil
}

// v2PaneSetup builds the full pane setup line for a v2 dispatch in
// checkoutDir. It replaces the v1 OPENCODE_PERMISSION export with the v2
// config-file export and keeps headless, supervisor and agent-env
// handling identical so v1 tests stay green. The line is verified in-pane
// (grep) before the agent starts and the config file is what subagents
// inherit.
func v2PaneSetup(bot bool, setup agentSetup, checkoutDir string) (string, error) {
	v2Export, err := v2PermissionExport(checkoutDir)
	if err != nil {
		return "", err
	}
	line := v2Export + " && " + headlessQuestions + "; " + supervisorRepairOnly + "; " + agentEnvLoad
	if x, err := setup.paneExportsForMajor(2); err != nil {
		return "", err
	} else if x != "" {
		line += "; " + x
	}
	if !bot {
		return line + "; unset " + botTokenVar + " && echo ghhud-$RANDOM-ready", nil
	}
	return line + `; if [ -n "$` + botTokenVar + `" ] && [ -x "` + botGuardDir + `/gh" ]; then ` + botExport + ` && echo ghhud-$RANDOM-ready; else echo ghhud-$RANDOM-notoken; fi`, nil
}

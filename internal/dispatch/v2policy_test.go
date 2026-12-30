// v2ToolPolicy is the explicit per-tool allow/deny for every new v2 tool
// (task 2.2, FR-003, design D3): session, worktree, opencode_api and execute
// are all denied, unknown tools fail closed, and the denies render into the
// v2 permission payload alongside the path rules. The payload is the
// security-critical artifact the hub writes outside the checkout and the
// pane verifies before the agent starts, and subagents inherit via the
// file (design D2).
package dispatch

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// v2TestPayload builds the payload bytes the dispatch config file carries,
// the same way v2DispatchConfigFile does minus the file write.
func v2TestPayload(t *testing.T) []byte {
	t.Helper()
	rules, err := v2AllPermissionRulesForDir("")
	if err != nil {
		t.Fatalf("v2AllPermissionRulesForDir: %v", err)
	}
	payload, _, err := v2ConfigPayload(rules, nil)
	if err != nil {
		t.Fatalf("v2ConfigPayload: %v", err)
	}
	return payload
}

// TestV2ToolPolicy proves the v2 tool policy renders each new tool as denied,
// that an unlisted tool is denied (fail closed), and that the composed payload
// still carries the path rules (task 2.2, FR-003).
func TestV2ToolPolicy(t *testing.T) {
	// Known tools per design D3: session (5), worktree (3), opencode_api, execute.
	expectedTools := []string{
		"execute",
		"opencode_api",
		"opencode_session_create",
		"opencode_session_interrupt",
		"opencode_session_move",
		"opencode_session_prompt",
		"opencode_session_rename",
		"worktree_create",
		"worktree_list",
		"worktree_remove",
	}

	t.Run("each new v2 tool is denied", func(t *testing.T) {
		payload := v2TestPayload(t)
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(payload, &raw); err != nil {
			t.Fatalf("payload json: %v", err)
		}
		var perms []v2PermissionRule
		if err := json.Unmarshal(raw["permissions"], &perms); err != nil {
			t.Fatalf("permissions: %v", err)
		}
		// Build lookup of rendered rules for exact-match assertions.
		byAction := make(map[string]v2PermissionRule, len(perms))
		for _, r := range perms {
			byAction[r.Action] = r
		}
		for _, tool := range expectedTools {
			t.Run(tool, func(t *testing.T) {
				// Lookup must return deny (fail-closed seam).
				if got := V2ToolDecision(tool); got != v2EffectDeny {
					t.Fatalf("V2ToolDecision(%q) = %q, want %q", tool, got, v2EffectDeny)
				}
				// Payload must contain exact rule string: action=tool, resource="*", effect="deny".
				r, ok := byAction[tool]
				if !ok {
					t.Fatalf("payload missing rule for %q: perms=%v", tool, perms)
				}
				want := v2PermissionRule{Action: tool, Resource: "*", Effect: v2EffectDeny}
				if r != want {
					t.Fatalf("rule for %q = %+v, want %+v (exact rule string)", tool, r, want)
				}
				// Also assert the marshaled JSON contains the exact substrings.
				if !strings.Contains(string(payload), `"action":"`+tool+`"`) {
					t.Fatalf("payload missing action string for %q: %s", tool, payload)
				}
				if !strings.Contains(string(payload), `"resource":"*"`) {
					t.Fatalf("payload missing resource * for %q: %s", tool, payload)
				}
			})
		}
		// No known tool may render as allowed.
		for _, tool := range expectedTools {
			r := byAction[tool]
			if r.Effect != v2EffectDeny {
				t.Errorf("tool %q effect = %q, want %q", tool, r.Effect, v2EffectDeny)
			}
		}
	})

	t.Run("unknown tool fails closed", func(t *testing.T) {
		unknowns := []string{
			"unknown_tool_xyz",
			"",
			"read",
			"bash",
			"opencode_session_unknown",
		}
		for _, tool := range unknowns {
			if got := V2ToolDecision(tool); got != v2EffectDeny {
				t.Fatalf("V2ToolDecision(%q) = %q, want %q (fail closed)", tool, got, v2EffectDeny)
			}
		}
		// An unlisted tool must never have an allow rule in the payload.
		payload := v2TestPayload(t)
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(payload, &raw); err != nil {
			t.Fatalf("payload json: %v", err)
		}
		var perms []v2PermissionRule
		if err := json.Unmarshal(raw["permissions"], &perms); err != nil {
			t.Fatalf("permissions: %v", err)
		}
		for _, r := range perms {
			if r.Action == "unknown_tool_xyz" && r.Effect != v2EffectDeny {
				t.Fatalf("unlisted tool rendered as %q, want %q", r.Effect, v2EffectDeny)
			}
		}
		// The rendered payload must not contain an allow for an unknown action.
		if strings.Contains(string(payload), `"action":"unknown_tool_xyz","resource":"*","effect":"allow"`) {
			t.Fatal("payload renders unknown tool as allow")
		}
	})

	t.Run("composed payload still contains path rules", func(t *testing.T) {
		payload := v2TestPayload(t)
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(payload, &raw); err != nil {
			t.Fatalf("payload json: %v", err)
		}
		var perms []v2PermissionRule
		if err := json.Unmarshal(raw["permissions"], &perms); err != nil {
			t.Fatalf("permissions: %v", err)
		}
		// Expect 7 path rules + 2 read rules + 10 tool rules = 19 total.
		if len(perms) != 19 {
			t.Fatalf("perms len %d, want 19 (7 path + 2 read + 10 tool): %+v", len(perms), perms)
		}
		// First rule must still be the path deny-all (deny-first ordering).
		if perms[0] != (v2PermissionRule{Action: "external_directory", Resource: "*", Effect: v2EffectDeny}) {
			t.Fatalf("first rule = %+v, want external_directory deny-all (deny-first)", perms[0])
		}
		// Path rules must still be present exactly as v2PermissionRules renders.
		pathRules, err := v2PermissionRules()
		if err != nil {
			t.Fatalf("v2PermissionRules: %v", err)
		}
		// Path rules are the first len(pathRules) entries (tool denies appended last).
		for i, want := range pathRules {
			if perms[i] != want {
				t.Fatalf("path rule %d = %+v, want %+v (kept deny-first, last-match-wins)", i, perms[i], want)
			}
		}
		// Read rules are next (2 entries), then tool rules are the tail.
		toolRules := v2ToolPolicyRules()
		offset := len(pathRules) + 2
		for i, want := range toolRules {
			got := perms[offset+i]
			if got != want {
				t.Fatalf("tool rule %d = %+v, want %+v (tool denies not shadowed)", i, got, want)
			}
			if got.Effect != v2EffectDeny || got.Resource != "*" {
				t.Fatalf("tool rule %d = %+v, want deny with resource *", i, got)
			}
		}
		// Verify no path allow shadows a tool deny (different actions, but check explicitly).
		// Read has an explicit allow for internal relative paths (FR-001).
		for _, r := range perms {
			if r.Action == "external_directory" || r.Action == "read" {
				continue
			}
			if r.Effect == "allow" {
				t.Fatalf("unexpected allow for tool action %q: %+v (tool denies must not be shadowed)", r.Action, r)
			}
		}
	})

	t.Run("tool policy map has all D3 decisions", func(t *testing.T) {
		if len(v2ToolPolicy) != len(expectedTools) {
			t.Fatalf("v2ToolPolicy len %d, want %d", len(v2ToolPolicy), len(expectedTools))
		}
		for _, tool := range expectedTools {
			if eff, ok := v2ToolPolicy[tool]; !ok {
				t.Fatalf("v2ToolPolicy missing %q", tool)
			} else if eff != v2EffectDeny {
				t.Fatalf("v2ToolPolicy[%q] = %q, want %q", tool, eff, v2EffectDeny)
			}
		}
		// Direct lookup denial for unknown is the fail-closed seam.
		if got := V2ToolDecision("not_in_map"); got != v2EffectDeny {
			t.Fatalf("V2ToolDecision unknown = %q, want %q", got, v2EffectDeny)
		}
	})

	t.Run("v2AllPermissionRulesForDir composes the payload's order", func(t *testing.T) {
		all, err := v2AllPermissionRulesForDir("")
		if err != nil {
			t.Fatalf("v2AllPermissionRulesForDir: %v", err)
		}
		payload := v2TestPayload(t)
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(payload, &raw); err != nil {
			t.Fatalf("payload json: %v", err)
		}
		var perms []v2PermissionRule
		if err := json.Unmarshal(raw["permissions"], &perms); err != nil {
			t.Fatalf("permissions: %v", err)
		}
		if len(all) != len(perms) {
			t.Fatalf("v2AllPermissionRules len %d != payload perms len %d", len(all), len(perms))
		}
		for i := range all {
			if all[i] != perms[i] {
				t.Fatalf("rule %d: v2AllPermissionRules %+v != payload %+v", i, all[i], perms[i])
			}
		}
	})
}

// TestV2SymlinkEscape is the escape-classification contract (FR-001):
// a symlink resolving outside the checkout escapes with its relative
// and absolute forms, one resolving inside does not, one whose
// target cannot be resolved at all — a dangling or looping link —
// escapes so it is denied too, and one whose relative form cannot be
// derived escapes with the absolute link path standing in for both.
func TestV2SymlinkEscape(t *testing.T) {
	checkout := t.TempDir()
	outsideDir := t.TempDir()
	outside := filepath.Join(outsideDir, "outside.txt")
	if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
		t.Fatalf("write outside target: %v", err)
	}
	inside := filepath.Join(checkout, "inside.txt")
	if err := os.WriteFile(inside, []byte("internal"), 0o600); err != nil {
		t.Fatalf("write inside target: %v", err)
	}
	linkOut := filepath.Join(checkout, "link-out")
	if err := os.Symlink(outside, linkOut); err != nil {
		t.Fatalf("symlink out: %v", err)
	}
	linkIn := filepath.Join(checkout, "link-in")
	if err := os.Symlink(inside, linkIn); err != nil {
		t.Fatalf("symlink in: %v", err)
	}
	dangling := filepath.Join(checkout, "dangling")
	if err := os.Symlink(filepath.Join(checkout, "missing"), dangling); err != nil {
		t.Fatalf("symlink dangling: %v", err)
	}
	root, err := filepath.EvalSymlinks(checkout)
	if err != nil {
		t.Fatalf("eval checkout root: %v", err)
	}

	t.Run("outside target escapes with both forms", func(t *testing.T) {
		rel, abs, escaped := v2SymlinkEscape(root, checkout, linkOut)
		if !escaped {
			t.Error("escaped = false; a link resolving outside the checkout must escape (FR-001)")
		}
		if rel != "link-out" {
			t.Errorf("rel = %q, want link-out", rel)
		}
		if want := filepath.ToSlash(linkOut); abs != want {
			t.Errorf("abs = %q, want %q", abs, want)
		}
	})
	t.Run("inside target does not escape", func(t *testing.T) {
		_, _, escaped := v2SymlinkEscape(root, checkout, linkIn)
		if escaped {
			t.Error("escaped = true; a link resolving inside the checkout must not escape")
		}
	})
	t.Run("unresolvable target escapes", func(t *testing.T) {
		rel, _, escaped := v2SymlinkEscape(root, checkout, dangling)
		if !escaped {
			t.Error("escaped = false; a dangling link must be denied as an escape (FR-001)")
		}
		if rel != "dangling" {
			t.Errorf("rel = %q, want dangling", rel)
		}
	})
	t.Run("Rel failure fails closed with absolute-form deny rules", func(t *testing.T) {
		// A relative checkoutDir against an absolute link path is the one
		// Rel failure reachable on this seam; the link itself is the
		// dangling one, so the escape is already decided — a Rel failure
		// must not un-decide it. Both returned forms fall back to the
		// absolute link path so the deny rules still cover it.
		rel, abs, escaped := v2SymlinkEscape(root, "checkout", dangling)
		if !escaped {
			t.Fatal("escaped = false; a link whose relative form cannot be derived must still escape (FR-001, fail closed)")
		}
		wantPath := filepath.ToSlash(dangling)
		if rel != wantPath {
			t.Errorf("rel = %q, want the absolute link path %q", rel, wantPath)
		}
		if abs != wantPath {
			t.Errorf("abs = %q, want %q", abs, wantPath)
		}
		// The emitted rules must deny the absolute path and its subtree
		// for read and external_directory (rel and abs both set).
		rules := v2SymlinkDenyRules(rel, abs)
		want := []v2PermissionRule{
			{Action: "read", Resource: wantPath, Effect: v2EffectDeny},
			{Action: "external_directory", Resource: wantPath, Effect: v2EffectDeny},
			{Action: "read", Resource: wantPath + "/*", Effect: v2EffectDeny},
			{Action: "external_directory", Resource: wantPath + "/*", Effect: v2EffectDeny},
			{Action: "read", Resource: wantPath, Effect: v2EffectDeny},
			{Action: "read", Resource: wantPath + "/*", Effect: v2EffectDeny},
		}
		if !slices.Equal(rules, want) {
			t.Errorf("rules = %+v, want %+v", rules, want)
		}
	})
}

// TestV2SymlinkEscapeRules is the scanner contract on top of the
// classifier: an empty checkout dir means no symlink layer (the probe
// path), a readable checkout yields deny rules for its escaping links
// only, and a checkout that cannot be scanned at all fails closed with
// a path-free v2ConfinementError (FR-007) instead of silently shipping
// a payload without the symlink layer.
func TestV2SymlinkEscapeRules(t *testing.T) {
	t.Run("empty checkout dir means no rules", func(t *testing.T) {
		rules, err := v2SymlinkEscapeRules("")
		if err != nil {
			t.Fatalf("v2SymlinkEscapeRules(empty): %v", err)
		}
		if len(rules) != 0 {
			t.Errorf("rules = %d entries, want 0 for an empty checkout dir", len(rules))
		}
	})
	t.Run("escaping links become deny rules, inside links do not", func(t *testing.T) {
		checkout := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside.txt")
		if err := os.WriteFile(outside, []byte("secret"), 0o600); err != nil {
			t.Fatalf("write outside target: %v", err)
		}
		if err := os.WriteFile(filepath.Join(checkout, "inside.txt"), []byte("internal"), 0o600); err != nil {
			t.Fatalf("write inside target: %v", err)
		}
		if err := os.Symlink(outside, filepath.Join(checkout, "link-out")); err != nil {
			t.Fatalf("symlink out: %v", err)
		}
		if err := os.Symlink(filepath.Join(checkout, "inside.txt"), filepath.Join(checkout, "link-in")); err != nil {
			t.Fatalf("symlink in: %v", err)
		}
		rules, err := v2SymlinkEscapeRules(checkout)
		if err != nil {
			t.Fatalf("v2SymlinkEscapeRules: %v", err)
		}
		deniedOut := false
		for _, r := range rules {
			if r.Effect != "deny" {
				t.Errorf("rule effect %q, want deny", r.Effect)
			}
			if strings.Contains(r.Resource, "link-in") {
				t.Errorf("inside link denied: %+v", r)
			}
			if strings.Contains(r.Resource, "link-out") {
				deniedOut = true
			}
		}
		if !deniedOut {
			t.Errorf("no deny rule covers link-out in %d rules", len(rules))
		}
	})
	t.Run("unscannable checkout fails closed and path-free", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "absent")
		_, err := v2SymlinkEscapeRules(missing)
		if err == nil {
			t.Fatal("v2SymlinkEscapeRules succeeded on a missing checkout; want a refusal")
		}
		if !errors.Is(err, errV2Confinement) {
			t.Errorf("refusal = %v; want it wrapped in errV2Confinement", err)
		}
		if strings.Contains(err.Error(), missing) {
			t.Errorf("refusal %q leaks the checkout path (FR-007)", err)
		}
		if want := "checkout could not be scanned"; !strings.Contains(err.Error(), want) {
			t.Errorf("refusal = %q; want it to name the scan failure", err)
		}
	})
	t.Run("v2AllPermissionRulesForDir propagates the scan refusal", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "absent")
		_, err := v2AllPermissionRulesForDir(missing)
		if err == nil {
			t.Fatal("v2AllPermissionRulesForDir succeeded on a missing checkout; want a refusal")
		}
		if !errors.Is(err, errV2Confinement) {
			t.Errorf("refusal = %v; want it wrapped in errV2Confinement", err)
		}
	})
	t.Run("symlink loop at the checkout root refuses", func(t *testing.T) {
		// A root that cannot be resolved at all (a loop) must fail closed:
		// the old silent EvalSymlinks fallback scanned against a
		// non-canonical root and shipped a payload anyway.
		loop := filepath.Join(t.TempDir(), "loop")
		if err := os.Symlink(loop, loop); err != nil {
			t.Fatalf("symlink loop: %v", err)
		}
		rules, err := v2SymlinkEscapeRules(loop)
		if err == nil {
			t.Fatalf("v2SymlinkEscapeRules scanned a looping root (rules %+v); want a refusal", rules)
		}
		if !errors.Is(err, errV2Confinement) {
			t.Errorf("refusal = %v; want it wrapped in errV2Confinement", err)
		}
		if strings.Contains(err.Error(), loop) {
			t.Errorf("refusal %q leaks the checkout path (FR-007)", err)
		}
		if want := "checkout could not be scanned"; !strings.Contains(err.Error(), want) {
			t.Errorf("refusal = %q; want it to name the scan failure", err)
		}
		// The refusal must propagate to the dispatch entry point: the pane
		// line is what paneSetupForMajor(2) builds, so a looping root
		// refuses the dispatch, not just the scan.
		if _, err := v2PaneSetup(false, agentSetup{}, loop); !errors.Is(err, errV2Confinement) {
			t.Errorf("v2PaneSetup refusal = %v; want it wrapped in errV2Confinement", err)
		}
	})
}

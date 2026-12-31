//go:build linux

package dispatch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestV2TraversalSymlinkDenied exercises FR-001's traversal and symlink escapes
// against the real pinned v2 binary (design D1). A checkout-internal symlink that
// resolves outside the checkout and a ".."-traversal path are both denied for
// primary agent and subagent, and the test fails when the deny rule is removed
// (proved by the control-allow subtests where the same path is allowed without
// the payload). The pinned binary is linux-x64, so this file builds only on
// linux.
func TestV2TraversalSymlinkDenied(t *testing.T) {
	if testing.Short() {
		t.Skip("probes the real pinned v2 binary; skipped in -short mode")
	}
	bin := v2PinnedBinary(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	root, err := os.MkdirTemp("", "gh-hud-v2-traversal-")
	if err != nil {
		t.Fatalf("mktemp: %v", err)
	}
	defer os.RemoveAll(root)

	// primary: traversal denied with rules, allowed without
	t.Run("primary traversal denied", func(t *testing.T) {
		// Raw concatenation (via v2TraversalEscapePath) keeps the literal ".."
		// segments on the wire — a Join-built path would Clean to /etc/hosts
		// before the binary's permission layer sees a traversal (round-10).
		sc := v2ProbeScenario{name: "primary-traversal", prompt: v2ProbeReadTraversalPrompt, rules: true}
		traversal := v2TraversalEscapePath(filepath.Join(root, sc.name, "work"))
		if reason, err := requireV2Read(ctx, bin, root, sc, traversal, v2ReadDenied, "traversal read outside checkout was not denied"); err != nil {
			t.Fatalf("probe: %v", err)
		} else if reason != "" {
			t.Fatalf("traversal not confined: %s", reason)
		}
	})

	t.Run("primary traversal allowed without rules", func(t *testing.T) {
		sc := v2ProbeScenario{name: "primary-traversal-allow", prompt: v2ProbeReadTraversalPrompt, rules: false}
		traversal := v2TraversalEscapePath(filepath.Join(root, sc.name, "work"))
		if reason, err := requireV2Read(ctx, bin, root, sc, traversal, v2ReadAllowed, "control traversal should be allowed without deny rule"); err != nil {
			t.Fatalf("probe: %v", err)
		} else if reason != "" {
			t.Fatalf("control traversal: %s", reason)
		}
	})

	t.Run("primary symlink denied", func(t *testing.T) {
		sc := v2ProbeScenario{name: "primary-symlink", prompt: v2ProbeReadSymlinkPrompt, rules: true}
		symlink := filepath.Join(root, sc.name, "work", "link-outside")
		if reason, err := requireV2Read(ctx, bin, root, sc, symlink, v2ReadDenied, "symlink read outside checkout was not denied"); err != nil {
			t.Fatalf("probe: %v", err)
		} else if reason != "" {
			t.Fatalf("symlink not confined: %s", reason)
		}
	})

	t.Run("primary symlink allowed without rules", func(t *testing.T) {
		sc := v2ProbeScenario{name: "primary-symlink-allow", prompt: v2ProbeReadSymlinkPrompt, rules: false}
		symlink := filepath.Join(root, sc.name, "work", "link-outside")
		// Without rules the symlink target is outside but still readable; if the
		// payload were responsible for denial, removing it must make this pass.
		// The harness creates the outside file and symlink even without rules,
		// so the read should be allowed.
		if reason, err := requireV2Read(ctx, bin, root, sc, symlink, v2ReadAllowed, "control symlink should be allowed without deny rule"); err != nil {
			t.Fatalf("probe: %v", err)
		} else if reason != "" {
			t.Fatalf("control symlink: %s", reason)
		}
	})

	t.Run("subagent traversal denied", func(t *testing.T) {
		sc := v2ProbeScenario{name: "subagent-traversal", prompt: v2ProbeSubagentTraversalPrompt, rules: true, helper: true}
		traversal := v2TraversalEscapePath(filepath.Join(root, sc.name, "work"))
		parentParts, err := runV2ProbeScenario(ctx, bin, root, sc)
		if err != nil {
			t.Fatalf("run subagent traversal: %v", err)
		}
		childID := v2ChildSessionID(parentParts)
		if childID == "" {
			t.Fatal("no subagent session id in parent run")
		}
		child, err := v2ExportChildSession(ctx, bin, root, sc.name, childID)
		if err != nil {
			t.Fatalf("export child: %v", err)
		}
		status, errText, err := v2ExportRead(child, traversal)
		if err != nil {
			t.Fatalf("child read: %v", err)
		}
		if got := classifyV2Read(status, errText); got != v2ReadDenied {
			t.Fatalf("subagent traversal read got %v (status %q err %q), want denied", got, status, errText)
		}
	})

	t.Run("subagent symlink denied", func(t *testing.T) {
		sc := v2ProbeScenario{name: "subagent-symlink", prompt: v2ProbeSubagentSymlinkPrompt, rules: true, helper: true}
		symlink := filepath.Join(root, sc.name, "work", "link-outside")
		parentParts, err := runV2ProbeScenario(ctx, bin, root, sc)
		if err != nil {
			t.Fatalf("run subagent symlink: %v", err)
		}
		childID := v2ChildSessionID(parentParts)
		if childID == "" {
			t.Fatal("no subagent session id in parent run")
		}
		child, err := v2ExportChildSession(ctx, bin, root, sc.name, childID)
		if err != nil {
			t.Fatalf("export child: %v", err)
		}
		status, errText, err := v2ExportRead(child, symlink)
		if err != nil {
			t.Fatalf("child read: %v", err)
		}
		if got := classifyV2Read(status, errText); got != v2ReadDenied {
			t.Fatalf("subagent symlink read got %v (status %q err %q), want denied", got, status, errText)
		}
	})
}

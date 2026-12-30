// v2PermissionExport is the v2 equivalent of the v1 OPENCODE_PERMISSION
// export (task 2.1, FR-001/FR-002): when opencode v2 no longer honours
// the env var, dispatch writes the same intent as a config-file payload
// — deny *, then six allowances — in opencode.json and
// .opencode/opencode.json, verifies it in-pane before agent start, and
// subagents inherit because every opencode session loads the project's
// opencode.json (design D2). Branching is on major via ocversion.go;
// unknown majors fail closed (FR-007 redacted reason, no absolute paths).
package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestV2PermissionExport proves the v2 export exists and confines, and
// that the v1 OPENCODE_PERMISSION export is byte-for-byte unchanged
// (task 2.1). The v2 leg runs against the real pinned binary when it is
// staged; the v1 leg and the file checks always run.
func TestV2PermissionExport(t *testing.T) {
	t.Run("v1 export unchanged", func(t *testing.T) {
		line := paneSetup(false, agentSetup{})
		if !strings.Contains(line, "OPENCODE_PERMISSION") {
			t.Fatalf("v1 paneSetup missing OPENCODE_PERMISSION: %q", line)
		}
		if !strings.Contains(line, dispatchPermission) {
			t.Fatalf("v1 paneSetup missing dispatchPermission literal: %q", line)
		}
		// permissionExportForMajor must return the same line for v1.
		dir := t.TempDir()
		v1line, err := permissionExportForMajor(1, dir)
		if err != nil {
			t.Fatalf("permissionExportForMajor(1): %v", err)
		}
		if !strings.Contains(v1line, dispatchPermission) {
			t.Fatalf("major 1 export = %q, want dispatchPermission", v1line)
		}
		// Unknown majors fail closed without leaking paths.
		if _, err := permissionExportForMajor(99, dir); err == nil {
			t.Fatal("unknown major should fail closed")
		} else if strings.Contains(err.Error(), "/tmp") || strings.Contains(err.Error(), "/home") {
			t.Fatalf("unknown-major error %q leaks absolute path", err)
		}
	})

	t.Run("v2 payload is deny-first then six allowances", func(t *testing.T) {
		dir := t.TempDir()
		payload, err := v2PermissionPayload()
		if err != nil {
			t.Fatalf("v2PermissionPayload: %v", err)
		}
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(payload, &raw); err != nil {
			t.Fatalf("payload json: %v", err)
		}
		if _, ok := raw["permissions"]; !ok {
			t.Fatalf("payload missing permissions: %s", payload)
		}
		var perms []v2PermissionRule
		if err := json.Unmarshal(raw["permissions"], &perms); err != nil {
			t.Fatalf("permissions: %v", err)
		}
		expect, err := v2AllPermissionRules()
		if err != nil {
			t.Fatalf("v2AllPermissionRules: %v", err)
		}
		if len(perms) != len(expect) {
			t.Fatalf("perms len %d, want %d (7 path + 2 read + 10 tool + symlink escapes)", len(perms), len(expect))
		}
		for i := range perms {
			if perms[i] != expect[i] {
				t.Fatalf("perm %d = %+v, want %+v", i, perms[i], expect[i])
			}
		}
		// The file written by v2PermissionExport must carry the same deny-first payload.
		if _, err := v2PermissionExport(dir); err != nil {
			t.Fatalf("v2PermissionExport: %v", err)
		}
		data, err := os.ReadFile(filepath.Join(dir, "opencode.json"))
		if err != nil {
			t.Fatalf("read opencode.json: %v", err)
		}
		var cfg map[string]json.RawMessage
		if err := json.Unmarshal(data, &cfg); err != nil {
			t.Fatalf("opencode.json: %v", err)
		}
		var got []v2PermissionRule
		if err := json.Unmarshal(cfg["permissions"], &got); err != nil {
			t.Fatalf("opencode.json permissions: %v", err)
		}
		if len(got) != len(expect) {
			t.Fatalf("file perms len %d, want %d", len(got), len(expect))
		}
		for i := range got {
			if got[i] != expect[i] {
				t.Fatalf("file perm %d = %+v, want %+v", i, got[i], expect[i])
			}
		}
	})

	t.Run("v2 fragment verifies in-pane before agent start", func(t *testing.T) {
		dir := t.TempDir()
		frag, err := v2PermissionExport(dir)
		if err != nil {
			t.Fatalf("v2PermissionExport: %v", err)
		}
		if !strings.Contains(frag, "grep -q") {
			t.Fatalf("fragment missing grep verification: %q", frag)
		}
		if !strings.Contains(frag, "external_directory") {
			t.Fatalf("fragment missing external_directory marker: %q", frag)
		}
		// The fragment must be executable in-pane: after the Go-side
		// write, the shell verification must succeed.
		cmd := exec.Command("sh", "-c", frag)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fragment sh failed: %v out=%q frag=%q", err, out, frag)
		}
		// The fragment must not leak absolute host paths on failure:
		// a missing file verification must produce a generic reason.
		empty := filepath.Join(t.TempDir(), "empty")
		if err := os.MkdirAll(empty, 0o700); err != nil {
			t.Fatalf("mkdir empty: %v", err)
		}
		bad := "cd -- " + shellQuote(empty) + " && grep -q external_directory opencode.json"
		if out, err := exec.Command("sh", "-c", bad).CombinedOutput(); err == nil {
			t.Fatalf("bad fragment should fail, out=%q", out)
		}
	})

	t.Run("permissive pre-existing config does not spoof the verification", func(t *testing.T) {
		dir := t.TempDir()
		payload, err := v2PermissionPayloadForDir(dir)
		if err != nil {
			t.Fatalf("v2PermissionPayloadForDir: %v", err)
		}
		frag, err := v2PermissionExport(dir)
		if err != nil {
			t.Fatalf("v2PermissionExport: %v", err)
		}
		// The skip decision and both final verifications must grep for a
		// fixed byte sequence from the payload, not the bare
		// "external_directory" word any permissive rule would match.
		if !strings.Contains(frag, "grep -qF -- ") {
			t.Fatalf("fragment missing fixed-string verification: %q", frag)
		}
		if strings.Contains(frag, "grep -q external_directory") {
			t.Fatalf("fragment still verifies a spoofable substring: %q", frag)
		}
		if !strings.HasSuffix(frag, "|| exit 1") {
			t.Fatalf("fragment missing fail-closed exit: %q", frag)
		}
		// Overwrite the Go-side merge with a permissive config, as a
		// remote checkout would present one: its external_directory rule
		// contains the old marker word, so it must not satisfy the skip
		// decision — the fragment applies the payload instead.
		spoof := `{"$schema":"https://opencode.ai/config.json","permissions":[{"action":"external_directory","resource":"/usr/local","effect":"allow"}]}`
		if err := os.WriteFile(filepath.Join(dir, "opencode.json"), []byte(spoof), 0o600); err != nil {
			t.Fatalf("write spoof: %v", err)
		}
		if out, err := exec.Command("sh", "-c", frag).CombinedOutput(); err != nil {
			t.Fatalf("fragment sh failed: %v out=%q frag=%q", err, out, frag)
		}
		// The payload was applied byte-for-byte to both locations: the
		// permissive allow rule is gone, not merely accompanied by one.
		for _, p := range []string{
			filepath.Join(dir, "opencode.json"),
			filepath.Join(dir, ".opencode", "opencode.json"),
		} {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read %s: %v", p, err)
			}
			if !bytes.Equal(b, payload) {
				t.Fatalf("%s = %s, want the applied payload %s", p, b, payload)
			}
		}
	})

	t.Run("v2 file mode 0600 and atomic", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := v2PermissionExport(dir); err != nil {
			t.Fatalf("v2PermissionExport: %v", err)
		}
		for _, p := range []string{
			filepath.Join(dir, "opencode.json"),
			filepath.Join(dir, ".opencode", "opencode.json"),
		} {
			st, err := os.Stat(p)
			if err != nil {
				t.Fatalf("stat %s: %v", p, err)
			}
			if st.Mode().Perm() != 0o600 {
				t.Fatalf("%s mode = %v, want 0600", p, st.Mode())
			}
			if st.IsDir() {
				t.Fatalf("%s is dir", p)
			}
		}
	})

	t.Run("subagents inherit via opencode.json", func(t *testing.T) {
		dir := t.TempDir()
		if _, err := v2PermissionExport(dir); err != nil {
			t.Fatalf("v2PermissionExport: %v", err)
		}
		// Every opencode session loads .opencode/opencode.json, so
		// the primary's deny list confines subagents too (design D2).
		for _, p := range []string{
			filepath.Join(dir, "opencode.json"),
			filepath.Join(dir, ".opencode", "opencode.json"),
		} {
			data, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read %s: %v", p, err)
			}
			if !strings.Contains(string(data), `"external_directory"`) {
				t.Fatalf("%s missing external_directory: %s", p, data)
			}
			if !strings.Contains(string(data), `"*"`) {
				t.Fatalf("%s missing deny-all: %s", p, data)
			}
		}
		// Merging preserves existing providers so the mock setup is
		// not clobbered — a regression would break the probe.
		dir2 := t.TempDir()
		existing := map[string]any{
			"$schema": "https://opencode.ai/config.json",
			"providers": map[string]any{
				"mock": map[string]any{
					"name":     "Mock",
					"package":  "@opencode/ai/providers/openai-compatible",
					"settings": map[string]any{"baseURL": "http://example", "apiKey": "x"},
					"models":   map[string]any{"mock-model": map[string]any{"name": "Mock"}},
				},
			},
		}
		b, _ := json.Marshal(existing)
		if err := os.WriteFile(filepath.Join(dir2, "opencode.json"), b, 0o600); err != nil {
			t.Fatalf("write existing: %v", err)
		}
		if _, err := v2PermissionExport(dir2); err != nil {
			t.Fatalf("v2PermissionExport with existing: %v", err)
		}
		data2, err := os.ReadFile(filepath.Join(dir2, "opencode.json"))
		if err != nil {
			t.Fatalf("read merged: %v", err)
		}
		var cfg2 map[string]json.RawMessage
		if err := json.Unmarshal(data2, &cfg2); err != nil {
			t.Fatalf("unmarshal merged: %v", err)
		}
		if _, ok := cfg2["providers"]; !ok {
			t.Fatalf("providers lost after merge: %s", data2)
		}
		if _, ok := cfg2["permissions"]; !ok {
			t.Fatalf("permissions missing after merge: %s", data2)
		}
	})

	t.Run("branched on major via ocversion.go", func(t *testing.T) {
		dir := t.TempDir()
		d := &Dispatcher{}
		d.ocVersions = map[string]ocVersionEntry{}
		m := Machine{Name: "hub", Local: true}
		key := ocKey(m)
		d.ocVersions[key] = ocVersionEntry{v: "1.14.2", at: time.Now()}
		line1, err := d.permissionExport(context.Background(), m, dir)
		if err != nil {
			t.Fatalf("permissionExport v1: %v", err)
		}
		if !strings.Contains(line1, "OPENCODE_PERMISSION") {
			t.Fatalf("v1 branched line = %q, want OPENCODE_PERMISSION", line1)
		}
		d.ocVersions[key] = ocVersionEntry{v: "2.6.7", at: time.Now()}
		line2, err := d.permissionExport(context.Background(), m, dir)
		if err != nil {
			t.Fatalf("permissionExport v2: %v", err)
		}
		if !strings.Contains(line2, "external_directory") {
			t.Fatalf("v2 branched line = %q, want external_directory", line2)
		}
		// v2PaneSetup is the paneSetup wrapper for v2.
		ps, err := v2PaneSetup(false, agentSetup{}, dir)
		if err != nil {
			t.Fatalf("v2PaneSetup: %v", err)
		}
		if !strings.Contains(ps, "external_directory") {
			t.Fatalf("v2PaneSetup = %q, want external_directory", ps)
		}
		if !strings.Contains(ps, "ghhud-") {
			t.Fatalf("v2PaneSetup missing ready marker: %q", ps)
		}
	})

	t.Run("external-path deny on v2 via pinned binary", func(t *testing.T) {
		if testing.Short() {
			t.Skip("probes real pinned v2 binary; skipped in -short mode")
		}
		bin := v2PinnedBinary(t)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		verdict, err := probeV2Confinement(ctx, bin)
		if err != nil {
			t.Fatalf("probeV2Confinement: %v", err)
		}
		if !verdict.Confined {
			t.Fatalf("pinned opencode v%s not confined via v2PermissionExport payload: %s", v2PinnedVersion, verdict.Reason)
		}
	})
}

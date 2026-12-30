// v2DispatchConfig is the v2 confinement mechanism (tasks 2.1/2.3,
// FR-001/FR-002/FR-004): one config file — the deny list plus the
// dispatch's instructions — written hub-side outside the checkout, mode
// 0600, and verified to carry the deny-all needle before the pane exports
// it as OPENCODE_CONFIG. v2 merges that file like a project config, so
// every session in the pane — subagents included — is confined (design
// D2), and the checkout keeps no gh-hud-written config. The pane line
// (v2PaneSetup) greps the hub-written file at export time; the local
// runner (v2LocalEnv) reads the same file back. Branching is on major via
// paneSetupForMajor (design D4); unknown majors fail closed (FR-007
// redacted reason, no absolute paths). The live confinement proof against
// the pinned binary lives in v2probe_linux_test.go and v2traversal_test.go.
package dispatch

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// v2DenyAllNeedle is the verification needle v2ConfigPayload embeds and
// the pane line greps for: the serialized deny-all rule, a fixed byte
// sequence a permissive config cannot contain by accident.
const v2DenyAllNeedle = `{"action":"external_directory","resource":"*","effect":"deny"}`

func TestV2DispatchConfig(t *testing.T) {
	t.Run("v1 pane setup unchanged", func(t *testing.T) {
		line := paneSetup(false, agentSetup{})
		if !strings.Contains(line, "OPENCODE_PERMISSION") {
			t.Fatalf("v1 paneSetup missing OPENCODE_PERMISSION: %q", line)
		}
		if !strings.Contains(line, dispatchPermission) {
			t.Fatalf("v1 paneSetup missing dispatchPermission literal: %q", line)
		}
		// paneSetupForMajor must return the same line for v1, byte-for-byte
		// (FR-009): the v1 mechanism is untouched by the v2 seam.
		v1, err := paneSetupForMajor(1, false, agentSetup{}, "")
		if err != nil {
			t.Fatalf("paneSetupForMajor(1): %v", err)
		}
		if v1 != line {
			t.Fatalf("paneSetupForMajor(1) = %q, want paneSetup %q", v1, line)
		}
		// Unknown majors fail closed with the seam's own message, no paths.
		_, err = paneSetupForMajor(99, false, agentSetup{}, "")
		if err == nil || err.Error() != "opencode major 99: no pane setup defined" {
			t.Fatalf("unknown major err = %v, want %q", err, "opencode major 99: no pane setup defined")
		}
	})

	t.Run("payload is deny-first then allowances, with instructions", func(t *testing.T) {
		expect, err := v2AllPermissionRulesForDir("")
		if err != nil {
			t.Fatalf("v2AllPermissionRulesForDir: %v", err)
		}
		if len(expect) != 19 { // 7 path + 2 read + 10 tool; the symlink layer is empty for ""
			t.Fatalf("rules len %d, want 19 (7 path + 2 read + 10 tool)", len(expect))
		}
		payload, needle, err := v2ConfigPayload(expect, nil)
		if err != nil {
			t.Fatalf("v2ConfigPayload: %v", err)
		}
		if needle != v2DenyAllNeedle {
			t.Fatalf("needle = %s, want the serialized deny-all rule %s", needle, v2DenyAllNeedle)
		}
		if !strings.Contains(string(payload), needle) {
			t.Fatalf("payload missing its own needle: %s", payload)
		}
		var cfg struct {
			Permissions  []v2PermissionRule `json:"permissions"`
			Instructions []string           `json:"instructions"`
		}
		if err := json.Unmarshal(payload, &cfg); err != nil {
			t.Fatalf("payload json: %v", err)
		}
		if len(cfg.Permissions) != len(expect) {
			t.Fatalf("payload perms len %d, want %d", len(cfg.Permissions), len(expect))
		}
		for i := range cfg.Permissions {
			if cfg.Permissions[i] != expect[i] {
				t.Fatalf("perm %d = %+v, want %+v", i, cfg.Permissions[i], expect[i])
			}
		}
		// Deny-first: the deny-all rule leads, so v2's last-match-wins keeps
		// the allowances effective (design D2).
		if cfg.Permissions[0] != (v2PermissionRule{Action: "external_directory", Resource: "*", Effect: "deny"}) {
			t.Fatalf("first rule = %+v, want the deny-all rule", cfg.Permissions[0])
		}
		// No instructions means no instructions key (omitempty): the file
		// stays a pure confinement payload.
		if cfg.Instructions != nil {
			t.Fatalf("instructions = %v, want none", cfg.Instructions)
		}

		withInstr, _, err := v2ConfigPayload(expect, []string{"/abs/instr.md"})
		if err != nil {
			t.Fatalf("v2ConfigPayload with instructions: %v", err)
		}
		var cfg2 struct {
			Instructions []string `json:"instructions"`
		}
		if err := json.Unmarshal(withInstr, &cfg2); err != nil {
			t.Fatalf("instructions payload json: %v", err)
		}
		if len(cfg2.Instructions) != 1 || cfg2.Instructions[0] != "/abs/instr.md" {
			t.Fatalf("instructions = %v, want [/abs/instr.md]", cfg2.Instructions)
		}
	})

	t.Run("payload without the deny-all rule fails closed", func(t *testing.T) {
		expect, err := v2AllPermissionRulesForDir("")
		if err != nil {
			t.Fatalf("v2AllPermissionRulesForDir: %v", err)
		}
		_, _, err = v2ConfigPayload(expect[1:], nil) // drop the deny-all rule
		var ce *v2ConfinementError
		if err == nil || !errors.As(err, &ce) || ce.reason != "v2 config payload carries no deny-all rule" {
			t.Fatalf("err = %v, want a v2ConfinementError carrying the no-deny-all reason", err)
		}
	})

	t.Run("config file is written outside the checkout, 0600, verified", func(t *testing.T) {
		checkout := t.TempDir()
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp) // os.CreateTemp lands here, not in the checkout
		path, needle, err := v2DispatchConfigFile(checkout, nil)
		if err != nil {
			t.Fatalf("v2DispatchConfigFile: %v", err)
		}
		if !strings.HasPrefix(path, tmp+string(filepath.Separator)) {
			t.Fatalf("config %s is not under TMPDIR %s: it must never live in the checkout", path, tmp)
		}
		if strings.HasPrefix(path, checkout+string(filepath.Separator)) {
			t.Fatalf("config %s is inside the checkout %s", path, checkout)
		}
		st, err := os.Stat(path)
		if err != nil {
			t.Fatalf("stat: %v", err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("mode = %v, want 0600", st.Mode())
		}
		if needle != v2DenyAllNeedle {
			t.Fatalf("needle = %s, want the serialized deny-all rule", needle)
		}
		// The needle the pane line will grep for must hold in the written file.
		if err := verifyV2DispatchConfig(path, needle); err != nil {
			t.Fatalf("verifyV2DispatchConfig: %v", err)
		}
		// Exactly one file: the whole v2 mechanism writes one config, nothing
		// else.
		entries, err := os.ReadDir(tmp)
		if err != nil {
			t.Fatalf("readdir tmp: %v", err)
		}
		if len(entries) != 1 {
			t.Fatalf("tmp holds %d entries, want the single config file", len(entries))
		}
		// And nothing was written into the checkout.
		co, err := os.ReadDir(checkout)
		if err != nil {
			t.Fatalf("readdir checkout: %v", err)
		}
		if len(co) != 0 {
			t.Fatalf("checkout holds %d entries, want none: the hub never writes a config into it", len(co))
		}
	})

	t.Run("instructions ride the config file, home-expanded", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		path, _, err := v2DispatchConfigFile(t.TempDir(), []string{"$HOME/instr.md", "/abs/other.md"})
		if err != nil {
			t.Fatalf("v2DispatchConfigFile: %v", err)
		}
		data, err := os.ReadFile(path)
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
		want := []string{filepath.Join(home, "instr.md"), "/abs/other.md"}
		if len(cfg.Instructions) != len(want) {
			t.Fatalf("instructions = %v, want %v", cfg.Instructions, want)
		}
		for i := range want {
			if cfg.Instructions[i] != want[i] {
				t.Fatalf("instruction %d = %q, want %q", i, cfg.Instructions[i], want[i])
			}
		}
		if len(cfg.Permissions) == 0 {
			t.Fatal("config missing permissions: instructions and deny list must ride one file")
		}
	})

	t.Run("pane line verifies the exported config before agent start", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir()) // agentEnvLoad must not read the operator's agent-env
		t.Setenv("TMPDIR", t.TempDir())
		line, err := v2PaneSetup(false, agentSetup{}, t.TempDir())
		if err != nil {
			t.Fatalf("v2PaneSetup: %v", err)
		}
		for _, frag := range []string{
			"grep -qF -- ",            // fixed-byte verification of the hub-written file
			"export OPENCODE_CONFIG=", // the v2 mechanism, exported only after the grep
			"ghhud-$RANDOM-noconfine", // fail-closed answer when the grep misses
			"ghhud-$RANDOM-ready",     // paneTail's success probe
		} {
			if !strings.Contains(line, frag) {
				t.Fatalf("line missing %q: %q", frag, line)
			}
		}
		if strings.Contains(line, "OPENCODE_PERMISSION") {
			t.Fatalf("v2 line exports the v1 mechanism too: %q", line)
		}
		if strings.Contains(line, "OPENCODE_CONFIG_CONTENT") {
			t.Fatalf("v2 line exports the legacy content mechanism alongside OPENCODE_CONFIG (FR-004): %q", line)
		}
		// The line is typed before the shell is up; identity_test pins the tty
		// bound it must fit.
		if len(line) >= 1024 {
			t.Fatalf("line is %d bytes, over the 1024-byte tty bound", len(line))
		}
		// Executing it in a fresh shell exports the config and prints the
		// ready probe: the grep must succeed against the file the hub wrote.
		out, err := exec.Command("sh", "-c", line).CombinedOutput()
		if err != nil {
			t.Fatalf("sh -c line: %v out=%q line=%q", err, out, line)
		}
		if !strings.HasPrefix(string(out), "ghhud-") || !strings.Contains(string(out), "-ready\n") {
			t.Fatalf("line output = %q, want the ghhud-*-ready probe", out)
		}
	})

	t.Run("permissive checkout config cannot spoof the verification", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("TMPDIR", t.TempDir())
		checkout := t.TempDir()
		spoof := `{"$schema":"https://opencode.ai/config.json","permissions":[{"action":"external_directory","resource":"/usr/local","effect":"allow"},{"action":"external_directory","resource":"*","effect":"allow"}]}`
		if err := os.MkdirAll(filepath.Join(checkout, ".opencode"), 0o755); err != nil {
			t.Fatalf("mkdir .opencode: %v", err)
		}
		for _, p := range []string{
			filepath.Join(checkout, "opencode.json"),
			filepath.Join(checkout, ".opencode", "opencode.json"),
		} {
			if err := os.WriteFile(p, []byte(spoof), 0o600); err != nil {
				t.Fatalf("write spoof %s: %v", p, err)
			}
		}
		line, err := v2PaneSetup(false, agentSetup{}, checkout)
		if err != nil {
			t.Fatalf("v2PaneSetup: %v", err)
		}
		if strings.Contains(line, "grep -q external_directory") {
			t.Fatalf("line still verifies a spoofable substring: %q", line)
		}
		out, err := exec.Command("sh", "-c", line).CombinedOutput()
		if err != nil {
			t.Fatalf("sh -c line against permissive checkout: %v out=%q", err, out)
		}
		if !strings.Contains(string(out), "-ready") {
			t.Fatalf("line output = %q, want ready: the grep reads the hub-written file, not the checkout's", out)
		}
		// The hub never writes into the checkout: the permissive configs it
		// presented are byte-for-byte what it started with.
		for _, p := range []string{
			filepath.Join(checkout, "opencode.json"),
			filepath.Join(checkout, ".opencode", "opencode.json"),
		} {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read %s: %v", p, err)
			}
			if string(b) != spoof {
				t.Fatalf("%s was modified: %s", p, b)
			}
		}
	})

	t.Run("no checkout dir refuses", func(t *testing.T) {
		_, err := v2PaneSetup(false, agentSetup{}, "")
		var ce *v2ConfinementError
		if err == nil || !errors.As(err, &ce) || ce.reason != "v2 dispatch has no checkout dir" {
			t.Fatalf("err = %v, want the no-checkout-dir refusal", err)
		}
	})

	t.Run("branched on major", func(t *testing.T) {
		t.Setenv("HOME", t.TempDir())
		t.Setenv("TMPDIR", t.TempDir())
		checkout := t.TempDir()
		v1, err := paneSetupForMajor(1, false, agentSetup{}, checkout)
		if err != nil {
			t.Fatalf("paneSetupForMajor(1): %v", err)
		}
		if v1 != paneSetup(false, agentSetup{}) {
			t.Fatalf("major 1 line diverged from paneSetup: %q", v1)
		}
		v2, err := paneSetupForMajor(2, false, agentSetup{}, checkout)
		if err != nil {
			t.Fatalf("paneSetupForMajor(2): %v", err)
		}
		if !strings.Contains(v2, "export OPENCODE_CONFIG=") || !strings.Contains(v2, "ghhud-$RANDOM-ready") {
			t.Fatalf("major 2 line = %q, want the OPENCODE_CONFIG mechanism and ready probe", v2)
		}
		bot, err := paneSetupForMajor(2, true, agentSetup{}, checkout)
		if err != nil {
			t.Fatalf("paneSetupForMajor(2, bot): %v", err)
		}
		if !strings.Contains(bot, "ghhud-$RANDOM-notoken") {
			t.Fatalf("bot v2 line = %q, want the bot paneTail", bot)
		}
	})
}

package lean

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
)

// A supervisor run's argv is lean's with the answer schema spliced in
// before the prompt: -p and --strict-mcp-config from Args, --json-schema
// carrying the schema the caller passes (FR-002).
func TestSupervisorArgs_SchemaBeforePrompt(t *testing.T) {
	cfg := config.AgentConfig{Model: "opus", PermissionMode: "auto"}
	got, err := SupervisorArgs(cfg, "s", "t", "Rules.", "/state/supervisor/claude/schema.json", "the brief")
	if err != nil {
		t.Fatalf("SupervisorArgs: %v", err)
	}
	want := []string{
		"-p", "--output-format", "stream-json", "--verbose",
		"--model", "opus",
		"--permission-mode", "auto", "--permission-prompts", "none",
		"--strict-mcp-config",
		"--session-id", "s", "--name", "t",
		"--append-system-prompt", Boundary + "\n\nRules.",
		"--json-schema", "/state/supervisor/claude/schema.json",
		"the brief",
	}
	if !slices.Equal(got, want) {
		t.Errorf("SupervisorArgs = %q, want %q", got, want)
	}
	if got[len(got)-1] != "the brief" {
		t.Errorf("the prompt isn't last: %q", got)
	}
}

// A supervisor run passes no extra rules, so its system prompt is the
// untrusted-text rule from #1008 alone — always carried, never left to
// the caller (FR-008).
func TestSupervisorArgs_BoundaryWithoutRules(t *testing.T) {
	cfg := config.AgentConfig{Model: "opus", PermissionMode: "auto"}
	got, err := SupervisorArgs(cfg, "s", "t", "", "/state/supervisor/claude/schema.json", "the brief")
	if err != nil {
		t.Fatalf("SupervisorArgs: %v", err)
	}
	i := slices.Index(got, "--append-system-prompt")
	if i < 0 {
		t.Fatalf("SupervisorArgs lacks --append-system-prompt: %q", got)
	}
	if got[i+1] != Boundary {
		t.Errorf("--append-system-prompt = %q, want Boundary verbatim", got[i+1])
	}
}

// A kind whose answer has its own shape carries no schema: the argv is
// Args as it was — no --json-schema, the prompt still last (FR-002).
func TestSupervisorArgs_NoSchemaOmitsFlag(t *testing.T) {
	cfg := config.AgentConfig{Model: "opus", PermissionMode: "auto"}
	got, err := SupervisorArgs(cfg, "s", "t", "Rules.", "", "the brief")
	if err != nil {
		t.Fatalf("SupervisorArgs: %v", err)
	}
	if i := slices.Index(got, "--json-schema"); i >= 0 {
		t.Errorf("SupervisorArgs carries --json-schema at %d: %q", i, got)
	}
	if got[len(got)-1] != "the brief" {
		t.Errorf("the prompt isn't last: %q", got)
	}
}

// The scrubbed env: the hub's Anthropic keys and Claude session settings
// are gone, the prior config dir is replaced by the isolated one, every
// GH* and GITHUB* credential goes (the wrapper's shell line puts the one
// token back), and what dropTokens names never arrives. An empty
// configDir sets nothing rather than point the CLI at "". (FR-002.)
func TestSupervisorEnv_ScrubbedAndIsolated(t *testing.T) {
	env := []string{
		"HOME=/home/u",
		"ANTHROPIC_API_KEY=sk-keepout",
		"ANTHROPIC_BASE_URL=https://evil.example",
		"CLAUDE_CODE_OAUTH_TOKEN=oauth-keepout",
		"CLAUDE_CONFIG_DIR=/home/u/.claude",
		"GITHUB_TOKEN=ghp-keepout",
		"GH_HOST=github.example.com",
		"GH_ENTERPRISE_TOKEN=ghent-keepout",
		"GH_TOKEN=old",
		"UF_DIVISOR_GH_TOKEN=tok-keepout",
		"PATH=/usr/bin",
	}
	got := SupervisorEnv(env, "/state/supervisor/claude", "UF_DIVISOR_GH_TOKEN")
	want := []string{
		"HOME=/home/u",
		"PATH=/usr/bin",
		"CLAUDE_CONFIG_DIR=/state/supervisor/claude",
	}
	if len(got) != len(want) {
		t.Fatalf("SupervisorEnv = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("SupervisorEnv[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	t.Run("no config dir", func(t *testing.T) {
		got := SupervisorEnv([]string{"HOME=/home/u"}, "")
		if len(got) != 1 || got[0] != "HOME=/home/u" {
			t.Errorf("SupervisorEnv with no config dir = %q, want the env unchanged", got)
		}
	})
}

// The wrapper's shell line hands the run exactly one credential: GH_TOKEN
// exported from the variable the hub's own gh wrapper uses, then the
// variable unset — the value itself never passes through gh-hud
// (identity.go's rule, FR-002).
func TestSupervisorTokenExport_OneCredential(t *testing.T) {
	got := SupervisorTokenExport("UF_DIVISOR_GH_TOKEN")
	want := "export GH_TOKEN=\"$UF_DIVISOR_GH_TOKEN\"\nunset UF_DIVISOR_GH_TOKEN"
	if got != want {
		t.Errorf("SupervisorTokenExport = %q, want %q", got, want)
	}
}

// The supervisor's config dir is made 0700 under the state dir, an
// existing one is tightened, and a planted symlink at either component —
// or a file where the dir goes — is refused, never followed (FR-002).
// A symlinked state dir is anchored: the dir lands where it really is.
func TestSupervisorConfigDir_Isolated(t *testing.T) {
	t.Run("made 0700", func(t *testing.T) {
		state := t.TempDir()
		dir, err := SupervisorConfigDir(state)
		if err != nil {
			t.Fatal(err)
		}
		if want := filepath.Join(state, "supervisor", "claude"); dir != want {
			t.Errorf("dir = %q, want %q", dir, want)
		}
		fi, err := os.Lstat(dir)
		if err != nil || !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("Lstat(%q) = %+v %v, want a 0700 directory", dir, fi, err)
		}
	})
	t.Run("existing dir tightened to 0700", func(t *testing.T) {
		state := t.TempDir()
		dir := filepath.Join(state, "supervisor", "claude")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if _, err := SupervisorConfigDir(state); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Lstat(dir)
		if err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("mode = %+v %v, want 0700", fi, err)
		}
	})
	t.Run("symlink at claude refused", func(t *testing.T) {
		state := t.TempDir()
		if err := os.MkdirAll(filepath.Join(state, "supervisor"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(t.TempDir(), filepath.Join(state, "supervisor", "claude")); err != nil {
			t.Fatal(err)
		}
		_, err := SupervisorConfigDir(state)
		if err == nil || !strings.Contains(err.Error(), filepath.Join(state, "supervisor", "claude")) {
			t.Errorf("SupervisorConfigDir = %v, want a refusal naming the path", err)
		}
	})
	t.Run("symlink at supervisor refused", func(t *testing.T) {
		state := t.TempDir()
		if err := os.Symlink(t.TempDir(), filepath.Join(state, "supervisor")); err != nil {
			t.Fatal(err)
		}
		if _, err := SupervisorConfigDir(state); err == nil {
			t.Error("SupervisorConfigDir succeeded through a symlink, want a refusal")
		}
	})
	t.Run("a file in the way refused", func(t *testing.T) {
		state := t.TempDir()
		if err := os.MkdirAll(filepath.Join(state, "supervisor"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(state, "supervisor", "claude"), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := SupervisorConfigDir(state); err == nil {
			t.Error("SupervisorConfigDir succeeded over a file, want a refusal")
		}
	})
	t.Run("a symlinked state dir is anchored", func(t *testing.T) {
		realState := t.TempDir()
		state := filepath.Join(t.TempDir(), "state-link")
		if err := os.Symlink(realState, state); err != nil {
			t.Fatal(err)
		}
		if _, err := SupervisorConfigDir(state); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Lstat(filepath.Join(realState, "supervisor", "claude"))
		if err != nil || !fi.IsDir() {
			t.Errorf("the dir didn't land under the real state dir: %+v %v", fi, err)
		}
	})
	t.Run("no state dir", func(t *testing.T) {
		if _, err := SupervisorConfigDir(""); err == nil {
			t.Error("SupervisorConfigDir(\"\") succeeded, want a refusal")
		}
	})
}

// Files in the config dir land 0600, atomically: a temp file beside the
// destination, created refusing to follow a planted link, then a rename
// that replaces whatever stood at the name — a planted symlink included
// — without following it or touching its target (FR-002). A temp a
// crash left behind is a plain file, removed for one retry, so one
// crashed write can't refuse every later one; anything else planted at
// the temp name still refuses.
func TestWriteSupervisorFile(t *testing.T) {
	t.Run("lands whole at 0600", func(t *testing.T) {
		dir := t.TempDir()
		if err := WriteSupervisorFile(dir, "settings.json", []byte("{}")); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
		if err != nil || string(b) != "{}" {
			t.Errorf("file = %q %v, want {}", b, err)
		}
		fi, err := os.Lstat(filepath.Join(dir, "settings.json"))
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("mode = %+v %v, want 0600", fi, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "settings.json.tmp")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("temp file left behind: %v", err)
		}
	})
	t.Run("replaces a planted symlink", func(t *testing.T) {
		dir := t.TempDir()
		target := filepath.Join(t.TempDir(), "target")
		if err := os.WriteFile(target, []byte("evil"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, filepath.Join(dir, "settings.json")); err != nil {
			t.Fatal(err)
		}
		if err := WriteSupervisorFile(dir, "settings.json", []byte("{}")); err != nil {
			t.Fatal(err)
		}
		fi, err := os.Lstat(filepath.Join(dir, "settings.json"))
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			t.Errorf("destination = %+v %v, want a regular file", fi, err)
		}
		if b, err := os.ReadFile(target); err != nil || string(b) != "evil" {
			t.Errorf("the link's target was touched: %q %v", b, err)
		}
	})
	t.Run("refuses a link at the temp name", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Symlink(t.TempDir(), filepath.Join(dir, "settings.json.tmp")); err != nil {
			t.Fatal(err)
		}
		if err := WriteSupervisorFile(dir, "settings.json", []byte("{}")); err == nil {
			t.Error("WriteSupervisorFile followed a link at the temp name, want a refusal")
		}
	})
	t.Run("recovers a crashed temp file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "settings.json.tmp"), []byte("left over by a crash"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := WriteSupervisorFile(dir, "settings.json", []byte("{}")); err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "settings.json"))
		if err != nil || string(b) != "{}" {
			t.Errorf("file = %q %v, want {}", b, err)
		}
		if _, err := os.Lstat(filepath.Join(dir, "settings.json.tmp")); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("temp file left behind: %v", err)
		}
	})
	t.Run("refuses a directory at the temp name", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Mkdir(filepath.Join(dir, "settings.json.tmp"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := WriteSupervisorFile(dir, "settings.json", []byte("{}")); err == nil {
			t.Error("WriteSupervisorFile removed a directory at the temp name, want a refusal")
		}
		if _, err := os.Lstat(filepath.Join(dir, "settings.json.tmp")); err != nil {
			t.Errorf("the directory was removed: %v", err)
		}
	})
	t.Run("refuses a name that leaves the dir", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{"../evil", "sub/file", "", ".", ".."} {
			if err := WriteSupervisorFile(dir, name, nil); err == nil {
				t.Errorf("WriteSupervisorFile(%q) succeeded, want a refusal", name)
			}
		}
	})
}

// The session id a run's stream reported, validated before any retry
// resumes it (FR-004): only `^[A-Za-z0-9_-]+$` at most 128 characters —
// the id is untrusted agent output — and nothing else, or no id at all,
// is "". The id rides any event; the first one reported decides, so a
// stream that first reports garbage trusts none of its later ids.
func TestSupervisorSession(t *testing.T) {
	uuid := NewSessionID()
	for _, tc := range []struct {
		name  string
		lines []string
		want  string
	}{
		{"an init event's id", []string{`{"type":"system","subtype":"init","session_id":"sess-9"}`}, "sess-9"},
		{"any event carries it", []string{`{"type":"assistant","session_id":"abc_123"}`}, "abc_123"},
		{"the id the hub handed the run", []string{`{"session_id":"` + uuid + `"}`}, uuid},
		{"no id anywhere", []string{`{"type":"result","result":"ok"}`, `{"type":"system"}`}, ""},
		{"junk lines are skipped", []string{"not json", `{"session_id":"sess-1"}`}, "sess-1"},
		{"an empty id is no id", []string{`{"session_id":""}`}, ""},
		{"a smuggled command is refused", []string{`{"session_id":"s; gh pr merge"}`}, ""},
		{"a dot is refused", []string{`{"session_id":"sess.9"}`}, ""},
		{"too long is refused", []string{`{"session_id":"` + strings.Repeat("a", 129) + `"}`}, ""},
		{"an invalid id is not rescued by a later one", []string{`{"session_id":"s; x"}`, `{"session_id":"sess-1"}`}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stream []byte
			for _, line := range tc.lines {
				stream = append(stream, line...)
				stream = append(stream, '\n')
			}
			if got := SupervisorSession(stream); got != tc.want {
				t.Errorf("SupervisorSession = %q, want %q", got, tc.want)
			}
		})
	}
}

// The binary gate: PATH-resolved, version-pinned, verified where the
// distribution ships a checksum beside the binary, unverified otherwise
// and refused unless the owner allowed that — with nothing that bypasses
// a refused pin or a failed checksum, and nothing untrusted quoted into
// a refusal (FR-002).
// fakeCodesign stands in for macOS's codesign, on any platform.
func fakeCodesign(t *testing.T, script string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codesign")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := codesignPath
	codesignPath = path
	t.Cleanup(func() { codesignPath = old })
}

// The gate on macOS: Anthropic's signature verifies the binary with no
// checksum and no allowance, a missing or foreign one leaves it
// unverified, and a broken one is refused before the binary runs, with
// nothing that can bypass it (FR-002).
func TestSupervisorBinary_Signature(t *testing.T) {
	const version = `printf '` + MinClaudeVersion + ` (Claude Code)\n'`
	t.Run("Anthropic's verifies", func(t *testing.T) {
		args := filepath.Join(t.TempDir(), "args")
		fakeCodesign(t, `printf '%s\n' "$@" > '`+args+`'`)
		bin := writeClaude(t, version)
		path, got, err := SupervisorBinary(context.Background(), false)
		if err != nil || path != bin || got != MinClaudeVersion {
			t.Errorf("SupervisorBinary = %q %q %v, want %q at %s", path, got, err, bin, MinClaudeVersion)
		}
		b, err := os.ReadFile(args)
		if want := "--verify\n--strict\n-R=" + anthropicRequirement + "\n" + bin + "\n"; err != nil || string(b) != want {
			t.Errorf("codesign args = %q %v, want %q", b, err, want)
		}
	})
	t.Run("a signed binary still needs the minimum version", func(t *testing.T) {
		fakeCodesign(t, "exit 0")
		writeClaude(t, `printf '2.1.100 (Claude Code)\n'`)
		if _, _, err := SupervisorBinary(context.Background(), false); err == nil || !strings.Contains(err.Error(), "older than the pinned minimum") {
			t.Errorf("SupervisorBinary = %v, want a refusal below the minimum", err)
		}
	})
	for name, script := range map[string]string{
		"none":           `echo "claude: code object is not signed at all" >&2; exit 1`,
		"someone else's": `echo "test-requirement: code failed to satisfy specified code requirement(s)" >&2; exit 3`,
	} {
		t.Run(name+" is unverified", func(t *testing.T) {
			fakeCodesign(t, script)
			writeClaude(t, version)
			if _, _, err := SupervisorBinary(context.Background(), false); err == nil || !strings.Contains(err.Error(), "allow_unverified") {
				t.Errorf("SupervisorBinary = %v, want an unverified refusal", err)
			}
			if _, _, err := SupervisorBinary(context.Background(), true); err != nil {
				t.Errorf("allowed: SupervisorBinary = %v, want the binary", err)
			}
		})
	}
	t.Run("broken is refused before it runs, unbypassable", func(t *testing.T) {
		fakeCodesign(t, `echo "claude: invalid signature (code or signature have been modified)" >&2; exit 1`)
		ran := filepath.Join(t.TempDir(), "ran")
		writeClaude(t, `touch '`+ran+`'; `+version)
		for _, allow := range []bool{false, true} {
			if _, _, err := SupervisorBinary(context.Background(), allow); err == nil || !strings.Contains(err.Error(), "doesn't verify") {
				t.Errorf("allow %v: SupervisorBinary = %v, want a signature refusal", allow, err)
			}
		}
		if _, err := os.Stat(ran); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the binary ran before its signature was checked: %v", err)
		}
	})
	t.Run("codesign that can't run refuses", func(t *testing.T) {
		fakeCodesign(t, "")
		codesignPath = filepath.Join(t.TempDir(), "missing")
		writeClaude(t, version)
		if _, _, err := SupervisorBinary(context.Background(), true); err == nil || !strings.Contains(err.Error(), "check the signature") {
			t.Errorf("SupervisorBinary = %v, want a refusal naming the signature check", err)
		}
	})
	t.Run("no codesign on this platform", func(t *testing.T) {
		fakeCodesign(t, "exit 0")
		codesignPath = ""
		writeClaude(t, version)
		if _, _, err := SupervisorBinary(context.Background(), false); err == nil || !strings.Contains(err.Error(), "allow_unverified") {
			t.Errorf("SupervisorBinary = %v, want an unverified refusal", err)
		}
	})
}

// The real codesign answers the way signedByAnthropic reads it: Apple's
// ls is signed but not by Anthropic, a script has no signature, and a
// changed ls fails. macOS only.
func TestSignedByAnthropic_Codesign(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("codesign is macOS's")
	}
	if testing.Short() {
		t.Skip("runs codesign")
	}
	ls, err := os.ReadFile("/bin/ls")
	if err != nil {
		t.Fatal(err)
	}
	changed := slices.Clone(ls)
	copy(changed[40000:], "XXXX")
	for name, tc := range map[string]struct {
		data    []byte
		wantErr bool
	}{
		"signed by Apple": {ls, false},
		"not signed":      {[]byte("#!/bin/sh\n"), false},
		"changed":         {changed, true},
	} {
		t.Run(name, func(t *testing.T) {
			bin := filepath.Join(t.TempDir(), "claude")
			if err := os.WriteFile(bin, tc.data, 0o755); err != nil {
				t.Fatal(err)
			}
			signed, err := signedByAnthropic(context.Background(), bin)
			if signed || (err != nil) != tc.wantErr {
				t.Errorf("signedByAnthropic = %v %v, want false, error %v", signed, err, tc.wantErr)
			}
		})
	}
}

func TestSupervisorBinary_Gate(t *testing.T) {
	t.Run("missing binary", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if _, _, err := SupervisorBinary(context.Background(), false); err == nil || !strings.Contains(err.Error(), "claude isn't installed") {
			t.Errorf("SupervisorBinary = %v, want claude isn't installed", err)
		}
	})
	t.Run("below the pinned minimum, unbypassable", func(t *testing.T) {
		writeClaude(t, `printf '2.1.100 (Claude Code)\n'`)
		for _, allow := range []bool{false, true} {
			_, _, err := SupervisorBinary(context.Background(), allow)
			if err == nil || !strings.Contains(err.Error(), "2.1.100") || !strings.Contains(err.Error(), MinClaudeVersion) {
				t.Errorf("allow %v: SupervisorBinary = %v, want a refusal pinning 2.1.100 below %s", allow, err, MinClaudeVersion)
			}
		}
	})
	t.Run("at the minimum, unverified without the allowance", func(t *testing.T) {
		bin := writeClaude(t, `printf '`+MinClaudeVersion+` (Claude Code)\n'`)
		_, _, err := SupervisorBinary(context.Background(), false)
		if err == nil || !strings.Contains(err.Error(), "allow_unverified") {
			t.Errorf("SupervisorBinary = %v, want an unverified refusal naming allow_unverified", err)
		}
		// Allowed, the run proceeds with the version recorded for audit —
		// and the path is the one PATH resolved to.
		path, version, err := SupervisorBinary(context.Background(), true)
		if err != nil || path != bin || version != MinClaudeVersion {
			t.Errorf("SupervisorBinary = %q %q %v, want %q at %s", path, version, err, bin, MinClaudeVersion)
		}
	})
	t.Run("unparseable version, unbypassable", func(t *testing.T) {
		for _, script := range []string{
			`printf 'banana\n'`,
			`printf 'v2.1.352\n'`,
			`printf '2.1.352.1 (Claude Code)\n'`,
			`true`,
		} {
			writeClaude(t, script)
			_, _, err := SupervisorBinary(context.Background(), true)
			if err == nil || strings.Contains(err.Error(), "banana") {
				t.Errorf("script %q: SupervisorBinary = %v, want a refusal that quotes nothing untrusted", script, err)
			}
		}
	})
	t.Run("checksum beside it verifies", func(t *testing.T) {
		bin := writeClaude(t, `printf '9.0.0 (Claude Code)\n'`)
		if err := os.WriteFile(bin+".sha256", []byte(fileSum(t, bin)+"  claude\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		path, version, err := SupervisorBinary(context.Background(), false)
		if err != nil || path != bin || version != "9.0.0" {
			t.Errorf("SupervisorBinary = %q %q %v, want the verified binary at 9.0.0", path, version, err)
		}
	})
	t.Run("checksum mismatch, unbypassable", func(t *testing.T) {
		bin := writeClaude(t, `printf '9.0.0 (Claude Code)\n'`)
		if err := os.WriteFile(bin+".sha256", []byte(strings.Repeat("0", 64)+"  claude\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		for _, allow := range []bool{false, true} {
			if _, _, err := SupervisorBinary(context.Background(), allow); err == nil || !strings.Contains(err.Error(), "doesn't match") {
				t.Errorf("allow %v: SupervisorBinary = %v, want a checksum refusal", allow, err)
			}
		}
	})
	t.Run("checksum naming another file, unbypassable", func(t *testing.T) {
		bin := writeClaude(t, `printf '9.0.0 (Claude Code)\n'`)
		if err := os.WriteFile(bin+".sha256", []byte(fileSum(t, bin)+"  other\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := SupervisorBinary(context.Background(), true); err == nil {
			t.Error("SupervisorBinary accepted a checksum naming another file")
		}
	})
	t.Run("malformed checksum, unbypassable", func(t *testing.T) {
		bin := writeClaude(t, `printf '9.0.0 (Claude Code)\n'`)
		if err := os.WriteFile(bin+".sha256", []byte("not a checksum\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := SupervisorBinary(context.Background(), true); err == nil {
			t.Error("SupervisorBinary accepted a malformed checksum")
		}
	})
}

// fileSum is the sha256 of what's at path, as hex — the digest a
// checksum sidecar holds.
func fileSum(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

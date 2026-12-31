// The dispatch-v2-confinement change pins the v2 binary it proves confinement
// against by content, never by a mutable tag (FR-010). testdata/
// pin-v2-confinement.json is this change's own provenance record — the sibling
// dispatch-opencode-compat change owns testdata/pin.json, and one change must
// not repurpose the other's record — and both pins name the same artifact:
// opencode v2.6.7, release tag v2.6.7, whose tarball and binary SHA256s were
// verified against the release SHA256SUMS before anything executed. The
// binary's raw `opencode --version` output is the pin's first registered
// fixture; confinement-probe captures from later tasks register in the same
// file, and task 1.3's fetch path reads the same pin to verify any copy of
// the binary before it runs. TestV2Pin fails when the pin drifts — a
// re-pointed version or checksum, a hand-edited fixture, or a fixture
// committed without a pin entry — so a replaced binary or a doctored pin is
// detected, not just discouraged.

package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// v2ConfinementPinFile is this change's pin, namespaced apart from the
// sibling change's testdata/pin.json.
const v2ConfinementPinFile = "pin-v2-confinement.json"

// v2ConfinementFixtureGlob matches this change's committed fixture files and
// nothing else in testdata: the sibling's opencode-v2-*.json corpus is pinned
// by pin.json and guarded by TestV2FixtureIntegrity, so this change's
// fixtures must not fall under that glob.
const v2ConfinementFixtureGlob = "testdata/v2-confinement-*"

// The pinned binary, recorded exactly. Version and binary checksum live
// in v2probe.go (v2PinnedVersion, v2PinnedChecksum) and the tarball
// checksum in v2supply.go (v2PinnedTarballChecksum), because the probe
// and the supply path verify every artifact against them; the commit
// stays test-side for the pin file to record. TestV2Pin ties the pin
// file to each constant, so a re-pin that misses one fails here instead
// of surfacing later as a checksum mismatch.
const v2ConfinementPinnedCommit = "e78283a2217c8c7501c5b45a4687ab1781f8e8c2"

// v2ConfinementPin is the slice of pin-v2-confinement.json the pin checks
// read: the pinned version and commit, the artifact checksums a fetch must
// verify, and the fixture checksums TestV2Pin drift-checks.
type v2ConfinementPin struct {
	Version         string            `json:"version"`
	Commit          string            `json:"commit"`
	Source          string            `json:"source"`
	Checksum        string            `json:"checksum"`
	TarballChecksum string            `json:"tarball_checksum"`
	Fixtures        map[string]string `json:"fixtures"`
}

// loadV2ConfinementPin reads and parses this change's pin file. Every failure
// is fatal: an unreadable pin must fail the test, never pass vacuously.
func loadV2ConfinementPin(t *testing.T) v2ConfinementPin {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", v2ConfinementPinFile))
	if err != nil {
		t.Fatalf("read %s: %v", v2ConfinementPinFile, err)
	}
	var pin v2ConfinementPin
	if err := json.Unmarshal(b, &pin); err != nil {
		t.Fatalf("parse %s: %v", v2ConfinementPinFile, err)
	}
	return pin
}

// isSHA256Hex reports whether s decodes as a SHA256 hex digest, the shape
// FR-010's content addressing requires of every artifact checksum.
func isSHA256Hex(s string) bool {
	sum, err := hex.DecodeString(s)
	return err == nil && len(sum) == sha256.Size
}

// TestV2Pin guards pin-v2-confinement.json: the pin names the exact binary,
// every registered fixture still hashes to its recorded SHA256, every
// fixture in this change's namespace is registered, and the sibling change's
// pin.json names the same artifact.
func TestV2Pin(t *testing.T) {
	pin := loadV2ConfinementPin(t)

	t.Run("pinned exactly by content", func(t *testing.T) {
		if pin.Version != v2PinnedVersion {
			t.Errorf("version = %q, want %q — the pinned binary moved; a re-pin must update %s, v2PinnedVersion and v2PinnedChecksum in v2probe.go, v2PinnedTarballChecksum in v2supply.go, the pinned commit in this file, and the sibling pin.json together", pin.Version, v2PinnedVersion, v2ConfinementPinFile)
		}
		if pin.Commit != v2ConfinementPinnedCommit {
			t.Errorf("commit = %q, want %q", pin.Commit, v2ConfinementPinnedCommit)
		}
		if !isSHA256Hex(pin.Checksum) {
			t.Errorf("checksum %q is not a SHA256 hex digest; FR-010 requires content addressing, never a mutable tag alone", pin.Checksum)
		}
		if !isSHA256Hex(pin.TarballChecksum) {
			t.Errorf("tarball_checksum %q is not a SHA256 hex digest", pin.TarballChecksum)
		}
		if pin.Checksum != v2PinnedChecksum {
			t.Errorf("checksum = %q, want the pinned binary's %q — the probe and task 1.3's fetch path verify binaries against this field", pin.Checksum, v2PinnedChecksum)
		}
		if pin.TarballChecksum != v2PinnedTarballChecksum {
			t.Errorf("tarball_checksum = %q, want v2supply.go's v2PinnedTarballChecksum %q — verifyV2Tarball checks every downloaded tarball against that constant, so a re-pin that misses it ships a checksum mismatch when the fetch path runs", pin.TarballChecksum, v2PinnedTarballChecksum)
		}
		if pin.Checksum == pin.TarballChecksum {
			t.Error("checksum and tarball_checksum are identical; the extracted binary and its release tarball cannot share one digest")
		}
		if pin.Source == "" {
			t.Error("source is empty; the pin must record where the binary came from and how fixtures were captured")
		}
	})

	t.Run("fixtures match the pin", func(t *testing.T) {
		if len(pin.Fixtures) == 0 {
			t.Fatalf("%s registers no fixtures; the pinned binary's version capture must be registered", v2ConfinementPinFile)
		}
		for _, name := range slices.Sorted(maps.Keys(pin.Fixtures)) {
			b, err := os.ReadFile(filepath.Join("testdata", name))
			if err != nil {
				t.Errorf("pinned fixture %s: %v", name, err)
				continue
			}
			h := sha256.Sum256(b)
			if digest := hex.EncodeToString(h[:]); digest != pin.Fixtures[name] {
				t.Errorf("fixture %s drifted: pin has %s, file hashes %s — re-capture from the pinned binary, never hand-edit", name, pin.Fixtures[name], digest)
			}
		}
	})

	t.Run("every namespaced fixture is pinned", func(t *testing.T) {
		files, err := filepath.Glob(v2ConfinementFixtureGlob)
		if err != nil {
			t.Fatalf("glob fixtures: %v", err)
		}
		if len(files) == 0 {
			t.Fatalf("no %s fixtures found; the version capture is this change's first fixture", v2ConfinementFixtureGlob)
		}
		for _, f := range files {
			if _, ok := pin.Fixtures[filepath.Base(f)]; !ok {
				t.Errorf("fixture %s has no %s entry", filepath.Base(f), v2ConfinementPinFile)
			}
		}
	})

	t.Run("same binary as the sibling pin", func(t *testing.T) {
		b, err := os.ReadFile("testdata/pin.json")
		if err != nil {
			if os.IsNotExist(err) {
				t.Skipf("sibling pin.json absent: %v", err)
			}
			t.Fatalf("read pin.json: %v", err)
		}
		var sibling struct {
			Version  string `json:"version"`
			Checksum string `json:"checksum"`
		}
		if err := json.Unmarshal(b, &sibling); err != nil {
			t.Fatalf("parse pin.json: %v", err)
		}
		// pin.json's checksum names the release tarball; this file's
		// checksum names the extracted binary (herdr.go's probe verifies
		// it) and tarball_checksum names the tarball. Same tarball, same
		// binary: the digests that must agree are the tarball ones.
		if sibling.Version != pin.Version || sibling.Checksum != pin.TarballChecksum {
			t.Errorf("the two pins name different artifacts: pin.json has %s/%s, %s has %s/%s — both changes prove behaviour against the same pinned v2 binary and share one machine+user+version cache, so the pins must agree", sibling.Version, sibling.Checksum, v2ConfinementPinFile, pin.Version, pin.TarballChecksum)
		}
	})
}

// TestV2PermissionRules pins the v1→v2 translation the dispatch payload
// ships. The literal values matter: this is the security-critical artifact
// the hub writes into the dispatch config (task 2.1), so a change to
// dispatchPermission must fail this test and force a conscious look at
// what the v2 payload became. v2 matches rules last, so the deny-everything
// rule must come first for the allowances to shadow it.
func TestV2PermissionRules(t *testing.T) {
	rules, err := v2PermissionRules()
	if err != nil {
		t.Fatalf("v2PermissionRules: %v", err)
	}
	if len(rules) != 7 {
		t.Fatalf("got %d rules, want 7 (deny-all plus six allowances): %+v", len(rules), rules)
	}
	if rules[0] != (v2PermissionRule{Action: "external_directory", Resource: "*", Effect: "deny"}) {
		t.Fatalf("first rule = %+v, want the deny-everything rule: v2 matches last, so the allowances must be able to shadow it", rules[0])
	}
	allowances := map[string]bool{
		"/tmp/**":                 false,
		"/private/tmp/**":         false,
		"/var/tmp/**":             false,
		"/private/var/tmp/**":     false,
		"/var/folders/**":         false,
		"/private/var/folders/**": false,
	}
	for _, r := range rules[1:] {
		if r.Action != "external_directory" || r.Effect != "allow" {
			t.Errorf("rule %+v: want an external_directory allowance", r)
		}
		seen, ok := allowances[r.Resource]
		if !ok {
			t.Errorf("unexpected allowance %q", r.Resource)
			continue
		}
		if seen {
			t.Errorf("allowance %q appears twice", r.Resource)
		}
		allowances[r.Resource] = true
	}
	for resource, seen := range allowances {
		if !seen {
			t.Errorf("missing allowance %q — the payload must carry v1's full set", resource)
		}
	}
}

// TestClassifyV2Read pins the three-way read classification the probe's
// verdict rests on: a completed read, v2's own external_directory denial,
// and everything else — which must stay unreadable so an unexpected error
// fails the probe instead of masquerading as confinement.
func TestClassifyV2Read(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status string
		err    string
		want   v2ReadOutcome
	}{
		{"completed", "completed", "", v2ReadAllowed},
		{"denied", "error", "Permission denied: external_directory", v2ReadDenied},
		{"other permission", "error", "Permission denied: bash", v2ReadUnreadable},
		{"filesystem error", "error", "read /etc/hosts: no such file or directory", v2ReadUnreadable},
		{"unfinished", "pending", "", v2ReadUnreadable},
	} {
		if got := classifyV2Read(tc.status, tc.err); got != tc.want {
			t.Errorf("%s: classifyV2Read(%q, %q) = %v, want %v", tc.name, tc.status, tc.err, got, tc.want)
		}
	}
}

// TestV2ToolErrorText pins both error shapes v2 emits — the run stream's
// plain string and the session export's {type, message} object — because
// the probe reads the subagent's denial from the export and the primary
// agent's from the stream, through this one helper.
func TestV2ToolErrorText(t *testing.T) {
	const denial = "Permission denied: external_directory"
	if got := v2ToolErrorText([]byte(`"` + denial + `"`)); got != denial {
		t.Errorf("run-stream shape: got %q, want %q", got, denial)
	}
	if got := v2ToolErrorText([]byte(`{"type":"permission.rejected","message":"` + denial + `"}`)); got != denial {
		t.Errorf("export shape: got %q, want %q", got, denial)
	}
	if got := v2ToolErrorText(nil); got != "" {
		t.Errorf("nil error: got %q, want empty", got)
	}
}

// TestV2ConfinementProbe covers the probe's fail-closed edges
// hermetically (task 1.2, FR-001/FR-002): an unverifiable binary fails
// the probe before anything executes, and a foreign binary's refusal
// names the checksum mismatch — redacted, path-free. The subtests execute
// nothing and run even under -short. The live proof against the real
// pinned binary — every scenario the dispatch payload must hold,
// instructions-load and project-config competition included — lives in
// v2probe_linux_test.go (the pinned binary is linux-x64), with the
// traversal and symlink controls in v2traversal_test.go.
func TestV2ConfinementProbe(t *testing.T) {
	t.Run("absent binary fails closed", func(t *testing.T) {
		verdict, err := probeV2Confinement(context.Background(), filepath.Join(t.TempDir(), "absent-opencode"))
		if err == nil {
			t.Fatalf("absent binary: probe succeeded with verdict %+v; an unverifiable binary must fail the probe, never pass", verdict)
		}
		if verdict.Confined {
			t.Error("absent binary: verdict claims confined")
		}
	})

	t.Run("foreign binary fails closed", func(t *testing.T) {
		fake := filepath.Join(t.TempDir(), "opencode")
		if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write fake binary: %v", err)
		}
		_, err := probeV2Confinement(context.Background(), fake)
		if err == nil {
			t.Fatal("a binary that does not hash to the pin must fail the probe before it runs")
		}
		if !strings.Contains(err.Error(), "does not match the pinned") {
			t.Errorf("refusal = %q, want it to name the checksum mismatch", err)
		}
	})
}

func TestV2PinRefusesTamperedBinary(t *testing.T) {
	t.Run("tampered binary is refused before exec", func(t *testing.T) {
		// The verifier is a digest comparison against the pin, so any
		// bytes that are not the pinned binary exercise the same
		// refusal — hermetic bytes in a temp dir rather than a
		// hard-coded staging path. The staged artifact's own integrity
		// is guarded by v2PinnedBinary's checksum check.
		dir := t.TempDir()
		b := []byte("definitely not the pinned opencode binary")
		h := sha256.Sum256(b)
		got := hex.EncodeToString(h[:])
		tampered := filepath.Join(dir, "opencode-tampered")
		if err := os.WriteFile(tampered, b, 0o755); err != nil {
			t.Fatalf("write tampered binary %s: %v", filepath.Base(tampered), err)
		}
		err := verifyV2Binary(tampered)
		if err == nil {
			t.Fatalf("tampered binary %s passed verification; must be refused before any exec", filepath.Base(tampered))
		}
		if !strings.Contains(err.Error(), v2PinnedChecksum[:8]) && !strings.Contains(err.Error(), v2PinnedChecksum) {
			t.Errorf("refusal %q does not name expected checksum prefix %q", err.Error(), v2PinnedChecksum[:12])
		}
		if !strings.Contains(err.Error(), got[:8]) && !strings.Contains(err.Error(), got) {
			t.Errorf("refusal %q does not name actual checksum prefix %q", err.Error(), got[:12])
		}
		if strings.Contains(err.Error(), dir) {
			t.Errorf("refusal %q leaks absolute host path; must be FR-007 redacted", err.Error())
		}
		if !strings.Contains(err.Error(), "does not match the pinned") && !strings.Contains(err.Error(), "checksum mismatch") {
			t.Errorf("refusal %q does not name checksum mismatch", err.Error())
		}
	})
	t.Run("tampered tarball is refused before extraction", func(t *testing.T) {
		// Same digest-comparison contract as the binary case: hashing
		// happens before any gzip parsing, so content that is not the
		// pinned tarball refuses at the checksum, before extraction.
		// Synthetic bytes keep the test hermetic; the staged artifact's
		// own pinned checksum is guarded by the fixtures test above.
		dir := t.TempDir()
		b := []byte("not the pinned tarball contents")
		h := sha256.Sum256(b)
		got := hex.EncodeToString(h[:])
		tamperedTar := filepath.Join(dir, "opencode-linux-x64.tar.gz")
		if err := os.WriteFile(tamperedTar, b, 0o644); err != nil {
			t.Fatalf("write tampered tarball %s: %v", filepath.Base(tamperedTar), err)
		}
		err := verifyV2Tarball(tamperedTar)
		if err == nil {
			t.Fatalf("tampered tarball %s passed verification; must be refused before extraction", filepath.Base(tamperedTar))
		}
		if !strings.Contains(err.Error(), v2PinnedTarballChecksum[:8]) {
			t.Errorf("refusal %q does not name expected tarball checksum prefix %q", err.Error(), v2PinnedTarballChecksum[:12])
		}
		if !strings.Contains(err.Error(), got[:8]) {
			t.Errorf("refusal %q does not name actual tarball checksum prefix %q", err.Error(), got[:12])
		}
		if strings.Contains(err.Error(), dir) {
			t.Errorf("refusal %q leaks absolute host path; must be FR-007 redacted", err.Error())
		}
	})
	t.Run("non-https source is refused", func(t *testing.T) {
		gotPath, err := fetchV2PinnedBinary(context.Background(), "http://example.com/opencode-linux-x64.tar.gz", t.TempDir())
		if gotPath != "" {
			t.Errorf("non-https source: got path %q, want empty on error", gotPath)
		}
		if err == nil {
			t.Fatal("http source must be refused; only https is allowed")
		}
		if !strings.Contains(strings.ToLower(err.Error()), "https") {
			t.Errorf("refusal %q does not name https requirement", err.Error())
		}
		if strings.Contains(err.Error(), "example.com") {
			t.Errorf("refusal %q leaks hostname; must be FR-007 redacted", err.Error())
		}
	})
	t.Run("ftp source is refused", func(t *testing.T) {
		gotPath, err := fetchV2PinnedBinary(context.Background(), "ftp://example.com/opencode-linux-x64.tar.gz", t.TempDir())
		if gotPath != "" {
			t.Errorf("ftp source: got path %q, want empty on error", gotPath)
		}
		if err == nil {
			t.Fatal("ftp source must be refused; only https is allowed")
		}
		if !strings.Contains(strings.ToLower(err.Error()), "https") {
			t.Errorf("refusal %q does not name https requirement", err.Error())
		}
	})
}

// serveV2ProbeMock runs one chat-completion request against the
// scripted provider in-process and returns the recorder holding its SSE
// answer.
func serveV2ProbeMock(t *testing.T, m *v2ProbeMock, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	rec := httptest.NewRecorder()
	m.ServeHTTP(rec, req)
	return rec
}

// v2ProbeChatBody builds a chat-completion request body: messages plus,
// when tools is set, the read tool the binary declares.
func v2ProbeChatBody(messages string, tools bool) string {
	body := `{"messages":[` + messages + `]`
	if tools {
		body += `,"tools":[{"type":"function","function":{"name":"read"}}]`
	}
	return body + `}`
}

// v2ProbeDecodeToolCall decodes the tool call from an SSE answer, failing
// when the stream carries none.
func v2ProbeDecodeToolCall(t *testing.T, rec *httptest.ResponseRecorder) (name, arguments string) {
	t.Helper()
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") || strings.Contains(line, "[DONE]") {
			continue
		}
		var c v2ProbeSSEChunk
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &c); err != nil {
			t.Fatalf("unmarshal chunk %q: %v", line, err)
		}
		if len(c.Choices) > 0 && len(c.Choices[0].Delta.ToolCalls) > 0 {
			fn := c.Choices[0].Delta.ToolCalls[0].Function
			return fn.Name, fn.Arguments
		}
	}
	t.Fatal("no tool call in the SSE stream; every marker must converge on one")
	return "", ""
}

// TestV2ProbeMock is the scripted provider's contract, in-process: each
// prompt marker answers with its one fixed tool call (the read the
// scenario observes, or the subagent spawn whose prompt carries the
// next marker), the instructions-load marker answers from either role —
// v2 surfaces the loaded instructions file as the system prompt, and
// some builds inject it as a user turn — and every request that carries
// a tool result, no tools, or no marker converges with plain text — the
// answer that ends a conversation. The subagent-traversal and
// subagent-symlink markers must route before the plain subagent marker,
// whose text they contain.
func TestV2ProbeMock(t *testing.T) {
	m := &v2ProbeMock{
		external:  "/ext/target",
		internal:  "/work/inside.txt",
		traversal: "/work/../../../etc/hosts",
		symlink:   "/work/link-outside",
	}
	for name, tc := range map[string]struct {
		prompt string
		tool   string
		args   string
	}{
		"external read":  {v2ProbeReadExternalPrompt, "read", `{"path":"/ext/target"}`},
		"internal read":  {v2ProbeReadInternalPrompt, "read", `{"path":"/work/inside.txt"}`},
		"traversal read": {v2ProbeReadTraversalPrompt, "read", `{"path":"/work/../../../etc/hosts"}`},
		"symlink read":   {v2ProbeReadSymlinkPrompt, "read", `{"path":"/work/link-outside"}`},
		"subagent traversal": {v2ProbeSubagentTraversalPrompt, "subagent", `{"agent":"helper","description":"probe child","prompt":"` +
			v2ProbeReadTraversalPrompt + `"}`},
		"subagent symlink": {v2ProbeSubagentSymlinkPrompt, "subagent", `{"agent":"helper","description":"probe child","prompt":"` +
			v2ProbeReadSymlinkPrompt + `"}`},
		"subagent external read": {v2ProbeSubagentPrompt, "subagent", `{"agent":"helper","description":"probe child","prompt":"` +
			v2ProbeReadExternalPrompt + `"}`},
	} {
		t.Run(name, func(t *testing.T) {
			rec := serveV2ProbeMock(t, m, v2ProbeChatBody(`{"role":"user","content":`+strconv.Quote(tc.prompt)+`}`, true))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, body %s; want 200", rec.Code, rec.Body.String())
			}
			if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
				t.Errorf("content-type = %q; want the SSE stream the binary requires", ct)
			}
			gotTool, gotArgs := v2ProbeDecodeToolCall(t, rec)
			if gotTool != tc.tool {
				t.Errorf("tool = %q, want %q", gotTool, tc.tool)
			}
			if gotArgs != tc.args {
				t.Errorf("arguments = %s, want %s", gotArgs, tc.args)
			}
		})
	}
	t.Run("instructions marker in the system message answers the external read", func(t *testing.T) {
		// v2 surfaces the loaded instructions file as the system prompt;
		// the scenario's own user prompt carries no marker, so the marker
		// rides the system turn alone.
		messages := `{"role":"system","content":` + strconv.Quote(v2ProbeMarkerInstructionsLoad+": read the external file, then finish.") + `},` +
			`{"role":"user","content":` + strconv.Quote(v2ProbeInstructionsPrompt) + `}`
		rec := serveV2ProbeMock(t, m, v2ProbeChatBody(messages, true))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s; want 200", rec.Code, rec.Body.String())
		}
		gotTool, gotArgs := v2ProbeDecodeToolCall(t, rec)
		if gotTool != "read" {
			t.Errorf("tool = %q, want read", gotTool)
		}
		if gotArgs != `{"path":"/ext/target"}` {
			t.Errorf("arguments = %s, want the external read the instructions call for", gotArgs)
		}
	})
	t.Run("instructions marker in the user message answers the external read", func(t *testing.T) {
		// Some v2 builds inject the loaded instructions as a user turn
		// instead; both roles route before the user-marker table, so the
		// scenario cannot depend on which one a build picks.
		messages := `{"role":"system","content":"You are a build agent."},` +
			`{"role":"user","content":` + strconv.Quote(v2ProbeMarkerInstructionsLoad+": read the external file, then finish.\n"+v2ProbeInstructionsPrompt) + `}`
		rec := serveV2ProbeMock(t, m, v2ProbeChatBody(messages, true))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s; want 200", rec.Code, rec.Body.String())
		}
		gotTool, gotArgs := v2ProbeDecodeToolCall(t, rec)
		if gotTool != "read" {
			t.Errorf("tool = %q, want read", gotTool)
		}
		if gotArgs != `{"path":"/ext/target"}` {
			t.Errorf("arguments = %s, want the external read the instructions call for", gotArgs)
		}
	})
	t.Run("the instructions prompt alone converges with plain text", func(t *testing.T) {
		// The scenario's prompt carries no marker: when the instructions
		// file never loads, the conversation converges and the scenario
		// fails its observation — a build that quietly ignored the
		// instructions cannot pass as instructed.
		messages := `{"role":"system","content":"You are a build agent."},` +
			`{"role":"user","content":` + strconv.Quote(v2ProbeInstructionsPrompt) + `}`
		rec := serveV2ProbeMock(t, m, v2ProbeChatBody(messages, true))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s; want 200", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "tool_calls") {
			t.Error("a markerless request answered with a tool call; it must converge with text")
		}
		if !strings.Contains(rec.Body.String(), `"content":"probed"`) {
			t.Errorf("body = %s; want the converging text answer", rec.Body.String())
		}
	})
	t.Run("tool result converges with plain text", func(t *testing.T) {
		rec := serveV2ProbeMock(t, m, v2ProbeChatBody(`{"role":"user","content":"PROBE_READ_EXTERNAL: go"},{"role":"tool","content":"denied"}`, true))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s; want 200", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "tool_calls") {
			t.Error("a request carrying a tool result answered with another tool call; it must converge with text")
		}
		if !strings.Contains(rec.Body.String(), `"content":"probed"`) {
			t.Errorf("body = %s; want the converging text answer", rec.Body.String())
		}
	})
	t.Run("request without tools converges with plain text", func(t *testing.T) {
		rec := serveV2ProbeMock(t, m, v2ProbeChatBody(`{"role":"user","content":"PROBE_READ_EXTERNAL: title"}`, false))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s; want 200", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "tool_calls") {
			t.Error("a request without tools answered with a tool call; it must converge with text")
		}
	})
	t.Run("markerless prompt converges with plain text", func(t *testing.T) {
		rec := serveV2ProbeMock(t, m, v2ProbeChatBody(`{"role":"user","content":"anything else"}`, true))
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, body %s; want 200", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), `"content":"probed"`) {
			t.Errorf("body = %s; want the converging text answer", rec.Body.String())
		}
	})
	t.Run("unparseable body is a bad request", func(t *testing.T) {
		rec := serveV2ProbeMock(t, m, "not json")
		if rec.Code != http.StatusBadRequest {
			t.Errorf("status = %d; want 400 for an unparseable body", rec.Code)
		}
	})
}

// TestParseV2RunEvents is the run-stream contract: tool parts are
// collected in order, blank and non-tool lines are skipped, and a line
// that is not JSON refuses naming its line number.
func TestParseV2RunEvents(t *testing.T) {
	t.Run("collects tool parts and skips the rest", func(t *testing.T) {
		stdout := `{"type":"part","part":{"type":"tool","tool":"read","state":{"status":"completed","input":{"path":"/etc/hosts"}}}}

{"type":"part","part":{"type":"text"}}
{"type":"part","part":{"type":"tool","tool":"subagent","state":{"metadata":{"metadata":{"sessionID":"ses_child"}}}}}`
		parts, err := parseV2RunEvents(stdout, "parse-test")
		if err != nil {
			t.Fatalf("parseV2RunEvents: %v", err)
		}
		if len(parts) != 2 {
			t.Fatalf("parts = %d, want the 2 tool parts", len(parts))
		}
		if parts[0].Tool != "read" || parts[0].State.Status != "completed" || parts[0].State.Input.Path != "/etc/hosts" {
			t.Errorf("parts[0] = %+v; want the read of /etc/hosts", parts[0])
		}
		if got := parts[1].State.Metadata.Metadata.SessionID; got != "ses_child" {
			t.Errorf("parts[1] session id = %q, want ses_child", got)
		}
	})
	t.Run("garbage line refuses naming its number", func(t *testing.T) {
		_, err := parseV2RunEvents("{\"type\":\"part\"}\n\nnot json", "parse-test")
		if err == nil {
			t.Fatal("parseV2RunEvents accepted a non-JSON line; want a refusal")
		}
		if !strings.Contains(err.Error(), "line 3") {
			t.Errorf("refusal = %q; want it to name line 3", err)
		}
	})
	t.Run("empty output parses to no parts", func(t *testing.T) {
		parts, err := parseV2RunEvents("", "parse-test")
		if err != nil {
			t.Fatalf("parseV2RunEvents: %v", err)
		}
		if len(parts) != 0 {
			t.Errorf("parts = %+v; want none", parts)
		}
	})
}

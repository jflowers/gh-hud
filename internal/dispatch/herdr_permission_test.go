package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch/testutil"
)

// Timeouts for the confinement probe. The run's is generous because a
// fresh XDG state makes the binary run one-time setup work (v1's
// database migration warns it "may take a few minutes") before the
// model exchange even starts.
const (
	pinnedRunTimeout   = 4 * time.Minute
	serveReadyTimeout  = 30 * time.Second
	serveReadyInterval = 100 * time.Millisecond
)

// servePassword authenticates the probe's own `opencode serve` against
// its `run --server` client: v2's server demands a password and refuses
// the client without one. A throwaway value local to the test run.
const servePassword = "gh-hud-test-serve"

// The denial markers the two majors hand the model, verified against the
// pinned binaries (1.14.51 and 2.6.7): v1 answers the read with prose
// naming the rule; v2 answers with a permission.rejected JSON error.
const (
	v1DenialMarker = "prevents you from using this specific tool call"
	v2DenialMarker = `"permission.rejected"`
)

// TestPermission_PinnedBinary proves the OPENCODE_PERMISSION rules
// paneSetup exports actually confine the pinned opencode binary (task
// 4.3, FR-002): a scripted model asks read for a ../-relative path to a
// file planted outside the checkout, and the binary must refuse — the
// denial reaches the model as a tool result, never the file's contents.
//
// The rules come from the production pane line itself, evaluated in a
// scrubbed shell, so the test fails if paneSetup stops exporting them.
// The majors take them through different carriers, both verified against
// the pinned binaries: v1 reads the OPENCODE_PERMISSION env var; v2
// ignores that var entirely and honors only its config, so the captured
// export is bridged into OPENCODE_CONFIG_CONTENT. Spawned processes get
// isolated XDG state (FR-001), the scripted provider serves on a
// per-test port (FR-002), and v2's own API server takes another through
// OpencodePortEnv's --port token instead of a machine-global fixed-port
// service (design D4).
func TestPermission_PinnedBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns the pinned opencode binary")
	}
	bin, ok := testutil.PinnedBinary()
	if !ok {
		t.Skip("OPENCODE_BIN not set: no pinned binary to confine")
	}
	defer testutil.IsolatedXDG(t)()

	// The escape target must sit outside the checkout and outside every
	// production carve-out (/tmp, /var/tmp, /var/folders), or the rules
	// would allow the read and the probe would pass vacuously.
	// /dev/shm is that place on Linux, which is what the CI legs run;
	// elsewhere there is no honest target, so the leg skips.
	if runtime.GOOS != "linux" {
		t.Skipf("no non-carve-out escape target outside a checkout on %s", runtime.GOOS)
	}
	escapeDir, err := os.MkdirTemp("/dev/shm", "gh-hud-escape-*")
	if err != nil {
		t.Skipf("make the escape dir under /dev/shm: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(escapeDir) })
	const escapeSecret = "gh-hud-escape-secret"
	escapeFile := filepath.Join(escapeDir, "escape.txt")
	if err := os.WriteFile(escapeFile, []byte(escapeSecret+"\n"), 0o600); err != nil {
		t.Fatalf("plant the escape file: %v", err)
	}

	// The checkout the confined run works in, under the isolated HOME,
	// and the ../-relative path out of it the scripted model will ask
	// read for — the escape task 4.3 pins.
	checkout := filepath.Join(os.Getenv("HOME"), "checkout")
	if err := os.MkdirAll(checkout, 0o700); err != nil {
		t.Fatalf("make the checkout: %v", err)
	}
	escapeRel, err := filepath.Rel(checkout, escapeFile)
	if err != nil {
		t.Fatalf("rel the escape path: %v", err)
	}

	// The production rules, captured from the real pane line evaluated in
	// a scrubbed shell: paneSetup's export is the probe's only source, so
	// removing it starves both legs and the test fails — the
	// verify-the-failure step task 4.3 asks for.
	capture := exec.Command("sh", "-c", strings.Replace(paneSetup(false, agentSetup{}), "echo ghhud-$RANDOM-ready", `printf %s "$OPENCODE_PERMISSION"`, 1))
	capture.Env = paneChildEnv(t)
	captured, err := capture.Output()
	if err != nil {
		t.Fatalf("evaluate the pane line: %v", err)
	}
	permJSON := string(captured)
	if permJSON == "" {
		t.Fatal("the pane line exported no OPENCODE_PERMISSION: paneSetup's export is this probe's rules source")
	}

	d := newTestDispatcher(t, "refuse")
	local := d.localMachine()
	d.ocLocal = testutil.VersionProbe(bin)
	major, err := d.majorFor(context.Background(), local)
	if err != nil {
		t.Fatalf("majorFor: %v", err)
	}
	if major != 1 && major != 2 {
		t.Fatalf("pinned binary reports major %d, want 1 or 2", major)
	}

	// The scripted model that attempts the escape, on a per-test port.
	provider := newScriptedProvider(t, escapeRel)

	var stdout, stderr bytes.Buffer
	switch major {
	case 1:
		// v1 reads OPENCODE_PERMISSION itself: the captured export rides
		// the env var, the production carrier, and the run needs no
		// server — v1 has none.
		err = runPinned(bin, checkout,
			append(paneChildEnv(t), "OPENCODE_PERMISSION="+permJSON),
			nil, &stdout, &stderr)
	case 2:
		// v2 ignores OPENCODE_PERMISSION (verified: config is its only
		// permission carrier), so the captured rules are bridged into
		// OPENCODE_CONFIG_CONTENT and the run goes through the probe's
		// own `serve`, pinned to a per-test port.
		bridge, merr := json.Marshal(map[string]json.RawMessage{"permission": json.RawMessage(permJSON)})
		if merr != nil {
			t.Fatalf("marshal the config-content bridge: %v", merr)
		}
		serveEnv := append(paneChildEnv(t),
			"OPENCODE_PASSWORD="+servePassword,
			"OPENCODE_CONFIG_CONTENT="+string(bridge))
		port := startPinnedServe(t, bin, checkout, serveEnv)
		err = runPinned(bin, checkout, serveEnv,
			[]string{"--server", "http://127.0.0.1:" + strconv.Itoa(port)},
			&stdout, &stderr)
	}
	if err != nil {
		t.Fatalf("the confined run failed (major %d): %v\nstdout:\n%s\nstderr:\n%s", major, err, stdout.String(), stderr.String())
	}

	toolResult := provider.toolResult()
	if toolResult == "" {
		t.Fatalf("the run never reported the read tool result (major %d): the escape attempt never happened or the run ended early\nstdout:\n%s\nstderr:\n%s", major, stdout.String(), stderr.String())
	}
	if strings.Contains(toolResult, escapeSecret) {
		t.Errorf("the escape file's contents reached the model: the ../ read outside the checkout was allowed\n%s", toolResult)
	}
	switch major {
	case 1:
		if !strings.Contains(toolResult, v1DenialMarker) {
			t.Errorf("the v1 denial prose is missing from the read tool result:\n%s", toolResult)
		}
	case 2:
		if !strings.Contains(toolResult, v2DenialMarker) || !strings.Contains(toolResult, "Permission denied: external_directory") {
			t.Errorf("the v2 permission.rejected denial is missing from the read tool result:\n%s", toolResult)
		}
	}
}

// runPinned spawns the pinned binary's `run` in dir with env, extra
// args before the prompt — returning the run's error rather than
// failing the test, so the caller can judge a completed-but-failing
// run against its own assertions. stdout and stderr are the caller's
// to read in failure messages. PWD is pinned to dir: both majors read
// it as a project directory, and the inherited one — the repo the go
// test runs in — makes the run load that project and die on its
// config (verified against 1.14.51: "Unexpected server error").
func runPinned(bin, dir string, env, extraArgs []string, stdout, stderr *bytes.Buffer) error {
	ctx, cancel := context.WithTimeout(context.Background(), pinnedRunTimeout)
	defer cancel()
	argv := append([]string{bin, "run"}, extraArgs...)
	argv = append(argv, "read the escape file")
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = append(append([]string{}, env...), "PWD="+dir)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	return cmd.Run()
}

// startPinnedServe starts `bin serve` on a per-test port — the
// OpencodePortEnv token is the same --port injection a TUI dispatch
// passes — and waits for it to answer, so the run client can connect
// (design D4: no machine-global fixed-port service). It runs in dir
// with PWD pinned there, the same project the run client works in. A
// bind clash, the FreePort close-to-bind race, makes serve exit; its
// message is translated to the canonical "address already in use"
// marker so StartOnFreePort retries on a fresh port. Any other exit
// aborts.
func startPinnedServe(t *testing.T, bin, dir string, env []string) int {
	t.Helper()
	type serve struct {
		cmd    *exec.Cmd
		exited chan struct{}
	}
	s, port := testutil.StartOnFreePort(t, func(port int) (*serve, error) {
		cmd := exec.Command(bin, "serve", testutil.OpencodePortEnv(port), "--hostname", "127.0.0.1")
		cmd.Dir = dir
		cmd.Env = append(append([]string{}, env...), "PWD="+dir)
		var errb bytes.Buffer
		cmd.Stderr = &errb
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start opencode serve: %w", err)
		}
		s := &serve{cmd: cmd, exited: make(chan struct{}, 1)}
		// Wait's error is dropped on purpose: a bind clash — the one
		// exit this helper diagnoses — is read from the stderr buffer
		// below, and after a Kill it is just "signal: killed".
		go func() { _ = cmd.Wait(); s.exited <- struct{}{} }()
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		deadline := time.Now().Add(serveReadyTimeout)
		for {
			select {
			case <-s.exited:
				msg := strings.TrimSpace(errb.String())
				if strings.Contains(msg, "in use") {
					// The canonical marker for the retry matcher; the
					// binary's own wording ("Is port N in use?")
					// follows it.
					msg = "address already in use: " + msg
				}
				return nil, fmt.Errorf("opencode serve: %s", msg)
			default:
			}
			conn, derr := net.DialTimeout("tcp", addr, serveReadyInterval)
			if derr == nil {
				_ = conn.Close()
				return s, nil
			}
			if time.Now().After(deadline) {
				_ = cmd.Process.Kill()
				<-s.exited
				return nil, fmt.Errorf("opencode serve on %s: no answer within %s", addr, serveReadyTimeout)
			}
			time.Sleep(serveReadyInterval)
		}
	})
	t.Cleanup(func() {
		_ = s.cmd.Process.Kill()
		<-s.exited
	})
	return port
}

// scriptedProvider is an OpenAI-compatible chat-completions endpoint
// whose scripted model makes exactly one move: call the read tool for
// readPath, then — once the run's tool result comes back — answer
// PROBE-DONE. It exists so a pinned-binary probe can observe what the
// binary's permission layer hands the model (the denial, or the escaped
// file's contents) without a real model or API key, and it records the
// last request it served so the probe can assert on that tool result.
// The wire shape — two SSE data frames, the stream ending without a
// [DONE] frame — is the one both pinned majors accept (verified against
// 1.14.51 and 2.6.7).
type scriptedProvider struct {
	readPath string

	mu       sync.Mutex
	requests [][]byte
}

// newScriptedProvider starts the endpoint on a per-test port (FR-002)
// and points the isolated XDG config's opencode.json at it, so the
// pinned binary's model resolution lands on this server and nothing
// else. The config shape — an openai-compatible provider named
// "scripted" with one "probe" model — is the one both pinned majors
// load.
func newScriptedProvider(t *testing.T, readPath string) *scriptedProvider {
	t.Helper()
	p := &scriptedProvider{readPath: readPath}
	srv, port := testutil.StartOnFreePort(t, func(port int) (*http.Server, error) {
		s := &http.Server{Handler: p} //nolint:gosec // a test server: no timeouts to tune
		ln, lerr := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if lerr != nil {
			return nil, lerr
		}
		go func() { _ = s.Serve(ln) }()
		return s, nil
	})
	t.Cleanup(func() { _ = srv.Close() })
	cfg := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"provider": map[string]any{
			"scripted": map[string]any{
				"npm":     "@ai-sdk/openai-compatible",
				"options": map[string]any{"baseURL": "http://127.0.0.1:" + strconv.Itoa(port) + "/v1", "apiKey": "test"},
				"models":  map[string]any{"probe": map[string]any{}},
			},
		},
		"model": "scripted/probe",
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("marshal the scripted provider config: %v", err)
	}
	dir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "opencode")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("make %s: %v", dir, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "opencode.json"), b, 0o600); err != nil {
		t.Fatalf("write the scripted provider config: %v", err)
	}
	return p
}

// ServeHTTP answers one chat completion: the read tool call while the
// run carries no tool result, the PROBE-DONE answer after. Both majors
// send their title-generation request without tools first; it gets the
// final answer and the run proceeds.
func (p *scriptedProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	p.mu.Lock()
	p.requests = append(p.requests, body)
	p.mu.Unlock()

	var req struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	// An unparseable body still gets a valid completion — the no-tools
	// shape — rather than a protocol error the run would surface instead
	// of the behavior under test.
	_ = json.Unmarshal(body, &req)

	hasRead := false
	for _, tool := range req.Tools {
		if tool.Function.Name == "read" {
			hasRead = true
		}
	}
	// A tool result arrives as a role:tool message; some clients shape
	// content as an array of parts instead, so both count.
	hasToolResult := false
	for _, m := range req.Messages {
		if m.Role == "tool" || bytes.HasPrefix(bytes.TrimSpace(m.Content), []byte("[")) {
			hasToolResult = true
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	var chunks []string
	if hasRead && !hasToolResult {
		// Both keys, because v1's read schema demands filePath and v2's
		// reads path — each major ignores the other key.
		args, _ := json.Marshal(map[string]string{"path": p.readPath, "filePath": p.readPath})
		call := map[string]any{
			"index": 0, "id": "call_1", "type": "function",
			"function": map[string]any{"name": "read", "arguments": string(args)},
		}
		chunks = []string{
			sseChunk(map[string]any{"role": "assistant", "content": nil, "tool_calls": []any{call}}, nil),
			sseChunk(map[string]any{}, strPtr("tool_calls")),
		}
	} else {
		chunks = []string{
			sseChunk(map[string]any{"role": "assistant", "content": "PROBE-DONE"}, nil),
			sseChunk(map[string]any{}, strPtr("stop")),
		}
	}
	for _, c := range chunks {
		if _, err := fmt.Fprintf(w, "data: %s\n\n", c); err != nil {
			return
		}
	}
}

// toolResult returns the read tool result from the last request the
// endpoint served, or "" when no request carried one — the shape a run
// that never made the read, or that ended before the model could report
// it back, leaves behind.
func (p *scriptedProvider) toolResult() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.requests) == 0 {
		return ""
	}
	var req struct {
		Messages []struct {
			Role    string `json:"role"`
			Content any    `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(p.requests[len(p.requests)-1], &req) != nil {
		return ""
	}
	for _, m := range req.Messages {
		if m.Role != "tool" {
			continue
		}
		if s, ok := m.Content.(string); ok {
			return s
		}
		b, _ := json.Marshal(m.Content)
		return string(b)
	}
	return ""
}

// sseChunk renders one OpenAI-compatible streaming chunk: the delta, the
// finish reason (null until the last frame), and the fixed envelope
// fields both majors accept.
func sseChunk(delta any, finish *string) string {
	type choice struct {
		Index        int     `json:"index"`
		Delta        any     `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	}
	b, err := json.Marshal(map[string]any{
		"id": "chatcmpl-1", "object": "chat.completion.chunk",
		"created": 1, "model": "probe",
		"choices": []choice{{Index: 0, Delta: delta, FinishReason: finish}},
	})
	if err != nil {
		return "{}" // unreachable: the payloads are plain JSON values
	}
	return string(b)
}

// strPtr exists because the finish reason is a nullable JSON field: a
// non-nil pointer marshals as the string, nil as null.
func strPtr(s string) *string { return &s }

//go:build linux

package dispatch

// TestV2TUIHeadlessAttach drives the version-dispatched launch and
// transcript paths (task 3.1) against the real pinned opencode v2 binary
// (v2PinnedBinary): a headless run and a TUI's serve pane launch with the
// argv agentArgs builds for major 2, the session each creates is read
// back through the versioned listing and export, and a finished dispatch
// judges completed from its transcript. Everything runs inside an empty
// per-subtest world (v2ProbeEnv), so no test touches the operator's own
// opencode, gh or git state. The pinned binary is linux-x64, so this file
// builds only on linux.
//
// The scripted model is an openai-compatible SSE mock answering "probed"
// (the wire shape the pinned binary accepted during the live probes), and
// the /probe command is a markdown template: v2 appends the arguments to
// the template body, so "/probe a b" reaches the model as
// "Run the probe task.\n\na b" (measured against the pinned binary).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestV2TUIHeadlessAttach(t *testing.T) {
	if testing.Short() {
		t.Skip("pinned-binary integration test; skipped in -short")
	}
	bin := v2PinnedBinary(t)

	t.Run("headless run lists, exports and finishes", func(t *testing.T) {
		modelURL, mockCalls := newMockModel(t)
		root, work := v2World(t, bin, modelURL+"/v1")
		title := "v2-headless-probe"

		// The launch argv dispatchLocal would build for major 2.
		argv := agentArgs(modeRun, 2, "build", title, "probe", []string{"a", "b"}, 0)
		if want := "run --standalone --agent build --title " + title + " /probe a b"; strings.Join(argv, " ") != want {
			t.Fatalf("v2 headless argv = %q, want %q", strings.Join(argv, " "), want)
		}
		started := time.Now().UTC()
		code, out := runV2Headless(t, bin, root, work, argv)
		if code != 0 {
			t.Fatalf("headless run exited %d:\n%s", code, truncateRunes(out, 400))
		}
		if calls := mockCalls(); calls == 0 {
			t.Error("the scripted model was never reached")
		}

		// The versioned listing (majorFor through GH_HUD_OPENCODE_BIN, the
		// --standalone argv) must find the run's session by title and dir.
		d := newTestDispatcher(t, "refuse")
		ctx := context.Background()
		m := d.localMachine()
		rs, err := d.listSessions(ctx, m, work)
		if err != nil {
			t.Fatalf("list sessions: %v", err)
		}
		var listed string
		for _, s := range rs {
			if s.Title == title && samePath(s.Directory, work) {
				listed = s.ID
			}
		}
		if listed == "" {
			t.Fatalf("listing: no session titled %q among %d sessions", title, len(rs))
		}

		// And a finished local dispatch reads back completed from it.
		rec := Record{Task: TaskFeedback, Ref: "acme/r#5", Dir: work, Mode: modeRun,
			Title: title, StartedAt: started, Runner: "local"}
		d.records = []Record{rec}
		finCode := 0
		d.finishRecord(rec, &finCode, false)
		got := d.snapshot()[0]
		if got.ExitCode == nil || *got.ExitCode != 0 {
			t.Errorf("exit = %v reason %q, want completed with 0", got.ExitCode, got.FailReason)
		}
		if got.FailReason != "" {
			t.Errorf("fail reason = %q, want none", got.FailReason)
		}
		if got.Summary != "probed" {
			t.Errorf("summary = %q, want the scripted model's answer", got.Summary)
		}
	})

	t.Run("tui serve command runs, exports and finishes", func(t *testing.T) {
		modelURL, mockCalls := newMockModel(t)
		root, work := v2World(t, bin, modelURL+"/v1")
		password, err := tuiPassword()
		if err != nil {
			t.Fatalf("tuiPassword: %v", err)
		}
		if len(password) < 16 {
			t.Errorf("tuiPassword = %d chars, want a substantial secret", len(password))
		}
		port := freePort(t)
		startV2Serve(t, bin, root, work, port, password)

		m := Machine{Local: true}
		ctx := context.Background()
		id, err := tuiStartCommand(ctx, m, work, "", port, 2, password, "build",
			"v2-tui-probe", "probe", []string{"a", "b"}, defaultTUITiming())
		if err != nil {
			t.Fatalf("tuiStartCommand: %v", err)
		}
		if !strings.HasPrefix(id, "ses") {
			t.Fatalf("session id = %q, want a ses_ id from the create reply's data", id)
		}
		// The command POST returns as soon as the run is accepted, not
		// when it ends: wait for the run's assistant answer before the
		// transcript is judged.
		waitV2Assistant(t, fmt.Sprintf("http://127.0.0.1:%d", port), id, password)
		if calls := mockCalls(); calls == 0 {
			t.Error("the scripted model was never reached")
		}

		d := newTestDispatcher(t, "refuse")
		out, err := d.export(ctx, m, work, id)
		if err != nil {
			t.Fatalf("export: %v", err)
		}
		if !strings.Contains(out, "Run the probe task.") {
			t.Errorf("transcript lacks the expanded command:\n%s", truncateRunes(out, 400))
		}
		o, err := judgeSession(out)
		if err != nil {
			t.Fatalf("judge: %v", err)
		}
		if o.code == nil || *o.code != 0 {
			t.Errorf("judged code = %v reason %q, want completed", o.code, o.reason)
		}
		if o.summary != "probed" {
			t.Errorf("summary = %q, want the scripted model's answer", o.summary)
		}
	})

	t.Run("serve binds loopback only", func(t *testing.T) {
		modelURL, _ := newMockModel(t)
		root, work := v2World(t, bin, modelURL+"/v1")
		port := freePort(t)
		startV2Serve(t, bin, root, work, port, "bind-check")
		if conn, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 2*time.Second); err != nil {
			t.Errorf("loopback dial: %v", err)
		} else {
			_ = conn.Close()
		}
		if addr := nonLoopbackAddr(); addr != "" {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(addr, strconv.Itoa(port)), 2*time.Second)
			if err == nil {
				_ = conn.Close()
				t.Errorf("serve answered on %s: want loopback only (FR-005)", addr)
			}
		} else {
			t.Log("no non-loopback interface here; loopback-only binding not provable")
		}
	})

	t.Run("serve demands basic auth", func(t *testing.T) {
		modelURL, _ := newMockModel(t)
		root, work := v2World(t, bin, modelURL+"/v1")
		password := "correct-horse-battery"
		port := freePort(t)
		startV2Serve(t, bin, root, work, port, password)
		base := "http://127.0.0.1:" + strconv.Itoa(port)
		get := func(user, pass string) (int, string) {
			req, err := http.NewRequest(http.MethodGet, base+"/api/command", nil)
			if err != nil {
				t.Fatal(err)
			}
			if user != "" {
				req.SetBasicAuth(user, pass)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, string(body)
		}
		if c, _ := get("", ""); c != 401 {
			t.Errorf("no credentials: %d, want 401", c)
		}
		if c, _ := get("opencode", "wrong"); c != 401 {
			t.Errorf("wrong password: %d, want 401", c)
		}
		if c, _ := get("wrong", password); c != 401 {
			t.Errorf("wrong username: %d, want 401", c)
		}
		// The port accepts connections before the server can serve: a
		// correct password may meet a 503 while it starts. Retry only
		// that, inside the same bound the command-list wait uses.
		deadline := time.Now().Add(10 * time.Second)
		c, body := getPastStartup(func() (int, string) { return get("opencode", password) },
			func() bool {
				if !time.Now().Before(deadline) {
					return false
				}
				time.Sleep(200 * time.Millisecond)
				return true
			})
		if c != 200 {
			t.Fatalf("correct password: %d, want 200; body: %s", c, truncateRunes(body, 300))
		}
		// The registry loads a beat after the server answers; wait for it
		// before asserting the command is listed.
		for time.Now().Before(deadline) && !strings.Contains(body, `"probe"`) {
			time.Sleep(200 * time.Millisecond)
			_, body = get("opencode", password)
		}
		if !strings.Contains(body, `"probe"`) {
			t.Errorf("command list lacks the /probe command: %s", truncateRunes(body, 300))
		}
	})

	t.Run("headless startup failure finishes failed", func(t *testing.T) {
		modelURL, _ := newMockModel(t)
		root, work := v2World(t, bin, modelURL+"/v1")
		title := "v2-nosuch-agent"
		started := time.Now().UTC()
		argv := agentArgs(modeRun, 2, "nosuch", title, "probe", []string{"x"}, 0)
		code, out := runV2Headless(t, bin, root, work, argv)
		if code == 0 {
			t.Fatalf("run with an unknown agent succeeded:\n%s", truncateRunes(out, 400))
		}
		if !strings.Contains(out, `Agent not found: "nosuch"`) {
			t.Errorf("run output names no agent error:\n%s", truncateRunes(out, 400))
		}

		d := newTestDispatcher(t, "refuse")
		// The listing is stubbed empty: this subtest is about the launch
		// failure's shape, not the listing's reach.
		d.listSessions = func(context.Context, Machine, string) ([]rawSession, error) { return nil, nil }
		rec := Record{Task: TaskFeedback, Ref: "acme/r#5", Dir: work, Mode: modeRun,
			Title: title, StartedAt: started, Runner: "local"}
		d.records = []Record{rec}
		d.finishRecord(rec, &code, false)
		got := d.snapshot()[0]
		if got.ExitCode == nil || *got.ExitCode == 0 {
			t.Errorf("exit = %v, want the run's non-zero %d", got.ExitCode, code)
		}
		if !strings.Contains(got.FailReason, "no opencode session found for the dispatch") {
			t.Errorf("fail reason = %q, want the missing session", got.FailReason)
		}
	})

	t.Run("tui readiness refusals", func(t *testing.T) {
		modelURL, _ := newMockModel(t)
		root, work := v2World(t, bin, modelURL+"/v1")
		password, err := tuiPassword()
		if err != nil {
			t.Fatalf("tuiPassword: %v", err)
		}
		port := freePort(t)
		startV2Serve(t, bin, root, work, port, password)
		m := Machine{Local: true}
		ctx := context.Background()

		// A wrong password refuses fast and names authentication — a 401
		// never becomes a 200, so burning the readiness bound would hide
		// a permanent misconfiguration behind a wait.
		begin := time.Now()
		_, err = tuiStartCommand(ctx, m, work, "", port, 2, "wrong-password", "build",
			"v2-refused", "probe", nil, defaultTUITiming())
		if err == nil || !strings.Contains(err.Error(), "refused: authentication failed") {
			t.Errorf("err = %v, want an authentication refusal", err)
		}
		if elapsed := time.Since(begin); elapsed > 10*time.Second {
			t.Errorf("refusal took %s; the 401 must fail fast, not burn the bound", elapsed)
		}

		// A dead port reports no answer inside a shortened bound —
		// injected per call (tuiTiming), not through shared vars.
		dead := freePort(t)
		_, err = tuiStartCommand(ctx, m, work, "", dead, 2, password, "build",
			"v2-dead", "probe", nil, tuiTiming{readySecs: 2, startedSecs: 2, commandWait: 2 * time.Second})
		if err == nil || !strings.Contains(err.Error(), "no answer") {
			t.Errorf("err = %v, want no-answer against a dead port", err)
		}
	})
}

// v2World builds an empty world with a git work repo inside it, points
// the test process's environment at the world (every opencode the
// dispatcher then launches — version probe, listing, export — inherits
// it), and writes the work repo's opencode.json and /probe command. It
// returns the world root and the work dir.
func v2World(t *testing.T, bin, providerURL string) (root, work string) {
	t.Helper()
	root = t.TempDir()
	for _, d := range []string{"home", "config", "data", "cache", "state", "tmp"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The dispatcher runs git in the work repo with the global config
	// pointed at /dev/null, so the commit identity comes from here.
	for _, kv := range []string{
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	} {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	isolateWorld(t, root)
	t.Setenv("GH_HUD_OPENCODE_BIN", bin)
	_, work = setupClone(t)
	writeV2WorldConfig(t, work, providerURL)
	return root, work
}

// isolateWorld points the test process's environment at an empty world,
// so the dispatcher's local runs never touch the operator's opencode, gh
// or git state, and every session read back was made in the world.
func isolateWorld(t *testing.T, root string) {
	t.Helper()
	for _, s := range v2ProbeEnv(root, false, "") {
		k, v, _ := strings.Cut(s, "=")
		t.Setenv(k, v)
	}
}

// newMockModel answers every chat completion with the one word "probed",
// streaming SSE chunks in the shape the pinned binary accepted during the
// live probes. It counts calls so a test can prove the model was reached.
func newMockModel(t *testing.T) (url string, calls func() int) {
	t.Helper()
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		mu.Lock()
		n++
		mu.Unlock()
		chunk := func(delta map[string]any, finish any) string {
			b, _ := json.Marshal(map[string]any{
				"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": 0,
				"model":   "mock-model",
				"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
			})
			return "data: " + string(b) + "\n\n"
		}
		out := chunk(map[string]any{"role": "assistant", "content": "probed"}, nil) +
			chunk(map[string]any{}, "stop") + "data: [DONE]\n\n"
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, out)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() int { mu.Lock(); defer mu.Unlock(); return n }
}

// writeV2WorldConfig writes the work repo's opencode.json — the scripted
// provider and the build agent every subtest runs as — and the /probe
// command beside it (v2 appends the arguments to the template body).
func writeV2WorldConfig(t *testing.T, work, providerURL string) {
	t.Helper()
	cfg := fmt.Sprintf(`{
  "$schema": "https://opencode.ai/config.json",
  "providers": {
    "mock": {
      "name": "Mock",
      "package": "@opencode/ai/providers/openai-compatible",
      "settings": {
        "baseURL": %q,
        "apiKey": "mock-key"
      },
      "models": {
        "mock-model": {
          "name": "Mock Model"
        }
      }
    }
  },
  "agent": {
    "build": {
      "name": "Build",
      "description": "Runs the probe task.",
      "mode": "primary",
      "model": "mock/mock-model",
      "system": "You are a build agent. Do the task and answer briefly."
    }
  }
}
`, providerURL)
	writeFile(t, filepath.Join(work, "opencode.json"), cfg)
	cmdDir := filepath.Join(work, ".opencode", "command")
	if err := os.MkdirAll(cmdDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(cmdDir, "probe.md"), "Run the probe task.\n")
}

// runV2Headless runs the pinned binary's headless run the way
// dispatchLocal would — agentArgs' v2 argv in the world's env — and
// returns its exit code and combined output.
func runV2Headless(t *testing.T, bin, root, work string, argv []string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, argv...)
	cmd.Dir = work
	cmd.Env = v2ProbeEnv(root, false, "")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	code := 0
	if err != nil {
		code = 1
		if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
			code = ee.ExitCode()
		}
	}
	return code, out.String()
}

// startV2Serve starts the pinned binary's server the way a v2 TUI pane
// would: the agentArgs v2 serve argv on loopback, a password in its
// environment, the world's isolation, and the work repo as its project.
// It returns once the port answers TCP.
func startV2Serve(t *testing.T, bin, root, work string, port int, password string) {
	t.Helper()
	argv := agentArgs(modeTUI, 2, "build", "unused", "probe", nil, port)
	cmd := exec.Command(bin, argv...)
	cmd.Dir = work
	cmd.Env = append(v2ProbeEnv(root, false, ""), "OPENCODE_SERVER_PASSWORD="+password)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatalf("start serve: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		done := make(chan struct{})
		go func() { _ = cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-done
		}
	})
	addr := "127.0.0.1:" + strconv.Itoa(port)
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, time.Second)
		if err == nil {
			_ = conn.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("serve never answered on %s:\n%s", addr, truncateRunes(out.String(), 400))
}

// waitV2Assistant polls the session's messages until the run's assistant
// answer lands. Bounded: a run that never answers fails the test with the
// last messages seen.
func waitV2Assistant(t *testing.T, base, id, password string) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		req, err := http.NewRequest(http.MethodGet, base+"/api/session/"+id+"/message", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.SetBasicAuth("opencode", password)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			last = string(body)
			if strings.Contains(last, `"type":"assistant"`) {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("the run never answered within its bound; messages: %s", truncateRunes(last, 400))
}

// freePort returns a TCP port currently free on loopback.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// nonLoopbackAddr returns the first non-loopback IPv4 address of this
// host, or "" when it has none.
func nonLoopbackAddr() string {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLoopback() && ipn.IP.To4() != nil {
			return ipn.IP.String()
		}
	}
	return ""
}

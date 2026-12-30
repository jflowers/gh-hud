package dispatch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAgentArgs(t *testing.T) {
	got := agentArgs(modeRun, 1, "autonomy", "t", "uf.rebase-pr", []string{"846"}, 0)
	if want := "run --agent autonomy --title t --command uf.rebase-pr 846"; strings.Join(got, " ") != want {
		t.Errorf("run argv = %q, want %q", strings.Join(got, " "), want)
	}

	// TUI: no --prompt (it reached the model as plain text); the command
	// goes through the server on port (tuiStartCommand).
	got = agentArgs(modeTUI, 1, "autonomy", "t", "uf.run-pipeline-plan", []string{"#12", "x"}, 41234)
	want := []string{"--agent", "autonomy", "--port", "41234"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("tui argv = %q, want %q", got, want)
	}
	if p := tuiPort(); p < tuiPortMin || p >= tuiPortMin+tuiPortSpan {
		t.Errorf("tuiPort = %d, out of range", p)
	}

	// v2 headless: --standalone so the confinement env applies, and the
	// command travels as the positional message (no --command flag).
	got = agentArgs(modeRun, 2, "autonomy", "t", "uf.rebase-pr", []string{"846", "--draft"}, 0)
	if want := "run --standalone --agent autonomy --title t /uf.rebase-pr 846 --draft"; strings.Join(got, " ") != want {
		t.Errorf("v2 run argv = %q, want %q", strings.Join(got, " "), want)
	}
	// No args: the message is just the command.
	got = agentArgs(modeRun, 2, "autonomy", "t", "uf.rebase-pr", nil, 0)
	if want := "run --standalone --agent autonomy --title t /uf.rebase-pr"; strings.Join(got, " ") != want {
		t.Errorf("v2 run argv without args = %q, want %q", strings.Join(got, " "), want)
	}

	// v2 TUI: the pane hosts the server on loopback; the agent is set
	// per session at create time, not on the command line.
	got = agentArgs(modeTUI, 2, "autonomy", "t", "uf.run-pipeline-plan", nil, 41234)
	want = []string{"serve", "--hostname", "127.0.0.1", "--port", "41234"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("v2 tui argv = %q, want %q", got, want)
	}
}

// TestProductionPortDefaults is task 3.4's guard (FR-002): with
// nothing injected, production keeps its defaults — the TUI port in
// the 41000-49000 dispatch range, and no --port at all in headless
// run mode, where opencode's own embedded-server default (4096)
// governs. The numbers are the spec's, not derived from the
// constants, so a default that drifts fails this test instead of
// moving with it. OPENCODE_BIN is a test-only seam (testutil reads
// it, production never does), so setting it must change nothing.
func TestProductionPortDefaults(t *testing.T) {
	const wantMin, wantMax = 41000, 49000
	inRange := func(p int) bool { return p >= wantMin && p < wantMax }

	t.Run("TUI port range", func(t *testing.T) {
		for range 10 {
			if p := tuiPort(); !inRange(p) {
				t.Errorf("tuiPort = %d, want %d-%d", p, wantMin, wantMax-1)
			}
		}
	})

	t.Run("unconfigured options keep the range", func(t *testing.T) {
		if p := tuiPortOrDefault(Options{}); !inRange(p) {
			t.Errorf("tuiPortOrDefault(zero options) = %d, want %d-%d", p, wantMin, wantMax-1)
		}
	})

	t.Run("injected port is honored", func(t *testing.T) {
		if p := tuiPortOrDefault(Options{TUIPort: 45678}); p != 45678 {
			t.Errorf("tuiPortOrDefault(TUIPort: 45678) = %d, want 45678", p)
		}
	})

	t.Run("run mode leaves opencode's own default", func(t *testing.T) {
		// TestAgentArgs pins the exact run argv; this is the 4096
		// half of the default: no --port token is passed, so
		// opencode's embedded server (4096) decides its own port.
		args := agentArgs(modeRun, 1, "autonomy", "t", "uf.rebase-pr", []string{"846"}, 0)
		if strings.Contains(strings.Join(args, " "), "--port") {
			t.Errorf("run argv %q carries a port; want opencode's own default to govern", args)
		}
	})

	t.Run("test-only env does not reach production defaults", func(t *testing.T) {
		t.Setenv("OPENCODE_BIN", "/nonexistent/opencode")
		if p := tuiPortOrDefault(Options{}); !inRange(p) {
			t.Errorf("tuiPortOrDefault with OPENCODE_BIN set = %d, want the dispatch range unchanged", p)
		}
	})
}

func TestTUIServerDir(t *testing.T) {
	ok := `{"home":"/h","worktree":"/w/repo","directory":"/w/repo"}`
	if err := tuiServerDir(ok, "/w/repo", 1); err != nil {
		t.Errorf("same dir: %v", err)
	}
	if err := tuiServerDir(ok, "/w/other", 1); err == nil {
		t.Error("another server on the port: want error")
	}
	if err := tuiServerDir("<html>", "/w/repo", 1); err == nil {
		t.Error("not opencode: want error")
	}

	// v2 reports its directory inside /api/command's location.
	v2 := `{"location":{"directory":"/w/repo"}}`
	if err := tuiServerDir(v2, "/w/repo", 2); err != nil {
		t.Errorf("v2 same dir: %v", err)
	}
	if err := tuiServerDir(v2, "/w/other", 2); err == nil {
		t.Error("v2 another server on the port: want error")
	}
	if err := tuiServerDir(`{"location":{}}`, "/w/repo", 2); err == nil {
		t.Error("v2 missing directory: want error")
	}
}

func TestTUICommandResult(t *testing.T) {
	cases := []struct {
		out     string
		wantErr bool
	}{
		{"started\n", false},
		{"never started", true},
		{"reply 0\n{\"name\":\"NotFoundError\"}\n404", true},
		{"reply 0\n{}\n200", false},
		{"reply 7\n\n000", true},
		{"", true},
	}
	for _, c := range cases {
		if err := tuiCommandResult(c.out, defaultTUITiming().startedSecs); (err != nil) != c.wantErr {
			t.Errorf("%q: err = %v, wantErr %v", c.out, err, c.wantErr)
		}
	}
}

// TestTUIScripts runs the generated scripts against a stub opencode
// server: ready wait, then command (cut off) and first message.
func TestTUIScripts(t *testing.T) {
	var mu sync.Mutex
	var calls []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+string(body))
		mu.Unlock()
		switch r.URL.Path {
		case "/path":
			_, _ = io.WriteString(w, `{"directory":"/w/repo","worktree":"/w/repo"}`)
		case "/tui/select-session":
			_, _ = io.WriteString(w, "true")
		case "/session/ses_1/command":
			time.Sleep(7 * time.Second) // a running command holds the request
		case "/session/ses_1/message":
			_, _ = io.WriteString(w, `[{"info":{"role":"user"},"parts":[]}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	m := Machine{Local: true}
	ctx := context.Background()
	out, err := m.Run(ctx, "", "sh", "-c", tuiReadyScript(srv.URL, 1, "", defaultTUITiming().readySecs))
	if err != nil || tuiServerDir(out, "/w/repo", 1) != nil {
		t.Fatalf("ready: %q %v", out, err)
	}
	out, err = m.Run(ctx, "", "sh", "-c", tuiCommandScript(srv.URL, "ses_1", `{"command":"c","arguments":"a b"}`, 1, "", defaultTUITiming().startedSecs))
	if err != nil || tuiCommandResult(out, defaultTUITiming().startedSecs) != nil {
		t.Fatalf("command: %q %v", out, err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{
		"GET /path ",
		`POST /session/ses_1/command {"command":"c","arguments":"a b"}`,
		"GET /session/ses_1/message ",
	}
	for i, w := range want {
		if i >= len(calls) || calls[i] != w {
			t.Fatalf("calls = %q, want prefix %q", calls, want)
		}
	}
}

func TestTUITitleShown(t *testing.T) {
	long := "gh-hud ▸ issue unbound-force/unbound-force#1286"
	cases := []struct {
		term, title string
		want        bool
	}{
		{"OC | gh-hud ▸ review a/b#7", "gh-hud ▸ review a/b#7", true},
		// opencode cuts titles past 40 characters to 37 plus "…".
		{"OC | " + string([]rune(long)[:37]) + "…", long, true},
		{"OpenCode", long, false}, // home screen: the select was lost
		{"OC | other session", long, false},
		{"OC | …", long, false},
		{"", long, false},
	}
	for _, c := range cases {
		if got := tuiTitleShown(c.term, c.title); got != c.want {
			t.Errorf("tuiTitleShown(%q, %q) = %v, want %v", c.term, c.title, got, c.want)
		}
	}
}

func TestModeFor(t *testing.T) {
	d := &Dispatcher{opts: Options{Runner: "herdr", Mode: modeRun}}
	if got := d.modeFor(Machine{Name: "lap1", Mode: modeTUI}); got != modeTUI {
		t.Errorf("machine override: got %q want tui", got)
	}
	if got := d.modeFor(Machine{Name: "lap2"}); got != modeRun {
		t.Errorf("inherit: got %q want run", got)
	}
	d.opts.Runner = "local"
	if got := d.modeFor(Machine{Name: "lap1", Mode: modeTUI}); got != modeRun {
		t.Errorf("local runner: got %q want run", got)
	}
}

func TestTUIPhase(t *testing.T) {
	now := time.Now()
	fresh := Record{Runner: "herdr", Mode: modeTUI, PaneID: "w1:p2", StartedAt: now.Add(-10 * time.Second)}
	old := fresh
	old.StartedAt = now.Add(-10 * time.Minute)
	worked := fresh
	worked.Worked = true
	agent := func(status string) []herdrAgent {
		return []herdrAgent{{PaneID: "w1:p2", Status: status}}
	}
	cases := []struct {
		name   string
		r      Record
		agents []herdrAgent
		want   tuiPhase
	}{
		{"working", fresh, agent("working"), tuiLive},
		{"blocked (auto-question deciding)", worked, agent("blocked"), tuiLive},
		{"idle while starting", fresh, agent("idle"), tuiLive},
		{"idle long after start, never seen working", old, agent("idle"), tuiFinished},
		{"idle after working", worked, agent("idle"), tuiFinished},
		{"done", fresh, agent("done"), tuiFinished},
		{"pane has no agent", worked, nil, tuiGone},
	}
	for _, c := range cases {
		if got := tuiPhaseOf(c.r, c.agents, now); got != c.want {
			t.Errorf("%s: phase = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestRecordLiveTUI(t *testing.T) {
	r := Record{Runner: "herdr", Mode: modeTUI, PaneID: "w1:p2", StartedAt: time.Now(), Worked: true}
	if !recordLive(r, []herdrAgent{{PaneID: "w1:p2", Status: "blocked"}}) {
		t.Error("blocked TUI: want live")
	}
	if recordLive(r, []herdrAgent{{PaneID: "w1:p2", Status: "done"}}) {
		t.Error("done TUI still in its pane: want not live (frees the slot)")
	}
	now := time.Now()
	r.FinishedAt = &now
	if recordLive(r, []herdrAgent{{PaneID: "w1:p2", Status: "working"}}) {
		t.Error("finished TUI record: want not live")
	}
}

func TestSessionFailed(t *testing.T) {
	cases := []struct {
		name string
		out  string
		want bool
	}{
		{"clean stop", `{"info":{},"messages":[{"info":{"role":"user"}},{"info":{"role":"assistant","error":null,"finish":"stop"}}]}`, false},
		{"login noise first", "motd\n" + `{"messages":[{"info":{"role":"assistant","finish":"stop"}}]}`, false},
		{"assistant error", `{"messages":[{"info":{"role":"assistant","error":{"name":"APIError"},"finish":"stop"}}]}`, true},
		{"finish error", `{"messages":[{"info":{"role":"assistant","finish":"error"}}]}`, true},
		{"ends on user", `{"messages":[{"info":{"role":"assistant","finish":"stop"}},{"info":{"role":"user"}}]}`, true},
		{"empty", `{"messages":[]}`, true},
	}
	for _, c := range cases {
		got, err := sessionFailed(c.out)
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: failed = %v, want %v", c.name, got, c.want)
		}
	}
	if _, err := sessionFailed("not json"); err == nil {
		t.Error("garbage export: want error")
	}
}

func TestObserveAgents(t *testing.T) {
	d, err := New(Options{Root: "/tmp/ghws", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC()
	d.records = []Record{
		{Runner: "herdr", Mode: modeTUI, Machine: "lap1", PaneID: "w1:p2", StartedAt: start, SessionID: "ses_1"},
		{Runner: "herdr", Mode: modeTUI, Machine: "lap2", PaneID: "w4:p1", StartedAt: start, Worked: true},
	}
	// lap2's herdr did not answer: its record must not be judged gone.
	snaps := map[string]agentSnapshot{
		"lap1": {ok: true, agents: []herdrAgent{{PaneID: "w1:p2", Status: "blocked"}}},
		"lap2": {ok: false},
	}
	d.observeAgents(snaps)
	if !d.records[0].Worked {
		t.Error("blocked TUI: want Worked set")
	}
	if d.blockedAt("lap1", "w1:p2").IsZero() {
		t.Error("blocked agent: want blockedSince recorded")
	}
	if len(d.tuiBusy) != 0 {
		t.Errorf("tuiBusy = %v, want no finish goroutines (lap1 live, lap2 unknown)", d.tuiBusy)
	}

	first := d.blockedAt("lap1", "w1:p2")
	d.observeAgents(snaps)
	if !d.blockedAt("lap1", "w1:p2").Equal(first) {
		t.Error("still blocked: blockedSince must keep the first sighting")
	}
	snaps["lap1"] = agentSnapshot{ok: true, agents: []herdrAgent{{PaneID: "w1:p2", Status: "working"}}}
	d.observeAgents(snaps)
	if !d.blockedAt("lap1", "w1:p2").IsZero() {
		t.Error("unblocked: blockedSince must clear")
	}
}

func TestFinishTUIOutcome(t *testing.T) {
	start := time.Now().UTC()
	rec := Record{Runner: "herdr", Mode: modeTUI, PaneID: "w1:p2", StartedAt: start, SessionID: "ses_1", Worked: true}
	cases := []struct {
		name     string
		out      string
		err      error
		wantCode *int
		wantWhy  string
		calls    int
	}{
		{name: "export fails", err: errors.New("ssh lap1: boom"), wantWhy: "ssh lap1: boom", calls: 2},
		// A truncated export (opencode's piped stdout stops at the pipe
		// buffer) must not read as an outcome either.
		{name: "truncated", out: `{"messages":[{"info":{"role":"assist`, wantWhy: "opencode export", calls: 2},
		{name: "failed", out: `{"messages":[{"info":{"role":"assistant","error":{"name":"UnknownError"}}}]}`, wantCode: intPtr(1), calls: 1},
		{name: "ok", out: `{"messages":[{"info":{"role":"assistant","error":null,"finish":"stop"}}]}`, wantCode: intPtr(0), calls: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := New(Options{Root: "/tmp/ghws", StateDir: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			d.export = func(context.Context, Machine, string, string) (string, error) {
				calls++
				return tc.out, tc.err
			}
			d.records = []Record{rec}
			d.finishRecord(rec, nil, false)
			got := d.records[0]
			if got.FinishedAt == nil {
				t.Fatal("FinishedAt not set")
			}
			if calls != tc.calls {
				t.Errorf("export calls = %d, want %d", calls, tc.calls)
			}
			switch {
			case tc.wantCode == nil && got.ExitCode != nil:
				t.Errorf("ExitCode = %d, want unknown", *got.ExitCode)
			case tc.wantCode != nil && (got.ExitCode == nil || *got.ExitCode != *tc.wantCode):
				t.Errorf("ExitCode = %v, want %d", got.ExitCode, *tc.wantCode)
			}
			if tc.wantWhy == "" && got.FinishError != "" {
				t.Errorf("FinishError = %q, want none", got.FinishError)
			}
			if tc.wantWhy != "" && !strings.Contains(got.FinishError, tc.wantWhy) {
				t.Errorf("FinishError = %q, want it to mention %q", got.FinishError, tc.wantWhy)
			}
		})
	}
}

func intPtr(n int) *int { return &n }

// TestResolveTUISession_FailClosed is FR-004/FR-002 on the TUI's session
// link: resolveTUISession asks the listing and links whatever id comes
// back, so a probe that fails, a listing that can't be read, or a match
// whose id is outside the ses_ shape leaves the record unlinked — never
// linked to a broken id a later transcript read would have to refuse —
// and every path frees the pane's busy slot.
func TestResolveTUISession_FailClosed(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().UTC().Add(-time.Minute)
	rec := Record{Runner: "herdr", Mode: modeTUI, Machine: "lap1", PaneID: "w1:p2", Dir: dir, StartedAt: start}
	created := start.Add(-time.Second).UnixMilli()
	listed := func(ids ...string) string {
		entries := make([]string, len(ids))
		for i, id := range ids {
			entries[i] = fmt.Sprintf(`{"id":%q,"title":"t","updated":%d,"created":%d,"directory":%q}`, id, created, created, dir)
		}
		return "[" + strings.Join(entries, ",") + "]"
	}
	for _, c := range []struct {
		name     string
		probeErr error
		list     string
		wantID   string
	}{
		{"probe fails", errors.New("ssh lap1: no route to host"), "", ""},
		{"no session found", nil, "[]", ""},
		{"bad id match", nil, listed(`x'; rm -rf /`), ""},
		{"found", nil, listed("ses_1"), "ses_1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.ocLocal = func(context.Context) (string, error) { return "2.6.7", c.probeErr }
			d.sessionListOut = func(context.Context, Machine, string, int) (string, error) { return c.list, nil }
			d.records = []Record{rec}
			k := paneKey(rec.Machine, rec.PaneID)
			d.tuiBusy = map[string]bool{k: true}
			d.resolveTUISession(rec)
			if got := d.snapshot()[0].SessionID; got != c.wantID {
				t.Errorf("SessionID = %q, want %q", got, c.wantID)
			}
			d.mu.Lock()
			busy := d.tuiBusy[k]
			d.mu.Unlock()
			if busy {
				t.Error("tuiBusy: the pane's busy slot was not freed")
			}
		})
	}
}

// A repo without the scaffold has no /uf.* commands; the TUI's command
// request then fails with a bare 500, so the list is read first.
func TestTUIHasCommand(t *testing.T) {
	var mu sync.Mutex
	list := `[{"name":"init"},{"name":"uf.review-pr"}]`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/command" {
			mu.Lock()
			defer mu.Unlock()
			_, _ = io.WriteString(w, list)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	m := Machine{Local: true}
	ctx := context.Background()
	if err := tuiHasCommand(ctx, m, "", srv.URL, "uf.review-pr", 1, "", defaultTUITiming().commandWait); err != nil {
		t.Errorf("listed command: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "homebrew-tap")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	err := tuiHasCommand(ctx, m, dir, srv.URL, "uf.unleash", 1, "", defaultTUITiming().commandWait)
	if err == nil || !strings.Contains(err.Error(), "/uf.unleash") || !strings.Contains(err.Error(), "homebrew-tap") {
		t.Errorf("missing command: err = %v", err)
	}
	// Can't tell (no list, unreadable list): let the command answer.
	mu.Lock()
	list = "oops"
	mu.Unlock()
	if err := tuiHasCommand(ctx, m, "", srv.URL, "uf.unleash", 1, "", defaultTUITiming().commandWait); err != nil {
		t.Errorf("unreadable list: %v", err)
	}
	if err := tuiHasCommand(ctx, m, "", srv.URL+"/nowhere", "uf.unleash", 1, "", defaultTUITiming().commandWait); err != nil {
		t.Errorf("no list: %v", err)
	}
}

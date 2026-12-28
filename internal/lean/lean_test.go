package lean

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/nameguard"
)

const leanDone = `{"type":"result","is_error":false,"result":"Opened it.\nrun-result: {\"status\":\"done\",\"pr\":12}"}`

func TestJudgeLean(t *testing.T) {
	n := func(i int) *int { return &i }
	res := func(text string) string { return `{"type":"result","result":"` + text + `"}` }
	tests := []struct {
		name   string
		log    string
		exit   *int
		code   int
		pr     int
		reason string
	}{
		{"done", "noise on stderr\n" + leanDone, n(0), 0, 12, ""},
		{"failed", res(`run-result: {\"status\":\"failed\",\"why\":\"no access\"}`), n(0), 1, 0, "the agent couldn't finish: no access"},
		{"done without a pr", res(`run-result: {\"status\":\"done\"}`), n(0), 1, 0, "the agent's run-result: line names no pull request"},
		{"nothing", res(`run-result: {\"status\":\"nothing\",\"pr\":12,\"why\":\"green\"}`), n(0), 0, 12, ""},
		{"nothing without a pr", res(`run-result: {\"status\":\"nothing\"}`), n(0), 1, 0, "the agent's run-result: line names no pull request"},
		{"unknown status", res(`run-result: {\"status\":\"skipped\",\"pr\":12}`), n(0), 1, 0, `the agent's run-result: line has status "skipped"`},
		{"malformed result line", res(`run-result: {\"status\":`), n(0), 1, 0, "the agent's run-result: line doesn't parse: unexpected end of JSON input"},
		{"no line", res("All good."), n(0), 1, 0, "the agent ended without a run-result: line"},
		{"cli error", `{"type":"result","is_error":true,"result":"Not logged in"}`, n(1), 1, 0, "Not logged in"},
		{"no result", `{"type":"system"}`, n(3), 1, 0, "claude exited 3 without a result"},
		{"killed", `{"type":"assi`, nil, 1, 0, "the agent was stopped before it finished"},
		{"no result, stderr", "{\"type\":\"system\"}\nError:   Invalid API key\n\n  · Please run /login\n{\"type\":\"assi", n(1), 1, 0, "claude exited 1 without a result: Error: Invalid API key; · Please run /login"},
		{"not installed", "claude isn't installed\n", n(127), 1, 0, "claude exited 127 without a result: claude isn't installed"},
		{"killed, stderr", "{\"type\":\"system\"}\nfetch failed\n", nil, 1, 0, "the agent was stopped before it finished: fetch failed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			v, pr := Judge([]byte(tc.log), tc.exit)
			if v.Code == nil || *v.Code != tc.code || pr != tc.pr || v.Reason != tc.reason {
				t.Errorf("code %v pr %d reason %q, want %d %d %q", v.Code, pr, v.Reason, tc.code, tc.pr, tc.reason)
			}
			want := StatusFailed
			if tc.code == 0 {
				want = tc.name // the passing rows are named for their status
			}
			if v.Status != want {
				t.Errorf("status %q, want %q", v.Status, want)
			}
		})
	}
}

// What the CLI wrote to stderr is capped, so a log full of it can't flood
// the reason.
func TestJudge_StderrCapped(t *testing.T) {
	one := 1
	line := strings.Repeat("x", 600)
	v, _ := Judge([]byte(line+"\n"+line+"\n"+line+"\n"), &one)
	want := "claude exited 1 without a result: " + line + "; " + line[:398] + "…"
	if v.Reason != want {
		t.Errorf("reason = %q (%d runes), want %d runes", v.Reason, len([]rune(v.Reason)), len([]rune(want)))
	}
}

// A feedback run's threads, the model from the init event and the usage
// from the result event all come back from Judge.
func TestJudge_ThreadsModelUsage(t *testing.T) {
	log := `{"type":"system","subtype":"init","model":"claude-x-1"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"Bash","input":{}},{"type":"text","text":"hi"},{"type":"tool_use","id":"b","name":"Edit","input":{}}]}}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"c","name":"Bash","input":{}}]}}
{"type":"result","is_error":false,"num_turns":12,"total_cost_usd":0.42,"usage":{"input_tokens":100,"output_tokens":20,"cache_read_input_tokens":300,"cache_creation_input_tokens":40},"result":"Done.\nrun-result: {\"status\":\"done\",\"pr\":12,\"threads\":[{\"comment_id\":901,\"decision\":\"accept\",\"classification\":\"data-driven\",\"why\":\"right\",\"commit\":\"` + strings.Repeat("a", 40) + `\"},{\"comment_id\":902,\"decision\":\"file\",\"classification\":\"subjective\",\"why\":\"later\",\"issue\":44}]}"}
`
	zero := 0
	v, pr := Judge([]byte(log), &zero)
	if pr != 12 || v.Status != StatusDone {
		t.Fatalf("pr %d status %q (%s), want 12 done", pr, v.Status, v.Reason)
	}
	want := []Thread{
		{CommentID: 901, Decision: "accept", Classification: "data-driven", Why: "right", Commit: strings.Repeat("a", 40)},
		{CommentID: 902, Decision: "file", Classification: "subjective", Why: "later", Issue: 44},
	}
	if !slices.Equal(v.Threads, want) {
		t.Errorf("threads = %+v, want %+v", v.Threads, want)
	}
	if v.Model != "claude-x-1" {
		t.Errorf("model = %q, want claude-x-1", v.Model)
	}
	wantUsage := Usage{Input: 100, Output: 20, CacheRead: 300, CacheWrite: 40, Cost: 0.42, Turns: 12, ToolCalls: 3}
	if v.Usage == nil || *v.Usage != wantUsage {
		t.Errorf("usage = %+v, want %+v", v.Usage, wantUsage)
	}
}

// A log with no result event has no usage (run-record-harness FR-003),
// but still names its model.
func TestJudge_NoResultNoUsage(t *testing.T) {
	v, _ := Judge([]byte(`{"type":"system","subtype":"init","model":"m"}`+"\n"), nil)
	if v.Usage != nil || v.Model != "m" {
		t.Errorf("usage %+v model %q, want nil and m", v.Usage, v.Model)
	}
}

func TestPrompt_PerTask(t *testing.T) {
	it := model.Item{Repo: "acme/r", Num: 7, URL: "https://github.com/acme/r/pull/7"}
	for task, want := range map[string]string{
		"issue":    "Resolve https://github.com/acme/r/pull/7 and open a pull request.",
		"feedback": "Address the review feedback on pull request https://github.com/acme/r/pull/7.",
		"ci":       "Fix the failing checks on pull request https://github.com/acme/r/pull/7.",
		"rebase":   "Bring pull request https://github.com/acme/r/pull/7 up to date with its base branch.",
	} {
		t.Run(task, func(t *testing.T) {
			p, err := Prompt(task, it, "An earlier run left work.")
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasPrefix(p, want) {
				t.Errorf("prompt starts %q, want %q", strings.SplitN(p, "\n", 2)[0], want)
			}
			if !strings.HasSuffix(p, "\nAn earlier run left work.\n") {
				t.Error("the note isn't appended")
			}
			for _, ph := range []string{"{url}", "{repo}", "{num}"} {
				if strings.Contains(p, ph) {
					t.Errorf("%s is left unfilled", ph)
				}
			}
			// Every prompt ends with the run-result line it wants.
			if !strings.Contains(p, `run-result: {"status": "failed", "why": "<one sentence>"}`) {
				t.Error("no failed result line")
			}
		})
	}
}

// A task with no prompt is refused, never given another's (FR-003).
func TestPrompt_UnknownTask(t *testing.T) {
	for _, task := range []string{"review", "", "../issue", "issue@claude"} {
		if p, err := Prompt(task, model.Item{}, ""); err == nil || p != "" {
			t.Errorf("Prompt(%q) = %q, %v; want an error", task, p, err)
		}
	}
}

// Every prompt passes nameguard for a guarded repo (FR-009).
func TestPrompt_NameGuard(t *testing.T) {
	for _, task := range config.AgentTasks {
		p, err := Prompt(task, model.Item{Repo: "unbound-force/x", Num: 1, URL: "https://github.com/unbound-force/x/pull/1"}, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := nameguard.Check("unbound-force/x", p); err != nil {
			t.Errorf("%s: %v", task, err)
		}
	}
}

// writeClaude puts a fake claude binary running script on PATH.
func writeClaude(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestReady(t *testing.T) {
	t.Run("missing binary", func(t *testing.T) {
		t.Setenv("PATH", "/usr/bin:/bin")
		err := Ready(context.Background(), "the hub", LocalShell)
		want := "claude isn't installed on the hub"
		if err == nil || err.Error() != want {
			t.Errorf("Ready = %v, want %s", err, want)
		}
	})
	t.Run("logged out", func(t *testing.T) {
		writeClaude(t, `printf '{"loggedIn": false}\n'`)
		err := Ready(context.Background(), "the hub", LocalShell)
		want := "claude isn't logged in on the hub: run `claude auth login` there"
		if err == nil || err.Error() != want {
			t.Errorf("Ready = %v, want %s", err, want)
		}
	})
	t.Run("logged in", func(t *testing.T) {
		writeClaude(t, `printf '{"loggedIn": true}\n'`)
		if err := Ready(context.Background(), "the hub", LocalShell); err != nil {
			t.Errorf("Ready = %v, want nil", err)
		}
	})
	t.Run("unparseable status", func(t *testing.T) {
		writeClaude(t, `printf 'not json\n'`)
		err := Ready(context.Background(), "the hub", LocalShell)
		if err == nil || !strings.HasPrefix(err.Error(), "claude auth status on the hub:") || !strings.Contains(err.Error(), "invalid character") {
			t.Errorf("Ready = %v, want a claude auth status parse error", err)
		}
	})
}

func TestLeanTranscript(t *testing.T) {
	got, err := Transcript([]byte(`{"type":"system"}
{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Looking"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"go test"}}]}}
{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true}]}}
`))
	want := `{"messages":[{"info":{"role":"assistant"},"parts":[{"text":"Looking","type":"text"},{"state":{"input":{"command":"go test"},"status":"error"},"tool":"Bash","type":"tool"}]}]}`
	if err != nil || got != want {
		t.Errorf("transcript = %s, %v\nwant %s", got, err, want)
	}
}

// Binary takes the first claude on PATH, and none when PATH has none:
// the trust boundary its doc comment and the README describe.
func TestBinary(t *testing.T) {
	t.Run("first on PATH", func(t *testing.T) {
		first, second := t.TempDir(), t.TempDir()
		for _, dir := range []string{first, second} {
			if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("PATH", first+string(os.PathListSeparator)+second)
		got, err := Binary()
		if want := filepath.Join(first, "claude"); err != nil || got != want {
			t.Errorf("Binary() = %q, %v; want %q, nil", got, err, want)
		}
	})
	t.Run("missing", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		got, err := Binary()
		if got != "" || !errors.Is(err, exec.ErrNotFound) || !strings.HasPrefix(err.Error(), "claude isn't installed on the hub: ") {
			t.Errorf("Binary() = %q, %v; want \"\" and claude isn't installed on the hub: …%v", got, err, exec.ErrNotFound)
		}
	})
}

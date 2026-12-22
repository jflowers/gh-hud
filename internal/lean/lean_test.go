package lean

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{"malformed result line", res(`run-result: {\"status\":`), n(0), 1, 0, "the agent's run-result: line doesn't parse: unexpected end of JSON input"},
		{"no line", res("All good."), n(0), 1, 0, "the agent ended without a run-result: line"},
		{"cli error", `{"type":"result","is_error":true,"result":"Not logged in"}`, n(1), 1, 0, "Not logged in"},
		{"no result", `{"type":"system"}`, n(3), 1, 0, "claude exited 3 without a result"},
		{"killed", `{"type":"assi`, nil, 1, 0, "the agent was stopped before it finished"},
	}
	for _, tc := range tests {
		v, pr := Judge([]byte(tc.log), tc.exit)
		if v.Code == nil || *v.Code != tc.code || pr != tc.pr || v.Reason != tc.reason {
			t.Errorf("%s: code %v pr %d reason %q, want %d %d %q", tc.name, v.Code, pr, v.Reason, tc.code, tc.pr, tc.reason)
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

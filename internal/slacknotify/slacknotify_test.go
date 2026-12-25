package slacknotify

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

type call struct {
	name string
	args []string
}

func fakeRun(stdout, stderr string, err error, calls *[]call) Runner {
	return func(_ context.Context, name string, args ...string) ([]byte, []byte, error) {
		*calls = append(*calls, call{name, args})
		return []byte(stdout), []byte(stderr), err
	}
}

func TestNewOff(t *testing.T) {
	if New(config.SlackNotifyConfig{}) != nil {
		t.Fatal("no machine: off")
	}
}

func TestStatusOverSSH(t *testing.T) {
	var calls []call
	c := New(config.SlackNotifyConfig{Machine: "mini1", SSH: "mini1.lan", Command: "gh-slack-notify"})
	c.Run = fakeRun(`{"ref":"o/r#7","routes":["webhook:fullsend"],"last_nudged":"2026-12-10T14:00:00Z",
		"last_routes":["webhook:fullsend"],"last_by_hand":true,"nudges":2,"history_days":30}`, "", nil, &calls)
	st, err := c.Status(context.Background(), "o/r#7")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 10, 14, 0, 0, 0, time.UTC)
	if st.LastNudged == nil || !st.LastNudged.Equal(want) || !st.LastByHand || st.Nudges != 2 || st.Routes[0] != "webhook:fullsend" {
		t.Fatalf("status: %+v", st)
	}
	if len(calls) != 1 || calls[0].name != "ssh" {
		t.Fatalf("one ssh: %+v", calls)
	}
	a := calls[0].args
	if a[len(a)-2] != "mini1.lan" || a[len(a)-1] != `bash -lc ''\''gh-slack-notify'\'' '\''nudge'\'' '\''--status'\'' '\''--json'\'' '\''o/r#7'\'''` {
		t.Fatalf("remote line: %q", a)
	}
	for _, o := range []string{"BatchMode=yes", "ConnectTimeout=10"} {
		if !strings.Contains(strings.Join(a, " "), o) {
			t.Errorf("missing %s: %q", o, a)
		}
	}
}

func TestNudgeOnHub(t *testing.T) {
	var calls []call
	c := New(config.SlackNotifyConfig{Machine: "hub", Command: "/opt/gsn"})
	c.Run = fakeRun(`{"ref":"o/r#7","state":"sent","sent_at":"2026-12-10T14:00:00Z","routes":["webhook:fullsend"]}`, "", nil, &calls)
	r, err := c.Nudge(context.Background(), "o/r#7")
	if err != nil || r.State != Sent || r.SentAt == nil || r.Routes[0] != "webhook:fullsend" {
		t.Fatalf("nudge: %+v %v", r, err)
	}
	if calls[0].name != "bash" || calls[0].args[0] != "-lc" ||
		calls[0].args[1] != `'/opt/gsn' 'nudge' '--json' '--wait' '1m30s' 'o/r#7'` {
		t.Fatalf("local: %+v", calls)
	}
}

// TestNudgeOnHub_EscapesApostrophe covers the quoting branch no
// slacknotify test had reached: every ref the suite used was free of
// shell metacharacters, so the apostrophe escape never ran through
// this consumer (issue #755). A ref carrying an apostrophe must still
// reach the shell as exactly one word, so the whole built line is
// asserted, not a substring of it.
func TestNudgeOnHub_EscapesApostrophe(t *testing.T) {
	var calls []call
	c := New(config.SlackNotifyConfig{Machine: "hub", Command: "/opt/gsn"})
	c.Run = fakeRun(`{"ref":"it's","state":"sent"}`, "", nil, &calls)
	r, err := c.Nudge(context.Background(), "it's")
	if err != nil || r.State != Sent || r.Ref != "it's" {
		t.Fatalf("nudge: %+v %v", r, err)
	}
	if len(calls) != 1 || calls[0].name != "bash" || calls[0].args[0] != "-lc" ||
		calls[0].args[1] != `'/opt/gsn' 'nudge' '--json' '--wait' '1m30s' 'it'\''s'` {
		t.Fatalf("local: %+v", calls)
	}
}

func TestErrors(t *testing.T) {
	cases := []struct{ stderr, want string }{
		{"Usage: …\ngh-slack-notify: unknown command \"nudge\"", "too old"},
		{"bash: line 1: gh-slack-notify: command not found", "isn't installed on mini1"},
		{"ssh: connect to host mini1 port 22: No route to host", "gh-slack-notify on mini1: ssh: connect"},
		{"", "exit status 255"},
	}
	for _, tc := range cases {
		var calls []call
		c := New(config.SlackNotifyConfig{Machine: "mini1", SSH: "mini1", Command: "gh-slack-notify"})
		c.Run = fakeRun("", tc.stderr, errors.New("exit status 255"), &calls)
		if _, err := c.Status(context.Background(), "o/r#7"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%q: %v, want %q", tc.stderr, err, tc.want)
		}
	}
	var calls []call
	c := New(config.SlackNotifyConfig{Machine: "mini1", SSH: "mini1", Command: "gh-slack-notify"})
	c.Run = fakeRun("not json", "", nil, &calls)
	if _, err := c.Nudge(context.Background(), "o/r#7"); err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Errorf("bad json: %v", err)
	}
}

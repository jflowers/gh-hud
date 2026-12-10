// Package slacknotify asks jflowers/gh-slack-notify, where it runs, to
// nudge a PR's maintainers now, and when it last did. It runs
// `gh-slack-notify nudge [--status] --json` there over ssh: the command
// needs no tokens, only the notifier's state database, and the running
// daemon, which holds the Slack credentials, sends the nudge.
package slacknotify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// Status is `gh-slack-notify nudge --status --json`: what the notifier
// knows about a PR's nudges.
type Status struct {
	Ref string `json:"ref"`
	// Routes are where a nudge would go now; Unrouted says why none.
	Routes   []string `json:"routes"`
	Unrouted string   `json:"unrouted,omitempty"`
	// LastNudged is when a nudge last reached a route, within the
	// HistoryDays the notifier keeps; nil if none.
	LastNudged  *time.Time `json:"last_nudged,omitempty"`
	LastRoutes  []string   `json:"last_routes,omitempty"`
	LastByHand  bool       `json:"last_by_hand,omitempty"`
	Nudges      int        `json:"nudges"`
	HistoryDays int        `json:"history_days"`
	// Requested: a nudge asked for by hand waits for the daemon. Queued:
	// one waits in its outbox, Slack failing (QueuedError).
	Requested   bool   `json:"requested,omitempty"`
	Queued      bool   `json:"queued,omitempty"`
	QueuedError string `json:"queued_error,omitempty"`
	// NextReminder is the soonest the notifier would nudge again on its
	// own, and then only while the PR waits on nothing but an approval.
	NextReminder *time.Time `json:"next_reminder,omitempty"`
	RemindAfter  string     `json:"remind_after,omitempty"`
	ConfigError  string     `json:"config_error,omitempty"`
}

// Result is `gh-slack-notify nudge --json`: how a nudge by hand went.
type Result struct {
	Ref    string     `json:"ref"`
	State  string     `json:"state"` // see the State constants
	Error  string     `json:"error,omitempty"`
	SentAt *time.Time `json:"sent_at,omitempty"`
	Routes []string   `json:"routes,omitempty"`
}

// The states of a Result.
const (
	// Sent: Slack took it.
	Sent = "sent"
	// Queued: in the notifier's outbox, Slack failing; it retries.
	Queued = "queued"
	// Open: the daemon hasn't picked it up within the wait.
	Open = "open"
	// Failed: it won't be sent; Error says why.
	Failed = "failed"
)

// Runner runs a command and returns its stdout and stderr.
type Runner func(ctx context.Context, name string, args ...string) (stdout, stderr []byte, err error)

// Client runs gh-slack-notify where [slack_notify] says it is.
type Client struct {
	Machine string // for messages
	SSH     string // ssh target; "" runs it on this machine
	Command string
	Run     Runner // nil runs it with os/exec
}

// New is the client for cfg, or nil when nudging is off.
func New(cfg config.SlackNotifyConfig) *Client {
	if cfg.Machine == "" {
		return nil
	}
	return &Client{Machine: cfg.Machine, SSH: cfg.SSH, Command: cfg.Command}
}

// Wait is how long Nudge has the notifier wait for its daemon to send.
// The daemon looks for requests every few seconds between polls, and a
// nudge's AI summary can take a while.
const Wait = 90 * time.Second

// StatusTimeout bounds a Status call (an ssh and a SQLite read).
const StatusTimeout = 30 * time.Second

// Status says when ref ("owner/repo#N") was last nudged.
func (c *Client) Status(ctx context.Context, ref string) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, StatusTimeout)
	defer cancel()
	var st Status
	err := c.call(ctx, &st, "nudge", "--status", "--json", ref)
	return st, err
}

// Nudge has the notifier nudge ref's maintainers now and waits up to
// Wait for the outcome.
func (c *Client) Nudge(ctx context.Context, ref string) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, Wait+30*time.Second)
	defer cancel()
	var r Result
	err := c.call(ctx, &r, "nudge", "--json", "--wait", Wait.String(), ref)
	return r, err
}

func (c *Client) call(ctx context.Context, out any, args ...string) error {
	line := shellQuote(c.Command)
	for _, a := range args {
		line += " " + shellQuote(a)
	}
	// A login shell, so mise's shims are on the PATH (as the service has).
	name, argv := "bash", []string{"-lc", line}
	if c.SSH != "" {
		name = "ssh"
		argv = []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", c.SSH, "bash -lc " + shellQuote(line)}
	}
	run := c.Run
	if run == nil {
		run = execRun
	}
	stdout, stderr, err := run(ctx, name, argv...)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("gh-slack-notify on %s didn't answer in time", c.Machine)
		}
		msg := strings.TrimSpace(string(stderr))
		switch {
		case strings.Contains(msg, `unknown command "nudge"`):
			return fmt.Errorf("gh-slack-notify on %s is too old to nudge by hand: update it", c.Machine)
		case strings.Contains(msg, "command not found"):
			return fmt.Errorf("%s isn't installed on %s", c.Command, c.Machine)
		case msg == "":
			msg = err.Error()
		}
		return fmt.Errorf("gh-slack-notify on %s: %s", c.Machine, lastLine(msg))
	}
	if err := json.Unmarshal(stdout, out); err != nil {
		return fmt.Errorf("gh-slack-notify on %s: unreadable answer: %w", c.Machine, err)
	}
	return nil
}

func execRun(ctx context.Context, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // G204: the ref and command travel shell-quoted
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func lastLine(s string) string {
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ErrOff is the error for nudging when [slack_notify] is off.
var ErrOff = errors.New("nudging maintainers is off: set [slack_notify] machine to where gh-slack-notify runs")

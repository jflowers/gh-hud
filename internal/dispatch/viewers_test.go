package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeHerdr points herdr at a script that prints its arguments, for the
// length of the test.
func fakeHerdr(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "herdr")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"herdr $*\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestPaneTextReadsTheAgentsPane(t *testing.T) {
	fakeHerdr(t)
	d, err := New(Options{Root: "/tmp/ghws", StateDir: t.TempDir(), Machines: []Machine{{Name: "lap1", Max: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	got, err := d.PaneText(ctx, Session{PaneID: "w1:p2"}, 50)
	if err != nil || strings.TrimSpace(got) != "herdr pane read w1:p2 --lines 50" {
		t.Errorf("local pane: %q, %v", got, err)
	}
	got, _ = d.PaneText(ctx, Session{PaneID: "w1:p2"}, 1_000_000)
	if !strings.Contains(got, "--lines 2000") {
		t.Errorf("lines not clamped: %q", got)
	}
	got, _ = d.PaneText(ctx, Session{PaneID: "w1:p2"}, 0)
	if !strings.Contains(got, "--lines 1") {
		t.Errorf("lines not clamped up: %q", got)
	}
	if _, err := d.PaneText(ctx, Session{ID: "ses_x"}, 50); err == nil || err.Error() != "no herdr pane for this session" {
		t.Errorf("a session without a pane: %v", err)
	}

	live := Run{PaneID: "w1:p3", Machine: "lap1", Status: RunBlocked}
	got, err = d.RunPaneText(ctx, live, 10)
	if err != nil || strings.TrimSpace(got) != "herdr --machine lap1 pane read w1:p3 --lines 10" {
		t.Errorf("a blocked run on lap1: %q, %v", got, err)
	}
	done := Run{PaneID: "w1:p3", Status: RunOK}
	// The apps get plain words; the TUI's Watch adds its key hint to the same check.
	if _, err := d.RunPaneText(ctx, done, 10); err == nil || err.Error() != "run finished and its pane is closed" {
		t.Errorf("a finished run: %v", err)
	}
	if err := d.WatchRun(done); err == nil || err.Error() != "run finished and its pane is closed (t opens the transcript)" {
		t.Errorf("WatchRun on a finished run: %v", err)
	}
	if _, err := d.RunPaneText(ctx, Run{Status: RunRunning}, 10); err == nil || err.Error() != "no herdr pane for this run" {
		t.Errorf("a run without a pane: %v", err)
	}
}

func TestTranscriptExportsTheRunsSession(t *testing.T) {
	d, err := New(Options{Root: "/tmp/ghws", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var asked []string
	d.export = func(_ context.Context, m Machine, dir, id string) (string, error) {
		asked = append(asked, m.Name+" "+dir+" "+id)
		return `{"messages":[]}`, nil
	}
	got, err := d.Transcript(context.Background(), Run{SessionID: "ses_1", Dir: "/w/r"})
	if err != nil || got != `{"messages":[]}` {
		t.Errorf("transcript: %q, %v", got, err)
	}
	if len(asked) != 1 || !strings.HasSuffix(asked[0], " /w/r ses_1") {
		t.Errorf("exported %v", asked)
	}
	_, err = d.Transcript(context.Background(), Run{})
	if !errors.Is(err, errNoTranscript) || err.Error() != "no opencode session linked to this run" {
		t.Errorf("no session: %v", err)
	}
	if err := d.OpenTranscript(Run{}); !errors.Is(err, errNoTranscript) {
		t.Errorf("OpenTranscript says it differently: %v", err)
	}
}

// TestTranscriptRefusesBadSessionID is FR-004 at the transcript viewer: a
// run whose stored id is outside the ses_ shape is refused before the id
// reaches `opencode export` argv.
func TestTranscriptRefusesBadSessionID(t *testing.T) {
	d, err := New(Options{Root: "/tmp/ghws", StateDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	exports := 0
	d.export = func(context.Context, Machine, string, string) (string, error) {
		exports++
		return "", nil
	}
	if _, err := d.Transcript(context.Background(), Run{SessionID: "x'; rm -rf /", Dir: "/w/r"}); err == nil || !strings.Contains(err.Error(), "bad session id") {
		t.Errorf("transcript with a bad id: %v", err)
	}
	if exports != 0 {
		t.Errorf("exports = %d: a bad session id must never reach opencode export", exports)
	}
}

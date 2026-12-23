package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

func TestPrintDrift(t *testing.T) {
	var b strings.Builder
	printDrift(toolkit.Snapshot{
		DriftAt: time.Date(2026, 11, 26, 9, 0, 0, 0, time.Local),
		Drift: []toolkit.Drift{
			{Target: "acme/app", Status: toolkit.DriftFound, Files: []string{".uf/a.json"}, Added: 2, Stale: []string{".uf/config.yaml"},
				Accepted: []string{".opencode/agents/divisor-curator.md"}},
			{Target: "acme/lib", Status: toolkit.DriftNone},
			{Target: "acme/web", Status: toolkit.DriftFound, Files: []string{".uf/b"}, Fix: "https://github.com/acme/web/pull/4"},
			{Target: "acme/agents (overlay)", Status: toolkit.DriftFound, Files: []string{".uf/c"}},
			{Target: "it's (mine)", Status: toolkit.DriftFound, Files: []string{".uf/c"}},
			{Target: "it's (yours)", Status: toolkit.DriftFound, Files: []string{".uf/c"}},
		},
	}, &b)
	out := b.String()
	for _, want := range []string{
		"DRIFT (checked Nov 26 09:00)",
		"acme/app  drifted  1 tool-owned file(s) differ (+2 −0); 1 user-owned file(s) the init skips differ from the release  (gh-hud toolkit fix acme/app)",
		"    skipped by the init, differs from the release: .uf/config.yaml",
		"    customized on purpose (accept_stale): .opencode/agents/divisor-curator.md",
		"acme/lib  matches the pin\n",
		"fix: https://github.com/acme/web/pull/4",
		"(gh-hud toolkit fix acme/agents)",
		`(gh-hud toolkit fix 'it'\''s (mine)')`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	b.Reset()
	printDrift(toolkit.Snapshot{}, &b)
	if b.Len() != 0 {
		t.Errorf("printed before any check: %q", b.String())
	}
}

func TestPrimeReport(t *testing.T) {
	runs := []toolkit.Run{
		{Tool: toolkit.Tool{Name: "uf"}, Version: "0.23.0"},
		{Tool: toolkit.Tool{Name: "replicator"}, Version: "0.8.0"},
		{Tool: toolkit.Tool{Name: "gaze"}, Version: "2.7.0"},
		{Tool: toolkit.Tool{Name: "dewey"}, Version: "3.14.0"},
	}
	var b strings.Builder
	primeReport(&b, runs, map[string]string{"dewey": "3.14.0", "gaze": "2.4.0", "uf": "0.25.0"})
	out := b.String()
	for _, want := range []string{
		"uf", "0.23.0", "ahead of the pin (has 0.25.0)", // recorded newer than the pin
		"replicator", "0.8.0", "will apply (never scaffolded by gh-hud)",
		"gaze", "2.7.0", "will apply (has 2.4.0)", // behind the pin
		"dewey", "3.14.0", "at pin", // already at the pin
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}

	b.Reset()
	primeReport(&b, nil, nil)
	if b.Len() != 0 {
		t.Errorf("printed with no runs: %q", b.String())
	}
}

func TestRunToolkitPrimeUsage(t *testing.T) {
	// prime with no target is a usage error (exit 2) reported before any
	// manifest is loaded, so it never depends on one being present.
	var out, errb strings.Builder
	if code := runToolkit([]string{"prime"}, &out, &errb); code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
	if !strings.Contains(errb.String(), "name at least one target") {
		t.Errorf("missing the hint in\n%s", errb.String())
	}

	// -h prints the usage, which lists prime.
	errb.Reset()
	if code := runToolkit([]string{"prime", "-h"}, &out, &errb); code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
	if !strings.Contains(errb.String(), "gh-hud toolkit prime") {
		t.Errorf("usage doesn't mention prime:\n%s", errb.String())
	}
}

func TestDotfilesClone(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	c := config.Default()
	c.Toolkit.Dotfiles = "/srv/chezmoi"
	if got := dotfilesClone(c); got != "/srv/chezmoi" {
		t.Errorf("dotfilesClone with [toolkit] dotfiles: got %q want /srv/chezmoi", got)
	}
	c.Toolkit.Dotfiles = "~/pins"
	if got := dotfilesClone(c); got != filepath.Join(home, "pins") {
		t.Errorf("dotfilesClone with a ~ path: got %q want %q", got, filepath.Join(home, "pins"))
	}
	c.Toolkit.Dotfiles = ""
	if got := dotfilesClone(c); got != filepath.Join(home, ".local", "share", "chezmoi") {
		t.Errorf("dotfilesClone default: got %q want the chezmoi source", got)
	}
}

// hubTempDir is t.TempDir for a test that runs a hub. Hub.Run doesn't wait
// for the loops it starts, so one can still write its state just after the
// test cancels it; t.TempDir fails the test when that write lands during
// its RemoveAll. This retries the removal until the writes have stopped.
// Call it before registering the hub's cancel, so that it cleans up last.
func hubTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "gh-hud-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		deadline := time.Now().Add(5 * time.Second)
		for {
			err := os.RemoveAll(dir)
			if err == nil {
				return
			}
			if time.Now().After(deadline) {
				t.Errorf("removing the hub's temp dir: %v", err)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	return dir
}

// The coordinator buildHub wires up must report its notices through the hub
// as AlertToolkit alerts, not straight to the OS notifier: reverting
// buildToolkit's Notify wiring to notify.OSAScript, or notifying before
// hub.New assigns the hub's named return, leaves this test failing instead
// of the bug it pins.
func TestBuildHubToolkitNotifyIsAnAlert(t *testing.T) {
	dir := hubTempDir(t)
	state := filepath.Join(dir, "state")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	// The manifest exists (buildToolkit requires one) but does not parse,
	// so the coordinator's first Step fails on it and reports the failure —
	// a notify-worthy transition that runs no git or gh command.
	manifest := filepath.Join(dir, "toolkit.toml")
	if err := os.WriteFile(manifest, []byte("not a valid manifest"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A rollout in flight, so the very first Step has something to advance.
	seed := `{"rollouts":[{"id":"uf@0.22.0","tool":"uf","version":"0.22.0","stage":"pin","started":"2026-12-22T20:00:00Z","updated":"2026-12-22T20:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(state, "toolkit.json"), []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, "config.toml")
	conf := "orgs = [\"gh-hud-test-no-such-org\"]\n" +
		"notify = false\n" +
		"runner = \"local\"\n" +
		"ghws_root = \"" + filepath.Join(dir, "ghws") + "\"\n" +
		"\n" +
		"[toolkit]\n" +
		"manifest = \"" + manifest + "\"\n" +
		"dotfiles = \"" + filepath.Join(dir, "dotfiles") + "\"\n"
	if err := os.WriteFile(cfgPath, []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config.Default()
	cfg.Orgs = []string{"gh-hud-test-no-such-org"}
	cfg.Toolkit.Manifest = manifest
	cfg.Toolkit.Dotfiles = filepath.Join(dir, "dotfiles")

	h, cleanup, _ := buildHub(cfg, cfgPath, gh.New(), state, false, nil)
	t.Cleanup(cleanup)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	_, events := h.Subscribe(ctx)
	// Muted so the OS notifier stays quiet; the test reads the event stream.
	release := h.MuteNotifier()
	defer release()

	go h.Run(ctx)

	// The coordinator's failure notice must arrive as an AlertToolkit. A
	// bare receive could hang forever on a missed delivery, so guard it.
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e := <-events:
			if e.Kind != hub.EventAlert || e.Alert == nil || e.Alert.Type != hub.AlertToolkit {
				continue
			}
			if !strings.HasPrefix(e.Alert.Text, "uf@0.22.0 failed: manifest:") {
				t.Errorf("alert text %q, want the rollout failure", e.Alert.Text)
			}
			return
		case <-deadline:
			t.Fatal("the toolkit's failure notice never reached the hub")
		}
	}
}

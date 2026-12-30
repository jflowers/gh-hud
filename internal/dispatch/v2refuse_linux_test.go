//go:build linux

package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// TestV2DispatchRefusedWhenUnconfined proves FR-007's dispatch-level
// refusal end to end: a v2 machine whose confinement probe says the
// machine cannot confine an agent is refused before any pane is made.
// The fake herdr answers the server and agent checks; its log must show
// no tab or pane was ever created, and the refusal must carry the
// probe's redacted reason. Skipped under -short: the version probe runs
// the real pinned binary (subprocess-heavy, linux-x64 — hence this
// file's build tag).
func TestV2DispatchRefusedWhenUnconfined(t *testing.T) {
	if testing.Short() {
		t.Skip("pinned v2 binary probe is subprocess-heavy")
	}
	bin := v2PinnedBinary(t)
	t.Setenv("GH_HUD_OPENCODE_BIN", bin)

	dir := t.TempDir()
	logPath := filepath.Join(dir, "herdr.log")
	fakeBin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(fakeBin, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(fakeBin, "herdr")
	if err := os.WriteFile(script, []byte(`#!/bin/sh
echo "$@" >> "$GHHUD_TEST_HERDR_LOG"
case "$*" in
*"workspace list"*) printf '{"result":{"workspaces":[]}}\n' ;;
*"agent list"*) printf '{"result":{"agents":[]}}\n' ;;
*) echo "fake herdr: unexpected $*" >&2; exit 3 ;;
esac
`), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GHHUD_TEST_HERDR_LOG", logPath)
	t.Setenv("PATH", fakeBin+":"+os.Getenv("PATH"))

	d, err := New(Options{Root: "/tmp/ghws", StateDir: filepath.Join(dir, "state")})
	if err != nil {
		t.Fatal(err)
	}
	d.v2ConfinementProbe = func(context.Context, string) (v2ConfinementVerdict, error) {
		return v2ConfinementVerdict{Confined: false, Reason: "scenario external-read not denied"}, nil
	}

	m := Machine{Name: "hub", Local: true}
	co := ghws.Checkout{Workspace: "ghhud-refuse", Dir: filepath.Join(dir, "ws")}
	it := model.Item{Kind: model.KindPR, Repo: "acme/refuse", Num: 3}
	_, err = d.dispatchHerdr(context.Background(), TaskReview, it, m, co, "ghhud-refuse", nil, "refuse", "", false, agentSetup{})
	if !errors.Is(err, errV2Confinement) {
		t.Fatalf("dispatchHerdr error = %v; want a confinement refusal before start", err)
	}
	if !strings.Contains(err.Error(), "scenario external-read not denied") {
		t.Errorf("refusal %q does not carry the probe's reason", err)
	}
	assertNoHostDetails(t, err.Error())

	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	log := string(logBytes)
	for _, made := range []string{"tab create", "workspace create", "pane run"} {
		if strings.Contains(log, made) {
			t.Errorf("refusal still created a pane: herdr log contains %q:\n%s", made, log)
		}
	}
	if !strings.Contains(log, "workspace list") || !strings.Contains(log, "agent list") {
		t.Errorf("herdr log missing the pre-start checks the refusal rides on:\n%s", log)
	}
}

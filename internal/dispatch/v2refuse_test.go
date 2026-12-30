package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// v2RefuseFixture is a Dispatcher whose confinement probe is a counting
// fake, plus the fake's call count, for TestEnsureV2ConfinementRefuses.
func v2RefuseFixture(probe func(context.Context, string) (v2ConfinementVerdict, error)) (*Dispatcher, *int) {
	d, err := New(Options{Root: "/tmp/ghws", StateDir: "/tmp/ghhud-refuse-state"})
	if err != nil {
		panic(err)
	}
	calls := 0
	d.v2ConfinementProbe = func(ctx context.Context, bin string) (v2ConfinementVerdict, error) {
		calls++
		return probe(ctx, bin)
	}
	return d, &calls
}

// TestEnsureV2ConfinementRefuses covers the pre-start gate's unit
// behaviour (FR-007): an unconfined verdict refuses with the probe's
// reason, a probe that cannot run refuses fail-closed without leaking
// the raw error's paths, a Confined verdict serves from the cache for
// the TTL, and a remote machine defers to the in-pane gate instead of
// probing.
func TestEnsureV2ConfinementRefuses(t *testing.T) {
	t.Run("unconfined verdict carries reason", func(t *testing.T) {
		d, _ := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{Confined: false, Reason: "scenario external-read not denied"}, nil
		})
		err := d.ensureV2Confinement(context.Background(), Machine{Name: "hub", Local: true})
		if !errors.Is(err, errV2Confinement) {
			t.Fatalf("ensureV2Confinement error = %v; want a confinement refusal", err)
		}
		if !strings.Contains(err.Error(), "scenario external-read not denied") {
			t.Errorf("refusal %q does not carry the probe's reason", err)
		}
		assertNoHostDetails(t, err.Error())
	})

	t.Run("missing reason still names the step", func(t *testing.T) {
		d, _ := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{Confined: false}, nil
		})
		err := d.ensureV2Confinement(context.Background(), Machine{Name: "hub", Local: true})
		if !strings.Contains(err.Error(), "confinement probe reported no confinement") {
			t.Errorf("refusal %q does not name the failing step", err)
		}
	})

	t.Run("probe failure is redacted", func(t *testing.T) {
		const secret = "/secret/staging/opencode"
		d, _ := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{}, fmt.Errorf("exec %s: exit 2", secret)
		})
		err := d.ensureV2Confinement(context.Background(), Machine{Name: "hub", Local: true})
		if !errors.Is(err, errV2Confinement) {
			t.Fatalf("probe failure error = %v; want a confinement refusal", err)
		}
		if !strings.Contains(err.Error(), "confinement probe could not run") {
			t.Errorf("refusal %q does not name the failing step", err)
		}
		if strings.Contains(err.Error(), secret) {
			t.Errorf("refusal %q leaks the probe's raw error path %q (FR-007)", err, secret)
		}
		assertNoHostDetails(t, err.Error())
	})

	t.Run("confined verdict is cached for the TTL", func(t *testing.T) {
		d, calls := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{Confined: true}, nil
		})
		m := Machine{Name: "hub", Local: true}
		for i := 0; i < 2; i++ {
			if err := d.ensureV2Confinement(context.Background(), m); err != nil {
				t.Fatalf("call %d error = %v; want confined", i+1, err)
			}
		}
		if *calls != 1 {
			t.Errorf("probe ran %d times; want 1 (cached Confined verdict)", *calls)
		}
	})

	t.Run("unconfined verdict is not cached", func(t *testing.T) {
		d, calls := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{Confined: false, Reason: "scenario denied-write escaped"}, nil
		})
		m := Machine{Name: "hub", Local: true}
		for i := 0; i < 2; i++ {
			if err := d.ensureV2Confinement(context.Background(), m); !errors.Is(err, errV2Confinement) {
				t.Fatalf("call %d error = %v; want a refusal every time", i+1, err)
			}
		}
		if *calls != 2 {
			t.Errorf("probe ran %d times; want 2 (a non-Confined verdict re-probes)", *calls)
		}
	})

	t.Run("remote machine defers to the in-pane gate", func(t *testing.T) {
		d, calls := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			t.Error("remote machine must not run the local probe")
			return v2ConfinementVerdict{}, nil
		})
		if err := d.ensureV2Confinement(context.Background(), Machine{Name: "lap1", Local: false}); err != nil {
			t.Fatalf("remote machine error = %v; want nil (in-pane gate refuses)", err)
		}
		if *calls != 0 {
			t.Errorf("probe ran %d times on a remote machine; want 0", *calls)
		}
	})
}

// TestV2DispatchRefusedWhenUnconfined proves FR-007's dispatch-level
// refusal end to end: a v2 machine whose confinement probe says the
// machine cannot confine an agent is refused before any pane is made.
// The fake herdr answers the server and agent checks; its log must show
// no tab or pane was ever created, and the refusal must carry the
// probe's redacted reason. Skipped under -short: the version probe runs
// the real pinned binary (subprocess-heavy).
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

// assertNoHostDetails enforces FR-007's redaction on a refusal message:
// no absolute host paths (the pinned binary's staging directory or the
// operator's home), no hostname.
func assertNoHostDetails(t *testing.T, msg string) {
	t.Helper()
	host, err := os.Hostname()
	if err != nil {
		host = ""
	}
	for _, leak := range []string{"/home/", "/Users/", "/tmp/opencode/v2-6-7-pin", host} {
		if leak == "" {
			continue
		}
		if strings.Contains(msg, leak) {
			t.Errorf("refusal %q leaks %q (FR-007 redaction)", msg, leak)
		}
	}
}

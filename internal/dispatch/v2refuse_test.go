package dispatch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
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
// reason, a probe error whose text is redacted by construction is
// surfaced verbatim, a probe that cannot run refuses fail-closed without
// leaking the raw error's paths into the surfaced reason (the hub log
// keeps the raw cause), a Confined verdict serves from the cache
// for the TTL — keyed by machine, binary path, and the freshly probed
// version, so a binary swapped in at the same path inside the TTL
// re-probes — and a remote machine is never probed — its v2 dispatch
// refuses when the pane line is built, since the hub cannot write a
// config file into a foreign checkout.
func TestEnsureV2ConfinementRefuses(t *testing.T) {
	t.Run("unconfined verdict carries reason", func(t *testing.T) {
		d, _ := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{Confined: false, Reason: "scenario external-read not denied"}, nil
		})
		err := d.ensureV2Confinement(context.Background(), Machine{Name: "hub", Local: true}, "2.6.7")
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
		err := d.ensureV2Confinement(context.Background(), Machine{Name: "hub", Local: true}, "2.6.7")
		if !strings.Contains(err.Error(), "confinement probe reported no confinement") {
			t.Errorf("refusal %q does not name the failing step", err)
		}
	})

	t.Run("probe failure is redacted but its cause is logged", func(t *testing.T) {
		const secret = "/secret/staging/opencode"
		var logged strings.Builder
		d, _ := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{}, fmt.Errorf("exec %s: exit 2", secret)
		})
		d.logf = func(format string, args ...any) { fmt.Fprintf(&logged, format, args...) }
		err := d.ensureV2Confinement(context.Background(), Machine{Name: "hub", Local: true}, "2.6.7")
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
		// The hub log keeps the raw cause: redacted on the surface,
		// diagnosable underneath (constitution III).
		want := "dispatch: v2 confinement probe could not run: exec " + secret + ": exit 2"
		if logged.String() != want {
			t.Errorf("hub log = %q; want %q — the refusal is redacted, not undiagnosable", logged.String(), want)
		}
	})

	t.Run("redacted probe error is surfaced verbatim", func(t *testing.T) {
		// verifyV2Binary's checksum mismatch (FR-010) is redacted by
		// construction, so the refusal carries its reason instead of
		// collapsing it into the generic could-not-run step.
		const reason = "v2 probe binary checksum abc12300 does not match the pinned opencode v2.6.7 checksum def45600"
		d, _ := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{}, &v2RedactedError{reason: reason}
		})
		err := d.ensureV2Confinement(context.Background(), Machine{Name: "hub", Local: true}, "2.6.7")
		if !errors.Is(err, errV2Confinement) {
			t.Fatalf("redacted probe error = %v; want a confinement refusal", err)
		}
		if !strings.Contains(err.Error(), reason) {
			t.Errorf("refusal %q does not carry the redacted reason verbatim", err)
		}
		if strings.Contains(err.Error(), "confinement probe could not run") {
			t.Errorf("refusal %q collapsed an already-safe reason into the generic step", err)
		}
		assertNoHostDetails(t, err.Error())
	})

	t.Run("confined verdict is cached for the TTL", func(t *testing.T) {
		d, calls := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{Confined: true}, nil
		})
		m := Machine{Name: "hub", Local: true}
		for i := 0; i < 2; i++ {
			if err := d.ensureV2Confinement(context.Background(), m, "2.6.7"); err != nil {
				t.Fatalf("call %d error = %v; want confined", i+1, err)
			}
		}
		if *calls != 1 {
			t.Errorf("probe ran %d times; want 1 (cached Confined verdict)", *calls)
		}
	})

	t.Run("version change re-probes within the TTL", func(t *testing.T) {
		// The verdict is proven against one binary identity — path and
		// version — so a binary swapped in at the same path inside the
		// TTL must not inherit the old binary's Confined verdict
		// (D1): the probed version keys the cache, and a changed
		// version misses it.
		d, calls := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{Confined: true}, nil
		})
		m := Machine{Name: "hub", Local: true}
		for i, v := range []string{"2.6.7", "2.6.7", "2.6.8"} {
			if err := d.ensureV2Confinement(context.Background(), m, v); err != nil {
				t.Fatalf("call %d (version %s) error = %v; want confined", i+1, v, err)
			}
		}
		if *calls != 2 {
			t.Errorf("probe ran %d times; want 2 (the same version caches, a changed version re-probes)", *calls)
		}
	})

	t.Run("unconfined verdict is not cached", func(t *testing.T) {
		d, calls := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			return v2ConfinementVerdict{Confined: false, Reason: "scenario denied-write escaped"}, nil
		})
		m := Machine{Name: "hub", Local: true}
		for i := 0; i < 2; i++ {
			if err := d.ensureV2Confinement(context.Background(), m, "2.6.7"); !errors.Is(err, errV2Confinement) {
				t.Fatalf("call %d error = %v; want a refusal every time", i+1, err)
			}
		}
		if *calls != 2 {
			t.Errorf("probe ran %d times; want 2 (a non-Confined verdict re-probes)", *calls)
		}
	})

	t.Run("remote machine is never probed", func(t *testing.T) {
		d, calls := v2RefuseFixture(func(context.Context, string) (v2ConfinementVerdict, error) {
			t.Error("remote machine must not run the local probe")
			return v2ConfinementVerdict{}, nil
		})
		if err := d.ensureV2Confinement(context.Background(), Machine{Name: "lap1", Local: false}, "2.6.7"); err != nil {
			t.Fatalf("remote machine error = %v; want nil (the refusal comes later, when the pane line is built)", err)
		}
		if *calls != 0 {
			t.Errorf("probe ran %d times on a remote machine; want 0", *calls)
		}
	})
}

// TestV2DispatchRefusedWhenUnconfined lives in v2refuse_linux_test.go: it
// runs the real pinned binary for the version probe (linux-x64).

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

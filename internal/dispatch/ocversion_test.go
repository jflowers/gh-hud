package dispatch

// ocversion's point-of-use contract (task 2.1, FR-001): the opencode
// major is read per machine+user principal at the session call site —
// served from the cache while fresh, probed again when stale or
// missing — and a probe that fails or names no version fails closed,
// never a session parsed with a stale version. The probes are hooks
// (ocRemote, ocLocal) and staleness is set by backdating the cached
// entry the way the existing ocversion tests do, so no test sleeps
// past a TTL, runs a real ssh, or touches the developer's own
// opencode.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch/testutil"
)

// backdateVersion caches v for m with a timestamp past the TTL, the
// entry-level way TestRemoteVersionCachedWithIndex fakes staleness,
// so a stale read is set by the entry and not by sleeping.
func backdateVersion(d *Dispatcher, m Machine, v string) {
	d.cacheMu.Lock()
	d.ocVersions[ocKey(m)] = ocVersionEntry{v: v, at: time.Now().Add(-(ocVersionTTL + time.Second))}
	d.cacheMu.Unlock()
}

// seedFreshVersion caches v for m as of now — the entry a launch must
// not trust (majorAtLaunch probes anyway), where backdateVersion fakes
// the stale side instead. New creates no map, so it makes one like
// storeVersionLocked does.
func seedFreshVersion(d *Dispatcher, m Machine, v string) {
	d.cacheMu.Lock()
	if d.ocVersions == nil {
		d.ocVersions = map[string]ocVersionEntry{}
	}
	d.ocVersions[ocKey(m)] = ocVersionEntry{v: v, at: time.Now()}
	d.cacheMu.Unlock()
}

// TestVersionAtUse_SharedHostDistinguishesUsers is FR-001's shared
// host: one machine, two principals, user A on v1 and user B on v2.
// Each read must parse with its own user's major — never the other's —
// and a cache of exactly two entries holds one answer per principal.
func TestVersionAtUse_SharedHostDistinguishesUsers(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	// The same machine key with two ssh users is the shared host; with
	// the old machine-only key both principals would collide onto one
	// entry and the second probe would speak for them both.
	alice := remoteM("shared", 2)
	alice.SSH = "alice@shared.example.com"
	bob := remoteM("shared", 2)
	bob.SSH = "bob@shared.example.com"
	answers := map[string]string{
		"alice": "OPENCODE 1.14.2\n",
		"bob":   "OPENCODE 2.6.7\n",
	}
	var probes []string
	d.ocRemote = func(_ context.Context, m Machine) (string, error) {
		user, _, _ := strings.Cut(m.SSH, "@")
		out, ok := answers[user]
		if !ok {
			t.Errorf("probe for unknown principal %q", m.SSH)
			return "", errors.New("unknown principal")
		}
		probes = append(probes, user)
		return out, nil
	}
	for _, read := range []struct {
		m     Machine
		major int
	}{
		{alice, 1},
		{bob, 2},
		{alice, 1}, // re-reads come from the cache: no cross-contamination
		{bob, 2},
	} {
		got, err := d.majorFor(context.Background(), read.m)
		if err != nil {
			t.Fatalf("majorFor(%s): %v", read.m.SSH, err)
		}
		if got != read.major {
			t.Errorf("majorFor(%s) = %d, want %d", read.m.SSH, got, read.major)
		}
	}
	if !slices.Equal(probes, []string{"alice", "bob"}) {
		t.Errorf("probes = %v, want one per principal, each once", probes)
	}
	d.cacheMu.Lock()
	n := len(d.ocVersions)
	d.cacheMu.Unlock()
	if n != 2 {
		t.Errorf("cache holds %d entries, want one per principal", n)
	}
}

// TestVersionAtUse_ServesFreshRefreshesStale: a missing entry is
// probed at the point of use, the answer is served while it is fresh,
// and a stale one is probed again — with the new answer, so a host
// whose opencode moved from v1 to v2 is parsed as v2 (FR-001's first
// scenario).
func TestVersionAtUse_ServesFreshRefreshesStale(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	m := remoteM("lap1", 2)
	answer := "OPENCODE 1.14.2\n"
	probes := 0
	d.ocRemote = func(context.Context, Machine) (string, error) {
		probes++
		return answer, nil
	}
	// Missing: probed at the point of use.
	got, err := d.majorFor(context.Background(), m)
	if err != nil || got != 1 {
		t.Fatalf("missing entry: %d, %v; want 1, nil", got, err)
	}
	// Fresh: served without another probe.
	got, err = d.majorFor(context.Background(), m)
	if err != nil || got != 1 || probes != 1 {
		t.Fatalf("fresh entry: %d, %v after %d probes; want 1, nil, 1", got, err, probes)
	}
	// Stale: probed again, and with the new answer — v2 now — so the
	// read parses as v2, not the cached v1.
	backdateVersion(d, m, "1.14.2")
	answer = "OPENCODE 2.6.7\n"
	got, err = d.majorFor(context.Background(), m)
	if err != nil || got != 2 || probes != 2 {
		t.Fatalf("stale entry: %d, %v after %d probes; want 2, nil, 2", got, err, probes)
	}
	// Fresh again: served.
	got, err = d.majorFor(context.Background(), m)
	if err != nil || got != 2 || probes != 2 {
		t.Fatalf("refreshed entry: %d, %v after %d probes; want 2, nil, 2", got, err, probes)
	}
}

// TestVersionAtUse_FailedProbeFailsClosed: once the cached answer is
// stale, a probe that fails makes the read fail closed with the
// probe's error — never the stale major — and stores nothing, so a
// dead host is asked again on the next read rather than served an old
// answer (FR-001).
func TestVersionAtUse_FailedProbeFailsClosed(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	m := remoteM("lap1", 2)
	d.ocRemote = func(context.Context, Machine) (string, error) {
		return "OPENCODE 1.14.2\n", nil
	}
	got, err := d.majorFor(context.Background(), m)
	if err != nil || got != 1 {
		t.Fatalf("first read = %d, %v; want 1, nil", got, err)
	}
	backdateVersion(d, m, "1.14.2")
	probeErr := errors.New("ssh lap1: no route to host")
	probes := 0
	d.ocRemote = func(context.Context, Machine) (string, error) {
		probes++
		return "", probeErr
	}
	for read := 1; read <= 2; read++ {
		major, err := d.majorFor(context.Background(), m)
		if err == nil {
			t.Fatalf("read %d: major = %d, want a failed-closed error", read, major)
		}
		if major != 0 {
			t.Errorf("read %d: major = %d, want 0 alongside the error", read, major)
		}
		if !errors.Is(err, probeErr) {
			t.Errorf("read %d: error = %v, want the probe error wrapped", read, err)
		}
		if !strings.Contains(err.Error(), "lap1") {
			t.Errorf("read %d: error = %v, want it to name the machine", read, err)
		}
	}
	if probes != 2 {
		t.Errorf("probes = %d, want 2: a failed probe stores nothing, so each read asks again", probes)
	}
}

// TestVersionAtUse_UnparseableProbeFailsClosed: a probe that runs but
// names no version (opencode missing or muted on the machine) fails
// closed and caches its empty answer for the TTL; output that never
// came from the probe script reads as a failed probe (FR-001).
func TestVersionAtUse_UnparseableProbeFailsClosed(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	m := remoteM("lap1", 2)
	probes := 0
	d.ocRemote = func(context.Context, Machine) (string, error) {
		probes++
		return "OPENCODE \n", nil // the script's line when opencode is missing
	}
	major, err := d.majorFor(context.Background(), m)
	if err == nil || major != 0 {
		t.Fatalf("unparseable: %d, %v; want 0 and an error", major, err)
	}
	if !strings.Contains(err.Error(), "named no version") {
		t.Errorf("error = %v, want it to say the probe named no version", err)
	}
	// The empty answer is cached: the next read fails closed without
	// probing again.
	major, err = d.majorFor(context.Background(), m)
	if err == nil || major != 0 {
		t.Fatalf("fresh empty answer: %d, %v; want 0 and an error", major, err)
	}
	if probes != 1 {
		t.Errorf("probes = %d, want 1: the empty answer is cached for the TTL", probes)
	}
	// Output without the probe script's OPENCODE line never came from
	// the probe: a failed read, and nothing cached.
	backdateVersion(d, m, "")
	d.ocRemote = func(context.Context, Machine) (string, error) {
		probes++
		return "ROOT /x\n", nil
	}
	major, err = d.majorFor(context.Background(), m)
	if err == nil || major != 0 {
		t.Fatalf("no probe line: %d, %v; want 0 and an error", major, err)
	}
	if !strings.Contains(err.Error(), "OPENCODE") {
		t.Errorf("error = %v, want it to say the OPENCODE line is missing", err)
	}
	if probes != 2 {
		t.Errorf("probes = %d, want 2: only the TTL-cached empty answer skipped a probe", probes)
	}
}

// TestVersionAtUse_LocalProbesThroughHook: the hub's own machine probes
// synchronously through the same hook the display path uses, and both
// paths share one entry — the display read serves it without starting
// its own background probe.
func TestVersionAtUse_LocalProbesThroughHook(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	calls := 0
	d.ocLocal = func(context.Context) (string, error) {
		calls++
		return "opencode 2.6.7\n", nil
	}
	local := d.localMachine()
	got, err := d.majorFor(context.Background(), local)
	if err != nil || got != 2 {
		t.Fatalf("majorFor(local) = %d, %v; want 2, nil", got, err)
	}
	if v := d.opencodeVersion(local); v != "2.6.7" {
		t.Errorf("opencodeVersion(local) = %q, want %q", v, "2.6.7")
	}
	got, err = d.majorFor(context.Background(), local)
	if err != nil || got != 2 || calls != 1 {
		t.Errorf("second read = %d, %v after %d calls; want 2, nil, 1 call", got, err, calls)
	}
}

// TestVersionAtUse_LocalProbesThroughInjectedBinary is task 3.3's
// verification: the injection surface is the ocLocal hook, and a
// probe built from an actual executable — the same testutil helper
// the pinned-binary tests will point at $OPENCODE_BIN — reports
// through it. Unlike the hook-closure test above, this probe really
// executes a process the way the pinned binary will in CI:
// versionAtUse runs it, parses its --version line, caches it, and
// the display read serves the same answer.
func TestVersionAtUse_LocalProbesThroughInjectedBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns a subprocess")
	}
	d := newTestDispatcher(t, "refuse")
	bin := filepath.Join(t.TempDir(), "opencode")
	script := "#!/bin/sh\nprintf 'opencode 9.9.7\\n'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	d.ocLocal = testutil.VersionProbe(bin)
	local := d.localMachine()
	got, err := d.majorFor(context.Background(), local)
	if err != nil || got != 9 {
		t.Fatalf("majorFor(local) = %d, %v; want 9, nil", got, err)
	}
	if v := d.opencodeVersion(local); v != "9.9.7" {
		t.Errorf("opencodeVersion(local) = %q, want the injected binary's 9.9.7", v)
	}
}

// TestMajorAtLaunchProbesFresh is the launch gate's half of the version
// contract: the major is probed at the launch, never served from the TTL
// cache, so a v1→v2 upgrade on a running hub changes the very next
// dispatch rather than the first one after the TTL expires. The probe's
// answer is cached, so display and session reads serve what the launch
// just learned without probing again.
func TestMajorAtLaunchProbesFresh(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	m := remoteM("lap1", 2)
	// A fresh cached v1: majorFor would serve it; the launch must not.
	seedFreshVersion(d, m, "1.14.2")
	probes := 0
	d.ocRemote = func(context.Context, Machine) (string, error) {
		probes++
		return "OPENCODE 2.6.7\n", nil
	}
	got, probed, err := d.majorAtLaunch(context.Background(), m)
	if err != nil || got != 2 || probes != 1 {
		t.Fatalf("majorAtLaunch = %d, %v after %d probes; want 2, nil, 1 — a fresh cache entry must not serve a launch", got, err, probes)
	}
	if probed != "2.6.7" {
		t.Errorf("majorAtLaunch version = %q; want the probed %q — it keys the confinement verdict cache", probed, "2.6.7")
	}
	// The launch's answer is cached: the display read serves it without
	// starting its own probe.
	if v := d.opencodeVersion(m); v != "2.6.7" {
		t.Errorf("opencodeVersion(m) = %q, want the probed %q cached for display reads", v, "2.6.7")
	}
}

// TestMajorAtLaunchFailsClosed: every way a launch probe cannot name a
// usable major refuses the launch (FR-007) — a failed probe wraps its
// error and stores nothing, so the next launch asks again, and a probe
// that runs but names no version fails closed naming the principal,
// caching its empty answer the way versionAtUse does.
func TestMajorAtLaunchFailsClosed(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	m := remoteM("lap1", 2)
	probeErr := errors.New("ssh lap1: no route to host")
	probes := 0
	d.ocRemote = func(context.Context, Machine) (string, error) {
		probes++
		return "", probeErr
	}
	for launch := 1; launch <= 2; launch++ {
		if _, _, err := d.majorAtLaunch(context.Background(), m); !errors.Is(err, probeErr) {
			t.Fatalf("launch %d error = %v; want the probe error wrapped", launch, err)
		}
	}
	if probes != 2 {
		t.Errorf("probes = %d, want 2: a failed probe stores nothing, so each launch asks again", probes)
	}
	// A probe that runs but names no version refuses the launch naming
	// the principal, and its empty answer is cached for the reads that
	// follow.
	d.ocRemote = func(context.Context, Machine) (string, error) {
		return "OPENCODE \n", nil
	}
	_, _, err := d.majorAtLaunch(context.Background(), m)
	if err == nil || !strings.Contains(err.Error(), "named no version") || !strings.Contains(err.Error(), "lap1") {
		t.Fatalf("empty answer error = %v; want it to name the step and the machine", err)
	}
	d.cacheMu.Lock()
	cached := d.ocVersions[ocKey(m)]
	d.cacheMu.Unlock()
	if cached.v != "" {
		t.Errorf("cached answer = %q; want the empty answer cached for the reads that follow", cached.v)
	}
}

// TestMajorOf pins the version→major reduction: a semver's major is
// returned as-is — a major the decoders don't know fail-closes in
// decodeSessions, keeping its reason exact — and a version without a
// numeric major errors rather than guessing one.
func TestMajorOf(t *testing.T) {
	cases := []struct {
		v       string
		major   int
		wantErr bool
	}{
		{"1.14.2", 1, false},
		{"2.6.7", 2, false},
		{"3.0.0", 3, false},
		{"10.0.1", 10, false},
		{"", 0, true},
		{"x.y.z", 0, true},
	}
	for _, tc := range cases {
		got, err := majorOf(tc.v)
		if (err != nil) != tc.wantErr {
			t.Errorf("majorOf(%q) = %d, %v; wantErr %v", tc.v, got, err, tc.wantErr)
			continue
		}
		if got != tc.major {
			t.Errorf("majorOf(%q) = %d, want %d", tc.v, got, tc.major)
		}
	}
}

// TestVersionAtUse_PinnedBinary proves the point-of-use read against the
// real pinned binary (task 4.1): the probe output — bare "1.14.51" from
// v1, "opencode v2.6.7" from v2 — parses to the major that binary names,
// the fresh answer is served from the cache without a second probe, and
// the display read serves the same entry. A leg pinned to a major neither
// decoder knows fails here first, before its session tests report
// confusing decode errors.
func TestVersionAtUse_PinnedBinary(t *testing.T) {
	if testing.Short() {
		t.Skip("spawns the pinned opencode binary")
	}
	bin, ok := testutil.PinnedBinary()
	if !ok {
		t.Skip("OPENCODE_BIN not set: no pinned binary to probe")
	}
	defer testutil.IsolatedXDG(t)()
	d := newTestDispatcher(t, "refuse")
	local := d.localMachine()
	probes := 0
	d.ocLocal = func(ctx context.Context) (string, error) {
		probes++
		return testutil.VersionProbe(bin)(ctx)
	}
	ctx := context.Background()
	got, err := d.majorFor(ctx, local)
	if err != nil {
		t.Fatalf("majorFor: %v", err)
	}
	// The binary names its own major: the same probe output, parsed by
	// the same production reader, is the expected answer — and a major
	// no decoder knows is a mispinned leg, not a test to run.
	out, err := testutil.VersionProbe(bin)(ctx)
	if err != nil {
		t.Fatalf("probe the pinned binary: %v", err)
	}
	want, err := majorOf(parseOpencodeVersion(out))
	if err != nil {
		t.Fatalf("major of probe output %q: %v", strings.TrimSpace(out), err)
	}
	if want != 1 && want != 2 {
		t.Fatalf("pinned binary reports %q, major %d; the decoders support 1 and 2", strings.TrimSpace(out), want)
	}
	if got != want {
		t.Errorf("majorFor = %d, want %d", got, want)
	}
	// Fresh: the second read serves the cache — no second probe — and
	// the display read names the full version from the same entry.
	if got, err = d.majorFor(ctx, local); err != nil || got != want || probes != 1 {
		t.Fatalf("cached read = (%d, %v) after %d probes; want (%d, nil) after 1", got, err, probes, want)
	}
	if v := d.opencodeVersion(local); v != parseOpencodeVersion(out) {
		t.Errorf("opencodeVersion = %q, want %q", v, parseOpencodeVersion(out))
	}
}

// TestMajorFromProbe pins the pre-start probe reduction both local
// launchers dispatch on (dispatchLocal, runOpencodeSupervisor): a named
// major travels through unchanged — an unsupported one still reaches
// supportedMajor — while every way a probe can fail to name a usable
// major is an error, so the caller refuses the launch instead of
// building a v1 shape that skips the v2 confinement gate (FR-007).
func TestMajorFromProbe(t *testing.T) {
	probeErr := errors.New("probe failed")
	cases := []struct {
		name     string
		out      string
		probeErr error
		want     int
		wantErr  string
	}{
		{"named v2 major", "opencode 2.6.7\n", nil, 2, ""},
		{"named v1 major", "1.14.2\n", nil, 1, ""},
		{"named v3 major travels on for supportedMajor", "opencode 3.0.0\n", nil, 3, ""},
		{"probe error refuses", "", probeErr, 0, "opencode version probe: probe failed"},
		{"no version in output refuses", "opencode: command failed\n", nil, 0, "opencode version probe: named no version"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := majorFromProbe(tc.out, tc.probeErr)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("majorFromProbe(%q, %v) = %d, %v; want %d, nil", tc.out, tc.probeErr, got, err, tc.want)
				}
				if got != tc.want {
					t.Errorf("majorFromProbe(%q, %v) = %d, want %d", tc.out, tc.probeErr, got, tc.want)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("majorFromProbe(%q, %v) = %d, %v; want error %q", tc.out, tc.probeErr, got, err, tc.wantErr)
			}
		})
	}
}

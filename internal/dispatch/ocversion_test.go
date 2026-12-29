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
	"slices"
	"strings"
	"testing"
	"time"
)

// backdateVersion caches v for m with a timestamp past the TTL, the
// entry-level way TestRemoteVersionCachedWithIndex fakes staleness,
// so a stale read is set by the entry and not by sleeping.
func backdateVersion(d *Dispatcher, m Machine, v string) {
	d.cacheMu.Lock()
	d.ocVersions[ocKey(m)] = ocVersionEntry{v: v, at: time.Now().Add(-(ocVersionTTL + time.Second))}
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

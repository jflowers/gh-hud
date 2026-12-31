package dispatch

// Each principal's opencode version (#140). While the fleet runs mixed
// opencode majors it says which machine runs which, on the slot line, in
// the Agents view and on each run. A remote's version costs no extra ssh
// round trip: it rides along with the ghws index scan that placement
// already runs over ssh (scanRemote), and the hub's own is a local
// `opencode --version`. Either is asked at most every ocVersionTTL; in
// between the cached answer is served.
//
// The cache is keyed per principal — machine and user — because the
// version belongs to who runs opencode, not to the box: a host shared
// by two users can hold v1 for one and v2 for the other (FR-001).
// Session reads take the version at the point of use through majorFor:
// a fresh cached answer is served, a stale or missing one is probed
// again before the read, and a probe that fails or names no version
// fails closed — the error goes back to the caller, so the session
// read reports unknown instead of parsing with a stale or guessed
// version.

import (
	"context"
	"fmt"
	"os/user"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ocVersionTTL is how long a principal's opencode version is trusted
// before the next poll asks again.
const ocVersionTTL = 5 * time.Minute

// ocVersionEntry is one principal's last answer ("" = opencode didn't
// give a version) and when it came.
type ocVersionEntry struct {
	v  string
	at time.Time
}

// hubUser is the user the hub runs as: the principal behind the local
// machine's opencode, and the user ssh defaults to for targets that
// don't name one. Resolved once; "" when the system won't say.
var hubUser = sync.OnceValue(func() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	return u.Username
})

// machineUser is the user principal m's opencode runs as: the user the
// ssh target names, or the hub's own for the local machine and for
// targets without a user (where ssh itself defaults to the invoking
// user). The version probe and the session reads both run as this
// user, so the version belongs to it (FR-001).
func machineUser(m Machine) string {
	if !m.Local {
		if u, _, ok := strings.Cut(m.SSH, "@"); ok && u != "" {
			return u
		}
	}
	return hubUser()
}

// ocKey is the version cache key for m: its machine key and user
// principal. Two users sharing a machine hold one entry each, so one
// running v1 and the other v2 never read each other's answer.
func ocKey(m Machine) string {
	return m.key() + "|" + machineUser(m)
}

// principalDesc names the principal a version error is about — "lap1
// as bot" — because on a shared host the machine alone doesn't say
// whose opencode is the problem.
func principalDesc(m Machine) string {
	return m.Name + " as " + machineUser(m)
}

// ocProbeScript prints the machine's opencode version on an OPENCODE line,
// empty when opencode is missing or fails. It never fails the script.
const ocProbeScript = `printf 'OPENCODE %s\n' "$(opencode --version 2>/dev/null | head -n 1)"
`

// semverRe finds a version like 1.14.2, v2.0.0-beta.3 or 0.3.1+build in a
// line of output, as a whole word.
var semverRe = regexp.MustCompile(`(?:^|[\s(])v?(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)(?:[\s)]|$)`)

// parseOpencodeVersion reads `opencode --version` output: the first
// semantic version on its first line that has one ("1.14.2" from "1.14.2"
// or from "opencode 1.14.2"). Anything else, an error message included,
// is "".
func parseOpencodeVersion(out string) string {
	for _, line := range strings.Split(out, "\n") {
		if m := semverRe.FindStringSubmatch(strings.TrimSpace(line)); m != nil {
			return m[1]
		}
	}
	return ""
}

// parseScanVersion finds the OPENCODE line in a remote scan's output. ok is
// false when the scan didn't probe the version.
func parseScanVersion(out string) (v string, ok bool) {
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if rest, found := strings.CutPrefix(line, "OPENCODE"); found {
			return parseOpencodeVersion(rest), true
		}
	}
	return "", false
}

// opencodeVersion is m's opencode version as last polled ("" when not
// known). For the hub it starts a background `opencode --version` when the
// cached answer is older than ocVersionTTL; a remote's comes with its
// index scan (remoteIndex), which the scheduler already keeps fresh.
// This is the display read, which serves the last answer even when a
// probe fails; session reads use majorFor instead, which fails closed.
func (d *Dispatcher) opencodeVersion(m Machine) string {
	key := ocKey(m)
	d.cacheMu.Lock()
	defer d.cacheMu.Unlock()
	e, have := d.ocVersions[key]
	if m.Local && (!have || time.Since(e.at) >= ocVersionTTL) && !d.ocLocalBusy {
		d.ocLocalBusy = true
		// The probe outlives the caller on purpose; it is bounded below.
		go func() { //nolint:gosec // G118: see above
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			probe := d.ocLocal
			if probe == nil {
				probe = localOpencodeVersion
			}
			out, err := probe(ctx)
			v := ""
			if err == nil {
				v = parseOpencodeVersion(out)
			}
			d.cacheMu.Lock()
			d.storeVersionLocked(key, v)
			d.ocLocalBusy = false
			d.cacheMu.Unlock()
		}()
	}
	return e.v
}

// localOpencodeVersion runs the hub's `opencode --version`.
func localOpencodeVersion(ctx context.Context) (string, error) {
	return runCmd(ctx, "", opencodeBinary(), "--version")
}

// remoteOpencodeVersion asks a remote machine's opencode version in one
// ssh round trip, as the target's user, with the same probe script the
// index scan rides along with. The script never fails itself, so an
// answer that comes back without error did run; a machine without
// opencode reads as an empty version, which callers fail closed on.
func remoteOpencodeVersion(ctx context.Context, m Machine) (string, error) {
	return m.runScript(ctx, ocProbeScript)
}

// majorFor returns the opencode major m's session reads must parse
// with, reading the version at the point of use (FR-001): a cached
// answer younger than ocVersionTTL is served; a stale or missing one
// is probed again before the read. A probe that fails, or that runs
// and names no version, fails closed — the error is returned, never a
// stale or guessed major — so the caller (listSessions, task 2.2)
// reports the session read unknown instead of parsing. A major the
// decoders don't know (3, say) is returned as-is: decodeSessions
// fail-closes on it, keeping the reason exact.
func (d *Dispatcher) majorFor(ctx context.Context, m Machine) (int, error) {
	v, err := d.versionAtUse(ctx, m)
	if err != nil {
		return 0, err
	}
	major, err := majorOf(v)
	if err != nil {
		return 0, fmt.Errorf("opencode version on %s: %w", principalDesc(m), err)
	}
	return major, nil
}

// majorAtLaunch is majorFor's launch-gate sibling: the principal's
// opencode major probed fresh, never served from the TTL cache. A
// launch decision fails open on a stale major — a v1→v2 upgrade on a
// running hub would otherwise build the v1 pane line (no confinement
// probe, no pin check) against the now-v2 binary for the rest of the
// TTL window — while the session reads majorFor serves fail closed on
// a stale shape at decode time, which is the contract the cache was
// built for. The probe is one `opencode --version` locally or one ssh
// round trip remotely, per dispatch. Like versionAtUse it caches what
// the probe said, so display and session reads see what the launch
// just learned, and it fails closed the same way: a probe that fails
// or names no version refuses the launch. The probed version string
// rides home with the major — it keys the confinement verdict cache
// (ensureV2Confinement), so a binary swapped in at the same path
// inside the TTL cannot inherit the previous binary's Confined
// verdict (D1).
func (d *Dispatcher) majorAtLaunch(ctx context.Context, m Machine) (int, string, error) {
	v, err := d.probeVersion(ctx, m)
	if err != nil {
		return 0, "", fmt.Errorf("opencode version probe on %s: %w", principalDesc(m), err)
	}
	key := ocKey(m)
	d.cacheMu.Lock()
	d.storeVersionLocked(key, v)
	d.cacheMu.Unlock()
	if v == "" {
		return 0, "", fmt.Errorf("opencode version probe on %s: named no version", principalDesc(m))
	}
	major, err := majorOf(v)
	if err != nil {
		return 0, "", fmt.Errorf("opencode version on %s: %w", principalDesc(m), err)
	}
	return major, v, nil
}

// versionAtUse is majorFor's version-string half: the principal's
// opencode version as known at the point of use. A fresh cached answer
// is served; a stale or missing entry is probed synchronously and its
// answer cached for the TTL, so a broken principal is not re-probed on
// every session read — a fresh empty answer still fails closed here.
// A probe that failed outright stores nothing, so a dead host is asked
// again on the next read and its live error is the reason served.
func (d *Dispatcher) versionAtUse(ctx context.Context, m Machine) (string, error) {
	key := ocKey(m)
	d.cacheMu.Lock()
	e, have := d.ocVersions[key]
	stale := !have || time.Since(e.at) >= ocVersionTTL
	d.cacheMu.Unlock()
	if !stale {
		if e.v == "" {
			return "", fmt.Errorf("opencode version on %s: last probe named no version", principalDesc(m))
		}
		return e.v, nil
	}
	v, err := d.probeVersion(ctx, m)
	if err != nil {
		return "", fmt.Errorf("opencode version probe on %s: %w", principalDesc(m), err)
	}
	d.cacheMu.Lock()
	d.storeVersionLocked(key, v)
	d.cacheMu.Unlock()
	if v == "" {
		return "", fmt.Errorf("opencode version probe on %s: named no version", principalDesc(m))
	}
	return v, nil
}

// probeVersion runs m's opencode version probe synchronously and
// returns the version it named ("" when it ran and said nothing): the
// hub's own opencode locally (ocLocal), ocProbeScript over ssh on a
// remote (ocRemote). Both are hooks for tests; nil runs the real
// probe. An error is the probe's own failure — unreachable, timed
// out, or output that never came from the probe script — and is not
// cached.
func (d *Dispatcher) probeVersion(ctx context.Context, m Machine) (string, error) {
	if m.Local {
		probe := d.ocLocal
		if probe == nil {
			probe = localOpencodeVersion
		}
		out, err := probe(ctx)
		if err != nil {
			return "", err
		}
		return parseOpencodeVersion(out), nil
	}
	probe := d.ocRemote
	if probe == nil {
		probe = remoteOpencodeVersion
	}
	out, err := probe(ctx, m)
	if err != nil {
		return "", err
	}
	v, ok := parseScanVersion(out)
	if !ok {
		return "", fmt.Errorf("probe output %q had no OPENCODE line", strings.TrimSpace(out))
	}
	return v, nil
}

// majorOf reduces a version parseOpencodeVersion shaped ("1.14.2",
// "2.6.7") to its major. A version without a numeric major errors —
// the caller fails closed instead of parsing sessions with a guessed
// major (design D2).
func majorOf(v string) (int, error) {
	major, _, _ := strings.Cut(v, ".")
	n, err := strconv.Atoi(major)
	if err != nil {
		return 0, fmt.Errorf("opencode major of version %q: %w", v, err)
	}
	return n, nil
}

// majorFromProbe reduces a version probe's answer to the major a local
// run dispatches on (design D1): a probe that failed, named no version,
// or named no numeric major is an error — the caller cannot rule out v2,
// so it refuses the launch (FR-007) instead of running a guessed v1
// shape whose argv, env, and confinement gate were built for v1. A named
// major travels through unchanged, so an unsupported major still reaches
// supportedMajor, which fails closed with the caller's own wrap. This
// matches majorFor, which the herdr path already fails closed on.
func majorFromProbe(out string, probeErr error) (int, error) {
	if probeErr != nil {
		return 0, fmt.Errorf("opencode version probe: %w", probeErr)
	}
	v := parseOpencodeVersion(out)
	if v == "" {
		return 0, fmt.Errorf("opencode version probe: named no version")
	}
	major, err := majorOf(v)
	if err != nil {
		return 0, fmt.Errorf("opencode version probe: %w", err)
	}
	return major, nil
}

// supportedMajor fails closed on a major the version-dispatched paths
// have no argv or decoder for: a fleet machine on major 3 must refuse
// its launch and session reads with the exact reason, not run a v1 or
// v2 shape against it (design D1: version dispatch, never guessing).
// Its error text matches decodeSessions' so callers wrap one way.
func supportedMajor(major int) error {
	if major != 1 && major != 2 {
		return fmt.Errorf("unsupported opencode major %d", major)
	}
	return nil
}

// versionStale reports whether the principal's opencode version should
// be asked again (never asked, or older than ocVersionTTL).
func (d *Dispatcher) versionStale(key string) bool {
	d.cacheMu.Lock()
	defer d.cacheMu.Unlock()
	e, have := d.ocVersions[key]
	return !have || time.Since(e.at) >= ocVersionTTL
}

// storeVersionLocked records a principal's answer; cacheMu must be held.
func (d *Dispatcher) storeVersionLocked(key, v string) {
	if d.ocVersions == nil {
		d.ocVersions = map[string]ocVersionEntry{}
	}
	d.ocVersions[key] = ocVersionEntry{v: v, at: time.Now()}
}

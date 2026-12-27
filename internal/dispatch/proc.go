package dispatch

import (
	"errors"
	"fmt"
)

// errProcUnsupported reports that this platform as a whole cannot
// supply process identity. It is a different failure class from any
// per-pid read error: callers match it with errors.Is to route such
// records to a bounded-window fallback instead of treating every pid
// as merely unreadable.
var errProcUnsupported = errors.New("process identity unsupported on this platform")

// procIdentitySupported reports whether this platform as a whole can
// supply process identity — the platform-wide condition that routes a
// previous hub incarnation's lean runs to FR-004's bounded-kill-window
// fallback instead of the identity gate (lean.go). It is
// errProcUnsupported's static companion: the sentinel can only be
// learned from a pid read, which a reap pass must never do just to
// probe the platform, so the build-tagged platform files state it
// outright — proc_other.go clears it on every GOOS the hub does not
// target, and proc_linux.go and proc_darwin.go keep the supported
// default. Tests inject it.
var procIdentitySupported = true

// procStartToken returns the raw start token for a pid: the process
// identity a restarted hub checks a stale pid against (FR-001). It is
// nil until a build-tagged platform file installs a default:
// proc_other.go installs a constant stub on every GOOS the hub does
// not target, and the later proc_linux.go and proc_darwin.go, which
// arrive with the rest of this change, replace that stub with the
// real readers on the two platforms the hub does target. Tests swap
// it to exercise verifyPID on every platform.
var procStartToken func(pid int) (uint64, error)

// maxPID is the largest pid the hub will signal: 2^22, Linux's default
// pid_max, comfortably above the pid space of every other platform
// the hub runs on. A pid at or below 1 cannot be an agent the hub
// started (1 is init), and one above maxPID cannot exist, so both
// ends of the range are rejected before any path or command.
const maxPID = 1 << 22

// validPID reports whether pid is within the bounds every persisted pid
// must meet before the hub signals it: greater than 1 and at most maxPID.
// The reaper's verification path and the explicit cancel share it — the
// cancel is exempt from the identity check, never from this sanity bound.
func validPID(pid int) bool {
	return pid > 1 && pid <= maxPID
}

// verifyPID reports whether the process behind pid is the one that
// recorded the start token want.
//
// Outcomes:
//
//   - (true, nil): the pid's current token equals want: verified.
//   - (false, nil): unverified with no error to log. Either the
//     tokens differ, or want is zero: the record stored no identity,
//     and callers check that first (FR-003 governs such records);
//     verifyPID never vouches for a bare pid.
//   - (false, err): fail closed. The pid counts as unverified, and
//     the error is never license to kill it. errProcUnsupported
//     means the platform as a whole cannot supply process identity;
//     callers match it with errors.Is to route the record to a
//     bounded-window fallback. Any other error means this one pid
//     could not be read.
//
// A pid outside 2..maxPID is rejected before any path is built or
// command is run, so a nonsensical pid never reaches the host.
//
// Tokens compare by exact equality: both sides come from the same
// source in its raw units (Linux reports a process start time in
// ticks). Where a representation forces a conversion, the hook and
// its callers keep any tolerance to one unit of the source's own
// granularity.
func verifyPID(pid int, want uint64) (bool, error) {
	if !validPID(pid) {
		return false, fmt.Errorf("verify pid %d: pid must be > 1 and <= %d", pid, maxPID)
	}
	if want == 0 {
		// No stored identity (FR-003): the record stays unverified
		// rather than trusting a bare pid.
		return false, nil
	}
	if procStartToken == nil {
		// Defensive: a build-tagged platform file should have installed
		// a hook by now. The platform counts as unsupported, not broken.
		return false, errProcUnsupported
	}
	cur, err := procStartToken(pid)
	if err != nil {
		// Passes through unchanged: errProcUnsupported keeps its identity
		// for errors.Is, and any other error marks this one pid
		// unverified, fail closed.
		return false, err
	}
	return cur == want, nil
}

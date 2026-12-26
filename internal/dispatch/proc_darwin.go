//go:build darwin

package dispatch

import (
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// runPS runs ps with argv and returns its combined output. It is a hook
// for tests: they swap it for a canned runner so no test ever spawns a
// real ps. The default hands argv to exec.Command unchanged — an
// argument array, never a shell command line.
var runPS = func(argv ...string) (string, error) {
	out, err := exec.Command("ps", argv...).CombinedOutput()
	return string(out), err
}

// lstartLayout parses lstart's date fields with the leading weekday
// dropped: ps prints "Mon Dec 26 19:23:00 2026", and the weekday is not
// part of the layout.
const lstartLayout = "Jan 2 15:04:05 2006"

// readDarwinLstart returns the lstart of `ps -o lstart= -p <pid>` as
// Unix seconds: the process start token a restarted hub checks a stale
// pid against (FR-001). A runner error, empty output, an unparsable
// date or a date before the epoch fails closed with an error, so
// verifyPID counts the pid as unverified rather than vouching for it.
//
// The command is an argument array, []string{"-o", "lstart=", "-p",
// strconv.Itoa(pid)}, handed to the injected runner — never a shell
// command line, so no pid value can alter which program runs.
//
// lstart prints local time and pads single-digit days with a second
// space; strings.Fields normalizes the spacing, the leading weekday is
// dropped, and the rest parses in time.Local.
//
// The seconds are returned unconverted: both the stored and the current
// token come from this same ps lstart source, so verifyPID's exact
// comparison holds. Per FR-002, any future mixed-source comparison must
// keep tolerance within one unit of lstart's own granularity (1s) —
// never a blanket sub-second bound.
func readDarwinLstart(run func(argv ...string) (string, error), pid int) (uint64, error) {
	// An argument array, never a shell: ps sees exactly these flags and
	// a plain decimal pid.
	argv := []string{"-o", "lstart=", "-p", strconv.Itoa(pid)}
	out, err := run(argv...)
	if err != nil {
		return 0, fmt.Errorf("run ps -o lstart= -p %d: %w", pid, err)
	}
	fields := strings.Fields(out)
	// lstart is exactly five fields: weekday, month, day, time, year.
	// Empty output is the 0-field case of the same failure.
	if len(fields) != 5 {
		return 0, fmt.Errorf("parse ps -o lstart= -p %d: lstart %q: %d fields, want 5", pid, out, len(fields))
	}
	// fields[0] is the weekday lstart leads with; rejoining the rest
	// collapses the double space single-digit days carry.
	started, err := time.ParseInLocation(lstartLayout, strings.Join(fields[1:], " "), time.Local)
	if err != nil {
		return 0, fmt.Errorf("parse ps -o lstart= -p %d: lstart %q: %w", pid, out, err)
	}
	sec := started.Unix()
	if sec < 0 {
		// No live process predates the epoch: the pid counts as
		// unverified rather than wrapping a negative count into a
		// nonsense token.
		return 0, fmt.Errorf("parse ps -o lstart= -p %d: lstart %q: date before the epoch", pid, out)
	}
	return uint64(sec), nil
}

// init installs the macOS default for procStartToken: it reads through
// runPS, which tests swap for a canned runner. The hook stays
// injectable — withProcHook in proc_test.go swaps it — this is only
// the default.
func init() {
	procStartToken = func(pid int) (uint64, error) {
		return readDarwinLstart(runPS, pid)
	}
}

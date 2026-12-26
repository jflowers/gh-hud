//go:build linux

package dispatch

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// procfsRoot is the procfs mount the Linux start-token hook reads
// through. It is "/proc" on a real host and a t.TempDir() fixture tree
// in tests, so no test ever reads the host's /proc. The hook itself is
// injectable the same way: tests may swap procStartToken wholesale.
var procfsRoot = "/proc"

// readLinuxStartTicks returns field 22 (starttime) of <root>/<pid>/stat:
// the process's raw start time in clock ticks since boot. Any unreadable
// or malformed stat fails closed with an error, so verifyPID counts the
// pid as unverified rather than vouching for it.
//
// The comm field (field 2) may contain spaces and parentheses, so parsing
// starts after the line's final ')' — never at whitespace field 1. The
// tokens after that ')' are stat fields 3, 4, 5, ...; starttime is field
// 22, i.e. the token at index 22-3 = 19 of that remainder.
//
// The ticks are returned unconverted (FR-002): both the stored and the
// current token are raw same-source ticks, and verifyPID compares them
// by exact equality — no btime or CLK_TCK arithmetic happens here.
func readLinuxStartTicks(root string, pid int) (uint64, error) {
	path := filepath.Join(root, strconv.Itoa(pid), "stat")
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, fmt.Errorf("read %s: %w", path, err)
	}
	line := string(raw)
	closeParen := strings.LastIndex(line, ")")
	if closeParen < 0 {
		return 0, fmt.Errorf("parse %s: no ')' closing the comm field", path)
	}
	// The first token after ')' is field 3 (state), so field 22 sits at
	// index 22-3 of the remainder.
	const starttimeIdx = 22 - 3
	fields := strings.Fields(line[closeParen+1:])
	if len(fields) <= starttimeIdx {
		return 0, fmt.Errorf("parse %s: %d fields after the comm field, want at least %d", path, len(fields), starttimeIdx+1)
	}
	ticks, err := strconv.ParseUint(fields[starttimeIdx], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("parse %s: field 22 starttime %q: %w", path, fields[starttimeIdx], err)
	}
	return ticks, nil
}

// init installs the Linux default for procStartToken: it reads through
// procfsRoot, which tests point at a fixture tree. The hook stays
// injectable — withProcHook in proc_test.go swaps it — this is only the
// default.
func init() {
	procStartToken = func(pid int) (uint64, error) {
		return readLinuxStartTicks(procfsRoot, pid)
	}
}

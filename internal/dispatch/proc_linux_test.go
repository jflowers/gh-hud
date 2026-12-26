//go:build linux

package dispatch

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// writeStatFixture writes a /proc-shaped <root>/<pid>/stat file holding
// line and returns its path: the fixture the tests read instead of the
// host's /proc. Like a real stat file, the line ends with a newline.
func writeStatFixture(t *testing.T, root string, pid int, line string) string {
	t.Helper()
	dir := filepath.Join(root, strconv.Itoa(pid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("MkdirAll %s: %v", dir, err)
	}
	path := filepath.Join(dir, "stat")
	if err := os.WriteFile(path, []byte(line+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile %s: %v", path, err)
	}
	return path
}

// statLine builds a realistic full 52-field /proc/<pid>/stat line: the
// pid, the parenthesised comm, then fields 3..52 of proc(5). The token
// marked below at index 19 of the post-')' remainder is field 22,
// starttime; its neighbours (itrealvalue, vsize) carry distinct values,
// so a mis-counted index returns a different number and the test fails.
func statLine(pid int, comm string, starttime uint64) string {
	rest := []string{
		"S",                               // field 3   state
		"1",                               // field 4   ppid
		"1234",                            // field 5   pgrp
		"1234",                            // field 6   session
		"0",                               // field 7   tty_nr
		"-1",                              // field 8   tpgid
		"4194560",                         // field 9   flags
		"12345",                           // field 10  minflt
		"6789",                            // field 11  cminflt
		"0",                               // field 12  majflt
		"12",                              // field 13  cmajflt
		"345",                             // field 14  utime
		"67",                              // field 15  stime
		"0",                               // field 16  cutime
		"0",                               // field 17  cstime
		"20",                              // field 18  priority
		"0",                               // field 19  nice
		"3",                               // field 20  num_threads
		"0",                               // field 21  itrealvalue
		strconv.FormatUint(starttime, 10), // field 22  starttime  <- index 19 after ')'
		"123456789",                       // field 23  vsize
		"4567",                            // field 24  rss
		"18446744073709551615",            // field 25  rsslim
		"4194304",                         // field 26  startcode
		"4259840",                         // field 27  endcode
		"140724800000",                    // field 28  startstack
		"0",                               // field 29  kstkesp
		"0",                               // field 30  kstkeip
		"0",                               // field 31  signal
		"0",                               // field 32  blocked
		"4098",                            // field 33  sigignore
		"4098",                            // field 34  sigcatch
		"0",                               // field 35  wchan
		"0",                               // field 36  nswap
		"0",                               // field 37  cnswap
		"17",                              // field 38  exit_signal
		"2",                               // field 39  processor
		"0",                               // field 40  rt_priority
		"0",                               // field 41  policy
		"0",                               // field 42  delayacct_blkio_ticks
		"0",                               // field 43  guest_time
		"0",                               // field 44  cguest_time
		"4259840",                         // field 45  start_data
		"4310552",                         // field 46  end_data
		"4317184",                         // field 47  start_brk
		"140725000000",                    // field 48  arg_start
		"140725001000",                    // field 49  arg_end
		"140725002000",                    // field 50  env_start
		"140725003000",                    // field 51  env_end
		"0",                               // field 52  exit_code
	}
	return fmt.Sprintf("%d (%s) %s", pid, comm, strings.Join(rest, " "))
}

// Field 22 (starttime) must be read even when the comm field contains
// spaces and parentheses: parsing starts after the line's final ')', so
// the comm can never shift the field count.
func TestProcLinux_ExtractsField22DespiteParenthesisedComm(t *testing.T) {
	const pid = 1234
	const starttime = 987654321

	t.Run("comm_with_spaces_and_nested_paren", func(t *testing.T) {
		root := t.TempDir()
		line := statLine(pid, "claude (dev)", starttime)
		// Pin the fixture's shape independently of the parser: fields
		// 3..52 must be present, or the index arithmetic below proves
		// nothing about a realistic stat line.
		rest := line[strings.LastIndex(line, ")")+1:]
		if got := len(strings.Fields(rest)); got != 50 {
			t.Fatalf("the fixture carries %d tokens after the comm field, want 50 (stat fields 3..52)", got)
		}
		writeStatFixture(t, root, pid, line)
		got, err := readLinuxStartTicks(root, pid)
		if err != nil {
			t.Fatalf("readLinuxStartTicks: %v", err)
		}
		if got != starttime {
			t.Errorf("token = %d, want %d: field 22 must survive a spaced, nested-paren comm", got, starttime)
		}
	})

	t.Run("comm_ending_in_paren_uses_the_last_paren", func(t *testing.T) {
		const pid = 4321
		root := t.TempDir()
		writeStatFixture(t, root, pid, statLine(pid, "agent)two", starttime))
		got, err := readLinuxStartTicks(root, pid)
		if err != nil {
			t.Fatalf("readLinuxStartTicks: %v", err)
		}
		if got != starttime {
			t.Errorf("token = %d, want %d: only the line's last ')' closes the comm field", got, starttime)
		}
	})
}

// A pid with no stat file under the root is unverified, fail closed:
// the token stays zero and the error names the path that was missing.
func TestProcLinux_MissingPIDFileIsUnverified(t *testing.T) {
	root := t.TempDir()
	const pid = 4242
	got, err := readLinuxStartTicks(root, pid)
	if err == nil {
		t.Fatal("readLinuxStartTicks succeeded, want an error: no stat file exists for the pid")
	}
	if got != 0 {
		t.Errorf("token = %d, want 0 alongside the error", got)
	}
	if want := filepath.Join(root, strconv.Itoa(pid), "stat"); !strings.Contains(err.Error(), want) {
		t.Errorf("error = %q, want it to mention the missing path %q", err.Error(), want)
	}
}

// A malformed stat line never yields a token: every shape fails closed
// with an error naming the file, and the token stays zero.
func TestProcLinux_MalformedStatIsUnverified(t *testing.T) {
	t.Run("no_closing_paren", func(t *testing.T) {
		const pid = 5150
		root := t.TempDir()
		path := writeStatFixture(t, root, pid, "5150 claude S 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0")
		got, err := readLinuxStartTicks(root, pid)
		if err == nil {
			t.Fatal("readLinuxStartTicks succeeded, want an error: the line has no ')' to parse after")
		}
		if got != 0 {
			t.Errorf("token = %d, want 0 alongside the error", got)
		}
		if want := fmt.Sprintf("parse %s: no ')' closing the comm field", path); err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})

	t.Run("field_22_not_an_integer", func(t *testing.T) {
		const pid = 5151
		root := t.TempDir()
		// Field 22 sits where statLine puts it, but it is not a number.
		path := writeStatFixture(t, root, pid,
			"5151 (claude) S 1 1234 1234 0 -1 0 0 0 0 0 0 0 0 0 0 0 0 0 not-ticks 123456789 4567")
		got, err := readLinuxStartTicks(root, pid)
		if err == nil {
			t.Fatal("readLinuxStartTicks succeeded, want an error: field 22 is not an integer")
		}
		if got != 0 {
			t.Errorf("token = %d, want 0 alongside the error", got)
		}
		want := fmt.Sprintf("parse %s: field 22 starttime %q: strconv.ParseUint: parsing %q: invalid syntax",
			path, "not-ticks", "not-ticks")
		if err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})

	t.Run("truncated_after_the_comm_field", func(t *testing.T) {
		const pid = 5152
		root := t.TempDir()
		path := writeStatFixture(t, root, pid, "5152 (claude) S 1 0")
		got, err := readLinuxStartTicks(root, pid)
		if err == nil {
			t.Fatal("readLinuxStartTicks succeeded, want an error: the line ends long before field 22")
		}
		if got != 0 {
			t.Errorf("token = %d, want 0 alongside the error", got)
		}
		if want := fmt.Sprintf("parse %s: 3 fields after the comm field, want at least 20", path); err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})
}

// The init-installed default hook reads through procfsRoot: pointing the
// root at a fixture makes the default hook return the fixture's token
// without ever touching the host's real /proc.
func TestProcLinux_DefaultHookUsesProcfsRoot(t *testing.T) {
	root := t.TempDir()
	const pid = 1234
	const starttime = 555777999
	writeStatFixture(t, root, pid, statLine(pid, "claude", starttime))

	origRoot, origHook := procfsRoot, procStartToken
	procfsRoot = root
	t.Cleanup(func() {
		procfsRoot = origRoot
		procStartToken = origHook
	})

	got, err := procStartToken(pid)
	if err != nil {
		t.Fatalf("the default hook: %v", err)
	}
	if got != starttime {
		t.Errorf("the default hook returned %d, want %d: it must read through procfsRoot", got, starttime)
	}
}

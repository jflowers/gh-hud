//go:build darwin

package dispatch

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"testing"
	"time"
)

// A well-formed lstart parses to the exact Unix seconds of the local
// wall clock it names. The weekday lstart leads with is dropped by the
// reader, so its value never reaches the token, and single-digit days
// print with a second space that must not shift the fields. Expected
// tokens come from time.Date in time.Local because ps prints local
// time; no test reads the host's clock or spawns a real ps.
func TestProcDarwin_ParsesLstartToUnixSeconds(t *testing.T) {
	const pid = 4242

	t.Run("two_digit_day", func(t *testing.T) {
		run := func(_ ...string) (string, error) {
			// A real ps ends the line with a newline.
			return "Mon Dec 26 19:23:00 2026\n", nil
		}
		got, err := readDarwinLstart(run, pid)
		if err != nil {
			t.Fatalf("readDarwinLstart: %v", err)
		}
		want := uint64(time.Date(2026, time.December, 26, 19, 23, 0, 0, time.Local).Unix())
		if got != want {
			t.Errorf("token = %d, want %d: lstart's local wall clock as Unix seconds", got, want)
		}
	})

	t.Run("single_digit_day_double_space", func(t *testing.T) {
		run := func(_ ...string) (string, error) {
			return "Sat Jan  3 09:05:07 2026\n", nil
		}
		got, err := readDarwinLstart(run, pid)
		if err != nil {
			t.Fatalf("readDarwinLstart: %v", err)
		}
		want := uint64(time.Date(2026, time.January, 3, 9, 5, 7, 0, time.Local).Unix())
		if got != want {
			t.Errorf("token = %d, want %d: the double space before a single-digit day must not shift the fields", got, want)
		}
	})
}

// A ps that fails marks this one pid unverified, fail closed: the token
// stays zero, and the runner's message survives the wrap, matchable
// with errors.Is.
func TestProcDarwin_RunnerErrorIsUnverified(t *testing.T) {
	const pid = 4242
	runnerErr := errors.New("exit status 1")
	run := func(_ ...string) (string, error) {
		// The output parses cleanly, so only the err check keeps this a
		// failure: swallowing the error would yield a token.
		return "Mon Dec 26 19:23:00 2026\n", runnerErr
	}
	got, err := readDarwinLstart(run, pid)
	if err == nil {
		t.Fatal("readDarwinLstart succeeded, want the runner's error")
	}
	if got != 0 {
		t.Errorf("token = %d, want 0 alongside the error", got)
	}
	if !errors.Is(err, runnerErr) {
		t.Errorf("errors.Is(%v, the runner's error) = false, want true: the wrap must keep the chain", err)
	}
	want := fmt.Sprintf("run ps -o lstart= -p %d: %s", pid, runnerErr)
	if err.Error() != want {
		t.Errorf("error = %q, want %q: the runner's message preserved by the wrap", err.Error(), want)
	}
}

// Output that is not one five-field lstart date never yields a token:
// every shape fails closed with an error naming what ps printed.
func TestProcDarwin_EmptyOrUnparsableOutputIsUnverified(t *testing.T) {
	const pid = 4242

	t.Run("empty_output", func(t *testing.T) {
		run := func(_ ...string) (string, error) {
			return "", nil
		}
		got, err := readDarwinLstart(run, pid)
		if err == nil {
			t.Fatal("readDarwinLstart succeeded, want an error: ps printed nothing")
		}
		if got != 0 {
			t.Errorf("token = %d, want 0 alongside the error", got)
		}
		if want := fmt.Sprintf("parse ps -o lstart= -p %d: lstart %q: 0 fields, want 5", pid, ""); err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})

	t.Run("wrong_field_count", func(t *testing.T) {
		const out = "ps: no such process"
		run := func(_ ...string) (string, error) {
			return out, nil
		}
		got, err := readDarwinLstart(run, pid)
		if err == nil {
			t.Fatal("readDarwinLstart succeeded, want an error: four fields is not a lstart date")
		}
		if got != 0 {
			t.Errorf("token = %d, want 0 alongside the error", got)
		}
		if want := fmt.Sprintf("parse ps -o lstart= -p %d: lstart %q: 4 fields, want 5", pid, out); err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})

	t.Run("unparsable_date", func(t *testing.T) {
		const out = "Mon Dec 26 19:23:00 20X6"
		run := func(_ ...string) (string, error) {
			return out, nil
		}
		got, err := readDarwinLstart(run, pid)
		if err == nil {
			t.Fatal("readDarwinLstart succeeded, want an error: the year is not a year")
		}
		if got != 0 {
			t.Errorf("token = %d, want 0 alongside the error", got)
		}
		// The wrap carries the raw output and the parse error on the
		// weekday-dropped, single-spaced value.
		want := fmt.Sprintf("parse ps -o lstart= -p %d: lstart %q: parsing time \"Dec 26 19:23:00 20X6\" as %q: cannot parse \"20X6\" as \"2006\"",
			pid, out, lstartLayout)
		if err.Error() != want {
			t.Errorf("error = %q, want %q", err.Error(), want)
		}
	})
}

// A lstart before the epoch cannot name a live process: the pid stays
// unverified rather than wrapping a negative second count into a token.
func TestProcDarwin_PreEpochLstartIsUnverified(t *testing.T) {
	const pid = 4242
	const out = "Mon Feb 13 09:31:30 1929\n"
	run := func(_ ...string) (string, error) {
		return out, nil
	}
	got, err := readDarwinLstart(run, pid)
	if err == nil {
		t.Fatal("readDarwinLstart succeeded, want an error: no live process predates the epoch")
	}
	if got != 0 {
		t.Errorf("token = %d, want 0 alongside the error", got)
	}
	if want := fmt.Sprintf("parse ps -o lstart= -p %d: lstart %q: date before the epoch", pid, out); err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

// ps is invoked with an argument array — never a shell command line —
// and the init-installed default hook routes through runPS, so swapping
// runPS redirects the default without ever reaching the host.
func TestProcDarwin_ArgumentsAreAnArrayNeverAShell(t *testing.T) {
	const pid = 4242

	var gotArgv []string
	calls := 0
	origRun, origHook := runPS, procStartToken
	runPS = func(argv ...string) (string, error) {
		calls++
		gotArgv = argv
		return "Mon Dec 26 19:23:00 2026\n", nil
	}
	t.Cleanup(func() {
		runPS = origRun
		procStartToken = origHook
	})

	// procStartToken still holds the hook init installed; only runPS was
	// swapped, so this call must reach the canned runner above.
	got, err := procStartToken(pid)
	if err != nil {
		t.Fatalf("the default hook: %v", err)
	}
	wantArgv := []string{"-o", "lstart=", "-p", strconv.Itoa(pid)}
	if !slices.Equal(gotArgv, wantArgv) {
		t.Errorf("ps argv = %q, want %q: the arguments must be an array, never a shell command line", gotArgv, wantArgv)
	}
	if calls != 1 {
		t.Errorf("runPS ran %d time(s), want 1: the default hook must route through it", calls)
	}
	want := uint64(time.Date(2026, time.December, 26, 19, 23, 0, 0, time.Local).Unix())
	if got != want {
		t.Errorf("token = %d, want %d: the default hook must return the lstart runPS printed", got, want)
	}
}

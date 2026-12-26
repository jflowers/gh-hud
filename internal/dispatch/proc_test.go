package dispatch

import (
	"errors"
	"fmt"
	"testing"
)

// withProcHook swaps the platform hook for the life of one test or
// subtest and restores the original on cleanup, so every TestProc_
// case runs on every platform: verifyPID's behavior is driven
// entirely by the injected hook, never by the host.
func withProcHook(t *testing.T, hook func(pid int) (uint64, error)) {
	t.Helper()
	orig := procStartToken
	procStartToken = hook
	t.Cleanup(func() { procStartToken = orig })
}

// verifyPID verifies a pid only when the hook's current start token
// equals the stored one. A zero want never verifies (FR-003), an
// out-of-range pid is rejected before any path or command, and every
// error path fails closed.
func TestProc_TicksMatch(t *testing.T) {
	t.Run("matching_token_verifies", func(t *testing.T) {
		var gotPID int
		withProcHook(t, func(pid int) (uint64, error) {
			gotPID = pid
			return 4242, nil
		})
		verified, err := verifyPID(4242, 4242)
		if err != nil {
			t.Fatalf("verifyPID: %v", err)
		}
		if !verified {
			t.Error("verifyPID = false, want true: the current token equals the stored one")
		}
		if gotPID != 4242 {
			t.Errorf("the hook saw pid %d, want 4242", gotPID)
		}
	})

	t.Run("zero_want_never_verifies_or_reaches_the_hook", func(t *testing.T) {
		calls := 0
		// The hook would match if it were ever consulted (0 == want), so
		// only the want == 0 check keeps the record unverified and the
		// hook uncalled.
		withProcHook(t, func(_ int) (uint64, error) {
			calls++
			return 0, nil
		})
		verified, err := verifyPID(4242, 0)
		if err != nil {
			t.Fatalf("verifyPID: %v", err)
		}
		if verified {
			t.Error("verifyPID = true, want false: a record that stored no identity (FR-003) never verifies")
		}
		if calls != 0 {
			t.Errorf("the hook ran %d time(s), want 0: want == 0 is checked before the hook", calls)
		}
	})
}

// Tokens from the same source compare by exact equality: one tick
// apart is a different process, not a match within tolerance.
func TestProc_TicksMismatch(t *testing.T) {
	withProcHook(t, func(_ int) (uint64, error) {
		return 4243, nil
	})
	verified, err := verifyPID(4242, 4242)
	if err != nil {
		t.Fatalf("verifyPID: %v", err)
	}
	if verified {
		t.Error("verifyPID = true, want false: 4243 is one tick from 4242 and still a different process")
	}
}

// A pid the hook cannot read is unverified, fail closed, and its
// error is that one pid's, not the platform sentinel.
func TestProc_UnreadablePIDIsUnverified(t *testing.T) {
	const hookMsg = "read /proc/4242/stat: permission denied"
	withProcHook(t, func(_ int) (uint64, error) {
		return 0, errors.New(hookMsg)
	})
	verified, err := verifyPID(4242, 4242)
	if verified {
		t.Error("verifyPID = true, want false: an unreadable pid is unverified, fail closed")
	}
	if err == nil {
		t.Fatal("verifyPID succeeded, want the read error")
	}
	if errors.Is(err, errProcUnsupported) {
		t.Errorf("errors.Is(%v, errProcUnsupported) = true, want false: one unreadable pid is not an unsupported platform", err)
	}
	if err.Error() != hookMsg {
		t.Errorf("error = %q, want the hook's message %q unchanged", err.Error(), hookMsg)
	}
}

// An out-of-range pid is rejected before any path or command: the
// hook is never reached for any of them.
func TestProc_OutOfRangePIDRejectedBeforeAnyPathOrCommand(t *testing.T) {
	for _, pid := range []int{0, 1, -5, 4194305} {
		t.Run(fmt.Sprintf("pid_%d", pid), func(t *testing.T) {
			calls := 0
			// The hook would match if it were reached, so removing the
			// bounds check fails here too.
			withProcHook(t, func(_ int) (uint64, error) {
				calls++
				return 4242, nil
			})
			verified, err := verifyPID(pid, 4242)
			if err == nil {
				t.Fatal("verifyPID succeeded, want the out-of-range pid rejected")
			}
			if verified {
				t.Error("verifyPID = true, want false: an out-of-range pid never verifies")
			}
			want := fmt.Sprintf("verify pid %d: pid must be > 1 and <= %d", pid, maxPID)
			if err.Error() != want {
				t.Errorf("error = %q, want %q", err.Error(), want)
			}
			if calls != 0 {
				t.Errorf("the hook ran %d time(s), want 0: the pid is rejected before any path or command", calls)
			}
		})
	}
}

// errProcUnsupported, bare or wrapped, passes through matchable with
// errors.Is so callers can route records to the bounded-window
// fallback; a missing hook reports the same.
func TestProc_UnsupportedPlatformReportsUnsupported(t *testing.T) {
	t.Run("wrapped_sentinel_passes_through_matchable", func(t *testing.T) {
		withProcHook(t, func(_ int) (uint64, error) {
			return 0, fmt.Errorf("read proc: %w", errProcUnsupported)
		})
		verified, err := verifyPID(4242, 4242)
		if verified {
			t.Error("verifyPID = true, want false: an unsupported platform never verifies")
		}
		if err == nil {
			t.Fatal("verifyPID succeeded, want the platform error")
		}
		if !errors.Is(err, errProcUnsupported) {
			t.Errorf("errors.Is(%v, errProcUnsupported) = false, want true: callers route the fallback on it", err)
		}
		if want := "read proc: " + errProcUnsupported.Error(); err.Error() != want {
			t.Errorf("error = %q, want the hook's %q, unchanged by the pass-through", err.Error(), want)
		}
	})

	t.Run("nil_hook_reports_unsupported", func(t *testing.T) {
		withProcHook(t, nil)
		verified, err := verifyPID(4242, 4242)
		if verified {
			t.Error("verifyPID = true, want false: with no hook there is no identity to compare")
		}
		if err == nil {
			t.Fatal("verifyPID succeeded, want the unsupported error")
		}
		if !errors.Is(err, errProcUnsupported) {
			t.Errorf("errors.Is(%v, errProcUnsupported) = false, want true", err)
		}
	})
}

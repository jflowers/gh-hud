package testutil

// FR-002's helper contract: a free port is genuinely bindable, two
// servers started on free ports bind at the same time without ever
// touching 4096, a taken port makes the start retry on a fresh port
// (at most ten attempts, each retry reported), and exhaustion fails
// naming the bind error. Every clash in these tests is a real
// EADDRINUSE from the OS — a listener the test holds — not a
// synthetic error, so the retry path exercised is the one a genuine
// port steal takes.

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"testing"
)

func TestFreePortIsBindablyFree(t *testing.T) {
	port := FreePort(t)
	if port <= 0 {
		t.Fatalf("FreePort = %d, want a positive port", port)
	}
	// The port must be bindable right now — the probe's listener is
	// closed, or this fails with address-in-use.
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("bind the port FreePort returned (%d): %v", port, err)
	}
	ln.Close()
}

func TestOpencodePortEnv(t *testing.T) {
	for _, tc := range []struct {
		port int
		want string
	}{
		{1, "--port=1"},
		{43111, "--port=43111"},
		{65535, "--port=65535"},
	} {
		t.Run(strconv.Itoa(tc.port), func(t *testing.T) {
			if got := OpencodePortEnv(tc.port); got != tc.want {
				t.Errorf("OpencodePortEnv(%d) = %q, want %q", tc.port, got, tc.want)
			}
		})
	}
}

// TestStartOnFreePortRetriesOnAddressInUse: the stolen-port race FR-002
// names — a port free when picked, taken before use — made
// deterministic: the first start binds a port the test holds, and the
// retry must land on a fresh port and succeed.
func TestStartOnFreePortRetriesOnAddressInUse(t *testing.T) {
	hold, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	taken := hold.Addr().(*net.TCPAddr).Port

	attempts := 0
	ln, port := StartOnFreePort(t, func(p int) (net.Listener, error) {
		attempts++
		if attempts == 1 {
			_, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(taken)))
			if err == nil {
				t.Fatal("binding a held port must fail")
			}
			return nil, err
		}
		return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
	})
	defer ln.Close()
	if attempts != 2 {
		t.Errorf("attempts = %d, want 2: one clash, one success", attempts)
	}
	if port == taken {
		t.Errorf("port = %d, want a fresh one, not the held %d", port, taken)
	}
	if got := ln.Addr().(*net.TCPAddr).Port; got != port {
		t.Errorf("listener on port %d, want the returned %d", got, port)
	}
}

// TestStartOnFreePortTenthAttemptStillSucceeds: nine real clashes and
// the tenth attempt succeeds — a start that would have worked on
// attempt ten must not fail at nine. Ten is FR-002's number, pinned
// here as a literal so the bound cannot drift with the constant.
func TestStartOnFreePortTenthAttemptStillSucceeds(t *testing.T) {
	hold, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	taken := hold.Addr().(*net.TCPAddr).Port

	attempts := 0
	ln, port := StartOnFreePort(t, func(p int) (net.Listener, error) {
		attempts++
		if attempts < 10 {
			_, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(taken)))
			if err == nil {
				t.Fatal("binding a held port must fail")
			}
			return nil, err
		}
		return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
	})
	defer ln.Close()
	if attempts != 10 {
		t.Errorf("attempts = %d, want 10: nine clashes then success", attempts)
	}
	if port == taken {
		t.Errorf("port = %d, want a fresh one, not the held %d", port, taken)
	}
}

// TestStartWithFreePortExhaustionFailsNamingBindError: ten clashes
// exhaust the loop, the error names the bind failure, and exactly one
// log line per retry was reported (FR-002: "reporting each retry").
// Ten attempts and nine retries are the spec's numbers, pinned as
// literals so neither the bound nor the log-per-retry can drift.
func TestStartWithFreePortExhaustionFailsNamingBindError(t *testing.T) {
	hold, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer hold.Close()
	taken := hold.Addr().(*net.TCPAddr).Port

	attempts := 0
	var logs []string
	_, _, err = startWithFreePort(func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}, freePort, func(p int) (net.Listener, error) {
		attempts++
		_, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(taken)))
		if err == nil {
			t.Fatal("binding a held port must fail")
		}
		return nil, err
	})
	if err == nil {
		t.Fatal("exhaustion: want an error, got none")
	}
	if attempts != 10 {
		t.Errorf("attempts = %d, want 10", attempts)
	}
	if !isAddressInUse(err) {
		t.Errorf("error = %v, want it to name the bind error", err)
	}
	if len(logs) != 9 {
		t.Errorf("retries logged = %d, want one per retry (9)", len(logs))
	}
}

// TestStartWithFreePortAbortsOnOtherErrors: only address-in-use
// retries. A different failure — unreachable, refused — returns at
// once, unlogged, so a genuinely broken start is not retried nine
// times into a slower, noisier failure.
func TestStartWithFreePortAbortsOnOtherErrors(t *testing.T) {
	boom := errors.New("no route to host")
	attempts := 0
	var logs []string
	_, _, err := startWithFreePort(func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}, freePort, func(p int) (net.Listener, error) {
		attempts++
		return nil, boom
	})
	if !errors.Is(err, boom) {
		t.Errorf("error = %v, want the start's own error, unwrapped", err)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1: nothing but address-in-use retries", attempts)
	}
	if len(logs) != 0 {
		t.Errorf("logs = %q, want none: only retries are reported", logs)
	}
}

// TestStartWithFreePortPortPickFailure: a port that cannot even be
// picked fails the start immediately, before any server start runs.
func TestStartWithFreePortPortPickFailure(t *testing.T) {
	_, _, err := startWithFreePort(func(string, ...any) {}, func() (int, error) {
		return 0, errors.New("listen: socket: too many open files")
	}, func(p int) (net.Listener, error) {
		t.Error("start ran without a port")
		return nil, nil
	})
	if err == nil || !strings.Contains(err.Error(), "pick a free port") {
		t.Errorf("error = %v, want the port-pick failure", err)
	}
}

// TestTwoServersBindConcurrentlyWithout4096 is FR-002's clash
// scenario: two tests each take a free port and start a server, both
// at once, and both bind — never the 4096 default opencode's embedded
// server would contend on, and never the same port twice (the retry
// owns the tiny window where both draws see one port).
func TestTwoServersBindConcurrentlyWithout4096(t *testing.T) {
	type result struct {
		ln   net.Listener
		port int
		err  error
	}
	results := make(chan result, 2)
	start := func() {
		ln, port, err := startWithFreePort(func(string, ...any) {}, freePort, func(p int) (net.Listener, error) {
			return net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(p)))
		})
		results <- result{ln: ln, port: port, err: err}
	}
	go start()
	go start()
	a, b := <-results, <-results
	for _, r := range []result{a, b} {
		if r.err != nil {
			t.Fatalf("concurrent start: %v", r.err)
		}
		defer r.ln.Close()
		if r.port == 4096 {
			t.Errorf("port = 4096: the default this helper exists to avoid")
		}
	}
	if a.port == b.port {
		t.Errorf("both starts bound port %d; free ports must differ", a.port)
	}
	if p := a.ln.Addr().(*net.TCPAddr).Port; p != a.port {
		t.Errorf("listener a on port %d, want the returned %d", p, a.port)
	}
	if p := b.ln.Addr().(*net.TCPAddr).Port; p != b.port {
		t.Errorf("listener b on port %d, want the returned %d", p, b.port)
	}
}

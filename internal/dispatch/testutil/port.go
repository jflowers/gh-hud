// Package testutil holds the seams that let dispatch's tests run a
// pinned opencode binary without touching the developer's own state:
// per-test ports (FR-002 of dispatch-opencode-ci), isolated XDG
// directories (FR-001), and the OPENCODE_BIN locator. Nothing here is
// imported by production code — tests inject through explicit
// parameters and hooks (design D4), never through globals or env
// vars production would have to read.
package testutil

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// maxPortAttempts bounds the free-port retry loop (FR-002): at most
// ten attempts, then the failure is the bind error's, not a hang.
const maxPortAttempts = 10

// FreePort returns a TCP port the OS reports free on 127.0.0.1 at
// this instant (FR-002): it binds :0, reads the assigned port, and
// closes. The port is only momentarily free — anything can take it
// before use — which is why a server start goes through
// StartOnFreePort, whose retry loop owns that race. Never 4096: the
// OS assigns an ephemeral port, so two tests can never clash with
// opencode's own embedded-server default.
func FreePort(t *testing.T) int {
	t.Helper()
	port, err := freePort()
	if err != nil {
		t.Fatalf("find a free port: %v", err)
	}
	return port
}

// freePort is FreePort's testable core: no *testing.T, so the retry
// tests can exercise it and assert its failure path instead of
// watching a Fatal.
func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("bind 127.0.0.1:0: %w", err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// OpencodePortEnv pins a spawned opencode process to port. Despite
// the name the value is an argv entry, not an environment variable:
// opencode exposes no port env var (verified against its --help; the
// design's OPENCODE_PORT was speculative), so the spawner appends
// this single token — "--port=<port>" — to the opencode command line.
// The = form is the same flag gh-hud's own TUI dispatch passes as
// "--port <n>" (agentArgs) and opencode's CLI accepts either way.
// The name stays as tasks.md specified it.
func OpencodePortEnv(port int) string {
	return "--port=" + strconv.Itoa(port)
}

// ListenFunc starts a server on port and returns it. An error that
// wraps "address already in use" — what net.Listen reports on a taken
// port — makes StartOnFreePort retry on a fresh port; any other
// error aborts (FR-002).
type ListenFunc[T any] func(port int) (T, error)

// StartOnFreePort starts a server on a free port: it takes a port
// from FreePort, runs start on it, and on "address in use" retries
// with fresh ports — at most maxPortAttempts, each retry reported
// through t.Logf — failing the test with the bind error when the
// attempts run out (FR-002). Returns what start returned and the
// port it bound, so the caller can reach the server.
func StartOnFreePort[T any](t *testing.T, start ListenFunc[T]) (T, int) {
	t.Helper()
	v, port, err := startWithFreePort(t.Logf, freePort, start)
	if err != nil {
		t.Fatalf("start on a free port: %v", err)
	}
	return v, port
}

// startWithFreePort is StartOnFreePort's testable core: logf reports
// retries, newPort supplies each attempt's candidate (freePort in
// production), and the error return — instead of a Fatal — lets a
// test assert exhaustion and the abort-on-other-errors path.
func startWithFreePort[T any](logf func(format string, args ...any), newPort func() (int, error), start ListenFunc[T]) (T, int, error) {
	var zero T
	var lastErr error
	for attempt := 1; attempt <= maxPortAttempts; attempt++ {
		port, err := newPort()
		if err != nil {
			return zero, 0, fmt.Errorf("pick a free port: %w", err)
		}
		v, err := start(port)
		if err == nil {
			return v, port, nil
		}
		lastErr = err
		if !isAddressInUse(err) {
			return zero, port, err
		}
		if attempt < maxPortAttempts {
			logf("testutil: port %d already in use; retrying with a fresh port (%d/%d)", port, attempt, maxPortAttempts-1)
		}
	}
	return zero, 0, fmt.Errorf("bind a free port: %d attempts, all in use: %w", maxPortAttempts, lastErr)
}

// isAddressInUse reports whether err is the bind clash net.Listen
// produces on a taken port. errors.Is covers syscall.EADDRINUSE
// where the error is still a Go value; the substring catches the same
// failure after it has crossed a subprocess or ssh boundary, where
// only the text survives.
func isAddressInUse(err error) bool {
	return err != nil &&
		(errors.Is(err, syscall.EADDRINUSE) || strings.Contains(err.Error(), "address already in use"))
}

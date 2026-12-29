package dispatch

// Ending everything a command started when gh-hud stops waiting on it
// (#155). exec.CommandContext kills only the process it started: locally
// that's bash, remotely the ssh client. With no tty, the remote side
// never hears that ssh died, so a cancelled or timed-out Dewey reindex
// kept `dewey reindex` and its warm `dewey serve` running on the worker,
// holding CPU and the vault's lock while the pass moved on.
//
//   - Locally the command runs in its own process group, and a cancel
//     signals the whole group.
//   - Remotely remoteWrapper runs the script in its own process group on
//     the machine and watches ssh's stdin, which gh-hud holds open until
//     the command ends. Killing ssh drops the connection, stdin reaches
//     EOF, and the wrapper signals the group.
//
// Either way the group gets SIGTERM first, then SIGKILL after
// groupKillGrace.

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// groupKillGrace is how long a cancelled command's processes get between
// SIGTERM and SIGKILL.
const groupKillGrace = 5 * time.Second

// remoteWrapper runs its first argument in a login shell (bash -lc, so
// mise shims and the rest of the PATH setup apply) as a job of its own
// (set -m: its own process group), and passes its output and exit status
// through. A second job reads stdin to EOF, which only comes when ssh's
// connection drops, and then signals the script's group.
//
// Job control also makes the wrapper shell report a background job's exit
// on its own stderr (macOS's /bin/bash 3.2 prints `[1]- Exit 1 bash -lc
// "$1" < /dev/null`), and ssh carries that notice into errors only the
// command's own stderr belongs in (#1085). Both jobs inherit the real
// stderr when they start; the exec afterwards points the wrapper's stderr
// at /dev/null, so every notice it prints later — a job started, exited
// or killed — is dropped. The group itself is untouched: cancelling
// still ends the whole group.
const remoteWrapper = `set -m
bash -lc "$1" </dev/null &
c=$!
{ while IFS= read -r _; do :; done; kill -TERM -- -"$c" 2>/dev/null; sleep 5; kill -KILL -- -"$c" 2>/dev/null; } &
w=$!
exec 2>/dev/null
wait "$c"; rc=$?
kill -- -"$w" 2>/dev/null
exit "$rc"`

// remoteCommand is the ssh command line that runs script under
// remoteWrapper. ssh joins its arguments into one line for the remote
// shell, so both travel single-quoted.
func remoteCommand(script string) string {
	return "bash -c " + shellQuote(remoteWrapper) + " gh-hud " + shellQuote(script)
}

// Keepalives for every ssh the hub runs: ssh asks the machine every
// sshAliveEvery and gives up after sshAliveMisses unanswered, so a
// machine that loses power or drops off the network fails the command
// within about a minute. Without them the connection looks open until
// TCP gives up, hours later, and whatever waits on it (a Dewey reindex,
// which holds the hub's restart) waits that long.
const (
	sshAliveEvery  = 15 * time.Second
	sshAliveMisses = 4
)

// sshArgs is the ssh command line that runs script on m.
func sshArgs(m Machine, script string) []string {
	return []string{
		"-o", "BatchMode=yes",
		"-o", fmt.Sprintf("ServerAliveInterval=%d", int(sshAliveEvery/time.Second)),
		"-o", fmt.Sprintf("ServerAliveCountMax=%d", sshAliveMisses),
		m.SSH, remoteCommand(script),
	}
}

// sshCommand runs script on m under remoteWrapper, writing its output to
// stdout and stderr. Its stdin is a pipe gh-hud keeps open until ssh
// exits, so the wrapper sees EOF only when the connection drops.
func sshCommand(ctx context.Context, m Machine, script string, stdout, stderr io.Writer) error {
	cmd := exec.CommandContext(ctx, "ssh", sshArgs(m, script)...) //nolint:gosec // G204: the script travels quoted (remoteCommand)
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer func() { _ = w.Close() }()
	cmd.Stdin = r
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err = cmd.Start()
	_ = r.Close() // ssh holds its own copy
	if err != nil {
		return err
	}
	return cmd.Wait()
}

// inGroup has a local command run in its own process group, and has a
// cancel signal the whole group: SIGTERM, then SIGKILL after
// groupKillGrace for whatever is left.
func inGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		pgid := cmd.Process.Pid
		err := syscall.Kill(-pgid, syscall.SIGTERM)
		time.AfterFunc(groupKillGrace, func() { _ = syscall.Kill(-pgid, syscall.SIGKILL) })
		return err
	}
	cmd.WaitDelay = groupKillGrace + time.Second
}

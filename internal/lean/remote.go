package lean

// A lean run on a worker machine. The hub can't start it as its own child
// there, so it writes a launcher script beside the run's log on the worker
// (Launcher) and has a herdr pane run it, where the run can be watched.
// The launcher leaves three files beside the log: the process group it
// runs in (PgidFile), the agent's exit status (ExitFile) and the log
// itself. The hub reads them back over ssh: the probe (Probe) says
// whether the run is still going, Stop ends it, and the log is read for
// the verdict and the transcript.

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jflowers/gh-hud/internal/shellquote"
)

// RemoteDir is where a worker keeps its lean runs' logs and launchers.
const RemoteDir = "$HOME/.local/state/gh-hud/lean"

// PgidFile is where a remote lean run's process group is written.
func PgidFile(log string) string { return log + ".pgid" }

// Quote quotes s so a POSIX shell reads it as exactly one word. It
// delegates to shellquote.Quote, the codebase's single implementation of
// the single-quote escape (issue #755); the exported name survives so
// existing callers keep their import.
func Quote(s string) string { return shellquote.Quote(s) }

// caseTokenSafe reports whether t can sit in a shell case pattern
// verbatim: identifier characters plus the pattern's own wildcards.
// Anything else could splice a new pattern arm or command, so it goes
// through casePattern instead.
func caseTokenSafe(t string) bool {
	if t == "" {
		return false
	}
	for i, r := range t {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r == '_', r == '*', r == '?':
		case r >= '0' && r <= '9', r == '-':
			if i == 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// casePattern renders t as a shell case pattern. Safe tokens pass
// through unchanged; everything else is quoted character by character —
// a quoted character is literal, so metacharacters can't splice a new
// pattern arm — leaving * and ? bare so wildcard tokens keep matching.
func casePattern(t string) string {
	if caseTokenSafe(t) {
		return t
	}
	var b strings.Builder
	for _, r := range t {
		switch r {
		case '*', '?':
			b.WriteRune(r)
		case '\'':
			b.WriteString(`"'"`)
		default:
			b.WriteString("'" + string(r) + "'")
		}
	}
	return b.String()
}

// unsetEnv is the shell that drops what Env drops, for a shell whose
// environment gh-hud can't see: model API keys and endpoints, a Claude
// session's settings (keeping the login and where it's kept) and the
// tokens named in dropTokens.
func unsetEnv(dropTokens []string) string {
	drop := "ANTHROPIC_*|CLAUDE*"
	for _, t := range dropTokens {
		if t == "" {
			continue
		}
		drop += "|" + casePattern(t)
	}
	return `for v in $(env | sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p'); do
  case $v in CLAUDE_CONFIG_DIR|CLAUDE_CODE_OAUTH_TOKEN) ;; ` + drop + `) unset "$v" ;; esac
done
`
}

// StatusScript prints `claude auth status` with the run's environment, or
// {"missing":true} when claude isn't installed.
func StatusScript(dropTokens ...string) string {
	return unsetEnv(dropTokens) + `command -v claude >/dev/null 2>&1 || { echo '{"missing":true}'; exit 0; }
exec claude auth status
`
}

// ParseStatus reads StatusScript's output on the machine called where;
// runErr is how the command ended (it exits non-zero when logged out, and
// still answers).
func ParseStatus(out string, runErr error, where string) error {
	var st struct {
		Missing  bool `json:"missing"`
		LoggedIn bool `json:"loggedIn"`
	}
	if jerr := json.Unmarshal([]byte(strings.TrimSpace(out)), &st); jerr != nil {
		return fmt.Errorf("claude auth status on %s: %w", where, errors.Join(runErr, jerr))
	}
	switch {
	case st.Missing:
		return fmt.Errorf("claude isn't installed on %s", where)
	case !st.LoggedIn:
		return fmt.Errorf("claude isn't logged in on %s: run `claude auth login` there", where)
	}
	return nil
}

// Launcher is the script that runs claude with args in dir. Kept at the
// log's path plus .sh, it logs to log and leaves the run's process group and
// exit status beside it, and shows the log while the run goes on. A
// SIGTERM to the group stops claude and still leaves the exit status; the
// run is over once the group is empty. stopTrap is set before the pgid
// file is written, so any stop the hub can send is passed on to claude.
// The tail that shows the log is ended with SIGKILL: a TERM right after its
// fork can be lost to that trap (see there), and a tail that ran on would
// keep the group, and so the run, live. Its wait keeps the shell's "Killed"
// line out of the pane. claude is whatever `command -v` finds on the
// worker's PATH, the same trust boundary as Binary on the hub.
func Launcher(dir string, args []string, dropTokens ...string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = Quote(a)
	}
	return `#!/bin/sh
# A gh-hud lean run. gh-hud reads the files beside this one.
umask 077
set -C
log=${0%.sh}
done_() { echo "$1" >"$log.exit.tmp" && mv "$log.exit.tmp" "$log.exit"; exit "$1"; }
true >"$log" 2>/dev/null || done_ 1
` + stopTrap + `ps -o pgid= -p $$ | tr -d ' ' >"$log.pgid.tmp" && mv "$log.pgid.tmp" "$log.pgid"
` + unsetEnv(dropTokens) + `cd -- ` + Quote(dir) + ` || done_ 1
bin=$(command -v claude) || { echo "claude isn't installed" >>"$log"; done_ 127; }
agent_ "$bin" ` + strings.Join(q, " ") + ` </dev/null >>"$log" 2>&1 &
` + stopStarted + `tail -n +1 -f "$log" 2>/dev/null &
show=$!
while :; do wait "$pid"; rc=$?; kill -0 "$pid" 2>/dev/null || break; done
{ kill -KILL "$show"; wait "$show"; } 2>/dev/null
kill $nudge 2>/dev/null
done_ "$rc"
`
}

// WriteScript writes body to RemoteDir/name on the machine that runs it,
// readable only by its user, and prints the file's path. set -C refuses a
// file already there, but POSIX lets its existence check follow a link, so
// a dangling symlink at the path could pass it and have the write create
// the link's target outside RemoteDir. Any symlink there is refused first,
// with SymlinkRefusal on stderr.
func WriteScript(name, body string) string {
	path := `"` + RemoteDir + `/"` + Quote(name)
	return `umask 077 && mkdir -p "` + RemoteDir + `" && { [ ! -L ` + path + ` ] || { echo ` + path + `": ` + SymlinkRefusal + `" >&2; exit 1; }; } && set -C && printf %s ` + Quote(base64.StdEncoding.EncodeToString([]byte(body))) +
		` | base64 -d >` + path + ` && echo ` + path + "\n"
}

// SymlinkRefusal ends the line WriteScript prints to stderr when a symlink
// sits where the script would go.
const SymlinkRefusal = "is a symlink, not writing through it"

// Probe states of a remote run.
const (
	ProbeLive   = "live"   // still running
	ProbeExited = "exited" // the exit status is written
	ProbeGone   = "gone"   // nothing runs and no exit status: it was killed
)

// Stop is what a probe sends the run's process group before it looks.
type Stop int

// Stops a probe can send.
const (
	Look Stop = iota // send nothing, only look
	Term             // SIGTERM: ask the run to stop (the launcher passes it on)
	Kill             // SIGKILL: end what's left once a Term's grace is over
)

// ProbeScript prints the run's state (ProbeLive, ProbeExited or
// ProbeGone), after sending its group what stop says. Kill is the
// escalation for a run that traps or ignores SIGTERM: it takes the
// launcher too, so no exit status is written and the run reads as gone.
// The negative-pgid kills carry no "--" separator: dash's kill builtin
// rejects it, and a worker's /bin/sh may be dash. The pgid guard keeps a
// corrupt or planted pgid file from ever signalling: 1 and below is
// init's group (or nobody's), never a launcher's, so it gets no signal
// and reads as gone or exited.
func ProbeScript(log string, pgid int, stop Stop) string {
	s := "pg=" + strconv.Itoa(pgid) + "; log=" + Quote(log) + "\n"
	switch stop {
	case Term:
		s += `[ "$pg" -gt 1 ] && kill -TERM -"$pg" 2>/dev/null` + "\n"
	case Kill:
		s += `[ "$pg" -gt 1 ] && kill -KILL -"$pg" 2>/dev/null` + "\n"
	}
	return s + `if [ "$pg" -gt 1 ] && kill -0 -"$pg" 2>/dev/null; then echo ` + ProbeLive + `
elif [ -f "$log.exit" ]; then echo ` + ProbeExited + `
else echo ` + ProbeGone + `; fi
`
}

package dispatch

// Which GitHub account a dispatched agent acts as. Everything runs as the
// operator's own gh login except reviews of the operator's PRs in
// model.BotOrgs, which run as the uf-divisor machine account: the pane
// exports GH_TOKEN from botTokenVar and puts a gh guard first on PATH. The
// bot posts the council's real verdict, APPROVE included, and its approval
// counts; it never merges.
//
// The token lives in agent-env on every machine, so an agent could read it
// whatever gh-hud does, and the guard only sees gh; both are conventions
// that keep a well-behaved run honest, not a security boundary. The token
// value never passes through gh-hud: only shell lines naming the variable
// are built here, so it stays out of pane transcripts, argv and logs.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/jflowers/gh-hud/internal/model"
)

const (
	botLogin    = model.BotLogin
	botTokenVar = "UF_DIVISOR_GH_TOKEN" //nolint:gosec // the variable's name, not a credential

	// botGuardDir holds the gh guard, on every machine. Written for the
	// shell: $HOME is expanded where the line runs.
	botGuardDir = `$HOME/.local/share/gh-hud/guard`

	// agentEnvLoad exports agent-env's current values (model keys, the bot
	// token) into the shell, over whatever it inherited. A pane otherwise
	// has only what its herdr server started with (a mac login bash never
	// reads env.sh), so a rotated key would reach new agents only after a
	// server restart (#119). agent-env holds plain KEY=value lines; set -a
	// exports them.
	agentEnvLoad = `if [ -r "$HOME/.config/agent-env" ]; then set -a; . "$HOME/.config/agent-env"; set +a; fi`

	// botLoad finds the token for a bot shell: always from agent-env when
	// the file is there, so a rotated token wins over an inherited one.
	botLoad = agentEnvLoad

	// botExport switches the shell to the bot account.
	botExport = `export GH_TOKEN="$` + botTokenVar + `" PATH="` + botGuardDir + `:$PATH"`
)

// errBotToken marks a dispatch refused because the bot token isn't on the
// machine; running anyway would post the review as the operator.
var errBotToken = errors.New(botTokenVar + " is missing or empty")

// runsAsBot reports whether the task runs as the bot account: a review of
// my own PR, or of a Dependabot PR that ship has armed, in model.BotOrgs.
// The bot's approval satisfies the code-owner rule there, so it must only
// speed up updates ship already judged safe; a third-party or major bump
// waits for me, even when I armed it by hand. Other people's PRs are reviewed as me.
func runsAsBot(task Task, it model.Item) bool {
	return task == TaskReview && (mine(it) || (it.Dependabot() && it.ShipArmed())) && it.InBotOrg()
}

// botGuard is the gh first on PATH in a bot dispatch. It refuses merges,
// which the account's write access would otherwise allow, and hands
// everything else to the real gh.
const botGuard = `#!/bin/sh
# gh-hud guard for uf-divisor dispatches. Written by gh-hud; do not edit.
guard=${0%/*}

refuse() {
	echo "gh: $1 [gh-hud guard: ` + botLogin + ` never merges]" >&2
	exit 1
}

check_pr() {
	shift
	while :; do
		case ${1:-} in
		-R | --repo) shift 2 ;;
		--repo=*) shift ;;
		*) break ;;
		esac
	done
	[ "${1:-}" != merge ] || refuse "gh pr merge is blocked"
}

check_api() {
	method= input= fields= prev=
	for a in "$@"; do
		case $prev in
		-X | --method) method=$a ;;
		--input) input=$a ;;
		-f | -F | --field | --raw-field) fields=1 ;;
		esac
		case $a in
		--method=*) method=${a#--method=} ;;
		--input=*) input=${a#--input=} ;;
		--field=* | --raw-field=*) fields=1 ;;
		esac
		prev=$a
	done
	method=$(printf %s "$method" | tr '[:lower:]' '[:upper:]')
	case $method in
	GET | HEAD) return 0 ;;
	"") [ -n "$fields$input" ] || return 0 ;;
	esac
	args=" $* "
	case $args in
	*" graphql "*)
		text=$args
		case $args in *=@*) refuse "graphql from a file is blocked" ;; esac
		if [ -n "$input" ]; then
			[ -r "$input" ] || refuse "graphql input is not a readable file"
			text=$(cat "$input")
		fi
		case $text in
		*mergePullRequest* | *PullRequestAutoMerge* | *mergeBranch* | *enqueuePullRequest*)
			refuse "graphql merge mutations are blocked"
			;;
		esac
		;;
	*/merge" "* | */merge\?* | */merges" "*) refuse "the merge API is blocked" ;;
	esac
}

case ${1:-} in
pr) check_pr "$@" ;;
api) check_api "$@" ;;
esac

saved=$IFS
IFS=:
for p in $PATH; do
	[ "$p" != "$guard" ] && [ -x "$p/gh" ] && real=$p/gh && break
done
IFS=$saved
[ -n "${real:-}" ] || { echo "gh-hud guard: no gh on PATH" >&2; exit 127; }
exec "$real" "$@"
`

// botPrepareScript reports whether the machine has the token and installs
// the guard. It prints only "ok" or "missing".
func botPrepareScript() string {
	return botLoad + `
if [ -z "$` + botTokenVar + `" ]; then echo missing; exit 0; fi
mkdir -p "` + botGuardDir + `" || exit 1
cat >"` + botGuardDir + `/gh.$$" <<'GHHUD_GUARD' || exit 1
` + botGuard + `GHHUD_GUARD
chmod 755 "` + botGuardDir + `/gh.$$" && mv -f "` + botGuardDir + `/gh.$$" "` + botGuardDir + `/gh" && echo ok
`
}

// prepareBot gets machine m ready for a bot dispatch. It runs before
// preflight so a machine without the token refuses before anything touches
// the checkout, and placement moves on to the next candidate. The pane
// repeats the token check, since only the pane's own shell is authoritative.
func prepareBot(ctx context.Context, m Machine, ref string) error {
	out, err := m.Run(ctx, "", "sh", "-c", botPrepareScript())
	if err != nil {
		if !m.Local {
			return fmt.Errorf("%w: %w", errMachineUnreachable, err)
		}
		return fmt.Errorf("prepare %s review: %w", botLogin, err)
	}
	if strings.TrimSpace(out) != "ok" {
		return botTokenError(m, ref)
	}
	return nil
}

func botTokenError(m Machine, ref string) error {
	return fmt.Errorf("%w on %s: not reviewing %s, it would post as you instead of %s", errBotToken, machineLabel(m), ref, botLogin)
}

// botCommand wraps a local-runner command so it runs as the bot, through
// the same shell lines as a pane, and exits rather than run as the operator.
func botCommand(bin string, argv []string) *exec.Cmd {
	return botCommandContext(context.Background(), bin, argv)
}

// botCommandContext is botCommand, killed when ctx ends.
func botCommandContext(ctx context.Context, bin string, argv []string) *exec.Cmd {
	script := botLoad + `; [ -n "$` + botTokenVar + `" ] || { echo "` + botTokenVar + ` is missing or empty" >&2; exit 78; }; ` + botExport + `; exec "$0" "$@"`
	return exec.CommandContext(ctx, "sh", append([]string{"-c", script, bin}, argv...)...)
}

// botGHRun runs one gh invocation as the bot (identity.go's shell
// lines: agent-env loads the token, GH_TOKEN switches the account, the
// guard dir heads PATH) — the composed counterpart of gh's own run
// (gh/client.go), answering its shapes: stdout on success, "gh <verb>:
// stderr" on failure, kept short, so a gh.Client built over it
// (NewWithRunner) sorts a GitHub failure exactly as the operator's
// client does, whichever account it runs as. A missing token — the
// wrapper's exit 78, before gh runs at all — answers errBotToken, the
// shared refusal: an empty commit is the bot's to push, never the
// operator's, and it doesn't run as one for want of the token. The
// token value never crosses into gh-hud to arrive here.
func botGHRun(ctx context.Context, args ...string) ([]byte, error) {
	cmd := botCommandContext(ctx, "gh", args)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 78 {
			return nil, errBotToken
		}
		// The verb names the call the way gh's own run does; a seam
		// caller handing fewer than two arguments names none — indexing
		// args[1] there panicked on it, and a composed client's failure
		// must stay an answer (CS-005), never a crash.
		verb := "gh"
		if len(args) > 1 {
			verb = "gh " + args[1]
		}
		// Keep error strings short for the status bar, the way gh's run
		// does — the surfaces that read them are narrow. The failure
		// itself rides wrapped behind the shape (%w, CS-006), so a
		// caller keeps the chain to classify with.
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 160 {
			msg = msg[:157] + "..."
		}
		if msg == "" {
			return nil, fmt.Errorf("%s: %w", verb, err)
		}
		return nil, fmt.Errorf("%s: %s: %w", verb, msg, err)
	}
	return stdout.Bytes(), nil
}

// autoFailNote is the one-line notice for an auto-dispatch that failed for
// want of the token, which would otherwise pass unseen: other auto failures
// are routine (busy machines) and retried quietly. Each ref is reported
// once per failure streak, not on every refresh.
func (d *Dispatcher) autoFailNote(task Task, ref string, err error) (string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err == nil {
		delete(d.botWarned, ref)
		return "", false
	}
	if !errors.Is(err, errBotToken) || d.botWarned[ref] {
		return "", false
	}
	if d.botWarned == nil {
		d.botWarned = map[string]bool{}
	}
	d.botWarned[ref] = true
	return fmt.Sprintf("auto %s %s refused: %s missing on every machine that could take it", task, ref, botTokenVar), true
}

package fleet

// The OS layer of a rollout (jflowers/gh-hud#258). A machine whose commit
// range changes something under ansible/ in the dotfiles repo that a run
// on it reads (plan.go), or whose range can't be read, runs the repo's ansible/fleet-ansible after its drain and before
// its fleet-apply, in state "patching". The script decides what to run:
// on a Fedora worker site.yml, then patch.yml once per patch_epoch, and
// patch-rollback when patch.yml fails; on the hub patch-hub once per
// epoch; elsewhere nothing. Its last line is the verdict, like
// fleet-apply's: "fleet-ansible: ok <machine> <what>" or
// "fleet-ansible: FAIL <machine> <why>". A FAIL pauses the rollout with
// the machine drained, as a failed apply does.
//
// It always runs on the hub (Ansible reaches the workers from there),
// from ansible/ exported at the target out of the hub's dotfiles clone:
// the hub applies last, so the copy its own apply put in place is a
// rollout behind. A target without ansible/fleet-ansible runs nothing.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

const (
	// ansibleDirPrefix is the dotfiles directory whose changes run Ansible.
	ansibleDirPrefix = "ansible/"
	// ansibleTimeout bounds one fleet-ansible run: a dnf upgrade (up to an
	// hour), a reboot, and a rollback with its own reboot.
	ansibleTimeout = 3 * time.Hour
	ansibleOK      = "fleet-ansible: ok "
	ansibleFail    = "fleet-ansible: FAIL "
)

// ansibleBootstrap runs on the hub as `bash -c ansibleBootstrap
// fleet-ansible <sha> <machine> <dotfiles clone or ""> <1 for the hub>`. It
// fetches the target into the clone (its working tree isn't touched),
// exports ansible/ to a temp dir and runs the script from there. gh-hud
// may run with a GUI's PATH, so it puts Homebrew's and ~/.local/bin
// first. set -e and pipefail keep a failed fetch or export from
// running the script anyway: git archive's failure used to hide behind
// tar's success. The INT/TERM traps still clean up when gh-hud kills a
// timed-out run: a signalled bash skips the EXIT trap.
const ansibleBootstrap = `set -euo pipefail
export PATH="/opt/homebrew/bin:/usr/local/bin:$HOME/.local/bin:$PATH"
sha=$1 machine=$2 src=${3:-$HOME/.local/share/chezmoi} hub=$4
if ! git -C "$src" fetch -q origin "$sha"; then
	echo "fleet-ansible: FAIL $machine: git fetch of $sha into $src failed"
	exit 1
fi
if ! git -C "$src" cat-file -e "$sha:ansible/fleet-ansible" 2>/dev/null; then
	echo "fleet-ansible: ok $machine: no ansible/fleet-ansible at this commit"
	exit 0
fi
d=$(mktemp -d) || exit 1
cleanup() { rm -rf "$d"; }
trap cleanup EXIT
trap 'cleanup; exit 143' INT TERM
if ! git -C "$src" archive "$sha" ansible | tar -x -C "$d"; then
	echo "fleet-ansible: FAIL $machine: can't export ansible/ at $sha"
	exit 1
fi
if [ "$hub" = 1 ]; then
	"$d/ansible/fleet-ansible" "$machine" --local
else
	"$d/ansible/fleet-ansible" "$machine"
fi
`

// ansibleReason says why rolling the machine from applied to target runs
// fleet-ansible, or "" when it doesn't: the range changes ansible/, or it
// can't be read, which runs it to be safe (site.yml and patch.yml do
// nothing they've done already). A readable range is narrowed to what
// reaches this machine (ansiblePlan). cmp is the applied...target
// comparison probe fetched once for both reasons (zero, cmpErr nil, when
// the machine never applied anything).
func (c *Coordinator) ansibleReason(ctx context.Context, name, applied, target string, cmp Comparison, cmpErr error) string {
	if c.opts.Config.Ansible == config.FleetAnsibleOff {
		return ""
	}
	if applied == "" {
		return "no applied commit to compare"
	}
	if cmpErr != nil {
		return "compare: " + cmpErr.Error()
	}
	switch {
	case cmp.Status != "ahead":
		return "target is " + cmp.Status + " of the applied commit"
	case cmp.Truncated:
		return "too many changed files"
	}
	if f := ansibleFile(cmp.Files); f != "" {
		return c.ansiblePlan(ctx, name, applied, target, "changes "+f)
	}
	return ""
}

// ansibleFile is the first of files under ansible/, or "".
func ansibleFile(files []string) string {
	for _, f := range files {
		if strings.HasPrefix(f, ansibleDirPrefix) {
			return f
		}
	}
	return ""
}

// doAnsible runs fleet-ansible for the machine on the hub, then its apply.
// A FAIL verdict, no verdict or an exec error fails the machine and pauses
// the rollout. Returns true when the rollout should wait.
func (c *Coordinator) doAnsible(ctx context.Context, name, target string) bool {
	actx, cancel := context.WithTimeout(ctx, ansibleTimeout)
	defer cancel()
	c.mu.Lock()
	hub, onHub := c.localNameLocked(), c.isLocal[name]
	c.mu.Unlock()
	var out, errOut string
	var err error
	switch {
	case !fullSHA(target):
		// The bootstrap hands $sha to git, so a target that isn't a
		// full 40-hex SHA must never reach it: as an option
		// (--upload-pack=) or a ref (HEAD, a short SHA) it would run
		// something else. Fail the machine here instead (SC-002).
		out = ansibleFail + name + ": rollout target is not a full commit SHA: " + target
	case hub == "":
		out = ansibleFail + name + ": no local hub machine to run it from"
	default:
		flag := "0"
		if onHub {
			flag = "1"
		}
		out, errOut, err = c.opts.Runner.Run(actx, hub, "bash", "-c", ansibleBootstrap,
			"fleet-ansible", target, name, c.opts.Dotfiles, flag)
	}
	err = wrapAnsibleTimeout(actx, err)
	verdict, ok := parseAnsibleVerdict(out)
	c.mu.Lock()
	ms := c.machineLocked(name)
	if ms == nil {
		c.mu.Unlock()
		return true
	}
	ms.Ansible = verdict
	if err != nil || !ok {
		ms.State = StateFailed
		ms.LastErr = failureDetail(out, errOut, err)
		c.paused = true
		c.persistLocked()
		c.syncDrainLocked() // stays drained
		c.notifyLocked("fleet rollout failed on "+name+" (Ansible)", ms.LastErr)
		c.mu.Unlock()
		return true
	}
	ms.State = StateApplying
	c.persistLocked()
	c.mu.Unlock()
	return c.doApply(ctx, name, target, false)
}

// wrapAnsibleTimeout names the bound the coordinator enforces when a run
// died on its deadline: a raw "context deadline exceeded" doesn't say the
// run was cut at 3h. Other errors pass through untouched.
func wrapAnsibleTimeout(ctx context.Context, err error) error {
	if err == nil || !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("fleet-ansible timed out after %s: %w", ansibleTimeout, err)
}

// localNameLocked is the rollout's local (hub) machine, "" if none.
func (c *Coordinator) localNameLocked() string {
	for _, ms := range c.machines {
		if c.isLocal[ms.Name] {
			return ms.Name
		}
	}
	return ""
}

// parseAnsibleVerdict reads fleet-ansible's last line: what it did after
// "fleet-ansible: ok ", or the whole FAIL line. ok is false for a FAIL
// and for output with no verdict.
func parseAnsibleVerdict(out string) (verdict string, ok bool) {
	line := lastNonEmptyLine(out)
	switch {
	case strings.HasPrefix(line, ansibleOK):
		return strings.TrimPrefix(line, ansibleOK), true
	case strings.HasPrefix(line, ansibleFail):
		return strings.TrimPrefix(line, "fleet-ansible: "), false
	}
	return "", false
}

// fullSHA reports whether s is a full 40-hex commit SHA: the only thing
// ansibleBootstrap may hand git as $sha (doAnsible checks its target with
// this before running the script on the hub).
func fullSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

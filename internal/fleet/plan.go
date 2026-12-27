package fleet

// Plans: what a commit range would change on one machine. The changed
// paths of a range say what the dotfiles repo changed, not what a machine
// gets: docs, another role's files and another host's script reach it in
// no form, yet each used to drain it. So before a drain gh-hud asks.
//
//   - `fleet-apply --plan <target>` on the machine renders its applied
//     commit and the target as chezmoi would there, and lists the files and
//     scripts that differ. It is asked only when the paths alone don't clear
//     the range, and only of a machine whose applied fleet-apply has it.
//   - ansible/fleet-ansible-plan, on the hub from the target's ansible/,
//     says whether fleet-ansible would do anything new for the machine.
//
// Both change nothing, and what either needs to know about the dotfiles
// stays in that repo. A plan that fails, times out or doesn't parse counts
// for nothing: the machine drains, and runs Ansible, as it would without.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// planTimeout bounds one plan; a render takes about a second.
	planTimeout = 2 * time.Minute
	// planMarker is in a fleet-apply that has --plan. One without it would
	// read the flag as the commit to apply.
	planMarker = "--plan)"
	planLine   = "plan: "
	planDone   = "fleet-apply: plan "

	ansiblePlanNone = "fleet-ansible-plan: none "
	ansiblePlanRun  = "fleet-ansible-plan: run "

	// planMiseConfig is misePinFile as a plan names it.
	planMiseConfig = "file .config/mise/config.toml"
	// planMiseInstall is the script that installs the pins. It hashes the
	// mise config, so a pin bump changes it; miseInstallFile is its source.
	planMiseInstall = "script 20-mise-install.sh"
	miseInstallFile = "run_onchange_after_20-mise-install.sh.tmpl"
	// planHubConfig is gh-hud's config, drain-free as in drainFreeFiles.
	planHubConfig = "file .config/gh-hud/config.toml"
)

// ansiblePlanBootstrap runs on the hub as `bash -c ansiblePlanBootstrap
// fleet-ansible-plan <applied sha> <sha> <machine> <dotfiles clone or "">
// <1 for the hub>`: ansibleBootstrap's export, of both commits, handed to
// the target's fleet-ansible-plan. A target without that script, or any
// failure, prints no verdict.
const ansiblePlanBootstrap = `set -euo pipefail
export PATH="/opt/homebrew/bin:/usr/local/bin:$HOME/.local/bin:$PATH"
applied=$1 sha=$2 machine=$3 src=${4:-$HOME/.local/share/chezmoi} hub=$5
git -C "$src" fetch -q origin "$sha"
git -C "$src" cat-file -e "$sha:ansible/fleet-ansible-plan"
d=$(mktemp -d)
cleanup() { rm -rf "$d"; }
trap cleanup EXIT
trap 'cleanup; exit 143' INT TERM
mkdir "$d/applied"
git -C "$src" archive "$applied" ansible | tar -x -C "$d/applied"
git -C "$src" archive "$sha" ansible | tar -x -C "$d"
if [ "$hub" = 1 ]; then
	"$d/ansible/fleet-ansible-plan" "$machine" "$d/applied/ansible" --local
else
	"$d/ansible/fleet-ansible-plan" "$machine" "$d/applied/ansible"
fi
`

// parsePlan reads `fleet-apply --plan` output: the changes as "<type>
// <name>". The last line names both commits and counts the changes, so
// output cut short, or about another range, is an error.
func parsePlan(out, applied, target string) ([]string, error) {
	last := lastNonEmptyLine(out)
	if strings.HasPrefix(last, "fleet-apply: FAIL ") {
		return nil, errors.New(strings.TrimPrefix(last, "fleet-apply: FAIL "))
	}
	count, ok := strings.CutPrefix(last, planDone+applied+" "+target+" ")
	if !ok {
		return nil, errors.New("no verdict for this range")
	}
	var changes []string
	for _, l := range strings.Split(out, "\n") {
		if ch, ok := strings.CutPrefix(l, planLine); ok {
			changes = append(changes, ch)
		}
	}
	if n, err := strconv.Atoi(count); err != nil || n != len(changes) {
		return nil, fmt.Errorf("lists %d changes, says %s", len(changes), count)
	}
	return changes, nil
}

// planReason says why what the range changes on the machine needs a drain,
// or "". pins is whether the mise config is among it, which the caller then
// checks for more than pins. files are the range's changed paths.
func (c *Coordinator) planReason(ctx context.Context, name, applied, target string, files []string) (pins bool, why string) {
	// Both go into commands and are matched in the answer (SC-002).
	if !fullSHA(applied) || !fullSHA(target) {
		return false, "can't plan it: not a full commit SHA"
	}
	pctx, cancel := context.WithTimeout(ctx, planTimeout)
	defer cancel()
	out, _, runErr := c.opts.Runner.Run(pctx, name, "fleet-apply", "--plan", target)
	changes, err := parsePlan(out, applied, target)
	if runErr != nil && (err == nil || lastNonEmptyLine(out) == "") {
		err = runErr
	}
	if err != nil {
		return false, "can't plan it: " + clipLine(err.Error(), 200)
	}
	var other []string
	for _, ch := range changes {
		switch {
		case ch == planMiseConfig:
			pins = true
		case ch == planHubConfig:
		case ch == planMiseInstall && !slices.Contains(files, miseInstallFile):
			// Its source is unchanged: only the pins it hashes are.
		default:
			_, path, _ := strings.Cut(ch, " ")
			other = append(other, path)
		}
	}
	return pins, changesReason(other)
}

// ansiblePlan narrows why, the reason a readable range runs fleet-ansible,
// to this machine: "" when nothing fleet-ansible would run there changes.
// Without an answer it is why unchanged.
func (c *Coordinator) ansiblePlan(ctx context.Context, name, applied, target, why string) string {
	c.mu.Lock()
	hub, onHub := c.localNameLocked(), c.isLocal[name]
	c.mu.Unlock()
	if hub == "" || !fullSHA(applied) || !fullSHA(target) {
		return why
	}
	flag := "0"
	if onHub {
		flag = "1"
	}
	pctx, cancel := context.WithTimeout(ctx, planTimeout)
	defer cancel()
	out, _, err := c.opts.Runner.Run(pctx, hub, "bash", "-c", ansiblePlanBootstrap,
		"fleet-ansible-plan", applied, target, name, c.opts.Dotfiles, flag)
	if err != nil {
		return why
	}
	last := lastNonEmptyLine(out)
	if strings.HasPrefix(last, ansiblePlanNone+name+" ") {
		return ""
	}
	if narrowed, ok := strings.CutPrefix(last, ansiblePlanRun+name+" "); ok {
		return clipLine(narrowed, 200)
	}
	return why
}

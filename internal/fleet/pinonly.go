package fleet

// Pin-only rollouts skip the drain. Most fleet commits only bump a tool's
// pin in the mise config, and mise installs each version in a directory
// of its own and keeps the versions a running process was started from
// (mise prune, prune.go), so an agent mid-run keeps the binaries it has.
// What a drain guards against is the rest of an apply: chezmoi run
// scripts that restart herdr (killing its panes) or rebuild opencode
// plugins, and config files agents read rewritten under them. A commit
// range that changes nothing but [tools] pins in the mise config, and
// none of the pins whose change restarts something agents run in, needs
// none of that, so the machine applies with its agents still running.
// So does a range that also, or only, changes a file in drainFreeFiles.
// Nor does a range whose other changes don't reach this machine: when the
// changed paths alone don't clear it, the machine is asked what would
// change there (plan.go), and that list is held to the same rule.
//
// The range is the machine's applied sha to the target, read from GitHub
// (compare, then the mise config at both ends). Anything the check can't
// establish drains: an unknown applied sha, a target that doesn't descend
// from it, a file that is neither the mise config nor drain-free and
// reaches the machine, a change outside [tools], a herdr pin, a GitHub
// error. An undrained apply runs fleet-apply with FLEET_APPLY_UNDRAINED=1,
// which keeps chezmoi from refreshing its externals (the opencode plugin
// checkouts a refresh would rebuild); a machine whose applied fleet-apply
// doesn't read it drains. [fleet] drain = "always" turns this off.
//
// Dewey isn't an exception: every open of a vault takes dewey.lock, so a
// reindex can't touch a vault a live agent's dewey has open, and a new
// Dewey serves an old-format index until it is reindexed (dewey.go).

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/jflowers/gh-hud/internal/config"
)

const (
	// misePinFile is the fleet's mise config in the dotfiles repo.
	misePinFile = "dot_config/mise/config.toml"
	// fleetApplyFile is fleet-apply in the dotfiles repo.
	fleetApplyFile = "dot_local/bin/executable_fleet-apply"
	// undrainedEnv tells fleet-apply its machine wasn't drained.
	undrainedEnv = "FLEET_APPLY_UNDRAINED"
)

// drainFreeFiles are dotfiles an apply rewrites without anything agents
// run in noticing: nothing agents run reads them, and no chezmoi run
// script hashes them, so changing one restarts nothing. gh-hud's config
// is read by the hub, which reloads it live (and says when a setting
// waits for a restart); gh-hud's other commands read it once at start.
// A file joins this list only while that holds: a run_onchange script
// that hashes it, or an agent that reads it, takes it off.
var drainFreeFiles = []string{
	"dot_config/gh-hud/config.toml",
}

// restartPins are the mise tools whose pin change restarts something
// agents run inside: the herdr server (run_onchange_after_30 restarts it,
// and every pane with it).
var restartPins = []string{"herdr"}

// drainReason says why rolling the machine from applied to target needs a
// drain, or "" when all the range changes there is pins and drain-free
// files, and it can apply undrained. cmp is the applied...target
// comparison probe fetched (zero and cmpErr nil when applied is empty).
func (c *Coordinator) drainReason(ctx context.Context, name, applied, target string, cmp Comparison, cmpErr error) string {
	if c.opts.Config.Drain == config.FleetDrainAlways {
		return "drain = \"always\""
	}
	if applied == "" {
		return "no applied commit to compare"
	}
	repo := c.opts.Config.Repo
	if cmpErr != nil {
		return "compare: " + cmpErr.Error()
	}
	if cmp.Status != "ahead" {
		return "target is " + cmp.Status + " of the applied commit"
	}
	if cmp.Truncated {
		return "too many changed files"
	}
	why := changedFilesReason(cmp.Files)
	pins := slices.Contains(cmp.Files, misePinFile)
	script, err := c.opts.GH.FileAt(ctx, repo, applied, fleetApplyFile)
	switch {
	case why != "" && (err != nil || !strings.Contains(string(script), planMarker)):
		return why // the machine can't say whether they reach it
	case err != nil:
		return "fleet-apply at the applied commit: " + err.Error()
	case !strings.Contains(string(script), undrainedEnv):
		return "the machine's fleet-apply predates undrained applies"
	case why != "":
		if pins, why = c.planReason(ctx, name, applied, target, cmp.Files); why != "" {
			return why
		}
	}
	if !pins {
		return ""
	}
	before, err := c.opts.GH.FileAt(ctx, repo, applied, misePinFile)
	if err != nil {
		return "mise config at the applied commit: " + err.Error()
	}
	after, err := c.opts.GH.FileAt(ctx, repo, target, misePinFile)
	if err != nil {
		return "mise config at the target: " + err.Error()
	}
	return pinOnlyChange(before, after)
}

// changedFilesReason names the files that make a range need a drain: any
// but the mise config and drainFreeFiles. "" when there are none.
func changedFilesReason(files []string) string {
	if len(files) == 0 {
		return "no files changed"
	}
	var other []string
	for _, f := range files {
		if f != misePinFile && !slices.Contains(drainFreeFiles, f) {
			other = append(other, f)
		}
	}
	return changesReason(other)
}

// changesReason is "changes a and 2 more files", or "" for none.
func changesReason(files []string) string {
	switch len(files) {
	case 0:
		return ""
	case 1:
		return "changes " + files[0]
	}
	return fmt.Sprintf("changes %s and %d more files", files[0], len(files)-1)
}

// pinOnlyChange says why a change to the mise config isn't pin-only, or
// "" when it only changes [tools] and none of restartPins.
func pinOnlyChange(before, after []byte) string {
	var b, a map[string]any
	if _, err := toml.Decode(string(before), &b); err != nil {
		return "mise config at the applied commit doesn't parse"
	}
	if _, err := toml.Decode(string(after), &a); err != nil {
		return "mise config at the target doesn't parse"
	}
	bt, _ := b["tools"].(map[string]any)
	at, _ := a["tools"].(map[string]any)
	delete(b, "tools")
	delete(a, "tools")
	if !reflect.DeepEqual(b, a) {
		var keys []string
		for k := range a {
			if !reflect.DeepEqual(a[k], b[k]) {
				keys = append(keys, k)
			}
		}
		for k := range b {
			if _, ok := a[k]; !ok {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		return "mise config changes more than [tools] (" + strings.Join(keys, ", ") + ")"
	}
	for _, t := range restartPins {
		if !reflect.DeepEqual(bt[t], at[t]) {
			return t + " pin changed (restarts its server)"
		}
	}
	return ""
}

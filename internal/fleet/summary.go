package fleet

// What a rollout rolls out. The first machine probed off the target gives
// the range: its applied commit to the target. The coordinator reads the
// range's commits from GitHub (compare) and, when Options.Summarize is
// set, asks an agent to say in a few sentences what the range changes for
// the machines; until it answers, or when it can't, the clients list the
// commits' subjects. The range is read once per target and kept in
// fleet.json, so it outlives the hub's own restart at the end of a
// rollout and still says what last rolled out.

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

const (
	// summaryTimeout bounds one agent summary.
	summaryTimeout = 10 * time.Minute
	// summaryPatchMax caps the diff text the brief carries.
	summaryPatchMax = 12000
	// summaryCommitsMax caps the commits the snapshot carries.
	summaryCommitsMax = 50
)

// summaryAnsibleNote tells the agent about the patching step a range that
// changes ansible/ takes (ansible.go), so the summary says when machines
// get patched instead of guessing (jflowers/gh-hud#545).
const summaryAnsibleNote = `
This range changes ansible/, so in this same rollout each machine is
drained and, before its chezmoi apply, the hub runs ansible/fleet-ansible
for it from the new commit (not through chezmoi). On a Fedora worker that
is site.yml, then patch.yml (dnf upgrade, a reboot if needed) once per
patch_epoch in ansible/group_vars/all.yml, rolling the upgrade back if
it fails; on the hub it is patch-hub --no-casks once per epoch; other
machines do nothing. A failure pauses the rollout. Say whether this
rollout patches machines: a new patch_epoch does; a change that leaves
it alone only runs site.yml.
`

// Summarizer asks an agent for a short summary of a brief: plain text.
type Summarizer func(ctx context.Context, title, brief string) (string, error)

// Rolling is what a rollout rolls out: the commit range from Base (the
// applied commit of the first machine probed off the target) to Target.
type Rolling struct {
	Target  string
	Base    string
	Commits []Commit // oldest first, at most summaryCommitsMax (the newest)
	// More counts the commits left out of Commits.
	More  int
	Files []string
	// Summary is the agent's summary ("" until it answers, or with no
	// agent); Pending while it runs; Error is why there is none (the
	// range couldn't be read, or the agent failed).
	Summary string
	Pending bool
	Error   string
}

func (r Rolling) clone() Rolling {
	r.Commits = append([]Commit(nil), r.Commits...)
	r.Files = append([]string(nil), r.Files...)
	return r
}

// needsRange reports whether a probe that found applied on a machine
// should read the range to target: the first one off it, once per target.
func (c *Coordinator) needsRange(applied, target string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return applied != "" && applied != target && target != "" && target == c.target && c.rolling.Target != target
}

// readRange reads the commit range from base to target (call without
// c.mu), and records it with setRangeLocked.
func (c *Coordinator) readRange(ctx context.Context, base, target string) {
	cmp, err := c.opts.GH.Compare(ctx, c.opts.Config.Repo, base, target)
	c.recordRange(ctx, base, target, cmp, err)
}

// recordRange is readRange with the comparison already fetched: doProbe
// fetches it once for the drain and ansible reasons too (fleet.go).
func (c *Coordinator) recordRange(ctx context.Context, base, target string, cmp Comparison, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setRangeLocked(ctx, base, target, cmp, err)
}

// setRangeLocked records what the rollout to target rolls out, and starts
// the agent's summary of it on a goroutine of its own (rollingWork counts
// it).
func (c *Coordinator) setRangeLocked(ctx context.Context, base, target string, cmp Comparison, err error) {
	if target != c.target {
		return
	}
	c.rolling = Rolling{Target: target, Base: base}
	defer c.persistLocked()
	if err != nil {
		c.rolling.Error = "compare: " + clipLine(err.Error(), 200)
		return
	}
	commits := cmp.Commits
	if n := len(commits) - summaryCommitsMax; n > 0 {
		c.rolling.More = n
		commits = commits[n:]
	}
	c.rolling.Commits = append([]Commit(nil), commits...)
	c.rolling.Files = append([]string(nil), cmp.Files...)
	summarize := c.opts.Summarize
	if summarize == nil || len(cmp.Commits) == 0 {
		return
	}
	c.rolling.Pending = true
	ansible := c.opts.Config.Ansible != config.FleetAnsibleOff && ansibleFile(cmp.Files) != ""
	brief := summaryBrief(c.opts.Config.Repo, base, target, cmp, ansible)
	c.rollingWork.Add(1)
	go func() {
		defer c.rollingWork.Done()
		sctx, cancel := context.WithTimeout(ctx, summaryTimeout)
		defer cancel()
		summary, err := summarize(sctx, "gh-hud fleet: what "+shortSHA(target)+" rolls out", brief)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.rolling.Target != target || !c.rolling.Pending {
			return
		}
		c.rolling.Pending = false
		if err != nil {
			c.rolling.Error = "summary: " + clipLine(err.Error(), 200)
		} else {
			c.rolling.Summary = strings.TrimSpace(summary)
		}
		c.persistLocked()
	}()
}

// resumeRange reads again a range fleet.json kept without a summary or an
// error: the hub stopped while the agent ran.
func (c *Coordinator) resumeRange(ctx context.Context) {
	c.mu.Lock()
	r, target := c.rolling, c.target
	c.mu.Unlock()
	if r.Target == "" || r.Summary != "" || r.Error != "" || r.Target != target || c.opts.Summarize == nil {
		return
	}
	c.readRange(ctx, r.Base, r.Target)
}

// summaryBrief is the agent's brief: the range's commits, files and diff.
// ansible says the range runs fleet-ansible on each machine first
// (ansible.go), which the brief then explains.
func summaryBrief(repo, base, target string, cmp Comparison, ansible bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, `## Task
gh-hud rolls the dotfiles repo %s out to a fleet of machines: each one
runs chezmoi apply (plus its run scripts and mise installs) at the new
commit. Say what this rollout changes for the machines, from %s to %s.
Everything you need is below; you don't need any tool.
`, repo, shortSHA(base), shortSHA(target))
	if ansible {
		b.WriteString(summaryAnsibleNote)
	}
	b.WriteString(`
Write two to four plain sentences, under 500 characters, for the owner
glancing at the rollout: which tools move to which versions, which
config or scripts change and what that does. No markdown, no commit
shas, no preamble. Answer with exactly one fenced json block:
{"summary": "<the sentences>"}

## Commits (oldest first)
`)
	for _, k := range cmp.Commits {
		fmt.Fprintf(&b, "- %s %s\n", shortSHA(k.SHA), strings.TrimSpace(k.Message))
	}
	b.WriteString("\n## Files changed\n")
	for _, f := range cmp.Files {
		b.WriteString("- " + f + "\n")
	}
	if cmp.Truncated {
		b.WriteString("- (GitHub listed only some of the files)\n")
	}
	b.WriteString("\n## Diff\n")
	paths := make([]string, 0, len(cmp.Patches))
	for p := range cmp.Patches {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	left := summaryPatchMax
	for _, p := range paths {
		patch := cmp.Patches[p]
		if patch == "" {
			continue
		}
		if len(patch) > left {
			fmt.Fprintf(&b, "(diff of %s and the rest left out: too long)\n", p)
			break
		}
		left -= len(patch)
		fmt.Fprintf(&b, "### %s\n%s\n", p, patch)
	}
	return b.String()
}

// clipLine flattens s to one line of at most n bytes.
func clipLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

// ShortSHA is a commit's short form, as the fleet view shows it.
func ShortSHA(sha string) string { return shortSHA(sha) }

// Headline is the range in a few words: "3 commits from 1a2b3c4", "1
// commit from 1a2b3c4".
func (r Rolling) Headline() string {
	n := len(r.Commits) + r.More
	word := "commits"
	if n == 1 {
		word = "commit"
	}
	if n == 0 {
		return "from " + shortSHA(r.Base)
	}
	return fmt.Sprintf("%d %s from %s", n, word, shortSHA(r.Base))
}

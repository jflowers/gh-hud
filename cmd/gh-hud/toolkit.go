package main

// gh-hud toolkit: re-scaffold repos with the fleet's tools (issue #74).

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/toolkit"
)

const toolkitUsage = `usage: gh-hud toolkit list [flags]
       gh-hud toolkit prime [flags] <repo>...
       gh-hud toolkit scaffold [flags] [tool[@version] ...]
       gh-hud toolkit status                  tools, versions and rollouts (from the hub)
       gh-hud toolkit rollout tool[@version]  roll a release out: pin PR, scaffold PRs, fleet
       gh-hud toolkit approve|decline <tool@version>   answer a proposed release
       gh-hud toolkit cancel|retry|dismiss <tool@version>
       gh-hud toolkit check                   look for releases and versions now
       gh-hud toolkit drift                   check every repo's scaffold against the pins now
       gh-hud toolkit fix <repo>              open the scaffold PR that brings a drifted repo back

prime brings a just-added target up to the fleet pins across every tool it
lists, in one pass: it scaffolds the named repo(s) with all their tools at
the pins and opens one PR per repo. Use it after adding a [[target]], so a
fresh repo doesn't get its tools piecemeal as each one next rolls out. It
reports, per tool, whether the repo already holds the pin or the prime
brings it up. It takes a target's label (owner/name, or an overlay's name),
not a tool.

scaffold runs each tool's init at an exact version (default: the fleet's mise
pin) in a scratch worktree of every target repo at its default branch, then
opens one PR per repo with whatever changed (or commits to an overlay). A
change to agent commands or definitions gets the hold label. No tools means
every tool in the manifest; --repo limits it to a target.

status, rollout, approve, decline, cancel, retry, dismiss, check, drift and
fix drive the hub. Each takes -hub/-token-file to reach a hub on another
machine (see gh-hud status -h).

flags:
`

// repoFlags collects repeated --repo values.
type repoFlags []string

func (r *repoFlags) String() string     { return strings.Join(*r, ",") }
func (r *repoFlags) Set(v string) error { *r = append(*r, v); return nil }

func runToolkit(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && slices.Contains([]string{"status", "rollout", "approve", "decline", "cancel", "retry", "dismiss", "check", "drift", "fix"}, args[0]) {
		return runToolkitHub(args, stdout, stderr)
	}
	if len(args) == 0 || (args[0] != "list" && args[0] != "scaffold" && args[0] != "prime") {
		fmt.Fprint(stderr, toolkitUsage)
		return 2
	}
	cmd := args[0]
	fs := flag.NewFlagSet("toolkit "+cmd, flag.ContinueOnError)
	fs.SetOutput(stderr)
	manifest := fs.String("manifest", toolkit.DefaultPath(), "toolkit manifest")
	stateDir := fs.String("state-dir", "", "state directory; scratch worktrees go under its toolkit/ (default ~/.local/state/gh-hud)")
	dryRun := fs.Bool("dry-run", false, "run the inits and report what would change; push nothing")
	shrink := fs.Bool("allow-shrink", false, "let through a change that deletes far more than it adds")
	var repos repoFlags
	// prime takes targets as arguments; scaffold and list filter with --repo.
	if cmd != "prime" {
		fs.Var(&repos, "repo", "only this target (owner/name or an overlay's name); repeatable")
	}
	fs.Usage = func() {
		fmt.Fprint(stderr, toolkitUsage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args[1:]); err != nil {
		return 2
	}
	// prime needs at least one target, checked before loading a manifest so
	// a usage error never depends on one being present.
	if cmd == "prime" && len(fs.Args()) == 0 {
		fmt.Fprintln(stderr, "gh-hud toolkit prime: name at least one target (owner/name or an overlay's name)")
		return 2
	}
	m, err := toolkit.Load(*manifest)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud toolkit: %s: %v\n", *manifest, err)
		return 1
	}
	if cmd == "list" {
		return toolkitList(m, stdout)
	}

	// prime scaffolds every tool a named target lists; scaffold filters by
	// the tool arguments and --repo.
	var want map[string]string
	var targets []toolkit.Target
	if cmd == "prime" {
		want, targets, err = m.Select(nil, fs.Args())
	} else {
		want, targets, err = m.Select(fs.Args(), repos)
	}
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud toolkit %s: %v\n", cmd, err)
		return 2
	}
	return scaffoldTargets(m, want, targets, *stateDir, *dryRun, *shrink, cmd == "prime", stdout, stderr)
}

// scaffoldTargets resolves the tools and scaffolds each target, one PR per
// repo, printing a summary. When prime is set it first reports, per tool a
// target will run, whether the target already holds the pin. It returns the
// process exit code (1 when a target failed or was refused).
func scaffoldTargets(m *toolkit.Manifest, want map[string]string, targets []toolkit.Target, stateDir string, dryRun, shrink, prime bool, stdout, stderr io.Writer) int {
	dir, err := resolveStateDir(stateDir)
	if err != nil {
		fmt.Fprintln(stderr, "state dir:", err)
		return 1
	}
	root := ghws.DefaultRoot()
	ix, err := ghws.Discover(root)
	if err != nil {
		fmt.Fprintln(stderr, "gh-hud toolkit:", err)
		return 1
	}
	s := &toolkit.Scaffolder{
		Manifest: m,
		Run:      toolkit.ExecRunner{},
		GHWSRoot: root,
		WorkDir:  filepath.Join(dir, "toolkit"),
		Checkout: func(repo string) string { return canonicalClone(ix, repo) },
		Log:      func(f string, a ...any) { fmt.Fprintf(stdout, f+"\n", a...) },
	}
	ctx := context.Background()
	if err := s.Prepare(); err != nil {
		fmt.Fprintln(stderr, "gh-hud toolkit:", err)
		return 1
	}
	runs, err := s.Resolve(ctx, want)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud toolkit: %v\n", err)
		return 1
	}
	for _, r := range runs {
		fmt.Fprintf(stdout, "%s %s: %s\n", r.Tool.Name, r.Version, r.Path)
	}
	opts := toolkit.Options{DryRun: dryRun, AllowShrink: shrink, Since: sinceFleetPins(m, runs)}
	var results []toolkit.Result
	for _, t := range targets {
		tRuns := toolkit.For(t, runs)
		fmt.Fprintf(stdout, "%s …\n", t.Label())
		if prime {
			// A best-effort preview: if the read fails, say so and skip it
			// rather than show everything as never scaffolded; the scaffold
			// result below is what counts either way.
			if had, err := s.Recorded(ctx, t); err != nil {
				fmt.Fprintf(stdout, "  (couldn't read what %s already holds: %v)\n", t.Label(), err)
			} else {
				primeReport(stdout, tRuns, had)
			}
		}
		res := s.Scaffold(ctx, t, tRuns, opts)
		fmt.Fprintf(stdout, "%s: %s %s\n", res.Target, res.Status, res.Detail)
		results = append(results, res)
	}
	return printResults(results, stdout)
}

// primeReport prints, for each tool a prime will run on a target, whether
// the target already holds the fleet pin or the prime brings it up to it.
// had is the newest version gh-hud has recorded scaffolding there, per tool.
func primeReport(stdout io.Writer, runs []toolkit.Run, had map[string]string) {
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	for _, r := range runs {
		state := "will apply (never scaffolded by gh-hud)"
		if v, ok := had[r.Tool.Name]; ok {
			switch {
			case v == r.Version:
				state = "at pin"
			case toolkit.Newer(r.Version, v):
				state = "will apply (has " + v + ")"
			default:
				state = "ahead of the pin (has " + v + ")"
			}
		}
		fmt.Fprintf(tw, "  %s\t%s\t%s\n", r.Tool.Name, r.Version, state)
	}
	_ = tw.Flush()
}

// sinceFleetPins is what a target is taken to hold of each tool when
// gh-hud has no record there: the fleet's mise pin. A run newer than the
// pin may then shrink a repo (the release's own change).
func sinceFleetPins(m *toolkit.Manifest, runs []toolkit.Run) map[string]string {
	pins, err := toolkit.Pins(m.MiseConfig)
	if err != nil {
		return nil
	}
	since := map[string]string{}
	for _, r := range runs {
		if v := pins[r.Tool.Mise]; v != "" {
			since[r.Tool.Name] = v
		}
	}
	return since
}

// canonicalClone is the repo's non-instance ghws checkout ("" if none).
func canonicalClone(ix *ghws.Index, repo string) string {
	for _, co := range ix.Resolve(repo, "") {
		if !co.Instance {
			return co.Dir
		}
	}
	return ""
}

func toolkitList(m *toolkit.Manifest, stdout io.Writer) int {
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "TOOL\tPIN\tINIT\tRELEASES")
	for _, t := range m.Tools {
		pin := orDash(t.AppliedPin())
		init := "- (pin only)"
		if t.Scaffolds() {
			init = t.Bin + " " + strings.Join(t.Init, " ")
		}
		rel := t.Release
		if t.Npm != "" {
			rel = "npm " + t.Npm
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", t.Name, pin, init, rel)
	}
	fmt.Fprintln(tw, "\nTARGET\tKIND\tTOOLS\t")
	for _, t := range m.Targets {
		kind := "PR"
		if t.Overlay != "" {
			kind = "overlay"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t\n", t.Label(), kind, strings.Join(t.Tools, " "))
	}
	if err := tw.Flush(); err != nil {
		return 1
	}
	return 0
}

// printResults prints a summary table; the exit code is 1 when a target
// failed or was refused.
func printResults(results []toolkit.Result, stdout io.Writer) int {
	fmt.Fprintln(stdout)
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	code := 0
	for _, r := range results {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.Target, r.Status, r.Detail)
		if r.Status == toolkit.StatusFailed || r.Status == toolkit.StatusRefused {
			code = 1
		}
	}
	if err := tw.Flush(); err != nil {
		return 1
	}
	return code
}

// toolkitManifest is the toolkit manifest's path.
func toolkitManifest(cfg *config.Config) string {
	if m := expandHome(cfg.Toolkit.Manifest); m != "" {
		return m
	}
	return toolkit.DefaultPath()
}

// toolkitOff says [toolkit] enabled = false.
func toolkitOff(cfg *config.Config) bool {
	return cfg.Toolkit.Enabled != nil && !*cfg.Toolkit.Enabled
}

// buildToolkit builds the hub's rollout coordinator, or returns nil when
// [toolkit] is off or has no manifest.
//
// notifyFn gets the rollout's progress: the hub's ToolkitNotify, so it goes
// out as an alert the apps show (and that a native client mutes).
func buildToolkit(cfg *config.Config, stateDir string, notifyFn func(title, body string)) *toolkit.Coordinator {
	tc := cfg.Toolkit
	manifest := toolkitManifest(cfg)
	if toolkitOff(cfg) {
		return nil
	}
	if _, err := os.Stat(manifest); err != nil {
		if tc.Enabled != nil {
			log.Printf("toolkit: %v", err)
		}
		return nil
	}
	dotfiles := dotfilesClone(cfg)
	root := expandHome(cfg.GhwsRoot)
	if root == "" {
		root = ghws.DefaultRoot()
	}
	driftEvery, err := tc.DriftInterval()
	if err != nil {
		log.Printf("toolkit: %v; checking drift daily", err)
	}
	c, err := toolkit.NewCoordinator(toolkit.CoordOptions{
		DriftEvery:   driftEvery,
		ManifestPath: manifest,
		StateDir:     stateDir,
		Dotfiles:     dotfiles,
		DotfilesRepo: cfg.Fleet.Repo,
		Branch:       cfg.Fleet.Branch,
		GHWSRoot:     root,
		// Look again each time, so a repo cloned since start is found.
		Checkout: func(repo string) string {
			ix, err := ghws.Discover(root)
			if err != nil {
				return ""
			}
			return canonicalClone(ix, repo)
		},
		Notify: notifyFn,
	})
	if err != nil {
		log.Printf("toolkit: %v", err)
		return nil
	}
	return c
}

// toolkitRollouts adapts the toolkit coordinator to the dispatcher's
// RolloutSource (issue #1036): a release is rolled out when the rollout
// of it finished. It reads the coordinator through the same now-func
// the restart path uses, so a toolkit that starts late is seen from its
// first check; nil (the toolkit is off) leaves the rollout unknown,
// which the dispatcher treats as still waiting.
type toolkitRollouts struct {
	now func() *toolkit.Coordinator
}

// RolloutDone reports whether repo's release tag was rolled out, and
// where that rollout stands when it hasn't. The toolkit stores versions
// without the "v" a release tag carries, so both sides are compared
// bare.
func (t toolkitRollouts) RolloutDone(repo, tag string) (bool, string) {
	c := t.now()
	if c == nil {
		return false, "the toolkit is off"
	}
	ver := strings.TrimPrefix(tag, "v")
	snap := c.Snapshot()
	for _, ts := range snap.Tools {
		if ts.Release != repo {
			continue
		}
		for _, r := range snap.Rollouts {
			if r.Tool != ts.Name || strings.TrimPrefix(r.Version, "v") != ver {
				continue
			}
			switch r.Stage {
			case toolkit.StageDone:
				return true, ""
			case toolkit.StageFailed:
				return false, "its rollout failed"
			case toolkit.StageCancelled:
				return false, "its rollout was cancelled"
			case toolkit.StageProposed:
				return false, "its rollout waits for your go-ahead"
			}
			return false, "its rollout is " + string(r.Stage)
		}
		return false, "no rollout of it has run"
	}
	return false, repo + " isn't in the toolkit's manifest"
}

// expandHome expands a leading ~/.
func expandHome(p string) string {
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return p
}

// dotfilesClone is the hub's clone of [fleet]'s repo: [toolkit] dotfiles,
// else the chezmoi source. The toolkit cuts pin branches from it, and the
// fleet coordinator exports ansible/ from it.
func dotfilesClone(cfg *config.Config) string {
	if d := expandHome(cfg.Toolkit.Dotfiles); d != "" {
		return d
	}
	return expandHome("~/.local/share/chezmoi")
}

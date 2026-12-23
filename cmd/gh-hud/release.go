package main

// gh-hud release: cut a release of a repo in ship's repos.yaml on the
// running hub (#549), the way `gh ship release` does it.

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/releases"
)

const releaseUsage = `usage: gh-hud release <owner/repo> [tag] [-y]

Shows what releasing the repo would be: the tag (the suggested one when
you give none), the commits since the latest tag and the checks
gh ship release makes. Then it asks, and the hub runs the repo's release
workflow. -y skips the question; without -y it needs a terminal.

-hub/-token-file reach a hub on another machine (see gh-hud status -h).
`

// releaser is the hub calls gh-hud release makes.
type releaser interface {
	ReleasePlan(ctx context.Context, repo, tag string) (*releases.Plan, error)
	CutRelease(ctx context.Context, repo, tag, head, sha string) (*releases.CutResult, error)
}

// releaseParams is one gh-hud release.
type releaseParams struct {
	Repo, Tag string
	Yes       bool
	// Terminal says In is one a person answers at.
	Terminal bool
	In       io.Reader
	Out, Err io.Writer
}

func runRelease(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	fs.SetOutput(stderr)
	hf := addHubFlags(fs)
	yes := fs.Bool("y", false, "release without asking")
	fs.Usage = func() { fmt.Fprint(stderr, releaseUsage) }
	args, err := parseInterleaved(fs, args)
	if err != nil {
		return 2
	}
	if len(args) < 1 || len(args) > 2 {
		fs.Usage()
		return 2
	}
	c, err := dialHub(hf)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud release: %v\n", err)
		return 1
	}
	p := releaseParams{Repo: args[0], Yes: *yes, In: os.Stdin, Out: stdout, Err: stderr}
	if len(args) == 2 {
		p.Tag = args[1]
	}
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
		p.Terminal = true
	}
	return runCut(c, p)
}

// runCut is cutRelease with no deadline: the client bounds each call
// itself, so the time you take to answer doesn't come out of the cut's.
func runCut(b releaser, p releaseParams) int {
	return cutRelease(context.Background(), b, p)
}

// cutRelease plans the release, prints it, asks, then cuts the commit
// the plan releases.
func cutRelease(ctx context.Context, b releaser, p releaseParams) int {
	plan, err := b.ReleasePlan(ctx, p.Repo, p.Tag)
	if err != nil {
		fmt.Fprintf(p.Err, "gh-hud release: %v\n", err)
		return 1
	}
	printPlan(p.Out, plan)
	if !plan.Ready() {
		fmt.Fprintf(p.Err, "gh-hud release: not releasing %s %s: %s\n", plan.Repo, plan.Tag, strings.Join(plan.Failed(), "; "))
		return 1
	}
	if !p.Yes {
		if !p.Terminal {
			fmt.Fprintln(p.Err, "gh-hud release: not a terminal: pass -y to release")
			return 1
		}
		fmt.Fprintf(p.Out, "Release %s %s? [y/N] ", plan.Repo, plan.Tag)
		answer, _ := bufio.NewReader(p.In).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			fmt.Fprintln(p.Err, "gh-hud release: not released")
			return 1
		}
	}
	// The hub plans again, dispatches and looks for the run: up to a
	// couple of minutes with nothing else to show.
	fmt.Fprintf(p.Err, "gh-hud release: releasing %s %s: the hub runs %s and looks for its run…\n", plan.Repo, plan.Tag, plan.Workflow)
	res, err := b.CutRelease(ctx, plan.Repo, plan.Tag, plan.Head, plan.SHA)
	if errors.Is(err, api.ErrNoAnswer) || errors.Is(err, context.DeadlineExceeded) {
		// The hub finishes a cut its caller gave up on or lost touch
		// with, so this isn't "not released" (#587).
		fmt.Fprintf(p.Err, "gh-hud release: %v; %s %s may still be releasing. Look before you try again: https://github.com/%s/actions/workflows/%s\n",
			err, plan.Repo, plan.Tag, plan.Repo, url.PathEscape(plan.Workflow))
		return 1
	}
	if err != nil {
		fmt.Fprintf(p.Err, "gh-hud release: %v\n", err)
		return 1
	}
	if res.CleanupErr != "" {
		fmt.Fprintf(p.Err, "gh-hud release: %s\n", res.CleanupErr)
	}
	if res.RunURL == "" {
		fmt.Fprintf(p.Out, "dispatched %s; %s: %s\n", plan.Tag, releases.NoRun(res), res.WorkflowURL)
		return 0
	}
	fmt.Fprintln(p.Out, res.RunURL)
	return 0
}

// planCommits is how many commits printPlan lists.
const planCommits = 20

// printPlan prints a release plan: what, the newest commits, the checks.
func printPlan(w io.Writer, p *releases.Plan) {
	latest := p.Latest
	if latest == "" {
		latest = "none"
	}
	wf := p.Workflow
	if wf == "" {
		wf = "no release workflow"
	}
	at := p.SHA
	if at == "" {
		at = p.Head
	}
	fmt.Fprintf(w, "%s: %s (latest %s, %d commits since; suggested %s), %s on %s @ %.7s",
		p.Repo, p.Tag, latest, p.Ahead, p.Suggested, wf, p.Branch, at)
	if p.SHA != "" && p.SHA != p.Head {
		fmt.Fprintf(w, ", %d behind HEAD %.7s", len(p.PassedOver), p.Head)
	}
	fmt.Fprintln(w)
	for _, why := range p.PassedOver {
		fmt.Fprintf(w, "  passed over %s\n", why)
	}
	for i, c := range p.Commits {
		if i == planCommits {
			fmt.Fprintf(w, "  … and %d more\n", p.Ahead-planCommits)
			break
		}
		mark := " "
		if c.Breaking {
			mark = "!"
		}
		fmt.Fprintf(w, "  %s %.7s %s\n", mark, c.SHA, c.Subject)
	}
	for _, c := range p.Checks {
		mark := "✓"
		if !c.OK {
			mark = "✗"
		}
		fmt.Fprintf(w, "%s %s: %s\n", mark, c.Name, c.Detail)
	}
}

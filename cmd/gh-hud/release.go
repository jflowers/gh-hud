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
	"strconv"
	"strings"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/releases"
)

const releaseUsage = `usage: gh-hud release <owner/repo> [tag] [-y]
       gh-hud release approve|reject <owner/repo> [run] [-y]

Shows what releasing the repo would be: the tag (the suggested one when
you give none), the commits since the latest tag and the checks
gh ship release makes. Then it asks, and the hub runs the repo's release
workflow. -y skips the question; without -y it needs a terminal. When
the workflow's job waits on an environment's review, the hub approves it
for the release it cut for you.

approve and reject give the review a release run waits on that the hub
didn't approve itself (one started by gh ship release, the Actions tab
or someone else): the run by its ID, or the only one waiting in the repo.
It shows the run and why the hub left it to you, then asks (-y skips).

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
	if len(args) > 0 && (args[0] == "approve" || args[0] == "reject") {
		return runReviewCmd(args, *yes, hf, fs, stdout, stderr)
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

// reviewer is the hub calls gh-hud release approve|reject makes.
type reviewer interface {
	Snapshot() hub.Snapshot
	ReviewRelease(ctx context.Context, repo string, runID int64, approve bool) (releases.Waiting, error)
}

// reviewParams is one gh-hud release approve|reject.
type reviewParams struct {
	Approve bool
	Repo    string
	RunID   int64 // 0: the only run waiting in Repo
	Yes     bool
	// Terminal says In is one a person answers at.
	Terminal bool
	In       io.Reader
	Out, Err io.Writer
}

// runReviewCmd parses gh-hud release approve|reject's arguments and runs
// it on the hub.
func runReviewCmd(args []string, yes bool, hf hubFlags, fs *flag.FlagSet, stdout, stderr io.Writer) int {
	if len(args) < 2 || len(args) > 3 {
		fs.Usage()
		return 2
	}
	p := reviewParams{Approve: args[0] == "approve", Repo: args[1], Yes: yes, In: os.Stdin, Out: stdout, Err: stderr}
	if len(args) == 3 {
		id, err := strconv.ParseInt(strings.TrimPrefix(args[2], "#"), 10, 64)
		if err != nil || id <= 0 {
			fmt.Fprintf(stderr, "gh-hud release %s: %q isn't a run ID\n", args[0], args[2])
			return 2
		}
		p.RunID = id
	}
	if st, err := os.Stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
		p.Terminal = true
	}
	c, err := dialHub(hf)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud release %s: %v\n", args[0], err)
		return 1
	}
	return reviewRelease(context.Background(), c, p)
}

// reviewRelease finds the run, shows it, asks, then approves or rejects
// its review.
func reviewRelease(ctx context.Context, b reviewer, p reviewParams) int {
	verb := "reject"
	if p.Approve {
		verb = "approve"
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(p.Err, "gh-hud release %s: %s\n", verb, fmt.Sprintf(format, a...))
		return 1
	}
	var waiting []releases.Waiting
	if rs := b.Snapshot().Releases; rs != nil {
		for _, r := range rs.Repos {
			if r.Repo == p.Repo {
				waiting = r.Waiting
			}
		}
	}
	var w releases.Waiting
	switch {
	case p.RunID > 0:
		w = releases.Waiting{Repo: p.Repo, RunID: p.RunID}
		for _, x := range waiting {
			if x.RunID == p.RunID {
				w = x
			}
		}
	case len(waiting) == 1:
		w = waiting[0]
	case len(waiting) == 0:
		return fail("no release run of %s waits on your review (as the hub last read it)", p.Repo)
	default:
		for _, x := range waiting {
			printWaiting(p.Err, x)
		}
		return fail("%d runs of %s wait on your review: name one by its ID", len(waiting), p.Repo)
	}
	printWaiting(p.Out, w)
	if !p.Yes {
		if !p.Terminal {
			return fail("not a terminal: pass -y to %s", verb)
		}
		fmt.Fprintf(p.Out, "%s run %d of %s? [y/N] ", strings.ToUpper(verb[:1])+verb[1:], w.RunID, p.Repo)
		answer, _ := bufio.NewReader(p.In).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			return fail("left waiting")
		}
	}
	got, err := b.ReviewRelease(ctx, p.Repo, w.RunID, p.Approve)
	if err != nil {
		return fail("%v", err)
	}
	fmt.Fprintf(p.Out, "%sd %s\n", verb, firstNonEmpty(got.URL, w.URL, fmt.Sprintf("run %d", w.RunID)))
	return 0
}

// printWaiting prints a run waiting on a review: what, who, why.
func printWaiting(out io.Writer, w releases.Waiting) {
	what := fmt.Sprintf("%s run %d", w.Repo, w.RunID)
	if w.Tag != "" {
		what += " (" + w.Tag + ")"
	}
	if w.Actor == "" { // not in the hub's last read
		fmt.Fprintf(out, "%s: not in the hub's last read of the waiting runs\n", what)
		return
	}
	by := w.Actor
	if w.TriggeredBy != "" && w.TriggeredBy != w.Actor {
		by += ", re-run by " + w.TriggeredBy
	}
	fmt.Fprintf(out, "%s waits on %s, started by %s at %.7s: %s\n", what, strings.Join(w.EnvNames(), ", "), by, w.Head, w.Reason)
	if w.URL != "" {
		fmt.Fprintf(out, "  %s\n", w.URL)
	}
}

// firstNonEmpty is the first of ss that isn't "".
func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

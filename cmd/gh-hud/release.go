package main

// gh-hud release: cut a release of a repo in ship's repos.yaml on the
// running hub (#549), the way `gh ship release` does it.

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/api"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/releases"
)

const releaseUsage = `usage: gh-hud release <owner/repo> [tag] [-y] [-json]
       gh-hud release approve|reject <owner/repo> [run] [-y] [-json]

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

-json prints JSON for a program to read, and never asks: without -y it
only shows the plan or the waiting run, with -y it releases, approves or
rejects too and adds what came of it. Messages still go to stderr.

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
	// JSON prints JSON and never asks: the plan alone without Yes, the
	// plan and the cut with it.
	JSON bool
	// Terminal says In is one a person answers at.
	Terminal bool
	In       io.Reader
	Out, Err io.Writer
}

func runRelease(args []string, stdout, stderr io.Writer) int {
	rc, code := parseRelease(args, os.Stdin, stdout, stderr)
	if code != 0 {
		return code
	}
	name := "release"
	if rc.review != nil {
		name += " " + rc.review.verb()
	}
	c, err := dialHub(rc.hf)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud %s: %v\n", name, err)
		return 1
	}
	if rc.review != nil {
		return reviewRelease(context.Background(), c, *rc.review)
	}
	return runCut(c, rc.cut)
}

// releaseCmd is one gh-hud release command line, parsed.
type releaseCmd struct {
	hf     hubFlags
	cut    releaseParams
	review *reviewParams // approve|reject; cut is unset
}

// parseRelease parses gh-hud release's arguments, before it dials, so a
// typo fails fast. A non-zero code is the exit code, with why on
// stderr.
func parseRelease(args []string, stdin *os.File, stdout, stderr io.Writer) (releaseCmd, int) {
	fs := flag.NewFlagSet("release", flag.ContinueOnError)
	fs.SetOutput(stderr)
	rc := releaseCmd{hf: addHubFlags(fs)}
	yes := fs.Bool("y", false, "release without asking")
	asJSON := fs.Bool("json", false, "print JSON; without -y, only the plan or the waiting run")
	fs.Usage = func() { fmt.Fprint(stderr, releaseUsage) }
	args, err := parseInterleaved(fs, args)
	if err != nil {
		return rc, 2
	}
	terminal := false
	if st, err := stdin.Stat(); err == nil && st.Mode()&os.ModeCharDevice != 0 {
		terminal = true
	}
	if len(args) > 0 && (args[0] == "approve" || args[0] == "reject") {
		if len(args) < 2 || len(args) > 3 {
			fs.Usage()
			return rc, 2
		}
		p := reviewParams{Approve: args[0] == "approve", Repo: args[1], Yes: *yes, JSON: *asJSON, Terminal: terminal, In: stdin, Out: stdout, Err: stderr}
		if len(args) == 3 {
			id, ok := parseRunID(args[2])
			if !ok {
				fmt.Fprintf(stderr, "gh-hud release %s: %q isn't a run ID\n", args[0], args[2])
				return rc, 2
			}
			p.RunID = id
		}
		rc.review = &p
		return rc, 0
	}
	if len(args) < 1 || len(args) > 2 {
		fs.Usage()
		return rc, 2
	}
	rc.cut = releaseParams{Repo: args[0], Yes: *yes, JSON: *asJSON, Terminal: terminal, In: stdin, Out: stdout, Err: stderr}
	if len(args) == 2 {
		rc.cut.Tag = args[1]
	}
	return rc, 0
}

// parseRunID reads a run ID as gh-hud release approve|reject takes it:
// a positive integer, with or without a leading #.
func parseRunID(s string) (int64, bool) {
	id, err := strconv.ParseInt(strings.TrimPrefix(s, "#"), 10, 64)
	return id, err == nil && id > 0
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
	if p.JSON {
		return cutReleaseJSON(ctx, b, p, plan)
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
	res := cut(ctx, b, p, plan)
	if res == nil {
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

// cut has the hub cut plan, saying so on stderr; nil when it didn't
// say it did, with why on stderr.
func cut(ctx context.Context, b releaser, p releaseParams, plan *releases.Plan) *releases.CutResult {
	// The hub plans again, dispatches and looks for the run: up to a
	// couple of minutes with nothing else to show.
	fmt.Fprintf(p.Err, "gh-hud release: releasing %s %s: the hub runs %s and looks for its run…\n", plan.Repo, plan.Tag, plan.Workflow)
	res, err := b.CutRelease(ctx, plan.Repo, plan.Tag, plan.Head, plan.SHA)
	if errors.Is(err, api.ErrNoAnswer) || errors.Is(err, context.DeadlineExceeded) {
		// The hub finishes a cut its caller gave up on or lost touch
		// with, so this isn't "not released" (#587).
		fmt.Fprintf(p.Err, "gh-hud release: %v; %s %s may still be releasing. Look before you try again: https://github.com/%s/actions/workflows/%s\n",
			err, plan.Repo, plan.Tag, plan.Repo, url.PathEscape(plan.Workflow))
		return nil
	}
	if err != nil {
		fmt.Fprintf(p.Err, "gh-hud release: %v\n", err)
		return nil
	}
	return res
}

// cutReleaseJSON is cutRelease for -json: one JSON document on stdout,
// the plan and, with -y, the cut. It never asks; without -y the plan is
// all it does.
func cutReleaseJSON(ctx context.Context, b releaser, p releaseParams, plan *releases.Plan) int {
	v := releaseView{Plan: releasePlanViewOf(plan)}
	code := 0
	switch {
	case !p.Yes:
	case !plan.Ready():
		fmt.Fprintf(p.Err, "gh-hud release: not releasing %s %s: %s\n", plan.Repo, plan.Tag, strings.Join(plan.Failed(), "; "))
		code = 1
	default:
		res := cut(ctx, b, p, plan)
		if res == nil {
			code = 1
			break
		}
		if res.CleanupErr != "" {
			fmt.Fprintf(p.Err, "gh-hud release: %s\n", res.CleanupErr)
		}
		v.Cut = cutViewOf(res)
	}
	if err := writeJSON(p.Out, v); err != nil {
		fmt.Fprintf(p.Err, "gh-hud release: %v\n", err)
		return 1
	}
	return code
}

// writeJSON prints v indented, the way the other -json commands do.
func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// releaseView is what gh-hud release -json prints.
type releaseView struct {
	Plan releasePlanView `json:"plan"`
	// Cut is what came of the cut: absent without -y, or when it
	// didn't happen (the reason is on stderr and the exit code is 1).
	Cut *cutView `json:"cut,omitempty"`
}

// releasePlanView is a releases.Plan with stable JSON names.
type releasePlanView struct {
	Repo   string `json:"repo"`
	Branch string `json:"branch"`
	Head   string `json:"head"`
	// SHA is the commit released, "" when no commit's CI passed.
	SHA        string   `json:"sha"`
	PassedOver []string `json:"passed_over"`
	Latest     string   `json:"latest"` // "" for no tag yet
	Tag        string   `json:"tag"`
	Suggested  string   `json:"suggested"`
	Workflow   string   `json:"workflow"` // "" for no release workflow
	Ahead      int      `json:"ahead"`
	// Commits is the newest of the Ahead commits, newest first.
	Commits []releaseCommitView `json:"commits"`
	Checks  []releaseCheckView  `json:"checks"`
	// Ready says every check passed: -y would release.
	Ready bool `json:"ready"`
}

type releaseCommitView struct {
	SHA      string `json:"sha"`
	Subject  string `json:"subject"`
	Type     string `json:"type,omitempty"`
	Breaking bool   `json:"breaking,omitempty"`
}

type releaseCheckView struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

func releasePlanViewOf(p *releases.Plan) releasePlanView {
	v := releasePlanView{Repo: p.Repo, Branch: p.Branch, Head: p.Head, SHA: p.SHA, PassedOver: p.PassedOver,
		Latest: p.Latest, Tag: p.Tag, Suggested: p.Suggested, Workflow: p.Workflow, Ahead: p.Ahead,
		Commits: make([]releaseCommitView, len(p.Commits)), Checks: make([]releaseCheckView, len(p.Checks)), Ready: p.Ready()}
	if v.PassedOver == nil {
		v.PassedOver = []string{}
	}
	for i, c := range p.Commits {
		v.Commits[i] = releaseCommitView{SHA: c.SHA, Subject: c.Subject, Type: c.Type, Breaking: c.Breaking}
	}
	for i, c := range p.Checks {
		v.Checks[i] = releaseCheckView{Name: c.Name, OK: c.OK, Detail: c.Detail}
	}
	return v
}

// cutView is a releases.CutResult with stable JSON names.
type cutView struct {
	// Ref is the branch the workflow ran on.
	Ref string `json:"ref"`
	// RunURL and RunID are the run the dispatch started, absent when
	// none showed up in time: WorkflowURL lists the runs, and RunError
	// says why the last look failed, if it did.
	RunURL      string `json:"run_url,omitempty"`
	RunID       int64  `json:"run_id,omitempty"`
	WorkflowURL string `json:"workflow_url"`
	RunError    string `json:"run_error,omitempty"`
	// CleanupError says the ship/release/<tag> branch is left to delete
	// by hand.
	CleanupError string `json:"cleanup_error,omitempty"`
}

func cutViewOf(r *releases.CutResult) *cutView {
	return &cutView{Ref: r.Ref, RunURL: r.RunURL, RunID: r.RunID, WorkflowURL: r.WorkflowURL, RunError: r.RunErr, CleanupError: r.CleanupErr}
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
	// JSON prints JSON and never asks: the run alone without Yes, the
	// run and what was done with it.
	JSON bool
	// Terminal says In is one a person answers at.
	Terminal bool
	In       io.Reader
	Out, Err io.Writer
}

// verb is "approve" or "reject".
func (p reviewParams) verb() string {
	if p.Approve {
		return "approve"
	}
	return "reject"
}

// done is verb's past tense: "approved" or "rejected".
func (p reviewParams) done() string {
	if p.Approve {
		return "approved"
	}
	return "rejected"
}

// reviewRelease finds the run, shows it, asks, then approves or rejects
// its review.
func reviewRelease(ctx context.Context, b reviewer, p reviewParams) int {
	verb := p.verb()
	fail := func(format string, a ...any) int {
		fmt.Fprintf(p.Err, "gh-hud release %s: %s\n", verb, fmt.Sprintf(format, a...))
		return 1
	}
	w, why := pickWaiting(b, p)
	if why != "" {
		return fail("%s", why)
	}
	if p.JSON {
		return reviewReleaseJSON(ctx, b, p, w, fail)
	}
	printWaiting(p.Out, w)
	if !p.Yes {
		if why := confirmReview(p, w, verb); why != "" {
			return fail("%s", why)
		}
	}
	got, err := b.ReviewRelease(ctx, p.Repo, w.RunID, p.Approve)
	if err != nil {
		return fail("%v", err)
	}
	fmt.Fprintf(p.Out, "%s %s\n", p.done(), firstNonEmpty(got.URL, w.URL, fmt.Sprintf("run %d", w.RunID)))
	return 0
}

// pickWaiting is the run p names, as the hub last read p.Repo: the one
// with p.RunID, or the only one waiting. Without one it says why, and
// prints the runs to choose from when more than one waits.
func pickWaiting(b reviewer, p reviewParams) (releases.Waiting, string) {
	var waiting []releases.Waiting
	if rs := b.Snapshot().Releases; rs != nil {
		for _, r := range rs.Repos {
			if r.Repo == p.Repo {
				waiting = r.Waiting
			}
		}
	}
	switch {
	case p.RunID > 0:
		w := releases.Waiting{Repo: p.Repo, RunID: p.RunID}
		for _, x := range waiting {
			if x.RunID == p.RunID {
				w = x
			}
		}
		return w, ""
	case len(waiting) == 1:
		return waiting[0], ""
	case len(waiting) == 0:
		return releases.Waiting{}, fmt.Sprintf("no release run of %s waits on your review (as the hub last read it)", p.Repo)
	default:
		for _, x := range waiting {
			printWaiting(p.Err, x)
		}
		return releases.Waiting{}, fmt.Sprintf("%d runs of %s wait on your review: name one by its ID", len(waiting), p.Repo)
	}
}

// confirmReview asks whether to verb run w, and says why not when the
// answer isn't yes or no one can answer.
func confirmReview(p reviewParams, w releases.Waiting, verb string) string {
	if !p.Terminal {
		return "not a terminal: pass -y to " + verb
	}
	fmt.Fprintf(p.Out, "%s run %d of %s? [y/N] ", strings.ToUpper(verb[:1])+verb[1:], w.RunID, p.Repo)
	answer, _ := bufio.NewReader(p.In).ReadString('\n')
	if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
		return "left waiting"
	}
	return ""
}

// reviewReleaseJSON is reviewRelease for -json, once it has found the
// run: one JSON document on stdout. It never asks; without -y it only
// shows the run.
func reviewReleaseJSON(ctx context.Context, b reviewer, p reviewParams, w releases.Waiting, fail func(string, ...any) int) int {
	v := reviewView{Run: waitingViewOf(w)}
	if p.Yes {
		got, err := b.ReviewRelease(ctx, p.Repo, w.RunID, p.Approve)
		if err != nil {
			return fail("%v", err)
		}
		if got.RunID != 0 { // the hub's fresh read of the run
			v.Run = waitingViewOf(got)
		}
		v.Done = p.done()
	}
	if err := writeJSON(p.Out, v); err != nil {
		return fail("%v", err)
	}
	return 0
}

// reviewView is what gh-hud release approve|reject -json prints.
type reviewView struct {
	Run waitingView `json:"run"`
	// Done is "approved" or "rejected"; absent without -y.
	Done string `json:"done,omitempty"`
}

// waitingView is a releases.Waiting with stable JSON names.
type waitingView struct {
	Repo     string `json:"repo"`
	RunID    int64  `json:"run_id"`
	Attempt  int    `json:"attempt,omitempty"`
	Workflow string `json:"workflow,omitempty"`
	Title    string `json:"title,omitempty"`
	Tag      string `json:"tag,omitempty"`
	Head     string `json:"head,omitempty"`
	// Actor is absent when the run isn't in the hub's last read of the
	// waiting runs.
	Actor        string     `json:"actor,omitempty"`
	TriggeredBy  string     `json:"triggered_by,omitempty"`
	URL          string     `json:"url,omitempty"`
	CreatedAt    *time.Time `json:"created_at,omitempty"`
	Environments []string   `json:"environments"`
	// Reason is why the hub didn't approve it itself.
	Reason string `json:"reason,omitempty"`
}

func waitingViewOf(w releases.Waiting) waitingView {
	v := waitingView{Repo: w.Repo, RunID: w.RunID, Attempt: w.Attempt, Workflow: w.Workflow, Title: w.Title, Tag: w.Tag, Head: w.Head,
		Actor: w.Actor, TriggeredBy: w.TriggeredBy, URL: w.URL, Environments: w.EnvNames(), Reason: w.Reason}
	if !w.CreatedAt.IsZero() {
		t := w.CreatedAt
		v.CreatedAt = &t
	}
	return v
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

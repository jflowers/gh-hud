package releases

// Cutting a release (#549, slice 1 of #548): Plan reads what a release
// of a repo would be and checks it the way `gh ship release` does; Cut
// checks again, then runs the repo's release workflow. The release
// itself is ship's: its preflight checks once more inside the workflow.

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"
)

// Check names, in the order a Plan lists them.
const (
	CheckTag        = "tag"        // semver, new, newer than the latest
	CheckUnreleased = "unreleased" // commits since the latest tag
	CheckCI         = "ci"         // CI passed on the commit to release
	CheckWorkflow   = "workflow"   // a workflow that calls ship with a tag input
	CheckRunning    = "running"    // no release run queued or in progress
)

// maxCommits is how many unreleased commits a Plan lists; Ahead counts
// them all.
const maxCommits = 250

// MaxWalk is how many commits, HEAD first, a Plan tries for the newest
// whose CI passed (ship's GH_SHIP_DEPTH default). Exported for the hub's
// walk-start line (release-planning FR-002), which names the bound it
// logs — the hub can't reach an unexported const, and hardcoding 30 there
// would drift; the walk itself is unchanged by the export.
//
// Call budget (release-planning FR-005): each visited commit costs one
// commits/<sha>/check-runs page and one commits/<sha> parent read, plus
// one actions/jobs/<id> per cancelled job when the workflow declares no
// ci_checks — ~60 calls for 30 red commits, ~150 with three cancelled
// jobs each (walk_timing_test.go measured 60 and 150). The ReleasePlan
// deadline (FR-004) is sized against that worst case, so audit it here.
//
// Those per-commit calls are a REST-shaped compromise: one GraphQL query
// could fetch a commit's check runs, parent, and cancelled-job lookups
// in one round trip, collapsing the budget above. Deferred (design D5)
// to an issue filed post-merge under the release-walkback-observability
// change's Workflow follow-up notes; its number lands here once filed.
const MaxWalk = 30

// Plan is what releasing a repo would do, and whether it may.
type Plan struct {
	Repo   string
	Branch string // the default branch
	Head   string // its HEAD commit
	// SHA is the commit the release is of: the newest on Branch, walking
	// back first-parent from Head, whose CI passed (or the one asked for).
	// "" when none did. Older than Head, it's dispatched from a
	// ship/release/<tag> branch.
	SHA string
	// PassedOver is the newer commits the walk passed over, newest first,
	// each "<short sha>: <why its CI didn't pass>".
	PassedOver []string
	// Latest is the newest semver tag, "" for none.
	Latest string
	// Tag is the tag asked for, or Suggested when none was.
	Tag       string
	Suggested string
	// Workflow is the release workflow's file, "" when none calls ship
	// with a tag input.
	Workflow string
	// NonceInput says Workflow declares a nonce input (#829): Cut sends
	// one, which the run name carries, so the run is found exactly.
	NonceInput bool
	// Ahead is the commits since Latest up to SHA (Head when there's no
	// SHA); Commits lists the newest maxCommits of them, newest first.
	Ahead   int
	Commits []Commit
	Checks  []Check
}

// Commit is one unreleased commit.
type Commit struct {
	SHA     string
	Subject string // the message's first line
	// Type is the conventional-commit type ("feat", "fix", ...), "" when
	// the subject isn't one.
	Type     string
	Breaking bool
}

// Check is one condition a release needs.
type Check struct {
	Name   string
	OK     bool
	Detail string
}

// Ready says every check passed.
func (p *Plan) Ready() bool {
	for _, c := range p.Checks {
		if !c.OK {
			return false
		}
	}
	return len(p.Checks) > 0
}

// Failed is the checks that didn't pass, as "name: detail".
func (p *Plan) Failed() []string {
	var out []string
	for _, c := range p.Checks {
		if !c.OK {
			out = append(out, c.Name+": "+c.Detail)
		}
	}
	return out
}

// PlanOptions says which release to plan.
type PlanOptions struct {
	Repo string // owner/repo
	Tag  string // "" plans the suggested tag
	// SHA is the commit to release, which must be on the default branch;
	// "" walks back from HEAD to the newest whose CI passed.
	SHA string
	// Logger receives the walk's progress lines (release-planning
	// FR-002); nil means no logging. The hub passes its Logf (task 2.2),
	// which keeps the dependency inward: releases never imports hub
	// (design D7).
	Logger func(string, ...any)
	// RetryBackoff is how long the plan's one retry of a GitHub secondary
	// rate limit waits before calling again (release-planning FR-007);
	// zero means one second. A retry that would overrun ctx's deadline
	// fails fast naming the limit instead of waiting (retry.go).
	RetryBackoff time.Duration
}

// logf writes one line through o.Logger, or nowhere when it's nil. It is
// the single nil check: NewPlan threads o.logf (a method value, so never
// nil) into the walk, so the per-commit progress lines task 2.3 emits
// from walkBack need no nil guards of their own.
func (o PlanOptions) logf(format string, args ...any) {
	if o.Logger != nil {
		o.Logger(format, args...)
	}
}

var (
	// semverTag is the tags ship releases: vX.Y.Z[-pre].
	semverTag = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	// conventional is "type(scope)!: subject".
	conventional = regexp.MustCompile(`^([A-Za-z]+)(\([^)]*\))?(!)?:\s*\S`)
)

// NewPlan reads what releasing o.Repo would be and checks it. An error
// means GitHub couldn't be read; a release that mayn't happen is a Plan
// with a failed check.
func NewPlan(ctx context.Context, api API, o PlanOptions) (*Plan, error) {
	// Every path the plan builds interpolates the repo, so its shape
	// is checked once, here at the walk's start, before the first
	// call (release-planning FR-005): a malformed owner/name fails as
	// an input error, not a GitHub failure.
	if !validRepo(o.Repo) {
		return nil, fmt.Errorf("%q isn't owner/repo: %w", o.Repo, errInput)
	}
	// Every call the plan makes goes out through the secondary-limit
	// retry (release-planning FR-007, retry.go): the transient 429 is the
	// one failure a single backoff step saves — and only while the
	// caller's deadline leaves room for the step.
	api = newRetrySecondary(api, o.RetryBackoff)
	p := &Plan{Repo: o.Repo, Ahead: -1}
	head, err := p.readHead(ctx, api)
	if err != nil {
		return nil, err
	}
	tags, err := semverTags(ctx, api, o.Repo)
	if err != nil {
		return nil, err
	}
	if len(tags) > 0 {
		p.Latest = tags[len(tags)-1]
	}
	if err := p.readCommits(ctx, api, p.Head); err != nil {
		return nil, err
	}
	wf, err := shipWorkflow(ctx, api, o.Repo)
	if err != nil {
		return nil, err
	}
	p.Workflow, p.NonceInput = wf.File, wf.Nonce
	ci, err := p.chooseCommit(ctx, api, wf, head, strings.TrimSpace(o.SHA), o.logf)
	if err != nil {
		return nil, err
	}
	if p.SHA != "" && p.SHA != p.Head {
		// What's released is what's up to SHA: its commits, its tag.
		if err := p.readCommits(ctx, api, p.SHA); err != nil {
			return nil, err
		}
	}
	p.Suggested = NextTag(p.Latest, p.Commits)
	p.Tag = strings.TrimSpace(o.Tag)
	if p.Tag == "" {
		p.Tag = p.Suggested
	}

	p.Checks = append(p.Checks, tagCheck(p.Tag, p.Latest, tags), p.unreleasedCheck(), ci)
	if p.Workflow == "" {
		p.Checks = append(p.Checks, Check{Name: CheckWorkflow, Detail: "no workflow calls jflowers/ship with a tag input"})
		return p, nil
	}
	p.Checks = append(p.Checks, p.workflowCheck(wf))
	running, err := runningCheck(ctx, api, o.Repo, p.Workflow)
	if err != nil {
		return nil, err
	}
	p.Checks = append(p.Checks, running)
	return p, nil
}

// readHead reads the repo's default branch and its HEAD commit into Branch
// and Head, and returns that commit.
func (p *Plan) readHead(ctx context.Context, api API) (ghCommit, error) {
	var info struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := api.REST(ctx, "repos/"+p.Repo, &info); err != nil {
		return ghCommit{}, fmt.Errorf("read %s: %w", p.Repo, err)
	}
	p.Branch = info.DefaultBranch
	head, err := readCommit(ctx, api, p.Repo, p.Branch)
	if err != nil {
		return ghCommit{}, fmt.Errorf("read %s's %s: %w", p.Repo, p.Branch, err)
	}
	// The head goes into the compare and check-runs paths as it is, so
	// anything but a full SHA stops the plan before it reaches either —
	// an input error, like every shape the walk interpolates
	// (release-planning FR-005).
	if !validSHA(head.SHA) {
		return ghCommit{}, fmt.Errorf("read %s's %s: %q isn't a commit SHA: %w", p.Repo, p.Branch, head.SHA, errInput)
	}
	p.Head = head.SHA
	return head, nil
}

// workflowCheck passes the release workflow, unless the release is of an
// older commit than HEAD and the workflow pins a ship whose settings job
// takes only the default branch. A pin no version reads out of passes
// too — gh-hud can't tell how old it is, and ship's settings job decides
// in the run — but the detail says so, instead of reading as new enough.
func (p *Plan) workflowCheck(wf releaseWorkflow) Check {
	if pin := wf.OldPin(); pin != "" && p.SHA != "" && p.SHA != p.Head {
		return Check{Name: CheckWorkflow, Detail: fmt.Sprintf(
			"%s pins ship %s, which releases only %s's HEAD (%s), not %s; ship %s and later release an older commit",
			wf.File, pin, p.Branch, shortSHA(p.Head), shortSHA(p.SHA), releaseBranchSince)}
	}
	if wf.PinUnreadable {
		return Check{Name: CheckWorkflow, OK: true, Detail: fmt.Sprintf(
			"%s; its ship pin is unreadable, so gh-hud can't tell how old it is: ship's settings job decides", wf.File)}
	}
	return Check{Name: CheckWorkflow, OK: true, Detail: wf.File}
}

// ghCommit is a commit as GitHub's commits API gives it.
type ghCommit struct {
	SHA     string `json:"sha"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

// parent is the commit's first parent, "" for a root commit.
func (c ghCommit) parent() string {
	if len(c.Parents) == 0 {
		return ""
	}
	return c.Parents[0].SHA
}

// readCommit reads a commit, by sha, branch or tag.
func readCommit(ctx context.Context, api API, repo, ref string) (ghCommit, error) {
	var c ghCommit
	if err := api.REST(ctx, "repos/"+repo+"/commits/"+url.PathEscape(ref), &c); err != nil {
		return ghCommit{}, err
	}
	return c, nil
}

// chooseCommit sets SHA, the commit to release, and says how its CI went.
// With want, it's that commit, which must be on Branch. Without, it walks
// first-parent back from HEAD to the newest commit whose CI passed, as
// `gh ship release` does: never to the latest tag's commit or past it, and
// at most MaxWalk commits; the ones it passes over go in PassedOver.
// SHA stays "" when no commit's CI passed.
func (p *Plan) chooseCommit(ctx context.Context, api API, wf releaseWorkflow, head ghCommit, want string, logf func(string, ...any)) (Check, error) {
	if wf.CIChecksErr != "" {
		return Check{Name: CheckCI, Detail: wf.File + ": " + wf.CIChecksErr}, nil
	}
	if want != "" && want != p.Head {
		return p.wantCommit(ctx, api, wf, want)
	}
	if want != "" || (p.Latest != "" && p.Ahead <= 0) {
		// HEAD was asked for, or there's nothing since the latest tag to
		// walk (the unreleased check says so).
		c, err := ciCheck(ctx, api, p.Repo, p.Head, wf.CIChecks)
		if err == nil && c.OK {
			p.SHA = p.Head
		}
		return c, err
	}
	return p.walkBack(ctx, api, wf, head, logf)
}

// wantCommit checks want, a commit asked for that isn't HEAD: it must be a
// commit in the repo and on Branch, and its CI must pass. p.SHA is it when
// it does.
func (p *Plan) wantCommit(ctx context.Context, api API, wf releaseWorkflow, want string) (Check, error) {
	var cmp struct {
		Status string `json:"status"`
	}
	if err := api.REST(ctx, "repos/"+p.Repo+"/compare/"+url.PathEscape(p.Branch)+"..."+url.PathEscape(want), &cmp); err != nil {
		if notFound(err) {
			return Check{Name: CheckCI, Detail: fmt.Sprintf("%s isn't a commit in %s", shortSHA(want), p.Repo)}, nil
		}
		return Check{}, fmt.Errorf("compare %s with %s: %w", shortSHA(want), p.Branch, err)
	}
	if cmp.Status != "behind" && cmp.Status != "identical" {
		return Check{Name: CheckCI, Detail: fmt.Sprintf("%s isn't on %s", shortSHA(want), p.Branch)}, nil
	}
	c, err := ciCheck(ctx, api, p.Repo, want, wf.CIChecks)
	if err == nil && c.OK {
		p.SHA = want
	}
	return c, err
}

// sanitizeLog makes untrusted CI text safe for one bounded log line
// (release-planning FR-002): control characters — newlines, carriage
// returns, ANSI escapes, non-printables — become spaces, and the
// result is truncated to 120 runes. Callers pass it as a format
// argument, never as the format string.
func sanitizeLog(s string) string {
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, s)
	if r := []rune(clean); len(r) > 120 {
		return string(r[:120])
	}
	return clean
}

// walkBack walks first-parent back from head to the newest commit whose CI
// passed, at most MaxWalk commits and never to the latest tag's commit;
// the commits it passes over go in PassedOver. SHA stays "" when none
// passed. logf carries the walk's progress lines (release-planning
// FR-002): PlanOptions.logf, never nil, writing nowhere when Logger is.
// The per-commit lines themselves are task 2.3's.
func (p *Plan) walkBack(ctx context.Context, api API, wf releaseWorkflow, head ghCommit, logf func(string, ...any)) (Check, error) {
	start := time.Now()
	latestSHA, latestRead := "", false
	cur := head
	for {
		c, err := ciCheck(ctx, api, p.Repo, cur.SHA, wf.CIChecks)
		if err != nil {
			return Check{}, err
		}
		if c.OK {
			p.SHA = cur.SHA
			if n := len(p.PassedOver); n > 0 {
				c.Detail += fmt.Sprintf(" (%d newer passed over)", n)
			}
			return c, nil
		}
		p.PassedOver = append(p.PassedOver, c.Detail)
		logf("walk %d/%d: %s not green: %s [%s]",
			len(p.PassedOver), MaxWalk, shortSHA(cur.SHA),
			sanitizeLog(c.Detail), time.Since(start).Round(time.Millisecond))
		stop, err := p.walkStop(ctx, api, cur, &latestSHA, &latestRead)
		if err != nil {
			return Check{}, err
		}
		if stop != "" {
			return Check{Name: CheckCI, Detail: p.PassedOver[0] + "; " + stop}, nil
		}
		parent := cur.parent()
		// The parent SHA is an untrusted response field, and
		// readCommit is about to interpolate it into a path: a
		// malformed one fails the walk as an input error here, before
		// any request can carry it (release-planning FR-005).
		if !validSHA(parent) {
			return Check{}, fmt.Errorf("malformed parent SHA %q from %s: %w", parent, shortSHA(cur.SHA), errInput)
		}
		if cur, err = readCommit(ctx, api, p.Repo, parent); err != nil {
			return Check{}, fmt.Errorf("read %s's %s history: %w", p.Repo, p.Branch, err)
		}
	}
}

// walkStop says why the walk stops at cur — "" to keep walking, an error
// when the latest tag's commit can't be read. The tag's commit is read
// once, when the walk first might reach it.
func (p *Plan) walkStop(ctx context.Context, api API, cur ghCommit, latestSHA *string, latestRead *bool) (string, error) {
	parent := cur.parent()
	switch {
	case len(p.PassedOver) >= MaxWalk:
		return fmt.Sprintf("none of the newest %d commits on %s passed CI", MaxWalk, p.Branch), nil
	case parent == "":
		return "no commit on " + p.Branch + " passed CI", nil
	}
	if p.Latest != "" && !*latestRead {
		t, err := readCommit(ctx, api, p.Repo, p.Latest)
		if err != nil {
			return "", fmt.Errorf("read %s's %s: %w", p.Repo, p.Latest, err)
		}
		*latestSHA, *latestRead = t.SHA, true
	}
	if parent == *latestSHA {
		return "no commit on " + p.Branch + " since " + p.Latest + " passed CI", nil
	}
	return "", nil
}

// semverTags is the repo's vX.Y.Z[-pre] tags, oldest first.
func semverTags(ctx context.Context, api API, repo string) ([]string, error) {
	var refs []struct {
		Ref string `json:"ref"`
	}
	// matching-refs answers [] for none, where a 404 would be ambiguous.
	if err := api.REST(ctx, "repos/"+repo+"/git/matching-refs/tags/v", &refs); err != nil {
		return nil, fmt.Errorf("read %s's tags: %w", repo, err)
	}
	var tags []string
	for _, r := range refs {
		if t := strings.TrimPrefix(r.Ref, "refs/tags/"); semverTag.MatchString(t) {
			tags = append(tags, t)
		}
	}
	sort.Slice(tags, func(i, j int) bool { return semver.Compare(tags[i], tags[j]) < 0 })
	return tags, nil
}

// readCommits lists the commits since Latest up to tip (all of tip's
// newest when there's no tag yet), newest first.
func (p *Plan) readCommits(ctx context.Context, api API, tip string) error {
	type listCommit struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	var list []listCommit
	if p.Latest == "" {
		ref := p.Branch
		if tip != p.Head {
			ref = tip
		}
		if err := api.REST(ctx, fmt.Sprintf("repos/%s/commits?sha=%s&per_page=100", p.Repo, url.QueryEscape(ref)), &list); err != nil {
			return fmt.Errorf("read %s's commits: %w", p.Repo, err)
		}
		p.Ahead = len(list)
	} else {
		var cmp struct {
			AheadBy int          `json:"ahead_by"`
			Commits []listCommit `json:"commits"` // oldest first
		}
		spec := url.PathEscape(p.Latest) + "..." + tip
		if err := api.REST(ctx, "repos/"+p.Repo+"/compare/"+spec, &cmp); err != nil {
			name := p.Branch
			if tip != p.Head {
				name = shortSHA(tip)
			}
			return fmt.Errorf("compare %s with %s: %w", p.Latest, name, err)
		}
		p.Ahead = cmp.AheadBy
		for i, j := 0, len(cmp.Commits)-1; i < j; i, j = i+1, j-1 {
			cmp.Commits[i], cmp.Commits[j] = cmp.Commits[j], cmp.Commits[i]
		}
		list = cmp.Commits
	}
	if len(list) > maxCommits {
		list = list[:maxCommits]
	}
	p.Commits = make([]Commit, 0, len(list))
	for _, c := range list {
		p.Commits = append(p.Commits, ParseCommit(c.SHA, c.Commit.Message))
	}
	return nil
}

// ParseCommit reads a commit message's conventional-commit type and
// whether it breaks compatibility ("type!:" or a BREAKING CHANGE footer).
func ParseCommit(sha, message string) Commit {
	subject, body, _ := strings.Cut(message, "\n")
	c := Commit{SHA: sha, Subject: strings.TrimSpace(subject)}
	if m := conventional.FindStringSubmatch(c.Subject); m != nil {
		c.Type = strings.ToLower(m[1])
		c.Breaking = m[3] == "!"
	}
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(line, "BREAKING CHANGE:") || strings.HasPrefix(line, "BREAKING-CHANGE:") {
			c.Breaking = true
		}
	}
	return c
}

// NextTagFor is NextTag from a tally of the commits.
func NextTagFor(latest string, p Pending) string {
	var cs []Commit
	if p.Breaking > 0 {
		cs = append(cs, Commit{Breaking: true})
	}
	if p.Feats > 0 {
		cs = append(cs, Commit{Type: "feat"})
	}
	return NextTag(latest, cs)
}

// NextTag is the tag the commits since latest call for: a breaking change
// bumps the major (the minor on 0.x), a feat the minor, anything else the
// patch. With no latest tag it's v0.1.0; after a prerelease it's that
// release.
func NextTag(latest string, commits []Commit) string {
	if latest == "" || !semverTag.MatchString(latest) {
		return "v0.1.0"
	}
	if pre := semver.Prerelease(latest); pre != "" {
		return strings.TrimSuffix(latest, pre)
	}
	parts := strings.SplitN(strings.TrimPrefix(latest, "v"), ".", 3)
	major, _ := strconv.Atoi(parts[0]) // semverTag matched: digits
	minor, _ := strconv.Atoi(parts[1])
	patch, _ := strconv.Atoi(parts[2])
	breaking, feat := false, false
	for _, c := range commits {
		breaking = breaking || c.Breaking
		feat = feat || c.Type == "feat"
	}
	switch {
	case breaking && major > 0:
		return fmt.Sprintf("v%d.0.0", major+1)
	case breaking || feat:
		return fmt.Sprintf("v%d.%d.0", major, minor+1)
	default:
		return fmt.Sprintf("v%d.%d.%d", major, minor, patch+1)
	}
}

func tagCheck(tag, latest string, tags []string) Check {
	c := Check{Name: CheckTag}
	switch {
	case !semverTag.MatchString(tag):
		c.Detail = tag + " isn't a semver tag (vX.Y.Z[-pre])"
	case containsTag(tags, tag):
		c.Detail = tag + " already exists"
	case latest != "" && semver.Compare(tag, latest) <= 0:
		c.Detail = tag + " isn't newer than " + latest
	default:
		c.OK = true
		c.Detail = tag
		if latest != "" {
			c.Detail = tag + " after " + latest
		}
	}
	return c
}

func containsTag(tags []string, tag string) bool {
	for _, t := range tags {
		if t == tag {
			return true
		}
	}
	return false
}

func (p *Plan) unreleasedCheck() Check {
	switch {
	case p.Latest == "":
		return Check{Name: CheckUnreleased, OK: true, Detail: "the first release"}
	case p.Ahead <= 0:
		return Check{Name: CheckUnreleased, Detail: "no commits since " + p.Latest}
	default:
		return Check{Name: CheckUnreleased, OK: true, Detail: fmt.Sprintf("%d commits since %s", p.Ahead, p.Latest)}
	}
}

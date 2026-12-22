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

	"golang.org/x/mod/semver"
)

// Check names, in the order a Plan lists them.
const (
	CheckTag        = "tag"        // semver, new, newer than the latest
	CheckUnreleased = "unreleased" // commits since the latest tag
	CheckCI         = "ci"         // every check run on HEAD finished and none failed
	CheckWorkflow   = "workflow"   // a workflow that calls ship with a tag input
	CheckRunning    = "running"    // no release run queued or in progress
)

// maxCommits is how many unreleased commits a Plan lists; Ahead counts
// them all.
const maxCommits = 250

// Plan is what releasing a repo would do, and whether it may.
type Plan struct {
	Repo   string
	Branch string // the default branch
	Head   string // its HEAD commit
	// Latest is the newest semver tag, "" for none.
	Latest string
	// Tag is the tag asked for, or Suggested when none was.
	Tag       string
	Suggested string
	// Workflow is the release workflow's file, "" when none calls ship
	// with a tag input.
	Workflow string
	// Ahead is the commits on Branch since Latest; Commits lists the
	// newest maxCommits of them, newest first.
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
}

var (
	repoName = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	// semverTag is the tags ship releases: vX.Y.Z[-pre].
	semverTag = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)
	// conventional is "type(scope)!: subject".
	conventional = regexp.MustCompile(`^([A-Za-z]+)(\([^)]*\))?(!)?:\s*\S`)
)

// NewPlan reads what releasing o.Repo would be and checks it. An error
// means GitHub couldn't be read; a release that mayn't happen is a Plan
// with a failed check.
func NewPlan(ctx context.Context, api API, o PlanOptions) (*Plan, error) {
	if !repoName.MatchString(o.Repo) {
		return nil, fmt.Errorf("%q isn't owner/repo", o.Repo)
	}
	p := &Plan{Repo: o.Repo, Ahead: -1}
	var info struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := api.REST(ctx, "repos/"+o.Repo, &info); err != nil {
		return nil, fmt.Errorf("read %s: %w", o.Repo, err)
	}
	p.Branch = info.DefaultBranch
	var head struct {
		SHA string `json:"sha"`
	}
	if err := api.REST(ctx, "repos/"+o.Repo+"/commits/"+url.PathEscape(p.Branch), &head); err != nil {
		return nil, fmt.Errorf("read %s's %s: %w", o.Repo, p.Branch, err)
	}
	p.Head = head.SHA

	tags, err := semverTags(ctx, api, o.Repo)
	if err != nil {
		return nil, err
	}
	if len(tags) > 0 {
		p.Latest = tags[len(tags)-1]
	}
	if err := p.readCommits(ctx, api); err != nil {
		return nil, err
	}
	p.Suggested = NextTag(p.Latest, p.Commits)
	p.Tag = strings.TrimSpace(o.Tag)
	if p.Tag == "" {
		p.Tag = p.Suggested
	}

	p.Checks = append(p.Checks, tagCheck(p.Tag, p.Latest, tags), p.unreleasedCheck())
	ci, err := ciCheck(ctx, api, o.Repo, p.Head)
	if err != nil {
		return nil, err
	}
	p.Checks = append(p.Checks, ci)
	if p.Workflow, err = shipWorkflow(ctx, api, o.Repo); err != nil {
		return nil, err
	}
	if p.Workflow == "" {
		p.Checks = append(p.Checks, Check{Name: CheckWorkflow, Detail: "no workflow calls jflowers/ship with a tag input"})
		return p, nil
	}
	p.Checks = append(p.Checks, Check{Name: CheckWorkflow, OK: true, Detail: p.Workflow})
	running, err := runningCheck(ctx, api, o.Repo, p.Workflow)
	if err != nil {
		return nil, err
	}
	p.Checks = append(p.Checks, running)
	return p, nil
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

// readCommits lists the commits since Latest (all of Branch's newest
// when there's no tag yet), newest first.
func (p *Plan) readCommits(ctx context.Context, api API) error {
	type ghCommit struct {
		SHA    string `json:"sha"`
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	var list []ghCommit
	if p.Latest == "" {
		if err := api.REST(ctx, fmt.Sprintf("repos/%s/commits?sha=%s&per_page=100", p.Repo, url.QueryEscape(p.Branch)), &list); err != nil {
			return fmt.Errorf("read %s's commits: %w", p.Repo, err)
		}
		p.Ahead = len(list)
	} else {
		var cmp struct {
			AheadBy int        `json:"ahead_by"`
			Commits []ghCommit `json:"commits"` // oldest first
		}
		spec := url.PathEscape(p.Latest) + "..." + p.Head
		if err := api.REST(ctx, "repos/"+p.Repo+"/compare/"+spec, &cmp); err != nil {
			return fmt.Errorf("compare %s with %s: %w", p.Latest, p.Branch, err)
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

package releases

// Cutting a release (#549, slice 1 of #548): Plan reads what a release
// of a repo would be and checks it the way `gh ship release` does; Cut
// checks again, then runs the repo's release workflow. The release
// itself is ship's: its preflight checks once more inside the workflow.

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/mod/semver"
	"gopkg.in/yaml.v3"
)

// Check names, in the order a Plan lists them.
const (
	CheckTag        = "tag"        // semver, new, newer than the latest
	CheckUnreleased = "unreleased" // commits since the latest tag
	CheckCI         = "ci"         // no check run failed on HEAD
	CheckWorkflow   = "workflow"   // a workflow that calls ship with a tag input
	CheckRunning    = "running"    // no release run queued or in progress
)

// ErrRefused is the error Cut wraps when a release mayn't happen: a
// failed check, a moved branch, no tag or head.
var ErrRefused = errors.New("release refused")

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

// ciCheck fails when a check run on sha failed, timed out or was
// cancelled, except a macOS job GitHub cancelled before any runner took
// it (hosted macOS capacity ran short; it never ran).
func ciCheck(ctx context.Context, api API, repo, sha string) (Check, error) {
	var runs struct {
		CheckRuns []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
		} `json:"check_runs"`
	}
	if err := api.REST(ctx, fmt.Sprintf("repos/%s/commits/%s/check-runs?per_page=100", repo, sha), &runs); err != nil {
		return Check{}, fmt.Errorf("read %s's checks: %w", repo, err)
	}
	var failed, skipped []string
	for _, r := range runs.CheckRuns {
		switch r.Conclusion {
		case "failure", "timed_out":
			failed = append(failed, r.Name)
		case "cancelled":
			unacquired, err := unacquiredMacOS(ctx, api, repo, r.ID)
			if err != nil {
				return Check{}, err
			}
			if unacquired {
				skipped = append(skipped, r.Name)
			} else {
				failed = append(failed, r.Name)
			}
		}
	}
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	if len(failed) > 0 {
		return Check{Name: CheckCI, Detail: "failed on " + short + ": " + strings.Join(failed, ", ")}, nil
	}
	detail := "nothing failed on " + short
	if len(skipped) > 0 {
		detail += " (never got a macOS runner: " + strings.Join(skipped, ", ") + ")"
	}
	return Check{Name: CheckCI, OK: true, Detail: detail}, nil
}

// unacquiredMacOS says an Actions job never got a hosted macOS runner: no
// runner, no steps, a macos label.
func unacquiredMacOS(ctx context.Context, api API, repo string, id int64) (bool, error) {
	var job struct {
		RunnerName string     `json:"runner_name"`
		Steps      []struct{} `json:"steps"`
		Labels     []string   `json:"labels"`
	}
	if err := api.REST(ctx, fmt.Sprintf("repos/%s/actions/jobs/%d", repo, id), &job); err != nil {
		if notFound(err) {
			return false, nil // not an Actions job: a cancelled check counts
		}
		return false, fmt.Errorf("read %s's job %d: %w", repo, id, err)
	}
	if job.RunnerName != "" || len(job.Steps) > 0 {
		return false, nil
	}
	for _, l := range job.Labels {
		if strings.HasPrefix(l, "macos") {
			return true, nil
		}
	}
	return false, nil
}

// shipWorkflow is the repo's release workflow the way `gh ship` finds it:
// the first .github/workflows file, by name, with a workflow_dispatch tag
// input and a job that uses jflowers/ship. "" when there's none.
func shipWorkflow(ctx context.Context, api API, repo string) (string, error) {
	var files []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := api.REST(ctx, "repos/"+repo+"/contents/.github/workflows", &files); err != nil {
		if notFound(err) {
			return "", nil
		}
		return "", fmt.Errorf("list %s's workflows: %w", repo, err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	for _, f := range files {
		if f.Type != "file" || (!strings.HasSuffix(f.Name, ".yml") && !strings.HasSuffix(f.Name, ".yaml")) {
			continue
		}
		var file struct {
			Content string `json:"content"`
		}
		if err := api.REST(ctx, "repos/"+repo+"/contents/.github/workflows/"+url.PathEscape(f.Name), &file); err != nil {
			return "", fmt.Errorf("read %s's %s: %w", repo, f.Name, err)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
		if err != nil {
			return "", fmt.Errorf("decode %s's %s: %w", repo, f.Name, err)
		}
		if callsShipWithTag(raw) {
			return f.Name, nil
		}
	}
	return "", nil
}

// callsShipWithTag says a workflow has a workflow_dispatch tag input and
// a job that uses a jflowers/ship reusable workflow.
func callsShipWithTag(raw []byte) bool {
	var wf struct {
		On struct {
			WorkflowDispatch struct {
				Inputs map[string]any `yaml:"inputs"`
			} `yaml:"workflow_dispatch"`
		} `yaml:"on"`
		Jobs map[string]struct {
			Uses string `yaml:"uses"`
		} `yaml:"jobs"`
	}
	if yaml.Unmarshal(raw, &wf) != nil {
		return false // `on: push` and the like don't decode into the struct
	}
	if _, ok := wf.On.WorkflowDispatch.Inputs["tag"]; !ok {
		return false
	}
	for _, j := range wf.Jobs {
		if strings.HasPrefix(j.Uses, "jflowers/ship/") {
			return true
		}
	}
	return false
}

// activeRun is the run states that haven't finished.
var activeRun = map[string]bool{"queued": true, "in_progress": true, "waiting": true, "pending": true, "requested": true}

func runningCheck(ctx context.Context, api API, repo, wf string) (Check, error) {
	var runs struct {
		WorkflowRuns []struct {
			DisplayTitle string `json:"display_title"`
			Status       string `json:"status"`
			HTMLURL      string `json:"html_url"`
		} `json:"workflow_runs"`
	}
	if err := api.REST(ctx, "repos/"+repo+"/actions/workflows/"+url.PathEscape(wf)+"/runs?per_page=10", &runs); err != nil {
		return Check{}, fmt.Errorf("read %s's %s runs: %w", repo, wf, err)
	}
	for _, r := range runs.WorkflowRuns {
		if activeRun[r.Status] {
			return Check{Name: CheckRunning, Detail: fmt.Sprintf("%s is %s: %s", r.DisplayTitle, r.Status, r.HTMLURL)}, nil
		}
	}
	return Check{Name: CheckRunning, OK: true, Detail: "no release run going"}, nil
}

// Dispatcher is the GitHub calls Cut makes (*gh.Client).
type Dispatcher interface {
	API
	PostFields(ctx context.Context, path string, fields map[string]string, out any) error
}

// CutOptions says which release to cut. Head is the commit the go-ahead
// was for: Cut refuses when the branch moved since.
type CutOptions struct {
	Repo string
	Tag  string
	Head string
	Now  func() time.Time // zero means time.Now
	// Poll is how long Cut waits between looks for the run it started,
	// Tries how many looks; zero means 3s and 10.
	Poll  time.Duration
	Tries int
}

// CutResult is a dispatched release.
type CutResult struct {
	Plan *Plan
	// RunURL is the run the dispatch started, "" when none showed up in
	// time (WorkflowURL lists the runs).
	RunURL      string
	WorkflowURL string
}

// Cut plans the release again, refuses unless every check passes and the
// branch is still at o.Head, then runs the release workflow with the tag
// on the default branch and looks for the run it started.
func Cut(ctx context.Context, api Dispatcher, o CutOptions) (*CutResult, error) {
	if strings.TrimSpace(o.Tag) == "" {
		return nil, fmt.Errorf("%w: cut %s: no tag", ErrRefused, o.Repo)
	}
	if strings.TrimSpace(o.Head) == "" {
		return nil, fmt.Errorf("%w: cut %s: no head commit: plan the release first", ErrRefused, o.Repo)
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Poll <= 0 {
		o.Poll = 3 * time.Second
	}
	if o.Tries <= 0 {
		o.Tries = 10
	}
	p, err := NewPlan(ctx, api, PlanOptions{Repo: o.Repo, Tag: o.Tag})
	if err != nil {
		return nil, err
	}
	if p.Head != o.Head {
		return nil, fmt.Errorf("%w: cut %s %s: %s moved from %.7s to %.7s since the plan; plan it again", ErrRefused, o.Repo, o.Tag, p.Branch, o.Head, p.Head)
	}
	if !p.Ready() {
		return nil, fmt.Errorf("%w: cut %s %s: %s", ErrRefused, o.Repo, o.Tag, strings.Join(p.Failed(), "; "))
	}
	since := o.Now().Add(-10 * time.Second) // GitHub's clock and ours
	path := "repos/" + o.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow) + "/dispatches"
	if err := api.PostFields(ctx, path, map[string]string{"ref": p.Branch, "inputs[tag]": p.Tag}, nil); err != nil {
		return nil, fmt.Errorf("run %s's %s for %s: %w", o.Repo, p.Workflow, p.Tag, err)
	}
	res := &CutResult{Plan: p, WorkflowURL: "https://github.com/" + o.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow)}
	res.RunURL = findRun(ctx, api, p, since, o.Poll, o.Tries)
	return res, nil
}

// findRun looks for the workflow_dispatch run of p's workflow on p.Head
// created since since, tries times, poll apart. "" when none shows up or
// ctx ends.
func findRun(ctx context.Context, api API, p *Plan, since time.Time, poll time.Duration, tries int) string {
	path := "repos/" + p.Repo + "/actions/workflows/" + url.PathEscape(p.Workflow) + "/runs?event=workflow_dispatch&per_page=5"
	for i := 0; i < tries; i++ {
		var runs struct {
			WorkflowRuns []struct {
				HeadSHA   string    `json:"head_sha"`
				HTMLURL   string    `json:"html_url"`
				CreatedAt time.Time `json:"created_at"`
			} `json:"workflow_runs"`
		}
		if api.REST(ctx, path, &runs) == nil {
			for _, r := range runs.WorkflowRuns {
				if r.HeadSHA == p.Head && !r.CreatedAt.Before(since) {
					return r.HTMLURL
				}
			}
		}
		if i == tries-1 {
			break
		}
		t := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return ""
		case <-t.C:
		}
	}
	return ""
}

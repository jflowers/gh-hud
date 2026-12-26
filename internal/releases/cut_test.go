package releases

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeGitHub is fakeAPI plus the writes Cut makes; a POST may add
// responses (the run a dispatch starts). posts lists the POSTs; writes
// lists every write, POST, PATCH and DELETE, in order.
type fakeGitHub struct {
	*fakeAPI
	mu       sync.Mutex
	posts    []string
	writes   []string
	postErr  error
	writeErr map[string]error // by "METHOD path"
	onPost   func()
}

func (f *fakeGitHub) write(method, path string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes = append(f.writes, method+" "+path)
	return f.writeErr[method+" "+path]
}

func (f *fakeGitHub) PostFields(_ context.Context, path string, fields map[string]string, _ any) error {
	if err := f.write("POST", path); err != nil {
		return err
	}
	f.mu.Lock()
	b, _ := json.Marshal(fields)
	f.posts = append(f.posts, path+" "+string(b))
	f.mu.Unlock()
	if f.postErr != nil {
		return f.postErr
	}
	if f.onPost != nil {
		f.onPost()
	}
	return nil
}

func (f *fakeGitHub) ForceRef(_ context.Context, repo, branch, sha string) error {
	return f.write("PATCH", "repos/"+repo+"/git/refs/heads/"+branch+" sha="+sha)
}

func (f *fakeGitHub) Delete(_ context.Context, path string) error {
	return f.write("DELETE", path)
}

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

const releaseYML = `name: Release
on:
  workflow_dispatch:
    inputs:
      tag: { required: true, type: string }
jobs:
  release:
    uses: jflowers/ship/.github/workflows/go-release.yml@abc # v0.13.0
`

const ciYML = `name: CI
on: [push, pull_request]
jobs:
  test: { runs-on: ubuntu-latest, steps: [{ run: make test }] }
`

const head = "1111111aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// releasable is a repo that may release: v1.2.3 then a feat and a fix,
// green CI, a ship release workflow and no run going.
func releasable() *fakeGitHub {
	return &fakeGitHub{fakeAPI: &fakeAPI{resp: map[string]string{
		"repos/acme/tool":                          `{"default_branch": "main"}`,
		"repos/acme/tool/commits/main":             `{"sha": "` + head + `"}`,
		"repos/acme/tool/git/matching-refs/tags/v": `[{"ref": "refs/tags/v1.2.3"}, {"ref": "refs/tags/v1.10.0-rc.1"}, {"ref": "refs/tags/v1.2.10"}, {"ref": "refs/tags/vnext"}]`,
		"repos/acme/tool/compare/v1.10.0-rc.1..." + head: `{"ahead_by": 2, "commits": [
			{"sha": "a1", "commit": {"message": "fix(cli): exit 1 on bad flags"}},
			{"sha": "a2", "commit": {"message": "feat: --json output\n\nbody"}}]}`,
		"repos/acme/tool/commits/" + head + "/check-runs?per_page=100": `{"check_runs": [
			{"id": 1, "name": "test", "conclusion": "success"},
			{"id": 2, "name": "build (macos-14)", "conclusion": "cancelled"}]}`,
		"repos/acme/tool/actions/jobs/2":                                 `{"runner_name": "", "steps": [], "labels": ["macos-14"]}`,
		"repos/acme/tool/contents/.github/workflows":                     `[{"name": "ci.yml", "type": "file"}, {"name": "release.yml", "type": "file"}, {"name": "README.md", "type": "file"}]`,
		"repos/acme/tool/contents/.github/workflows/ci.yml":              `{"content": "` + b64(ciYML) + `"}`,
		"repos/acme/tool/contents/.github/workflows/release.yml":         `{"content": "` + b64(releaseYML) + `"}`,
		"repos/acme/tool/actions/workflows/release.yml/runs?per_page=10": `{"workflow_runs": [{"display_title": "Release v1.2.3", "status": "completed"}]}`,
	}}}
}

func checkOf(p *Plan, name string) Check {
	for _, c := range p.Checks {
		if c.Name == name {
			return c
		}
	}
	return Check{Name: name, Detail: "missing"}
}

func TestNewPlan_ReadyRelease(t *testing.T) {
	f := releasable()
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if err != nil {
		t.Fatal(err)
	}
	// v1.10.0-rc.1 sorts above v1.2.10 by semver, not by string.
	if p.Latest != "v1.10.0-rc.1" || p.Branch != "main" || p.Head != head || p.Workflow != "release.yml" || p.Ahead != 2 {
		t.Errorf("plan = latest %q branch %q head %q workflow %q ahead %d", p.Latest, p.Branch, p.Head, p.Workflow, p.Ahead)
	}
	// After a prerelease, the release itself.
	if p.Suggested != "v1.10.0" || p.Tag != "v1.10.0" {
		t.Errorf("suggested %q tag %q, want v1.10.0", p.Suggested, p.Tag)
	}
	if len(p.Commits) != 2 || p.Commits[0].SHA != "a2" || p.Commits[0].Type != "feat" || p.Commits[0].Subject != "feat: --json output" || p.Commits[1].Type != "fix" {
		t.Errorf("commits (newest first) = %+v", p.Commits)
	}
	if !p.Ready() {
		t.Fatalf("not ready: %v", p.Failed())
	}
	if c := checkOf(p, CheckCI); c.Detail != "every check passed on 1111111 (never got a macOS runner: build (macos-14))" {
		t.Errorf("ci detail = %q", c.Detail)
	}
	var names []string
	for _, c := range p.Checks {
		names = append(names, c.Name)
	}
	if got := strings.Join(names, ","); got != "tag,unreleased,ci,workflow,running" {
		t.Errorf("checks = %s", got)
	}
}

func TestNewPlan_FailedChecks(t *testing.T) {
	cases := []struct {
		name  string
		tag   string
		edit  func(f *fakeGitHub)
		check string
		want  string
	}{
		{"not semver", "1.3.0", nil, CheckTag, "isn't a semver tag"},
		{"exists", "v1.2.10", nil, CheckTag, "already exists"},
		{"older", "v1.2.11", nil, CheckTag, "isn't newer than v1.10.0-rc.1"},
		{"no commits", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/compare/v1.10.0-rc.1..."+head] = `{"ahead_by": 0, "commits": []}`
		}, CheckUnreleased, "no commits since v1.10.0-rc.1"},
		{"ci failed", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/"+head+"/check-runs?per_page=100"] = `{"check_runs": [
				{"id": 1, "name": "test", "conclusion": "failure"},
				{"id": 3, "name": "lint", "conclusion": "timed_out"}]}`
		}, CheckCI, "1111111: check runs failed: test, lint"},
		{"cancelled while running", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/actions/jobs/2"] = `{"runner_name": "GitHub Actions 3", "steps": [{}], "labels": ["macos-14"]}`
		}, CheckCI, "1111111: check runs failed: build (macos-14)"},
		// Either sign of a runner means the job started: a cancel then is
		// a failure, not GitHub running short of macOS runners (#590).
		{"cancelled after a runner took it, before a step", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/actions/jobs/2"] = `{"runner_name": "GitHub Actions 3", "steps": [], "labels": ["macos-14"]}`
		}, CheckCI, "1111111: check runs failed: build (macos-14)"},
		{"cancelled with steps and no runner name", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/actions/jobs/2"] = `{"runner_name": "", "steps": [{}], "labels": ["macos-14"]}`
		}, CheckCI, "1111111: check runs failed: build (macos-14)"},
		{"cancelled linux job", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/actions/jobs/2"] = `{"runner_name": "", "steps": [], "labels": ["ubuntu-latest"]}`
		}, CheckCI, "build (macos-14)"},
		{"ci queued and running", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/"+head+"/check-runs?per_page=100"] = `{"check_runs": [
				{"id": 1, "name": "test", "status": "queued", "conclusion": null},
				{"id": 3, "name": "lint", "status": "in_progress", "conclusion": null},
				{"id": 4, "name": "vet", "status": "completed", "conclusion": "success"}]}`
		}, CheckCI, "1111111: check runs not finished: test, lint"},
		{"ci failed and running", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/"+head+"/check-runs?per_page=100"] = `{"check_runs": [
				{"id": 1, "name": "test", "status": "completed", "conclusion": "failure"},
				{"id": 3, "name": "lint", "status": "waiting", "conclusion": null}]}`
		}, CheckCI, "1111111: check runs failed: test; check runs not finished: lint"},
		{"no check runs", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/"+head+"/check-runs?per_page=100"] = `{"check_runs": []}`
		}, CheckCI, "1111111: no check runs"},
		{"no ship workflow", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/contents/.github/workflows"] = `[{"name": "ci.yml", "type": "file"}]`
		}, CheckWorkflow, "no workflow calls jflowers/ship"},
		{"run going", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/actions/workflows/release.yml/runs?per_page=10"] = `{"workflow_runs": [{"display_title": "Release v1.10.0", "status": "in_progress", "html_url": "https://x/runs/9"}]}`
		}, CheckRunning, "Release v1.10.0 is in_progress"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := releasable()
			if c.edit != nil {
				c.edit(f)
			}
			p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool", Tag: c.tag})
			if err != nil {
				t.Fatal(err)
			}
			if p.Ready() {
				t.Fatalf("ready, want %s to fail", c.check)
			}
			got := checkOf(p, c.check)
			if got.OK || !strings.Contains(got.Detail, c.want) {
				t.Errorf("%s = %+v, want failed with %q", c.check, got, c.want)
			}
			if len(p.Failed()) != 1 {
				t.Errorf("failed = %v, want only %s", p.Failed(), c.check)
			}
		})
	}
}

// Missing an active state would let a second release start beside one that
// is only waiting for a runner or an approval.
func TestRunStateActive(t *testing.T) {
	for state, want := range map[string]bool{
		"queued": true, "in_progress": true, "waiting": true, "pending": true, "requested": true,
		"completed": false, "": false,
	} {
		if got := runStateActive(state); got != want {
			t.Errorf("runStateActive(%q) = %v, want %v", state, got, want)
		}
	}
}

// TestReleaseBranch: the branch is ship/release/<tag>, capped at GitHub's
// ref-name limit (#812): a tag that fits the limit exactly is taken, and
// one byte more is refused. The byte counts are literal on purpose —
// deriving them from maxRefName would move the boundary with the constant
// and hide an off-by-one.
func TestReleaseBranch(t *testing.T) {
	// "v2.0.0-" is 7 bytes: 235 more make the tag 242, and with the
	// 13-byte ship/release/ prefix the branch 255, the limit exactly.
	fits := "v2.0.0-" + strings.Repeat("a", 235)
	if len(fits) != 242 {
		t.Fatalf("the fitting tag is %d bytes, want 242", len(fits))
	}
	cases := []struct {
		tag     string
		want    string
		wantErr string
	}{
		{"v1.10.0", "ship/release/v1.10.0", ""},
		{fits, "ship/release/" + fits, ""},
		{fits + "a", "", "the ship/release branch would be 256 bytes, over GitHub's 255-byte ref-name limit"},
	}
	for _, c := range cases {
		got, err := ReleaseBranch(c.tag)
		if c.wantErr == "" {
			if err != nil || got != c.want {
				t.Errorf("ReleaseBranch(%d bytes) = %q, %v; want %q, no error", len(c.tag), got, err, c.want)
			}
			continue
		}
		if err == nil || got != "" || err.Error() != c.wantErr {
			t.Errorf("ReleaseBranch(%d bytes) = %q, %v; want the error %q and no branch", len(c.tag), got, err, c.wantErr)
		}
	}
}

// TestDropBranch_EscapesAdversarialBranchNames: semver validation keeps a
// tag with slashes from reaching dropBranch today; this is the backstop for
// the day it doesn't (release-cut-FR-001 and -FR-002 of
// escape-deferred-delete-ref). The tag's dot-segments can't become path
// segments of the DELETE, a branch without the ship/release/ prefix escapes
// whole (design D1's fallback), and a valid tag deletes the same ref as
// before.
func TestDropBranch_EscapesAdversarialBranchNames(t *testing.T) {
	cases := []struct {
		name   string
		branch string
		want   string
	}{
		// /../../ in the tag can't climb out of heads/ into another ref.
		{"traversal tag after the prefix", "ship/release/v1.0.0/../../other",
			"DELETE repos/acme/tool/git/refs/heads/ship/release/v1.0.0%2F..%2F..%2Fother"},
		// A caller bypassing ReleaseBranch gets no literal prefix and is
		// escaped whole.
		{"branch without the prefix escapes whole", "feature/x/../y",
			"DELETE repos/acme/tool/git/refs/heads/feature%2Fx%2F..%2Fy"},
		// Every valid tag escapes to itself: the DELETE gh always took.
		{"valid tag unchanged", "ship/release/v1.10.0",
			"DELETE repos/acme/tool/git/refs/heads/ship/release/v1.10.0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeGitHub{fakeAPI: &fakeAPI{}}
			if got := dropBranch(t.Context(), f, "acme/tool", c.branch); got != "" {
				t.Errorf("dropBranch(%q) = %q, want the branch deleted", c.branch, got)
			}
			if len(f.writes) != 1 || f.writes[0] != c.want {
				t.Errorf("writes = %q, want [%q]", f.writes, c.want)
			}
		})
	}
}

func TestNewPlan_FirstRelease(t *testing.T) {
	f := releasable()
	f.resp["repos/acme/tool/git/matching-refs/tags/v"] = `[]`
	f.resp["repos/acme/tool/commits?sha=main&per_page=100"] = `[{"sha": "c1", "commit": {"message": "feat!: first"}}]`
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Latest != "" || p.Tag != "v0.1.0" || p.Ahead != 1 || !p.Ready() {
		t.Errorf("latest %q tag %q ahead %d ready %v (%v)", p.Latest, p.Tag, p.Ahead, p.Ready(), p.Failed())
	}
	if c := checkOf(p, CheckUnreleased); c.Detail != "the first release" {
		t.Errorf("unreleased = %+v", c)
	}
}

// TestNewPlan_Errors drives every GitHub read NewPlan makes through
// fakeAPI's error seams: a hard error from errs, a soft 404 from a
// missing resp entry. The two 404s GitHub answers where that's ordinary
// (no .github/workflows directory, a cancelled check that isn't an
// Actions job) are tolerated, so those cases name the check the plan
// fails instead of an error.
func TestNewPlan_Errors(t *testing.T) {
	boom2, boom5 := errors.New("HTTP 502"), errors.New("HTTP 500")
	cases := []struct {
		name    string
		repo    string // "" means acme/tool
		edit    func(f *fakeGitHub)
		wantErr string // "" means the read is tolerated, not failed
		want    string // the one failed check a tolerated read yields
	}{
		{"bad repo name", "acme/tool/../x", nil, "isn't owner/repo", ""},
		{"repo read", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool": boom2}
		}, "read acme/tool: HTTP 502", ""},
		{"head read", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool/commits/main": boom2}
		}, "read acme/tool's main: HTTP 502", ""},
		// The head goes into the compare and check-runs paths unescaped, so
		// anything but a full SHA stops the plan before it reaches either.
		{"head isn't a SHA: a path", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/main"] = `{"sha": "../../x"}`
		}, `read acme/tool's main: "../../x" isn't a commit SHA`, ""},
		{"head isn't a SHA: short", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/main"] = `{"sha": "1111111"}`
		}, `"1111111" isn't a commit SHA`, ""},
		{"head isn't a SHA: upper case", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/main"] = `{"sha": "` + strings.ToUpper(head) + `"}`
		}, "isn't a commit SHA", ""},
		{"head isn't a SHA: none", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/main"] = `{}`
		}, `"" isn't a commit SHA`, ""},
		{"tag read", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool/git/matching-refs/tags/v": boom2}
		}, "read acme/tool's tags: HTTP 502", ""},
		{"commit read before the first tag", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/git/matching-refs/tags/v"] = `[]`
			f.errs = map[string]error{"repos/acme/tool/commits?sha=main&per_page=100": boom2}
		}, "read acme/tool's commits: HTTP 502", ""},
		{"compare read", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool/compare/v1.10.0-rc.1..." + head: boom2}
		}, "compare v1.10.0-rc.1 with main: HTTP 502", ""},
		{"check read", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool/commits/" + head + "/check-runs?per_page=100": boom2}
		}, "read acme/tool's checks: HTTP 502", ""},
		{"job read", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool/actions/jobs/2": boom5}
		}, "read acme/tool's job 2: HTTP 500", ""},
		{"workflow listing", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool/contents/.github/workflows": boom5}
		}, "list acme/tool's workflows: HTTP 500", ""},
		{"workflow file read", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool/contents/.github/workflows/ci.yml": boom5}
		}, "read acme/tool's ci.yml: HTTP 500", ""},
		{"workflow file decode", "", func(f *fakeGitHub) {
			f.resp["repos/acme/tool/contents/.github/workflows/ci.yml"] = `{"content": "!!!not base64!!!"}`
		}, "decode acme/tool's ci.yml", ""},
		{"run history read", "", func(f *fakeGitHub) {
			f.errs = map[string]error{"repos/acme/tool/actions/workflows/release.yml/runs?per_page=10": boom5}
		}, "read acme/tool's release.yml runs: HTTP 500", ""},
		{"no workflows directory", "", func(f *fakeGitHub) {
			delete(f.resp, "repos/acme/tool/contents/.github/workflows")
		}, "", "no workflow calls jflowers/ship"},
		{"cancelled check that isn't an Actions job", "", func(f *fakeGitHub) {
			delete(f.resp, "repos/acme/tool/actions/jobs/2")
		}, "", "1111111: check runs failed: build (macos-14)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := releasable()
			if c.edit != nil {
				c.edit(f)
			}
			repo := c.repo
			if repo == "" {
				repo = "acme/tool"
			}
			p, err := NewPlan(t.Context(), f, PlanOptions{Repo: repo})
			if c.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("NewPlan(%s) = %v, want an error naming %q", repo, err, c.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NewPlan(%s) = %v, want the 404 tolerated", repo, err)
			}
			if p.Ready() || len(p.Failed()) != 1 || !strings.Contains(p.Failed()[0], c.want) {
				t.Errorf("failed checks = %v, want exactly one naming %q", p.Failed(), c.want)
			}
		})
	}
}

func TestParseCommit(t *testing.T) {
	cases := []struct {
		msg      string
		typ      string
		breaking bool
	}{
		{"feat: x", "feat", false},
		{"Fix(scope): x", "fix", false},
		{"refactor(api)!: x", "refactor", true},
		{"chore: x\n\nBREAKING CHANGE: the flag is gone", "chore", true},
		{"docs: x\n\nBREAKING-CHANGE: y", "docs", true},
		{"Merge pull request #5 from a/b", "", false},
		{"feat:", "", false},
		{"update: mentions BREAKING CHANGE: inline", "update", false},
	}
	for _, c := range cases {
		got := ParseCommit("s", c.msg)
		if got.Type != c.typ || got.Breaking != c.breaking {
			t.Errorf("ParseCommit(%q) = type %q breaking %v, want %q %v", c.msg, got.Type, got.Breaking, c.typ, c.breaking)
		}
	}
}

func TestNextTag(t *testing.T) {
	feat := Commit{Type: "feat"}
	fix := Commit{Type: "fix"}
	brk := Commit{Type: "fix", Breaking: true}
	cases := []struct {
		latest  string
		commits []Commit
		want    string
	}{
		{"", nil, "v0.1.0"},
		{"v1.2.3", []Commit{fix}, "v1.2.4"},
		{"v1.2.3", []Commit{{}}, "v1.2.4"},
		{"v1.2.3", []Commit{fix, feat}, "v1.3.0"},
		{"v1.2.3", []Commit{feat, brk}, "v2.0.0"},
		{"v0.8.0", []Commit{brk}, "v0.9.0"},
		{"v0.8.0", []Commit{feat}, "v0.9.0"},
		{"v0.8.0", []Commit{fix}, "v0.8.1"},
		{"v2.0.0-rc.2", []Commit{feat}, "v2.0.0"},
		{"v10.20.30", []Commit{fix}, "v10.20.31"},
	}
	for _, c := range cases {
		if got := NextTag(c.latest, c.commits); got != c.want {
			t.Errorf("NextTag(%q, %v) = %q, want %q", c.latest, c.commits, got, c.want)
		}
	}
}

func TestCut_Dispatches(t *testing.T) {
	f := releasable()
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	f.resp[runs] = `{"workflow_runs": [{"head_sha": "` + head + `", "html_url": "https://x/runs/old", "created_at": "2026-12-19T12:00:00Z"}]}`
	f.onPost = func() {
		f.fakeAPI.mu.Lock()
		f.resp[runs] = `{"workflow_runs": [
			{"head_sha": "` + head + `", "html_url": "https://x/runs/new", "created_at": "2026-12-20T11:59:55Z"},
			{"head_sha": "` + head + `", "html_url": "https://x/runs/old", "created_at": "2026-12-19T12:00:00Z"}]}`
		f.fakeAPI.mu.Unlock()
	}
	res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Now: func() time.Time { return now }, Poll: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	want := `repos/acme/tool/actions/workflows/release.yml/dispatches {"inputs[tag]":"v1.10.0","ref":"main"}`
	if len(f.posts) != 1 || f.posts[0] != want {
		t.Errorf("posts = %q, want %q", f.posts, want)
	}
	if res.RunURL != "https://x/runs/new" || res.WorkflowURL != "https://github.com/acme/tool/actions/workflows/release.yml" || res.Plan.Tag != "v1.10.0" {
		t.Errorf("result = %+v", res)
	}
}

// TestCut_SkipsOtherRuns: a dispatched run on another commit, or one from
// before the cut, isn't the run it started, wherever it's listed (#588).
func TestCut_SkipsOtherRuns(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	const (
		otherHead = `{"head_sha": "2222222bbbb", "html_url": "https://x/runs/other", "created_at": "2026-12-20T12:00:01Z"}`
		tooOld    = `{"head_sha": "` + head + `", "html_url": "https://x/runs/old", "created_at": "2026-12-20T11:59:49Z"}`
		started   = `{"head_sha": "` + head + `", "html_url": "https://x/runs/new", "created_at": "2026-12-20T12:00:01Z"}`
	)
	for _, c := range []struct{ name, list, want string }{
		{"only another commit's", otherHead, ""},
		{"only one from before the cut", tooOld, ""},
		{"both listed before the one it started", otherHead + "," + tooOld + "," + started, "https://x/runs/new"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := releasable()
			f.resp[runs] = `{"workflow_runs": [` + c.list + `]}`
			res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head,
				Now: func() time.Time { return now }, Poll: time.Millisecond, Tries: 1})
			if err != nil || res.RunURL != c.want {
				t.Errorf("run = %+v, %v; want %q", res, err, c.want)
			}
		})
	}
}

func TestCut_NoRunShowsUp(t *testing.T) {
	f := releasable()
	res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Poll: time.Millisecond, Tries: 2})
	if err != nil {
		t.Fatal(err)
	}
	if res.RunURL != "" || len(f.posts) != 1 {
		t.Errorf("run %q posts %v: want dispatched with no run found", res.RunURL, f.posts)
	}
	if n := f.calls["repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"]; n != 2 {
		t.Errorf("looked %d times, want 2", n)
	}
}

// TestCut_RunLookupErrors: a look that fails isn't "no run yet", and only
// the last look counts.
func TestCut_RunLookupErrors(t *testing.T) {
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	cut := func(t *testing.T, api Dispatcher) *CutResult {
		t.Helper()
		res, err := Cut(t.Context(), api, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Poll: time.Millisecond, Tries: 2})
		if err != nil {
			t.Fatalf("the release was dispatched, so Cut mustn't fail: %v", err)
		}
		return res
	}
	t.Run("every look fails", func(t *testing.T) {
		f := releasable()
		f.errs = map[string]error{runs: errors.New("HTTP 502")}
		res := cut(t, f)
		if res.RunURL != "" || res.RunErr != "HTTP 502" || NoRun(res) != "couldn't read its runs (HTTP 502)" {
			t.Errorf("result = %+v, NoRun %q", res, NoRun(res))
		}
		if len(f.posts) != 1 || f.calls[runs] != 2 {
			t.Errorf("posts %q, %d looks; want one dispatch and 2 looks", f.posts, f.calls[runs])
		}
	})
	t.Run("a later look reads them", func(t *testing.T) {
		f := releasable()
		f.resp[runs] = `{"workflow_runs": []}`
		res := cut(t, &failFirst{fakeGitHub: f, path: runs})
		if res.RunErr != "" || NoRun(res) != "no run showed up yet" {
			t.Errorf("result = %+v, NoRun %q", res, NoRun(res))
		}
	})
}

// failFirst fails the first read of path.
type failFirst struct {
	*fakeGitHub
	path   string
	failed bool
}

func (f *failFirst) REST(ctx context.Context, path string, out any) error {
	if path == f.path && !f.failed {
		f.failed = true
		return errors.New("HTTP 502")
	}
	return f.fakeGitHub.REST(ctx, path, out)
}

// TestCICheck_ReadsEveryPage: a failure past the first 100 check runs
// still blocks the release, and a page that can't be read is an error.
func TestCICheck_ReadsEveryPage(t *testing.T) {
	path := "repos/acme/tool/commits/" + head + "/check-runs?per_page=100"
	full := `{"check_runs": [` + strings.TrimSuffix(strings.Repeat(`{"name": "ok", "conclusion": "success"},`, 100), ",") + `]}`
	page := func(last string) *fakeGitHub {
		f := releasable()
		f.resp[path], f.resp[path+"&page=2"], f.resp[path+"&page=3"] = full, full, last
		return f
	}

	c, err := ciCheck(t.Context(), page(`{"check_runs": [{"name": "late", "conclusion": "failure"}]}`), "acme/tool", head, nil)
	if err != nil || c.OK || !strings.Contains(c.Detail, "late") {
		t.Errorf("failure on page 3: %+v, %v", c, err)
	}
	// Exactly full pages end at an empty one.
	if c, err = ciCheck(t.Context(), page(`{"check_runs": []}`), "acme/tool", head, nil); err != nil || !c.OK {
		t.Errorf("200 passing checks: %+v, %v", c, err)
	}
	f := page("")
	f.errs = map[string]error{path + "&page=3": errors.New("HTTP 502")}
	if c, err = ciCheck(t.Context(), f, "acme/tool", head, nil); err == nil || c.OK {
		t.Errorf("unreadable page 3: %+v, %v; want an error", c, err)
	}
}

func TestCut_Refuses(t *testing.T) {
	cases := []struct {
		name string
		o    CutOptions
		edit func(f *fakeGitHub)
		want string
	}{
		{"commit not in the repo", CutOptions{Tag: "v1.10.0", Head: "2222222bbbb"}, nil, "ci: 2222222 isn't a commit in acme/tool"},
		{"commit not on the branch", CutOptions{Tag: "v1.10.0", Head: "2222222bbbb"}, func(f *fakeGitHub) {
			f.resp["repos/acme/tool/compare/main...2222222bbbb"] = `{"status": "diverged"}`
		}, "ci: 2222222 isn't on main"},
		{"no head", CutOptions{Tag: "v1.10.0"}, nil, "plan the release first"},
		{"no tag", CutOptions{Head: head}, nil, "no tag"},
		{"tag exists", CutOptions{Tag: "v1.2.10", Head: head}, nil, "tag: v1.2.10 already exists"},
		{"ci failed", CutOptions{Tag: "v1.10.0", Head: head}, func(f *fakeGitHub) {
			f.resp["repos/acme/tool/commits/"+head+"/check-runs?per_page=100"] = `{"check_runs": [{"id": 1, "name": "test", "conclusion": "failure"}]}`
		}, "ci: 1111111: check runs failed: test"},
		{"run going", CutOptions{Tag: "v1.10.0", Head: head}, func(f *fakeGitHub) {
			f.resp["repos/acme/tool/actions/workflows/release.yml/runs?per_page=10"] = `{"workflow_runs": [{"display_title": "Release v1.10.0", "status": "queued"}]}`
		}, "running: Release v1.10.0 is queued"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := releasable()
			if c.edit != nil {
				c.edit(f)
			}
			c.o.Repo = "acme/tool"
			if _, err := Cut(t.Context(), f, c.o); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want ErrRefused with %q", err, c.want)
			}
			if len(f.posts) != 0 {
				t.Errorf("dispatched %v despite refusing", f.posts)
			}
		})
	}
}

func TestCut_DispatchFails(t *testing.T) {
	f := releasable()
	f.postErr = errors.New("HTTP 403: Resource not accessible")
	if _, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head}); err == nil || !strings.Contains(err.Error(), "run acme/tool's release.yml for v1.10.0: HTTP 403") {
		t.Errorf("err = %v", err)
	}
}

func TestCallsShipWithTag(t *testing.T) {
	cases := map[string]bool{
		releaseYML: true,
		ciYML:      false,
		"on:\n  workflow_dispatch:\n    inputs:\n      version: {}\njobs:\n  r: { uses: jflowers/ship/.github/workflows/go-release.yml@x }\n": false,
		"on:\n  workflow_dispatch:\n    inputs:\n      tag: {}\njobs:\n  r: { uses: someone/else/.github/workflows/r.yml@x }\n":               false,
		"not: [yaml": false,
	}
	for src, want := range cases {
		if got, _ := callsShipWithTag([]byte(src)); got != want {
			t.Errorf("callsShipWithTag(%q) = %v, want %v", src, got, want)
		}
	}
}

// cancelOnLook ends the cut's context at its first look for the run, and
// that look fails.
type cancelOnLook struct {
	*fakeGitHub
	path   string
	cancel context.CancelFunc
}

func (c *cancelOnLook) REST(ctx context.Context, path string, out any) error {
	if path == c.path {
		c.fakeAPI.mu.Lock()
		if c.calls == nil {
			c.calls = map[string]int{}
		}
		c.calls[path]++
		c.fakeAPI.mu.Unlock()
		c.cancel()
		return errors.New("HTTP 502")
	}
	return c.fakeGitHub.REST(ctx, path, out)
}

// TestCut_RunLookupEndsWithItsContext: a context that ends while Cut waits
// to look again stops the looking at once, with the last look's error;
// the release is dispatched, so Cut still succeeds (#590).
func TestCut_RunLookupEndsWithItsContext(t *testing.T) {
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	f := releasable()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	api := &cancelOnLook{fakeGitHub: f, path: runs, cancel: cancel}
	type result struct {
		res *CutResult
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := Cut(ctx, api, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Poll: time.Hour, Tries: 3})
		done <- result{res, err}
	}()
	select {
	case r := <-done:
		if r.err != nil || r.res.RunURL != "" || r.res.RunErr != "HTTP 502" {
			t.Errorf("result = %+v, %v; want dispatched, no run, the look's error", r.res, r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Cut waited out its poll after its context ended")
	}
	if len(f.posts) != 1 || f.calls[runs] != 1 {
		t.Errorf("posts %q, %d looks; want one dispatch and one look", f.posts, f.calls[runs])
	}
}

// TestCut_RunFoundAfterAFailedLook: a look that fails and a later one
// that finds the run report the run and no error (#590).
func TestCut_RunFoundAfterAFailedLook(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	f := releasable()
	f.resp[runs] = `{"workflow_runs": [{"head_sha": "` + head + `", "html_url": "https://x/runs/new", "created_at": "2026-12-20T12:00:01Z"}]}`
	res, err := Cut(t.Context(), &failFirst{fakeGitHub: f, path: runs}, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head,
		Now: func() time.Time { return now }, Poll: time.Millisecond, Tries: 3})
	if err != nil || res.RunURL != "https://x/runs/new" || res.RunErr != "" {
		t.Errorf("result = %+v, %v; want the run, no error", res, err)
	}
	if f.calls[runs] != 1 { // failFirst answered the first look itself
		t.Errorf("fake looks = %d, want 1 after the failed one", f.calls[runs])
	}
}

// TestCut_DefaultPoll: with no Poll or Tries set, a run on the first look
// is reported without waiting.
func TestCut_DefaultPoll(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	f := releasable()
	f.resp[runs] = `{"workflow_runs": [{"head_sha": "` + head + `", "html_url": "https://x/runs/new", "created_at": "2026-12-20T12:00:01Z"}]}`
	start := time.Now()
	res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Now: func() time.Time { return now }})
	if err != nil || res.RunURL != "https://x/runs/new" {
		t.Errorf("result = %+v, %v", res, err)
	}
	if time.Since(start) > 2*time.Second {
		t.Errorf("took %v: a run on the first look needs no wait", time.Since(start))
	}
}

// TestCut_PlanReadFails: a plan that can't be read is Cut's error, and
// nothing is dispatched.
func TestCut_PlanReadFails(t *testing.T) {
	f := releasable()
	f.errs = map[string]error{"repos/acme/tool/commits/" + head + "/check-runs?per_page=100": errors.New("HTTP 502")}
	res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Poll: time.Millisecond, Tries: 1})
	if res != nil || err == nil || !strings.Contains(err.Error(), "read acme/tool's checks: HTTP 502") || errors.Is(err, ErrRefused) {
		t.Errorf("Cut = %+v, %v; want the read error", res, err)
	}
	if len(f.posts) != 0 {
		t.Errorf("dispatched anyway: %q", f.posts)
	}
}

const gatedReleaseYML = `name: Release
run-name: release ${{ inputs.tag }} ${{ inputs.nonce }}
on:
  workflow_dispatch:
    inputs:
      tag: { required: true, type: string }
      nonce: { required: false, type: string }
jobs:
  release:
    uses: jflowers/ship/.github/workflows/tag-release.yml@abc # v0.14.0
`

// TestCut_SendsANonceAndFindsItsRun: a workflow that declares the nonce
// input gets one, and of two runs dispatched on the commit at the same
// moment, the cut takes the one whose name carries it (#829).
func TestCut_SendsANonceAndFindsItsRun(t *testing.T) {
	f := releasable()
	f.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` + b64(gatedReleaseYML) + `"}`
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	f.resp[runs] = `{"workflow_runs": [
		{"id": 2, "head_sha": "` + head + `", "html_url": "https://x/runs/2", "display_title": "release v1.10.0", "created_at": "2026-12-20T12:00:01Z"},
		{"id": 3, "head_sha": "` + head + `", "html_url": "https://x/runs/3", "display_title": "release v1.10.0 abcdef0123456789", "created_at": "2026-12-20T12:00:01Z"}]}`
	res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Nonce: "abcdef0123456789",
		Now: func() time.Time { return now }, Poll: time.Millisecond, Tries: 1})
	if err != nil {
		t.Fatal(err)
	}
	want := `repos/acme/tool/actions/workflows/release.yml/dispatches {"inputs[nonce]":"abcdef0123456789","inputs[tag]":"v1.10.0","ref":"main"}`
	if len(f.posts) != 1 || f.posts[0] != want {
		t.Errorf("posts = %q, want %q", f.posts, want)
	}
	if res.RunID != 3 || res.RunURL != "https://x/runs/3" || res.Nonce != "abcdef0123456789" {
		t.Errorf("result = run %d %q nonce %q", res.RunID, res.RunURL, res.Nonce)
	}
}

// TestCut_MakesANonce: with none given, a random one: 16 hex digits, new
// each cut.
func TestCut_MakesANonce(t *testing.T) {
	seen := map[string]bool{}
	for range 2 {
		f := releasable()
		f.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` + b64(gatedReleaseYML) + `"}`
		res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Poll: time.Millisecond, Tries: 1})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Nonce) != 16 || strings.Trim(res.Nonce, "0123456789abcdef") != "" || seen[res.Nonce] {
			t.Errorf("nonce = %q", res.Nonce)
		}
		seen[res.Nonce] = true
		if !strings.Contains(f.posts[0], `"inputs[nonce]":"`+res.Nonce+`"`) {
			t.Errorf("post = %q", f.posts[0])
		}
	}
}

// TestCut_NoNonceInputSendsNone: a workflow without the input dispatches
// as before, and the result carries no nonce.
func TestCut_NoNonceInputSendsNone(t *testing.T) {
	f := releasable()
	res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Nonce: "abcdef0123456789", Poll: time.Millisecond, Tries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Nonce != "" || strings.Contains(f.posts[0], "nonce") {
		t.Errorf("nonce %q, post %q", res.Nonce, f.posts[0])
	}
}

func TestTitleHasNonce(t *testing.T) {
	for _, c := range []struct {
		title, nonce string
		want         bool
	}{
		{"release v1.2.0 abc123", "abc123", true},
		{"release v1.2.0 abc1234", "abc123", false},
		{"release v1.2.0", "", false},
		{"", "abc", false},
	} {
		if got := TitleHasNonce(c.title, c.nonce); got != c.want {
			t.Errorf("TitleHasNonce(%q, %q) = %v", c.title, c.nonce, got)
		}
	}
}

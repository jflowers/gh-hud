package fleet

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"github.com/jflowers/gh-hud/internal/gh"
)

// CheckRun is one GitHub check run on a commit.
type CheckRun struct {
	Status     string `json:"status"`     // queued, in_progress, completed
	Conclusion string `json:"conclusion"` // success, failure, skipped, neutral, ...
}

// finished reports whether the check run is done. A run with a
// conclusion is done whatever its status says: GitHub can leave a
// finished run's status at in_progress (2026-12-01, a dotfiles render
// job that concluded success at 23:08 still read in_progress the next
// morning), which held the rollout at "still running" overnight.
func (r CheckRun) finished() bool {
	return r.Status == "completed" || r.Conclusion != ""
}

// checkRunsPayload mirrors `gh api repos/<repo>/commits/<sha>/check-runs`.
type checkRunsPayload struct {
	TotalCount int        `json:"total_count"`
	CheckRuns  []CheckRun `json:"check_runs"`
}

// GH is the GitHub surface the coordinator polls (injectable so tests
// never hit the network).
type GH interface {
	// HeadSHA returns the branch head commit sha.
	HeadSHA(ctx context.Context, repo, branch string) (string, error)
	// CheckRuns lists the commit's check runs.
	CheckRuns(ctx context.Context, repo, sha string) ([]CheckRun, error)
	// Compare lists what changed from base to head (pinonly.go).
	Compare(ctx context.Context, repo, base, head string) (Comparison, error)
	// FileAt returns a file's contents at ref.
	FileAt(ctx context.Context, repo, ref, path string) ([]byte, error)
}

// Comparison is the part of `gh api repos/<repo>/compare/<base>...<head>`
// the pin-only check reads.
type Comparison struct {
	Status    string   // ahead, behind, diverged, identical
	Files     []string // changed paths (renames by their new path)
	Truncated bool     // GitHub listed only part of the files
	// Commits are the range's commits, oldest first (summary.go).
	Commits []Commit
	// Patches are the changed files' diffs, by path ("" for a binary or
	// too-large file), for the rollout's summary.
	Patches map[string]string
}

// Commit is one commit in a rollout's range.
type Commit struct {
	SHA     string `json:"sha"`
	Message string `json:"message"`
}

// Subject is the commit message's first line.
func (c Commit) Subject() string {
	s, _, _ := strings.Cut(c.Message, "\n")
	return strings.TrimSpace(s)
}

// compareFilesCap is how many files GitHub's compare lists at most.
const compareFilesCap = 300

// ghClient talks to GitHub through the gh CLI (reusing its auth).
type ghClient struct{ client *gh.Client }

// NewGHClient returns a GH backed by the gh CLI.
func NewGHClient(client *gh.Client) GH { return ghClient{client: client} }

func (g ghClient) HeadSHA(ctx context.Context, repo, branch string) (string, error) {
	var out struct {
		SHA string `json:"sha"`
	}
	if err := g.client.REST(ctx, fmt.Sprintf("repos/%s/commits/%s", repo, branch), &out); err != nil {
		return "", err
	}
	if out.SHA == "" {
		return "", fmt.Errorf("repos/%s/commits/%s: empty sha", repo, branch)
	}
	return out.SHA, nil
}

func (g ghClient) CheckRuns(ctx context.Context, repo, sha string) ([]CheckRun, error) {
	var p checkRunsPayload
	if err := g.client.REST(ctx, fmt.Sprintf("repos/%s/commits/%s/check-runs", repo, sha), &p); err != nil {
		return nil, err
	}
	return p.CheckRuns, nil
}

func (g ghClient) Compare(ctx context.Context, repo, base, head string) (Comparison, error) {
	var out struct {
		Status string `json:"status"`
		Files  []struct {
			Filename string `json:"filename"`
			Patch    string `json:"patch"`
		} `json:"files"`
		Commits []struct {
			SHA    string `json:"sha"`
			Commit struct {
				Message string `json:"message"`
			} `json:"commit"`
		} `json:"commits"`
	}
	if err := g.client.REST(ctx, fmt.Sprintf("repos/%s/compare/%s...%s", repo, base, head), &out); err != nil {
		return Comparison{}, err
	}
	c := Comparison{Status: out.Status, Truncated: len(out.Files) >= compareFilesCap, Patches: map[string]string{}}
	for _, f := range out.Files {
		c.Files = append(c.Files, f.Filename)
		c.Patches[f.Filename] = f.Patch
	}
	for _, k := range out.Commits {
		c.Commits = append(c.Commits, Commit{SHA: k.SHA, Message: k.Commit.Message})
	}
	return c, nil
}

func (g ghClient) FileAt(ctx context.Context, repo, ref, path string) ([]byte, error) {
	var out struct {
		Encoding string `json:"encoding"`
		Content  string `json:"content"`
	}
	endpoint := fmt.Sprintf("repos/%s/contents/%s?ref=%s", repo, path, url.QueryEscape(ref))
	if err := g.client.REST(ctx, endpoint, &out); err != nil {
		return nil, err
	}
	if out.Encoding != "base64" {
		return nil, fmt.Errorf("%s@%s: content encoding %q", path, shortSHA(ref), out.Encoding)
	}
	return base64.StdEncoding.DecodeString(strings.ReplaceAll(out.Content, "\n", ""))
}

// CIStatus is the target commit's CI gate verdict.
type CIStatus string

const (
	CIUnknown  CIStatus = "unknown"   // check-runs could not be fetched
	CIGreen    CIStatus = "green"     // all completed, all green conclusions
	CIPending  CIStatus = "pending"   // check runs still running (wait)
	CIFailed   CIStatus = "failed"    // a check concluded badly (blocked)
	CINoChecks CIStatus = "no checks" // zero check runs (blocked)
)

// CIResult is a CI gate verdict plus a human summary.
type CIResult struct {
	Status CIStatus
	Detail string
}

// greenConclusions are check-run conclusions treated as passing.
var greenConclusions = map[string]bool{"success": true, "skipped": true, "neutral": true}

// evaluateCheckRuns applies the CI gate: the commit must have at least one
// check run, all completed, every conclusion green (success, skipped,
// neutral). Pending runs wait; any bad conclusion — or zero runs — blocks
// the target.
func evaluateCheckRuns(runs []CheckRun) CIResult {
	if len(runs) == 0 {
		return CIResult{CINoChecks, "no check runs on the target commit"}
	}
	pending := 0
	for _, r := range runs {
		if !r.finished() {
			pending++
		}
	}
	if pending > 0 {
		return CIResult{CIPending, fmt.Sprintf("%d of %d check runs still running", pending, len(runs))}
	}
	for _, r := range runs {
		if !greenConclusions[r.Conclusion] {
			return CIResult{CIFailed, fmt.Sprintf("a check run concluded %q", r.Conclusion)}
		}
	}
	return CIResult{CIGreen, fmt.Sprintf("%d check runs green", len(runs))}
}

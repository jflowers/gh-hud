// Package gh wraps the GitHub CLI (`gh`) for API access, reusing its auth.
package gh

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"

	"github.com/jflowers/gh-hud/internal/nameguard"
)

// Client executes gh commands. The authenticated login is fetched once and
// cached. runFn is one gh invocation — a field so a test can stand a
// canned CLI in its place (client_test.go) without touching PATH; New
// wires the real one.
type Client struct {
	mu    sync.Mutex
	user  string // "" until a lookup succeeds
	runFn func(ctx context.Context, args ...string) ([]byte, error)
}

// New returns a ready-to-use Client with the real gh execution wired.
func New() *Client { return &Client{runFn: run} }

// NewWithRunner returns a Client whose every gh invocation runs over
// run — the seam for a composed account: dispatch runs the
// empty-commit push as its bot account (identity.go's shell wrapper
// around gh), and with this the library stays free of token plumbing
// while its callers keep one Client shape.
func NewWithRunner(run func(ctx context.Context, args ...string) ([]byte, error)) *Client {
	return &Client{runFn: run}
}

// User returns the authenticated GitHub login. Only a login is cached: a
// failed lookup is returned to its caller, and the next call asks again.
// The hub keeps one Client for its whole life, so a cached failure would
// fail every later refresh.
func (c *Client) User(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.user != "" {
		return c.user, nil
	}
	login, err := c.userOnce(ctx)
	if err != nil {
		return "", err
	}
	c.user = login
	return login, nil
}

func (c *Client) userOnce(ctx context.Context) (string, error) {
	out, err := c.runFn(ctx, "api", "user")
	if err != nil {
		return "", err
	}
	var u struct {
		Login string `json:"login"`
	}
	if err := json.Unmarshal(out, &u); err != nil {
		return "", fmt.Errorf("parse gh api user: %w", err)
	}
	if u.Login == "" {
		return "", fmt.Errorf("gh api user: empty login (not authenticated?)")
	}
	return u.Login, nil
}

// graphqlEnvelope is the shape returned by `gh api graphql`.
type graphqlEnvelope struct {
	Data   json.RawMessage `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// Graphql runs a GraphQL query with string, int or []string variables and decodes
// response.data into out.
func (c *Client) Graphql(ctx context.Context, query string, vars map[string]any, out any) error {
	args := []string{"api", "graphql", "-f", "query=" + query}
	for k, v := range vars {
		switch val := v.(type) {
		case string:
			args = append(args, "-f", k+"="+val)
		case int:
			args = append(args, "-F", fmt.Sprintf("%s=%d", k, val))
		case []string:
			for _, s := range val {
				args = append(args, "-f", k+"[]="+s)
			}
		default:
			return fmt.Errorf("unsupported variable type %T for %s", v, k)
		}
	}
	raw, err := c.runFn(ctx, args...)
	if err != nil {
		return err
	}
	var env graphqlEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("parse graphql response: %w", err)
	}
	if len(env.Errors) > 0 {
		msgs := make([]string, len(env.Errors))
		for i, e := range env.Errors {
			msgs[i] = e.Message
		}
		return fmt.Errorf("graphql: %s", strings.Join(msgs, "; "))
	}
	if out != nil {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("parse graphql data: %w", err)
		}
	}
	return nil
}

// ErrSecondaryLimit reports a GitHub secondary rate limit: an HTTP 429
// whose response body carries the secondary-limit message
// (release-planning FR-007). It is the one retryable failure class —
// every other error fails the call outright.
var ErrSecondaryLimit = errors.New("secondary rate limit")

// REST calls a REST endpoint (path may include ?query=params) and decodes
// the JSON body into out.
func (c *Client) REST(ctx context.Context, path string, out any) error {
	raw, err := c.runFn(ctx, "api", path)
	if err != nil {
		// The secondary limit is the walk-back's one retryable failure
		// (release-planning FR-007): the wrap carries the sentinel for
		// errors.Is and names the limit, not a generic timeout. Every
		// other failure passes through as gh spelled it.
		if isSecondaryLimit(err) {
			return fmt.Errorf("%s: %w: %w", path, ErrSecondaryLimit, err)
		}
		return err
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	return nil
}

// isSecondaryLimit says err is GitHub's secondary rate limit: gh api
// folds the HTTP status and the response body's message into the error
// text, so the check is a case-insensitive substring match there.
func isSecondaryLimit(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "429") &&
		strings.Contains(msg, "secondary rate limit")
}

// pathRepo is the "owner/name" a REST path ("repos/owner/name/...")
// addresses.
func pathRepo(path string) (string, bool) {
	rest, ok := strings.CutPrefix(strings.TrimPrefix(path, "/"), "repos/")
	if !ok {
		return "", false
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	return parts[0] + "/" + parts[1], true
}

// Post calls a REST endpoint with POST and no body, ignoring the response.
func (c *Client) Post(ctx context.Context, path string) error {
	_, err := c.runFn(ctx, "api", "-X", "POST", path)
	return err
}

// PostFields calls a REST endpoint with POST and form fields, decoding
// the JSON body into out when it's set. Every value rides as an
// exec argument after -f — a comment body never meets a shell
// (the case actions lean on this, FR-002).
func (c *Client) PostFields(ctx context.Context, path string, fields map[string]string, out any) error {
	// A repo of nameguard.Orgs never gets text naming this tool: a
	// comment body or commit message that does is refused here, the
	// last stop before GitHub.
	if repo, ok := pathRepo(path); ok {
		if err := nameguard.Check(repo, slices.Collect(maps.Values(fields))...); err != nil {
			return fmt.Errorf("post %s: %w", path, err)
		}
	}
	args := make([]string, 0, 4+2*len(fields))
	args = append(args, "api", "-X", "POST", path)
	// Sorted so the call is deterministic: a test's canned paths and a
	// rerun of the same action spell themselves the same way.
	for _, k := range slices.Sorted(maps.Keys(fields)) {
		args = append(args, "-f", k+"="+fields[k])
	}
	raw, err := c.runFn(ctx, args...)
	if err != nil {
		return err
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	return nil
}

// ForceRef moves repo's branch to sha even when that isn't a fast-forward
// (a release cut's ship/release/<tag> branch left from an earlier cut).
// force rides -F, so GitHub gets a boolean, and the sha -f, a string.
// branch still interpolates into the ref path unescaped — dropBranch's
// deferred delete in internal/releases escaped its side (design D4 of
// escape-deferred-delete-ref) — and hardening this call is that change's
// recorded follow-up.
func (c *Client) ForceRef(ctx context.Context, repo, branch, sha string) error {
	_, err := c.runFn(ctx, "api", "-X", "PATCH", fmt.Sprintf("repos/%s/git/refs/heads/%s", repo, branch),
		"-f", "sha="+sha, "-F", "force=true")
	return err
}

// ReviewDeployments approves or rejects a run's deployments waiting on
// the environments envIDs, with comment (#829): POST
// repos/{repo}/actions/runs/{id}/pending_deployments. The IDs ride -F, so
// GitHub gets integers; state and comment -f, strings. A comment naming
// this tool in a guarded repo is refused, as PostFields refuses one.
func (c *Client) ReviewDeployments(ctx context.Context, repo string, runID int64, envIDs []int64, approve bool, comment string) error {
	if err := nameguard.Check(repo, comment); err != nil {
		return fmt.Errorf("review %s's run %d: %w", repo, runID, err)
	}
	if len(envIDs) == 0 {
		return fmt.Errorf("review %s's run %d: no environments", repo, runID)
	}
	state := "rejected"
	if approve {
		state = "approved"
	}
	args := []string{"api", "-X", "POST", fmt.Sprintf("repos/%s/actions/runs/%d/pending_deployments", repo, runID)}
	for _, id := range envIDs {
		args = append(args, "-F", fmt.Sprintf("environment_ids[]=%d", id))
	}
	args = append(args, "-f", "state="+state, "-f", "comment="+comment)
	_, err := c.runFn(ctx, args...)
	return err
}

// Delete calls a REST endpoint with DELETE, ignoring the response.
func (c *Client) Delete(ctx context.Context, path string) error {
	_, err := c.runFn(ctx, "api", "-X", "DELETE", path)
	return err
}

// RerunWorkflow re-runs one Actions run (the case actions'
// rerun_workflow, #322) over its existing dispatch path.
func (c *Client) RerunWorkflow(ctx context.Context, repo string, runID int64) error {
	return c.Post(ctx, fmt.Sprintf("repos/%s/actions/runs/%d/rerun", repo, runID))
}

// PRHeadBranch answers pr's head branch — one read of the pull, the
// ref out of its head. The client owns the wire shape alone here: what
// a scope is, and which PRs make one, is the rerun_check scoping
// policy (internal/dispatch/case_rerun.go). A failed read answers
// wrapped with the pr it read — gh's own spelling kept whole inside —
// and a pull resolving to no head branch at all refuses.
func (c *Client) PRHeadBranch(ctx context.Context, repo string, pr int64) (string, error) {
	var pull struct {
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
	}
	if err := c.REST(ctx, fmt.Sprintf("repos/%s/pulls/%d", repo, pr), &pull); err != nil {
		return "", fmt.Errorf("read pr %d's head branch: %w", pr, err)
	}
	if pull.Head.Ref == "" {
		return "", fmt.Errorf("pr %d carries no head branch", pr)
	}
	return pull.Head.Ref, nil
}

// FailedRunsByBranch reads one page of the repo's recent failed runs —
// at most limit of them, branch's own when branch is named (the branch
// filter keeping other branches' runs off the page), the repo's
// unfiltered when branch is empty, the no-PR fallback's page. The wire
// shape is this client's; the bound that sets limit, and the scan that
// walks the pages, are the rerun_check orchestration's
// (internal/dispatch/case_rerun.go).
func (c *Client) FailedRunsByBranch(ctx context.Context, repo, branch string, limit int) ([]int64, error) {
	query := fmt.Sprintf("repos/%s/actions/runs?status=failure&per_page=%d", repo, limit)
	if branch != "" {
		query += "&branch=" + url.QueryEscape(branch)
	}
	var runs struct {
		WorkflowRuns []struct {
			ID int64 `json:"id"`
		} `json:"workflow_runs"`
	}
	if err := c.REST(ctx, query, &runs); err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(runs.WorkflowRuns))
	for _, r := range runs.WorkflowRuns {
		ids = append(ids, r.ID)
	}
	return ids, nil
}

// RunHasFailedJob says whether run holds a job named job that ended in
// failure — the match needs both, so a same-named job that passed, and
// a like-fired failure of another job, both answer false. The jobs read
// is this client's; which scan applies the test, and to what end, is
// the rerun_check orchestration's (internal/dispatch/case_rerun.go).
func (c *Client) RunHasFailedJob(ctx context.Context, repo string, runID int64, job string) (bool, error) {
	var jobs struct {
		Jobs []struct {
			Name       string `json:"name"`
			Conclusion string `json:"conclusion"`
		} `json:"jobs"`
	}
	if err := c.REST(ctx, fmt.Sprintf("repos/%s/actions/runs/%d/jobs", repo, runID), &jobs); err != nil {
		return false, err
	}
	for _, j := range jobs.Jobs {
		if j.Name == job && j.Conclusion == "failure" {
			return true, nil
		}
	}
	return false, nil
}

// RerunFailedJobs re-runs run's failed jobs — one POST, no body, the
// response ignored. The endpoint is this client's; which run has earned
// the POST is the rerun_check scan's decision
// (internal/dispatch/case_rerun.go).
func (c *Client) RerunFailedJobs(ctx context.Context, repo string, runID int64) error {
	return c.Post(ctx, fmt.Sprintf("repos/%s/actions/runs/%d/rerun-failed-jobs", repo, runID))
}

// PostComment posts comment on the repo's pull request pr
// (post_comment). The body rides as an exec argument after -f
// (PostFields, FR-002) — it never meets a shell, and whether any of
// its lines may lead with a /command was settled when the decision
// carrying it was accepted.
func (c *Client) PostComment(ctx context.Context, repo string, pr int64, comment string) error {
	return c.PostFields(ctx, fmt.Sprintf("repos/%s/issues/%d/comments", repo, pr), map[string]string{"body": comment}, nil)
}

// ErrBranchMoved is the refusal a NoopPush's ref move meets when the
// branch stopped pointing at the head the push read: the empty commit
// never climbs onto a tip nobody saw. A caller distinguishes it from
// every other GitHub failure — the move is detected, not retried in
// place (the branch-moved detection #322's noop_push owes).
var ErrBranchMoved = errors.New("the branch moved beneath the push")

// NoopPush pushes an empty commit onto repo's branch (the case
// actions' noop_push, #322/FR-007) over the Git Data API, answering the
// new commit's sha: the branch's head is read, a commit sharing that
// head's tree and naming it the only parent is created — a commit that
// changes nothing — and the branch ref moves to it with force false, so
// the move is a compare-and-set a branch pushed to in between fails
// (GitHub's non-fast-forward 422, wrapped as ErrBranchMoved) rather
// than being climbed over. No checkout and no local git — the hub holds
// none for an arbitrary PR head — and every call runs as whatever
// account the client's runner carries: the bot, when dispatch composes
// it (NewWithRunner, identity.go).
func (c *Client) NoopPush(ctx context.Context, repo, branch, message string) (string, error) {
	var ref struct {
		Object struct {
			Sha string `json:"sha"`
		} `json:"object"`
	}
	if err := c.REST(ctx, fmt.Sprintf("repos/%s/git/ref/heads/%s", repo, branch), &ref); err != nil {
		return "", fmt.Errorf("read %s:%s's head: %w", repo, branch, err)
	}
	head := ref.Object.Sha
	if head == "" {
		return "", fmt.Errorf("read %s:%s's head: no sha came back", repo, branch)
	}
	var headCommit struct {
		Tree struct {
			Sha string `json:"sha"`
		} `json:"tree"`
	}
	if err := c.REST(ctx, fmt.Sprintf("repos/%s/git/commits/%s", repo, head), &headCommit); err != nil {
		return "", fmt.Errorf("read %s:%s's head commit: %w", repo, branch, err)
	}
	// The empty commit: the parent's tree, the parent the only parent.
	// PostFields sorts the fields, so the call spells itself the same
	// way every time, and every value rides as an exec argument after
	// -f — never shell text (FR-002).
	var commit struct {
		Sha string `json:"sha"`
	}
	if err := c.PostFields(ctx, fmt.Sprintf("repos/%s/git/commits", repo), map[string]string{
		"message":   message,
		"parents[]": head,
		"tree":      headCommit.Tree.Sha,
	}, &commit); err != nil {
		return "", fmt.Errorf("create the empty commit on %s:%s: %w", repo, branch, err)
	}
	if commit.Sha == "" {
		return "", fmt.Errorf("create the empty commit on %s:%s: no sha came back", repo, branch)
	}
	// The ref move is the compare-and-set: force false means GitHub
	// moves it only while it still points at the head that was read, so
	// a branch pushed to in between fails the non-fast-forward 422
	// instead of being overwritten.
	refArgs := []string{"api", "-X", "PATCH", fmt.Sprintf("repos/%s/git/refs/heads/%s", repo, branch),
		"-f", "force=false", "-f", "sha=" + commit.Sha}
	if _, err := c.runFn(ctx, refArgs...); err != nil {
		if ghBranchMoved(err) {
			return "", fmt.Errorf("move %s:%s to the empty commit: %w", repo, branch, ErrBranchMoved)
		}
		return "", fmt.Errorf("move %s:%s to the empty commit: %w", repo, branch, err)
	}
	return commit.Sha, nil
}

// ghBranchMoved says whether a failed ref move is GitHub's
// non-fast-forward refusal — the branch no longer pointing at the head
// the push read (FR-007's branch-moved detection). Both the 422 and the
// refusal's own words must be there: a different 422 — a protected
// branch's, say — is a different failure, and look-alike prose never
// mints a refusal it didn't earn.
func ghBranchMoved(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "http 422") && strings.Contains(msg, "not a fast forward")
}

var (
	ghPathOnce sync.Once
	ghPath     string
)

// ghBinary locates gh. GUI launches (iTerm profiles, hotkey windows,
// Spotlight) often get a minimal PATH without Homebrew, so fall back to the
// usual install locations before giving up.
func ghBinary() string {
	ghPathOnce.Do(func() {
		if p, err := exec.LookPath("gh"); err == nil {
			ghPath = p
			return
		}
		for _, p := range []string{"/opt/homebrew/bin/gh", "/usr/local/bin/gh", "/usr/bin/gh"} {
			if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
				ghPath = p
				return
			}
		}
		ghPath = "gh"
	})
	return ghPath
}

func run(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, ghBinary(), args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		// The verb names the call; an args slice too short to carry one
		// names none — indexing it panicked on a caller's mistake, and
		// a CLI failure is an answer, never a crash (CS-005).
		verb := "gh"
		if len(args) > 1 {
			verb = "gh " + args[1]
		}
		// Keep error strings short for the status bar; the failure rides
		// wrapped behind the shape (%w, CS-006) so callers keep the
		// chain — the 422/branch-moved classifier reads the shape by
		// containment, and a suffix changes nothing it matches.
		msg := strings.TrimSpace(stderr.String())
		if len(msg) > 160 {
			msg = msg[:157] + "..."
		}
		if msg == "" {
			return nil, fmt.Errorf("%s: %w", verb, err)
		}
		return nil, fmt.Errorf("%s: %s: %w", verb, msg, err)
	}
	return stdout.Bytes(), nil
}

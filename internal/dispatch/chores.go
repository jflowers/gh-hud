package dispatch

// Chore PRs the pipeline lands without an agent.
//
// Learnings PRs (issue #18): gh-hud opens them itself (learnings.go), and
// as chores they never reach the Queue, so on a branch that requires an
// approval they waited forever with auto-merge on. The bot account
// approves one directly once every changed file is a Dewey
// learning: no agent reads markdown that agents wrote. The approval names
// the head commit checked, so a later push needs a new one.
//
// Toolkit rollouts' scaffold PRs get the same treatment once every
// changed file is under .opencode/, or is one of the paths a repo's
// first scaffold also writes (toolkitFirstScaffold), and Dewey's distill PRs once every
// changed file is a compiled article under .uf/dewey/compiled/ (gh-hud#243):
// Dewey verifies each article's citations and audits a sample before it
// opens or updates the PR, and holds the PR (the hold label) when the
// audit fails, so the bot only checks the PR's shape. Both kinds are approved in any repo
// [auto_merge] covers, and merged by gh-hud itself in its chore_repos,
// which have no branch rules (and no bot access) to approve against.
//
// Dependabot PRs (issue #19) are armed by ship's deps-automerge workflow,
// never by gh-hud (automerge.go); armed ones in the bot org get a bot
// review through the Queue. Pushing to Dependabot's branch
// would stop Dependabot managing it, so they stay out of the merge train;
// when the branch rules require an up-to-date branch, gh-hud asks
// Dependabot to rebase instead.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/nameguard"
)

const (
	learningsBranchPrefix = "chore/dewey-learnings-"
	// The review bodies never name gh-hud: these PRs live in repos that
	// must never see the name (nameguard), and neither do its issue
	// refs (learnings #18, distill #243).
	learningsReviewBody = "Dewey learnings only: approved without an agent review."
	// toolkitBranchPrefix and toolkitTitlePrefix match what the toolkit
	// scaffolder names its PRs (toolkit.Branch, toolkit.Title).
	toolkitBranchPrefix = "chore/toolkit-"
	toolkitTitlePrefix  = "chore(toolkit): re-scaffold with "
	toolkitDir          = ".opencode/"
	toolkitReviewBody   = "Toolkit rollout: every changed file is tool `init` output under `" + toolkitDir + "` or a path a first scaffold writes, approved without an agent review."
	// distillLabel is the label Dewey puts on every distill PR.
	distillLabel      = "dewey-distill"
	distillDir        = ".uf/dewey/compiled/"
	distillReviewBody = "Dewey distill: every changed file is a compiled article under `" + distillDir + "`, citation-checked by Dewey; approved without an agent review."
	dependabotRebase  = "@dependabot rebase"

	prFilesQuery = `
query($id: ID!) {
  node(id: $id) {
    ... on PullRequest {
      headRefOid
      files(first: 100) { totalCount nodes { path changeType } }
    }
  }
}`
)

// choreKind is a kind of chore PR gh-hud opens itself and the bot approves
// with no agent, once every changed file is under dir.
type choreKind struct {
	name         string // in notices: "approved learnings unbound-force/gaze#358"
	branchPrefix string
	titlePrefix  string // "" for any title
	label        string // a label the PR must carry; "" for none
	dir          string
	// also are other paths the kind may change: a directory when it ends
	// in "/", else one file at exactly that path.
	also []string
	body string // the review's body
}

// toolkitFirstScaffold are the paths outside .opencode/ that the inits
// write when they first scaffold a repo: uf's .uf/ config and schemas,
// .specify/ and openspec/, and its section of AGENTS.md, opencode.json
// and .gitignore. Once a repo is scaffolded the inits leave the user-owned
// ones (AGENTS.md, opencode.json, .gitignore) alone, so in practice a
// later rollout's PR still stays under .opencode/. Without these, a new
// target's first scaffold PR had nobody to approve it: no agent can
// review a repo before the scaffold gives it the review command.
var toolkitFirstScaffold = []string{".uf/", ".specify/", "openspec/", "AGENTS.md", "opencode.json", ".gitignore"}

var (
	// Learnings PRs (issue #18).
	learningsChore = choreKind{name: "learnings", branchPrefix: learningsBranchPrefix,
		dir: learningsDir, body: learningsReviewBody}
	// Toolkit rollouts' scaffold PRs: each tool's init output at a released
	// version. ship's pr-scope.yml skips their CI's heavy jobs on the same
	// rule.
	toolkitChore = choreKind{name: "toolkit", branchPrefix: toolkitBranchPrefix,
		titlePrefix: toolkitTitlePrefix, dir: toolkitDir, also: toolkitFirstScaffold, body: toolkitReviewBody}
	// Dewey's rolling distill PRs, one per theme (gh-hud#243). A run
	// that still wants a person adds human-gate, which keeps them out.
	distillChore = choreKind{name: "distill", branchPrefix: model.DistillBranchPrefix,
		label: distillLabel, dir: distillDir, body: distillReviewBody}

	choreKinds = []choreKind{learningsChore, toolkitChore, distillChore}
)

// errOutsideChore marks a chore branch whose PR changes something outside
// its kind's directory, or moved since it was read: it's left to a person.
var errOutsideChore = errors.New("changes files outside")

// choreApprovalDue reports whether the bot should approve a PR as a chore
// of kind k: mine, on k's branch (and title, and label), not held, gated,
// drafted or conflicted, and its head not yet reviewed by the bot.
func choreApprovalDue(k choreKind, it model.Item, holdLabel, humanGate string) bool {
	if it.Kind != model.KindPR || !mine(it) || it.Draft ||
		!strings.HasPrefix(it.HeadBranch, k.branchPrefix) || len(it.HeadBranch) == len(k.branchPrefix) ||
		(k.titlePrefix != "" && !strings.HasPrefix(it.Title, k.titlePrefix)) ||
		(k.label != "" && !slices.ContainsFunc(it.Labels, func(l string) bool { return strings.EqualFold(l, k.label) })) ||
		!it.BotReviewDue || it.HeadOID == "" || it.NodeID == "" || it.Merge == "⚠️" {
		return false
	}
	return !slices.ContainsFunc(it.Labels, func(l string) bool {
		return (holdLabel != "" && strings.EqualFold(l, holdLabel)) ||
			(humanGate != "" && strings.EqualFold(l, humanGate))
	})
}

// choreKindOf is the kind whose branch the PR is on.
func choreKindOf(it model.Item) (choreKind, bool) {
	for _, k := range choreKinds {
		if strings.HasPrefix(it.HeadBranch, k.branchPrefix) {
			return k, true
		}
	}
	return choreKind{}, false
}

// prFile is one changed file as GraphQL lists it.
type prFile struct {
	Path       string `json:"path"`
	ChangeType string `json:"changeType"`
}

// onlyUnder reports whether every changed file is under dir, added,
// changed or deleted in place. A rename could carry a file in from
// elsewhere, and the list must be complete.
func onlyUnder(dir string, files []prFile, total int) bool {
	return onlyIn(dir, nil, files, total)
}

// onlyIn is onlyUnder that also takes the paths in also: a directory when
// it ends in "/", else exactly that file.
func onlyIn(dir string, also []string, files []prFile, total int) bool {
	if total == 0 || total != len(files) {
		return false
	}
	under := func(path, d string) bool { return strings.HasPrefix(path, d) && len(path) > len(d) }
	for _, f := range files {
		if strings.Contains(f.Path, "..") ||
			strings.EqualFold(f.ChangeType, "RENAMED") || strings.EqualFold(f.ChangeType, "COPIED") {
			return false
		}
		if under(f.Path, dir) || slices.ContainsFunc(also, func(a string) bool {
			if strings.HasSuffix(a, "/") {
				return under(f.Path, a)
			}
			return f.Path == a
		}) {
			continue
		}
		return false
	}
	return true
}

// choreFilesGH checks the PR's files at the head it was seen at: every
// one under k's directory. The files are read as me.
func choreFilesGH(ctx context.Context, k choreKind, it model.Item) error {
	var res struct {
		Node struct {
			HeadRefOid string `json:"headRefOid"`
			Files      struct {
				TotalCount int      `json:"totalCount"`
				Nodes      []prFile `json:"nodes"`
			} `json:"files"`
		} `json:"node"`
	}
	if err := gh.New().Graphql(ctx, prFilesQuery, map[string]any{"id": it.NodeID}, &res); err != nil {
		return err
	}
	if res.Node.HeadRefOid != it.HeadOID {
		return fmt.Errorf("head moved to %.7s", res.Node.HeadRefOid)
	}
	if !onlyIn(k.dir, k.also, res.Node.Files.Nodes, res.Node.Files.TotalCount) {
		return fmt.Errorf("%w %s", errOutsideChore, k.dir)
	}
	return nil
}

// approveChoreGH approves the PR's head commit as the bot, through the
// same agent-env token as a review pane, so the token value never passes
// through gh-hud.
func approveChoreGH(ctx context.Context, k choreKind, it model.Item) error {
	if err := nameguard.Check(it.Repo, k.body); err != nil {
		return err
	}
	cmd := botCommandContext(ctx, "gh", []string{
		"api", "-X", "POST", fmt.Sprintf("repos/%s/pulls/%d/reviews", it.Repo, it.Num),
		"-f", "event=APPROVE", "-f", "commit_id=" + it.HeadOID, "-f", "body=" + k.body,
	})
	if out, err := cmd.CombinedOutput(); err != nil {
		if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 78 {
			return errBotToken
		}
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// retryChoreCheck lets the next pass check a chore PR's head again, after a
// file check that got no answer (a rate limit, a network error, a head that
// moved): the check only reads, and nothing else would land the PR. It
// reports whether this is the head's first such failure, the one to tell.
func (d *Dispatcher) retryChoreCheck(ref, head string) (first bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.mergeTried, "approve|"+ref)
	key := "approve-unchecked|" + ref
	first = d.mergeTried[key] != head
	d.mergeTried[key] = head
	return first
}

// approveChores lands the chore PRs that are due, each head once; a head
// whose files couldn't be read is checked again on the next pass. In a
// repo [auto_merge] covers, the bot approves it and auto-merge takes it
// from there. In one of chore_repos (no branch rules to wait on, such as
// a private repo on GitHub Free), gh-hud merges it itself once its checks
// haven't failed and aren't running.
func (d *Dispatcher) approveChores(ctx context.Context, items []model.Item) ([]string, map[string]bool) {
	cfg := d.o()
	var msgs []string
	approved := map[string]bool{}
	for _, it := range items {
		k, ok := choreKindOf(it)
		if !ok || !choreApprovalDue(k, it, cfg.AutoMerge.HoldLabel, cfg.HumanGate) {
			continue
		}
		direct := cfg.AutoMerge.ChoreRepo(it.Repo)
		if !direct && !cfg.AutoMerge.Covers(it.Repo) ||
			direct && it.CI != model.CIOK && it.CI != model.CINone {
			continue
		}
		ref := it.Ref()
		if d.reserved(ref) || d.queuedRef(ref) {
			continue
		}
		key := "approve|" + ref
		d.mu.Lock()
		tried := d.mergeTried[key] == it.HeadOID
		if !tried {
			d.mergeTried[key] = it.HeadOID
		}
		d.mu.Unlock()
		if tried {
			continue
		}
		if err := d.choreFiles(ctx, k, it); err != nil {
			if errors.Is(err, errOutsideChore) || d.retryChoreCheck(ref, it.HeadOID) {
				msgs = append(msgs, fmt.Sprintf("%s %s not landed: %v", k.name, ref, err))
			}
			continue
		}
		if direct {
			// A merge queue, should the repo gain one, is never bypassed.
			action, did := mergeNow, "merged"
			if it.MergeQueue {
				action, did = mergeEnqueue, "queued"
			}
			if err := d.applyMerge(ctx, action, it, cfg.AutoMerge); err != nil {
				msgs = append(msgs, fmt.Sprintf("%s %s not merged: %v", k.name, ref, err))
				continue
			}
			msgs = append(msgs, fmt.Sprintf("%s %s %s", did, k.name, ref))
			continue
		}
		if err := d.approve(ctx, k, it); err != nil {
			msgs = append(msgs, fmt.Sprintf("%s %s not approved: %v", k.name, ref, err))
			continue
		}
		approved[ref] = true
		msgs = append(msgs, fmt.Sprintf("approved %s %s as %s", k.name, ref, botLogin))
	}
	sort.Strings(msgs)
	return msgs, approved
}

// rebaseDependabot asks Dependabot to rebase its armed PRs that the branch
// rules hold as behind their base, once per head commit.
func (d *Dispatcher) rebaseDependabot(ctx context.Context, items []model.Item, runs func() []Run) []string {
	cfg := d.o().AutoMerge
	var msgs []string
	for _, it := range items {
		if !it.Dependabot() || !cfg.Covers(it.Repo) || !it.AutoMergeOn ||
			it.MergeState != "BEHIND" || it.NodeID == "" || it.HeadOID == "" {
			continue
		}
		ref := it.Ref()
		if d.reserved(ref) || d.Stage(it, runs()).Kind == StageRunning {
			continue
		}
		key := "dependabot|" + ref
		d.mu.Lock()
		tried := d.mergeTried[key] == it.HeadOID
		if !tried {
			d.mergeTried[key] = it.HeadOID
		}
		d.mu.Unlock()
		if tried {
			continue
		}
		if err := d.graphql(ctx, addCommentMutation, map[string]any{"id": it.NodeID, "body": dependabotRebase}); err != nil {
			msgs = append(msgs, fmt.Sprintf("dependabot rebase %s failed: %v", ref, err))
			continue
		}
		msgs = append(msgs, "asked dependabot to rebase "+ref)
	}
	sort.Strings(msgs)
	return msgs
}

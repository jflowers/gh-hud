package dispatch

// fullsend's fix-run caps, counted as fullsend counts them (PLAN-fullsend.md,
// phase 3's "left for later"). fullsend's fix agent commits as
// "fullsend-fix", one commit a run, and its pre-script numbers a run as the
// PR's fix commits plus one. A run it starts itself stops past 5 (lower with
// a fullsend-fix-budget/N label, and it labels the PR needs-human as it
// nears that); a /fs-fix run stops past 10, counting both kinds.
//
// gh-hud counts the same commits on each fullsend PR when its head moves,
// so it doesn't post a /fs-fix that fullsend would refuse, and the PR's
// stage says how many runs are spent.

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/jflowers/gh-hud/internal/model"
)

const (
	// fixCommitAuthor is the commit author name fullsend's fix agent uses.
	fixCommitAuthor = "fullsend-fix"
	// fixBotCap and fixHumanCap are fullsend's shipped caps (the fix
	// harness's ITERATION_CAP and ITERATION_CAP_HUMAN).
	fixBotCap   = 5
	fixHumanCap = 10
	// fixCommitPages bounds the read at fullsend's own scan: 5 pages of 100.
	fixCommitPages = 5
	// fixBudgetLabel lowers the bot cap for one PR (fullsend-fix-budget/N).
	fixBudgetLabel = "fullsend-fix-budget/"
)

// fixRuns is a fullsend PR's fix commits at a head.
type fixRuns struct {
	Head string
	Done int // fix-agent commits: the runs fullsend counts
}

// fixBudget is the bot cap fullsend applies to the PR: the smallest valid
// fullsend-fix-budget/N label below fixBotCap, or fixBotCap.
func fixBudget(labels []string) int {
	limit := fixBotCap
	for _, l := range labels {
		n, ok := strings.CutPrefix(strings.ToLower(l), fixBudgetLabel)
		if !ok || n == "" || len(n) > 9 || n[0] == '0' {
			continue
		}
		v, err := strconv.Atoi(n)
		if err == nil && v > 0 && v < limit {
			limit = v
		}
	}
	return limit
}

// fixRunsOn is the PR's fix-run count at its head, if gh-hud has read it.
func (d *Dispatcher) fixRunsOn(ref, head string) (fixRuns, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	r, ok := d.fixCounts[ref]
	return r, ok && r.Head == head && head != ""
}

// fixRunWords is a fullsend PR's fix runs in a few words ("fix runs: 3 of
// 10; 3 of 5 automatic"), or "" when gh-hud hasn't counted them.
func (d *Dispatcher) fixRunWords(ref, head string, labels []string) string {
	r, ok := d.fixRunsOn(ref, head)
	if !ok {
		return ""
	}
	return fmt.Sprintf("fix runs: %d of %d; automatic stop past %d", r.Done, fixHumanCap, fixBudget(labels))
}

// fixSpent says why a /fs-fix would be refused: fullsend's fix runs on the
// PR are at the cap a /fs-fix run counts against. "" when one may run, or
// when the count isn't known (fullsend decides).
func (d *Dispatcher) fixSpent(ref, head string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.fixSpentLocked(ref, head)
}

// fixSpentLocked is fixSpent with mu held.
func (d *Dispatcher) fixSpentLocked(ref, head string) string {
	r, ok := d.fixCounts[ref]
	if !ok || head == "" || r.Head != head || r.Done < fixHumanCap {
		return ""
	}
	return fmt.Sprintf("fullsend's fix runs are spent: %d of %d on this PR", r.Done, fixHumanCap)
}

// withFixRuns adds the PR's fix-run count to a stage reason.
func (d *Dispatcher) withFixRuns(reason, ref, head string, labels []string) string {
	if w := d.fixRunWords(ref, head, labels); w != "" {
		return reason + " (" + w + ")"
	}
	return reason
}

// countFixRuns reads the fix commits of each fullsend PR whose head moved
// since the last count. A failed read keeps the old count off: the stages
// fall back to fullsend deciding. Owner only.
func (d *Dispatcher) countFixRuns(ctx context.Context, items []model.Item) {
	for _, it := range items {
		if ctx.Err() != nil {
			return
		}
		if !d.fullsendOwnsPR(it) || it.HeadOID == "" {
			continue
		}
		if _, ok := d.fixRunsOn(it.Ref(), it.HeadOID); ok {
			continue
		}
		n, err := d.readFixCommits(ctx, it.Repo, it.Num)
		d.mu.Lock()
		if d.fixCounts == nil {
			d.fixCounts = map[string]fixRuns{}
		}
		if err != nil {
			delete(d.fixCounts, it.Ref())
		} else {
			d.fixCounts[it.Ref()] = fixRuns{Head: it.HeadOID, Done: n}
		}
		d.mu.Unlock()
	}
}

// readFixCommits counts the PR's commits by fullsend's fix agent, in the
// first fixCommitPages pages of 100, as fullsend does.
func (d *Dispatcher) readFixCommits(ctx context.Context, repo string, num int) (int, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return 0, fmt.Errorf("bad repo %q", repo)
	}
	n, after := 0, ""
	for range fixCommitPages {
		page := ""
		if after != "" {
			page = fmt.Sprintf(", after: %q", after)
		}
		q := fmt.Sprintf(`query { repository(owner: %q, name: %q) { pullRequest(number: %d) { commits(first: 100%s) {
  pageInfo { hasNextPage endCursor } nodes { commit { author { name } } } } } } }`, owner, name, num, page)
		var data struct {
			Repository *struct {
				PR *struct {
					Commits struct {
						PageInfo struct {
							HasNextPage bool   `json:"hasNextPage"`
							EndCursor   string `json:"endCursor"`
						} `json:"pageInfo"`
						Nodes []struct {
							Commit struct {
								Author struct {
									Name string `json:"name"`
								} `json:"author"`
							} `json:"commit"`
						} `json:"nodes"`
					} `json:"commits"`
				} `json:"pullRequest"`
			} `json:"repository"`
		}
		if err := d.query(ctx, q, &data); err != nil {
			return 0, err
		}
		if data.Repository == nil || data.Repository.PR == nil {
			return 0, fmt.Errorf("%s#%d isn't a PR GitHub knows", repo, num)
		}
		for _, c := range data.Repository.PR.Commits.Nodes {
			if c.Commit.Author.Name == fixCommitAuthor {
				n++
			}
		}
		pi := data.Repository.PR.Commits.PageInfo
		if !pi.HasNextPage || pi.EndCursor == "" {
			break
		}
		after = pi.EndCursor
	}
	return n, nil
}

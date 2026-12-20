package dispatch

// Assigning fullsend's work to you. When gh-hud posts /fs-code on an
// issue, as you, it assigns the issue to you as well; when fullsend's code
// agent opens the PR for an epic piece, gh-hud assigns that PR to you.
//
// An assigned PR comes in through the refresh's assignee:@me search, which
// has no time window. Without it a coder-bot PR is seen only through the
// queue sweep (others' PRs updated within queue_window_hours), so a piece
// PR that sat quiet longer than that, typically one waiting on you, left
// the refresh and the uf review gate, its cases and auto-merge stopped
// acting on it.
//
//   - Assignment is best effort: the command was posted either way, so a
//     refused assignment is a note (and assign_error on the post's History
//     entry), never a failed post or run. A piece's PR is tried on
//     assignTries checks before it's left alone; a check cut off by its
//     deadline doesn't count.
//   - A piece's PR is assigned once (fullsendRun.AssignedPR), so
//     unassigning yourself sticks. Only a PR fullsend's coder bot opened
//     is assigned; another PR that closes the piece's issue is left alone.
//   - fullsend's workflows don't run on assignment events, so assigning
//     starts nothing.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/model"
)

// isFsCode reports whether a comment is fullsend's /fs-code command: its
// first word, as fullsend reads it.
func isFsCode(body string) bool {
	f := strings.Fields(body)
	return len(f) > 0 && f[0] == "/fs-code"
}

// assignItem assigns the issue or PR to you.
func (d *Dispatcher) assignItem(ctx context.Context, it model.Item) error {
	id := it.NodeID
	if id == "" {
		var err error
		if id, err = d.subjectID(ctx, it.Repo, it.Num); err != nil {
			return err
		}
	}
	return d.assignMe(ctx, id)
}

// assignMe assigns the issue or PR with node id to you (the hub's gh
// login). Assigning someone already assigned changes nothing.
func (d *Dispatcher) assignMe(ctx context.Context, id string) error {
	me, err := d.viewerID(ctx)
	if err != nil {
		return err
	}
	const q = `mutation($id: ID!, $me: ID!) {
  addAssigneesToAssignable(input: {assignableId: $id, assigneeIds: [$me]}) { clientMutationId } }`
	var out struct{}
	return d.mutate(ctx, q, map[string]any{"id": id, "me": me}, &out)
}

// viewerID is your GitHub node ID, read once.
func (d *Dispatcher) viewerID(ctx context.Context) (string, error) {
	d.mu.Lock()
	id := d.viewer
	d.mu.Unlock()
	if id != "" {
		return id, nil
	}
	var data struct {
		Viewer struct {
			ID string `json:"id"`
		} `json:"viewer"`
	}
	if err := d.query(ctx, "query { viewer { id } }", &data); err != nil {
		return "", fmt.Errorf("read who you are: %w", err)
	}
	if data.Viewer.ID == "" {
		return "", errors.New("GitHub didn't say who you are")
	}
	d.mu.Lock()
	d.viewer = data.Viewer.ID
	d.mu.Unlock()
	return data.Viewer.ID, nil
}

// prAuthor is a PR's node ID and its author's login.
func (d *Dispatcher) prAuthor(ctx context.Context, repo string, num int) (string, string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return "", "", fmt.Errorf("bad repo %q", repo)
	}
	q := fmt.Sprintf("query { repository(owner: %q, name: %q) { pullRequest(number: %d) { id author { login } } } }", owner, name, num)
	var data struct {
		Repository *struct {
			PR *struct {
				ID     string `json:"id"`
				Author *struct {
					Login string `json:"login"`
				} `json:"author"`
			} `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := d.query(ctx, q, &data); err != nil {
		return "", "", err
	}
	if data.Repository == nil || data.Repository.PR == nil {
		return "", "", fmt.Errorf("%s#%d isn't a PR GitHub knows", repo, num)
	}
	author := ""
	if data.Repository.PR.Author != nil {
		author = data.Repository.PR.Author.Login
	}
	return data.Repository.PR.ID, author, nil
}

// prToAssign is a piece's open PR its latest fullsend run hasn't assigned.
type prToAssign struct {
	epic    string
	piece   string
	started time.Time // the run's start, the key that finds it again
	repo    string
	pr      int
}

// assignTries is how many checks in a row an assignment GitHub refuses
// is tried before the PR is left unassigned, with a note: a blip or a
// rate limit passes, a refusal doesn't retry for ever.
const assignTries = 3

// assignFullsendPRs assigns you the open PR fullsend's code agent opened
// for each piece a fullsend run was posted on, once per PR. It runs after
// an epic status check, so the pieces' PRs are fresh.
func (d *Dispatcher) assignFullsendPRs(ctx context.Context) {
	d.mu.Lock()
	nodes := map[string]epic.Node{}
	for _, e := range d.epics {
		if e.State != epic.StateApproved || e.Plan == nil {
			continue
		}
		for _, n := range e.Plan.Nodes {
			nodes[n.Ref] = n
		}
	}
	latest := map[string]fullsendRun{} // runs are appended, so the last is the newest
	for _, f := range d.fullsend {
		latest[f.Piece] = f
	}
	var want []prToAssign
	for piece, f := range latest {
		n, ok := nodes[piece]
		if !ok || n.State != epic.NodeInProgress || n.PR == 0 || f.AssignedPR == n.PR {
			continue
		}
		if f.Status != RunRunning && f.Status != RunOK {
			continue
		}
		repo, _, ok := epic.ParseRef(piece)
		if !ok {
			continue
		}
		want = append(want, prToAssign{epic: f.Epic, piece: piece, started: f.Started, repo: repo, pr: n.PR})
	}
	d.mu.Unlock()
	slices.SortFunc(want, func(a, b prToAssign) int { return strings.Compare(a.piece, b.piece) })
	for _, w := range want {
		id, author, err := d.prAuthor(ctx, w.repo, w.pr)
		if ctx.Err() != nil {
			return // the check's deadline: the rest wait for the next one
		}
		if err != nil {
			continue // asked again after the next check
		}
		var aerr error
		if isLogin(author, fullsendBot(w.repo, "coder")) {
			aerr = d.assignMe(ctx, id)
			if aerr != nil && ctx.Err() != nil {
				return // cut off, not refused: tried again next check
			}
		}
		d.mu.Lock()
		for i := len(d.fullsend) - 1; i >= 0; i-- {
			f := &d.fullsend[i]
			if f.Piece != w.piece || !f.Started.Equal(w.started) {
				continue
			}
			if aerr != nil {
				if f.AssignTries++; f.AssignTries < assignTries {
					break // tried again next check
				}
				d.epicNotes = append(d.epicNotes, fmt.Sprintf("epic %s: couldn't assign %s#%d, fullsend's PR for %s, to you after %d tries: %s",
					w.epic, w.repo, w.pr, w.piece, assignTries, clip(aerr.Error(), 200)))
			}
			f.AssignedPR, f.AssignTries = w.pr, 0
			break
		}
		d.saveFullsendLocked()
		d.mu.Unlock()
	}
}

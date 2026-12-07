package dispatch

// A dispatch that fails after preflight has already changed the checkout
// (fast-forwarded it, maybe stashed its changes, checked the PR out) but
// leaves no run record, so nothing would say it happened: an auto pass
// only reports it in a status-line notice, and a placement a later
// candidate took over is dropped altogether. launchFailed puts a PR
// checkout back, so the checkout isn't left on a PR branch that goes stale
// once the PR is rebased (checkoutPR refuses a local branch whose commits
// are on no remote), and records the attempt in the checkout history with
// the step that failed.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/ghws"
)

// launchUndoTimeout bounds putting a checkout back after a failed launch.
// The failure is often the dispatch's own deadline, so the undo runs on a
// context of its own.
const launchUndoTimeout = 30 * time.Second

// launchAttempt is what dispatchCore did to a checkout once preflight
// passed.
type launchAttempt struct {
	started time.Time
	step    string     // the step that was running ("toolchain", "launch")
	stash   string     // the stash preflight made, "" when none
	pr      prCheckout // the PR checkout, zero when none
}

// launchFailed records a dispatch that prepared co but never launched its
// agent, after putting a PR checkout back (undoPRCheckout).
func (d *Dispatcher) launchFailed(ctx context.Context, m Machine, co ghws.Checkout, task Task, ref string, at *launchAttempt, cause error) {
	uctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), launchUndoTimeout)
	defer cancel()
	var did, left []string
	if at.stash != "" {
		left = append(left, "stash "+at.stash+" holds the checkout's earlier changes")
	}
	if at.pr.Branch != "" {
		d2, l2 := d.undoPRCheckout(uctx, m, co.Dir, ref, at.pr)
		did, left = append(did, d2...), append(left, l2...)
	}
	d.recordCheckoutEvent(CheckoutEvent{
		Kind: EventLaunch, Machine: m.key(), Workspace: co.Workspace, Repo: co.Repo, Dir: co.Dir,
		Started: at.started, Ended: time.Now(),
		Outcome: fmt.Sprintf("%s %s didn't start (%s)", task, ref, at.step),
		Did:     did, Left: left, Err: cause.Error(),
	})
}

// undoPRCheckout returns a checkout that checkoutPR moved onto a PR branch
// to its default branch, and deletes the branch when the checkout created
// it (its commits are the PR's, on the remote). It leaves the checkout as
// it is while an agent works in it: the failure can be a busy refusal
// that the earlier busy checks missed.
func (d *Dispatcher) undoPRCheckout(ctx context.Context, m Machine, dir, ref string, pc prCheckout) (did, left []string) {
	if d.o().Runner == "herdr" {
		if agents, _, err := herdrAgents(ctx, m); err == nil {
			for _, a := range agents {
				if samePath(a.Cwd, dir) {
					return nil, []string{fmt.Sprintf("on %s's branch %s: an agent is active in the checkout", ref, pc.Branch)}
				}
			}
		}
	}
	git := func(args ...string) (string, error) {
		return m.Run(ctx, dir, append([]string{"git"}, args...)...)
	}
	def, err := upstreamDefault(git)
	if err != nil {
		return nil, []string{fmt.Sprintf("on %s's branch %s: %v", ref, pc.Branch, err)}
	}
	from := headOf(ctx, m, dir)
	if _, err := git("checkout", "-q", def); err != nil {
		return nil, []string{fmt.Sprintf("on %s's branch %s: return to %s: %v", ref, pc.Branch, def, err)}
	}
	did = append(did, "back to "+def)
	if s, err := d.syncSubmodules(ctx, m, dir, from); err != nil {
		left = append(left, err.Error())
	} else if len(s.kept) > 0 {
		left = append(left, "submodules left as they were: "+strings.Join(s.kept, "; "))
	}
	if pc.Created && pc.Branch != "HEAD" && pc.Branch != def {
		if _, err := git("branch", "-D", pc.Branch); err != nil {
			left = append(left, fmt.Sprintf("branch %s: %v", pc.Branch, err))
		} else {
			did = append(did, "deleted branch "+pc.Branch)
		}
	}
	return did, left
}

package dispatch

// Auto-merge for my own PRs. GitHub only merges a PR by itself once
// something turns auto-merge on for that PR, so gh-hud does that and leaves
// the criteria to the branch rules, which GitHub enforces.
//
// This calls the GraphQL mutations rather than `gh pr merge --auto`, which
// merges on the spot when nothing is pending: on an unprotected repo that
// would merge every PR. Each call names the head commit checked here, so a
// newer push makes GitHub refuse it. It runs as the operator's gh login;
// the bot only approves.
//
// A base branch that requires a merge queue takes PRs only through the
// queue: there gh-hud enqueues a ready PR instead of merging it (an
// admin's direct merge would skip the queue), and arms auto-merge with the
// queue's own merge method, since the queue decides how the PR lands. A PR
// that leaves the queue unmerged isn't put back on the same commit: a push
// (from a ci or rebase run, or a person) or a person's own enqueue does
// that.
//
// A PR stacked on another of mine (its base is that PR's head branch)
// usually has a base with no rules, so there's nothing for GitHub's
// auto-merge to wait on and it can't be armed. gh-hud merges such a PR
// itself once it is approved with every check passed: that only moves its
// commits into the PR below, which still answers to its own base's rules.

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

const (
	enableAutoMergeMutation = `
mutation($id: ID!, $method: PullRequestMergeMethod!, $head: GitObjectID!) {
  enablePullRequestAutoMerge(input: {pullRequestId: $id, mergeMethod: $method, expectedHeadOid: $head}) { clientMutationId }
}`
	disableAutoMergeMutation = `
mutation($id: ID!) {
  disablePullRequestAutoMerge(input: {pullRequestId: $id}) { clientMutationId }
}`
	// enableQueueAutoMergeMutation arms auto-merge on a merge-queue branch
	// whose queue method isn't known: GitHub enqueues the PR when it's
	// ready, and the queue decides how it merges.
	enableQueueAutoMergeMutation = `
mutation($id: ID!, $head: GitObjectID!) {
  enablePullRequestAutoMerge(input: {pullRequestId: $id, expectedHeadOid: $head}) { clientMutationId }
}`
	enqueueMutation = `
mutation($id: ID!, $head: GitObjectID!) {
  enqueuePullRequest(input: {pullRequestId: $id, expectedHeadOid: $head}) { clientMutationId }
}`
	dequeueMutation = `
mutation($id: ID!) {
  dequeuePullRequest(input: {id: $id}) { clientMutationId }
}`
	mergeNowMutation = `
mutation($id: ID!, $method: PullRequestMergeMethod!, $head: GitObjectID!) {
  mergePullRequest(input: {pullRequestId: $id, mergeMethod: $method, expectedHeadOid: $head}) { clientMutationId }
}`
)

type mergeAction string

const (
	mergeNone    mergeAction = ""
	mergeEnable  mergeAction = "enable"
	mergeDisable mergeAction = "disable"
	mergeNow     mergeAction = "merge"
	mergeEnqueue mergeAction = "enqueue" // a ready PR on a merge-queue branch
	mergeDequeue mergeAction = "dequeue" // a queued PR that must not merge yet
)

// stopping reports whether an action takes a PR off its way to merging,
// which is never held.
func (a mergeAction) stopping() bool { return a == mergeDisable || a == mergeDequeue }

// mergeOwned reports whether auto-merge may act on a PR: one I opened, or
// one Dependabot opened (issue #19). gh-hud never arms a Dependabot PR:
// ship's deps-automerge workflow decides which updates merge themselves
// (patch and minor bumps of our own dependencies) and leaves third-party
// and major updates for a person. Once ship has armed one, gh-hud still
// holds, re-runs and tracks it like mine.
func mergeOwned(it model.Item) bool {
	return mine(it) || it.Dependabot()
}

// autoMergeAction decides what to do with one PR. A base branch whose rules
// require no approval leaves auto-merge nothing to wait for, so those PRs
// are skipped, unless they're stacked (stackedMerge).
func autoMergeAction(it model.Item, cfg config.AutoMergeConfig) mergeAction {
	return autoMergeActionFor(it, cfg, mergeOwned(it), model.Item{}, false, "")
}

// autoMergeActionFor is autoMergeAction with three things decided by the
// caller: whether auto-merge may act on the PR (fullsend's PRs that passed
// the uf review gate count as yours, fullsend_gate.go), the PR it is
// stacked on, if any (stackedOn), and the human-gate label. Merging a
// stacked child lands a commit on its parent's head branch — a push for
// every purpose GitHub enforces — so the parent's own state gates every
// direct merge (stackParentSettled); arming GitHub's auto-merge pushes
// nothing, so it waits on no parent.
func autoMergeActionFor(it model.Item, cfg config.AutoMergeConfig, owned bool, parent model.Item, stacked bool, humanGate string) mergeAction {
	if it.Kind != model.KindPR || !owned || !cfg.Covers(it.Repo) || it.NodeID == "" {
		return mergeNone
	}
	held := it.Draft || holdLabelled(it, cfg)
	if it.InMergeQueue {
		if held {
			return mergeDequeue
		}
		return mergeNone
	}
	if it.AutoMergeOn {
		if held {
			return mergeDisable
		}
		return mergeNone
	}
	if it.Dependabot() {
		return mergeNone // ship arms Dependabot PRs, never gh-hud
	}
	if held || !it.AutoMergeAllowed || it.Merge == "⚠️" || it.HeadOID == "" {
		return mergeNone
	}
	if it.RequiredReviews < 1 {
		if stacked && stackedMerge(it) && stackParentSettled(parent, cfg, humanGate) {
			return mergeNow
		}
		return mergeNone
	}
	// The head commit already left the merge queue unmerged: putting it
	// back would fail the same way. A new push or a person moves it on.
	if it.MergeQueue && it.QueueLeft != "" {
		return mergeNone
	}
	// GitHub refuses auto-merge when nothing is pending. An admin's direct
	// merge can bypass rules, so this path checks everything itself. On a
	// merge-queue branch the PR goes into the queue instead.
	if it.ReviewDecision == "APPROVED" && it.ThreadsClear() && (cleanReady(it) || unstableReady(it)) {
		if it.MergeQueue {
			return mergeEnqueue
		}
		if !stacked || stackParentSettled(parent, cfg, humanGate) {
			return mergeNow
		}
		return mergeNone
	}
	return mergeEnable
}

// stackedMerge reports whether a PR stacked on another of mine, on a base
// that requires no approval, can merge into it now. With no rules on the
// base, this stands in for them: approved, no open threads, and checks
// that ran and all passed. A head with no checks yet (just pushed) waits,
// since CLEAN alone can't tell that from a repo without CI. It says the
// child is ready, not that the PR below can take the merge:
// stackParentSettled decides that.
func stackedMerge(it model.Item) bool {
	return !it.MergeQueue && it.ReviewDecision == "APPROVED" &&
		it.Thread == 0 && it.BotThread == 0 && !it.ThreadsMore &&
		it.MergeState == "CLEAN" && it.CI == model.CIOK && it.ChecksRunning == 0 &&
		len(it.CancelledChecks) == 0
}

// stackedOn indexes the head branch of each of my open PRs by stackKey,
// carrying the PR itself: a child whose base is one of those branches is
// stacked on that PR, and its merge decision must see the parent's state
// (stackParentSettled), not just its branch name — merging the child
// pushes a commit onto the parent's branch.
func stackedOn(items []model.Item) map[string]model.Item {
	heads := map[string]model.Item{}
	for _, it := range items {
		if it.Kind == model.KindPR && mine(it) && !it.Fork && it.HeadBranch != "" {
			heads[stackKey(it.Repo, it.HeadBranch)] = it
		}
	}
	return heads
}

// stackKey names a branch of a repo for stackedOn.
func stackKey(repo, branch string) string { return repo + "\x00" + branch }

// stacked reports the PR the item is stacked on — its base is the head
// branch of another of my open PRs in its repo — and whether there is one.
func stacked(it model.Item, heads map[string]model.Item) (model.Item, bool) {
	if it.Kind != model.KindPR || it.Fork || it.BaseBranch == "" || it.BaseBranch == it.HeadBranch {
		return model.Item{}, false
	}
	parent, ok := heads[stackKey(it.Repo, it.BaseBranch)]
	return parent, ok
}

// stackParentSettled reports whether the PR a stacked child merges into
// can take the commit that lands on its head branch: the merge is a push
// for every purpose GitHub enforces, so a parent sitting in the merge
// queue waits — the push would take it out mid-run, burning the queue's
// work (the rule coord.go applies to every step) — and a held,
// human-gated or draft parent is a person's to move, so its branch stays
// as they left it.
func stackParentSettled(parent model.Item, cfg config.AutoMergeConfig, humanGate string) bool {
	return !parent.InMergeQueue && !parent.Draft && !holdLabelled(parent, cfg) && !humanGated(parent, humanGate)
}

// holdLabelled reports whether the item carries the auto-merge hold label.
func holdLabelled(it model.Item, cfg config.AutoMergeConfig) bool {
	return slices.ContainsFunc(it.Labels, func(l string) bool {
		return strings.EqualFold(l, cfg.HoldLabel)
	})
}

// cleanRefusal reports GitHub refusing to arm auto-merge because the PR
// is already mergeable: nothing is pending for auto-merge to wait on.
func cleanRefusal(err error) bool {
	return err != nil && strings.Contains(err.Error(), "is in clean status")
}

// mergeReadyButState reports a PR that passes mergeNow's own checks
// (approved, threads clear, checks that ran and passed) apart from the
// merge state, which cleanRefusal has just shown to be CLEAN.
func mergeReadyButState(it model.Item) bool {
	return it.ReviewDecision == "APPROVED" && it.ThreadsClear() &&
		(it.CI == model.CIOK || it.CI == model.CINone) && it.ChecksRunning == 0 &&
		len(it.CancelledChecks) == 0
}

// cleanReady reports a PR GitHub calls CLEAN whose checks all pass.
func cleanReady(it model.Item) bool {
	return it.MergeState == "CLEAN" && (it.CI == model.CIOK || it.CI == model.CINone)
}

// unstableReady reports a PR GitHub calls UNSTABLE, mergeable with a check
// that isn't passing, where the base branch requires checks and none of
// the required ones fail: the failing checks are ones the rules don't
// require, so the merge isn't waiting on anything. Auto-merge can't
// be armed there (nothing is pending), so without this it never landed.
// A base branch that requires no checks can't tell which failures
// matter, so every failure still blocks there, as in ciMatters.
func unstableReady(it model.Item) bool {
	return it.MergeState == "UNSTABLE" && it.ChecksRequired && len(it.RequiredFails) == 0 &&
		it.CI != model.CIPending && len(it.CancelledChecks) == 0
}

// AutoMerge applies autoMergeAction to the items. Each PR state is tried
// once, so a refused call waits for the PR to change instead of repeating
// every refresh.
func (d *Dispatcher) AutoMerge(ctx context.Context, items []model.Item) []string {
	d.updateTrain(items)
	if !d.owns() {
		return nil
	}
	resolved := d.resolveDone(ctx, items)
	cfg := d.o().AutoMerge
	if !cfg.Enabled {
		return resolved
	}
	sup := resolved
	sup = append(sup, d.superviseAndRebuild(items)...)
	var runs []Run
	allRuns := func() []Run {
		if runs == nil {
			runs = d.Runs(ctx)
		}
		return runs
	}
	msgs := sup
	choreMsgs, approved := d.approveChores(ctx, items)
	msgs = append(msgs, choreMsgs...)
	heads := stackedOn(items)
	for _, it := range items {
		ref := it.Ref()
		if approved[ref] {
			// The bot approved it on this pass: the refresh's data predates
			// that approval, so count it here rather than wait a refresh.
			it.ReviewDecision = "APPROVED"
		}
		parent, stacked := stacked(it, heads)
		action := autoMergeActionFor(it, cfg, mergeOwned(it) || d.gatePassed(it), parent, stacked, d.o().HumanGate)
		why := ""
		if humanGated(it, d.o().HumanGate) {
			why = "it has the " + d.o().HumanGate + " label"
		} else if action != mergeNone || it.AutoMergeOn || it.InMergeQueue {
			why = runHold(ref, allRuns())
		}
		action = holdForRun(action, it, cfg, why)
		msgs = append(msgs, d.noteQueueLeft(it, cfg)...)
		if action == mergeNone {
			continue
		}
		// Merge is the pipeline's last step: while an agent is on the PR or
		// another step is due, don't arm or merge it, except to arm it ahead
		// of its review (armsAheadOfReview). Stopping is never held.
		if !action.stopping() {
			if d.reserved(ref) || d.queuedRef(ref) {
				continue
			}
			st := d.Stage(it, allRuns())
			if st.Holds() && !armsAheadOfReview(action, it, st, d.o().Tasks) {
				continue
			}
		}
		state := fmt.Sprintf("%s|%s|%s", action, it.HeadOID, it.UpdatedAt)
		d.mu.Lock()
		tried := d.mergeTried[ref] == state
		if !tried {
			d.mergeTried[ref] = state
		}
		d.mu.Unlock()
		if tried {
			continue
		}
		err := d.applyMerge(ctx, action, it, cfg)
		if err != nil && action == mergeEnable && cleanRefusal(err) && mergeReadyButState(it) &&
			(!stacked || stackParentSettled(parent, cfg, d.o().HumanGate)) {
			// GitHub won't arm a PR that is already mergeable (the data said
			// BLOCKED, but the approval it lacked has since landed): land it
			// now, as mergeNow would on the next refresh — and, like
			// mergeNow, only when a stacked parent can take the push.
			action = mergeNow
			if it.MergeQueue {
				action = mergeEnqueue
			}
			err = d.applyMerge(ctx, action, it, cfg)
		}
		if err != nil {
			msgs = append(msgs, fmt.Sprintf("auto-merge %s failed: %v", ref, err))
			continue
		}
		switch action {
		case mergeEnable:
			msgs = append(msgs, "auto-merge on for "+ref)
		case mergeDisable:
			if why != "" {
				msgs = append(msgs, "auto-merge off for "+ref+": "+why)
			} else {
				msgs = append(msgs, "auto-merge off for "+ref)
			}
		case mergeDequeue:
			if why != "" {
				msgs = append(msgs, "took "+ref+" out of the merge queue: "+why)
			} else {
				msgs = append(msgs, "took "+ref+" out of the merge queue")
			}
		case mergeNow:
			msgs = append(msgs, "merged "+ref)
		case mergeEnqueue:
			msgs = append(msgs, "added "+ref+" to the merge queue")
		}
	}
	msgs = append(msgs, d.updateHeads(ctx, allRuns)...)
	msgs = append(msgs, d.rebaseDependabot(ctx, items, allRuns)...)
	msgs = append(msgs, d.rerunCancelled(ctx, items, allRuns)...)
	return append(msgs, d.rearmBranches(ctx, allRuns)...)
}

// armsAheadOfReview reports whether auto-merge can be armed while a PR's
// stage holds it: the stage is its review, no other step is due, and the
// approval that review can give is still missing. GitHub then merges on the
// approval itself, whatever advisories come with it. Waiting for the review
// to end instead let its advisories start a feedback run on an approved PR,
// so whether a PR merged at once hung on its CI outlasting a refresh.
//
// Only arming goes ahead: a direct merge or an enqueue doesn't wait for
// GitHub's rules. An approved PR under another review waits for it, since
// arming could merge it before that review ends.
func armsAheadOfReview(action mergeAction, it model.Item, st Stage, tasks map[string]config.TaskConfig) bool {
	return action == mergeEnable && mine(it) && it.ReviewDecision != "APPROVED" && st.Task == TaskReview &&
		!slices.ContainsFunc(pipelineTasks(it, tasks), func(t Task) bool { return t != TaskReview })
}

// runHold is why a PR's latest finished gh-hud run keeps auto-merge off
// ("" when it doesn't): the run failed or left work behind, so merging now
// could drop its fixes (issue #14, dewey#157). A later clean run, or a
// re-inspection that finds nothing left, clears it. A live run holds the
// merge through its stage instead.
func runHold(ref string, runs []Run) string {
	var last *Run
	for i := range runs {
		r := &runs[i]
		if r.Ref != ref || r.FinishedAt == nil {
			continue
		}
		if last == nil || r.StartedAt.After(last.StartedAt) {
			last = r
		}
	}
	if last == nil {
		return ""
	}
	switch last.Status {
	case RunFailed:
		if last.HumanNeeded {
			return "the last " + string(last.Task) + " run asked a person to decide"
		}
		return "the last " + string(last.Task) + " run failed"
	case RunLeftWork:
		return "the last " + string(last.Task) + " run left work behind"
	}
	return ""
}

// holdForRun applies runHold's reason to an action: nothing is armed,
// queued or merged, a queued PR leaves the queue, and auto-merge already
// on is turned off.
func holdForRun(action mergeAction, it model.Item, cfg config.AutoMergeConfig, why string) mergeAction {
	if why == "" {
		return action
	}
	switch action {
	case mergeEnable, mergeNow, mergeEnqueue:
		return mergeNone
	case mergeNone:
		if it.Kind != model.KindPR || !mergeOwned(it) || !cfg.Covers(it.Repo) || it.NodeID == "" {
			return action
		}
		if it.InMergeQueue {
			return mergeDequeue
		}
		if it.AutoMergeOn {
			return mergeDisable
		}
	}
	return action
}

// noteQueueLeft reports, once per head commit, a PR of mine that left the
// merge queue without merging, and why. gh-hud doesn't put it back on the
// same commit (autoMergeAction); a ci or rebase run, or a person, moves it
// on (stageOf).
func (d *Dispatcher) noteQueueLeft(it model.Item, cfg config.AutoMergeConfig) []string {
	if it.Kind != model.KindPR || it.QueueLeft == "" || !mergeOwned(it) || !cfg.Covers(it.Repo) {
		return nil
	}
	key := "queue-left|" + it.Ref()
	d.mu.Lock()
	seen := d.mergeTried[key] == it.HeadOID
	d.mergeTried[key] = it.HeadOID
	d.mu.Unlock()
	if seen {
		return nil
	}
	return []string{it.Ref() + " left the merge queue: " + it.QueueLeftReason()}
}

func (d *Dispatcher) applyMerge(ctx context.Context, action mergeAction, it model.Item, cfg config.AutoMergeConfig) error {
	switch action {
	case mergeDisable:
		return d.graphql(ctx, disableAutoMergeMutation, map[string]any{"id": it.NodeID})
	case mergeDequeue:
		return d.graphql(ctx, dequeueMutation, map[string]any{"id": it.NodeID})
	case mergeEnqueue:
		return d.graphql(ctx, enqueueMutation, map[string]any{"id": it.NodeID, "head": it.HeadOID})
	case mergeNow:
		if it.MergeQueue {
			// Never bypass the queue, whatever decided to merge.
			return fmt.Errorf("the base branch requires the merge queue")
		}
		return d.graphql(ctx, mergeNowMutation, map[string]any{
			"id": it.NodeID, "method": strings.ToUpper(cfg.Method), "head": it.HeadOID,
		})
	}
	// Arming. On a merge-queue branch the queue's method decides how the
	// PR lands, so [auto_merge] method doesn't apply there.
	if it.MergeQueue {
		if it.QueueMethod == "" {
			return d.graphql(ctx, enableQueueAutoMergeMutation, map[string]any{"id": it.NodeID, "head": it.HeadOID})
		}
		return d.graphql(ctx, enableAutoMergeMutation, map[string]any{
			"id": it.NodeID, "method": strings.ToUpper(it.QueueMethod), "head": it.HeadOID,
		})
	}
	return d.graphql(ctx, enableAutoMergeMutation, map[string]any{
		"id": it.NodeID, "method": strings.ToUpper(cfg.Method), "head": it.HeadOID,
	})
}

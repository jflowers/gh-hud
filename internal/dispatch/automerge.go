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
)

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
// are skipped.
func autoMergeAction(it model.Item, cfg config.AutoMergeConfig) mergeAction {
	if it.Kind != model.KindPR || !mergeOwned(it) || !cfg.Covers(it.Repo) || it.NodeID == "" {
		return mergeNone
	}
	held := it.Draft || slices.ContainsFunc(it.Labels, func(l string) bool {
		return strings.EqualFold(l, cfg.HoldLabel)
	})
	if it.AutoMergeOn {
		if held {
			return mergeDisable
		}
		return mergeNone
	}
	if it.Dependabot() {
		return mergeNone // ship arms Dependabot PRs, never gh-hud
	}
	if held || !it.AutoMergeAllowed || it.RequiredReviews < 1 || it.Merge == "⚠️" || it.HeadOID == "" {
		return mergeNone
	}
	// GitHub refuses auto-merge when nothing is pending. An admin's direct
	// merge can bypass rules, so this path checks everything itself.
	if it.ReviewDecision == "APPROVED" && it.ThreadsClear() && (cleanReady(it) || unstableReady(it)) {
		return mergeNow
	}
	return mergeEnable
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
	cfg := d.o().AutoMerge
	if !cfg.Enabled || !d.owns() {
		return nil
	}
	sup := d.superviseAndRebuild(items)
	var runs []Run
	allRuns := func() []Run {
		if runs == nil {
			runs = d.Runs(ctx)
		}
		return runs
	}
	msgs := sup
	msgs = append(msgs, d.approveChores(ctx, items)...)
	for _, it := range items {
		action := autoMergeAction(it, cfg)
		ref := it.Ref()
		why := ""
		if humanGated(it, d.o().HumanGate) {
			why = "it has the " + d.o().HumanGate + " label"
		} else if action != mergeNone || it.AutoMergeOn {
			why = runHold(ref, allRuns())
		}
		action = holdForRun(action, it, cfg, why)
		if action == mergeNone {
			continue
		}
		// Merge is the pipeline's last step: while an agent is on the PR or
		// another step is due, don't arm or merge it. Disabling is never held.
		if action != mergeDisable {
			if d.reserved(ref) || d.queuedRef(ref) || d.Stage(it, allRuns()).Holds() {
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
		if err := d.applyMerge(ctx, action, it, cfg); err != nil {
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
		case mergeNow:
			msgs = append(msgs, "merged "+ref)
		}
	}
	msgs = append(msgs, d.updateHeads(ctx, allRuns)...)
	msgs = append(msgs, d.rebaseDependabot(ctx, items, allRuns)...)
	msgs = append(msgs, d.rerunCancelled(ctx, items, allRuns)...)
	return append(msgs, d.rearmBranches(ctx, allRuns)...)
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
		if last.Moot != "" {
			// Cancelled as no longer needed: only commits it left hold.
			if len(last.Left) > 0 {
				return "the last " + string(last.Task) + " run left work behind"
			}
			return ""
		}
		if last.HumanNeeded {
			return "the last " + string(last.Task) + " run asked a person to decide"
		}
		return "the last " + string(last.Task) + " run failed"
	case RunLeftWork:
		return "the last " + string(last.Task) + " run left work behind"
	}
	return ""
}

// holdForRun applies runHold's reason to an action: nothing is armed or
// merged, and auto-merge already on is turned off.
func holdForRun(action mergeAction, it model.Item, cfg config.AutoMergeConfig, why string) mergeAction {
	if why == "" {
		return action
	}
	switch action {
	case mergeEnable, mergeNow:
		return mergeNone
	case mergeNone:
		if it.AutoMergeOn && it.Kind == model.KindPR && mergeOwned(it) && cfg.Covers(it.Repo) && it.NodeID != "" {
			return mergeDisable
		}
	}
	return action
}

func (d *Dispatcher) applyMerge(ctx context.Context, action mergeAction, it model.Item, cfg config.AutoMergeConfig) error {
	if action == mergeDisable {
		return d.graphql(ctx, disableAutoMergeMutation, map[string]any{"id": it.NodeID})
	}
	query := enableAutoMergeMutation
	if action == mergeNow {
		query = mergeNowMutation
	}
	return d.graphql(ctx, query, map[string]any{
		"id":     it.NodeID,
		"method": strings.ToUpper(cfg.Method),
		"head":   it.HeadOID,
	})
}

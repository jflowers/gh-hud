package dispatch

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
)

var testMergeConfig = config.AutoMergeConfig{
	Enabled: true, Repos: []string{"unbound-force/dewey"}, Method: "squash", HoldLabel: "hold",
}

func mergeablePR() model.Item {
	return model.Item{
		Kind: model.KindPR, Cats: model.CatMy, Repo: "unbound-force/dewey", Num: 7,
		NodeID: "PR_1", HeadOID: "abc", Merge: " ", CI: model.CIPending,
		ReviewDecision: "REVIEW_REQUIRED", RequiredReviews: 1, MergeState: "BLOCKED", AutoMergeAllowed: true,
	}
}

func TestAutoMergeAction(t *testing.T) {
	approved := func(i *model.Item) {
		i.ReviewDecision, i.MergeState, i.CI = "APPROVED", "CLEAN", model.CIOK
	}
	// unstable is an approved PR whose only failing check the base branch
	// doesn't require (unbound-force's OSV-Scanner on the distill PRs).
	unstable := func(i *model.Item) {
		i.ReviewDecision, i.MergeState, i.CI = "APPROVED", "UNSTABLE", model.CIFail
		i.ChecksRequired = true
		i.FailingChecks = []string{"OSV-Scanner (plugin transitive)"}
	}
	cases := []struct {
		name   string
		change func(*model.Item)
		want   mergeAction
	}{
		{"waiting on rules", func(*model.Item) {}, mergeEnable},
		{"changes requested", func(i *model.Item) { i.ReviewDecision = "CHANGES_REQUESTED" }, mergeEnable},
		{"no review rule", func(i *model.Item) { i.RequiredReviews = 0 }, mergeNone},
		{"no review rule, changes requested", func(i *model.Item) {
			i.RequiredReviews, i.ReviewDecision, i.MergeState = 0, "CHANGES_REQUESTED", "CLEAN"
		}, mergeNone},
		{"no review rule, approved and clean", func(i *model.Item) { approved(i); i.RequiredReviews = 0 }, mergeNone},
		{"repo disallows auto-merge", func(i *model.Item) { i.AutoMergeAllowed = false }, mergeNone},
		{"someone else's pr", func(i *model.Item) { i.Cats = model.CatQueue }, mergeNone},
		{"repo not covered", func(i *model.Item) { i.Repo = "unbound-force/gaze" }, mergeNone},
		{"issue", func(i *model.Item) { i.Kind = model.KindIssue }, mergeNone},
		{"draft", func(i *model.Item) { i.Draft = true }, mergeNone},
		{"hold label", func(i *model.Item) { i.Labels = []string{"bug", "Hold"} }, mergeNone},
		{"conflict", func(i *model.Item) { i.Merge = "⚠️" }, mergeNone},
		{"no head commit", func(i *model.Item) { i.HeadOID = "" }, mergeNone},
		{"already on", func(i *model.Item) { i.AutoMergeOn = true }, mergeNone},
		{"on and held", func(i *model.Item) { i.AutoMergeOn, i.Labels = true, []string{"hold"} }, mergeDisable},
		{"on and draft", func(i *model.Item) { i.AutoMergeOn, i.Draft = true, true }, mergeDisable},
		{"approved and clean", approved, mergeNow},
		{"approved and clean, no checks", func(i *model.Item) { approved(i); i.CI = model.CINone }, mergeNow},
		{"approved, not clean", func(i *model.Item) { approved(i); i.MergeState = "BLOCKED" }, mergeEnable},
		{"approved, checks failing", func(i *model.Item) { approved(i); i.CI = model.CIFail }, mergeEnable},
		{"approved, open thread", func(i *model.Item) { approved(i); i.Thread, i.ThreadsRequired = 1, true }, mergeEnable},
		{"approved, open bot thread", func(i *model.Item) { approved(i); i.BotThread, i.ThreadsRequired = 1, true }, mergeEnable},
		{"approved, open thread the rules don't hold on", func(i *model.Item) { approved(i); i.Thread = 1 }, mergeNow},
		{"approved, threads past what's read", func(i *model.Item) { approved(i); i.ThreadsMore, i.ThreadsRequired = true, true }, mergeEnable},
		{"clean, not approved", func(i *model.Item) { i.MergeState = "CLEAN" }, mergeEnable},
		{"approved and held", func(i *model.Item) { approved(i); i.Labels = []string{"hold"} }, mergeNone},
		{"approved, unstable, only unrequired checks failing", unstable, mergeNow},
		{"approved, unstable, a required check failing", func(i *model.Item) {
			unstable(i)
			i.RequiredFails = []string{"Standardized CI OK"}
		}, mergeEnable},
		{"approved, unstable, no checks required", func(i *model.Item) { unstable(i); i.ChecksRequired = false }, mergeEnable},
		{"approved, unstable, checks still running", func(i *model.Item) { unstable(i); i.CI = model.CIPending }, mergeEnable},
		{"approved, unstable, a check cancelled", func(i *model.Item) {
			unstable(i)
			i.CancelledChecks = []string{"Build and Test"}
		}, mergeEnable},
		{"approved, unstable, open thread", func(i *model.Item) { unstable(i); i.Thread, i.ThreadsRequired = 1, true }, mergeEnable},
		{"unstable, not approved", func(i *model.Item) { unstable(i); i.ReviewDecision = "REVIEW_REQUIRED" }, mergeEnable},
		{"unstable and held", func(i *model.Item) { unstable(i); i.Labels = []string{"hold"} }, mergeNone},
		// fullsend-ai's main: a merge queue is required, so nothing merges directly.
		{"queue: approved and clean", func(i *model.Item) { approved(i); i.MergeQueue = true }, mergeEnqueue},
		{"queue: approved, unstable", func(i *model.Item) { unstable(i); i.MergeQueue = true }, mergeEnqueue},
		{"queue: waiting on rules", func(i *model.Item) { i.MergeQueue = true }, mergeEnable},
		{"queue: queued", func(i *model.Item) { approved(i); i.MergeQueue, i.InMergeQueue = true, true }, mergeNone},
		{"queue: queued and armed", func(i *model.Item) { i.MergeQueue, i.InMergeQueue, i.AutoMergeOn = true, true, true }, mergeNone},
		{"queue: queued and held", func(i *model.Item) {
			i.MergeQueue, i.InMergeQueue, i.Labels = true, true, []string{"hold"}
		}, mergeDequeue},
		{"queue: queued and drafted", func(i *model.Item) { i.MergeQueue, i.InMergeQueue, i.Draft = true, true, true }, mergeDequeue},
		{"queue: left on this head", func(i *model.Item) {
			approved(i)
			i.MergeQueue, i.QueueLeft = true, "failed_checks"
		}, mergeNone},
		{"queue: left on this head, not ready", func(i *model.Item) { i.MergeQueue, i.QueueLeft = true, "manual" }, mergeNone},
	}
	for _, tc := range cases {
		it := mergeablePR()
		tc.change(&it)
		if got := autoMergeAction(it, testMergeConfig); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
	off := testMergeConfig
	off.Enabled = false
	if got := autoMergeAction(mergeablePR(), off); got != mergeNone {
		t.Errorf("disabled: got %q", got)
	}
}

// GitHub's clean-status refusal is the one arming error that means a PR is
// ready now. cleanRefusal must match only that error, and mergeReadyButState
// must re-check every gate mergeNow would have checked, minus the merge
// state the refusal itself already proved. Each conjunct gets its own row,
// so deleting one from a predicate fails the row that names it.
func TestCleanRefusal(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil error", nil, false},
		{"unrelated error", errors.New("gh graphql: gh: exit status 1"), false},
		{"auth failure", errors.New("gh graphql: gh: Bad credentials: exit status 1"), false},
		{"clean status refusal", errors.New("gh graphql: gh: Pull request Pull request is in clean status: exit status 1"), true},
	}
	for _, tc := range cases {
		if got := cleanRefusal(tc.err); got != tc.want {
			t.Errorf("%s: got %t want %t", tc.name, got, tc.want)
		}
	}
}

func TestMergeReadyButState(t *testing.T) {
	// The refresh data predates the approval the bot just posted, so the
	// recorded state is stale; the refusal proved the PR clean since.
	ready := func(i *model.Item) {
		i.ReviewDecision, i.MergeState, i.CI = "APPROVED", "BLOCKED", model.CIOK
	}
	cases := []struct {
		name   string
		change func(*model.Item)
		want   bool
	}{
		{"approved, stale state", ready, true},
		{"approved, no checks", func(i *model.Item) { ready(i); i.CI = model.CINone }, true},
		{"approved, open thread the rules don't hold on", func(i *model.Item) { ready(i); i.Thread = 1 }, true},
		{"changes requested", func(i *model.Item) { ready(i); i.ReviewDecision = "CHANGES_REQUESTED" }, false},
		{"no review decision", func(i *model.Item) { ready(i); i.ReviewDecision = "" }, false},
		{"open thread", func(i *model.Item) { ready(i); i.Thread, i.ThreadsRequired = 1, true }, false},
		{"open bot thread", func(i *model.Item) { ready(i); i.BotThread, i.ThreadsRequired = 1, true }, false},
		{"threads past what's read", func(i *model.Item) { ready(i); i.ThreadsMore, i.ThreadsRequired = true, true }, false},
		{"checks pending", func(i *model.Item) { ready(i); i.CI = model.CIPending }, false},
		{"checks failing", func(i *model.Item) { ready(i); i.CI = model.CIFail }, false},
		{"a check still running", func(i *model.Item) { ready(i); i.ChecksRunning = 1 }, false},
		{"a check cancelled", func(i *model.Item) { ready(i); i.CancelledChecks = []string{"Test"} }, false},
	}
	for _, tc := range cases {
		it := mergeablePR()
		tc.change(&it)
		if got := mergeReadyButState(it); got != tc.want {
			t.Errorf("%s: got %t want %t", tc.name, got, tc.want)
		}
	}
}

// A PR stacked on another of mine has a base with no rules: gh-hud merges
// it into the PR below once it's approved and every check has passed, and
// otherwise leaves it alone (GitHub can't arm auto-merge there). The merge
// also waits for the PR below: it pushes a commit onto the parent's head
// branch, so a queued, held, human-gated or draft parent blocks it (#610).
func TestAutoMergeActionStacked(t *testing.T) {
	ready := func(i *model.Item) {
		i.RequiredReviews, i.ReviewDecision, i.MergeState, i.CI = 0, "APPROVED", "CLEAN", model.CIOK
	}
	// below builds the PR the child is stacked on; nil leaves it unstacked.
	below := func(change func(*model.Item)) *model.Item {
		p := mergeablePR()
		if change != nil {
			change(&p)
		}
		return &p
	}
	settled := below(nil)
	cases := []struct {
		name   string
		change func(*model.Item)
		below  *model.Item
		want   mergeAction
	}{
		{"approved and green", ready, settled, mergeNow},
		{"not stacked", ready, nil, mergeNone},
		{"not approved", func(i *model.Item) { ready(i); i.ReviewDecision = "" }, settled, mergeNone},
		{"changes requested", func(i *model.Item) { ready(i); i.ReviewDecision = "CHANGES_REQUESTED" }, settled, mergeNone},
		{"no checks yet", func(i *model.Item) { ready(i); i.CI = model.CINone }, settled, mergeNone},
		{"checks pending", func(i *model.Item) { ready(i); i.CI = model.CIPending }, settled, mergeNone},
		{"a check failing", func(i *model.Item) { ready(i); i.CI, i.MergeState = model.CIFail, "UNSTABLE" }, settled, mergeNone},
		{"a check still running", func(i *model.Item) { ready(i); i.ChecksRunning = 1 }, settled, mergeNone},
		{"a check cancelled", func(i *model.Item) { ready(i); i.CancelledChecks = []string{"Test"} }, settled, mergeNone},
		{"not clean", func(i *model.Item) { ready(i); i.MergeState = "BEHIND" }, settled, mergeNone},
		{"open thread", func(i *model.Item) { ready(i); i.Thread = 1 }, settled, mergeNone},
		{"open bot thread", func(i *model.Item) { ready(i); i.BotThread = 1 }, settled, mergeNone},
		{"threads past what's read", func(i *model.Item) { ready(i); i.ThreadsMore = true }, settled, mergeNone},
		{"open thread the rules hold on", func(i *model.Item) { ready(i); i.Thread, i.ThreadsRequired = 1, true }, settled, mergeNone},
		{"conflict", func(i *model.Item) { ready(i); i.Merge = "⚠️" }, settled, mergeNone},
		{"held", func(i *model.Item) { ready(i); i.Labels = []string{"hold"} }, settled, mergeNone},
		{"draft", func(i *model.Item) { ready(i); i.Draft = true }, settled, mergeNone},
		{"repo disallows auto-merge", func(i *model.Item) { ready(i); i.AutoMergeAllowed = false }, settled, mergeNone},
		{"merge-queue base", func(i *model.Item) { ready(i); i.MergeQueue = true }, settled, mergeNone},
		{"someone else's pr", func(i *model.Item) { ready(i); i.Cats = model.CatQueue }, settled, mergeNone},
		// A base with its own review rule goes the usual way.
		{"base requires review", func(i *model.Item) { ready(i); i.RequiredReviews = 1 }, settled, mergeNow},
		{"base requires review, waiting", func(*model.Item) {}, settled, mergeEnable},
		// The PR below's state gates the merge: merging the child pushes a
		// commit onto its head branch (#610).
		{"parent in the merge queue", ready, below(func(p *model.Item) { p.InMergeQueue = true }), mergeNone},
		{"parent held", ready, below(func(p *model.Item) { p.Labels = []string{"hold"} }), mergeNone},
		{"parent human-gated", ready, below(func(p *model.Item) { p.Labels = []string{"human-gate"} }), mergeNone},
		{"parent draft", ready, below(func(p *model.Item) { p.Draft = true }), mergeNone},
		{"base requires review, parent in the merge queue", func(i *model.Item) { ready(i); i.RequiredReviews = 1 }, below(func(p *model.Item) { p.InMergeQueue = true }), mergeNone},
		// Arming pushes nothing, so it waits on no parent.
		{"base requires review, parent held, waiting", func(*model.Item) {}, below(func(p *model.Item) { p.Labels = []string{"hold"} }), mergeEnable},
	}
	for _, tc := range cases {
		it := mergeablePR()
		tc.change(&it)
		var parent model.Item
		stacked := tc.below != nil
		if stacked {
			parent = *tc.below
		}
		if got := autoMergeActionFor(it, testMergeConfig, mergeOwned(it), parent, stacked, "human-gate"); got != tc.want {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestStacked(t *testing.T) {
	pr := func(num int, head, base string, change func(*model.Item)) model.Item {
		it := mergeablePR()
		it.Num, it.HeadBranch, it.BaseBranch = num, head, base
		if change != nil {
			change(&it)
		}
		return it
	}
	parent := pr(1, "release-cut", "master", nil)
	items := []model.Item{
		parent,
		pr(2, "someone-else", "master", func(i *model.Item) { i.Cats = model.CatQueue }),
		pr(3, "from-fork", "master", func(i *model.Item) { i.Fork = true }),
		pr(4, "elsewhere", "master", func(i *model.Item) { i.Repo = "unbound-force/gaze" }),
		{Kind: model.KindIssue, Repo: "unbound-force/dewey", Num: 5, Tagged: true, HeadBranch: "issue-branch"},
	}
	heads := stackedOn(items)
	cases := []struct {
		name   string
		it     model.Item
		want   bool
		parent model.Item
	}{
		{"on my open PR", pr(10, "release-due", "release-cut", nil), true, parent},
		{"on the default branch", pr(11, "feature", "master", nil), false, model.Item{}},
		{"on someone else's PR", pr(12, "mine", "someone-else", nil), false, model.Item{}},
		{"on a fork's branch name", pr(13, "mine", "from-fork", nil), false, model.Item{}},
		{"on a PR in another repo", pr(14, "mine", "elsewhere", nil), false, model.Item{}},
		{"on an issue's branch", pr(15, "mine", "issue-branch", nil), false, model.Item{}},
		{"from a fork", pr(16, "x", "release-cut", func(i *model.Item) { i.Fork = true }), false, model.Item{}},
		{"base unknown", pr(17, "x", "", nil), false, model.Item{}},
		{"its own head", parent, false, model.Item{}},
	}
	for _, tc := range cases {
		got, ok := stacked(tc.it, heads)
		if ok != tc.want {
			t.Errorf("%s: stacked = %v, want %v", tc.name, ok, tc.want)
			continue
		}
		if ok && got.Ref() != tc.parent.Ref() {
			t.Errorf("%s: parent = %s, want %s", tc.name, got.Ref(), tc.parent.Ref())
		}
	}
}

// AutoMerge finds the stack from the refresh itself and merges the PR on
// top directly, never arming GitHub's auto-merge for it — but only once
// the PR below can take the push: a parent in the merge queue (#610) or
// carrying the human-gate label holds the child's merge.
func TestAutoMergeStackedCalls(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.AutoMerge = testMergeConfig
	var calls []string
	d.graphql = func(_ context.Context, query string, vars map[string]any) error {
		calls = append(calls, query)
		id, _ := vars["id"].(string)
		head := map[string]string{"PR_2": "def", "PR_3": "ghi"}[id]
		if head == "" || vars["head"] != head || vars["method"] != "SQUASH" {
			t.Errorf("vars = %v", vars)
		}
		return nil
	}
	parent := mergeablePR()
	parent.HeadBranch, parent.BaseBranch, parent.AutoMergeOn = "release-cut", "master", true
	child := mergeablePR()
	child.Num, child.NodeID, child.HeadOID = 8, "PR_2", "def"
	child.HeadBranch, child.BaseBranch = "release-due", "release-cut"
	child.RequiredReviews, child.ReviewDecision, child.MergeState, child.CI = 0, "APPROVED", "CLEAN", model.CIOK

	ctx := context.Background()
	if got := d.AutoMerge(ctx, []model.Item{child}); len(got) != 0 || len(calls) != 0 {
		t.Fatalf("merged without the PR below in the refresh: msgs %v, calls %v", got, calls)
	}
	// The PR below is in the merge queue: merging the child would land a
	// commit on its head branch, taking it out mid-run, so the child waits.
	parent.InMergeQueue = true
	if got := d.AutoMerge(ctx, []model.Item{parent, child}); len(got) != 0 || len(calls) != 0 {
		t.Fatalf("merged under a queued parent: msgs %v, calls %v", got, calls)
	}
	// Out of the queue, the child merges.
	parent.InMergeQueue = false
	if got := d.AutoMerge(ctx, []model.Item{parent, child}); len(got) != 1 || got[0] != "merged unbound-force/dewey#8" {
		t.Fatalf("msgs = %v", got)
	}
	if len(calls) != 1 || calls[0] != mergeNowMutation {
		t.Errorf("calls = %v", calls)
	}
	// A human-gated parent (the dispatcher's own HumanGate option) holds
	// the next child the same way.
	d.opts.HumanGate = "human-gate"
	child.Num, child.NodeID, child.HeadOID = 9, "PR_3", "ghi"
	parent.AutoMergeOn, parent.Labels = false, []string{"human-gate"}
	if got := d.AutoMerge(ctx, []model.Item{parent, child}); len(got) != 0 || len(calls) != 1 {
		t.Fatalf("merged under a human-gated parent: msgs %v, calls %v", got, calls)
	}
	// The label off, the child merges.
	parent.AutoMergeOn, parent.Labels = true, nil
	if got := d.AutoMerge(ctx, []model.Item{parent, child}); len(got) != 1 || got[0] != "merged unbound-force/dewey#9" {
		t.Fatalf("msgs = %v", got)
	}
	if len(calls) != 2 || calls[1] != mergeNowMutation {
		t.Errorf("calls = %v", calls)
	}
}

// The clean-status fallback (GitHub refuses to arm a mergeable PR) lands a
// ready stacked PR directly — but not while the PR below can't take the
// push: a queued parent would leave the queue mid-run (#610).
func TestAutoMergeStackedCleanRefusalWaitsForParent(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.AutoMerge = testMergeConfig
	var calls []string
	d.graphql = func(_ context.Context, query string, vars map[string]any) error {
		calls = append(calls, query)
		if query == enableAutoMergeMutation {
			return errors.New("gh graphql: gh: Pull request Pull request is in clean status: exit status 1")
		}
		if vars["id"] != "PR_2" || vars["head"] != "def" || vars["method"] != "SQUASH" {
			t.Errorf("vars = %v", vars)
		}
		return nil
	}
	parent := mergeablePR()
	parent.HeadBranch, parent.BaseBranch, parent.AutoMergeOn, parent.InMergeQueue = "release-cut", "master", true, true
	child := mergeablePR()
	child.Num, child.NodeID, child.HeadOID = 8, "PR_2", "def"
	child.HeadBranch, child.BaseBranch = "release-due", "release-cut"
	// The base (the parent's head branch) has its own review rule, and the
	// refresh data predates the approval that cleared it.
	child.RequiredReviews, child.ReviewDecision, child.MergeState, child.CI = 1, "APPROVED", "BLOCKED", model.CIOK

	ctx := context.Background()
	msgs := d.AutoMerge(ctx, []model.Item{parent, child})
	want := "auto-merge unbound-force/dewey#8 failed: gh graphql: gh: Pull request Pull request is in clean status: exit status 1"
	if len(msgs) != 1 || msgs[0] != want {
		t.Fatalf("msgs = %q", msgs)
	}
	if len(calls) != 1 || calls[0] != enableAutoMergeMutation {
		t.Fatalf("calls = %v", calls)
	}
	// The parent out of the queue and the refresh showing the PR clean, it
	// merges, as mergeNow would have.
	parent.InMergeQueue = false
	child.MergeState = "CLEAN"
	msgs = d.AutoMerge(ctx, []model.Item{parent, child})
	if len(msgs) != 1 || msgs[0] != "merged unbound-force/dewey#8" {
		t.Fatalf("msgs = %q", msgs)
	}
	if len(calls) != 2 || calls[1] != mergeNowMutation {
		t.Errorf("calls = %v", calls)
	}
}

func TestAutoMergeCalls(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.AutoMerge = testMergeConfig
	var calls []string
	var failWith error
	d.graphql = func(_ context.Context, query string, vars map[string]any) error {
		calls = append(calls, query)
		if vars["id"] != "PR_1" {
			t.Errorf("vars = %v", vars)
		}
		if !strings.Contains(query, "disable") && (vars["method"] != "SQUASH" || vars["head"] != "abc") {
			t.Errorf("vars = %v", vars)
		}
		return failWith
	}
	ctx := context.Background()
	it := mergeablePR()

	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 1 || !strings.Contains(got[0], "auto-merge on") {
		t.Fatalf("msgs = %v", got)
	}
	if len(calls) != 1 || calls[0] != enableAutoMergeMutation {
		t.Fatalf("calls = %v", calls)
	}

	// The same state is not tried again, even though the PR still qualifies.
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 0 || len(calls) != 1 {
		t.Fatalf("retried: msgs %v, calls %d", got, len(calls))
	}

	// A refusal is reported once, not on every refresh.
	it.Num = 8
	failWith = errors.New("refused")
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 1 || !strings.Contains(got[0], "failed: refused") {
		t.Fatalf("msgs = %v", got)
	}
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 0 {
		t.Fatalf("refusal repeated: %v", got)
	}
	failWith = nil

	it.Num = 9
	it.ReviewDecision, it.MergeState, it.CI = "APPROVED", "CLEAN", model.CIOK
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 1 || !strings.Contains(got[0], "merged") {
		t.Fatalf("msgs = %v", got)
	}
	if calls[len(calls)-1] != mergeNowMutation {
		t.Errorf("last call = %s", calls[len(calls)-1])
	}

	it.Num = 10
	it.AutoMergeOn, it.Labels = true, []string{"hold"}
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 1 || !strings.Contains(got[0], "auto-merge off") {
		t.Fatalf("msgs = %v", got)
	}
	if calls[len(calls)-1] != disableAutoMergeMutation {
		t.Errorf("last call = %s", calls[len(calls)-1])
	}
}

// On a merge-queue branch gh-hud enqueues instead of merging, arms
// auto-merge with the queue's method (or none), never calls
// mergePullRequest, and reports a PR that left the queue once.
func TestAutoMergeQueueCalls(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.AutoMerge = testMergeConfig
	type call struct {
		query string
		vars  map[string]any
	}
	var calls []call
	d.graphql = func(_ context.Context, query string, vars map[string]any) error {
		if query == mergeNowMutation {
			t.Errorf("merged directly on a merge-queue branch: %v", vars)
		}
		calls = append(calls, call{query, vars})
		return nil
	}
	ctx := context.Background()
	last := func() call { return calls[len(calls)-1] }

	it := mergeablePR()
	it.MergeQueue = true
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 1 || got[0] != "auto-merge on for unbound-force/dewey#7" {
		t.Fatalf("msgs = %v", got)
	}
	if c := last(); c.query != enableQueueAutoMergeMutation || c.vars["head"] != "abc" || c.vars["method"] != nil {
		t.Errorf("arm with no known queue method: %+v", c)
	}

	it.Num, it.QueueMethod = 8, "MERGE" // the queue merges with MERGE, [auto_merge] says squash
	d.AutoMerge(ctx, []model.Item{it})
	if c := last(); c.query != enableAutoMergeMutation || c.vars["method"] != "MERGE" {
		t.Errorf("arm with the queue's method: %+v", c)
	}

	it.Num = 9
	it.ReviewDecision, it.MergeState, it.CI = "APPROVED", "CLEAN", model.CIOK
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 1 || got[0] != "added unbound-force/dewey#9 to the merge queue" {
		t.Fatalf("msgs = %v", got)
	}
	if c := last(); c.query != enqueueMutation || c.vars["head"] != "abc" || c.vars["id"] != "PR_1" {
		t.Errorf("enqueue: %+v", c)
	}

	it.Num, it.InMergeQueue, it.Labels = 10, true, []string{"hold"}
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 1 || got[0] != "took unbound-force/dewey#10 out of the merge queue" {
		t.Fatalf("msgs = %v", got)
	}
	if c := last(); c.query != dequeueMutation {
		t.Errorf("dequeue: %+v", c)
	}

	// Left the queue: reported once per head, and not put back.
	n := len(calls)
	it.Num, it.InMergeQueue, it.Labels, it.QueueLeft = 11, false, nil, "failed_checks"
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 1 || got[0] != "unbound-force/dewey#11 left the merge queue: failed checks" {
		t.Fatalf("msgs = %v", got)
	}
	if got := d.AutoMerge(ctx, []model.Item{it}); len(got) != 0 {
		t.Errorf("reported again: %v", got)
	}
	if len(calls) != n {
		t.Errorf("put back in the queue: %+v", calls[n:])
	}

	// Whatever asks for a direct merge, the queue isn't bypassed.
	if err := d.applyMerge(ctx, mergeNow, it, testMergeConfig); err == nil {
		t.Error("direct merge allowed on a merge-queue branch")
	}
}

func TestAutoMergeOffByDefault(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.graphql = func(context.Context, string, map[string]any) error {
		t.Error("graphql called with auto-merge off")
		return nil
	}
	if got := d.AutoMerge(context.Background(), []model.Item{mergeablePR()}); got != nil {
		t.Errorf("msgs = %v", got)
	}
}

func TestRunHold(t *testing.T) {
	ref := "unbound-force/dewey#7"
	t0 := time.Now().Add(-3 * time.Hour)
	at := func(h int) *time.Time { x := t0.Add(time.Duration(h) * time.Hour); return &x }
	run := func(h int, st RunStatus) Run {
		return Run{Ref: ref, Task: TaskFeedback, Status: st, StartedAt: *at(h), FinishedAt: at(h)}
	}
	cases := []struct {
		name string
		runs []Run
		want string
	}{
		{"no runs", nil, ""},
		{"clean", []Run{run(0, RunOK)}, ""},
		{"failed", []Run{run(0, RunFailed)}, "the last feedback run failed"},
		{"left work", []Run{run(0, RunLeftWork)}, "the last feedback run left work behind"},
		{"a later clean run clears it", []Run{run(1, RunOK), run(0, RunLeftWork)}, ""},
		{"a later failure counts", []Run{run(0, RunOK), run(1, RunFailed)}, "the last feedback run failed"},
		{"another PR's run", []Run{{Ref: "unbound-force/dewey#8", Status: RunFailed, StartedAt: t0, FinishedAt: at(0)}}, ""},
		{"a live run is the stage's business", []Run{{Ref: ref, Status: RunRunning, StartedAt: *at(2)}, run(0, RunOK)}, ""},
	}
	for _, tc := range cases {
		if got := runHold(ref, tc.runs); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	human := run(0, RunFailed)
	human.HumanNeeded = true
	if got := runHold(ref, []Run{human}); got != "the last feedback run asked a person to decide" {
		t.Errorf("human-needed: %q", got)
	}
}

func TestHoldForRun(t *testing.T) {
	it := mergeablePR()
	why := "the last feedback run left work behind"
	for _, a := range []mergeAction{mergeEnable, mergeNow} {
		if got := holdForRun(a, it, testMergeConfig, why); got != mergeNone {
			t.Errorf("%s held = %q, want none", a, got)
		}
	}
	if got := holdForRun(mergeEnable, it, testMergeConfig, ""); got != mergeEnable {
		t.Errorf("no hold changed the action: %q", got)
	}
	it.AutoMergeOn = true
	if got := holdForRun(mergeNone, it, testMergeConfig, why); got != mergeDisable {
		t.Errorf("on and held = %q, want disable", got)
	}
	if got := holdForRun(mergeEnqueue, it, testMergeConfig, why); got != mergeNone {
		t.Errorf("enqueue held = %q, want none", got)
	}
	it.InMergeQueue = true
	if got := holdForRun(mergeNone, it, testMergeConfig, why); got != mergeDequeue {
		t.Errorf("queued and held = %q, want dequeue", got)
	}
	it.InMergeQueue = false
	it.Cats = model.CatQueue // someone else's PR: not ours to turn off
	if got := holdForRun(mergeNone, it, testMergeConfig, why); got != mergeNone {
		t.Errorf("someone else's PR = %q, want none", got)
	}
}

// dewey#157: a feedback run left unpushed fixes and auto-merge still went
// on. Now the PR waits, and auto-merge already on is turned off.
func TestAutoMergeWaitsOnALeftWorkRun(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	d.opts.AutoMerge = testMergeConfig
	var calls []string
	d.graphql = func(_ context.Context, query string, _ map[string]any) error {
		calls = append(calls, query)
		return nil
	}
	it := mergeablePR()
	done := time.Now().Add(-time.Hour)
	code := 0
	d.records = []Record{{
		Task: TaskFeedback, Ref: it.Ref(), Repo: it.Repo, Num: it.Num, Dir: t.TempDir(),
		StartedAt: done.Add(-time.Minute), FinishedAt: &done, ExitCode: &code, InspectedAt: &done,
		Left: []string{"unpushed 27a8949 fix(vault): size store-merge allocation"},
	}}
	runs := d.Runs(context.Background())
	if len(runs) != 1 || runs[0].Status != RunLeftWork {
		t.Fatalf("runs = %+v, want one left-work run", runs)
	}
	if got := d.AutoMerge(context.Background(), []model.Item{it}); len(got) != 0 || len(calls) != 0 {
		t.Fatalf("armed despite left work: msgs %v calls %d", got, len(calls))
	}
	it.AutoMergeOn = true
	got := d.AutoMerge(context.Background(), []model.Item{it})
	if len(got) != 1 || got[0] != "auto-merge off for unbound-force/dewey#7: the last feedback run left work behind" {
		t.Fatalf("msgs = %q", got)
	}
	if len(calls) != 1 || calls[0] != disableAutoMergeMutation {
		t.Errorf("calls = %v", calls)
	}
}

// A PR of mine is armed while its review is due or running, so GitHub
// merges it on the approval. Nothing else gets ahead of a step.
func TestAutoMerge_ArmsAheadOfReview(t *testing.T) {
	const armed = "auto-merge on for unbound-force/dewey#7"
	ready := func(i *model.Item) { i.ReviewDecision, i.MergeState, i.CI = "APPROVED", "CLEAN", model.CIOK }
	cases := []struct {
		name    string
		mod     func(*model.Item)
		running Task
		want    string // the one message, "" for no call at all
	}{
		{"review due", nil, "", armed},
		{"review running", nil, TaskReview, armed},
		{"changes requested, review due", func(i *model.Item) { i.ReviewDecision = "CHANGES_REQUESTED" }, "", armed},
		{"feedback due too", func(i *model.Item) { i.ThreadOpen = 1 }, "", ""},
		{"feedback due under a running review", func(i *model.Item) { i.ThreadOpen = 1 }, TaskReview, ""},
		{"feedback running", nil, TaskFeedback, ""},
		{"approved, checks pending, another review running", func(i *model.Item) { i.ReviewDecision = "APPROVED" }, TaskReview, ""},
		{"ready to merge, another review running", ready, TaskReview, ""},
		{"held", func(i *model.Item) { i.Labels = []string{"hold"} }, TaskReview, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d := newTestDispatcher(t, "refuse")
			d.opts.AutoMerge = testMergeConfig
			d.opts.Tasks = map[string]config.TaskConfig{
				"feedback": {Command: "/f {num}", Auto: true},
				"review":   {Command: "/v {num}", Auto: true},
			}
			var calls []string
			d.graphql = func(_ context.Context, query string, _ map[string]any) error {
				calls = append(calls, query)
				return nil
			}
			it := mergeablePR()
			it.Cats |= model.CatQueue
			if tc.mod != nil {
				tc.mod(&it)
			}
			if tc.running != "" {
				// Not finished yet, so the stage counts it as running.
				d.records = []Record{{
					Task: tc.running, Ref: it.Ref(), Repo: it.Repo, Num: it.Num, Dir: t.TempDir(),
					StartedAt: time.Now().Add(-time.Minute),
				}}
				if st := d.Stage(it, d.Runs(context.Background())); st != (Stage{Kind: StageRunning, Task: tc.running}) {
					t.Fatalf("stage = %+v, want %s running", st, tc.running)
				}
			}
			got := d.AutoMerge(context.Background(), []model.Item{it})
			if tc.want == "" {
				if len(got) != 0 || len(calls) != 0 {
					t.Fatalf("msgs = %q, calls = %q; want neither", got, calls)
				}
				return
			}
			if !slices.Equal(got, []string{tc.want}) || !slices.Equal(calls, []string{enableAutoMergeMutation}) {
				t.Errorf("msgs = %q, calls = %q; want %q and one enable", got, calls, tc.want)
			}
		})
	}
}

// Only arming, and only of my own PRs, goes ahead of a review: a direct
// merge or an enqueue never does, and a PR auto-merge may act on for another
// reason (fullsend's, past the gate) waits for it.
func TestArmsAheadOfReview_OnlyArmsMine(t *testing.T) {
	st := Stage{Kind: StageRunning, Task: TaskReview}
	it := mergeablePR()
	if !armsAheadOfReview(mergeEnable, it, st, nil) {
		t.Error("my PR waits for its review")
	}
	for _, action := range []mergeAction{mergeNow, mergeEnqueue} {
		if armsAheadOfReview(action, it, st, nil) {
			t.Errorf("%s went ahead of the review", action)
		}
	}
	it.Cats = model.CatQueue
	if armsAheadOfReview(mergeEnable, it, st, nil) {
		t.Error("someone else's PR was armed ahead of its review")
	}
}

// On my PRs whose base requires resolved threads, the done threads are
// resolved once each; a PR elsewhere, or someone else's, is left alone.
func TestResolveDoneThreads(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	var ids []string
	d.graphql = func(_ context.Context, query string, vars map[string]any) error {
		if query != resolveThreadMutation {
			t.Errorf("query = %s", query)
		}
		ids = append(ids, vars["id"].(string))
		return nil
	}
	mine := mergeablePR()
	mine.ThreadsRequired, mine.DoneThreads = true, []string{"T1", "T2"}
	notRequired := mergeablePR()
	notRequired.Num, notRequired.DoneThreads = 8, []string{"T3"}
	theirs := mergeablePR()
	theirs.Num, theirs.Cats, theirs.ThreadsRequired, theirs.DoneThreads = 9, model.CatRQ, true, []string{"T4"}
	items := []model.Item{mine, notRequired, theirs}

	msgs := d.resolveDone(context.Background(), items)
	if strings.Join(ids, ",") != "T1,T2" {
		t.Errorf("resolved %v, want T1,T2", ids)
	}
	if len(msgs) != 1 || !strings.Contains(msgs[0], "resolved 2") {
		t.Errorf("msgs = %v", msgs)
	}
	ids = nil
	if msgs := d.resolveDone(context.Background(), items); len(ids) != 0 || len(msgs) != 0 {
		t.Errorf("second pass resolved %v (%v); want nothing", ids, msgs)
	}
}

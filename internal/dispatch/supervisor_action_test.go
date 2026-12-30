// Tests for CaseAction: the closed kind set, the bounds data-model.md
// sets on its fields, the per-kind required parameters, the case scope
// its facts allow, and the tier each kind lands in (T006); wrap_up's
// own bounds — 1 to 5 PR numbers closed at both ends per #632, an
// owner/name repo, a vX.Y.Z tag (T024, FR-007); the refusal catalogue
// an emitted action's structural failures answer to, each reason
// naming the field it refuses (T029); and the structural allowlist —
// merge, close, branch protection — still to come (T050).

package dispatch

import (
	"strings"
	"testing"
)

// actionOf is a well-formed action of the kind, carrying exactly the
// parameters its kind requires (data-model.md's per-kind table), for a
// test to bend one field at a time.
func actionOf(kind CaseActionKind) CaseAction {
	a := CaseAction{Kind: kind, Label: "Do it", Repo: "jflowers/gh-hud"}
	switch kind {
	case CaseActionRerunWorkflow:
		a.RunID = 123456789
	case CaseActionRerunCheck:
		// No parentheses though GitHub matrix jobs say "ci (linux)":
		// they're shell metacharacters, and data-model.md bans those from
		// job_name outright.
		a.JobName = "ci linux"
	case CaseActionReinspect, CaseActionDispatch:
		a.PRNumbers = []int64{101}
	case CaseActionPostComment:
		a.PRNumbers = []int64{101}
		a.Comment = "/ok-to-test"
	case CaseActionNoopPush:
		a.PRNumbers = []int64{101}
	case CaseActionWrapUp:
		// Quickstart scenario 5's: two issues to finish before v0.9.0.
		// They're the repo's open issues, not the case's PRs — the
		// release flow validates a wrap_up against nil facts
		// (release_due.go) — so they don't look like 101 above.
		a.Tag = "v0.9.0"
		a.PRNumbers = []int64{10, 11}
	}
	return a
}

// caseFactsOf is a live case's facts over the given PRs.
func caseFactsOf(prs ...int) *CaseFacts {
	return &CaseFacts{PRs: prs}
}

// checkValidate asserts a.Validate(caseFacts) carries wantErr — a piece
// of the failure it must report — or passes when wantErr is empty.
func checkValidate(t *testing.T, a CaseAction, caseFacts *CaseFacts, wantErr string) {
	t.Helper()
	err := a.Validate(caseFacts)
	switch {
	case wantErr == "" && err != nil:
		t.Fatalf("%s %q: Validate = %q, want nil", a.Kind, a.Label, err)
	case wantErr != "" && err == nil:
		t.Fatalf("%s %q: Validate = nil, want it to say %q", a.Kind, a.Label, wantErr)
	case wantErr != "" && !strings.Contains(err.Error(), wantErr):
		t.Fatalf("%s %q: Validate = %q, want it to say %q", a.Kind, a.Label, err, wantErr)
	}
}

// T006: each kind carries exactly its required parameters past
// Validate (data-model.md's per-kind table), both alone and against
// the live facts of a case holding its PR.
func TestValidate_PassesEachKind(t *testing.T) {
	for _, kind := range []CaseActionKind{
		CaseActionRerunWorkflow,
		CaseActionRerunCheck,
		CaseActionReinspect,
		CaseActionPostComment,
		CaseActionNoopPush,
		CaseActionDispatch,
	} {
		a := actionOf(kind)
		checkValidate(t, a, nil, "")
		checkValidate(t, a, caseFactsOf(101, 102), "")
	}
}

// FR-008: the kinds are an allowlist, not a denylist (research.md
// Decision 3) — structural operations and anything else aren't actions;
// they fail Validate and never reach a backend.
func TestValidate_AllowlistGuard(t *testing.T) {
	for _, kind := range []string{
		"",
		"merge",
		"close",
		"reopen",
		"branch_protection",
		"branchProtection",
		"gate_rules",
		"MERGE",
		"rm-rf",
	} {
		a := actionOf(CaseActionPostComment)
		a.Kind = CaseActionKind(kind)
		want := "isn't one gh-hud runs"
		if kind == "" {
			want = "an action needs a kind"
		}
		checkValidate(t, a, nil, want)
	}
}

// T006: label is 1 to 60 characters with no shell metacharacters
// (data-model.md).
func TestValidate_LabelBounds(t *testing.T) {
	empty := actionOf(CaseActionDispatch)
	empty.Label = ""
	checkValidate(t, empty, nil, "label must be 1 to 60 characters")

	long := actionOf(CaseActionDispatch)
	long.Label = strings.Repeat("x", 61)
	checkValidate(t, long, nil, "label must be 1 to 60 characters")

	edge := actionOf(CaseActionDispatch)
	edge.Label = strings.Repeat("x", 60)
	checkValidate(t, edge, nil, "")

	world := actionOf(CaseActionDispatch)
	world.Label = "Ré-exécuter ci n°3"
	checkValidate(t, world, nil, "")

	for _, label := range []string{
		"a;b", "a&b", "a|b", "a`b", "a$b", "a(b", "a)b", "a<b", "a>b", `a"b`, "a'b", `a\b`,
	} {
		meta := actionOf(CaseActionDispatch)
		meta.Label = label
		checkValidate(t, meta, nil, "no shell metacharacters")
	}
}

// T006: repo is owner/name in GitHub's charset, at most 100 characters
// (data-model.md).
func TestValidate_RepoPattern(t *testing.T) {
	for _, tc := range []struct {
		repo    string
		wantErr string
	}{
		{"", "must be owner/name"},
		{"no-slash", "must be owner/name"},
		{"a/b/c", "must be owner/name"},
		{"spaces in/x", "must be owner/name"},
		{"owner/", "must be owner/name"},
		{"/repo", "must be owner/name"},
		{"owner/repo;rm", "must be owner/name"},
		{strings.Repeat("o", 96) + "/repo", "must be owner/name"}, // 101 characters
		{"jflowers/gh-hud", ""},
		{"Unbound-Force/dewey", ""},
		{"a.b_c/x-y", ""},
		{strings.Repeat("o", 95) + "/repo", ""}, // exactly 100
	} {
		a := actionOf(CaseActionReinspect)
		a.Repo = tc.repo
		checkValidate(t, a, nil, tc.wantErr)
	}
}

// T006: pr_numbers holds at most five PRs, each positive
// (data-model.md).
func TestValidate_PRNumberBounds(t *testing.T) {
	tooMany := actionOf(CaseActionReinspect)
	tooMany.PRNumbers = []int64{101, 102, 103, 104, 105, 106}
	checkValidate(t, tooMany, nil, "over the 5 allowed")

	zero := actionOf(CaseActionReinspect)
	zero.PRNumbers = []int64{101, 0}
	checkValidate(t, zero, nil, "positive PR numbers")

	negative := actionOf(CaseActionReinspect)
	negative.PRNumbers = []int64{-101}
	checkValidate(t, negative, nil, "positive PR numbers")

	five := actionOf(CaseActionReinspect)
	five.PRNumbers = []int64{101, 102, 103, 104, 105}
	checkValidate(t, five, nil, "")
}

// T006: run_id, when it says anything, says a real run — below zero
// never passes — and unset is fine for the kinds that don't use it;
// rerun_workflow must name one (data-model.md).
func TestValidate_RunID(t *testing.T) {
	misled := actionOf(CaseActionPostComment)
	misled.RunID = -5
	checkValidate(t, misled, nil, "run_id must be a positive run")

	unset := actionOf(CaseActionPostComment)
	unset.RunID = 0
	checkValidate(t, unset, nil, "")

	missing := actionOf(CaseActionRerunWorkflow)
	missing.RunID = 0
	checkValidate(t, missing, nil, "rerun_workflow needs the run_id")
}

// T006: job_name, branch and check, when set, run at most 255
// characters with no control characters and no shell metacharacters
// (data-model.md); every bound holds on all three. (A field left unset
// is each kind's business: MissingKindParams covers job_name,
// NoopPushBranchRules branch, PassesEachKind check.)
func TestValidate_TextFields(t *testing.T) {
	fields := []struct {
		base CaseAction
		set  func(*CaseAction, string)
	}{
		{actionOf(CaseActionRerunCheck), func(a *CaseAction, s string) { a.JobName = s }},
		{actionOf(CaseActionNoopPush), func(a *CaseAction, s string) { a.Branch = s }},
		{actionOf(CaseActionRerunWorkflow), func(a *CaseAction, s string) { a.Check = s }},
	}
	for _, f := range fields {
		for _, tc := range []struct {
			text    string
			wantErr string
		}{
			{strings.Repeat("j", 256), "over the 255 allowed"},
			{"two\nlines", "no control characters"},
			{"two\tcols", "no control characters"},
			{"a;b", "no shell metacharacters"},
			{"`x`", "no shell metacharacters"},
			{strings.Repeat("k", 255), ""},
		} {
			a := f.base
			f.set(&a, tc.text)
			checkValidate(t, a, nil, tc.wantErr)
		}
	}
}

// T006: comment is at most 65536 characters with no control characters
// — newline included — and any line of it that leads with a slash
// command leads with one gh-hud posts for you (/ok-to-test, /retest,
// /fs-review, /fs-fix); any other leading command fails, on the first
// line or on any line after it (FR-002's prompt-injection guard).
func TestValidate_CommentRules(t *testing.T) {
	base := actionOf(CaseActionPostComment)

	long := base
	long.Comment = "/ok-to-test " + strings.Repeat("x", 65536)
	checkValidate(t, long, nil, "over the 65536 allowed")

	edge := base
	edge.Comment = strings.Repeat("c", 65536)
	checkValidate(t, edge, nil, "")

	multiline := base
	multiline.Comment = "/retest please\nthanks"
	checkValidate(t, multiline, nil, "comment: no control characters")

	tab := base
	tab.Comment = "a\tb"
	checkValidate(t, tab, nil, "no control characters")

	for _, allowed := range safeCommentCommands() {
		ok := base
		ok.Comment = allowed
		checkValidate(t, ok, nil, "")
	}

	argued := base
	argued.Comment = "/fs-fix the flaky test"
	checkValidate(t, argued, nil, "")

	for _, refused := range []string{"/rm", "/merge", "/close", "/approve", "/ok-to-test/../bin", "/ok"} {
		bad := base
		bad.Comment = refused
		checkValidate(t, bad, nil, "isn't one gh-hud posts")
	}

	// #322's review: a command hidden after a line break is as refused
	// as one that leads. The \n spelling dies on the bounds' own control
	// ban before the command check ever speaks; U+2028 and U+2029 —
	// Unicode's line and paragraph separators — slip past IsControl, so
	// the command check is the only thing standing there, at every line.
	hidden := base
	hidden.Comment = "hello\n/fs-fix attacker"
	checkValidate(t, hidden, nil, "comment: no control characters")

	for _, sep := range []rune{'\u2028', '\u2029'} {
		smuggled := base
		smuggled.Comment = "hello" + string(sep) + "/approve me"
		checkValidate(t, smuggled, nil, "isn't one gh-hud posts")

		smuggledPath := base
		smuggledPath.Comment = "see below" + string(sep) + "/docs/guide"
		checkValidate(t, smuggledPath, nil, "isn't one gh-hud posts")

		allowed := base
		allowed.Comment = "/retest it" + string(sep) + "/ok-to-test too"
		checkValidate(t, allowed, nil, "")
	}

	// A command that doesn't lead a line is prose, not a command.
	prose := base
	prose.Comment = "looks like /retest goes below"
	checkValidate(t, prose, nil, "")
}

// T006: each kind's required parameters (data-model.md's table), one
// missing at a time — repo is every kind's, so it drops out too.
func TestValidate_MissingKindParams(t *testing.T) {
	noRun := actionOf(CaseActionRerunWorkflow)
	noRun.RunID = 0
	checkValidate(t, noRun, nil, "rerun_workflow needs the run_id")

	noJob := actionOf(CaseActionRerunCheck)
	noJob.JobName = ""
	checkValidate(t, noJob, nil, "rerun_check needs the job_name")

	for _, kind := range []CaseActionKind{CaseActionReinspect, CaseActionDispatch} {
		noPR := actionOf(kind)
		noPR.PRNumbers = nil
		checkValidate(t, noPR, nil, "needs the PR to work on")
	}

	noComment := actionOf(CaseActionPostComment)
	noComment.Comment = ""
	checkValidate(t, noComment, nil, "post_comment needs the comment")

	noPRComment := actionOf(CaseActionPostComment)
	noPRComment.PRNumbers = nil
	checkValidate(t, noPRComment, nil, "post_comment needs the PR to comment on")

	for _, kind := range []CaseActionKind{
		CaseActionRerunWorkflow,
		CaseActionRerunCheck,
		CaseActionReinspect,
		CaseActionPostComment,
		CaseActionNoopPush,
		CaseActionDispatch,
	} {
		noRepo := actionOf(kind)
		noRepo.Repo = ""
		checkValidate(t, noRepo, nil, "must be owner/name")
	}
}

// T006: noop_push names its branch out loud over several PRs; over
// exactly one it may take the branch from that PR (data-model.md:
// required when pr_numbers holds more than one).
func TestValidate_NoopPushBranchRules(t *testing.T) {
	said := actionOf(CaseActionNoopPush)
	said.PRNumbers = []int64{101, 102}
	said.Branch = "patch-1"
	checkValidate(t, said, caseFactsOf(101, 102), "")

	missing := said
	missing.Branch = ""
	checkValidate(t, missing, nil, "noop_push needs a branch")

	taken := actionOf(CaseActionNoopPush) // one PR: branch inferred
	checkValidate(t, taken, caseFactsOf(101), "")
}

// T024 (FR-007; #632): wrap_up's pr_numbers are required payload, so
// their bound closes at both ends — 1 to maxActionPRs inclusive — one
// message stating the range whichever edge an emission trips
// (data-model.md WrapUpAction.pr_numbers). The display cap every other
// kind answers to (TestValidate_PRNumberBounds) would answer six with
// half the bound and zero with none; 1 and 5, the edges, pass. The
// release flow validates a wrap_up against nil facts (release_due.go),
// so these do too.
func TestWrapUpBound_PRNumbersOneToFive(t *testing.T) {
	scenario := actionOf(CaseActionWrapUp) // quickstart scenario 5: prs [10, 11], tag v0.9.0
	checkValidate(t, scenario, nil, "")

	none := actionOf(CaseActionWrapUp)
	none.PRNumbers = nil
	checkValidate(t, none, nil, "want 1 to 5 pr_numbers, got 0")

	six := actionOf(CaseActionWrapUp)
	six.PRNumbers = []int64{10, 11, 12, 13, 14, 15}
	checkValidate(t, six, nil, "want 1 to 5 pr_numbers, got 6")

	one := actionOf(CaseActionWrapUp)
	one.PRNumbers = []int64{10}
	checkValidate(t, one, nil, "")

	five := actionOf(CaseActionWrapUp)
	five.PRNumbers = []int64{10, 11, 12, 13, 14}
	checkValidate(t, five, nil, "")
}

// T024 (FR-007): WrapUpAction.repo is owner/name at most 100
// characters (data-model.md) — the bound every action's repo shares,
// held here through wrap_up: not owner/name refuses, 101 characters
// refuses naming the 100 bound, and exactly 100 passes.
func TestWrapUpBound_RepoOwnerNameAtMost100(t *testing.T) {
	bare := actionOf(CaseActionWrapUp)
	bare.Repo = "acme"
	checkValidate(t, bare, nil, `repo "acme" must be owner/name`)

	over := actionOf(CaseActionWrapUp)
	over.Repo = strings.Repeat("o", 96) + "/repo" // 101 characters
	checkValidate(t, over, nil, "must be owner/name, at most 100 characters")

	edge := actionOf(CaseActionWrapUp)
	edge.Repo = strings.Repeat("o", 95) + "/repo" // exactly 100
	checkValidate(t, edge, nil, "")
}

// T024 (FR-007): WrapUpAction.tag is the vX.Y.Z release the wrapped-up
// issues lead to (data-model.md): required, and matched against
// releaseTag — a tag that's missing, unmarked, short a part or holding
// a non-numeric part refuses naming what it got, while a prerelease
// suffix ship also takes passes.
func TestWrapUpBound_ReleaseTag(t *testing.T) {
	for _, tc := range []struct {
		tag     string
		wantErr string
	}{
		{"", `wrap_up needs the vX.Y.Z tag it leads to, not ""`},
		{"1.2.3", `wrap_up needs the vX.Y.Z tag it leads to, not "1.2.3"`},
		{"v1.2", `wrap_up needs the vX.Y.Z tag it leads to, not "v1.2"`},
		{"v1.x.3", `wrap_up needs the vX.Y.Z tag it leads to, not "v1.x.3"`},
		{"v0.9.0", ""},
		{"v1.3.0-rc.1", ""},
	} {
		a := actionOf(CaseActionWrapUp)
		a.Tag = tc.tag
		checkValidate(t, a, nil, tc.wantErr)
	}
}

// T006: with the case's live facts at hand, an action may only name
// PRs the case holds (FR-016's scope, and the PR half of FR-002's
// out-of-scope guard); nil facts leaves every scope check to the caller
// that knows the case. The repo half — the action's repo being the
// case's own — runs in checkDecision: CaseFacts holds PRs, not repos.
func TestValidate_CaseScope(t *testing.T) {
	in := actionOf(CaseActionReinspect)
	in.PRNumbers = []int64{101, 102}
	checkValidate(t, in, caseFactsOf(102, 101), "") // order doesn't matter

	outsider := actionOf(CaseActionDispatch)
	outsider.PRNumbers = []int64{999}
	checkValidate(t, outsider, caseFactsOf(101, 102), "pr 999 isn't one of the case's PRs")

	mixed := actionOf(CaseActionPostComment)
	mixed.PRNumbers = []int64{101, 999}
	checkValidate(t, mixed, caseFactsOf(101), "pr 999 isn't one of the case's PRs")

	// A case holding no PRs has no scope any action may reach.
	sole := actionOf(CaseActionReinspect)
	sole.PRNumbers = []int64{101}
	checkValidate(t, sole, caseFactsOf(), "pr 101 isn't one of the case's PRs")

	// No case at hand: Validate doesn't guess scope.
	noFacts := actionOf(CaseActionDispatch)
	noFacts.PRNumbers = []int64{999}
	checkValidate(t, noFacts, nil, "")
}

// T006: Tier maps each kind to when it commits (data-model.md): re-runs,
// reinspect and comments on tap; the no-op push and a task start behind
// the undo window; an unset kind runs on tap — never silently undoable.
func TestTier_Mapping(t *testing.T) {
	for _, tc := range []struct {
		kind CaseActionKind
		want ExecutionTier
	}{
		{CaseActionRerunWorkflow, TierImmediate},
		{CaseActionRerunCheck, TierImmediate},
		{CaseActionReinspect, TierImmediate},
		{CaseActionPostComment, TierImmediate},
		{CaseActionNoopPush, TierUndoable},
		{CaseActionDispatch, TierUndoable},
		{CaseActionKind("merge"), TierImmediate},
	} {
		if got := (CaseAction{Kind: tc.kind}).Tier(); got != tc.want {
			t.Errorf("%s Tier = %q, want %q", tc.kind, got, tc.want)
		}
	}
}

// T029 (FR-002, FR-005; US3 scenario 2): every family of structural
// failure a supervisor emission can carry is refused, and each refusal
// names the field it refuses — that sentence is what checkDecision
// wraps (the action's one-based place, "action 1: …") and the single
// FR-005 retry prompt relays, so the retried agent is told what to fix
// and not merely that it failed. One representative per family here:
// the T006 tests above hold each bound's edges in depth; this table
// holds the refusal catalogue together, emission-lens — a well-formed
// action of its kind, one field bent at a time. Two families live with
// their owners elsewhere: the repo-is-the-case's half of the
// out-of-scope guard runs in checkDecision, which holds the case
// (CaseFacts carries PRs, not repos), and noop_push's branch-is-a-live
// head waits for execution, where the live PR heads are known
// (supervisor_execute_test.go).
func TestValidate_RefusalNamesTheField(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   CaseActionKind
		mutate func(*CaseAction)
		facts  *CaseFacts
		want   string
	}{
		{name: "no kind", kind: CaseActionPostComment,
			mutate: func(a *CaseAction) { a.Kind = "" },
			want:   "an action needs a kind"},
		{name: "kind outside the closed set", kind: CaseActionPostComment,
			mutate: func(a *CaseAction) { a.Kind = CaseActionKind("rebase") },
			want:   `action kind "rebase" isn't one gh-hud runs`},
		{name: "no label", kind: CaseActionDispatch,
			mutate: func(a *CaseAction) { a.Label = "" },
			want:   "label must be 1 to 60 characters"},
		{name: "shell metacharacter in label", kind: CaseActionDispatch,
			mutate: func(a *CaseAction) { a.Label = "a;b" },
			want:   `label "a;b": no shell metacharacters`},
		{name: "repo not owner/name", kind: CaseActionRerunWorkflow,
			mutate: func(a *CaseAction) { a.Repo = "acme" },
			want:   `repo "acme" must be owner/name`},
		{name: "six PRs", kind: CaseActionReinspect,
			mutate: func(a *CaseAction) { a.PRNumbers = []int64{101, 102, 103, 104, 105, 106} },
			want:   "pr_numbers holds 6 PRs, over the 5 allowed"},
		{name: "zero PR", kind: CaseActionReinspect,
			mutate: func(a *CaseAction) { a.PRNumbers = []int64{101, 0} },
			want:   "pr_numbers must be positive PR numbers"},
		{name: "negative run_id", kind: CaseActionPostComment,
			mutate: func(a *CaseAction) { a.RunID = -9 },
			want:   "run_id must be a positive run"},
		{name: "rerun_workflow without run_id", kind: CaseActionRerunWorkflow,
			mutate: func(a *CaseAction) { a.RunID = 0 },
			want:   "rerun_workflow needs the run_id"},
		{name: "rerun_check without job_name", kind: CaseActionRerunCheck,
			mutate: func(a *CaseAction) { a.JobName = "" },
			want:   "rerun_check needs the job_name"},
		{name: "reinspect without a PR", kind: CaseActionReinspect,
			mutate: func(a *CaseAction) { a.PRNumbers = nil },
			want:   "reinspect needs the PR to work on"},
		{name: "dispatch without a PR", kind: CaseActionDispatch,
			mutate: func(a *CaseAction) { a.PRNumbers = nil },
			want:   "dispatch needs the PR to work on"},
		{name: "post_comment without a comment", kind: CaseActionPostComment,
			mutate: func(a *CaseAction) { a.Comment = "" },
			want:   "post_comment needs the comment to post"},
		{name: "post_comment without a PR", kind: CaseActionPostComment,
			mutate: func(a *CaseAction) { a.PRNumbers = nil },
			want:   "post_comment needs the PR to comment on"},
		{name: "noop_push over two PRs, no branch", kind: CaseActionNoopPush,
			mutate: func(a *CaseAction) { a.PRNumbers = []int64{101, 102} },
			want:   "noop_push needs a branch"},
		{name: "job_name over 255", kind: CaseActionRerunCheck,
			mutate: func(a *CaseAction) { a.JobName = strings.Repeat("j", 256) },
			want:   "job_name: 256 characters is over the 255 allowed"},
		{name: "branch over 255", kind: CaseActionNoopPush,
			mutate: func(a *CaseAction) { a.Branch = strings.Repeat("b", 256) },
			want:   "branch: 256 characters is over the 255 allowed"},
		{name: "shell metacharacter in branch", kind: CaseActionNoopPush,
			mutate: func(a *CaseAction) { a.Branch = "dev;rm" },
			want:   "branch: no shell metacharacters"},
		{name: "control character in check", kind: CaseActionRerunWorkflow,
			mutate: func(a *CaseAction) { a.Check = "ci\nflaky" },
			want:   "check: no control characters"},
		{name: "comment over 65536", kind: CaseActionPostComment,
			mutate: func(a *CaseAction) { a.Comment = strings.Repeat("c", 65537) },
			want:   "comment: 65537 characters is over the 65536 allowed"},
		{name: "refused first command", kind: CaseActionPostComment,
			mutate: func(a *CaseAction) { a.Comment = "/merge it" },
			want:   `comment's command "/merge" isn't one gh-hud posts`},
		{name: "PR outside the case's facts", kind: CaseActionPostComment,
			mutate: func(a *CaseAction) { a.PRNumbers = []int64{107} },
			facts:  caseFactsOf(101),
			want:   "pr 107 isn't one of the case's PRs"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := actionOf(tc.kind)
			tc.mutate(&a)
			checkValidate(t, a, tc.facts, tc.want)
		})
	}
}

// T029 (FR-002): the command guard matches a line's first token
// exactly, and nothing looser. Leading spaces hide a command from no
// one — they may not hide an allowed command either — while a case
// variant or punctuation fused to an allowed command is refused like
// any unknown, and an indented refusal after a Unicode separator is
// caught where the control ban can't see the line break.
func TestValidate_CommandGuardExact(t *testing.T) {
	for _, tc := range []struct {
		name    string
		comment string
		want    string
	}{
		{name: "indented refused command",
			comment: "  /merge it",
			want:    `comment's command "/merge" isn't one gh-hud posts`},
		{name: "case variant of an allowed command",
			comment: "/Retest please",
			want:    `comment's command "/Retest" isn't one gh-hud posts`},
		{name: "punctuation fused to an allowed command",
			comment: "/retest.",
			want:    `comment's command "/retest." isn't one gh-hud posts`},
		{name: "indented refusal after a separator",
			comment: "notes:\u2028  /rm all",
			want:    `comment's command "/rm" isn't one gh-hud posts`},
		{name: "indented allowed command",
			comment: "  /retest it",
			want:    ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := actionOf(CaseActionPostComment)
			a.Comment = tc.comment
			checkValidate(t, a, caseFactsOf(101), tc.want)
		})
	}
}

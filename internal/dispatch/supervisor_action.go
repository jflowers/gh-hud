// Case actions, the executable steps an escalate decision carries
// (issue #322): one concrete thing you can run — re-run a workflow or a
// check, read the case's PRs again, post a comment, push an empty
// commit, start a task — with the parameters to run it and a label for
// its button.
//
// The values are untrusted: the supervisor agent emits them, so
// Validate bounds every field (data-model.md) before anything runs, and
// the kinds are a closed set — merge, close and branch protection stay
// suggestions you make by hand, never actions (FR-008). Nothing here
// reaches a shell: execution goes through the typed GitHub API
// (FR-002), and the metacharacter ban below is a second lock on the
// same door.

package dispatch

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jflowers/gh-hud/internal/nameguard"
)

// CaseActionKind is which executable step an action is: a closed set,
// open for extension behind a new kind constant (FR-001). It is a
// string because that is how the supervisor's JSON answer — and the
// decisions file it mints — spell the kind (data-model.md,
// contracts/supervisor-prompt.md), so an answer unmarshals into
// Decision.Actions with no translation layer. The proto's int enum is
// the clients' wire form, mapped to these at the API boundary.
type CaseActionKind string

// The action kinds. RerunWorkflow re-runs a failed Actions run,
// RerunCheck one check, Reinspect reads the case's PRs again,
// PostComment posts a comment as you, NoopPush pushes an empty commit
// to a PR head, and Dispatch starts a task on the case's PR.
const (
	CaseActionRerunWorkflow CaseActionKind = "rerun_workflow"
	CaseActionRerunCheck    CaseActionKind = "rerun_check"
	CaseActionReinspect     CaseActionKind = "reinspect"
	CaseActionPostComment   CaseActionKind = "post_comment"
	CaseActionNoopPush      CaseActionKind = "noop_push"
	CaseActionDispatch      CaseActionKind = "dispatch"
	// CaseActionRelease is a release_due case's answer: a client opens
	// Cut Release… with Tag. The hub never runs it (ErrReleaseAction).
	CaseActionRelease CaseActionKind = "release"
	// CaseActionWrapUp is a release_due case's "wrap up first" answer:
	// PRNumbers are the open issues to finish, Tag the release they lead
	// to. A client offers Wrap Up First…, which opens a wrap-up epic
	// (release_wrapup.go); the hub never runs it as a case action.
	CaseActionWrapUp CaseActionKind = "wrap_up"
)

// ExecutionTier is when an action's side effect commits.
type ExecutionTier string

// The tiers: immediate actions run on tap; undoable ones hold a ~5s
// window first, which CancelPendingAction can stop (FR-010).
const (
	// TierImmediate commits the side effect as soon as you tap.
	TierImmediate ExecutionTier = "immediate"
	// TierUndoable answers "pending_undo" and commits when its window
	// expires, unless you cancel it.
	TierUndoable ExecutionTier = "undoable"
)

// CaseAction is one concrete, owner-executable step an escalate
// decision offers (#322). Only the fields its kind uses are set.
type CaseAction struct {
	// Kind is which step it is.
	Kind CaseActionKind `json:"kind"`
	// Label is the button's text, e.g. "Re-run ci (linux)".
	Label string `json:"label,omitempty"`
	// Repo is owner/name: one of the case's repos.
	Repo string `json:"repo,omitempty"`
	// PRNumbers are the PRs it touches, to show scope before you tap
	// (FR-016); int64 to match the proto, with no lossy conversion.
	PRNumbers []int64 `json:"pr_numbers,omitempty"`
	// RunID is the Actions run rerun_workflow re-runs.
	RunID int64 `json:"run_id,omitempty"`
	// JobName is the check rerun_check re-runs.
	JobName string `json:"job_name,omitempty"`
	// Comment is post_comment's comment, exactly as it posts.
	Comment string `json:"comment,omitempty"`
	// Branch is noop_push's target: a PR head branch.
	Branch string `json:"branch,omitempty"`
	// Check is the check it's about, for display.
	Check string `json:"check,omitempty"`
	// Tag is release's tag to cut.
	Tag string `json:"tag,omitempty"`
}

// Tier says when the action commits (data-model.md): re-runs, reinspect
// and comments run on tap; the no-op push and a task start hold an undo
// window first (FR-010), which CancelPendingAction can stop. Anything
// else — an unset kind, or one added later — runs on tap, so nothing is
// ever silently undoable. (An if rather than data-model.md's switch:
// one case over a default is what gocritic's singleCaseSwitch asks for,
// and the mapping is the spec's.)
func (a CaseAction) Tier() ExecutionTier {
	if a.Kind == CaseActionNoopPush || a.Kind == CaseActionDispatch {
		return TierUndoable
	}
	return TierImmediate
}

// The bounds data-model.md sets on an action's fields.
const (
	// maxActionLabel is the longest button text.
	maxActionLabel = 60
	// maxActionRepo is the longest owner/name.
	maxActionRepo = 100
	// maxActionPRs is how many PRs an action may touch.
	maxActionPRs = 5
	// maxActionText is the longest job name, branch or check.
	maxActionText = 255
	// maxActionComment is the longest comment.
	maxActionComment = 65536
)

// shellMetas are the shell metacharacters no label, job name, branch or
// check may carry (FR-002): action parameters never reach a shell, but
// the ban keeps a misrouted call from turning into an injection.
const shellMetas = ";&|`$()<>\"'\\"

// actionRepo is the shape of a repo an action names: owner and name in
// the GitHub charset, cut by a slash.
var actionRepo = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// releaseTag is the tag a release action may carry, as ship takes it.
var releaseTag = regexp.MustCompile(`^v\d+\.\d+\.\d+(-[0-9A-Za-z.-]+)?$`)

// Validate reports why the action can't run as it stands, or nil when
// it can: the bounds data-model.md sets, checked before any backend
// dispatch, so a decision carrying an invalid action is refused and the
// supervisor retried once (FR-002, FR-005, FR-008).
//
// caseFacts is the case the action answers, as that case stands: with
// it, an action may only name PRs the case holds — the scope its card
// shows is real scope (FR-016), and the PR half of FR-002's
// out-of-scope guard. With nil, Validate speaks for the action alone
// and leaves every case-scoped check to the caller that knows the
// case: checkDecision, which holds the case and so also owns the
// guard's other half — that the repo is the case's own, something
// CaseFacts can't say, carrying PRs but not repos.
func (a CaseAction) Validate(caseFacts *CaseFacts) error {
	switch a.Kind {
	case CaseActionRerunWorkflow, CaseActionRerunCheck, CaseActionReinspect,
		CaseActionPostComment, CaseActionNoopPush, CaseActionDispatch, CaseActionRelease, CaseActionWrapUp:
	default:
		if a.Kind == "" {
			return errors.New("an action needs a kind")
		}
		return fmt.Errorf("action kind %q isn't one gh-hud runs", a.Kind)
	}
	if a.Label == "" || utf8.RuneCountInString(a.Label) > maxActionLabel {
		return fmt.Errorf("label must be 1 to %d characters, not %q", maxActionLabel, a.Label)
	}
	if strings.ContainsAny(a.Label, shellMetas) {
		return fmt.Errorf("label %q: no shell metacharacters", a.Label)
	}
	if !validActionRepo(a.Repo) {
		return fmt.Errorf("repo %q must be owner/name, at most %d characters", a.Repo, maxActionRepo)
	}
	// wrap_up alone sits outside the display cap: its PR numbers are
	// required payload, and their bound closes at both ends — 1 to
	// maxActionPRs inclusive, #632 (FR-007) — a range validateKindParams
	// states whole for either edge. This cap would answer six with half
	// the bound and zero with none.
	if a.Kind != CaseActionWrapUp && len(a.PRNumbers) > maxActionPRs {
		return fmt.Errorf("pr_numbers holds %d PRs, over the %d allowed", len(a.PRNumbers), maxActionPRs)
	}
	for _, n := range a.PRNumbers {
		if n <= 0 {
			return errors.New("pr_numbers must be positive PR numbers")
		}
	}
	if a.RunID < 0 {
		// Zero is a kind that doesn't use run_id leaving it unset; below
		// zero is a set run that isn't real, and rerun_workflow asks for
		// its own positive one in validateKindParams.
		return errors.New("run_id must be a positive run")
	}
	if err := a.validateTexts(); err != nil {
		return err
	}
	if err := a.validateKindParams(); err != nil {
		return err
	}
	return a.validateScope(caseFacts)
}

// validActionRepo says whether repo is an owner/name an action can
// carry, within the length GitHub's own names allow.
func validActionRepo(repo string) bool {
	return utf8.RuneCountInString(repo) <= maxActionRepo && actionRepo.MatchString(repo)
}

// validateTexts bounds the free-text fields: job_name, branch and check
// stay display-short and shell-free when set, and a comment may be
// prose, but any line of it that leads with a slash command must lead
// with one gh-hud posts for you — the first line and every one after
// it (FR-002).
func (a CaseAction) validateTexts() error {
	for _, f := range []struct{ name, text string }{
		{"job_name", a.JobName},
		{"branch", a.Branch},
		{"check", a.Check},
		{"tag", a.Tag},
	} {
		if err := checkActionText(f.name, f.text); err != nil {
			return err
		}
	}
	if a.Comment == "" {
		return nil
	}
	if utf8.RuneCountInString(a.Comment) > maxActionComment {
		return fmt.Errorf("comment: %d characters is over the %d allowed", utf8.RuneCountInString(a.Comment), maxActionComment)
	}
	if strings.ContainsFunc(a.Comment, unicode.IsControl) {
		return errors.New("comment: no control characters")
	}
	if c := firstUnsafeCommand(a.Comment); c != "" {
		return fmt.Errorf("comment's command %q isn't one gh-hud posts for you (safe: %s)", c, strings.Join(safeCommentCommands(), " "))
	}
	if err := nameguard.Check(a.Repo, a.Comment); err != nil {
		return fmt.Errorf("comment: %w", err)
	}
	return nil
}

// checkActionText bounds a short field: if set, at most 255 characters,
// no control characters, no shell metacharacters (data-model.md).
func checkActionText(name, text string) error {
	if text == "" {
		return nil
	}
	if utf8.RuneCountInString(text) > maxActionText {
		return fmt.Errorf("%s: %d characters is over the %d allowed", name, utf8.RuneCountInString(text), maxActionText)
	}
	if strings.ContainsFunc(text, unicode.IsControl) {
		return fmt.Errorf("%s: no control characters", name)
	}
	if strings.ContainsAny(text, shellMetas) {
		return fmt.Errorf("%s: no shell metacharacters", name)
	}
	return nil
}

// validateKindParams reports which per-kind parameter data-model.md
// requires is missing. Each kind's own half lives in its validator, so
// the switch stays a dispatch — which kind, which check — and a new
// kind adds a case and a validator, never a longer switch.
func (a CaseAction) validateKindParams() error {
	switch a.Kind {
	case CaseActionRerunWorkflow:
		if a.RunID <= 0 {
			return errors.New("rerun_workflow needs the run_id of the run to re-run")
		}
	case CaseActionRerunCheck:
		if a.JobName == "" {
			return errors.New("rerun_check needs the job_name of the check to re-run")
		}
	case CaseActionReinspect, CaseActionDispatch:
		if len(a.PRNumbers) == 0 {
			return fmt.Errorf("%s needs the PR to work on", a.Kind)
		}
	case CaseActionPostComment:
		return a.validatePostCommentParams()
	case CaseActionNoopPush:
		if len(a.PRNumbers) != 1 && a.Branch == "" {
			return errors.New("noop_push needs a branch, or exactly one PR to take it from")
		}
	case CaseActionRelease:
		return a.validateReleaseParams()
	case CaseActionWrapUp:
		return a.validateWrapUpParams()
	}
	return nil
}

// validatePostCommentParams is post_comment's own half of the data
// model: the comment to post, and the PR to post it on.
func (a CaseAction) validatePostCommentParams() error {
	if a.Comment == "" {
		return errors.New("post_comment needs the comment to post")
	}
	if len(a.PRNumbers) == 0 {
		return errors.New("post_comment needs the PR to comment on")
	}
	return nil
}

// validateReleaseParams is release's own half of the data model: the
// vX.Y.Z tag it cuts.
func (a CaseAction) validateReleaseParams() error {
	if !releaseTag.MatchString(a.Tag) {
		return fmt.Errorf("release needs a vX.Y.Z tag, not %q", a.Tag)
	}
	return nil
}

// validateWrapUpParams is wrap_up's own half of the data model (#632,
// FR-007): the tag it leads to, and one to maxActionPRs PR numbers,
// closed at both ends — zero is as wrong as six — one message stating
// the range whichever edge an emission trips.
func (a CaseAction) validateWrapUpParams() error {
	if !releaseTag.MatchString(a.Tag) {
		return fmt.Errorf("wrap_up needs the vX.Y.Z tag it leads to, not %q", a.Tag)
	}
	if n := len(a.PRNumbers); n < 1 || n > maxActionPRs {
		return fmt.Errorf("want 1 to %d pr_numbers, got %d", maxActionPRs, n)
	}
	return nil
}

// validateScope holds the action's PRs against the case's live facts:
// the case's PRs are the only ones an action may touch or surface
// (FR-016; the PR half of FR-002's out-of-scope guard). Nil caseFacts
// is the caller saying no case is at hand — scope is then the caller's
// to check, which checkDecision does with the case in hand. The branch
// half of noop_push's scope — that a named branch is a live PR head —
// waits for execution, where the live PRs' heads are known.
func (a CaseAction) validateScope(caseFacts *CaseFacts) error {
	if caseFacts == nil {
		return nil
	}
	for _, n := range a.PRNumbers {
		if !slices.ContainsFunc(caseFacts.PRs, func(pr int) bool { return int64(pr) == n }) {
			return fmt.Errorf("pr %d isn't one of the case's PRs", n)
		}
	}
	return nil
}

// safeCommentCommands are the slash commands a comment's lines may
// lead with (FR-002): the bots gh-hud posts for, and nothing more — a
// prompt-injected prose comment must never reach a privileged bot
// command, wherever in it the command sits. Per-repo config may extend
// the set; today it is the default.
func safeCommentCommands() []string {
	return []string{"/ok-to-test", "/retest", "/fs-review", "/fs-fix"}
}

// firstUnsafeCommand is the comment's first line-leading slash command
// that safeCommentCommands doesn't hold, or "" when every line opens
// with prose or an allowed command (FR-002). Every line of the comment
// is read, not only the first: the bounds ban \n outright, but a line
// can still be smuggled in on U+2028 or U+2029 — Unicode separators
// the control ban can't see — and a command riding any later line is
// as good as one that leads.
func firstUnsafeCommand(comment string) string {
	for _, line := range strings.FieldsFunc(comment, isCommentLineBreak) {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasPrefix(fields[0], "/") {
			continue
		}
		if !slices.Contains(safeCommentCommands(), fields[0]) {
			return fields[0]
		}
	}
	return ""
}

// isCommentLineBreak says whether r ends one line of comment text and
// starts the next: \n and \r — control characters the bounds ban, kept
// here so the command check holds even if that ban ever loosens — and
// U+2028 and U+2029, Unicode's line and paragraph separators, which
// IsControl passes but GitHub and command-parsing bots break lines on
// all the same.
func isCommentLineBreak(r rune) bool {
	return r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029'
}

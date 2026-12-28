// Package model fetches GitHub things and normalizes them into a single
// attention-ranked list. The PR enrichment rules are a Go port of Ralph
// Bean's pr-list.sh jq filters.
package model

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// BotLogin is the machine account that reviews my PRs in BotOrgs.
const BotLogin = "uf-divisor"

// BotOrgs are the orgs where BotLogin reviews my PRs: it's a member with
// write access in each, so its approval counts toward required reviews.
var BotOrgs = []string{"unbound-force", "zero-dot-force"}

// ReviewAppOrgs are the orgs whose own review app (fullsend-ai-review)
// reviews my PRs on every push. There gh-hud never reviews my PRs, and it
// answers that app's findings for as many rounds as it takes.
var ReviewAppOrgs = []string{"fullsend-ai"}

// ReviewerBoundOrgs are the orgs where a maintainer who has reviewed a PR
// is bound to see it through to the end (merged or otherwise): a
// fullsend-ai decision. There gh-hud's review of a PR has no round limit.
var ReviewerBoundOrgs = []string{"fullsend-ai"}

// botRepos are single "owner/name" repos outside BotOrgs where BotLogin
// also reviews my PRs (config bot_review_repos). It's set at startup and
// on each hub config reload, and read from every goroutine.
var botRepos atomic.Pointer[[]string]

// SetBotRepos replaces the single repos BotLogin reviews my PRs in, on top
// of BotOrgs. BotLogin needs write access there for its approval to count.
func SetBotRepos(repos []string) {
	r := slices.Clone(repos)
	botRepos.Store(&r)
}

// autoMerge is the [auto_merge] config, for the merge method a PR lands
// by. Like botRepos it's set at startup and on each hub config reload.
var autoMerge atomic.Pointer[config.AutoMergeConfig]

// SetAutoMerge replaces the [auto_merge] config MergesByRebase reads.
func SetAutoMerge(c config.AutoMergeConfig) {
	autoMerge.Store(&c)
}

// MergesByRebase reports whether the PR lands by rebase: its base
// branch's merge queue rebases, or, with no queue, [auto_merge] covers the
// repo with method = "rebase".
func (i Item) MergesByRebase() bool {
	if i.MergeQueue {
		return strings.EqualFold(i.QueueMethod, "REBASE")
	}
	c := autoMerge.Load()
	return c != nil && c.Covers(i.Repo) && strings.EqualFold(c.Method, "rebase")
}

// Kind identifies what an item is.
type Kind uint8

const (
	KindNote Kind = iota // notification not backed by a fetched PR/issue
	KindPR
	KindIssue
	KindRun
)

func (k Kind) String() string {
	switch k {
	case KindPR:
		return "PR"
	case KindIssue:
		return "ISS"
	case KindRun:
		return "RUN"
	default:
		return "NT"
	}
}

// Cats is a bitmask of dashboard sections an item belongs to.
type Cats uint8

const (
	CatRQ    Cats = 1 << iota // PRs needing my review (requested from me by name, or assigned)
	CatMy                     // PRs I authored
	CatISS                    // issues assigned to / mentioning me
	CatCI                     // actions: failing runs, failing checks
	CatNT                     // notifications: mentions, comments, activity
	CatReady                  // my PRs ready for a human maintainer review
	CatQueue                  // PRs ready for an agent review
)

func (c Cats) String() string {
	if c == 0 {
		return "ALL"
	}
	var parts []string
	if c&CatRQ != 0 {
		parts = append(parts, "RQ")
	}
	if c&CatMy != 0 {
		parts = append(parts, "MY")
	}
	if c&CatISS != 0 {
		parts = append(parts, "ISS")
	}
	if c&CatCI != 0 {
		parts = append(parts, "CI")
	}
	if c&CatNT != 0 {
		parts = append(parts, "NT")
	}
	if c&CatReady != 0 {
		parts = append(parts, "RDY")
	}
	if c&CatQueue != 0 {
		parts = append(parts, "QU")
	}
	return strings.Join(parts, "+")
}

// CIState is the rollup state of a PR's checks.
type CIState uint8

const (
	CIBlank   CIState = iota // no CI column shown
	CINone                   // no checks at all (⏳)
	CIOK                     // ✅
	CIPending                // 🔄
	CIFail                   // ❌
)

func (s CIState) Emoji() string {
	switch s {
	case CIOK:
		return "✅"
	case CIPending:
		return "🔄"
	case CIFail:
		return "❌"
	case CINone:
		return "⏳"
	default:
		return " "
	}
}

// Item is one row on the dashboard.
type Item struct {
	Kind  Kind
	Cats  Cats
	URL   string // html URL (used for open/copy/dedupe)
	Repo  string // owner/name
	Num   int    // PR/issue number, run number, or 0
	Title string

	Author    string
	Draft     bool
	CreatedAt time.Time
	UpdatedAt time.Time

	CI     CIState // overall checks
	CC     CIState // codecov/patch
	Review string  // human review emoji
	Bot    string  // bot review emoji
	Merge  string  // "⚠️" conflict, " " ok, "?" unknown
	Thread int     // unresolved review threads opened by humans
	// ThreadOpen counts the Thread ones whose last comment isn't mine:
	// the ones still to answer.
	ThreadOpen int
	BotThread  int // unresolved review threads opened by bots
	// BotThreadOpen counts the BotThread ones still to answer: not
	// outdated, and their last comment isn't mine.
	BotThreadOpen int
	// BotChanges is true while a review bot's latest verdict asks for
	// changes on the head commit and I haven't answered it.
	BotChanges bool
	// ThreadsRequired is true when the base branch's rules hold a merge
	// until every review thread is resolved, people's and bots' alike.
	ThreadsRequired bool
	// DoneThreads are the node ids of unresolved threads with nothing left
	// but the resolve (see BuildPRItem).
	DoneThreads []string
	// NeedsHumanThreads are the node ids of unresolved review-bot threads
	// whose last comment is fullsend's fix agent leaving the finding to a
	// person (a needs_human reply). They count in BotThread too.
	NeedsHumanThreads []string
	// ThreadsMore means the PR has more review threads than the dashboard
	// reads, so Thread may undercount; merge gates treat it as unresolved.
	ThreadsMore bool
	// ReviewReplyStamp is the waiting component of the review-reply
	// stamp: sorted `threadID:lastCommentID` pairs joined by `|`,
	// empty when no waiting thread. It never contains the head OID —
	// reviewStamp in internal/dispatch composes `HeadOID|component`.
	// A `ThreadsMore` partial read prefixes the component with `more|`.
	// ThreadOpen > 0 with an empty component reads as unknown: the
	// prior stamp is kept and no new draft run starts.
	ReviewReplyStamp string
	// RebaseConflict means Merge's "⚠️" is a rebase conflict: the PR lands by
	// rebase (MergesByRebase) and GitHub can't rebase it, though it would
	// merge cleanly.
	RebaseConflict bool

	LastActor string // last non-bot human to act
	// WaitingOn is "me" when the ball is in my court, "them" when the
	// other side has not yet responded, "" unknown.
	WaitingOn string
	Tagged    bool // I am a requested reviewer or assignee
	OtherAppr bool // a human maintainer other than me approved
	// MyChangesAt is the commit my standing change request was made on: my
	// latest approve-or-request review requests changes. "" when it
	// doesn't, or I haven't reviewed.
	MyChangesAt string
	// MyApprovedAt is the commit my standing approval was made on: my
	// latest approve-or-request review approves. "" when it doesn't, or I
	// haven't reviewed.
	MyApprovedAt string
	MyAppr       bool // my latest review is an approval
	// BotReviewDue is true while BotLogin hasn't reviewed the head commit,
	// or its review there asked for changes and I've answered since.
	BotReviewDue bool

	Reasons []string // notification reasons (mention, review, ...)

	// ReviewAsk is a mention of me or a review request asking for my
	// review of someone else's PR in ReviewAskOrgs (reviewask.go); nil
	// when there's none.
	ReviewAsk *ReviewAsk

	// What auto-merge decides on (see dispatch/automerge.go).
	NodeID           string   // GraphQL ID
	HeadOID          string   // PR head commit
	MergeState       string   // GitHub mergeStateStatus, e.g. CLEAN, BLOCKED
	ReviewDecision   string   // APPROVED, CHANGES_REQUESTED, REVIEW_REQUIRED or ""
	RequiredReviews  int      // approvals the base branch rules demand
	AutoMergeOn      bool     // auto-merge is enabled on this PR
	AutoMergeBy      string   // login that enabled auto-merge
	AutoMergeAllowed bool     // the repo allows auto-merge
	Labels           []string // label names

	// The base branch's merge queue (see dispatch/automerge.go). Where the
	// base requires one, a PR merges only through it: gh-hud enqueues it
	// rather than merging, and never bypasses the queue.
	MergeQueue    bool   // the base branch requires a merge queue
	QueueMethod   string // how the queue merges: MERGE, REBASE or SQUASH; "" when unknown
	InMergeQueue  bool   // the PR is in the queue now
	QueuePosition int    // its place in the queue (1 is next), 0 when not queued
	// QueueLeft is why the head commit left the queue unmerged
	// ("failed_checks", "merge_conflict", "manual", ...); "" when it didn't.
	QueueLeft string

	// Which checks fail and whether that matters (see dispatch/checks.go).
	FailingChecks []string // names of failing checks on the head commit
	// CancelledChecks are the head's cancelled check runs: CI shows them
	// as passing, but GitHub blocks the merge on them (#186).
	CancelledChecks []string
	ChecksRequired  bool     // the base branch requires some checks
	RequiredFails   []string // the failing checks that are required
	// RequiredCI is the required checks alone, as a merge counts them:
	// CINone when the base branch requires none (see requiredCI).
	RequiredCI CIState
	// MissingChecks are required checks with nothing on the head yet.
	MissingChecks []string
	// ChecksRunning counts checks of any kind still queued or running.
	ChecksRunning int
	BaseFailing   []string // failing checks on the base branch's latest commit
	BasePassing   []string // passing checks on the base branch's latest commit
	BaseOID       string   // the base branch's latest commit

	// What the merge train orders on (see dispatch/train.go).
	Size  int      // lines added plus removed
	Files []string // changed paths; nil when unknown or too many to list

	HeadBranch string // PR head ref name
	// BaseBranch is the branch the PR merges into: the default branch, or
	// another PR's head when the PR is stacked on it.
	BaseBranch string
	RunBranch  string // workflow run details
	RunEvent   string

	// What comment commands' suggestion rules read (dispatch/comments.go).
	Fork        bool     // a PR from another repo (a fork)
	AuthorBot   bool     // the author is an app (a bot account)
	AuthorAssoc string   // GitHub's authorAssociation for the PR's author: OWNER, MEMBER, COLLABORATOR, CONTRIBUTOR, ...
	RanChecks   []string // the head's checks that ran or are running (not skipped)
	Reviews     []Review // each reviewer's latest review (of the newest 30)
	// Comments are an issue's latest comments (up to 10), oldest first.
	Comments []Comment
}

// Review is one reviewer's latest review of a PR.
type Review struct {
	Author string // login; an app's has no "[bot]"
	State  string // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED or PENDING
	Commit string // the commit it reviewed; "" when unknown
}

// Comment is one comment on an issue: who wrote it and when.
type Comment struct {
	Author string // login; an app's has no "[bot]"
	At     time.Time
}

// Ref returns the pasteable item reference, e.g. "owner/repo#123".
// Returns "" when the item has no number.
func (i Item) Ref() string {
	if i.Num == 0 || i.Repo == "" {
		return ""
	}
	return fmt.Sprintf("%s#%d", i.Repo, i.Num)
}

// ciSettled reports whether checks are green or absent; pending or failing
// checks mean the PR is not ready for review yet.
func ciSettled(ci CIState) bool { return ci == CIOK || ci == CINone }

// MyMaintainerReady reports whether the only thing between one of my PRs
// and a merge is a maintainer's approval: not a draft, checks settled
// (ChecksSettled), no merge conflict, no review thread holding the merge
// (ThreadsClear),
// and GitHub blocking it for a required review. Without required reviews
// GitHub has no decision to read, so it is ready when nobody has approved
// and I acted last.
func (i Item) MyMaintainerReady() bool {
	if i.Kind != KindPR || i.Cats&CatMy == 0 || i.Draft || i.Merge == "⚠️" || !i.ThreadsClear() || !i.ChecksSettled() {
		return false
	}
	switch i.ReviewDecision {
	case "REVIEW_REQUIRED":
		return i.MergeState == "BLOCKED"
	case "":
		return i.Review != "✅" && i.WaitingOn == "them"
	}
	return false // approved, or changes requested
}

// MyChangesDue reports whether my change request is what holds up someone
// else's PR and it has new commits since: GitHub's decision is changes
// requested, my latest verdict requests changes, and the head moved on
// from the commit I reviewed. My review is then the next step, whoever
// acted last.
func (i Item) MyChangesDue() bool {
	return i.ReviewDecision == "CHANGES_REQUESTED" && i.MyChangesAt != "" &&
		i.HeadOID != "" && i.HeadOID != i.MyChangesAt
}

// MyApprovalStands reports whether my standing approval is of the PR's
// head: I've reviewed what's there and said yes, so another review of
// mine has nothing new to look at.
func (i Item) MyApprovalStands() bool {
	return i.MyApprovedAt != "" && i.MyApprovedAt == i.HeadOID
}

// InBotOrg reports whether BotLogin reviews my PRs in the item's repo: one
// owned by one of BotOrgs, or one SetBotRepos named. GitHub owners and
// names are case-insensitive.
func (i Item) InBotOrg() bool {
	owner, _, ok := strings.Cut(i.Repo, "/")
	if !ok {
		return false
	}
	if slices.ContainsFunc(BotOrgs, func(o string) bool { return strings.EqualFold(owner, o) }) {
		return true
	}
	if r := botRepos.Load(); r != nil {
		return slices.ContainsFunc(*r, func(o string) bool { return strings.EqualFold(i.Repo, o) })
	}
	return false
}

// InReviewAppOrg reports whether the item's repo is owned by one of
// ReviewAppOrgs (case-insensitively, as GitHub owners are).
func (i Item) InReviewAppOrg() bool {
	return RepoOwnedByOneOf(i.Repo, ReviewAppOrgs)
}

// RepoOwnedByOneOf reports whether repo's owner is one of orgs,
// case-insensitively, as GitHub owners are.
func RepoOwnedByOneOf(repo string, orgs []string) bool {
	owner, _, ok := strings.Cut(repo, "/")
	return ok && slices.ContainsFunc(orgs, func(o string) bool { return strings.EqualFold(owner, o) })
}

// choreTitle matches a conventional-commit chore title, with or without a
// scope: "chore: x", "chore(dewey): x", "chore!: x".
var choreTitle = regexp.MustCompile(`(?i)^chore(\([^)]*\))?!?:`)

// DistillBranchPrefix starts the head branch of Dewey's rolling distill
// PRs ("dewey-distill/change-management-102f2698"), one per theme.
const DistillBranchPrefix = "dewey-distill/"

// IsChore reports whether the item is a chore PR, which never dispatches
// on its own. A Dependabot PR isn't one, whatever its title: it has a path
// of its own (ship arms it, then a bot review where the rules need one).
// Dewey's distill PRs are chores whatever their title ("dewey-distill:
// <theme>"): Dewey checks their citations itself, so no agent reviews or
// reworks them (gh-hud#243).
func (i Item) IsChore() bool {
	return i.Kind == KindPR && !i.Dependabot() &&
		(choreTitle.MatchString(i.Title) || strings.HasPrefix(i.HeadBranch, DistillBranchPrefix))
}

// ShipArmed reports whether ship's deps-automerge workflow turned on
// auto-merge: it runs as github-actions, which GraphQL names
// "github-actions" and REST "github-actions[bot]" or "app/github-actions".
// A PR I armed by hand isn't one, whatever it updates.
func (i Item) ShipArmed() bool {
	if !i.AutoMergeOn {
		return false
	}
	switch strings.ToLower(i.AutoMergeBy) {
	case "github-actions", "github-actions[bot]", "app/github-actions":
		return true
	}
	return false
}

// Dependabot reports whether the item is a PR Dependabot opened. GraphQL
// names the app "dependabot"; REST and the search syntax say
// "dependabot[bot]" and "app/dependabot".
func (i Item) Dependabot() bool {
	if i.Kind != KindPR {
		return false
	}
	switch strings.ToLower(i.Author) {
	case "dependabot", "dependabot[bot]", "app/dependabot":
		return true
	}
	return false
}

// ReviewQueueReady reports whether a PR is ready for an agent review: not
// a chore, not draft, checks settled (ChecksRule), no conflict, and
// updated within window.
// Someone else's PR also needs a human author who acted last (so I have not
// reviewed since their latest activity), or my change request holding it
// up with new commits since (MyChangesDue). My own PR only qualifies in
// BotOrgs, where BotLogin can review it, until BotLogin has reviewed the
// head commit (again, when it asked for changes and I've answered since).
// A Dependabot PR is treated like my own once ship has armed it: in
// BotOrgs, until BotLogin has reviewed its head, so its approval can let
// auto-merge land it. One ship didn't arm (third-party, major, or armed
// by hand) waits for me: the bot's approval would satisfy the code-owner
// rule and merge it unreviewed.
func (i Item) ReviewQueueReady(me string, window time.Duration, bots *BotFilter) bool {
	return AllMet(i.ReviewQueueRules(me, window, bots, time.Now()))
}

// DependabotSettled reports whether a Dependabot PR is on its way in
// without me: ship armed it, the base needs no approval it lacks, and its
// checks haven't failed. One that isn't armed (a third-party or major
// update, or a repo ship doesn't cover) still needs me.
func (i Item) DependabotSettled() bool {
	if !i.Dependabot() || !i.AutoMergeOn || i.CI == CIFail || i.Merge == "⚠️" {
		return false
	}
	return i.RequiredReviews < 1 || i.ReviewDecision == "APPROVED"
}

// Score ranks attention-worthiness (higher first).
func (i Item) Score() int {
	s := 0
	switch {
	case i.Cats&CatRQ != 0:
		s += 3
	case i.Cats&CatNT != 0:
		s += 2
	case i.Cats&CatMy != 0:
		s++
	case i.Cats&CatISS != 0:
		s++
	}
	if i.Cats&CatReady != 0 {
		s += 4
	}
	if i.Cats&CatQueue != 0 {
		s++
	}
	if i.Kind == KindRun {
		s += 3
	}
	switch i.CI {
	case CIFail:
		s += 5
	case CIPending:
		s++
	}
	switch i.Review {
	case "❌", "❗", "‼️":
		s += 4
	case "🟡":
		s++
	case "✅":
		s--
	}
	if i.Merge == "⚠️" {
		s += 3
	}
	if i.Thread > 0 {
		s += 2
	}
	if i.Tagged {
		s += 2
	}
	switch i.WaitingOn {
	case "me":
		s += 3
	case "them":
		s--
	}
	age := time.Since(i.UpdatedAt)
	switch {
	case age < time.Hour:
		s += 2
	case age < 24*time.Hour:
		s++
	case age > 7*24*time.Hour:
		s -= 2
	}
	if i.Draft {
		s -= 2
	}
	if i.Quiet() {
		s -= 3
	}
	return s
}

// NoteOnly reports a PR or issue row built from a notification alone: no
// search found it, so it has no head, checks, reviews or merge state.
func (i Item) NoteOnly() bool {
	return i.Cats == CatNT && (i.Kind == KindPR || i.Kind == KindIssue)
}

// Quiet reports backlog issues: nobody waiting on you, no notification that
// asks for you, and untouched for a day. They stay listed but sink and dim
// so a big assigned backlog doesn't drown out live work.
func (i Item) Quiet() bool {
	if i.Kind != KindIssue || i.WaitingOn == "me" || time.Since(i.UpdatedAt) < 24*time.Hour {
		return false
	}
	for _, r := range i.Reasons {
		if loudReasons[r] {
			return false
		}
	}
	return true
}

// loudReasons are notification reasons that mean someone wants you; the
// rest (assigned, author, watch, state) are bookkeeping.
var loudReasons = map[string]bool{
	"mention": true, "team": true, "review": true, "comment": true,
	"ci": true, "security": true,
}

// SortItems orders by score desc, then most recently updated first.
func SortItems(items []Item) {
	// stable-ish: explicit tiebreak on URL keeps ordering deterministic
	for i := 1; i < len(items); i++ {
		for j := i; j > 0 && itemLess(items[j], items[j-1]); j-- {
			items[j], items[j-1] = items[j-1], items[j]
		}
	}
}

func itemLess(a, b Item) bool {
	if a.Score() != b.Score() {
		return a.Score() > b.Score()
	}
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.After(b.UpdatedAt)
	}
	return a.URL < b.URL
}

// RelativeTime renders a short "5m"-style age relative to now.
func RelativeTime(t, now time.Time) string {
	mins := int(now.Sub(t).Minutes())
	switch {
	case mins < 1:
		return "now"
	case mins < 60:
		return fmt.Sprintf("%dm", mins)
	case mins < 1440:
		return fmt.Sprintf("%dh", mins/60)
	case mins < 10080:
		return fmt.Sprintf("%dd", mins/1440)
	case mins < 43200:
		return fmt.Sprintf("%dw", mins/10080)
	default:
		return fmt.Sprintf("%dmo", mins/43200)
	}
}

// ThreadsClear reports that no unresolved review thread holds the merge,
// as GitHub decides it: where the base branch's rules require resolved
// threads, none of anyone's is known or could be hiding past the threads
// the dashboard reads; elsewhere threads never hold a merge.
func (i Item) ThreadsClear() bool {
	return !i.ThreadsRequired || (i.Thread == 0 && i.BotThread == 0 && !i.ThreadsMore)
}

// QueueLeftReason is QueueLeft in words: "failed checks".
func (i Item) QueueLeftReason() string {
	return strings.ReplaceAll(strings.ToLower(i.QueueLeft), "_", " ")
}

// CaseCardScope is the reach a case card names after its title: the PR
// numbers its decision's actions carry — "2 PRs (#1, #2)" — so the owner
// sees what a tap touches before tapping (#322, FR-016, data-model.md's
// CaseAction.pr_numbers); when no action names a PR it is the count the
// card has always shown — "2 PRs" — so a case without actions renders
// exactly as it did (FR-003, SC-004).
//
// casePRs is the case's own PRs (CaseFacts.PRs); actionPRs is every
// pr_numbers of its decision's actions, flattened in decision order —
// []int64, the field's own type, with no lossy conversion
// (data-model.md). dispatch owns cases and reads model, so model can't
// read back: the caller hands the numbers over. The reach is the
// actions' PRs when any names one — first-seen order, each PR once, the
// way execution narrows a re-run to the action's own numbers
// (supervisor_execute.go's rerunCheckScope) — else the whole of the
// case's. Positivity and containment in the case's live facts stay
// where Validate guards them (supervisor_action.go): this renders, it
// doesn't re-guard.
func CaseCardScope(casePRs []int, actionPRs []int64) string {
	if len(actionPRs) == 0 {
		return fmt.Sprintf("%d PRs", len(casePRs))
	}
	seen := make(map[int64]bool, len(actionPRs))
	nums := make([]string, 0, len(actionPRs))
	for _, n := range actionPRs {
		if seen[n] {
			continue
		}
		seen[n] = true
		nums = append(nums, fmt.Sprintf("#%d", n))
	}
	return fmt.Sprintf("%d PRs (%s)", len(nums), strings.Join(nums, ", "))
}

package model

import (
	"slices"
	"sort"
	"strings"
	"time"
)

// BotFilter masks known bot accounts by login prefix.
type BotFilter struct {
	prefixes []string
}

// NewBotFilter builds a filter from configured login prefixes.
func NewBotFilter(prefixes []string) *BotFilter {
	return &BotFilter{prefixes: prefixes}
}

// IsBot reports whether the login starts with a known bot prefix.
func (b *BotFilter) IsBot(login string) bool {
	if b == nil || login == "" {
		return false
	}
	for _, p := range b.prefixes {
		if strings.HasPrefix(login, p) {
			return true
		}
	}
	return false
}

// Mask returns "" for bot logins, the login itself otherwise.
func (b *BotFilter) Mask(login string) string {
	if b.IsBot(login) {
		return ""
	}
	return login
}

// checkContext is one entry of a commit's statusCheckRollup; it is either a
// CheckRun (name/status/conclusion) or a StatusContext (context/state).
type checkContext struct {
	Name       string     `json:"name"`
	Status     string     `json:"status"`
	Conclusion string     `json:"conclusion"`
	StartedAt  *time.Time `json:"startedAt"`
	CheckSuite *struct {
		WorkflowRun *struct {
			Workflow struct {
				Name string `json:"name"`
			} `json:"workflow"`
		} `json:"workflowRun"`
	} `json:"checkSuite"`
	Context   string     `json:"context"`
	State     string     `json:"state"`
	CreatedAt *time.Time `json:"createdAt"`
}

// checkContextFields is the statusCheckRollup context selection every
// query uses, with what latestChecks needs to tell runs of one check apart.
const checkContextFields = `... on CheckRun { name status conclusion startedAt checkSuite { workflowRun { workflow { name } } } }
    ... on StatusContext { context state createdAt }`

// identity is what makes two entries runs of the same check: the workflow
// (when GitHub Actions ran it) and the check's name.
func (c checkContext) identity() string {
	wf := ""
	if c.CheckSuite != nil && c.CheckSuite.WorkflowRun != nil {
		wf = c.CheckSuite.WorkflowRun.Workflow.Name
	}
	kind := "run"
	if c.Name == "" {
		kind = "status"
	}
	return kind + "\x00" + wf + "\x00" + c.label()
}

// when is when the entry started; nil for a run that hasn't started yet.
func (c checkContext) when() *time.Time {
	if c.Name != "" {
		return c.StartedAt
	}
	return c.CreatedAt
}

// latestChecks keeps only the newest run of each check. A rollup keeps
// every run on the commit, so a check that failed and then passed on a
// re-run (or a workflow run again by a PR edit) shows both, and GitHub
// itself judges the PR by the newest: counting the old failure kept a
// clean PR from merging. A run that hasn't started yet is the newest; on a
// tie the later entry wins. Order is otherwise kept.
func latestChecks(checks []checkContext) []checkContext {
	newest := map[string]int{}
	for i, c := range checks {
		j, ok := newest[c.identity()]
		if !ok || !older(c, checks[j]) {
			newest[c.identity()] = i
		}
	}
	if len(newest) == len(checks) {
		return checks
	}
	out := make([]checkContext, 0, len(newest))
	for i, c := range checks {
		if newest[c.identity()] == i {
			out = append(out, c)
		}
	}
	return out
}

// older reports whether a started before b.
func older(a, b checkContext) bool {
	at, bt := a.when(), b.when()
	switch {
	case at == nil:
		return false
	case bt == nil:
		return true
	}
	return at.Before(*bt)
}

func (c checkContext) label() string {
	if c.Name != "" {
		return c.Name
	}
	return c.Context
}

func (c checkContext) verdict() string {
	// CheckRun flavor. A run with a conclusion is done whatever its
	// status says: GitHub can leave a finished run at IN_PROGRESS.
	if c.Status != "" {
		status := c.Status
		if c.Conclusion != "" {
			status = "COMPLETED"
		}
		switch status {
		case "COMPLETED":
			switch c.Conclusion {
			case "SUCCESS", "NEUTRAL", "SKIPPED", "CANCELLED":
				return "ok"
			default:
				return "fail"
			}
		case "IN_PROGRESS", "QUEUED":
			return "pending"
		default:
			return "fail"
		}
	}
	// StatusContext flavor.
	switch c.State {
	case "SUCCESS":
		return "ok"
	case "PENDING", "EXPECTED":
		return "pending"
	default:
		return "fail"
	}
}

// CIEmoji ports pr-list's ci_emoji: fail beats pending beats ok; no checks
// at all means "⏳". The "dispatch / dispatch" check is ignored.
// FailingChecks lists the names of the checks that failed, in order,
// skipping the same checks CIEmoji skips.
func FailingChecks(checks []checkContext) []string {
	var out []string
	for _, c := range checks {
		if c.label() == "dispatch / dispatch" || (c.Status == "" && c.State == "") {
			continue
		}
		if c.verdict() == "fail" && !slices.Contains(out, c.label()) {
			out = append(out, c.label())
		}
	}
	return out
}

// CancelledChecks returns the names of check runs that were cancelled.
// The verdict counts a cancelled run as passing (it's no finding about the
// code), but GitHub's rollup counts it as failing and blocks the merge
// until it's re-run (#186).
func CancelledChecks(checks []checkContext) []string {
	var out []string
	for _, c := range checks {
		if c.Status == "COMPLETED" && c.Conclusion == "CANCELLED" && !slices.Contains(out, c.label()) {
			out = append(out, c.label())
		}
	}
	return out
}

// PassingChecks returns the names of checks that passed.
func PassingChecks(checks []checkContext) []string {
	var out []string
	for _, c := range checks {
		if c.label() == "dispatch / dispatch" || (c.Status == "" && c.State == "") {
			continue
		}
		if c.verdict() == "ok" && !slices.Contains(out, c.label()) {
			out = append(out, c.label())
		}
	}
	return out
}

func CIEmoji(checks []checkContext) CIState {
	var sawFail, sawPending bool
	counted := 0
	for _, c := range checks {
		if c.label() == "dispatch / dispatch" {
			continue
		}
		if c.Status == "" && c.State == "" {
			continue
		}
		counted++
		switch c.verdict() {
		case "fail":
			sawFail = true
		case "pending":
			sawPending = true
		}
	}
	if counted == 0 {
		return CINone
	}
	switch {
	case sawFail:
		return CIFail
	case sawPending:
		return CIPending
	default:
		return CIOK
	}
}

// requiredCI sums up the checks the base branch's rules require, as a
// merge does: CIFail if one failed, CIPending if one is running or hasn't
// reported yet, CIOK once all passed, CINone when none is required.
// missing lists the required checks with nothing on the head yet (a job
// GitHub creates only once the jobs it needs have finished leaves no
// trace until then); it is only worked out when complete says every check
// was read.
func requiredCI(checks []checkContext, required map[string]bool, complete bool) (CIState, []string) {
	if len(required) == 0 {
		return CINone, nil
	}
	seen := map[string]bool{}
	var fail, pending bool
	for _, c := range checks {
		if !required[c.label()] || (c.Status == "" && c.State == "") {
			continue
		}
		seen[c.label()] = true
		switch c.verdict() {
		case "fail":
			fail = true
		case "pending":
			pending = true
		}
	}
	var missing []string
	if complete {
		for name := range required {
			if !seen[name] {
				missing = append(missing, name)
			}
		}
		slices.Sort(missing)
	}
	switch {
	case fail:
		return CIFail, missing
	case pending || len(missing) > 0:
		return CIPending, missing
	}
	return CIOK, missing
}

// runningChecks counts the checks of any kind, required or not, still
// queued or running, skipping the same checks CIEmoji skips.
func runningChecks(checks []checkContext) int {
	n := 0
	for _, c := range checks {
		if c.label() == "dispatch / dispatch" || (c.Status == "" && c.State == "") {
			continue
		}
		if c.verdict() == "pending" {
			n++
		}
	}
	return n
}

// myStandingChanges is the commit my latest approve-or-request review was
// on when it requests changes, "" when it doesn't (or I haven't reviewed).
func myStandingChanges(reviews []reviewNode, me string) string {
	if state, at := myStandingVerdict(reviews, me); state == "CHANGES_REQUESTED" {
		return at
	}
	return ""
}

// myStandingApproval is the commit my latest approve-or-request review
// was made on when it approves, else "".
func myStandingApproval(reviews []reviewNode, me string) string {
	if state, at := myStandingVerdict(reviews, me); state == "APPROVED" {
		return at
	}
	return ""
}

// myStandingVerdict is my latest approve-or-request review: its state and
// the commit it was made on ("" when GitHub doesn't say), or "", "" when I
// haven't given one.
func myStandingVerdict(reviews []reviewNode, me string) (state, at string) {
	if me == "" {
		return "", ""
	}
	for _, r := range reviews {
		if !strings.EqualFold(r.Author.Login, me) || (r.State != "APPROVED" && r.State != "CHANGES_REQUESTED") {
			continue
		}
		state, at = r.State, ""
		if r.Commit != nil {
			at = r.Commit.Oid
		}
	}
	return state, at
}

// CCEmoji ports the codecov/patch column: ✅ only on SUCCESS, ❌ otherwise,
// blank when absent (matching pr-list, NEUTRAL/SKIPPED still show ❌).
func CCEmoji(checks []checkContext) CIState {
	for _, c := range checks {
		if c.label() == "codecov/patch" {
			if c.Conclusion == "SUCCESS" || c.State == "SUCCESS" {
				return CIOK
			}
			return CIFail
		}
	}
	return CIBlank
}

// latestMeaningful maps each reviewer login to their latest APPROVED or
// CHANGES_REQUESTED state (reviews arrive oldest-first).
func latestMeaningful(reviews []reviewNode) map[string]string {
	m := map[string]string{}
	for _, r := range reviews {
		if r.State != "APPROVED" && r.State != "CHANGES_REQUESTED" {
			continue
		}
		m[r.Author.Login] = r.State
	}
	return m
}

// ReviewEmoji ports pr-list's review_emoji over per-reviewer latest states.
// "me" flags my own review so ❗/‼️ logic can apply.
func ReviewEmoji(reviews []reviewNode, me string) string {
	states := latestMeaningful(reviews)
	if len(states) == 0 {
		return " "
	}
	myState := ""
	if me != "" {
		myState = states[me]
	}
	otherApproves, otherCount := false, 0
	allApproved, allChanges := true, true
	for login, st := range states {
		switch st {
		case "APPROVED":
			allChanges = false
		case "CHANGES_REQUESTED":
			allApproved = false
		}
		if login == me {
			continue
		}
		otherCount++
		if st == "APPROVED" {
			otherApproves = true
		}
	}
	iBlocked := myState == "CHANGES_REQUESTED"
	switch {
	case allApproved:
		return "✅"
	case iBlocked && otherApproves:
		return "‼️"
	case iBlocked && otherCount == 0:
		return "❗"
	case allChanges:
		return "❌"
	default:
		return "🟡"
	}
}

// botReviewCell ports the BOT column: bot review emoji if present,
// otherwise ⏳ when the PR was updated in the last 7 minutes, else ❓.
func botReviewCell(botEmoji string, updatedAt time.Time) string {
	if botEmoji != " " {
		return botEmoji
	}
	if time.Since(updatedAt) < 7*time.Minute {
		return "⏳"
	}
	return "❓"
}

func myLatestApproves(reviews []reviewNode, me string) bool {
	if me == "" {
		return false
	}
	return latestMeaningful(reviews)[me] == "APPROVED"
}

func anyApprove(reviews []reviewNode, me string) bool {
	states := latestMeaningful(reviews)
	for login, st := range states {
		if login != me && st == "APPROVED" {
			return true
		}
	}
	return false
}

// actor is a timestamped action used for the LAST column.
type actor struct {
	login string
	at    time.Time
}

// LastActor ports pr-list's last_actor: the most recent non-bot actor among
// reviews, comments, and recent commits; falls back to the PR author.
func LastActor(n prNode, bots *BotFilter) string {
	var acts []actor
	for _, r := range n.Reviews.Nodes {
		if !bots.IsBot(r.Author.Login) {
			acts = append(acts, actor{r.Author.Login, r.Submitted})
		}
	}
	for _, c := range n.Comments.Nodes {
		if !bots.IsBot(c.Author.Login) {
			acts = append(acts, actor{c.Author.Login, c.CreatedAt})
		}
	}
	for _, cm := range n.RecentCommits.Nodes {
		if len(cm.Commit.Authors.Nodes) == 0 {
			continue
		}
		a := cm.Commit.Authors.Nodes[0]
		login := a.Name
		if a.User != nil && a.User.Login != "" {
			login = a.User.Login
		}
		if !bots.IsBot(login) {
			acts = append(acts, actor{login, cm.Commit.CommittedDate})
		}
	}
	if len(acts) == 0 {
		return n.Author.Login
	}
	sort.Slice(acts, func(i, j int) bool { return acts[i].at.Before(acts[j].at) })
	return acts[len(acts)-1].login
}

// RanChecks are the names of the head's checks that ran or are running:
// every check but a skipped one, each name once, in rollup order.
func RanChecks(checks []checkContext) []string {
	var out []string
	for _, c := range checks {
		if strings.EqualFold(c.Conclusion, "SKIPPED") {
			continue
		}
		if name := c.label(); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

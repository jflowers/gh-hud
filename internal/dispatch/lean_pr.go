package dispatch

// Lean PR tasks (openspec/changes/lean-pr-tasks): what the hub checks
// once a lean feedback, ci or rebase run's checkout is inspected, and the
// feedback-triage artifact it writes for a lean feedback run. Also the
// harness, result and pull request every run's Record carries, and the
// review dispatch a feedback run answers, read at launch whatever ran it
// (run-record-harness).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/gh"
	"github.com/jflowers/gh-hud/internal/lean"
)

// Harnesses a Record names.
const (
	HarnessOpencode = "opencode"
	HarnessLean     = "lean"
)

// harnessOf is what runs r.
func harnessOf(r Record) string {
	if r.Agent != "" {
		return HarnessLean
	}
	return HarnessOpencode
}

// runResult is a finished run's Record.Result: "" when its outcome is
// unknown, never "failed".
func runResult(r Record, o outcome) string {
	switch {
	case o.code == nil:
		return ""
	case *o.code != 0:
		return lean.StatusFailed
	case r.Agent != "" && o.status != "":
		return o.status
	}
	return lean.StatusDone
}

// runPR is the pull request a finished run opened or pushed to: the one
// a lean run named, or a PR task's own when the run pushed to it; 0 when
// neither is known.
func runPR(r Record, o outcome, in inspection) int {
	if o.pr > 0 {
		return o.pr
	}
	if r.Task.onPRHead() && len(in.runPushed) > 0 {
		return r.Num
	}
	return 0
}

// judgeLeanAfter finishes judging a lean PR-task run once its checkout is
// inspected: done means pushed, the push kept the pre-run head's work,
// and a feedback run leaves its feedback-triage artifact. An issue run,
// or one that already failed, is returned as it is.
func (d *Dispatcher) judgeLeanAfter(ctx context.Context, m Machine, r Record, o outcome, in inspection) outcome {
	if !r.Task.onPRHead() || o.code == nil || *o.code != 0 {
		return o
	}
	if o = judgeLeanPush(ctx, m, r, o, in); o.code == nil || *o.code != 0 || r.Task != TaskFeedback {
		return o
	}
	round, err := d.writeLeanTriage(ctx, m, r, o, in)
	if err != nil {
		return leanFailedAs(o, "feedback-triage artifact: "+err.Error())
	}
	o.round = round
	return o
}

// leanFailedAs is o failed for why, keeping the model and usage it read
// from the log. The PR it named isn't kept: a failed run's PR is the one
// it pushed to, if any (runPR).
func leanFailedAs(o outcome, why string) outcome {
	f := leanFailed(o.summary, why)
	f.model, f.usage, f.status = o.model, o.usage, lean.StatusFailed
	return f
}

// judgeLeanPush checks a PR-task run's push (FR-006): "done" needs a
// commit pushed during the run, "nothing" with commits pushed is done,
// and a push must keep every commit reachable from the head the run
// started on, rebased or not.
func judgeLeanPush(ctx context.Context, m Machine, r Record, o outcome, in inspection) outcome {
	if in.head == "" {
		// The inspection didn't run, so what was pushed is unknown.
		return outcome{summary: o.summary, reason: "couldn't check what the run pushed: " + orNone(in.err), model: o.model, usage: o.usage, pr: o.pr}
	}
	pushed := in.runPushed
	switch {
	case o.status == lean.StatusDone && len(pushed) == 0:
		return leanFailedAs(o, "reported done but pushed nothing")
	case o.status == lean.StatusNothing && len(pushed) > 0:
		o.status = lean.StatusDone
		o.summary = truncateRunes(fmt.Sprintf("[Recorded as done: the agent reported nothing to do, but pushed %d commit(s).]\n\n%s", len(pushed), o.summary), summaryMax)
	}
	if len(pushed) == 0 || r.StartHead == "" {
		return o
	}
	dropped, err := droppedCommits(ctx, m, r.Dir, r.StartHead, in.head)
	switch {
	case err != nil:
		return leanFailedAs(o, "couldn't check the push kept the pre-run head: "+err.Error())
	case len(dropped) > 0:
		return leanFailedAs(o, "push dropped the pre-run head's commits: "+strings.Join(dropped, "; "))
	}
	return o
}

// orNone is s, or "unknown" when it's empty.
func orNone(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

// droppedScript prints, when end doesn't descend from start, the commits
// reachable from start that end has no patch-equivalent of ("gone"), and
// the author and subject of every commit end has that start hasn't
// ("kept"), for the commits a rebase rewrote while resolving conflicts.
func droppedScript(dir, start, end string) string {
	s, e := shellQuote(start), shellQuote(end)
	return "cd -- " + shellQuoteTilde(dir) + " || exit 1\n" +
		"git cat-file -e " + s + "^{commit} && git cat-file -e " + e + "^{commit} || exit 2\n" +
		"if git merge-base --is-ancestor " + s + " " + e + "; then echo descends; exit 0; fi\n" +
		"git cherry " + e + " " + s + " | sed -n 's/^+ //p' | while IFS= read -r c; do git log -1 --format='gone%x09%h%x09%ae%x09%s' \"$c\"; done\n" +
		"git log --format='kept%x09%ae%x09%s' " + s + ".." + e + " | head -500\n"
}

// droppedCommits lists the commits reachable from start that end lost:
// none when end descends from start; otherwise each commit of start's
// that end has neither a patch-equivalent of nor a commit by the same
// author with the same subject (a rebase that resolved a conflict in it).
func droppedCommits(ctx context.Context, m Machine, dir, start, end string) ([]string, error) {
	if !validSHA(start) || !validSHA(end) {
		return nil, fmt.Errorf("start %q or end %q isn't a commit", start, end)
	}
	out, err := m.shell(ctx, droppedScript(dir, start, end))
	if err != nil {
		return nil, err
	}
	return parseDropped(out), nil
}

// parseDropped reads droppedScript's output.
func parseDropped(out string) []string {
	kept := map[string]bool{}
	type gone struct{ short, key, subject string }
	var lost []gone
	for _, line := range strings.Split(out, "\n") {
		f := strings.SplitN(line, "\t", 4)
		switch {
		case f[0] == "kept" && len(f) == 3:
			kept[f[1]+"\t"+f[2]] = true
		case f[0] == "gone" && len(f) == 4:
			lost = append(lost, gone{f[1], f[2] + "\t" + f[3], f[3]})
		}
	}
	var dropped []string
	for _, g := range lost {
		if !kept[g.key] {
			dropped = append(dropped, g.short+" "+g.subject)
		}
	}
	return dropped
}

// ---------------------------------------------------------------------------
// The review dispatch a feedback run answers

// correlationScript prints, for each of the newest review dispatch
// artifacts in a checkout, its first pr_number, timestamp, command and
// correlation_id: the input context's, the envelope's, the payload's and
// the context's, in the order the toolkit writes them.
func correlationScript(dir string) string {
	return "cd -- " + shellQuoteTilde(dir) + " 2>/dev/null || exit 0\n" +
		"d=.uf/artifacts/dispatch\n[ -d \"$d\" ] || exit 0\n" +
		"ls -t \"$d\" | grep '\\.json$' | head -200 | while IFS= read -r f; do\n" +
		"  f=\"$d/$f\"\n" +
		"  printf 'art\\t%s\\t%s\\t%s\\t%s\\n' \"$(grep -m1 -o '\"pr_number\": *[0-9]*' \"$f\")\" \"$(grep -m1 -o '\"timestamp\": *\"[^\"]*\"' \"$f\")\" \"$(grep -m1 -o '\"command\": *\"[^\"]*\"' \"$f\")\" \"$(grep -m1 -o '\"correlation_id\": *\"[^\"]*\"' \"$f\")\"\n" +
		"done\n"
}

// reviewCorrelation is the correlation id of the newest review dispatch
// (review-council) artifact for PR num in the checkout at dir, "" when
// there is none or it can't be read. Best effort: it never stops a run.
func reviewCorrelation(ctx context.Context, m Machine, dir string, num int) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := m.shell(ctx, correlationScript(dir))
	if err != nil {
		return ""
	}
	return parseCorrelation(out, num)
}

// parseCorrelation picks the newest review-council artifact for num from
// correlationScript's output.
func parseCorrelation(out string, num int) string {
	value := func(kv string) string {
		_, v, _ := strings.Cut(kv, ":")
		return strings.Trim(strings.TrimSpace(v), `"`)
	}
	best, bestAt := "", time.Time{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 5 || f[0] != "art" {
			continue
		}
		pr, err := strconv.Atoi(value(f[1]))
		if err != nil || pr != num || value(f[3]) != "review-council" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, value(f[2]))
		corr := value(f[4])
		if err != nil || !uuidShape(corr) {
			continue
		}
		if best == "" || at.After(bestAt) {
			best, bestAt = corr, at
		}
	}
	return best
}

// uuidShape reports whether s looks like a UUID: 36 characters of hex
// in 8-4-4-4-12.
func uuidShape(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
				return false
			}
		}
	}
	return true
}

// ---------------------------------------------------------------------------
// The feedback-triage artifact

// Feedback-triage 1.1.0, as the toolkit's writer stamps it
// (.opencode/lib/feedback-replies.ts).
const (
	triageDir            = ".uf/artifacts/feedback-triage"
	triageHero           = "cobalt-crush"
	triageEnvelope       = "1.0.0"
	triageType           = "feedback-triage"
	triageSchema         = "1.1.0"
	triageTimestampShape = "2006-01-02T15:04:05.000Z07:00"
)

// The 1.1.0 enums a lean run's threads can carry.
var (
	triageDecisions       = []string{"accept", "modify", "reject", "ask", "file", "reply"}
	triageClassifications = []string{"data-driven", "subjective"}
)

// triageItem is one feedback-triage 1.1.0 payload item, every field
// present, in the toolkit's order.
type triageItem struct {
	ThreadID          string   `json:"thread_id"`
	Reviewer          string   `json:"reviewer"`
	ReviewerRole      string   `json:"reviewer_role"`
	File              *string  `json:"file"`
	Line              *int     `json:"line"`
	Classification    string   `json:"classification"`
	Tier              int      `json:"tier"`
	Evidence          []string `json:"evidence"`
	Recommendation    string   `json:"recommendation"`
	Decision          string   `json:"decision"`
	DecisionReasoning *string  `json:"decision_reasoning"`
	CommitSHA         *string  `json:"commit_sha"`
	FiledIssueNumber  *int     `json:"filed_issue_number"`
	FiledIssueURL     *string  `json:"filed_issue_url"`
	DivisorAgentsUsed []string `json:"divisor_agents_used"`
	Tier2Unavailable  bool     `json:"tier2_unavailable"`
	ConflictFlag      bool     `json:"conflict_flag"`
}

// triageSummary is the 1.1.0 payload summary, counted from the items.
type triageSummary struct {
	TotalItems           int      `json:"total_items"`
	Accepted             int      `json:"accepted"`
	Modified             int      `json:"modified"`
	Rejected             int      `json:"rejected"`
	Asked                int      `json:"asked"`
	Filed                int      `json:"filed"`
	Replied              int      `json:"replied"`
	Tier1Count           int      `json:"tier1_count"`
	Tier2Count           int      `json:"tier2_count"`
	DivisorAgentsInvoked []string `json:"divisor_agents_invoked"`
}

// triageArtifact is the feedback-triage envelope around its 1.1.0
// payload. It carries no field 1.1.0 doesn't define (FR-010): the
// review dispatch it answers is on the Record, not here.
type triageArtifact struct {
	Hero          string `json:"hero"`
	Version       string `json:"version"`
	Timestamp     string `json:"timestamp"`
	ArtifactType  string `json:"artifact_type"`
	SchemaVersion string `json:"schema_version"`
	Context       struct {
		Branch        string `json:"branch"`
		Commit        string `json:"commit"`
		BacklogItemID string `json:"backlog_item_id"`
	} `json:"context"`
	Payload struct {
		PRNumber int           `json:"pr_number"`
		PRURL    string        `json:"pr_url"`
		Branch   string        `json:"branch"`
		Round    int           `json:"round"`
		Items    []triageItem  `json:"items"`
		Summary  triageSummary `json:"summary"`
	} `json:"payload"`
}

// prThread is one review thread on a pull request, as GitHub has it.
type prThread struct {
	ID       string // the thread's node id (the toolkit's thread_id)
	Path     string
	Comments []prComment
}

// prComment is one review comment in a thread.
type prComment struct {
	ID           int64
	OriginalLine int // the line it was made on; 0 for none
	Author       string
	Association  string // OWNER, MEMBER, COLLABORATOR, CONTRIBUTOR, …
	Bot          bool
}

// reviewerRole maps a comment's author to the 1.1.0 reviewer_role enum.
func reviewerRole(c prComment) string {
	switch {
	case c.Bot:
		return "bot"
	case c.Association == "OWNER" || c.Association == "MEMBER":
		return "maintainer"
	case c.Association == "COLLABORATOR":
		return "collaborator"
	case c.Association == "CONTRIBUTOR" || c.Association == "FIRST_TIME_CONTRIBUTOR" || c.Association == "FIRST_TIMER":
		return "contributor"
	}
	return "external"
}

// triageGitHub is what the artifact step reads from GitHub (hooks for
// tests; the zero value reads GitHub through gh).
type triageGitHub struct {
	threads func(ctx context.Context, repo string, num int) ([]prThread, error)
	issue   func(ctx context.Context, repo string, num int) (string, error) // its html_url
}

// reviewThreadsQuery reads a PR's review threads, a page at a time.
const reviewThreadsQuery = `query($owner: String!, $name: String!, $num: Int!, $cursor: String) {
  repository(owner: $owner, name: $name) {
    pullRequest(number: $num) {
      reviewThreads(first: 100, after: $cursor) {
        pageInfo { hasNextPage endCursor }
        nodes {
          id path
          comments(first: 100) {
            nodes { databaseId originalLine authorAssociation author { __typename login } }
          }
        }
      }
    }
  }
}`

// maxThreadPages bounds the review-thread read.
const maxThreadPages = 10

// threadPage is one page of reviewThreadsQuery's answer.
type threadPage struct {
	Repository struct {
		PullRequest struct {
			ReviewThreads struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []threadNode `json:"nodes"`
			} `json:"reviewThreads"`
		} `json:"pullRequest"`
	} `json:"repository"`
}

// threadNode is one review thread as GraphQL answers it.
type threadNode struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Comments struct {
		Nodes []struct {
			DatabaseID        int64  `json:"databaseId"`
			OriginalLine      *int   `json:"originalLine"`
			AuthorAssociation string `json:"authorAssociation"`
			Author            *struct {
				Typename string `json:"__typename"`
				Login    string `json:"login"`
			} `json:"author"`
		} `json:"nodes"`
	} `json:"comments"`
}

// thread is n as a prThread.
func (n threadNode) thread() prThread {
	t := prThread{ID: n.ID, Path: n.Path}
	for _, cm := range n.Comments.Nodes {
		c := prComment{ID: cm.DatabaseID, Association: cm.AuthorAssociation}
		if cm.OriginalLine != nil {
			c.OriginalLine = *cm.OriginalLine
		}
		if cm.Author != nil {
			c.Author, c.Bot = cm.Author.Login, cm.Author.Typename == "Bot"
		}
		t.Comments = append(t.Comments, c)
	}
	return t
}

// ghReviewThreads reads a PR's review threads from GitHub through c.
func ghReviewThreads(ctx context.Context, c *gh.Client, repo string, num int) ([]prThread, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return nil, fmt.Errorf("repo %q isn't owner/name", repo)
	}
	var out []prThread
	vars := map[string]any{"owner": owner, "name": name, "num": num}
	for range maxThreadPages {
		var page threadPage
		if err := c.Graphql(ctx, reviewThreadsQuery, vars, &page); err != nil {
			return nil, err
		}
		rt := page.Repository.PullRequest.ReviewThreads
		for _, n := range rt.Nodes {
			out = append(out, n.thread())
		}
		if !rt.PageInfo.HasNextPage {
			return out, nil
		}
		vars["cursor"] = rt.PageInfo.EndCursor
	}
	return nil, fmt.Errorf("more than %d pages of review threads", maxThreadPages)
}

// ghIssueURL is an issue's html_url, or an error when it isn't an issue
// in repo (a pull request isn't).
func ghIssueURL(ctx context.Context, c *gh.Client, repo string, num int) (string, error) {
	var is struct {
		HTMLURL     string          `json:"html_url"`
		PullRequest json.RawMessage `json:"pull_request"`
	}
	if err := c.REST(ctx, fmt.Sprintf("repos/%s/issues/%d", repo, num), &is); err != nil {
		return "", err
	}
	if len(is.PullRequest) > 0 && string(is.PullRequest) != "null" {
		return "", fmt.Errorf("#%d is a pull request", num)
	}
	return is.HTMLURL, nil
}

// triageGH is the dispatcher's GitHub reads for the artifact step.
func (d *Dispatcher) triageGH() triageGitHub {
	g := d.leanTriage
	if g.threads == nil {
		g.threads = func(ctx context.Context, repo string, num int) ([]prThread, error) {
			return ghReviewThreads(ctx, gh.New(), repo, num)
		}
	}
	if g.issue == nil {
		g.issue = func(ctx context.Context, repo string, num int) (string, error) {
			return ghIssueURL(ctx, gh.New(), repo, num)
		}
	}
	return g
}

// triageItems checks a feedback run's threads against GitHub and the
// commits the run pushed, and turns them into 1.1.0 items. Any entry
// that doesn't check out refuses the whole list.
func triageItems(ctx context.Context, g triageGitHub, r Record, threads []lean.Thread, pushed []string) ([]triageItem, error) {
	onPR, err := g.threads(ctx, r.Repo, r.Num)
	if err != nil {
		return nil, fmt.Errorf("read the review threads of #%d: %w", r.Num, err)
	}
	seen := map[int64]bool{}
	items := make([]triageItem, 0, len(threads))
	for _, t := range threads {
		if seen[t.CommentID] {
			return nil, fmt.Errorf("comment %d is listed twice", t.CommentID)
		}
		seen[t.CommentID] = true
		th, ok := threadOf(onPR, t.CommentID)
		if !ok {
			return nil, fmt.Errorf("comment %d isn't a review comment on #%d", t.CommentID, r.Num)
		}
		if err := checkThread(t, pushed); err != nil {
			return nil, fmt.Errorf("comment %d: %w", t.CommentID, err)
		}
		it := triageItemFor(th, t)
		if t.Decision == "file" {
			url, err := g.issue(ctx, r.Repo, t.Issue)
			if err != nil {
				return nil, fmt.Errorf("comment %d: issue #%d: %w", t.CommentID, t.Issue, err)
			}
			n := t.Issue
			it.FiledIssueNumber, it.FiledIssueURL = &n, &url
		}
		items = append(items, it)
	}
	return items, nil
}

// checkThread refuses a thread entry whose decision, classification,
// commit or issue doesn't fit 1.1.0 and what the run pushed.
func checkThread(t lean.Thread, pushed []string) error {
	switch {
	case !slices.Contains(triageDecisions, t.Decision):
		return fmt.Errorf("decision %q isn't one of %s", t.Decision, strings.Join(triageDecisions, ", "))
	case !slices.Contains(triageClassifications, t.Classification):
		return fmt.Errorf("classification %q isn't one of %s", t.Classification, strings.Join(triageClassifications, ", "))
	case (t.Decision == "accept" || t.Decision == "modify") && t.Commit == "":
		return fmt.Errorf("%s names no commit", t.Decision)
	case t.Commit != "" && (!validSHA(t.Commit) || !pushedCommit(pushed, t.Commit)):
		return fmt.Errorf("commit %q isn't one the run pushed", t.Commit)
	case t.Decision == "file" && t.Issue <= 0:
		return errors.New("file names no issue")
	case t.Decision != "file" && t.Issue != 0:
		return errors.New("only a file decision names an issue")
	}
	return nil
}

// triageItemFor is t's 1.1.0 item on thread th, its filed issue aside.
// The reviewer and line are the thread's first comment's: the line as
// reviewed, never where the run's edits moved it.
func triageItemFor(th prThread, t lean.Thread) triageItem {
	first := th.Comments[0]
	it := triageItem{
		ThreadID: th.ID, Reviewer: first.Author, ReviewerRole: reviewerRole(first),
		Classification: t.Classification, Tier: 1, Evidence: []string{},
		Recommendation: "author-decides", Decision: t.Decision,
		DivisorAgentsUsed: []string{},
	}
	if t.Classification == "data-driven" {
		it.Recommendation = "accept"
	}
	if th.Path != "" {
		it.File = &th.Path
	}
	if line := first.OriginalLine; line > 0 {
		it.Line = &line
	}
	if why := strings.TrimSpace(t.Why); why != "" {
		it.DecisionReasoning = &why
	}
	if t.Commit != "" {
		c := t.Commit
		it.CommitSHA = &c
	}
	return it
}

// threadOf is the thread on the PR that holds comment id.
func threadOf(threads []prThread, id int64) (prThread, bool) {
	for _, t := range threads {
		for _, c := range t.Comments {
			if c.ID == id && id > 0 {
				return t, true
			}
		}
	}
	return prThread{}, false
}

// pushedCommit reports whether sha is one of the run's pushed commits,
// which inspection lists as "<short sha> <subject>".
func pushedCommit(pushed []string, sha string) bool {
	for _, p := range pushed {
		short, _, _ := strings.Cut(p, " ")
		if len(short) >= 7 && strings.HasPrefix(sha, short) {
			return true
		}
	}
	return false
}

// renderTriage renders the artifact for round, stamped at, with the
// toolkit's two-space indent and closing newline.
func renderTriage(r Record, in inspection, items []triageItem, round int, at time.Time) ([]byte, error) {
	var a triageArtifact
	a.Hero, a.Version, a.ArtifactType, a.SchemaVersion = triageHero, triageEnvelope, triageType, triageSchema
	a.Timestamp = at.UTC().Format(triageTimestampShape)
	a.Context.Branch, a.Context.Commit = in.runBranch, in.head
	a.Context.BacklogItemID = "PR-" + strconv.Itoa(r.Num)
	p := &a.Payload
	p.PRNumber, p.PRURL, p.Branch, p.Round = r.Num, "https://github.com/"+r.Repo+"/pull/"+strconv.Itoa(r.Num), in.runBranch, round
	p.Items = items
	count := func(decision string) int {
		n := 0
		for _, it := range items {
			if it.Decision == decision {
				n++
			}
		}
		return n
	}
	p.Summary = triageSummary{
		TotalItems: len(items), Accepted: count("accept"), Modified: count("modify"), Rejected: count("reject"),
		Asked: count("ask"), Filed: count("file"), Replied: count("reply"), Tier1Count: len(items),
		DivisorAgentsInvoked: []string{},
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(a); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// triageRoundScript prints the next free round for PR num in the
// checkout: the highest pr-<num>-round-<R>.json plus one, as the
// toolkit counts it. It prints "none" where there's no .uf/.
func triageRoundScript(dir string, num int) string {
	return "cd -- " + shellQuoteTilde(dir) + " || exit 1\n" +
		"[ -d .uf ] || { echo none; exit 0; }\n" +
		"max=0\n" +
		"for f in " + triageDir + "/pr-" + strconv.Itoa(num) + "-round-*.json; do\n" +
		"  [ -e \"$f\" ] || continue\n" +
		"  n=${f##*-round-}; n=${n%.json}\n" +
		"  case $n in ''|*[!0-9]*) continue;; esac\n" +
		"  [ \"$n\" -gt \"$max\" ] && max=$n\n" +
		"done\n" +
		"echo \"round $((max + 1))\"\n"
}

// triageWriteScript writes body as the round's artifact, atomically and
// readable only by its owner, refusing a round another writer took.
func triageWriteScript(dir string, num, round int, body []byte) string {
	f := shellQuote(fmt.Sprintf("%s/pr-%d-round-%d.json", triageDir, num, round))
	return "cd -- " + shellQuoteTilde(dir) + " || exit 1\n" +
		"umask 077\nmkdir -p " + triageDir + " || exit 1\n" +
		"f=" + f + "\n" +
		"[ ! -e \"$f\" ] || { echo \"$f is already there\" >&2; exit 3; }\n" +
		"t=\"$f.tmp.$$\"\n" +
		"printf '%s' " + shellQuote(string(body)) + " >\"$t\" && mv \"$t\" \"$f\" || { rm -f \"$t\"; exit 1; }\n"
}

// writeLeanTriage writes a lean feedback run's feedback-triage artifact
// into its checkout and returns its round: 0, with nothing written, where
// the repo has no uf scaffold or the run decided no thread and pushed
// nothing. An invalid threads list writes nothing and is an error.
func (d *Dispatcher) writeLeanTriage(ctx context.Context, m Machine, r Record, o outcome, in inspection) (int, error) {
	if len(o.threads) == 0 {
		if o.status == lean.StatusNothing {
			return 0, nil
		}
		return 0, errors.New("the run pushed fixes but listed no threads")
	}
	out, err := m.shell(ctx, triageRoundScript(r.Dir, r.Num))
	if err != nil {
		return 0, fmt.Errorf("find the next round: %w", err)
	}
	out = strings.TrimSpace(out)
	if out == "none" {
		return 0, nil
	}
	round, err := strconv.Atoi(strings.TrimPrefix(out, "round "))
	if err != nil || round < 1 {
		return 0, fmt.Errorf("find the next round: got %q", out)
	}
	items, err := triageItems(ctx, d.triageGH(), r, o.threads, in.runPushed)
	if err != nil {
		return 0, err
	}
	body, err := renderTriage(r, in, items, round, time.Now())
	if err != nil {
		return 0, err
	}
	if _, err := m.shell(ctx, triageWriteScript(r.Dir, r.Num, round, body)); err != nil {
		return 0, fmt.Errorf("write round %d: %w", round, err)
	}
	return round, nil
}

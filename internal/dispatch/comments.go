package dispatch

// Comment commands (PLAN-fullsend.md, phase 1): slash commands gh-hud
// posts as a comment on a PR or issue, as you, for a bot or a workflow to
// act on: fullsend's /fs-review, /fs-fix, /ok-to-test <sha>, ... They come
// from [comments.<name>] in the config. Nothing runs on a machine, so a
// command takes no slot or checkout and never enters the queue or the
// plan; posting one is a History entry, like a dispatch.
//
// Each command can name a built-in rule that suggests it when the item's
// state calls for it, the way MenuTasks suggests agent tasks. The rules
// follow fullsend's defaults: where it runs a stage itself, they stay
// quiet; where it stops and waits for a maintainer, they suggest the
// command that moves it on.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/nameguard"
)

// CommentChoice is one comment command that can be posted on an item.
type CommentChoice struct {
	Name string // the [comments.<name>] table
	// Text is the comment exactly as it would post.
	Text string
	// Suggested: the item's state calls for it (its rule holds); Reason
	// says why, in one line.
	Suggested bool
	Reason    string
	// Confirm is what to show before posting: the command's confirm text
	// filled in, or Text when it has none.
	Confirm string
}

// CommentEvent is one comment command gh-hud posted, or failed to.
type CommentEvent struct {
	Name string `json:"name"`
	Ref  string `json:"ref"` // owner/repo#N
	Text string `json:"text"`
	// URL is the posted comment's; "" when the post failed.
	URL string    `json:"url,omitempty"`
	At  time.Time `json:"at"`
	// Suggested: its rule held when it was posted.
	Suggested bool   `json:"suggested,omitempty"`
	Err       string `json:"error,omitempty"`
	// AssignErr is why a posted /fs-code's issue couldn't be assigned to
	// you (assign.go); the post itself went through.
	AssignErr string `json:"assign_error,omitempty"`
	// Epic is the epic gh-hud posted it for, running a piece through
	// fullsend (epic_fullsend.go); "" for one you posted.
	Epic string `json:"epic,omitempty"`
}

// The comment history: the file the owner keeps it in, and how many
// events it keeps (the newest).
const (
	commentHistoryName = "comment-history.json"
	commentHistoryCap  = 300
)

// CommentChoices are the comment commands that apply to the item, the
// suggested ones first, then by name. A command whose comment needs the
// PR's head sha is left out while the head isn't known.
func (d *Dispatcher) CommentChoices(it model.Item) []CommentChoice {
	return commentChoices(d.o().Comments, it)
}

func commentChoices(comments map[string]config.CommentConfig, it model.Item) []CommentChoice {
	if it.Ref() == "" || (it.Kind != model.KindPR && it.Kind != model.KindIssue) {
		return nil
	}
	var out []CommentChoice
	for name, cc := range comments {
		if !cc.Fits(it.Kind == model.KindPR) || !cc.Covers(it.Repo) {
			continue
		}
		if cc.UsesHead() && !validSHA(it.HeadOID) {
			continue
		}
		c := CommentChoice{Name: name, Text: fillComment(cc.Comment, it), Confirm: fillComment(cc.Confirm, it)}
		if c.Confirm == "" {
			c.Confirm = c.Text
		}
		c.Reason, c.Suggested = commentRule(cc, it)
		out = append(out, c)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Suggested != out[j].Suggested {
			return out[i].Suggested
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// CommentRules is one comment command's rules for an item: whether its
// scope covers the item, whether the PR's head is known when the comment
// names it, and whether its suggestion rule holds.
type CommentRules struct {
	Name string
	Text string // the comment as it would post
	// Suggested: every rule is met (CommentChoices marks it suggested).
	Suggested bool
	Rules     []model.Rule
}

// commentRuleText says what each suggestion rule looks for.
var commentRuleText = map[string]string{
	"review_waiting": "fullsend waits for a maintainer to ask for a review: requires-manual-review, or a Dependabot or fork PR with no review of the head",
	"e2e_waiting":    "e2e waits for a maintainer's go-ahead: a fork PR, or an author without write access, with none of its checks run on the head",
	"fix_waiting":    "fullsend's review wants changes its fix agent won't make by itself, or the fix loop is near its cap (needs-human)",
	"fix_loop_live":  "fullsend's fix agent is answering its review on its own",
	"triage_waiting": "Triage waits: someone answered its needs-info, or it found the issue blocked",
	"code_waiting":   "Triage left the go-ahead to a maintainer: triaged or feature, not ready-to-code",
}

// commentRulesFor explains each comment command that goes on the item's
// kind and whose orgs/repos cover its repo, by name. A command scoped
// elsewhere is left out: listing fullsend's commands, each with "orgs/repos
// cover" unmet, on every repo without fullsend read as if they applied.
func commentRulesFor(comments map[string]config.CommentConfig, it model.Item) []CommentRules {
	if it.Ref() == "" || (it.Kind != model.KindPR && it.Kind != model.KindIssue) {
		return nil
	}
	names := make([]string, 0, len(comments))
	for name, cc := range comments {
		if cc.Fits(it.Kind == model.KindPR) && cc.Covers(it.Repo) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	out := make([]CommentRules, 0, len(names))
	for _, name := range names {
		cc := comments[name]
		cr := CommentRules{Name: name, Text: fillComment(cc.Comment, it)}
		cr.Rules = append(cr.Rules, model.Rule{Text: fmt.Sprintf("[comments.%s] orgs/repos cover %s", name, it.Repo), Met: true})
		if cc.UsesHead() {
			r := model.Rule{Text: "The PR's head commit is known", Met: validSHA(it.HeadOID)}
			if !r.Met {
				r.Detail = "the comment names it"
			}
			cr.Rules = append(cr.Rules, r)
		}
		if cc.Suggest == "" {
			cr.Rules = append(cr.Rules, model.Rule{Text: "A rule suggests it", Detail: "no suggest rule: offered, never suggested"})
		} else {
			why, ok := commentRule(cc, it)
			cr.Rules = append(cr.Rules, model.Rule{Text: commentRuleText[cc.Suggest], Met: ok, Detail: why})
		}
		cr.Suggested = model.AllMet(cr.Rules)
		out = append(out, cr)
	}
	return out
}

// fillComment fills a comment or confirm template from the item.
func fillComment(tmpl string, it model.Item) string {
	short := it.HeadOID
	if len(short) > 7 {
		short = short[:7]
	}
	return strings.NewReplacer("{num}", strconv.Itoa(it.Num), "{head}", it.HeadOID, "{head_short}", short).Replace(strings.TrimSpace(tmpl))
}

func validSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// PostComment posts the named comment command on the item, as you (the
// hub's own gh), and records it in the history. It refuses a command that
// doesn't apply to the item. A failed post is recorded too, and returned.
func (d *Dispatcher) PostComment(ctx context.Context, name string, it model.Item) (CommentEvent, error) {
	if !d.owns() {
		return CommentEvent{}, d.followerErr()
	}
	cc, ok := d.o().Comments[name]
	if !ok {
		return CommentEvent{}, fmt.Errorf("no comment command %q (config [comments.%s])", name, name)
	}
	ref := it.Ref()
	switch {
	case ref == "":
		return CommentEvent{}, errors.New("item has no PR/issue number")
	case !cc.Fits(it.Kind == model.KindPR):
		return CommentEvent{}, fmt.Errorf("%s goes on %s, and %s isn't one", name, commentOnText(cc.On), ref)
	case !cc.Covers(it.Repo):
		return CommentEvent{}, fmt.Errorf("%s doesn't apply in %s (its orgs, repos and exclude_repos)", name, it.Repo)
	case cc.UsesHead() && !validSHA(it.HeadOID):
		return CommentEvent{}, fmt.Errorf("%s needs %s's head commit, and it isn't known", name, ref)
	}
	_, suggested := commentRule(cc, it)
	ev := CommentEvent{Name: name, Ref: ref, Text: fillComment(cc.Comment, it), At: time.Now(), Suggested: suggested}
	url, err := d.addComment(ctx, it, ev.Text)
	ev.URL = url
	if err != nil {
		ev.Err = err.Error()
	} else if it.Kind == model.KindIssue && isFsCode(ev.Text) {
		// fullsend works the issue for you: it's yours (assign.go).
		if aerr := d.assignItem(ctx, it); aerr != nil {
			ev.AssignErr = clip(aerr.Error(), 200)
		}
	}
	d.recordCommentEvent(ev)
	if err != nil {
		return ev, fmt.Errorf("post %s on %s: %w", name, ref, err)
	}
	return ev, nil
}

func commentOnText(on string) string {
	switch on {
	case config.CommentOnPR:
		return "a PR"
	case config.CommentOnIssue:
		return "an issue"
	}
	return "a PR or issue"
}

// addComment posts body on the item and returns the comment's URL.
func (d *Dispatcher) addComment(ctx context.Context, it model.Item, body string) (string, error) {
	if err := nameguard.Check(it.Repo, body); err != nil {
		return "", err
	}
	id := it.NodeID
	if id == "" {
		var err error
		if id, err = d.subjectID(ctx, it.Repo, it.Num); err != nil {
			return "", err
		}
	}
	var out struct {
		AddComment struct {
			CommentEdge struct {
				Node struct {
					URL string `json:"url"`
				} `json:"node"`
			} `json:"commentEdge"`
		} `json:"addComment"`
	}
	const q = `mutation($id: ID!, $body: String!) {
  addComment(input: {subjectId: $id, body: $body}) { commentEdge { node { url } } } }`
	if err := d.mutate(ctx, q, map[string]any{"id": id, "body": body}, &out); err != nil {
		return "", err
	}
	return out.AddComment.CommentEdge.Node.URL, nil
}

// subjectID is the node ID of issue or PR num in repo.
func (d *Dispatcher) subjectID(ctx context.Context, repo string, num int) (string, error) {
	owner, name, ok := strings.Cut(repo, "/")
	if !ok {
		return "", fmt.Errorf("bad repo %q", repo)
	}
	q := fmt.Sprintf("query { repository(owner: %q, name: %q) { issueOrPullRequest(number: %d) { ... on Issue { id } ... on PullRequest { id } } } }", owner, name, num)
	var data struct {
		Repository *struct {
			Item *struct {
				ID string `json:"id"`
			} `json:"issueOrPullRequest"`
		} `json:"repository"`
	}
	if err := d.query(ctx, q, &data); err != nil {
		return "", err
	}
	if data.Repository == nil || data.Repository.Item == nil || data.Repository.Item.ID == "" {
		return "", fmt.Errorf("%s#%d isn't an issue or PR GitHub knows", repo, num)
	}
	return data.Repository.Item.ID, nil
}

// CommentHistory returns the comment events, newest first.
func (d *Dispatcher) CommentHistory() []CommentEvent {
	d.historyMu.Lock()
	defer d.historyMu.Unlock()
	d.loadCommentsLocked()
	out := make([]CommentEvent, len(d.comments))
	for i, e := range d.comments {
		out[len(d.comments)-1-i] = e
	}
	return out
}

// recordCommentEvent appends e to the history. Only the dispatch owner
// posts, so only it writes the file; a follower reads the owner's.
func (d *Dispatcher) recordCommentEvent(e CommentEvent) {
	d.historyMu.Lock()
	defer d.historyMu.Unlock()
	d.loadCommentsLocked()
	d.comments = append(d.comments, e)
	if n := len(d.comments); n > commentHistoryCap {
		d.comments = append([]CommentEvent(nil), d.comments[n-commentHistoryCap:]...)
	}
	data, err := json.Marshal(d.comments)
	if err != nil {
		return
	}
	path := filepath.Join(d.o().StateDir, commentHistoryName)
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) != nil || os.Rename(tmp, path) != nil {
		return
	}
	if st, err := os.Stat(path); err == nil {
		d.commentsMod = st.ModTime()
	}
}

// loadCommentsLocked (re)reads the comment history when the file changed
// since the last load or save. Caller holds historyMu.
func (d *Dispatcher) loadCommentsLocked() {
	path := filepath.Join(d.o().StateDir, commentHistoryName)
	st, err := os.Stat(path)
	if err != nil || st.ModTime().Equal(d.commentsMod) {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var es []CommentEvent
	if json.Unmarshal(data, &es) == nil {
		d.comments, d.commentsMod = es, st.ModTime()
	}
}

// The suggestion rules (config.CommentRules). Each returns why the item's
// state calls for the command, and whether it does.

func commentRule(cc config.CommentConfig, it model.Item) (string, bool) {
	switch cc.Suggest {
	case "review_waiting":
		return reviewWaiting(it)
	case "e2e_waiting":
		return e2eWaiting(it, cc.Checks)
	case "fix_waiting":
		return fixWaiting(it)
	case "fix_loop_live":
		return fixLoopLive(it)
	case "triage_waiting":
		return triageWaiting(it)
	case "code_waiting":
		return codeWaiting(it)
	}
	return "", false
}

// fullsend's apps, as GraphQL names them (no "[bot]"): the org's own app
// set, and the shared fullsend-ai one.
func fullsendBot(repo, role string) []string {
	owner, _, _ := strings.Cut(repo, "/")
	bots := []string{"fullsend-ai-" + role}
	if !strings.EqualFold(owner, "fullsend-ai") {
		bots = append(bots, owner+"-"+role)
	}
	return bots
}

func isLogin(login string, logins []string) bool {
	login = strings.TrimSuffix(login, "[bot]")
	return slices.ContainsFunc(logins, func(l string) bool { return strings.EqualFold(l, login) })
}

func hasLabel(it model.Item, label string) bool {
	return slices.ContainsFunc(it.Labels, func(l string) bool { return strings.EqualFold(l, label) })
}

// botReview is the review bot's latest review of the item, if any.
func botReview(it model.Item) (model.Review, bool) {
	bots := fullsendBot(it.Repo, "review")
	for i := len(it.Reviews) - 1; i >= 0; i-- {
		if isLogin(it.Reviews[i].Author, bots) {
			return it.Reviews[i], true
		}
	}
	return model.Review{}, false
}

func isDependabot(it model.Item) bool { return isLogin(it.Author, []string{"dependabot"}) }

// canWrite approximates "the author has write access" from GitHub's
// authorAssociation: an owner, member or collaborator.
func canWrite(it model.Item) bool {
	switch it.AuthorAssoc {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true
	}
	return false
}

// reviewWaiting: fullsend doesn't review a fork or Dependabot PR on its
// own, and stops on requires-manual-review.
func reviewWaiting(it model.Item) (string, bool) {
	if it.Kind != model.KindPR {
		return "", false
	}
	if hasLabel(it, "requires-manual-review") {
		return "fullsend wants a maintainer: its review agents disagreed, or the PR touches a protected path (requires-manual-review)", true
	}
	if r, ok := botReview(it); ok && r.Commit == it.HeadOID {
		return "", false
	}
	switch {
	case isDependabot(it):
		return "fullsend doesn't review a Dependabot PR on its own", true
	case it.Fork:
		return "no fullsend review of the head yet, and fullsend doesn't review an outside fork PR on its own", true
	}
	return "", false
}

// e2eWaiting: e2e never runs on a fork PR, or one by an author without
// write access, until a maintainer names the reviewed head.
func e2eWaiting(it model.Item, checks []string) (string, bool) {
	if it.Kind != model.KindPR || (!it.Fork && (it.AuthorBot || canWrite(it))) {
		return "", false
	}
	for _, c := range checks {
		if slices.ContainsFunc(it.RanChecks, func(r string) bool { return strings.EqualFold(r, c) }) {
			return "", false
		}
	}
	who := "a fork PR"
	if !it.Fork {
		who = "an author without write access"
	}
	return fmt.Sprintf("e2e hasn't run on %s: %s needs a maintainer's go-ahead", short(it.HeadOID), who), true
}

// fixEligible reports whether fullsend's fix agent answers the review bot
// on this PR by itself: a same-repo PR by the coder bot, or labelled
// fullsend-fix, and not fullsend-no-fix.
func fixEligible(it model.Item) bool {
	if it.Fork || hasLabel(it, "fullsend-no-fix") {
		return false
	}
	return isLogin(it.Author, fullsendBot(it.Repo, "coder")) || hasLabel(it, "fullsend-fix")
}

// fixWaiting: the review bot asked for changes on the head and fullsend
// won't start a fix itself, or the loop is near its cap (needs-human).
func fixWaiting(it model.Item) (string, bool) {
	if it.Kind != model.KindPR {
		return "", false
	}
	if hasLabel(it, "needs-human") {
		return "the fix loop is near its cap (needs-human)", true
	}
	r, ok := botReview(it)
	if !ok || r.State != "CHANGES_REQUESTED" || r.Commit != it.HeadOID || fixEligible(it) {
		return "", false
	}
	return "fullsend's review asked for changes, and its fix agent won't start on this PR by itself", true
}

// fixLoopLive: the fix agent is answering the review bot on this PR by
// itself, so /fs-fix-stop would stop it.
func fixLoopLive(it model.Item) (string, bool) {
	if it.Kind != model.KindPR || !fixEligible(it) {
		return "", false
	}
	if r, ok := botReview(it); !ok || r.State != "CHANGES_REQUESTED" {
		return "", false
	}
	return "fullsend's fix agent is answering its review's findings on its own", true
}

// triageWaiting: triage asked for information and someone has since
// answered (a comment doesn't re-run triage), or triage found it blocked.
func triageWaiting(it model.Item) (string, bool) {
	if it.Kind != model.KindIssue {
		return "", false
	}
	if hasLabel(it, "needs-info") {
		triage := fullsendBot(it.Repo, "triage")
		var asked, answered time.Time
		for _, c := range it.Comments {
			switch {
			case isLogin(c.Author, triage):
				asked = c.At
			case !isLogin(c.Author, fullsendBot(it.Repo, "coder")) && c.At.After(answered):
				answered = c.At
			}
		}
		if answered.After(asked) {
			return "new comment since triage asked for more information (needs-info)", true
		}
		return "", false
	}
	if hasLabel(it, "blocked") {
		return "triage found it blocked; another triage checks the blocker", true
	}
	return "", false
}

// codeWaiting: triage passed it but left the go-ahead to a maintainer.
func codeWaiting(it model.Item) (string, bool) {
	if it.Kind != model.KindIssue || hasLabel(it, "ready-to-code") {
		return "", false
	}
	for _, l := range []string{"triaged", "feature"} {
		if hasLabel(it, l) {
			return fmt.Sprintf("triage left the go-ahead to a maintainer (%s)", l), true
		}
	}
	return "", false
}

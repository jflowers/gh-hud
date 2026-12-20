package model

// Review asks: in ReviewAskOrgs, someone with triage access or more who
// asks for your review of a PR puts the PR in the Agent review queue,
// whatever [dispatch.review]'s orgs and repos say (exclude_repos still
// holds). They ask in one of two ways.
//
// By mention: the newest mention of you on the PR (its body, a comment or
// a review) is the one that counts:
//
//   - its author is an org member (authorAssociation MEMBER or OWNER), not
//     you and not a bot;
//   - it reads as a review ask (reviewAskWords: "review", "take another
//     look", "ready for you", "do you approve", ...), and isn't a slash
//     command (/fs-fix Address @you's review ...).
//
// By review request: GitHub's own request for your review (the Reviewers
// box, or re-requesting after you've reviewed) that's still pending. The
// newest request of you counts; its requester must be someone other than
// you, and not a bot (a CODEOWNERS request a bot's PR makes for itself
// isn't anyone asking).
//
// Either way, the asker's role on the repo must be triage, write, maintain
// or admin, you mustn't have reviewed the PR since, and your standing
// verdict mustn't be an approval of its head. When both kinds ask, the
// newer one is the ask.
//
// Your review answers the ask, so the next refresh drops it; only a new
// mention or request asks again.

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jflowers/gh-hud/internal/gh"
)

// ReviewAskOrgs are the orgs where a review ask (see above) starts a
// review.
var ReviewAskOrgs = []string{"fullsend-ai"}

// ReviewAsk is someone asking you to review a PR: a mention, or GitHub's
// review request.
type ReviewAsk struct {
	By        string    // the asker's login
	Role      string    // their role on the repo: triage, write, maintain, admin or a custom role
	At        time.Time // when they asked
	URL       string    // the comment or review that asks; the PR's own URL for its body or a review request
	Requested bool      // a GitHub review request, not a mention
}

// Verb is how the ask was made, for "<who> <verb> <when> ago".
func (a ReviewAsk) Verb() string {
	if a.Requested {
		return "requested your review"
	}
	return "asked"
}

// InReviewAskOrg reports whether the item's repo is owned by one of
// ReviewAskOrgs.
func (i Item) InReviewAskOrg() bool {
	owner, _, ok := strings.Cut(i.Repo, "/")
	return ok && slices.ContainsFunc(ReviewAskOrgs, func(o string) bool { return strings.EqualFold(owner, o) })
}

// Asked reports whether someone asked you to review this PR, and it's
// someone else's: a review ask on your own PR means nothing to gh-hud.
func (i Item) Asked() bool {
	return i.Kind == KindPR && i.ReviewAsk != nil && i.Cats&CatMy == 0
}

// reviewAskWords is what makes a mention a review ask. It's deliberately
// broad: a maintainer pinging you on a PR is almost always waiting on you,
// and a mention that isn't (thanks, a question) rarely says these.
var reviewAskWords = regexp.MustCompile(`(?i)\b(?:(?:re-?)?review|ptal\b|approv|lgtm\b|sign[- ]?off|blessing|change request|another look|(?:take|have) a look|look again|ready for you)`)

// mentionsLogin reports whether body @-mentions login outside quoted
// lines ("> ..."), which repeat what someone else said.
func mentionsLogin(body, login string) bool {
	if login == "" {
		return false
	}
	re := mentionRE(login)
	for _, line := range strings.Split(body, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), ">") {
			continue
		}
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

// mentionREs holds each login's mention pattern, compiled once: a refresh
// checks every text on every asked-about PR, all against the same login.
var mentionREs sync.Map // lowercase login -> *regexp.Regexp

// mentionRE matches an @-mention of login, case ignored, not inside an
// email address, a path or a longer login.
func mentionRE(login string) *regexp.Regexp {
	key := strings.ToLower(login)
	if re, ok := mentionREs.Load(key); ok {
		return re.(*regexp.Regexp)
	}
	re, _ := mentionREs.LoadOrStore(key, regexp.MustCompile(`(?i)(?:^|[^\w@/.-])@`+regexp.QuoteMeta(login)+`(?:[^\w-]|$)`))
	return re.(*regexp.Regexp)
}

// askText is one way a PR can ask me: its body, a comment or a review
// that may mention me, or a pending GitHub request for my review
// (Request).
type askText struct {
	By      string
	Bot     bool
	Assoc   string // authorAssociation: OWNER, MEMBER, COLLABORATOR, ...; "" for a request
	Body    string
	At      time.Time
	URL     string
	Request bool // a pending review request of me, not a text
}

// askCandidate is the newer of the newest mention of me in texts, if it
// reads as a review ask by an org member, and the newest pending review
// request of me by someone else, if I haven't answered either: no review
// of mine since (reviewedAt), and my verdict isn't an approval of the head
// (approvedHead). Whether the asker's role is high enough is checked
// after, since that needs GitHub.
func askCandidate(texts []askText, me string, bots *BotFilter, reviewedAt time.Time, approvedHead bool) (askText, bool) {
	if approvedHead {
		return askText{}, false
	}
	var mention, request *askText
	for i, t := range texts {
		if t.By == "" || t.Bot || strings.EqualFold(t.By, me) || bots.IsBot(t.By) {
			continue // a deleted account, a bot or me
		}
		newest := &mention
		if t.Request {
			newest = &request
		} else if !mentionsLogin(t.Body, me) {
			continue
		}
		if *newest == nil || t.At.After((*newest).At) {
			*newest = &texts[i]
		}
	}
	if mention != nil && !mentionAsks(*mention) {
		mention = nil
	}
	var ask *askText
	for _, a := range []*askText{mention, request} {
		if a != nil && a.At.After(reviewedAt) && (ask == nil || a.At.After(ask.At)) {
			ask = a
		}
	}
	if ask == nil {
		return askText{}, false
	}
	return *ask, true
}

// mentionAsks reports whether a mention of me reads as a review ask by an
// org member.
func mentionAsks(t askText) bool {
	switch {
	case strings.HasPrefix(strings.TrimSpace(t.Body), "/"):
		return false // a slash command to a bot that names me
	case t.Assoc != "MEMBER" && t.Assoc != "OWNER":
		return false
	}
	return reviewAskWords.MatchString(t.Body)
}

// askRoles are the repo roles that may ask: triage and above.
var askRoles = map[string]bool{"triage": true, "write": true, "maintain": true, "admin": true}

// roleAsks reports whether a repo role may ask for a review: triage or
// above, or a custom role with write or admin underneath (permission).
func roleAsks(role, permission string) bool {
	return askRoles[strings.ToLower(role)] || permission == "write" || permission == "admin"
}

// roleTTL is how long a looked-up repo role is trusted.
const roleTTL = time.Hour

type roleEntry struct {
	role, permission string
	at               time.Time
}

var (
	roleMu    sync.Mutex
	roleCache = map[string]roleEntry{}
)

// repoRole is login's role on repo (and the permission it maps to), from
// GitHub at most once per roleTTL.
func repoRole(ctx context.Context, c *gh.Client, repo, login string) (role, permission string, err error) {
	key := strings.ToLower(repo + "|" + login)
	roleMu.Lock()
	e, ok := roleCache[key]
	roleMu.Unlock()
	if ok && time.Since(e.at) < roleTTL {
		return e.role, e.permission, nil
	}
	var res struct {
		Permission string `json:"permission"`
		RoleName   string `json:"role_name"`
	}
	if err := c.REST(ctx, fmt.Sprintf("repos/%s/collaborators/%s/permission", repo, login), &res); err != nil {
		return "", "", err
	}
	roleMu.Lock()
	roleCache[key] = roleEntry{role: res.RoleName, permission: res.Permission, at: time.Now()}
	roleMu.Unlock()
	return res.RoleName, res.Permission, nil
}

// askFields are what a review ask is read from.
const askFields = `
        url
        body
        createdAt
        authorAssociation
        author { login __typename }
        headRefOid
        comments(last: 30) { nodes { url body createdAt authorAssociation author { login __typename } } }
        reviews(last: 30) { nodes { url body submittedAt state authorAssociation author { login __typename } commit { oid } } }
        reviewRequests(first: 30) { nodes { requestedReviewer { ... on User { login } } } }
        timelineItems(last: 30, itemTypes: [REVIEW_REQUESTED_EVENT]) { nodes { ... on ReviewRequestedEvent { createdAt actor { login __typename } requestedReviewer { ... on User { login } } } } }
`

type askAuthor struct {
	Login    string `json:"login"`
	Typename string `json:"__typename"`
}

type askPR struct {
	URL       string     `json:"url"`
	Body      string     `json:"body"`
	CreatedAt time.Time  `json:"createdAt"`
	Assoc     string     `json:"authorAssociation"`
	Author    *askAuthor `json:"author"`
	HeadOID   string     `json:"headRefOid"`
	Comments  struct {
		Nodes []struct {
			URL       string     `json:"url"`
			Body      string     `json:"body"`
			CreatedAt time.Time  `json:"createdAt"`
			Assoc     string     `json:"authorAssociation"`
			Author    *askAuthor `json:"author"`
		} `json:"nodes"`
	} `json:"comments"`
	Reviews struct {
		Nodes []struct {
			URL       string     `json:"url"`
			Body      string     `json:"body"`
			Submitted time.Time  `json:"submittedAt"`
			State     string     `json:"state"`
			Assoc     string     `json:"authorAssociation"`
			Author    *askAuthor `json:"author"`
			Commit    *struct {
				Oid string `json:"oid"`
			} `json:"commit"`
		} `json:"nodes"`
	} `json:"reviews"`
	ReviewRequests struct {
		Nodes []askRequest `json:"nodes"`
	} `json:"reviewRequests"`
	Timeline struct {
		Nodes []struct {
			CreatedAt time.Time  `json:"createdAt"`
			Actor     *askAuthor `json:"actor"`
			Reviewer  *askAuthor `json:"requestedReviewer"`
		} `json:"nodes"`
	} `json:"timelineItems"`
}

// askRequest is a pending review request; a team's has no login.
type askRequest struct {
	Reviewer *askAuthor `json:"requestedReviewer"`
}

func (a *askAuthor) login() string {
	if a == nil {
		return "" // a deleted account (ghost)
	}
	return a.Login
}

func (a *askAuthor) bot() bool { return a != nil && a.Typename == "Bot" }

// texts are the PR's body, comments and reviews, the requests of my
// review while one is pending, and when I last reviewed it and whether my
// standing verdict approves its head.
func (p askPR) texts(me string) (texts []askText, reviewedAt time.Time, approvedHead bool) {
	texts = append(texts, askText{By: p.Author.login(), Bot: p.Author.bot(), Assoc: p.Assoc, Body: p.Body, At: p.CreatedAt, URL: p.URL})
	for _, c := range p.Comments.Nodes {
		texts = append(texts, askText{By: c.Author.login(), Bot: c.Author.bot(), Assoc: c.Assoc, Body: c.Body, At: c.CreatedAt, URL: c.URL})
	}
	for _, r := range p.Reviews.Nodes {
		if strings.EqualFold(r.Author.login(), me) {
			if r.State != "PENDING" && r.Submitted.After(reviewedAt) {
				reviewedAt = r.Submitted
			}
			if r.State == "APPROVED" || r.State == "CHANGES_REQUESTED" {
				approvedHead = r.State == "APPROVED" && r.Commit != nil && r.Commit.Oid == p.HeadOID
			}
			continue
		}
		texts = append(texts, askText{By: r.Author.login(), Bot: r.Author.bot(), Assoc: r.Assoc, Body: r.Body, At: r.Submitted, URL: r.URL})
	}
	// A request event stands only while GitHub still lists me as a
	// requested reviewer: my review, or the requester taking it back,
	// clears it.
	if !slices.ContainsFunc(p.ReviewRequests.Nodes, func(r askRequest) bool { return strings.EqualFold(r.Reviewer.login(), me) }) {
		return texts, reviewedAt, approvedHead
	}
	for _, e := range p.Timeline.Nodes {
		if strings.EqualFold(e.Reviewer.login(), me) {
			texts = append(texts, askText{By: e.Actor.login(), Bot: e.Actor.bot(), At: e.CreatedAt, URL: p.URL, Request: true})
		}
	}
	return texts, reviewedAt, approvedHead
}

// askBatch is how many PRs one review-ask query reads.
const askBatch = 10

// askReadCap bounds the per-PR reads one section makes in a refresh (two
// queries), whatever the search returns: a cold start, or a burst of
// activity across many PRs, spreads over refreshes instead of spending
// the rate budget at once. A PR past the cap replays its last read, if
// it has one, and is read on a later refresh.
const askReadCap = 2 * askBatch

// askReadTTL is how long a stored read outlives the last search that
// returned its PR. A PR that leaves the searches (closed, out of the
// queue window, ask answered) stops being returned, so its read is
// dropped rather than kept for the life of the hub.
const askReadTTL = 24 * time.Hour

// askRead is one PR's last ask evaluation: what the search reported
// about it (updatedAt, head) and what reading it found (the ask, or
// none). While both stay what they were, reading again cannot find a
// different ask, so the read is skipped and the stored ask replayed.
// seen is when a search last returned the PR.
type askRead struct {
	updatedAt time.Time
	head      string
	ask       *ReviewAsk
	seen      time.Time
}

var (
	askMu    sync.Mutex
	askReads = map[string]askRead{} // PR URL -> its last read
)

// unreadAsks returns the prs to read now, replaying the stored ask of
// each other one into out. A PR needs a read only when its UpdatedAt or
// head moved since the last one; anything that could change the ask — a
// mention, comment, review, request or push — moves at least one of them
// (the api-rate-budget guard). Of those, the askReadCap most recently
// updated are read now; the rest replay their last read, if any, until a
// later refresh reads them. Reads of PRs no search has returned for
// askReadTTL are dropped.
func unreadAsks(prs []prNode, out map[string]*ReviewAsk, now time.Time) []prNode {
	askMu.Lock()
	defer askMu.Unlock()
	for url, e := range askReads {
		if now.Sub(e.seen) > askReadTTL {
			delete(askReads, url)
		}
	}
	fresh := make([]prNode, 0, len(prs))
	for _, n := range prs {
		e, ok := askReads[n.URL]
		if ok {
			e.seen = now
			askReads[n.URL] = e
		}
		if !ok || !e.updatedAt.Equal(n.UpdatedAt) || e.head != n.HeadRefOid {
			fresh = append(fresh, n)
			continue
		}
		replayAsk(out, n.URL, e)
	}
	if len(fresh) <= askReadCap {
		return fresh
	}
	slices.SortStableFunc(fresh, func(a, b prNode) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	for _, n := range fresh[askReadCap:] {
		if e, ok := askReads[n.URL]; ok {
			replayAsk(out, n.URL, e)
		}
	}
	return fresh[:askReadCap]
}

// replayAsk puts a stored read's ask, if it found one, into out.
func replayAsk(out map[string]*ReviewAsk, url string, e askRead) {
	if e.ask != nil {
		a := *e.ask
		out[url] = &a
	}
}

// recordAsk stores what one PR's read found, so later refreshes can
// skip it. ask may be nil: "no ask" is also a finding worth replaying.
func recordAsk(n prNode, head string, ask *ReviewAsk, now time.Time) {
	if ask != nil {
		a := *ask
		ask = &a
	}
	askMu.Lock()
	defer askMu.Unlock()
	askReads[n.URL] = askRead{updatedAt: n.UpdatedAt, head: head, ask: ask, seen: now}
}

// fetchReviewAsks finds the review asks on prs ("owner/name", number by
// URL): for each PR with one, the ask. An asker whose role can't be read
// is skipped and the error returned with the asks found.
func fetchReviewAsks(ctx context.Context, c *gh.Client, prs []prNode, me string, bots *BotFilter, timeout time.Duration) (map[string]*ReviewAsk, error) {
	out := map[string]*ReviewAsk{}
	if me == "" {
		return out, nil
	}
	// The per-PR read is the section's whole cost, and a PR that hasn't
	// changed since its last read cannot have a new ask: skip it and
	// replay what that read found. At most askReadCap PRs are read.
	now := time.Now()
	prs = unreadAsks(prs, out, now)
	var errs []string
	for start := 0; start < len(prs); start += askBatch {
		batch := prs[start:min(start+askBatch, len(prs))]
		var q strings.Builder
		var params []string
		vars := map[string]any{}
		for i, n := range batch {
			owner, name, _ := strings.Cut(n.Repo.NameWithOwner, "/")
			params = append(params, fmt.Sprintf("$o%d: String!, $n%d: String!, $k%d: Int!", i, i, i))
			fmt.Fprintf(&q, "  p%d: repository(owner: $o%d, name: $n%d) { pullRequest(number: $k%d) {%s} }\n", i, i, i, i, askFields)
			vars[fmt.Sprintf("o%d", i)] = owner
			vars[fmt.Sprintf("n%d", i)] = name
			vars[fmt.Sprintf("k%d", i)] = n.Number
		}
		query := "query(" + strings.Join(params, ", ") + ") {\n" + q.String() + "}"
		var res map[string]*struct {
			PullRequest *askPR `json:"pullRequest"`
		}
		qctx, cancel := context.WithTimeout(ctx, timeout)
		err := c.Graphql(qctx, query, vars, &res)
		cancel()
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		for i, n := range batch {
			r := res[fmt.Sprintf("p%d", i)]
			if r == nil || r.PullRequest == nil {
				continue
			}
			texts, reviewedAt, approvedHead := r.PullRequest.texts(me)
			t, ok := askCandidate(texts, me, bots, reviewedAt, approvedHead)
			ask := (*ReviewAsk)(nil)
			if ok {
				rctx, cancel := context.WithTimeout(ctx, timeout)
				role, perm, err := repoRole(rctx, c, n.Repo.NameWithOwner, t.By)
				cancel()
				if err != nil {
					errs = append(errs, fmt.Sprintf("%s's role on %s: %v", t.By, n.Repo.NameWithOwner, err))
					continue // an incomplete evaluation reads again next refresh
				}
				if roleAsks(role, perm) {
					ask = &ReviewAsk{By: t.By, Role: role, At: t.At, URL: t.URL, Requested: t.Request}
					out[n.URL] = ask
				}
			}
			recordAsk(n, r.PullRequest.HeadOID, ask, now)
		}
	}
	if len(errs) > 0 {
		return out, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return out, nil
}

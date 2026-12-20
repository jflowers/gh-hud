package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/model"
	"github.com/jflowers/gh-hud/internal/nameguard"
)

const head = "0123456789abcdef0123456789abcdef01234567"

// fullsendComments is the README's fullsend set, cut to what the tests use.
func fullsendComments() map[string]config.CommentConfig {
	fs := []string{"fullsend-ai"}
	return map[string]config.CommentConfig{
		"fs-review":   {Comment: "/fs-review", On: "pr", Orgs: fs, Suggest: "review_waiting"},
		"fs-fix":      {Comment: "/fs-fix", On: "pr", Orgs: fs, Suggest: "fix_waiting"},
		"fs-fix-stop": {Comment: "/fs-fix-stop", On: "pr", Orgs: fs, Suggest: "fix_loop_live"},
		"fs-triage":   {Comment: "/fs-triage", On: "both", Orgs: fs, Suggest: "triage_waiting"},
		"fs-code":     {Comment: "/fs-code", On: "issue", Orgs: fs, Suggest: "code_waiting"},
		"fs-retro":    {Comment: "/fs-retro", On: "both", Orgs: fs},
		"ok-to-test": {Comment: "/ok-to-test {head}", On: "pr", Repos: []string{"fullsend-ai/fullsend"},
			Suggest: "e2e_waiting", Checks: []string{"behaviour", "playback"},
			Confirm: "You reviewed {head_short}."},
	}
}

func pr(mod func(*model.Item)) model.Item {
	it := model.Item{Kind: model.KindPR, Repo: "fullsend-ai/fullsend", Num: 7, Author: "alice", AuthorAssoc: "MEMBER", HeadOID: head}
	if mod != nil {
		mod(&it)
	}
	return it
}

func issue(mod func(*model.Item)) model.Item {
	it := model.Item{Kind: model.KindIssue, Repo: "fullsend-ai/fullsend", Num: 8, Author: "alice"}
	if mod != nil {
		mod(&it)
	}
	return it
}

func suggested(cs []CommentChoice) []string {
	var out []string
	for _, c := range cs {
		if c.Suggested {
			out = append(out, c.Name)
		}
	}
	return out
}

func names(cs []CommentChoice) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.Name
	}
	return out
}

// Commands apply only where their scope says, on the kind of item they
// name, and the suggested ones come first.
func TestCommentChoicesScopeAndOrder(t *testing.T) {
	cc := fullsendComments()
	got := names(commentChoices(cc, pr(nil)))
	want := []string{"fs-fix", "fs-fix-stop", "fs-retro", "fs-review", "fs-triage", "ok-to-test"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("same-repo PR: %v, want %v", got, want)
	}
	if got := names(commentChoices(cc, issue(nil))); strings.Join(got, " ") != "fs-code fs-retro fs-triage" {
		t.Errorf("issue: %v", got)
	}
	// ok-to-test is only for fullsend/fullsend; nothing applies outside fullsend-ai.
	other := pr(func(it *model.Item) { it.Repo = "fullsend-ai/agents" })
	if got := names(commentChoices(cc, other)); strings.Contains(strings.Join(got, " "), "ok-to-test") {
		t.Errorf("agents PR offers ok-to-test: %v", got)
	}
	if got := commentChoices(cc, pr(func(it *model.Item) { it.Repo = "acme/app" })); len(got) != 0 {
		t.Errorf("acme PR: %v, want none", names(got))
	}
	// A command whose comment needs the head is left out without one.
	if got := names(commentChoices(cc, pr(func(it *model.Item) { it.HeadOID = "" }))); strings.Contains(strings.Join(got, " "), "ok-to-test") {
		t.Errorf("no head, still offers ok-to-test: %v", got)
	}
	// Suggested first.
	fork := pr(func(it *model.Item) { it.Fork = true })
	cs := commentChoices(cc, fork)
	if s := suggested(cs); strings.Join(s, " ") != "fs-review ok-to-test" || cs[0].Name != "fs-review" || cs[1].Name != "ok-to-test" {
		t.Errorf("fork PR: order %v, suggested %v", names(cs), s)
	}
}

func TestCommentTemplates(t *testing.T) {
	cs := commentChoices(fullsendComments(), pr(func(it *model.Item) { it.Fork = true }))
	for _, c := range cs {
		if c.Name != "ok-to-test" {
			continue
		}
		if c.Text != "/ok-to-test "+head {
			t.Errorf("text = %q", c.Text)
		}
		if c.Confirm != "You reviewed 0123456." {
			t.Errorf("confirm = %q", c.Confirm)
		}
		return
	}
	t.Fatal("no ok-to-test choice")
}

func TestCommentRules(t *testing.T) {
	reviewed := func(state string) func(*model.Item) {
		return func(it *model.Item) {
			it.Reviews = []model.Review{{Author: "fullsend-ai-review", State: state, Commit: head}}
		}
	}
	both := func(fs ...func(*model.Item)) func(*model.Item) {
		return func(it *model.Item) {
			for _, f := range fs {
				f(it)
			}
		}
	}
	labels := func(ls ...string) func(*model.Item) { return func(it *model.Item) { it.Labels = ls } }
	coder := func(it *model.Item) { it.Author, it.AuthorBot = "fullsend-ai-coder", true }
	fork := func(it *model.Item) { it.Fork, it.AuthorAssoc = true, "CONTRIBUTOR" }
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	comments := func(cs ...model.Comment) func(*model.Item) { return func(it *model.Item) { it.Comments = cs } }

	cases := []struct {
		name string
		it   model.Item
		want string // the suggested commands, space-separated
	}{
		{"same-repo PR fullsend handles", pr(nil), ""},
		{"fork PR, not reviewed", pr(fork), "fs-review ok-to-test"},
		{"fork PR, reviewed head, e2e ran", pr(both(fork, reviewed("APPROVED"), func(it *model.Item) { it.RanChecks = []string{"behaviour"} })), ""},
		{"fork PR, older head reviewed", pr(both(fork, reviewed("APPROVED"), func(it *model.Item) { it.Reviews[0].Commit = "old" })), "fs-review ok-to-test"},
		{"dependabot PR", pr(func(it *model.Item) { it.Author, it.AuthorBot = "dependabot", true }), "fs-review"},
		{"contributor PR, same repo", pr(func(it *model.Item) { it.AuthorAssoc = "CONTRIBUTOR" }), "ok-to-test"},
		{"manual review", pr(labels("requires-manual-review")), "fs-review"},
		{"changes asked, human PR without fullsend-fix", pr(reviewed("CHANGES_REQUESTED")), "fs-fix"},
		{"changes asked, coder PR: fix runs itself", pr(both(coder, reviewed("CHANGES_REQUESTED"))), "fs-fix-stop"},
		{"changes asked, fullsend-fix label", pr(both(labels("fullsend-fix"), reviewed("CHANGES_REQUESTED"))), "fs-fix-stop"},
		{"changes asked, fullsend-no-fix", pr(both(coder, labels("fullsend-no-fix"), reviewed("CHANGES_REQUESTED"))), "fs-fix"},
		{"needs-human", pr(both(coder, labels("needs-human"), reviewed("CHANGES_REQUESTED"))), "fs-fix fs-fix-stop"},
		{"changes asked on an older head", pr(both(reviewed("CHANGES_REQUESTED"), func(it *model.Item) { it.Reviews[0].Commit = "old" })), ""},
		{"issue, plain", issue(nil), ""},
		{"needs-info, no answer", issue(both(labels("needs-info"), comments(model.Comment{Author: "fullsend-ai-triage", At: t0}))), ""},
		{"needs-info, answered", issue(both(labels("needs-info"), comments(model.Comment{Author: "fullsend-ai-triage", At: t0}, model.Comment{Author: "alice", At: t0.Add(time.Hour)}))), "fs-triage"},
		{"needs-info, only the coder bot since", issue(both(labels("needs-info"), comments(model.Comment{Author: "fullsend-ai-triage", At: t0}, model.Comment{Author: "fullsend-ai-coder", At: t0.Add(time.Hour)}))), ""},
		{"blocked", issue(labels("blocked")), "fs-triage"},
		{"triaged", issue(labels("triaged")), "fs-code"},
		{"feature, ready-to-code", issue(labels("feature", "ready-to-code")), ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cs := commentChoices(fullsendComments(), c.it)
			if got := strings.Join(suggested(cs), " "); got != c.want {
				t.Errorf("suggested %q, want %q", got, c.want)
			}
			for _, ch := range cs {
				if ch.Suggested == (ch.Reason == "") {
					t.Errorf("%s: suggested %v with reason %q", ch.Name, ch.Suggested, ch.Reason)
				}
			}
		})
	}
}

// commentGitHub fakes the comment mutation.
type commentGitHub struct {
	bodies []string
	ids    []string
	err    error
	// assigned are the assignments, "subject→assignee"; assignErr refuses
	// them, and onAssign, when set, answers each one instead.
	assigned  []string
	assignErr error
	onAssign  func() error
}

func (g *commentGitHub) mutate(_ context.Context, q string, vars map[string]any, out any) error {
	if strings.Contains(q, "addAssigneesToAssignable") {
		if g.onAssign != nil {
			if err := g.onAssign(); err != nil {
				return err
			}
		}
		if g.assignErr != nil {
			return g.assignErr
		}
		g.assigned = append(g.assigned, vars["id"].(string)+"→"+vars["me"].(string))
		return nil
	}
	if !strings.Contains(q, "addComment") {
		return errors.New("unexpected mutation")
	}
	if g.err != nil {
		return g.err
	}
	g.ids = append(g.ids, vars["id"].(string))
	g.bodies = append(g.bodies, vars["body"].(string))
	b, _ := json.Marshal(map[string]any{"addComment": map[string]any{"commentEdge": map[string]any{"node": map[string]any{"url": "https://github.com/c/1"}}}})
	return json.Unmarshal(b, out)
}

func TestPostComment(t *testing.T) {
	d, err := New(Options{Root: t.TempDir(), StateDir: t.TempDir(), Comments: fullsendComments()})
	if err != nil {
		t.Fatal(err)
	}
	g := &commentGitHub{}
	d.ghMutate = g.mutate
	d.ghQuery = func(_ context.Context, q string, out any) error {
		if q == "query { viewer { id } }" {
			return json.Unmarshal([]byte(`{"viewer":{"id":"U_me"}}`), out)
		}
		if !strings.Contains(q, "issueOrPullRequest(number: 8)") {
			return errors.New("unexpected query " + q)
		}
		return json.Unmarshal([]byte(`{"repository":{"issueOrPullRequest":{"id":"I_8"}}}`), out)
	}
	ctx := context.Background()

	fork := pr(func(it *model.Item) { it.Fork, it.NodeID = true, "PR_7" })
	ev, err := d.PostComment(ctx, "ok-to-test", fork)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Text != "/ok-to-test "+head || ev.URL != "https://github.com/c/1" || !ev.Suggested || ev.Ref != "fullsend-ai/fullsend#7" {
		t.Errorf("event = %+v", ev)
	}
	// An issue has no node id in the refresh: it's looked up.
	if _, err := d.PostComment(ctx, "fs-code", issue(nil)); err != nil {
		t.Fatal(err)
	}
	if strings.Join(g.ids, " ") != "PR_7 I_8" || strings.Join(g.bodies, "|") != "/ok-to-test "+head+"|/fs-code" {
		t.Errorf("posted %v %v", g.ids, g.bodies)
	}
	// /fs-code hands the issue to fullsend for you: it's assigned to you.
	// No other command assigns.
	if strings.Join(g.assigned, " ") != "I_8→U_me" {
		t.Errorf("assigned %v, want only the /fs-code issue", g.assigned)
	}

	// Refusals post nothing and record nothing.
	for _, c := range []struct {
		name string
		it   model.Item
		want string
	}{
		{"nope", fork, "no comment command"},
		{"fs-code", fork, "goes on an issue"},
		{"fs-review", pr(func(it *model.Item) { it.Repo = "acme/app" }), "doesn't apply in acme/app"},
		{"ok-to-test", pr(func(it *model.Item) { it.HeadOID = "" }), "head commit"},
	} {
		if _, err := d.PostComment(ctx, c.name, c.it); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
	if len(g.bodies) != 2 {
		t.Errorf("a refusal posted: %v", g.bodies)
	}

	// A failed post is recorded with its error.
	g.err = errors.New("FORBIDDEN")
	if _, err := d.PostComment(ctx, "fs-review", fork); err == nil {
		t.Fatal("no error from a failed post")
	}
	h := d.CommentHistory()
	if len(h) != 3 || h[0].Err != "FORBIDDEN" || h[0].Name != "fs-review" || h[2].Name != "ok-to-test" {
		t.Fatalf("history = %+v", h)
	}
	// It survives a restart.
	d2, err := New(Options{Root: t.TempDir(), StateDir: d.o().StateDir})
	if err != nil {
		t.Fatal(err)
	}
	if got := d2.CommentHistory(); len(got) != 3 {
		t.Errorf("reloaded history has %d events", len(got))
	}
}

// The explanation lists every command for the item's kind that covers its
// repo, by name, with why each is or isn't suggested: the head, its rule.
func TestCommentRulesExplained(t *testing.T) {
	cc := fullsendComments()
	byName := func(cs []CommentRules) map[string]CommentRules {
		out := map[string]CommentRules{}
		for _, c := range cs {
			out[c.Name] = c
		}
		return out
	}
	fork := pr(func(it *model.Item) { it.Fork = true })
	got := commentRulesFor(cc, fork)
	var ns []string
	for _, c := range got {
		ns = append(ns, c.Name)
	}
	if strings.Join(ns, " ") != "fs-fix fs-fix-stop fs-retro fs-review fs-triage ok-to-test" {
		t.Fatalf("names = %v", ns)
	}
	m := byName(got)
	// Suggested here matches CommentChoices.
	var sug []string
	for _, c := range got {
		if c.Suggested {
			sug = append(sug, c.Name)
		}
	}
	if want := suggested(commentChoices(cc, fork)); strings.Join(sug, " ") != strings.Join(want, " ") {
		t.Errorf("suggested %v, CommentChoices %v", sug, want)
	}
	ok := m["ok-to-test"]
	if len(ok.Rules) != 3 || !ok.Rules[1].Met || !strings.HasPrefix(ok.Rules[2].Detail, "e2e hasn't run on") {
		t.Errorf("ok-to-test rules = %+v", ok.Rules)
	}
	if r := m["fs-retro"].Rules; len(r) != 2 || r[1].Met || r[1].Detail != "no suggest rule: offered, never suggested" {
		t.Errorf("fs-retro rules = %+v", r)
	}
	if r := m["fs-fix"].Rules; r[len(r)-1].Met || r[len(r)-1].Detail != "" {
		t.Errorf("fs-fix rule = %+v", r)
	}

	// Out of scope: left out, not listed with its scope rule unmet.
	if got := commentRulesFor(cc, pr(func(it *model.Item) { it.Repo = "acme/app" })); len(got) != 0 {
		t.Errorf("acme/app lists %+v", got)
	}
	// No head: listed, with the rule that fails.
	nohead := byName(commentRulesFor(cc, pr(func(it *model.Item) { it.Fork, it.HeadOID = true, "" })))
	if r := nohead["ok-to-test"].Rules[1]; r.Met || r.Detail != "the comment names it" || nohead["ok-to-test"].Suggested {
		t.Errorf("no head = %+v", nohead["ok-to-test"])
	}
	// An issue gets the issue commands only.
	if got := commentRulesFor(cc, issue(nil)); len(got) != 3 || got[0].Name != "fs-code" {
		t.Errorf("issue = %+v", got)
	}
	// Every rule gh-hud knows has words.
	for name := range config.CommentRules {
		if commentRuleText[name] == "" {
			t.Errorf("rule %s has no text", name)
		}
	}
}

// TestAddCommentRefusesToolNameInGuardedOrgs: a comment naming the tool
// never goes to a repo of nameguard.Orgs, and nothing is posted.
func TestAddCommentRefusesToolNameInGuardedOrgs(t *testing.T) {
	d := newTestDispatcher(t, "refuse")
	g := &commentGitHub{}
	d.ghMutate = g.mutate
	it := model.Item{Repo: "unbound-force/website", Num: 3, NodeID: "I_3"}
	if _, err := d.addComment(context.Background(), it, "Started by gh-hud."); !errors.Is(err, nameguard.ErrNamed) {
		t.Fatalf("addComment = %v, want nameguard.ErrNamed", err)
	}
	if len(g.bodies) != 0 {
		t.Fatalf("posted %q", g.bodies)
	}
	if _, err := d.addComment(context.Background(), it, "Started by an automated run."); err != nil {
		t.Fatal(err)
	}
}

// A refused assignment leaves a posted /fs-code as it was: the post went
// through, and History keeps why the issue isn't yours.
func TestPostFsCodeAssignRefused(t *testing.T) {
	d, err := New(Options{Root: t.TempDir(), StateDir: t.TempDir(), Comments: fullsendComments()})
	if err != nil {
		t.Fatal(err)
	}
	g := &commentGitHub{assignErr: errors.New("Could not resolve to a User")}
	d.ghMutate = g.mutate
	d.ghQuery = func(_ context.Context, q string, out any) error {
		return json.Unmarshal([]byte(`{"viewer":{"id":"U_me"}}`), out)
	}
	ev, err := d.PostComment(context.Background(), "fs-code", issue(func(it *model.Item) { it.NodeID = "I_8" }))
	if err != nil || ev.URL == "" || ev.Err != "" || !strings.Contains(ev.AssignErr, "Could not resolve") {
		t.Fatalf("event = %+v, err = %v", ev, err)
	}
	if h := d.CommentHistory(); len(h) != 1 || h[0].AssignErr == "" || h[0].Err != "" {
		t.Errorf("history = %+v", h)
	}
}

// Only /fs-code assigns: another command posted on an issue leaves it as
// it was.
func TestPostOtherCommandsDontAssign(t *testing.T) {
	d, err := New(Options{Root: t.TempDir(), StateDir: t.TempDir(), Comments: fullsendComments()})
	if err != nil {
		t.Fatal(err)
	}
	g := &commentGitHub{}
	d.ghMutate = g.mutate
	d.ghQuery = func(_ context.Context, q string, out any) error {
		return json.Unmarshal([]byte(`{"viewer":{"id":"U_me"}}`), out)
	}
	for _, name := range []string{"fs-triage", "fs-retro"} {
		if _, err := d.PostComment(context.Background(), name, issue(func(it *model.Item) { it.NodeID = "I_8" })); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if len(g.bodies) != 2 || len(g.assigned) != 0 {
		t.Errorf("posted %v, assigned %v", g.bodies, g.assigned)
	}
}

// A /fs-code GitHub refused to post assigns nothing: fullsend never got
// the command.
func TestPostFsCodeFailedDoesntAssign(t *testing.T) {
	d, err := New(Options{Root: t.TempDir(), StateDir: t.TempDir(), Comments: fullsendComments()})
	if err != nil {
		t.Fatal(err)
	}
	g := &commentGitHub{err: errors.New("Resource not accessible")}
	d.ghMutate = g.mutate
	d.ghQuery = func(_ context.Context, q string, out any) error {
		return json.Unmarshal([]byte(`{"viewer":{"id":"U_me"}}`), out)
	}
	ev, err := d.PostComment(context.Background(), "fs-code", issue(func(it *model.Item) { it.NodeID = "I_8" }))
	if err == nil || ev.Err == "" {
		t.Fatalf("event = %+v, err = %v", ev, err)
	}
	if len(g.assigned) != 0 || ev.AssignErr != "" {
		t.Errorf("assigned %v, assign error %q", g.assigned, ev.AssignErr)
	}
}

// A long refusal is clipped to what History keeps.
func TestPostFsCodeAssignRefusedClipped(t *testing.T) {
	d, err := New(Options{Root: t.TempDir(), StateDir: t.TempDir(), Comments: fullsendComments()})
	if err != nil {
		t.Fatal(err)
	}
	g := &commentGitHub{assignErr: errLong}
	d.ghMutate = g.mutate
	d.ghQuery = func(_ context.Context, q string, out any) error {
		return json.Unmarshal([]byte(`{"viewer":{"id":"U_me"}}`), out)
	}
	ev, err := d.PostComment(context.Background(), "fs-code", issue(func(it *model.Item) { it.NodeID = "I_8" }))
	if err != nil || !clipped(ev.AssignErr) {
		t.Errorf("event = %+v, err = %v", ev, err)
	}
	if h := d.CommentHistory(); len(h) != 1 || !clipped(h[0].AssignErr) {
		t.Errorf("history = %+v", h)
	}
}

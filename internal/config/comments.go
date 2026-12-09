package config

// Comment commands ([comments.<name>], PLAN-fullsend.md): slash commands
// gh-hud posts as a comment on a PR or issue, as you, for a bot or a
// workflow to act on (fullsend's /fs-review, /ok-to-test <sha>, ...).
// They aren't agent tasks: nothing runs on a machine, so they take no slot
// or checkout and never enter the queue.

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// CommentConfig is one [comments.<name>] table.
type CommentConfig struct {
	// Comment is what gets posted: a slash command, with {num} (the
	// item's number) and {head} (a PR's head sha) filled in.
	Comment string `toml:"comment"`
	// On is the kind of item it goes on: "pr", "issue" or "both".
	On string `toml:"on"`
	// Orgs, Repos and ExcludeRepos are where it applies, as for a task,
	// except that with Orgs and Repos both empty it applies nowhere, so a
	// command never posts in an org by accident.
	Orgs         []string `toml:"orgs"`
	Repos        []string `toml:"repos"`
	ExcludeRepos []string `toml:"exclude_repos"`
	// Suggest names the built-in rule that decides when the item's state
	// calls for it (CommentRules); "" offers it without ever suggesting it.
	Suggest string `toml:"suggest"`
	// Checks are the check names the e2e_waiting rule looks for on the
	// head; other rules ignore it.
	Checks []string `toml:"checks"`
	// Confirm is shown before posting, with {head} and {head_short}
	// filled in; "" shows the comment itself.
	Confirm string `toml:"confirm"`
}

// The kinds of item a comment command goes on (CommentConfig.On).
const (
	CommentOnPR    = "pr"
	CommentOnIssue = "issue"
	CommentOnBoth  = "both"
)

// CommentRules are the suggestion rules gh-hud knows, by name, each with
// the kind of item it reads (dispatch/comments.go implements them).
var CommentRules = map[string]string{
	"review_waiting": CommentOnPR,
	"e2e_waiting":    CommentOnPR,
	"fix_waiting":    CommentOnPR,
	"fix_loop_live":  CommentOnPR,
	"triage_waiting": CommentOnIssue,
	"code_waiting":   CommentOnIssue,
}

// commentPlaceholders are the {…} a comment may use; confirm also takes
// {head_short}.
var (
	commentPlaceholder = regexp.MustCompile(`\{[^{}]*\}`)
	commentFields      = []string{"{num}", "{head}"}
	confirmFields      = []string{"{num}", "{head}", "{head_short}"}
)

// Covers reports whether repo ("owner/name") is in the command's scope:
// not in exclude_repos, and its owner in orgs or it in repos. Unlike a
// task, a command with neither covers nothing.
func (cc CommentConfig) Covers(repo string) bool {
	if len(cc.Orgs) == 0 && len(cc.Repos) == 0 {
		return false
	}
	return TaskConfig{Orgs: cc.Orgs, Repos: cc.Repos, ExcludeRepos: cc.ExcludeRepos}.Covers(repo)
}

// Fits reports whether the command goes on an item that is a PR (pr) or
// an issue.
func (cc CommentConfig) Fits(pr bool) bool {
	switch cc.On {
	case CommentOnBoth:
		return true
	case CommentOnPR:
		return pr
	case CommentOnIssue:
		return !pr
	}
	return false
}

// UsesHead reports whether the comment needs the PR's head sha.
func (cc CommentConfig) UsesHead() bool { return strings.Contains(cc.Comment, "{head}") }

// checkComments drops the [comments.<name>] tables that can't work and
// returns a warning for each, naming the table and what's wrong. A bad
// command is left out rather than stopping the hub: the rest of the config
// still works.
func checkComments(comments map[string]CommentConfig) []string {
	var warns []string
	names := make([]string, 0, len(comments))
	for name := range comments {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		cc := comments[name]
		if err := checkComment(cc); err != nil {
			warns = append(warns, fmt.Sprintf("config: [comments.%s] is left out: %v", name, err))
			delete(comments, name)
			continue
		}
		if len(cc.Orgs) == 0 && len(cc.Repos) == 0 {
			warns = append(warns, fmt.Sprintf("config: [comments.%s] applies nowhere: set orgs or repos", name))
		}
	}
	return warns
}

func checkComment(cc CommentConfig) error {
	text := strings.TrimSpace(cc.Comment)
	switch {
	case text == "":
		return fmt.Errorf("comment is empty")
	case !strings.HasPrefix(text, "/"):
		return fmt.Errorf("comment %q isn't a slash command", cc.Comment)
	case cc.On != CommentOnPR && cc.On != CommentOnIssue && cc.On != CommentOnBoth:
		return fmt.Errorf("on is %q: want %q, %q or %q", cc.On, CommentOnPR, CommentOnIssue, CommentOnBoth)
	}
	if p := unknownPlaceholder(cc.Comment, commentFields); p != "" {
		return fmt.Errorf("comment: unknown %s (it takes %s)", p, strings.Join(commentFields, " "))
	}
	if p := unknownPlaceholder(cc.Confirm, confirmFields); p != "" {
		return fmt.Errorf("confirm: unknown %s (it takes %s)", p, strings.Join(confirmFields, " "))
	}
	if cc.UsesHead() && cc.On != CommentOnPR {
		return fmt.Errorf("{head} needs on = %q: only a PR has a head", CommentOnPR)
	}
	if cc.Suggest != "" {
		kind, ok := CommentRules[cc.Suggest]
		switch {
		case !ok:
			return fmt.Errorf("suggest: no rule %q (rules: %s)", cc.Suggest, strings.Join(ruleNames(), ", "))
		case cc.On != kind && cc.On != CommentOnBoth:
			return fmt.Errorf("suggest: rule %q reads a %s, but on is %q", cc.Suggest, kind, cc.On)
		case cc.Suggest == "e2e_waiting" && len(cc.Checks) == 0:
			return fmt.Errorf("suggest: rule e2e_waiting needs checks, the e2e check names")
		}
	}
	return nil
}

func unknownPlaceholder(s string, allowed []string) string {
	for _, p := range commentPlaceholder.FindAllString(s, -1) {
		if !slices.Contains(allowed, p) {
			return p
		}
	}
	return ""
}

func ruleNames() []string {
	out := make([]string, 0, len(CommentRules))
	for n := range CommentRules {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

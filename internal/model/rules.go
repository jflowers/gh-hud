package model

import (
	"fmt"
	"strings"
	"time"
)

// Rule is one condition a rule set checks, and whether the item meets
// it: what the apps show when they explain why a task is or isn't
// offered.
type Rule struct {
	Text   string // the condition, e.g. "Not a draft"
	Met    bool
	Detail string // what the item has, e.g. "CI is running"; may be ""
}

// AllMet reports whether every rule is met (true for none).
func AllMet(rs []Rule) bool {
	for _, r := range rs {
		if !r.Met {
			return false
		}
	}
	return true
}

// ReviewQueueRules are the conditions ReviewQueueReady checks, each with
// whether the item meets it; ReviewQueueReady is AllMet of them. The
// rules after the shared ones depend on the author: Dependabot, me, or
// anyone else.
func (i Item) ReviewQueueRules(me string, window time.Duration, bots *BotFilter, now time.Time) []Rule {
	if i.Kind != KindPR {
		return []Rule{{Text: "Is a pull request", Detail: "it's an issue"}}
	}
	asked := i.Asked() && i.Author != me
	rs := []Rule{
		{Text: "Your GitHub login is known", Met: me != "", Detail: whenNot(me == "", "the hub hasn't read it yet")},
		{Text: "Not a draft", Met: !i.Draft, Detail: whenNot(i.Draft, "it's a draft")},
		i.ChecksRule(),
	}
	if !asked {
		// A chore nobody asked you about isn't worth a review.
		rs = append(rs, Rule{Text: "Not a chore (chore: title or distill branch)", Met: !i.IsChore(), Detail: whenNot(i.IsChore(), "it's a chore")})
	}
	rs = append(rs, []Rule{
		{Text: "No merge conflict", Met: i.Merge != "⚠️", Detail: whenNot(i.Merge == "⚠️", "it has a merge conflict")},
		{Text: fmt.Sprintf("Updated in the last %s", hours(window)), Met: now.Sub(i.UpdatedAt) <= window,
			Detail: "updated " + ago(now.Sub(i.UpdatedAt)) + " ago"},
	}...)
	switch {
	case asked:
		// Asked by someone with triage access or more: the ask is the
		// turn, whoever opened it.
		a := i.ReviewAsk
		rs = append(rs, Rule{Text: "Someone with triage access or more asked for your review, and you haven't reviewed since",
			Met: true, Detail: fmt.Sprintf("%s (%s) %s %s ago", a.By, a.Role, a.Verb(), ago(now.Sub(a.At)))})
	case i.Dependabot():
		armed, org := i.ShipArmed(), i.InBotOrg()
		rs = append(rs,
			Rule{Text: "Ship armed its auto-merge", Met: armed, Detail: whenNot(!armed, "auto-merge isn't armed by ship")},
			Rule{Text: "In a repo your review bot covers", Met: org},
			Rule{Text: "Your review bot hasn't reviewed its head yet", Met: i.BotReviewDue},
		)
	case me != "" && i.Author == me:
		rs = append(rs,
			Rule{Text: "In a repo your review bot covers", Met: i.InBotOrg()},
			Rule{Text: "Your review bot hasn't reviewed its head yet", Met: i.BotReviewDue},
		)
	default:
		bot := bots.IsBot(i.Author)
		last := i.LastActor
		if last == "" {
			last = "nobody yet"
		}
		turn := Rule{Text: "Its author acted last, or it has new commits since your change request",
			Met: i.WaitingOn == "them", Detail: "last: " + last}
		if i.MyChangesDue() {
			turn.Met = true
			turn.Detail = fmt.Sprintf("your change request on %s holds it up; head is %s", short(i.MyChangesAt), short(i.HeadOID))
		}
		approved := i.MyApprovalStands()
		rs = append(rs,
			Rule{Text: "Its author isn't a bot", Met: !bot, Detail: whenNot(bot, i.Author+" is a bot")},
			// Its author acting last (a reply, a re-request) doesn't make a
			// head I've approved worth another review: there's nothing new
			// in it, and the review would post nothing.
			Rule{Text: "You haven't already approved its head", Met: !approved,
				Detail: whenNot(approved, "you approved "+short(i.HeadOID))},
			turn,
		)
	}
	return rs
}

// ChecksRule is the checks condition for reviewing a PR and for marking
// mine ready for a maintainer. When the base branch requires checks
// (rulesets or classic protection) only they hold up a merge, so only they
// count, as GitHub counts them: all passed, none yet to report. A check of
// any kind still running holds it too, so nobody is asked while CI is
// under way. Without required checks every check counts.
func (i Item) ChecksRule() Rule {
	if !i.ChecksRequired {
		return Rule{Text: "CI passed, or it has no checks", Met: ciSettled(i.CI), Detail: CIWords(i.CI)}
	}
	r := Rule{Text: "Required checks passed and nothing is still running", Met: i.ChecksSettled()}
	switch {
	case i.RequiredCI == CIFail:
		r.Detail = "required check failed"
		if len(i.RequiredFails) > 0 {
			r.Detail += ": " + strings.Join(i.RequiredFails, ", ")
		}
	case len(i.MissingChecks) > 0:
		r.Detail = "required check not started yet: " + strings.Join(i.MissingChecks, ", ")
	case i.RequiredCI == CIPending:
		r.Detail = "a required check is running"
	case i.ChecksRunning > 0:
		r.Detail = fmt.Sprintf("%d check(s) still running", i.ChecksRunning)
	case i.CI == CIFail:
		r.Detail = "required checks passed; others failed: " + strings.Join(i.FailingChecks, ", ")
	default:
		r.Detail = "required checks passed"
	}
	return r
}

// ChecksSettled is ChecksRule's test (see there).
func (i Item) ChecksSettled() bool {
	if !i.ChecksRequired {
		return ciSettled(i.CI)
	}
	return i.RequiredCI == CIOK && len(i.MissingChecks) == 0 && i.ChecksRunning == 0
}

// short is a commit's first seven characters.
func short(oid string) string {
	if len(oid) > 7 {
		return oid[:7]
	}
	return oid
}

func whenNot(failed bool, why string) string {
	if failed {
		return why
	}
	return ""
}

// CIWords says a CI state in a few words.
func CIWords(c CIState) string {
	switch c {
	case CIOK:
		return "CI passed"
	case CINone:
		return "no checks"
	case CIFail:
		return "CI failed"
	case CIPending:
		return "CI is running"
	}
	return "CI unknown"
}

func hours(d time.Duration) string {
	return fmt.Sprintf("%dh", int(d.Hours()))
}

func ago(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

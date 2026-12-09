package model

import (
	"fmt"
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
	rs := []Rule{
		{Text: "Your GitHub login is known", Met: me != "", Detail: whenNot(me == "", "the hub hasn't read it yet")},
		{Text: "Not a draft", Met: !i.Draft, Detail: whenNot(i.Draft, "it's a draft")},
		{Text: "CI passed, or it has no checks", Met: ciSettled(i.CI), Detail: CIWords(i.CI)},
		{Text: "Not a chore (chore: title or distill branch)", Met: !i.IsChore(), Detail: whenNot(i.IsChore(), "it's a chore")},
		{Text: "No merge conflict", Met: i.Merge != "⚠️", Detail: whenNot(i.Merge == "⚠️", "it has a merge conflict")},
		{Text: fmt.Sprintf("Updated in the last %s", hours(window)), Met: now.Sub(i.UpdatedAt) <= window,
			Detail: "updated " + ago(now.Sub(i.UpdatedAt)) + " ago"},
	}
	switch {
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
		rs = append(rs,
			Rule{Text: "Its author isn't a bot", Met: !bot, Detail: whenNot(bot, i.Author+" is a bot")},
			Rule{Text: "Its author acted last", Met: i.WaitingOn == "them", Detail: "last: " + last},
		)
	}
	return rs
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

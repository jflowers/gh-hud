package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestMentionsLogin(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"@jflowers could you take another look?", true},
		{"ready for you @jflowers", true},
		{"thanks @JFlowers!", true},
		{"Address @jflowers' review", true},
		{"@jflowers-bot please", false},
		{"mail jay@jflowers.example", false},
		{"see jflowers/gh-hud@jflowers", false},
		{"> @jflowers could you review?\n\nI think it's fine", false},
		{"no mention here", false},
	} {
		if got := mentionsLogin(tc.body, "jflowers"); got != tc.want {
			t.Errorf("%q: got %v want %v", tc.body, got, tc.want)
		}
	}
}

// The mentions are ones seen on fullsend-ai PRs.
func TestReviewAskWords(t *testing.T) {
	for _, tc := range []struct {
		body string
		want bool
	}{
		{"@jflowers could you take another look when you have a minute?", true},
		{"ready for you @jflowers", true},
		{"@jflowers the two HIGHs from your last review are in fd60b26a2", true},
		{"@jflowers your change request from 12-04 is the last blocker", true},
		{"as a maintainer do you approve? @jflowers", true},
		{"@jflowers can i get your blessing - so i can merge this.", true},
		{"@jflowers PTAL", true},
		{"Thanks @jflowers !", false},
		{"I'd like @jflowers and @waynesun09 to weigh in on whether the check should be tracked", false},
		{"@jflowers, tell me if I've got that wrong.", false},
	} {
		if got := reviewAskWords.MatchString(tc.body); got != tc.want {
			t.Errorf("%q: got %v want %v", tc.body, got, tc.want)
		}
	}
}

func TestAskCandidate(t *testing.T) {
	bots := NewBotFilter([]string{"coderabbitai"})
	t0 := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)
	ask := askText{By: "maint", Assoc: "MEMBER", Body: "@me could you review this?", At: t0}
	at := func(t askText, d time.Duration) askText { t.At = t0.Add(d); return t }
	with := func(t askText, f func(*askText)) askText { f(&t); return t }
	for _, tc := range []struct {
		name         string
		texts        []askText
		reviewedAt   time.Time
		approvedHead bool
		want         bool
	}{
		{"an org member asks", []askText{ask}, time.Time{}, false, true},
		{"an owner asks", []askText{with(ask, func(a *askText) { a.Assoc = "OWNER" })}, time.Time{}, false, true},
		{"a collaborator outside the org", []askText{with(ask, func(a *askText) { a.Assoc = "COLLABORATOR" })}, time.Time{}, false, false},
		{"a contributor", []askText{with(ask, func(a *askText) { a.Assoc = "CONTRIBUTOR" })}, time.Time{}, false, false},
		{"a bot account", []askText{with(ask, func(a *askText) { a.Bot = true })}, time.Time{}, false, false},
		{"a known bot", []askText{with(ask, func(a *askText) { a.By = "coderabbitai" })}, time.Time{}, false, false},
		{"me mentioning myself", []askText{with(ask, func(a *askText) { a.By = "Me" })}, time.Time{}, false, false},
		{"no mention", []askText{with(ask, func(a *askText) { a.Body = "could you review this?" })}, time.Time{}, false, false},
		{"a mention that isn't an ask", []askText{with(ask, func(a *askText) { a.Body = "thanks @me!" })}, time.Time{}, false, false},
		{"a slash command naming me", []askText{with(ask, func(a *askText) { a.Body = "/fs-fix Address @me's review" })}, time.Time{}, false, false},
		{"I reviewed since", []askText{ask}, t0.Add(time.Minute), false, false},
		{"I reviewed before", []askText{ask}, t0.Add(-time.Minute), false, true},
		{"I approved the head", []askText{ask}, time.Time{}, true, false},
		{"a newer mention that isn't an ask wins", []askText{ask, at(with(ask, func(a *askText) { a.Body = "never mind @me, thanks" }), time.Hour)}, time.Time{}, false, false},
		{"an older non-ask doesn't hide a newer ask", []askText{at(with(ask, func(a *askText) { a.Body = "thanks @me" }), -time.Hour), ask}, time.Time{}, false, true},
		{"a newer non-mention doesn't matter", []askText{ask, at(with(ask, func(a *askText) { a.Body = "pushed a fix" }), time.Hour)}, time.Time{}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := askCandidate(tc.texts, "me", bots, tc.reviewedAt, tc.approvedHead)
			if ok != tc.want {
				t.Errorf("got %v want %v", ok, tc.want)
			}
		})
	}
}

func TestRoleAsks(t *testing.T) {
	for _, tc := range []struct {
		role, perm string
		want       bool
	}{
		{"read", "read", false},
		{"triage", "read", true},
		{"write", "write", true},
		{"maintain", "write", true},
		{"admin", "admin", true},
		{"release-manager", "write", true}, // a custom role on write
		{"auditor", "read", false},         // a custom role on read
		{"", "none", false},
	} {
		if got := roleAsks(tc.role, tc.perm); got != tc.want {
			t.Errorf("%s/%s: got %v want %v", tc.role, tc.perm, got, tc.want)
		}
	}
}

func TestAskPRTexts(t *testing.T) {
	const raw = `{
	  "url": "https://github.com/fullsend-ai/fullsend/pull/1",
	  "body": "Fixes it. @me PTAL",
	  "createdAt": "2026-12-14T09:00:00Z",
	  "authorAssociation": "MEMBER",
	  "author": {"login": "author", "__typename": "User"},
	  "headRefOid": "head2",
	  "comments": {"nodes": [
	    {"url": "u#c1", "body": "ready for you @me", "createdAt": "2026-12-15T09:00:00Z", "authorAssociation": "MEMBER", "author": {"login": "maint", "__typename": "User"}},
	    {"url": "u#c2", "body": "hi", "createdAt": "2026-12-15T09:30:00Z", "authorAssociation": "NONE", "author": null}
	  ]},
	  "reviews": {"nodes": [
	    {"url": "u#r1", "body": "", "submittedAt": "2026-12-14T10:00:00Z", "state": "APPROVED", "authorAssociation": "MEMBER", "author": {"login": "me", "__typename": "User"}, "commit": {"oid": "head1"}},
	    {"url": "u#r2", "body": "looks good", "submittedAt": "2026-12-14T11:00:00Z", "state": "COMMENTED", "authorAssociation": "MEMBER", "author": {"login": "fullsend-ai-review", "__typename": "Bot"}, "commit": {"oid": "head1"}}
	  ]}
	}`
	var p askPR
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	texts, reviewedAt, approvedHead := p.texts("me")
	if len(texts) != 4 {
		t.Fatalf("got %d texts (body, 2 comments, the bot's review), want 4", len(texts))
	}
	if want := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC); !reviewedAt.Equal(want) {
		t.Errorf("reviewedAt %v, want %v", reviewedAt, want)
	}
	if approvedHead {
		t.Error("my approval was of an older commit, not the head")
	}
	a, ok := askCandidate(texts, "me", NewBotFilter(nil), reviewedAt, approvedHead)
	if !ok || a.By != "maint" || a.URL != "u#c1" {
		t.Errorf("got %+v %v, want maint's comment", a, ok)
	}

	p.HeadOID = "head1"
	if _, _, approvedHead := p.texts("me"); !approvedHead {
		t.Error("my approval of the head should count")
	}
}

func TestReviewQueueRulesAsked(t *testing.T) {
	now := time.Now()
	it := Item{Kind: KindPR, Repo: "fullsend-ai/agents", Author: "fullsend-ai-coder", Title: "chore: bump", CI: CIOK, Merge: " ",
		WaitingOn: "me", UpdatedAt: now.Add(-time.Hour),
		ReviewAsk: &ReviewAsk{By: "maint", Role: "maintain", At: now.Add(-2 * time.Hour)}}
	bots := NewBotFilter([]string{"fullsend-ai-coder"})
	rs := it.ReviewQueueRules("me", 24*time.Hour, bots, now)
	if !AllMet(rs) {
		t.Fatalf("an asked review should be ready whoever acted last, bot author or chore: %+v", rs)
	}
	var found bool
	for _, r := range rs {
		if strings.Contains(r.Detail, "maint (maintain) asked") {
			found = true
		}
	}
	if !found {
		t.Errorf("rules should name the asker: %+v", rs)
	}

	it.Draft = true
	if AllMet(it.ReviewQueueRules("me", 24*time.Hour, bots, now)) {
		t.Error("an asked draft still waits")
	}
	it.Draft = false
	it.Cats = CatMy
	if it.Asked() {
		t.Error("an ask on my own PR isn't one")
	}
}

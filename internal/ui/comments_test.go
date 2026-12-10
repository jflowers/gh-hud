package ui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
	"github.com/jflowers/gh-hud/internal/model"
)

// The agent menu lists the item's comment commands after its tasks, and
// one posts only after its confirm step says y.
func TestAgentMenuPostsCommentAfterConfirm(t *testing.T) {
	it := model.Item{Kind: model.KindPR, Cats: model.CatQueue, Repo: "fullsend-ai/fullsend", Num: 7, Title: "a fork PR", URL: "u7"}
	fake := &hubtest.Fake{
		Comments: []dispatch.CommentChoice{
			{Name: "ok-to-test", Text: "/ok-to-test 0123456", Suggested: true, Reason: "e2e hasn't run", Confirm: "You reviewed 0123456."},
			{Name: "fs-retro", Text: "/fs-retro", Confirm: "/fs-retro"},
		},
		Posted: dispatch.CommentEvent{Name: "ok-to-test", Ref: "fullsend-ai/fullsend#7", Text: "/ok-to-test 0123456"},
	}
	fake.SetSnap(hub.Snapshot{Seq: 1, Dispatch: true, Res: &model.FetchResult{Items: []model.Item{it}}})
	m := New(config.Default(), fake)
	m.width, m.height = 160, 40

	m.openActionFor(it, false)
	if !m.actionMode || len(m.actions) != 2 || m.actions[0].comment == nil {
		t.Fatalf("menu: mode %v, actions %+v", m.actionMode, m.actions)
	}
	view := m.actionView()
	for _, want := range []string{"post as you", "ok-to-test", "★ /ok-to-test 0123456", "e2e hasn't run", "fs-retro"} {
		if !strings.Contains(view, want) {
			t.Errorf("menu lacks %q:\n%s", want, view)
		}
	}

	// enter asks; a key other than y cancels without posting.
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.confirmComment == nil || !strings.Contains(m.View(), "You reviewed 0123456.") {
		t.Fatalf("no confirm step:\n%s", m.View())
	}
	pressKey(t, m, "n")
	if m.confirmComment != nil || strings.Contains(strings.Join(fake.Calls, "\n"), "PostComment") {
		t.Fatalf("posted after n: %v", fake.Calls)
	}

	m.openActionFor(it, false)
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if cmd == nil {
		t.Fatal("y returned no command")
	}
	m.Update(cmd())
	if !strings.Contains(strings.Join(fake.Calls, "\n"), "PostComment ok-to-test u7") {
		t.Errorf("calls = %v", fake.Calls)
	}
	if !strings.Contains(m.statusMsg, "posted /ok-to-test 0123456 on fullsend-ai/fullsend#7") {
		t.Errorf("status = %q", m.statusMsg)
	}
}

// A fullsend_pr case names its PR and label, and says the command it posts.
func TestFullsendCaseLine(t *testing.T) {
	c := dispatch.Case{Kind: dispatch.CaseFullsend, Repo: "acme/app", PR: 40, Check: "needs-human",
		Proposal: &dispatch.Proposal{Decision: dispatch.Decision{Kind: dispatch.DecideCommand, Command: "/fs-fix drop\nthe retry"}}}
	if got := caseTitle(c); got != "acme/app#40 needs-human" {
		t.Errorf("title = %q", got)
	}
	if got, _ := caseStatus(c); got != "supervisor proposes posting /fs-fix drop the retry as you: Y approve · N reject" {
		t.Errorf("status = %q", got)
	}
}

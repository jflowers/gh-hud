package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/model"
)

func TestRowShowsRun(t *testing.T) {
	now := time.Now()
	done := now.Add(-10 * time.Minute)
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 957, Title: "stop shipping the lock", URL: "u"}
	l := layoutFor(160)
	rc := rowCtx{now: now, runs: map[string]dispatch.Run{
		"acme/r#957": {Ref: "acme/r#957", Task: dispatch.TaskFeedback, Status: dispatch.RunFailed, StartedAt: done.Add(-time.Hour), FinishedAt: &done},
	}}
	plain := ansiRe.ReplaceAllString(renderRow(it, l, rc, false, false), "")
	if !strings.Contains(plain, "feedback ✗ 10m") {
		t.Errorf("row missing run tag:\n%s", plain)
	}
	if !strings.Contains(plain, "✗") || strings.Index(plain, "✗") > 12 {
		t.Errorf("failed run should take the attention slot:\n%s", plain)
	}

	// A successful run's tag expires after runTagWindow.
	old := now.Add(-2 * runTagWindow)
	rc.runs["acme/r#957"] = dispatch.Run{Ref: "acme/r#957", Task: dispatch.TaskFeedback, Status: dispatch.RunOK, StartedAt: old, FinishedAt: &old}
	if plain := ansiRe.ReplaceAllString(renderRow(it, l, rc, false, false), ""); strings.Contains(plain, "feedback ✓") {
		t.Errorf("old successful run should not tag the row:\n%s", plain)
	}
}

func TestRunningDotIsPerRow(t *testing.T) {
	now := time.Now()
	l := layoutFor(160)
	rc := rowCtx{now: now, runs: map[string]dispatch.Run{
		"acme/r#950": {Ref: "acme/r#950", Task: dispatch.TaskFeedback, Status: dispatch.RunRunning, StartedAt: now},
	}}
	running := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 950, Title: "busy", URL: "u1"}
	idle := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 948, Title: "idle", URL: "u2"}
	if plain := ansiRe.ReplaceAllString(renderRow(running, l, rc, false, false), ""); !strings.Contains(plain, "●") {
		t.Errorf("running row lacks ●:\n%s", plain)
	}
	if plain := ansiRe.ReplaceAllString(renderRow(idle, l, rc, false, false), ""); strings.Contains(plain, "●") {
		t.Errorf("same-repo row without an agent shows ●:\n%s", plain)
	}
}

func TestRunViewFitsAndShowsDetail(t *testing.T) {
	done := time.Now().Add(-time.Minute)
	r := dispatch.Run{
		ID: "x", Task: dispatch.TaskCI, Ref: "acme/r#9", Machine: "lap1", Workspace: "acme@oak",
		Status: dispatch.RunLeftWork, StartedAt: done.Add(-20 * time.Minute), FinishedAt: &done,
		SessionID: "ses_1", Branch: "fix/ci",
		Left:        []string{"unpushed 0ff46d8 fix: npm 11", "overlay .uf/fullsend: uncommitted ?? openspec/x.md"},
		Pushed:      []string{"60ca3d0 fix(scaffold): npm 11"},
		IndexHealth: "reindex needed: index format 0, this Dewey writes 1",
		Summary:     strings.Repeat("Fixed the plugin test install. ", 80),
	}
	m := &Model{width: 100, height: 24, runs: []dispatch.Run{r}}
	m.openRun("x")
	out := m.runViewText()
	if n := strings.Count(out, "\n") + 1; n > m.height {
		t.Errorf("run view is %d lines, terminal is %d", n, m.height)
	}
	plain := ansiRe.ReplaceAllString(out, "")
	for _, want := range []string{"left work behind", "lap1:acme@oak", "Left behind", "unpushed 0ff46d8", "overlay .uf/fullsend", "Pushed", "60ca3d0", "Dewey index", "reindex needed: index format 0, this Dewey writes 1", "more (j)"} {
		if !strings.Contains(plain, want) {
			t.Errorf("run view missing %q", want)
		}
	}
}

func TestStageTagOnRow(t *testing.T) {
	now := time.Now()
	l := layoutFor(160)
	it := model.Item{Kind: model.KindPR, Repo: "acme/r", Num: 960, Title: "stuck", URL: "u"}
	cases := []struct {
		st       dispatch.Stage
		tag      string
		diamond  bool
		noTagFor bool
	}{
		{dispatch.Stage{Kind: dispatch.StageNext, Task: dispatch.TaskCI}, "▸ci", false, false},
		{dispatch.Stage{Kind: dispatch.StageWait, Task: dispatch.TaskReview, Reason: "cooldown"}, "▸review wait", false, false},
		{dispatch.Stage{Kind: dispatch.StageNeedsYou, Task: dispatch.TaskReview, Reason: "2/2 rounds"}, "▸you: review 2/2 rounds", true, false},
		{dispatch.Stage{Kind: dispatch.StageMerge}, "▸merge", false, false},
		{dispatch.Stage{Kind: dispatch.StageRunning, Task: dispatch.TaskCI}, "▸", false, true},
	}
	for _, c := range cases {
		st := c.st
		rc := rowCtx{now: now, stage: func(model.Item) dispatch.Stage { return st }}
		plain := ansiRe.ReplaceAllString(renderRow(it, l, rc, false, false), "")
		if got := strings.Contains(plain, c.tag); got == c.noTagFor {
			t.Errorf("%+v: tag %q present=%v:\n%s", c.st, c.tag, got, plain)
		}
		if got := strings.Contains(plain, "◆"); got != c.diamond {
			t.Errorf("%+v: ◆ present=%v:\n%s", c.st, got, plain)
		}
	}
}

// A run cancelled as no longer needed shows ⊘, not ✗, and only as long as
// a successful run's tag; one that left commits still alerts.
func TestMootRunTag(t *testing.T) {
	now := time.Now()
	end := now.Add(-time.Minute)
	r := dispatch.Run{Task: dispatch.TaskReview, Status: dispatch.RunSuperseded, Moot: "PR merged", StartedAt: end, FinishedAt: &end}
	if tag, c := runTag(r, now); !strings.Contains(tag, "⊘") || c != cDim {
		t.Errorf("tag = %q (%v), want ⊘, dim", tag, c)
	}
	if dispatch.RunSuperseded.Words() != "superseded" {
		t.Errorf("words = %q, want superseded", dispatch.RunSuperseded.Words())
	}
	old := now.Add(-2 * runTagWindow)
	r.FinishedAt = &old
	if showRunTag(r, now) {
		t.Error("a superseded run's tag should go quiet like a success's")
	}
}

package dispatch

import (
	"testing"

	"github.com/jflowers/gh-hud/internal/epic"
	"github.com/jflowers/gh-hud/internal/nameguard"
)

// TestOwnTextsNeverNameTool: what gh-hud itself writes into the repos it
// works in (review bodies, commit messages, PR bodies, epic comments and
// markers) never names gh-hud, so it can go to repos of nameguard.Orgs.
func TestOwnTextsNeverNameTool(t *testing.T) {
	e := epic.Epic{Ref: "unbound-force/app#100", Title: "The epic", Plan: &epic.Plan{ID: "p1",
		Nodes: []epic.Node{{Ref: "unbound-force/app#101", Title: "first", State: epic.NodeDone}}}}
	r := Record{Workspace: "unbound-force@chai", Machine: "chai"}
	texts := map[string]string{
		"learnings review":   learningsReviewBody,
		"toolkit review":     toolkitReviewBody,
		"distill review":     distillReviewBody,
		"noop commit":        noopCommitMessage,
		"status marker":      statusMarker,
		"status comment":     renderStatus(e),
		"piece plan":         piecePlan(e, e.Plan.Nodes[0], ""),
		"fullsend context":   fullsendContext(e, e.Plan.Nodes[0]),
		"learnings title":    learningsTitle(r),
		"status open, close": epic.StatusOpen + epic.StatusClose,
		"finish summary":     epic.FinishSummary(e),
	}
	for name, s := range texts {
		if nameguard.Names(s) {
			t.Errorf("%s names the tool: %q", name, s)
		}
	}
	if got := learningsTitle(Record{Workspace: "gh-hud@chai"}); nameguard.Names(got) {
		t.Errorf("learnings title from a workspace named for the tool = %q", got)
	}
}

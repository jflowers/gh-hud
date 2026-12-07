package dispatch

import (
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/ghws"
	"github.com/jflowers/gh-hud/internal/model"
)

// An issue filed in a stealth overlay's own repo (the weekly
// dewey-distill issue in jflowers/fullsend-ai-uf-agents) runs in a
// checkout of the repo the overlay links into; a PR there does not.
func TestOverlayIssuePlacedInHostCheckout(t *testing.T) {
	v := testView()
	v.overlayHosts = overlayHosts(map[string]string{"jflowers/Fullsend-AI-UF-Agents": "fullsend-ai/agents"})
	host := ghws.Checkout{Workspace: "fullsend-ai@cats", Repo: "fullsend-ai/agents", Dir: "/w/fullsend-ai@cats/agents", Instance: true}
	v.index[""] = ghws.NewIndex([]ghws.Checkout{host})

	issue := model.Item{Repo: "jflowers/fullsend-ai-uf-agents", Num: 7, Kind: model.KindIssue}
	got := candidates(v, TaskIssue, issue, true)
	if len(got) != 1 || got[0].checkout.Dir != host.Dir {
		t.Fatalf("issue candidates = %+v, want the fullsend-ai/agents checkout", got)
	}

	pr := model.Item{Repo: "jflowers/fullsend-ai-uf-agents", Num: 8, Kind: model.KindPR}
	if got := candidates(v, TaskFeedback, pr, true); len(got) != 0 {
		t.Errorf("PR task placed in the host checkout: %+v", got)
	}
	if why := noPlacement(v, TaskFeedback, pr, true); !strings.Contains(why, "jflowers/fullsend-ai-uf-agents") {
		t.Errorf("PR noPlacement = %q, want it to name the PR's own repo", why)
	}

	// No free host checkout: the reason names the repo it looked for.
	v.liveDirs[""] = map[string]bool{host.Dir: true}
	if got := candidates(v, TaskIssue, issue, true); len(got) != 0 {
		t.Errorf("busy host still placed: %+v", got)
	}
	v.index[""] = ghws.NewIndex(nil)
	if why := noPlacement(v, TaskIssue, issue, true); !strings.Contains(why, "fullsend-ai/agents") {
		t.Errorf("issue noPlacement = %q, want it to name fullsend-ai/agents", why)
	}
}

// Without overlay_repos an issue only places in its own repo's checkouts.
func TestIssueWithoutOverlayMapping(t *testing.T) {
	v := testView()
	v.index[""] = ghws.NewIndex([]ghws.Checkout{{Workspace: "fullsend-ai@cats", Repo: "fullsend-ai/agents", Dir: "/w/a", Instance: true}})
	issue := model.Item{Repo: "jflowers/fullsend-ai-uf-agents", Num: 7, Kind: model.KindIssue}
	if got := candidates(v, TaskIssue, issue, true); len(got) != 0 {
		t.Errorf("unmapped overlay issue placed: %+v", got)
	}
}

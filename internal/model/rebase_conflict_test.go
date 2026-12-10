package model

import (
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
)

// A PR can merge cleanly as a merge commit and still not rebase; where it
// lands by rebase, that's a conflict a rebase run has to fix.
func TestRebaseConflictWhereThePRLandsByRebase(t *testing.T) {
	t.Cleanup(func() { SetAutoMerge(config.AutoMergeConfig{}) })
	pr := func(rebases bool, queue string) prNode {
		rb := "false"
		if rebases {
			rb = "true"
		}
		base := `null`
		if queue != "" {
			base = `{"rules": {"nodes": [{"type": "MERGE_QUEUE", "parameters": {"mergeMethod": "` + queue + `"}}]}}`
		}
		return prNodeFromJSON(t, `{
			"number": 7, "url": "u", "repository": {"nameWithOwner": "acme/r"},
			"mergeable": "MERGEABLE", "canBeRebased": `+rb+`,
			"isMergeQueueEnabled": `+map[bool]string{true: "true", false: "false"}[queue != ""]+`,
			"baseRef": `+base+`
		}`)
	}
	rebase := config.AutoMergeConfig{Enabled: true, Repos: []string{"acme/r"}, Method: "rebase"}
	squash := config.AutoMergeConfig{Enabled: true, Repos: []string{"acme/r"}, Method: "squash"}
	other := config.AutoMergeConfig{Enabled: true, Repos: []string{"acme/other"}, Method: "rebase"}
	for _, tc := range []struct {
		name     string
		cfg      config.AutoMergeConfig
		rebases  bool
		queue    string
		conflict bool
	}{
		{"auto-merge rebases, can't rebase", rebase, false, "", true},
		{"auto-merge rebases, rebases", rebase, true, "", false},
		{"auto-merge squashes", squash, false, "", false},
		{"auto-merge doesn't cover the repo", other, false, "", false},
		{"queue rebases", squash, false, "REBASE", true},
		{"queue merges, whatever auto-merge says", rebase, false, "MERGE", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			SetAutoMerge(tc.cfg)
			it := BuildPRItem(pr(tc.rebases, tc.queue), "me", NewBotFilter(nil))
			if got := it.Merge == "⚠️"; got != tc.conflict || it.RebaseConflict != tc.conflict {
				t.Errorf("Merge %q, RebaseConflict %v; want conflict %v", it.Merge, it.RebaseConflict, tc.conflict)
			}
		})
	}
}

package toolkit

import "testing"

// RolloutDone reads the coordinator's snapshot for a release tag, and
// every answer it can give is pinned here: done holds the outcome, a
// stage that hasn't finished names itself, and a repo or version the
// snapshot doesn't know is never mistaken for done (issue #1036).
func TestRolloutDone(t *testing.T) {
	const (
		toolName = "ship"
		repo     = "jflowers/ship"
	)
	roll := func(stage Stage) Rollout {
		return Rollout{Tool: toolName, Version: "1.2.3", Stage: stage}
	}
	tool := ToolStatus{Name: toolName, Release: repo}
	cases := []struct {
		name string
		snap Snapshot
		repo string
		tag  string
		done bool
		note string
	}{
		{name: "done holds", snap: Snapshot{Tools: []ToolStatus{tool},
			Rollouts: []Rollout{roll(StageDone)}},
			repo: repo, tag: "v1.2.3", done: true},
		{name: "failed", snap: Snapshot{Tools: []ToolStatus{tool},
			Rollouts: []Rollout{roll(StageFailed)}},
			repo: repo, tag: "v1.2.3", note: "its rollout failed"},
		{name: "cancelled", snap: Snapshot{Tools: []ToolStatus{tool},
			Rollouts: []Rollout{roll(StageCancelled)}},
			repo: repo, tag: "v1.2.3", note: "its rollout was cancelled"},
		{name: "proposed", snap: Snapshot{Tools: []ToolStatus{tool},
			Rollouts: []Rollout{roll(StageProposed)}},
			repo: repo, tag: "v1.2.3", note: "its rollout waits for your go-ahead"},
		{name: "mid-flight stage is named", snap: Snapshot{Tools: []ToolStatus{tool},
			Rollouts: []Rollout{roll(StagePin)}},
			repo: repo, tag: "v1.2.3", note: "its rollout is pin"},
		// A release tag carries the "v" the toolkit's versions don't;
		// the comparison is bare on both sides.
		{name: "bare version matches a v tag", snap: Snapshot{Tools: []ToolStatus{tool},
			Rollouts: []Rollout{roll(StageDone)}},
			repo: repo, tag: "1.2.3", done: true},
		{name: "another version's rollout isn't this tag's", snap: Snapshot{Tools: []ToolStatus{tool},
			Rollouts: []Rollout{{Tool: toolName, Version: "1.2.4", Stage: StageDone}}},
			repo: repo, tag: "v1.2.3", note: "no rollout of it has run"},
		{name: "a rollout for another tool doesn't count", snap: Snapshot{Tools: []ToolStatus{tool},
			Rollouts: []Rollout{{Tool: "other-tool", Version: "1.2.3", Stage: StageDone}}},
			repo: repo, tag: "v1.2.3", note: "no rollout of it has run"},
		{name: "a tool released elsewhere is skipped", snap: Snapshot{Tools: []ToolStatus{
			{Name: "other-tool", Release: "jflowers/other"}, tool},
			Rollouts: []Rollout{roll(StageDone)}},
			repo: repo, tag: "v1.2.3", done: true},
		{name: "no rollout yet", snap: Snapshot{Tools: []ToolStatus{tool}},
			repo: repo, tag: "v1.2.3", note: "no rollout of it has run"},
		{name: "repo isn't in the manifest", snap: Snapshot{},
			repo: repo, tag: "v1.2.3", note: repo + " isn't in the toolkit's manifest"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			done, note := RolloutDone(tc.snap, tc.repo, tc.tag)
			// One assertion per return value: sharing a single if hides the
			// note half of the contract from gaze's assertion mapper.
			if done != tc.done {
				t.Errorf("RolloutDone done = %t; want %t", done, tc.done)
			}
			if note != tc.note {
				t.Errorf("RolloutDone note = %q; want %q", note, tc.note)
			}
		})
	}
}

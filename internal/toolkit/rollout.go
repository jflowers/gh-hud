package toolkit

import "strings"

// RolloutDone reports whether repo's release tag was rolled out
// according to one coordinator snapshot, and where that rollout stands
// when it hasn't. Pure, so every stage and failure mode is testable
// without a coordinator (issue #1036). The toolkit stores versions
// without the "v" a release tag carries, so both sides are compared
// bare.
func RolloutDone(snap Snapshot, repo, tag string) (bool, string) {
	ver := strings.TrimPrefix(tag, "v")
	for _, ts := range snap.Tools {
		if ts.Release != repo {
			continue
		}
		for _, r := range snap.Rollouts {
			if r.Tool != ts.Name || strings.TrimPrefix(r.Version, "v") != ver {
				continue
			}
			switch r.Stage {
			case StageDone:
				return true, ""
			case StageFailed:
				return false, "its rollout failed"
			case StageCancelled:
				return false, "its rollout was cancelled"
			case StageProposed:
				return false, "its rollout waits for your go-ahead"
			}
			return false, "its rollout is " + string(r.Stage)
		}
		return false, "no rollout of it has run"
	}
	return false, repo + " isn't in the toolkit's manifest"
}

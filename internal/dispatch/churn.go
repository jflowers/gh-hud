package dispatch

// The churn-line filters shared by every dirty-check surface: dispatch
// preflight, refuseDirty, the workspaces health check, and the upkeep
// scripts' dirty counts. The sibling-specific predicate lives in
// siblingchurn.go; these helpers compose it with the long-standing
// learnings, Dewey cache, and reindex pid churn (DCF-FR-001).

import "strings"

// cacheChurn reports a `git status --porcelain` line for a path under
// Dewey's cache. The line may come trimmed (nonEmptyLines), so the path
// is what follows the status code.
func cacheChurn(line string) bool {
	_, path, ok := strings.Cut(strings.TrimSpace(line), " ")
	return ok && strings.HasPrefix(strings.TrimLeft(path, " "), deweyCacheDir)
}

// dirtyLines is `git status --porcelain` output without what churnGrep
// drops: untracked learnings, Dewey's cache and a reindex's pid file.
// It also drops .uf/sibling-repos.yaml when the churn predicate holds (DCF-FR-001).
// For sibling churn the operating root determines path-safety (DCF-FR-007).
func dirtyLines(out string) []string {
	return dirtyLinesForRoot(".", out)
}

// dirtyLinesForRoot is the directory-aware variant used by workspaces
// and dispatch paths that already know the checkout root.
func dirtyLinesForRoot(root, out string) []string {
	return dirtyLinesForRootWithRestore(root, out, false)
}

// dirtyLinesForRootWithRestore is the restore-aware variant that counts the sibling file as work
// when a prior restore attempt failed (checkout failed or re-verification failed).
func dirtyLinesForRootWithRestore(root, out string, siblingRestoreFailed bool) []string {
	var lines []string
	siblingCheckDone := false
	siblingIsChurn := false
	for _, l := range nonEmptyLines(out) {
		if strings.HasPrefix(l, "?? "+learningsDir) || cacheChurn(l) || l == "?? "+reindexPidPath {
			continue
		}
		if siblingStatusLine(l) {
			if siblingRestoreFailed {
				lines = append(lines, l)
				continue
			}
			if !siblingCheckDone {
				siblingIsChurn = siblingChurn(root)
				siblingCheckDone = true
			}
			if siblingIsChurn {
				continue
			}
		}
		lines = append(lines, l)
	}
	return lines
}

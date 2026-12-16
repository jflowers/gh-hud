---
tag: opsx-sibling-repos-local-paths-churn
author: jay-flowers
category: pattern
created_at: 2026-12-16T22:22:35Z
identity: opsx-sibling-repos-local-paths-churn-20261216T222235-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
---

The sibling-repos local_paths churn fix (gh-hud issue #299) extends the established Dewey-cache churn pattern: a narrow fail-closed predicate over `git diff HEAD -- .uf/sibling-repos.yaml` (every changed line must be an added `-` list item attributable to a local_paths block via an upward pre-image walk with first-mapping-key termination, scalars matched against a normative grammar, CRLF tolerated, unobtainable diffs / unattributable lines / symlinked or non-regular files counted as work), wired into dirtyLines for the churn exclusion, plus a restore helper invoked at every dirty-check surface — Go preflight, inspectScript, overlaySyncScript, overlaysScript, upkeepScript — each behind path-safety verification with post-restore re-verification and provenance log lines for success and failure alike. Two invariants kept the review loop short: the Go predicate and the awk twin embedded in the generated shell scripts share a parity corpus, and diff content is untrusted data-only (fixed-path, fixed-argument git invocations, no interpolation).

---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-17T01:27:38Z
identity: test-quality-20261217T012738-jay-flowers
tier: draft
as_of: "gh-hud@98624a3676ab8a4bba11e9bbcd577b2b0f52a73e"
---

In gh-hud's dispatcher, fail-closed arms that no real git state transition can reach need a PATH-fronted git shim. A sibling file substituted between path-safety verification and restore is unreachable naturally: checking out a symlink (mode 120000) requires a typechange in HEAD, and a typechange diff always carries removed lines, failing the churn predicate before the restore runs. The shim (writeGitShim in siblingchurn_integration_test.go) is a t.TempDir /bin/sh wrapper that intercepts exact argument signatures — replacing `checkout HEAD -- <file>` with substitution shell (rm + ln -s), and counting `status --porcelain --untracked-files=all` invocations via a counter file to fail exactly the Nth one (forcing the post-restore status-refresh failure) — delegating everything else to the real git found via exec.LookPath, with t.Setenv fronting it onto PATH. This deterministically reaches every re-verification arm and the refresh-failure arm, letting execution-level presence/absence provenance assertions cover arms that content checks and happy-path fixtures never can.

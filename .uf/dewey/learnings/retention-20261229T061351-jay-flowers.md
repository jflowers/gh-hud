---
tag: retention
author: jay-flowers
category: gotcha
created_at: 2026-12-29T06:13:51Z
identity: retention-20261229T061351-jay-flowers
tier: draft
as_of: "gh-hud@1f61ac16e317a9c98c2ad5e9ba872ed3f08b8394"
evidence:
  - "dewey:internal/dispatch/decision_log.go:1253"
  - "dewey:internal/dispatch/decision_log.go:1542"
---

A compaction that rebuilds an append-only log from a bounded or lossy scan deletes whatever the scan did not return — not just corrupt lines, but cap-trimmed in-window entries and newer-format lines an older binary refuses as corrupt after a rollback. gh-hud's decision log caps reads at 64MiB and compacts from that scan, so a file past the cap loses in-retention entries permanently once enough expired entries trigger a rewrite; a fleet rollback can do the same to newer-format history. Compaction should rewrite away only entries it can prove are expired, or read uncapped for the rewrite.

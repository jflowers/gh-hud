---
tag: proto-breaking
author: jay-flowers
category: gotcha
created_at: 2026-12-31T21:51:19Z
identity: proto-breaking-20261231T215119-jay-flowers
tier: draft
as_of: "gh-hud@9817cc154013df8688fb5b68cbb43981ca92c217"
evidence:
  - "dewey:.uf/artifacts/dispatch/5c14a7a0-8b10-4d45-8a92-a4d089ac28ef.json"
  - "Makefile"
  - "proto/ghhud/v1/hub.proto"
---

gh-hud's `make proto-breaking` (buf breaking against local main) reports phantom deletions on a feature branch that forked before main gained new fields. Branch 259-delegate-decisions-by-kind (merge-base 25111fdc, 2026-12-31) is purely additive in proto/ghhud/v1/hub.proto (+96/−0: four RPCs, the ObjectionWindow message, Snapshot fields 28/29) yet buf flagged Epic fields 32-34 (labels_known, pipeline, pipeline_reason) as "deleted without reserving" — main added them after the branch diverged, and the branch-alone comparison cannot see that the merge restores them. Three checks classify it as baseline drift rather than a branch regression: buf breaking against the merge-base PASSES (the changeset's own compatibility), buf's failure list contains ONLY the phantom deletions (proving no same-message field-number collision with the branch's additions), and a read-only `git merge-tree --write-tree` simulation auto-merges hub.proto and every generated file (CHANGELOG.md is the one real, textual both-edited-[Unreleased] conflict — main also moved past the local checkout between the branch's work and review). The same stale-fork geometry that makes capture_review_diff fall back to uncommitted-local mode resurfaces here as a red check: run buf breaking --against '.git#ref=<merge-base>' (or make proto-breaking BREAKING_AGAINST) before treating a stale fork's proto-breaking failure as branch-caused.

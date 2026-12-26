---
tag: deduplication
author: jay-flowers
category: gotcha
created_at: 2026-12-25T23:17:39Z
identity: deduplication-20261225T231739-jay-flowers
tier: draft
as_of: "gh-hud@cb82016b48177c58ccd9a69fd69a5c90ca162d68"
evidence:
  - "gh-hud#755"
  - "openspec/changes/dedupe-posix-shell-quote/design.md"
  - "cmd/gh-hud/toolkit_hub.go"
---

Deduplication refactors: scope the merge-gate grep proof repo-wide from the start, not to the tree where duplicates were inventoried. In gh-hud's shellquote dedup (issue #755), the design inventory scanned only internal/, found three copies of the POSIX single-quote escape, and the change was planned around them; the grep proof then caught a fourth verbatim copy in cmd/gh-hud/toolkit_hub.go (shellWord) that had shipped weeks earlier. An inventory is a sample; the grep is the gate. Write the proof task as a sweep over all tracked non-test files (git ls-files '*.go' | grep -v _test | xargs grep -nF "<escape literal>"), and classify near-misses explicitly (SQL string doubling, YAML scalar validators, per-character case-pattern escapers) so the gate stays strict without false failures.

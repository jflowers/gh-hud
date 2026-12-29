---
tag: version-matching
author: jay-flowers
category: gotcha
created_at: 2026-12-29T21:15:51Z
identity: version-matching-20261229T211551-jay-flowers
tier: draft
as_of: "gh-hud@3ac7fc5c69aaaddfcd6f7d19b94ac2e3efb39fb5"
---

When adapting a raw release tag to a component that stores prefix-stripped versions, strip the component's configured tag prefix — not a literal "v". gh-hud's toolkit honors per-tool tag_prefix when deriving versions (Coordinator.latest strips Tool.TagPrefix; the snapshot's ToolStatus then carries only the bare version), so an adapter that compares raw GitHub release tags against those versions with a hardcoded "v" trim never matches a prefixed tool (tag "cli/v1.2.3" vs version "1.2.3"). The failure is fail-closed but lies about why: the wait reports "no rollout of it has run" after a completed rollout, and any stall escalation repeats the false remediation, sending the operator to fix something that is not broken. Compare via the same tag construction the source uses (prefix + version), expose the prefix through the snapshot surface the pure matcher reads, and pin the prefixed case in tests.

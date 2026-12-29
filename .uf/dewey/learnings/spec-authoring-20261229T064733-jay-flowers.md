---
tag: spec-authoring
author: jay-flowers
category: gotcha
created_at: 2026-12-29T06:47:33Z
identity: spec-authoring-20261229T064733-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
---

Spec scenarios that exercise only one variant leave the other variants' behavior to implementation judgment. In gh-hud's supervisor-claude-backend spec, the FR-005/FR-006 scenarios all say "a case kind set to claude" while the requirement text binds "ANY failure of the Claude harness for a kind configured to claude" — and the implementation wired exactly the scenario'd kinds, leaving epic, piece and finding without the promised wait and runner-unavailable alert. When a requirement enumerates a configurable set (seven supervisor kinds), cover the set's edges in scenarios — one case-like kind, one non-case kind, and the kind that cannot reach the feature (summary's no-repo policy fallback) — or name which variants the requirement binds.

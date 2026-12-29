---
tag: observability
author: jay-flowers
category: gotcha
created_at: 2026-12-29T08:26:05Z
identity: observability-20261229T082605-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
evidence:
  - "internal/dispatch/supervisor_claude.go:88"
  - "internal/dispatch/supervisor_claude.go:229"
  - "internal/lean/claude.go"
  - "openspec/changes/add-claude-code-as-a-supervisor-backend/specs/supervisor-claude-backend/spec.md"
  - "session: review-council f6b5791b-e5ba-4a17-9aaf-7480a5c95c77"
---

In gh-hud, an audit promise in a doc comment or spec ("the version recorded in the run log for audit") needs a code path that writes it. The Claude supervisor gate (lean.SupervisorBinary) returns the pinned binary version, but both production callers discard it (bin, _, err) and appendLog writes only the CLI stream — so the promised unverified-exec audit record does not exist while four docs claim it. When reviewing a change whose docs promise a record, trace the promise to the write: a discarded return value beside the promising comment is the tell.

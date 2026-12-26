---
tag: releases
author: jay-flowers
category: pattern
created_at: 2026-12-26T17:36:16Z
identity: releases-20261226T173616-jay-flowers
tier: draft
as_of: "gh-hud@ed11b34ce7a4af07c71da659de2cc7c81deb169e"
evidence:
  - "internal/releases/workflow.go"
  - "internal/releases/plan.go"
  - "dewey#853"
---

When a version pin is syntactically present but semantically unreadable (bare SHA without comment, prerelease/branch ref), treat it as PinUnreadable rather than conflating with a known-new pin. Preserve fail-open by passing the release but disclose unreadability in the workflow check detail so ship's preflight owns the age decision. Tests lock this with exact Detail string assertions for both older-commit and HEAD paths.

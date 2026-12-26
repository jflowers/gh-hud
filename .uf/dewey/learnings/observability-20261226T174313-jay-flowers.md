---
tag: observability
author: jay-flowers
category: pattern
created_at: 2026-12-26T17:43:13Z
identity: observability-20261226T174313-jay-flowers
tier: draft
as_of: "gh-hud@ed11b34ce7a4af07c71da659de2cc7c81deb169e"
---

Edge-triggered refresh diagnostics: log a section when it starts failing/being cut short, when its error reason changes, and when it recovers — not every fetch. Preserve prior failed/cut-short state across a failed `user` lookup (which aborts the refresh early) and normalize volatile request IDs/timestamps via regex before comparing reasons, so transient IDs don't re-trigger logs.

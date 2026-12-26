---
tag: uf-unleash
author: jay-flowers
category: gotcha
created_at: 2026-12-26T17:36:19Z
identity: uf-unleash-20261226T173619-jay-flowers
tier: draft
as_of: "gh-hud@ed11b34ce7a4af07c71da659de2cc7c81deb169e"
evidence:
  - "session:d35c236c-0a6f-4314-aa86-e9e427cff10d"
---

Running /uf.unleash's code-review Phase 1b (Gaze quality analysis) from an already-nested command session: the gaze-reporter agent cannot spawn ("subagent depth limit reached"), and a full-repo `gaze report ./...` exceeds a 10-minute local window even with a pre-generated coverprofile. The workable substitute is running the gaze CLI directly scoped to the changed package (`gaze report ./internal/releases --format=markdown --coverprofile=coverage.out`) — it finishes in a few minutes and yields the CRAPload/quality data the informational Phase 1b exists to collect.

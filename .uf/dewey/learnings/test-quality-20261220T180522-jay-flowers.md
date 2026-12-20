---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-20T18:05:22Z
identity: test-quality-20261220T180522-jay-flowers
tier: draft
as_of: "gh-hud@1b78e7df7203612847096fa8f5cbf242cedcc4d8"
---

An `err != nil` rejection table asserts classification, not contract text. When the fix IS the message — gh-hud's unknown-key Parse error (internal/toolkit/manifest.go:195) naming the upgrade remedy for the stale_paths/accept_stale fleet rollout constraint, advertised in the CHANGELOG as the recovery path for issue #523 — reverting the message to the bare `unknown key %q` keeps every TestParseRejects row green while the advertised recovery instruction disappears. Pin the remedy substring (strings.Contains(err.Error(), "upgrade")) in the same commit that ships it.

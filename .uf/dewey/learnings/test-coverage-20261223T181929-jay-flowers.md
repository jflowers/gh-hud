---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T18:19:29Z
identity: test-coverage-20261223T181929-jay-flowers
tier: draft
as_of: "gh-hud@c31d31c110483d7db8112580c2cfa523771a87ef"
---

In gh-hud, when a fix aligns two independently implemented predicates — model's threadAuthor.isBot (Typename == "Bot" || known_bots) and dispatch's readThreads isBot (Type == "Bot" || login ends "[bot]") — the alignment itself, not just the fixed side, is the contract to pin: without a cross-package test enumerating author shapes (a GitHub app not in known_bots, a known-bots user account, a [bot]-suffixed login, a plain user) against both predicates, either side can evolve independently and silently reopen the bug the fix closed — a review_reply case the drafter can never draft for. PR #764's TestThreadsByAppNotInKnownBots pins the model side only; the differing fallback arms mean the invariant the doc comment states ("the drafter leaves every app's threads out") holds informally.

---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:40:17Z
identity: test-coverage-20261223T194017-jay-flowers
tier: draft
as_of: "gh-hud@cb2582556a40a3863703816c83735ce9c78f0769"
---

A per-run metric that an A/B trial's decision rule compares arms on — gh-hud's RunUsage feeding the #626 ripwire trial — is a data contract, not a display nicety: every carry in the chain (reader → outcome → persisted Record in finish.go finishRecord and reread.go rereadRecord → Runs() → runOf/runView → wire converters) needs its own deletion-blocking pin. PR #770 pins only the reader and the readOutcome seam; the persistence and display carries are deletion-green, so a dropped carry feeds the trial silently missing numbers while the suite stays green. Extends the dispatch package's helper-tested/wiring-untested precedent (learnings test-coverage-20261217T161008, test-coverage-20261214T195248) from wiring calls to metric carries: pin the carry sites, not just the reader.

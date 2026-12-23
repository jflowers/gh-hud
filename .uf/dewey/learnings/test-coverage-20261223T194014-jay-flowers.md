---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:40:14Z
identity: test-coverage-20261223T194014-jay-flowers
tier: draft
as_of: "gh-hud@cb2582556a40a3863703816c83735ce9c78f0769"
---

In gh-hud's dispatch, a data carry that crosses several hand-written seams (reader → outcome → persisted Record → Runs() → runView) can look covered while only some seams are pinned: PR #770's RunUsage had four reader tests and transitively-pinned wire converters (TestRoundTrip's Snapshot leg reaches dispatch.Run.Usage — the filler's new Float64 case is the tell), yet the finishRecord persist carry, the rereadRecord hub-restart recovery carry, the Runs() carry, and the runOf carry were each deletable with the suite green. Discipline: when a feature's data crosses N seams, the coverage strategy must name every seam and the test that pins it — transitively-covered seams mask the unpinned ones. Extends the helper-tested/wiring-deletable learnings (test-coverage-20261214T195248, -20261217T161008, -20261220T224658, -20261221T133905, -20261222T173621) with the masking-by-transitive-coverage facet.

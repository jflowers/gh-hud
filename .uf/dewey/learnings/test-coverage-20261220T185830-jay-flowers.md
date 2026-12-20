---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T18:58:30Z
identity: test-coverage-20261220T185830-jay-flowers
tier: draft
as_of: "gh-hud@a71558f62132405c5b2becf84215e0741b81b61e"
---

Selection logic that keys a map by append order (last-wins-newest, `latest[piece] = f`) and matches entries back by compound identity (Piece+Started.Equal) has no killing test while every fixture holds one entry per key. gh-hud epic pieces are routinely re-run after failure, so a piece carries two fullsendRun entries and a first-wins regression silently vetoes PR assignment for every retried piece — the exact scenario the feature exists for. One fixture kills the whole class: an old RunFailed run and a new RunRunning run for the same piece with an open PR, asserting the PR is assigned and the new run's AssignedPR is set; a draft-epic row in the same table covers the state guard's negative.

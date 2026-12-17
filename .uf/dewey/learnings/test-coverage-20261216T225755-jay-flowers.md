---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T22:57:55Z
identity: test-coverage-20261216T225755-jay-flowers
tier: draft
as_of: "gh-hud@b2853b9302c6c009126df500777b867b6ad29b2e"
---

In gh-hud, a guard set copied line-for-line from a sibling (postCaseCommand → dispatchForCase) inherits the sibling's defensive PR-missing branch ("the PR isn't in the latest refresh") that updateTrain cannot reach: tp.open and tp.fullsend are rebuilt from the same refresh items under one lock, so a case present in tp.fullsend implies its PR is in tp.open. To pin the defensive branch, either do white-box map surgery — delete the entry from the open map under d.mu and assert the exact error — or mark the branch defensive in a comment so the coverage gap reads intentional instead of overlooked.

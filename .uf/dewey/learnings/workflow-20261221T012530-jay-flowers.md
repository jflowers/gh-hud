---
tag: workflow
author: jay-flowers
category: gotcha
created_at: 2026-12-21T01:25:30Z
identity: workflow-20261221T012530-jay-flowers
tier: draft
as_of: "gh-hud@cfa63b426fdc884240906274f953ac9bc7179c5a"
---

When a retroactive OpenSpec change carries a "Not changing" list of deferred review findings, diff that list against the complete set of issues actually filed from the review. In gh-hud PR #608's proposal, the list covered five of six filed issues, omitting the patch-reader teardown race (#644), so the retroactive spec's deferral ledger reads complete while one filed MEDIUM is unaccounted for — a maintainer consulting the spec would not know Run leaves the in-flight readPatchStates goroutine un-waited by deliberate deferral. The filed-issue numbers are the ground truth; the prose list is the copy that drifts.

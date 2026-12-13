---
tag: gh-hud-proto-regen
author: jay-flowers
category: reference
created_at: 2026-12-13T08:36:40Z
identity: gh-hud-proto-regen-20261213T083640-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "dewey:Makefile"
  - "dewey:proto/ghhud/v1/hub.proto"
  - "dewey:android/core/src/main/gen/io/github/jflowers/ghhud/api/v1/CaseAction.java"
  - "dewey:android/core/src/main/gen/io/github/jflowers/ghhud/api/v1/HubServiceClient.kt"
---

In jflowers/gh-hud on branch 001-supervisor-case-actions (issue #322), task T048 re-proved Android proto-client regen stability via the Makefile's `proto` target (pinned buf v1.75.0: `buf lint` + `buf generate`) with the tree intentionally uncommitted at HEAD c9a8327 (~85 files). The android/core/src/main/gen tree hashed 89cd51e5c035e138c87e556563b3534744a927698b2eb4bf18e75ee3a68bf92f both before and after regen (byte-identical, binding check), and the combined gen-set hash over internal/api/gen + android/core/src/main/gen + macos/Sources/GHHudKit/Gen matched the recorded prior-phase value 75f4463c44917875546c3496206cdfafd9e286f13ec946dd047138569a0d964a — so the Go, Kotlin, and Swift generated trees are all simultaneously pinned and current at that combined hash. The #322 surface is present in the Kotlin tree: CaseActionKind enum (CaseActionKind.java:12), CaseAction message (CaseAction.java:19) carrying `repeated int64 pr_numbers = 4` (PR_NUMBERS_FIELD_NUMBER at CaseAction.java:210, Kotlin DSL `prNumbers` at CaseActionKt.kt:126), and executeCaseAction / cancelPendingAction on HubServiceClientInterface.kt:137/139 and HubServiceClient.kt:341/353. Operational notes on this host: `rg` is NOT on PATH inside opencode bash sessions (use the dedicated Grep tool, not bash rg/grep), and `make proto-check` must be skipped while the change is uncommitted — its `git add -N` + `git diff --exit-code` leg diffs the gen trees against HEAD and fails by design mid-change (its git add -N also mutates the index).

---
tag: gh-hud-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-12T23:15:46Z
identity: gh-hud-testing-20261212T231546-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "session: speckit.implement T008/T009 on 001-supervisor-case-actions"
  - "git worktree at HEAD c9a8327"
  - "internal/dispatch/upkeep_opencode_test.go:107"
---

In gh-hud, deterministic, fast, and unrelated to the feature tree. Proven pre-existing three ways: fails with supervisor_execute.go moved aside; fails on a pristine detached worktree at branch base HEAD. It drives a stubbed `opencode db` fixture and its hard-coded exclusion list references the real live workspace path, so it behaves differently in a developer checkout than in CI. Do not treat it as a regression signal for case-action or supervisor work; classify changes against it, never "fix" it in an unrelated task.

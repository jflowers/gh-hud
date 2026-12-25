---
tag: uf-unleash
author: jay-flowers
category: gotcha
created_at: 2026-12-25T21:35:05Z
identity: uf-unleash-20261225T213505-jay-flowers
tier: draft
as_of: "gh-hud@146d2cee94bd5caafc4d540cd1093310f92d16ed"
evidence:
  - "session:ses_d50f6b2caffef8DAmOpWfBHZK4"
  - "internal/hub/hub.go"
  - "openspec/changes/log-queued-item-missing-from-refresh/tasks.md"
---

A uf_delegate_command run that fails with a wall-clock timeout (DELEGATE_FAILED, child_active: true) can leave the child session alive and still editing the working tree — and it may die mid-verification, leaving a mutation check un-run or a mutation un-restored. Do not immediately re-delegate (a fresh child would race the surviving one and restart finished work). Recovery sequence that worked: (1) read the child session's tail (db_read_session, order desc) and the touched files' mtimes to see whether it is still writing; (2) once silent, grep the target files for the expected final state and run the affected package tests — the tree is often complete with all mutations restored; (3) finish any missing mutation checks manually (apply the mutation, confirm the covering test fails, restore, confirm it passes) instead of re-running the whole delegation.

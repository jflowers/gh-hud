---
tag: git-staging
author: jay-flowers
category: gotcha
created_at: 2026-12-16T19:47:20Z
identity: git-staging-20261216T194720-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
evidence:
  - "internal/dispatch/learnings.go"
  - "internal/dispatch/overlay_actions.go"
  - "internal/dispatch/upkeep_backup.go"
  - "gh-hud#298"
  - "dispatch:22549b6c-d1b6-4c56-bb9b-46f3b7efc746"
---

`git add -A -- . ':(exclude)<path>'` exits 1 whenever the excluded pathspec names a path that exists and is gitignored (observed on git 2.53–2.56), while still staging everything else — so callers that ignore git add's exit status silently proceed with a partial staging (gh-hud #298: overlaySaveScript failed every save, backupScript pushed partial backups). The version-stable construct (gh-hud's stageAllBut, internal/dispatch/learnings.go) is stage-all → tolerated `git reset -q -- <paths>` → a residue check (`git diff --cached --name-only -- <paths>` must list nothing, else the operation aborts). Normal test fixtures never exercise the residue check's failure side — reset always succeeds benignly — so deleting or breaking the check passes the whole suite, and CI enforces no coverage threshold to catch the unexecuted branch. Drive it deterministically with a PATH-injected git shim (the fakeGH t.Setenv technique, internal/dispatch/learnings_test.go) that execs the real git but fails only the `reset` subcommand: the excluded paths stay staged, the check fires, and the test asserts the operation aborts (overlay save: commit failed; checkout backup: BK err add) with nothing pushed.

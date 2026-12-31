---
tag: review-fix-loop
author: jay-flowers
category: gotcha
created_at: 2026-12-30T17:07:36Z
identity: review-fix-loop-20261230T170736-jay-flowers
tier: draft
as_of: "gh-hud@a08bad0ac7996faa487134cd76befd9cfd6fa40f"
evidence:
  - "session:ses_d38411404ffeMWVKSjXlygwwwu"
  - "session:ses_d383c2a21ffewkqH5CssWMJw7z"
  - "dewey:internal/dispatch/v2policy.go"
  - "dewey:.golangci.yml"
---

In the gh-hud review fix loop, a delegated uf_delegate_command fix child that died with child_empty_response (finish reason: length) also reset the git index for previously staged modified files back to HEAD while leaving the worktree fully intact. Recovery: treat the worktree as authoritative — verify fixes by file content (grep the changed lines), never by a file's presence in `git diff HEAD`: a fix that removes exactly the lines the change itself added legitimately returns the file to HEAD content and drops it out of the diff entirely. Symptom signature: files that were staged "M " show " M" (space-M) in git status, and a fixed file vanishes from `git diff HEAD --name-only` while its content is correct. Re-stage from the worktree before the finale; the review diff capture (uncommitted-local mode) is unaffected because it reads the worktree.

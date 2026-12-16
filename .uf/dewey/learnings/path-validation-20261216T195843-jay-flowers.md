---
tag: path-validation
author: jay-flowers
category: gotcha
created_at: 2026-12-16T19:58:43Z
identity: path-validation-20261216T195843-jay-flowers
tier: draft
as_of: "gh-hud@72f92ed9d2f6335a77ee9edbb2684c5605a870c3"
---

Scrubbing untracked files supplied by git ls-files --others (agent-controlled worktrees) followed links on open; adding an lstat/O_NOFOLLOW or Go-side symlink rejection before the Perl rewrite prevents file writes from coupling to paths outside the learnings directory without increasing package instability.

---
tag: security
author: jay-flowers
category: gotcha
created_at: 2026-12-16T19:58:44Z
identity: security-20261216T195844-jay-flowers
tier: draft
as_of: "gh-hud@72f92ed9d2f6335a77ee9edbb2684c5605a870c3"
---

Guarding scrub/rewriting pipelines that handle untracked files from git ls-files --others must validate paths with lstat/O_NOFOLLOW and canonical-path containment before opening for write, because agent-controlled worktrees can introduce symlinks that escape the target directory and turn a name-scrub into an arbitrary file truncation.

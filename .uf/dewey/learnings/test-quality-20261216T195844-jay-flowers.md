---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-16T19:58:44Z
identity: test-quality-20261216T195844-jay-flowers
tier: draft
as_of: "gh-hud@72f92ed9d2f6335a77ee9edbb2684c5605a870c3"
---

When ScrubPerl-style in-place rewrites consume NUL-separated paths from git ls-files --others (agent-controlled worktrees), always add an adversarial fixture: t.TempDir with an untracked symlink inside .uf/dewey/learnings/ pointing outside, assert the script refuses (lstat/O_NOFOLLOW before open) and the outside target is untouched. Happy-path scrub/rename tests alone give false confidence for P0 file-boundary contracts.

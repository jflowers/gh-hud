---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-17T00:02:43Z
identity: test-quality-20261217T000243-jay-flowers
tier: draft
as_of: "gh-hud@b576462299a79592b6415938f0052d3f2a716730"
---

String-containment assertions on a generated shell script verify vocabulary, not wiring. In verify-then-restore-then-reverify sequences, every verification variable (orig, orig2, expected, expected2) coincides on the happy path, so a mis-paired comparison — for example checking the re-verification value against the stale first expected value — passes every content check and every trivially-passing execution, leaving the suite green while the TOCTOU guard is broken. Force the failure arms to fire (for re-verification: commit the file in HEAD as a git symlink, mode 120000, so `git checkout HEAD --` swaps a regular worktree file for a symlink after the initial verification passes) and assert each provenance record present when forced and absent on success paths — presence/absence pairs on parsed step output, never containment on script source.

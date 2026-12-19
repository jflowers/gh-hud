---
tag: toolkit-scaffold
author: jay-flowers
category: pattern
created_at: 2026-12-19T22:45:51Z
identity: toolkit-scaffold-20261219T224551-jay-flowers
tier: draft
as_of: "gh-hud@3f76966406a6f6262f6651838facef56d1af98f1"
---

A measure-then-revert audit sequence (git add -A → forced init → diff/ls-files → checkout/clean) inside a per-run scratch worktree that is force-removed on every exit path — defer done() plus next-run worktree remove --force/RemoveAll/prune — bounds the destructive sequence's blast radius to the worktree: a mid-sequence failure (init error, revert error) leaves no persistent half-state, so those error paths are observability gaps, not data-integrity gaps. Review severity in such flows belongs on the failure paths whose state ESCAPES the worktree: config a fleet parses (strict-manifest version skew), PRs a fix pushes, guards whose remediation lives on a different entry point. gh-hud PR #507's forcePass is safe to fail mid-way because Drift and Scaffold both remove the scratch tree on every return; the real MEDIUM findings were the fleet-manifest rollout constraint missing from the shipped CHANGELOG, the fix path's unreachable --allow-shrink escape, and the README contract the new behavior invalidates.

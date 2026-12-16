---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T19:40:48Z
identity: test-coverage-20261216T194048-jay-flowers
tier: draft
as_of: "gh-hud@dbf889d6c6fb302d260ebc1502368588d40186b7"
---

In gh-hud, a write-path guard whose blast radius is not bounded by CI needs a per-site refusal test even when the shared predicate is deeply tested. PR #396's nameguard: the orgs' Name guard CI checks only tracked files and PR titles/bodies — issue/PR comments, review bodies, and label descriptions have no CI backstop — so guards screening those (postDrafts, putStatusComment, FinishEpic, epic replan comments, approveChoreGH, supervisor post_comment) are sole enforcement. Each site also derives its repo independently (epic.ParseRef of different refs, it.Repo, fc.Repo) and picks its own texts, so the wiring — not the predicate — is where a silent failure lives: a wrong ref parses to an unguarded repo, a dropped text arg compiles green, a deleted guard passes. The tell for a reviewer: a table-driven predicate test plus happy-path integration tests, with refusal tests at only some call sites. The fix follows TestAddCommentRefusesToolNameInGuardedOrgs' shape: errors.Is(ErrNamed) AND a zero-side-effect counter (no mutations posted), per site.

---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T20:04:18Z
identity: test-coverage-20261216T200418-jay-flowers
tier: draft
as_of: "gh-hud@72f92ed9d2f6335a77ee9edbb2684c5605a870c3"
---

Nameguard enforcement needs per-site refusal tests: each gh-hud write path derives its repo independently (epic.ParseRef(ref), it.Repo, a.Repo, pathRepo(path), overlay repo), so a wiring regression in one site compiles green and leaks the tool name into guarded orgs (unbound-force, zero-dot-force) where nameguard is the sole enforcement for comments. One representative test per site asserting errors.Is(err, nameguard.ErrNamed) and zero posts/mutations (shape: TestAddCommentRefusesToolNameInGuardedOrgs) closes the gap; a final gh.Client.PostFields check is not a universal safety net because many paths use Dispatcher.mutate or botCommandContext directly.

---
tag: dependency-pinning
author: jay-flowers
category: pattern
created_at: 2026-12-29T22:26:41Z
identity: dependency-pinning-20261229T222641-jay-flowers
tier: draft
as_of: "gh-hud@595cb7446cad5b1edfc0787732fd2f554732038f"
---

A reusable-workflow pin bump is a behavior change when the upstream release changes the workflow's rule; the caller repo's prose surfaces that summarize the rule — workflow header comments, README development sections — strand unless updated in the same PR. gh-hud PR #1118 bumps ship's pr-scope.yml v0.14.1→v0.14.2, adding .uf/schemas/ to the chore-skip set, but leaves ci.yml's scope-job comment ("all under .opencode/") and README.md's Development section ("rollouts that only touch .opencode/") describing the old set: the next schemas-only rollout PR will skip lint/test/vuln with no in-repo explanation. Upstream changelogs and PR bodies are not caller docs. When a bump changes the pinned behavior, grep the caller repo for every surface enumerating that behavior and update them in the same PR.

---
tag: pr-hygiene
author: jay-flowers
category: gotcha
created_at: 2026-12-21T15:27:38Z
identity: pr-hygiene-20261221T152738-jay-flowers
tier: draft
as_of: "gh-hud@61e58e08086e438df30dd6f149ae04c617e84f3d"
---

In gh-hud PR #657, the fix commit that extracted the lean claude protocol into internal/lean (9010aa2) stranded a README link written by an earlier commit in the same PR: the Lean agents section still points at internal/dispatch/prompts/issue.md while the file — embedded via go:embed from the new package — lives at internal/lean/prompts/issue.md. Code comments citing the moved path were updated; the prose link was not, and nothing re-checks it. When a fix commit inside a PR relocates files, re-verify every intra-repo path reference in docs touched by earlier commits of that PR before merge.

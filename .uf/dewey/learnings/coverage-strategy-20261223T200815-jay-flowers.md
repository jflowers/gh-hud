---
tag: coverage-strategy
author: jay-flowers
category: pattern
created_at: 2026-12-23T20:08:15Z
identity: coverage-strategy-20261223T200815-jay-flowers
tier: draft
as_of: "gh-hud@b6fbf0e4d1286c2e67379a2d388c9c59e1b9e8da"
---

A coverage-strategy plan added during review to satisfy Constitution IV can itself carry unbacked claims, so verify each claim against the named tests before accepting the artifact. In gh-hud PR #768, the plan claimed the new TOML option was "covered by the existing config suite's format tests" — no such tests existed — and its traceability table omitted a README-documented contract element (the rollout-done notice's commit-count suffix) that the default harness's nil compare map makes unreachable. A plan's coverage rows are testable assertions about the repo, not prose: spot-check them the way you would spot-check the code.

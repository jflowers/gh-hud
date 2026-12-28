---
tag: github-check-runs
author: jay-flowers
category: pattern
created_at: 2026-12-28T17:29:43Z
identity: github-check-runs-20261228T172943-jay-flowers
tier: draft
as_of: "gh-hud@74cbbf800e325e9eb3292006a1db4024934b94e8"
---

A throwaway GitHub Actions probe that must leave a failed run and a newer passing run on one commit (to verify a client counts only a check's newest run) stays operationally inert when: (1) the trigger itself filters `branches: [<probe-branch>]` — a job-level `github.head_ref` gate alone still spawns a SKIPPED check run on every PR event repo-wide until the file is deleted, harmless to gh-hud (internal/model/enrich.go checkContext.verdict() counts SKIPPED as ok, and requiredCI ignores non-required checks) but noisy in every PR's checks panel; (2) cancel-in-progress concurrency is omitted — CANCELLED is the one check conclusion gh-hud and GitHub disagree on (gh-hud reads it as passing while GitHub counts it failing and leaves the PR BLOCKED, per the README's \"Cancelled check runs\" / #186), so cancelling would poison the very run pair the probe exists to create; (3) the workflow runs under `permissions: {}` with no `uses:` actions, which closes the supply-chain pinning surface entirely (CI-001 vacuously satisfied).

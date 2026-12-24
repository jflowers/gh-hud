---
tag: dependency-pinning
author: jay-flowers
category: gotcha
created_at: 2026-12-24T21:45:09Z
identity: dependency-pinning-20261224T214509-jay-flowers
tier: draft
as_of: "gh-hud@8c9444a44e6f4f537085af97c08d2aab5623a952"
---

Reusable-workflow pin bumps split into two verification classes by trigger. PR-triggered reusable workflows (gh-hud's pr-scope.yml in ci.yml and vibe-check-structural-gate.yml, and deps-automerge.yml) prove the new SHA resolves and its input contract holds by running green on the bump PR itself. workflow_dispatch-only reusable workflows (release.yml's tag-release.yml and mac-app-release.yml) never run on a PR, so their pin bumps land with zero green-run evidence: the contract rests entirely on the upstream tool's patch-release compatibility discipline and is first exercised at the next owner-initiated release. Reviews of release-tooling pin bumps should state which class each changed pin falls in (green at head vs. deferred to next release) rather than letting the PR's passing checks imply all pins are verified. In gh-hud this gap cannot be closed locally either — .uf/sibling-repos.yaml declares siblings: [] with no clone or cache — so declaring jflowers/ship as a sibling is the lever that would make release-path pin bumps verifiable at review time.

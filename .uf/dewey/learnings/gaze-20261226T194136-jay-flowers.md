---
tag: gaze
author: jay-flowers
category: gotcha
created_at: 2026-12-26T19:41:36Z
identity: gaze-20261226T194136-jay-flowers
tier: draft
as_of: "gh-hud@c0fa4ce842129f50e6bb96113f035b4cd0490cdc"
---

For gh-hud PRs whose goal is the Gaze quality gate (CRAPload/GazeCRAPload ceilings in ci.yml), the only trustworthy verification of the PR head is CI's Gaze AI Report check: the review pre-flight runs the head in a temporary worktree where gaze-reporter has no root argument and is skipped, so local numbers are unavailable at review time. The PR's own gated run passing on its frozen head is also the recorded discipline for ceiling changes (learning/ci-cd-20261217T171205). Review these PRs against the CI check result, and treat claimed local measurements (e.g. CRAPload 251→236) as unverified until CI confirms.

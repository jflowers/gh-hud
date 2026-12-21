---
tag: ci-cd
author: jay-flowers
category: pattern
created_at: 2026-12-21T15:27:39Z
identity: ci-cd-20261221T152739-jay-flowers
tier: draft
as_of: "gh-hud@61e58e08086e438df30dd6f149ae04c617e84f3d"
---

gh-hud's coverage-floor ratchet (PR #657, resolving the Constitution-IV CRITICAL) is a reusable gate shape: the floor step reads the coverage profile the Test step already produced (go test -race -shuffle=on -coverprofile=coverage.out), so no second test run widens CI and the floor measures the real race-enabled invocation; it fails closed (a parse failure empties the total and the awk comparison goes false); its ::error:: names the plan doc that declares the ratchet policy (raise as coverage grows, never lower to merge); and it runs on the leg PRs actually test (ubuntu-latest, where PR matrices are Linux-only by design). Deriving a ratchet gate from an existing artifact beats adding a parallel coverage run that can drift from the real test invocation.

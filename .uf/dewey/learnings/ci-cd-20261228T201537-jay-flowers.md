---
tag: ci-cd
author: jay-flowers
category: gotcha
created_at: 2026-12-28T20:15:37Z
identity: ci-cd-20261228T201537-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@73f0c64acd13ccaf19a81ece193f736cceb30c5b"
evidence:
  - "gh-hud PR #1006"
  - "dispatch:26c0e8d6-852a-4243-bfe0-c591edc1221a"
---

Switching a required CI gate from an inline job to a reusable workflow silently moves operational controls into the callee: the caller can no longer set timeout-minutes (not an allowed key next to uses:), and go-version-file: go.mod becomes a literal go-version input that stops tracking the module. When the repo's go.mod moves past the pinned Go, the callee-built analyzer refuses the module and the required gate goes red on every code PR until the literal is bumped. Carry the lost controls into the caller's comment — extend the "bump together" rule to include go-version, and mirror the Go-skew note the structural-gate comment already carries for vibe-check. Generalizes learning ci-cd-20261227T222052 (operational context must travel with thresholds) to the reusable-workflow switch itself. Observed on gh-hud PR #1006, which replaced the inline gaze-gate (go-version-file: go.mod, timeout-minutes: 20) with gaze v2.11.0's reusable_gaze_gate.yml pinning go-version: "1.27" while go.mod sits at 1.27.5.

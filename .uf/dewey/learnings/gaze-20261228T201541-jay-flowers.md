---
tag: gaze
author: jay-flowers
category: gotcha
created_at: 2026-12-28T20:15:41Z
identity: gaze-20261228T201541-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@73f0c64acd13ccaf19a81ece193f736cceb30c5b"
evidence:
  - "gh-hud PR #1006"
  - "dispatch:26c0e8d6-852a-4243-bfe0-c591edc1221a"
---

A green run of a per-function diff gate validates the reusable-workflow input contract but not the threshold binding: any threshold passes when the PR adds no risky function, so a green run cannot distinguish a bound threshold of 15 from gaze's default 30 (or from a silently ignored config key). The binding is only observable in the tool's own output — the gaze report's counting line ("CRAPload: 234 (functions ≥ threshold 15)") shows which threshold was actually applied. When a gate's thresholds move into a repo config file (.gaze.yaml baseline.*), confirm from the run's report or gate log that the intended value was loaded before treating strictness as preserved. Refines learning ci-cd-20261217T171205 (a completed run proves the input contract; a passing run validates the values) for diff-based gates, observed on gh-hud PR #1006.

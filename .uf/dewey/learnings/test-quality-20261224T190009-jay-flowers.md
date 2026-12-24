---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-24T19:00:09Z
identity: test-quality-20261224T190009-jay-flowers
tier: draft
as_of: "gh-hud@936511aac32e459a516d2391a246b266e6ff5700"
---

Hold-guard functions that decide between a safe pause and a destructive rollout need per-guard table-driven contract tests pinning the P0 return value: applied == "", cmpErr != nil, cmp.Truncated, status != "ahead", and both FileAt error sides. Fast-path optimization in Comparison hides the inventory read, so each early-return guard must have its own case asserting held vs current with specific LastErr, not just prefix checks.

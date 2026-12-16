---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:07:10Z
identity: test-quality-20261216T140710-jay-flowers
tier: draft
as_of: "gh-hud@48cda683e9c7557de6f0eada33a7fdd28b4d281c"
evidence:
  - ".uf/artifacts/dispatch/3965edf9-1d59-4b52-8159-dab72059639f.json"
---

When a client-visible status mapping is duplicated across platforms (Go TUI table tests, Android JUnit, macOS GHHudChecks), every platform's pinning harness must be extended in the same change that adds the mapping case. In gh-hud PR #356 the superseded RunTag mapping was pinned on Android (RunTagSupersededTest: muted tone, ⊘ glyph, 23h visible / 25h null) but not in GHHudChecks main.swift's RunTag block — `swift run GHHudChecks` passes even if the Swift words/glyph/window/tone mapping for superseded regresses, because no check mentions the new status. The platform whose harness you skip is the one that drifts silently; the existing words("weird") fallback check in that same block shows the harness exists exactly to catch this class of drift. Rule of thumb: one mapping case added → one row in each platform's harness, same commit.

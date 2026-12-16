---
tag: version-skew
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:07:08Z
identity: version-skew-20261216T140708-jay-flowers
tier: draft
as_of: "gh-hud@48cda683e9c7557de6f0eada33a7fdd28b4d281c"
evidence:
  - ".uf/artifacts/dispatch/3965edf9-1d59-4b52-8159-dab72059639f.json"
---

gh-hud's Run.status travels as an open string set, and every client that renders it (Go TUI switch, Kotlin when, Swift switch) buckets unseen values through fall-through defaults — muted tone, '?' glyph, "outcome unknown", one-day tag expiry. That is what made PR #356's new 'superseded' status safe for older Mac/Android apps and older TUIs attaching to a newer hub: buf breaking cannot see a new string-enum value, so the fall-through default is the only version-skew protection. Keep a fall-through default in every client that renders a status, and prefer buckets whose behavior matches the new value's intent (superseded lands in the muted/1-day-expiry bucket exactly where the change wanted it).

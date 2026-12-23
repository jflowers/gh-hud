---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:40:58Z
identity: test-quality-20261223T214058-jay-flowers
tier: draft
as_of: "gh-hud@b2509ba5829a7bb078716060f53add9f6f915082"
---

In table-driven Go tests, entries that share a cumulative call counter and a status cache encode loop position in their expected values: the second entry's expected count only holds because the first entry already ran, and a conditional assertion guard (if tc.before == 0) is the tell. Assert per-entry deltas (counter unchanged while held, +1 after release) or give each entry fresh state (new dispatcher or cleared cache), so each entry is independently meaningful and order-free.

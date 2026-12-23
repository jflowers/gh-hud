---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-23T21:40:57Z
identity: test-quality-20261223T214057-jay-flowers
tier: draft
as_of: "gh-hud@b2509ba5829a7bb078716060f53add9f6f915082"
---

A regression test for a guard that skips rows matching a held identity (gh-hud: the checkout holding the machine's reindex/upkeep slot, matched via samePath) must include a non-matching row in the fixture. With only the matching row present, a regression that over-matches — skipping every row on the machine while any slot is held — still passes, because the post-release poll runs when no slot is held at all.

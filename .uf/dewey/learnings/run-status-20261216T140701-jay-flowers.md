---
tag: run-status
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:07:01Z
identity: run-status-20261216T140701-jay-flowers
tier: draft
as_of: "gh-hud@48cda683e9c7557de6f0eada33a7fdd28b4d281c"
evidence:
  - ".uf/artifacts/dispatch/335954fe-4bb8-4032-b957-3e2147d00d2f.json"
---

In gh-hud, moot-cancellation state travels on two signals: the derived Run.Status and the Record.Moot discriminator field. When a status mapping changes (moot runs moving from RunFailed to the new RunSuperseded), the safe consumer audit greps for BOTH. Consumers keying on the Moot field — isRound (reviewposted.go, the RoundLimit gate), stageOf's fingerprint guard (coord.go:364), the old runHold moot branch — were already moot-aware and their behavior is unchanged. Only status-keyed consumers change: runHold (left-work hold must survive via RunLeftWork), alerts finishedText, UI glyph/word/window mappings, the MCP status filter, and every fixed-width or switch-based client renderer. In PR #356 every status-keyed consumer was updated or verified; because isRound keys on Moot, the constitution-protected RoundLimit gate was untouched. Pattern: for "X no longer counts as Y" status changes, enumerate discriminator-keyed consumers separately from status-keyed consumers before concluding a gate is unaffected.

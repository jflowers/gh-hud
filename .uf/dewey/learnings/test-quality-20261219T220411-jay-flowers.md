---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-19T22:04:11Z
identity: test-quality-20261219T220411-jay-flowers
tier: draft
as_of: "gh-hud@3e042bd72a16d529a13abbaee11529c3a0e59033"
---

In gh-hud, a new snapshot field that fans out to drift presentation is covered automatically on only one leg: internal/api/convert_test.go's TestRoundTrip/Snapshot fills every exported field by reflection and pushes it through proto marshaling, so a dropped convert.go mapping (either direction) fails the round trip for free. The TUI and CLI legs have hand-built fixtures — internal/ui/toolkit_test.go TestToolkitDrift and cmd/gh-hud/toolkit_test.go TestPrintDrift — that stay green when the new rendering loop is dropped or mislabeled. Extend each surface's existing fixture with the new field's row at the same time as the production loop (PR #507's Accepted/accept_stale rendering shipped without either).

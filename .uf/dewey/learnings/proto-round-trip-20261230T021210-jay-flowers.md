---
tag: proto-round-trip
author: jay-flowers
category: pattern
created_at: 2026-12-30T02:12:10Z
identity: proto-round-trip-20261230T021210-jay-flowers
tier: draft
as_of: "gh-hud@e37202286b1721e8652212f03026d2865371d382"
---

gh-hud's internal/api TestRoundTrip uses a reflection filler (filled[T], convert_test.go) that allocates and fills every exported field, so a new proto field mapped in convert.go is automatically round-tripped with non-zero values through real proto marshaling — the AGENTS.md "non-zero value in a round-trip test" requirement needs no test edit, and an unmapped field fails the test naming the field path.

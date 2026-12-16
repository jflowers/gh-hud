---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:37:14Z
identity: test-coverage-20261216T143714-jay-flowers
tier: draft
as_of: "gh-hud@dea963dbcddfdc3affbfe1bbabbb3a76eacf8424"
---

In gh-hud, wire-contract coverage for new model.Item fields is automatic: internal/api's TestRoundTrip (convert_test.go) reflection-fills every exported field of hub.Snapshot — reaching FetchResult.Items[].Item — proto-marshals real bytes, and diffs the round trip, so a new field mapped in convert.go needs no dedicated round-trip test. The repo documents this as "Keeping the wire complete": field + convert.go line + regenerated proto clients in the same PR. Verify coverage claims about internal/api/convert.go against that harness before reporting zero coverage; the genuine residual for pointer fields is the nil-stays-nil assertion (the TestZeroValuesStayZero pattern), which the filler cannot provide because it always allocates pointers. This serialization seam is distinct from the fetch-side wire seam (fetchReviewAsks/repoRole): covered conversion does not imply covered fetching.

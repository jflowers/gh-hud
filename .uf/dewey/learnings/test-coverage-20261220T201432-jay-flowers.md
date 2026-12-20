---
tag: test-coverage
author: jay-flowers
category: context
created_at: 2026-12-20T20:14:32Z
identity: test-coverage-20261220T201432-jay-flowers
tier: draft
as_of: "gh-hud@b19d613167911f839eb48bced62e9e5d5d862c09"
---

In gh-hud, internal/api/convert_test.go's TestRoundTrip fills every exported field of hub.Snapshot via reflection with distinct non-zero values (strings get "<path>-<n>") and round-trips through proto marshal/unmarshal, so a new wire field mapped in convert.go is generically pinned: dropping the mapping fails with "Snapshot ... does not survive the wire: Snapshot.CommentHistory[i].<Field>". Before filing a missing-conversion-test gap for a new CommentEvent/Snapshot field, check that test first — PR #554's assign_error looked unpinned until TestRoundTrip's Snapshot leg turned out to cover both changed conversion lines. The residual gap for a new client-rendered field is the client side: the shared testdata/clients fixture (dashboard.json commentHistory → both clients' Views render history[$i].status/tone/detail), which a reflection filler cannot reach.

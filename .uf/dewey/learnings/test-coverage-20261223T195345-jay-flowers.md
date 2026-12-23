---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:53:45Z
identity: test-coverage-20261223T195345-jay-flowers
tier: draft
as_of: "gh-hud@947b8e9326d785b7998640339a5afc9bb43e9dc6"
---

In gh-hud, api.TestRoundTrip's reflection-filled round-trip guard (internal/api/convert_test.go:184) registers only Snapshot, Event, and MenuChoice — releases.Plan and releases.CutResult are absent from its list, so the README's documented contract ("a field added to the types the hub publishes needs a proto field and a line in internal/api/convert.go: api.TestRoundTrip fails until it has them") does not hold for the release wire types. Two traps compound it: the only test exercising the release types' conversion (TestCutRelease_OverTheSocket) round-trips fixtures that zero the newest fields, and the CLI release tests stub the client with hubtest.Fake at the domain-object level, bypassing convert.go entirely. PR #771's sha/passed_over/ref/cleanup_error mappings were therefore deletable with the suite green. When a diff adds fields to a hub-published type TestRoundTrip doesn't register, the same PR must add a populated round-trip in the TestDispatchRecordKeepsPlacement shape (fill, convert, convert back, DeepEqual, zero deliberately-not-sent fields) or extend the socket test's fixtures so DeepEqual pins the new mappings.

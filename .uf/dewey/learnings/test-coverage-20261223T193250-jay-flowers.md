---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:32:50Z
identity: test-coverage-20261223T193250-jay-flowers
tier: draft
as_of: "gh-hud@1fb37f5c06b051982c0e9cefaf7e4755b08d379d"
---

In gh-hud, adding a protobuf field to an existing wire pair (convert.go's ToPB/FromPB) must land in the same PR with a POPULATED round-trip pin, because all three layers that could catch a dropped field go blind at once: the socket round-trip test keeps passing against zero-valued fixtures (reflect.DeepEqual(x, fixture{}) is indifferent to a mapping that never ran), the CLI test's hubtest.Fake returns the struct below the wire, and mac-check builds the protobuf message by hand above the Go converters. PR #771's ReleasePlanResponse.sha/passed_over and CutReleaseResponse.ref/cleanup_error repeated the dispatch Arm shape (learning/test-coverage-20261222T214143): every mapping hunk in convert.go is deletable with the suite green. The detection question to ask of any wire hunk is "which test fails if this field assignment is deleted?" — and when the answer is none, the fix is the repo's own TestDispatchRecordKeepsPlacement shape: populate the fixture, round-trip through ToPB/FromPB (or the real socket), zero the deliberately-not-sent fields, and DeepEqual.

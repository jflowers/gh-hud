---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:53:44Z
identity: test-quality-20261223T195344-jay-flowers
tier: draft
as_of: "gh-hud@947b8e9326d785b7998640339a5afc9bb43e9dc6"
---

In gh-hud, per-RPC response messages outside hub.Snapshot (ReleasePlanResponse, CutReleaseResponse) are not covered by internal/api/convert_test.go's Snapshot reflection filler. New wire fields Sha/PassedOver/Ref/CleanupError added at convert.go:1588-1626 stay green when deleted because TestCutRelease_OverTheSocket round-trips a zero-valued samplePlan(). Pin them with a populated direct round-trip (fill sha, non-empty passed_over, ref, cleanup_error; ReleasePlanToPB→FromPB and CutResultToPB→FromPB; DeepEqual) in the TestDispatchRecordKeepsPlacement shape, zeroing deliberately-not-sent fields if any. Same blind spot previously dropped Run.Arm.

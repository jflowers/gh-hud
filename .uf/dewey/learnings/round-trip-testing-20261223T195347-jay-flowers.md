---
tag: round-trip-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-23T19:53:47Z
identity: round-trip-testing-20261223T195347-jay-flowers
tier: draft
as_of: "gh-hud@947b8e9326d785b7998640339a5afc9bb43e9dc6"
---

A converter round-trip test built on zero-valued fixtures cannot catch a dropped wire mapping: empty/nil fields round-trip to empty/nil with or without the mapping line, so the mapping is deletable with the suite green. In gh-hud PR #771, ReleasePlanToPB/FromPB gained Sha and PassedOver and CutResultToPB/FromPB gained Ref and CleanupError, but the only wire-level release test (TestCutRelease_OverTheSocket) DeepEquals zero-valued fixtures, leaving all four mappings unpinned; internal/releases/coverage.md's "Not yet pinned" inventory had flagged these exact converters since PR #553. The guard is the TestDispatchRecordKeepsPlacement shape: populate every sent field, run fromPB(toPB(in)), reflect.DeepEqual, and zero only the deliberately-not-sent fields — a plain struct literal needing no socket, network, or fixture machinery.

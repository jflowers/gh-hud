---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:10:22Z
identity: test-coverage-20261222T201022-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

In gh-hud, TestRoundTrip/Snapshot (internal/api/convert_test.go) round-trips a reflection-filled hub.Snapshot through SnapshotToPB/SnapshotFromPB and real proto.Marshal/Unmarshal, and the filler sets every bool to true and allocates every nested pointer — so a new wire-mapped field on epic state (PR #711's EpicRelease.commented) gets end-to-end round-trip coverage with zero new test code, and a dropped convert.go mapping fails with a message naming the fix ("map it in convert.go (and proto/ghhud/v1/hub.proto, then make proto)"). Before flagging a convert.go mapping as untested, check whether the reflection filler already reaches the field — a grep for the mapping function in *_test.go understates the coverage.

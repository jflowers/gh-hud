---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-21T15:27:42Z
identity: test-coverage-20261221T152742-jay-flowers
tier: draft
as_of: "gh-hud@61e58e08086e438df30dd6f149ae04c617e84f3d"
---

In gh-hud, internal/api/convert_test.go's roundTrip harness pins every exported field of hub.Snapshot: the reflection filler sets each to a distinct non-zero value recursively (including Runs[i].Agent, since hub.Snapshot.Runs is []dispatch.Run), the value goes through SnapshotToPB, real proto.Marshal/Unmarshal, and SnapshotFromPB, and diff() names the first field that doesn't survive. A new dispatch.Run field that RunToPB/RunFromPB map is therefore round-trip-pinned the moment the struct gains it — PR #657's Run.Agent (proto 31) included, despite both the plan's declared-deferrals section and a prior review calling it 'unpinned'. Before declaring a wire round-trip deferral — or accepting a reviewer's claim that one exists — delete the mapping line and ask which existing test fails; in gh-hud the answer for Run fields is TestRoundTrip("Snapshot"), and the true deferral set is only what survives that check.

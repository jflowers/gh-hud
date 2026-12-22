---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T21:47:01Z
identity: test-coverage-20261222T214701-jay-flowers
tier: draft
as_of: "gh-hud@c8529539281709c6cbc787183e8fb54882b61f06"
---

In gh-hud, a new hub.Dispatcher method that transforms what publish() puts on the snapshot (Shown filtering Plan) must land with an observable fake, not an identity one: an identity implementation on fakeDisp leaves the publish call site deletable with the whole suite green, because every hub test reads the snapshot the fake built. Pin it the TestSnapshotCasesCarryDecisionActions way — make the fake's transform drop a recognizable row and assert h.Snapshot().Plan (and a subscriber's snapshot) excludes it — the same wire-contents pattern the repo already uses for Cases and queue operations. Generalizes learning/test-coverage-20261220T204221: each named surface needs its own pin, and for publish() the named surface is the transformed snapshot itself.

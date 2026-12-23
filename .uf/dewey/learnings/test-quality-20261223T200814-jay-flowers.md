---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-23T20:08:14Z
identity: test-quality-20261223T200814-jay-flowers
tier: draft
as_of: "gh-hud@b6fbf0e4d1286c2e67379a2d388c9c59e1b9e8da"
---

A WaitGroup wait before assertions guarantees concurrent submissions have completed — not the order they were recorded in. Positional assertions over submissions from independent goroutines (gh-hud's TestDoneNoticeAlertmanager matched posts[0]/posts[1] against a fixed kind order while two poll-spawned goroutines appended to a mutex-guarded slice) remain scheduler-order flaky under -race, no data race required. Match each submission by a payload-carried discriminator (a label, an id) instead of by index.

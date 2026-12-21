---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-21T01:25:32Z
identity: test-coverage-20261221T012532-jay-flowers
tier: draft
as_of: "gh-hud@cfa63b426fdc884240906274f953ac9bc7179c5a"
---

When a producer-side fix makes a client workaround unreachable, client tests written against the workaround keep passing against a wire state the producer can no longer emit. gh-hud's hub now emits a non-empty summary ("unread: <reason>") on every failed read — summary is empty only when Read is zero, which goes on the wire as a nil patch — so FleetList.patch's empty-summary-with-error fallback is dead on both Mac and Android, yet GHHudChecks main.swift and Android DeweyTest.kt still pin exactly that synthetic state with hand-built fixtures. After fixing a producer defect, re-derive the downstream client fixtures from the producer's reachable states, or delete the workaround; a test that pins an unreachable state certifies dead code instead of the shipped rendering.

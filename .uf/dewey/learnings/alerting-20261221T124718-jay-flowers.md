---
tag: alerting
author: jay-flowers
category: gotcha
created_at: 2026-12-21T12:47:18Z
identity: alerting-20261221T124718-jay-flowers
tier: draft
as_of: "gh-hud@061025f7f37dcddeae45f2d30f4ccaefd8752b17"
---

An alerter that dedupes "once per event" by rebuilding its seen-set from each snapshot and replacing the old set re-alerts any event that briefly leaves the snapshot and returns unchanged (gh-hud's Alerter.ReleaseDue: a release_due case held by an enrolled epic, then returned after the epic closes with the same Latest and same standing answer, re-fires the desktop alert). To make once-per-event survive flaps, merge into the previous seen-set (absence never drops a key) or key the dedupe store on event identity with an explicit reset — and decide which absences (a snooze expiring) should legitimately re-alert, then document that choice next to the once-per-event claim.

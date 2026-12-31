---
tag: dispatch-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-30T04:12:57Z
identity: dispatch-testing-20261230T041257-jay-flowers
tier: draft
as_of: "gh-hud@70e1eca42315e4b046ba32721327709fbe664cb9"
evidence:
  - "dewey:internal/dispatch/objection_window.go"
  - "dewey:specs/259-delegate-decisions-by-kind/research.md"
---

In gh-hud's delegation objection window (specs/259, task T007), the R-07 undetermined-timezone test must compare names, not pointers: when Go cannot resolve a local zone (no $TZ, no readable /etc/localtime) initLocal leaves time.Local as the package's own localLoc with name set to "UTC" — a Location whose String() is "UTC" but which is NOT time.UTC — so `local == time.UTC` misses every fallback case. The correct undetermined test is `local.String() == time.UTC.String() && !localtimeExists`, where localtimeExists probes /etc/localtime: only that combination means the zone was never determined (counting proceeds in UTC, fallback recorded in ObjectionWindow.TZFallbackUTC), while a UTC name with /etc/localtime present means UTC was chosen on purpose and reports no fallback. TzLoader in internal/dispatch/objection_window.go injects both probes (Local func() *time.Location, LocaltimeExists func() bool) so the rule is pinned by table tests without reading the developer's machine; its companion Clock seam is Now() plus In(loc) — the per-tick reading whose Hour() the 08:00-20:00 count takes — and wall-clock impls are pinned by monotonic-reading sandwiches (time.Now before/after), never sleeps.

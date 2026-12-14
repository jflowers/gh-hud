---
tag: gh-hud-dispatch-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-14T19:31:09Z
identity: gh-hud-dispatch-testing-20261214T193109-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@777bf2f34c6d3492103864e920c6f96234f8a0bc"
evidence:
  - "internal/dispatch/localindex_test.go"
  - "internal/ghws"
---

ghws.NewIndex fixtures carry a nil `listed` map, so Index.Listed returns true for every checkout ("an org without an entry lists none, and all its clones count") and Index.Fleet(orgs) reduces to InFleet: a checkout survives only with Instance: true and a repo owner matching orgs (case-insensitive). Test fixtures must set Instance: true on checkouts expected to survive Fleet filtering, and can use a non-matching org's checkout (e.g. "other@b") to assert the filter drops it — the org exclusion in TestLocalIndexRediscover works for exactly this reason.

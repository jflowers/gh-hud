---
tag: observability
author: jay-flowers
category: pattern
created_at: 2026-12-20T01:11:48Z
identity: observability-20261220T011148-jay-flowers
tier: draft
as_of: "gh-hud@9d32649206b3f3c55406ac49d312d2ea3f059222"
---

Adding a field to the hub proto and regenerating the platform bindings ships the data to every client but renders it in none of them. In gh-hud, android FleetRow (core/Fleet.kt) and macos FleetRow (GHHudKit/Fleet.swift) build their rows field-by-field and their panes render explicitly-named fields, so ansible_note rode the wire with no UI wiring while the CHANGELOG claimed the verdict "shows under the machine in every client". Before a release note claims client visibility, grep each client's row-builder and pane for the analogous existing field (drain_why) and mirror its wiring in the same change, or scope the claim to the surfaces that actually render it.

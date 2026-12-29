---
tag: state-management
author: jay-flowers
category: gotcha
created_at: 2026-12-29T15:38:18Z
identity: state-management-20261229T153818-jay-flowers
tier: draft
as_of: "gh-hud@824c7974c8ce04f1e40f72703fafd30b805520e8"
evidence:
  - ".uf/artifacts/dispatch/5f183a43-f93a-477c-a2cf-c45a1b20f7f9.json"
  - "CHANGELOG.md"
---

In gh-hud, adding gating fields to a persisted state struct (Epic.WaitsOn/WaitingSince/PiecesDone on the dispatch state) is a downgrade trap that proto-additivity checks do not cover. An older hub ignores the unknown JSON keys, applies the pre-feature behavior, and offers the very action the new fields gate — `gh-hud epic finish` over a live outcome wait — silently dropping the wait and its clock. `make proto-breaking` passes and says nothing about on-disk readers, because the wire is additive while the on-disk reader is version-blind. When a new persisted field gates a behavior, name the do-not-downgrade window in the changelog entry that ships it (finish or accept early closure of waiting epics before reverting). Generalizes the fleet StateHeld precedent (learning/fleet-rollout-20261224T205135) from enum-switch fall-through to unknown-field ignore.

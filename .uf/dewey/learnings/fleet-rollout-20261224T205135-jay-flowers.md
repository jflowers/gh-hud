---
tag: fleet-rollout
author: jay-flowers
category: gotcha
created_at: 2026-12-24T20:51:35Z
identity: fleet-rollout-20261224T205135-jay-flowers
tier: draft
as_of: "gh-hud@ee84ca0495d832f0c73c07d2d54c15f6d84f63a4"
---

A JSON state file read through a switch over state values is a downgrade trap when a new state is added: gh-hud's fleet.json now persists state "held" for machines held on a static-IP change, and an older hub's loadPersisted switch (no StateHeld case, no default) leaves the machine at its zero state — pending — so downgrading the hub while a hold is active silently releases it and the rollout applies the change over ssh, the exact harm the hold prevents. Wire-format skew is handled (protobuf unknown enum values fail closed with InvalidArgument; unknown fields are preserved), but the on-disk format has no version marker. When persisting a new state value that gates a safety behavior, either document the do-not-downgrade window in the changelog entry that ships it, or make readers map unrecognized states to the safe default instead of the fall-through one.

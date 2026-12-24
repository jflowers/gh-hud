---
tag: config
author: jay-flowers
category: gotcha
created_at: 2026-12-24T21:35:38Z
identity: config-20261224T213538-jay-flowers
tier: draft
as_of: "gh-hud@622bd23f2e25bbe55672c691970cd3cc2d641cf9"
---

Hand-decoded [dispatch] TOML scalars bypass reflect-based diffStruct and must be compared explicitly in config.Changes; every new entry added to dispatchScalars needs a matching manual comparison or reload notices will silently miss it.

---
tag: testing-conventions
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:53:43Z
identity: testing-conventions-20261223T195343-jay-flowers
tier: draft
as_of: "gh-hud@947b8e9326d785b7998640339a5afc9bb43e9dc6"
---

Populated round-trip pins for proto converters: when ReleasePlanToPB/CutResultToPB (or any PB converter) gains a field, add a TestDispatchRecordKeepsPlacement-style test that fills the field with non-zero values, converts to PB and back, and DeepEquals, explicitly zeroing deliberately-not-sent fields. Zero-valued fixture round-trips leave new mappings deletable with suite green — the repo already lost RunToPB Arm this way, and sha/passed_over/ref/cleanup_error would silently become "".

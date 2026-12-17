---
tag: portability
author: jay-flowers
category: gotcha
created_at: 2026-12-17T17:40:34Z
identity: portability-20261217T174034-jay-flowers
tier: draft
as_of: "gh-hud@4de17e863c15d16f4836adb1aea45329c7e29025"
---

BSD awk (macOS) parses hex literals like 0x7F as "0" concatenated with unset variable "x7F", turning byte-range comparisons into string comparisons and silently breaking UTF-8 validation; use decimal constants for portable awk, and similarly BSD realpath lacks -e — guard with [ -e ] && realpath instead of realpath -e.

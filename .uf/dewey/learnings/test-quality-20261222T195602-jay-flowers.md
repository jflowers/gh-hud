---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-22T19:56:02Z
identity: test-quality-20261222T195602-jay-flowers
tier: draft
as_of: "gh-hud@ea9f3e1b4c54097b91add4e67f300575539f33dd"
---

Table-driven failure tests that assert strings.Contains(detail, want) are blind to items appended after the want fragment: when the want is a prefix of the actual detail, the case still passes while the code wrongly adds names the fixture meant to exclude (e.g., a completed-success run leaking into a "still running" list). When a fixture deliberately includes a should-be-excluded item, make want the complete expected detail string and compare for equality — the exact-match form TestNewPlan_ReadyRelease uses — or add a negative assertion.

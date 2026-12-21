---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-21T01:25:31Z
identity: test-coverage-20261221T012531-jay-flowers
tier: draft
as_of: "gh-hud@cfa63b426fdc884240906274f953ac9bc7179c5a"
---

A struct-mapping contract test — a proto round trip or a JSON view — that leaves fields at their zero values pins nothing for those fields: booleans like RunFailed and strings like Err round-trip as false/"" on both sides, so a mutation deleting their mapping keeps a reflect.DeepEqual green. Set every field to a non-zero value in the fixture and assert the whole struct. In gh-hud PR #608's rewrite, TestFleetPatchStateRoundTrip still left run_failed/rollback_failed/error at zero — precisely the fields the Mac and Android clients branch on (p.error drives the WARN tone and the "Couldn't read" detail) — and the hud_status patchView test asserted 3 of 13 fields with Concerns and Error unasserted, leaving both mappings with mutation holes.

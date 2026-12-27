---
tag: cross-repo-contracts
author: jay-flowers
category: gotcha
created_at: 2026-12-27T20:37:51Z
identity: cross-repo-contracts-20261227T203751-jay-flowers
tier: draft
as_of: "gh-hud@dcd26413002119e2a7debeebf90533013375cadc"
---

Cross-repo hidden markers (e.g., finding marker written by toolkit file_feedback_issue and read by gh-hud dispatch) must carry a versioned schema — exact HTML comment syntax, field names/order, severity enum, reviewer identifiers, file path form, encoding, and validation rules — declared as a sibling contract; without it, parse policy 'absent or malformed means unmarked' fails open, silently bypassing severity/reviewer filters and loop guards in violation of fail-closed (Constitution III).

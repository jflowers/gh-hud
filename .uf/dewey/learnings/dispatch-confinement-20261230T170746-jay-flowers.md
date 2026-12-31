---
tag: dispatch-confinement
author: jay-flowers
category: pattern
created_at: 2026-12-30T17:07:46Z
identity: dispatch-confinement-20261230T170746-jay-flowers
tier: draft
as_of: "gh-hud@a08bad0ac7996faa487134cd76befd9cfd6fa40f"
evidence:
  - "dewey:internal/dispatch/v2policy.go"
  - "dewey:internal/dispatch/v2permission_test.go"
---

When a generated POSIX shell fragment must verify that a merged JSON config still carries a deny rule, use `grep -qF -- <shell-quoted serialized rule>` followed by `|| exit 1` — never a bare substring like `grep -q external_directory`: any permissive rule (e.g. {"action":"external_directory","resource":"/usr/local","effect":"allow"}) contains that substring and spoofs the verification. Fixed-string grep of the exact payload-derived serialized deny-all rule, applied to the skip decision and every written mirror, closes the spoof. Lock it with a regression test that constructs the permissive config and asserts the fragment still fails — and check the fragment text itself for the -F flag, so the test fails if someone reverts to substring matching.

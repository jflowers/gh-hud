---
tag: regression-protection
author: jay-flowers
category: gotcha
created_at: 2026-12-17T18:33:34Z
identity: regression-protection-20261217T183334-jay-flowers
tier: draft
as_of: "gh-hud@3b7cde7c90ef77fdb80b2fda5ca3cf6e09ea3079"
---

After rebasing a fix branch onto a master that independently absorbed the same fix, re-audit the branch's regression guards against the merged tree: guards authored pre-rebase can land as strictly weaker duplicates of guards that arrived through the absorbed master commits, and their doc comments' uniqueness claims go stale. gh-hud PR #460: the post-rebase branch added TestSiblingChurnAwkProgramDecimalOnly (regex \b0[xX][0-9A-Fa-f]+\b, with a comment claiming "only this check catches a hex constant on Linux CI") and a `realpath -e` absence check, on top of master's already-present broader guards in TestSiblingRestoreScriptPortable (`0x`/`0X` substring rejection in the awk program, `realpath -` any-flag rejection in the generated script). Every match of a narrow guard implies a match of the broad one, so the additions brought a second failure message, not new protection — and the narrower regex misses edge cases the substring check catches (bare `0x`, `0xG`, hex-adjacent word characters), so consolidating on the wrong guard would silently weaken coverage. Post-rebase, either fix the comment to acknowledge layered guards or consolidate to the broadest single guard per concern.

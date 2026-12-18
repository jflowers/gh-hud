---
tag: regression-protection
author: jay-flowers
category: gotcha
created_at: 2026-12-18T20:26:32Z
identity: regression-protection-20261218T202632-jay-flowers
tier: draft
as_of: "gh-hud@b38076ee54786bfec70fa64cafc6a5d47a34edb4"
---

Regex guards over embedded, uncompiled program text only cover the syntactic shapes their pattern admits, and a zero-match fatal does not catch partial drift: some checks escaping the pattern while others still match leaves the guard green. gh-hud's siblingchurn awk twin holds prefix comparisons in two shapes — direct `substr(x, 1, N) == "lit"` and assign-then-compare `p = substr(x, 1, N); p == "lit"` — so TestSiblingChurnAwkPrefixLengths (PR #495) validates the first and silently skips the second while its comment claims "every awk prefix check". When guarding embedded-language text: enumerate the comparison shapes actually present (grep the program, don't assume one shape), pin the expected validated-literal inventory so partial drift fails loudly, and keep the guard comment's breadth claim matched to the pattern's true reach.

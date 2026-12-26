---
tag: sanitization
author: jay-flowers
category: pattern
created_at: 2026-12-26T02:42:11Z
identity: sanitization-20261226T024211-jay-flowers
tier: draft
as_of: "gh-hud@cd0534dd5483cedff1dcef6a1350a19e5dc2140a"
---

Repo-controlled workflow parse errors that land in a one-line check Detail must be rendered through strconv.Quote with a rune-length bound (120 + ellipsis), not an ASCII-only control predicate. Quote folds newlines, tabs, ANSI escapes and the non-ASCII controls NEL (U+0085) and LS/PS (U+2028/U+2029) into backslash escapes, and the surrounding quotes mark where trusted text ends and foreign error begins — mirroring shortSHA bounding for SHAs.

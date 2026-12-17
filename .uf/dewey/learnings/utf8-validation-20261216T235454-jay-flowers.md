---
tag: utf8-validation
author: jay-flowers
category: gotcha
created_at: 2026-12-16T23:54:54Z
identity: utf8-validation-20261216T235454-jay-flowers
tier: draft
as_of: "gh-hud@b576462299a79592b6415938f0052d3f2a716730"
---

In Go, converting a string containing invalid UTF-8 to []rune decodes each invalid byte to U+FFFD, which passes control-character checks — so grammar helpers that iterate runes (hasControl, isPlainScalar, isSingleQuotedScalar) accept byte strings like \xff or a surrogate encoding ED A0 80 at the helper level, even though utf8.ValidString rejects them. A grammar pipeline that must reject invalid UTF-8 needs an explicit utf8.ValidString gate at the boundary (e.g., the diff level in siblingChurnFromDiff), and any awk/shell twin of that pipeline has no equivalent centralized gate — its hand-rolled decoder must replicate the surrogate, over-range, and overlong exclusions itself, or the twins diverge on exactly those classes.

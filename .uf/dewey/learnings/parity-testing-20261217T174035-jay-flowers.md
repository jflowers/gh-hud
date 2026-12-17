---
tag: parity-testing
author: jay-flowers
category: pattern
created_at: 2026-12-17T17:40:35Z
identity: parity-testing-20261217T174035-jay-flowers
tier: draft
as_of: "gh-hud@4de17e863c15d16f4836adb1aea45329c7e29025"
---

When a mechanical transliteration rewrites the numeric constants of a generated program (e.g. hex→decimal so BSD awk parses them), two independent nets make it safe: a lexical dialect pin for what the CI platform cannot execute (reject `0x` in embedded awk, reject flag-carrying `realpath` in generated shell — no Linux CI can run BSD awk or BSD realpath), and the twin-parity corpus for transcription errors. The corpus must cover BOTH sides of every rewritten boundary — the rejected side (overlongs, surrogates, over-range, truncations) and the accepted side (U+0800, U+10000, the exact lead/continuation bounds) — plus invalid lead bytes, and each awk function's own decoder copy needs quoted twins of the boundary rows. Without accepted-side rows, a single-constant mis-edit toward the accepted side passes both twins and leaves the shell and Go predicates latently divergent: shell paths would classify as churn what the Go preflight rejects, or vice versa.

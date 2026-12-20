---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-20T22:19:51Z
identity: test-quality-20261220T221951-jay-flowers
tier: draft
as_of: "gh-hud@ad20cfea9f383ba9845f4e109fa1b7ae76bb4be0"
---

sync.Map.LoadOrStore evaluates its value argument on every call, so in a compile-once cache helper the early Load check is the only thing standing between "compiled once" and "compiled every call with the result deduplicated" — and a pointer-identity test cannot tell them apart, because LoadOrStore returns the stored value even when the argument was freshly built. gh-hud's mentionRE cache (the #379 fix) is exactly this shape: dropping the leading mentionREs.Load would reintroduce ~6,100 regexp compiles per refresh while TestMentionRE_CompilesOncePerLogin stays green under its "CompilesOncePerLogin" name. When the load-bearing property is "the expensive constructor does not run on hit", make the miss observable (a counter incremented only on the miss path) or the perf claim is a comment, not a contract.

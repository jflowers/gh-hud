---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T23:16:50Z
identity: test-coverage-20261216T231650-jay-flowers
tier: draft
as_of: "gh-hud@616a46500b726601d96ade4926bd8747ef708d1f"
---

A diff-predicate test corpus built from a fixture generator that always emits full-context, oldStart=1, single-hunk diffs leaves the HEAD-fallback attribution walk dead under test — yet appending to an existing YAML list with 3 or more entries is exactly the production shape that forces the fallback, because git's 3-line context window hides the key line and the walk must continue into committed HEAD content. Any design doc that promises "parameterized tests covering observed diffs" needs at least one fixture per observed shape: oldStart>1 with entry-only context, key-in-HEAD-only variants, and multi-hunk diffs. Without them the feature's flagship scenario can regress to fail-closed refusal with every test green.

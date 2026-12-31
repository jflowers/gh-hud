---
tag: quickstart
author: jay-flowers
category: gotcha
created_at: 2026-12-31T22:58:14Z
identity: quickstart-20261231T225814-jay-flowers
tier: draft
as_of: "gh-hud@d415b751f0242edc130f9845264f942fca4e0c38"
---

Speckit quickstart runbooks that validate via `go test -run <Name>` pin test names at plan time; implementation test names drift, and `-run` is an unanchored regex — a drifted name matches zero tests and `go test` exits 0 with only a "no tests to run" warning, a false validation PASS (prefix matches like `-run TestWrapUpBound` still run TestWrapUpBound_* siblings, which masks partial drift). Before merging a spec's implementation, grep the diff for `+func Test<Name>` for every `-run` command the quickstart carries (gh-hud PR #1159: 4 of 12 quickstart commands silently matched nothing while the scenarios were covered under different names).

---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T20:32:28Z
identity: test-coverage-20261216T203228-jay-flowers
tier: draft
as_of: "gh-hud@0e8996531b0a5cc617867e944fd8b11094a40aed"
---

An exclusion is untested when its only fixture is the degenerate case. A gitignored path is never staged by `git add -A`, so a test whose excluded path is ignored passes with or without the exclusion — deleting the path from the exclusion list leaves the whole suite green. Cover each excluded path at each call site with a fixture where the path is stageable (tracked churn is the operative case): git add -A stages it, the unstage step must actually drop it, and the assertion proves the saved tree keeps the committed baseline. A shared staging construct exercised at one call site does not guard another site's wiring — the sites pass different path lists, and a mutation at the untested site is invisible to the suite.

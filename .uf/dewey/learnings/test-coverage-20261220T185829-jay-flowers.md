---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-20T18:58:29Z
identity: test-coverage-20261220T185829-jay-flowers
tier: draft
as_of: "gh-hud@a71558f62132405c5b2becf84215e0741b81b61e"
---

A compound gate (`Kind == issue && isFsCode(text)`) needs a false-direction case for each leg, or a mutant deleting one leg survives: in gh-hud's TestPostComment, the /ok-to-test PR post pins the KindIssue leg while /fs-code is the only issue command ever posted, so deleting isFsCode from the PostComment gate keeps the suite green while /fs-triage and /fs-retro posts (both `on: both`) start assigning issues to you. The predicate's own table test (TestIsFsCode) pins the function, not its wiring into the gate — a standalone table and a gate-leg negative are two different tests. Wire-level form of the wiring rule in learning/test-coverage-20261214T195248.

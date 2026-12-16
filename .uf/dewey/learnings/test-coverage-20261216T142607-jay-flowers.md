---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:26:07Z
identity: test-coverage-20261216T142607-jay-flowers
tier: draft
as_of: "gh-hud@dea963dbcddfdc3affbfe1bbabbb3a76eacf8424"
---

In gh-hud, a new feature file whose tests cover every pure helper but construct no gh.Client reads as deeply tested while its wire path sits at zero coverage: reviewask.go shipped a 16-case askCandidate matrix and a JSON-fed askPR.texts test, yet fetchReviewAsks (batched GraphQL, askBatch boundary, alias-key mapping, partial-results-with-aggregated-error) and repoRole (REST permission route behind a 1h TTL package-level cache) ran unguarded — a dropped askFields field like commit { oid } keeps the suite green while approvedHead stays false and gh-hud re-asks reviews the author already approved. Tell: the production file imports internal/gh but the test file never calls gh.NewWithRunner. The repo's seams make the fix cheap — NewWithRunner (internal/gh/client.go), the cannedGh exact-argv pinning pattern (internal/gh/client_test.go), and 36 strings.Contains(q, ...) query-text assertion sites in internal/dispatch. Extends learning/test-coverage-20261215T141817-jay-flowers and learning/test-quality-20261215T144011-jay-flowers from 'a stub that ignores the request' to 'no wire test at all'.

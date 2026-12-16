---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-16T13:57:46Z
identity: test-coverage-20261216T135746-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@dea963dbcddfdc3affbfe1bbabbb3a76eacf8424"
---

A feature whose pure helpers get thorough table tests can still ship its wire layer untested when the new code lands in a package with no network-stub precedent: gh-hud's review-ask feature tests askCandidate/mentionsLogin/reviewAskWords/roleAsks with 16-case tables and JSON fixtures, but fetchReviewAsks — the dynamic batched GraphQL query (askFields with commit { oid } and __typename) and the collaborators/permission REST lookup that feed those helpers — has zero coverage, in internal/model, while the repo's established seams (gh.NewWithRunner's cannedGh with argv pinning in internal/gh, 36 strings.Contains(q, ...) query-text sites in internal/dispatch) live one package over. Because both REST and Graphql route through the injectable runFn, the code was testable as written; the failure mode is silent (a dropped query field zeroes the parsed structs and the feature reverts green), the same mode as the query-blind-stub learning but with no stub at all. New wire-reading code should get a NewWithRunner canned test pinning the query text, the REST argv, and the batch boundary, wherever its package lives — check sibling packages for the seam before concluding the layer is untestable.

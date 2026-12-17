---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-17T16:14:29Z
identity: test-coverage-20261217T161429-jay-flowers
tier: draft
as_of: "gh-hud@fb5ec40b5cf13c053acf11f27444106961caba98"
---

In gh-hud's dispatch, a regression test that locks a rule backed by a multi-mechanism detector needs one unmet row per mechanism driven through the tested entry point — the mechanism that produced the reported bug does not cover its siblings. The chore rule's Detail fix (explain.go, replicator#252) got TestExplainSaysAChoreIsAChore with a chore:-title row only, but IsChore marks a PR a chore via the choreTitle regex OR the dewey-distill/ HeadBranch prefix, and real distill PRs carry non-chore titles, so only the branch trigger marks them; autoRules could regress to a title-only check with the whole suite green, because ready_test.go tests IsChore itself, not dispatch's call to it, and CI enforces no coverage threshold. Reviewer tell, extending the symmetric-clone rule (learning/test-coverage-20261216T234332): a rule text enumerating N triggers ("chore: title or distill branch") over a case table with fewer than N unmet rows — and the untested trigger is often the common real-world one.

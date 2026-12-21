---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-21T16:50:19Z
identity: test-quality-20261221T165019-jay-flowers
tier: draft
as_of: "gh-hud@39fce3507344cb9a1fbcd213c040a025d66f93f9"
---

A test's rationale comment is a coverage claim: every scenario it names needs a realizing entry in the fixture or the code under test. In gh-hud PR #553, TestRunStateActive's comment says the map exists so a second release cannot start 'beside one that is only waiting for a runner or an approval', but the enumerated map (and runStateActive's switch) contains no approval state — GitHub workflow runs sit in action_required while an environment approval is pending — so the claimed invariant is unenforced while the comment says it is. The passing test makes the gap harder to see, not easier. Review tell: for each scenario a test comment names, find the fixture/map entry that realizes it; a named scenario with no realizing entry is a finding even when the test is green.

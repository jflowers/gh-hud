---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-16T14:10:19Z
identity: test-quality-20261216T141019-jay-flowers
tier: draft
as_of: "gh-hud@705db4490c533a5e339aeeb273c2cfa8a3dc5cbe"
---

In gh-hud's dispatcher, a diff that widens a round-limit exemption guard from task-agnostic (appReviewsMine) to task-aware (noRoundLimit(task, it)) changes the guard at both call sites (stageOf in coord.go, autoRules in explain.go). A sibling-case test that pins the new task dimension only through a direct predicate call (noRoundLimit(TaskFeedback, …)) cannot see call-site mutations: replacing the guard with !it.InReviewerBoundOrg() keeps the entire suite green — review rows pass in both orgs, the predicate call is unchanged, and pre-existing round-limit tests use my-PR feedback rows that appReviewsMine exempts either way (ReviewAppOrgs and ReviewerBoundOrgs are both ["fullsend-ai"]) — while unbounding ci on someone else's bound-org PR, and feedback there once the org lists diverge. Extension of the isRound sibling-case pattern (learning test-quality-20261215T194711): when a gate predicate gains a dimension its call sites did not previously carry, pin that dimension through each changed call site, not only through the predicate — e.g. a stageOf row whose first pipeline step is a non-review task with an explicit MaxRounds (defaultRounds caps only review and feedback, so ci needs one set), or an autoRules presence check for feedback on someone else's PR in the bound org, which Explain reaches for every KindTasks entry.

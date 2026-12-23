---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:54:58Z
identity: test-coverage-20261223T215458-jay-flowers
tier: draft
as_of: "gh-hud@72bc48ea383514c71bf46fcc075b9c2fdc61bbc7"
---

In gh-hud's internal/dispatch, a same-pass fallback that rewrites the merge action by flag (action = mergeNow; if it.MergeQueue { action = mergeEnqueue }) needs one covering scenario per arm: PR #819's TestApprovedChoreMergesOnSamePass built every scenario from learningsPR(), whose MergeQueue is false, so the enqueue arm was deletion-green while its loss silently degrades same-pass landing into applyMerge's "the base branch requires the merge queue" refusal for every merge-queue repo. The covering scenario must also refuse the mutation the queue path actually arms through — QueueMethod unset arms via enableQueueAutoMergeMutation, not enableAutoMergeMutation — so the stub's clean-status refusal condition must cover both mutations. Extends the branch-enumeration rule (learning/test-coverage-20261223T181927) from status-transition switches to flag-keyed action arms.

---
tag: supervisor-case-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-13T01:24:32Z
identity: supervisor-case-actions-20261213T012432-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "internal/dispatch/supervisor_execute.go"
  - "internal/dispatch/finish.go:777"
  - "internal/dispatch/supervisor_execute_test.go"
  - "specs/001-supervisor-case-actions/tasks.md:T016"
---

In gh-hud's supervisor-case-actions feature, the reinspect action kind routes execImmediate to Dispatcher.Reinspect(ctx, caseID) (finish.go), which matches target ids against dispatch RUN records — a supervisor case id ("shared_failure|owner/repo|check") matches no run record, so a reinspect tap on any freshly opened case always fails with "run not found". That error carries no HTTP status, so classifyGHError sorts it as unmapped and the owner sees the generic retry hint ("didn't get through to GitHub — tap it again to retry") for a stable non-transient condition — the exact misclassification pathology recorded for RerunCheck zero-match. T014's integration test deliberately covers only the three kinds backed by the caseGitHub interface (rerun_workflow, rerun_check, post_comment) with fakeCaseGitHub; a hermetic reinspect tap cannot be tested without a finished run record plus a machine. When the case-scoped reinspect semantics are decided ("re-read the case's PRs" per okResultMessage vs the run-reinspection flow), either wire a case-level backend or answer ErrNotWired honestly, and classify non-transient outcomes before the transport classifier.

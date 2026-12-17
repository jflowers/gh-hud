---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T22:21:48Z
identity: test-coverage-20261216T222148-jay-flowers
tier: draft
as_of: "gh-hud@a1acecfeb9d2f8a442295cb0527c6c5f9058ddf0"
---

In gh-hud's dispatch package, a new fullsend_pr supervisor answer kind needs three tests beyond the answer-parsing table, or its execution path ships at 0% coverage invisibly (CI runs go test -coverprofile but enforces no threshold). (1) A guard table on its apply function mirroring the sibling it copies: postCaseCommand and dispatchForCase share the no-refresh/closed-case/stamp-mismatch/PR-missing guards line-for-line, and TestFullsendCase's stale-stamp assertion (fullsend_cases_test.go:150) is the row-for-row template — TestFullsendCase's answerWords/note rendering assertions extend to the new proposalNote and fullsendCaseStage branches. (2) A pass-level drive through runFullsendCase or AutoDispatch with the fakeSupervisor stub (supervisedDispatcher pattern) answering the new kind, so the apply-vs-pend wiring is what the test exercises, not a hand-fed decision. (3) An assertion that dec.Kind (not just dec.Command) is the expected DecisionKind, since every downstream consumer switches on Kind and a parsing table without a kind column passes while misrouting.

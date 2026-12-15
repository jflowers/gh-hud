---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-15T19:32:27Z
identity: test-coverage-20261215T193227-jay-flowers
tier: draft
as_of: "gh-hud@a55bac73b1e3e0297b5ee12b243ecfd92c28e490"
---

In gh-hud's dispatch package, a table-driven agreement matrix like TestTaskRulesAgreeWithMenuTasks doubles as the coverage list for the function under test. When a rewrite of that function's branches is paired with a matrix redesign, replacing states — here dropping the {Review "", Thread: 1, ThreadOpen: 0} feedback state in favor of changes-requested-flavored states — silently unexecutes a rewritten fallback branch (feedbackWords' threads-answered-without-changes-requested case in internal/dispatch/explain.go). Extend the matrix (or the dedicated string test) with a state for every new branch, and assert each branch's user-facing Detail string, not just rule/Met agreement; CI runs go test -coverprofile but enforces no coverage threshold, so an unexecuted branch stays green and invisible.

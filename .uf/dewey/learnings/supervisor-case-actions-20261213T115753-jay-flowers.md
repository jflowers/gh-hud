---
tag: supervisor-case-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-13T11:57:53Z
identity: supervisor-case-actions-20261213T115753-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - ".uf/artifacts/dispatch/fbfca023-bd01-4034-b6ec-9b4caa3f1f61.json"
  - "dewey:internal/dispatch/supervisor_execute_test.go"
  - "dewey:internal/dispatch/supervisor_execute.go"
---

In #322's tap-flow tests (gh-hud), the header note explaining why the reinspect kind couldn't be covered hermetically ("needs a finished run record a freshly opened case can't offer", internal/dispatch/supervisor_execute_test.go:11-15) silently widened from the happy path to the whole arm — leaving the kind's only reachable behavior unpinned. The arm passes a case id to Dispatcher.Reinspect, which matches run records by run id, so every tap ends "run not found", rewrapped by the unmapped-error class as a transient "didn't get through to GitHub — tap it again to retry" — advice that can never succeed. Pattern: whenever a test suite documents why a scenario can't be tested, the note must name its exact scope, and the reachable behavior must still be pinned — a can't-test-the-success rationale never covers the failure path, and when the seam is wrong the failure path is the only path shipped. Write the test that pins what the code does today; it either locks the contract or catches the dead end.

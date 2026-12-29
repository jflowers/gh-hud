---
tag: supervisor-backend
author: jay-flowers
category: reference
created_at: 2026-12-29T08:27:14Z
identity: supervisor-backend-20261229T082714-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
evidence:
  - "internal/dispatch/supervisor_run.go"
  - "internal/dispatch/supervisor_claude_fail.go"
  - "internal/dispatch/epics.go"
  - "internal/dispatch/findings.go"
  - "internal/dispatch/epic_report.go"
  - "internal/hub/hub.go"
  - "internal/hub/alerts.go"
---

In gh-hud's internal/dispatch, any supervisor run failure for the item kinds (epic, piece, finding) must be routed through waitSupervisorItemLocked in supervisor_run.go — never only the case wait. The path is: a failed Claude run returns a typed *claudeFail from supervisor_claude_fail.go; waitSupervisorItemLocked records a supItemWait episode (keyed on the run) with the sanitized reason and FR-007's clamped rate-limit retry (one retry after reset, 1m-1h plus jitter, two retries then owner); SupervisorWaits() at supervisor_run.go:451 synthesizes CaseSupervisorWait cases for the hub; the hub appends them to the alert pass (hub.go ~1053) where Alerter.RunnerUnavailable dedups hourly on (item, kind, code). Call sites today: planEpic in epics.go (~482), reviewPiece in epic_report.go (~258), readFinding in findings.go (~420). Future workers adding a supervisor kind must wire all three legs (wait, alert feed, README's failure-wait contract paragraph naming the kind) or the council will flag the kind as invisible when its backend fails.

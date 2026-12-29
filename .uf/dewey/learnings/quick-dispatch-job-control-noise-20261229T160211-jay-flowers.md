---
tag: quick-dispatch-job-control-noise
author: jay-flowers
category: gotcha
created_at: 2026-12-29T16:02:11Z
identity: quick-dispatch-job-control-noise-20261229T160211-jay-flowers
tier: draft
as_of: "gh-hud@34d68fa0d75a0551be7651de65e0c516a7b92b26"
evidence:
  - "session:ses_d3d995f70ffeTFHOsshfsByrxL"
  - "internal/dispatch/procgroup.go"
---

uf_delegate_command for /uf.unleash implement can hit its 600s wall-clock timeout after the child has already finished and verified the work (observed 2026-12-29 on quick/dispatch-job-control-noise): the failure reports retryable with child_active true, but re-delegating would redo completed work. Recovery that worked: read git status/diff to see the change on the tree, confirm the child's completion through its session record (db_read_session on the reported session id), re-run the focused tests directly on the tree, then manually record the implement checkpoint with the recovery context and the child's evidence. Check the child's actual artifacts before re-dispatching any wall-clock timeout from a long implement delegation.

---
tag: quick-dispatch-job-control-noise
author: jay-flowers
category: pattern
created_at: 2026-12-29T16:02:08Z
identity: quick-dispatch-job-control-noise-20261229T160208-jay-flowers
tier: draft
as_of: "gh-hud@34d68fa0d75a0551be7651de65e0c516a7b92b26"
evidence:
  - "internal/dispatch/procgroup.go"
  - "internal/dispatch/lean_logs_test.go"
  - "gh-hud#1085"
---

Silencing a bash wrapper's own job-control noise without touching job stderr: internal/dispatch's remoteWrapper enables `set -m` so each remote script runs in its own process group (so cancelling kills the group), but with job control on, bash may print job notices (e.g. `[1]-  Exit 1  bash -lc "$1" < /dev/null`) on the wrapper's own stderr, and lean's streamScript folds all captured stderr into the returned error — so the notice leaks into remote command errors. The fix that preserves both goals: after both background jobs (the script and the stdin-watcher) have started, run `exec 2>/dev/null` in the wrapper. The wrapper's fd 2 is redirected for the rest of the wrapper's life, while the already-started jobs keep their original stderr fds, so a failing command's real stderr still reaches the error and process-group semantics are untouched. Distinguishing the wrapper's stderr from the jobs' stderr is the whole trick — silencing before the jobs start would swallow their stderr too.

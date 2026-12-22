---
topic: process-management
tier: draft
compiled_at: 2026-12-22T18:45:30Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - process-management-20261220T025349-jay-flowers
  - process-management-20261221T130255-jay-flowers
  - process-management-20261221T130256-jay-flowers
  - process-management-20261221T135439-jay-flowers
---

# process-management

## Cleanup on timeout

In gh-hud, the dispatch Runner handles a context timeout by sending `SIGTERM` to the process group, then `SIGKILL` after `groupKillGrace`; this behavior is implemented by `inGroup` and `remoteWrapper` in `internal/dispatch/procgroup.go`. [process-management-20261220T025349-jay-flowers]
Bash skips `EXIT` traps on unhandled `SIGTERM`, and `SIGKILL` gives the script no chance to clean up. [process-management-20261220T025349-jay-flowers]
As a result, the fleet-ansible bootstrap in `internal/fleet/ansible.go` leaks its `mktemp -d` export directory on timed-out runs. [process-management-20261220T025349-jay-flowers]
For cleanup on graceful termination, trap `TERM` and `INT` as well as `EXIT`; if cleanup must happen even after `SIGKILL`, make the process that enforces the timeout responsible for it. [process-management-20261220T025349-jay-flowers]

## Enforcing hard runtime limits

A detached wrapper that traps `SIGTERM` and waits for its child can outlive the signal by design, so a TERM-only runtime cap depends on the child cooperating. [process-management-20261221T130255-jay-flowers]
Enforce the cap by sending `SIGTERM` to the process group, waiting for a bounded grace period, and then sending `SIGKILL` if the group is still running. [process-management-20261221T130255-jay-flowers, process-management-20261221T135439-jay-flowers]
The dewey reindex script follows this pattern for detached runs, using the recorded process group and a 10-second grace period. [process-management-20261221T130255-jay-flowers]

In contrast, `reapLeanLocked` in `lean.go` sends `SIGTERM` on every pass after a run exceeds `leanMaxRun` but never escalates, allowing a TERM-immune agent to hold its checkout and dispatch slot indefinitely while the record still shows it as running. [process-management-20261221T135439-jay-flowers]
The “stopped after 4h” verdict from `readLean` is only produced when the run finishes, so it never appears while that process remains alive. [process-management-20261221T135439-jay-flowers]
Use the `reindexKillGrace` pattern for lean runs: define a default grace period, make it injectable through an `Option`, and test the escalation through the production reap entry point. [process-management-20261221T135439-jay-flowers]

## Persisted process identity after restart

After a hard restart rather than an exec-style in-place restart, `kill(pid,0)` can tell you that the recorded PID exists, but not that it still belongs to the original child. [process-management-20261221T130256-jay-flowers]
A zombie retains its PID, so in this failure path the risk begins only after init reaps the reparented child and the PID is reused. [process-management-20261221T130256-jay-flowers]
A reused PID can keep the run record unfinished indefinitely and cause past-deadline logic to send `SIGTERM` to an unrelated process group on every pass. [process-management-20261221T130256-jay-flowers]
Verify process identity, such as by checking its start time or name, before trusting a stored PID, or bound the window in which automatic kill logic can act on it. [process-management-20261221T130256-jay-flowers]

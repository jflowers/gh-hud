---
topic: process-management
tier: draft
compiled_at: 2026-12-29T15:51:51Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - process-management-20261220T025349-jay-flowers
  - process-management-20261221T130255-jay-flowers
  - process-management-20261221T130256-jay-flowers
  - process-management-20261221T135439-jay-flowers
  - dispatch-20261228T184900-jay-flowers
  - dispatch-efficiency-20261223T192156-jay-flowers
  - dispatch-outcome-20261223T192155-jay-flowers
  - operability-20261221T124717-jay-flowers
  - resilience-20261221T134614-jay-flowers
  - test-hermeticity-20261222T225155-jay-flowers
  - uf-unleash-20261226T212820-jay-flowers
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

For local lean runs, both `CancelRun` and the `lean_max_run` cap now lead to escalation from `SIGTERM` to `SIGKILL` after the 15-second `leanKillGrace` if the run is still alive, including when the wrapper ignores TERM with `trap '' TERM`. [dispatch-20261228T184900-jay-flowers]
The “stopped after 4h” verdict from `readLean` is only produced when the run finishes, so it never appears while that process remains alive. [process-management-20261221T135439-jay-flowers]
Use the `reindexKillGrace` pattern for lean runs: define a default grace period, make it injectable through an `Option`, and test the escalation through the production reap entry point. [process-management-20261221T135439-jay-flowers]

The cancellation path in `cancelRun` records the `leanTermed` timestamp through `noteLeanTermLocked`, and the reaper uses `leanLocalStopLocked` and `leanStopLocked` to track local stops and send `SIGKILL` once grace expires. [dispatch-20261228T184900-jay-flowers]
After a hub restart, the grace period for a run that still needs stopping is measured from the reaper’s first pass. [dispatch-20261228T184900-jay-flowers]

## Persisted process identity after restart

After a hard restart rather than an exec-style in-place restart, `kill(pid,0)` can tell you that the recorded PID exists, but not that it still belongs to the original child. [process-management-20261221T130256-jay-flowers]
A zombie retains its PID, so in this failure path the risk begins only after init reaps the reparented child and the PID is reused. [process-management-20261221T130256-jay-flowers]
A reused PID can keep the run record unfinished indefinitely and cause past-deadline logic to send `SIGTERM` to an unrelated process group on every pass. [process-management-20261221T130256-jay-flowers]
Verify process identity, such as by checking its start time or name, before trusting a stored PID, or bound the window in which automatic kill logic can act on it. [process-management-20261221T130256-jay-flowers]

## Testing process-group safeguards

Test fixed-window resource guards with a time-shifted fixture such as `StartedAt = now-5h` and a live child process group created with `ForkExec` and `Setpgid`, then assert that the guard delivers `SIGTERM`. [resilience-20261221T134614-jay-flowers]
Without that assertion, deleting the guard can leave the suite green even though overdue runs can starve dispatch slots and checkouts. [resilience-20261221T134614-jay-flowers]
Lean escalation regression tests use a TERM-immune fake `claude` with `trap '' TERM`, synchronize through a FIFO, and advance time through a `now` seam rather than sleeping. [dispatch-20261228T184900-jay-flowers]
The end-to-end integration tests also synchronize through FIFOs and are guarded by `testing.Short()`. [dispatch-20261228T184900-jay-flowers]

Avoid fixed numeric process-group IDs in liveness tests: `TestProbe_Gone` in `internal/lean` can mistake an unrelated live group for its fixture when `kill -0 -"$pg"` probes PGID 999999, since Linux PID ranges can reach 4194304. [test-hermeticity-20261222T225155-jay-flowers]
Instead, spawn a child with `syscall.SysProcAttr{Setpgid: true}`, wait for it to exit and be reaped, and probe the group ID derived from that child. [test-hermeticity-20261222T225155-jay-flowers]

## Dispatch finalization budgets and cancelled outcomes

In gh-hud, `finishRecord` gives the `readOutcome` subagent walks and after-run inspection one shared 2-minute context. [dispatch-efficiency-20261223T192156-jay-flowers]
`subagentQuestions` (cap 12) and `readUsage` (cap 50) traverse the subagent tree independently, exporting foreground subagents twice during finalization. [dispatch-efficiency-20261223T192156-jay-flowers]
Each step launches a full `opencode export` subprocess that can produce megabytes of output and, remotely, incurs SSH and temporary-file overhead. [dispatch-efficiency-20261223T192156-jay-flowers]
When adding a sequential export walk, reuse the exported session text or give the walk its own bounded sub-context; otherwise deep remote trees can exhaust the budget before `d.inspect`, leaving the branch unreturned, recording `InspectError`, and requiring `Reinspect`. [dispatch-efficiency-20261223T192156-jay-flowers]

For cancelled runs, `finishRecord` replaces the result of `readOutcome` with a fresh outcome from `cancelOutcome(o, moot)` in `cancel.go`, preserving only code, reason, and summary. [dispatch-outcome-20261223T192155-jay-flowers]
In PR #770, the walk that populated `o.usage` could spend part of the shared 2-minute budget on up to 49 subagent `opencode export` calls before its result was discarded. [dispatch-outcome-20261223T192155-jay-flowers]
Cancelled runs have `ExitCode` set, so the reread path never backfills the discarded data. [dispatch-outcome-20261223T192155-jay-flowers]
Attach run-lifetime fields after the cancellation branch, or extend `cancelOutcome` to carry them. [dispatch-outcome-20261223T192155-jay-flowers]

## Deadlines for detached operations

In gh-hud, `CutRelease` uses `context.WithoutCancel` and its own 2-minute budget so the release can proceed even if the client goes away. [operability-20261221T124717-jay-flowers]
If an operator spends the caller’s 5-minute budget at the y/N prompt, the CLI can report `context deadline exceeded` and exit 1 even though the release dispatches. [operability-20261221T124717-jay-flowers]
Start the operation’s deadline after the operator answers, and if the client times out on a detached operation, say it may still be running and tell the operator where to check its status. [operability-20261221T124717-jay-flowers]
A helper such as `withDeadline(ctx, d)` that defers to an existing deadline can silently bypass documented per-RPC caps when the prompt and RPCs all share one parent deadline. [operability-20261221T124717-jay-flowers]

## Scoping delegated implementation work

In gh-hud’s `opsx/lean-verify-process-identity` task 1.2, asking one child session to plan the `proc.go`, `proc_linux.go`, and `proc_darwin.go` helper cluster failed in all three attempts with retryable `child_empty_response` and finish reason `length`. [uf-unleash-20261226T212820-jay-flowers]
The follow-up delegations under the `uf_delegate_command` Go pack succeeded on the first try by assigning one function cluster per child, specifying exact signatures up front, and limiting reads to named file ranges. [uf-unleash-20261226T212820-jay-flowers]
The successful prompts also ruled out wholesale `openspec/` reads and use of ripwire or dewey, and capped the final report at about 120 words. [uf-unleash-20261226T212820-jay-flowers]

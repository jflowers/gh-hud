# Spec Delta

## Requirement Numbering

- `dispatch-queue-observability-FR-001` …
  `dispatch-queue-observability-FR-006` are allocated by this
  change.
- `dispatch-queue-observability-FR-007` …
  `dispatch-queue-observability-FR-010` are reserved for future
  requirements of this capability.
- Sibling capabilities: none yet in `openspec/specs/` (only
  `.gitkeep`); this delta touches no sibling.

## Purpose

The hub makes refresh completeness and the skip state of queued
items that are absent from the latest refresh visible in the
operational log, edge-triggered once per transition with cause
when the hub knows it, so an owner can explain a silent gap.

## ADDED Requirements

### Requirement: Hub logs failed refresh sections

`dispatch-queue-observability-FR-001`

When a refresh completes with one or more `FetchResult.Errors`,
the hub MUST log each section that starts failing, or fails for
a new reason, once via its `Logf` seam, naming the section and
its error. It MUST NOT repeat the line on later refreshes while
the reason holds; a different request ID or time of day in the
error is not a new reason. When a failing section reports
without an error, the hub MUST log once that it is no longer
failing. A failed `user` lookup stops the refresh before the
other sections run, so it MUST NOT count as their recovery. Nor
does a refresh that skipped a check because it had nothing to ask
about (`FetchResult.Skipped`: `notification-states`,
`base-checks`). Section names and error text are external data:
each log line MUST be single-line, with control characters
and line breaks replaced by spaces (the hub's
existing `logSafe` pattern) before the text reaches the log,
and any external text longer than a fixed cap (512 bytes) MUST
be truncated with a visible marker so one huge error cannot
flood the log.

#### Scenario: One section fails

- **GIVEN** a fetch result whose `Errors` holds
  `assigned-prs: rate limited`
- **WHEN** `Hub.fetch` publishes that result
- **THEN** the hub log contains one line naming
  `assigned-prs` and `rate limited`

#### Scenario: All sections succeed

- **GIVEN** a fetch result with empty `Errors`, and no section
  failing before it
- **WHEN** `Hub.fetch` publishes it
- **THEN** no section-failure log line is emitted for that fetch

#### Scenario: A failure that lasts, then ends

- **GIVEN** two fetches in a row whose `Errors` hold
  `my-prs: rate limited`, then one with empty `Errors`
- **WHEN** `Hub.fetch` publishes all three
- **THEN** the log holds one line for the failure and one saying
  `my-prs` is no longer failing

#### Scenario: A failing check is skipped

- **GIVEN** a fetch whose `Errors` hold `base-checks: rate limited`,
  then one that skipped `base-checks`
- **WHEN** `Hub.fetch` publishes both
- **THEN** the log does not say `base-checks` is no longer failing

#### Scenario: Two failures in one fetch

- **GIVEN** a fetch result with `user` and `my-prs` errors
- **WHEN** `Hub.fetch` publishes it
- **THEN** the log names both sections exactly once each

#### Scenario: Error text containing a line break

- **GIVEN** a fetch result whose `Errors` holds an `assigned-prs`
  error whose text contains a `\n` line break
- **WHEN** `Hub.fetch` publishes that result
- **THEN** the log holds exactly one line for it, the break
  replaced by a space — not two forged lines

### Requirement: Hub logs cut-short sections

`dispatch-queue-observability-FR-002`

When a refresh completes with one or more `FetchResult.CutShort`
entries, the hub MUST log each section that starts being cut
short once via `Logf`, naming section, shown count and total. It
MUST NOT log again while the section stays cut short, even when
the counts move, and MUST log once when it no longer is. A
refresh in which the section or the `user` lookup failed MUST
NOT count as that. Section names MUST be
sanitized to a single line as FR-001 requires.

#### Scenario: Queue sweep cut short

- **GIVEN** a fetch result whose `CutShort` holds
  `queue-sweep 50/87`
- **WHEN** `Hub.fetch` publishes it
- **THEN** the log contains one line with `queue-sweep`,
  `50` and `87`

#### Scenario: Nothing cut short

- **GIVEN** a fetch result with empty `CutShort`, and no section
  cut short before it
- **WHEN** `Hub.fetch` publishes it
- **THEN** no cut-short log line is emitted

### Requirement: Queued item missing is logged once

`dispatch-queue-observability-FR-003`

When an auto pass finds a queued entry (`QueueEntry`) whose ref
has no matching `PlanRow.Missing == true`, the dispatcher MUST
log once on the transition into missing
`queued <task> <ref> missing: not in the latest refresh` and
MUST NOT log again on subsequent passes while the condition
holds, including when the refresh cause is present (cause goes
in the same line per FR-005). The `<task>` and `<ref>` text
MUST be sanitized to a single line as FR-001 requires —
defense in depth beyond the validated-key invariant.

#### Scenario: First pass without the item

- **GIVEN** a queue holding `review acme/app#761`
- **WHEN** the first auto pass runs with no item for that ref
- **THEN** the log contains exactly one line with
  `queued review acme/app#761 missing`

#### Scenario: Second pass still missing

- **GIVEN** the queue still holds `review acme/app#761` already
  logged as missing
- **WHEN** the next auto pass runs again with no item for it
- **THEN** no new missing line is emitted for that entry

#### Scenario: Two queued entries, one missing

- **GIVEN** a queue with `review acme/app#1` and
  `issue acme/app#2` where only #2 is absent from the refresh
- **WHEN** an auto pass runs
- **THEN** exactly one missing line appears for `acme/app#2`
  and none for `acme/app#1`

### Requirement: Return and removal are logged once

`dispatch-queue-observability-FR-004`

When a previously missing queued entry ceases to be missing, the
dispatcher MUST log once: if the entry's ref reappears in the
refresh (`Missing` becomes false) it MUST log
`queued <task> <ref> back in refresh`; if the entry leaves the
queue by any path (`Unqueue`, `queueStarted`, expiry, hand
start) it MUST log once that the queued item is no longer
queued. While an entry is not missing, no return/removal line
MUST be emitted. The `<task>` and `<ref>` text in these lines
MUST be sanitized to a single line as FR-001 requires.

#### Scenario: Missing item comes back

- **GIVEN** `review acme/app#761` was logged as missing on
  the prior pass
- **WHEN** the next auto pass includes an item for that ref
- **THEN** the log contains exactly one line with
  `queued review acme/app#761 back in refresh`

#### Scenario: Missing entry unqueued

- **GIVEN** `review acme/app#761` was logged as missing
- **WHEN** the owner calls `Unqueue` for that task and ref
- **THEN** the log contains one line stating the queued item
  left the queue

#### Scenario: Item never missing stays silent

- **GIVEN** a queue entry never logged as missing
- **WHEN** its ref returns or it is unqueued
- **THEN** no "back in refresh" line is emitted

### Requirement: Cause is appended when known

`dispatch-queue-observability-FR-005`

When the hub's last fetch had non-empty `Errors` or `CutShort`
at the time a queued entry transitions into missing, the
missing log line for that entry MUST append the refresh cause
derived from that fetch (section names for errors and
shown/total for cut short), e.g.
` (refresh: assigned-prs failed, queue-sweep cut short 50/87)`;
the suffix MUST begin with `refresh:` so it reads as the last
fetch's correlational context at transition time, never as a
per-item causal proof, and its section names and error text
MUST be sanitized to a single line as FR-001 requires. When the
last fetch had neither, the line MUST carry no cause suffix and
MUST NOT invent one.

#### Scenario: Missing with known rate limit

- **GIVEN** the last fetch had `Errors: assigned-prs rate
  limited` and `CutShort: queue-sweep 50/87`
- **WHEN** `review acme/app#761` transitions into missing
- **THEN** its missing line ends with
  `(refresh: assigned-prs failed, queue-sweep cut short 50/87)`

#### Scenario: Missing with no cause on record

- **GIVEN** the last fetch had empty `Errors` and `CutShort`
- **WHEN** `review acme/app#761` transitions into missing
- **THEN** its missing line is exactly
  `queued review acme/app#761 missing: not in the latest refresh`
  with no parenthesised suffix

### Requirement: Diagnostics state is concurrency-safe and logging never blocks

`dispatch-queue-observability-FR-006`

The refresh-diagnostics handoff (`RecordRefreshDiagnostics` and
the state it stores) and the edge-triggered missing/return/removal
state MUST be safe for concurrent use: every read and write of the
stored diagnostics and of the missing-logged state is guarded by
the dispatcher's mutex, and the setter MUST store a defensive copy
of the slices it receives. The new log lines are best-effort: a
logging failure MUST NOT block or fail the fetch, the snapshot
publish, or the auto pass — and the mutex MUST NOT be held
while the logger is called: copy the state a log line needs
under the mutex, release the mutex, then log.

#### Scenario: Fetch and auto pass overlap

- **GIVEN** a hub whose fetch loop and auto pass can overlap
- **WHEN** `RecordRefreshDiagnostics` stores a fetch's diagnostics
  while `AutoDispatch` reads them
- **THEN** the auto pass sees either the previous or the new
  diagnostics as one consistent snapshot, and the suite reports
  no data race under `-race`

## MODIFIED Requirements

None. This is the first delta for this capability.

## REMOVED Requirements

None.

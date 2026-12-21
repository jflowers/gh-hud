# Spec Delta

## Requirement Numbering

- `fleet-patch-state-FR-001` … `fleet-patch-state-FR-005` are
  allocated by this change.
- `fleet-patch-state-FR-006` … `fleet-patch-state-FR-010` are
  reserved for future requirements.
- Sibling capabilities: fleet-rollout and mcp-tools are untracked;
  this delta touches neither.

## Purpose

The hub tracks each machine's patch state — pending and security
update counts, reboot needs, macOS updates, held-back packages, the
last patch run — on a cadence of its own, and surfaces it wherever
the fleet shows up. This delta records what the shipped behavior
promises, layer by layer.

## ADDED Requirements

### Requirement: Patch metrics are read on their own cadence

`fleet-patch-state-FR-001`

The hub MUST read each machine's patch metrics independently of
polls and rollouts, on a cadence of its own, one read pass at a
time.

#### Scenario: Run reads without a rollout

- **GIVEN** a hub whose machine serves worker metrics on its exporter
- **WHEN** Run starts and its patch cadence fires
- **THEN** the machine's snapshot carries the parsed counts, without any poll or rollout having to happen first

### Requirement: A failed first read is unknown, not healthy

`fleet-patch-state-FR-002`

Until a read succeeds for a machine, a failed read MUST leave the
counts unknown (-1), record why it failed, and list an unread
concern; the summary MUST say why the state is unread rather than
render zero updates.

#### Scenario: The exporter is down before the first read

- **GIVEN** a machine whose metrics have never been read successfully
- **WHEN** a read fails
- **THEN** its counts are -1, its summary reads "unread: <reason>", and its unread concern is listed for hud_attention

### Requirement: A failed later read keeps the last good one

`fleet-patch-state-FR-003`

A read that fails after one succeeded MUST keep the counts from the
last good read, stamp Read with the failed attempt, and append the
unread reason to the summary alongside the rest of it.

#### Scenario: The exporter dies after a good read

- **GIVEN** a machine whose metrics were read successfully
- **WHEN** a later read fails
- **THEN** its counts are unchanged, its summary keeps its parts and appends " · unread: <reason>", and its concerns list the unread note

### Requirement: Threshold concerns run on first-seen clocks

`fleet-patch-state-FR-004`

A condition — security updates, reboot, macOS updates, held
packages — MUST become a concern only once it has held past its
rule's duration, MUST keep its clock across hub restarts, and MUST
clear when the condition clears.

#### Scenario: Held packages age past seven days

- **GIVEN** a machine holding two package versions back by a rollback
- **WHEN** the condition has held seven days
- **THEN** it lists "2 package versions held back by a rollback for 7 days" — and lists nothing a minute earlier
- **WHEN** the machine releases the hold and is read again
- **THEN** the concern is gone and its clock is cleared

### Requirement: The patch state travels to every surface

`fleet-patch-state-FR-005`

The patch state and its summary MUST reach the fleet view (patch
row, styled by whether there are concerns, truncated at the column
bound), the rollout view over MCP and the CLI, and the wire (nil
only before the first read attempt).

#### Scenario: A machine past its reboot threshold in the fleet view

- **GIVEN** a fleet snapshot where a machine has a patch summary and a reboot concern
- **WHEN** the fleet view renders
- **THEN** the machine's patch row appears with summary and concern joined by " — " in the bad style, truncated at the 86-column bound

#### Scenario: A patch state crosses the wire

- **GIVEN** a machine status whose patch Read is zero
- **WHEN** the snapshot crosses the proto wire
- **THEN** that machine's patch field is nil — a machine never read stays unset — while everything else round-trips with its summary and concerns

## MODIFIED Requirements

None — this is the first spec delta for the capability.

## REMOVED Requirements

None.

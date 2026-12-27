# Spec Delta

## ADDED Requirements

### Requirement: A machine drains only for what reaches it

`fleet-smart-drain-FR-001`

When the changed paths of a readable range don't clear it, the hub MUST ask
the machine what would change there, and MUST drain it only if that holds
more than drain-free changes.

#### Scenario: A range that changes only pins there

- **GIVEN** a machine with live agents, and a range that also changes docs and another host's script
- **WHEN** its plan lists only the mise config and the script that installs it
- **THEN** it applies undrained (TestPlans_OnlyTheMachineItReachesDrains, TestDrainReason_AsksTheMachine)

### Requirement: An unknown drains

`fleet-smart-drain-FR-002`

A plan that fails, times out, names another range or loses a line MUST
count as a reason to drain. A machine whose fleet-apply has no `--plan`
MUST NOT be asked.

#### Scenario: A plan cut short

- **GIVEN** a plan whose verdict counts one change and lists none
- **WHEN** the hub reads it
- **THEN** the machine drains (TestParsePlan, TestDrainReason_AsksTheMachine)

### Requirement: Ansible runs where it has something to do

`fleet-smart-drain-FR-003`

For a readable range that changes `ansible/`, the hub MUST skip
fleet-ansible on a machine the target's planner answers `none` for, and MUST
run it on any other answer or none.

#### Scenario: A gateway playbook

- **GIVEN** a range that changes only `ansible/pfsense.yml` under `ansible/`
- **WHEN** the planner answers `none` for a worker
- **THEN** the worker neither runs fleet-ansible nor drains for it (TestAnsibleReason_NarrowedToTheMachine, TestAnsiblePlanBootstrap)

### Requirement: A waiting machine doesn't hold the rest

`fleet-smart-drain-FR-004`

While a machine waits for its agents, the hub MUST roll out, one at a time,
the later machines that are idle or need no drain. It MUST NOT do so before
some machine has the target, for the hub itself, or past a failed machine.
A busy machine behind the waiting one MUST stay in placement.

#### Scenario: One busy, one idle

- **GIVEN** the canary has the target, the next machine is busy, and one after it is idle
- **WHEN** the rollout steps
- **THEN** the idle one applies, the busy one keeps waiting, and the hub stays pending (TestRollAhead_*)

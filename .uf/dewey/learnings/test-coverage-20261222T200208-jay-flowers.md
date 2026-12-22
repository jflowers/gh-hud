---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-22T20:02:08Z
identity: test-coverage-20261222T200208-jay-flowers
tier: draft
as_of: "gh-hud@8c9de0e9481fdfc6ec16945ee4cd54e6b942ee3e"
---

In gh-hud's internal/dispatch, Dispatcher.DispatchIn(ctx, task, it, machine, checkout, auto) goes straight to dispatchCore and never runs dispatchWith's candidate loop, so a feature whose wiring lives in machineView fields (cachedViewBase → candidates → machineBlock/noPlacement) is invisible to every DispatchIn-driven test: tests can hand-build the view (helper-tested) or hit dispatchCore's own config gates, and deleting the cachedViewBase wiring keeps the suite green while Dispatch placement and menu explanations silently revert. A feature adding machineView wiring needs at least one d.Dispatch-driven test (or a noPlacement/MenuChoice assertion through a real buildState) that fails when the field stops being populated — the errNoTarget refusal text naming the PR and machine is the established seam (learning/test-coverage-20261217T012323). The feat/lean-remote branch exemplifies the gap: TestLean_PlacedOnItsMachines sets v.agents manually and all TestLeanRemote_* tests use DispatchIn, so the agents wiring in cachedViewBase (dispatch.go) is unguarded; the fix is one Dispatch test on the remoteLean harness asserting the record lands on the configured worker.

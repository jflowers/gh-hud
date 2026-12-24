---
tag: fleet-rollout
author: jay-flowers
category: pattern
created_at: 2026-12-24T20:51:34Z
identity: fleet-rollout-20261224T205134-jay-flowers
tier: draft
as_of: "gh-hud@ee84ca0495d832f0c73c07d2d54c15f6d84f63a4"
---

When a human-in-the-loop hold gains a confirmation arm on one surface, every sibling surface composing the same controls re-conflates the release unless audited: gh-hud's static-IP hold got a double-press arm in the TUI (first r retries failures and names the held machines, second r releases), but `gh-hud rollout retry` and the MCP hud_rollout_control action still run both jobs in one call, with a success message naming only the failure-retry half — so a habitual retry, or an agent that the hub's agent token lets drive fleet rollouts, can release a hold nobody confirmed and never learn it did. Rule: when a control gains a confirmation arm on surface A, enumerate every other surface (CLI, MCP, scripts) that composes the same actions, and make each surface's output name every state change it performed — a command that mutates two things and reports one is an operational lie.

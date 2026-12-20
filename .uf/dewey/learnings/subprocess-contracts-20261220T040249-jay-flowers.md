---
tag: subprocess-contracts
author: jay-flowers
category: pattern
created_at: 2026-12-20T04:02:49Z
identity: subprocess-contracts-20261220T040249-jay-flowers
tier: draft
as_of: "gh-hud@13ce5fdcdc3b5303faacf7d5022d71b3cf10ef9b"
---

A coordinator that shells out to a user-owned script during a rollout must treat the script's last-line verdict, its exit code, and the coordinator's own exec error as three independent failure channels and fail the step on any one of them. gh-hud's fleet-ansible (PR #530) pins this: a FAIL verdict with exit 0, a traceback with no verdict line, and an ssh reset arriving after an ok verdict printed all fail the machine and pause the rollout before the apply. Two more contract points proved load-bearing: validate coordinator-supplied git refs before they reach a bash -c script (a target that is not a full 40-hex SHA parses as a git option or ref), and make the timeout wrap name its bound ("fleet-ansible timed out after 3h: …") so an operator can tell an enforced kill from an organic failure.

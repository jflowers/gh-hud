---
tag: shell-portability
author: jay-flowers
category: gotcha
created_at: 2026-12-22T21:58:07Z
identity: shell-portability-20261222T215807-jay-flowers
tier: draft
as_of: "gh-hud@c8529539281709c6cbc787183e8fb54882b61f06"
---

A shell script that will run under a worker's /bin/sh must avoid `kill -- -PGID`: dash's kill builtin rejects the `--` separator while `kill -0 -"$pg"` and `kill -TERM -"$pg"` work everywhere. gh-hud's lean remote code (PR #700) locks this two ways: TestProbeScript_KillForms asserts the generated script contains no `--` and keeps the bare negative-pgid forms, and TestProbe_Dash runs the probe under a real dash binary (skipping where dash isn't installed). Wider matrix worth knowing: `sh`-spawned test children are bash-as-sh on macOS but real dash on ubuntu CI, so CI exercises generated launcher scripts under dash even when the dev machine never does.

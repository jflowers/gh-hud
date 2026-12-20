---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-20T01:11:53Z
identity: test-coverage-20261220T011153-jay-flowers
tier: draft
as_of: "gh-hud@9d32649206b3f3c55406ac49d312d2ea3f059222"
---

In gh-hud, an embedded bash script constant (PR #530's ansibleBootstrap) is production logic that a string-matching fakeRunner cannot cover: intercepting argv[2] == <script const> pins only the invocation contract (who runs it, with which arguments), leaving the script's own branches — git fetch failure, the README-documented "no ansible/fleet-ansible at this commit" ok path, archive-export failure, the --local flag selection — executed by nothing. The repo's established pattern is to exec the real script against a fixture: upkeep_plugins_test.go and deweytimeout_test.go run exec.Command("bash", "-c", <script const>), siblingchurn_script_test.go runs its awk script behind testing.Short(), and dispatch tests build real git fixtures. The same revision must also give any deadline-wrapped runner call a ctx-reading hang mode (learning/test-coverage-20261218T154141): PR #530's 3h ansibleTimeout wraps a fake that returns instantly and ignores ctx, so the timeout arm is untestable and deleting the deadline keeps the suite green.

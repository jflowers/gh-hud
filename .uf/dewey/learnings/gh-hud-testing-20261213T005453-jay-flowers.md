---
tag: gh-hud-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-13T00:54:53Z
identity: gh-hud-testing-20261213T005453-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "internal/dispatch/upkeep_opencode_test.go:106"
  - "internal/dispatch/upkeep_overlays.go:190"
  - "internal/dispatch/upkeep_opencode.go:168"
---

In gh-hud, TestTrimOpencodeAuto (internal/dispatch/upkeep_opencode_test.go) fails whenever a live herdr agent is running on the host machine with its working directory inside the repo — e.g. any agentic session implementing or reviewing the repo. trimOpencode excludes directories via Dispatcher.busyDirs, which includes live herdr agents' cwds alongside the test's fake busy checkout, so the SQL reads directory NOT IN ('<busy tmpdir>', '<repo root>') while the test asserts the exact substring directory NOT IN ('<busy tmpdir>') with the close paren right after the busy dir. Classification: environmental, not a code defect — the assertion assumes a quiet machine. Re-deriving this during the 001-supervisor-case-actions implement phase cost a full-suite run; either run the suite on a quiet machine, or treat exactly this one failure as expected while agents are live. Do not "fix" it by weakening the assertion without a maintainer's call.

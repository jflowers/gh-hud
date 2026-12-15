---
topic: gh-hud-testing
tier: draft
compiled_at: 2026-12-15T14:38:04Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - gh-hud-testing-20261212T231546-jay-flowers
  - gh-hud-testing-20261213T005453-jay-flowers
  - gh-hud-testing-20261213T023430-jay-flowers
---

# gh-hud-testing

## `TestTrimOpencodeAuto` depends on live agent state

`TestTrimOpencodeAuto` in `internal/dispatch/upkeep_opencode_test.go` fails when a live herdr agent on the host has its working directory inside the repo, including during agent-driven implementation or review [gh-hud-testing-20261213T005453-jay-flowers]. The test drives a stubbed `opencode db` fixture, but its hard-coded exclusion list references the live workspace path, so it behaves differently in a developer checkout than in CI [gh-hud-testing-20261212T231546-jay-flowers].

`trimOpencode` gets exclusions from `Dispatcher.busyDirs`, which includes both the test's fake busy checkout and live herdr agents' working directories [gh-hud-testing-20261213T005453-jay-flowers]. As a result, the SQL contains `directory NOT IN ('<busy tmpdir>', '<repo root>')`, but the test looks for the exact substring `directory NOT IN ('<busy tmpdir>')`, with the closing parenthesis immediately after the fake busy directory [gh-hud-testing-20261213T005453-jay-flowers].

The failure is fast and deterministic under those conditions, and it predates the feature changes: it reproduced both with `supervisor_execute.go` moved aside and in a pristine detached worktree at branch-base `HEAD` [gh-hud-testing-20261212T231546-jay-flowers, gh-hud-testing-20261213T005453-jay-flowers]. Classify it as an environmental failure, not a regression in case-action or supervisor work [gh-hud-testing-20261212T231546-jay-flowers, gh-hud-testing-20261213T005453-jay-flowers]. Run the suite on a quiet machine, or treat only this exact failure as expected while agents are live [gh-hud-testing-20261213T005453-jay-flowers]. Leave the test unchanged in unrelated work, and do not weaken the assertion without a maintainer's decision [gh-hud-testing-20261212T231546-jay-flowers, gh-hud-testing-20261213T005453-jay-flowers].

## Local lint toolchain mismatch

The mise-installed `golangci-lint` at `~/.local/share/mise/installs/go/1.26.5/bin/golangci-lint` was built with `go1.26.5` and rejects the repo's Go `1.27.5` target with the error “can't load config: the Go language version (go1.26) used to build golangci-lint is lower than the targeted Go version (1.27.5)” [gh-hud-testing-20261213T023430-jay-flowers]. This blocks `make lint` on the affected host, but CI runs the lint gate with the correct pinned version [gh-hud-testing-20261213T023430-jay-flowers].

For local verification, use `gofmt -l` (`CS-001`), `go vet`, and `go test -race -count=1 -shuffle=on` (`TC-005`) [gh-hud-testing-20261213T023430-jay-flowers]. Treat the mismatch as environmental: do not downgrade the repo's Go version or loosen `.golangci.yml` to accommodate the local linter [gh-hud-testing-20261213T023430-jay-flowers].

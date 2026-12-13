---
tag: gh-hud-testing
author: jay-flowers
category: gotcha
created_at: 2026-12-13T02:34:30Z
identity: gh-hud-testing-20261213T023430-jay-flowers
tier: draft
as_of: "gh-hud@c9a8327f846124ca7557c2182c01921687eb70aa"
evidence:
  - "dewey:internal/api/server_test.go"
  - "dewey:AGENTS.md"
---

In jflowers/gh-hud, the locally installed golangci-lint (mise-pinned go1.26.5 build at ~/.local/share/mise/installs/go/1.26.5/bin/golangci-lint) refuses to run against the repo's go 1.27.5 toolchain: "can't load config: the Go language version (go1.26) used to build golangci-lint is lower than the targeted Go version (1.27.5)". `make lint` therefore cannot run on this host during 001-supervisor-case-actions implement sessions; the lint gate runs in CI with the correct pinned version. Local verification substitutes: gofmt -l (CS-001) plus go vet pass clean and `go test -race -count=1 -shuffle=on` per TC-005. Classification: environmental, not a code defect — do not downgrade the repo's Go version or loosen .golangci.yml to satisfy the local linter.

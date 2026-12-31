---
tag: gh-hud-ci
author: jay-flowers
category: gotcha
created_at: 2026-12-30T09:05:03Z
identity: gh-hud-ci-20261230T090503-jay-flowers
tier: draft
as_of: "gh-hud@c200b88726d2f07474e56f153bf5c62a1d59bb66"
evidence:
  - "dewey:internal/dispatch/objection_window_test.go"
  - "dewey:Makefile"
---

In gh-hud, a stdlib blank import that carries a doc comment (e.g. `_ "time/tzdata"` above an explanatory comment block) must sit in its own import group — a blank line between `"time"` and the comment — or golangci-lint's goimports step in `make ci` fails with "File is not properly formatted (goimports)" pointing at the preceding `"time"` line. gofmt alone accepts the comment-broken group, so `make fmt` and `gofmt -l` stay green while lint fails; run `go run golang.org/x/tools/cmd/goimports@latest -d <file>` to see the one-blank-line fix before committing.

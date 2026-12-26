---
tag: gofmt
author: jay-flowers
category: gotcha
created_at: 2026-12-25T22:20:52Z
identity: gofmt-20261225T222052-jay-flowers
tier: draft
as_of: "gh-hud@8a03887a8e721bfeafa6dcc8a53cedc94fb878ee"
evidence:
  - "internal/shellquote/quote.go"
  - "internal/lean/remote.go"
  - "internal/dispatch/machine.go"
---

In gh-hud (Go 1.27.5 toolchain), gofmt rewrites adjacent ASCII apostrophes ('') in doc-comment PROSE into U+201D right double quotation mark — a GoDoc line saying an escape "becomes '\''" is reformatted to "becomes '\”", corrupting documentation of the POSIX shell escape, and `gofmt -l` (the repo's CI lint gate, pack rule CS-001) flags the file. Backtick code spans do NOT protect: `''` inside a span also becomes `”`. Three forms survive verbatim: (1) indented pre-blocks in doc comments (tab after "//", e.g. a line reading "//\t'\\''"), (2) interior comments (not attached to a top-level declaration, e.g. inside a function body), (3) prose that avoids adjacent apostrophes (single apostrophes are untouched). Any GoDoc that must show the '\'' escape or an empty '' literal must use a pre-block or reword — discovered implementing internal/shellquote/quote.go (openspec change dedupe-posix-shell-quote, issue #755), whose Quote GoDoc shows the escape as a tab-indented pre-block for exactly this reason.

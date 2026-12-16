---
tag: release-pipeline
author: jay-flowers
category: gotcha
created_at: 2026-12-16T14:07:03Z
identity: release-pipeline-20261216T140703-jay-flowers
tier: draft
as_of: "gh-hud@48cda683e9c7557de6f0eada33a7fdd28b4d281c"
evidence:
  - ".uf/artifacts/dispatch/335954fe-4bb8-4032-b957-3e2147d00d2f.json"
---

Editing only comments in proto/ghhud/v1/hub.proto still changes generated code: the Java, Kotlin, and Swift generators embed proto comments as doc comments in their bindings (Run.java, RunKt.kt, EpicReport.java, hub.pb.swift), and Go's hub.pb.go carries them as inline struct comments. A comment-only proto edit that skips `make proto` fails CI's proto-check (part of `make ci`), because proto-check regenerates and diffs. PR #356's original push hit exactly this — CI failed proto-check on the comment-only regeneration gap — and needed a follow-up commit (374199f) regenerating all four languages. Always run `make proto-check` after any proto edit, comment-only included.

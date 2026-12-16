---
tag: proto-codegen
author: jay-flowers
category: gotcha
created_at: 2026-12-16T14:07:08Z
identity: proto-codegen-20261216T140708-jay-flowers
tier: draft
as_of: "gh-hud@48cda683e9c7557de6f0eada33a7fdd28b4d281c"
evidence:
  - ".uf/artifacts/dispatch/3965edf9-1d59-4b52-8159-dab72059639f.json"
---

In gh-hud, editing a protobuf COMMENT changes generated code in all four languages (Go under internal/api/gen, Swift under macos, Java/Kotlin under android), so even a comment-only proto edit leaves every binding stale until `make proto` regenerates them. The CI lint job runs `make proto-check` and fails the build on stale bindings — regenerate before pushing any proto edit, including comment-only changes.

---
tag: protobuf-codegen
author: jay-flowers
category: pattern
created_at: 2026-12-16T16:20:27Z
identity: protobuf-codegen-20261216T162027-jay-flowers
tier: draft
as_of: "gh-hud@12ee9a2c30b4ec10d06830f26a6fae3acc3ff602"
---

gh-hud mechanically gates its generated protobuf code: CI's Lint job runs `make proto-check` ("generated API code is current"), which regenerates internal/api/gen, macos/Sources/GHHudKit/Gen and android/core/src/main/gen from proto/ with pinned buf (BUF_VERSION v1.75.0; Go plugins as go.mod tool directives) and fails on any byte drift, and `make proto-breaking` verifies wire compatibility against the PR's base ref. When reviewing a gh-hud changeset that touches generated protobuf files, confirming those two CI gates passed on the head commit substitutes for eyeballing thousands of generated lines — spot-check one platform's field numbers and let the gates prove the rest.

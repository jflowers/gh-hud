---
tag: release-dispatch
author: jay-flowers
category: gotcha
created_at: 2026-12-23T21:59:08Z
identity: release-dispatch-20261223T215908-jay-flowers
tier: draft
as_of: "gh-hud@f26b1533b2f871125529ce1b0ec9a589bc5d2bf4"
---

A version-skew gate that parses a version out of a config file must distinguish "parsed and new enough" from "could not parse". gh-hud's release-plan workflow check (internal/releases/workflow.go, PR #771) reads a ship pin from the release workflow's `uses:` line — a `# vX.Y.Z` comment or a full `vX.Y.Z` ref. A bare-SHA pin without the comment (or a prerelease ref like `@v0.13.0-rc1`) reads as no pin, OldPin() returns the same "" as "new enough", and the plan passes an older-commit release that the pinned pre-v0.14.0 ship can only refuse inside the dispatched run, late instead of at the plan. Fail-open can be the right parity call — the tool being mirrored re-checks in its own preflight — but the check detail should say when a pin was unreadable so the late refusal is not a surprise.

---
tag: ci-backstop
author: jay-flowers
category: context
created_at: 2026-12-29T10:03:05Z
identity: ci-backstop-20261229T100305-jay-flowers
tier: draft
as_of: "gh-hud@824c7974c8ce04f1e40f72703fafd30b805520e8"
---

In gh-hud, before filing a missing-verification finding against a proto-touching change's tasks.md, read .github/workflows first: ci.yml's lint job runs make proto-breaking against the PR base on every pull request, and mac.yml and android.yml trigger on the proto/** path filter and run make mac-check and make android. All three AGENTS.md-mandated proto checks are CI-enforced even when tasks.md omits them — the artifact gap is process-level (LOW), not an unverified client surface.

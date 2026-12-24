---
tag: uf-unleash
author: jay-flowers
category: gotcha
created_at: 2026-12-24T22:10:29Z
identity: uf-unleash-20261224T221029-jay-flowers
tier: draft
as_of: "gh-hud@7921c95c2f090ff40911cc032de9a3b36bc3a0c6"
---

glm-5-3 (zai-org) delegate children fail with child_empty_response (finish reason "length", the reasoning cap) when a delegated task is too large or the final report unconstrained — the failure is silent until dispatch validation. Mitigations that worked in the release-walkback-observability implement phases: split each delegation to one concern (production edits vs test file), write prescriptive step-by-step prompts naming exact symbols and files, and cap the final report ("under N words"). A child that hits the wall-clock timeout may nonetheless have completed its work: verify the tree state (build + targeted tests) before re-delegating, or the retry duplicates work.

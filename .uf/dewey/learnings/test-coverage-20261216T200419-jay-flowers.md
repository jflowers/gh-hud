---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T20:04:19Z
identity: test-coverage-20261216T200419-jay-flowers
tier: draft
as_of: "gh-hud@72f92ed9d2f6335a77ee9edbb2684c5605a870c3"
---

A guard helper wired at many call sites needs a refusal test per site, not per helper. gh-hud's nameguard PR wired nameguard.Check at twelve write sites — each deriving the target repo independently (it.Repo, epic.ParseRef(r.Piece), pathRepo(path), an overlay-derived guardRepo) — and shipped refusal tests for two; the rest read as covered because the helper had thorough unit tests and property tests asserted the tool's own constant texts never name the tool, yet all of those pass with every untested Check call deleted. Because the downstream org CI never sees comment-class writes, a dropped Check regresses silently. Audit device: enumerate the guard's call sites from the diff, enumerate the refusal tests (errors.Is(guardErr) plus zero recorded writes, plus a clean-text sibling arm), and treat the set difference as the finding. Extends the gate-call-site-unguarded learning (test-coverage-20261216T162037) and the guard-arm-mutation learning (test-coverage-20261215T233228) from a single gate to fan-out wiring: one helper, N sites, N independent scope derivations, N tests.

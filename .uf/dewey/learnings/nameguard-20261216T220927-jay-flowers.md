---
tag: nameguard
author: jay-flowers
category: gotcha
created_at: 2026-12-16T22:09:27Z
identity: nameguard-20261216T220927-jay-flowers
tier: draft
as_of: "gh-hud@43b9139018aa6c16a331460065596be6e521e9ea"
---

When adding a refusal/validation guard to a write path, the clean arm of its test must build the guarded text from the same constructor production uses, not a hand-written string. Hand-written clean fixtures are representative only where production text is externally drafted (agent replies, user comments); where the guarded text is tool-authored (e.g. internal/dispatch/epics.go noteFinishedLocked always sets e.Summary = epic.FinishSummary(*e)), a hand-written clean arm verifies a production-impossible success path and masks a deterministic refusal — gh-hud PR #396's TestFinishEpicRefusesToolNameInGuardedOrgs stayed green while nameguard.Check refused every epic finish in guarded orgs because the FinishSummary footer names the tool. Pair per-site refusal tests with an own-text sweep test that enumerates every tool-authored text constructor as entries of a map[string]string (e.g. "finish summary": epic.FinishSummary(e) in TestOwnTextsNeverNameTool), so the invariant the guard depends on fails loudly whenever any constructor violates it; a pinned golden test (TestFinished) that locks in the offending literal must be updated in the same change as the constructor.

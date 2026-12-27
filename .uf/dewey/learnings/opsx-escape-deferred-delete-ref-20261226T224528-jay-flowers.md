---
tag: opsx-escape-deferred-delete-ref
author: jay-flowers
category: pattern
created_at: 2026-12-26T22:45:28Z
identity: opsx-escape-deferred-delete-ref-20261226T224528-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@7e103ffb46cbe2d52541e5fea39af9b7f183b7af"
evidence:
  - "openspec/changes/escape-deferred-delete-ref/design.md"
  - "internal/releases/cut_test.go"
  - "session:/uf.unleash escape-deferred-delete-ref 2026-12-26"
---

First-iteration review gates on security fixes: pre-load the dispatch context with evidence the reviewers cannot derive from the diff alone. For the escape-deferred-delete-ref change in gh-hud (issue #850, escaping the ref in dropBranch's deferred DELETE), both the spec review (5 reviewers, 8 LOW advisories, zero blockers) and the code review (6 reviewers including heavy adversary, zero findings) cleared in one iteration. What carried: (1) live read-only gh api probes recorded in the design and in a code comment — proving gh carries %2F verbatim on the wire and GitHub decodes it within the ref namespace, which answered the "does %2F route or double-encode?" question before reviewers asked it; (2) an adversarial test whose deletion check was actually performed and documented (remove the escaping, watch the test fail); (3) explicit design decisions D1-D4 with rejected alternatives (whole-branch escape rejected as a bet on %2F routing; ForceRef left unescaped with a recorded follow-up). Pattern: for defense-in-depth fixes where the vulnerability is hypothetical ("if validation ever relaxes"), the review's hardest question is "does the fix change behavior on the happy path?" — answer it in-band with byte-identity evidence (valid tag v1.10.0 escapes to itself, wire path unchanged) instead of leaving reviewers to reason it out.

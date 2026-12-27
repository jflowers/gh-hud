---
tag: dispatch
author: jay-flowers
category: pattern
created_at: 2026-12-27T01:13:16Z
identity: dispatch-20261227T011316-jay-flowers
tier: draft
as_of: "gh-hud@971e600effd637c78270fde7b740f1b9b61927e7"
---

Retry safety for a non-idempotent external write (GitHub issue creation has no client nonce) works as two separate mechanisms. The in-flight marker is a pure concurrency guard: assigned in the same critical section as the eligibility check it protects, completing before any network I/O, cleared by a defer registered immediately after the atomic step so every return path — panic unwinding included — clears it. Retry safety itself comes from stateless pre-post detection: before each deterministic-title POST, look up the existing open issue authored by the freshly-resolved authenticated login, fail closed past a bounded scan cap (10 pages of 100), and never reuse another author's same-titled issue — a title alone is not an authenticator. The stateless lookup reconciles in-process retries and post-restart retries alike with no persisted state, no migration, and none of the held-marker DOS risk a "refuse while held" scheme carries.

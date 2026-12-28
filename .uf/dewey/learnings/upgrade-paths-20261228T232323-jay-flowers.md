---
tag: upgrade-paths
author: jay-flowers
category: pattern
created_at: 2026-12-28T23:23:23Z
identity: upgrade-paths-20261228T232323-jay-flowers
tier: draft
as_of: "gh-hud@4aab512585a418f7d061a3a8d99748b45f1fb43a"
evidence:
  - ".uf/artifacts/dispatch/215c0e00-f4a7-4032-9161-600490cccc48.json"
  - "internal/dispatch/replies_test.go"
---

An opaque comparison-stamp format change needs no migration file when the consumer is a mismatch-lapses-the-draft loop with a serialized runner: every persisted stamp mismatches exactly once after upgrade, the burst is bounded by the scheduler (gh-hud's supervisor runs one case at a time, supervisorMaxRunning=1), and reverting the commit repeats the same one-time mismatch on rollback. Three practices make it operationally safe: document the burst in the changelog entry so the operator expects the extra agent runs; keep the stamp opaque across the wire ("a client must not parse it") so mixed-version clients and hubs never break on the shape; and test exactly-once semantics — first refresh lapses and re-drafts once, second refresh at the same state holds — as gh-hud's TestReviewStampMigration does for the HeadOID|UpdatedAt|ThreadOpen → HeadOID|waiting transition.

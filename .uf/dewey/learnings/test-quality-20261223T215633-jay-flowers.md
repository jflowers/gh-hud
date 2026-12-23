---
tag: test-quality
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:56:33Z
identity: test-quality-20261223T215633-jay-flowers
tier: draft
as_of: "gh-hud@f26b1533b2f871125529ce1b0ec9a589bc5d2bf4"
---

Asserting rename-based atomic writes with os.SameFile across two saves is deterministic in both directions: each save writes a fresh .tmp file and renames it over the target, and because the rename consumes the tmp path, the previous inode is still linked at the target when the next tmp is created — inode recycling cannot make two saves compare equal. A regression to in-place os.WriteFile keeps the inode and fails the test. PR #772 pins both dispatch's state.json (TestSaveState_ReplacesTheFile) and fleet's fleet.json (TestPersist_ReplacesTheFile) this way, without fault injection or filesystem hooks. Companion to assert-through-the-production-read-path: the torn-file side is pinned separately by seeding unparseable state.json and asserting the .bad copy plus the log line.

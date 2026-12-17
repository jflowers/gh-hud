---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-17T01:27:39Z
identity: test-quality-20261217T012739-jay-flowers
tier: draft
as_of: "gh-hud@98624a3676ab8a4bba11e9bbcd577b2b0f52a73e"
---

In gh-hud's dispatcher, a permission-based failure fixture (chmod 0o500/0o400 on the sibling file and its directory to make `git checkout HEAD --` fail) is unreliable when tests run as root, and the os.Geteuid() == 0 skip guard must be applied at EVERY site using the fixture, not just the first. TestSiblingRestoreShellFailureArms' 'restore checkout failed' subtest carried the guard while TestPreflightRestoreFailureKeepsDirty — added later in the same file with the identical chmod technique — did not, so a root-run suite (common in CI containers) fails there for environmental reasons, masking real regressions behind noise.

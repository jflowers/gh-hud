---
tag: nameguard
author: jay-flowers
category: gotcha
created_at: 2026-12-16T19:58:45Z
identity: nameguard-20261216T195845-jay-flowers
tier: draft
as_of: "gh-hud@72f92ed9d2f6335a77ee9edbb2684c5605a870c3"
---

An in-place rewrite tool fed from `git ls-files -z --others` gets symlinks in its list: git lists untracked links as entries, and perl's two-arg `open` follows them, so the write-back truncates and rewrites the link's target outside the expected directory — but only when the target's content matches the rewrite pattern, because the write fires on content change. Guard the loop with an lstat/`-l` refusal before any open, and pin it with a regression test whose planted symlink target matches the pattern: a matching target is what makes the test fail without the guard, while an unmatched target would pass either way.

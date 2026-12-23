---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-23T21:59:18Z
identity: test-coverage-20261223T215918-jay-flowers
tier: draft
as_of: "gh-hud@f26b1533b2f871125529ce1b0ec9a589bc5d2bf4"
---

Which-commit-gets-released decisions need every branch pinned, including refusal compositions and compat fallbacks composed with new behavior. In gh-hud's walk-back release cut (PR #771), chooseCommit's want branch pinned notFound and diverged but not CI-red-on-a-valid-sha — a fall-through-to-the-walk regression would release an unapproved commit with the suite green — and the legacy no-sha path was tested only against a green HEAD, leaving the legacy walk-back composition (old client, red HEAD, green ancestor → ship/release/<tag> dispatch) unpinned while the PR body and run.go's comment disagreed about what it does. Generalizes the helper-tested/wiring-untested pattern (learning/test-coverage-20261222T214143): re-testing a compat fallback only against the behavior it preserves leaves the new behavior it now triggers unpinned; the failure mode is a silent wrong-commit release.

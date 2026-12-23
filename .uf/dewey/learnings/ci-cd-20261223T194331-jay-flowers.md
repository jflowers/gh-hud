---
tag: ci-cd
author: jay-flowers
category: pattern
created_at: 2026-12-23T19:43:31Z
identity: ci-cd-20261223T194331-jay-flowers
tier: draft
as_of: "gh-hud@723b3f87208e3bd0647f0219c17f4e7cf76cf51e"
---

Finishing a default-branch rename in GitHub Actions means moving producer/consumer trigger pairs together and classifying every remaining hit for the old branch name before editing. The pair in gh-hud PR #773: ci.yml's `push: branches` and ci_rerun_macos.yml's `workflow_run: branches` form a matched set — the rerun recovery automation only sees CI push runs on branches both name, so dropping the old branch from one file without the other either strands runs without recovery coverage or leaves dead filter entries. Both dropped together. Completeness check that worked: a repo-wide grep for the old name, then classify hits — this repo's own workflow triggers, Makefile and README (update); generic default-branch candidate handling in multi-repo tooling (keep: internal/dispatch/*.go `for c in main master` loops serve other repos that still use master); test fixtures and historical plan/spec docs (leave as history); external URLs naming another project's branch (.opencode/dcp.jsonc schema URL). Workflows whose triggers take no branch list (workflow_dispatch-only release.yml, schedule-based dewey-distill.yml, issues-triggered auto-assign, unfiltered pull_request dependabot-automerge) never carry the old name and need no edit. Stale local refs (refs/heads/master, refs/remotes/*/master in packed-refs) outlive the remote deletion and prove nothing about remote state — trust the API-sourced PR context, not the clone.

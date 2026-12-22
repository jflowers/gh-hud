---
topic: ci-cd
tier: draft
compiled_at: 2026-12-22T18:42:08Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - ci-cd-20261213T163800-jay-flowers
  - ci-cd-20261217T171205-jay-flowers
  - ci-cd-20261217T172743-jay-flowers
  - ci-cd-20261218T134940-jay-flowers
  - ci-cd-20261221T152739-jay-flowers
---

# ci-cd

## Timeouts for pull-request report jobs

When promoting a CI job that calls an external AI report from post-merge-only to per-pull-request execution, set `timeout-minutes` on the calling job, even if every sibling job already has a timeout. [ci-cd-20261213T163800-jay-flowers] Without that backstop, a stalled reusable workflow can leave the advisory PR check pending until GitHub’s default six-hour job cap. [ci-cd-20261213T163800-jay-flowers] A job-level timeout also limits runner usage when concurrency cancellation misses a superseded PR run. [ci-cd-20261213T163800-jay-flowers]

## Calibrating quality-gate ceilings

Calibrate quality ceilings against the introducing PR’s own base commit, then require the PR’s gated run to pass before merge: a completed run shows that the reusable workflow accepts the inputs, but only a passing run validates the ceiling values. [ci-cd-20261217T171205-jay-flowers, ci-cd-20261217T172743-jay-flowers] If the PR changes none of the code being measured and the gate still fails, use the PR run’s measurements as the fresh baseline for recalibration. [ci-cd-20261217T172743-jay-flowers]

In gh-hud PR #459, a gaze v2.9.0 measurement at master commit `dbf889d` found CRAPload 232 and GazeCRAPload 23 across 2092 functions, so the PR set `max-crapload` to 240 and `max-gaze-crapload` to 25. [ci-cd-20261217T171205-jay-flowers] By the PR’s base commit `d772b819`, master had grown to 2134 functions, and the PR’s own run reported `CRAPload: 239/240 (PASS)` and `GazeCRAPload: 65/25 (FAIL)` despite changing no Go code. [ci-cd-20261217T171205-jay-flowers, ci-cd-20261217T172743-jay-flowers]

If the report is advisory and excluded from CI OK, the merge gate will not surface its failure; fetch the failed-step logs and read the threshold result lines before documenting the ceilings as above baseline. [ci-cd-20261217T171205-jay-flowers] A gate that starts red provides no regression signal, becomes post-merge noise, and makes a policy of lowering ceilings as scores improve ineffective. [ci-cd-20261217T172743-jay-flowers]

## Auto-reruns and manual cancellation

An auto-rerun gated on `workflow_run.conclusion != 'success'` and a per-job “cancelled with no runner” filter cannot tell whether GitHub dropped a queued job or a human cancelled the run; manually cancelling a master CI run while its macOS leg is queued can match both filters and rerun nearly the whole workflow. [ci-cd-20261218T134940-jay-flowers] The run-level conclusion (`failure` versus `cancelled`) is the only available discriminator, but verify what GitHub actually reports for a dropped job that never acquired a runner before restricting reruns to `failure`: if the drop reports `cancelled`, the restriction disables the intended recovery. [ci-cd-20261218T134940-jay-flowers] Keeping `run_attempt == 1` limits the side effect to one rerun per run, so documenting and accepting the manual-cancellation edge case is a valid choice. [ci-cd-20261218T134940-jay-flowers]

## Coverage-floor ratchets

Build the coverage gate from the profile the real test step already produces, rather than adding a second test run whose invocation can drift. [ci-cd-20261221T152739-jay-flowers] The coverage-floor gate in gh-hud PR #657, which resolved the Constitution-IV CRITICAL, reads the profile from `go test -race -shuffle=on -coverprofile=coverage.out`, so it measures the race-enabled test run without repeating it. [ci-cd-20261221T152739-jay-flowers] The gate fails closed: a parse failure leaves the coverage total empty and the `awk` comparison fails. [ci-cd-20261221T152739-jay-flowers] Its `::error::` annotation points to the plan document that defines the ratchet policy: raise the floor as coverage grows, and never lower it to merge. [ci-cd-20261221T152739-jay-flowers] The gate runs on `ubuntu-latest`, the leg PRs actually exercise because their test matrices are Linux-only. [ci-cd-20261221T152739-jay-flowers]

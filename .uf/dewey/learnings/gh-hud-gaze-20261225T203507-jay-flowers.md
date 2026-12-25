---
tag: gh-hud-gaze
author: jay-flowers
category: gotcha
created_at: 2026-12-25T20:35:07Z
identity: gh-hud-gaze-20261225T203507-jay-flowers
tier: draft
as_of: "gh-hud@1bba75af0bef7283d623e4523334e87c4dc82634"
evidence:
  - "gh-hud/.github/workflows/ci.yml"
  - "internal/releases/releases.go"
  - "cmd/gh-hud/branches.go"
---

Running gaze crap repo-wide in gh-hud currently fails CI's advisory ceilings — CRAPload 253/250 and GazeCRAPload 77/75 — through pre-existing functions that most diffs never touch: Watcher.PassOpen (72.0, internal/releases/releases.go:223), Watcher.Run (42.0, releases.go:154), printSweep (552.0, cmd/gh-hud/branches.go:69), ciCheck (18.0, internal/releases/gate.go:29), Watcher.repo (16.2, releases.go:336). Before treating a local gaze failure as branch-caused, check whether any flagged function intersects your diff; the gaze-ai-report job is advisory and explicitly not part of CI OK, and ci.yml's comment records the last on-main baseline as CRAPload 239 / GazeCRAPload 65 at d772b819. The coverage floor (66.0%, currently 68.6%) is the hard gate; gaze is not. Observed 2026-12-25 on branch quick/escape-ci-checks-parse-error, where a clean +78/-5 sanitization diff still saw the repo-wide gaze ceiling breach with zero flagged functions in the changed files.

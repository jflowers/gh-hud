---
tag: state-dir
author: jay-flowers
category: gotcha
created_at: 2026-12-29T08:45:17Z
identity: state-dir-20261229T084517-jay-flowers
tier: draft
as_of: "gh-hud@dc0e5a488fa04d0224647c2e8b354910d3f2c634"
---

In gh-hud, a spec assumption that names a reusable mechanism must be verified against the codebase before user-facing docs claim parity with it: specs/258's FR-010 said decision-log briefs would be "redacted the same way transcripts redact secrets," but no transcript redactor exists — transcripts only clip parts to maxPartText=8000 (internal/hub/transcript.go) and releases' sanitizeLog only strips control characters and truncates. The implementation quietly shipped a new prefix-scanning redactor (redactGitHubTokens: ghp_/gho_/ghu_/ghs_/ghr_/github_pat_), yet README.md and CHANGELOG.md still say "redacted the way transcripts redact secrets" — a sentence with no true referent. When a spec Assumption references an existing helper, grep for the helper before writing docs that claim it; if the assumption proves false, name the actual mechanism (and its exact coverage) in the README/CHANGELOG instead of the assumed one.

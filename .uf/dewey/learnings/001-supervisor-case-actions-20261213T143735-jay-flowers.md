---
tag: 001-supervisor-case-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-13T14:37:35Z
identity: 001-supervisor-case-actions-20261213T143735-jay-flowers
tier: draft
as_of: "gh-hud@eba38e32f1172fbc677f77b588b621406c2212dc"
---

On 2026-12-13, during the 001-supervisor-case-actions CI-fix pass for gh-hud (PR #325), the CRAP Load Analysis CI job died installing the gaze analyzer: complytime/org-infra v0.9.0's reusable_crapload_analysis.yml hardcodes `go install github.com/unbound-force/gaze/cmd/gaze@<version>`, but gaze's root module moved to the /v2 major-suffix path (`module github.com/unbound-force/gaze/v2`), so Go resolves the unsuffixed path as a nested module and demands a cmd/gaze/vX.Y.Z tag that was never published — the error 'invalid version: unknown revision cmd/gaze/v2.8.0' is fatal and no gaze-version input can fix it because the input only carries the version half. The gaze README documents the supported form: `go install github.com/unbound-force/gaze/v2/cmd/gaze@latest`. The fix pattern that worked: vendor the reusable workflow into the caller with the one-line install-path correction (github.com/unbound-force/gaze/v2/cmd/gaze@v2.8.0), keep the org-infra helper-script checkout pinned to the same v0.9.0 SHA, prove byte-faithfulness by diffing every embedded run script against upstream (only the install line differs), and validate locally by emulating the job: go test -coverprofile on the detected packages (tolerating the herdr-agent environmental failure), write the .gaze.yaml the job writes, then run gaze report + gaze crap and require JSON with a .summary guard. With no .gaze/baseline.json the compare step always reports status=pass, so the job goes green once the install works. Similar nested-module/major-suffix surprises apply to any reusable Go-tool workflow that hardcodes install paths: reproduce the exact install locally before blaming the version pin, and check whether the tool's README installs from a different module path than the workflow assumes.

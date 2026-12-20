---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-20T01:32:16Z
identity: test-quality-20261220T013216-jay-flowers
tier: draft
as_of: "gh-hud@37933207ef9e964b881bef7adefcac4c59396a51"
---

When a Go coordinator embeds a bootstrap shell script as a string constant and tests stub the Runner interface by matching argv against that constant, the script's own branches get zero automated coverage and a failure arm can be silently dead — `git archive \"$sha\" | tar -x` without pipefail reports tar's exit 0 on empty input, so the designed export-failure FAIL line never fires. Enforce input-validation contracts on the Go side of the boundary — strict format checks (e.g. ^[0-9a-f]{40}$ for commit SHAs) before the runner call — where the fake's recorded argv gives a real assertion seam, and add an adversarial table-driven fixture (option-injection values like --upload-pack=…, refs like HEAD, short SHAs) asserting malformed values never reach the runner. A suite whose fixtures are all well-formed constants cannot detect a missing or broken validation: quoting an interpolated shell argument prevents word-splitting, not git option parsing.

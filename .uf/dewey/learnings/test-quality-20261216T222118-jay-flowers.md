---
tag: test-quality
author: jay-flowers
category: gotcha
created_at: 2026-12-16T22:21:18Z
identity: test-quality-20261216T222118-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
---

In gh-hud's dispatcher, a spec scenario of the form "X must have no execution effect" (untrusted-data handling, DCF-FR-008) needs a fixture where X PASSES the gate and then proves inertness, not one where the input is rejected for an unrelated reason. The sibling-churn change's TestSiblingDiffNotInterpolated fed a two-line malicious diff — "- \"$(rm - rf /)\"" (a grammar-VALID double-quoted scalar that alone would be churn) and "- `evil`" (grammar-invalid) — and asserted not-churn: the backtick line delivered the assertion, so the churn-true metacharacter case the scenario actually describes never existed, and every executed restore in the suite carried the benign scalar /tmp/churn-one. Pattern: for every "metacharacters are inert" scenario, construct the minimal input that IS accepted, run the destructive-capable step on it, and assert both the expected effect (file restored) and the absence of the metacharacter's effect (marker file not created).

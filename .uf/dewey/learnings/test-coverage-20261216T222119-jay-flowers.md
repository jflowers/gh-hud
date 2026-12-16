---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-16T22:21:19Z
identity: test-coverage-20261216T222119-jay-flowers
tier: draft
as_of: "gh-hud@ea8233bb9f21fd30957bbea152c51b512168c175"
---

In gh-hud's dispatcher, when a spec demands per-path record assertions ("Tests MUST assert the record in every path, for success and failure alike" — DCF-FR-006), enumerate the paths from the spec's own scenario headings and check each against an execution-level assertion site. The sibling-churn change built capture harnesses for the failure arm (os.Stderr pipe in TestPreflightRestoreFailureKeepsDirty) and the upkeep arm (exact slices.Equal on Did in TestUpkeepRestoresSiblingChurn) but silently skipped preflight's success print and the overlay sweep's pass-level did — the two remaining scenario headings — while their adjacent assertions (restoration, fast-forward) made the tests look complete. Extension of the arm-level-asymmetry tell (learning/test-quality-20261216T142743): the tell for a fan-out record contract is a spec scenario heading with no matching assertion site, and a harness built for one arm must be applied per spec-named path, not per test file.

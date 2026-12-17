---
tag: ci-cd
author: jay-flowers
category: gotcha
created_at: 2026-12-17T17:27:43Z
identity: ci-cd-20261217T172743-jay-flowers
tier: draft
as_of: "gh-hud@c793b54adb797ddc6d875d0a58b98192d68a262c"
---

A CI quality-gate ceiling is only as good as the freshness of its baseline measurement. When adding threshold inputs (e.g., max-crapload / max-gaze-crapload) to a workflow call, calibrate against the PR's own base commit and re-validate before merge — master keeps moving between measurement and merge (gh-hud grew from 2092 to 2134 functions between the calibration commit dbf889d and PR base d772b819), and a ceiling below the current baseline makes the gate fail on unchanged code. A born-red gate, especially an advisory one outside the merge-blocking check set (CI OK), provides zero regression signal and degrades into permanent noise on post-merge runs; a documented lower-the-ceiling ratchet ('lower them as the numbers come down') is inoperative when the gate starts red. Cheapest validation: when a PR changes no code the gate measures and the gate still fails on the PR's own run, the calibration is stale — the PR run itself supplies the fresh baseline numbers to recalibrate against.

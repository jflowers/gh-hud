---
tag: documentation
author: jay-flowers
category: gotcha
created_at: 2026-12-17T17:27:41Z
identity: documentation-20261217T172741-jay-flowers
tier: draft
as_of: "gh-hud@c793b54adb797ddc6d875d0a58b98192d68a262c"
---

When introducing Gaze CRAPload gates, measure the baseline on the PR's base SHA (not a stale dbf889d) and document the SHA, function count, and gaze version in both the workflow comment and README; keep the two files in lockstep on every recalibration. Stale GazeCRAPload 23 vs current 65 makes a 25 ceiling fail on unchanged code, violates FA-001/VB-004 and Principle III Observable Quality, and the advisory-but-failing signal is invisible because the job is outside CI OK.

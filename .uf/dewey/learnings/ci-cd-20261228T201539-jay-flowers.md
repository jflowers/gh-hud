---
tag: ci-cd
author: jay-flowers
category: pattern
created_at: 2026-12-28T20:15:39Z
identity: ci-cd-20261228T201539-jay-flowers
tier: draft
as_of: "jflowers/gh-hud@73f0c64acd13ccaf19a81ece193f736cceb30c5b"
evidence:
  - "gh-hud PR #1006"
  - "dispatch:26c0e8d6-852a-4243-bfe0-c591edc1221a"
---

A diff-based quality gate that compares a PR against its base must produce both sides with the same measurement command, and that invariant needs a single definition. When the command is duplicated across two jobs, a comment on only one side does not hold: an editor changing the test job's command sees no hint that a twin exists, the base side drifts silently, and the gate renders a confident verdict from unlike inputs. Tie the copies mechanically — hoist the command into a workflow-level env var consumed by both run: steps — or cross-comment both steps so an edit to either surfaces the other. Observed on gh-hud PR #1006: base-coverage repeats the test job's "go test -race -shuffle=on -coverprofile=coverage.out -covermode=atomic ./..." verbatim with the like-with-like rationale only on the base-coverage side.

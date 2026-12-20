---
tag: test-coverage
author: jay-flowers
category: pattern
created_at: 2026-12-20T22:19:50Z
identity: test-coverage-20261220T221950-jay-flowers
tier: draft
as_of: "gh-hud@ad20cfea9f383ba9845f4e109fa1b7ae76bb4be0"
---

A bounded-work queue's tests must pin the catch-up half, not just the triage half. gh-hud's askReadCap tests (the #374 fix) pin that one refresh reads at most the newest 20 changed PRs and replays the rest — but no test runs the second refresh, so "the rest wait for a later refresh" (claimed in the code comment, the test's own comment, README, and CHANGELOG) is unguarded: a regression that records the capped-out PRs as read makes their stored asks replay forever (answered asks stick in the queue; brand-new asks on busy PRs never show) with the whole suite green, because the cap test never calls recordAsk for the capped five and every wire test stays under the cap. When a rate bound spreads work across refreshes, pin both rounds: record what round one read, re-run, assert exactly the leftovers come back.

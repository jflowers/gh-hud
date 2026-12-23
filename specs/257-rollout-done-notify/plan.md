# Implementation Plan: Fleet rollout completion notification

**Branch:** `feat/rollout-done-notify` | **Date:** 2026-12-23 | **Issue:** #257

## Summary

When a rollout round ends, the coordinator sends a completion notice through
the existing notifier (herdr) and — when `[fleet] alertmanager` is configured —
posts it to Alertmanager as an info alert, which the dotfiles routing sends to
Slack. The notice names the target commit, how many machines are current, how
long the rollout took, which machines it applied to, and any machines skipped.
The rollout record persists in `fleet.json`, so a hub restart neither repeats
nor loses the notice.

This plan is the coverage-strategy artifact Constitution IV requires for the
new code: `internal/fleet/done.go` (notice + Alertmanager post), the `Done`
persistence in `internal/fleet/state.go`, and the `[fleet] alertmanager`
option in `internal/config/config.go`. It was added while addressing the
review of PR #768: the feature and its tests shipped together, and this
document traces issue #257's acceptance criteria to those tests.

## Coverage Strategy

- **Unit tests only, in `internal/fleet`.** The feature is a coordinator
  state machine; the suite drives it through the same in-memory harness the
  rest of the fleet tests use — a fake ssh/GitHub harness, `t.TempDir()`
  state files, and a fake clock. No integration or e2e tier: the
  Alertmanager post is asserted against a fake receiver through the same
  announce path, and herdr notices are captured by the harness's
  notification recorder.
- **Real state round-trips.** The restart tests write and reload
  `fleet.json` through the production persistence code (`state.go`), so the
  notice record survives exactly as shipped.
- **Golden-string assertions.** Each notice is asserted as an exact string
  (target short SHA, machine counts, duration, applied list, skipped
  names) — specific expected values, not length checks.
- **Race-clean by construction.** The suite runs under
  `go test -race -count=1 -shuffle=on ./...` (the CI command); the
  Alertmanager posts go through goroutines tracked by `announceWork`, and
  the tests wait on that WaitGroup before asserting.
- **Targets.** `internal/fleet` (notice, persistence, rollout hooks) and
  `internal/config` (the new option's TOML parsing, covered by the existing
  config suite's format tests).

## Traceability: issue #257 criteria → tests

| #257 criterion | Test |
|---|---|
| A commit merged while the TUI is closed rolls out to every machine, and a notification says so | `TestRolloutHappyPath` (fleet_test.go) — rollout reaches every machine, asserts `others() == 0` and `done() == 1`; `TestDoneNoticeDuration` (done_test.go) — full golden notice naming the target |
| Notice carries the target commit | `TestDoneNoticeDuration`, `TestDoneNoticeResumesAfterRestart` — golden strings begin `fleet rollout done: <short SHA>` |
| Notice carries machines applied | `TestDoneNoticeDuration` ("applied on lap2, hub, lap1"), `TestDoneNoticeResumesAfterRestart` ("applied on lap1, lap2, hub" — applied list survives restart) |
| Notice carries duration | `TestDoneNoticeDuration` ("after 1h"), `TestDoneNoticeResumesAfterRestart` ("after 3h" — start time survives restart) |
| Notice carries any machine skipped | `TestDoneNoticeDuration` (partial "1 skipped" notice, then full), `TestDoneNoticePartialOnce` (once per rollout, not per poll) |
| Nothing applied sends nothing | `TestDoneNoticeNothingApplied` |
| Notification goes through the existing notifier (herdr) | every done-notice test asserts through `h.notes`; `TestDoneNoticeRespectsNotifyOff` pins `notify = false` silencing |
| Notification through Slack (Alertmanager routing, jflowers/dotfiles#302) | `TestDoneNoticeAlertmanager` (info alert per notice: labels, 10-min window), `TestDoneNoticeAlertmanagerFails` (failed post → herdr note), `TestDoneNoticeAlertmanagerOff` (option unset → no posts) |
| Once semantics across restarts | `TestDoneNoticeSurvivesRestart` (completed rollout not repeated), `TestDoneNoticeResumesAfterRestart` (mid-rollout restart keeps start time + applied list) |

## Constitution Check

| Principle | Status |
|---|---|
| IV — Testability | PASS — coverage strategy defined above; #257's acceptance criteria traced to named tests |

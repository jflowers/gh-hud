---
topic: error-handling
tier: draft
compiled_at: 2026-12-22T18:42:33Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - error-handling-20261216T220925-jay-flowers
  - error-handling-20261218T155747-jay-flowers
  - error-handling-20261220T032103-jay-flowers
  - error-handling-20261220T231721-jay-flowers
  - error-handling-20261220T231722-jay-flowers
---

# error-handling

## Test refusal guards against production text

A nameguard test that hand-writes its clean input can pass even when the footer emitted by `epic.FinishSummary` still contains a banned pattern and deterministically triggers refusal [error-handling-20261216T220925-jay-flowers]. Include every production text source in refusal sweeps, and build clean-arm fixtures from the real factory output, as `TestScaffoldTextNeverNamesTool` does, so footer regressions are caught [error-handling-20261216T220925-jay-flowers].

## Detect and explain coordinator timeouts

Check `errors.Is(pctx.Err(), context.DeadlineExceeded)` independently of the runner’s returned error: a non-conforming runner can return stale data with a nil error after the deadline, hiding the timeout [error-handling-20261218T155747-jay-flowers]. The production SSH runner returns an error on cancellation, so the current check at `fleet.go:421` is safe with that runner; checking the context independently protects against future regressions [error-handling-20261218T155747-jay-flowers].

When the coordinator enforces a deadline with `context.WithTimeout` around `Runner.Run`, wrap the raw deadline error with the configured limit [error-handling-20261220T032103-jay-flowers]. For example, `wrapAnsibleTimeout` renders “fleet-ansible timed out after 3h: …”, telling the operator that the step was stopped by policy rather than hung and pointing to the setting or constant to adjust [error-handling-20261220T032103-jay-flowers].

## Distinguish unknown state from a healthy zero

In gh-hud’s fleet patch state (PR #608), a failed first read set only `Err` and `Read` on a zero-valued `PatchState`, leaving `Pending == 0` to appear as “up to date” in the TUI, `gh-hud rollout`, `hud_status`, and the Mac and Android clients [error-handling-20261220T231721-jay-flowers]. `Summary` checked `Err` only when nothing else rendered, `Concerns` were computed only on success, and advancing `Read` on failure hid staleness; as a result, `hud_attention` also omitted the affected machine [error-handling-20261220T231721-jay-flowers]. Only the condition clocks survived a hub restart, so each release restart reopened the window in which an unread machine could appear healthy [error-handling-20261220T231721-jay-flowers].

Treat “never successfully read” as a distinct state in every consumer: set the unknown sentinel on a failed first read, or have the summary check the error before rendering a healthy result [error-handling-20261220T231721-jay-flowers]. Do not infer read success from `Pending == 0` or `MacOS`: zero pending updates can be a valid result, and an up-to-date Mac can export software-update samples that sum to zero [error-handling-20261220T231722-jay-flowers]. Use an explicit `ReadOK` field or use a success-only `Read` timestamp to distinguish an unread state from a previously successful read; if tracking attempts, record their time separately [error-handling-20261220T231722-jay-flowers]. A failed read must not advance the freshness timestamp, and persistent read failures must trigger attention even when there are no derived findings [error-handling-20261220T231721-jay-flowers, error-handling-20261220T231722-jay-flowers].

Add a first-read-failure test to verify that consumers render unknown or error rather than healthy, and assert that a failed read leaves `Read` unchanged so repeated failures cannot make old data look fresh [error-handling-20261220T231721-jay-flowers, error-handling-20261220T231722-jay-flowers].

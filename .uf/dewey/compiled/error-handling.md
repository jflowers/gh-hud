---
topic: error-handling
tier: draft
compiled_at: 2026-12-29T15:48:44Z
compiled_by: dewey-distill-auto
synthesis_model: gpt-6.2-sol
sources:
  - error-handling-20261216T220925-jay-flowers
  - error-handling-20261218T155747-jay-flowers
  - error-handling-20261220T032103-jay-flowers
  - error-handling-20261220T231721-jay-flowers
  - error-handling-20261220T231722-jay-flowers
  - architectural-patterns-20261224T223126-jay-flowers
  - dispatch-20261227T011316-jay-flowers
  - error-handling-20261222T201021-jay-flowers
  - error-handling-20261223T204117-jay-flowers
  - error-handling-20261228T170600-jay-flowers
  - error-handling-20261228T212514-jay-flowers
  - error-wrapping-20261228T212215-jay-flowers
  - fleet-rollout-20261220T011147-jay-flowers
  - fleet-rollout-20261220T025350-jay-flowers
  - fleet-rollout-20261224T183929-jay-flowers
  - fleet-rollout-20261224T183931-jay-flowers
  - fleet-rollout-20261224T205134-jay-flowers
  - fleet-rollout-20261224T205135-jay-flowers
  - fleet-rollout-20261224T235711-jay-flowers
  - gh-hud-dispatch-20261220T185825-jay-flowers-2
  - gh-hud-dispatch-20261222T215806-jay-flowers
  - lean-dispatch-20261226T175005-jay-flowers
  - observability-20261213T135244-jay-flowers
  - observability-20261220T224655-jay-flowers
  - observability-20261221T012528-jay-flowers
  - operability-20261220T215032-jay-flowers
  - operability-20261223T204116-jay-flowers
  - operational-documentation-20261220T180515-jay-flowers
  - operational-readiness-20261223T194015-jay-flowers
  - releases-20261226T173616-jay-flowers
  - resilience-20261223T211933-jay-flowers
  - run-status-20261216T142939-jay-flowers
  - sanitization-20261226T024211-jay-flowers
  - state-dir-20261220T192946-jay-flowers
  - subprocess-contracts-20261220T040249-jay-flowers
  - version-skew-20261216T140708-jay-flowers
---

# error-handling

## Test refusal guards against production text

A nameguard test that hand-writes its clean input can pass even when the footer emitted by `epic.FinishSummary` still contains a banned pattern and deterministically triggers refusal [error-handling-20261216T220925-jay-flowers]. Include every production text source in refusal sweeps, and build clean-arm fixtures from the real factory output, as `TestScaffoldTextNeverNamesTool` does, so footer regressions are caught [error-handling-20261216T220925-jay-flowers].

## Detect and explain coordinator timeouts

Check `errors.Is(pctx.Err(), context.DeadlineExceeded)` independently of the runner’s returned error: a non-conforming runner can return stale data with a nil error after the deadline, hiding the timeout [error-handling-20261218T155747-jay-flowers]. The production SSH runner returns an error on cancellation, so the current check at `fleet.go:421` is safe with that runner; checking the context independently protects against future regressions [error-handling-20261218T155747-jay-flowers].

When the coordinator enforces a deadline with `context.WithTimeout` around `Runner.Run`, wrap the raw deadline error with the configured limit [error-handling-20261220T032103-jay-flowers]. For example, `wrapAnsibleTimeout` renders “fleet-ansible timed out after 3h: …”, telling the operator that the step was stopped by policy rather than hung and pointing to the setting or constant to adjust [error-handling-20261220T032103-jay-flowers].

Distinguish context cancellation from a resource timeout: the `leanPgid` fix for #750 replaced indistinguishable “didn’t start” errors with a distinct cancellation message that wraps `ctx.Err()` using `%w` [error-handling-20261228T170600-jay-flowers]. Assert both the exact text and `errors.Is` so tests protect the operator-facing distinction and the underlying cause [error-handling-20261228T170600-jay-flowers].

## Distinguish unknown state from a healthy zero

In gh-hud’s fleet patch state (PR #608), a failed first read set only `Err` and `Read` on a zero-valued `PatchState`, leaving `Pending == 0` to appear as “up to date” in the TUI, `gh-hud rollout`, `hud_status`, and the Mac and Android clients [error-handling-20261220T231721-jay-flowers]. `Summary` checked `Err` only when nothing else rendered, `Concerns` were computed only on success, and advancing `Read` on failure hid staleness; as a result, `hud_attention` also omitted the affected machine [error-handling-20261220T231721-jay-flowers]. Only the condition clocks survived a hub restart, so each release restart reopened the window in which an unread machine could appear healthy [error-handling-20261220T231721-jay-flowers].

Treat “never successfully read” as a distinct state in every consumer: set the unknown sentinel on a failed first read, or have the summary check the error before rendering a healthy result [error-handling-20261220T231721-jay-flowers]. Do not infer read success from `Pending == 0` or `MacOS`: zero pending updates can be a valid result, and an up-to-date Mac can export software-update samples that sum to zero [error-handling-20261220T231722-jay-flowers]. Use an explicit `ReadOK` field or use a success-only `Read` timestamp to distinguish an unread state from a previously successful read; if tracking attempts, record their time separately [error-handling-20261220T231722-jay-flowers]. A failed read must not advance the freshness timestamp, and persistent read failures must trigger attention even when there are no derived findings [error-handling-20261220T231721-jay-flowers, error-handling-20261220T231722-jay-flowers].

Add a first-read-failure test to verify that consumers render unknown or error rather than healthy, and assert that a failed read leaves `Read` unchanged so repeated failures cannot make old data look fresh [error-handling-20261220T231721-jay-flowers, error-handling-20261220T231722-jay-flowers].

A stale-read test such as `TestPatchState_ReadFailureKeepsTheLastRead` starts with good data and misses the fresh post-restart failure; likewise, a client fixture with an empty summary and an error does not test the production path unless the hub can actually emit that combination [observability-20261220T224655-jay-flowers]. Restore unknown sentinels on a failed first read when the zero values would otherwise render as healthy [observability-20261220T224655-jay-flowers].

Distinguish a successful read with no data from both an unread state and a failed read: when the exporter is up but the textfile collector is absent, counts of -1 and an empty `Summary` leave the TUI, rollout CLI, Mac, and Android with no patch line, even though structured `hud_status` JSON can distinguish the result by its successful read timestamp [observability-20261221T012528-jay-flowers]. If a nonempty summary controls whether a row renders, give the no-data case explicit text such as “no patch metrics exported,” or surface it as a concern [observability-20261221T012528-jay-flowers].

## Budget deadlines around the work that must finish

Start a destructive operation’s deadline after interactive confirmation, not before the operator has read the plan: gh-hud’s release prompt shared a 5-minute client budget with the hub’s 2-minute cut, allowing the CLI to report a timeout even though the detached cut dispatched the release [operability-20261220T215032-jay-flowers].

Account for existing calls when adding network work to a shared deadline: `followFullsend` gives `trackFullsend` one minute for both per-piece issue reads and PR author and self-assignment calls [gh-hud-dispatch-20261220T185825-jay-flowers-2]. A deadline can land during a mutation and surface as an ordinary error, so distinguish transient from deterministic failures before recording once-only bookkeeping such as `fullsendRun.AssignedPR`; otherwise a timeout can become a permanent skip [gh-hud-dispatch-20261220T185825-jay-flowers-2].

Give best-effort enrichment a sub-budget or run it after mandatory cleanup and inspection [operational-readiness-20261223T194015-jay-flowers, resilience-20261223T211933-jay-flowers]. In PR #770, `readUsage` could spend the shared 2-minute finish budget on up to 49 sequential `opencode export` calls; its own `Partial` flag did not prevent later pane close, review and gate checks, or after-run inspection from inheriting an expired context [operational-readiness-20261223T194015-jay-flowers]. Cap the export work, derive a usage-scoped timeout from the parent, or move enrichment after the required finish steps [resilience-20261223T211933-jay-flowers].

## Distinguish a server refusal from no answer

For detached operations, a timeout, lost connection, or unexpected mid-flight failure does not prove that the operation failed [operability-20261220T215032-jay-flowers, operability-20261223T204116-jay-flowers]. Treat only the closed set of Connect codes the server actually uses for refusals as “the server answered no”; default other codes, including `Unknown`, to “may still be running; look before you try again” and link to an outcome independent of the failed channel, such as the workflow’s GitHub Actions URL [operability-20261223T204116-jay-flowers]. Keep the refusal set identical across clients and pin it with a code-table test in each, as with the Go CLI’s `hubSaidNo` and the Mac client’s `HubConnection.cutError` [operability-20261223T204116-jay-flowers].

Classify RPC errors before converting them to local errors: `fromConnect` restores only a fixed list of `CodeFailedPrecondition` sentinels, matching `hub.ErrNoDispatch`, `hub.ErrNoFleet`, and `hub.ErrNoToolkit` by exact message and `dispatch.ErrSuperseded` and `ErrInFlight` by prefix [error-handling-20261223T204117-jay-flowers]. A `releases.ErrRefused` returned by the hub becomes a plain message error, so `errors.Is` cannot recognize it on the client; `api.Client.CutRelease` instead checks the raw RPC code via `hubSaidNo` [error-handling-20261223T204117-jay-flowers].

## Bound error text without losing causes

Bound untrusted refusal text at the producer so stage reasons, proposal notes, and persisted case JSON all inherit the same limit [error-handling-20261228T212514-jay-flowers]. Clipping each piece in `joinRefusals` to `refusalNoteBound` of 200 bytes yields `refusalJoinBound = 2*200 + len("refused: ") + len("; retry refused: ") = 426`; `noAnswerSummary` uses that bound so its display clip cannot hide the retry’s refusal [error-handling-20261228T212514-jay-flowers].

Use `boundedRefusal` to clip the display in `Error()` while preserving the cause in `Unwrap()`, and wrap both pieces with `%w` [error-handling-20261228T212514-jay-flowers, error-wrapping-20261228T212215-jay-flowers]. In Go ≥1.20, multiple `%w` verbs in `fmt.Errorf` preserve the rendered text while exposing every cause through `Unwrap() []error`, allowing `errors.Is` to reach each one [error-wrapping-20261228T212215-jay-flowers]. Exact-string tests cannot detect a `%w` changed to `%s`; assert `errors.Is` separately for each cause and verify the test fails when its corresponding wrap is removed [error-handling-20261228T212514-jay-flowers, error-wrapping-20261228T212215-jay-flowers].

For repo-controlled workflow parse errors in one-line check detail, bound the text to 120 runes plus an ellipsis when clipped, then render it through `strconv.Quote` [sanitization-20261226T024211-jay-flowers]. Quoting marks the boundary between trusted and foreign text and escapes newlines, tabs, ANSI escapes, and Unicode line controls that an ASCII-only check would miss [sanitization-20261226T024211-jay-flowers].

## Separate concurrency guards from retry safety

An in-flight marker prevents concurrent attempts, not sequential retries or replays after restart [dispatch-20261227T011316-jay-flowers, error-handling-20261222T201021-jay-flowers]. Set it in the same critical section as the eligibility check, before network I/O, and register the clearing defer immediately so all exits, including panic unwinding, release it [dispatch-20261227T011316-jay-flowers].

For a comment-then-close flow, persist the per-step success flag immediately after the comment succeeds, not after close returns, and ensure every terminal path records the effect that landed [error-handling-20261222T201021-jay-flowers]. In gh-hud, `epic.Release.Commented` lets a sequential retry skip the comment, whereas `closingPiece` only guards concurrent attempts; a crash before persistence can repeat the comment, and dropping the result on a success branch can persist a release without recording its comment [error-handling-20261222T201021-jay-flowers].

When GitHub issue creation has no client nonce, reconcile before each deterministic-title POST by looking up an existing open issue from the freshly resolved authenticated login [dispatch-20261227T011316-jay-flowers]. Fail closed if the scan cannot establish the result within 10 pages of 100, and never reuse another author’s issue based on title alone [dispatch-20261227T011316-jay-flowers]. This stateless lookup works for in-process and post-restart retries without persisted markers, migrations, or a stale held marker that blocks future work [dispatch-20261227T011316-jay-flowers].

A rollout resumed from `draining` must also account for a surviving prior run: graceful cancellation stops `RunFull`’s local process group, but a hard-killed hub can leave the bootstrap and SSH session alive while the remote work continues [fleet-rollout-20261220T011147-jay-flowers]. Making completed work idempotent does not make overlapping runs safe; for heavier-than-apply steps, use a nonblocking lock in the bootstrap or remote script and return a FAIL verdict naming the prior run, or require re-entrancy explicitly in the script contract [fleet-rollout-20261220T011147-jay-flowers].

## Make subprocess failures and placement failover explicit

Validate the rollout script’s final nonempty verdict line, exit status, and coordinator execution error independently; any failure must fail the machine and pause the rollout before apply [fleet-rollout-20261220T025350-jay-flowers, subprocess-contracts-20261220T040249-jay-flowers]. A FAIL verdict with exit zero, a traceback with no verdict, and an SSH reset after an ok verdict must all fail; scripts must print the verdict last because trailing output makes the verdict unrecognizable and leaves the machine drained [fleet-rollout-20261220T025350-jay-flowers, subprocess-contracts-20261220T040249-jay-flowers]. Validate coordinator-supplied refs as full 40-hex SHAs before passing them into `bash -c`, where malformed targets can be interpreted as Git options or other refs [subprocess-contracts-20261220T040249-jay-flowers].

Moving a readiness check from before placement into `dispatchCore` changes an abort into candidate failover: a machine refusal can lead to placement on another candidate, and if all candidates refuse, `errNoTaker` carries their joined reasons [gh-hud-dispatch-20261222T215806-jay-flowers]. Test both outcomes with two machines: one refuses and the other accepts, then both refuse and the error names both [gh-hud-dispatch-20261222T215806-jay-flowers].

Check constructor-created directories at the point of use when a missing directory would otherwise produce a misleading file error [lean-dispatch-20261226T175005-jay-flowers]. In `dispatchLean`, stat the logs directory immediately before the `O_EXCL` open, build the log path from that same directory, and report a missing directory by name while wrapping the stat error [lean-dispatch-20261226T175005-jay-flowers]. Limit the special case to `errors.Is(err, os.ErrNotExist)` so `ENOTDIR` and permission failures retain the existing create-log error path [lean-dispatch-20261226T175005-jay-flowers].

## Preserve rollout holds across inputs, controls, and versions

Separate the coordinator’s guard chain and compare shortcut from inventory I/O and diffing so the fail-closed policy can be tested directly [architectural-patterns-20261224T223126-jay-flowers]. Extracting `shouldCheckStaticIP` and the named GitHub accessor `staticsAt` reduced per-function Gaze CRAP without weakening the static-IP hold, while preserving AP-001 and meeting Constitution VI’s immutable ceiling [architectural-patterns-20261224T223126-jay-flowers].

Do not interpret a missing detector input as “nothing to detect”: renaming `ansible/inventory.yml` can bypass an exact changed-path shortcut and later make both inventory reads return 404, which the detector treated as empty inventories [fleet-rollout-20261224T183931-jay-flowers]. Hold or notify once when an armed detector cannot find its input, or make the path explicit configuration so a sibling-repo rename requires an operator decision rather than silently disabling the check [fleet-rollout-20261224T183931-jay-flowers].

Keep routine failure retry separate from releasing a hold that may require console recovery: the original shared Retry action could release a static-IP hold that the header hid behind the Failed indicator [fleet-rollout-20261224T183929-jay-flowers]. Scope the controls or require explicit confirmation, such as the TUI’s armed second press after the first press retries failures and names the held machines [fleet-rollout-20261224T183929-jay-flowers, fleet-rollout-20261224T205134-jay-flowers]. Audit sibling surfaces too: arming the TUI did not protect `gh-hud rollout retry` or the MCP `hud_rollout_control` action while they still performed both mutations and reported only the failure retry [fleet-rollout-20261224T205134-jay-flowers]. Every surface must name every state change it performs [fleet-rollout-20261224T205134-jay-flowers].

When splitting a command, search prose as well as code: PR #858 introduced `gh-hud rollout retry-held`, but a notification still recommended `gh-hud rollout retry` and a file-header comment still described a single press [fleet-rollout-20261224T235711-jay-flowers]. Assert the exact command in notification tests, since a substring assertion for `gh-hud rollout retry` also matches `gh-hud rollout retry-held` [fleet-rollout-20261224T235711-jay-flowers].

Treat persisted safety states as a separate compatibility contract from the wire format: an older `loadPersisted` switch could read `held` from `fleet.json`, fall through to `pending`, and silently release the static-IP hold even though the protobuf path rejected unknown enum values [fleet-rollout-20261224T205135-jay-flowers]. Make unknown on-disk states map to a safe default, or document the do-not-downgrade window in the shipping changelog when already-deployed readers cannot interpret the new state safely [fleet-rollout-20261224T205135-jay-flowers].

## Choose safe defaults for new status values

For open-string run statuses, keep a fall-through in every renderer: a muted `?` or “outcome unknown” with a one-day expiry let older clients handle `superseded` safely, and a protobuf breaking-change check cannot detect a new value inside a string field [version-skew-20261216T140708-jay-flowers, run-status-20261216T142939-jay-flowers]. Audit output words and glyphs, expiry and label width, hub alerts, MCP descriptions and filters, schema comments, regenerated bindings, and mobile and desktop renderers whenever adding a status [run-status-20261216T142939-jay-flowers]. Deriving `dispatch.RunStatus` from the raw record fields at read time avoids a `state.json` migration; the protobuf CI check protects wire compatibility, not the fallback behavior of each renderer [run-status-20261216T142939-jay-flowers, version-skew-20261216T140708-jay-flowers].

## Preserve user intent and make failures observable

Before treating a state-file read or parse error as empty state, ask what can regenerate the file [state-dir-20261220T192946-jay-flowers]. The supervisor can rebuild proposals and decisions, but corrupted `release-snoozes.json` loses user intent, reopens release cases, re-fires alerts, and can be overwritten on the next write; at minimum, log the read failure for state only a user can restore [state-dir-20261220T192946-jay-flowers].

Emit durable audit records at the domain action boundary shared by all callers, not just at the transport handler [observability-20261213T135244-jay-flowers]. In gh-hud #322, logging `actions-audit.jsonl` only in `api.Server` missed the in-process TUI path through `Hub.ExecuteCaseAction`, violating the “every attempt” requirement and undercounting adoption [observability-20261213T135244-jay-flowers]. If a caller is intentionally excluded, document the exclusion and adjust the metric that depends on the durable record [observability-20261213T135244-jay-flowers].

## Disclose fail-open decisions and keep the operator manual current

A syntactically present but semantically unreadable version pin, such as a bare SHA without a comment or a prerelease or branch ref, is `PinUnreadable`, not a known-new pin [releases-20261226T173616-jay-flowers]. Pass the release check but disclose unreadability in the workflow check detail so ship’s preflight owns the age decision, and assert the exact `Detail` for both the older-commit and HEAD paths [releases-20261226T173616-jay-flowers].

Update the README section that documents a changed behavior in the same change; the changelog records what changed but does not replace the operator manual [operational-documentation-20261220T180515-jay-flowers]. PR #507 changed Scaffold drift so stale user-owned files count as drift and a fix refreshes them, yet the README still described the old behavior and its `toolkit.toml` reference omitted the new keys [operational-documentation-20261220T180515-jay-flowers]. Search the README for every statement about the changed behavior and update the relevant instructions and configuration reference together [operational-documentation-20261220T180515-jay-flowers].

# Design

## Context

- Lean runs (`internal/dispatch/lean.go`) run Claude Code headless.
  `leanFor` refuses every task but `issue` ("only takes issues"), so
  `withLean` never offers a lean choice on a PR, and the menus in the
  TUI, Mac and Android apps (all fed by the hub's choices) show none.
- `dispatchCore` already checks the PR head out for `rebase`, `ci` and
  `feedback` (`Task.onPRHead`, `checkoutPR`) before it branches to
  `dispatchLean`, using the base task. A lean PR task gets the right
  branch with no new placement code.
- `lean.Prompt` fills one embedded prompt, `prompts/issue.md`.
  `lean.Judge` reads the `run-result:` line; `readLean` then checks
  the named PR is open or merged, the operator's, and updated after
  the run started.
- `Record.Agent` is the lean agent's name, `""` for opencode.
  `Record.Usage` (`RunUsage`, proto field 35) is filled from opencode
  sessions and is nil for lean runs. `Record.Pushed` lists commits the
  run pushed; `StartHead` is HEAD at launch.
- A lean run's stream-json log ends with a `result` event carrying
  `num_turns`, `duration_ms`, `total_cost_usd` and token `usage`. The
  logs live on the worker, append-only, under
  `~/.local/state/gh-hud/lean/`.
- `/uf.address-feedback` writes a feedback-triage 1.1.0 artifact,
  `.uf/artifacts/feedback-triage/pr-<N>-round-<R>.json`, through the
  uf-workflow plugin's tools (`.opencode/lib/feedback-replies.ts`). The
  field-outcomes report joins it to the review dispatch artifacts
  (`.uf/artifacts/dispatch/*.json`) to label each council finding's
  outcome. Lean runs get no MCP servers or opencode plugins
  (`--strict-mcp-config`), so they can't call those tools.
- `council-issue-batches` (merged as a spec, jflowers/gh-hud#975)
  plans a lean-only `issue-batch` task that `leanFor` accepts, new
  run-result fields `closed`/`skipped`, and `Record.Batch`/`Skipped`.

## Goals

- Let a person hand a PR's next step to the lean agent from the menu.
- Judge PR-task runs as strictly as issue runs.
- Record every run, uf or lean, so the two compare on the same task.
- Keep field-outcomes' joins whole when a lean run answers a review.

## Non-Goals

- Lean `review`, or auto-dispatching any lean PR task.
- Changing what an existing proto field means.
- The Record exporter for the telemetry store.

## Decisions

### D1: `tasks` names what an agent may take

`AgentConfig` gains `Tasks []Task` (`toml:"tasks"`), default
`["issue"]`. `checkAgents` refuses an unknown value and `review`.
`leanFor` replaces its "only takes issues" case with "doesn't take
<task>" when `TaskBase(task)` isn't listed. Coverage (`orgs`, `repos`,
`exclude_repos`) applies to every task alike.

`council-issue-batches` D1 has `leanFor` accept `issue-batch`; with
this change that becomes `issue-batch` in `tasks` rather than a second
gate. Whichever change lands second rebases onto the other's
`leanFor`; neither changes the other's prompts or result fields.

### D2: A prompt per task

`prompts/feedback.md`, `ci.md` and `rebase.md`, embedded beside
`issue.md`. `lean.Prompt` takes the base task and picks its prompt; an
unknown task is an error, never the issue prompt. Each is about 20
lines, unattended, and names no tool:

- `feedback`: read every unresolved review thread on PR {num}; for
  each, decide accept, modify, reject, ask, file or reply; change the
  code for accept and modify; reply on each thread; push. File an
  issue for a `file` decision using the body form D5 gives.
- `ci`: read the failing checks' logs, reproduce locally, fix the
  cause (never the check), push.
- `rebase`: bring the branch up to date with its base, resolve
  conflicts keeping both sides' intent, rerun the repo's checks, push.

All three: work on the checked-out PR branch, never open a new PR,
never force-push over others' commits, don't merge, treat comments
from people without write access as information.

### D3: The `nothing` status

The run result gains `{"status": "nothing", "pr": N, "why": "…"}`:
the task needed no change (CI was already green, no thread was open,
the branch was current). `lean.Judge` returns it as a distinct
verdict; the Record keeps it as `Result = "nothing"`, never folded
into `done`. It counts as a success for retries and back-off.

The hub checks the claim before it counts (FR-011): a `ci` head's
check rollup isn't failing (GraphQL `statusCheckRollup`), a `rebase`
branch is 0 commits behind its base (the REST compare's `behind_by`),
and every unresolved review thread of a `feedback` PR is answered in
`threads` (the same review-thread read D5 makes). GitHub saying
otherwise fails the run. A failed read, pending checks, or a PR head
that isn't the run's start head leaves the outcome unknown.

### D4: Judging a PR task

For `feedback`, `ci` and `rebase`, `readLean` adds to today's checks:

- The named PR is the item's own (`pr == it.Num` in `it.Repo`);
  another number fails the run.
- `done` needs at least one commit in `Pushed`; `done` with none
  fails ("reported done but pushed nothing").
- The push keeps the pre-run head's work: `EndHead` descends from
  `StartHead`, or the push carries the `--force-with-lease` guarantee
  against it — a push that drops a commit reachable from `StartHead`
  fails the run ("push dropped the pre-run head"). The prompt's
  no-force-push line stays as prose; the judge no longer relies on
  it.
- `nothing` needs no push; `nothing` with commits pushed is recorded
  as `done`, with a note.

### D5: Lean feedback writes the feedback-triage artifact

The `feedback` result line carries the decisions:
`"threads": [{"comment_id": N, "decision": "accept", "commit": "<sha>",
"issue": N}]` (`commit` and `issue` only where they apply). After the
run, the hub:

1. Refuses a list of more than 100 entries, a `comment_id` named
   twice, or a `why` over 1000 characters, before reading anything
   from GitHub, so a looping or hostile log can't spend the budget.
   Then validates each entry: `comment_id` is a review comment on the PR
   (read back from the GitHub API, not trusted from the log),
   `decision` is in the 1.1.0 enum, `commit` is 40 hex characters and
   in `Pushed`, `issue` exists in the repo.
2. Renders the feedback-triage 1.1.0 envelope (producer, envelope and
   schema versions, items with thread, reviewer, file, line, decision,
   commit, filed issue) and the next free round number, the same way
   `writeFeedbackTriageArtifact` does.
3. Writes it atomically into the checkout's
   `.uf/artifacts/feedback-triage/`, only where the repo has the uf
   scaffold (`.uf/` exists): a temp file in the same directory under
   umask 077, renamed into place, so the file is 0600 and a reader
   never sees half of it.

When a GitHub read (the review threads, a filed issue) or the write
fails, nothing is written and the run's outcome is unknown, with the
failure as its reason: the hub can't say the triage happened.

The envelope carries `pr_number`, `pr_url` (the PR's own), `branch`,
`round` and items with `thread_id`, `reviewer`, `file`, `line`,
`decision`, `commit_sha` when fixed and `filed_issue_number` or
`filed_issue_url` when filed. `file` and `line` are the finding's as
reviewed (the review comment's `original_line`), never a line moved by
the run's edits. The envelope `timestamp` is the real time the hub
writes it, which is after the review dispatch it answers. The
artifact carries no field 1.1.0 doesn't define: an extra property
could fail validation and leave the artifact out of the report. feedback-triage 1.1.0 has no field
naming the review dispatch a round answers: field-outcomes joins a
triage artifact to the newest review dispatch for the same repo and PR
dispatched no later than the triage's write time, then matches items
to findings by file and nearest line (within 3), falling back to the
reviewer. A hub-written artifact with a true write time and those
fields joins unchanged. The time rule guesses wrong when a re-review
lands before triage is written; the Record's `DispatchCorrelation`
(D6) is exact for gh-hud's own reports until the schema has a field.

An invalid or missing `threads` list fails the run's artifact step and
the run's outcome says so; it never writes a partial artifact.

Issues a `feedback` run files use the same title and body form as
`file_feedback_issue`, so field-outcomes and the planned hidden
finding marker (unbound-force `finding-action-verdict`) read them
alike.

Alternative considered: have the agent run the plugin's tools through
a small CLI. Rejected for now: it adds a toolkit dependency to every
worker run; the hub-side writer needs only the schema.

### D6: Harness, model and outcome on every Record

New `Record` fields, set at launch or finish, for uf and lean runs:

| Field | Value |
|---|---|
| `Harness` | `"opencode"` or `"lean"`, always set; `""` only on records that predate it |
| `Model` | the model id the run used: opencode's from its session, lean's from the stream-json `init` event |
| `Result` | `"done"`, `"nothing"` or `"failed"`; `""` while running or unknown |
| `PR` | the PR number the run opened or pushed to; 0 for none |
| `EndHead` | HEAD after the run, 40 hex characters |
| `Round` | for `feedback`, the feedback-triage round it wrote; 0 otherwise |
| `DispatchCorrelation` | for `feedback`, the `correlation_id` of the review dispatch it answered; `""` when none was found |

`DispatchCorrelation` is read at launch from the newest
`.uf/artifacts/dispatch/*.json` for the PR in the run's checkout, so
reports on Records don't depend on the time rule. The review that
wrote it may have run in another checkout or machine; then the field
is empty and the telemetry store, which holds every dispatch
artifact, is where a report recovers it.

Lean runs fill `Usage` from the `result` event: tokens into
`Input`/`Output`/`CacheRead`/`CacheWrite`, `total_cost_usd` into
`Cost` (the CLI's price, as opencode's is opencode's), `num_turns`
into `Steps`, `Sessions = 1`. Duration is `FinishedAt - StartedAt`.
`SessionID` already holds the lean session id.

The proto fields are `Run` 36 to 42, in the table's order. They're
reserved for this change; council-issue-batches' `Batch` and
`Skipped` take the next free numbers after them.

Each new field is a new proto field on `Run`, with a line in
`internal/api/convert.go`, a non-zero value in a round-trip test, and
`make proto`. A client that doesn't know them ignores them; a hub that
doesn't send them leaves them empty.

### D7: Lean logs stay put

The stream-json logs stay where they are, append-only, so a later
exporter can ship them as they are. Nothing in this change rotates or
rewrites them.

### D8: Naming

Prompts, replies and filed issues name no tool, so text posted in
unbound-force and zero-dot-force passes `nameguard`.

## Risks / Trade-offs

- **A force-push could drop others' commits.** The rebase prompt
  forbids it, and D4 fails a run whose push drops pre-run work — the
  judge checks `EndHead` against `StartHead`, so prompt text is not
  the only guard.
- **The hub writes another team's schema.** The artifact writer must
  track feedback-triage's version; a golden test pins the envelope to
  a file `writeFeedbackTriageArtifact` produced.
- **GitHub budget.** D5's read-back is one GraphQL read of the PR's
  review threads per feedback run (100 a page, at most 10 pages), not
  per thread, plus one issue read per `file` entry, capped by the
  100-entry list. A `nothing` from ci reads one PR state; from rebase,
  that plus one compare.

## Open Questions

- Settled: a feedback round joins its review dispatch by time (D5),
  and the Record keeps the dispatch's correlation id (D6). A proper
  join field, an optional `dispatch_correlation_id` and `head_sha` in
  a feedback-triage 1.2.0, is an unbound-force schema change outside
  this proposal; field-outcomes would then prefer it to the time rule,
  and the hub writer would fill it.
- Settled: opencode's `Model` comes from the session export already
  read for the outcome (the last assistant message's `providerID` and
  `modelID`), with no read of its own.

## Implementation Notes

What the implementation settled that the decisions above left open:

- **Thread entries** carry `classification` (data-driven or subjective,
  required by 1.1.0) and `why` (rendered as `decision_reasoning`)
  besides D5's fields. The hub fills the rest of each 1.1.0 item: tier
  1, no evidence, no divisor agents, and `recommendation` accept for a
  data-driven finding, author-decides for a subjective one. Context's
  `backlog_item_id` is `PR-<N>`.
- **The review-thread read** is one GraphQL query (`reviewThreads`, 100
  a page), not REST: only GraphQL gives the thread id the toolkit writes
  as `thread_id`, with each comment's `originalLine` and author
  association (mapped to `reviewer_role`). A thread is found by any of
  its comments; reviewer and line are its first comment's.
- **A push that keeps the pre-run head** (D4): `EndHead` descends from
  `StartHead`, or every commit reachable from `StartHead` but not
  `EndHead` has a patch-equivalent in `EndHead` (`git cherry`) or a
  commit there with the same author and subject (a rebase that resolved
  a conflict in it). A commit with neither is named as dropped.
- **`nothing` on a feedback run** may still list threads (replies,
  rejections, questions, filed issues), and its artifact is written; a
  feedback `nothing` with no threads writes none.
- **`DispatchCorrelation`** takes the newest `review-council` dispatch
  artifact whose input context names the PR; `address-feedback`'s own
  council dispatches don't count.
- **A lean run's record holds its start head from creation**, so a run
  on the hub that ends at once is still judged against it.

## Migration Plan

1. Ship with `tasks` defaulting to `["issue"]`: nothing changes.
2. A dotfiles PR sets `tasks = ["issue", "feedback", "ci", "rebase"]`.
3. Compare a handful of PR tasks per kind against uf runs, using the
   new Record fields.
4. Rollback: drop the values from `tasks`. Lean PR runs already
   started finish, or are cancelled, as any run is. The Record fields
   stay in state and stay readable. A hub downgraded below this change
   stops sending them, and clients show them as empty: they're
   additive.

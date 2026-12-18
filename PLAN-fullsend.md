# gh-hud — plan: shepherding fullsend-ai epics with slash commands

gh-hud dispatches its own agents (rebase, ci, feedback, review, issue).
fullsend-ai repos already run their own: triage, code, review, fix and
retro agents, started by GitHub events and by `/fs-*` comments from a
maintainer. This plan has gh-hud drive those instead of duplicating
them, ending with the supervisor shepherding a fullsend-ai epic: fullsend
writes the code, uf review approves, gh-hud merges.

It lands in four phases. Each ships on its own and is useful alone.

1. **Comment commands.** gh-hud can post a slash command on a PR or
   issue as you, by hand, and suggests the ones the item's state calls
   for.
2. **A fullsend runner for epic pieces.** A piece starts with `/fs-code`
   instead of a gh-hud `issue` agent.
3. **Supervisor cases answered with commands.** Where fullsend stops and
   waits for a maintainer, the supervisor answers with a command or
   escalates.
4. **uf review as the approval gate, then auto-merge.** Your review is
   the last step; findings go back to fullsend's fix agent.

## What fullsend does on its own

From `fullsend-ai/fullsend` `.github/workflows/reusable-dispatch.yml`,
`docs/guides/user/bugfix-workflow.md`, `fullsend-ai/agents`
`docs/fix.md` and the repos' `.fullsend/config.yaml` (December 2026).
32 of the org's 35 unarchived repos have the fullsend shim; the other
three are empty or have no workflows.

| Command | On | Who may | fullsend runs it itself when | fullsend waits for a maintainer when |
|---|---|---|---|---|
| `/fs-triage` | issue, PR | triage+ | an issue is opened or its title/body edited by triage+; `ready-for-triage` label | `needs-info` (a new comment doesn't re-run it), `blocked` |
| `/fs-code` | issue | write+ | `ready-to-code` label (triage adds it for bug/docs/perf) | `triaged`, `feature`: waiting for prioritization |
| `/fs-review` | PR | triage+ | same-repo PR opened/pushed/ready by a triage+ or bot author; forks by a triage+ author; `ready-for-review` label | fork PR by an outsider, Dependabot PR, a push whose diff is unchanged (deduplicated), `requires-manual-review` |
| `/fs-fix [text]` | PR | write+ | review bot's changes-requested review, on coder-bot PRs or `fullsend-fix` PRs, unless `fullsend-no-fix` | human PR without `fullsend-fix`, `fullsend-no-fix`, `needs-human` (near the cap) |
| `/fs-fix-stop` | PR | write+, or the PR author | never | a fix loop to stop (adds `fullsend-no-fix`) |
| `/fs-retro` | issue, PR | write+ | PR closed by write+; **not in `fullsend` and `agents`**, whose config runs retro only on the command | always, in those two |
| `/fs-prioritize` | issue | write+ | a scheduled poller scores unscored issues | a re-score |
| `/ok-to-test <sha> [live]` | PR (`fullsend`, `agents`) | write+ | e2e runs itself on same-repo PRs by write+ authors | any fork PR or non-write author: e2e never runs until a maintainer reviews the head and names it |

Per repo, `.fullsend/config.yaml` can turn the whole thing off
(`kill_switch`), disable an agent, or replace a stage's routing with a
CEL `trigger`, and can register custom agents with their own slash
commands. gh-hud doesn't read these on every refresh; its suggestions
follow fullsend's defaults plus what its config says.

### The fix agent reads only two things

The bot's latest changes-requested review body, and the text after
`/fs-fix` (up to 10,000 bytes, multi-line), which takes precedence. It
doesn't read human reviews, inline comments, other PR comments, CI logs
or the linked issue. Same-repo issue and PR links in the instruction
work; other links don't. Caps: 5 bot-started runs, 10 in all per PR.

Maintainers know this. Across 100 merged coder-bot PRs there are 74
`/fs-fix` comments from 13 people, nearly all with an instruction:
numbered changes with `file:line`, the exact replacement, the checks to
run, a review link plus its findings restated, and rebase or red-CI
requests. That is the shape gh-hud's instructions take (phase 4).

### What blocks a merge

`fullsend` and `agents` `main` rulesets: one approving review, a
code-owner review (`* @fullsend-ai/maintainers`; you're a member, so your
approval is both), every conversation resolved, and stale reviews kept
on push. fullsend's review and fix agents resolve only threads the review
bot started; nothing in fullsend resolves a human's thread.

## Decisions

- Commands post **as you**: they need a maintainer's rights, and your
  name on the comment says who asked. Never the `uf-divisor` identity.
- They are **added** next to the agent tasks, never replacing them.
- Phase 1 is **suggest only**: nothing posts without you. `/ok-to-test`
  is never automatic in any phase: it says you reviewed that commit.
- Which repos get which command is **config**.
- `/ok-to-test` fills in the PR's head SHA; `/ok-to-test <sha> live` is
  its own command. `/fs-fix` from the menu is bare; only gh-hud's own
  phase-4 loop posts it with an instruction.
- Posting a command is a **History** entry, like a dispatch. It never
  enters the queue or the Plan: nothing waits for a slot.
- uf review on fullsend PRs runs **only on epic pieces**. Your own PRs
  in fullsend-ai keep getting no gh-hud review (`bcb9d1a`).
- uf review on epic pieces posts **body-only** reviews, so it leaves no
  threads to resolve.
- fullsend-ai joins **auto-merge**.
- Rebase and red CI on an epic piece go through **`/fs-fix
  <instruction>`**, not gh-hud's rebase and ci agents, so every commit on
  a coder PR is the coder bot's and fullsend's iteration count and retro
  stay right.

## Phase 1: comment commands

### Config

```toml
[comments.fs-review]
comment = "/fs-review"
on = "pr"                       # pr | issue | both
orgs = ["fullsend-ai"]
suggest = "review_waiting"      # a built-in rule; "" offers it, never suggests it

[comments.ok-to-test]
comment = "/ok-to-test {head}"  # {head}: the PR's head sha, 40 hex
on = "pr"
repos = ["fullsend-ai/fullsend", "fullsend-ai/agents"]
suggest = "e2e_waiting"
confirm = "You are saying you reviewed {head_short}. e2e runs on it with the repo's secrets."
```

A table per command, keyed by name; `orgs`, `repos` and `exclude_repos`
work as they do for tasks, and with all three empty the command applies
nowhere (unlike a task) so nothing posts in an org by accident. `confirm`
is text every client shows before posting, with `{head}` and
`{head_short}` filled in. Templates take `{head}` and `{num}`; any other
`{…}` is a config error. Bad rule names, an `on` outside the three, or a
command not starting with `/` are config errors, reported as warnings
like the rest.

No defaults ship: the fullsend set goes in your config, and the README
gives it whole.

### Suggestion rules

Built in, named, and each one a predicate over the item as the refresh
has it. A rule never posts; it only puts a command first and marks it
suggested, with its reason, as tasks are.

| Rule | Item | Suggests when |
|---|---|---|
| `review_waiting` | PR | from a fork or Dependabot, and no review-bot review on the head; or labelled `requires-manual-review` |
| `e2e_waiting` | PR | from a fork or by an author without write access, and the head has no e2e result (`behaviour`/`playback` missing or skipped) |
| `fix_waiting` | PR | the review bot's latest review requests changes and fullsend won't start a fix itself (not a coder-bot PR, no `fullsend-fix`, or `fullsend-no-fix`); or labelled `needs-human` |
| `fix_loop_live` | PR | a fix loop can run: a coder-bot PR or `fullsend-fix`, and no `fullsend-no-fix` |
| `triage_waiting` | issue | labelled `needs-info` with a comment newer than the triage bot's last; or labelled `blocked` |
| `code_waiting` | issue | labelled `triaged` or `feature`, and not `ready-to-code` |

The review-bot and triage-bot logins come from the org
(`<org>-review[bot]`, `fullsend-ai-review[bot]`, likewise for triage).
A setting to extend them waits until an org needs it.

The refresh gains two PR fields: `isCrossRepository` and the author's
`__typename` (Bot or User). Everything else the rules read (labels, head
sha, check runs, reviews with author and commit, issue comments with
author and time) is fetched already.

### Posting

`Hub.PostComment(name, url)`: looks the item up, checks the command
applies (kind, repo, and its rule for the reason line), fills the
template, posts it through the hub's own `gh` as you, and records a
`CommentEvent`: command, ref, the exact text, who posted it, when, the
comment's URL, and the error if it failed. The agent token can't call it:
it speaks for you. A command that doesn't apply is refused with why. A
failed post is a notice and stays in History; it isn't retried.

Wire (as built): `rpc CommentChoices(ref)` → item and `CommentChoice`s
(name, text as it would post, suggested, reason, confirm); `rpc
PostComment(name, url)` → `CommentEvent`; `Snapshot.comment_history`.
A separate call, not a field on the task choice responses, so the task
menus stay as they are. The agent token may call `CommentChoices`, not
`PostComment`. `ExplainItem` lists each comment command's rules (its
scope, the head, its suggestion rule; added 2026-12-11).

### Clients

- **TUI:** the `a` menu lists commands under the agent tasks, suggested
  first, each with the text it posts; picking one shows `confirm` (or
  the text) and asks once more. The TUI has no History view; posts and
  failures show as notices.
- **CLI:** `gh-hud choices` shows them; `gh-hud comment <name> <ref>`
  posts one, printing the text and asking unless `-y`.
- **MCP:** `hud_choices` lists them. No posting tool, since the agent
  token can't post.
- **Mac and Android:** the Start Agent dialog gets a Commands section;
  History shows comment events. (Phase 1b, after the hub and TUI.)

## Phase 2: a fullsend runner for epic pieces

```toml
[epics]
runner = { "fullsend-ai" = "fullsend" }   # by org; default "agent"
```

As built (`internal/dispatch/epic_fullsend.go`):

- **Start:** a ready piece in a fullsend org starts by posting `/fs-code`
  on its issue, as you, instead of an `issue` agent. It takes no slot or
  checkout, and placement labels don't apply. `max_active`, `max_runs` and
  the run budget still apply; each post is a run. The epic's context goes
  in the same comment, below the command: fullsend takes the command from
  the first word of the first line (`reusable-dispatch.yml`), and the code
  agent reads every comment on the issue (`gh issue view --json
  ...,comments` in its skill). The post is a `CommentEvent` with `epic`
  set, so it shows in History.
- **Running:** from the post until a PR closes the issue. fullsend's code
  agent reports its start and end in a status comment on the issue
  (`<!-- fullsend:agent-status:<run> -->`, `<!-- fullsend:status:terminal
  -->` when final, a visible `🤖 Code · Started …` or `🤖 Finished Code ·
  ✅ Success · …` line). gh-hud reads the issue's latest comments after each
  epic status check. The runs are kept apart from dispatch records, in
  `fullsend-runs.json`; the epic rows, run counts, budgets and reports see
  them as runs on machine `fullsend`.
- **No PR:** a failed or interrupted run, a success with no PR an hour on,
  no status comment 30 minutes after the post, or no end 4 hours on, ends
  the run. It gets the run report the supervisor reads today: retry posts
  `/fs-code` again with the hint in the context, human hands it to you,
  drop proposes dropping.
- **The PR:** fullsend reviews and fixes it on its own. gh-hud's `rebase`,
  `ci` and `feedback` steps wait on any coder-bot PR in an org whose
  pieces run through fullsend: fullsend's code agent refuses to push over
  anyone else's commits. Phase 3 cases take their place.

The Mac and Android History rows list a post for an epic by "auto" and
name the epic (jflowers/gh-hud#309).

## Phase 3: supervisor cases answered with commands

As built (`internal/dispatch/fullsend_cases.go`). The plan's table split in
two: what a rule can settle, and what needs the supervisor.

**By rule, no supervisor.** On a coder-bot PR in an org whose pieces run
through fullsend, the rebase and ci steps post `/fs-fix` as you instead of
starting an agent:
- `/fs-fix fix merge conflicts` for a conflict (fullsend's documented phrase);
- `/fs-fix the required checks fail on <head>: a, b. …` for a red required
  check. The fix agent reads the CI logs itself, so no excerpt is needed.

The posts follow these rules:
- One post per head and step. It waits `fullsendFixWait` (1h) for the head
  to move, then needs you.
- After 3 posts on a PR (`fullsendFixRounds`), the PR is yours.
- Nothing posts while `fixLoopLive` (fullsend's fix agent is answering its
  review).

The posts count only gh-hud's own. fullsend's `needs-human` label covers
its cap, so gh-hud doesn't count fix commits.

**Supervisor cases.** A `fullsend_pr` case opens on an approved fullsend
piece's coder-bot PR labelled `needs-human` or `requires-manual-review`,
when the supervisor is on. A `requires-manual-review` PR whose fullsend
review of the head is settled goes to the gate instead (phase 4). Case.Check is the label; the facts stamp is
head|label, not the updated time, so posting the answer doesn't reopen the
case.

The supervisor answers in one of four ways:
- `command fs-review` (manual review only);
- `command fs-fix` with an instruction (≤10,000 bytes);
- `dispatch review` (#414), sent as `{"kind": "dispatch", "task": "review"}`;
- `escalate`.

What happens to the answer:
- **Command answers** are proposals (`Decision.command`, a new wire field).
  Approving posts them as you, after checking the case still has the same
  facts.
- **In act mode**, only `/fs-review` posts without you.
- **Dispatch review** applies at once, with no approval: `dispatchForCase`
  checks the case still has the same facts, then starts the uf review gate
  (`startGateReview`, #480), whose result posts `/fs-fix` or approves. A
  failed start marks the proposal refused, with the reason in its note.
- **Escalations** apply at once: the PR needs you, with the summary.

The Mac and Android apps title the case `owner/repo#N <label>`, and show
the command as `posting /fs-fix … as you`.

**Issue holds.** A fullsend piece's issue labelled `needs-info` or
`blocked` needs you, instead of getting `/fs-code`. The plan's
`triaged`/`feature` row is left out: `/fs-code` from a maintainer runs the
code agent anyway.

**needs_human threads (added 2026-12-11, `fullsend_threads.go`).** The
refresh marks a bot-opened thread whose last comment carries fullsend's
`fullsend:fix-reply … disposition=needs_human` marker
(`Item.NeedsHumanThreads`). With the supervisor on and no label case, a
piece PR with such threads opens a fullsend_pr case, `needs_human
threads`, stamped by head and thread ids. The supervisor answers per
thread: resolve (a reply as you, then resolve) or fix (a line collected
into one `/fs-fix`). The answer is an `answer` decision whose replies
carry `resolve`. It always waits for approval. Approving re-reads the
threads, posts the unmoved replies, resolves them, then posts the
`/fs-fix` unless fix runs are spent.

**Fix runs (added 2026-12-11, `fullsend_runs.go`).** fullsend numbers a
fix run by the PR's `fullsend-fix` commits plus one (its pre-script, and
the GitLab poller's `countFixCommits`, over the first 500 commits). gh-hud
counts the same on each piece PR when its head moves. With 10 spent, it
posts no `/fs-fix` (rule, gate, or an approved answer), opens no gate
proposal, and lets the gate pass without the advisories' round. The
stages and the supervisor's brief show the count.

## Phase 4: uf review as the gate, then auto-merge

1. An epic piece's PR gets `ready-for-merge` from fullsend on the
   current head, or `requires-manual-review` with fullsend's review of
   the head settled (no changes asked, every finding resolved): the
   label fullsend uses on a PR that touches a protected path, which a
   person must always approve.
2. gh-hud runs the `review` task (`/uf.review-pr --body-only --result
   <path>`, as you). Only on epic pieces in a fullsend org.
3. **Changes requested:** the review is posted body-only; gh-hud builds
   `/fs-fix <instruction>` from the result file and posts it (act, within
   3 rounds, then propose). fullsend fixes, reviews again, and labels
   `ready-for-merge`; back to 2, where uf.review-pr's light mode checks
   only the prior findings and new critical or high problems.
4. **Approve:** your approval supersedes your earlier changes-requested
   review. Auto-merge (fullsend-ai in `[auto_merge] orgs`) merges, or
   queues, once checks, reviews and conversations allow. Unresolved
   conversations before merge are a phase 3 case, never a silent wait.

The instruction gh-hud builds: a first line naming the review and its
link, then one numbered item per finding (severity, `file:line`, what's
wrong, the change wanted), then the checks to run, under 10,000 bytes.
When it doesn't fit, the lowest severities go first, and the instruction
says what it left out.

### As built (gh-hud, `internal/dispatch/fullsend_gate.go`)

- **Scope:** coder-bot PRs of approved fullsend epic pieces (`gatePiece`).
- **Protected paths** (`fullsend_settled.go`): for a piece's PR labelled
  `requires-manual-review`, gh-hud reads fullsend's newest review-agent
  comment once per head: its `Head SHA` marker and its
  `review-findings-v2` marker (action, findings, dispositions). Settled
  (action not request-changes, every finding `resolved_*`) on the current
  head counts as `ready-for-merge`, and the `fullsend_pr` case doesn't
  open. Not settled, an older head, or a failed read: the case, as before.
- **The review run:** `ready-for-merge` (or a settled manual review) with
  no gate review on the head starts `review` with `--body-only --result /tmp/gh-hud-gate-…json`.
  The file is outside the checkout, so it isn't left work. When the run
  ends, `finishRecord` reads it from the run's machine and removes it.
  - A run that posted nothing, failed or left no file needs you.
  - A cancelled run is forgotten, so the gate starts again.
- **Changes requested:** `/fs-fix` from the findings (`gateInstruction`).
  Each round waits `fullsendFixWait` for the head to move. After
  `gateRounds` (3), the PR opens a `fullsend_pr` case with Check
  `uf-review`, and gh-hud files the `/fs-fix` it would post as a pending
  proposal (`Decision.By` "gh-hud"; the supervisor never runs on it, and
  it doesn't need the supervisor on). Approving posts it as you, after
  checking the head and review are the same, and counts as a round;
  rejecting leaves the PR to you until uf review looks at a new head.
- **Advisories (decided):** one `/fs-fix` round per PR for an approval
  with findings; the review after it decides.
- **fullsend's findings (decided):** kept apart; the council doesn't see
  fullsend's review.
- **Merge:** `gatePassed` makes auto-merge treat the PR as yours.
  Unresolved conversations show as needs-you rather than a supervisor
  case.

A stop that rests on gh-hud's own record (a gate review that left no
verdict, a `/fs-fix` that left the head where it was) doesn't wait on the
head to move for good: after 6 hours, with nothing running, the stall
sweep (`recover.go`) reads GitHub again and retries it once per head. A
gate review with my approval standing on the head passes instead.

### Changes to `/uf.review-pr` (unbound-force/unbound-force)

These are product features of the command, useful to anyone running it
headless; gh-hud is the first user.

1. **`--body-only`.** Step 8b puts every finding in the body instead of
   the top 15 inline. Each finding is a numbered entry with severity,
   `file:line`, the problem and the change wanted, and a hidden
   `<!-- uf-finding:<id> -->` marker. Advisories too (the verdict-mapping
   note that "advisories stay inline" changes with it).
2. **Prior findings from the body.** `resolve_review_mode` and
   `assess_prior_review_staleness` read prior findings from inline
   comments only. They must also read body markers, or a body-only
   review leaves light mode nothing to check and every re-review is a
   full council: the review/fix ping-pong light mode exists to stop.
   This is the change that matters most, and it's in the plugin tools,
   not the command text.
3. **Stable finding ids.** A finding keeps its id across rounds: the
   light check reports each prior id RESOLVED or OPEN, and only new
   findings get new ids. The id is the marker; gh-hud's instruction
   quotes it so the next round can match it.
4. **`--result <path>`.** Writes what it posted as JSON: verdict, the
   event, whether it posted, review id and URL, head sha, mode (full or
   light), each finding (id, severity, file, line, title, change, check)
   and the prior ids now resolved. gh-hud builds the `/fs-fix`
   instruction from this rather than parsing markdown, the way it reads
   a ci run's finding today.
5. **Unchanged:** the human-confirmation gates (gh-hud's headless runs
   answer them as they do now), the verdict mapping, the voice packs.

Open questions for phase 4:

- **Advisories.** `APPROVE WITH ADVISORIES` without critical or high
  maps to APPROVE, so medium and low findings merge unaddressed. Send
  them in one `/fs-fix` round first, or let them go?
- **fullsend's findings.** uf review doesn't know what fullsend's review
  found and settled. Pass its latest review to the council as context,
  so it doesn't re-raise what was argued out, or keep the two
  independent?

## Sequence

1. This plan.
2. Phase 1a: config, model fields, rules, `PostComment`, History, TUI,
   CLI, MCP, README.
3. Phase 1b: Mac and Android.
4. `/uf.review-pr` changes in unbound-force (can run beside 2 and 3).
5. Phase 2, then 3, then 4.

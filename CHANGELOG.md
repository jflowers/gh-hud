# Changelog

Notable changes to gh-hud. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); entries collect
under [Unreleased] until a release tags them.

## [Unreleased]

### Added

- Let an epic choose its pipeline, not only its org (epic-pipeline-routing):
  `[epics.labels]` maps a label on the epic issue to a `[pipelines.<name>]`,
  and a matching label picks the pipeline for all of that epic's pieces and
  their PRs — before `[epics] pipeline` by org and the default, so an org
  can default to one pipeline while labeled epics run another. Matching
  ignores case and surrounding space; a label no entry names never affects
  routing, a piece's own labels never pick, and two labels naming the same
  pipeline agree. The choice itself can fail — a label mapping to a
  pipeline no `[pipelines.<name>]` defines, two labels mapping to different
  pipelines, epic labels the refresh hasn't confirmed, or an epic the
  dispatcher can't find. Nothing starts and nothing falls back: the row
  needs you, the runner-unavailable alert says why, and the next epic
  refresh confirms the labels. The Plan tab,
  `gh-hud epic list` and the run record name the pipeline and why it was
  chosen — label, org or default; `review` still always runs on `agent`.
  - Spec: `openspec/changes/let-an-epic-choose-its-pipeline-not-only/specs/epic-pipeline-routing/spec.md`
  - Spec: `openspec/changes/let-an-epic-choose-its-pipeline-not-only/specs/lean-epic-runner/spec.md`
- The owner can delegate decisions by kind (#1035): `[supervisor]`'s new
  `delegate` key names the kinds a council may settle without you —
  `link_fix`, `wrap_up`, `epic_plan` — replacing `mode = "act"`'s
  all-or-nothing, review-free applies. Empty is the default and keeps
  `mode`'s meaning; once the list names kinds it governs, and a config
  that sets `mode = "act"` alongside it loads with a warning that `mode`
  is ignored. `link_fix` and `wrap_up` apply the moment a unanimous
  council agrees on the proposal's own choice — `wrap_up` bounded to 1 to
  5 PRs by `CaseAction.Validate` (#632). `epic_plan` never applies
  outright: an agreed council opens an objection window (default `4h`,
  counting only 08:00-20:00 in your local timezone) for a gateless plan
  in a repo the new `epic_plan_repos` key lists, notifying you when it
  opens; `gh-hud supervisor approve` applies at once, `object` closes
  without applying, and an unopposed window applies when its counted
  hours elapse. Right before any delegated apply the facts are re-checked
  against the proposal's and a difference refuses it, and two caps hold
  the rate: 5 council decisions per repo per day and one apply per case
  until its facts change. `gh-hud supervisor pause` stops all delegation
  at once — durable across restarts, the agent token can neither pull
  nor lift it — and `gh-hud supervisor resume` restores exactly the kinds
  `delegate` lists; `windows` joins them as the supervisor's window
  command. Never-delegable kinds — releasing, publishing, commenting
  (including `/ok-to-test`), gating, thresholds, permissions,
  credentials — are refused when the config loads, before any council
  convenes, and every delegated apply lands in the durable decision log
  settled by the council.
  - Spec: `specs/259-delegate-decisions-by-kind/spec.md`
- gh-hud can convene a council of independent reviewers over a supervisor
  proposal before anything applies (have-gh-hud-convene-the-council-itself).
  For a delegable kind — a kind the epic's delegated-kinds allowlist names;
  until one is named, the council never convenes — the hub asks every
  `[[supervisor.council.reviewers]]` entry in parallel, through the same
  headless, read-only harness, blinded to the supervisor's answer: a choice
  between options brings the reviewer the facts and the options, an epic
  plan brings the plan without its reasoning. Each reviewer holds exactly
  one lens — `evidence` (do the facts support the proposal, or is the named
  cause a symptom?) or `process` (should a declarative source change
  instead, does gh-hud already handle this, who owns the repo, is other
  work in flight) — and at least one reviewer must run another vendor's
  model than the supervisor's for the kind. The verdict is computed in
  code and fails closed: a unanimous choice from at least `min_reviewers`
  (2 by default) valid replies applies the proposal in `act` mode;
  dissent, a timeout, an invalid reply, or a short or same-vendor council
  escalates to you with a sanitized one-line summary of who dissented and
  why. Proposals and cases carry the verdict as a `council_verdict` field
  on state and the hub API; files written before the field load as before.
  - Spec: `openspec/changes/have-gh-hud-convene-the-council-itself/specs/supervisor-council/spec.md`
- An epic can state its outcome — how far gh-hud tracks it past the
  merges (#1036): `merged` (the default, ending at the merges),
  `released` (a release of the repo published after the pieces) or
  `rolled-out` (that release's rollout done too). The planner reads it
  from the epic's text and it is part of the plan you approve. A
  finished epic whose outcome hasn't held yet stays open and shows what
  it waits on — a **Waiting on** line in the progress comment and
  `pieces done · waiting on …` in the Plan tab — reading the releases
  snapshot and the toolkit's rollouts, so a wait costs no GitHub budget;
  what can't be checked waits, saying so. A wait past `[epics]
  outcome_stall` (default `72h`, `0` off) opens an `epic_stall` case
  answered by gh-hud itself: what the wait is, how long it has run, and
  the Cut Release action when it waits on a release — which opens the
  release sheet and only you run. Wrap-up epics behave as they always
  did.
  - Downgrade note: a waiting epic keeps its `pieces_done`, `waits_on`
    and `waiting_since` in the dispatch state file; an older hub ignores
    those keys, sees the epic's pieces as done and offers `gh-hud epic
    finish` over a live wait — finish the waiting epics, or accept
    closing them early, before reverting the hub.
  - Spec: `openspec/changes/track-an-epic-to-its-outcome-not-just-it/specs/epic-outcome/spec.md`

- A dispatch run on a machine with OpenCode v2 is judged as correctly as
  one on v1 (#1102): the hub reads an agent's sessions and exports in
  either version's shape. It asks `opencode --version` per machine and
  user at the moment it reads a session, so a host shared by a v1 user
  and a v2 user serves both; finding the session, the final message, the
  model, usage, session errors, the last auto-question and child sessions
  all work on v2, whose `task` tool is renamed `subagent`. A session or
  export in a shape neither version's parser knows — or a version probe
  that fails — is judged unknown with its reason, never ok. v1 parsing
  and fixtures are unchanged.
  - The v2 test fixtures are raw, unedited output of the pinned opencode
    v2.6.7 linux-x64 release binary (tarball SHA256
    `528ca8f31e1260ac12e3a1898227637fec5254fd0286f0b56dbe740b8ba87217`,
    verified against the release's SHA256SUMS), captured in an isolated
    HOME/XDG environment against a scripted mock OpenAI-compatible
    provider. The binary's SHA256 and each fixture's SHA256 live in
    `internal/dispatch/testdata/pin.json`; `TestV2FixtureIntegrity` fails
    when a committed fixture drifts from the pin, and a drifted fixture
    is re-captured from the pinned binary, never edited by hand.
  - Spec: `openspec/changes/read-sessions-from-both-opencode-v1-and/specs/dispatch-opencode-compat/spec.md`
- CI runs the dispatch session, export and permission tests against real,
  pinned opencode binaries (#1104). A `dispatch-opencode` matrix job runs
  `go test -race -shuffle=on ./internal/dispatch` per leg: v1 from
  `internal/dispatch/testdata/pin-v1.json` (1.14.51, the npm tarball) and
  v2 from `internal/dispatch/testdata/pin.json` (2.6.7, the GitHub
  release tarball). Each leg works under its own temp `HOME` and `XDG_*`
  dirs, fails closed on a version, URL or SHA that isn't the pin's shape
  before anything is fetched, then SHA-verifies the download. Tests that
  start a server take per-test free ports, never opencode's 4096 default;
  pinned v2 subprocesses run `--standalone`, away from the fixed-port
  managed server. The real-binary test paths run only when the leg exports
  `OPENCODE_BIN`, and skip without it, so the plain test job is unchanged.
  - `CI OK` gates on the v1 leg now. A failing v2 leg keeps its own failed
    check on the PR, and `CI OK` warns instead — naming the leg, the
    failing tests and why — until `.github/dispatch-v2-required` exists on
    the default branch; a follow-up PR adds that file, once #1102 and
    #1103 have merged, and flips the gate with no workflow edit.
  - Bumping a pin is a normal PR: a change to `pin.json` or `pin-v1.json`
    counts as code, so the matrix runs, and CI verifies the new SHA before
    the leg does. `TestPinFixtureIntegrity` — `TestV2FixtureIntegrity`
    grown to cover both pins — fails closed when a pin file breaks its
    contract or a fixture drifts from its SHA, and in a matrix leg, when
    the leg's downloaded tarball doesn't hash to the leg's own pin
    (`OPENCODE_PIN` names the pin the `OPENCODE_TARBALL` download belongs
    to, so a leg never checks the other pin's tarball).
  - Spec: `openspec/changes/test-dispatch-against-a-pinned-opencode/specs/dispatch-opencode-ci/spec.md`
- Dispatch on a machine with OpenCode v2 is confined before it starts
  (start-and-confine-agents-on-opencode-v2, epic #1105): a confinement
  probe runs the pinned v2 binary — the checksum is verified first and a
  mismatch refuses to execute, naming both checksums — and must watch the
  primary agent, and a subagent it starts, get denied a direct path
  outside the checkout, while an in-checkout read still works; the probe
  also proves the dispatch's instructions load through the exported
  config and that a permissive config in the checkout cannot override
  the exported deny rules. `..` traversal and checkout symlinks that
  resolve outside are proven against the same checksum-pinned binary by
  the linux-gated live tests, and every dispatch carries them: the
  exported deny-all denies traversal, the config file carries the
  checkout's own symlink-escape deny rules, and a checkout that cannot
  be scanned for them refuses the dispatch. Confinement that cannot be
  set up refuses the dispatch before
  any pane starts, with a typed error carrying the probe's reason,
  redacted: no absolute host paths, home directories or hostnames —
  though the raw cause still reaches the hub log, so a failed probe
  stays diagnosable. A remote machine's v2 dispatch refuses the same
  way, where its pane line is built, and an opencode version probe
  that fails refuses the launch on every runner — the local runner and
  supervisor runs previously fell back to the v1 shape, which skipped
  the confinement gate. The launch gates also probe the version fresh
  on every dispatch — one `opencode --version` locally, one ssh round
  trip remotely — instead of trusting the 5-minute session-read cache,
  so a v1→v2 upgrade on a running hub changes the very next dispatch
  instead of leaving a window where the v1 pane line skips the
  confinement gate and the pin check against the now-v2 binary. The
  proven-verdict cache is keyed by that freshly probed version as well,
  so a binary swapped in at the same path inside its 5 minutes cannot
  inherit the previous binary's Confined verdict: the pin check and the
  probe run again. The pin is
  the v2.6.7 linux-x64 release build, so v2 dispatch
  runs only where the machine's opencode is exactly that binary. Each of
  v2's new tools — session, worktree, `opencode_api` and `execute` — gets
  an explicit allow-or-deny decision in the v2 permission payload (all
  four denied), and a tool without a recorded decision fails closed. The
  deny list and `OPENCODE_CONFIG_CONTENT`'s instructions ride one config
  file the hub writes outside the checkout (0600, untracked, never
  logged) for dispatch panes: the pane line greps it
  for the deny-all needle and exports `OPENCODE_CONFIG` pointing at it —
  anything else refuses — so the checkout keeps no gh-hud config and
  cannot spoof the verification; `OPENCODE_CONFIG_DIR` carries over, and
  `OPENCODE_DISABLE_PROJECT_CONFIG` becomes
  `OPENCODE_CONFIG_PROJECT_DISABLE` — supervisor runs included, which
  carry those env vars and never the config file; v1 setup is unchanged. A v2 run
  counts as finished only when its subagents are (herdrdev/herdr#4511):
  an idle pane with a live background subagent stays live, and one that
  stops reporting is reaped after an orphan bound (default 30 minutes,
  capped at 24 hours) that preserves the primary agent's recorded work.
  The gate's liveness reads and its orphan-bound interrupt run
  `opencode --standalone api` — without the flag the v2 api command
  starts and waits on a shared background service a dispatch machine
  does not run — and the interrupt carries the same 30-second bound the
  liveness read does, so a hung cancellation cannot wedge the reap; the
  gate's holds, read failures, expiry and failed interrupts are logged
  with their reasons. The gate's per-run state — the in-flight liveness
  mark and the orphan clock — is deleted at every finish site like the
  TUI busy mark it sits beside, so a hub that runs all day never
  accumulates a stale gate entry per dispatch.
  - The pin has its own provenance file for this change,
    `internal/dispatch/testdata/pin-v2-confinement.json` — the v2 judging
    change keeps `pin.json` — recording the same opencode v2.6.7 release
    artifact, and a fetched binary whose checksum doesn't match never
    executes.
  - Spec: `openspec/changes/start-and-confine-agents-on-opencode-v2/specs/dispatch-v2-confinement/spec.md`
- The hub keeps a durable log of every supervisor decision (#1032): each
  settlement — approved or rejected by you, applied by a rule or the
  council, or overridden with a different choice — is appended to
  `decisions-log.jsonl` in the state dir with the case's facts as they
  stood, the proposal as emitted, what was applied and what came of it,
  and survives the case closing, its facts changing and the hub
  restarting; `pruneDecisions` and `superviseRuns` no longer erase the
  record. `gh-hud decisions` lists it newest first, filtered by repo,
  case, time window, settler and outcome, and the read-only
  `hud_decisions` MCP tool answers the same filters through the new
  `ListDecisions` RPC. Entries are kept 180 days and then compacted
  away; a brief, proposal or opinion is redacted the way transcripts
  redact secrets before it is written.
- Runs in the ripwire trial record a check on their work, `trial`, on
  state, `hud_run` and the hub API (#626). A review run records the
  verdict and inline comment count of the review it posted, from the query
  that already checks it posted one. A feedback or issue run records
  whether its PR was merged, closed or still open 14 days later, and how
  many more feedback rounds it took, settled by an hourly batched query.
- Pipelines for epics (lean-epic-runner): `[pipelines.<name>]` names a
  runner per step (`issue`, `review`, `feedback`, `ci`, `rebase`):
  `"agent"` (uf on opencode), `"fullsend"` (issue only) or the lean agent.
  `[epics] pipeline` picks one by org for an approved epic's pieces and
  their PRs; `[epics] runner` is shorthand for one whose issue step is the
  runner, and may now name the lean agent. A lean piece gets the epic's
  context in its prompt, no plan file. A step whose runner can't run
  doesn't fall back: its row needs you and a new runner-unavailable alert
  says why. Run records gain `epic`, `pipeline`, `prompt` and the
  supervisor's `piece_verdict`/`piece_verdict_why`.
- A lean run under `permission_mode = "bypassPermissions"` is logged on
  the hub as it starts (`dispatch: lean run with bypassPermissions, no
  permission checks: task=… ref=… machine=…`), and the README says what
  such a run can reach (#676).
- Claude Code can be a supervisor backend
  (add-claude-code-as-a-supervisor-backend). `[supervisor.kinds.<kind>]`
  picks the harness and model per kind of supervisor run (`case`,
  `release`, `epic`, `piece`, `finding`, `replies`, `summary`); a kind
  left out runs opencode as before. A claude run is isolated (its own
  config under `supervisor/claude/`, the answer schema, the untrusted-text
  rule), logs in with the hub's `CLAUDE_CODE_OAUTH_TOKEN` as a lean run does, and gated by `[agents.claude]`'s allowlist: an uncovered repo
  runs opencode with a logged reason. Claude's own failures — not logged
  in, not installed, rate-limited, timeout, OOM, a schema-invalid answer
  — wait on the case — or, for the `epic`, `piece` and `finding` kinds,
  on the item — with the reason and a `runner unavailable` alert
  instead of falling back; the first two rate limits each schedule one
  clamped retry (1m–1h out, with jitter), and a third waits for you.
  Supervisor proposals record what the run spent — `usage`
  tokens/cost/turns — and `harness` (`lean` or `opencode`), on state and
  the hub API. `[agents.<name>]` models are validated at load: a
  malformed `provider/model` name now refuses the config instead of
  passing through. A tutorial for the per-kind workflow is a possible
  follow-up; the README's config reference covers it until then.
  - Spec: `openspec/changes/add-claude-code-as-a-supervisor-backend/specs/supervisor-claude-backend/spec.md`
- The lean agent takes a PR's next step by hand (lean-pr-tasks):
  `[agents.claude] tasks` lists what it may take (`issue`, `feedback`,
  `ci`, `rebase`; default `["issue"]`, so nothing changes until you list
  more). Each task has its own prompt and runs on the PR's head. A PR task
  can end `nothing` when there was nothing to change, which the hub checks
  on GitHub (green checks, a current branch, every open thread answered);
  `done` needs a push that keeps every commit the branch had. A lean
  `feedback` run leaves the feedback-triage 1.1.0 artifact the toolkit
  would, checked against the PR's review threads; a list over 100 entries
  is refused, and a read that fails leaves the outcome unknown.
- Every run record says what ran it and how it went (run-record-harness):
  `harness`, `model`, `result`, `pr`, `end_head`, and for feedback `round`
  and `dispatch_correlation`, on state, `gh-hud runs -json` and the hub
  API. Lean runs now record their usage from the log.

- A fleet rollout drains a machine only for changes that reach it. For a
  range beyond tool pins, gh-hud asks the machine what would change there
  (`fleet-apply --plan`), and asks the dotfiles repo's
  `ansible/fleet-ansible-plan` whether Ansible has anything to do for it.
  Docs, another role's files or a gateway playbook used to drain every
  machine. A machine that can't answer drains, as before.
- A busy machine no longer holds up a fleet rollout: while it waits for its
  agents, idle machines after it, and ones that need no drain, go ahead one
  at a time. The first machine in the order is still the canary, and the hub
  still goes last.
- `gh-hud release` and `gh-hud release approve|reject` take `-json`
  (#581), like the other subcommands. It never asks: without `-y` it
  prints the release plan or the waiting run, for a program to read; with
  `-y` it cuts, approves or rejects too and adds what came of it.
- `[dispatch] lean_max_run` (default `"4h"`) sets how long a lean agent run
  may take before gh-hud stops it (#682). The cap used to be fixed at four
  hours. A run it stops names the cap it hit (`stopped after 2h0m0s`), and a
  config reload applies a new one to runs still going.
- MCP agents can enroll an epic (#916): `hud_epic_enroll` takes an epic
  ref, `owner/repo#N` or its issue or PR URL, and enrolls it through the
  hub as `gh-hud epic` does. A repeat enrollment changes nothing
  (`already_enrolled` says so); the answer carries the epic's state and
  its plan id once a plan exists, and `hud_status` shows the epic from
  then on. Read-only servers leave the tool out. Enrolling only starts
  planning: approving the plan and clearing its gates stay with you;
  there is no MCP tool for either.
- A fleet rollout holds a machine whose commit range moves its static IP
  (#603): applying it over ssh would cut the connection partway through.
  The machine reads `held` with the change under its row, the header chip
  says `fleet ! lap1 needs you`, and one notice says how to go on. The
  rest of the fleet rolls out; `gh-hud rollout retry-held` (or a second
  `r` press in the fleet view) lets the change through once it's moved by
  hand — `gh-hud rollout retry` stays failures only. The hold survives a
  restart.
- The release gate (#829): a release you cut through gh-hud gets past its
  environment's required review without a trip to GitHub, when every rule
  holds (see "The release gate" in the README). Cuts send a `nonce` input
  when the release workflow declares one and find their run by it. Any
  other release run waiting on a review shows in the Releases pane and the
  menu bar with why, notifies you, and is approved or rejected there or
  with `gh-hud release approve|reject`; MCP lists it under `releases`.

- Every row of the Mac app's Plan pane has actions, as in the other panes.
  - Cases, epics and their pieces open on GitHub with a double-click and
    have a right-click menu; ⌘D starts an agent on the selected row.
  - An escalated case shows its reasons in full and a button per case
    action (#322). A comment is shown and confirmed before it posts, and
    an action with an undo window offers Undo.
  - A plan row's menu has the run commands (watch, re-check, transcript).
  - "and N more" under an epic now shows the rest.
- A case left to you says why (`Case.note`): nothing was drafted, you
  rejected the answer, or what approving it did. The Mac app and the TUI
  show it.
- `hide_waiting = true` on a `[[dispatch.issue.by_label]]` rule leaves its
  issues off the Plan while they wait for their next trigger
  (`ran; waits for its next trigger`), such as the weekly `dewey-distill`
  issues. They show again when due, running, held or needing you.
  - Only the Plan views change; auto-dispatch still walks every row.
- The hub's `max_concurrent = 0` keeps every dispatch off the hub, so
  agents run only on the `[[machines]]` workers. It used to be clamped to
  the default 2.
  - Placement skips the hub ("no slots (max_concurrent = 0)"), and a
    dispatch aimed at it is refused.
  - Upkeep, drains and fleet rollouts still run on the hub.
  - Tasks only the hub runs (such as `issue@claude` with no `machines`)
    and items whose labels every worker excludes wait until a machine
    takes them.
- `issue@claude` runs on worker machines, not just the hub.
  `[agents.claude] machines = ["mini2"]` names where it may run, and none
  set is the hub, as before.
  - On a worker the run gets a tab in that machine's herdr, which shows its
    log. gh-hud checks the run over ssh, since herdr doesn't see a headless
    agent. Cancel and the four-hour stop signal the run's process group
    there.
  - The login check runs on the machine the run is placed on.
- **Wrap Up First…** on a due release's case opens an epic that ends in the
  release (#558, slice 3 of #548).
  - It opens "Release <repo> <tag>" with the wrap-up issues and a
    human-gated release piece, blocked by them, as sub-issues, and enrolls
    it. Its plan waits for your approval as usual.
  - No agent ever starts on the release piece. When it's ready, the epic
    row offers **Cut Release <tag>…**.
  - gh-hud closes the release piece once the tag is released, and the epic
    finishes as usual.
  - New owner-only `WrapUpRelease` RPC; the agent token is refused.
- A `release_due` case says when a repo in ship's `repos.yaml` should
  release (#550, slice 2 of #548).
  - A repo is due when it has enough user-facing unreleased commits and
    either too many commits or too old an oldest one. The thresholds are
    `repos.yaml`'s `release` rules (`max_ahead`, `max_age`, `min_changes`,
    `off`), defaulting to 20, 14d and 1.
  - With the supervisor on, it answers with a release and its tag, or what
    to wrap up first. The answer is a desktop alert, and **Cut Release…**
    on the case opens the release sheet with that tag.
  - The hub never runs a release action (`ExecuteCaseAction` refuses it).
  - New `SnoozeRelease` RPC holds a case for 1 to 90 days or until the next
    release. The agent token may call it.
- **Cut Release…** in the Mac app's Releases pane, and
  `gh-hud release <owner/repo> [tag]`, release a repo in ship's
  `repos.yaml` from gh-hud (#549, slice 1 of #548).
  - The plan suggests the next tag from the conventional commits since the
    latest tag, and runs the checks `gh ship release` makes.
  - The hub plans again at the moment of release. It refuses if a check
    fails or the default branch moved since you looked. Otherwise it runs
    the repo's release workflow with the tag.
  - New API: `ReleasePlan`, a read the agent token may call, and
    `CutRelease`, which is owner-only: the agent token is refused at both
    the listener and the handler, and MCP has no tool for it.
- Claude Code can work an issue (`internal/dispatch/lean.go`,
  `[agents.claude]`): the `issue@claude` task runs it headless on the hub
  with one short prompt instead of a uf command, on the CLI's own login. By
  hand only, and only in the repos the table lists. See "Lean agents" in
  the README. Wire: `Run.agent` (field 31).

- Auto-merge lands stacked PRs (`internal/dispatch/automerge.go`). A PR
  whose base is the head branch of another of your open PRs in the same
  repo usually has a base with no rules, so GitHub can't arm auto-merge
  and gh-hud skipped it: an approved, green PR stacked on `release-cut`
  (jflowers/gh-hud#555) waited for a manual merge. gh-hud now merges such
  a PR into the PR below once it's approved, has no open threads, is
  `CLEAN`, and its checks ran and all passed; a head with no checks yet,
  or one still running or cancelled, waits. Hold labels, drafts,
  conflicts, agents and run holds apply as before. PRs carry their base
  branch (`base_branch`, field 71 of `Item`) for this.

  Backward compatibility: a hub on this version merges stacked PRs it
  used to leave alone; one that should wait needs the hold label. Clients
  built before this version ignore `base_branch`.

- Patch state per machine in the fleet view (#259, `internal/fleet/patchstate.go`).
  - **Source:** every 15 minutes the coordinator reads each machine's `fleet_*` patch metrics from its own node_exporter (`curl 127.0.0.1:9100` through the fleet runner).
  - **What shows:** OS, pending and security updates, a pending reboot, the last patch and its epoch, and failed runs or rollbacks.
  - **Thresholds:** a machine past one of the fleet monitor's patch alert thresholds is flagged with why. The thresholds are the same ones: security or macOS updates for 7 days, a reboot for 3, held-back versions for 7, no patch for 14, a failed run or rollback.
  - **Restarts:** when each condition was first seen is kept in `fleet.json`, so a hub restart doesn't reset the clock.
  - **Where:**
    - the fleet view, as a "patch:" line under each machine;
    - `gh-hud rollout`;
    - `hud_status` (`patch` per machine);
    - `hud_attention`'s new `fleet` section, with the machines past a threshold and a failed or paused rollout;
    - the Mac app's Patch column and its machine detail;
    - Android's fleet list.
  - **Wire:** `FleetMachine.patch`.

- fullsend's work is assigned to you (`internal/dispatch/assign.go`).
  When gh-hud posts `/fs-code` on an issue, for an epic piece or from the
  comment command, it assigns the issue to you. When fullsend's code agent
  opens the PR for an epic piece, gh-hud assigns that PR to you once, so
  unassigning yourself sticks; a PR someone else opened for the piece is
  left alone. An assigned PR comes in through the `assignee:@me` search,
  which has no time window: before, a coder-bot PR was seen only through
  the queue sweep, so a piece PR quiet for longer than
  `queue_window_hours` (often one waiting on you) left the refresh, and
  the uf review gate, its cases and auto-merge stopped acting on it.
  Assignment is best effort: a refusal is an epic note and `assign_error`
  on the post's History entry, which the Mac and Android apps show as
  `not assigned to you`, never a failed post. A PR GitHub won't assign is
  tried on 3 status checks before it's left alone. fullsend's workflows
  don't run on assignment.

- The drift check now finds user-owned scaffold files that have fallen
  behind the release (`internal/toolkit/drift.go`). A tool's `stale_paths`
  (`stale_paths = [".opencode/agents/"]` beside `force = ["--force"]`)
  narrows its forced pass. Each forced init runs on its own over the
  scratch tree. Only changes under those paths count as stale, and
  everything else force rewrote is reverted. That covers files a repo
  customizes on purpose, like uf's review and model matrices,
  sibling-repos and the `-custom` packs. A target's `accept_stale` lists
  the files it customizes on purpose (get-out's `divisor-curator.md`):
  they show as accepted, not stale, and a fix leaves them alone. Stale
  files now count as drift. A stale-only target is announced, it's
  `Fixable`, and its fix refreshes the stale files (the PR is held for a
  look). A tool that sets force is noted verified at the pin only once
  its forced pass ran. Before this, jflowers/get-out read as matching uf
  0.26.0 with April agent definitions: uf had no forced pass, the plain
  init skips existing agents, and the clean result was recorded as
  verified. Rollout order: an older gh-hud refuses a manifest with a
  key it doesn't know, so the dotfiles manifest must not set
  `stale_paths` or `accept_stale` until every hub runs this version.
  A fix that refreshes stale files skips the shrink guard for them
  (the fix flow has no `--allow-shrink`); shrink elsewhere is still
  refused. The unknown-key error now says to upgrade.

- The fleet rollout runs the OS layer (#258, `internal/fleet/ansible.go`).
  A commit range that changes `ansible/` in the dotfiles repo, or one that
  can't be read, puts each machine in a new state, `patching`, after its
  drain and before its `fleet-apply`. Meanwhile the hub runs the repo's
  `ansible/fleet-ansible <machine>`, exported at the target commit from its
  dotfiles clone. A `fleet-ansible: FAIL` verdict, or no verdict, fails the
  machine and pauses the rollout like a failed apply; a run past gh-hud's
  3-hour bound fails the same way. The verdict shows
  under the machine in every client (`ansible_note`), and `hud_rollout`
  has it. `[fleet] ansible = "off"` turns it off. jflowers/dotfiles#263
  holds the script: `site.yml`, `patch.yml` once per `patch_epoch`, and
  `patch-rollback` on a failed patch.

- A GitHub review request is a review ask (`internal/model/reviewask.go`).
  In `fullsend-ai`, a pending request for your review, or a re-request
  after you've reviewed, by someone with the triage role or above puts the
  PR in the Queue as a mention asking for your review already did, bot
  author or not. Before, a request only listed the PR under Review, so a
  re-request on a bot's PR (fullsend-ai/fullsend#10410) started nothing.
  Requests are read from a `user-review-requested:@me` search beside the
  mentions one; the rules view says "requested your review" for them.

- gh-hud never names itself in the `unbound-force` or `zero-dot-force` orgs
  (`internal/nameguard`). It refuses comments, replies, issues, labels, PR
  text and commit messages there that match `gh[-_ ]?hud`, rewrites the
  agents' Dewey learnings before a learnings PR into those orgs, and tells
  every agent dispatched there (an instructions file passed through
  `OPENCODE_CONFIG_CONTENT`) never to name it or file website documentation
  trackers for its features. The epic progress-block markers are now
  `<!-- epic:status -->` / `<!-- /epic:status -->`; the old `gh-hud:status`
  ones still read. It doesn't cover the escalation playbook dotfiles
  installs, the uf toolkit's own prompts, or an `OPENCODE_CONFIG_CONTENT` a
  pane already sets (a guarded dispatch replaces it); scrubbing learnings
  needs `perl`.

- Supervisor case actions (#322). An `escalate` decision can carry `actions`:
  typed, executable steps alongside its prose options. Six kinds run against
  the case's repo — `rerun_workflow`, `rerun_check`, `post_comment`,
  `reinspect`, `noop_push`, `dispatch`. Structural asks (merge, close, branch
  protection, gate rules) have no kind and stay prose. Actions run only for
  the hub's owner — the agent token is refused — and every attempt, taken or
  refused, goes to the hub's execution audit.
- All three surfaces execute them. The TUI's Plan tab shows numbered
  keybinds under the decided case's line, draws an `undo [u]` line while an
  undo window stands, and `u` cancels it. The phone's Plan shows chips under
  the case summary, and a snackbar with an Undo button while a window stands.
  MCP agents read the actions in `hud_cases` and run one with
  `hud_case_action`, or stop it inside its window with `hud_cancel_action`.
  Immediate kinds run at once; `noop_push` and `dispatch` answer
  `pending_undo` and commit only when their undo window — about five seconds
  — closes uncanceled.

  Backward compatibility: `Decision.actions` is an additive, optional
  repeated field (proto3), so older hubs and clients ignore it; clients that
  never render actions behave exactly as before — empty or absent actions
  render the card they always did — and decisions without actions are
  unchanged. The hub API only adds the `ExecuteCaseAction` and
  `CancelPendingAction` RPCs; no existing call changed. `hud_cases` gains an
  `actions` array that old snapshots never carried. The supervisor prompt's
  third answer format (escalate with `actions`) is additive too: decisions
  without actions parse as before.
- Supervisor dispatch review (#414, #480). A fullsend case's supervisor can
  answer `{"kind": "dispatch", "task": "review"}` to start gh-hud's uf review
  on the case's PR, which acts as the maintainer's review. It runs as the uf
  review gate does on `ready-for-merge`: changes requested posts `/fs-fix`
  with the findings, and a clean review approves as you. The dispatch runs at
  once — no approval step — but only while the case is open with the facts
  the supervisor saw: a closed case, a moved head, or a PR gone from the
  latest refresh refuses it, and the refusal lands in the case's note. The
  Plan tab shows `dispatched review (supervisor)` while it runs.
- Review asks in `fullsend-ai` (#358). A PR whose newest mention of you asks
  for a review enters the review Queue in any repo outside
  `[dispatch.review]`'s `exclude_repos`, whoever acted last, chore or not;
  with `auto = true`, auto-dispatch reviews it. The mention must come from an
  org member with the triage role or above on the repo and read as an ask; a
  slash command naming you doesn't count. Your review answers it, and only a
  new mention asks again. Asked reviews have no round limit. Repo roles are
  trusted for an hour once looked up, and only a PR's last 30 comments and 30
  reviews are read for asks.
- Stall sweep (#359). Some stops rest on something gh-hud recorded rather than
  on GitHub: a gate review that left no verdict, a `/fs-fix` that left the
  head where it was, a run that failed or ended unclear on an unchanged PR.
  Every 15 minutes, a PR that has sat at one of these for 6 hours with nothing
  running is read again and, unless your approval already stands on its head,
  retried once per head (once per PR state, for a run). A second stop is
  yours. Supervisor cases, round caps, fullsend's spent fix runs, the human
  gate, a run that asked a question and a run that left work are left alone.
  The stage says when the retry is due and when it was made, each retry is a
  notice, and retries are kept in `recoveries.json` in the state directory.
- gh-hud follows a `/fs-fix` it posts to its fullsend fix run (#425), the
  run of `fullsend.yaml` the comment started, and reads its `dispatch / Fix`
  job instead of waiting a fixed hour. A running fix waits with no limit. A
  failed, cancelled or timed-out fix needs you, and the stall sweep posts
  `/fs-fix` again on its next look. A fix that finished without moving the
  head, or no fix run 10 minutes after the post, needs you and isn't
  retried. An unreadable or ambiguous match falls back to the 1-hour timer.
- `superseded` run status (#356, glyph ⊘). A run gh-hud cancels because it's
  no longer needed (new commits, PR merged) was stored as `failed`; it's now
  `superseded`, and one that left work behind is `left-work`. `hud_runs`,
  `hud_run`, notifications and the apps show it, muted, and the apps clear
  its tag after a day, as for `ok`.
- A `needs_person` ci finding (#484) for a check only a person can pass, such
  as a fork PR's `/ok-to-test` gate or a deployment approval. While it holds,
  the PR stops at `needs a person: <check>` and no `ci` agent starts,
  however often it's touched; a new head, base commit or set of failing
  checks lapses it. The supervisor can record it, and so can a `ci` agent's
  `gh-hud-finding:` line.
- fullsend's protected-path PRs reach the uf review gate (#332). fullsend
  labels a PR that touches a protected path (`Makefile`, `scripts/`,
  `skills/`, …) `requires-manual-review`, never `ready-for-merge`. When
  fullsend's newest review of the head doesn't ask for changes and every
  finding is resolved, the gate runs as on `ready-for-merge`, and its
  approval, posted as you, is the one fullsend waits for. Otherwise the
  supervisor's case opens, as before.

### Changed

- Your PR that only a merge by hand can land shows as needing you, not as
  waiting. A review bot that may never approve a change labels the PR
  `waiting on you`; once its checks are done and a required approval is all
  that blocks it, the plan says `merge by hand: the reviewer can't approve
  this`. A PR without the label still waits with `needs approval`.

- A drafted review reply now holds for the PR's head and the last comment
  of each review thread waiting on you, not the PR's updated time
  (re-draft-review-replies-only-when-a-wait, #1031). Labels, CI, reactions
  and comments elsewhere on the PR no longer re-draft it; a push or a new
  comment in a waiting thread still does. After upgrading, each waiting PR
  is re-drafted once (its stamp changed shape).

- A lean run's prompt keeps untrusted text apart (#679): its system
  prompt says that what the agent reads from GitHub is data, not
  instructions; a resumed issue run's note on what an earlier run left
  goes in on one line, fenced in `<untrusted>` tags it can't close; and an
  item whose repo, number or URL isn't GitHub-shaped gets no prompt.

- `Gaze Gate` judges what a pull request changes, not the repo's totals. It
  is now gaze v2.11.0's reusable gate: it scores the PR and its base commit
  and fails only on a function the PR added with a CRAP or GazeCRAP score
  over 15, or made worse while over 15 (`baseline.*` in the new
  `.gaze.yaml`). The whole-repo CRAPload (235) and GazeCRAPload (71)
  ceilings are gone, so a small shift in a repo total no longer turns a PR
  red. A new `Base coverage` job tests the base commit alongside the PR's
  tests; `CI OK` fails when it or the gate doesn't pass on a code PR. The
  Gaze AI report moves to v2.11.0 too.

- The supervisor's answer can be one bare JSON object: with no fence, the
  whole trimmed final message is the answer exactly when it is one JSON
  object. The fence stays preferred; prose, a second object or a non-object
  is still refused. An over-long summary clips to 300 characters with a
  `… [clipped]` note instead of refusing, for supervisor and release
  answers alike; every other bound refuses as before (#1030).
  - Spec: `openspec/changes/don-t-lose-a-valid-supervisor-answer-to/specs/supervisor-answer/spec.md`
- Gaze and vibe-check now block a merge. `CI OK` needs two more jobs on code
  pull requests: `Gaze Gate`, which fails when CRAPload or GazeCRAPload goes
  over main's own numbers, and vibe-check's `structural-gate`, moved into
  `ci.yml` from its own workflow. Both used to fail without stopping
  anything. The Gaze AI report stays, for reading only.
- A dashboard refresh costs far fewer GraphQL points. It read the first and
  last comment of up to 50 review threads on every PR, resolved or not, which
  was most of the cost; now it reads them only for unresolved threads. With
  `my_prs_everywhere` on, it no longer searches your orgs for your PRs a
  second time. The dashboard shows the same things.
- The Review section lists only PRs that request your review by name, or
  that you're assigned. It used to include every PR requesting a team you're
  in, which CODEOWNERS can add to most PRs in an org, so requests meant for
  you were hard to find and each refresh read pages of PRs to list them.
- Cut Release (the Mac app and `gh-hud release`) releases the newest
  green commit, as `gh ship release` v0.14.0 does (#771), so a repo that
  gets commits faster than its CI finishes still releases.
  - The CI check judges only the release workflow's `ci_checks` when it
    passes them, each needing success as ship's preflight does. Unrelated
    green runs on the commit, such as issue automation, no longer pass it.
    Without `ci_checks`, the old rule stays.
  - The plan walks back first-parent from HEAD, at most 30 commits and
    never to the latest tag, and lists the commits it passed over and why.
  - A commit older than HEAD is released from a `ship/release/<tag>`
    branch, deleted once the run shows up, or when none does or the
    dispatch fails; a branch it can't delete is reported. A `tag-`,
    `npm-` or `cue-release.yml` caller pinning ship older than v0.14.0 can
    release only HEAD.
  - A pin gh-hud can't read — a bare SHA without the `# vX.Y.Z` comment,
    a prerelease or branch ref — passes the check with a note saying so:
    gh-hud can't tell how old it is, and ship's preflight decides in the
    run.
  - New commits on the branch after you plan no longer refuse the cut;
    the planned commit leaving the branch does.
  - `CutReleaseRequest` gains `sha` (jflowers/ship#74); `head` keeps its
    meaning, so an older CLI or Mac app still cuts against a newer hub:
    it plans the branch HEAD it sends, and refuses when that HEAD's CI
    hasn't passed, exactly as before.
- Review and feedback each stop auto-dispatching on a PR after 3 rounds by
  default, up from 2. An explicit `max_rounds` still wins.
- No round limit on reviews in `fullsend-ai` (#357), where a maintainer who
  has reviewed a PR is bound to see it through. Auto-dispatch keeps reviewing
  such a PR past the limit, even past an explicit `max_rounds`, and the rules
  view drops "Under its round limit" for it. Feedback on someone else's
  `fullsend-ai` PR keeps its limit, and so does every other org (3 by
  default).
- A review that posted nothing isn't a round (#345). It still stops the PR as
  `last run failed` until the PR changes, so it doesn't retry in a loop.
- Feedback is offered only while something is left to answer (#344): a
  thread whose last word isn't yours, a reviewer acting after you, an open
  bot thread, or a bot asking for changes. A standing changes-requested
  decision with every thread answered no longer counts, so such a PR offers
  review only and can't be queued for feedback; the Start dialog still
  starts it by hand.
- The review Queue leaves out someone else's PR when your approval stands on
  its head (#461), however often its author replies; new commits make it due
  again. The wire carries it as `Item.my_approved_at`.
- An issue a `by_label` rule matched whose last run went well waits for its
  next trigger (`ran; waits for its next trigger`) instead of needing you
  (#481). The trigger comment starts it again.
- The explain view lists only the `[comments.*]` commands whose `orgs` or
  `repos` cover the item's repo (#423).
- POSIX shell quoting now has one implementation, `internal/shellquote`
  (#755): `lean.Quote`, dispatch, slacknotify and the CLI's `shellWord`
  delegate to it — no behavior change, byte-for-byte identical output.

### Fixed

- The supervisor council's vendor check no longer hands every delegated
  decision back to you on common setups (#1179). Model names may have more
  than one `/`, as gateways' do, and their vendor is the maker, not the
  gateway. A kind on Claude Code counts as `anthropic` with a bare name like
  `opus`, and the check reads the model that ran when a repo Claude doesn't
  cover falls back to opencode. With `[supervisor] model` unset the vendor
  can't be known, so delegated kinds still come to you; config load now
  warns about it.
- A cancel that lands while a local lean run's launcher sets its stop trap
  is no longer lost when the machine stalls the launcher for over a second
  (#1173). The witness that records such a stop used to exit by itself
  after a second, so a stop after that went unseen and the agent ran on; it
  now lasts until the launcher kills it, and ends within a tenth of a
  second if the launcher is gone. This was the flaky
  `TestScript_StopWhileTheTrapIsSet`.
- Council reviewers no longer answer in the supervisor's format (#1182).
  They ran as the supervisor's agent, whose instructions allow only its own
  answers, so replies from models that follow them, GPT's among them, were
  refused and the council could never agree. Reviewers now run as
  `hud-reviewer`, with the same read-only permissions and no
  `second_opinion` tool.
- The check on which commands an opencode supervisor run used works. It
  looked for an event opencode doesn't write, so it never saw one. opencode
  now also stops redirects, variables, `--jq` and `--template` before they
  run, and a command it denied doesn't count against the answer. On both
  harnesses the supervisor may use more flags that only read: `--json`,
  `--limit`, `--state`, `--job`, `--log`, `--name-only`, `--workflow` and any
  `--branch`.
  - Spec: `openspec/changes/add-claude-code-as-a-supervisor-backend/specs/supervisor-claude-backend/spec.md`
- Supervisor runs on Claude Code give answers gh-hud can use (#1166, #1167).
  They now get the supervisor's instructions, which only opencode runs did. A
  command outside the read-only set is refused when Claude tries it, with the
  reason, instead of voiding the finished decision, and the run has no other
  tool that acts. An answer may have prose around its one JSON block. A refused
  answer's retry resumes its session; before, the CLI turned it down. After
  three unreadable answers in a row the case waits for you. `gh issue list`
  and `--comments` join the read-only set, and the release brief lists the
  unreleased commits instead of asking for `gh api`.
- A council reviewer whose opencode finds its database locked runs once more
  (#1186). Reviewers start at the same moment, and when one lost that way
  the whole council escalated. Only a run that failed before it began is
  repeated; every other failure still fails the reviewer at once.
- An epic that mixes a checklist with other mentions can be read again
  when some checklist issues aren't its sub-issues. The planner's brief
  left those issues out, and a plan that placed one was refused with
  `… isn't mentioned in the epic`, though the body named it. The planner
  now gets every ref the body mentions.
- A failed remote command's error no longer ends with a bash job-control
  notice such as `[1]- Exit 1 bash -lc "$1" < /dev/null` (#1085). The
  ssh wrapper that gives each remote script its own process group let
  bash report a background job's exit on the wrapper's own stderr, which
  ssh carried into the error. The wrapper now silences its own stderr
  once the script and its stdin-watcher have started — both keep the
  real stderr — so an error holds only the command's own output, while
  cancelling still ends the whole group. SC-004's 2s gate now asserts
  only outside `go test -race`, whose slowdown it was measuring instead
  of the code; the goal, the result-match and the heap checks are
  unchanged.
- An epic planned from its sub-issues or task list alone now carries the
  rules its body writes down, so its agents are told them. They were read
  only when the supervisor planned the epic. The rules are the list items
  under a heading or bold line such as `**Rules for every piece**`; more
  than 24, one over 500 characters, or a rules section with no list fails
  the read instead of leaving a rule out.
  - An epic you already approved keeps its approval and its plan without
    rules until it is read again. The rules then count as a change, and the
    plan waits for your approval: run `gh-hud epic reread owner/repo#N`,
    then approve it.
- Lean run logs on the hub no longer pile up or spike its memory (#671).
  The state dir's `logs/` keeps the newest 50 lean logs and their exit
  status files, never pruning a run still going, and a finished run's
  log is judged as it streams, from the hub's disk or a worker's over
  ssh, instead of read whole.

- A PR no longer stays stuck at "ran, nothing changed" when the failing
  check that held its review clears. Passing on a re-run doesn't update the
  PR, so auto-dispatch saw nothing new and never reviewed it again. It now
  reviews once more when every check passes on the commit it last reviewed.
- Reviews of this repo block only on the quality gates `CI OK` needs, the
  Gaze Gate and the Structural Gate (`.uf/quality-gates.yaml`). A Gaze AI
  Report whose runner died used to turn an approval into a change request,
  though `main` doesn't require it.

- A correct supervisor answer is no longer lost to formatting (#1030). On
  2026-12-26 the supervisor correctly answered a release case — release
  `v0.8.1` — and gh-hud refused both attempts: the first for a summary over
  300 characters, the retry for dropping the json fence, and the escalation
  showed only the second refusal. When both attempts are refused, the case
  now shows both — `refused: <first>; retry refused: <last>`, each piece
  held to 200 bytes — in its summary and note.
  - Spec: `openspec/changes/don-t-lose-a-valid-supervisor-answer-to/specs/supervisor-answer/spec.md`

- A lean run on the hub that traps or ignores SIGTERM no longer outlives
  a cancel or the `lean_max_run` cap. Both sent only SIGTERM, which the
  run's wrapper traps until the agent is gone, so a wedged agent kept its
  checkout and slot. The group now gets SIGKILL once the first SIGTERM
  is 15 seconds old, as a worker's run already did. A cancel from before
  a hub restart gets the same grace from the restarted hub's first check.

- Cancelling a lean run just as it starts now stops its agent within
  seconds. bash 3.2, macOS's `sh`, could throw the stop away while the
  launcher set its trap, or put it off until the agent had ended, so the
  agent worked on until the hub's SIGKILL.
- A lean run that exits without the CLI's result says why: its failure
  reason carries what claude wrote to stderr (`claude exited 1 without a
  result: Error: Invalid API key`), wherever a run's failure reason
  shows. The reason used to be only the exit code; the stderr sat in the
  run's log, which nothing showed (#675).

- A lean run on a worker whose dispatch is cancelled while the hub waits
  for its launcher now says so (`stopped waiting for the launcher on …:
  context canceled`), wrapping the context's error, instead of reporting
  that the launcher didn't start like a launch failure (#750).

- A scaffolding tool's pin moved by a hand-made dotfiles PR now rolls out
  to the repos. The toolkit only proposed releases newer than the pin, so
  a pin bumped outside a rollout left every repo on the old version with
  no rollout to re-scaffold them. The status check now starts a rollout at
  the pin when repos gh-hud scaffolded before are behind it, unless the
  tool is rolling out or a rollout at that version exists or was
  dismissed. Dismissing any rollout, not only a proposal, keeps it from
  coming back.
- The Start dialog in the Mac app offers lean agent tasks such as
  `issue@claude`. The hub's explanation of an item, which the dialog
  lists, held only the opencode tasks, while the agent menus and the queue
  already offered the lean ones. A lean task shows its base task's rules,
  its CLI and model as the command, and that auto-dispatch never sends it.
- A failed GitHub login lookup is retried on the next refresh. The hub
  used to keep the first lookup's error, so a brief network or GitHub
  failure as it started left every later refresh failing in its `user`
  section, with nothing fetched, until the hub restarted.

- Retrying a toolkit rollout opens the PR an earlier try couldn't. A repo
  whose branch was pushed before `gh pr create` failed (a rate limit, say)
  read `already open` with no PR, so it never landed and the rollout never
  finished. The branch stays as pushed, and its own files decide the hold.

- A chore PR (learnings, toolkit or distill) no longer waits for good when
  GitHub can't list its files. The check ran once per commit even when a
  rate limit cut it off, so the PR was never approved until the hub
  restarted, and its toolkit rollout never finished. Now it runs again on
  each refresh until GitHub answers, and the failure is reported once.

- The deferred cleanup of a cut's `ship/release/<tag>` branch escapes the
  tag in the delete path (#850), defense in depth: a tag carrying a slash
  could have injected path segments and steered the delete at another
  ref. Valid tags are unchanged — `ship/release/v1.10.0` deletes exactly
  as before.

- A lean dispatch to a worker refuses to write its launcher through a
  symlink in `~/.local/state/gh-hud/lean` (#758), and says so:
  `run.jsonl.sh: is a symlink, not writing through it`. It left that to the
  shell's `set -C`, which POSIX lets follow a dangling link, so the write
  could create the link's target outside that directory.

- A drift fix PR closed without ending the drift no longer blocks a new
  fix. The drift check used to keep its link until the drift went, so
  `gh-hud toolkit fix` refused with "already has a fix" for good. Now a
  check drops the link of a PR that is closed or merged, and the repo
  can be fixed again. A PR gh can't answer for keeps its link.

- A repo's one-open wrap-up epic guard now holds across the GitHub I/O
  that opens it, so a retry cannot double-open (#630). The check used to
  happen under the dispatcher's lock, released before the minutes of
  GitHub I/O that post the epic, so a retry after a partial failure — or
  two overlapping attempts — passed it. The dispatcher and the hub each
  keep a per-repo in-flight guard across that I/O, a retry reuses the
  open issue of yours already carrying the release piece's or the
  epic's title instead of posting a duplicate (a failed lookup fails
  closed), the wrap-up's repo and tag are validated before a
  GitHub request is built from them, and the Mac app disables
  **Wrap Up First…** while its repo's wrap-up is opening.
  - Spec: `openspec/specs/wrapup-epic/spec.md`

- A Claude run on a macOS worker that ended at once could show as running,
  and hold its slot, until its four-hour limit: the launcher's stop could
  miss the `tail` that shows the log, which then ran on.

- A lean run on a worker that traps or ignores SIGTERM is now killed
  (#760). A cancel, or the `lean_max_run` cap, sends its process group
  SIGTERM as before, then SIGKILL once a 15-second grace is over. Before, such
  a run kept going on the worker after the hub had marked it finished.

- A `release-snoozes.json` that doesn't parse is no longer lost to the
  next snooze (#567). The hub already logged it and held nothing, but the
  next snooze rebuilt the file from that empty read and every standing
  snooze in it was gone for good. The hub now keeps a copy in
  `release-snoozes.json.bad` first, as it does for `state.json`, and says
  so in the log line. A file that's there but can't be read at all leaves
  nothing to copy, so snoozing refuses until it reads again.

- Snoozing a release no longer stalls the rest of the hub while it reads
  and writes `release-snoozes.json` (#563). The dispatcher's lock used to
  be held across both, so case refreshes and train updates waited on the
  disk. The snooze now does its file work under a lock of its own, which
  keeps two snoozes from losing each other's write.

- A lean run whose `logs` directory under the state dir has vanished
  since the hub started is refused up front naming the missing directory
  (`logs directory <path> is missing: …`), instead of failing with an
  opaque `no such file or directory` that blamed the run's log file
  (#678).

- A restarted hub no longer stops a local lean run it finds past
  `lean_max_run` on the strength of the pid alone (#657): a reused pid
  meant the TERM could land on an unrelated process group, or the run's
  record never finished. The hub now records a local run's process
  identity (its start time) at launch. A run the hub itself started — at
  or after the hub's own start — is stopped by the plain cap; a run an
  earlier incarnation left behind is stopped only while that identity
  still matches the pid. When it can't be verified —
  mismatched, missing or unreadable — the hub signals nothing, logs
  `dispatch: lean reap suppressed kill: …` with the reason, and finishes
  the record (`identity unverified after restart and process gone`)
  instead of leaving it stalled. On a platform that can't supply identity
  at all, the automatic stop applies only within
  `min(2 × lean_max_run, 30 minutes)` of the hub's start. An explicit
  cancel still signals without the identity check, but refuses a pid
  outside the sane range — one or less, or above `2^22` — instead of
  signaling it. Remote-run probes are unchanged.

- A queued item missing from the refresh is no longer silent (#902): it
  was skipped on every pass with nothing in the log. The hub now logs
  when a section of the refresh starts coming back incomplete
  (`refresh section "assigned-prs" failed: rate limited`,
  `refresh section "queue-sweep" cut short: shown 50 total 87`), when
  its error changes, and when it recovers, not on every refresh in
  between. A check the refresh had nothing to ask about (`base-checks`
  when your PR searches failed, say) keeps its state; it used to be
  logged as recovered. A queued entry whose item the refresh doesn't
  carry — a hand start waiting its turn included — logs
  `queued <task> <ref> missing: not in the latest refresh` once, with the
  last fetch's failed and cut-short sections appended as context when it
  had any (` (refresh: assigned-prs failed, queue-sweep cut short
  50/87)`). The item's return logs `queued <task> <ref> back in
  refresh`, and an entry that leaves the queue while missing logs
  `queued <task> <ref> left the queue: started` or `left the queue:
  unqueued`. The dispatcher's lines are logged once per edge, never per
  pass; a hub restart may log a still-missing entry once more.

- `gh-hud release reject` said `rejectd` when it rejected a run's review;
  it says `rejected`.

- After a hub restart, `gh-hud choices`, `gh-hud dispatch`, the menus and
  Explain no longer report every remote machine as unreachable until some
  dispatch fills the reachability cache (#899). The hub's agents poll now
  checks reachability, so a machine that comes back is offered again without
  a dispatch attempt. Until the first check, no machine reads as unreachable.
  A check cut short by its deadline is no longer cached as "all unreachable".

- A Claude run on a worker machine shows as working until it ends. It
  showed herdr's guess from the log in its pane, usually "idle", and could
  have shown as blocked.

- A release plan names a `ci_checks` check that GitHub marked completed
  without a conclusion as `<name> completed with no conclusion` (#813). It
  read `<name> completed`, which looks like a pass; it still blocks the
  release, as it did.

- Auto-merge is turned on for your PR while its review is still due or
  running, so GitHub merges it on the approval. It used to wait for the
  review to end. Where CI is quick, the review started before gh-hud could
  arm the PR, and its low-severity advisories then started a feedback run
  that held an approved PR for a median of 18 minutes. An approval with
  advisories now merges without that run, unless the branch rules require
  resolved threads.

- Snoozing a release refuses more than 90 days (#559). A large `days`
  wrapped the snooze's duration negative, which the hub then took as a
  lift: one call could clear a repo's snooze instead of being refused.
- A cut whose `ship/release/<tag>` branch would run past GitHub's
  255-byte ref-name limit — a tag with a long enough pre-release suffix —
  is refused up front with a clear error, before any branch is pushed; it
  used to fail mid-cut with an opaque GitHub API error (#812).

- Auto-merge waits for the PR below before merging a stacked PR (#610).
  The merge lands a commit on the parent's head branch, which is a push
  for every purpose GitHub enforces: it took a parent sitting in a merge
  queue out mid-run, burning the queue's work, and mutated the branch of
  a held, human-gated or draft parent. The child now merges only once the
  parent is past all of those.

- A drift fix (`gh-hud toolkit fix`) may take 45 minutes, up from 10. The
  next `uf` release refreshes a repo's Speckit and OpenSpec files with a
  model at the end of `uf init`, which takes 6 to 9 minutes and may take
  30, so a fix could be cut off partway.

- Planning a release logs the walk back on the hub as it goes (#859),
  one line per passed-over commit (index, short SHA, why CI failed,
  elapsed), so a long walk no longer reads as a hang. The Go client's
  `ReleasePlan` deadline grows from 1m to 2m (the Mac app already
  waits 3m), sized from the measured worst case (~150 calls, ~45s at
  p95). Cancelled-job lookups per commit run concurrently (bounded at
  4) instead of serially. A GitHub secondary rate limit is retried
  once with a 1s backoff (deadline-checked) and named in errors
  instead of surfacing as a generic timeout.
- `issue@claude` starts on worker machines. herdr prints nothing when
  `pane run` works, which gh-hud took for a failure, so it closed the pane
  a second after Claude started and tried the next checkout.
- A GitHub app's review threads count as a bot's even when `known_bots`
  doesn't name it. CodeRabbit's counted as a person's and opened a "review
  threads" case that needed you, though no reply could be drafted for it.
- The Mac app builds with the Command Line Tools again: three views had
  taken up `@State`, a macro only Xcode ships.
- Tool rollout progress ("pin merged; the fleet rolls it out", drift,
  a finished or failed rollout) is a hub alert now, so the Mac app shows
  it and clicking it opens Toolkit. It used to post through osascript
  even while the app handled notifications, so it came from Script Editor
  and opened Script Editor. The phone leaves these out.

- Review asks no longer spend the GraphQL rate budget on PRs that haven't
  changed (#374, #379; `internal/model/reviewask.go`). A PR whose
  `updatedAt` and head are unchanged since its last read replays what
  that read found. Each search reads at most 20 changed PRs a refresh,
  newest first, and the rest wait for a later refresh. A stored read is
  dropped a day after the searches stop returning its PR. The mention
  pattern is compiled once per login, not once per comment.

- A rollout's summary says when machines get patched (#545). When a range
  changes `ansible/` and `[fleet] ansible` isn't `off`, the summary agent's
  brief explains the `patching` step: `fleet-ansible` runs on each drained
  machine before its apply, in the same rollout. Without that, a
  `patch_epoch` bump was summarized as patching "on the next coordinator
  pass".

- The uf review gate counts your standing review when uf review skips posting
  a duplicate (#335), so an approval that already stands on the head passes
  the gate instead of failing the run.
- The hub rescans its own checkouts every minute (#331), as it does a
  worker's. A checkout ghws added after `gh-hud serve` started was missing
  from placement, upkeep and `hud_workspaces` until a restart.
- uf's machine-local `local_paths` additions to `.uf/sibling-repos.yaml` are
  churn (#422): they no longer mark runs left-work or hold overlays, while
  any other edit to the file still counts as work. The restore script runs
  on macOS too (#460, #467).
- A burst of starts can't overfill a machine (#455). Starts on their way
  through preflight count against its slots, and the refusal says how many
  are starting: `max_concurrent reached on lap1 (1 agents running, 1
  starting, 2 slots)`.
- The explain view's failed chore rule says `it's a chore` (#456), rather
  than reading as if the PR isn't one.
- A malformed `ci_checks` in a repo's release workflow shows its parse
  error quoted and trimmed in the release check (#851): the workflow
  file is repo-controlled, and its error text could have pushed
  newlines or other control characters into the CLI or Mac line.

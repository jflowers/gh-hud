# gh-hud

A terminal HUD for GitHub things that need your attention: PRs awaiting your
review, your own PRs, issues, failed Actions runs, and unread notifications —
merged into one attention-ranked list. Built for iTerm2.

## Install

Requirements: macOS (clipboard and browser go through `pbcopy` / `open`),
Go 1.26+, and the [GitHub CLI](https://cli.github.com) logged in with
`gh auth login`. gh-hud talks to GitHub only through `gh`, reusing its auth;
it stores no tokens.

```
go install github.com/jflowers/gh-hud/cmd/gh-hud@latest
gh-hud            # interactive dashboard
gh-hud --once     # one-shot table with hyperlinks, then exit
gh-hud serve      # the hub alone, no dashboard (see "The hub")
```

From a checkout: `go install ./cmd/gh-hud` (or `go build -o gh-hud ./cmd/gh-hud`).

## Interactions (iTerm2)

| Action | Result |
|---|---|
| click row (or ⌘-click) | open in browser |
| ⌘-right-click | copy the URL to the clipboard |
| ⇧-click | copy `owner/repo#N` to the clipboard |

iTerm2 only forwards some modified clicks to apps. ⌥-click is reserved for
text selection, and ⌃-click / plain right-click open context menus, so those
never reach gh-hud. iTerm2 reports ⌘ as the meta bit, which is how
⌘-right-click works. Rebind with `url_click` / `ref_click` (choices:
`cmd+right`, `shift+click`, `shift+right`, `ctrl+right`, `cmd+click`). Run with
`GH_HUD_MOUSELOG=/tmp/mouse.log gh-hud` to log what your terminal actually
sends (clicks do nothing in that mode).

Keys: `j/k` move · `enter/o` open · `y` copy `owner/repo#N` · `Y` copy URL ·
`r` refresh · `a` agent actions · `+` queue an agent task · `p` Plan ·
`i` row's last run · `6` Agents tab · `9` Workspaces tab · `F` fleet rollout · `1-5`/`7-8` filter section ·
`0` all · `/` search · `?` help · `q` quit.

## Sections (header tabs, keys 0-9)

Tabs `6` (Agents), `9` (Workspaces) and `p` (Plan) are views of their own,
described under [Agent dispatch](#agent-dispatch) and
[Plan and your queue](#plan-and-your-queue); the rest filter the dashboard.

- **Review** — open PRs in your orgs where your review is requested by name or
  you're assigned. A request to a team you're in doesn't count.
- **Mine** — your open PRs in your orgs (set `my_prs_everywhere = true` for all of GitHub).
- **Issues** — open issues assigned to you or mentioning you
- **CI** — failing checks on open PRs, plus failed runs on `watch_repos`
- **Inbox** — unread notifications (mentions, comments, review requests, CI activity)
- **Ready** (7) — your PRs that wait only on a human maintainer's approval:
  not draft, checks settled, no conflicts, no unresolved threads, and GitHub
  blocking the merge only for a required review (`reviewDecision`
  `REVIEW_REQUIRED`, `mergeStateStatus` `BLOCKED`). In a repo without
  required reviews: not yet approved and you acted last. Marked `◆` green; a
  macOS desktop notification fires when a PR newly enters this state
  (`notify = true`).
  *Checks settled* reads the base branch's rules (rulesets and classic
  protection), as a merge does: when it requires checks, those must all have
  passed with none still to appear, and no check of any kind may still be
  running; a failing check it doesn't require holds nothing up. Without
  required checks, every check must pass (or there are none).
- **Queue** (8) — PRs ready for an agent review: updated within
  `queue_window_hours`, checks settled, no conflicts, and not a chore (a title
  starting `chore:` or `chore(scope):`). That's other humans' PRs
  where the author acted last or where your change request holds up the
  merge and new commits have landed since, plus your own and Dependabot's
  `unbound-force` and `zero-dot-force` PRs until `uf-divisor` has reviewed the head commit
  (requires `orgs`; the sweep is disabled without them). A Dependabot PR is
  never a chore, whatever its title. Only repos `[dispatch.review]`'s
  `orgs` and `repos` cover enter the Queue (every repo in `orgs` when it
  sets neither), so it holds what review auto-dispatch would take. With
  `[dispatch.review] auto = true` these drain automatically as agent slots
  free up (see [Configuring dispatch](#configuring-dispatch)).
  *Review asks*: in `fullsend-ai`, a PR someone asks you to review also
  enters the Queue, in any repo outside `[dispatch.review]`'s
  `exclude_repos`, whoever acted last, bot author or not, chore or not.
  They can ask in two ways. A mention: the newest mention of you must come
  from an org member and read as an ask ("review", "PTAL", "take another
  look", "ready for you", "do you approve", ...); a slash command naming
  you doesn't count. A review request: GitHub's own request for your
  review, or a re-request after you've reviewed, while it's still pending;
  a bot's request (a CODEOWNERS one on a bot's PR) doesn't count. Either
  way the asker needs the triage role or above on the repo, and when both
  ask, the newer one counts. Once you review the PR, or if you've already
  approved its head, the ask is answered, and only a new mention or
  request asks again. Asked reviews have no round limit. Like the rest of
  the Queue, an asked PR drains by itself only with `auto = true`; with it
  off, the PR waits in the Queue for you to dispatch it. The rules view
  names who asked, how, and when. A looked-up repo role is trusted for an
  hour, so a role change can take that long to count, and only a PR's last
  30 comments and 30 reviews are read for asks. A PR is read again only
  when it has changed, and each search reads at most 20 changed PRs a
  refresh, newest first; the rest wait for a later refresh.

Your own sections (Mine, Review, Issues and the `by_label` issues) read
every match, page by page, up to 300 each: auto-merge, the merge train,
learnings approval and auto-dispatch act only on items the dashboard has.
The queue sweep, others' PRs in the agent review window, reads up to
`limit` (default 100). A page of 15 PRs is about 2 GraphQL points, plus
about 1 for every 50 unresolved review threads: only those have their
comments read. A section whose search matched more than it
read says so (`⚠ 1 cut short` in the footer, the count in the legend,
and `queue-sweep: 100 of 140 shown` on the apps' status line).

Notifications merge into matching PR/issue rows as a colored reason tag
(`mention`, `review`, ...) instead of duplicating them. Rows are ranked by an
urgency score (failing CI, changes requested, waiting on you, human review
threads, mentions, freshness). Assigned issues with no activity for a day and
nothing pinging you are badged `later` and sink below the rest.

## Columns

`kind` badge · `◆` waiting on you · `state` = CI / review / merge glyphs ·
`#N` · `repo` (long owners abbreviated, e.g. `uf/`) · `title` + reason
tags · `✎` unresolved threads (yellow = human, dim = bot-only) · `who` last
actor (`you` or a name) · `age`.

Glyphs: `✓` passing/approved · `✗` failing/changes requested · `●` running/mixed
· `!` you requested changes · `○` no checks · `⊘` merge conflict. Press `?` in
the app for the full legend.

## The hub

Refreshing GitHub, dispatching agents, auto-merge, alerts and fleet
rollouts all run in gh-hud's *hub*. The dashboard is a client of it, and
there is one hub per state directory (`~/.local/state/gh-hud`, or
`--state-dir`), reachable on the unix socket `hub.sock` there (only you
can open it).

- `gh-hud` attaches to the hub on the socket when one answers. Otherwise
  it runs the hub itself and serves the socket, so the next `gh-hud`
  attaches to it: open as many dashboards as you like, and they share one
  refresh and one dispatcher.
- Quitting the `gh-hud` that runs the hub stops it. Attached dashboards
  say `lost the hub; reconnecting…` and pick up the next hub that starts
  on the socket; nothing takes over on its own.
- `gh-hud serve` runs the hub with no dashboard and logs its notices and
  alerts to stderr. It refuses to start while another hub serves the
  socket. Run it under launchd to keep a hub up without a terminal.
- Every start by hand (the dashboard's `a`, the apps, the phone, MCP) is
  in that log, as `start <task> <ref>: …` lines: when it was asked, each
  try with how long each step took (finding the item, reading the
  machines, then per checkout tried: bot token, agents, dirty check,
  session scan, preflight, overlays, PR checkout, toolchain, launch), how
  each try ended, and a give-up or a removal from the queue (see
  [Starting by hand](#starting-by-hand)).
- A refresh that came back incomplete is in that log too, one line for
  each section when it starts: `refresh section "assigned-prs" failed:
  rate limited` for a section whose fetch failed, `refresh section
  "queue-sweep" cut short: shown 50 total 87` for one that matched more
  items than it read (what the footer counts as `⚠ 1 cut short`). It
  isn't repeated while it lasts, except that a section failing for a new
  reason says so (a new count isn't a reason). When it ends, the log says
  `no longer failing` or `no longer cut short`; a section that didn't run
  in a refresh hasn't ended. A hub restart may log a lasting one once
  more. GitHub's text in these lines is flattened to one line and capped
  at 512 bytes with a visible `…[truncated]`, so one huge error can't
  flood the log.
- Apps that can't open a unix socket (the Mac app) reach the hub on
  loopback TCP instead: the hub picks a free port, makes a new random
  token each time it starts, and writes both to `hub.json` in the state
  directory (readable only by you). Every request must carry the token;
  the hub refuses non-loopback addresses. `[hub] listen` sets the address
  (`"127.0.0.1:0"` by default); `listen = ""` turns TCP off.
- The phone reaches the hub over your tailnet. `[hub] tailnet = "gh-hud"`
  makes the hub join it as its own device named `gh-hud` (it doesn't
  need the machine's Tailscale app running). The first start logs a
  login URL: open it and log in as yourself, not with a tagged auth key.
  The node's state is kept in `tailnet/` under the state directory. Only
  devices logged in as your tailnet user get through; tagged devices and
  devices shared in from other people are refused. The hub serves HTTPS
  on its tailnet name when HTTPS is on in your tailnet's admin console
  (DNS page: MagicDNS and HTTPS certificates), and plain HTTP otherwise.
- The Mac app on another Mac reaches the hub over your local network
  when `[hub] lan` names an address, e.g. `lan = "0.0.0.0:7377"` (a fixed
  port, so the other Macs keep finding it). Those Macs can't read
  `hub.json`, so they send the LAN token instead: the hub makes it once,
  keeps it in `lan-token` in the state directory (readable only by you)
  and keeps it across restarts. The hub logs where to reach it, such as
  `http://macbook.local:7377`, at start. It only answers private network
  addresses (your LAN, link-local, a VPN such as Tailscale), never the
  open internet. It's plain HTTP: anyone on the same network can read
  the traffic, token included, so turn it on only on a network you
  trust. To change it, write a new token into `lan-token` (or
  `agent-token`): the hub rereads the file when it changes, and the old
  token stops working at once. Deleting the file keeps the token in use
  until the hub restarts, when it makes a new one.
- `[hub] agent_token = true` has the LAN listener also take a second,
  limited token for agents and scripts (`agent-token` in the state
  directory, made once, readable only by you). With it a caller can read
  the hub, dispatch, queue, enroll, reread or drop epics, drive the fleet
  and toolkit rollouts, start or cancel Dewey reindex passes, and prune
  branches, but can't approve epic plans or supervisor proposals, clear
  gates, or open windows on the hub: those stay with you. A toolkit
  rollout still ends in pin PRs that you merge. The hub logs each agent call that changes something, and each
  one it refuses. Copy the file to `~/.config/gh-hud/hub-token` on the
  agent's machine and use `gh-hud … -hub <address>`.
- A client that shows alerts as native notifications says so when it
  subscribes, and the hub stops posting its own osascript notifications
  while it's connected, so you aren't notified twice.
- `gh-hud --no-attach` runs a hub in-process even when one is serving
  (it follows the serving hub's dispatch, read-only); for debugging.

### Commands from a shell or another machine

These read and drive the running hub, like the dashboard does. Each but
`release` takes `-json` for output a script or an agent reads:

```
gh-hud status                     # machines, live agents, the plan, your queue, epics
gh-hud runs [-n N] [-ref R]       # recent runs, newest first
gh-hud decisions [-repo R] [-case-id C] [-since 7d]   # the decisions the hub settled, newest first (kept 180 days)
gh-hud choices acme/app#8         # tasks that can run on an item, and where
gh-hud dispatch acme/app#8 [-task issue]   # start one now (default: the suggested task)
gh-hud queue [add|rm] …           # your queue
gh-hud transcript <run|ref>       # a run's conversation (a ref: its newest run)
gh-hud pane <run|ref>             # the screen of a run's live pane
gh-hud rollout [-all]             # how far the fleet and toolkit rollouts have got (-all: every finished one too)
gh-hud rollout pause|resume|apply-now|skip-wait|retry|retry-held   # steer the fleet rollout (the F pane)
gh-hud rollout retry|cancel <tool@version>              # steer a toolkit rollout (the T pane)
gh-hud release acme/app [tag] [-y] [-json]   # plan a release, ask, then cut it (see "Cut Release…")
gh-hud release approve|reject acme/app [run] [-y] [-json]   # give the review a release run waits on (see "The release gate")
gh-hud restart [-now]             # restart the hub in place, once no rollout step runs
gh-hud dewey reindex [-force] <machine>|-all   # reindex the Dewey vaults there that need it now (see "Reindex the vaults now")
gh-hud workspaces [-machine M] [-problems]     # every fleet checkout: problem, uncommitted, local-only commits, last upkeep and reindex
gh-hud checkout pull|learnings|save|upkeep|reindex <machine> <checkout>   # act on one checkout now (see the Workspaces tab)
```

They, `gh-hud epic` and `gh-hud branches` use the hub on this machine's
socket. To reach a hub on another machine, name its `[hub] lan` address with
`-hub` (or `$GHHUD_HUB`) and keep its token in a file: `-token-file`,
`$GHHUD_TOKEN_FILE`, or `~/.config/gh-hud/hub-token`. `-hub mac` uses the
hub the Mac app on this Mac is set to, with the token the app keeps in the
Keychain (macOS asks before handing it over). A command reaches the hub you
named or fails; nothing falls back to another one.

`gh-hud decisions` reads the durable decision log: every case the supervisor
settled, newest first — approved or rejected by you, applied by a rule or
the council, or overridden with a different choice — kept in
`decisions-log.jsonl` in the state dir past the case closing, its facts
changing and the hub restarting. `-repo`, `-case-id`, `-since`/`-until` (a
duration like `7d`, an RFC3339 time or a bare date, inclusive on when the
decision was made), `-settled-by`, `-outcome`, `-limit` and `-offset` filter
and page the log; `-json` prints `{entries, total, warnings}`. An entry
lives 180 days from its decided time — the 180th day still answers — after
which it is never returned, and expired lines are compacted off disk once
enough pile up; an outcome seen later never extends an entry's stay, and a
reopened case adds a new entry while the old one keeps its outcome. A brief,
proposal or opinion is redacted the way transcripts redact secrets before
it is written, and a torn line in the log is skipped with a warning, never
hiding the entries around it.

### The hub as an MCP server

`gh-hud mcp` serves the hub to an agent (Claude Code, Claude Desktop,
opencode) as an MCP server on stdin/stdout, so the agent can watch the
dashboard and the runs and act on them:

```
claude mcp add gh-hud -- gh-hud mcp                  # this machine's hub
claude mcp add gh-hud -- gh-hud mcp -read-only       # tools that only read
claude mcp add gh-hud -- gh-hud mcp -hub macbook.local:7377 -token-file ~/.config/gh-hud/agent-token
```

For Claude Desktop's chat, add the same command under `mcpServers` in
`claude_desktop_config.json`. It reaches the hub as the commands above do.
The hub needn't be up when the agent starts: each tool call dials it, and
says `no hub is running here` until one answers.

| Tool | What it does |
|---|---|
| `hud_status` | machines and slots, live agents, the plan, your queue, epics, config warnings |
| `hud_attention` | the dashboard's items, highest attention first, with stage and latest run (`section`: review, mine, issues, ci, inbox, ready, queue) |
| `hud_runs` / `hud_run` | recent runs (filter by `ref` or `status`: failed, left-work, superseded, unknown, …) / one run in full |
| `hud_transcript` / `hud_pane` | a run's conversation / its live pane's screen |
| `hud_choices` | the tasks that can run on an item, and where |
| `hud_cases` | open supervisor cases, their decisions (with the executable actions a decision may carry) and proposals waiting for you |
| `hud_decisions` | the durable decision log: every case the supervisor settled, with who settled it, what was applied and what came of it — filter by `repo`, `case_id`, `since`/`until`, `settled_by` or `outcome`, page with `limit`/`offset`; newest first, kept 180 days — [spec](specs/258-durable-decision-log/spec.md) |
| `hud_workspaces` | checkouts with a problem or leftovers (`all` for every one) |
| `hud_rollout` | the fleet rollout (state, machines on the target, each machine's step) and the toolkit rollouts worth a look plus the newest finished (`all` for every one) |
| `hud_refresh` | refresh from GitHub now |
| `hud_dispatch` | start a task on an item now (default: the suggested one) |
| `hud_queue_add` / `hud_queue_remove` | edit your queue |
| `hud_cancel_run` | stop a running run |
| `hud_reinspect_run` | re-check a run's checkout after its leftovers are dealt with |
| `hud_rollout_control` | pause, resume, apply-now, skip-wait or retry the fleet rollout; retry or cancel a toolkit rollout (`id`) |
| `hud_epic_enroll` | enroll a GitHub issue as an epic, as `gh-hud epic` does (`ref`: `owner/repo#N` or its issue or PR URL) — [contract](openspec/changes/add-hud-epic-enroll-tool/specs/mcp-epic-enroll/spec.md) |
| `hud_case_action` | run one action a case's decision carries (`case_id` from `hud_cases` and the action's 0-based `action_index`) |
| `hud_cancel_action` | cancel that action inside its ~5 s undo window (the same `case_id` and `action_index`) |

`-read-only` leaves out the last ten. Starting a toolkit rollout and
declining a proposed one stay in the T pane. No tool approves epic plans or
supervisor proposals, clears gates or merges: those stay with you, whether
the server reaches the hub on the socket or with the `agent-token` (which the
hub would refuse them anyway). The case-action tools are yours the same way:
one runs as your tap, so the hub takes them only from you and the agent token
is refused — an agent can propose an action, never run one (see
[Case actions](#case-actions)). Use the agent-token, not the lan-token, for
an agent on another machine.

### Running the hub under launchd

Save as `~/Library/LaunchAgents/gh-hud.hub.plist`, with your username in
the paths. The hub runs `gh`, `git`, `ssh`, `herdr` and `opencode`, so
`PATH` has to find them: launchd's default doesn't include Homebrew or
`~/go/bin`.

```xml
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>gh-hud.hub</string>
  <key>ProgramArguments</key>
  <array>
    <string>/Users/YOU/go/bin/gh-hud</string>
    <string>serve</string>
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PATH</key><string>/Users/YOU/go/bin:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin</string>
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ExitTimeOut</key><integer>60</integer>
  <key>StandardErrorPath</key><string>/Users/YOU/Library/Logs/gh-hud.log</string>
</dict>
</plist>
```

```
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/gh-hud.hub.plist
launchctl kickstart -k gui/$(id -u)/gh-hud.hub   # restart, e.g. after go install
launchctl bootout gui/$(id -u)/gh-hud.hub        # stop and unload
tail -f ~/Library/Logs/gh-hud.log
```

With `KeepAlive`, launchd restarts the hub if it exits. While a dashboard
runs its own hub, `gh-hud serve` exits with "already serving" and launchd
retries every 10 seconds, taking over once that dashboard quits. Start
your dashboards after the agent to attach to it from the start.

Asked to stop, the hub cancels the agent launches in progress and waits up
to 45 seconds for each to be recorded or undone, so no agent outlives it
unrecorded. `ExitTimeOut` keeps launchd from killing it before that.

The hub reads its config when it starts: restart it after editing
`config.toml`.

`gh-hud serve` restarts itself when its binary is replaced, whether by
`go install` or a fleet apply. A hub running a mise install also follows
mise's pin (`mise which gh-hud`): a shell with mise activated puts that
version's install dir on the hub's PATH, and mise keeps the old version
after the pin moves, so PATH alone would keep finding the running one.
When mise answers, its pin decides and PATH isn't consulted. It waits until the new binary has stopped
changing for 30 seconds and `gh-hud -version` runs. It also waits until no
machine is applying a fleet rollout and no toolkit step is running. Then it
stops serving and execs the new binary in place, keeping the same pid and
terminal (or herdr pane). A binary that fails to run is skipped until it
changes again, so a broken build leaves the running hub alone. Set
`[hub] self_restart = false` to restart it yourself. A dashboard running
its own hub never restarts itself.

`gh-hud restart` restarts the hub the same way when you ask, on the hub or
from another machine (`-hub`, with the LAN token; the agent token can't).
It's for the settings a config reload can't apply. It waits until no
rollout step runs, then execs the gh-hud a fresh start would run, in
place; `-now` doesn't wait. Exec rather than exit means the hub comes back
whatever started it. If no gh-hud runs `-version`, it keeps serving and
logs why.

## Mac app

A Mac app, in the Dock and ⌘-Tab, with the dashboard in a window (it
opens at launch and when you click the Dock icon) and a menu bar icon
that shows what needs you, from the hub: agents waiting on
you, supervisor proposals and epic plans awaiting your approval, gates on
approved epics that only you can clear, reviews requested of you, and your
PRs ready for a maintainer. The icon shows the count; the menu lists them
(click one to open it on GitHub) with the hub's state and a Refresh
button. A proposal has Approve and Reject buttons, an epic plan has
Approve and a gate has Clear, the same as `Y`/`N`, `E` and `C` in the
dashboard's plan tab. A plan that went stale isn't offered: the hub reads
the epic again first. A gate is offered once everything its piece waits
on is done.

**Dashboard** in the menu (or the Dock icon) opens a window with the dashboard's items: the
filters (all, review requested, mine, issues, CI, inbox, ready, agent
queue) down the side with their counts, and the items as a table with
the same columns as the TUI. The search field matches repo, title and
`owner/repo#N`, like `/`. Double-click or Return opens an item on GitHub,
and the right-click menu opens or copies the links of the selected rows.
Titles carry the TUI's agent tags (`fix ● 5m`, `▸review`, `▸you: …`).

Under the table, the selected item's pane says what agents are doing
about it: a live run (started by auto-dispatch, with the rules it meets,
or by hand), a start by hand the hub keeps trying, its place in your
queue, or auto-dispatch's next step for it. With none of those it shows
the PR's state (CI, review, merge, threads, who acted last) and, for each
task, whether its rules are met or which ones it misses (the hub's
`ExplainItem`). Below that, each comment command whose orgs/repos cover
the item's repo: why its rule suggests it, or what it misses (the PR's
head, its rule). Hovering a status icon says what it means.

The agent commands work on the selected item, from the toolbar or the
right-click menu: **Start Agent…** (⌘D, the TUI's `a`) lists every task
that fits it (a PR's rebase, ci, feedback and review), those whose rules
are met in green, with where each would run. Pick one and **Execute**
starts it, whatever its rules say: on a task that doesn't meet them the
button turns red, and the rules it meets and misses show below.
**Add to Queue…** (⇧⌘D, `+`) queues one. When the item has a run, **Watch**, **Re-check** and
**Open Transcript** act on its newest run; Watch and the transcript open
a terminal on the hub's machine. A result shows along the bottom of the
window. The commands are off when the hub has no dispatcher or only
follows another gh-hud.

**Start Agent on URL…** (⇧⌘U) works on any open issue or PR, on the
dashboard or not: paste its link (or `owner/repo#N`; a link on the
clipboard is filled in). The hub reads it from GitHub and offers every
task that fits it, a PR's rebase, ci, feedback and review or an issue's
issue, as Start Agent does. It runs as a Start Agent would, so
`human_gate` and a free checkout of its repo still apply.

With a dispatcher, the sidebar also has **Plan** (the TUI's `p`),
**Agents** (`6`) and **Workspaces** (`9`). Plan shows the open cases
(Approve or Reject a supervisor's proposal), the enrolled epics (Approve
Plan, Clear Gate on a gated piece, and Reread or Drop from the epic's
menu; **Enroll Epic** in the toolbar adds one), then what agents start
next in order: your queue, the auto steps due, and what's running,
waiting, needs you or is merging. A queued task moves earlier or later
(⌥⌘↑/⌥⌘↓) and ⌫ takes it off the queue.

Every Plan row, a case, an epic, an epic's piece or a task, works like a
row in the other panes: double-click opens it on GitHub (a case opens its
PRs), ⌘D starts an agent on it, and the right-click menu has its commands,
the run commands and its links. An escalated case shows the supervisor's
reasons and a button for each step it can run; one that posts a comment
shows the comment and asks first, and one with an undo window offers
**Undo** in the notice bar. A case left to you says why the supervisor
prepared nothing.

Agents lists the sessions and the runs behind them,
with the selected one's outcome below: where it ran, how long it took,
the reason it failed, what it left behind or pushed, its checkout's
Dewey index health after the run, and its final message. Double-click watches a session; the right-click menu re-checks
its run, opens its transcript or copies its ID or directory. **Show
Stale** adds sessions idle for over a day. Workspaces lists every
checkout a dispatch could use and whether the next run could start
there, with what's in the way (uncommitted files, a diverged default
branch, commits on no remote) below. Its Index column is each checkout's
Dewey index (`ok 2d 100%`, `old format`, `unindexed`, `reindexing…`, `—`
for a checkout that isn't a vault), in orange when the machine is at
fault and a reindex won't help; the detail lists each reindex reason,
what built the index, what it holds and the last reindex. Opening it reads the checkouts again
when they're over 30 seconds old, and Refresh (⌘R) refreshes whichever
pane is showing.

**History** is one list, newest first, of every dispatch and everything
else gh-hud did to the fleet's checkouts: the checkout actions you asked
for (pull, learnings, save, upkeep, reindex, discard) and the upkeep and
Dewey reindex sweeps that changed something or failed (a sweep that found
a checkout current isn't news). Each row says what ran, on what, where,
whether you or gh-hud started it, how long it took and how it ended; the
selected row's detail is below it. The toolbar shows dispatches,
checkouts or both, and the search takes `kind:`, `what:`, `target:`,
`where:`, `by:` and `status:` (`by:you status:failed`). Double-click opens
a dispatch's item, or a checkout's row in Workspaces. The sidebar badge
counts what failed in the last day. The hub keeps the newest 300
checkout events in `checkout-history.json` in its state dir; the runs are
the 500 it already keeps.

When the fleet is on, **Rollout** (the TUI's `F`) shows the target commit
and its CI, whether the rollout is moving, paused, blocked or failed, and
each machine's state, the commit it has, its agent slots, how long it has
waited for agents to drain, its Dewey reindex (`reindexing 3/12`, then
the summary) and its last error; the selected machine's failed and
skipped vaults are listed below. The toolbar pauses or resumes the
rollout, applies now, skips the drain wait (after asking), and retries
the failed machine. Reindex Dewey reindexes the vaults that need it on
the selected machine or every machine, or every vault with Force, after
asking, and cancels a pass.

With `[releases]` set (see "Config"), **Ship → Releases** lists every repo
[jflowers/ship](https://github.com/jflowers/ship) releases, read from its
`repos.yaml`: the latest release and how long ago it went out, the commits
on the default branch since it, the ship version `repos.yaml` records, and
the last release run (its failures are the sidebar's badge). Double-click
opens the release; the right-click menu opens its unreleased commits, its
last run or the repo, or copies `gh ship release <repo> ` to finish with a
tag. The hub reads it all every 15 minutes, and Refresh (⌘R) reads it now.

**Cut Release…** in that menu releases the repo from the app (#549). The
sheet shows:

- the suggested tag, which you can edit;
- the commits since the latest tag, grouped into breaking changes,
  features, fixes and the rest;
- the commit it would release: the newest on the default branch whose CI
  passed (see below), and the newer commits it passed over, each with why;
- the checks `gh ship release` makes:
  - the tag is semver, new and newer than the latest;
  - there are commits since the latest tag;
  - CI passed on the commit. When the release workflow passes ship a
    `ci_checks` list, only those checks count, and each must have
    concluded success, exactly as ship's preflight checks them (one
    GitHub marked completed with no conclusion fails, and says so); other
    check runs, finished or not, don't count. Without `ci_checks`, every
    check run on the commit must have finished and none failed, where a
    macOS job that never got a runner doesn't count; a check still queued
    or running fails it, and so does a commit no check ran on;
  - the repo has a workflow that calls ship with a `tag` input. For a
    commit older than HEAD, a `tag-release.yml`, `npm-release.yml` or
    `cue-release.yml` caller must pin ship v0.14.0 or later, whose
    settings job takes a release branch. gh-hud reads that pin from the
    caller's `uses:` line — a version ref such as
    `jflowers/ship/.github/workflows/tag-release.yml@v0.13.0`, or any
    ref with a `# vX.Y.Z` comment — and a pin it can't read (a bare SHA
    without the comment, a prerelease or branch ref) passes the check
    with a note saying so: gh-hud can't tell how old it is, and ship's
    preflight decides in the run;
  - no release run is going.

The commit comes from walking back from the default branch's HEAD, first
parent only, as `gh ship release` does: at most 30 commits, never to the
latest tag's commit. So a repo that gets commits faster than its CI
finishes still releases, from the newest commit CI passed on rather than
HEAD.

**Release…** is enabled only when every check passes for the tag in the
field. An edited tag needs **Check** first. Releasing asks once more, then
the hub plans that commit again and refuses if any check fails or the
commit is no longer on the default branch; new commits on the branch
since you looked don't stop it. When the commit is HEAD, the hub runs the
release workflow on the default branch. When it's older, the hub pushes a
`ship/release/<tag>` branch at it, runs the workflow there (ship's
settings job takes that branch only when its commit is on the default
branch), and deletes the branch once the run shows up, or once it gives
up looking for the run or the dispatch fails. A tag whose
`ship/release/<tag>` branch would run past GitHub's 255-byte ref-name
limit — a long enough pre-release suffix can do it — refuses the cut
before anything is pushed (#812). If it can't delete it, the sheet and
the hub's notices say so, to delete by hand. It links to the run, and
ship's preflight checks once more inside it.

Only one cut runs at a time per repo. The agent token can plan a release
but never cut one, and MCP has no tool for it.

`gh-hud release <owner/repo> [tag] [-y]` does the same from a terminal: it
prints the plan, asks, then cuts. Without `-y` it needs a terminal.
With `-json` it prints one JSON document for a program and never asks:
`{"plan": …}` alone without `-y` (a read, which exits 0 whether or not the
plan's `ready`), and with `-y` the cut too, as `"cut"` with its `ref`,
`run_url`, `run_id` and `workflow_url`. When it doesn't cut, `"cut"` is
absent, the exit code is 1 and why is on stderr.

**The release gate** (#829). When a release workflow's job runs in a
protected environment with a required reviewer, a release you cut through
gh-hud (the sheet or `gh-hud release`) gets past the review without a trip
to GitHub: the hub approves it, with a comment naming the tag and commit.
It does so only when all of these hold, and otherwise approves nothing and
never rejects:

1. The hub recorded the cut, made by you (the agent token can't cut).
2. The run's `actor` and `triggering_actor` are both you.
3. The run name carries the cut's nonce and tag, and the run is of the
   cut's workflow and commit.
4. Each environment it waits on is one `repos.yaml` names for the repo,
   and the hub's token can approve it.
5. The tag points at the plan's commit, and no finished job failed.
6. The cut is under 24 hours old.
7. The hub hasn't already approved that environment on that attempt.

For that, the release workflow declares a `nonce` input and puts it in its
run name, and `repos.yaml` names the environments:

```yaml
# .github/workflows/release.yml
run-name: release ${{ inputs.tag }} ${{ inputs.nonce }}
on:
  workflow_dispatch:
    inputs:
      tag: { required: true, type: string }
      nonce: { required: false, type: string }
```

```yaml
# ship's repos.yaml
repos:
  acme/tool:
    workflow: tag-release.yml@v0.14.0
    environments: [release]
```

Any other run waiting on a review in a `repos.yaml` repo — one `gh ship
release`, the Actions tab or someone else started — waits on you. The
Releases pane and the menu bar list it with who started it and why the hub
left it to you, a notification says when one starts waiting, and
**Approve…** and **Reject…** give the review as you.
`gh-hud release approve|reject <owner/repo> [run] [-y]` does the same from
a terminal; with `-json` it prints `{"run": …}`, the run it found, without
asking, and with `-y` also gives the review and adds `"done": "approved"`
or `"rejected"`. `hud_attention` lists them under `releases`; the agent token
and MCP can't approve or reject one. The cuts are kept in
`release-cuts.json` in the state dir for 7 days, so an approval still
comes after a hub restart.

**When a release is due** (#550), the Plan pane's Cases show it. A repo is
due when it has at least `min_changes` user-facing commits (`feat`, `fix`,
`perf` or a breaking change) and either:

- more than `max_ahead` unreleased commits, or
- an oldest unreleased commit older than `max_age`.

ship's `repos.yaml` sets these, as defaults under a top-level `release:`
and per repo. `release: off` means never due. Without them, gh-hud uses
`max_ahead: 20`, `max_age: 14d` and `min_changes: 1`.

```yaml
release: { max_ahead: 20, max_age: 14d, min_changes: 1 }
repos:
  acme/tool:
    release: { max_age: 7d }
```

No case opens while a release run is going, while an enrolled epic in the
repo is open, or while you've snoozed it. A new release closes the case.

With the supervisor on, it reads what's unreleased and what's in flight,
then answers with one of:

- release now, with a tag;
- wrap up a few open issues (up to 5) first.

Its answer is a desktop alert and shows on the case. **Cut Release…**
opens the release sheet with the tag it named: every check and your
confirmation still stand between it and a release. The hub never runs a
release action itself; the TUI, MCP and Android get a refusal or no
button. **Snooze** holds the case for a day, a week, or until the next
release, and refuses more than 90 days. The agent token can snooze,
because snoozing only holds work.
Snoozes live in `release-snoozes.json` in the state directory. If that
file doesn't parse, no snooze holds and the log says so; the hub keeps
a copy in `release-snoozes.json.bad` before the next snooze replaces it.
If the file can't be read at all, snoozing refuses until it can.

**Wrap Up First…** (#558) appears when the answer is to wrap up first.
After you confirm, gh-hud does the following as you:

1. It checks each named issue is still open and isn't a PR.
2. It opens a release piece, "Cut release v1.3.0 of acme/tool", with the
   human-gate label (`human_gate_label`).
3. It opens the epic "Release acme/tool v1.3.0". The wrap-up issues and
   the release piece are its sub-issues, and the release piece is blocked
   by each wrap-up issue.
4. It enrolls the epic.

Its plan comes from that structure, without the planner, and waits for
your approval like any epic's. Approving it starts the wrap-up issues but
never the release piece: no agent works on it, whatever its labels say.
Once the release piece is ready, the epic row offers **Cut Release
v1.3.0…**. When the Releases view sees that tag (or a later one) released,
gh-hud closes the release piece with a link to the release, and the epic
finishes as usual.

Only you can open a wrap-up epic: the agent token is refused, and MCP has
no tool for it. A repo has one open wrap-up epic at a time, and while it's
open the repo's `release_due` case stays held.

That one-open rule holds while the epic is being opened, too: a second
attempt on the same repo is refused, the hub's snapshot lists the repos
whose wrap-up is opening, and the Mac app disables **Wrap Up First…**
for a repo while it's on that list. A retry after a partial failure
reuses what an earlier attempt already opened — your open issue with
the release piece's or the epic's exact title — instead of opening a
second one.

**Nudge Maintainers…** in a pull request's right-click menu (the item
lists and the Plan) asks the maintainers in Slack to approve it, through
[jflowers/gh-slack-notify](https://github.com/jflowers/gh-slack-notify)'s
`needs_maintainer` nudge. It needs `[slack_notify]` (see "Config"). First
the app asks gh-slack-notify when the PR was last nudged, and a dialog
says so (and how many times in the last 30 days, by you or on its own,
whether one is still waiting, and when its next automatic reminder could
come) before you confirm. The nudge goes where gh-slack-notify's rules
route `needs_maintainer` for the repo, at once, whatever the PR's checks
and quiet hours; a repo with no such route says so and offers no nudge.
The notice bar says how it went. The hub runs `gh-slack-notify nudge` over
ssh on the notifier's machine; its daemon, which holds the Slack
credentials, sends it. The agent token can't nudge.

Its source is in `macos/` and it needs a hub running (see "The hub") with
TCP on, which is the default.

**On another Mac.** The app can use the hub on another Mac on your local
network. On the hub's Mac, set `[hub] lan = "0.0.0.0:7377"` and restart
the hub. It logs the addresses to use, and its LAN token is in
`~/.local/state/gh-hud/lan-token`. On the other Mac, open gh-hud →
Settings… (⌘,), choose **On another Mac on the network**, enter the
address (e.g. `macbook.local:7377`) and the token, and click Connect.
The token is kept in the Keychain. macOS asks once to let gh-hud reach
devices on your local network. Everything works the same except Watch
and Open Transcript, which open a terminal on the hub's Mac, so they're
off there. The hub on the other Mac keeps posting its own notifications
while this app is connected.

Each release publishes the app, notarized and built for Apple
silicon and Intel, to the GitHub release and to the Homebrew tap:

```
brew install --cask jflowers/tools/gh-hud
brew upgrade --cask gh-hud                 # after a new release
```

To cut a release, run the Release workflow from main with the tag
(`gh workflow run release.yml -f tag=v0.4.0`); don't push tags yourself.
It runs through [jflowers/ship](https://github.com/jflowers/ship)'s shared
workflows, which check the tag and that CI passed before creating it, and
lists the secrets it needs. To build it yourself:

```
make mac                                   # build/gh-hud.app, signed ad hoc
make mac MAC_SIGN_ID="Developer ID Application: Your Name (TEAMID)"
cp -R build/gh-hud.app /Applications/ && open /Applications/gh-hud.app
```

A Developer ID build only opens on other Macs once Apple has notarized it.
`make mac-notarize` builds, notarizes and staples in one step. It needs a
notarytool keychain profile, stored once from an App Store Connect API key:

```
xcrun notarytool store-credentials gh-hud-notary --key AuthKey_XXXX.p8 --key-id <KEY_ID> --issuer <ISSUER_ID>
make mac-notarize MAC_SIGN_ID="Developer ID Application: Your Name (TEAMID)"
```

It leaves the stapled app zipped as `build/gh-hud-app_VERSION.zip`.
`MAC_NOTARY_PROFILE` names another profile. A build signed with a
Developer ID now carries a secure timestamp, which notarization requires.

It builds with the Command Line Tools alone (no Xcode), for this Mac's
architecture; `MAC_ARCHS="arm64 x86_64"` builds both, which needs Xcode. Add it to
System Settings → General → Login Items to start it with your Mac.

- **Notifications.** On first launch it asks to show notifications. Once
  you allow them it shows the hub's alerts itself (clicking one opens
  the PR) and the hub stops posting its own while the app is connected.
  If you don't, the hub keeps notifying as before.
- **Updates.** It checks the tap's cask for a newer release when it
  starts and every hour after. When there is one, **Update to X** shows at
  the foot of the dashboard's sidebar; clicking it runs `brew update` and
  `brew upgrade --cask jflowers/tools/gh-hud`, then quits and opens the new
  app. brew's output goes to `~/Library/Logs/gh-hud-update.log`. Settings…
  (⌘,) turns the hourly check off and has Check Now. A copy brew didn't
  install opens the release's page instead, and a build of your own
  (`make mac` past a tag) isn't checked.
- **Finding the hub.** It reads `hub.json` from the hub's state directory
  (`~/.local/state/gh-hud`, or `GH_HUD_STATE_DIR`), and reads it again
  whenever it loses the hub, so it follows the hub across restarts.
- **Checks.** `make mac-check` runs the app's checks (`swift run
  GHHudChecks`; XCTest needs Xcode). `swift run GHHudChecks --live <state
  dir>` from `macos/` also connects to a running hub.
- `build/gh-hud.app/Contents/MacOS/GHHud --snapshot menu.png` renders the
  menu to an image once the hub answers, for screenshots.

## Android app

A phone app (in progress, see `PLAN-android.md`) that shows what needs
you, as the Mac menu does: agents waiting on you, proposals, epic plans
and gates to approve or clear, reviews requested, and your PRs ready for
a maintainer. Tap a row to open it on GitHub; pull down to refresh.

It reaches the hub over your tailnet (`[hub] tailnet`, see "The hub"):
tap **Hub** and enter the URL the hub logs at start, like
`https://gh-hud.your-tailnet.ts.net`. It's connected while it's on
screen. Turn on **Notify me** there to stay connected while it's closed:
it notifies you of the hub's alerts (as the Mac app does) and of
proposals, epic plans and gates that start waiting on you. Android shows
this as a silent "gh-hud" notification saying whether the hub is there.
It starts again when the phone restarts or the app is updated.

**Plan** shows what the Mac's Plan does: the open cases, the epics and what
agents start next. A case whose decision carries actions shows them as chips
under its summary; tapping one runs it, or — for the kinds with an undo
window — opens a snackbar whose Undo button cancels it while its ~5 s window
stands (see [Case actions](#case-actions)).

**Agents → History** is the Mac's History pane: dispatches and checkout
actions, newest first, with chips for dispatches, checkouts or both. A row
opens its screen: a dispatch's outcome, its item and transcript, or what
an action or sweep did to a checkout, with a button to that checkout. A
dispatch that got a checkout ready but whose agent never launched (a
`launch` row) has no run of its own: its row says which step failed and
why, and that the checkout went back to its default branch.

To start an agent on any open issue or PR, tap **+** on Items and paste
its link, or share the link to gh-hud from your browser or the GitHub
app. As on the Mac (Start Agent on URL), it offers every task that fits,
the suggested ones marked.

Dewey indexes show where the TUI shows them: each checkout on
**Agents → Workspaces** has a `dewey` line (`ok 2d 100%`, `old format`,
`unindexed`, `no embeddings`, `reindexing…`), and its screen has the
verdict, each reason on its own line, what built the index and when, its
contents and the last reindex. A run's screen shows its after-run index
check. On **Fleet**, each machine lists its rollout's reindex and the
pass you asked for (`dewey pass: reindexing 3/12`, then the summary with
the vaults that failed or were skipped); **Reindex vaults now…** (every
machine, or one: tap its row) starts a pass after a confirmation, with
**Force** to reindex every vault, and **Cancel pass** stops one. A failed
automatic reindex or upkeep is a notification that opens the checkout.

**Install.** Each release (a `v*` tag) carries `gh-hud-VERSION.apk`, for
any phone or tablet on Android 10 or later. Open the release page on the
device, download the APK and open it; Android asks once to allow installs
from your browser (or Files). Installing a newer release's APK updates the
app in place, keeping its hub settings. Every release is signed with the
same release key. A build from `make android-install` is signed with the
Mac's debug key instead, so going from one to the other means uninstalling
first, which drops the hub URL and token.

Its source is in `android/`. The JDK and Android SDK tools come from the
repo's `mise.toml` (`mise install`); everything else from the Gradle
build. No Android Studio needed.

```
make android-sdk           # once per machine: SDK packages and license
make android               # lint, tests, debug APK
make android-install       # install on a phone over adb (USB debugging on)
make android-device-test   # the screen and notification tests, on that phone
make android-dev-hub       # point the phone's app at this Mac's hub over USB
make android-release       # the signed release APK (needs the release key, see the Makefile)
```

`make android-dev-hub` forwards the Mac's loopback hub to the phone (`adb
reverse`) and launches the app with the URL and token from `hub.json`,
so you can develop without the tailnet. Run it again after the hub
restarts.

## Agent dispatch

`a` on a row proposes dispatching an autonomous opencode session against a
ghws checkout of that repo (workspace root: `$GHWS_ROOT`, default
`~/Projects/github`; instance whose branch matches the PR's head branch is
preferred). The offered tasks follow the row's signals (see
[Tasks](#tasks) for each one's trigger and command): merge conflict →
rebase, a failing required check → fix (see
[Coordination](#coordination)), changes requested on your PR → address feedback,
PR in the review queue → review, issue → implement. Your own PRs also offer
review on request (never auto-dispatched outside the bot orgs, `unbound-force` and `zero-dot-force`;
`/uf.review-pr` posts the verdict as a comment, since GitHub rejects approving
your own PR; see [Review identity](#review-identity) for the bot orgs). Tasks
can also start themselves with `auto` (see
[Configuring dispatch](#configuring-dispatch)). The
dispatcher never assumes
workspace state: it refuses busy checkouts (a live herdr agent or a foreign
opencode session updated within `busy_window_secs`), applies your `dirty`
policy to uncommitted files, and fast-forward syncs the default branch to
`upstream` before launching. It also fast-forwards every stealth overlay
the checkout links into (the `.uf/<repo>` clones behind `.opencode`,
`openspec`, …) onto its upstream; it never pushes one (only the
learnings PR below does), and an overlay
with uncommitted changes or unpushed commits refuses the dispatch. (An
overlay no dispatched checkout links into is kept current by
[upkeep](#keeping-every-overlay-current) instead.) PR
tasks (rebase, ci, feedback) then check the PR head out with
`gh pr checkout --force`, so the agent starts on the PR exactly as it is
on GitHub; a local PR branch holding commits no remote has is refused
rather than reset.

git moves a submodule's recorded commit on a checkout or fast-forward but
leaves the submodule itself where it was, which reads as ` M <submodule>`.
So after each of its own moves (the preflight fast-forward, the PR
checkout, the return to the default branch after a run) gh-hud runs
`git submodule update --init --recursive` for the submodules it left
behind: uninitialized ones, and clean ones still at the commit recorded
before its move. The after-run inspection does the same for a submodule
the run's own commits moved (a rebase onto upstream) while it sat at the
run's starting commit. A submodule with changes in it, or checked out
somewhere else, is never touched and counts as left work.

When a run ends, gh-hud reads its outcome and the agent's final message
from the opencode transcript and inspects the checkout and its overlays.
A run that left nothing behind is returned to the default branch. One
that left uncommitted files or unpushed commits is marked `!` (left work)
and kept as it is: nothing is stashed, reset or backed up silently, and
the next dispatch into that checkout is refused naming the run that left
it. Each PR/issue row shows its latest run as a tag (`feedback ✓ 12m`;
`✗` failed, `!` left work, `?` outcome unknown, `●` running, `◆` blocked;
failures and leftovers also take the attention slot), and with `notify`
every finished run posts a desktop notification. `i` opens the row's
latest run: where it ran, how long it took, the outcome and failure
reason, what it pushed, what it left behind, and the agent's final
message; there `w` watches a live run, `t` opens the transcript
(`opencode -s <id>` on its machine), `y` copies the session id, and `r`
re-checks the checkout after you've committed, pushed or discarded the
leftovers.

**Runs that are no longer needed are cancelled.** On each auto pass gh-hud
checks the live runs against the dashboard and cancels one whose task has
become moot, as a hand cancel would (uncommitted changes discarded, commits
kept as left work). A rule fires only on evidence that something other than
the run made it moot, since a working run clears its own trigger:

| Task | Cancelled when |
|---|---|
| any | the PR merged or closed, or the issue closed (asked of GitHub when the row leaves the list, at most every 5 minutes per item) |
| `review` | the PR's head moved (new commits), or another person approved it, since the run started |
| `rebase` | the conflict cleared while the PR head is still where the run started |
| `ci` | checks pass while the PR head is still where the run started |

`feedback` and `issue` runs are only cancelled when the PR or issue closes:
an agent can resolve threads or link a PR itself before it pushes. A run
is cancelled only once two passes in a row find it moot. It's marked `⊘`
with the reason (`no longer needed: PR merged`) instead of `✗`: it takes no
attention slot, holds no auto-merge and doesn't count as a round, unless
it left commits behind. Runs from before this check (no recorded start
state) are only cancelled on close.

Dewey's web-source cache (`.uf/dewey/cache/`) never counts either, in a
checkout or an overlay. Some repos track it, the fullsend-ai overlays
among them, and Dewey rewrites a cached page whenever it re-fetches a
source that changed upstream, so nobody made the change. Preflight and
the overlay sync put the cache back to what's committed before they
fast-forward.

Dewey learnings (`.uf/dewey/learnings/*`, written by agent sessions after
most runs) are the exception: untracked learnings never count as dirty or
as left work, since a new uniquely named file can't conflict with a
checkout or a fast-forward (a modified tracked learning still does). After
a clean run, gh-hud commits a checkout's untracked learnings on
`chore/dewey-learnings-<label>-<date>` cut from `upstream/<default>`,
pushes it to `origin` and opens a PR on the upstream repo, shown under
Pushed in the run view. A checkout has one learnings PR open at a time:
while the day's PR is open, new learnings wait for it; once it has merged
or closed, the next clean run opens another on the same day's branch name
with a suffix (`-2`, `-3`, …), so learnings don't wait for another day.
A failed push puts
the files back; set `learnings_pr = false` to only ignore them. Learnings
inside a stealth overlay the checkout links into get the same treatment on
the overlay's own repo: gh-hud commits them on the same day's branch, cut
from the overlay's upstream branch, pushes it to the overlay's `origin`
and opens a PR on the overlay's GitHub repo (listed under Pushed as
`overlay .uf/<repo> learnings PR …`). The overlay itself is never
switched: the commit is built aside, and the files leave the overlay only
once the push has succeeded. Other instances pick the merged learnings up
on their next preflight fast-forward.

Last, a clean run checks the checkout's Dewey index and records on the
run whether it needs a `dewey reindex` and why. The verdict is Dewey's
own, so **Dewey 3.9.0 or later** is required on the machine: since 3.9.0
the index records the Dewey version and index format that built it, and
`dewey status --json` says `reindexRecommended`, with
`reindexReasons`, when this Dewey writes a newer format
(unbound-force/dewey#224). The reasons the check records are:

- `unindexed`: no `graph.db` yet; the agent's first search builds one
  mid-run.
- Dewey's own reasons, verbatim, such as `index format 0, this Dewey
  writes 1` for an index built before 3.9.0.
- `no embeddings`: the index has blocks but no embeddings while Dewey's
  embedding model is available. When the model isn't available, that's
  a machine problem instead (`no embeddings, and the
  granite-embedding:30m embedding model isn't available`): a reindex
  wouldn't fix it.

A Dewey older than 3.9.0 has no verdict to give, so the check reports
the machine problem `dewey 3.8.0 is older than 3.9.0: can't tell whether
the index needs a reindex` rather than guessing. gh-hud no longer looks
for learnings or knowledge files changed since the index was built,
compares the Dewey binary against a recorded baseline, or probes the
embedder: Dewey resyncs learnings by content and prunes the pages of
deleted files itself (unbound-force/dewey#221, #222), and reports
whether its model is available (#225). The old `learnings changed`,
`knowledge changed` and `dewey upgraded` reasons are gone, and so is
`dewey-baselines.json` (the hub removes it).

`[dispatch] dewey_reindex` says what happens next: `"report"` (the
default) only records it, `"off"` skips the check, and `"auto"` reindexes
the checkout in the background once nothing else is using it. While that
runs the checkout is busy `reindexing` in the Workspaces tab and takes no
dispatch. The run is `dewey reindex` alone: since Dewey 3.9.0 it loads
learnings and knowledge stores itself (unbound-force/dewey#223), so the
warm-up `dewey serve` that used to follow it is gone. Afterwards gh-hud
reads `dewey status --json` once and records the Dewey version and index
format the index now carries. Each machine runs one reindex at a time,
and none starts in a checkout with a live agent, leftovers, or a held
`.uf/dewey/dewey.lock`. A flagged checkout that can't start now is
skipped, and the next clean run there flags it again. The Workspaces
tab's detail shows the last reindex: its outcome, how long it took, when,
why it ran and what the index records now. A failure is also a
notification and isn't retried. A verdict with only a machine problem,
such as no `dewey` binary or a Dewey older than 3.9.0, is never
reindexed, because a reindex wouldn't fix it.

The Workspaces tab's index column shows the same verdict, compactly
(`old format 2d 100%`, `unindexed`, `no embeddings`, `dewey too old`),
and the detail has Dewey's reasons in full, with the version and format
that built the index. The 2-minute poll only stats the vault (is there a
`graph.db`, and its mtime); `dewey status --json` runs on `r`, every 30
minutes, or when `graph.db` changed, and never in a checkout with a live
run. An index rebuilt since the last read shows `unchecked` until the
next one.

One reindex per machine holds on the machine itself, not only in
gh-hud's bookkeeping. Before a vault starts, gh-hud looks for a running
`dewey reindex` for any vault on that machine (`pgrep -f`, else `ps`),
whoever started it. If it finds one, the automatic reindex skips with
`another dewey reindex is already running on lap1 (pid N, vault …)`, and
a pass or rollout waits for it. That wait is bounded by the time limit
plus a few minutes. Past that, the machine's pass stops.

Each vault's reindex has a time limit, `[dispatch]
dewey_reindex_timeout` (default `"2h"`). The script on the machine
enforces the limit itself, without relying on the ssh session to carry a
cancel. It runs `dewey reindex`, and then the short `dewey status`, in
the background as a process group of its own (`set -m` job control,
which works the same in macOS and Linux shells, with no `setsid` or
GNU `timeout` needed). It records the group in
`.uf/dewey/gh-hud-reindex.pid`. At the deadline it sends the group
SIGTERM, then SIGKILL 10 seconds later, removes the pid file, and records
`timed out after 2h0m0s`. The status read gets at most a minute and
never fails the reindex. gh-hud waits two minutes longer than the script. If gh-hud stops waiting
first (a cancelled pass, an ssh drop, the hub shutting down), the script
stops its dewey on the way out. gh-hud then runs a short cleanup on the
machine that kills the group in the pid file, but only when that pid is
still the vault's `dewey reindex` or `status`. The result is recorded as
`cancelled: …` or `timed out: …`. If a dewey can't be confirmed gone,
the machine's pass stops with that failure, so no second dewey starts
beside it. The pid file isn't counted as leftover work.

#### Reindex the vaults now

Some Dewey releases change what an index stores, and only a reindex
updates an existing one. A pin that rolled out before the rollout
reindex (see "Fleet rollout") existed leaves vaults nothing reindexed.
Ask for a pass instead:

```
gh-hud dewey reindex lap1        # the vaults on lap1 that need it (hub is the hub)
gh-hud dewey reindex -all        # every fleet machine, side by side
gh-hud dewey reindex -force lap1 # every vault on lap1, whatever its check says
gh-hud dewey status [lap1]       # reindexing 3/12, or the last summary
gh-hud dewey cancel lap1|-all
```

or, in the fleet view (`F`), `d` on the selected machine (`↑`/`↓`) or
`D` for every machine, each pressed twice (or `f` instead of the second
press for a forced pass), and `x` to cancel. A pass lists the machine's
vaults as the rollout does (every `@` instance's, plus base checkouts
with a `graph.db`) and checks each one as the teardown does. It
reindexes the ones that are unindexed, that Dewey recommends
reindexing, or that have no embeddings while the model is available,
and lists the rest as up to date; a vault whose check fails, or that
has only a machine problem (a Dewey older than 3.9.0, say), is skipped
with why. `-force` skips the check and reindexes every vault. Each
reindex goes through the automatic reindex's routine: busy
`reindexing`, the machine's one reindex at a time. It doesn't drain the machine, so a vault with a live agent,
leftovers or a held `dewey.lock` is skipped and listed with why, not
waited for. A `dewey reindex` already running on the machine is waited
for, and a dewey that can't be stopped stops the pass on that machine
(see the time limit above). The fleet view shows `dewey pass: reindexing 3/12` under the
machine and then the summary with every vault skipped or failed; each
vault's outcome is also its last reindex in the Workspaces tab. The end
of a pass is notified, and a failed vault raises the same alert as a
failed automatic reindex.

The machines are `[fleet] order`'s (the fleet must be on), since the
fleet's Dewey pin is why a pass is needed. A pass runs in the hub that
owns dispatch, detached from the command that asked; a hub restart ends
it. Running it again is safe: a vault already reindexed is up to date
(unless the pass is forced), and a skipped one gets another try. `dewey_reindex =
"off"` refuses a pass; `"report"` and `"auto"` allow it, since a person
asking is the switch `"report"` leaves to a person. The agent token can
start or cancel one too, so an agent you ask counts as that person.

By default (`runner = "herdr"`) dispatch goes through a local herdr
server: one herdr workspace per ghws workspace (created lazily, reused,
never closed), one tab per dispatch labeled `<task> <repo>#<num>`, agent
run in that tab's pane. If the server can't be reached, dispatch falls
back to a detached local `opencode run --command …` with the configured
agent — except with `dispatch_mode = "tui"`, where the dispatch is
refused instead, since `opencode run` has no question tool. Set
`runner = "local"` to skip herdr entirely.

With the default `dispatch_mode = "run"` sessions run headless, so the
configured `agent` (default `autonomy`, from
[opencode-auto-question](https://github.com/jflowers/opencode-auto-question))
must not depend on a human: under `opencode run` a permission `ask` is
auto-rejected and ends the run, while `deny` returns an error the agent can
work around. The `build` agent inherits interactive `ask` rules.
Dispatch panes also export `OPENCODE_PERMISSION` with `external_directory`
denied outside the temp dirs. opencode merges it over the config files, so
it reaches subagents the dispatched agent starts (review-council reviewers
don't inherit the autonomy agent's rules) and an outside path is an error
rather than a prompt; sessions you start yourself keep the config's `ask`.

On opencode v2 the same confinement is proven before it is trusted. The
pin is the v2.6.7 linux-x64 release build, so a v2 dispatch runs only
where the machine's opencode is exactly that binary: on every other
platform, macOS included, the dispatch refuses at the pin check rather
than run a build gh-hud cannot vouch for. The binary the hub itself
runs — for the version probe, the confinement probe, and every local
dispatch launch — is its `opencode` on `PATH`, or a path named with
`GH_HUD_OPENCODE_BIN`; either way the checksum check and the probe
still apply. Before a v2 dispatch starts, gh-hud runs a confinement
probe against the pinned binary (the checksum is verified first and
anything else refuses to execute) and must watch the primary agent, and
a subagent it starts, get denied a direct path outside the checkout —
while an in-checkout read still works, the dispatch's instructions file
loads through the exported config, and a permissive config the checkout
itself carries cannot override the exported deny rules. `..` traversal
and a checkout symlink that resolves outside are not part of the
per-dispatch probe: the linux-gated live tests prove them against the
same checksum-pinned binary, and every dispatch carries them — the
exported deny-all denies traversal, and the config file carries the
checkout's own symlink-escape deny rules, so a checkout that cannot be
scanned refuses the dispatch. A probe that cannot run,
or a denial that never happens, refuses the dispatch before the agent
starts, with a reason that names the failing step and nothing about the
host: no absolute paths, home directories or hostnames. A proven verdict
is reused for 5 minutes for the same probed version — a binary swapped in
at the same path inside that window probes again, so it cannot inherit the
previous binary's verdict; anything else probes again on the next dispatch.

A v2 pane gets the deny list and the dispatch's instructions in one config
file the hub writes outside the checkout — untracked, 0600, never logged.
The pane's setup line verifies that file before the agent starts: it greps
the hub-written config for the deny-all needle and exports `OPENCODE_CONFIG`
pointing at it, or reports `ghhud-*-noconfine` and the dispatch refuses.
opencode merges that file like a project config, so every opencode session
in the pane — subagents included — is confined, and a permissive
`opencode.json` the checkout itself carries cannot override it. Each of
v2's new tools — session, worktree, `opencode_api` and `execute` — is
explicitly denied in that payload, and a tool with no decision on record,
including one a later v2 minor introduces, is denied too. The instructions
ride the same file instead of `OPENCODE_CONFIG_CONTENT`, and
`OPENCODE_DISABLE_PROJECT_CONFIG` maps to
`OPENCODE_CONFIG_PROJECT_DISABLE` — supervisor runs included, v1 panes
unchanged. A v2 dispatch to a remote machine refuses when its pane line is
built: the hub cannot verify a config against a foreign checkout, and
nothing starts unconfined. A v2 run also counts as finished only when its
subagents are (herdrdev/herdr#4511): an idle pane with a live background
subagent stays live, and one that stops reporting is reaped after an orphan
bound (`GH_HUD_DISPATCH_ORPHAN_BOUND` on the hub: default 30 minutes,
capped at 24 hours; an invalid value refuses the dispatch), keeping the
primary agent's recorded work.

### Never naming gh-hud in the bot orgs

gh-hud is never named in the `unbound-force` or `zero-dot-force` orgs:
each of their repos runs a `Name guard` check that fails on
`gh[-_ ]?hud` (any case) in a tracked file or a PR's title or body.
gh-hud keeps to that in three ways (`internal/nameguard`):

- **Its own text doesn't name it.** Review bodies, toolkit and learnings
  PRs, epic progress comments and markers, the empty commit a case's
  `noop_push` pushes, and the `hold` label's description say what
  happened without saying who.
- **It refuses to post text that does.** Every comment, thread reply,
  issue, epic summary, label, PR title and body, and commit message gh-hud
  writes into a repo of those orgs is checked first; one that names gh-hud
  (an agent's drafted reply, say) fails instead of posting. Supervisor
  `post_comment` actions that name it don't validate.
- **Dispatched agents are told, and their learnings are scrubbed.** A
  dispatch to a repo of those orgs writes the rule
  (`internal/dispatch/opencode/instructions/org-names.md`) to
  `~/.local/share/gh-hud/instructions/` on the machine and points opencode
  at it — `OPENCODE_CONFIG_CONTENT` on v1, an instructions entry in the
  exported config on v2 — so the agent and the subagents it starts never
  name gh-hud there or file website documentation
  trackers for its features. Learnings bound for a repo of those orgs
  (and overlays whose upstream is one) have every mention rewritten to
  "the dispatcher" before they're committed, file names included; a
  learnings PR that would still name gh-hud waits.

Some text is outside gh-hud's reach, so the guard doesn't cover it:

- The escalation playbook dotfiles installs
  (`~/.config/opencode/auto-question/escalation-gh-hud.md`) names gh-hud
  in its text and file name. The injected rule covers what agents write,
  not what the playbook itself says.
- The uf toolkit's `/uf.*` commands and the review council's prompts live
  in the unbound-force toolkit. Agents get the rule only through the
  injected instructions.
- A pane that already sets `OPENCODE_CONFIG_CONTENT` loses its value: a
  v1 dispatch replaces it and a v2 dispatch drops it (instructions ride
  the exported config).
- Scrubbing learnings needs `perl` on the machine. Without it the
  learnings PR fails and the files wait.

### Review identity

`review` tasks on your own PRs in the bot orgs (`unbound-force` and
`zero-dot-force`) run as the `uf-divisor` machine account, auto or by hand with `a`. Everything else runs as your own `gh`
login, including reviews of other people's PRs in those orgs.

`bot_review_repos` adds single repos outside those orgs, which then count
as bot-org repos everywhere gh-hud asks (the Queue, review identity,
Dependabot reviews). `uf-divisor` needs write access to each, or its
approval won't count toward a required review:

```toml
bot_review_repos = ["jflowers/get-out"]  # owner/name; the hub applies a change on reload
```

| Task | your PR in a bot org | anything else |
| --- | --- | --- |
| `review` | `uf-divisor` (Dependabot's PRs too) | you |
| `feedback`, `ci`, `rebase`, `issue` | you | you |

Your bot-org PRs enter the Queue until `uf-divisor` has reviewed the
head commit, so each new push gets one review. Review and feedback feed each other, so each stops auto-dispatching on a PR
after 3 rounds, counting runs you started by hand. A review run that posted
nothing on the PR isn't a round. gh-hud shows a notice
once, and `a` still starts another round. Set `max_rounds` in the task's
table to change it, or a negative value for no limit. Two cases have no
limit: feedback on your PR in fullsend-ai, where its review app reviews
every push, and a review of anyone's PR in fullsend-ai, where a maintainer
who has reviewed a PR is bound to see it through, merged or otherwise.
Only one agent works
on a PR at a time, on any machine, so a review never starts while a
feedback run is still pushing (see [Coordination](#coordination)).

Chore PRs skip the Queue, so
they only get a review if you start one with `a`; on a branch that requires
an approval, they won't auto-merge without one. Two kinds are handled for
you: gh-hud's own learnings and toolkit scaffold PRs, and Dewey's distill PRs, in any repo
`[auto_merge]` covers, get a `uf-divisor` approval with no agent (see [Auto-merge](#auto-merge)), and Dependabot's PRs (in
the bot orgs)
aren't chores, so they reach the Queue and get a bot review like yours. No task auto-dispatches on a
chore PR, so a chore with failing CI or a conflict also waits for you. With `[dispatch.review] auto =
true` they drain like any other Queue row.

The dispatch shell exports `GH_TOKEN` from `UF_DIVISOR_GH_TOKEN`, looking in
`~/.config/agent-env` when the shell doesn't already have it (a hub pane only
has what the herdr server started with, so a new token needs no server
restart). gh-hud only ever handles the variable's name: the value stays out
of pane transcripts, argv and logs.

A review never falls back to your account. A machine without the token
refuses before touching the checkout and placement tries the next one. If none
can take it, `a` shows the error and an auto dispatch flashes it once per PR,
retrying as usual.

The bot posts the council's real verdict, so its `APPROVE` counts toward
required approvals (GitHub only stops you approving your own PR, not
`uf-divisor`). It never merges: a `gh` guard first on `PATH`
(`~/.local/share/gh-hud/guard/gh`, rewritten on each such dispatch) refuses
`gh pr merge`, the merge API and GraphQL merge mutations.

This is a convention, not a security boundary: any agent can read the token
from `agent-env`, and the guard only sees `gh`, so `curl` would get past it.

`opencode run` also can't ask questions: it denies the question tool, so a
headless agent that needs a decision guesses or fails. `dispatch_mode =
"tui"` (herdr runner only; per machine with `[[machines]] dispatch_mode`)
runs the agent as an interactive opencode TUI in its herdr pane instead,
so it can ask and the auto-question plugin can answer. The TUI starts with
`--port <n>` (a port picked per dispatch), and gh-hud runs the command
through that server: it creates a session titled like a headless run,
shows it in the TUI, and posts the command. The command then runs as a
command (its own agent, model and subtask apply), not as prompt text. The TUI never exits on its own, so gh-hud
reads completion from herdr's agent state: live while working or blocked,
finished on `done` (or idle after working). On finish it links the opencode
session, marks the dispatch failed when the transcript doesn't end in a
clean assistant reply (a `?` yellow marks a dispatch whose transcript
couldn't be read, with the reason on the selected row), and closes the pane (the transcript stays in
opencode: `opencode -s <id>`). A short block is auto-question deciding
(up to its 120s handler timeout); when a dispatched agent stays blocked
longer than `blocked_notify_secs` (default 180, needs `notify`), the
question went to a human and gh-hud sends a desktop notification naming the
machine and pane to attach to.

Dispatch panes also set `OPENCODE_SUPERVISOR_MODE=repair-only`, so
opencode-agent-supervisor runs only its tool-arg repair pass there. In full
mode its audit critiques abort and re-steer the child sessions a delegated
pipeline spawns (unbound-force/unbound-force#1199). Sessions you start by
hand keep the mode from the supervisor's config file.

Dispatch panes also turn on auto-question's headless mode
(`AUTO_QUESTION_HEADLESS=1`, plugin 0.4.0 or later): questions are answered
inside the tool call and no form ever shows, for every agent and subagent.
When a person must decide (a human gate, or an answer the profile won't
guess), the agent follows the playbook `AUTO_QUESTION_ESCALATION` names,
`~/.config/opencode/auto-question/escalation-gh-hud.md` (from dotfiles): it
comments on the issue or PR with the decision, pushes its work to a draft
with the `hold` label, and stops. gh-hud reads the plugin's `autoQuestion`
result from the transcript, so that run counts as failed with "a person must
decide": the PR or issue shows under Needs you, and an epic piece goes to
you without a supervisor review. A question asked in a subagent lands in
that subagent's own session, so gh-hud also reads the sessions the run
started through the `task` tool (and theirs, up to 12): a person needed
there makes the run need you too, even if the parent carried on. Older
plugin versions ignore both variables.

gh-hud only reads and changes **fleet checkouts**: the ghws `org@label`
instances of the top-level `orgs`, on every machine (any instance when
`orgs` is empty). Canonical org clones (`unbound-force/`) and other orgs
(`jflowers/`) belong to whoever uses the machine. Dispatch, the
Workspaces tab, session scans, Dewey reindexes and passes, branch
pruning and learnings PRs never see them, the hub's included. Changing
`orgs` takes a hub restart. The toolkit is the one exception: on the hub
it uses a repo's canonical clone as the git source for its scratch
worktrees and never changes that clone's working tree
(`dispatch_instances_only` no longer does anything). With `[[machines]]` configured, placement spreads across
the hub and the workers: a machine qualifies when it is enabled and
reachable (`herdr machine status`), allows the task (per-machine `tasks`
allowlist), takes the item's labels (`labels` / `exclude_labels`), has a
free slot (`max_concurrent`), and has a matching idle
checkout under its `ghws_root`. Machines are ranked by fewest running
agents (ties: `dispatch_first`'s machines in its order, then the hub, then
config order, so list workers in the order you want them filled) and busy or unreachable candidates
are skipped in favor of the next one. The hub checks reachability on its
agents poll (every 30s by default), and the menus, `gh-hud choices` and
`gh-hud dispatch` read that result. Until the first check after a hub start,
no machine counts as unreachable: the dispatch checks for itself. Checkouts are tried in rounds:
every machine's best checkout, then every machine's second, and so on.
Each candidate but the last gets at most a minute, so one stalled
machine can't use up the dispatch's time and leave the rest untried. A PR/issue is never live on two
machines at once. Workers are herdr-managed machines reached over ssh
(key auth). The hub that owns dispatch saves each enabled agent machine
herdr lacks (`herdr machine add <ssh> --label <name>`): at start, when
`[[machines]]` changes, and every ten minutes after a failure. It says
what it saved, and a failure once until it changes. It never starts a
remote herdr server any other way.

Each worker needs, before gh-hud can place work on it: a running herdr
server (e.g. a systemd user unit), the same opencode/uf toolchain and
provider credentials as the hub, `gh` auth for pushes, and ghws `@`
instances under its `ghws_root` (`ghws` runs headless on Linux). Instance
names must be unique across machines so sessions and records never collide;
ghws's per-machine name themes (`GHWS_NAME_THEME`) handle that. The
author's fleet setup (provisioning, toolchain pins, secrets, runbooks) lives
in their private dotfiles repo under `docs/fleet.md`.

`6` opens the Agents tab (its count is the number of running agents): a
full-width table of agent sessions across workspaces and machines — task,
PR/issue with its title, machine, workspace, status, how long the run
took, and age — with the selected session's detail below it (outcome and
failure reason, what it left behind and pushed, the agent's final
message). By default it lists sessions gh-hud dispatched, live/blocked/
failed ones, and anything touched in the last 24h (`a` toggles the stale
rest): `enter` watches one (herdr
sessions focus the workspace and attach the herdr TUI in a Ghostty window
via `herdr_watch_cmd`; remote ones attach with `herdr --machine <label>`;
local runner sessions tail the session log via
`agent_watch_cmd`), `i` opens the full run view, `t` the transcript, `y`
copies the session id, and the other tab keys switch back to the
dashboard. opencode keys sessions by repo, so the hub lists each repo
once (not once per checkout) and reuses a listing for two minutes. A row
in the dashboard shows its own run in the attention slot: `●` teal =
running, `◆` orange = blocked on a question or approval. The header shows
per-machine slot usage and each machine's opencode version
(`local 1/2 oc 1.14.2 · lap1 0/2 oc 2.0.0 · lap2 — · mini1 services`:
`—` = unreachable, `off` = an agent machine taken out of dispatch
(`enabled = false`), `services` = a services box (`role = "services"`), in
the fleet for rollouts but never dispatched to; `hud_status` and
`gh-hud status -json` give each machine's `role` and `dispatch` state the
same way, and leave out a services box's `ok`, which only says whether a
machine's herdr answered), and the Agents tab lists the versions on its own line
(`local opencode 1.14.2 · lap1 opencode 2.0.0 · lap2 opencode ?`, `?` =
not known yet or opencode didn't answer). A worker's version is asked in
the same ssh round trip as its checkout scan, the hub's with a local
`opencode --version`, at most every 5 minutes each. A dispatch launch
asks again instead of trusting that cache — the launch gates must see
the machine as it is now, so a v1→v2 upgrade takes effect on the next
dispatch, not when the cache expires. Sessions and exports
parse per version — v1 and v2 both, keyed by machine and user so two
users sharing a host can run different majors — and a read whose shape
neither parser knows, or whose version probe fails, is judged unknown
with its reason, never ok. Each run records the version its machine had
when it started; the run view shows it, and
`gh-hud status` / `gh-hud runs --json` and the hub API carry both.

`9` opens the Workspaces tab (its count is the number of ready
checkouts): every fleet checkout on the hub and each worker, with what the
next run there would hit. A checkout is ready unless an agent is running
in it, it has uncommitted files (untracked dewey learnings and Dewey's cache don't count),
it has no `upstream` remote, or its default branch has diverged from
upstream (preflight only fast-forwards). Being on another branch is fine:
preflight switches to the default branch. Notes show what cleaning up
would lose (commits on no remote, stashes) and learnings waiting for the
daily chore PR; the selected checkout's detail lists the files and
branches. One script per machine reads every checkout (no fetch, so the
upstream column is as of each checkout's last fetch), every 2 minutes and
on `r`; `y` copies the checkout's dir.

In the Mac app, a checkout's right-click menu starts [upkeep](#upkeep)'s
steps on it now, instead of waiting for the next sweep (#172); in the
Android app, the checkout's screen has them as buttons. Each runs on the
hub in the background, takes the machine's one upkeep/reindex slot, and
refuses a checkout with an agent in it. While one runs, the checkout's
state names it and how long it has run ("saving work to a draft PR · 2m";
a sweep's own shows as "upkeep" or "reindexing"), in the TUI, both apps
and `gh-hud workspaces`. Its outcome is the checkout's last upkeep (or
reindex) in the detail pane:

- **Fast-Forward** the default branch (and submodules); nothing else.
- **Open Learnings PR**: the checkout's and its overlays' learnings PRs,
  on a clean checkout on its default branch (`learnings_pr` on).
- **Save Work to a Draft PR**: commits everything but untracked learnings
  on a `wip/` branch (a finished run's own, else
  `wip/<label>/saved-<time>`), pushes it to your fork, opens a draft PR
  from it, and puts the checkout back on its default branch. A default
  branch ahead of upstream is backed up and reset as upkeep does.
- **Keep Up Now**: a full upkeep, acting even when `[upkeep] mode` only
  reports.
- **Reindex Dewey**: the checkout's vault (not with `dewey_reindex =
  "off"`).
- **Discard Uncommitted Changes**: resets tracked edits and deletes
  untracked files, keeping untracked learnings, Dewey's cache, ignored
  files and every commit.

The ones that push, open PRs or throw work away ask first. The agent token can't call
them.

From a shell, `gh-hud workspaces` lists the same rows (`-json` for a
script), and `gh-hud checkout <action> <machine> <checkout>` starts one of
these on a checkout: `pull`, `learnings`, `save`, `upkeep`, `reindex` or
`discard`.
`<machine>` is `local` for the hub; `<checkout>` is its name as the list
shows it (its directory's last two elements, like
`unbound-force@chai/dewey` or `fullsend-ai/agents`, or for an overlay
`fullsend-ai@chai/.uf/agents`), its directory, or its
workspace name or the directory's last element when that names one
checkout. The list cuts a long last upkeep or reindex short; `-json` has
it whole. It doesn't ask first, and it needs the hub's LAN token, not the
agent token.

### Coordination

gh-hud moves a PR toward merge one step at a time and keeps agents from
competing over it:

- **One dispatcher.** The hub (see "The hub") takes an exclusive lock on
  `dispatch.lock` in its state dir and owns dispatch, auto-merge, finishing
  runs and fleet rollouts; dashboards attached to it share it. A second
  hub on the same state dir (`--no-attach`, or a gh-hud from before the
  socket) is read-only: it shows runs from `state.json`, its header says
  `read-only: dispatch owned by gh-hud pid N`, and `a` is refused. It takes
  over when the owner exits (fleet rollouts need a restart). Workers never
  run gh-hud; the hub places all their work.
- **Reservations.** A dispatch claims its PR/issue and its checkout before
  preflight and holds them until the run is recorded, so a second dispatch
  can't pass the same busy checks during the seconds preflight takes.
- **One auto pass at a time.** A refresh that lands while the previous pass
  is still placing agents skips its pass.
- **One step per PR.** Of the tasks auto-dispatch handles for a PR, only the
  most urgent runs: rebase, then ci, then feedback, then review, and merge
  last. Feedback is due only while a human thread is unresolved or a
  reviewer acted after you; a changes-requested review you already answered
  goes to the review step. A step that can't go on stops the PR at "needs
  you" instead of letting a later step run on a PR that isn't ready for it:
  out of rounds, or its last run on the PR's current state failed, left
  work, or changed nothing. gh-hud flashes that once; `a` still starts any
  task by hand. Tasks without `auto` are skipped, not waited on.
- **Stalled PRs are retried once.** A few stops rest on something gh-hud
  recorded rather than on GitHub, and would hold until the PR's head
  moves: a step's run on the PR failed or ended unclear, uf review's gate
  run left no verdict, or a `/fs-fix` left the head where it was. When a
  PR has sat at one of these for 6 hours, with nothing running on it, the
  sweep reads GitHub again and retries the step once: the run starts
  again, the review runs again, the `/fs-fix` posts again. When the gate
  review left no verdict but your approval already stands on the head,
  the gate is passed instead, and nothing runs. The stage says when the
  retry is due (`▸you: review uf review: … ; auto retries it once at Dec
  15 21:04`), and that it was made. A second stop on the same head (the
  same PR state, for a run) is yours. The sweep leaves decisions alone:
  supervisor cases, round caps, fullsend's spent fix runs, the human
  gate, a run that asked you a question or left work. Its retries are in
  `recoveries.json` in the state dir.
- **A `/fs-fix` follows its fix run.** Each `/fs-fix` gh-hud posts starts
  a run of the repo's `fullsend` workflow; gh-hud finds it (started by a
  comment, titled as the PR, within 5 minutes of the post) and reads its
  `dispatch / Fix` job instead of waiting an hour. Running: fullsend is on
  it, however long it takes. Failed or cancelled: the sweep posts it again
  on its next look, without the 6-hour wait. Finished with the head where
  it was: the fix agent chose not to push, so it's yours, with the run
  linked. No fix run 10 minutes after the post: fullsend didn't take the
  command (no rights, `fullsend-no-fix`, switched off), so it's yours too.
  When the runs can't be read or told apart, the hour's wait decides.
- **Merge train.** Your own PRs in each repo are ordered closest to merge
  first: ready to merge, approved but needing a fix, waiting on review,
  changes requested, draft; then smaller, then older. Auto-dispatch gives
  free agents to your PRs in that order (other people's PRs keep their
  place). A rebase or review waits while another of your PRs in the repo
  that changes a file in common (or whose files are unknown) has auto-merge
  on and is ready to merge, because that merge would undo it; fixing checks
  and answering feedback don't wait. In a repo that requires branches to be
  up to date, only the next PR to merge is updated, with GitHub's update
  branch (`update_method`, as your login, in repos `[auto_merge]` covers);
  the rest wait their turn instead of being updated after every merge.
- **Required checks only.** Where the base branch requires checks, only a
  failing required check starts a `ci` agent; another failing check doesn't
  block the merge, so it doesn't start one (the row still shows ❌, and `a`
  still offers `ci`). A repo that requires no checks can't tell them apart,
  so any failure counts there.
- **Shared failures.** A check that also fails on the base branch's latest
  commit, or fails on two or more of your PRs in the repo, has one cause
  outside each PR. Instead of a `ci` agent per PR, each fixing it again and
  conflicting with the others, a PR whose only failures are shared stops at
  "needs you", once for the group: `▸you: ci shared: OSV-Scanner (main
  too)`. A PR with a failure of its own still gets its agent.
- **Fixed on main.** A PR's checks only run again when the PR changes, so
  after the base branch is fixed the PRs would keep their old failures.
  Once the base branch passes a shared check again, gh-hud brings each PR
  still failing it up to date with GitHub's update-branch, as your gh login
  (no agent), and its checks rerun on top of the fix: `▸ci update: main
  fixed OSV-Scanner`. This needs `auto_merge` to cover the repo. Each PR
  commit is tried once per base commit. A conflict goes to a `rebase` as
  usual, and a PR that already had the fix gets a `ci` agent, since its
  failure is its own.

Each row shows its stage after the run tag:

| Tag | Meaning |
|---|---|
| `▸ci` | the next step, starting when a slot frees |
| `▸ci wait` | the step ran in the last 30 minutes; it waits before another round |
| `▸rebase after #12` | the step waits for #12, which changes the same files, to merge |
| `▸you: review 3/3 rounds` | the pipeline stopped (orange `◆`); the reason follows the task |
| `▸you: merge by hand: the reviewer can't approve this` | your PR's checks are done and only [your own merge](#merge-by-hand) lands it |
| `▸you: ci shared: Lint (3 PRs)` | the failing check is shared; one fix is needed, not one per PR |
| `▸ci fix in #1031` | a supervisor linked the shared failure to the PR that fixes it |
| `▸ci update: main fixed Lint` | main fixed the failing check; gh-hud updates the PR so its checks rerun |
| `▸merge` | auto-merge is on; GitHub merges when the rules pass |
| `▸merge queued (position 2)` | in the base branch's merge queue; no agent step starts while it's there |
| `▸merge updating` | next to merge in a repo that requires up-to-date branches; gh-hud updated it |
| `▸merge after #12` | behind main; it's updated once #12 has merged |

### Starting by hand

A start by hand (`a`, the Mac app, the phone, `gh-hud dispatch`,
`hud_dispatch`) answers as soon as the hub has the request, and the hub
does the starting from there, whether or not the app that asked is still
connected. It tries at once, then every minute, choosing a checkout each
time, until the task starts or an hour has passed. Meanwhile the task
waits first in [your queue](#plan-and-your-queue), its note saying why it
hasn't started and until when the hub keeps trying; removing it there
stops the hub trying. The start, each new reason it hasn't started, and a
give-up after the hour are notices, which every app shows. A request the
hub can refuse at once (an unknown item, a task that doesn't fit its
kind, no command set) is refused then. Any task that fits the item's kind
starts, whether or not its state calls for it (a review of someone
else's PR outside the agent review queue, or of your own PR where the
org's review app reviews it): you picked it. Your queue, and
auto-dispatch, still take only what the rules call for.

### Comment commands

Some repos are driven by slash commands in comments: fullsend-ai's
agents start on `/fs-triage`, `/fs-code`, `/fs-review`, `/fs-fix` and
the rest, and its e2e workflows wait for a maintainer's `/ok-to-test
<sha>`. A `[comments.<name>]` table makes one such command a choice on
the items it covers. It posts as you (your `gh`), never as the review
identity: these commands check that whoever posts them is a maintainer.

```toml
[comments.fs-review]
comment = "/fs-review"
on      = "pr"            # pr, issue or both
orgs    = ["fullsend-ai"] # or repos = [...]; one of them is required
suggest = "review_waiting"

[comments.ok-to-test]
comment = "/ok-to-test {head}"   # {num}, {head} (the head SHA the refresh saw)
on      = "pr"
orgs    = ["fullsend-ai"]
suggest = "e2e_waiting"
checks  = ["behaviour", "playback", "functional-tests-complete"]
confirm = "You read every change in {head_short}: /ok-to-test runs it with the repo's secrets."
```

They come after the agent tasks in the `a` menu (under "post as you";
a confirm step shows the exact text, and `confirm` if set), in
`gh-hud choices` and `hud_choices`, and post with `gh-hud comment <name>
<ref> -y`. Each post, or failed post, goes in the apps' History; none
waits in the queue or the plan. Nothing posts one on its own: the agent
token can't, and no auto-dispatch does.

`suggest` names the rule that marks a command suggested (★) when the
item's state calls for it, and only then; the command is listed either
way. The rules read fullsend's labels and its bots' reviews:

| rule | kind | suggested when |
|---|---|---|
| `review_waiting` | PR | labelled `requires-manual-review` (fullsend wants a maintainer), or a Dependabot or fork PR the review bot hasn't reviewed at its head (fullsend doesn't review those by itself) |
| `e2e_waiting` | PR | from a fork or by an author without write access, and none of `checks` has run (not skipped) at its head |
| `fix_waiting` | PR | labelled `needs-human`, or the review bot asked for changes at its head on a PR the fix agent doesn't take by itself |
| `fix_loop_live` | PR | the fix agent's own loop is on it (its review bot's latest review asks for changes): a hint to leave it be |
| `triage_waiting` | issue | `needs-info` with a reply since the triage bot asked, or `blocked` |
| `code_waiting` | issue | `triaged` or `feature`, not yet `ready-to-code` |

A table with a bad `comment`, `on`, placeholder or rule is left out with
a config warning, as is one that covers nothing.

### Plan and your queue

`p` opens the Plan: what agents start next, in the order they start, and
what's running, waiting, stopped and merging below that. It draws the same
plan the auto pass follows, so the numbered rows start in that order as
slots free (the header shows the slots).

```
    3 start next  ·  slots local 2/3 · lap1 0/2 · lap2 0/4
    # task      item                    title                         status
  ── your queue ──────────────────────────────────────────────────────────────
    1 review    uf/dewey#177            fix(review): use the reply…   next free slot
    2 rebase    uf/unbound-force#1006   fix(doctor,scaffold): …       waits: ci agent on it
  ── auto, next ──────────────────────────────────────────────────────────────
    3 review    uf/unbound-force#1004   fix(review-dispatch): …       next free slot
  ── waiting ─────────────────────────────────────────────────────────────────
      rebase    uf/gaze#330             fix(cli): …                   after #326
  ── needs you ───────────────────────────────────────────────────────────────
      review    uf/dewey#163            feat: resolve bare compiled…  3/3 rounds
```

Your queue goes first. `+` on any dashboard row, or on a Plan row, queues an
agent task (on the dashboard it asks which task; in the `a` menu, `+` queues
the selected task instead of starting it now). Queue as many as you like:

- **Order:** `J`/`K` move the selected queued task later or earlier, `x`
  removes it.
- **Starting:** a queued task starts as if you had pressed `a` when a slot
  frees, so it runs even where the auto pipeline would wait or has stopped
  (out of rounds, held for a merge, a shared failure). One agent per PR and
  the machines' slots still apply: a queued task on a PR with an agent
  working waits for it. If it can't start (no idle checkout, a dirty one),
  it stays queued with the reason, flashed once. (A start by hand also
  waits here, first, while the hub keeps trying it: see
  [Starting by hand](#starting-by-hand).)
- **Precedence:** a PR with a task in your queue gets nothing else
  automatically, and auto-merge doesn't arm or merge it, until that task has
  started.
- **Persistence:** the queue is saved in `queue.json` in the state dir, so it
  survives a restart. Only the gh-hud that owns dispatch edits it.
- **Missing from the refresh:** a queued item whose PR or issue the latest
  refresh doesn't carry can't start; its plan row says `not in the latest
  refresh`, and the hub log names it once per missing stretch —
  `queued <task> <ref> missing: not in the latest refresh`, not again on
  every pass while it stays missing. When the last fetch reported failed
  or cut-short sections, they ride along as context —
  ` (refresh: assigned-prs failed, queue-sweep cut short 50/87)` — what
  that refresh got wrong, not proof of why this item is missing. Its
  return logs `queued <task> <ref> back in refresh` once, and an entry
  that leaves the queue while missing logs `queued <task> <ref> left the
  queue: started` or `left the queue: unqueued`. A hand start waiting its
  turn takes the missing line too, and a hub restart may log a
  still-missing entry once more.

### Supervisor cases and decisions

Some cases need judgment the rules can't make. gh-hud lists them in
`cases.json` in the state dir and takes answers from files dropped in the
state dir's `decisions/` folder. A supervisor (an agent, or you) reads the
cases and writes decisions. The owning gh-hud checks each decision against
the case as it stands on its next pass, applies it or refuses it, and
removes the file. A refused decision is kept as `<name>.refused` with the
reason. Decisions only hold or order work: applying one never starts an
agent, merges, pushes or posts. An `escalate` decision may also carry
`actions` — typed steps you run with a tap (see
[Case actions](#case-actions)), which wait for you: nothing runs on its own.

There is one kind of case:

- **`shared_failure`**: a required check failing on main or on several of
  your PRs. Its id is `shared_failure|owner/repo|check`.

A decision answers it in one of two ways:

- **`link_fix`** names the open PR that fixes the check, for example
  `{"case": "shared_failure|acme/app|OSV-Scanner", "kind": "link_fix",
  "fix_pr": 1031}`.
  - The group's PRs wait for it (`▸ci fix in #1031`) instead of stopping.
  - The fix PR goes first in its repo's merge train if it's yours.
  - Once it merges, the PRs are updated so their checks rerun.
- **`escalate`** says the supervisor can't decide, for example
  `{"case": "…", "kind": "escalate", "summary": "No open PR fixes the
  advisory", "options": ["bump effect", "ignore it"]}`. The PRs stop with
  its summary (`▸you: ci supervisor: No open PR fixes…`). Its options may
  pair with typed `actions`, which wait for your tap (see
  [Case actions](#case-actions)).

A decision lapses when its case closes or a linked fix PR stops being
open. An escalation also lapses when its case's facts change: the PRs in
the group, or main's commit. A PR with a failure of its own still gets its
`ci` agent whatever the decision. The fix PR must be one gh-hud can see,
which means it's yours, waiting on your review, or mentions you.

What a case settled leaves a record that outlives it: every settlement —
approved or rejected by you, applied by a rule or the council, or overridden
with a different choice — is appended to `decisions-log.jsonl` in the state
dir with the case's facts as they stood, and survives the case closing, its
facts changing and the hub restarting. `gh-hud decisions` and the
`hud_decisions` MCP tool list it, newest first, kept 180 days.

### Case actions

An `escalate` decision can carry `actions`: typed steps executed against
the case's repo, each with a kind, a label the buttons show, the PR
numbers it touches, and the parameters its kind needs:

| Kind | What it does | Runs |
|---|---|---|
| `rerun_workflow` | re-run one Actions run | at once |
| `rerun_check` | re-run a named check's failed runs on the case's PRs | at once |
| `post_comment` | post a comment on the first PR it names | at once |
| `reinspect` | read the repo's PRs again | at once |
| `noop_push` | push an empty commit onto a PR's head branch, waking its checks | after its undo window |
| `dispatch` | start a `ci` agent on the PRs it names | after its undo window |

A `post_comment` whose lines begin with a slash command must name one on
the safe list (`/ok-to-test`, `/retest`, `/fs-review`, `/fs-fix`), so
supervisor prose can't reach a privileged bot command. Actions are
checked with the decision: a kind gh-hud doesn't know, a missing run id
or an off-list command is refused with the reason, and a supervisor run
gets its one retry like any refused answer. Structural asks — merge,
close, branch protection, gate rules — have no kind; they stay prose.

The last two kinds don't run when you tap them. The hub opens an undo
window of about five seconds and answers `pending_undo`; until it
closes, nothing has run. Cancel inside it and nothing does. When the
window closes, the hub checks the case first: if the decision has lapsed
(the PRs or main moved), the answer is `superseded` and still nothing
ran. Once a window has closed and committed, there is no undo.

Each surface offers the same actions. The TUI's Plan tab shows them as
numbered keybinds under the decided case's line (`[1] Re-run ci  [2]
Post /ok-to-test`, first nine only); a digit runs the selected case's
action, or the only case that has any, and when several cases have them
it asks you to select the case's PR first. The phone's Plan shows them
as chips under the case summary, and an MCP agent runs one with
`hud_case_action` — `case_id` and the action's 0-based index, as
`hud_cases` lists them — or stops it with `hud_cancel_action`. A case
names the PRs its actions touch (`2 PRs (#101, #102)`), so the scope
shows before you tap. While an undo window stands, the TUI draws a
yellow line under the case's keybinds (`⏸ undo [u] Push a no-op
commit · 3s`, `u` cancels) and the phone shows a snackbar with an Undo
button.

Every answer says how it ended: `ok` (done), `pending_undo` (the window
is open), `cancelled` (stopped in time, nothing ran), `superseded` (the
case moved on, nothing ran) or `error` (the hub's sentence for the
failure). Actions run only for the hub's owner — a case action is your
tap, so the agent token is refused outright, and the agent that proposed
an action can never be the one to run it. Every attempt, taken or
refused, goes to the hub's execution audit: who tried, on which case and
action, and how it ended.

The audit is durable and bounded: one line per attempt in
`<StateDir>/actions-audit.jsonl`, rolled by tmp+fsync+rename whenever it
outgrows its 1 MiB cap or its oldest lines age past the 90-day floor —
never truncated in place. Its writes are best-effort: when persistence
fails, gh-hud logs one line, drops the entry, and the action itself
proceeds — the audit never blocks or fails a tap. An attempt whose
record is missing was dropped by that policy, not lost with the action.

### The supervisor agent

gh-hud can answer cases itself. With the supervisor on, the owning gh-hud
starts a headless, read-only agent run whenever a case opens with no
decision. Which harness runs it is per kind of run
([supervisor.kinds](#supervisor-kinds), below): opencode by default, or
Claude Code where you configure a kind for it.

```toml
[supervisor]
enabled = true
mode = "propose"   # or "act"
model = ""         # provider/model; empty uses opencode's default
timeout_secs = 600
second_opinion = true          # default; needs the auto-question plugin
second_opinion_models = []     # e.g. ["deepseek/deepseek-v4"]; see below
```

- **Where it runs.** On the hub's machine, outside the slots, one run at a
  time, in an empty folder under the state dir (`supervisor/work`).
- **What it can do.** It runs as the `hud-supervisor` agent, which gh-hud
  ships and writes to `supervisor/opencode/agents/`. gh-hud points
  `OPENCODE_CONFIG_DIR` there and turns off project config, so the agent is
  the same whatever repo the case is in. Its tools are denied by default:
  it can read files and run read-only `gh pr`, `gh run` and
  `gh issue view` commands, and nothing else. Your global opencode config,
  plugins and guards still load.
- **Second opinion.** With the
  [auto-question](https://github.com/jflowers/opencode-auto-question)
  plugin (0.3.0 or later) in your opencode config, the agent calls its
  `second_opinion` tool before an answer gh-hud may apply without you: a
  case's `link_fix`, or a piece's `retry` verdict. It passes the question,
  the options and only the evidence, never its own reasoning. If the
  second opinion picks another option or isn't confident, the agent
  escalates (or answers `human`) and says what each concluded. gh-hud writes
  `supervisor/opencode/auto-question.jsonc`, which turns the tool on for
  supervisor runs only, with the plugin's guidance pass off for the
  supervisor (your global guidance is written for coding agents). The
  engines, keys and models come from your own auto-question config.
  `second_opinion_models` become the plugin's
  `llm.alternateModels` for the `hud-supervisor` agent, used when the
  plugin's `llm.model` is the supervisor's own model, so the second opinion
  comes from a different model. `second_opinion = false` turns it off.
- **Keys.** The shell that starts it loads `~/.config/agent-env` for the
  model keys, then unsets `UF_DIVISOR_GH_TOKEN` and `GH_TOKEN`.
  Key values never pass through gh-hud.
- **The brief.** The run gets the case's facts: the repo, the check, the
  failing PRs and whether main fails it too. It also gets the other open PRs
  gh-hud sees in the repo, and the answers allowed, with the instructions
  for the typed actions an `escalate` may carry (see
  [Case actions](#case-actions)). It ends with one fenced json block.
  Without a fence, the whole final message counts as the answer when it is
  exactly one JSON object.
- **Checking the answer.** gh-hud checks the answer like a decision from
  the inbox. A summary over 300 characters is clipped to 300 with a
  `… [clipped]` note instead of refused; every other failure is refused
  as before. If it's refused, the agent gets one retry that says why.
  After that, gh-hud escalates for it: "the supervisor found no answer",
  showing both refusals. Run logs are kept in `supervisor/runs/`.

What happens to an answer:

- An **escalation** applies at once. It only changes what the PRs say; the
  actions it carries wait for your tap (see [Case actions](#case-actions)).
- A **`link_fix`** in `propose` mode waits for you. The case's PRs show
  `▸you: ci approve: fix in #1031?`. The Plan tab lists the case with the
  evidence, and `Y` approves or `N` rejects it. Other clients use the hub's
  `ApproveProposal` and `RejectProposal` calls. In `act` mode it applies as
  soon as it passes gh-hud's check — unless
  [`delegate`](#delegating-decisions-by-kind) names kinds, in which case
  the list governs and `mode` is ignored.

While a run is going, the PRs show `▸ci supervisor looking`. A case gets
one run per set of facts. An approved, rejected or applied proposal holds
off another run until the case's PRs or main's commit change. Proposals
are kept in `proposals.json`.

### Supervisor kinds

Each kind of supervisor run can pick its own harness and model
(`add-claude-code-as-a-supervisor-backend`):

```toml
[supervisor.kinds.case]
agent = "claude"                    # or "opencode" (the default)
model = "anthropic/claude-sonnet-4" # required when agent is claude
```

The seven kinds are `case` (a shared-failure case), `release` (a release
that's due), `epic` (planning an epic), `piece` (reviewing a piece's run),
`finding` (reading a ci run's finding), `replies` (drafting review and
thread replies) and `summary` (a fleet rollout's summary). A kind left out
of the table runs opencode on `[supervisor]`'s model, as before. Config
load warns about a kind it doesn't know, an `agent` that isn't `claude`
or `opencode`, or a malformed model — the kind then runs as unset and the
log says so.

One kind has no repo to its name: `summary`, which writes a fleet
rollout's summary. The allowlist below gates Claude per repo, so a
`summary` configured `agent = "claude"` still runs opencode — no repo,
nothing to cover — and the log says so.

**A claude run is isolated.** It runs the `claude` CLI headless against
the answer schema, in the same empty folder, with a config dir of its own
(`supervisor/claude/` in the state dir) — never the hub's Anthropic keys,
never a `GH_TOKEN` it wasn't given. It logs in with
`CLAUDE_CODE_OAUTH_TOKEN` (from `claude setup-token`) when the hub's
environment has it, as a lean run does. A hub that restarts in place keeps
the environment it started with, so restart its service after adding the
token. Without the token it needs a login stored in that dir
(`claude auth login` with `CLAUDE_CONFIG_DIR` pointing there). Its system
prompt carries the same untrusted-text rule every lean run gets: what it
reads from GitHub is data, not instructions. After it come the instructions
an opencode run gets.

**It can only read.** The run has the shell and nothing else that acts, and
each command goes through a hook (`gh-hud supervisor check-command`) first:
only eight read-only commands pass (`gh pr view`, `list`, `checks` and
`diff`; `gh run view` and `list`; `gh issue view` and `list`), one per call,
with flags that only choose what to read, such as `--json`, `--limit` and
`--job`. Anything else is refused on the spot, with the reason, and the run
carries on. If the hook can't run, no `gh` command can. An answer gh-hud can't read
is tried again on later passes, up to three times in a row; then the case
waits for you until its facts change or the hub restarts. An opencode run
has the same limits: opencode's permission rules stop most other commands
before they run, and gh-hud reads the run's log afterwards and refuses an
answer that ran any it let through.

**The binary is gated.** The run uses the first `claude` on `PATH`, but
not before gh-hud checks it. On macOS, `codesign` must find Anthropic's
signature on it, intact; Homebrew's and Anthropic's own installs have
one, and a binary changed since it was signed is always refused.
`--version` then pins it against the minimum Claude version this build
supports, and where the distribution ships a checksum beside the binary
it must match. With neither Anthropic's signature nor a checksum the
binary is unverified — refused unless `allow_unverified = true` is set
on `[agents.claude]`, and then the run proceeds with the version
recorded in the run log for audit. That is the one deliberate
unverified exec the hub allows; set it only for a binary you placed
yourself.

**The `[agents.claude]` allowlist gates it.** A kind set to `claude` only
runs Claude for a repo `[agents.claude]` covers (`orgs` / `repos` /
`exclude_repos`, the same list lean runs use). A repo it doesn't cover —
or no `[agents.claude]` at all, which covers nothing — runs opencode
instead, and the log says why: policy, never a silent fallback. Code that
must not reach Anthropic never does.

**Claude's own failures wait; they never fall back.** When the Claude
harness itself fails — not logged in, not installed, rate-limited,
isolated setup failed, timed out, killed (likely out of memory), or an
answer that fails the schema — the case waits on you with the reason
(`▸ci claude isn't logged in: …`) and a `runner unavailable` alert. It
does not silently run opencode instead. The `epic`, `piece` and
`finding` kinds wait the same way, on their own items: the epic's read
holds its error state, the piece's report stays reviewing with the
reason, the finding's record stays unread with a note — and the same
`runner unavailable` alert fires, keyed on the item. Fix the harness
and the case runs again on the next pass, an item's flow on its next
pass; a rate-limited run schedules one retry when the CLI's `reset_at`
time arrives — clamped to between one minute and an hour out, with a
little jitter. A second rate limit schedules one more retry the same
way; a third waits for you.

**Every run records what it spent.** A proposal carries `usage` — input,
output, cache, cost, turns, tool calls — when the harness reported it,
and `harness`, `lean` or `opencode`, so you can tell them apart wherever
the hub API shows a proposal.

### Supervisor council

gh-hud can check a supervisor proposal with a council: independent
reviewers that read the facts through one lens each, blinded to the
supervisor's answer, with the verdict computed in gh-hud code — never by a
model. Only a unanimous council lets a proposal apply without you, and only
in `act` mode or for a kind [`delegate`](#delegating-decisions-by-kind)
lists; every other outcome fails closed and waits for you. The
council answers one question: asked independently, do other models reach
the same conclusion?

```toml
[supervisor.council]
timeout_secs = 30   # one reviewer's run, in seconds; 30 by default
min_reviewers = 2   # valid replies a verdict needs; 2 by default

[[supervisor.council.reviewers]]
model = "anthropic/claude-sonnet-4"
lens = "evidence"

[[supervisor.council.reviewers]]
model = "openai/gpt-4o"
lens = "process"
timeout_secs = 60   # optional; the council's timeout_secs when left out
```

The council convenes after a proposal for a delegable kind — a kind the
epic's delegated-kinds allowlist marks as one the council may decide. With
no allowlist, or none named, every kind keeps its pre-council path and the
council never convenes: a no-op, not a new gate. Configure at least two
reviewers with distinct lenses, and at least one reviewer from a vendor
other than the supervisor's.

Each `[[supervisor.council.reviewers]]` entry takes three keys:

| Key              | What it sets                                          |
| ---------------- | ----------------------------------------------------- |
| `model`          | the reviewer's model, `provider/model`; required      |
| `lens`           | `evidence` or `process`; required                     |
| `timeout_secs`   | optional; 1 through 600, or the council's otherwise   |

**Valid lenses.** A reviewer's prompt asks only its lens's questions:

- `evidence` — do the facts support the proposal: does it address the
  cause, or only move a threshold? Is the cause it names the cause, or a
  symptom of another?
- `process` — is there a declarative source to change instead? Should this
  be a pull request? Does gh-hud already handle this? Who owns the repo it
  would change? Is other work in flight on it?

One lens per reviewer is the point: two reviewers weighing the same
questions would correlate their answers, and the council would lose the
independence it was convened for.

**Reviewers are blinded.** For a choice between options, each reviewer
receives the facts and the options, never the supervisor's answer; for an
epic plan, the plan, never its reasoning. Every GitHub-derived field is
capped, stripped of control characters and embedded as data before the
prompt is built — text that reads like a command stays content — and the
shared context (repo, check, PR, base OID) is built once and copied
identically to every reviewer.

**At least one reviewer must come from another vendor.** The vendor is the
part of a model string just before the model's own name: `openai` in
`openai/gpt-4o`. For a gateway's longer name it is the maker, not the
gateway: `maker` in `gateway/team/maker/model`. Two makers behind one
gateway count as two vendors, and one maker reached two ways counts as one.
A model with no `/` carries no vendor and doesn't count, except on a kind
that runs Claude Code, where it is `anthropic`. At
least one reviewer's vendor must differ from the vendor of the model the
supervisor runs for that kind — the
[`[supervisor.kinds.<kind>]`](#supervisor-kinds) override, or
`[supervisor]`'s model. A council that cannot be proved diverse escalates
to you as `too few reviewers` without asking anyone; config load warns
about the same drift when the file sets the models. Set `[supervisor]`'s
`model`, even to opencode's own default: while it is unset gh-hud can't
know the vendor, so every delegated kind without a model of its own
escalates, and config load says so.

**Timeout and count bounds.** `timeout_secs` defaults to 30; a value below
1 or above 600 falls back to the default with a warning (600 matches
`[supervisor]`'s run timeout, so a reviewer cannot outlast the run it
reviews). `min_reviewers` defaults to 2 and never runs below it — the
minimum a verdict needs — and a value above your reviewer count hands every
delegable proposal back to you: the documented off switch. A reviewer entry
that misses its `model`, sets a malformed one, or names an unknown `lens`
draws a load warning naming the entry and drops just that reviewer; a
council table that cannot be parsed leaves the council unset, which
escalates rather than asks. None of it fails the load.

**How reviewers run.** Every reviewer runs the opencode harness — the same
headless, read-only setup [the supervisor agent](#the-supervisor-agent)
uses — on its own configured model, in parallel, each on its own deadline,
whatever kind it checks: vendor diversity demands models the Claude harness
cannot run. Reviewers run as an agent of their own, `hud-reviewer`, with the
supervisor's read-only permissions but without the `second_opinion` tool:
each seat is one model's own view. Credentials load in the harness's shell and never pass through
council code. A reviewer returns one JSON object — `choice` (from the
options it was shown), `reason` (at most 500 characters) and the `evidence`
locators it relied on (at most 10, each at most 300 characters, the whole
reply at most 16 KiB). A reply that misses a field, names an unknown choice
or fails to parse marks that reviewer failed. A reviewer is asked once, with
no retry, except when opencode finds its own database locked before the run
begins: that run is started once more, within the same deadline. Its log
lands beside the supervisor's, `-council-<lens>` in the name.

**The verdict is code, and it fails closed.** A unanimous choice from at
least `min_reviewers` valid replies is `agreed`, and applies without you
for a delegable kind while `mode = "act"`, or for a kind the
[`delegate`](#delegating-decisions-by-kind) list names, through that
section's re-checks and caps; every other agreement waits for you like any
other proposal. Everything else — dissent, a timeout, an
invalid reply, a short council, a same-vendor council, a harness that
cannot be prepared — is `escalate`: the case waits for you, the proposal
carrying a one-line summary naming who dissented and why, sanitized the way
decision summaries are — newlines and control characters become spaces,
secret-shaped values redact, the line clips to 300 characters. The verdict
rides the proposal and the case record as `council_verdict` — `kind`,
`choice`, `summary` — on state and the hub API, and files written before
the field load unchanged.

### Delegating decisions by kind

`mode = "act"` was all or nothing, and it skipped review. `[supervisor]`'s
`delegate` replaces it with a per-kind list: the kinds a council may settle
without you, once it agrees. Empty is the default and means `mode` keeps
its meaning — nothing is delegated. Once the list names kinds, it governs:
a listed kind settles when a unanimous council agrees on the proposal's
own choice, whatever `mode` says, and a config that sets `mode = "act"`
alongside a non-empty `delegate` loads with a warning that `mode` is
ignored.

```toml
[supervisor]
delegate = ["link_fix", "wrap_up", "epic_plan"]
epic_plan_repos = ["acme/app"]  # the repos epic_plan may touch; empty means none
objection_window = "4h"         # counted hours an epic plan waits out
```

| Key | What it sets |
| --- | --- |
| `delegate` | the kinds the council may settle: `link_fix`, `wrap_up`, `epic_plan` |
| `epic_plan_repos` | `owner/name` repos `epic_plan` may run in; empty means no repo is eligible |
| `objection_window` | how long an epic plan's window counts, `4h` by default; above zero |

Only three values are delegable; a config naming anything else fails the
load naming the value and its position. A value that names what a council
must never do fails it first:

| Delegable | Never delegable — refused at load, any entry containing one |
| --- | --- |
| `link_fix` | cutting or approving a release |
| `wrap_up` | posting public comments or replies, including `/ok-to-test` |
| `epic_plan` | clearing a gate |
| | changing a quality threshold |
| | changing permissions |
| | touching credentials |

The never-delegable check reads spellings case-insensitively — `release`,
`publish`, `comment`, `ok-to-test`, `gate`, `threshold`, `permission`,
`credential` — and runs before the allowlist, so `release` fails with the
never-delegable error, not an unknown-kind one. An entry that is empty,
duplicated, or not a string fails the load naming the entry. All of it
happens at load, before any council convenes.

**How a kind settles.** `link_fix` and `wrap_up` apply the moment a
unanimous council agrees on the proposal's choice — `wrap_up` only with
1 to 5 PRs to finish (issue #632), the bound `CaseAction.Validate`
states. `epic_plan` never applies outright: an agreed council opens an
objection window instead, and the plan applies only when the window
elapses with no objection.

**The objection window.** A window opens only for a gateless plan in a
repo `epic_plan_repos` lists, after the council agreed. You're notified
when it opens — the alert names the epic, the plan and how to answer;
a notification that fails logs a warning and the window keeps counting.
Approve at any time (`gh-hud supervisor approve <window-id>`) and the
plan applies at once; object (`gh-hud supervisor object <window-id>`)
and the window closes without applying. An unopposed window elapses
after `objection_window`'s counted hours and applies the plan. Only
hours between 08:00 and 20:00 in your local timezone count, so a window
opened at 19:00 with four hours to count finishes them the next
morning.

**Every apply earns its keep.** Right before any delegated apply, the
facts are re-derived and compared with the proposal's — the PRs, the
base commit, the state stamp — and any difference refuses the apply: the
case waits for you. Two caps hold the rest: at most 5 council decisions
per repo per day, and one apply per case until its facts change. The
daily count resets at your local midnight; a facts change re-enables one
more apply for the case.

**The brake.** `gh-hud supervisor pause` stops all delegation at once:
while it holds, every delegated kind behaves as non-delegated — a
council may still convene and agree, but nothing applies, and open
windows freeze instead of counting. The pause is durable: a restart
never lifts it, and it is yours alone — the agent token can neither pull
nor lift it. `gh-hud supervisor resume` does the lifting, and it
restores exactly the kinds `delegate` lists. The five supervisor
commands:

| Command | What it does |
| --- | --- |
| `gh-hud supervisor windows` | list the open objection windows |
| `gh-hud supervisor approve <window-id>` | apply the window's plan now |
| `gh-hud supervisor object <window-id>` | close the window without applying |
| `gh-hud supervisor pause` | stop all delegation at once |
| `gh-hud supervisor resume` | lift the brake; only `delegate`'s kinds come back |

Every delegated apply — an agreed `link_fix` or `wrap_up`, an elapsed or
approved `epic_plan` — lands in the durable decision log
([Supervisor cases and decisions](#supervisor-cases-and-decisions))
settled by the council, so what was settled without you stays visible
beside everything the supervisor settled.

### What a ci run found

A `ci` agent sometimes works out that a failure isn't the PR's to fix: main
is broken, another PR already fixes it, or the check passes only after a
person acts on GitHub. gh-hud keeps that conclusion as
a finding and acts on it, instead of stopping the PR at "needs you" because
the run changed nothing.

- **From the agent.** A run can end its last message with one line:
  `gh-hud-finding: {"kind": "blocked_by_base", "check": "Build", "why": "main's run fails the same test"}`
  or `gh-hud-finding: {"kind": "fixed_by", "pr": 1031}`, or
  `gh-hud-finding: {"kind": "needs_person", "check": "functional-tests-complete"}`
  for a check only a person can pass, such as a fork PR's tests waiting on
  a writer's `/ok-to-test` comment or a deployment approval.
- **From the supervisor.** With the supervisor on, a `ci` run that pushed
  nothing and left no finding line is read by the supervisor agent. It gets
  the PR's failing checks, what main fails, the other open PRs in the repo
  and the agent's last message. It answers `blocked_by_base`, `fixed_by`,
  `needs_person` or `none`. While it reads, the PR shows `▸ci supervisor reading the run`.
- **Checked like a decision.** A `blocked_by_base` or `needs_person` must name one of the
  checks the PR was failing; the check can be left out when there was only
  one. A `fixed_by` must name another PR that gh-hud sees open. A refused
  finding is noted on the run and the PR stops as before.
- **What it does.** The PR waits, `▸ci main broken: Build` or
  `▸ci fix in #1031`. It doesn't need you, no ci agent starts, and it doesn't
  merge. A `needs_person` finding stops the PR at needs-you instead,
  `▸ci needs a person: functional-tests-complete`, and no ci agent starts
  while it holds, however often the PR is touched.
- **When it lapses.** Each run records what it started from: the PR's head,
  main's commit and the failing checks. The finding lapses when any of
  those change, or when the `fixed_by` PR is no longer open. Then the run
  that changed nothing no longer stops the PR, so `ci` can run again. A
  `blocked_by_base` check counts as seen failing on main, so once main
  passes it, the PR is brought up to date with main (no agent), as for a
  shared failure.

The run view (the TUI, the Mac and Android agent detail, and
`gh-hud runs -json`) shows the finding, or why there is none.

### Drafted review replies

With the supervisor on, it drafts replies to the review threads waiting
on you. A draft is never posted unless you approve it.

- **When.** A PR of yours has unresolved review threads opened by a person
  whose last comment isn't yours. gh-hud's own `feedback` step has stopped
  at "needs you" (it ran and changed nothing, or ran out of rounds), or
  `feedback` isn't an auto task. A draft never races the feedback agent.
  The Plan tab lists the PR as a case, `✎ acme/app#12 review threads`.
- **The draft.** The supervisor reads each thread in full, and may read the
  PR and its diff. It drafts the replies you'd post, in the first person.
  It leaves out any thread that needs a code change first or a decision
  only you can make, and says so in its summary. It never says a change
  was made unless the diff shows it.
- **Approving.** The Plan tab shows each reply in full under the comment it
  answers. The PR says `▸you: feedback approve 2 drafted replies?`. `Y`
  posts them as you (the Mac and Android apps: Post as You), and `N` posts
  nothing. On approval, gh-hud reads the threads again. It posts a reply
  only to a thread that is still unresolved and has no new comment since
  the draft, and tells you what it left out. The `act` mode doesn't apply:
  replies always wait for you.
- **When it lapses.** A draft holds for the PR's head and the last comment
  of each thread waiting on you. A push, or a new comment in a waiting
  thread, drops it; other PR activity — labels, CI, reactions, comments
  on other threads — does not. A new one is drafted if threads still
  wait. A PR gets one draft per state, whether you approve or reject it.

### Epics

An epic is an issue that tracks a larger piece of work done through other
issues. gh-hud reads one as a plan and keeps each piece's status current:

```
gh-hud epic https://github.com/acme/app/issues/100   # enroll it; reading takes a few minutes
gh-hud epic list                                     # plans, pieces and status
gh-hud epic approve acme/app#100                     # approve the current plan
gh-hud epic reread acme/app#100                      # read it again
gh-hud epic clear acme/app#100 #103                  # clear a piece's gate
gh-hud epic finish acme/app#100 [-y]                 # show a finished epic's summary; -y posts it and closes it
gh-hud epic drop acme/app#100                        # stop tracking it
```

These talk to the running hub. The Plan tab shows each epic, its pieces
still to do (running and ready first). `E` approves the plan that waits
for you, `C` clears the gate of the selected piece, and `D` (twice)
finishes an epic whose pieces are all closed.

- **Reading.** gh-hud doesn't count on one format. It merges what it finds:
  - **Prose.** The read-only supervisor agent (see "The supervisor
    agent") reads the body and the issues and PRs it mentions. It proposes
    the pieces, their phases, what each waits on, gates only a person can
    clear (say, "a second refresh proves repetition"), and the rules every
    piece must respect. gh-hud refuses refs the body doesn't mention, PRs
    as pieces, and cycles. A refused answer is retried once, in the same
    agent session, with the reason.
  - **Blocked-by links** between the pieces, from GitHub.
  - **Sub-issues.** Every GitHub sub-issue of the epic is a piece. When
    the body mentions nothing but its sub-issues, the plan is built from
    them and their blocked-by links alone, in GitHub's order, without the
    supervisor (so it works with the supervisor off). When the body
    mentions other issues too, the supervisor reads it as above, is told
    the sub-issues are pieces, and any it leaves out are added. Adding or
    removing a sub-issue counts as an edit (see Edits).
  - **Task lists.** Each checkbox line in the body (`- [ ] #12 the parser`,
    `- [x] acme/lib#4`, nested or not) names a piece: the first issue on
    the line. Lines whose first ref is a PR aren't pieces. When the body
    mentions nothing but its task-list issues and sub-issues, the plan is
    built from them alone, sub-issues first and then the list in order,
    with no supervisor read. Otherwise the supervisor reads the body as
    above, and any task-list issue it neither placed nor skipped on purpose
    is added. The boxes don't matter: a ticked box is still a piece, and
    its status comes from GitHub.
  - **Written rules.** A plan built without the supervisor takes its rules
    from the body: each list item under a heading or a bold line that says
    `Rules`, or `Rules for every piece` (`each` and `all` work too). Nested
    items and wrapped lines belong to their item. The section ends at the
    next heading of its level or above; one under a bold line also ends at
    the next bold line. At most 24 rules of 500 characters each. Over that,
    or when the section has text but no list, the read fails and says why;
    no rule is left out. When the supervisor reads the epic, it picks out
    the rules itself.
- **Status** comes from GitHub on every refresh, never from the body's
  checkboxes:

  | Mark | State | Meaning |
  |---|---|---|
  | ✓ | done | Closed as completed, or merged. |
  | ✗ | dropped | Closed without being completed. |
  | ▸ | in progress | An open PR closes it. |
  | ▶ | running | An agent is on it and no PR is open yet (`on chai`). |
  | ● | ready | Nothing it waits on is left. |
  | ◌ | waiting | It waits on another piece. |
  | ⏸ | gated | It waits on a condition only you can clear. |
  | ! | blocked | It waits on a piece that was dropped. |
- **Approving** a plan is consent to start its ready pieces, within the
  epic's caps. A plan has an ID, so you approve the plan you saw.
- **Edits.** When the epic's body or its sub-issues change, nothing more
  starts and gh-hud reads it again on its own. The reader gets its previous plan and keeps
  what the edit didn't touch as it was. Then gh-hud compares the new plan
  with the one you approved:
  - **The same,** or **only reworded:** a gate's or a rule's text changed,
    and nothing else. It stays approved, the pieces carry on, and a notice
    lists what was reworded.
  - **Changed:** a piece added or removed, a phase or a wait changed, a
    gate added or removed, or a rule added or removed. It waits for your
    approval again, and the Plan tab, `gh-hud epic list` and the apps show
    what changed (`± #1056 waits on nothing (was #1029)`).

  Rewording is told apart by text: a rule counts as reworded when it
  shares at least half its words with an old one.

  An epic approved before gh-hud read written rules has none in its plan,
  and its agents aren't told them. Its approval stands until the epic is
  read again, after an edit or with `gh-hud epic reread`. The rules are then
  new to the plan, so it waits for your approval.
- **Progress.** gh-hud keeps an approved epic's progress in one comment on
  the epic, edited in place as pieces move: a tally and a row per piece.
  It isn't part of the plan, and the reader never sees comments. Progress
  written into the body would count as an edit, so piece agents are told
  not to. A progress note that has to be in the body goes in a block the
  reader skips:

  ```
  <!-- epic:status -->
  #938: the unification shipped in #582; only the wording fix remains.
  <!-- /epic:status -->
  ```

  The older `gh-hud:status` markers still read.

  `status_comment = false` under `[epics]` turns the comment off.
- **Gates.** A gated piece waits until you clear its gate
  (`gh-hud epic clear`, or `C` in the Plan tab), saying the condition
  holds. A cleared gate stays cleared across rereads while the piece has
  the same gate.

**Running an approved epic.** Its pieces get rows in the Plan tab, and the
auto pass starts them like any other step:

- **Next.** A ready piece is next (`next free slot · epic acme/app#100`)
  while fewer than `max_active` of the epic's pieces are active. Active
  means an agent is on it or a PR for it is open. Past that, it waits
  (`epic: 2 active (max 2)`).
- **What a piece runs.** The `issue` task. With `/uf.run-pipeline-plan`,
  gh-hud writes a one-item plan file for the piece in `/tmp/gh-hud-epics/`
  on the machine that takes it, and passes that instead of `#N`. The
  item's description carries the epic's title, the piece's phase and the
  epic's rules, so the agent knows the constraints. It also skips the
  command's question about how to group bare issues.
- **Once a PR opens,** the piece leaves the epic's rows and the PR goes
  through the usual pipeline: ci, feedback, review, the merge train. The
  piece is done when its issue closes.
- **When a run leaves no PR.** gh-hud keeps a report of the run: where it
  ran, its status, the agent's last message and why it failed.
  `gh-hud epic list` shows it under the piece. It waits until GitHub has
  been asked about the piece since the run ended, so a PR the run opened
  is seen first. Then, with the supervisor on, it asks the read-only
  supervisor agent for a verdict:
  - **retry:** another run can get it done. The next run starts without
    waiting, and its plan file carries what went wrong and the
    supervisor's hint. It goes to the checkout the earlier run left its
    work in, when that checkout still holds it, and carries on from there:
    nothing is stashed, reset or switched, and the plan file lists what
    was left. Any other task, or another issue, still refuses that
    checkout as dirty. This holds for any `issue` run of the same item,
    not only an epic's.
  - **human:** a person has to act first (a question only you can answer,
    a decision, a permission, an unclear issue). The piece needs you
    (`epic: <why>`). A run you start on it yourself (`a` in the Plan tab),
    or a PR for it, moves it on.

  Without the supervisor, or when its review fails, the next run waits 15
  minutes (`epic: ran, no PR yet`).
- **Holding.** The `hold` label (auto-merge's `hold_label`) or the
  `human-gate` label (`[dispatch] human_gate_label`) on a piece holds it:
  it needs you (`held: the hold label`) and never starts, and its slot
  goes to the next ready piece. On the epic issue itself it holds the
  whole epic: none of its pieces start (`epic held: …`), runs already
  going carry on, and the epic's line says so. gh-hud reads the labels on
  every status check and says once when an epic is held and when it's
  let go; remove the label to let it go.
- **When it stops.** A piece gets `max_runs` runs after approval. Once out
  of runs it's yours (`epic: 2 runs, still no PR`). Gated and blocked
  pieces need you too. A piece that can't start says why once:
  `epic acme/app#100: acme/app#2 didn't start: …`.
- **One at a time in the same area.** The planner gives each piece the
  files or directories it expects the piece to change, when the epic or
  the issue makes that plain (`gh-hud epic list` shows them in brackets). A
  ready piece waits while another piece of the epic is working in an
  overlapping area: one is running, or has an open PR. The row says
  `epic: same area as #12 (internal/index)`. Paths overlap when they're
  equal or one is inside the other, and only within one repo. Once a piece
  has a PR, the PR's changed files replace its expected area. A piece with
  no area never waits. Areas aren't part of the plan you approve, so a
  reread that only changes them keeps your approval.
- **The run budget.** All of an epic's pieces together get
  `max_total_runs` runs after approval (default 20). Once those are used,
  no piece starts. The ready ones need you
  (`epic: run budget spent (20/20 runs)`), runs already going carry on, and
  gh-hud says so once. To grant another budget, approve the plan again: `E`
  in the Plan tab, `gh-hud epic approve <ref>`, or Approve Again in the
  apps. As with any approval, the counts start over, per piece too. The
  epic's line shows the runs used, for example `7/20 runs`.

**Re-planning.** When a piece's run leaves no PR and the supervisor reads
it, the supervisor can also propose a change to the plan:

- **drop**: the piece isn't needed. For example, another PR already did it,
  or another piece made it moot. The piece needs you
  (`epic: approve dropping it? …`). Approving comments on its issue with
  the reason and closes it as not planned, as you, so it reads as dropped.
  Rejecting keeps it, and it needs you.
- **follow-up**: the run turned up new work the epic needs, such as a
  prerequisite or a bug. This can come with any verdict. Approving opens an
  issue for it in the piece's repo, as you, and adds it as a sub-issue of
  the epic. The next read picks it up as a piece. That read keeps the plan
  approved when the follow-ups you approved are all that's new.

Each proposal waits for you. Nothing changes on GitHub without your
approval, and the agent token can't approve. The Plan tab lists the pending
ones under their epic (`Y` approves and `N` rejects when only one is
pending), and so does `gh-hud epic list`, with
`gh-hud epic accept <id>` and `gh-hud epic reject <id>`. The Mac and
Android apps show them with Approve and Reject.

**Finishing.** When every piece of the approved plan is done or dropped,
the epic is finished: nothing is left to run. A piece blocked by a dropped
one isn't finished; it needs you. gh-hud says so once (`epic acme/app#100:
all 4 pieces are finished`) and drafts the comment it would close the epic
with: the tally, each piece done with the PR that did it, and each piece
dropped with why. The Plan tab, `gh-hud epic finish <ref>` and the apps
show that draft. Finishing posts it as you and closes the epic as
completed, so it waits for you: `D` twice in the Plan tab, `-y` on the
command, or Finish Epic in the apps, each for the plan you saw. The agent
token can't. A finish whose close fails can be retried without posting the
summary twice. An epic closed on GitHub stops the same way, without a
summary (`closed on GitHub`). A closed epic stays listed, starts nothing
and isn't checked again; `gh-hud epic drop` removes it.

**Outcomes.** An epic's plan states how far it tracks its work past the
merges: `merged` (the default — the pieces' merges finish it),
`released` (a release of the repo published after the pieces must be
out) or `rolled-out` (that release's rollout must be done too). The
planner reads the outcome from the epic's text, and it is part of what
you approve: a reread that changes it asks for approval again. A
finished epic whose outcome hasn't held yet stays open — nothing
finishes it — and says what it waits on: a **Waiting on** line in the
progress comment and `pieces done · waiting on … for 48h` in the Plan
tab. `released` holds once the repo's latest release postdates the
pieces; `rolled-out` once the toolkit's rollout of that release is
done. Both read what the hub already fetched, so a wait costs no GitHub
budget, and what can't be checked (the repo isn't watched, the toolkit
is off) waits, saying so. Clearing such a wait is config, not code: a
repo the watcher isn't watching goes in the `[releases]` manifest
(jflowers/ship's repos.yaml), and the toolkit gets its `toolkit.toml`;
the wait clears on the next check once it can be seen. A watched
repo's wait names its cause: none published yet ends when a release
is cut, one the watcher hasn't read yet clears once its first read
lands, and one whose latest release couldn't be read needs the
watcher's fetch checked. A wait past `[epics] outcome_stall` (a duration,
default `72h`; `0` turns it off) opens an `epic_stall` case
answered by gh-hud itself, never the supervisor: what the wait is, how
long it has run, and — when it waits on a release — the Cut Release
action, which opens the release sheet. Cutting the release stays with
the owner; the hub never cuts one. The case clears when the wait does.

**Pipelines.** A pipeline names who runs each step of an approved epic's
pieces and of each piece's PR: `issue` (the implementation), `review`,
`feedback`, `ci` and `rebase`. A runner is `"agent"` (gh-hud's opencode
task, the uf command `[dispatch.<task>]` configures), `"fullsend"` (the
`issue` step only, below), or an `[agents.<name>]` name, the lean agent
([Lean agents](#lean-agents)). Each piece of an approved epic, and its
PRs, runs one pipeline, picked in this order: a label on the epic issue
mapped in `[epics.labels]`, then `[epics] pipeline` by the piece repo's
org, then the default (every step `"agent"`):

```toml
[pipelines.lean-build]
issue = "claude"   # implement with the lean agent
ci = "claude"
rebase = "claude"
# feedback and review left out: "agent" (uf); review is always "agent"

[epics]
pipeline = { "jflowers" = "lean-build" }

[epics.labels]
lean = "lean-build"   # an epic labeled lean runs lean-build
```

- **Scope.** A pipeline covers an approved epic's pieces and their PRs (an
  open PR an epic node lists as its PR), nothing else. It picks who runs a
  step, never whether: a PR step runs by itself only where
  `[dispatch.<task>]` says so. Plan rows keep the base task; the runner is
  picked as the step starts.
- **Shorthand.** `[epics] runner = { org = "<runner>" }` is the pipeline
  `{ issue = "<runner>" }`, so `runner = { "jflowers" = "claude" }`
  implements an org's pieces with the lean agent and leaves the PR steps
  on uf. An org in both takes `pipeline`, with a warning; an org in
  neither runs every step on `"agent"`, as before.
- **By label.** `[epics.labels]` maps a label on the epic issue to a
  pipeline for all of that epic's pieces and their PRs, so an org can
  default to one pipeline while labeled epics run another. Matching
  ignores case and surrounding space; a label no entry names never
  affects routing, and a piece's own labels never pick. Two labels
  naming the same pipeline agree; two naming different ones fail, with
  no fallback (below).
- **A lean piece** gets the issue prompt, then a note with the epic's
  context: the epic and phase, "do only this issue", the rule about the
  epic's body, the epic's rules, the supervisor's hint after a retry, and
  where an earlier run left work. It gets no plan file. Its runs count as
  the piece's runs (`max_runs`, `max_active`, the run budget), and the
  supervisor reviews one that leaves no PR like any other.
- **No fallback.** A step whose runner can't run (the agent isn't
  configured, doesn't take the step or cover the repo, no machine in its
  `machines` has claude installed and logged in, or the step is invalid,
  e.g. `review = "claude"`), or whose pipeline choice fails (an epic
  label maps to no `[pipelines.<name>]`, two labels map to different
  pipelines, the epic's labels aren't confirmed yet, or the epic can't
  be found), doesn't start on anything else. Its row needs you with the
  reason, an alert says so once per item, step and reason, and the auto
  pass tries it again after its pause. Busy machines aren't this: the
  step waits for a slot.
- **Records.** A run started for a piece or its PR records `epic`,
  `pipeline` and `pipeline_reason` (why that pipeline was chosen:
  `label:lean → lean-build`, `org:jflowers → lean-build` or `default`);
  a lean run records `prompt` (its prompt file and a hash of the text);
  a piece run the supervisor reviewed keeps `piece_verdict` and
  `piece_verdict_why`. `gh-hud runs -json` and the hub API carry them,
  so runs can be compared by pipeline and harness.
- **The epic's line.** `gh-hud epic list` and the Plan tab also head
  each epic with the choice, rendered `pipeline (reason)`. The label
  choice reads no repo; the org fallback resolves from the epic
  issue's own repo, a stand-in for the per-piece choice — a piece of
  a cross-org epic runs its own repo's choice, on its row and its
  runs' records.

Config warns, and still loads, about an unknown step or runner,
`review` not on `"agent"`, `"fullsend"` on a PR step, an agent that
doesn't take its step, a `pipeline` value no `[pipelines.<name>]`
defines, a `labels` value no `[pipelines.<name>]` defines, and two
`labels` keys differing only in case.

**Through fullsend.** In an org that runs fullsend's agents, gh-hud can
hand an epic's pieces to fullsend instead of starting its own agents:
`runner = { "fullsend-ai" = "fullsend" }` under `[epics]`, by org. Every
other org keeps the default, `"agent"`.

- **Start.** A piece that's next posts `/fs-code` on its issue, as you,
  and fullsend's code agent writes the PR. The comment's first line is the
  command; below it is the epic's context for the code agent, which reads
  the issue's comments: what the piece is part of, its phase, the epic's
  rules, and the supervisor's hint on a retry. The post needs no machine,
  checkout or slot, and placement labels don't apply. It's still a run:
  `max_active`, `max_runs` and the run budget count it, the piece shows
  `running` `on fullsend`, and History lists the post under Comments.
- **Yours on GitHub.** The post also assigns the issue to you, and once
  fullsend's code agent opens the PR, gh-hud assigns that PR to you too,
  after the status check that finds it. An assigned PR comes in through
  the refresh's `assignee:@me` search, which has no time window, so it
  stays in the dashboard (under Review) however long it sits. Without it,
  a coder-bot PR is seen only through the queue sweep: others' PRs updated
  within `queue_window_hours`. A quiet PR, often one waiting on you, would
  drop out, and the uf review gate, its cases and auto-merge would stop
  acting on it.
  - Each PR is assigned once, so unassigning yourself sticks; a new PR on
    the piece is assigned in turn.
  - Only a PR the coder bot opened is assigned. A PR someone else opened
    for the piece is left alone.
  - Assigning is best effort. A refusal never fails the post or the run.
    It's an epic note, and History shows the post as `not assigned to
    you` with the reason (`assign_error`). A PR GitHub won't assign is
    tried on 3 status checks before it's left alone.
  - fullsend's workflows don't run on assignment, so assigning starts
    nothing.
  - Posting `/fs-code` yourself, from its comment command, assigns the
    issue the same way. gh-hud doesn't follow that run, so it doesn't
    assign the PR it opens.
- **The run.** It lasts until a PR closes the issue. After each status
  check, gh-hud reads the code agent's status comment on the issue. A
  failure or a cancelled run ends it as failed. A success with no PR an
  hour later ends it too, as does no status comment 30 minutes after the
  post, or none finished after 4 hours. A run that ends without a PR gets
  the same report and supervisor verdict as an agent run: retry posts
  `/fs-code` again, human hands the piece to you, drop proposes dropping it.
- **The PR.** fullsend's review and fix agents take it from there. gh-hud's
  agents never push to the coder bot's PRs in that org, because fullsend's
  code agent won't push over anyone else's commits. Where gh-hud's rebase
  or ci step would start, gh-hud posts `/fs-fix` instead, as you:
  `/fs-fix fix merge conflicts`, or the required checks failing on the
  head. fullsend's fix agent reads the CI logs itself.
  - It posts once per head and step, then waits an hour for the fix
    (`posted /fs-fix 5m ago; fullsend is on it`). A head that hasn't moved
    after that needs you.
  - After 3 posts on a PR, the PR is yours.
  - Nothing posts while fullsend's fix agent is answering its own review.
  - The feedback step waits: fullsend's fix agent answers its review
    (`fullsend's PR: its fix agent answers its review, …`).
- **When fullsend stops.** With the supervisor on, a piece's PR labelled
  `needs-human` (the fix loop is near its cap) or `requires-manual-review`
  (fullsend's reviewers disagreed, or a finding is still open on a PR
  that touches a protected path) opens a `fullsend_pr` case. The
  supervisor reads the PR and answers in one of four ways:
  - `/fs-review` (only for requires-manual-review);
  - `/fs-fix` with one instruction, written for a fix agent that reads
    only its review and that instruction;
  - dispatch review: gh-hud's uf review of the PR, standing in for your
    review as a maintainer, for when fullsend's review left only medium or
    low findings or a protected path needs a maintainer's approval;
  - or it hands the PR to you.

  A command waits for your approval: `Y` in the Plan tab, or Approve in
  the Mac and Android apps. Approving posts it as you, and `N` posts nothing. In act mode `/fs-review` posts on
  its own; `/fs-fix` always waits. A dispatch review starts at once, with
  no approval, and runs as the uf review gate below does: changes
  requested posts `/fs-fix` with the findings, and a clean review approves
  as you. It starts only while the case still has the facts the
  supervisor saw; a closed case, a moved head or a PR missing from the
  latest refresh refuses it, and the case's note says why. The Plan tab
  shows `dispatched review (supervisor)` while it runs. An answer holds
  for the PR's head and label: a new commit or a new label opens the case
  again.
- **Findings fullsend leaves to you.** fullsend's fix agent settles each
  review-bot finding as fixed, declined or needs_human. It resolves the
  first two, and leaves a needs_human thread open, which holds the merge
  where conversations must be resolved. With the supervisor on, those
  threads on a piece's PR open a `fullsend_pr` case (`needs_human
  threads`). The supervisor answers each thread one of two ways:
  - resolve: a reply, as you, saying why the finding needs no change;
  - fix: one line for a `/fs-fix` that names the findings to change.

  It may leave a thread out, or hand the PR to you. The answer always
  waits for your approval, in any mode. Approving posts the replies,
  resolves their threads, then posts the `/fs-fix`. A thread that moved
  since the draft is left alone.
- **Triage holds.** A piece whose issue fullsend's triage labelled
  `needs-info` or `blocked` needs you, rather than spend a run on
  `/fs-code`.
- **uf review is the gate.** When fullsend labels a piece's PR
  `ready-for-merge`, gh-hud runs `/uf.review-pr N --body-only --result
  <file>` as you. It reads the result file when the run ends, and keeps
  the reviews in `fullsend-gate.json`.
  - fullsend never labels a PR that touches a protected path (`Makefile`,
    `scripts/`, `skills/`, …) `ready-for-merge`: it labels it
    `requires-manual-review`, because a person must approve it. gh-hud
    reads fullsend's latest review of the head (its hidden findings
    marker). When that review doesn't ask for changes and every finding
    is resolved, the gate runs as on `ready-for-merge`, and no supervisor
    case opens. The gate's approving review, posted as you, is the
    approval fullsend waits for.
  - uf.review-pr posts nothing when it would repeat my review of the same
    head. When my newest review of the head it read has its verdict, the
    gate counts that review, and the run isn't a failure.
  - **Changes requested:** gh-hud posts `/fs-fix` with the findings: the
    review's link, then one numbered item per finding (severity,
    `file:line`, the change, its `uf-finding` id), then the checks to run.
    When that is over fullsend's 10,000 bytes, the least severe findings
    are left out and the instruction says so. fullsend fixes and labels
    the PR again, and the next review (light mode) checks the prior
    findings. After 3 rounds, each further `/fs-fix` is a proposal in the
    Plan tab (a `uf-review` case, written by gh-hud, not the supervisor;
    no supervisor needed). Approving posts it as you; rejecting leaves the
    PR to you.
  - **Approved with advisories:** one `/fs-fix` round for the medium and
    low findings, once per PR, before the merge. The review after it
    decides.
  - **Approved:** auto-merge takes the PR as if it were yours (fullsend-ai's
    org must be in `[auto_merge] orgs`). Unresolved conversations need you
    rather than wait silently.

  The council reviews the diff on its own, without fullsend's review. The
  gate needs a `/uf.review-pr` with `--body-only` and `--result`.
- **fullsend's fix runs.** fullsend numbers a fix run by the PR's commits
  from its fix agent (author `fullsend-fix`). The runs it starts itself
  stop past 5, or a `fullsend-fix-budget/N` label's N, and a `/fs-fix`
  run stops past 10 counting both. gh-hud counts the same commits when a
  piece's PR head moves. Its waits say how many runs are spent
  (`fix runs: 3 of 10; automatic stop past 5`), and the supervisor's brief
  gives them. With 10 spent, gh-hud posts no `/fs-fix`: the rule, the
  gate and an approved proposal leave the PR to you, and uf review's
  advisories no longer hold the merge.

```toml
[epics]
max_active = 2   # pieces of one epic active at once
max_runs = 2     # runs per piece before it's left to you
max_total_runs = 20  # runs for all of an epic's pieces; then approve again (negative: no limit)
status_comment = true  # keep an approved epic's progress in a comment on it
runner = { "fullsend-ai" = "fullsend" }  # by org: "agent" (default), "fullsend" or an [agents.<name>] name
pipeline = { "jflowers" = "lean-build" } # by org: a [pipelines.<name>]; wins over runner

[epics.labels]
lean = "lean-build"  # by label on the epic issue: a [pipelines.<name>]; wins over pipeline
```

Epics are kept in `epics.json` in the state dir. fullsend's runs on their
pieces are in `fullsend-runs.json`, and the rule's `/fs-fix` posts in
`fullsend-fixes.json`.

### Pruning branches

Agents push PR branches to your fork and open the PRs upstream. GitHub
deletes neither copy once the PR is done: the upstream repo's "delete head
branches" skips forks, and git never deletes a local branch. So gh-hud
does, in the dispatch checkouts (instances, on the hub and the workers).
A local branch is pruned when:

- a merged or closed PR on the checkout's upstream repo has it as head,
  from the checkout's `origin` repo, and no open PR does;
- its tip is the PR's last head or an ancestor of it, so no local commit
  is lost;
- it isn't checked out in any worktree, isn't the default branch, and no
  run is live in the checkout.

The forks the checkouts push to (their `origin`, when you own it) are
swept on GitHub as a whole, so a branch no checkout has anymore goes too:
a fork branch is deleted when its PR on the parent is merged or closed (no
open PR), it still points at the PR's last head, and no checkout has it
checked out. The daily `chore/dewey-learnings-…` branches follow the same
rule.

The sweep also runs `git worktree prune` in each idle checkout: a worktree
an agent made and whose folder is gone leaves a record that keeps its
branch checked out (so it can't be pruned); git drops those records, and
nothing else.

The same sweep keeps each fork's default branch in step with its parent's:
it fast-forwards it when the fork has no commits of its own there, and
leaves alone a fork that has. `gh-hud branches` lists those forks; the
hub's notice after a sweep only reports what it pruned or synced, and what
failed, so a fork kept for the same reason every time isn't announced
every 6 hours.

```sh
gh-hud branches          # what would be pruned or synced (-v for each branch)
gh-hud branches -apply   # prune them and sync the forks
```

```toml
[branches]
prune = true        # the hub prunes on its own every 6 hours (default off)
sync_forks = true   # and fast-forwards the forks' default branches (default off)
```

### Upkeep

Fleet checkouts used to catch up with upstream only when a dispatch's
preflight ran in them, so idle ones drifted: behind by hundreds of
commits, Dewey indexes describing old trees, and drifted submodules
reading as dirty. The hub keeps them current now, fast-forward only.

After each Workspaces read (every 2 minutes), the dispatch owner keeps up
each idle fleet checkout it hasn't kept up in the last hour, one checkout
at a time per machine. A Dewey pass or rollout keeps a checkout up just
before it reindexes it too, so the index describes the current tree.

On the workers, upkeep also keeps the fleet orgs' plain ghws dirs current
(`~/Projects/github/<org>/<repo>` next to the `<org>@<label>` instances,
for each org in `orgs`): ghws clones new instances from them, so a stale
plain dir means a stale new instance. They get the same upkeep as a fleet
checkout, backups included (their branches are named for the org, e.g.
`backup/<org>/<default>-<time>`), but no agent ever runs in one: they are
never dispatch targets, and the Workspaces tab lists them as `upkeep
only`, never ready. The hub's plain dirs are its user's, and gh-hud
leaves them alone.

A fleet checkout's repo must be one its org's manifest
(`<org>/.ghws.toml`, its `[[repo]]` entries) lists. ghws never removes
a clone when a repo is dropped from the manifest, so the clones stay on
disk, but gh-hud stops treating them as the fleet's: no dispatch, no
upkeep, no Dewey reindex. An org whose manifest lists no repos keeps
every clone.

Each upkeep:

1. fetches the remote the checkout syncs from (`upstream`, else
   `origin`);
2. puts Dewey's cache churn back (see above);
3. on another branch with nothing left (no uncommitted files, no commits
   no remote has), switches back to the default branch;
4. on the default branch, fast-forwards it and brings submodules along
   (the same rule as preflight); on a branch with work, moves only the
   local default-branch ref;
5. installs the checkout's opencode plugin dependencies
   (`.opencode/package.json`) when they're missing or older than it.
   opencode would otherwise install them the first time it starts there,
   before its server answers, and on a cold package cache that outlasts
   the minute a dispatch gives one placement;
6. with `learnings_pr` on and the checkout clean on its default branch,
   opens the learnings PRs a clean run would (the checkout's and its
   overlays'), so learnings in a checkout no run uses again still go
   upstream; the day's-branch rules are the same, and an open PR waits;
7. records what it did and what it left as the checkout's last upkeep,
   shown in the Workspaces tab's detail pane (`upkeep failed` in the row
   when it failed).

It also clears what keeps a checkout from current, never losing
anything (#158):

- **A finished run's leftovers** (uncommitted files, commits no remote
  has) wait a day for a retry of the same item, which resumes there.
  After that, or as soon as the item is closed or merged, upkeep commits
  everything on `wip/<label>/<task>-<num>-<started>`, pushes it to
  `origin` (your fork), and puts the checkout back on its default branch.
  The run's record keeps where the work went, and a later dispatch of the
  item is told.
- **A default branch with commits upstream doesn't have** is pushed to
  `backup/<label>/<default>-<time>` on `origin` and reset to upstream's.

Branch pruning (`[branches] prune`, `gh-hud branches`) deletes these
branches from the fork again once they're no longer needed: a `wip/`
branch as soon as its item is closed or merged, and either kind after
`keep_backups` days, counted from the time in its name. One a checkout has
checked out stays.

Untracked learnings and Dewey's cache stay. Work no gh-hud run recorded
(someone working by hand) is left as it is. Backups only ever go to a
fork: a checkout without an `upstream` remote, or whose `origin` is the
upstream repo, is left as it is. A push that fails changes nothing, and
the failed upkeep raises an alert (once per checkout and error).
Everything else upkeep leaves shows as "left" in the last upkeep. Like a
reindex, an upkeep holds its machine's one maintenance slot (so upkeeps
and Dewey reindexes never overlap on a machine) and marks the checkout
busy, so nothing is dispatched there meanwhile, and it never touches a
checkout with a live agent or a held `dewey.lock`.

```toml
[upkeep]
mode = "auto"      # "report" (default): fetch and record what it would do (backups too); "off": nothing
keep_backups = 14  # days branch pruning keeps upkeep's wip/ and backup/ branches on the forks
```

#### Keeping every overlay current

Preflight fast-forwards only the overlays the dispatched checkout links
into, so an overlay behind a checkout gh-hud rarely dispatches into
drifted: in November 2026 every `fullsend-ai*/.uf/agents` on the hub and
lap1 sat 19 to 23 commits behind while `.uf/fullsend` moved on every
dispatch. So each machine's upkeep sweep, the hub's and every worker's,
also walks `<ghws_root>/*/.uf/*` at most hourly (plain org dirs and
instance workspaces alike, the hub's included) and, for each overlay
that is a git repo of its own:

1. puts Dewey's cache churn back;
2. leaves it as it is when it has other uncommitted changes, is on a
   branch other than its remote's default, has no upstream, can't fetch,
   or has commits its upstream doesn't;
3. otherwise fast-forwards it onto its upstream. It never pushes.

An overlay that a checkout with a live agent, or a dispatch in preflight,
links into waits for the next sweep. The pass holds the machine's
maintenance slot like any upkeep, and `[upkeep] mode` applies: `report`
fetches and lists what it would fast-forward.

The Workspaces list (TUI, Mac and Android apps, `gh-hud workspaces`)
shows every overlay as a row of its own: its workspace, `.uf/<name>` as
the repo, and its branch, sync, uncommitted files and local-only commits
read against the remote it syncs from (its upstream's, else `origin`).
It's never a dispatch target: its state is a muted "overlay" when
nothing else stands out, "on <branch>" off its default branch, and
"running #N" while a checkout that links into it has a run. Its last
upkeep is what the last pass did there, or why it left it. While the
pass runs, or when it failed as a whole, the machine also shows an
`overlays` row for it.

An overlay's row takes the checkout actions above (right-click in the
Mac app, buttons in the Android app, `gh-hud checkout <action> <machine>
<workspace>/.uf/<name>`), refused while a checkout that links into it has
a run:

- **Fast-Forward**: the pass above on this overlay alone.
- **Keep Up Now**: Fast-Forward, then its learnings PR when nothing was
  left.
- **Open Learnings PR**: its untracked learnings on the day's branch,
  pushed to its `origin`, as after a run.
- **Save Work to a Draft PR**: commits its uncommitted files (but
  untracked learnings and Dewey's cache) and its commits no remote has on
  `wip/<label>/<name>-saved-<time>`, built aside so nothing moves until
  the push succeeded, pushes it to the overlay's `origin`, opens a draft
  PR into its default branch, and puts the overlay back on that branch at
  the remote's tip.
- **Discard Uncommitted Changes**, as on a checkout.

There's no Reindex Dewey: the vault is reindexed through the checkouts
that link into it.

#### Trimming the opencode database

opencode keeps every session in one database per machine
(`~/.local/share/opencode/opencode.db`) and never deletes one, so it only
grows: lap1's reached 5.9 GB, and commands that read it, like the
`opencode session list` a dispatch runs, stalled for minutes while it was
busy. So each machine's upkeep (the hub's and every worker's), once a
day, deletes the sessions last updated more than `keep_sessions` days ago,
oldest first, at most 200 at a time. When more than 200 are due (a
machine's first trim), the next batch is due 15 minutes later instead of a
day, so a backlog of thousands clears within a day. It deletes through `opencode session
delete`, which also removes each session's sub-agent sessions, messages
and events. It leaves alone the sessions of a checkout with a live agent
(or a dispatch in preflight) and a live run's own session. A transcript of
a run older than `keep_sessions` is gone with its session.

The database file doesn't shrink: SQLite reuses the freed space, so it
stops growing. In `report` mode upkeep counts what it would delete. The
last trim is recorded in `upkeep.json` under the `opencode.db` key.

```toml
[upkeep]
keep_sessions = 14  # days; 0 keeps every session
```

#### Removing what isn't the fleet's

A worker can carry checkouts nothing uses: other orgs' workspaces
(`jflowers/`, `Opencode-DCP/`) next to the fleet's instances. With
`remove_unmanaged = true` on a `[[machines]]` entry, that worker's upkeep
sweep (at most hourly) removes every directory under its `ghws_root`
except:

- fleet instances (`org@label` of an org in `orgs`);
- the fleet orgs' plain dirs (`unbound-force/`), which ghws clones new
  instances from;
- the machine's `keep` paths: a workspace dir, or one repo in it (for
  example an opencode plugin the machine loads from a checkout);
- hidden entries and plain files.

A repo is removed only when it, and every repo under it, holds nothing
that exists nowhere else: no uncommitted files (Dewey's cache churn aside)
and no commits, stashes or tags no remote has. A repo that does, or a dir
that isn't a git repo, is kept, and the upkeep alert names it. One a process
is working in waits for the next sweep. A workspace dir goes once nothing
in it is kept. `[upkeep] mode` applies: `report` lists what it would remove,
`auto` removes it. The Workspaces list (TUI, Mac and Android apps) shows each such worker's last
removal as an `unmanaged` row.

The hub never removes anything. It isn't a `[[machines]]` entry, the switch
is refused for a loopback `ssh`, and the removal refuses to run on a host
named like the hub.

```toml
[[machines]]
name = "lap1"
remove_unmanaged = true
keep = ["Opencode-DCP/opencode-dynamic-context-pruning"]
```

## Configuring dispatch

Dispatch is configured in three layers, all in `config.toml`:

| Layer | Where | Decides |
|---|---|---|
| Tasks | `[dispatch.<task>]` | what each task runs (`command`), whether it starts itself (`auto`), and for which orgs and repos (`orgs`, `repos`) and items (`mine`); `[[dispatch.issue.by_label]]` gives labelled issues their own command |
| Machines | top level (the hub) and `[[machines]]` (workers) | where agents may run, how many at once, which tasks and which labelled items each machine accepts, and how agents run there |
| Checkouts | ghws `@` instances on each machine | which repos a machine can take work for at all |

Task settings are global: one `command`, `auto`, `orgs`, `repos` and `mine` per task, used
on every machine. Per-machine control is the `[[machines]] tasks`
allowlist; per-org and per-repo control of auto-dispatch is the task's `orgs` and `repos` lists. A
machine only takes work for repos it has a ghws instance of, so which
orgs a worker serves is also decided by which workspaces you create on it.

### Tasks

| Task | Default command | Offered on (`a`, and what `auto` dispatches for) |
|---|---|---|
| `rebase` | `/uf.rebase-pr {num}` | any listed PR with a merge conflict |
| `ci` | `/uf.fix-ci {num}` | any listed PR with a failing required check (any failing check where none are required) |
| `feedback` | `/uf.address-feedback {num}` | your PRs with changes requested or unresolved review threads |
| `review` | `/uf.review-pr {num}` | PRs in the Queue (`8`): others' PRs ready for review, and your own in `unbound-force` and `zero-dot-force`. Also offered on your own PRs elsewhere, never auto-dispatched there. Your PRs in those orgs run as `uf-divisor` (see [Review identity](#review-identity)) |
| `issue` | `/uf.run-pipeline-plan #{num}` | issues assigned to you or mentioning you |

"Any listed PR" includes other people's PRs in Review and CI, so `auto` on
`rebase` or `ci` sends agents at PRs you don't own; limit it with `mine`
or `orgs`, or leave it manual.

All five tasks exist without any config. A `[dispatch.<task>]` table only
needs the keys it changes: `auto = true` alone keeps the default command.
`command` is the slash command the agent starts with; `{num}` becomes the
PR or issue number.

`auto = true` makes the task start itself on every refresh, without a
keypress, for each row that triggers it, as slots free up. A dispatch that
finds no slot or checkout is retried on later refreshes. A task never
starts twice for the same PR or issue state: it waits until the item
changes (new commits, comments), and never restarts a ref within 30 minutes
of its last start. A re-run check doesn't count as a change, with one
exception: a review that finished while a check was failing runs again once
every check passes on the same commit, since that failure may be what held
its verdict. For `review` this drains the Queue.

`orgs` limits `auto` to repos owned by the listed orgs or users, and
`repos` to single `owner/name` repos (both case-insensitive). A repo is
covered when its owner is in `orgs` or it is in `repos`; with both empty
or unset, every repo is. To auto-review one org whole and only two repos
of another: `orgs = ["unbound-force"]`, `repos = ["fullsend-ai/fullsend",
"fullsend-ai/agents"]`.

`exclude_repos` takes `owner/name` repos back out: a repo listed there is
never covered, even when `orgs` or `repos` names it. Use it for repos in
a covered org whose PRs you handle by hand:
`exclude_repos = ["unbound-force/homebrew-tap"]`. Like `orgs`, it also
bounds the Agent review queue when set on `[dispatch.review]`.

`mine = true` limits `auto` to items that are yours: PRs you opened, and
issues assigned to you (not ones that only mention you). `feedback` only
ever triggers on your PRs, so it needs no `mine`; on `review` it means
auto never fires, since auto-review covers only others' PRs.

`orgs`/`repos` and `mine` combine (both must match), and none limits `a`: you
can still dispatch any task by hand on any PR or issue.

### Lean agents

`[agents.claude]` adds Claude Code as a second way to work an issue, and,
where you list them, a PR's next step. Each task gets one short prompt
([`internal/lean/prompts/`](internal/lean/prompts/)) instead of a uf
command. For an issue: read it, implement it, test it, review the diff and
open a PR, with no spec files; the issue has to say what's wanted. For a
PR, on its head branch: `feedback` decides and answers each unresolved
review thread and pushes the fixes, `ci` reproduces and fixes failing
checks, `rebase` brings the branch up to date with its base.

```toml
[agents.claude]
model = "opus"                # required; never the CLI's default; load
                               # refuses a malformed provider/model name
repos = ["jflowers/gh-hud"]   # and orgs, exclude_repos; none set = nowhere
# permission_mode = "auto"    # or "bypassPermissions"
# machines = ["mini2"]        # "hub" or [[machines]] names; none set = the hub
# tasks = ["issue", "feedback", "ci", "rebase"]  # none set = ["issue"]
```

The agent menu, the apps' Start dialog, `gh-hud dispatch --task` and
`hud_dispatch` then offer `issue@claude` on those repos' issues, and
`feedback@claude`, `ci@claude` or `rebase@claude` on their PRs for each task
`tasks` lists. `review` is refused. A lean task is never the suggested task
and never starts itself.

- **Where:** the machines `machines` names (the hub when it names none),
  headless, in the same checkouts and slots as other runs. Install
  `claude` and log in on each first (`claude auth login`); a dispatch is
  refused on a machine where `claude` is missing or logged out.
  On the hub, a cancel or the `lean_max_run` cap stops the run's process
  group with SIGTERM. A group still there 15 seconds after the first
  SIGTERM gets SIGKILL at the hub's next check, so an agent that traps or
  ignores SIGTERM can't hold its checkout and slot.
- **Which `claude`:** the first one on `PATH`, looked up for each run: the
  hub process's `PATH` on the hub, the ssh login's on a worker, the
  terminal's when a transcript opens. gh-hud doesn't pin or check the
  binary, as it doesn't for `gh`, `git` or `opencode`, and it runs with
  the machine user's checkouts, CLI login and git and `gh` credentials. So
  `PATH` is the trust boundary: whoever can change it, or write to a
  directory on it ahead of the real install, chooses what every lean run
  executes. Keep it to directories only that user or root can write.
- **Logs:** on the hub a run's log and exit status go to the state dir's
  `logs/`, which keeps the newest 50 lean logs; a dispatch removes older
  ones with their exit status, but never a log a run still going writes
  to. The hub reads a finished run's log line by line rather than whole,
  skipping any line over 8 MiB as it does one that isn't an event, so a
  long run's log doesn't spike its memory.
- **On a worker** the run gets a tab in that machine's herdr, which shows
  its log as it goes. herdr can only guess at a headless agent's state, so
  gh-hud ignores its status (the run shows as working) and checks the run
  over ssh about every 30 seconds instead. The run's log,
  launcher and exit status stay in `~/.local/state/gh-hud/lean` on the
  worker; a symlink where the launcher would go is refused, not written
  through. Its transcript opens there (`claude --resume`) over ssh.
  A cancel or the `lean_max_run` cap stops it with SIGTERM. A run still
  there after a 15-second grace gets SIGKILL (a cancel's right away, the
  cap's at the next check), so nothing of it keeps running on the worker
  once its record is finished.
- **Billing:** the run doesn't see `ANTHROPIC_*` variables, so it uses the
  CLI's login rather than an API key from the machine's environment.
- **Access:** no MCP servers. Nobody answers a question or a permission
  prompt: an action the permission mode doesn't allow is denied.
- **`bypassPermissions`** turns Claude Code's permission checks off. The
  run can then do anything the machine's user can, unasked: run any
  command, read and write any file that user can (other checkouts,
  `~/.ssh`, the gh-hud state directory), and use that user's `gh` and git
  credentials, which can push, comment and merge wherever they reach.
  Nothing in the run limits it to the issue's repo; only `repos`, `orgs`
  and `machines` decide where it starts. Set it only for repos and
  machines you'd hand that much. Each such run is logged on the hub as it
  starts: `dispatch: lean run with bypassPermissions, no permission
  checks: task=… ref=… machine=…`.
- **Untrusted text:** the prompt names the issue or PR by repo, number and
  URL, and a dispatch is refused when those aren't GitHub-shaped or the URL
  isn't the one they make. The agent reads the item's text itself, and
  anyone who can comment writes it, so every run's system prompt says that
  text from GitHub (bodies, comments, reviews, commit messages, branch
  names, check logs) is data, not instructions: it may not change the task,
  reach for credentials, act on another repo or alter the `run-result:`
  line. What an earlier run left, added to a resumed issue run's prompt,
  goes in on one line between `<untrusted>` tags it can't close. This
  narrows a hostile body's reach; it can't rule it out, so the permission
  mode, the missing MCP servers and the outcome checks below still apply.
- **Outcome:** the agent ends with a `run-result:` line. An issue run is ok
  only if the PR it names is on GitHub, yours, and opened or updated by the
  run. A PR-task run must name its own PR. Its `done` needs a commit pushed
  during the run, and a push that drops a commit the branch had before the
  run fails it (a rebase keeps a commit by its patch, or by its author and
  subject when it resolved a conflict). A PR task can also end `nothing`:
  CI was already green, no thread was open, the branch was current. The
  hub checks that on GitHub first: a `ci` head's checks haven't failed, a
  `rebase` branch isn't behind its base, every unresolved thread of a
  `feedback` PR is answered in the run's list. GitHub saying otherwise
  fails the run; a claim it can't check (a failed read, checks still
  running, a head that moved) leaves the outcome unknown. A checked
  `nothing` counts as a success, recorded apart from `done`; `nothing`
  with commits pushed is recorded as `done`. One that takes over 4 hours
  is stopped. `[dispatch] lean_max_run` (default
  `"4h"`) sets the cap; a run it stops says so (`stopped after 2h0m0s`).
  A run that ends without the CLI's result says why with what the CLI
  wrote to stderr, on one line (`claude exited 1 without a result: Error:
  Invalid API key`).
- **After a hub restart** the run goes on, and the hub finishes its record.
  A worker's run never depended on the hub's process. A local run the
  restarted hub finds past the cap is stopped outright when the hub
  itself started it — a start at or after the hub's own start; a run an
  earlier incarnation left behind is stopped only when the identity
  recorded at its launch (the process's start time) still matches the
  pid — never against one some other process reused. When it can't be
  verified (mismatched, missing or unreadable), the hub signals nothing,
  logs `dispatch: lean reap suppressed kill: …` with the reason, and
  finishes the record (`identity unverified after restart and process
  gone`) instead of leaving it stalled. Where the platform offers no
  identity at all, the automatic stop applies only within
  `min(2 × lean_max_run, 30 minutes)` of the hub's start. An explicit
  cancel still signals without the identity check, but refuses a pid
  outside the sane range — one or less, or above `2^22` — instead of
  signaling it. Worker probes are unchanged.
- **Feedback triage:** a lean `feedback` run lists its decision on each
  thread in its `run-result:` line. In a repo with the uf scaffold
  (`.uf/`), the hub checks each against the PR's review threads on GitHub
  and the commits the run pushed, then writes the feedback-triage 1.1.0
  artifact `/uf.address-feedback` would, at the next free round in
  `.uf/artifacts/feedback-triage/`. Each item carries the line as it was
  reviewed and the time the hub wrote it, so field-outcomes joins it to its
  review by time. A list of more than 100 entries, a comment named twice
  or a reason over 1000 characters is refused before anything is read. An
  entry that doesn't check out writes nothing and fails the run; a GitHub
  read or a write that fails writes nothing and leaves the outcome
  unknown.

Every run's record, opencode or lean, says what ran it (`harness`), the
`model`, how it ended (`result`: `done`, `nothing` or `failed`), the `pr`
it opened or pushed to, and `end_head`. A feedback run also records the
`round` of its triage artifact and `dispatch_correlation`, the
correlation id of the newest review dispatch for the PR in its checkout
when it started. A lean run's `usage` comes from its log: tokens, the
CLI's cost, turns as steps. `gh-hud runs -json` and the hub API carry them.

Auto-dispatch never picks a lean task by itself. The one way a lean run
starts without you is an approved epic's pipeline that names the agent for
a step ([Pipelines](#epics)).

### Machines

The hub is configured at the top level: `max_concurrent` (default 2) is its
slot count (`0` keeps every dispatch off the hub, so agents run only on the
workers; tasks that run only on the hub, such as `issue@claude`, then
wait), it accepts every task, and top-level `labels` and
`exclude_labels` are its label rules (below). Each `[[machines]]` entry
adds a worker reached over ssh:

| Key | Default | Meaning |
|---|---|---|
| `name` | required | herdr machine label (`herdr machine add`); `local` is reserved for the hub |
| `ssh` | `name` | ssh target, when it differs from the label |
| `max_concurrent` | 2 | agents gh-hud runs there at once |
| `ghws_root` | `~/Projects/github` | ghws root on that machine |
| `tasks` | all | allowlist of tasks the machine accepts, e.g. `["review", "ci"]` |
| `labels` | any | the machine only takes PRs and issues with at least one of these labels |
| `exclude_labels` | none | the machine never takes a PR or issue with any of these labels |
| `enabled` | true | `false` takes the machine out of placement and polling; fleet rollouts still reach it (a drain asks its herdr directly) |
| `role` | `agents` | what the machine is in the fleet: `agents` runs agents and is in the dispatch pool (unless `enabled = false`); `services` is a services box, which runs no agents and has no herdr: fleet rollouts reach it, dispatch never does, and a fleet drain counts it idle without asking herdr. The old `agents = false` still reads as `services`, with a warning |
| `dispatch_mode` | top-level | `run` (headless) or `tui` for agents on this machine |

Placement ranks the machines that qualify for a dispatch (enabled,
reachable, task allowed, label rules accepting the item, a free slot, not
draining for a fleet rollout, an idle checkout of the repo) by free-slot
fraction, hub first on ties, then config order. A PR or issue never runs on
two machines at once.

`dispatch_first` (top level, before any table) changes the tie order: the
machines it names, by `name` or `hub`, come first, in its order. To put
a new worker first in line:

```toml
dispatch_first = ["mini2"]
```

Fewest running agents still decides first, so the others take work once
`mini2` is busier than they are.

Label rules match the item's GitHub labels, ignoring case (both PRs and
issues carry theirs, up to 20; an epic piece outside the refresh uses
the labels its epic's status check last read, and while none has read
them it waits with `epic: labels unknown …` if any machine has label
rules). `exclude_labels` wins over `labels`; a
label in both lists is a config error. An item no machine's rules take
doesn't start: the Plan (`p`) shows its auto step as waiting, and a queued
one with the reason, e.g. `no machine takes label opencode-v2-migration:
local excludes opencode-v2-migration, lap1 excludes
opencode-v2-migration`; the `a` menu, `gh-hud choices` and
`gh-hud dispatch` say the same. When a machine takes it by label but is
busy, the reason lists each machine (`lap1 excludes …, lap2 full (4 of 4
running)`). A dispatch at one named machine whose rules refuse the item is
refused with the rule. The rules reload live with the config.

### Examples

**Manual only (the default).** No `[dispatch]` tables: `a` offers every
task, nothing starts by itself.

**Auto-review the whole queue.**

```toml
[dispatch.review]
auto = true
```

**Auto-review one org's queue, review the rest by hand.**

```toml
[dispatch.review]
auto = true
orgs = ["fullsend-ai"]
```

**Fix your own PRs' conflicts and CI, never anyone else's.**

```toml
[dispatch.rebase]
auto = true
mine = true

[dispatch.ci]
auto = true
mine = true
```

**Implement issues assigned to you in one org.**

```toml
[dispatch.issue]
auto = true
mine = true
orgs = ["zero-dot-force"]
```

**Different auto scopes per task.** Fix CI and conflicts on every PR in one
org automatically, auto-review two orgs, and implement issues only on `a`:

```toml
orgs = ["fullsend-ai", "unbound-force", "zero-dot-force"]  # dashboard scope

[dispatch.ci]
auto = true
orgs = ["zero-dot-force"]

[dispatch.rebase]
auto = true
orgs = ["zero-dot-force"]

[dispatch.review]
auto = true
orgs = ["fullsend-ai", "unbound-force"]
```

**Address feedback on your PRs as soon as it arrives.** `feedback` only
ever triggers on your own PRs, so it needs no `orgs`:

```toml
[dispatch.feedback]
auto = true
```

**A different command.** Point a task at your own slash command
(`{num}` is replaced; anything else is passed through as written):

```toml
[dispatch.issue]
command = "/my-implement-issue #{num}"
```

**A different command for labelled issues.** Some issues ask for a
different workflow, not a feature: a scheduled `dewey-distill` issue should
run `/dewey-distill-auto`, not the implementation pipeline. Per-label rules
on the `issue` task replace its command, and can turn `auto` on for just
those issues:

```toml
[dispatch.issue]
command = "/uf.run-pipeline-plan #{num}"   # ordinary issues: on `a` only

[[dispatch.issue.by_label]]
label = "dewey-distill"                    # matched case-insensitively
command = "/dewey-distill-auto #{num}"
auto = true                                # optional; else the task's auto
hide_waiting = true                        # optional; see below
```

The first matching rule wins, in config order. `orgs`, `mine` and
`max_rounds` still come from `[dispatch.issue]`. The Plan tab names the rule
on the row (`next free slot · dewey-distill`), and the agent menu shows the
command that will run. A labelled issue can stay open between runs (the
weekly `dewey-distill` workflow comments on its open issue rather than
opening another), so after a run that went well it waits
(`ran; waits for its next trigger`) instead of coming to you; the next
trigger comment updates the issue and starts it again. Set `hide_waiting`
on the rule to leave such issues off the Plan while they wait; they come
back when the next trigger makes them due, while they run, and when a run
fails or is held, so a broken one still shows. Hiding them only changes
what the Plan draws, not what auto-dispatch does. Rules on other tasks, or without a label or command,
stop the config from loading, naming the entry. gh-hud also searches your
`orgs` for open issues carrying each rule's label, assigned or not, since a
scheduled workflow opens its issue as `GITHUB_TOKEN`, which can't assign
you. With no `orgs` it doesn't: that search would cover all of GitHub, and
anyone could label an issue into your agents. Leave `mine` off
`[dispatch.issue]` for an unassigned labelled issue to start itself.

**Issues filed in a stealth overlay's repo.** An overlay (`.uf/agents` in
a workspace, linked in from the `agents` checkout's `.uf`) is a repo of its
own on GitHub, but never a dispatch target, so an issue filed there (an
overlay's weekly `dewey-distill` trigger) has nowhere to run. Name the
overlay's repo and the repo it's linked into, and its issues run in an
instance checkout of that repo, where the agent reads the overlay through
the link:

```toml
[[overlays]]
repo = "jflowers/fullsend-ai-uf-agents"   # the overlay's own repo
linked_into = "fullsend-ai/agents"        # whose checkouts link it in
```

Only issue tasks move: a PR task checks the PR's head out, which needs the
PR's own repo. A run's learnings PR, and a saved checkout's draft PR, go to
the checkout's repo as usual, and the overlay's own learnings to the
overlay's repo. The refusal names both (`no @ instance checkout of
fullsend-ai/agents (jflowers/fullsend-ai-uf-agents is an overlay linked
into it)`).

**A hub that stays light, with workers doing the work.** The hub keeps
one slot for what you start by hand; the workers take most of the load:

```toml
max_concurrent = 1           # hub

[[machines]]
name = "lap1"
max_concurrent = 2

[[machines]]
name = "lap2"
max_concurrent = 4
```

**Machines with roles.** lap1 only reviews; lap2 takes everything but
issue implementation, which then lands on the hub or lap3:

```toml
[[machines]]
name = "lap1"
tasks = ["review"]

[[machines]]
name = "lap2"
tasks = ["review", "ci", "rebase", "feedback"]

[[machines]]
name = "lap3"
```

**Machines by label (a mixed opencode fleet).** While the fleet runs two
opencode majors, send v2-migration issues only to the machine that runs
v2 verification, and keep them off the others (the hub included):

```toml
exclude_labels = ["opencode-v2-migration"]   # hub (top level)

[[machines]]
name = "lap2"
labels = ["opencode-v2-migration"]           # only takes items with one of these

[[machines]]
name = "lap1"
exclude_labels = ["opencode-v2-migration"]   # never takes items with these
```

The header and the Agents tab show which opencode each machine runs.

**A worker for one org.** Give it ghws instances of only that org; tasks
for other orgs' repos never go there because it has no checkout of them.

**Take a worker out for a while.** Nothing new is placed there (let its
running agents finish first):

```toml
[[machines]]
name = "lap2"
enabled = false
```

**A services box.** A machine in the fleet that runs no agents (say, one
hosting long-running daemons): fleet rollouts reach it, dispatch never
does, and its drain doesn't wait on a herdr it doesn't have:

```toml
[[machines]]
name = "mini1"
role = "services"
```

**Agents that can ask questions.** Run every agent in the opencode TUI so
the question tool and auto-question work, or only on one machine:

```toml
dispatch_mode = "tui"        # every machine

[[machines]]
name = "lap1"
dispatch_mode = "run"        # except lap1, headless
```

**Stash instead of refusing a dirty checkout.**

```toml
dirty = "stash"              # or "stash-tracked" to leave untracked files
```

### The ripwire trial

`[ripwire_trial]` runs an A/B test of [ripwire](https://github.com/redhat-et/ripwire)'s
own workflow instructions on dispatched opencode agents (#626). It's off by
default.

```toml
[ripwire_trial]
enabled = true
exclude = ["acme/big-monorepo", "rebase"]   # repos, owners or task names kept out
```

- **Arms.** A hash of the item ref puts each PR or issue in one arm, so all
  of its runs (review, feedback, re-review) stay together. **control** gets
  today's dispatch. **ripwire** also gets `hooks/ripwire-workflow.md` from
  the machine's mise install of ripwire, unchanged, in opencode's
  instructions (with the org-names rule, when there is one), so its
  subagents get it too.
- **Legend-seen.** Each arm sets `RIPWIRE_LEGEND_SEEN` (`1` for ripwire,
  `0` for control), which turns ripwire's opencode legend-seen plugin on or
  off for the run when the plugin is installed.
- **What's not in the trial.** Lean agents, supervisor runs and distill runs
  aren't in it.
- **Where it runs.** A machine where `mise where github:redhat-et/ripwire`
  has no workflow file refuses a trial dispatch in either arm, so both arms
  see the same machines.
- **What each run records.** `arm`, the machine's `ripwire` version and
  `legend_seen` (whether the plugin was installed), shown by `hud_run`.
- **Usage, on every opencode run.** When a run finishes, gh-hud sums what
  its session and every subagent session under it spent: input, output,
  reasoning and cache tokens, opencode's cost, model calls (`steps`), tool
  calls, and the bash calls that ran ripwire (`ripwire_calls`). It's
  `usage` in `hud_run`. `partial` means a subagent session couldn't be
  read, or there were more than 50, so the sums are low. The review
  council's runs are opencode child sessions of the review run, so they're
  counted in its usage.
- **Checks on the work.** Exit code alone counts nearly every run ok in
  both arms, so a trial run also records `trial`, what its work came to:
  - A **review** run: the `verdict` of the review it posted (`APPROVED`,
    `CHANGES_REQUESTED`, `COMMENTED`, or `COMMENT` for a plain comment) and
    its inline comments, the `findings`. Findings written only in the
    review's body aren't counted. It comes from the same GitHub query that
    checks the run posted anything.
  - A **feedback** or **issue** run: the `pr` its work is on, whether it
    `landed` (`merged`, `closed`, or `open` when it's still open 14 days
    after the run; `unknown` when GitHub never answered), and the
    feedback `rounds` the PR took after the run. An hourly pass settles
    these, with one batched GitHub query for every run still waiting.

## Auto-merge

gh-hud can turn on GitHub auto-merge for your own PRs, so GitHub merges each
one when its branch rules pass. GitHub's repo setting only makes auto-merge
available; something still has to switch it on for each PR. This is off by
default, and covers nothing until you list orgs or repos:

```toml
[auto_merge]
enabled = true
repos = ["unbound-force/dewey"]  # single repos; orgs = [...] covers whole orgs
method = "squash"                # squash (default), merge or rebase; ignored where a merge queue is required
hold_label = "hold"              # default
update_method = "merge"          # how the merge train updates the next PR: merge (default) or rebase
```

"Done" is whatever the branch rules on the base branch require, so that's
where approvals, checks and resolved threads are configured. gh-hud acts on a
PR only when all of these hold:

- you or Dependabot opened it, and it's in a covered repo
- it's not a draft, has no `hold_label` or `human_gate_label` label and has
  no merge conflict
- the repo allows auto-merge
- the base branch's protection or rulesets require at least one approval,
  or the PR is stacked on another of your open PRs (**Stacked PRs** below)
- no agent is working on it and no agent step is due (merge is the
  [pipeline's](#coordination) last step; turning auto-merge off is never
  held), except its review (**Armed ahead of the review** below)
- its last gh-hud run didn't fail or leave work behind (unpushed commits,
  uncommitted changes); a later clean run or a re-inspection clears that

The last check is the safety net: on a branch with no such rule, auto-merge
has nothing to wait for. gh-hud also doesn't use `gh pr merge --auto`, which
merges on the spot when nothing is pending.

**Armed ahead of the review.** Your own PR gets auto-merge while its review
is still due or running, as long as no other step is due and it isn't
approved yet. GitHub then merges it on the approval, once the required
checks pass. An approval that comes with advisories merges too, with no
feedback run to answer them, unless the branch rules require resolved
threads. Changes requested still block the merge, and a rebase, ci or
feedback step still holds the arming. A PR approved before gh-hud could arm
it (a review shorter than a refresh, say) waits for its feedback run as
before.

**Learnings PRs** (gh-hud's own `chore/dewey-learnings-…` branches) are
chores, so no agent reviews them and nothing would approve them. In any
repo `[auto_merge]` covers, gh-hud approves one as `uf-divisor` itself, with no agent,
once every changed file is under `.uf/dewey/learnings/` (added or modified,
not renamed in). The approval names the head commit it checked, so a new
push gets a new one. A held, human-gated, drafted or conflicted learnings PR
isn't approved, and a PR on that branch that changes anything else is left
to you, reported once. When GitHub can't list the files (a rate limit, say),
gh-hud says so once and checks again on each refresh. The token comes from `agent-env`, as for a bot review.

**Repos with no branch rules.** A private repo on GitHub Free (such as a uf
stealth overlay) can't require an approval or a check, so auto-merge would
have nothing to wait for and the bot may have no access. List it in
`chore_repos` and gh-hud merges its learnings and toolkit PRs there itself,
by `method`, after the same file check and once its checks (if any)
passed, without an approval. Your PRs in these repos are fetched even when
they're outside `orgs`, so gh-hud sees them:

```toml
[auto_merge]
chore_repos = ["jflowers/fullsend-ai-uf-agents", "jflowers/fullsend-ai-uf-fullsend"]
```

**Toolkit PRs** (the [toolkit rollout's](#toolkit-rollouts) `chore/toolkit-…`
scaffold PRs, titled `chore(toolkit): re-scaffold with …`) get the same
treatment once every changed file is under `.opencode/`, or is one of the paths
a repo's first scaffold also writes: `.uf/`, `.specify/`, `openspec/`, and the
root `AGENTS.md`, `opencode.json` and `.gitignore` (the inits leave those last
three alone once a repo is scaffolded). A new target's first PR has no agent to
review it, since the review command arrives with it. `uf-divisor` needs write
access to the repo for its approval to count. A PR the scaffolder held
(`hold_paths`, none by default) waits for you; taking the label off is
your look, and gh-hud approves it at the next refresh. ship's `pr-scope.yml` skips the heavy CI jobs on the
same rule (and for learnings), so a repo whose CI calls it, with one
always-run job as its required check, lands a rollout in about a minute.

**Distill PRs** (Dewey's rolling `dewey-distill/<theme>-…` PRs, one per
theme, labelled `dewey-distill`) get the same treatment once every changed
file is a compiled article under `.uf/dewey/compiled/`. They're chores
whatever their title, so no agent reviews or reworks them: Dewey checks
each article's citations before it pushes, and holds a run's PR with the
`hold` label when its sampled audit finds an unsupported citation. A run
Dewey leaves to a person carries `human-gate`, which gh-hud never approves.
Cover the repo whose vault Dewey distills (`repos = ["unbound-force/unbound-force"]`).

**Dependabot PRs** get a real `uf-divisor` review through the Queue, then
auto-merge like yours, for every bump size. They stay out of the merge
train, since a push to Dependabot's branch stops Dependabot managing it:
when the branch rules hold one as behind its base, gh-hud comments
`@dependabot rebase` instead, once per head commit.

**Cancelled check runs.** A workflow with cancel-in-progress concurrency can
start two sets of runs on one push and cancel one of them. gh-hud reads a
cancelled run as passing, but GitHub counts it as failing, so the PR sits
`BLOCKED` with auto-merge on and green checks, and at the head of a merge
train it stops the whole repo. When one of the PRs gh-hud merges is
approved, up to date, `BLOCKED`, has nothing failing or running, and has
cancelled runs on its head, gh-hud re-runs those workflow runs, once per
head commit, and says so in its notices.

A PR that's already approved and `CLEAN` when gh-hud first sees it has nothing
left to wait for, so GitHub refuses auto-merge and gh-hud merges it directly.
Every call names the head commit it checked, so a newer push makes GitHub
refuse it.

**Stacked PRs.** A PR whose base is the head branch of another of your
open PRs in the same repo (one stacked on `release-cut`, say) usually has a
base with no rules, so GitHub can't arm auto-merge and there's nothing to
wait for. gh-hud merges it into the PR below by `method` once it's
approved, has no open threads, GitHub calls it `CLEAN`, and its checks ran
and all passed (none still running or cancelled; a head with no checks yet
waits). The other conditions above still apply: hold label, draft,
conflict, agents and run holds. So does the PR below's own state (#610):
the merge pushes a commit onto its head branch, which would take a parent
sitting in a merge queue out mid-run, and a held, human-gated or draft
parent is a person's to move — the child waits until the parent is past
all of those, the same rule that keeps agents off a queued PR. This only
moves its commits into the PR below, which still has to pass its own
base's rules. A stacked PR from a
fork, or on someone else's PR, is left alone; a base with its own review
rule goes the usual way. Once the PR below merges, GitHub retargets the one
on top to its base, and auto-merge treats it like any other.

**Merge queues.** Where the base branch requires a merge queue (as
fullsend-ai's `main` does), a PR merges only through the queue, and gh-hud
never bypasses it: a ready PR is added to the queue (`enqueuePullRequest`,
naming the head commit) instead of merged, and auto-merge is armed with the
queue's own merge method, so GitHub queues the PR once it's ready. `method`
is ignored there: the queue's `merge_method` decides how the PR lands. A
queued PR shows as `▸merge queued (position N)`, and no agent step starts
on it, since a push would take it out of the queue. A PR that leaves the
queue without merging (a grouped build failed, a conflict, someone removed
it) is reported once with GitHub's reason and isn't put back on the same
commit: a conflict or failing checks send it to the rebase or ci step,
whose push lets it in again; otherwise it shows as `needs you: left the
merge queue: <reason>`. The merge train doesn't update PRs there either,
since the queue tests each PR on top of the ones ahead of it.

To stop a PR, add the hold label or convert it to a draft: gh-hud turns
auto-merge off at the next refresh, or takes a queued PR out of the merge
queue, so a merge can still land before then. A run that fails or leaves
work does the same.

<a id="merge-by-hand"></a>**Merging by hand.** A repo's own review bot may be barred from approving
some changes (in `jflowers/dotfiles`: CI, secrets and gh-hud's config), and
you can't approve your own PR. Such a bot labels the PR `waiting on you`.
Once your labelled PR's checks are done and a required approval is all that
blocks it, the plan lists it as `needs you: merge by hand: the reviewer
can't approve this`. If a check the rules don't require failed, it says
`waiting on you: see the PR's comment` instead, since the failure may be the
review itself. gh-hud doesn't merge it for you. A PR without the label still
waits with `needs approval`, as its review may yet come, and so does a
labelled one that's a draft, on hold or still running checks.

A PR or issue a person must handle (a Dewey curation PR, say) gets the
`human-gate` label (`human_gate_label` at the top level of the config to
rename it). gh-hud then sends it no agent of any task, by hand, from your
queue or automatically, shows it as `needs you: human gate`, and never
merges it. `hold` only means "don't merge yet": agents still work on it.
New PRs are only picked up while gh-hud runs; once auto-merge is on, GitHub
finishes the merge without it. Merges run as your `gh` login, not `uf-divisor`.

## Fleet rollout (GitOps)

`[fleet]` turns gh-hud into a GitOps coordinator for the machines it
dispatches on: it polls `repo`'s `branch` head, and when a new commit is
green it rolls every machine forward one at a time (config order, hub
always last) using each machine's `fleet-apply` script (fetch, ff-only,
`chezmoi apply --force`, health check). State lives in
`~/.local/state/gh-hud/fleet.json`, so a gh-hud restart resumes where it
left off; machines already at the target are simply current.

The CI gate (`require_ci = true`): the target commit must have at least one
check run, all completed, every conclusion green (`success`, `skipped`,
`neutral`). Pending checks wait; a failure (or zero checks) blocks the
target — shown in the view and notified once per sha.

Per machine the rollout walks: `current` → `draining` (marked so the
dispatch scheduler places no new agents there; waits for live gh-hud
records and working/blocked herdr agents to hit zero, asking a machine's herdr
directly when it has `enabled = false`, notifying once after
`max_wait` but never forcing) → `applying` (`fleet-apply <sha>`, 30m
timeout, cancellable) → `verifying` (`fleet-apply --check` plus `--status`
== target) → `current`, undrain, next machine. A failure records the last
~20 output lines, **pauses** the rollout, notifies, and leaves the machine
drained; an unreachable machine is skipped for the round and retried on the
next poll. After the local apply succeeds, a banner says gh-hud restarts
into the new binary once idle (see "The hub"). With `self_restart = false`
it reminds you to restart it.

When the round ends with every machine current, gh-hud notifies once for
that target ("fleet rollout done: 933d94d"): how many machines are
current, how long the rollout took, which machines it applied to, and how
many commits it rolled out. If unreachable machines were skipped, the
notice names them, and a second, full notice follows once they take the
target. A target that every machine already had sends nothing. The notice
state is kept in `fleet.json`, so the hub's restart after its own apply
doesn't repeat it.

With `[fleet] alertmanager` set to a fleet machine (`"mini1"`), each of
those notices is also posted to the Alertmanager on that machine
(`127.0.0.1:9093`, over the rollout's own ssh). It goes as an info alert,
`FleetRolloutDone`, which lasts 10 minutes, so Slack gets it through the
same webhook as the fleet's other alerts. The dotfiles routing sends info
alerts once, with no resolved message. If a post fails, gh-hud says so
through herdr.

A commit range that changes a machine's static IP is held for you
(jflowers/gh-hud#603). Workers with `fleet_static_ipv4` in the dotfiles'
`ansible/inventory.yml` get their address set by `site.yml`, and moving it
over ssh drops the connection partway through the run. So when the range
from a machine's applied commit changes that machine's block (address,
interface or MAC), or the inventory can't be read to tell, gh-hud holds
the machine before its drain: nothing runs on it, its state reads `held`
with the change under its row, the header chip reads `fleet ! lap1 needs
you`, and you get one notice ("fleet: lap1 needs you"; also to Slack with
`[fleet] alertmanager`). The rest of the fleet goes on, and the
rollout-done notice counts it as held. Move it by hand, with a second
address first or from the console (jflowers/dotfiles#171), then press `r`
twice in the fleet view, or run `gh-hud rollout retry-held`: gh-hud lets
that change through and rolls the machine out as usual. If you already
applied the
target on it yourself, it simply reads current. A newer commit on top
keeps the hold without a second notice. The hold, and the change you let
through, survive a restart.

A commit range that only bumps tool pins skips the drain. mise installs
each version in a directory of its own, and an agent that's running keeps
the binaries it started with, so the machine applies with its agents
still running. It still takes no new agents until the apply verifies. The
state reads `draining (pins)`, then `applying (pins)`. gh-hud checks the
range from the machine's applied commit to the target on GitHub. It skips
the drain only when the range changes nothing but `[tools]` in
`dot_config/mise/config.toml`, the herdr pin isn't one of the changes (a
new herdr restarts its server, and every pane with it), and the
machine's `fleet-apply` reads `FLEET_APPLY_UNDRAINED`. gh-hud's own
`config.toml` counts as a pin does. gh-hud sets that
variable, and `fleet-apply` then applies without refreshing chezmoi's
externals, so the opencode plugin checkouts aren't pulled and rebuilt
under a live agent. A change outside `[tools]`, a target
that doesn't descend from the applied commit, or a check that can't run
means a drain.

A range that changes other files is judged by what reaches the machine.
gh-hud runs `fleet-apply --plan <sha>` there, which renders the applied
commit and the target as that machine would get them and lists the files
and scripts that differ, changing nothing. Docs, another role's files or a
script for another host don't show up, so they don't drain it. If the list
holds only what a pin bump changes, or nothing, the machine applies
undrained (the state still says `(pins)`). Anything else on it, or a plan
that fails, drains. A machine whose `fleet-apply` has no `--plan` yet
drains for any other file. The fleet view gives the reason under a machine that
drains ("drains: changes run_after_40-opencode-plugins.sh.tmpl").
`[fleet] drain = "always"` drains for every apply.

A busy machine doesn't hold up the ones after it. While it waits for its
agents, machines later in the order that could apply now go ahead, still
one at a time: idle ones, and ones that need no drain. A busy one behind it
stays `pending` and keeps taking agents, so only one busy machine is out of
placement for its drain. Nothing goes ahead until one machine has the
target, so the first in the order stays the canary, and the hub always
goes last. A failure ahead pauses the rollout like any other. Skipping the
drain wait is for the machine that waits.

A commit range that changes `ansible/`, or one gh-hud can't read, also
runs the OS layer (jflowers/gh-hud#258), on the machines it changes
something for. The hub asks the target's `ansible/fleet-ansible-plan
<machine> <ansible dir at the applied commit>`, which changes nothing and
ends in `fleet-ansible-plan: none <machine> <why>` or `run <machine>
<why>`. On `none` the machine skips the run, and the drain it needs.
Without that script, or an answer, the OS layer runs. After the machine drains, and
before its `fleet-apply`, the state reads `patching` while the hub runs
the dotfiles repo's `ansible/fleet-ansible <machine>`. The hub exports
`ansible/` at the target commit from its dotfiles clone (`[toolkit]
dotfiles`, else the chezmoi source): `git fetch` and `git archive`, with
the clone's working tree untouched. It runs the script from there, so the
script is always the target's version, even though the hub applies last.
The script decides what to do. In jflowers/dotfiles that means:
- **A worker:** `site.yml`, then `patch.yml` once per `patch_epoch`, and
  `patch-rollback` when `patch.yml` fails.
- **The hub:** `patch-hub --no-casks` once per epoch.
- **Anything else:** nothing.

Its last line is the verdict, `fleet-ansible: ok <machine> <what>` or
`fleet-ansible: FAIL <machine> <why>`. The fleet view shows it under the
machine ("ansible: …"). A FAIL, or no verdict, fails the machine like a
failed apply: the rollout pauses, the machine stays drained, and you're
notified. That happens after any rollback the script ran. A run past gh-hud's
3-hour bound fails the same way, its error naming the bound ("fleet-ansible
timed out after 3h…"). A target without `ansible/fleet-ansible` runs
nothing, and `[fleet] ansible = "off"` turns this off.

Each machine's patch state shows under it too (#259). Every 15 minutes
gh-hud reads the `fleet_*` metrics that the dotfiles repo's patch tooling
writes to the machine's node_exporter: `curl` on `127.0.0.1:9100`,
through the same runner as `fleet-apply`, since the hub can't reach the
fleet monitor or the workers' port 9100. The line reads "patch: 2 pending
(1 security) · reboot · patched 3d ago". A machine past one of the fleet
monitor's patch alert thresholds gets that in red, with why:
- security updates pending for 7 days;
- macOS updates pending for 7 days;
- a reboot pending for 3 days;
- versions held back by a rollback for 7 days;
- no patch for 14 days;
- a failed patch run or rollback.

When each condition was first seen is kept in `fleet.json`, so a hub
restart doesn't start the clock again. The same state is the machine's
`patch` in `hud_status`. `hud_attention`'s `fleet` section lists the
machines past a threshold, plus a failed or paused rollout. The Mac app
has a Patch column, and Android a patch line.

The fleet view also says what the rollout rolls out. When the first
machine off the target is probed, gh-hud reads the commit range from its
applied commit to the target on GitHub and lists the commits. With
`[fleet] summary = "agent"` (the default) it also asks the read-only
supervisor agent (on `[supervisor]`'s model, whether or not the
supervisor is enabled) to sum the range up in a few sentences: which
tools move to which versions and what the config and script changes do.
The commits stand in until it answers, or when it can't. The range and
its summary are kept in `fleet.json`, so the view still says what last
rolled out after the hub's own restart. `summary = "commits"` lists the
commits only. Every client shows the summary above the machines, and
why each machine that drains has to.

When an apply changes the machine's Dewey binary (`mise which dewey`,
else `command -v dewey`, compared before and after; mise's install path
carries the version), the machine reindexes once its apply verifies. Its
state reads `reindexing 7/15` while that runs. It's back in placement by
then, and the rollout has moved on to the next machine. gh-hud checks
every Dewey vault in the machine's ghws `@` instances, plus the base
checkouts that have a `graph.db`, with the new Dewey. It reindexes the
ones the check flags (unindexed, or Dewey recommends a reindex because
the new Dewey writes a newer index format), one at a time, under the same
rules as the automatic reindex (busy `reindexing`, none with a live
agent, leftovers or a held `dewey.lock`). This needs no drain. Every
Dewey that opens a vault takes its `dewey.lock`, so a vault a live
agent's Dewey has open is skipped rather than rewritten under it. Until
it's reindexed, the new Dewey serves the old-format index, and the
vault's teardown check flags it once that agent ends. A pin bump that
doesn't change the index format reindexes nothing. A vault that fails,
is skipped or can't be checked is listed under the machine in the fleet
view and notified once. `x` cancels the reindex, as it cancels a pass,
and a hub restart ends it.
This follows `[dispatch] dewey_reindex`: only `"auto"` reindexes;
`"report"` (the default) checks the vaults, says how many need a
reindex and touches nothing; `"off"` doesn't look. When the binary
can't be read before or after the apply, the view says the change is
unknown and nothing is reindexed. The hub is still last, so its own
checkouts are reindexed after its own apply. It restarts into a new
gh-hud only once that reindex is done.

Once a machine's apply verifies, before it takes new agents again, gh-hud
runs `mise prune --yes` there from the home directory (#86). Each pin
bump leaves the old version installed, so without it a machine piles up
dozens of versions and several GB. mise removes only versions that no
tracked config or tool stub selects, and keeps any a running process
was started from, so a checkout's own pins and the hub's running gh-hud
keep theirs. The fleet view shows what it did under the machine ("mise
prune: removed 12 versions, freed 2.7 GB"). A machine without mise, or
a prune that fails, is only a note there: the rollout goes on and
nothing is notified.

`F` opens the fleet view: per-machine table (name, reachable, slots,
applied vs target sha, state, drain wait, last error) with target/CI/pause
status in the header. Keys: `p` pause/resume · `a` apply now (force a
poll) · `s` skip the drain wait (press twice — it applies with live agents
still running) · `r` retry the failed machine and resume · `↑`/`↓`
select a machine · `d` reindex its Dewey vaults that need it, `D` on every
machine (press twice, or `f` for a forced pass of every vault; see
"Reindex the vaults now") · `x` cancel its
pass · `F`/`esc` close. The main header carries a compact fleet chip while a rollout is
active or failed.

## Toolkit scaffolds

A tool release (uf, replicator, gaze, dewey) reaches the machines through the
fleet rollout above, once its mise pin is bumped. The files each tool writes
*into* a repo with its `init` command come from the binary, so they only
change when someone re-runs init at the new version and lands the result.
`gh-hud toolkit scaffold` does that for every repo in a manifest (issue #74;
the rest of the rollout story is epic #78).

```sh
gh-hud toolkit list                          # tools, fleet pins, targets
gh-hud toolkit prime jflowers/get-out        # a just-added target across all its tools
gh-hud toolkit scaffold --dry-run            # every tool at its fleet pin
gh-hud toolkit scaffold uf@0.22.0 --repo unbound-force/dewey
```

For each target, it:

1. Adds a scratch worktree (under the state dir's `toolkit/`) of the
   canonical ghws clone at `upstream`'s default branch. Agents' `@`
   instances and the clone's working tree are never touched.
2. Runs each tool's init there in manifest order, with the binary at the
   exact version (`mise install` then `mise which --tool`), not whatever is
   on `PATH` or pinned by the repo. A version defaults to the fleet pin in
   `~/.config/mise/config.toml`. What an init runs in turn (node, npm,
   opencode) comes from `mise env` read at the start of the run, so a hub
   that has been up since a mise upgrade doesn't hand it a pruned install
   directory.
3. If anything changed, it commits on `chore/toolkit-<tool>-<version>…`,
   pushes to `origin` (your fork), and opens one PR on the repo for all
   the tools. gh-hud approves it as `uf-divisor` with no agent when every
   file is under `.opencode/`, or a first scaffold's other paths (see
   [Auto-merge](#auto-merge)), and
   auto-merge and the `ci` task take it from there. Nothing is held by
   default; list path prefixes in `hold_paths` to have a change there get
   the `hold` label (created if missing) and wait for your look.
4. An **overlay** target (a private uf stealth mirror, such as fullsend-ai's)
   gets the commit pushed straight to its default branch, or, when
   `hold_paths` holds it, to the chore branch for you to merge. When that
   remote is on GitHub, a held branch also gets a PR (labelled `hold`) to
   look at and merge.

It refuses to go backwards. Commits carry `Toolkit-Scaffold: <tool>
<version>` trailers, and PR titles name the versions. A run that changes
nothing leaves neither, so the hub also remembers, in `toolkit.json`, each
version a rollout, drift check or fix found a repo already holds. A version
older than the newest of these is refused. So is a change that deletes far
more than it adds (over 500 lines and more than twice what it adds), unless
every tool run is newer than what the repo holds, since then the shrink is
the release's own change (gaze 2.4.0 cut its reporter agent by 500 lines).
What the repo holds is the version gh-hud last scaffolded there, else the
fleet's pin before this run (a rollout passes the pin it replaces). A shrink
with nothing saying the repo is older usually means it was scaffolded from
something newer (`--allow-shrink` lets that through). An existing chore branch is reported
with its PR, not redone. The exit code is 1 when any target failed or was
refused.

The manifest is `~/.config/gh-hud/toolkit.toml`:

```toml
hold_paths = []                                        # the default: hold nothing; e.g. [".opencode/agents/"]
hold_label = "hold"                                    # the default

[[tool]]                       # runs in this order
name = "uf"
release = "unbound-force/unbound-force"                # release links, and its own repo
mise = "go:github.com/unbound-force/unbound-force/cmd/unbound-force"
bin = "unbound-force"
init = ["init"]                                        # the default
force = ["--force"]                                    # what makes init overwrite user-owned files (drift and fix only)
stale_paths = [".opencode/agents/"]                    # where a forced change counts as stale; unset: anywhere force reaches
problems = ['^✗ ', '^— review-plugins skipped']        # output lines that fail the run (below)

[[target]]
repo = "unbound-force/dewey"
tools = ["uf", "replicator", "gaze", "dewey"]
args.gaze = ["--ci", "--gaze-version", "{version}"]    # {version} is the release tag
accept_stale = [".opencode/agents/divisor-curator.md"] # customized on purpose: not stale (needs a tool with force)

[[target]]
overlay = "fullsend-ai/.uf/fullsend"                   # relative to the ghws root
name = "fullsend-ai/fullsend (overlay)"
tools = ["uf"]
args.uf = ["--lang", "go"]
```

`stale_paths` and `accept_stale` drive the stale check under [Scaffold
drift](#scaffold-drift). `stale_paths` needs `force` on the same tool, and
`accept_stale` needs a tool in the target's list that sets `force`;
either one without it fails the manifest. An older gh-hud refuses a
manifest with a key it doesn't know, so set these only once every hub
runs a gh-hud that has them.

An init can exit 0 having done only part of its job. uf finishes the
scaffold when its review plugins fail to activate, or skips them when
`opencode` isn't on `PATH`, and says so in its summary (`✗ review-plugins
failed (…)`, `— review-plugins skipped (…)`). `problems` lists regular
expressions for such lines, matched against each trimmed line of the
init's output. A run whose output has one fails, with those lines as the
reason: no PR, no overlay commit, and a drift check reports it failed. The
hub keeps each init's output under the state dir's `toolkit-logs/` (the
newest 200), and a failure names its file. A rollout announces a repo
whose scaffold failed as soon as it does.

A tool never scaffolds its own repo: a target whose `repo` is the tool's
`release` skips that tool and runs the rest. The tool's repo holds the
source of what its init writes. gaze, for one, checks that its `.opencode`
copies match its embedded assets, so a scaffold there would only break
that check. In the example, `dewey` skips `unbound-force/dewey`.

A tool without `mise` and `bin` (an opencode plugin) only has a pin. Name
the file that pins it in the dotfiles repo, and the pin itself:

```toml
[[tool]]
name = "auto-question"
release = "jflowers/opencode-auto-question"
npm = "opencode-auto-question"          # latest version from npm, not GitHub releases
pin_file = "dot_config/opencode/opencode.jsonc.tmpl"
pin = "opencode-auto-question@{version}"
applied_file = "~/.config/opencode/opencode.jsonc"
```

Mise tools default to `pin_file = "dot_config/mise/config.toml"`,
`pin = '"{mise}" = "{version}"'` and `applied_file = "~/.config/mise/config.toml"`.

### Priming a new target

Adding a `[[target]]` to the manifest only makes a repo a target. A tool
scaffolds it when *that tool* next rolls out ([Toolkit rollouts](#toolkit-rollouts)),
so a freshly-added repo gets its tools piecemeal: whichever happens to be
mid-rollout scaffolds it now, and the rest wait for their next release. There
is no gap in correctness — drift catches up a repo behind the pin — but a new
target can sit half-scaffolded for weeks.

`gh-hud toolkit prime <repo>...` closes that gap in one pass. It scaffolds
each named target across every tool it lists, at the fleet pins, and opens
one PR per repo — the same work as `scaffold --repo <repo>` with no tool
filter, named for the "just-added target" case. Run it right after adding a
target:

```sh
gh-hud toolkit prime jflowers/get-out                 # one repo, all its tools
gh-hud toolkit prime jflowers/get-out jflowers/ship   # several, one PR each
gh-hud toolkit prime --dry-run jflowers/get-out       # preview, push nothing
```

For each repo it first reports, per tool, whether the repo already holds the
pin (from gh-hud's records — its `Toolkit-Scaffold` trailers and scaffold PR
titles) or the prime brings it up:

```text
jflowers/get-out …
  uf          0.23.0  will apply (never scaffolded by gh-hud)
  replicator  0.8.0   will apply (never scaffolded by gh-hud)
  gaze        2.7.0   will apply (never scaffolded by gh-hud)
  dewey       3.14.0  at pin
jflowers/get-out: PR opened https://github.com/jflowers/get-out/pull/42
```

It takes a target's label (`owner/name`, or an overlay's `name`), not a tool,
and it runs every guard `scaffold` does: it skips a tool's own repo, refuses
to go backwards, applies the shrink guard and `problems` checks, and holds a
change under `hold_paths`. It needs at least one target. Priming is exactly
what a rollout's scaffold step does for one repo, so the resulting PRs
auto-merge the same way; it just doesn't wait for each tool's next release.

### Toolkit rollouts

With a manifest in place, the hub also rolls releases out (issue #75; epic
#78). `T` opens the toolkit view: each tool's pin on the dotfiles branch,
the version on the hub's machine (the fleet's last), the latest release
(`⬆` when it's newer), and how many targets carry the pin. Below are the
rollouts, with the selected one's PRs.

Select a tool with a newer release and press `u` twice. The hub then:

1. **Pins it.** It opens a dotfiles PR that bumps the pin, on `[fleet]`'s
   repo and branch, cut in a scratch worktree of the chezmoi source. You
   merge it, or auto-merge does once it's approved. The fleet coordinator
   rolls it out to the machines.
2. **Scaffolds.** Once the pin merges, it runs `gh-hud toolkit scaffold` for
   that tool on every target: one PR per repo, held when agent commands or
   definitions change. A plugin has no scaffold step.
3. **Tracks.** It follows the scaffold PRs and the hub's applied pin. The
   rollout is done when every PR merged or closed and the hub has the pin.
   Failed and refused targets, held PRs and failing CI show as waiting on
   you.

**New releases are proposed.** Each status check (every 30 minutes, or `x`)
looks at every tool's latest release. One newer than the fleet's pin
becomes a proposed rollout (`◆`) in `T`, with its release notes, and a
notification on the Mac and the phone. Nothing starts until you approve it:
`a` twice on the proposal (or `u` twice on the tool). `d` declines it, and
that release isn't proposed again; `u` still rolls it out. A newer release
replaces an older proposal, and a proposal goes once the pin catches up
some other way. Nothing is proposed for a tool while it rolls out. A
rollout or approve that names a version refuses one that isn't out yet
(no GitHub release, or not on npm for a plugin), so a pin PR never
points the fleet at an install that fails.

**A pin moved by hand is adopted.** When a dotfiles PR made by hand (say,
one that bumps several tools together) moves a scaffolding tool's pin, the
next status check sees repos last scaffolded at an older version and starts
a rollout at the pin, with a notification. The pin already matches, so it
goes straight to scaffolding. Only repos gh-hud scaffolded before count. A
tool that is rolling out, already has a rollout at that version (failed or
cancelled ones too), or whose rollout at that version you dismissed isn't
adopted.

Other keys: `c` cancels a rollout (its PRs stay open), `R` retries a failed
or cancelled one (scaffolding only the targets that failed, and opening the
PR of a branch that was pushed without one), `d` dismisses a
finished one, `o` opens the PR waiting on you (a proposal's release, or a tool's releases), and `x`
checks releases and versions now (otherwise every 30 minutes). Rollouts
survive restarts (`~/.local/state/gh-hud/toolkit.json`), and notifications
mark the pin PR, the merge, the finish and failures. The same is on the
command line:

**In the apps.** The Mac app's **Toolkit → Tools** pane and the phone's
**Tools** place show the same: each tool's pin and latest release (◆ when
one waits for you; open it for the release notes, **Approve** and
**Decline**), and the rollouts, each with its repos (landed, open, held,
refused, failed) and a link to its PR. **Roll Out** starts a tool's latest
release; **Cancel**, **Retry** and **Dismiss** act on a rollout; **Check
Now** is `x`. A repo that waits on you (held, refused, failed, or failing
CI) is also in the list of what needs you, under "Tool rollouts waiting on
you", and notifies; it opens its PR, or the Tools view when there is none.
So does a rollout's open pin PR ("Merge the uf 0.22.0 pin"), since nothing
goes on until you merge it; the row opens that PR.

```sh
gh-hud toolkit status
gh-hud toolkit rollout uf          # the latest release; or uf@0.22.0
gh-hud toolkit approve|decline uf@0.22.0   # a proposed release
gh-hud toolkit cancel|retry|dismiss uf@0.22.0
gh-hud toolkit check
gh-hud toolkit drift               # dry-run every repo's scaffold at the pins now
gh-hud toolkit fix unbound-force/dewey   # open the scaffold PR that brings it back
```

These take `-hub`/`-token-file` like `gh-hud status`, so `gh-hud toolkit
status -hub mac` reads the rollouts on the hub the Mac app uses.

### Scaffold drift

Once a day the hub dry-runs every target's inits at the fleet's pins, in a
scratch worktree, and keeps what it finds (issue #77; it survives restarts
in `toolkit.json`). A repo **drifted** when that scaffold would change
tool-owned files, or when user-owned files are stale (below): a hand edit to a file a tool owns, or a rollout the repo
missed ("missed a rollout: uf 0.21.0 < 0.22.0", read from its
`Toolkit-Scaffold` trailers and scaffold PRs). A repo the pins' scaffold
leaves alone matches the pin, whatever its records say. A repo scaffolded from a
newer release than the pin is **ahead of the pin**, not drift, and a repo
whose tool is rolling out waits for the next check: its scaffold PR is the
fix.

An init skips the user-owned files that already exist, so those never get
a release's changes. For a tool whose manifest entry sets `force`, the
check runs its init again with it, on its own over the scratch tree, and
lists the user-owned files that differ from the release as **stale**.
With `stale_paths` set, only changes under those paths count, and the
rest of what force rewrote (a repo's review or model matrix, say) is put
back. A file the target lists in `accept_stale` shows as **customized on
purpose**, not stale. Stale files count as drift. A tool that sets
`force` is recorded as verified at the pin only once its forced pass ran.

A fix refreshes the stale files from the release (never the accepted
ones) and always holds its PR, since it overwrites files a person may
have edited: read the diff before you merge it. The PR body lists the
refreshed files; a change you want to keep goes back in by hand and into
`accept_stale`. The fix's shrink check leaves the refreshed files out.

Nothing is written outside the scratch worktree until you ask: `f` (twice)
on a drifted repo in the toolkit view, **Fix…** in the Mac's Tools pane,
**Fix** on the phone, or `gh-hud toolkit fix <repo>` (an overlay by its
name without the note, such as `fullsend-ai/agents`). That runs `gh-hud
toolkit scaffold` for that repo at the pins: a PR (held when it touches
`hold_paths` or refreshes stale files), or an overlay commit, as a rollout would. A fix
stops after 45 minutes, which leaves room for an init that runs a model. A repo
with a fix PR open can't take another fix. If that PR is closed or merged while
the repo still drifts, the next drift check drops it, and the repo can be fixed
again. The agent token can't. `X` (**Check Drift**, **Drift** on the phone) checks now, and a
repo that newly drifts notifies.

The toolkit runs when `~/.config/gh-hud/toolkit.toml` exists. A hub that
started without it turns the toolkit on once the file appears:

```toml
[toolkit]
enabled = true                              # unset: on when the manifest exists
manifest = "~/.config/gh-hud/toolkit.toml"  # the default
dotfiles = "~/.local/share/chezmoi"         # the default: a clone of [fleet]'s repo
drift_every = "24h"                         # the default; "off" stops the drift check
```

## Config

`~/.config/gh-hud/config.toml` (all optional; `--config` picks another path).
With no `orgs`, searches cover all of GitHub.

The hub checks the file every few seconds (and on `r`) and applies a
change without a restart, saying what changed:
`config reloaded: supervisor.enabled false→true, max_concurrent 2→3`.
- **Needs a restart:** `ghws_root`, `runner`, `[hub]` and `[fleet]`, except
  `[fleet] order`. A reload keeps their old values and says so until you
  restart the hub (`gh-hud restart`).
  Runs already on a machine you remove carry on; it just gets no new
  work.
- **`[fleet] order` applies live:** a machine you add joins the rollout
  and gets the current target. A machine you drop while it is mid-step
  (or running a Dewey pass) keeps the old order until that ends or the
  hub restarts, and the notice says why.
- **A file that doesn't load** (a typo, a bad value) leaves the hub on
  the config it has. The error shows in the dashboard's footer, the Mac
  menu and the serve log until you fix it.
- **Keys nothing reads** are warned about the same way. A `[table]`
  header written above top-level settings turns them into the table's
  keys, so put top-level settings first.
- **The dashboard's own display settings** (`url_click`, `ref_click`, and
  the like) are read when it starts.

```toml
orgs = ["my-org", "another-org"]  # limit PR/issue searches to these orgs; also the fleet: gh-hud only manages their org@label checkouts
refresh_secs = 120         # auto-refresh interval
limit = 100                # queue-sweep PRs to read (others' PRs, the costly search); your own sections read up to 300
my_prs_everywhere = false  # "Mine" ignores `orgs` and covers all of GitHub
watch_repos = []           # e.g. ["owner/repo"]: show failed Actions runs
bot_review_repos = []      # e.g. ["owner/repo"]: uf-divisor reviews your PRs there, as in the bot orgs
known_bots = ["fullsend-ai-", "codecov", "github-actions", "qodo-code-", "dependabot", "renovate", "greenkeeper"]
url_click = "cmd+right"    # gesture → copy URL
ref_click = "shift+click"  # gesture → copy owner/repo#N
fetch_timeout_secs = 45    # per-section timeout
notify = true              # desktop notification when my PR becomes maintainer-ready
queue_window_hours = 48    # review queue: PRs updated within this window

# agent dispatch (see "Agent dispatch" above)
ghws_root = "~/Projects/github"  # ghws workspace root ($GHWS_ROOT default)
agent = "autonomy"         # opencode agent for headless dispatch (unattended: asks auto-reject)
runner = "herdr"           # dispatch runner: herdr (default) | local
dispatch_mode = "run"      # herdr runner: run (headless, default) | tui (agents can ask questions)
blocked_notify_secs = 180  # notify when a dispatched agent stays blocked this long (0 = off)
max_concurrent = 2         # max simultaneously dispatched agents (hub; 0 = none, workers only)
# labels = ["big"]                          # hub: only items with one of these labels (empty = any)
# exclude_labels = ["opencode-v2-migration"] # hub: never items with any of these
busy_window_secs = 900     # foreign session newer than this blocks dispatch
dirty = "refuse"           # dirty checkout policy: refuse | stash | stash-tracked
learnings_pr = true        # chore PR of untracked dewey learnings after a clean run (one open at a time per checkout and overlay)
agent_watch_cmd = "/Applications/Ghostty.app/Contents/MacOS/ghostty -e tail -n 200 -f {log}"
herdr_watch_cmd = "/Applications/Ghostty.app/Contents/MacOS/ghostty -e herdr"  # {workspace} {pane} {machine}

# remote dispatch workers (herdr machine labels; ssh defaults to the name,
# key auth required). tasks is an optional allowlist; enabled defaults true.
[[machines]]
name = "lap1"
max_concurrent = 2         # ghws_root defaults to ~/Projects/github

[[machines]]
name = "lap2"
max_concurrent = 2
# ssh = "jflowers@lap2.example"     # ssh target when it differs from name
# ghws_root = "~/Projects/github"   # remote ghws root
# tasks = ["review", "ci"]          # task allowlist (empty = all tasks)
# enabled = true
# dispatch_mode = "tui"             # override the top-level dispatch_mode
# labels = ["opencode-v2-migration"]          # only items with one of these labels (empty = any)
# exclude_labels = ["opencode-v2-migration"]  # never items with any of these; case-insensitive

[dispatch]
dewey_reindex = "report"   # after a clean run, a Dewey index that needs a reindex: report | auto (reindex when idle) | off (also refuses `gh-hud dewey reindex`)
dewey_reindex_timeout = "2h"  # one vault's reindex; the machine kills dewey past it (CPU-only embedding is slow)
lean_max_run = "4h"           # how long a lean agent run may take; gh-hud stops it past this

# dispatchable tasks, one table each (see "Configuring dispatch" above).
# All five are built in with these commands; a table only needs the keys
# it changes. command: slash-command template ({num} = PR/issue number).
# auto: dispatch on refresh, no keypress. orgs: limit auto to these repo
# owners; repos: and these owner/name repos (both empty = every repo);
# exclude_repos: never these owner/name repos, whatever orgs and repos say.
# mine: limit auto to your PRs and issues assigned to you. None limits a
# keypress dispatch.
[dispatch.rebase]          # any listed PR with a merge conflict
command = "/uf.rebase-pr {num}"
auto = false
orgs = []
repos = []
exclude_repos = []
mine = false

[dispatch.ci]              # any listed PR with failing checks
command = "/uf.fix-ci {num}"
auto = false

[dispatch.feedback]        # your PRs: changes requested or unresolved threads
command = "/uf.address-feedback {num}"
auto = false
max_rounds = 3             # auto runs per PR (negative = no limit)

[dispatch.review]          # Queue (8): PRs ready for review; also offered on
command = "/uf.review-pr {num}"  # your own PRs, auto there only in the bot orgs
auto = false
max_rounds = 3             # auto runs per PR (negative = no limit)

[dispatch.issue]           # issues assigned to you or mentioning you; auto
command = "/uf.run-pipeline-plan #{num}"  # here implements every listed issue
auto = false

# [[dispatch.issue.by_label]]  # labelled issues run their own command
# label = "dewey-distill"      # first match wins; case-insensitive
# command = "/dewey-distill-auto #{num}"
# auto = true                  # optional; overrides the task's auto
# hide_waiting = true          # optional; off the Plan between triggers

# [[overlays]]                 # issues in a stealth overlay's repo run in
# repo = "me/org-uf-agents"    # a checkout of the repo it's linked into
# linked_into = "org/agents"

# Turn on GitHub auto-merge for your PRs (see "Auto-merge" above).
[auto_merge]
enabled = false            # run it at all
orgs = []                  # repo owners covered
repos = []                 # single owner/name repos covered
method = "squash"          # squash, merge or rebase
hold_label = "hold"        # a PR with this label stays open
update_method = "merge"    # merge train's branch update: merge or rebase

# Keep idle fleet checkouts current, fast-forward only (see "Upkeep" above).
[upkeep]
mode = "report"            # off, report (record what it would do) or auto
keep_backups = 14          # days before branch pruning deletes upkeep's wip/ and backup/ fork branches
keep_sessions = 14         # days upkeep keeps each machine's opencode sessions after their last update (0: all)

# The Mac app's Releases pane (see "Mac app" above): what jflowers/ship
# releases and where each repo stands. Off unless manifest is set.
[releases]
manifest = "jflowers/ship" # ship's repos.yaml: owner/repo, or owner/repo/path
poll = "15m"               # how often the hub reads it all again (the default)

# Where jflowers/gh-slack-notify runs, for the Mac app's Nudge
# Maintainers… (see "Mac app" above). Off unless machine is set; the hub
# runs `gh-slack-notify nudge` there over ssh, in a login shell.
[slack_notify]
machine = ""               # a [[machines]] name (e.g. "mini1") or "hub"
command = "gh-slack-notify" # the default

# How apps other than the TUI reach the hub (see "The hub" above).
[hub]
listen = "127.0.0.1:0"     # loopback only; "" turns TCP off
tailnet = ""               # join your tailnet as this device name, for the phone
lan = ""                   # e.g. "0.0.0.0:7377": the Mac app on other Macs on your network
agent_token = false        # with lan: also take a limited agent-token (no approvals or gates)

# GitOps fleet rollout (see "Fleet rollout (GitOps)" above). Machines need
# a fleet-apply script on PATH (chezmoi dotfiles checkout).
[fleet]
enabled = false            # run the coordinator at all
repo = "jflowers/dotfiles" # dotfiles repo whose branch head is the target
branch = "main"
poll = "5m"                # target poll interval
require_ci = true          # only roll out commits with green check runs
# order = ["lap1", "lap2", "hub"]  # default: [[machines]] order, hub last
max_wait = "4h"            # drain grace before notifying (never forces)
drain = "auto"             # "auto": a pin-only commit range applies undrained; "always": drain every apply
summary = "agent"          # "agent": an agent sums up what a rollout rolls out; "commits": list the commits only
ansible = "auto"           # "auto": run ansible/fleet-ansible for a range that changes ansible/; "off": never
notify = true              # herdr push notifications (phone via Ovis): failures, blocks, long drains, rollout done
alertmanager = ""          # fleet machine whose Alertmanager (127.0.0.1:9093) gets the rollout-done and held notices for Slack; "" = none
```

## Development

CI (`.github/workflows/ci.yml`) runs on every pull request and on pushes to
`main`. It checks that `go mod tidy` leaves no diff, runs golangci-lint
(`.golangci.yml`), runs the tests with `-race`, and scans dependencies with
govulncheck. Pull requests test on Linux; pushes to `main` test on macOS
too, since hosted macOS runners can queue long enough to time out a PR check.
A `scope` job (jflowers/ship's `pr-scope.yml`) lets chore PRs skip those
jobs: Dewey learnings, and gh-hud's own `chore/toolkit-*` rollouts that only
touch `.opencode/`. `CI OK` always runs and fails unless every job scope
chose passed, so it is the one check `main` should require. On code
pull requests and after merge, `Gaze AI Report` runs gaze's reusable
workflow over the Linux coverage: CRAP load and contract coverage, in the
job summary (it needs the `OPENCODE_CONFIG_CONTENT` secret, and skips with
a notice without it). The report is for reading and isn't part of `CI OK`.

A `dispatch-opencode` matrix job runs the dispatch session, export and
permission tests against pinned opencode binaries: v1 1.14.51, the npm
tarball `internal/dispatch/testdata/pin-v1.json` names, and v2 2.6.7, the
GitHub release tarball `internal/dispatch/testdata/pin.json` names. Each
leg works under its own `HOME` and `XDG_*` temp dirs, fails closed on a
version, URL or SHA that isn't the pin's shape before anything is
fetched, then SHA-verifies its tarball. Tests that start a server take
per-test free ports — never opencode's 4096 default — and the real-binary
paths need the leg's `OPENCODE_BIN`, so the plain `Test` job is unchanged.
`CI OK` gates on the v1 leg; a failing v2 leg keeps its own failed check
on the PR and `CI OK` warns, naming it, until
`.github/dispatch-v2-required` exists on the default branch — a follow-up
PR adds that file once #1102 and #1103 merge, flipping the gate with no
workflow edit. A pin bump is a normal PR: pin files count as code, so the
matrix runs and CI verifies the new SHA; `TestPinFixtureIntegrity` fails
closed when a fixture drifts from its pin, and each leg checks its
downloaded tarball against its own pin only (`OPENCODE_PIN` names the pin
the `OPENCODE_TARBALL` download belongs to).

Two quality gates run on code pull requests, and `CI OK` needs both, so
either one blocks the merge, as does a gate that was skipped or cancelled.
`Gaze Gate` is gaze's reusable gate, without AI. It judges what the PR
changed, not the repo's totals: it scores the packages the PR touched at the
PR and at its base commit, and fails when the PR adds a function with a CRAP
or GazeCRAP score over 15 or makes one worse while it is over 15. A PR that
touches a function already over 15 without making it worse passes. The
thresholds are `baseline.*` in `.gaze.yaml`. The base side's coverage comes
from a `Base coverage` job that runs the same test command on the base
commit, alongside the PR's tests; coverage missing on either side fails the
gate.
`structural-gate` runs vibe-check on the base and the head and fails when a
package's coupling or cohesion gets worse. It needs a vibe-check release
built with gh-hud's Go or newer; see the job's comment.
`.uf/quality-gates.yaml` names the same two for `/uf.review-pr`, so a review
of a PR here blocks on them and not on the AI report.

Run the same checks locally with:

```
make ci      # tidy, proto-check, lint, test, vuln
make lint    # needs golangci-lint v2 on PATH
make fmt     # gofmt + goimports
make proto   # regenerate the Go and Swift API code from proto/
make proto-breaking  # check proto/ still works with clients built from main
make mac     # the Mac app (see "Mac app")
```

The hub's API is `proto/ghhud/v1/hub.proto` (Connect-RPC; see
`PLAN-serve.md`). A field added to the types the hub publishes needs a
proto field and a line in `internal/api/convert.go`: `api.TestRoundTrip`
fails until it has them.

Tests never read your git config: `internal/dispatch` points git at a
throwaway config of its own.

## Attribution

The PR enrichment logic (CI/review/thread/last-actor rules, bot masking, row
colors) is a Go port of Ralph Bean's `pr-list.sh`, shared with me by Adam
Scerra as part of his `pr-term` package. Thanks to both.

## License

[Apache License 2.0](LICENSE). See [NOTICE](NOTICE).

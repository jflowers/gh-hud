---
tag: process-management
author: jay-flowers
category: gotcha
created_at: 2026-12-20T02:53:49Z
identity: process-management-20261220T025349-jay-flowers
tier: draft
as_of: "gh-hud@2896e14a9765f5fd73d7d869aa3d974ab73332b6"
---

In gh-hud, a fleet command run through dispatch's Runner is killed on context timeout by process-group signal: SIGTERM to the group, SIGKILL after groupKillGrace (internal/dispatch/procgroup.go inGroup / remoteWrapper). A bash script it launches therefore never runs its `trap ... EXIT` cleanup on timeout — bash skips EXIT traps on unhandled SIGTERM, and SIGKILL allows none. fleet-ansible's bootstrap (internal/fleet/ansible.go) leaks its `mktemp -d` export dir on every timed-out run for this reason. Cleanup that must survive a timeout needs the signals trapped (trap ... TERM INT EXIT) or must be owned by the killer, not the script.

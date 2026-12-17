---
tag: shell-portability
author: jay-flowers
category: gotcha
created_at: 2026-12-17T17:10:05Z
identity: shell-portability-20261217T171005-jay-flowers
tier: draft
as_of: "gh-hud@d772b819952fcbdc91ef48c977663954d955d7bd"
---

Cross-dialect portability of generated shell/awk cannot be regression-tested by executing the script on Linux CI: GNU realpath accepts -e and gawk/mawk parse hex literals that BSD awk misreads (0x7F parses as 0 followed by an undefined variable x7F, so every UTF-8 validation fails and every predicate evaluates false). When the PR CI matrix runs ubuntu-latest only and macOS runs post-merge on master, the only pre-merge guard is a static content assertion on the generated text: reject `0[xX][0-9A-Fa-f]+` in embedded awk programs and reject `realpath -e` in generated shell. Containment checks are the wrong tool for wiring claims (execution-level presence/absence pairs on forced failure arms own those) but exactly the right tool for dialect constraints, which no Linux-runnable execution can observe.

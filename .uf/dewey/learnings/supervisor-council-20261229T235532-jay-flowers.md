---
tag: supervisor-council
author: jay-flowers
category: pattern
created_at: 2026-12-29T23:55:32Z
identity: supervisor-council-20261229T235532-jay-flowers
tier: draft
as_of: "gh-hud@0c199bd7b37b42a0fd2b122a005ca020e8a1fbe9"
---

In gh-hud's supervisor council (internal/dispatch/supervisor_council.go), the reviewer verdict is computed in Go code, never by a model, and every failure mode folds into a seat status: a timeout, a malformed reply, or an unpreparable harness becomes a failed seat; unanimity among all valid seats is the only agreed verdict, and everything else — dissent, a failed seat, a short council, a same-vendor council — escalates to the owner carrying a sanitized one-line summary (control characters stripped, secrets redacted, 300-rune clip) before it reaches logs, alerts, or state. Config follows the same fail-closed shape: an unparsable [supervisor.council] table warns at load and leaves the council unset, which escalates rather than asking; vendor diversity that cannot be proved refuses to call any reviewer; and the per-reviewer deadline is the smaller of its timeout_secs and the supervisor run's remaining budget, so a reviewer can never outlast the run it reviews.

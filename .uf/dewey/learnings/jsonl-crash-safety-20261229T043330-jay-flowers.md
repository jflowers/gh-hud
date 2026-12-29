---
tag: jsonl-crash-safety
author: jay-flowers
category: gotcha
created_at: 2026-12-29T04:33:30Z
identity: jsonl-crash-safety-20261229T043330-jay-flowers
tier: draft
as_of: "gh-hud@eacd64d139c030ebd86c5d4889ebecf681b8f919"
evidence:
  - ".uf/artifacts/dispatch/6adfd89e-900d-4ceb-b403-b57aaed006cf.json"
  - "internal/dispatch/decision_log.go"
  - "specs/258-durable-decision-log/research.md"
---

JSONL append-only logs that plan for crash-torn tails must repair the tail before the next append. An O_APPEND write after an unterminated line fuses the new record onto the corrupt fragment, producing one unparseable line — the new record is silently lost from every scan, and the skip-with-warning reader hides the loss because the warning reads as the old fragment. A read path that skips-and-warns torn tails does not protect the write path: at append time, check the scan's warnings (or the file's final byte) and truncate to the last complete line, or rewrite the file from the scan's valid entries, before appending. Seen in gh-hud's decisions-log.jsonl (specs/258): the reader handled the torn tail, the appender fused the next settlement onto it, and the test suite covered corrupt-middle-line appends but never torn-tail-then-append.

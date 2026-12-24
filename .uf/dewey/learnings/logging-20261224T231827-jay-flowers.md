---
tag: logging
author: jay-flowers
category: gotcha
created_at: 2026-12-24T23:18:27Z
identity: logging-20261224T231827-jay-flowers
tier: draft
as_of: "gh-hud@986724722eda5670fd3c107cf56382bc2c84b7fb"
---

A control-character filter written as r < 0x20 || r == 0x7f covers ASCII C0 and DEL only: Unicode Cc controls (U+0080–U+009F, e.g. NEL U+0085, CSI U+009B) and line/paragraph separators (U+2028/U+2029) pass through and can still split or forge log lines in viewers that honor them. When a spec says "non-printable characters stripped," implement the boundary the way Unicode defines it (or allowlist printable runes), and include a U+0085/U+2028 case in the test — a test written with the same ASCII predicate as the filter cannot see the gap. gh-hud PR #887's logSafe/sanitizeLog (release-planning FR-002) shipped this gap.

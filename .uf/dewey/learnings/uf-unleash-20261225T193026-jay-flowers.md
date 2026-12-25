---
tag: uf-unleash
author: jay-flowers
category: gotcha
created_at: 2026-12-25T19:30:26Z
identity: uf-unleash-20261225T193026-jay-flowers
tier: draft
as_of: "gh-hud@3751e6253a704e43f6e58987495582b65c35cb3f"
---

After a code-review dispatch consolidates to an approving verdict in /uf.unleash, record advisory findings for the final report instead of fixing them on the branch mid-pipeline: resumability derives code-review completion from the approving dispatch artifact only while the recorded head SHA equals current HEAD, so any commit pushed past the approval makes it stale and forces a full re-review on the next run. Advisories ride into the PR for the human to address.

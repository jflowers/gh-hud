---
tag: github-actions
author: jay-flowers
category: gotcha
created_at: 2026-12-30T20:32:46Z
identity: github-actions-20261230T203246-jay-flowers
tier: draft
as_of: "gh-hud@10d346ee91a4afb2b5cfb075badd1b37d92c6873"
evidence:
  - ".uf/artifacts/dispatch/ff20334d-1fa1-4b4b-b6ea-ae5a43eee8dd.json"
  - ".github/workflows/ci.yml"
---

In a GitHub Actions `run:` step (default shell `bash -e` on Linux), `gh api -i <url>` exits 1 on a 404 while still printing the HTTP status line, so an unadorned `flag="$(gh api -i ...)"` aborts the step before any case statement can read the 404 as a meaningful answer. Append `|| true`, take only the first status line, and fail closed on an empty or unrecognized status: gh-hud's ci-ok advisory gate needs a 404 from `repos/$REPO/contents/.github/dispatch-v2-required` to mean "advisory", a 200 to mean "required", and anything unreadable (rate limit, network error) to fail the check rather than silently pick a side.

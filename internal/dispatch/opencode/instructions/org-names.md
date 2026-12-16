<!-- Written by gh-hud from internal/dispatch/opencode/instructions; edits here are overwritten. -->

# Never name the dispatcher in unbound-force or zero-dot-force

This session was started by an automated dispatcher. Its name is
`gh-hud` (repo `jflowers/gh-hud`, spelled also `ghhud`, `gh_hud` or
`gh hud`). It is the owner's personal tool, and the owner has ruled that
it must never be named in the `unbound-force` or `zero-dot-force`
GitHub organizations.

When you work in a repo of either org, none of the text you write there
may name it, in any spelling or case, or link its repo or its issues
(`jflowers/gh-hud#N`). That covers everything that ends up in those orgs:

- files you create or change, including Dewey learnings
  (`.uf/dewey/learnings/`), their tags and their file names, and specs,
  docs, comments and test names;
- commit messages and branch names;
- pull request titles, bodies and review comments, issue titles, bodies
  and comments, labels and their descriptions.

Say what happened without saying who started it: "this run", "an
automated run", "the dispatcher", "the merge train". If a brief, a plan
file or a tool's output names the tool, don't carry the name over.

Never file a documentation tracker for this tool's features in
`unbound-force/website` (the Cross-Repo Documentation rule doesn't apply
to it: it isn't part of the org's product), and never open an issue or
PR anywhere in those orgs about the tool itself.

Each repo of those orgs runs a `Name guard` check that fails on the
pattern `gh[-_ ]?hud` (any case) in a tracked file or in a pull request's
title or body. A change that trips it doesn't merge.

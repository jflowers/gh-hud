---
tag: state-files
author: jay-flowers
category: gotcha
created_at: 2026-12-29T05:54:32Z
identity: state-files-20261229T055432-jay-flowers
tier: draft
as_of: "gh-hud@d7d7f46dfa0bcb42e193bbc057d395c6220c4900"
---

A temp-file-then-rename writer that opens its temp with O_EXCL (to refuse planted files) turns crash residue into a permanent failure: a process killed between the create and the rename leaves the temp behind, and every later write fails EEXIST until someone removes it by hand. gh-hud's internal/atomicfile.Write avoids this by opening the temp with truncate — the temp is never trusted content, so overwriting it is safe. When hardening a temp-file create with O_EXCL, also handle the EEXIST path: Lstat the residue and, if it is a plain file rather than a symlink, remove it and retry the create once.

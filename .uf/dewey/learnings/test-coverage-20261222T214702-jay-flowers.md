---
tag: test-coverage
author: jay-flowers
category: gotcha
created_at: 2026-12-22T21:47:02Z
identity: test-coverage-20261222T214702-jay-flowers
tier: draft
as_of: "gh-hud@c8529539281709c6cbc787183e8fb54882b61f06"
---

In gh-hud, unknown keys under [dispatch] — including keys inside [[dispatch.issue.by_label]] rules — surface as cfg.Warnings, not load errors (config.go's unknownKeys path), so a wrong toml struct tag on a new LabelRule field ships silently off: the field stays zero, configs load, CI stays green. Pin every new by_label field with a row in internal/config/bylabel_test.go's TestByLabel fixture (the loadString pattern that already round-trips Command, the Auto pointer, and the rule label); CI runs go test -coverprofile but enforces no coverage threshold, the same green-invisibility as learning/test-coverage-20261215T193227.

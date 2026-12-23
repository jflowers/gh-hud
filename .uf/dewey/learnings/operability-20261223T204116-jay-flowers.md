---
tag: operability
author: jay-flowers
category: pattern
created_at: 2026-12-23T20:41:16Z
identity: operability-20261223T204116-jay-flowers
tier: draft
as_of: "gh-hud@58faf5853b817111dd7c0a147a9d06be80ad9079"
---

For a server operation that outlives its caller (gh-hud's hub finishes a release cut under context.WithoutCancel, internal/hub/release.go), classify every client-side failure into "the server answered no" — a closed set of connect codes the server's error mapping actually emits for refusals — and "no answer" (timeout, lost connection, unknown/internal error from a mid-flight failure), and report the no-answer case as "may still be running; look before you try again" with a link to the outcome that does not depend on the failed channel (the workflow's GitHub Actions URL, not the hub socket). Default unknown codes to no-answer, because the server's default mapping is Unknown for unexpected failures that may have already taken effect. Keep the refusal set identical across every client surface (the Go CLI's hubSaidNo and the Mac's HubConnection.cutError read the same seven codes) and pin it per client with a code table test, since no cross-language check can. Extends learning/operability-20261220T215032 (say a detached operation may still be running on timeout) to connection loss and mid-flight server failure.

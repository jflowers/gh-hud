---
tag: error-handling
author: jay-flowers
category: gotcha
created_at: 2026-12-23T20:41:17Z
identity: error-handling-20261223T204117-jay-flowers
tier: draft
as_of: "gh-hud@58faf5853b817111dd7c0a147a9d06be80ad9079"
---

In gh-hud's RPC layer, fromConnect (internal/api/client.go) restores only a fixed list of sentinel identities for CodeFailedPrecondition — hub.ErrNoDispatch, hub.ErrNoFleet, hub.ErrNoToolkit by exact message, dispatch.ErrSuperseded and ErrInFlight by prefix — and drops every other. A hub CutRelease refused with releases.ErrRefused crosses the wire back as a plain errors.New of the message, so errors.Is(err, releases.ErrRefused) is false on the client even though the message says "release refused". Client-side refusal detection must therefore branch on the connect code before fromConnect flattens the error (api.Client.CutRelease's hubSaidNo tests the raw RPC error), not on sentinel identity: over-the-wire classification is by connect code; in-process classification is by sentinel.

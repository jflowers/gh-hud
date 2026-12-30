package dispatch

// Delegation: which supervisor kinds the council may settle without the
// owner (issue #1035, specs/259-delegate-decisions-by-kind). The old
// `mode = "act"` was all or nothing — every council-agreed proposal
// applied, or none did — and `[supervisor] delegate` replaces it with a
// per-kind allowlist the owner sets: `link_fix` and `wrap_up` apply as
// soon as the council agrees for the proposal's choice, `epic_plan`
// never applies at once but opens the objection window
// (objection_window.go) instead, and a kind not listed stays with the
// owner whatever the verdict says. This file holds the gate —
// IsDelegable over the configured set, ShouldDelegate over the verdict
// and choice — and the ApplyGuard that bounds every delegated apply
// before anything moves: the pause check first, then the live-facts
// re-check against the facts the proposal was built on, then the
// per-repo daily cap (five applies per calendar day) and the
// once-per-case-until-facts-change cap, evaluated in that order under
// the hub's mutex so two applies racing in the same second cannot both
// spend the last slot. A refused apply fails closed: the case waits for
// the owner carrying the reason. The never-delegable kinds never reach
// this far — config load refuses them (FR-022) before any council
// convenes.

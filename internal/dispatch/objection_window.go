package dispatch

// The objection window: the hold a delegated `epic_plan` sits in before
// it may apply (issue #1035, specs/259-delegate-decisions-by-kind). A
// council-agreed epic_plan never applies at once; the hub opens a
// window — default 4 hours — and notifies the owner that it opened,
// naming the epic, the plan, and how to approve or object. Only hours
// between 08:00 and 20:00 in the owner's local timezone count toward
// the window: off-hours do not advance it, and an undetermined timezone
// falls back to UTC with the fallback recorded so it stays auditable.
// The owner may approve at any time, which applies the plan immediately,
// or object, which closes the window without applying; a window that
// elapses with no objection applies the plan. No timer goroutine runs:
// each pass of the hub's existing refresh evaluates the open windows,
// so the polling budget is reused, and while delegation is paused every
// window freezes in place. Time itself is injected — a Clock and a
// timezone loader — so tests move the clock instead of sleeping on it.

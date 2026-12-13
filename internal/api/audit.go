// The audit record every case-action attempt owes (#322, T056): one
// entry per attempt — accepted or refused — handed to a sink the hub is
// wired with. FR-019 fixes the duty (every attempt recorded, attributed to
// the caller the trust boundary vouched for, FR-018); data-model.md fixes
// the entry's shape (AuditEntry below); this file is the emission half —
// the stamp, the bounds on free text, and the one flood the record owes a
// defense against, the cheap rejection a noisy or hostile caller can mint
// without a backend ever answering. The durable half — the JSONL writer,
// its rotation, its retention — is T065's, behind the AuditWriter seam.

package api

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
)

// AuditEntry is the record one case-action attempt leaves behind
// (data-model.md, #322): who tried, what they tried, and how it ended.
// The field names and spellings are the data model's own, the JSON tags
// its wire form — a line the durable writer (T065) appends whole, by
// json.Marshal, with no shaping of its own.
type AuditEntry struct {
	// TS is when the attempt ended, stamped by the auditLog's clock in
	// UTC — RFC 3339 as a time.Time marshals.
	TS time.Time `json:"ts"`
	// Caller is who the trust boundary vouched for (FR-018) — the same
	// verdict the gate read; auditCallerUnverified when no listener
	// stamped one.
	Caller string `json:"caller"`
	// CaseID is the case the attempt named: the raw id once it has passed
	// FR-006's bounds, the sanitized echo (dispatch.AuditEcho) before it
	// has. Nothing raw ever rides the record past those bounds.
	CaseID string `json:"case_id"`
	// ActionIndex is which action of the decision the attempt meant; 0 is
	// the first, so it is never dropped for being zero.
	ActionIndex int `json:"action_index"`
	// Kind is the action's kind — resolved best-effort from the live
	// snapshot, empty when nothing resolved one (a refusal before any
	// lookup) — and the literal cancel for a cancellation attempt, the
	// one attempt that is not an action of a decision.
	Kind string `json:"kind"`
	// Target is where the action aimed, in the data model's three shapes
	// (repo/run_id, repo#pr, repo:branch); empty whenever the kind is.
	Target string `json:"target"`
	// Outcome is how the attempt ended: executed, rejected, cancelled or
	// error — one of the audit* outcome literals, a closed set.
	Outcome string `json:"outcome"`
	// Detail is the short sanitized reason FR-017 owes — a refusal's
	// own sentence, a result's text — never longer than maxAuditField.
	Detail string `json:"detail"`
}

// The outcome spellings an audit entry carries (data-model.md,
// AuditEntry). Every attempt lands as exactly one of these, mapping the
// backend's answer: the accepted taps execute, the refusals reject, a
// cancellation cancels, and the failures — the attempt's own errors — are
// errors, never lumped in with the refusals.
const (
	auditExecuted  = "executed"
	auditRejected  = "rejected"
	auditCancelled = "cancelled"
	auditError     = "error"
)

// auditKindCancel is the kind a cancellation attempt's entry carries: a
// cancel is the one case-action attempt that is not an action of a
// decision (data-model.md), so its kind is spelled rather than resolved.
const auditKindCancel = "cancel"

// The bounds and the window the record owes (data-model.md; the window is
// T056's stance on the flood a rejection can be).
const (
	// maxAuditField is the longest a free-text field may be — 4 KiB, the
	// data model's bound — counted in bytes, the measure a line's length
	// actually takes.
	maxAuditField = 4096
	// auditEllipsis is the marker a cut field carries: the data model's
	// "truncated with ellipsis marker", visible without assuming a
	// terminal renders anything wider.
	auditEllipsis = "…"
	// auditWindow is how long a caller's rejections stay coalesced: at
	// most one emitted rejection per caller per window, the bound on the
	// flood.
	auditWindow = time.Minute
	// maxAuditRepeat is the most repeats an entry will say it stands
	// for — the counter's own bound, so a flood's total can't mint a
	// loud line out of the count itself.
	maxAuditRepeat = 9999
)

// auditCallerUnverified is the record's name for a caller no listener
// vouched for: the gate refused that caller, and the entry owes exactly
// that verdict, not a blank that would read as a missing field.
const auditCallerUnverified = "unverified"

// AuditWriter is where an audit entry goes: the seam T065 wires to the
// durable JSONL writer (the file, its rotation, its retention — the
// writer's concerns, none of the emission's). One method on purpose
// (CS-013): the record is handed over whole, and it returns nothing — a
// failure to record can never turn an executed action into an error
// response. What a writer does with a failure is the writer's to own.
type AuditWriter interface {
	// WriteAudit records one attempt's entry.
	WriteAudit(entry AuditEntry)
}

// auditLog is the emission half of the record: it stamps the entry,
// bounds its free text, and coalesces rejections. The window is per
// caller alone — never caller and case: the case id is attacker-chosen
// payload (FR-006's own reason for the sanitized echo), so keying by
// caller and case would hand a flood a fresh bucket per request, and the
// data model keeps the window per caller (T056). Accepted attempts and
// errors pass unthrottled: an executed or cancelled entry costs the
// caller a real accepted tap, an error costs a real backend call, and
// neither is cheap enough to flood with. What the window suppresses is
// counted, bounded, and carried by the caller's next emitted entry.
type auditLog struct {
	sink AuditWriter
	now  func() time.Time
	mu   sync.Mutex
	// last is when each caller's last rejection was emitted — the
	// anchor each window measures from.
	last map[string]time.Time
	// suppressed is how many rejections each caller's window has
	// swallowed, waiting for the next emitted entry to carry them.
	suppressed map[string]int
}

// newAuditLog wires the emission to sink, reading the time from now —
// the injected clock the tests advance by hand (CS-007: the log takes its
// time, it doesn't reach for a global).
func newAuditLog(sink AuditWriter, now func() time.Time) *auditLog {
	return &auditLog{
		sink:       sink,
		now:        now,
		last:       map[string]time.Time{},
		suppressed: map[string]int{},
	}
}

// emit sends one entry to the sink — stamped with the log's clock, its
// free text bounded, and, for a rejection, the caller's window heard
// first. The sink is called outside the log's lock: the writer owns
// however long its I/O takes, and the next entry's window math never
// waits on it.
func (t *auditLog) emit(e AuditEntry) {
	at := t.now().UTC()
	e.TS = at
	if e.Outcome == auditRejected && !t.hold(&e, at) {
		return
	}
	e.bounded()
	t.sink.WriteAudit(e)
}

// hold is the per-caller window a rejection passes through: emitted when
// the caller's last emitted rejection is auditWindow old, or none ever
// was, and held otherwise — the held entry counted, so the entry that
// next surfaces says how many it stands for ("…; repeated N more times").
// The count is capped at maxAuditRepeat, and a window that opens clears
// the count it carried. Accepted attempts never come here at all (emit
// routes rejections alone), so they neither open, reset, nor drain a
// window — a tap that lands is always worth its own line.
func (t *auditLog) hold(e *AuditEntry, at time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if last, ok := t.last[e.Caller]; ok && at.Sub(last) < auditWindow {
		if t.suppressed[e.Caller] < maxAuditRepeat {
			t.suppressed[e.Caller]++
		}
		return false
	}
	t.last[e.Caller] = at
	if n := t.suppressed[e.Caller]; n > 0 {
		e.Detail = fmt.Sprintf("%s; repeated %d more times", e.Detail, n)
		delete(t.suppressed, e.Caller)
	}
	return true
}

// bounded caps the entry's free text — kind, target and detail, the fields
// a payload can reach — at maxAuditField bytes each. The fields no payload
// reaches (ts from the log's clock, caller from the boundary, case_id
// behind FR-006's own bounds, outcome from a closed set) cross whole.
func (e *AuditEntry) bounded() {
	e.Kind = auditBounded(e.Kind)
	e.Target = auditBounded(e.Target)
	e.Detail = auditBounded(e.Detail)
}

// auditBounded is s capped at maxAuditField bytes: a string that fits
// crosses whole, and a longer one is cut just under the bound — on a rune
// boundary, so a multibyte character is never split into bytes a reader
// can't decode — and marked with the ellipsis the cut owes.
func auditBounded(s string) string {
	if len(s) <= maxAuditField {
		return s
	}
	cut := maxAuditField - len(auditEllipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + auditEllipsis
}

// auditCaller is who the record names: the boundary's verdict verbatim
// (hub.Caller), or auditCallerUnverified when no listener stamped one.
// CallerLocal never reaches these handlers — the TUI calls the hub
// directly, not the API — so the names on a record are the boundary's
// owner and agent, and the unverified straggler the gate kept out.
func auditCaller(ctx context.Context) string {
	if who := hub.Caller(ctx); who != "" {
		return who
	}
	return auditCallerUnverified
}

// auditCaseID is the id the record carries, FR-006's stance held at the
// log: the raw id exactly once it has passed its bounds — checked here,
// before any existence lookup, the same floor the dispatcher's own check
// is — and the sanitized echo (dispatch.AuditEcho: control characters
// folded into escapes, the rest cut short) whenever it hasn't. A refusal
// that arrives before any bounds verdict is precisely the record an audit
// log wants to keep: what was asked, sanitized, and that it was refused.
func auditCaseID(caseID string) string {
	if dispatch.CheckCaseID(caseID) == nil {
		return caseID
	}
	return dispatch.AuditEcho(caseID)
}

// auditTarget is where the action aimed, in the data model's three shapes
// (data-model.md, AuditEntry): a workflow re-run names its run
// (repo/run_id), a no-op push its branch (repo:branch), and everything
// else names the PRs it touches (repo#pr, comma-joined) or its repo
// alone. These are the record's spellings, not actionTarget's: dispatch
// spells a target for a person ("acme/r run 123456"), the record spells
// it machine-joinable, one canonical form per shape, so a log reader can
// group by target without parsing prose.
func auditTarget(a dispatch.CaseAction) string {
	switch a.Kind {
	case dispatch.CaseActionRerunWorkflow:
		return fmt.Sprintf("%s/%d", a.Repo, a.RunID)
	case dispatch.CaseActionNoopPush:
		if a.Branch != "" {
			return a.Repo + ":" + a.Branch
		}
	}
	if len(a.PRNumbers) == 0 {
		return a.Repo
	}
	refs := make([]string, len(a.PRNumbers))
	for i, n := range a.PRNumbers {
		refs[i] = fmt.Sprintf("%s#%d", a.Repo, n)
	}
	return strings.Join(refs, ", ")
}

// auditTapOutcome is how an execution attempt ended, in the record's
// four-way spelling. A backend refusal the contract maps (caseActionCode:
// every sentinel is a refusal — the bounds, the unknown case, the range,
// the superseded decision, the in-flight pair, the kind not wired) is a
// rejection: the tap was heard, and it was answered no. An unmapped error
// is an error — the attempt's own failure, kept out of the refusals. Of
// the results, ok and pending_undo both execute: pending_undo is the
// window's opening (FR-010), an accepted tap whose product is the window
// itself — the commit at expiry is no new attempt, and has no caller left
// to attribute — and superseded is a rejection (the commit-time liveness
// refusal, FR-015: nothing ran), leaving error as itself.
func auditTapOutcome(res *dispatch.ExecutionResult, err error) string {
	if err != nil {
		if _, mapped := caseActionCode(err); mapped {
			return auditRejected
		}
		return auditError
	}
	if res == nil {
		return auditError
	}
	switch res.Status {
	case dispatch.ExecutionSuperseded:
		return auditRejected
	case dispatch.ExecutionError:
		return auditError
	}
	return auditExecuted
}

// auditCancelOutcome is a cancellation attempt's ending — the same
// four-way spelling narrowed to what a cancel can meet: the bounds
// refusal is a rejection like any mapped refusal; cancelled is the one
// outcome a cancel alone lands (FR-014); and a cancel answered inside its
// result with why nothing stood to stop is an error — the state's honest
// answer, not a refusal, and never executed: nothing runs at a cancel's
// hand.
func auditCancelOutcome(res *dispatch.ExecutionResult, err error) string {
	if err != nil {
		if _, mapped := caseActionCode(err); mapped {
			return auditRejected
		}
		return auditError
	}
	if res == nil {
		return auditError
	}
	if res.Status == dispatch.ExecutionCancelled {
		return auditCancelled
	}
	return auditError
}

// auditDetail is the entry's short reason (FR-017): the refusal's own
// sentence when the backend raised one, the result's text when it answered
// inside one, and nothing when it answered nothing at all. The bound is
// the entry's, not the reason's — bounded later, in one place, by
// bounded — so whatever the reason was arrives whole wherever it fits.
func auditDetail(res *dispatch.ExecutionResult, err error) string {
	if err != nil {
		return err.Error()
	}
	if res != nil {
		return res.Result
	}
	return ""
}

package dispatch

import (
	"regexp"
	"strings"
	"time"
)

// Why a Claude supervisor run couldn't answer (supervisor-claude-backend
// FR-005): the run fails, the harness never falls back to opencode, and
// the case waits for the owner with the reason. The reason is classified
// into FR-006's canonical codes — the runner-unavailable alert dedups on
// them — while the whole underlying error rides along as the detail, so
// nothing the failure already said is lost.

// claudeFailCode is one of FR-006's canonical reason codes, spelled as
// the alert's dedup key will carry it.
type claudeFailCode string

const (
	failLoggedOut     claudeFailCode = "logged-out"
	failRateLimited   claudeFailCode = "rate-limited"
	failMissingBinary claudeFailCode = "missing-binary"
	failIsolation     claudeFailCode = "isolation-failure"
	failTimeout       claudeFailCode = "timeout"
	failOOM           claudeFailCode = "oom"
	failSchemaInvalid claudeFailCode = "schema-invalid"
	failGenericExec   claudeFailCode = "generic-exec"
)

// claudeFail is a Claude harness failure (FR-005): the canonical code,
// the supervisor kind that failed, and the whole underlying error as
// the detail. Error names the class in the owner's words — FR-005's
// scenarios spell them — with the detail after the colon; the case's
// wait reason carries it verbatim, and FR-006's alert dedups on the
// code. A rate limit carries what it reported about when it lifts
// (FR-007) so the wait can schedule its one retry, and the failed
// run's log path rides along so the wait's note can name where the
// failure's stream lives.
type claudeFail struct {
	code   claudeFailCode
	kind   string      // the supervisor run kind (a supKind constant)
	detail string      // the whole underlying error
	reset  resetReport // a rate limit's reset time, as it was reported
	log    string      // the failed run's log path; "" when no run started
}

// Error is the canonical reason ahead of the detail it came from.
func (e *claudeFail) Error() string {
	var head string
	switch e.code {
	case failLoggedOut:
		head = "claude isn't logged in"
	case failRateLimited:
		head = "claude is rate-limited"
	case failMissingBinary:
		head = "claude isn't installed"
	case failIsolation:
		head = "claude's isolated setup failed"
	case failTimeout:
		head = "claude timed out"
	case failOOM:
		head = "claude was killed, likely out of memory"
	case failSchemaInvalid:
		head = "claude's answer was invalid"
	default:
		head = "claude couldn't run"
	}
	if e.detail == "" {
		return head
	}
	return head + ": " + e.detail
}

// classifyClaudeFail names a failed attempt's terminal error (FR-005).
// It runs only on askClaudeAgent's fail-closed exit — a failed or
// malformed answer, never a well-formed one the check refused — and
// reads the failure's own shape: the harness's markers (the binary
// gate's "isn't installed", a timeout, a kill signal) and the answer's
// text (a rate limit, a logged-out CLI, an invalid answer). Everything
// else is generic-exec, FR-005's catch-all; the detail keeps the whole
// error, so the wait reason never says less than it did. kind rides
// along for FR-006's dedup key, and a rate limit's reset time is
// extracted here (FR-007) — untrusted, so only time.Parse's RFC 3339
// gate ever accepts it. log is the run's log path — "" when the
// failure left no run — carried for the wait's note (FR-005).
func classifyClaudeFail(kind, log string, err error) *claudeFail {
	text := err.Error()
	var code claudeFailCode
	switch {
	case strings.Contains(text, "isn't installed on the hub"):
		code = failMissingBinary
	case strings.Contains(text, "timed out"):
		code = failTimeout
	case strings.Contains(text, "signal: killed"):
		code = failOOM
	case claudeRateLimited(text):
		code = failRateLimited
	case claudeLoggedOut(text):
		code = failLoggedOut
	case strings.Contains(text, "doesn't match the schema"), strings.Contains(text, "isn't a JSON object"):
		code = failSchemaInvalid
	default:
		code = failGenericExec
	}
	cf := &claudeFail{code: code, kind: kind, detail: text, log: log}
	if code == failRateLimited {
		cf.reset = rateLimitReset(text)
	}
	return cf
}

// resetReport is what a rate-limited run says about when the limit
// lifts (FR-007): the token it reported, whether that parsed as an RFC
// 3339 timestamp with a timezone offset, and the time itself. Missing
// and malformed are distinct — the reason names a malformed value, and
// a missing one says none was reported.
type resetReport struct {
	at      time.Time
	value   string // as reported; the reason names it when it's bad
	present bool   // the run reported a reset time at all
	valid   bool   // it parsed as RFC 3339 with a timezone offset
}

// resetAtCandidate matches the token a failure's text offers as the
// limit's reset time: reset_at in either spelling — JSON's "reset_at":
// or prose's "reset at" — quoted or bare. Loose on purpose, and only
// ever on a failed run's own text (never a case's prose), so the
// looseness can't misread anything else.
var resetAtCandidate = regexp.MustCompile(`(?i)reset[s]?[_ ]?at["']?\s*[:=]?\s*["']?([0-9][^\s"',)\]]*)`)

// rateLimitReset extracts a rate limit's reset time from the failure's
// text (FR-007). The value is untrusted harness output: only
// time.Parse's RFC 3339 gate — a full date, time and timezone offset —
// accepts it, so a near-miss spelling reports invalid and the case
// waits without a retry rather than trusting a malformed value.
func rateLimitReset(text string) resetReport {
	m := resetAtCandidate.FindStringSubmatch(text)
	if m == nil {
		return resetReport{}
	}
	value := strings.TrimRight(m[1], ".,;:!") // prose punctuation trails a timestamp
	rep := resetReport{value: value, present: true}
	if at, err := time.Parse(time.RFC3339, value); err == nil {
		rep.at, rep.valid = at, true
	}
	return rep
}

// claudeRateLimited says whether a failed run's text is a rate limit:
// the CLI's spellings of Anthropic's 429 family. Matched loosely on
// purpose, and only ever on a failed run's own text — never on a case's
// prose — so the looseness can't misread anything else.
func claudeRateLimited(text string) bool {
	t := strings.ToLower(text)
	return strings.Contains(t, "rate limit") || strings.Contains(t, "rate-limit") ||
		strings.Contains(t, "rate_limit") || strings.Contains(t, "usage limit") ||
		strings.Contains(t, "too many requests")
}

// claudeLoggedOut says whether a failed run's text is a login failure:
// the CLI's spellings of a missing or invalid login. Same rule as
// claudeRateLimited: failed-run text only, loose on purpose.
func claudeLoggedOut(text string) bool {
	t := strings.ToLower(text)
	return strings.Contains(t, "logged in") || strings.Contains(t, "logged out") ||
		strings.Contains(t, "/login") || strings.Contains(t, "invalid api key") ||
		strings.Contains(t, "not authenticated") || strings.Contains(t, "unauthenticated")
}

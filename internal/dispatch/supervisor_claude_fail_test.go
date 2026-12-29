package dispatch

// The classification (supervisor_claude_fail.go): what a failed run's
// own text says it was, named as one of FR-006's canonical codes. These
// tests pin the exact spellings each matcher accepts and the precedence
// the switch gives them, against representative fixture stderr — the
// spellings the CLI actually prints, never invented ones — so a drift
// in either fails here, before it reaches a case's wait reason or an
// alert's dedup key.

import (
	"errors"
	"testing"
	"time"
)

func TestClassifyClaudeFail(t *testing.T) {
	cases := []struct {
		name string
		text string
		want claudeFailCode
		head string // the class in the owner's words, ahead of the detail
	}{
		// The harness's own markers, ahead of anything the text adds.
		{"missing binary", `claude isn't installed on the hub: exec: "claude": executable file not found in $PATH`, failMissingBinary, "claude isn't installed"},
		{"timeout", "the run failed: timed out: context deadline exceeded", failTimeout, "claude timed out"},
		{"timeout beats a rate limit it names", "claude timed out while the request was rate limited; retry later", failTimeout, "claude timed out"},
		{"killed", "signal: killed", failOOM, "claude was killed, likely out of memory"},

		// claudeRateLimited: the CLI's spellings of Anthropic's 429
		// family, matched loosely and case-insensitively.
		{"rate limit", "you've hit a rate limit; slow down", failRateLimited, "claude is rate-limited"},
		{"rate-limit hyphen", "Rate-Limit exceeded for the org", failRateLimited, "claude is rate-limited"},
		{"rate_limit underscore", "error: rate_limit_reached", failRateLimited, "claude is rate-limited"},
		{"usage limit", "Usage limit reached. Upgrade or wait for your limit to reset.", failRateLimited, "claude is rate-limited"},
		{"too many requests", "HTTP 429: Too Many Requests", failRateLimited, "claude is rate-limited"},

		// claudeLoggedOut: the CLI's spellings of a missing or invalid
		// login, matched loosely and case-insensitively.
		{"logged in", "you are not logged in", failLoggedOut, "claude isn't logged in"},
		{"logged out", "the CLI was logged out", failLoggedOut, "claude isn't logged in"},
		{"login path", "please run /login to continue", failLoggedOut, "claude isn't logged in"},
		{"invalid api key", "invalid API key", failLoggedOut, "claude isn't logged in"},
		{"not authenticated", "request was not authenticated", failLoggedOut, "claude isn't logged in"},
		{"unauthenticated", "401 unauthenticated", failLoggedOut, "claude isn't logged in"},

		// The answer's own failures, when the run itself didn't fail
		// harder first.
		{"schema mismatch", "the answer doesn't match the schema: why is required", failSchemaInvalid, "claude's answer was invalid"},
		{"not a json object", "the answer isn't a JSON object: {\"kind\":", failSchemaInvalid, "claude's answer was invalid"},

		// Everything else is FR-005's catch-all, detail kept whole.
		{"generic exec", "exit status 1", failGenericExec, "claude couldn't run"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cf := classifyClaudeFail("case", "/state/runs/x.jsonl", errors.New(tc.text))
			if cf.code != tc.want {
				t.Errorf("classifyClaudeFail(%q).code = %q, want %q", tc.text, cf.code, tc.want)
			}
			if cf.kind != "case" {
				t.Errorf("cf.kind = %q, want the kind the run failed under", cf.kind)
			}
			if cf.log != "/state/runs/x.jsonl" {
				t.Errorf("cf.log = %q, want the failed run's log path", cf.log)
			}
			if got := cf.Error(); got != tc.head+": "+tc.text {
				t.Errorf("cf.Error() = %q, want %q with the detail after the colon", got, tc.head)
			}
		})
	}
}

// failIsolation is raised where the run's setup failed, not by
// classifying run output — askClaudeAgent builds it directly — so its
// head is pinned here apart from the matcher table above.
func TestClassifyClaudeFailIsolationHead(t *testing.T) {
	cf := &claudeFail{code: failIsolation, kind: "case", detail: "mkdir /state/supervisor/claude: permission denied"}
	if got, want := cf.Error(), "claude's isolated setup failed: mkdir /state/supervisor/claude: permission denied"; got != want {
		t.Errorf("cf.Error() = %q, want %q", got, want)
	}
}

// A rate limit's reset time is extracted from the failure's own text
// (FR-007) — untrusted, so only time.Parse's RFC 3339 gate accepts it:
// a full date, time and timezone offset. Missing and malformed are
// distinct, and the reason names the malformed value.
func TestClassifyClaudeFailRateLimitReset(t *testing.T) {
	t.Run("reported and valid", func(t *testing.T) {
		cf := classifyClaudeFail("case", "", errors.New("rate limit exceeded; reset_at 2026-12-29T10:30:00Z"))
		if !cf.reset.present || !cf.reset.valid {
			t.Fatalf("reset = %+v, want present and valid", cf.reset)
		}
		want := time.Date(2026, 12, 29, 10, 30, 0, 0, time.UTC)
		if !cf.reset.at.Equal(want) {
			t.Errorf("reset.at = %v, want %v", cf.reset.at, want)
		}
	})
	t.Run("prose spelling", func(t *testing.T) {
		cf := classifyClaudeFail("case", "", errors.New("You've hit a rate limit. It will reset at 2026-12-29T10:30:00+01:00.")) //nolint:revive // the Claude CLI's own stderr text, quoted verbatim as a fixture
		if !cf.reset.present || !cf.reset.valid {
			t.Fatalf("reset = %+v, want present and valid", cf.reset)
		}
		want := time.Date(2026, 12, 29, 9, 30, 0, 0, time.UTC)
		if !cf.reset.at.Equal(want) {
			t.Errorf("reset.at = %v, want %v", cf.reset.at, want)
		}
	})
	t.Run("malformed", func(t *testing.T) {
		// The regex anchors on a leading digit, so a non-numeric value
		// reads as not reported; malformed-present needs a value the
		// anchor accepts and time.Parse refuses.
		cf := classifyClaudeFail("case", "", errors.New("rate limit exceeded; reset_at 2026-13-99T99:99:99Z"))
		if !cf.reset.present {
			t.Fatal("reset.present = false, want the value the run reported to be named")
		}
		if cf.reset.valid {
			t.Error("reset.valid = true, want a value time.Parse refused to stay invalid")
		}
		if cf.reset.value != "2026-13-99T99:99:99Z" {
			t.Errorf("reset.value = %q, want the token as reported", cf.reset.value)
		}
	})
	t.Run("not reported", func(t *testing.T) {
		cf := classifyClaudeFail("case", "", errors.New("rate limit exceeded"))
		if cf.reset.present {
			t.Errorf("reset = %+v, want nothing reported", cf.reset)
		}
	})
	t.Run("a non-rate-limit failure carries no reset", func(t *testing.T) {
		cf := classifyClaudeFail("case", "", errors.New("signal: killed"))
		if cf.reset.present {
			t.Errorf("reset = %+v, want none for a kill", cf.reset)
		}
	})
}

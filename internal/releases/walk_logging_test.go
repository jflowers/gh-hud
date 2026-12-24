package releases

// Logging the walk back (#859, task 2.3 of release-walkback-observability):
// between the hub's two bracket lines — start before NewPlan, done after
// (internal/hub/release.go) — walkBack says how the walk is going: one line
// per passed-over commit, with how far in it is, the commit, why its CI
// didn't pass, and the elapsed since the walk began. A whole walk costs at
// most MaxWalk + 2 lines (release-planning FR-002), so a long one reads as
// progress, not a hang. Each line's CI detail is untrusted text: sanitizeLog
// strips its control characters and truncates it to 120 runes, and it
// reaches the logger as a format argument, never the format string, so %s
// verbs that survive sanitization stay literal.

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// lintFailed is the check-runs page of every red commit in the logging
// fakes: one failed Lint run, which ciCheck — timingYML passes no
// ci_checks, so every run counts — blames as "check runs failed: Lint".
const lintFailed = `{"check_runs": [{"name": "Lint", "status": "completed", "conclusion": "failure"}]}`

// newWalkLoggingAPI builds the GitHub state a logging test walks: acme/tool
// on main, tagged v1.0.0 whose commit sits just below reds commits that all
// failed CI — runs is each red commit's check-runs page — so the walk logs
// one line per red commit and stops at the tag's, never CI-checking it.
// Every REST call costs 2ms — walkTimingAPI, the delay-injecting fake
// walk_timing_test.go measures with — so each walk line's [elapsed] bracket
// is strictly larger than the last.
func newWalkLoggingAPI(reds int, runs string) *walkTimingAPI {
	f := &walkTimingAPI{
		fakeAPI: &fakeAPI{resp: map[string]string{
			"repos/acme/tool":                                        `{"default_branch": "main"}`,
			"repos/acme/tool/commits/main":                           `{"sha": "` + timingSHA(0) + `", "parents": [{"sha": "` + timingSHA(1) + `"}]}`,
			"repos/acme/tool/git/matching-refs/tags/v":               `[{"ref": "refs/tags/v1.0.0"}]`,
			"repos/acme/tool/compare/v1.0.0..." + timingSHA(0):       fmt.Sprintf(`{"ahead_by": %d, "commits": []}`, reds),
			"repos/acme/tool/contents/.github/workflows":             `[{"name": "release.yml", "type": "file"}]`,
			"repos/acme/tool/contents/.github/workflows/release.yml": `{"content": "` + b64(timingYML) + `"}`,
			timingRunsList:                   `{"workflow_runs": []}`,
			"repos/acme/tool/commits/v1.0.0": `{"sha": "` + timingSHA(reds) + `", "parents": []}`,
		}},
		delay: 2 * time.Millisecond,
	}
	for i := 0; i < reds; i++ {
		f.resp["repos/acme/tool/commits/"+timingSHA(i)] = `{"sha": "` + timingSHA(i) + `", "parents": [{"sha": "` + timingSHA(i+1) + `"}]}`
		f.resp[runsPath(timingSHA(i))] = runs
	}
	return f
}

// logCapture renders each line a Logger receives and keeps it, so a test
// asserts on exactly what the walk emitted.
type logCapture struct {
	lines []string
}

// logf formats the line now and keeps it — what a real Logf sink does.
func (c *logCapture) logf(format string, args ...any) {
	c.lines = append(c.lines, fmt.Sprintf(format, args...))
}

// elapsedBracket reads a log line's trailing [elapsed] bracket: where its
// "[" sits, and the duration inside, parsed with time.ParseDuration. ok is
// false when the line carries no bracket, or the bracket isn't a duration.
func elapsedBracket(line string) (int, time.Duration, bool) {
	start := strings.LastIndexByte(line, '[')
	end := strings.LastIndexByte(line, ']')
	if start < 0 || end <= start {
		return 0, 0, false
	}
	elapsed, err := time.ParseDuration(line[start+1 : end])
	if err != nil {
		return 0, 0, false
	}
	return start, elapsed, true
}

// TestWalkLogging_FiveCommitRedWalkBoundedLines: five red commits, then the
// latest tag's, so the walk logs one line per red commit and stops at the
// tag's — five walk lines between the hub's two bracket lines, the
// MaxWalk + 2 shape release.go budgets a whole walk at (release-planning
// FR-002). The bracket lines here are this test's mirrors of
// internal/hub/release.go's — the real ones are pinned by
// internal/hub/release_test.go; these exist for the count — with the done
// line's elapsed wrapped in the same brackets so one parse covers every
// line after the first, each carrying an elapsed that never goes backwards
// (the 2ms every REST call costs makes the brackets strictly grow).
func TestWalkLogging_FiveCommitRedWalkBoundedLines(t *testing.T) {
	f := newWalkLoggingAPI(5, lintFailed)
	var l logCapture

	// ReleasePlan's brackets around NewPlan, mirrored from
	// internal/hub/release.go: the start line before, the done line after.
	start := time.Now()
	l.logf("release %s: planning, walking back from HEAD at most %d commits for a green one", "acme/tool", MaxWalk)
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool", Logger: l.logf})
	took := time.Since(start).Round(time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	// ReleasePlan branches on what the walk chose; this all-red walk can
	// choose nothing, so the mirror emits the no-green done line only.
	if p.SHA != "" {
		t.Fatalf("plan chose %.7s: an all-red fixture has no green commit", p.SHA)
	}
	l.logf("release %s: no green commit in [%s]", "acme/tool", took)

	if len(l.lines) != 7 {
		t.Fatalf("the walk logged %d lines, want 5 walk lines between the hub's 2 bracket lines (a whole walk is MaxWalk + 2):\n%s",
			len(l.lines), strings.Join(l.lines, "\n"))
	}
	var prev time.Duration
	for i := 1; i < len(l.lines); i++ { // lines 2..7: every line after the first
		_, elapsed, ok := elapsedBracket(l.lines[i])
		if !ok {
			t.Fatalf("line %d carries no parseable [elapsed] bracket: %q", i+1, l.lines[i])
		}
		if elapsed < prev {
			t.Errorf("line %d's elapsed %s went backwards from %s: %q", i+1, elapsed, prev, l.lines[i])
		}
		prev = elapsed
	}
}

// TestWalkLogging_SanitizesAndTruncates: one red commit whose CI detail
// carries everything a log line must survive — a newline, a carriage
// return, an ANSI color escape, %s verbs, and more runes than the 120
// sanitizeLog truncates to. The walk's one line must stay a single line
// with no control character in it, keep the verbs literal (the detail
// reaches the logger as a format argument; a verb read as a format would
// leave %!s(MISSING) artifacts), and keep its CI fragment within the bound.
func TestWalkLogging_SanitizesAndTruncates(t *testing.T) {
	name := "\x1b[31mLint\r\nfailed%s on %s " + strings.Repeat("x", 140)
	encoded, _ := json.Marshal(name) // a JSON string the fake can serve
	runs := `{"check_runs": [{"name": ` + string(encoded) + `, "status": "completed", "conclusion": "failure"}]}`
	f := newWalkLoggingAPI(1, runs)
	var l logCapture
	if _, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool", Logger: l.logf}); err != nil {
		t.Fatal(err)
	}
	if len(l.lines) != 1 {
		t.Fatalf("the walk logged %d lines, want the one walked commit's:\n%s", len(l.lines), strings.Join(l.lines, "\n"))
	}
	line := l.lines[0]

	for _, r := range line {
		if r < 0x20 || r == 0x7f {
			t.Errorf("the line carries control character %q: %q", r, line)
		}
	}
	if strings.ContainsAny(line, "\n\r") {
		t.Errorf("the line isn't a single line: %q", line)
	}
	if strings.Contains(line, "%!") {
		t.Errorf("the line carries fmt verb artifacts: %q", line)
	}

	// The CI fragment is what the line keeps of the detail: everything
	// between the walk's prefix and the trailing [elapsed] bracket.
	prefix := fmt.Sprintf("walk %d/%d: %s not green: ", 1, MaxWalk, shortSHA(timingSHA(0)))
	start, _, ok := elapsedBracket(line)
	if !ok || !strings.HasPrefix(line, prefix) || start < len(prefix)+1 {
		t.Fatalf("the walk line's bones changed: %q", line)
	}
	fragment := line[len(prefix) : start-1]
	if runes := len([]rune(fragment)); runes > 120 {
		t.Errorf("the CI fragment is %d runes, want at most the 120 sanitizeLog truncates to: %q", runes, fragment)
	}
}

// TestWalkLogging_RedactsTokens: the CI detail is untrusted text — a check
// run's name is whatever a workflow typed — so a walk line must never carry
// what a journal shouldn't hold: control characters, or a secret some
// workflow leaked into its name. This walk's one commit fails a check run
// named with everything hostile at once: an ANSI color escape and a newline,
// which sanitizeLog must turn into spaces (one line, no control character),
// and a fake token — ghp_ plus 36 characters, a classic GitHub PAT's shape,
// invented here, never a real one — planted past the 120 runes sanitizeLog
// keeps. The token stays out because the bound cuts the detail there
// (release-planning FR-002's "bounded and do not leak" scenario): whatever
// sits deeper than 120 runes never reaches the log.
func TestWalkLogging_RedactsTokens(t *testing.T) {
	token := "ghp_" + strings.Repeat("a", 36) // a classic PAT's shape, invented for this test
	// The token must sit past the 120-rune cut: ciCheck's detail carries its
	// short SHA plus ": check runs failed: " — 28 runes — before the name,
	// and the escape, "Lint", the newline, "failed: ", and 92 x's leave the
	// token 19 runes past the bound, the way a real secret sits buried deep
	// in a long failure message.
	name := "\x1b[31mLint\nfailed: " + strings.Repeat("x", 92) + " " + token
	encoded, _ := json.Marshal(name) // a JSON string the fake can serve
	runs := `{"check_runs": [{"name": ` + string(encoded) + `, "status": "completed", "conclusion": "failure"}]}`
	f := newWalkLoggingAPI(1, runs)
	var l logCapture
	if _, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool", Logger: l.logf}); err != nil {
		t.Fatal(err)
	}
	if len(l.lines) != 1 {
		t.Fatalf("the walk logged %d lines, want the one walked commit's:\n%s", len(l.lines), strings.Join(l.lines, "\n"))
	}
	line := l.lines[0]

	if strings.Contains(line, token) {
		t.Errorf("the line leaked the fake token: %q", line)
	}
	for _, r := range line {
		if r < 0x20 || r == 0x7f {
			t.Errorf("the line carries control character %q: %q", r, line)
		}
	}
	if strings.ContainsAny(line, "\n\r") {
		t.Errorf("the line isn't a single line: %q", line)
	}

	// The token's absence is the truncation working, not luck: the detail is
	// 179 runes, so the line keeps exactly the 120 sanitizeLog truncates to.
	prefix := fmt.Sprintf("walk %d/%d: %s not green: ", 1, MaxWalk, shortSHA(timingSHA(0)))
	start, _, ok := elapsedBracket(line)
	if !ok || !strings.HasPrefix(line, prefix) || start < len(prefix)+1 {
		t.Fatalf("the walk line's bones changed: %q", line)
	}
	if fragment := line[len(prefix) : start-1]; len([]rune(fragment)) != 120 {
		t.Errorf("the CI fragment is %d runes, want exactly the 120 sanitizeLog cuts a too-long detail to: %q",
			len([]rune(fragment)), fragment)
	}
}

// TestWalkLogging_NilLoggerWritesNothing: Logger nil — the zero
// PlanOptions — must plan the same walk the logged one plans, with the
// per-commit lines going nowhere: PlanOptions.logf's nil check is the one
// guard between walkBack's lines and a nil sink, so the walk neither
// panics nor behaves differently for having no logger.
func TestWalkLogging_NilLoggerWritesNothing(t *testing.T) {
	f := newWalkLoggingAPI(5, lintFailed)
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if err != nil {
		t.Fatal(err)
	}
	if p.SHA != "" {
		t.Fatalf("plan chose %.7s: an all-red fixture has no green commit", p.SHA)
	}
	if len(p.PassedOver) != 5 {
		t.Errorf("passed over %q, want the same five red commits the logged walk passes over", p.PassedOver)
	}
}

// TestWalkLogging_ThirtyCommitWalkNeverExceedsBudget: the worst walk — every
// commit red, nothing green to choose — still reads as bounded progress: at
// most MaxWalk + 2 lines per ReleasePlan call (release-planning FR-002), one
// per passed-over commit plus the hub's start and done brackets. The fixture
// carries five more red commits than MaxWalk, so the walk stops because it
// hit its cap, never because it ran out of chain; with the brackets
// simulated, the capture must land at exactly the budget — never over it.
func TestWalkLogging_ThirtyCommitWalkNeverExceedsBudget(t *testing.T) {
	f := newWalkLoggingAPI(MaxWalk+5, lintFailed)
	var l logCapture

	// ReleasePlan's brackets around NewPlan, mirrored from
	// internal/hub/release.go: the start line before, the done line after.
	start := time.Now()
	l.logf("release %s: planning, walking back from HEAD at most %d commits for a green one", "acme/tool", MaxWalk)
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool", Logger: l.logf})
	took := time.Since(start).Round(time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	// ReleasePlan branches on what the walk chose; this all-red walk can
	// choose nothing, so the mirror emits the no-green done line only.
	if p.SHA != "" {
		t.Fatalf("plan chose %.7s: an all-red fixture has no green commit", p.SHA)
	}
	l.logf("release %s: no green commit in [%s]", "acme/tool", took)

	// The walk the budget sizes: MaxWalk commits passed over, stopped at its
	// cap with nothing green.
	assertRedWalkGaveUp(t, p)

	if got := len(l.lines); got != MaxWalk+2 {
		t.Fatalf("a 30-red-commit walk with the hub's brackets logged %d lines, want exactly the MaxWalk + 2 = %d budget — 30 per-commit walk lines plus 2 brackets — never more:\n%s",
			got, MaxWalk+2, strings.Join(l.lines, "\n"))
	}
	for k := 1; k <= MaxWalk; k++ {
		if prefix := fmt.Sprintf("walk %d/%d: ", k, MaxWalk); !strings.HasPrefix(l.lines[k], prefix) {
			t.Errorf("line %d = %q, want walked commit %d's line (prefix %q)", k+1, l.lines[k], k, prefix)
		}
	}
}

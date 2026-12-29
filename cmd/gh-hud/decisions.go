package main

// gh-hud decisions: the durable decision log the hub keeps (specs/258),
// read from a shell — every case the hub's supervisor settled, newest
// first inside the 180-day window, filtered by repo, case, time, settler
// and outcome (contracts/cli.md, FR-011). Reads ride the hub's
// ListDecisions RPC, so whichever hub is reached — the owner's or a
// follower's — answers from its own state dir; the command never touches
// decisions-log.jsonl itself.

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/dispatch"
)

// decisionsUsage is the command's help, with the flags printed under it
// (fs.PrintDefaults) the way every subcommand's usage goes out.
const decisionsUsage = `usage: gh-hud decisions [flags]

Every decision the hub settled — approved or rejected by you, applied by a
rule or the council, or overridden with a different choice — as the durable
log keeps it (specs/258): newest first, entries older than 180 days never
returned.

-since and -until bound decided_at inclusively. A duration counts back from
now — 7d, 24h, 1h30m — anything else is the moment itself: an RFC3339 time
(2026-01-02T09:30:00Z) or a bare date (2026-01-02, that day's UTC
midnight). Unset, since is 180d ago and until is now.

-json prints the page as {"entries": …, "total": …, "warnings": …}; the
text output prints one block per entry. Either way the read goes through
the hub — a follower serves its own log, an owner its own.

flags:
`

// The page bounds contracts/cli.md fixes for this command's flags — the
// same 1..1000 with a default of 100 the hub's Filter holds
// (defaultListLimit and maxListLimit, unexported there). Restated here so
// a bad value fails before the dial, the way every ctl command checks its
// arguments.
const (
	decisionsDefaultLimit = 100
	decisionsMaxLimit     = 1000
)

// decidedAtDisplay is how the text output stamps a settlement: local date
// and minute, what a person scanning a history reads. The JSON output
// keeps the entry's full RFC3339Nano UTC moment.
const decidedAtDisplay = "2006-01-02 15:04"

// decisionsView is the page both readers of the log answer with —
// gh-hud decisions --json and the hud_decisions MCP tool (contracts/
// cli.md, contracts/mcp.md) — under the names the log's own lines carry,
// the shape quickstart.md's jq examples read (.entries[0]) and the hub
// RPC's response mirrors: the matched entries, how many matched before
// the page was carved, and the corrupt-line warnings the hub's read
// skipped over (FR-015).
type decisionsView struct {
	Entries  []dispatch.DecisionLogEntry `json:"entries"`
	Total    int                         `json:"total"`
	Warnings []string                    `json:"warnings"`
}

// decisionsEnvelope is the page as both readers answer it: entries
// newest first, the total as it stood before the page was carved, and
// the warnings the hub's read raised — an empty page answering [] for
// entries and warnings, never null, so "entries" is always an array:
// the shape quickstart.md's {"entries":[]} promises on an empty log,
// and the answer hud_decisions gives a filter that matches nothing
// (US3 AC4).
func decisionsEnvelope(page dispatch.DecisionLogPage) decisionsView {
	entries := page.Entries
	if entries == nil {
		entries = []dispatch.DecisionLogEntry{}
	}
	warnings := page.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	return decisionsView{Entries: entries, Total: page.Total, Warnings: warnings}
}

// runDecisions runs gh-hud decisions: parse the filter, check it against
// the bounds before the dial, ask the hub for the page, print it. Exit
// codes follow the house pattern: 0 for a page (an empty one included),
// 1 for a hub that can't be reached or read, 2 for flags the bounds
// refuse — checked before the dial, so a typo never waits on a hub.
func runDecisions(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("decisions", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "only entries from this owner/name")
	caseID := fs.String("case-id", "", "only this case id, kind|repo|check")
	since := fs.String("since", "", "inclusive lower bound on decided_at: a duration back from now (7d, 24h) or an RFC3339 time or bare date (2026-01-02); default 180d ago")
	until := fs.String("until", "", "inclusive upper bound on decided_at, same forms as -since; default now")
	settledBy := fs.String("settled-by", "", "only entries settled by one of owner, council, rule")
	outcome := fs.String("outcome", "", "only entries whose outcome is unknown or check_passed")
	limit := fs.Int("limit", decisionsDefaultLimit, "how many entries one page carries, 1..1000")
	offset := fs.Int("offset", 0, "how many matched entries the page skips first")
	asJSON := fs.Bool("json", false, "print the page as JSON: {entries, total, warnings}")
	// -plain is in the contract for scripts to pass. Today's text output
	// carries no colors, so there is nothing to suppress yet; registered
	// unbound rather than wired to a flag that does nothing.
	fs.Bool("plain", false, "suppress colors (the text output carries none today)")
	hf := addHubFlags(fs)
	fs.Usage = func() {
		fmt.Fprint(stderr, decisionsUsage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fs.Usage()
		return 2
	}
	usage := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "gh-hud decisions: %s\n", fmt.Sprintf(format, a...))
		return 2
	}
	// Check the arguments against the bounds before the dial. The hub's
	// Filter.validate stays the gate for what this command misses — these
	// checks just fail fast, without a hub in the loop.
	if err := checkDecisionsBounds(*limit, *offset, *settledBy, *outcome); err != nil {
		return usage("%v", err)
	}
	sinceAt, untilAt, err := parseDecisionsWindow(*since, *until, time.Now())
	if err != nil {
		return usage("%v", err)
	}
	c, err := dialHub(hf)
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud decisions: %v\n", err)
		return 1
	}
	ctx, cancel := shortContext()
	defer cancel()
	page, err := c.ListDecisions(ctx, dispatch.Filter{
		Repo:      strings.TrimSpace(*repo),
		CaseID:    strings.TrimSpace(*caseID),
		Since:     sinceAt,
		Until:     untilAt,
		SettledBy: *settledBy,
		Outcome:   *outcome,
		Limit:     *limit,
		Offset:    *offset,
	})
	if err != nil {
		fmt.Fprintf(stderr, "gh-hud decisions: %v\n", err)
		return 1
	}
	if *asJSON {
		return printDecisionsJSON(stdout, stderr, page)
	}
	for _, warn := range page.Warnings {
		fmt.Fprintln(stderr, warn)
	}
	if len(page.Entries) == 0 {
		fmt.Fprintln(stderr, "no decisions matched")
		return 0
	}
	printDecisions(stdout, page.Entries)
	return 0
}

// checkDecisionsBounds checks the page bounds contracts/cli.md fixes for
// this command's flags — limit inside 1..decisionsMaxLimit, offset from 0,
// settled-by and outcome one of the log's own terms — so a bad value
// fails before the dial, the way every ctl command checks its arguments.
// The hub's Filter.validate stays the gate for what this misses; a miss
// here is the command's exit 2, never a hub round trip.
func checkDecisionsBounds(limit, offset int, settledBy, outcome string) error {
	if limit < 1 || limit > decisionsMaxLimit {
		return fmt.Errorf("-limit %d is outside 1..%d", limit, decisionsMaxLimit)
	}
	if offset < 0 {
		return fmt.Errorf("-offset %d is negative", offset)
	}
	switch settledBy {
	case "", dispatch.SettledByOwner, dispatch.SettledByCouncil, dispatch.SettledByRule:
	default:
		return fmt.Errorf("-settled-by %s is not %s, %s or %s", settledBy,
			dispatch.SettledByOwner, dispatch.SettledByCouncil, dispatch.SettledByRule)
	}
	switch outcome {
	case "", dispatch.OutcomeUnknown, dispatch.OutcomeCheckPassed:
	default:
		return fmt.Errorf("-outcome %s is not %s or %s", outcome, dispatch.OutcomeUnknown, dispatch.OutcomeCheckPassed)
	}
	return nil
}

// parseDecisionsWindow parses -since and -until against the one now, so
// both bounds name moments from the same clock. Each value holds to
// parseDecisionBound's forms (FR-009), the defaults resolved hub-side.
func parseDecisionsWindow(since, until string, now time.Time) (*time.Time, *time.Time, error) {
	sinceAt, err := parseDecisionBound("-since", since, now)
	if err != nil {
		return nil, nil, err
	}
	untilAt, err := parseDecisionBound("-until", until, now)
	if err != nil {
		return nil, nil, err
	}
	return sinceAt, untilAt, nil
}

// The bounds parseDecisionBound holds a value to: short enough that a
// hostile value cannot ride a usage line, and a day count small enough
// that the instant it names is always a real moment — 999999999999d
// overflows time.Duration into a future date, the one direction -since
// must never point.
const (
	maxDecisionBoundValue = 64
	maxDecisionBoundDays  = 36500
)

// parseDecisionBound turns a -since/-until value into the instant it names,
// measured against now. Empty names nothing — nil — leaving that side to
// the hub's window default: 180d ago for since, now for until (FR-009,
// resolved hub-side so one definition governs every reader). A duration
// counts back from now: "7d" is seven days ago — the form contracts/cli.md
// uses and time.ParseDuration doesn't take, so whole days are unwrapped
// here — and "24h" or "1h30m" parse as Go durations. Anything else is the
// moment itself: an RFC3339 stamp (2026-01-02T09:30:00Z) or a bare date
// (2026-01-02), which is that day's UTC midnight — decided_at is stored
// UTC, so a bare date and the entries it names agree. A value is bounded
// before any of that: at most maxDecisionBoundValue characters, days at
// most maxDecisionBoundDays, no negative duration — and every miss is
// dispatch.ErrBadFilter, the error the hub's filter misses map to a
// usage line, with the value echoed the way a case id is — AuditEcho,
// quoted and cut — so a hostile value cannot smuggle a newline into an
// error a log line carries.
func parseDecisionBound(name, value string, now time.Time) (*time.Time, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	if len(value) > maxDecisionBoundValue {
		return nil, fmt.Errorf("%w: %s %s: the value is %d characters, want at most %d",
			dispatch.ErrBadFilter, name, dispatch.AuditEcho(value), len(value), maxDecisionBoundValue)
	}
	if days, ok := strings.CutSuffix(value, "d"); ok {
		n, err := strconv.Atoi(days)
		if err != nil || n < 0 || n > maxDecisionBoundDays {
			return nil, fmt.Errorf("%w: %s %s: want a whole number of days between 0 and %d, like 7d",
				dispatch.ErrBadFilter, name, dispatch.AuditEcho(value), maxDecisionBoundDays)
		}
		at := now.Add(-time.Duration(n) * 24 * time.Hour)
		return &at, nil
	}
	if d, err := time.ParseDuration(value); err == nil {
		if d < 0 {
			return nil, fmt.Errorf("%w: %s %s: a duration counts back from now, so it cannot be negative",
				dispatch.ErrBadFilter, name, dispatch.AuditEcho(value))
		}
		at := now.Add(-d)
		return &at, nil
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02"} {
		if at, err := time.Parse(layout, value); err == nil {
			return &at, nil
		}
	}
	return nil, fmt.Errorf("%w: %s %s: want a duration like 7d or 24h, an RFC3339 time, or a date like 2026-01-01",
		dispatch.ErrBadFilter, name, dispatch.AuditEcho(value))
}

// printDecisionsJSON writes the page as the envelope decisionsEnvelope
// builds, indented for a person to read. Warnings ride in the envelope
// here, not stderr: stdout is the machine-readable stream and stays
// valid JSON on its own.
func printDecisionsJSON(stdout, stderr io.Writer, page dispatch.DecisionLogPage) int {
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(decisionsEnvelope(page)); err != nil {
		fmt.Fprintf(stderr, "gh-hud decisions: %v\n", err)
		return 1
	}
	return 0
}

// printDecisions writes the text page, one block per entry newest first —
// the shape contracts/cli.md's Output section fixes: a header line, the
// case's facts, then the brief, the proposal and the outcome indented
// under it, a blank line between entries. The entry's text is what the
// log stored — already clipped to its storage bound and sanitized
// (FR-010) — so it is printed as kept, never clipped again.
func printDecisions(w io.Writer, entries []dispatch.DecisionLogEntry) {
	for i, e := range entries {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "%s %s %s/%s %s [%s]\n",
			e.DecidedAt.Local().Format(decidedAtDisplay), e.CaseID,
			e.SettledBy, e.Settlement, appliedText(e.Applied), outcomeTerm(e.Outcome))
		fmt.Fprintf(w, "%s\n", factsText(e))
		if e.Brief != "" {
			fmt.Fprintf(w, "  brief: %s\n", e.Brief)
		}
		if e.Proposal != nil {
			fmt.Fprintln(w, proposalText(e.Proposal))
		}
		observed := ""
		if e.ObservedAt != nil {
			observed = " " + e.ObservedAt.Local().Format(decidedAtDisplay)
		}
		fmt.Fprintf(w, "  outcome: %s%s\n", outcomeTerm(e.Outcome), observed)
	}
}

// factsText is a block's second line: the case's identity and the facts as
// the entry froze them (FR-002). PRs, base_oid and stamp appear only when
// the entry carries them, so the line reads clean for a case that never
// had them — the contract's own example is one.
func factsText(e dispatch.DecisionLogEntry) string {
	parts := []string{"repo=" + e.Repo, "check=" + e.Check}
	if len(e.Facts.PRs) > 0 {
		prs := make([]string, len(e.Facts.PRs))
		for i, pr := range e.Facts.PRs {
			prs[i] = strconv.Itoa(pr)
		}
		parts = append(parts, "prs="+strings.Join(prs, ","))
	}
	parts = append(parts, "on_base="+strconv.FormatBool(e.Facts.OnBase))
	if e.Facts.BaseOID != "" {
		parts = append(parts, "base_oid="+e.Facts.BaseOID)
	}
	if e.Facts.Stamp != "" {
		parts = append(parts, "stamp="+e.Facts.Stamp)
	}
	return strings.Join(parts, " ")
}

// proposalText is a block's proposal line: the proposal as the entry froze
// it (FR-003) — its summary, the options it offered, and the actions an
// escalate added, each named by its kind. The label is display chrome; the
// kind is what the log guarantees.
func proposalText(p *dispatch.ProposalSnapshot) string {
	var b strings.Builder
	b.WriteString("  proposal: ")
	b.WriteString(p.Summary)
	if len(p.Options) > 0 {
		b.WriteString(" options=[" + strings.Join(p.Options, " ") + "]")
	}
	if len(p.Actions) > 0 {
		kinds := make([]string, len(p.Actions))
		for i, a := range p.Actions {
			kinds[i] = string(a.Kind)
		}
		b.WriteString(" actions=[" + strings.Join(kinds, " ") + "]")
	}
	return b.String()
}

// appliedText is what a block's header names as the decision — its kind,
// with the fix PR a link_fix named — or the contract's "no decision" when
// nothing was applied: a rejected proposal's explicit record (FR-005).
func appliedText(a *dispatch.Decision) string {
	if a == nil {
		return "no decision"
	}
	s := string(a.Kind)
	if a.FixPR > 0 {
		s += "#" + strconv.Itoa(a.FixPR)
	}
	return s
}

// outcomeTerm is the outcome as the log's terms carry it. Absent and
// unknown mean the same never-guessed state (FR-008), so an entry with no
// outcome reads as unknown — never a fabricated one.
func outcomeTerm(outcome string) string {
	if outcome == "" {
		return dispatch.OutcomeUnknown
	}
	return outcome
}

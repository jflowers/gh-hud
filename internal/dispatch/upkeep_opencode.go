package dispatch

// Trimming each machine's opencode database. opencode keeps every session
// in one SQLite file per machine (~/.local/share/opencode/opencode.db),
// and nothing ever removed one: on 2026-12-04 lap1's had grown to 5.9 GB
// (1,627 sessions; 4.4 GB of it the event log that records each session's
// updates). Commands that read it stalled while it was busy: an
// `opencode session list` in a dispatch's checkout ran past the dispatch's
// two minutes, and no candidate placement for unbound-force/eval-infra#11
// was tried.
//
// Now each machine's upkeep sweep (the hub's and every worker's), at most
// once per opencodeTrimEvery and with [upkeep] keep_sessions > 0, deletes
// the sessions last updated more than keep_sessions days ago, oldest
// first, at most opencodeTrimMax per run. A run that leaves more due
// (a backlog: the hub's held 11,000 on 2026-12-06, 55 days at one run a
// day) makes the next one due after opencodeTrimBacklogEvery instead, so
// the backlog clears within a day, a batch at a time. It deletes through
// `opencode session delete`, which also removes the session's children,
// messages, parts and events, rather than through SQL, so opencode's own
// rules for what a session owns hold. It leaves alone the sessions in a
// checkout with a live run or herdr agent (or a dispatch in preflight),
// and a live run's own session. It holds the machine's one upkeep slot.
// mode "report" counts what it would delete and deletes nothing.
//
// The file doesn't shrink: SQLite reuses the freed pages, so it stops
// growing. A VACUUM would need the database to itself for minutes, which
// a running agent can't spare.
//
// The outcome is recorded as the machine's last upkeep of opencodeDBKey
// (upkeep.json).

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

const (
	// opencodeTrimEvery is how often a machine's opencode database is
	// trimmed.
	opencodeTrimEvery = 24 * time.Hour
	// opencodeTrimMax caps the sessions one trim deletes: each delete
	// starts opencode (about 1.5 s), so a machine's first trim works
	// through its backlog in batches instead of holding the machine's
	// upkeep slot for an hour.
	opencodeTrimMax = 200
	// opencodeTrimBacklogEvery is how soon the next trim is due when the
	// last one left sessions due: 200 every 15 minutes or so, plus the
	// sweep's own wait, clears 10,000 in about a day.
	opencodeTrimBacklogEvery = 15 * time.Minute
	// opencodeTrimTimeout bounds one machine's trim.
	opencodeTrimTimeout = 15 * time.Minute
	// opencodeDBKey is the upkeep key (the "dir") a machine's trim is
	// recorded and slotted under. It is no checkout's dir.
	opencodeDBKey = "opencode.db"
)

// opencodeTrimScript deletes (with report set, counts) the sessions of
// the opencode database last updated before cutoff (Unix ms), oldest
// first, at most limit, but none in the dirs of busy and none whose id is
// in keep. Top-level sessions only, and children whose parent is gone:
// deleting a parent deletes its children. It prints:
//
//	OC old <n>                sessions due, before the limit
//	OC did <what>             a change it made (would make)
//	OC left <id> <why>        a session it couldn't delete
//	OC err <msg>              nothing ran
func opencodeTrimScript(cutoff int64, limit int, busy, keep []string, report bool) string {
	dry := "0"
	if report {
		dry = "1"
	}
	where := "time_updated < " + strconv.FormatInt(cutoff, 10) +
		" AND (parent_id IS NULL OR parent_id NOT IN (SELECT id FROM session))"
	if len(busy) > 0 {
		where += " AND directory NOT IN (" + sqlList(busy) + ")"
	}
	if len(keep) > 0 {
		where += " AND id NOT IN (" + sqlList(keep) + ")"
	}
	count := "SELECT count(*) FROM session WHERE " + where
	list := "SELECT id FROM session WHERE " + where + " ORDER BY time_updated LIMIT " + strconv.Itoa(limit)
	return `cd || exit 1
oc=$(command -v opencode 2>/dev/null)
[ -n "$oc" ] || oc=$(mise which opencode 2>/dev/null)
[ -n "$oc" ] || { echo 'OC err no opencode on PATH'; exit 0; }
dry=` + dry + `
first() { tr -d '\033' | sed -e 's/\[[0-9;]*m//g' -e '/^[[:space:]]*$/d' | head -n 1; }
q() { r=$("$oc" db --pure --format tsv "$1" 2>&1) || { printf 'OC err %s\n' "$(printf '%s\n' "$r" | first)"; exit 0; }; printf '%s\n' "$r" | sed 1d; }
old=$(q ` + shellQuote(count) + `)
case $old in 'OC err '*) printf '%s\n' "$old"; exit 0 ;; ''|*[!0-9]*) printf 'OC err unexpected count: %s\n' "$(printf '%s\n' "$old" | first)"; exit 0 ;; esac
printf 'OC old\t%s\n' "$old"
[ "$old" -gt 0 ] || exit 0
max=` + strconv.Itoa(limit) + `
if [ "$dry" = 1 ]; then printf 'OC did delete %s session(s)\n' "$(( old < max ? old : max ))"; exit 0; fi
ids=$(q ` + shellQuote(list) + `)
case $ids in 'OC err '*) printf '%s\n' "$ids"; exit 0 ;; esac
n=0
for id in $ids; do
  case $id in ses_*) ;; *) printf 'OC err unexpected session id: %s\n' "$id"; exit 0 ;; esac
  if out=$("$oc" session delete --pure "$id" 2>&1); then n=$((n + 1))
  else printf 'OC left\t%s\t%s\n' "$id" "$(printf '%s\n' "$out" | first)"; fi
done
printf 'OC did delete %s session(s)\n' "$n"
`
}

// sqlList is vals as a SQL list of string literals.
func sqlList(vals []string) string {
	quoted := make([]string, len(vals))
	for i, v := range vals {
		quoted[i] = "'" + strings.ReplaceAll(v, "'", "''") + "'"
	}
	return strings.Join(quoted, ", ")
}

// parseOpencodeTrim reads opencodeTrimScript's output into an upkeep
// result and the number of sessions that were due.
func parseOpencodeTrim(out string, report bool) (UpkeepResult, int) {
	u := UpkeepResult{Report: report}
	old := 0
	for _, line := range nonEmptyLines(out) {
		rest, ok := strings.CutPrefix(line, "OC ")
		if !ok {
			continue
		}
		f := strings.Split(rest, "\t")
		switch {
		case strings.HasPrefix(rest, "err "):
			u.Err = strings.TrimPrefix(rest, "err ")
		case strings.HasPrefix(rest, "did "):
			u.Did = append(u.Did, strings.TrimPrefix(rest, "did "))
		case f[0] == "left" && len(f) == 3:
			u.Left = append(u.Left, f[1]+": "+f[2])
		case f[0] == "old" && len(f) == 2:
			old, _ = strconv.Atoi(f[1])
		}
	}
	return u, old
}

// trimOpencode deletes m's opencode sessions older than keep_sessions
// (opencodeTrimScript) and records the outcome as m's last upkeep of
// opencodeDBKey. It runs with upkeep not off, keep_sessions set and the
// machine's slot free (an error wrapping errUpkeepSkipped otherwise).
func (d *Dispatcher) trimOpencode(ctx context.Context, m Machine) (UpkeepResult, error) {
	o := d.o()
	if o.Upkeep == config.UpkeepOff {
		return UpkeepResult{}, fmt.Errorf("%w: upkeep is off", errUpkeepSkipped)
	}
	if o.KeepSessions <= 0 {
		return UpkeepResult{}, fmt.Errorf("%w: keep_sessions is off", errUpkeepSkipped)
	}
	key := m.key()
	if err := d.takeUpkeepSlot(key, opencodeDBKey); err != nil {
		return UpkeepResult{}, fmt.Errorf("%w: %w", errUpkeepSkipped, err)
	}
	defer d.releaseUpkeepSlot(key, opencodeDBKey)
	report := o.Upkeep != config.UpkeepAuto
	now := time.Now()
	cutoff := now.Add(-o.KeepSessions).UnixMilli()
	out, err := m.shell(ctx, opencodeTrimScript(cutoff, opencodeTrimMax, d.busyDirs(ctx, m, opencodeDBKey), d.liveSessions(key), report))
	u, old := parseOpencodeTrim(out, report)
	u.At = now
	if err != nil && u.Err == "" {
		u.Err = err.Error()
	}
	if !report && u.Err == "" && old > opencodeTrimMax {
		u.Backlog = old - opencodeTrimMax
	}
	d.recordUpkeep(key, opencodeDBKey, u)
	if u.Err != "" {
		return u, errors.New(u.Err)
	}
	return u, nil
}

// liveSessions are the opencode sessions of m's runs that haven't
// finished.
func (d *Dispatcher) liveSessions(machine string) []string {
	var out []string
	for _, r := range d.snapshot() {
		if r.Machine == machine && r.SessionID != "" && r.ExitCode == nil && r.FinishedAt == nil {
			out = append(out, r.SessionID)
		}
	}
	return out
}

// opencodeTrimDue reports whether m's opencode database is due a trim:
// keep_sessions is on and the last trim is older than opencodeTrimEvery,
// or than opencodeTrimBacklogEvery when it left a backlog.
func (d *Dispatcher) opencodeTrimDue(m Machine, now time.Time) bool {
	if d.o().KeepSessions <= 0 {
		return false
	}
	u, ok := d.lastUpkeeps()[deweyBaseKey(m.key(), opencodeDBKey)]
	if !ok {
		return true
	}
	every := opencodeTrimEvery
	if u.Backlog > 0 {
		every = opencodeTrimBacklogEvery
	}
	return now.Sub(u.At) >= every
}

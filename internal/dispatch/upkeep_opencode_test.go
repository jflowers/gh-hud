package dispatch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/config"
)

// fakeOpencode puts an opencode on PATH that logs each call to calls,
// answers `db` with count (for a count query) or ids (for a list query),
// and fails `session delete` for the id fail. dbErr, when set, makes `db`
// fail with it, colored as opencode colors errors.
func fakeOpencode(t *testing.T, count string, ids []string, fail, dbErr string) (calls string) {
	t.Helper()
	bin := t.TempDir()
	calls = filepath.Join(t.TempDir(), "calls")
	script := `#!/bin/sh
printf '%s\n' "$*" >>` + shellQuote(calls) + `
case "$1 $2" in
"db --pure")
  if [ -n ` + shellQuote(dbErr) + ` ]; then printf '\033[91m\033[1mError: \033[0m%s\n' ` + shellQuote(dbErr) + ` >&2; exit 1; fi
  case "$5" in
  "SELECT count"*) printf 'count(*)\n%s\n' ` + shellQuote(count) + ` ;;
  *) printf 'id\n'; printf '%s\n' ` + strings.Join(quoteAll(ids), " ") + ` ;;
  esac ;;
"session delete")
  [ "$4" = ` + shellQuote(fail) + ` ] && { echo "Session not found: $4" >&2; exit 1; }
  echo "Session $4 deleted" ;;
*) echo "unexpected: $*" >&2; exit 2 ;;
esac
`
	writeFile(t, filepath.Join(bin, "opencode"), script)
	if err := os.Chmod(filepath.Join(bin, "opencode"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", t.TempDir())
	return calls
}

func quoteAll(vals []string) []string {
	out := make([]string, len(vals))
	for i, v := range vals {
		out[i] = shellQuote(v)
	}
	return out
}

func readCalls(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return nonEmptyLines(string(data))
}

func opencodeTrimTest(t *testing.T, mode string, keep time.Duration) *Dispatcher {
	t.Helper()
	d := newTestDispatcher(t, "refuse")
	d.opts.Upkeep = mode
	d.opts.KeepSessions = keep
	return d
}

func TestTrimOpencodeAuto(t *testing.T) {
	calls := fakeOpencode(t, "3", []string{"ses_a", "ses_b", "ses_c"}, "ses_b", "")
	d := opencodeTrimTest(t, config.UpkeepAuto, 14*24*time.Hour)
	busy := t.TempDir()
	// A herdr agent's checkout is left alone too.
	agentDir := t.TempDir()
	d.busyAgents = func(context.Context, Machine) ([]herdrAgent, map[string]string, error) {
		return []herdrAgent{{Name: "opencode", Cwd: agentDir}}, nil, nil
	}
	d.records = []Record{
		// A live run: its checkout and its session are left alone.
		{Task: TaskReview, Ref: "acme/app#1", Dir: busy, Runner: "local", PID: os.Getpid(), SessionID: "ses_live", StartedAt: time.Now()},
		// A finished run's session is fair game.
		{Task: TaskReview, Ref: "acme/app#2", Dir: t.TempDir(), Runner: "local", SessionID: "ses_done", ExitCode: new(int)},
	}

	start := time.Now()
	u, err := d.trimOpencode(context.Background(), d.localMachine())
	if err != nil {
		t.Fatalf("trimOpencode: %v", err)
	}
	if u.Report {
		t.Error("auto mode recorded a report")
	}
	if len(u.Did) != 1 || u.Did[0] != "delete 2 session(s)" {
		t.Errorf("did = %q, want [delete 2 session(s)]", u.Did)
	}
	if len(u.Left) != 1 || u.Left[0] != "ses_b: Session not found: ses_b" {
		t.Errorf("left = %q, want ses_b with its error", u.Left)
	}

	got := readCalls(t, calls)
	if len(got) != 5 {
		t.Fatalf("calls = %q, want a count, a list and three deletes", got)
	}
	for _, q := range got[:2] {
		if !strings.Contains(q, "directory NOT IN ('"+busy+"', '"+agentDir+"')") {
			t.Errorf("query %q doesn't leave the busy checkouts alone", q)
		}
		if !strings.Contains(q, "id NOT IN ('ses_live')") || strings.Contains(q, "ses_done") {
			t.Errorf("query %q: want only the live run's session kept", q)
		}
		if !strings.Contains(q, "parent_id IS NULL") {
			t.Errorf("query %q deletes child sessions directly", q)
		}
	}
	// The cutoff is keep_sessions before the trim.
	want := start.Add(-14 * 24 * time.Hour).UnixMilli()
	_, rest, _ := strings.Cut(got[1], "time_updated < ")
	cut, _, _ := strings.Cut(rest, " ")
	if n := mustAtoi64(t, cut); n < want-5000 || n > want+5000 {
		t.Errorf("cutoff = %d, want about %d", n, want)
	}
	if !strings.Contains(got[1], "ORDER BY time_updated LIMIT 200") {
		t.Errorf("list query %q: want oldest first, capped", got[1])
	}
	for i, id := range []string{"ses_a", "ses_b", "ses_c"} {
		if got[2+i] != "session delete --pure "+id {
			t.Errorf("call %d = %q, want a delete of %s", 2+i, got[2+i], id)
		}
	}

	// Recorded, and not due again for a day.
	if rec, ok := d.lastUpkeeps()[deweyBaseKey("", opencodeDBKey)]; !ok || len(rec.Did) != 1 {
		t.Errorf("last upkeep = %+v, %v; want the trim recorded", rec, ok)
	}
	if d.opencodeTrimDue(d.localMachine(), time.Now()) {
		t.Error("due again right after a trim")
	}
	if !d.opencodeTrimDue(d.localMachine(), time.Now().Add(opencodeTrimEvery)) {
		t.Error("not due a day later")
	}
}

func TestTrimOpencodeReport(t *testing.T) {
	calls := fakeOpencode(t, "350", nil, "", "")
	d := opencodeTrimTest(t, config.UpkeepReport, 14*24*time.Hour)
	u, err := d.trimOpencode(context.Background(), d.localMachine())
	if err != nil {
		t.Fatalf("trimOpencode: %v", err)
	}
	if !u.Report || len(u.Did) != 1 || u.Did[0] != "delete 200 session(s)" || u.Backlog != 0 {
		t.Errorf("result = %+v, want a report of 200 (the cap)", u)
	}
	got := readCalls(t, calls)
	if len(got) != 1 || !strings.Contains(got[0], "SELECT count(*)") {
		t.Errorf("calls = %q, want only the count", got)
	}
}

// A trim that leaves sessions due past its cap records the backlog, and
// the next one is due after opencodeTrimBacklogEvery instead of a day.
func TestTrimOpencodeBacklog(t *testing.T) {
	fakeOpencode(t, "350", []string{"ses_a", "ses_b"}, "", "")
	d := opencodeTrimTest(t, config.UpkeepAuto, 14*24*time.Hour)
	u, err := d.trimOpencode(context.Background(), d.localMachine())
	if err != nil {
		t.Fatalf("trimOpencode: %v", err)
	}
	if u.Backlog != 150 {
		t.Errorf("backlog = %d, want 150 (350 due, 200 a run)", u.Backlog)
	}
	if got := u.String(); !strings.Contains(got, "150 more due") {
		t.Errorf("String = %q, want the backlog", got)
	}
	m := d.localMachine()
	if d.opencodeTrimDue(m, time.Now()) {
		t.Error("due again right after a trim")
	}
	if !d.opencodeTrimDue(m, time.Now().Add(opencodeTrimBacklogEvery)) {
		t.Error("not due opencodeTrimBacklogEvery after a trim that left a backlog")
	}

	// The last batch leaves none: back to once a day.
	fakeOpencode(t, "150", []string{"ses_c"}, "", "")
	if u, err = d.trimOpencode(context.Background(), m); err != nil || u.Backlog != 0 {
		t.Fatalf("last batch = %+v, %v; want no backlog", u, err)
	}
	if d.opencodeTrimDue(m, time.Now().Add(opencodeTrimBacklogEvery)) {
		t.Error("due soon after a trim that cleared the backlog")
	}
}

func TestTrimOpencodeNothingDue(t *testing.T) {
	calls := fakeOpencode(t, "0", nil, "", "")
	d := opencodeTrimTest(t, config.UpkeepAuto, 14*24*time.Hour)
	u, err := d.trimOpencode(context.Background(), d.localMachine())
	if err != nil || len(u.Did) != 0 || len(u.Left) != 0 {
		t.Errorf("result = %+v, %v; want nothing done", u, err)
	}
	if got := readCalls(t, calls); len(got) != 1 {
		t.Errorf("calls = %q, want only the count", got)
	}
}

func TestTrimOpencodeDBError(t *testing.T) {
	fakeOpencode(t, "", nil, "", "database is locked")
	d := opencodeTrimTest(t, config.UpkeepAuto, 14*24*time.Hour)
	u, err := d.trimOpencode(context.Background(), d.localMachine())
	if err == nil || u.Err != "Error: database is locked" {
		t.Errorf("err = %v, result err = %q; want opencode's error without its colors", err, u.Err)
	}
	if rec, ok := d.lastUpkeeps()[deweyBaseKey("", opencodeDBKey)]; !ok || !rec.Failed() {
		t.Errorf("last upkeep = %+v, %v; want the failure recorded", rec, ok)
	}
}

func TestTrimOpencodeNoOpencode(t *testing.T) {
	// The system's tools only: no opencode, and no mise to find one.
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("HOME", t.TempDir())
	for _, dir := range []string{"/usr/bin", "/bin"} {
		for _, tool := range []string{"opencode", "mise"} {
			if _, err := os.Stat(filepath.Join(dir, tool)); err == nil {
				t.Skipf("%s/%s exists", dir, tool)
			}
		}
	}
	d := opencodeTrimTest(t, config.UpkeepAuto, 14*24*time.Hour)
	if _, err := d.trimOpencode(context.Background(), d.localMachine()); err == nil || !strings.Contains(err.Error(), "no opencode") {
		t.Errorf("err = %v, want no opencode on PATH", err)
	}
}

func TestTrimOpencodeSkipped(t *testing.T) {
	calls := fakeOpencode(t, "3", nil, "", "")
	for _, tc := range []struct {
		name string
		mode string
		keep time.Duration
	}{
		{"keep_sessions off", config.UpkeepAuto, 0},
		{"upkeep off", config.UpkeepOff, 14 * 24 * time.Hour},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := opencodeTrimTest(t, tc.mode, tc.keep)
			if _, err := d.trimOpencode(context.Background(), d.localMachine()); !errors.Is(err, errUpkeepSkipped) {
				t.Errorf("err = %v, want skipped", err)
			}
			if tc.keep == 0 && d.opencodeTrimDue(d.localMachine(), time.Now()) {
				t.Error("due with keep_sessions off")
			}
		})
	}
	if got := readCalls(t, calls); len(got) != 0 {
		t.Errorf("calls = %q, want none", got)
	}
}

func TestSQLList(t *testing.T) {
	if got := sqlList([]string{"/a", "/it's"}); got != "'/a', '/it''s'" {
		t.Errorf("sqlList = %s", got)
	}
}

func mustAtoi64(t *testing.T, s string) int64 {
	t.Helper()
	var n int64
	for _, c := range s {
		if c < '0' || c > '9' {
			t.Fatalf("not a number: %q", s)
		}
		n = n*10 + int64(c-'0')
	}
	return n
}

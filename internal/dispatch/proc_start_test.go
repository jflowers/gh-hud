package dispatch

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// ProcStart is the process-identity token a restarted hub checks a
// stale PID against (FR-001): a state file that lacks it must still
// load (FR-007), the exact token must survive a save/load round trip,
// and a failed save must return its error while the state file keeps
// the last whole save's bytes.
func TestRecordProcStart_RoundTripsAndOldStateLoads(t *testing.T) {
	t.Run("old_state_loads_with_zero_proc_start", func(t *testing.T) {
		dir := t.TempDir()
		state := filepath.Join(dir, "state.json")
		// A pre-change local lean record, as an older hub wrote it: PID and
		// StartedAt, no procStart.
		const old = `[{"Task":"issue","Agent":"claude","Ref":"acme/r#7","Repo":"acme/r","Num":7,"Dir":"/w/d","Log":"/s/logs/1.jsonl","Title":"Fix the leak","StartedAt":"2026-12-20T10:00:00Z","PID":4321,"Runner":"local","Auto":true}]`
		if err := os.WriteFile(state, []byte(old), 0o600); err != nil {
			t.Fatal(err)
		}
		var logged []string
		d := &Dispatcher{opts: Options{StateDir: dir}, logf: func(format string, args ...any) {
			logged = append(logged, fmt.Sprintf(format, args...))
		}}
		d.loadState()
		if len(logged) != 0 {
			t.Errorf("loading logged %q, want nothing: the old state parses", logged)
		}
		if _, err := os.Stat(state + ".bad"); err == nil {
			t.Errorf("%s.bad exists: the old state was treated as unparseable", state)
		}
		if len(d.records) != 1 {
			t.Fatalf("records = %d, want the one old record", len(d.records))
		}
		if got := d.records[0].ProcStart; got != 0 {
			t.Errorf("ProcStart = %d, want 0: the old record carries no identity", got)
		}
		if r := d.records[0]; r.PID != 4321 || r.Agent != "claude" || r.Ref != "acme/r#7" {
			t.Errorf("the old record loaded as %+v: its pid, agent or ref changed", r)
		}
	})

	t.Run("round_trip_preserves_the_exact_token", func(t *testing.T) {
		d := newTestDispatcher(t, "refuse")
		stateDir := d.o().StateDir
		const token = uint64(9876543210)
		d.mu.Lock()
		d.records = append(d.records,
			Record{Task: TaskCI, Ref: "acme/r#7", PID: 4242, ProcStart: token},
			Record{Task: TaskCI, Ref: "acme/r#8", PID: 4243}, // no identity captured
		)
		err := d.saveStateLocked()
		d.mu.Unlock()
		if err != nil {
			t.Fatalf("saveStateLocked: %v", err)
		}
		data, err := os.ReadFile(filepath.Join(stateDir, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf(`"procStart":%d`, token); !bytes.Contains(data, []byte(want)) {
			t.Errorf("state.json = %s, want it to carry %s", data, want)
		}
		if n := bytes.Count(data, []byte("procStart")); n != 1 {
			t.Errorf("state.json carries %d procStart keys, want 1: a zero token must stay off the wire", n)
		}
		// The hub restarted: the next one loads what the last one saved.
		d.Close()
		next, err := New(Options{StateDir: stateDir})
		if err != nil {
			t.Fatal(err)
		}
		defer next.Close()
		recs := next.snapshot()
		if len(recs) != 2 {
			t.Fatalf("the restarted hub loaded %d records, want 2", len(recs))
		}
		if recs[0].ProcStart != token || recs[0].Ref != "acme/r#7" {
			t.Errorf("record 0 = %+v: its token or ref didn't survive the round trip", recs[0])
		}
		if recs[1].ProcStart != 0 || recs[1].Ref != "acme/r#8" {
			t.Errorf("record 1 = %+v: its zero token or ref didn't survive the round trip", recs[1])
		}
	})

	t.Run("failed_save_returns_its_error_and_leaves_state_unmutated", func(t *testing.T) {
		dir := t.TempDir()
		state := filepath.Join(dir, "state.json")
		lastWhole := []byte(`[{"task":"ci","ref":"acme/r#1","pid":111}]`)
		if err := os.WriteFile(state, lastWhole, 0o600); err != nil {
			t.Fatal(err)
		}
		// The atomic save dies at temp-file creation: the temp path is a
		// directory, so opening it to write fails before any rename —
		// root-proof and race-free, unlike a read-only state dir.
		if err := os.Mkdir(state+".tmp", 0o700); err != nil {
			t.Fatal(err)
		}
		d, err := New(Options{StateDir: dir})
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		d.mu.Lock()
		d.records = append(d.records, Record{Task: TaskCI, Ref: "acme/r#2", ProcStart: 7})
		err = d.saveStateLocked()
		d.mu.Unlock()
		want := fmt.Sprintf("save state: open %s: is a directory", state+".tmp")
		if err == nil || err.Error() != want {
			t.Errorf("saveStateLocked error = %v, want %q", err, want)
		}
		got, err := os.ReadFile(state)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, lastWhole) {
			t.Errorf("state.json = %s after the failed save, want the last whole one %s", got, lastWhole)
		}
	})
}

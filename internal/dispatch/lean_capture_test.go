package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// A local lean launch captures the child's process identity with its pid
// (FR-001): the exact token survives the save, a failed capture still
// records the run with a zero token and says why (FR-003), a failed save
// fails the dispatch without mutating state.json, and a herdr launch on a
// worker captures nothing — that process isn't the hub's to identify.
func TestLeanCapture_LocalRunCarriesIdentityRemoteRunDoesNot(t *testing.T) {
	t.Run("local_run_carries_identity_that_survives_the_save", func(t *testing.T) {
		if testing.Short() {
			t.Skip("spawns a live child")
		}
		d, co := leanDispatcher(t, "sleep 30\n")
		calls, gotPID := 0, 0
		withProcHook(t, func(pid int) (uint64, error) {
			calls++
			gotPID = pid
			return 7, nil
		})
		rec, err := d.dispatchLean(context.Background(), leanTask, leanItem(), d.localMachine(), co, "title", "", false, runStart{})
		if err != nil {
			t.Fatalf("dispatchLean: %v", err)
		}
		if calls != 1 {
			t.Errorf("the hook ran %d time(s), want exactly 1", calls)
		}
		if gotPID != rec.PID {
			t.Errorf("the hook saw pid %d, want the record's %d", gotPID, rec.PID)
		}
		if rec.ProcStart != 7 {
			t.Errorf("ProcStart = %d, want the canned 7", rec.ProcStart)
		}
		// The hub restarted: the identity must be the one state.json holds.
		data, err := os.ReadFile(filepath.Join(d.o().StateDir, "state.json"))
		if err != nil {
			t.Fatal(err)
		}
		var saved []Record
		if err := json.Unmarshal(data, &saved); err != nil {
			t.Fatalf("unmarshal state.json: %v", err)
		}
		if len(saved) != 1 {
			t.Fatalf("state.json holds %d records, want the one running run", len(saved))
		}
		if saved[0].ProcStart != 7 || saved[0].PID != rec.PID || saved[0].Ref != "acme/r#7" {
			t.Errorf("saved record = %+v: its token, pid or ref didn't survive the save", saved[0])
		}
		if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
			t.Fatalf("cancel the sleeping child: %v", err)
		}
		waitRun(t, d)
	})

	t.Run("remote_run_leaves_proc_start_exactly_zero", func(t *testing.T) {
		if testing.Short() {
			t.Skip("spawns a live child")
		}
		d, w, co, _ := remoteLean(t, `if [ "$1" = auth ]; then echo '{"loggedIn":true}'; exit 0; fi
printf '%s\n' '`+leanDone+`'
`)
		calls := 0
		withProcHook(t, func(_ int) (uint64, error) {
			calls++
			return 7, nil
		})
		rec, err := d.DispatchIn(context.Background(), leanTask, leanItem(), w, co, false)
		if err != nil {
			t.Fatalf("DispatchIn: %v", err)
		}
		if rec.ProcStart != 0 {
			t.Errorf("ProcStart = %d, want exactly 0: a herdr run's process isn't the hub's to identify", rec.ProcStart)
		}
		if calls != 0 {
			t.Errorf("the hook ran %d time(s), want 0: the remote path captures no identity", calls)
		}
	})

	t.Run("capture_failure_records_run_with_zero_and_logs_reason", func(t *testing.T) {
		if testing.Short() {
			t.Skip("spawns a live child")
		}
		d, co := leanDispatcher(t, "sleep 30\n")
		var logs []string
		d.logf = func(format string, args ...any) {
			logs = append(logs, fmt.Sprintf(format, args...))
		}
		withProcHook(t, func(_ int) (uint64, error) {
			return 0, errors.New("boom: unreadable")
		})
		rec, err := d.dispatchLean(context.Background(), leanTask, leanItem(), d.localMachine(), co, "title", "", false, runStart{})
		if err != nil {
			t.Fatalf("dispatchLean: %v, want the run recorded despite the failed capture", err)
		}
		if rec.ProcStart != 0 {
			t.Errorf("ProcStart = %d, want exactly 0: a failed capture stores no identity", rec.ProcStart)
		}
		recs := d.snapshot()
		if len(recs) != 1 || recs[0].PID != rec.PID || recs[0].Ref != "acme/r#7" {
			t.Fatalf("snapshot = %+v, want the one recorded run", recs)
		}
		if recs[0].ProcStart != 0 {
			t.Errorf("the recorded run's ProcStart = %d, want 0", recs[0].ProcStart)
		}
		want := fmt.Sprintf("dispatch: lean identity capture failed: ref=%s pid=%d: boom: unreadable", rec.Ref, rec.PID)
		if !slices.Contains(logs, want) {
			t.Errorf("logs = %q, want the exact line %q", logs, want)
		}
		if err := d.CancelRun(context.Background(), runID(rec)); err != nil {
			t.Fatalf("cancel the sleeping child: %v", err)
		}
		waitRun(t, d)
	})

	t.Run("save_failure_fails_dispatch_and_leaves_state_unmutated", func(t *testing.T) {
		if testing.Short() {
			t.Skip("spawns a live child")
		}
		d, co := leanDispatcher(t, "sleep 30\n")
		state := filepath.Join(d.o().StateDir, "state.json")
		// The atomic save dies at temp-file creation: the temp path is a
		// directory, so opening it to write fails before any rename —
		// root-proof and race-free, unlike a read-only state dir.
		if err := os.Mkdir(state+".tmp", 0o700); err != nil {
			t.Fatal(err)
		}
		_, err := d.dispatchLean(context.Background(), leanTask, leanItem(), d.localMachine(), co, "title", "", false, runStart{})
		want := fmt.Sprintf("record the run: save state: open %s: is a directory", state+".tmp")
		if err == nil || err.Error() != want {
			t.Fatalf("dispatchLean error = %v, want %q", err, want)
		}
		if _, serr := os.Stat(state); !errors.Is(serr, os.ErrNotExist) {
			t.Errorf("state.json: %v, want it missing: the failed save mutated nothing", serr)
		}
		// The child still runs and its in-memory record must be reaped:
		// stop it so it doesn't outlive the subtest.
		recs := d.snapshot()
		if len(recs) != 1 {
			t.Fatalf("records = %d, want the one run the failed dispatch still recorded", len(recs))
		}
		if err := d.CancelRun(context.Background(), runID(recs[0])); err != nil {
			t.Fatalf("cancel the sleeping child: %v", err)
		}
		waitRun(t, d)
	})
}

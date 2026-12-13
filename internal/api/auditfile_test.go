package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	pb "github.com/jflowers/gh-hud/internal/api/gen/ghhud/v1"
	"github.com/jflowers/gh-hud/internal/dispatch"
	"github.com/jflowers/gh-hud/internal/hub"
	"github.com/jflowers/gh-hud/internal/hub/hubtest"
)

// The durable half's tests (T065, FR-019): the record's shape on disk —
// one JSON line per attempt at the spec's own file, every schema field
// crossing whole; its bounds — the size cap and the retention floor,
// whichever binds first, enforced by a roll that stages and renames,
// never truncating in place; the write-failure policy — best-effort,
// logged, never blocking an attempt, never panicking; and the wiring —
// the writer a listener is handed by WithAuditWriter is the one its
// served attempts persist into.

// auditEntry is one full entry for these tests: every schema field
// carried, so a round trip says exactly what it kept.
func auditEntry(at time.Time, caseID string) AuditEntry {
	return AuditEntry{
		TS:          at,
		Caller:      hub.CallerOwner,
		CaseID:      caseID,
		ActionIndex: 1,
		Kind:        "noop_push",
		Target:      "acme/r:tide",
		Outcome:     auditExecuted,
		Detail:      "the hub's own one-line account",
	}
}

// auditLines reads the writer's record back: its entries' case ids, in
// file order — what the record actually holds. A line that isn't the
// entry's JSON fails the test: the record is analysis's to read whole.
func auditLines(t *testing.T, w *auditFile) []string {
	t.Helper()
	b, err := os.ReadFile(w.o.path)
	if err != nil {
		t.Fatalf("reading the record: %v", err)
	}
	var ids []string
	for _, line := range splitLines(b) {
		var e AuditEntry
		if err := json.Unmarshal(line, &e); err != nil {
			t.Fatalf("a line of the record isn't the entry's JSON: %v (%q)", err, line)
		}
		ids = append(ids, e.CaseID)
	}
	return ids
}

// TestAuditFile_AppendsOneLinePerAttempt holds the record's
// persistence shape (data-model.md, AuditEntry): one JSON line per
// attempt, appended at <StateDir>/actions-audit.jsonl — the spec's own
// name — two attempts two lines, and every schema field crossing whole,
// the stamped ts included (its RFC 3339 round trip).
func TestAuditFile_AppendsOneLinePerAttempt(t *testing.T) {
	dir := t.TempDir()
	w := NewAuditWriter(dir)
	entries := []AuditEntry{
		auditEntry(auditWhen, fixtureCaseID),
		auditEntry(auditWhen.Add(time.Minute), "review_reply|acme/r|#7"),
	}
	entries[1].Outcome = auditCancelled
	w.WriteAudit(entries[0])
	w.WriteAudit(entries[1])
	b, err := os.ReadFile(filepath.Join(dir, "actions-audit.jsonl"))
	if err != nil {
		t.Fatalf("the record isn't where the spec puts it (StateDir/actions-audit.jsonl): %v", err)
	}
	if n := bytes.Count(b, []byte{'\n'}); n != len(entries) {
		t.Fatalf("lines = %d, want one per attempt (%d): %q", n, len(entries), b)
	}
	if !bytes.HasSuffix(b, []byte{'\n'}) {
		t.Errorf("the record's last line lacks its newline: %q", b)
	}
	lines := splitLines(b)
	for i, want := range entries {
		var got AuditEntry
		if err := json.Unmarshal(lines[i], &got); err != nil {
			t.Fatalf("line %d isn't the entry's JSON: %v (%q)", i, err, lines[i])
		}
		if !got.TS.Equal(want.TS) || got.Caller != want.Caller || got.CaseID != want.CaseID ||
			got.ActionIndex != want.ActionIndex || got.Kind != want.Kind || got.Target != want.Target ||
			got.Outcome != want.Outcome || got.Detail != want.Detail {
			t.Errorf("line %d = %+v, want the entry whole: %+v", i, got, want)
		}
	}
}

// TestAuditFile_RollsAtTheSizeCap holds the size half of the record's
// bounds (data-model.md: capped at 1 MiB, dropping the oldest lines —
// the injected cap stands in for it): past the cap, the roll keeps the
// newest lines that fit and the older give way. And the roll itself is
// staged and renamed, never truncated in place: the generation the
// roll leaves is a different file than the one it replaced (os.SameFile
// over the two), and no staging file lingers after.
func TestAuditFile_RollsAtTheSizeCap(t *testing.T) {
	clk := &fakeClock{at: auditWhen}
	path := filepath.Join(t.TempDir(), auditFileName)
	// Each line runs about 1.6 KiB: two fit under the injected 4 KiB
	// cap, the third doesn't — the same arithmetic the 1 MiB cap runs
	// on a real hub.
	w := newAuditFile(auditFileOptions{path: path, maxBytes: 4096, now: clk.now})
	detail := strings.Repeat("x", 1500)
	write := func(id string) {
		clk.at = clk.at.Add(time.Minute)
		e := auditEntry(clk.at, id)
		e.Detail = detail
		w.WriteAudit(e)
	}
	write("case-1")
	write("case-2")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the record before the roll: %v", err)
	}
	write("case-3") // over the cap: the roll runs inside this write
	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("the record after the roll: %v", err)
	}
	if os.SameFile(before, after) {
		t.Errorf("the roll truncated the file in place (the same file stood before and after): data-model.md says tmp+fsync+rename")
	}
	if _, err := os.Stat(path + auditTmpSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the staging file lingers after the roll: %v", err)
	}
	got := auditLines(t, w)
	if len(got) != 2 || got[0] != "case-2" || got[1] != "case-3" {
		t.Errorf("the roll kept %v, want [case-2 case-3] with case-1 dropped as the oldest", got)
	}
}

// TestAuditFile_RollsAtTheAgeFloor holds the time half of the record's
// bounds (data-model.md: the ≥90-day retention floor, dropped past
// it): a line over the floor drops at the roll the next write
// triggers, the lines still within it stay — and a write within the
// floor leaves the file alone, so nothing trips early. The clock is
// the injected one, moved by whole days; the size cap never trips
// here, so the floor is the only bound at work.
func TestAuditFile_RollsAtTheAgeFloor(t *testing.T) {
	clk := &fakeClock{at: auditWhen}
	w := newAuditFile(auditFileOptions{ // the production bounds stand: 1 MiB, 90 days
		path: filepath.Join(t.TempDir(), auditFileName),
		now:  clk.now,
	})
	w.WriteAudit(auditEntry(clk.at, "first")) // lands on the empty file: the floor's anchor
	clk.at = clk.at.Add(45 * 24 * time.Hour)
	w.WriteAudit(auditEntry(clk.at, "second")) // 45 days old as it lands: well within
	if got := auditLines(t, w); len(got) != 2 {
		t.Fatalf("within the floor the record kept %v, want both lines: nothing trips at 45 days", got)
	}
	clk.at = clk.at.Add(46 * 24 * time.Hour)  // "first" is now 91 days old — over the floor
	w.WriteAudit(auditEntry(clk.at, "third")) // this write's roll drops it
	got := auditLines(t, w)
	if len(got) != 2 || got[0] != "second" || got[1] != "third" {
		t.Errorf("the roll kept %v, want [second third]: the 91-day first drops at the 90-day floor", got)
	}
}

// auditTee hands each entry it takes to both of its sinks, in order:
// the recorder the assertions read, and the writer under test.
type auditTee struct {
	rec  *auditRecorder
	file *auditFile
}

// WriteAudit records one attempt's entry in both sinks.
func (tee auditTee) WriteAudit(e AuditEntry) {
	tee.rec.WriteAudit(e)
	tee.file.WriteAudit(e)
}

// TestAuditFile_WriteFailuresNeverBlockTheAttempt holds the
// write-failure policy (#322, the advisory disposition this run
// decided): a persistence failure is said through the writer's logf and
// dropped, and the attempt it describes went on regardless — an
// executed attempt still succeeds with its record failing beneath it,
// a refusal still refuses with its own answer, never an audit error —
// and the emission half still ran on top of the failing writer: three
// refusals in one window surface as a single rejection carrying its
// held count (the same count a durable record would carry), so the
// failure log holds one line per surfaced entry, not per attempt.
// Nothing panics; the test ending is the proof.
func TestAuditFile_WriteFailuresNeverBlockTheAttempt(t *testing.T) {
	// Every write fails for good: the writer's "state directory" is a
	// file, so nothing beside it can ever be opened.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	clk := &fakeClock{at: auditWhen}
	var logs []string
	w := newAuditFile(auditFileOptions{
		path: filepath.Join(blocker, auditFileName),
		now:  clk.now,
		logf: func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) },
	})
	fake := &hubtest.Fake{
		Snap: auditSnap(),
		Exec: &dispatch.ExecutionResult{Status: dispatch.ExecutionOK, Result: "the hub's own one-line account"},
	}
	rec := &auditRecorder{}
	s := &Server{b: fake, audit: newAuditLog(auditTee{rec, w}, clk.now)}
	tap := func() error {
		_, err := s.ExecuteCaseAction(callAs(t.Context(), hub.CallerOwner),
			connect.NewRequest(&pb.ExecuteCaseActionRequest{CaseId: fixtureCaseID, ActionIndex: 0}))
		return err
	}
	// An executed attempt succeeds with its record failing beneath it.
	if err := tap(); err != nil {
		t.Fatalf("an executed attempt failed for its record's sake: %v", err)
	}
	// Refusals keep arriving as the backend's own answer — never as an
	// audit error — and the emission still coalesces over the failing
	// writer: three refusals inside the window surface as one.
	fake.Exec, fake.Err = nil, dispatch.ErrUnknownCase
	for range 3 {
		if err := tap(); connect.CodeOf(err) != connect.CodeNotFound {
			t.Fatalf("a refused attempt = %v, want the backend's own not-found", err)
		}
	}
	if len(rec.entries) != 2 {
		t.Fatalf("surfaced entries = %d, want 2 (the executed one, then one standing for the window's three refusals): %+v", len(rec.entries), rec.entries)
	}
	clk.at = clk.at.Add(auditWindow)
	if err := tap(); connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("a refused attempt after the window = %v, want the backend's own not-found", err)
	}
	if len(rec.entries) != 3 {
		t.Fatalf("surfaced entries after the window = %d, want 3: %+v", len(rec.entries), rec.entries)
	}
	last := rec.entries[len(rec.entries)-1]
	if last.Outcome != auditRejected || !strings.HasSuffix(last.Detail, "; repeated 2 more times") {
		t.Errorf("the surfaced entry = %+v, want the rejection carrying the count its window held", last)
	}
	// Every dropped line left its one log line — the failure surfaced —
	// and the record file itself never came to be (the stat fails on
	// the file-blocked path: ENOTDIR is "no record here" same as
	// ENOENT).
	if len(logs) != len(rec.entries) {
		t.Fatalf("failure log lines = %d, want one per surfaced (%d): %q", len(logs), len(rec.entries), logs)
	}
	for i, line := range logs {
		if !strings.Contains(line, "actions audit") {
			t.Errorf("failure log %d doesn't name the record: %q", i, line)
		}
	}
	if _, serr := os.Stat(w.o.path); serr == nil {
		t.Errorf("the record file came to be under a failing writer: %s", w.o.path)
	}
}

// TestServe_WiresTheAuditWriterItsCallerHands holds the production
// wiring (T065): a listener Serve builds with WithAuditWriter persists
// the attempts it serves — one executed tap, arriving over the socket
// as the owner, lands as its entry in the record file built from the
// state dir — while a listener built without one serves the same tap
// recording nothing (the Server's no-op default, which every caller of
// NewHandler keeps).
func TestServe_WiresTheAuditWriterItsCallerHands(t *testing.T) {
	fake := &hubtest.Fake{
		Snap: auditSnap(),
		Exec: &dispatch.ExecutionResult{Status: dispatch.ExecutionOK, Result: "the hub's own one-line account"},
	}
	dir := t.TempDir()
	c, _ := serve(t, sockPath(t), fake, WithOwnerCaller(), WithAuditWriter(NewAuditWriter(dir)))
	if _, err := c.ExecuteCaseAction(t.Context(), fixtureCaseID, 0); err != nil {
		t.Fatalf("the tap over the socket: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "actions-audit.jsonl"))
	if err != nil {
		t.Fatalf("the tap left no record: %v", err)
	}
	lines := splitLines(b)
	if len(lines) != 1 {
		t.Fatalf("record lines = %d, want the one executed attempt: %q", len(lines), b)
	}
	var e AuditEntry
	if err := json.Unmarshal(lines[0], &e); err != nil {
		t.Fatalf("the record isn't the entry's JSON: %v (%q)", err, lines[0])
	}
	if e.Caller != hub.CallerOwner || e.CaseID != fixtureCaseID || e.Kind != "rerun_workflow" ||
		e.Target != "acme/r/123456" || e.Outcome != auditExecuted ||
		e.Detail != "the hub's own one-line account" || e.TS.IsZero() {
		t.Errorf("the recorded entry = %+v, want the owner's executed tap whole", e)
	}

	// The same tap served without a writer records nothing: the record
	// the first listener keeps still holds exactly the one attempt —
	// the Server's no-op default, which every caller of NewHandler
	// keeps (server.go).
	c2, _ := serve(t, sockPath(t), fake, WithOwnerCaller())
	if _, err := c2.ExecuteCaseAction(t.Context(), fixtureCaseID, 0); err != nil {
		t.Fatalf("the tap over the unrecorded socket: %v", err)
	}
	b2, err := os.ReadFile(filepath.Join(dir, "actions-audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(splitLines(b2)); n != 1 {
		t.Errorf("the unrecorded listener added to the record: %d lines, want the one from before: %q", n, b2)
	}
}

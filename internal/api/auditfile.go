package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// The durable half of the case-action record (T065, #322): the
// AuditWriter T056's emission half (audit.go) hands every entry to,
// made real. One JSON line per attempt is appended at
// <StateDir>/actions-audit.jsonl — analysis reads the file directly
// (the SC-008 adoption proxy, security forensics; no query API is in
// scope) — and the file is never rewritten in place across a write's history.
// Its bounds are data-model.md's own: a 1 MiB size cap and a ≥90-day
// retention floor, whichever binds first, enforced by a roll that
// stages the surviving lines at <file>.tmp, fsyncs them there, and
// renames the staging file over the record, so a reader always holds
// one whole generation. The writer throttles nothing of its own: the
// one flood the record faces — a hostile caller's cheap rejections —
// is already coalesced per caller (never caller and case; the id is
// attacker-chosen, so keying on it would mint a fresh bucket a tap,
// audit.go) to one emitted entry a minute with a bounded counter.

// The record's file and its bounds — the data model's persistence
// paragraph, as constants (data-model.md, AuditEntry).
const (
	// auditFileName is the record's file in the hub's state directory,
	// the spec's own spelling.
	auditFileName = "actions-audit.jsonl"
	// auditTmpSuffix spells the roll's staging file —
	// actions-audit.jsonl.tmp, written, fsynced, renamed over the
	// record, never a truncation in place.
	auditTmpSuffix = ".tmp"
	// auditMaxBytes caps the record's file at 1 MiB; over it, a roll
	// drops the oldest lines.
	auditMaxBytes = 1 << 20
	// auditRetention floors the ages the record keeps its lines for at
	// 90 days; past it, a roll drops the too-old ones — whichever of
	// the two bounds trips first rolls the file.
	auditRetention = 90 * 24 * time.Hour
	// auditHeadBytes is how much of the file prime reads to find its
	// oldest line's ts: any line the writer writes fits well inside it
	// (each free-text field is bounded at 4 KiB, audit.go), so a first
	// line that runs past this isn't one of ours and its age stays
	// unread.
	auditHeadBytes = 64 << 10
)

// NewAuditWriter returns the durable writer for the case-action record
// (T065): every entry handed over becomes one JSON line appended at
// <dir>/actions-audit.jsonl, bounded by the cap and the retention
// floor data-model.md fixes and rolled by tmp+fsync+rename. The hub
// builds one from its state dir — resolved by resolveStateDir, threaded
// to serveHub (cmd/gh-hud) — and hands it to every listener it serves
// (WithAuditWriter); construction cannot fail and never blocks, and a
// write that fails is WriteAudit's own best-effort policy below.
func NewAuditWriter(dir string) AuditWriter {
	return newAuditFile(auditFileOptions{path: filepath.Join(dir, auditFileName)})
}

// auditFileOptions are the writer's dials — every one a test turns by
// hand, the production defaults being the data model's own bounds. The
// tests inject theirs in-package through newAuditFile; NewAuditWriter
// passes only the path.
type auditFileOptions struct {
	// path is the record's full path: <state dir>/actions-audit.jsonl.
	path string
	// maxBytes caps the file's size; zero takes the data model's 1 MiB.
	maxBytes int64
	// retention floors the lines' ages; zero takes the data model's
	// 90 days.
	retention time.Duration
	// now is the clock the retention floor is measured by; nil takes
	// the real one.
	now func() time.Time
	// logf says the write failures — one line per dropped record, the
	// hub's own logger idiom (hub.Options.Logf's shape, log.Printf
	// under it); nil takes log.Printf.
	logf func(format string, args ...any)
}

// newAuditFile builds the writer over dials, filling the ones left out
// — a zero cap or floor, a nil clock or logger — with the production
// defaults.
func newAuditFile(o auditFileOptions) *auditFile {
	if o.maxBytes == 0 {
		o.maxBytes = auditMaxBytes
	}
	if o.retention == 0 {
		o.retention = auditRetention
	}
	if o.now == nil {
		o.now = time.Now
	}
	if o.logf == nil {
		o.logf = log.Printf
	}
	return &auditFile{o: o}
}

// auditFile is the record's durable half: the append-only JSONL file
// data-model.md's AuditEntry paragraph fixes, with the bounds and the
// roll that hold it. One writer per state directory — the hub is the
// file's only writer (its state dir is the trust boundary's own), and
// a roll stages at a single fixed name — so one mutex holds every
// write against the roll it might trigger.
type auditFile struct {
	o auditFileOptions
	// mu serializes writes: entries land one whole line at a time, and
	// a roll — a rewrite of the file — never interleaves with one.
	mu sync.Mutex
	// size is the file's size as the writer last measured it: primed
	// from the file it found, kept up by each append, taken again by
	// every roll's walk.
	size int64
	// oldest is the file's first line's ts, the age the retention
	// floor is measured from; zero while no first line has been read
	// (an empty file, or a first line that doesn't parse, whose age
	// the floor then can't judge — it is dropped for size alone).
	oldest time.Time
	// primed says the file's first measurement happened.
	primed bool
}

var _ AuditWriter = (*auditFile)(nil)

// WriteAudit appends one attempt's entry to the record — its JSON as
// one line, whole and unshaped (the entry is audit.go's; bounded and
// stamped there) — and rolls the file when its bounds are exceeded,
// whichever bound tripped.
//
// WRITE-FAILURE POLICY (#322, the advisory disposition this run
// decided): the record is best-effort. A persistence failure —
// opening, writing, syncing, or the read or roll — is said through the
// writer's logf and dropped; the attempt and its response proceed
// UNCHANGED, because a failed audit record must never turn an executed
// action into an error — the AuditWriter signature T056 fixed already
// guarantees as much, by returning nothing. Dropped lines are not
// retried and not buffered: an unbounded retry queue would be a second
// flood against the very bound the record's coalescing exists to hold.
// What the disk loses, the log line says; nothing here panics, and
// nothing here blocks — the hub serves on.
func (a *auditFile) WriteAudit(e AuditEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	line, err := json.Marshal(e)
	if err != nil {
		// An entry of bounded, well-typed fields can't fail to marshal;
		// should it anyway, it is treated like every other failure.
		a.warn("marshal", err)
		return
	}
	if err := a.append(append(line, '\n'), e.TS); err != nil {
		a.warn("append", err)
		return
	}
	if err := a.roll(); err != nil {
		a.warn("roll", err)
	}
}

// append adds one line to the file: opened in append mode, so nothing
// written before it is ever touched — the file's history only ever
// grows here — and fsynced once it lands, cheap at the human-tap rates
// the record runs at (a line that only reached the page cache is a
// line a crash never wrote). A line landing on an empty file also
// anchors the retention floor: it is the file's oldest from then on,
// until a roll replaces the generation. The file is opened per write
// rather than held — one open+fsync at tap rates is nothing, and a
// roll's rename leaves nothing stale to reopen.
func (a *auditFile) append(line []byte, at time.Time) error {
	if !a.primed {
		if err := a.prime(); err != nil {
			return fmt.Errorf("priming the record: %w", err)
		}
	}
	f, err := os.OpenFile(a.o.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("opening for append: %w", err)
	}
	if a.size == 0 && !at.IsZero() {
		a.oldest = at
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close()
		return fmt.Errorf("appending a line: %w", err)
	}
	a.size += int64(len(line))
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("syncing the line: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("closing after the append: %w", err)
	}
	return nil
}

// prime measures the file the writer finds, once — its size, and its
// oldest line's ts, the anchor the retention floor is later measured
// from — so the bounds are decided from bookkeeping rather than a read
// per write (the file is read whole only when a roll takes it). The
// state directory is the hub's own, 0700 like the socket's (the record
// names callers and actions: it is the trust boundary's business, and
// 0600 is what its sibling files — hub.json, the tokens — take).
func (a *auditFile) prime() error {
	if err := os.MkdirAll(filepath.Dir(a.o.path), 0o700); err != nil {
		return fmt.Errorf("creating the state dir: %w", err)
	}
	if fi, err := os.Stat(a.o.path); err == nil {
		a.size = fi.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("measuring the file: %w", err)
	}
	a.primed = true
	f, err := os.Open(a.o.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil // an empty record: the first append anchors the floor
		}
		return fmt.Errorf("reading the oldest line: %w", err)
	}
	head := make([]byte, auditHeadBytes)
	n, rerr := f.Read(head)
	_ = f.Close()
	if rerr != nil && !errors.Is(rerr, io.EOF) {
		return fmt.Errorf("reading the oldest line: %w", rerr)
	}
	if i := bytes.IndexByte(head[:n], '\n'); i >= 0 {
		if ts, ok := lineTS(head[:i]); ok {
			a.oldest = ts
		}
	}
	return nil
}

// roll enforces the file's bounds: past the size cap or the retention
// floor — whichever binds first — the oldest lines give way, and the
// roll rewrites the file as the newest lines that fit under both. The
// rewrite is the data model's own: the survivors are staged at
// <file>.tmp, fsynced there, and renamed over the record — never a
// truncation in place — so a reader holds one whole generation, never
// a half-written one. The newest line always survives a roll: dropping
// it would leave the file forever over a bound, rolling to no end.
// The walk books the file's size and its oldest surviving line's ts
// back from what it just measured, so any drift heals at the roll.
func (a *auditFile) roll() error {
	now := a.o.now()
	if a.size <= a.o.maxBytes && (a.oldest.IsZero() || now.Sub(a.oldest) <= a.o.retention) {
		return nil
	}
	data, err := os.ReadFile(a.o.path)
	if err != nil {
		return fmt.Errorf("reading the record to roll it: %w", err)
	}
	lines := splitLines(data)
	if len(lines) == 0 {
		// The file stands empty as the roll reads it — not the size
		// the writer was holding (something outside emptied it): take
		// the truth and stand down.
		a.size, a.oldest = 0, time.Time{}
		return nil
	}
	start := len(lines)
	var total int64
	for i, l := range slices.Backward(lines) {
		if start < len(lines) {
			if total+int64(len(l)) > a.o.maxBytes {
				break // the size cap: the oldest lines give way first
			}
			if ts, ok := lineTS(l); ok && now.Sub(ts) > a.o.retention {
				break // the retention floor (kept through 90 days): the too-old give way
			}
		}
		total += int64(len(l))
		start = i
	}
	a.size = total
	a.oldest = lineTSOrZero(lines[start])
	if start == 0 {
		// Nothing the bounds would drop: the generation stands.
		return nil
	}
	tmp, err := a.stage(lines[start:])
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, a.o.path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("renaming the roll over the record: %w", err)
	}
	return nil
}

// stage writes the lines a roll keeps to the record's staging file and
// reports it for the rename: created empty (never truncating the
// record itself), written, fsynced — the data model's "write
// actions-audit.jsonl.tmp, fsync, rename" — and 0600 like the record
// it becomes.
func (a *auditFile) stage(lines [][]byte) (string, error) {
	tmp := a.o.path + auditTmpSuffix
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return "", fmt.Errorf("staging the roll: %w", err)
	}
	for _, l := range lines {
		if _, err := f.Write(l); err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
			return "", fmt.Errorf("staging the roll: %w", err)
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return "", fmt.Errorf("staging the roll: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return "", fmt.Errorf("staging the roll: %w", err)
	}
	return tmp, nil
}

// warn says one failed write — the only trace a dropped record leaves
// (the policy above: logged, never retried, never blocking).
func (a *auditFile) warn(step string, err error) {
	a.o.logf("actions audit: %s %s: %v — the record is best-effort: the line is dropped, not retried or buffered, and the attempt it describes went on", step, a.o.path, err)
}

// splitLines splits the file's bytes into its lines, each carrying its
// own newline; the last may lack one — a write that died halfway — and
// rides along as-is: a reader skips what it can't parse, and so does
// the roll's ts read.
func splitLines(b []byte) [][]byte {
	var lines [][]byte
	for len(b) > 0 {
		line := b
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i+1], b[i+1:]
		} else {
			b = nil
		}
		lines = append(lines, line)
	}
	return lines
}

// lineTS reads one line's ts — the only field a bound needs. A line
// that doesn't parse (a write that died halfway, an older format) has
// no age the floor can measure: it is kept for size alone and dropped
// when the cap gives way.
func lineTS(line []byte) (time.Time, bool) {
	var e struct {
		TS time.Time `json:"ts"`
	}
	if err := json.Unmarshal(line, &e); err != nil || e.TS.IsZero() {
		return time.Time{}, false
	}
	return e.TS, true
}

// lineTSOrZero is lineTS folded to the zero the floor reads as
// unmeasured — the ts of the line a roll's bookkeeping anchors on.
func lineTSOrZero(line []byte) time.Time {
	if ts, ok := lineTS(line); ok {
		return ts
	}
	return time.Time{}
}

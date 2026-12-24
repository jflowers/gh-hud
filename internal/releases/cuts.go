package releases

// The cuts gh-hud made (#829): what Gate needs to tell the run a cut
// started from any other, kept across a hub restart. Approval can come
// minutes after the dispatch, once the preflight is done.

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"sync"
	"time"
)

// OwnerCaller is the caller a cut must have been made by for its run to
// be approved automatically: hub.CallerOwner, which this package can't
// import (the hub imports it). The hub's tests pin the two together.
const OwnerCaller = "owner"

const (
	// keepCuts is how long a cut's record is kept.
	keepCuts = 7 * 24 * time.Hour
	// approveWithin is how old a cut may be for its run to be approved
	// automatically (rule 6).
	approveWithin = 24 * time.Hour
)

// CutRecord is one cut gh-hud made, as it saves it.
type CutRecord struct {
	Repo     string `json:"repo"`
	Workflow string `json:"workflow"` // its file, e.g. release.yml
	Tag      string `json:"tag"`
	// Head is the commit the plan released (Plan.SHA): the tag must point
	// at it.
	Head string `json:"head"`
	// Nonce is the nonce input the dispatch sent, "" when the workflow
	// declares none (its run is never approved automatically).
	Nonce string `json:"nonce,omitempty"`
	// RunID is the run the dispatch started, 0 until it's found.
	RunID  int64     `json:"run_id,omitempty"`
	Caller string    `json:"caller"`
	At     time.Time `json:"at"`
	// Approved is each approval gh-hud gave the run.
	Approved []CutApproval `json:"approved,omitempty"`
	// Done says the run finished: nothing more to watch.
	Done bool `json:"done,omitempty"`
}

// CutApproval is one approval gh-hud gave a cut's run: the attempt and
// the environments it approved.
type CutApproval struct {
	Attempt      int       `json:"attempt"`
	Environments []int64   `json:"environments"`
	At           time.Time `json:"at"`
}

// approvedFor says gh-hud already approved env on attempt of the run.
func (c CutRecord) approvedFor(attempt int, env int64) bool {
	for _, a := range c.Approved {
		if a.Attempt == attempt && slices.Contains(a.Environments, env) {
			return true
		}
	}
	return false
}

// CutStore holds the cut records, in a file when it has a path.
type CutStore struct {
	path string
	mu   sync.Mutex
	cuts []CutRecord
}

// OpenCuts reads the records at path ("" keeps them in memory only),
// dropping those over 7 days old. No file means none; one that doesn't
// parse is an error, and the store starts empty, keeping the bad file
// until the next save replaces it.
func OpenCuts(path string, now time.Time) (*CutStore, error) {
	s := &CutStore{path: path}
	if path == "" {
		return s, nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // G304: a fixed name in the hub's state dir
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, fmt.Errorf("read %s: %w", path, err)
	}
	var cuts []CutRecord
	if err := json.Unmarshal(data, &cuts); err != nil {
		return s, fmt.Errorf("parse %s: %w", path, err)
	}
	s.cuts = prune(cuts, now)
	return s, nil
}

// prune drops the records over keepCuts old.
func prune(cuts []CutRecord, now time.Time) []CutRecord {
	return slices.DeleteFunc(cuts, func(c CutRecord) bool { return now.Sub(c.At) > keepCuts })
}

// List is the records, oldest first.
func (s *CutStore) List() []CutRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]CutRecord, len(s.cuts))
	for i, c := range s.cuts {
		c.Approved = slices.Clone(c.Approved)
		out[i] = c
	}
	return out
}

// Add saves a new record, dropping the old ones.
func (s *CutStore) Add(c CutRecord, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cuts = append(prune(s.cuts, now), c)
	return s.saveLocked()
}

// update changes the record of repo's cut with nonce made at at, and
// saves it; no such record (dropped since) changes nothing.
func (s *CutStore) update(repo, nonce string, at time.Time, fn func(*CutRecord)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cuts {
		c := &s.cuts[i]
		if c.Repo == repo && c.Nonce == nonce && c.At.Equal(at) {
			fn(c)
			return s.saveLocked()
		}
	}
	return nil
}

// saveLocked writes the records through a temp file and a rename, so a
// quit part way never leaves a file that doesn't parse. Caller holds mu.
func (s *CutStore) saveLocked() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s.cuts, "", "  ")
	if err != nil {
		return fmt.Errorf("save cuts: %w", err)
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil { //nolint:gosec // G703: a fixed name in the state dir
		return fmt.Errorf("save cuts: %w", err)
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return fmt.Errorf("save cuts: %w", err)
	}
	return nil
}

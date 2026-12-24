package fleet

import (
	"os"
	"path/filepath"
	"testing"
)

// fleet.json is replaced, never rewritten in place, so a quit part way
// through a save leaves the last whole one and the rollout isn't forgotten.
func TestPersist_ReplacesTheFile(t *testing.T) {
	dir := t.TempDir()
	h := newHarness(t, dir, map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	save := func() os.FileInfo {
		t.Helper()
		h.coord.mu.Lock()
		h.coord.persistLocked()
		h.coord.mu.Unlock()
		fi, err := os.Stat(filepath.Join(dir, "fleet.json"))
		if err != nil {
			t.Fatal(err)
		}
		return fi
	}
	if first, second := save(), save(); os.SameFile(first, second) {
		t.Error("fleet.json was rewritten in place")
	}
}

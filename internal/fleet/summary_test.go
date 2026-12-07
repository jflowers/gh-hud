package fleet

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// The first machine probed off the target gives the range; the agent's
// summary of it, and the commits, outlive a restart.
func TestRollingSummary(t *testing.T) {
	dir := t.TempDir()
	var mu sync.Mutex
	var briefs []string
	h := newHarnessWith(t, dir, map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA}, func(_ *harness, o *Options) {
		o.Summarize = func(_ context.Context, _, brief string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			briefs = append(briefs, brief)
			return "  Moves dewey to 3.16.4.\n", nil
		}
	})
	pinOnlyRange(h.gh)
	cmp := h.gh.compare[oldSHA+"..."+targetSHA]
	cmp.Commits = []Commit{{SHA: nextSHA, Message: "mise: bump dewey to 3.16.4\n\nWhy."}}
	cmp.Patches = map[string]string{misePinFile: "@@ -1 +1 @@\n-dewey 3.16.3\n+dewey 3.16.4"}
	h.gh.compare[oldSHA+"..."+targetSHA] = cmp
	h.coord.poll(context.Background())
	h.coord.rollingWork.Wait()

	r := h.coord.Snapshot().Rolling
	if r.Target != targetSHA || r.Base != oldSHA || r.Summary != "Moves dewey to 3.16.4." || r.Pending || r.Error != "" ||
		len(r.Commits) != 1 || r.Headline() != "1 commit from bbbbbbb" {
		t.Fatalf("rolling = %+v", r)
	}
	if len(briefs) != 1 || !strings.Contains(briefs[0], "mise: bump dewey to 3.16.4") || !strings.Contains(briefs[0], "+dewey 3.16.4") {
		t.Errorf("briefs = %q", briefs)
	}

	// Another poll of the same target reads nothing again.
	h.coord.poll(context.Background())
	h.coord.rollingWork.Wait()
	if len(briefs) != 1 {
		t.Errorf("summarized %d times", len(briefs))
	}

	// A restart keeps it, though every machine is current by then.
	h2 := newHarness(t, dir, map[string]string{"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA})
	if r := h2.coord.Snapshot().Rolling; r.Summary != "Moves dewey to 3.16.4." || len(r.Commits) != 1 {
		t.Errorf("after a restart: %+v", r)
	}
}

// Without a summary the commits stand; a failed agent says why.
func TestRollingSummaryFails(t *testing.T) {
	h := newHarnessWith(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA}, func(_ *harness, o *Options) {
		o.Summarize = func(context.Context, string, string) (string, error) { return "", errors.New("no model") }
	})
	pinOnlyRange(h.gh)
	cmp := h.gh.compare[oldSHA+"..."+targetSHA]
	cmp.Commits = []Commit{{SHA: nextSHA, Message: "one"}, {SHA: nextSHA, Message: "two"}}
	h.gh.compare[oldSHA+"..."+targetSHA] = cmp
	h.coord.poll(context.Background())
	h.coord.rollingWork.Wait()
	r := h.coord.Snapshot().Rolling
	if r.Summary != "" || r.Error != "summary: no model" || len(r.Commits) != 2 || r.Headline() != "2 commits from bbbbbbb" {
		t.Errorf("rolling = %+v", r)
	}
}

// A new target drops the old range from the snapshot until its own is read.
func TestRollingNewTarget(t *testing.T) {
	h := newHarness(t, t.TempDir(), map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA})
	pinOnlyRange(h.gh)
	h.coord.poll(context.Background())
	h.coord.rollingWork.Wait()
	if r := h.coord.Snapshot().Rolling; r.Target != targetSHA || r.Pending {
		t.Fatalf("rolling = %+v", r)
	}
	h.coord.mu.Lock()
	h.coord.newTargetLocked(nextSHA)
	h.coord.mu.Unlock()
	if r := h.coord.Snapshot().Rolling; r.Target != "" {
		t.Errorf("rolling for a new target = %+v", r)
	}
}

// A summary the hub stopped in the middle of runs again at the next start.
func TestRollingSummaryResumes(t *testing.T) {
	dir := t.TempDir()
	block := make(chan struct{})
	h := newHarnessWith(t, dir, map[string]string{"lap1": oldSHA, "lap2": oldSHA, "hub": oldSHA}, func(_ *harness, o *Options) {
		o.Summarize = func(ctx context.Context, _, _ string) (string, error) {
			<-block
			return "", ctx.Err()
		}
	})
	pinOnlyRange(h.gh)
	cmp := h.gh.compare[oldSHA+"..."+targetSHA]
	cmp.Commits = []Commit{{SHA: nextSHA, Message: "one"}}
	h.gh.compare[oldSHA+"..."+targetSHA] = cmp
	ctx, cancel := context.WithCancel(context.Background())
	h.coord.poll(ctx)
	if r := h.coord.Snapshot().Rolling; !r.Pending {
		t.Fatalf("rolling = %+v", r)
	}
	// The hub stops: fleet.json still has the range, without a summary.
	h2 := newHarnessWith(t, dir, map[string]string{"lap1": targetSHA, "lap2": targetSHA, "hub": targetSHA}, func(h *harness, o *Options) {
		pinOnlyRange(h.gh)
		h.gh.compare[oldSHA+"..."+targetSHA] = cmp
		o.Summarize = func(context.Context, string, string) (string, error) { return "One.", nil }
	})
	cancel()
	close(block)
	h.coord.rollingWork.Wait()
	h2.coord.resumeRange(context.Background())
	h2.coord.rollingWork.Wait()
	if r := h2.coord.Snapshot().Rolling; r.Summary != "One." || r.Pending {
		t.Errorf("resumed rolling = %+v", r)
	}
}

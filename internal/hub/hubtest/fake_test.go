package hubtest

import (
	"errors"
	"testing"

	"github.com/jflowers/gh-hud/internal/dispatch"
)

// TestListDecisions_ServesTheCannedPageAndRecordsTheAsk pins the
// contract the Fake's consumers rely on: the canned page comes back
// whole, the ask lands in Calls as "ListDecisions <repo> <case id>",
// and Err refuses the call like every command's.
func TestListDecisions_ServesTheCannedPageAndRecordsTheAsk(t *testing.T) {
	f := &Fake{Decisions: dispatch.DecisionLogPage{
		Entries:  []dispatch.DecisionLogEntry{{ID: "e1", Repo: "acme/app"}},
		Total:    1,
		Warnings: []string{"decisions-log: skipping corrupt entry line 2: not json"},
	}}
	page, err := f.ListDecisions(t.Context(), dispatch.Filter{Repo: "acme/app", CaseID: "shared_failure|acme/app|ci"})
	if err != nil {
		t.Fatal(err)
	}
	if page.Total != 1 || len(page.Entries) != 1 || page.Entries[0].ID != "e1" {
		t.Errorf("page = %+v, want the canned page whole", page)
	}
	if len(page.Warnings) != 1 || page.Warnings[0] != "decisions-log: skipping corrupt entry line 2: not json" {
		t.Errorf("warnings = %q, want the read's carried back", page.Warnings)
	}
	if n := f.Called("ListDecisions acme/app shared_failure|acme/app|ci"); n != 1 {
		t.Errorf("Called(ListDecisions acme/app shared_failure|acme/app|ci) = %d, want 1 (calls %q)", n, f.Calls)
	}

	f.Err = errors.New("refused")
	if _, err := f.ListDecisions(t.Context(), dispatch.Filter{}); err == nil {
		t.Error("err = nil, want the Fake's Err to refuse the read")
	}
}

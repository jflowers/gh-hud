package ciruns

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

const (
	testRepo = "acme/tool"
	testSHA  = "5c2bad0e923726bb8f53819437f26f70e12eed17"
)

// fakeAPI answers REST paths from resp (JSON) or errs, and records the
// paths it was asked for. A path in neither is a 404.
type fakeAPI struct {
	resp  map[string]string
	errs  map[string]error
	paths []string
}

func (f *fakeAPI) REST(_ context.Context, path string, out any) error {
	f.paths = append(f.paths, path)
	if err, ok := f.errs[path]; ok {
		return err
	}
	body, ok := f.resp[path]
	if !ok {
		return errors.New("HTTP 404: Not Found (" + path + ")")
	}
	return json.Unmarshal([]byte(body), out)
}

// checkRuns is a check-runs page holding runs 1..n.
func checkRuns(first, n int) string {
	runs := make([]string, 0, n)
	for i := range n {
		runs = append(runs, fmt.Sprintf(`{"id": %d, "name": "c%d", "status": "completed", "conclusion": "success"}`, first+i, first+i))
	}
	return `{"check_runs": [` + strings.Join(runs, ",") + `]}`
}

func TestRun_State(t *testing.T) {
	cases := []struct {
		run  Run
		want string
	}{
		{Run{Status: "completed", Conclusion: "failure"}, "failure"},
		{Run{Status: "completed"}, "completed with no conclusion"},
		{Run{Status: "in_progress"}, "in_progress"},
		{Run{Status: "queued"}, "queued"},
		{Run{}, "not finished"},
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) {
			if got := c.run.State(); got != c.want {
				t.Errorf("State() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestFetch(t *testing.T) {
	base := "repos/acme/tool/commits/" + testSHA + "/check-runs?per_page=100"
	cases := []struct {
		name      string
		sha       string
		resp      map[string]string
		errs      map[string]error
		wantIDs   []int64 // first and last run IDs, and how many
		wantN     int
		wantErr   string
		wantInput bool
		wantPaths []string
	}{
		{"one page", testSHA, map[string]string{base: checkRuns(1, 2)}, nil,
			[]int64{1, 2}, 2, "", false, []string{base}},
		{"every page", testSHA, map[string]string{base: checkRuns(1, 100), base + "&page=2": checkRuns(101, 3)}, nil,
			[]int64{1, 103}, 103, "", false, []string{base, base + "&page=2"}},
		{"a page that can't be read fails the whole read", testSHA, map[string]string{base: checkRuns(1, 100)},
			map[string]error{base + "&page=2": errors.New("HTTP 502")},
			nil, 0, "read acme/tool's checks: HTTP 502", false, []string{base, base + "&page=2"}},
		{"a malformed SHA never reaches a path", "ABC/../x", nil, nil,
			nil, 0, `malformed SHA "ABC/../x" from acme/tool: input error`, true, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeAPI{resp: c.resp, errs: c.errs}
			runs, err := Fetch(t.Context(), f, testRepo, c.sha)
			if c.wantErr != "" {
				if err == nil || err.Error() != c.wantErr || errors.Is(err, ErrInput) != c.wantInput || runs != nil {
					t.Fatalf("Fetch = %v, %v; want nil and %q (input error %v)", runs, err, c.wantErr, c.wantInput)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if len(runs) != c.wantN {
				t.Fatalf("got %d runs, want %d", len(runs), c.wantN)
			}
			if c.wantN > 0 && (runs[0].ID != c.wantIDs[0] || runs[len(runs)-1].ID != c.wantIDs[1] || runs[0].Conclusion != "success") {
				t.Errorf("runs %+v ... %+v, want IDs %v", runs[0], runs[len(runs)-1], c.wantIDs)
			}
			if strings.Join(f.paths, " ") != strings.Join(c.wantPaths, " ") {
				t.Errorf("paths = %q, want %q", f.paths, c.wantPaths)
			}
		})
	}
}

func TestUnacquiredMacOS(t *testing.T) {
	path := "repos/acme/tool/actions/jobs/7"
	cases := []struct {
		name      string
		id        int64
		job       string // "": no such job (404)
		err       error
		want      bool
		wantErr   string
		wantInput bool
	}{
		{"no runner, no steps, a macos label", 7, `{"runner_name": "", "steps": [], "labels": ["macos-15"]}`, nil, true, "", false},
		{"a runner picked it up", 7, `{"runner_name": "GitHub Actions 3", "steps": [], "labels": ["macos-15"]}`, nil, false, "", false},
		{"it ran steps", 7, `{"runner_name": "", "steps": [{}], "labels": ["macos-15"]}`, nil, false, "", false},
		{"not macOS", 7, `{"runner_name": "", "steps": [], "labels": ["ubuntu-latest"]}`, nil, false, "", false},
		{"not an Actions job", 7, "", nil, false, "", false},
		{"the read fails", 7, "", errors.New("HTTP 502"), false, "read acme/tool's job 7: HTTP 502", false},
		{"a job ID that isn't one", -7, "", nil, false, "malformed job ID -7 from acme/tool's check runs: input error", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeAPI{resp: map[string]string{}, errs: map[string]error{}}
			if c.job != "" {
				f.resp[path] = c.job
			}
			if c.err != nil {
				f.errs[path] = c.err
			}
			got, err := UnacquiredMacOS(t.Context(), f, testRepo, c.id)
			if c.wantErr != "" {
				if err == nil || err.Error() != c.wantErr || errors.Is(err, ErrInput) != c.wantInput {
					t.Fatalf("err = %v, want %q (input error %v)", err, c.wantErr, c.wantInput)
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if got != c.want {
				t.Errorf("UnacquiredMacOS = %v, want %v", got, c.want)
			}
			if c.wantInput && len(f.paths) != 0 {
				t.Errorf("read %q for a malformed ID", f.paths)
			}
		})
	}
}

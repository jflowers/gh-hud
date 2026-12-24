package releases

// Task 5.4 of release-walkback-observability (release-planning
// FR-005): a malformed SHA, job ID, or owner/name must fail the walk
// immediately as an input error, before the value reaches a REST
// path. Each test drives NewPlan against a fake that records every
// path it serves, so the malformed value's absence from the record
// proves the guard fired first — and errors.Is(err, errInput) is what
// tells an operator a corrupted upstream response from an outage.

import (
	"errors"
	"strings"
	"testing"
)

// TestPathValidation_MalformedParentSHA: a commit response whose
// parent SHA is "../etc" fails the walk with an input error naming
// the value and the commit it came from, and no path carrying it —
// raw or URL-escaped — is ever requested.
func TestPathValidation_MalformedParentSHA(t *testing.T) {
	f := walkable()
	f.resp["repos/acme/tool/commits/main"] = `{"sha": "` + head + `", "parents": [{"sha": "../etc"}]}`
	_, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if !errors.Is(err, errInput) {
		t.Fatalf("NewPlan = %v, want an input error", err)
	}
	for _, want := range []string{`"../etc"`, "from 1111111", "input error"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to name %q", err, want)
		}
	}
	// The walk failed before the read: the malformed value never
	// reached a path, escaped or not.
	for path := range f.calls {
		if strings.Contains(path, "../etc") || strings.Contains(path, "..%2Fetc") {
			t.Errorf("requested %s: the malformed parent SHA reached a path", path)
		}
	}
}

// TestPathValidation_MalformedJobID: a cancelled check run whose id
// field parses to a value that isn't a job ID — zero, the shape of a
// missing or non-numeric id, or a negative one that renders with a
// sign — fails the walk with an input error, and no actions/jobs path
// is requested. releasable()'s release.yml declares no ci_checks, so
// the gate judges every check run and pays one actions/jobs read per
// cancelled job: the path a malformed job ID would reach.
func TestPathValidation_MalformedJobID(t *testing.T) {
	for _, id := range []string{"0", "-7"} {
		t.Run("id "+id, func(t *testing.T) {
			f := releasable()
			f.resp[runsPath(head)] = `{"check_runs": [
				{"id": ` + id + `, "name": "build (macos-14)", "status": "completed", "conclusion": "cancelled"}]}`
			_, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
			if !errors.Is(err, errInput) {
				t.Fatalf("NewPlan = %v, want an input error", err)
			}
			for _, want := range []string{"malformed job ID " + id, "input error"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %q, want it to name %q", err, want)
				}
			}
			for path := range f.calls {
				if strings.HasPrefix(path, "repos/acme/tool/actions/jobs/") {
					t.Errorf("requested %s: the malformed job ID reached a path", path)
				}
			}
		})
	}
}

// TestPathValidation_MalformedRepo: an owner/name with an embedded
// slash or a dot-segment fails NewPlan immediately with an input
// error, before a single REST call is made.
func TestPathValidation_MalformedRepo(t *testing.T) {
	for _, repo := range []string{"acme/tool/extra", "../acme/tool"} {
		t.Run(repo, func(t *testing.T) {
			f := walkable()
			_, err := NewPlan(t.Context(), f, PlanOptions{Repo: repo})
			if !errors.Is(err, errInput) {
				t.Fatalf("NewPlan = %v, want an input error", err)
			}
			for _, want := range []string{repo, "isn't owner/repo", "input error"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err = %q, want it to name %q", err, want)
				}
			}
			var paths []string
			for path := range f.calls {
				paths = append(paths, path)
			}
			if len(paths) != 0 {
				t.Errorf("NewPlan requested %q, want no REST call: the malformed repo fails first", paths)
			}
		})
	}
}

// TestPathValidation_MalformedListedSHA: a commit response whose own sha
// field is malformed — the listed commit's SHA, the one source the walk
// didn't already validate (parent SHAs it does) — fails the walk with an
// input error the moment the gate builds the check-runs path, and no path
// carrying the value, raw or escaped, is ever requested.
func TestPathValidation_MalformedListedSHA(t *testing.T) {
	f := walkable()
	// HEAD is red, its parent reads fine, and the parent's response names
	// itself "../../evil": the next loop's ciCheck gets that as its SHA.
	f.resp["repos/acme/tool/commits/"+mid] = `{"sha": "../../evil", "parents": [{"sha": "` + green + `"}]}`
	_, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if !errors.Is(err, errInput) {
		t.Fatalf("NewPlan = %v, want an input error", err)
	}
	for _, want := range []string{`"../../evil"`, "malformed SHA", "input error"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("err = %q, want it to name %q", err, want)
		}
	}
	for path := range f.calls {
		if strings.Contains(path, "../") || strings.Contains(path, "..%2F") {
			t.Errorf("requested %s: the malformed listed SHA reached a path", path)
		}
	}
}

// TestPathValidation_ValidRepoShapes pins validRepo's allowlist and bounds
// (release-planning FR-005): the shapes GitHub itself allows — owners with
// alphanumerics and hyphens, names with those plus underscore and dot
// (my_tool, my.repo are real GitHub repos) — and the length bounds owner
// ≤ 39, name ≤ 100, one past each of which fails. The dot-segments "." and
// ".." stay out even though the name shape admits dots: a whole-segment
// dot is a traversal, a dotted name isn't.
func TestPathValidation_ValidRepoShapes(t *testing.T) {
	owner39 := strings.Repeat("a", 39)
	owner40 := strings.Repeat("a", 40)
	name100 := strings.Repeat("n", 100)
	name101 := strings.Repeat("n", 101)
	cases := []struct {
		repo string
		want bool
	}{
		{"acme/tool", true},
		{"a-cme/tool", true},         // hyphens in either segment
		{"acme/my_tool", true},       // underscore: allowed in names
		{"acme/my.repo", true},       // dot inside a name: allowed
		{"acme/tool-2.0_beta", true}, // all four name characters at once
		{owner39 + "/tool", true},    // owner at the bound
		{"acme/" + name100, true},    // name at the bound
		{"ac_me/tool", false},        // underscore: not allowed in owners
		{"ac.me/tool", false},        // dot: not allowed in owners
		{"acme/..", false},           // whole dot-segment
		{"acme/.", false},            // whole dot-segment
		{"acme/", false},             // empty name
		{"/tool", false},             // empty owner
		{owner40 + "/tool", false},   // owner one past the bound
		{"acme/" + name101, false},   // name one past the bound
		{"acme/tool/", false},        // trailing slash: a second cut segment
	}
	for _, c := range cases {
		if got := validRepo(c.repo); got != c.want {
			t.Errorf("validRepo(%q) = %v, want %v", c.repo, got, c.want)
		}
	}
}

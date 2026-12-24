package releases

// Shape validation of the untrusted values a REST path is built from
// (release-planning FR-005): GitHub response fields and caller input
// are shaped, not trusted. Each validator is small and pure; the
// guards that use them sit at the walk's edges, the last point a
// value can be checked before it is interpolated into a request, and
// a malformed value fails the walk as an input error (errInput) so
// an operator can tell a corrupted upstream response from a GitHub
// outage.

import (
	"errors"
	"regexp"
	"strings"
)

// errInput reports a value that failed shape validation before it
// reached a REST path: the walk stopped on malformed input — a
// corrupted GitHub response or a bad caller argument — not on a
// GitHub failure (release-planning FR-005).
var errInput = errors.New("input error")

// shaShape is a full commit SHA as GitHub returns it: exactly 40
// lowercase hex characters. Uppercase hex is never what GitHub sent,
// and a plan's head goes into the compare and check-runs paths as it
// is, so anything but this shape fails as an input error.
var shaShape = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ownerShape is a GitHub owner — a user or org: alphanumerics and hyphens
// only (GitHub allows neither underscore nor dot there), so no slash or
// dot-segment can hide inside one.
var ownerShape = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// nameShape is a GitHub repo name: alphanumerics, hyphens, underscores and
// dots — GitHub allows all four in names (my_tool, my.repo are real repos),
// so the stricter owner shape must not be reused here. "." and ".." are
// excluded separately in validRepo: they are the dot-segments that could
// turn "repos/owner/name/..." into a traversal.
var nameShape = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// validSHA says s is a full commit SHA: 40 hex characters. GitHub
// response fields are untrusted — a malformed value must fail the
// walk as an input error before it reaches a REST path
// (release-planning FR-005).
func validSHA(s string) bool { return shaShape.MatchString(s) }

// validJobID says id renders as a plain integer (fmt %d output, no
// signs or separators) and could be a GitHub job ID: positive. Zero
// is what a missing or non-numeric id field parses to, and a
// negative id renders with a sign; neither is a job ID.
func validJobID(id int64) bool { return id > 0 }

// validRepo says repo is "owner/name" with GitHub-shaped segments: the
// owner alphanumerics and hyphens, the name those plus underscore and dot
// (GitHub allows both in names), no slashes or a second segment hiding in
// either, each within GitHub's length bounds (owner ≤ 39, name ≤ 100).
func validRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	// A second slash means repo isn't owner/name: "a/b/c" and
	// "../a/b" both fail here.
	if !ok || strings.Contains(name, "/") {
		return false
	}
	// A name that is a whole dot-segment would let a crafted repo turn
	// "repos/owner/name/..." into "repos/owner/./..." or ".../../...".
	if name == "." || name == ".." {
		return false
	}
	return ownerShape.MatchString(owner) && len(owner) <= 39 &&
		nameShape.MatchString(name) && len(name) <= 100
}

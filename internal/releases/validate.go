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
	"regexp"
	"strings"

	"github.com/jflowers/gh-hud/internal/ciruns"
)

// errInput reports a value that failed shape validation before it
// reached a REST path: the walk stopped on malformed input — a
// corrupted GitHub response or a bad caller argument — not on a
// GitHub failure (release-planning FR-005). internal/ciruns guards
// the check-run side of the walk with the same error and owns the
// value.
var errInput = ciruns.ErrInput

// ownerShape is a GitHub owner — a user or org: alphanumerics and hyphens
// only (GitHub allows neither underscore nor dot there), so no slash or
// dot-segment can hide inside one.
var ownerShape = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// nameShape is a GitHub repo name: alphanumerics, hyphens, underscores and
// dots — GitHub allows all four in names (my_tool, my.repo are real repos),
// so the stricter owner shape must not be reused here. "." and ".." are
// excluded separately in ValidRepo: they are the dot-segments that could
// turn "repos/owner/name/..." into a traversal.
var nameShape = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// validSHA says s is a full commit SHA: 40 hex characters. GitHub
// response fields are untrusted — a malformed value must fail the
// walk as an input error before it reaches a REST path
// (release-planning FR-005). The shape itself lives in internal/ciruns,
// which guards the check-run side of the walk with it too.
func validSHA(s string) bool { return ciruns.ValidSHA(s) }

// ValidRepo says repo is "owner/name" with GitHub-shaped segments: the
// owner alphanumerics and hyphens, the name those plus underscore and dot
// (GitHub allows both in names), no slashes or a second segment hiding in
// either, each within GitHub's length bounds (owner ≤ 39, name ≤ 100).
// It is the codebase's one repo-shape check, exported so the supervisor's
// read-only gh gate holds its -R values to the same shapes instead of
// re-deriving a second regex (add-claude-code-as-a-supervisor-backend,
// FR-003); a caller that puts the value on an argument vector layers its
// own bounds on top, where that context lives.
func ValidRepo(repo string) bool {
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

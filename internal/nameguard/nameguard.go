// Package nameguard keeps this tool's own name out of the orgs that must
// never see it. The owner decided (2026-12-16) that no repo, issue, PR,
// commit, label or site of the unbound-force or zero-dot-force orgs may
// name this tool or link its repo; each of those repos runs a "Name
// guard" CI workflow that fails on Pattern in a tracked file or a PR's
// title or body. This package is the same check on the way out: every
// text gh-hud writes into a guarded repo — a comment, a review, a PR
// title or body, a commit message, a label description, an issue — goes
// through Check first, and a match refuses the write instead of posting
// it. Learnings the agents wrote are rewritten instead (Scrub), since
// they are the agents' notes rather than gh-hud's own words.
//
// Text in any other repo, this tool's own included, is not screened.
package nameguard

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Orgs are the GitHub owners whose repos must never name this tool.
var Orgs = []string{"unbound-force", "zero-dot-force"}

// Pattern matches the tool's name in every spelling the orgs' Name
// guard workflow refuses: gh-hud, gh_hud, gh hud, ghhud, any case.
var Pattern = regexp.MustCompile(`(?i)gh[-_ ]?hud`)

// Expr is Pattern's expression without the case flag, for shell scripts
// that grep with -i (POSIX ERE).
const Expr = `gh[-_ ]?hud`

// ErrNamed marks a write refused because its text names the tool.
var ErrNamed = errors.New("text names this tool, which this org must never see")

// Guarded reports whether repo ("owner/name", or a bare owner) belongs to
// one of Orgs. GitHub owners are case-insensitive.
func Guarded(repo string) bool {
	owner, _, _ := strings.Cut(strings.TrimSpace(repo), "/")
	for _, o := range Orgs {
		if strings.EqualFold(owner, o) {
			return true
		}
	}
	return false
}

// Names reports whether s names the tool.
func Names(s string) bool { return Pattern.MatchString(s) }

// Check refuses (ErrNamed) when repo is guarded and any of texts names
// the tool; otherwise it answers nil.
func Check(repo string, texts ...string) error {
	if !Guarded(repo) {
		return nil
	}
	for _, t := range texts {
		if m := Pattern.FindString(t); m != "" {
			return fmt.Errorf("%w: %q in text for %s", ErrNamed, m, repo)
		}
	}
	return nil
}

// links are references to the tool's own repo, rewritten whole so no
// "jflowers/the dispatcher#12" is left behind.
var links = regexp.MustCompile(`(?i)(https?://github\.com/)?jflowers/gh[-_ ]?hud(#\d+|/\S*)?`)

// Replacement is what Scrub puts where the name was.
const Replacement = "the dispatcher"

// Scrub rewrites every mention of the tool in s (links to its repo
// first) to Replacement. For agents' notes on their way into a guarded
// repo; gh-hud's own text never names the tool there to begin with.
func Scrub(s string) string {
	s = links.ReplaceAllString(s, Replacement)
	return Pattern.ReplaceAllString(s, Replacement)
}

// ScrubPerl is a perl program doing Scrub's rewrite in place on the files
// named (NUL-separated) on stdin, renaming a file whose path names the
// tool, and printing each resulting path NUL-terminated. A path that is
// a symlink refuses the whole run (lstat before every open): the list
// comes from git ls-files --others, and a link there must never make the
// rewrite touch a file outside .uf/dewey/learnings/. Shell scripts
// that run on fleet machines use it (perl ships with macOS and every
// Linux the fleet runs). It holds no single quote, so it can sit inside
// one.
const ScrubPerl = `local $/ = "\0";
while (my $p = <STDIN>) {
  chomp $p; next if $p eq "";
  lstat($p) or die "stat $p: $!";
  -l _ and die "symlink $p\n";
  open(my $in, "<", $p) or die "read $p: $!"; my $t = do { local $/; <$in> }; close($in);
  my $o = $t;
  $t =~ s{(?:https?://github\.com/)?jflowers/gh[-_ ]?hud(?:#\d+|/\S*)?}{the dispatcher}gi;
  $t =~ s{gh[-_ ]?hud}{the dispatcher}gi;
  if ($t ne $o) { open(my $out, ">", $p) or die "write $p: $!"; print $out $t; close($out); }
  my $n = $p; $n =~ s{gh[-_ ]?hud}{dispatcher}gi;
  if ($n ne $p) { rename($p, $n) or die "rename $p: $!"; }
  print $n, "\0";
}`

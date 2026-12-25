// Package shellquote quotes strings so a POSIX shell reads them as single
// words.
//
// It is the codebase's single implementation of the single-quote escape
// (issue #755, openspec change dedupe-posix-shell-quote): internal/lean's
// Quote, internal/dispatch's shellQuote and shellQuoteTilde,
// internal/slacknotify, and cmd/gh-hud's shellWord all quote through this
// package rather than carrying private copies of the escape, and nothing
// else may reimplement it. Only strings is imported, so any package can
// depend on this one without dragging a heavier graph behind it.
package shellquote

import "strings"

// Quote quotes s so a POSIX shell reads it as exactly one word: s is
// wrapped in single quotes, and an embedded single quote is replaced by
// the four characters
//
//	'\''
//
// (close the quote, an escaped quote, reopen it). POSIX requires that form
// because single quotes preserve the literal value of every character they
// enclose and a single-quote cannot occur within single-quotes (POSIX
// Shell Command Language, Single-Quotes, 2.2.2). The empty string returns
// two quote characters, an empty argument rather than an empty word.
func Quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// QuoteTilde quotes a path like Quote, but keeps a leading ~ or ~/
// unquoted so the (remote) shell expands it to the home directory;
// `cd -- ~/'a b'` expands the tilde while quoting the rest. Anything else
// (an absolute path, ~user, a plain string) is quoted exactly as Quote
// quotes it.
func QuoteTilde(p string) string {
	if p == "~" {
		return "~"
	}
	if strings.HasPrefix(p, "~/") {
		return "~/" + Quote(p[2:])
	}
	return Quote(p)
}

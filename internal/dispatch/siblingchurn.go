package dispatch

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// siblingFile is the sibling-repos file the churn filter covers (DCF-FR-001).
const siblingFile = ".uf/sibling-repos.yaml"

// siblingDidOverlay is the provenance a successful sibling restore appends
// in overlay sweeps: the OV did line parseOverlays records.
const siblingDidOverlay = `; printf 'OV did\t%s\trestore sibling churn in %s\trestore sibling churn\n' "$root" "$root"`

// siblingDidUpkeep is the provenance a successful sibling restore appends
// in checkout upkeep: the UK did line parseUpkeep records.
const siblingDidUpkeep = `; echo "UK did restore sibling churn"`

// siblingChurnAwkProgram runs under every machine's awk, macOS's BSD awk
// included, so it keeps to POSIX awk: decimal constants only (BSD awk
// reads 0x7F as 0 followed by a variable named x7F).
const siblingChurnAwkProgram = `
# This awk program is the shell-side twin of the Go grammar helpers in
# siblingchurn.go (hasControl, isPlainScalar, isSingleQuotedScalar,
# isDoubleQuotedScalar): design.md Decision 5 keeps both implementations
# in lockstep, and TestSiblingChurnAwkParity runs the shared corpus
# through both. When editing one twin, edit the other in the same change.
# The UTF-8 decoders below reject exactly what Go's utf8.ValidString rejects
# (overlong forms, surrogates, over-range forms, truncations): the Go twin
# enforces the same set through its utf8.ValidString gate, so a valid
# codepoint set is normative across both (DCF-FR-004).
# Numeric constants are decimal: BSD awk (macOS) does not parse hex
# literals: it reads one as 0 concatenated with an unset variable, so
# every byte comparison would silently become a string comparison.
BEGIN {
  for (b = 0; b < 256; b++) ord[sprintf("%c", b)] = b
  head_n = 0
  if (head_available == 1) {
    while ((getline line < head_file) > 0) {
      sub(/\r$/, "", line)
      headLines[++head_n] = line
    }
    close(head_file)
  }
  hunk_count = 0
  foundChanged = 0
  hasRemoved = 0
}
function has_control(s,    i, b, b2, b3, b4, cp, clen) {
  for (i = 1; i <= length(s);) {
    b = ord[substr(s, i, 1)]
    if (b <= 127) { cp = b; clen = 1 }
    else if (b >= 194 && b <= 223) {
      if (i + 1 > length(s)) return 1
      b2 = ord[substr(s, i + 1, 1)]
      if (b2 < 128 || b2 > 191) return 1
      cp = (b - 192) * 64 + (b2 - 128); clen = 2
    } else if (b >= 224 && b <= 239) {
      if (i + 2 > length(s)) return 1
      b2 = ord[substr(s, i + 1, 1)]; b3 = ord[substr(s, i + 2, 1)]
      if (b2 < 128 || b2 > 191 || b3 < 128 || b3 > 191) return 1
      if ((b == 224 && b2 < 160) || (b == 237 && b2 > 159)) return 1
      cp = (b - 224) * 4096 + (b2 - 128) * 64 + (b3 - 128); clen = 3
    } else if (b >= 240 && b <= 244) {
      if (i + 3 > length(s)) return 1
      b2 = ord[substr(s, i + 1, 1)]; b3 = ord[substr(s, i + 2, 1)]; b4 = ord[substr(s, i + 3, 1)]
      if (b2 < 128 || b2 > 191 || b3 < 128 || b3 > 191 || b4 < 128 || b4 > 191) return 1
      if ((b == 240 && b2 < 144) || (b == 244 && b2 > 143)) return 1
      cp = (b - 240) * 262144 + (b2 - 128) * 4096 + (b3 - 128) * 64 + (b4 - 128); clen = 4
    } else return 1
    if (cp <= 31 || cp == 127 || (cp >= 128 && cp <= 159)) return 1
    i += clen
  }
  return 0
}
function trim_left(s) { sub(/^[ \t]+/, "", s); return s }
function trim_right(s) { sub(/[ \t]+$/, "", s); return s }
function trim(s) { gsub(/^[ \t]+/, "", s); gsub(/[ \t]+$/, "", s); return s }
function indent_of(line,    i, c, cnt) {
  cnt = 0
  for (i = 1; i <= length(line); i++) {
    c = substr(line, i, 1)
    if (c == " " || c == "\t") cnt++
    else break
  }
  return cnt
}
function codepoint_count(s,    i, b, b2, b3, b4, clen, cnt) {
  cnt = 0
  for (i = 1; i <= length(s);) {
    b = ord[substr(s, i, 1)]
    if (b <= 127) clen = 1
    else if (b >= 194 && b <= 223) {
      if (i + 1 > length(s)) return -1
      b2 = ord[substr(s, i + 1, 1)]
      if (b2 < 128 || b2 > 191) return -1
      clen = 2
    } else if (b >= 224 && b <= 239) {
      if (i + 2 > length(s)) return -1
      b2 = ord[substr(s, i + 1, 1)]; b3 = ord[substr(s, i + 2, 1)]
      if (b2 < 128 || b2 > 191 || b3 < 128 || b3 > 191) return -1
      if ((b == 224 && b2 < 160) || (b == 237 && b2 > 159)) return -1
      clen = 3
    } else if (b >= 240 && b <= 244) {
      if (i + 3 > length(s)) return -1
      b2 = ord[substr(s, i + 1, 1)]; b3 = ord[substr(s, i + 2, 1)]; b4 = ord[substr(s, i + 3, 1)]
      if (b2 < 128 || b2 > 191 || b3 < 128 || b3 > 191 || b4 < 128 || b4 > 191) return -1
      if ((b == 240 && b2 < 144) || (b == 244 && b2 > 143)) return -1
      clen = 4
    } else return -1
    cnt++; i += clen
  }
  return cnt
}
function is_plain(s,    first, prefix, t, cnt) {
  if (s == "") return 0
  cnt = codepoint_count(s); if (cnt == -1 || cnt == 0 || cnt > 4096) return 0
  if (has_control(s)) return 0
  first = substr(s, 1, 1)
  if (first == "'" || first == "\"" || first == "&" || first == "*" || first == "!" || first == "%" || first == "@" || first == sprintf("%c", 96) || first == "{" || first == "[" || first == "|" || first == ">" || first == "#") return 0
  if (length(s) >= 2) {
    prefix = substr(s, 1, 2)
    if (prefix == "- " || prefix == "? " || prefix == ": ") return 0
  }
  if (index(s, ": ") > 0) return 0
  if (substr(s, length(s), 1) == ":") return 0
  if (s == "<<") return 0
  if (substr(s, 1, 1) == "&" || substr(s, 1, 1) == "*" || substr(s, 1, 1) == "!") return 0
  t = s
  gsub(/^[ \t]+/, "", t); gsub(/[ \t]+$/, "", t)
  if ((substr(t, 1, 1) == "[" && substr(t, length(t), 1) == "]") || (substr(t, 1, 1) == "{" && substr(t, length(t), 1) == "}")) return 0
  return 1
}
function is_single_quoted(s,    inner, i, c, b, b2, b3, b4, cp, clen, decoded) {
  if (length(s) < 2) return 0
  if (substr(s, 1, 1) != "'" || substr(s, length(s), 1) != "'") return 0
  inner = substr(s, 2, length(s) - 2)
  if (inner == "") return 0
  decoded = 0
  for (i = 1; i <= length(inner);) {
    c = substr(inner, i, 1)
    if (c == "'") {
      if (i + 1 > length(inner) || substr(inner, i + 1, 1) != "'") return 0
      decoded++; i += 2; continue
    }
    b = ord[c]
    if (b <= 127) { cp = b; clen = 1 }
    else if (b >= 194 && b <= 223) {
      if (i + 1 > length(inner)) return 0
      b2 = ord[substr(inner, i + 1, 1)]
      if (b2 < 128 || b2 > 191) return 0
      cp = (b - 192) * 64 + (b2 - 128); clen = 2
    } else if (b >= 224 && b <= 239) {
      if (i + 2 > length(inner)) return 0
      b2 = ord[substr(inner, i + 1, 1)]; b3 = ord[substr(inner, i + 2, 1)]
      if (b2 < 128 || b2 > 191 || b3 < 128 || b3 > 191) return 0
      if ((b == 224 && b2 < 160) || (b == 237 && b2 > 159)) return 0
      cp = (b - 224) * 4096 + (b2 - 128) * 64 + (b3 - 128); clen = 3
    } else if (b >= 240 && b <= 244) {
      if (i + 3 > length(inner)) return 0
      b2 = ord[substr(inner, i + 1, 1)]; b3 = ord[substr(inner, i + 2, 1)]; b4 = ord[substr(inner, i + 3, 1)]
      if (b2 < 128 || b2 > 191 || b3 < 128 || b3 > 191 || b4 < 128 || b4 > 191) return 0
      if ((b == 240 && b2 < 144) || (b == 244 && b2 > 143)) return 0
      cp = (b - 240) * 262144 + (b2 - 128) * 4096 + (b3 - 128) * 64 + (b4 - 128); clen = 4
    } else return 0
    if (cp <= 31 || cp == 127 || (cp >= 128 && cp <= 159)) return 0
    decoded++; i += clen
  }
  if (decoded == 0 || decoded > 4096) return 0
  return 1
}
function is_double_quoted(s,    inner, i, c, b, b2, b3, b4, cp, clen, decoded, nxt) {
  if (length(s) < 2) return 0
  if (substr(s, 1, 1) != "\"" || substr(s, length(s), 1) != "\"") return 0
  inner = substr(s, 2, length(s) - 2)
  if (inner == "") return 0
  decoded = 0
  for (i = 1; i <= length(inner);) {
    c = substr(inner, i, 1)
    if (c == "\\") {
      if (i + 1 > length(inner)) return 0
      nxt = substr(inner, i + 1, 1)
      if (nxt != "\"" && nxt != "\\") return 0
      decoded++; i += 2; continue
    }
    if (c == "\"") return 0
    b = ord[c]
    if (b <= 127) { cp = b; clen = 1 }
    else if (b >= 194 && b <= 223) {
      if (i + 1 > length(inner)) return 0
      b2 = ord[substr(inner, i + 1, 1)]
      if (b2 < 128 || b2 > 191) return 0
      cp = (b - 192) * 64 + (b2 - 128); clen = 2
    } else if (b >= 224 && b <= 239) {
      if (i + 2 > length(inner)) return 0
      b2 = ord[substr(inner, i + 1, 1)]; b3 = ord[substr(inner, i + 2, 1)]
      if (b2 < 128 || b2 > 191 || b3 < 128 || b3 > 191) return 0
      if ((b == 224 && b2 < 160) || (b == 237 && b2 > 159)) return 0
      cp = (b - 224) * 4096 + (b2 - 128) * 64 + (b3 - 128); clen = 3
    } else if (b >= 240 && b <= 244) {
      if (i + 3 > length(inner)) return 0
      b2 = ord[substr(inner, i + 1, 1)]; b3 = ord[substr(inner, i + 2, 1)]; b4 = ord[substr(inner, i + 3, 1)]
      if (b2 < 128 || b2 > 191 || b3 < 128 || b3 > 191 || b4 < 128 || b4 > 191) return 0
      if ((b == 240 && b2 < 144) || (b == 244 && b2 > 143)) return 0
      cp = (b - 240) * 262144 + (b2 - 128) * 4096 + (b3 - 128) * 64 + (b4 - 128); clen = 4
    } else return 0
    if (cp <= 31 || cp == 127 || (cp >= 128 && cp <= 159)) return 0
    decoded++; i += clen
  }
  if (decoded == 0 || decoded > 4096) return 0
  return 1
}
function is_sibling_scalar(s) {
  if (s == "") return 0
  if (is_single_quoted(s) || is_double_quoted(s)) return 1
  if (is_plain(s)) return 1
  return 0
}
function is_mapping_key(line,    content, ind, colon, after, trimmedAfter, key) {
  sub(/\r$/, "", line)
  ind = indent_of(line)
  content = trim_left(line)
  if (content == "") return 0
  if (substr(content, 1, 1) == "#") return 0
  if (substr(content, 1, 1) == "-") {
    if (length(content) == 1) return 0
    if (substr(content, 2, 1) == " " || substr(content, 2, 1) == "\t") {
      content = trim_left(substr(content, 2))
      if (content == "") return 0
      if (substr(content, 1, 1) == "#") return 0
    } else return 0
  }
  colon = index(content, ":")
  if (colon == 0) return 0
  after = substr(content, colon + 1)
  if (after == "") {
    key = trim(substr(content, 1, colon - 1))
    if (key == "") return 0
    mapping_key = key; mapping_hasValue = 0; mapping_indent = ind; return 1
  }
  if (substr(after, 1, 1) == " " || substr(after, 1, 1) == "\t") {
    trimmedAfter = trim(after)
    if (trimmedAfter == "") { key = trim(substr(content, 1, colon - 1)); mapping_key = key; mapping_hasValue = 0; mapping_indent = ind; return 1 }
    if (substr(trimmedAfter, 1, 1) == "#") { key = trim(substr(content, 1, colon - 1)); mapping_key = key; mapping_hasValue = 0; mapping_indent = ind; return 1 }
    key = trim(substr(content, 1, colon - 1)); mapping_key = key; mapping_hasValue = 1; mapping_indent = ind; return 1
  }
  return 0
}
function is_skippable(line,    trimmed, content) {
  sub(/\r$/, "", line)
  trimmed = trim(line)
  if (trimmed == "") return 1
  content = trim_left(line)
  if (content != "" && substr(content, 1, 1) == "#") return 1
  if (substr(content, 1, 1) == "-") {
    if (is_mapping_key(line)) return 0
    if (length(content) >= 2 && (substr(content, 2, 1) == " " || substr(content, 2, 1) == "\t")) return 1
    if (length(content) == 1) return 1
  }
  return 0
}
function parse_added_entry(raw,    ind, trimmed, afterDash, scalar) {
  sub(/\r$/, "", raw)
  ind = indent_of(raw)
  trimmed = trim_left(raw)
  if (substr(trimmed, 1, 1) != "-") return 0
  afterDash = substr(trimmed, 2)
  afterDash = trim_left(afterDash)
  if (afterDash == "") return 0
  scalar = trim(afterDash)
  if (scalar == "") return 0
  if (!is_sibling_scalar(scalar)) return 0
  parsed_indent = ind; parsed_scalar = scalar; return 1
}
{
  line = $0
  if (substr(line, 1, 9) == "diff --git" || substr(line, 1, 6) == "index " || substr(line, 1, 4) == "--- " || substr(line, 1, 4) == "+++ ") next
  if (substr(line, 1, 2) == "@@") {
    hunk_count++
    dash = index(line, "-")
    if (dash > 0) {
      tmp = substr(line, dash + 1)
      numStr = ""
      for (ii = 1; ii <= length(tmp); ii++) {
        c = substr(tmp, ii, 1)
        if (c >= "0" && c <= "9") numStr = numStr c
        else break
      }
      oldStart[hunk_count] = numStr + 0
    } else oldStart[hunk_count] = 0
    lineCount[hunk_count] = 0
    next
  }
  if (hunk_count == 0) next
  if (substr(line, 1, 1) == "+" && substr(line, 1, 3) != "+++") {
    content = substr(line, 2)
    lineCount[hunk_count]++
    idx = lineCount[hunk_count]
    kind[hunk_count, idx] = "added"
    raw[hunk_count, idx] = content
    foundChanged = 1
    next
  }
  if (substr(line, 1, 1) == "-" && substr(line, 1, 3) != "---") {
    content = substr(line, 2)
    lineCount[hunk_count]++
    idx = lineCount[hunk_count]
    kind[hunk_count, idx] = "removed"
    raw[hunk_count, idx] = content
    foundChanged = 1
    hasRemoved = 1
    next
  }
  if (substr(line, 1, 1) == " ") {
    content = substr(line, 2)
    lineCount[hunk_count]++
    idx = lineCount[hunk_count]
    kind[hunk_count, idx] = "context"
    raw[hunk_count, idx] = content
    next
  }
  if (line == "") next
  if (substr(line, 1, 1) == "\\") next
}
END {
  if (!foundChanged) exit 1
  if (hasRemoved) exit 1
  for (hi = 1; hi <= hunk_count; hi++) {
    for (li = 1; li <= lineCount[hi]; li++) {
      if (kind[hi, li] != "added") continue
      if (!parse_added_entry(raw[hi, li])) exit 1
      curIndent = parsed_indent
      foundKey = 0
      for (j = li - 1; j >= 1; j--) {
        if (kind[hi, j] != "context" && kind[hi, j] != "removed") continue
        cand = raw[hi, j]
        if (is_skippable(cand)) continue
        if (is_mapping_key(cand)) {
          if (mapping_indent <= curIndent) { foundKey = 1; keyName = mapping_key; hasVal = mapping_hasValue; break }
        }
      }
      if (foundKey) {
        if (keyName != "local_paths" || hasVal) exit 1
      } else {
        if (head_available != 1) exit 1
        limit = oldStart[hi] - 1
        if (limit < 0) limit = 0
        if (limit > head_n) limit = head_n
        for (k = limit; k >= 1; k--) {
          cand = headLines[k]
          if (is_skippable(cand)) continue
          if (is_mapping_key(cand)) {
            if (mapping_indent <= curIndent) { foundKey = 1; keyName = mapping_key; hasVal = mapping_hasValue; break }
          }
        }
        if (!foundKey) exit 1
        if (keyName != "local_paths" || hasVal) exit 1
      }
    }
  }
  exit 0
}
`

// gitCVariable extracts the shell variable reference from a gitC argument
// that is either empty or the fixed literal `-C "<var>" ` (trailing space
// included). It returns the reference ("$o" or "${o}") without the -C
// wrapper, and false when gitC takes any other shape: restoreSiblingScript
// embeds gitC verbatim into generated shell, so anything but the two
// known-good forms is refused rather than sanitized (DCF-FR-008 fixed
// argument lists). Callers treat a false return as a programming error.
func gitCVariable(gitC string) (string, bool) {
	if gitC == "" {
		return "", true
	}
	rest, ok := strings.CutPrefix(gitC, `-C "`)
	if !ok {
		return "", false
	}
	rest, ok = strings.CutSuffix(rest, `" `)
	if !ok || !strings.HasPrefix(rest, "$") {
		return "", false
	}
	name := rest[1:]
	if strings.HasPrefix(name, "{") {
		if !strings.HasSuffix(name, "}") {
			return "", false
		}
		name = name[1 : len(name)-1]
	}
	if name == "" {
		return "", false
	}
	for i, r := range name {
		letter := r == '_' || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		digit := r >= '0' && r <= '9'
		if !letter && (!digit || i == 0) {
			return "", false
		}
	}
	return rest, true
}

// restoreSiblingScript restores .uf/sibling-repos.yaml only when the
// DCF-FR-007 path-safety verification passes and the predicate holds.
// It generates shell with path-safety verification (`[ -e ]` then
// realpath, which behaves alike under BSD and GNU realpath; BSD realpath
// has no -e flag), narrow
// predicate check for purely added local_paths lines, fixed relative-path
// git checkout HEAD -- for the sibling file (no git clean), and
// post-restore re-verification, all invoked with fixed argument list
// (no interpolation of diff content per DCF-FR-008).
//
// gitC must be empty (restore in the current directory) or the fixed
// literal `-C "<var>" ` naming the overlay loop variable; anything else
// is a caller bug and panics (CS-005 sanctions panic for programming
// errors, and this is one). didMid is provenance appended to the success
// arm only, so a did line is emitted exactly when a restore happened:
// empty for silent surfaces, siblingDidOverlay for overlay sweeps,
// siblingDidUpkeep for checkout upkeep.
func restoreSiblingScript(gitC, didMid string) string {
	root, ok := gitCVariable(gitC)
	if !ok {
		panic(fmt.Sprintf("restoreSiblingScript: gitC %q must be empty or the `-C \"<var>\" ` literal form", gitC))
	}
	rootExpr := `root="."`
	if root != "" {
		rootExpr = `root="` + root + `"`
	}
	verifyInitial := "sibling_failed=0; orig=$({ [ -e \"$root/" + siblingFile + "\" ] && realpath \"$root/" + siblingFile + "\"; } 2>/dev/null) || { echo \"sibling restore verification failed: $root: verification: realpath\" >&2; sibling_failed=1; }; " +
		"expected=$({ [ -e \"$root\" ] && realpath \"$root\"; } 2>/dev/null)/" + siblingFile + "; [ \"$orig\" = \"$expected\" ] || { echo \"sibling restore verification failed: $root: verification: outside root\" >&2; sibling_failed=1; }; " +
		"[ -f \"$orig\" ] || { echo \"sibling restore verification failed: $root: verification: not regular\" >&2; sibling_failed=1; }; " +
		"case \"$orig\" in *\"..\"*) echo \"sibling restore verification failed: $root: verification: contains ..\" >&2; sibling_failed=1;; esac; "
	verifyRe := "orig2=$({ [ -e \"$root/" + siblingFile + "\" ] && realpath \"$root/" + siblingFile + "\"; } 2>/dev/null) || { echo \"sibling restore re-verification failed: $root: re-verification: realpath\" >&2; }; " +
		"expected2=$({ [ -e \"$root\" ] && realpath \"$root\"; } 2>/dev/null)/" + siblingFile + "; [ \"$orig2\" = \"$expected2\" ] || { echo \"sibling restore re-verification failed: $root: re-verification: outside root\" >&2; }; " +
		"[ -f \"$orig2\" ] || echo \"sibling restore re-verification failed: $root: re-verification: not regular\" >&2; " +
		"case \"$orig2\" in *\"..\"*) echo \"sibling restore re-verification failed: $root: re-verification: contains ..\" >&2;; esac; "
	return rootExpr + "; " +
		verifyInitial +
		"if [ \"$sibling_failed\" -eq 0 ]; then " +
		"tmpdiff=$(mktemp 2>/dev/null) || { echo \"sibling restore verification failed: $root: verification: mktemp\" >&2; sibling_failed=1; }; " +
		"if [ \"$sibling_failed\" -eq 0 ]; then tmphead=$(mktemp 2>/dev/null) || { echo \"sibling restore verification failed: $root: verification: mktemp\" >&2; sibling_failed=1; }; fi; " +
		"if [ \"$sibling_failed\" -eq 0 ]; then " +
		"if ! git " + gitC + "diff HEAD -- " + siblingFile + " >\"$tmpdiff\" 2>/dev/null; then " +
		"echo \"sibling restore failed: $root: predicate: unobtainable diff\" >&2; echo \"sibling restore: $root: predicate false: unobtainable diff\" >&2; " +
		"else " +
		"if git " + gitC + "show HEAD:" + siblingFile + " >\"$tmphead\" 2>/dev/null; then head_available=1; else head_available=0; : >\"$tmphead\"; fi; " +
		"if LC_ALL=C awk -v head_file=\"$tmphead\" -v head_available=\"$head_available\" -v root=\"$root\" -f - \"$tmpdiff\" <<'AWK_EOF'\n" + siblingChurnAwkProgram + "\nAWK_EOF\n" +
		"then git " + gitC + "checkout HEAD -- " + siblingFile + " 2>/dev/null && { echo \"sibling restore: $root: restored: predicate true\"" + didMid + "; " + verifyRe + "} || echo \"sibling restore failed: $root: restore: checkout failed\" >&2; " +
		"else echo \"sibling restore: $root: predicate false\" >&2; fi; " +
		"fi; rm -f \"$tmpdiff\" \"$tmphead\"; " +
		"fi; fi"
}

// verifySiblingPath implements DCF-FR-007 path-safety verification.
// It resolves <root>/.uf/sibling-repos.yaml with symlink-resolving
// canonicalization against the operating root, requires the resolved path
// to equal the resolution of <root> joined with siblingFile exactly, and
// requires the resolved file to be a regular file. Exact equality of two
// canonical (EvalSymlinks + Clean) paths subsumes any ".." traversal — a
// canonical path contains no ".." segments — so no separate segment scan
// is needed. Every resolution or stat failure is verification failure.
func verifySiblingPath(root string) error {
	rootEval, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve root: %w", err)
	}
	rootEval = filepath.Clean(rootEval)
	siblingPath := filepath.Join(root, siblingFile)
	info, err := os.Lstat(siblingPath)
	if err != nil {
		return fmt.Errorf("lstat sibling file: %w", err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("sibling file is symlink: %s", siblingPath)
	}
	sibEval, err := filepath.EvalSymlinks(siblingPath)
	if err != nil {
		return fmt.Errorf("resolve sibling file: %w", err)
	}
	sibEval = filepath.Clean(sibEval)
	expected := filepath.Join(rootEval, siblingFile)
	expected = filepath.Clean(expected)
	if sibEval != expected {
		return fmt.Errorf("sibling file outside root: got %s want %s", sibEval, expected)
	}
	st, err := os.Stat(sibEval)
	if err != nil {
		return fmt.Errorf("stat sibling file: %w", err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("sibling file not regular: %s", sibEval)
	}
	return nil
}

// The scalar grammar helpers below (hasControl, isPlainScalar,
// isSingleQuotedScalar, isDoubleQuotedScalar, isSiblingScalar) are the Go
// twin of siblingChurnAwkProgram's has_control, is_plain, is_single_quoted
// and is_double_quoted functions above: design.md Decision 5 keeps both
// implementations in lockstep, and TestSiblingChurnAwkParity runs the
// shared corpus through both. When editing one twin, edit the other in the
// same change.

// hasControl reports whether s contains control characters per DCF-FR-004.
func hasControl(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F || (r >= 0x80 && r <= 0x9F) {
			return true
		}
	}
	return false
}

// isPlainScalar validates the plain scalar form per DCF-FR-004.
func isPlainScalar(s string) bool {
	if s == "" {
		return false
	}
	if len([]rune(s)) > 4096 {
		return false
	}
	if hasControl(s) {
		return false
	}
	if len(s) > 0 {
		c := s[0]
		if strings.ContainsRune("'\"&*!%@`{|[>#", rune(c)) {
			return false
		}
	}
	if len(s) >= 2 {
		prefix := s[:2]
		if prefix == "- " || prefix == "? " || prefix == ": " {
			return false
		}
	}
	if strings.Contains(s, ": ") {
		return false
	}
	if strings.HasSuffix(s, ":") {
		return false
	}
	if s == "<<" {
		return false
	}
	if strings.HasPrefix(s, "&") || strings.HasPrefix(s, "*") || strings.HasPrefix(s, "!") {
		return false
	}
	trim := strings.TrimSpace(s)
	if (strings.HasPrefix(trim, "[") && strings.HasSuffix(trim, "]")) || (strings.HasPrefix(trim, "{") && strings.HasSuffix(trim, "}")) {
		return false
	}
	return true
}

// isSingleQuotedScalar validates single-quoted form per DCF-FR-004.
func isSingleQuotedScalar(s string) bool {
	if len(s) < 2 {
		return false
	}
	if s[0] != '\'' || s[len(s)-1] != '\'' {
		return false
	}
	inner := s[1 : len(s)-1]
	if inner == "" {
		return false
	}
	runes := []rune(inner)
	decodedLen := 0
	for i := 0; i < len(runes); {
		r := runes[i]
		if r <= 0x1F || r == 0x7F || (r >= 0x80 && r <= 0x9F) {
			return false
		}
		if r == '\'' {
			if i+1 >= len(runes) || runes[i+1] != '\'' {
				return false
			}
			decodedLen++
			i += 2
			continue
		}
		decodedLen++
		i++
	}
	if decodedLen == 0 || decodedLen > 4096 {
		return false
	}
	return true
}

// isDoubleQuotedScalar validates double-quoted form per DCF-FR-004.
func isDoubleQuotedScalar(s string) bool {
	if len(s) < 2 {
		return false
	}
	if s[0] != '"' || s[len(s)-1] != '"' {
		return false
	}
	inner := s[1 : len(s)-1]
	if inner == "" {
		return false
	}
	runes := []rune(inner)
	decodedLen := 0
	for i := 0; i < len(runes); {
		r := runes[i]
		if r <= 0x1F || r == 0x7F || (r >= 0x80 && r <= 0x9F) {
			return false
		}
		if r == '\\' {
			if i+1 >= len(runes) {
				return false
			}
			next := runes[i+1]
			if next != '"' && next != '\\' {
				return false
			}
			decodedLen++
			i += 2
			continue
		}
		if r == '"' {
			return false
		}
		decodedLen++
		i++
	}
	if decodedLen == 0 || decodedLen > 4096 {
		return false
	}
	return true
}

// isSiblingScalar matches scalar against normative grammar (plain, single-quoted, double-quoted)
// with charset, escape, and 4096 bounds.
func isSiblingScalar(s string) bool {
	if s == "" {
		return false
	}
	if isSingleQuotedScalar(s) || isDoubleQuotedScalar(s) {
		return true
	}
	if isPlainScalar(s) {
		return true
	}
	return false
}

// parseAddedEntry checks whether a diff-added line's content (after the diff '+')
// is a valid added local_paths entry.
func parseAddedEntry(raw string) (int, string, bool) {
	raw = strings.TrimSuffix(raw, "\r")
	indent := 0
	for _, ch := range raw {
		if ch == ' ' || ch == '\t' {
			indent++
		} else {
			break
		}
	}
	trimmed := strings.TrimLeft(raw, " \t")
	if !strings.HasPrefix(trimmed, "-") {
		return 0, "", false
	}
	afterDash := trimmed[1:]
	afterDash = strings.TrimLeft(afterDash, " \t")
	if afterDash == "" {
		return 0, "", false
	}
	scalar := strings.TrimSpace(afterDash)
	if scalar == "" {
		return 0, "", false
	}
	if !isSiblingScalar(scalar) {
		return 0, "", false
	}
	return indent, scalar, true
}

// isMappingKeyLine checks if line is a mapping-key line per DCF-FR-004.
func isMappingKeyLine(line string) (string, bool, bool, int) {
	line = strings.TrimSuffix(line, "\r")
	indent := 0
	for _, ch := range line {
		if ch == ' ' || ch == '\t' {
			indent++
		} else {
			break
		}
	}
	content := strings.TrimLeft(line, " \t")
	if content == "" {
		return "", false, false, indent
	}
	if content[0] == '#' {
		return "", false, false, indent
	}
	if strings.HasPrefix(content, "-") {
		if len(content) == 1 {
			return "", false, false, indent
		}
		if content[1] == ' ' || content[1] == '\t' {
			content = strings.TrimLeft(content[1:], " \t")
			if content == "" {
				return "", false, false, indent
			}
			if content[0] == '#' {
				return "", false, false, indent
			}
		} else {
			return "", false, false, indent
		}
	}
	colonIdx := strings.Index(content, ":")
	if colonIdx == -1 {
		return "", false, false, indent
	}
	afterColon := content[colonIdx+1:]
	var hasValue bool
	switch {
	case afterColon == "":
		hasValue = false
	case afterColon[0] == ' ' || afterColon[0] == '\t':
		trimmedAfter := strings.TrimSpace(afterColon)
		switch {
		case trimmedAfter == "":
			hasValue = false
		case strings.HasPrefix(trimmedAfter, "#"):
			hasValue = false
		default:
			hasValue = true
		}
	default:
		return "", false, false, indent
	}
	key := strings.TrimSpace(content[:colonIdx])
	if key == "" {
		return "", false, false, indent
	}
	return key, true, hasValue, indent
}

// isSkippableLine reports whether pre-image line should be skipped during upward walk.
func isSkippableLine(line string) bool {
	line = strings.TrimSuffix(line, "\r")
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return true
	}
	content := strings.TrimLeft(line, " \t")
	if content != "" && content[0] == '#' {
		return true
	}
	if strings.HasPrefix(content, "-") {
		_, isKey, _, _ := isMappingKeyLine(line)
		if !isKey {
			if len(content) >= 2 && (content[1] == ' ' || content[1] == '\t') {
				return true
			}
			if len(content) == 1 {
				return true
			}
		}
	}
	return false
}

// siblingChurnFromDiff evaluates diff output per DCF-FR-004 purely.
func siblingChurnFromDiff(diffText string, headText string, headAvailable bool) bool {
	if strings.TrimSpace(diffText) == "" {
		return false
	}
	rawLines := strings.Split(diffText, "\n")
	type hunkInfo struct {
		oldStart int
		lines    []struct {
			kind string
			raw  string
		}
	}
	var hunks []hunkInfo
	curHunk := -1
	foundChanged := false
	hasRemoved := false
	for _, raw := range rawLines {
		line := raw
		if strings.HasPrefix(line, "diff --git") || strings.HasPrefix(line, "index ") || strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") {
			continue
		}
		if strings.HasPrefix(line, "@@") {
			hunks = append(hunks, hunkInfo{})
			curHunk = len(hunks) - 1
			dashIdx := strings.Index(line, "-")
			if dashIdx != -1 {
				afterDash := line[dashIdx+1:]
				end := strings.IndexAny(afterDash, ", ")
				var numStr string
				if end == -1 {
					numStr = afterDash
				} else {
					numStr = afterDash[:end]
				}
				var oldStart int
				if _, err := fmt.Sscan(numStr, &oldStart); err != nil {
					return false
				}
				hunks[curHunk].oldStart = oldStart
			}
			continue
		}
		if curHunk == -1 {
			continue
		}
		switch {
		case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
			content := line[1:]
			hunks[curHunk].lines = append(hunks[curHunk].lines, struct {
				kind string
				raw  string
			}{kind: "added", raw: content})
			foundChanged = true
		case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
			content := line[1:]
			hunks[curHunk].lines = append(hunks[curHunk].lines, struct {
				kind string
				raw  string
			}{kind: "removed", raw: content})
			hasRemoved = true
			foundChanged = true
		case strings.HasPrefix(line, " "):
			content := line[1:]
			hunks[curHunk].lines = append(hunks[curHunk].lines, struct {
				kind string
				raw  string
			}{kind: "context", raw: content})
		case line == "":
			continue
		case len(line) > 0 && line[0] == '\\':
			continue
		}
	}
	if !foundChanged {
		return false
	}
	if hasRemoved {
		return false
	}
	var headLines []string
	if headAvailable {
		headLines = strings.Split(headText, "\n")
	}
	for _, h := range hunks {
		for idx, hl := range h.lines {
			if hl.kind != "added" {
				continue
			}
			indent, scalar, ok := parseAddedEntry(hl.raw)
			if !ok {
				return false
			}
			// YAML scalars are UTF-8; ambiguity is never churn (DCF-FR-004 fail-closed)
			if !utf8.ValidString(scalar) {
				return false
			}
			foundKey := false
			var foundKeyName string
			var foundHasValue bool
			checkLine := func(candidate string) (bool, string, bool, int) {
				if isSkippableLine(candidate) {
					return false, "", false, 0
				}
				k, isKey, hasVal, ind := isMappingKeyLine(candidate)
				if isKey {
					return true, k, hasVal, ind
				}
				return false, "", false, 0
			}
			for j := idx - 1; j >= 0; j-- {
				prev := h.lines[j]
				if prev.kind != "context" && prev.kind != "removed" {
					continue
				}
				isKey, k, hasVal, ind := checkLine(prev.raw)
				if !isKey {
					continue
				}
				if ind <= indent {
					foundKey = true
					foundKeyName = k
					foundHasValue = hasVal
					break
				}
			}
			if foundKey {
				if foundKeyName != "local_paths" || foundHasValue {
					return false
				}
			} else {
				if !headAvailable {
					return false
				}
				limit := h.oldStart - 1
				if limit < 0 {
					limit = 0
				}
				if limit > len(headLines) {
					limit = len(headLines)
				}
				for k := limit - 1; k >= 0; k-- {
					candidate := headLines[k]
					isKey, keyName, hasVal, ind := checkLine(candidate)
					if !isKey {
						continue
					}
					if ind <= indent {
						foundKey = true
						foundKeyName = keyName
						foundHasValue = hasVal
						break
					}
				}
				if !foundKey {
					return false
				}
				if foundKeyName != "local_paths" || foundHasValue {
					return false
				}
			}
		}
	}
	return true
}

// gitDiffHEAD runs fixed-path fixed-argument git diff (DCF-FR-008) and returns output.
func gitDiffHEAD(root string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "diff", "HEAD", "--", siblingFile)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git diff HEAD: %w: %s", err, string(out))
	}
	return string(out), nil
}

// gitShowHEAD returns committed HEAD content for sibling file via fixed git invocation.
func gitShowHEAD(root string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "show", "HEAD:"+siblingFile)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git show HEAD: %w: %s", err, string(out))
	}
	return string(out), nil
}

// siblingChurn is the churn predicate for .uf/sibling-repos.yaml per DCF-FR-004.
func siblingChurn(root string) bool {
	if err := verifySiblingPath(root); err != nil {
		return false
	}
	diff, err := gitDiffHEAD(root)
	if err != nil {
		return false
	}
	headText, headErr := gitShowHEAD(root)
	headAvailable := headErr == nil
	if !headAvailable {
		headText = ""
	}
	return siblingChurnFromDiff(diff, headText, headAvailable)
}

// siblingStatusLine reports whether a porcelain line is for siblingFile.
func siblingStatusLine(line string) bool {
	_, path, ok := strings.Cut(strings.TrimSpace(line), " ")
	if !ok {
		return false
	}
	path = strings.TrimLeft(path, " ")
	if strings.Contains(path, " -> ") {
		parts := strings.Split(path, " -> ")
		path = strings.TrimSpace(parts[len(parts)-1])
	}
	return path == siblingFile || strings.HasSuffix(path, "/"+siblingFile)
}

package epic

// Written rules: an epic planned from its structure has no planner to read
// its constraints, so they come from a section the body labels as its rules
// ("## Rules", "**Rules for every piece**"), one rule per list item.

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var (
	// rulesLabel is the text of a line that opens a rules section.
	rulesLabel = regexp.MustCompile(`(?i)^rules(?: for (?:every|each|all)\b.*)?[.:]?$`)
	// headingLine and boldLine match the lines that label a section: an ATX
	// heading, and a line that starts in bold at the margin.
	headingLine = regexp.MustCompile(`^ {0,3}(#{1,6})\s+(.*?)\s*#*$`)
	boldLine    = regexp.MustCompile(`^\*\*([^*]+)\*\*(.*)$`)
	// listItem captures an item's indent and its text, less any checkbox.
	listItem    = regexp.MustCompile(`^(\s*)(?:[-*+]|\d{1,9}[.)])\s+(?:\[[ xX]\]\s+)?(\S.*)$`)
	fenceLine   = regexp.MustCompile("^\\s*(?:```|~~~)")
	htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// boldLevel ranks a bold label below every heading: a heading's section
// keeps the bold labels inside it, while a bold label's ends at the next.
const boldLevel = 7

// sectionLabel reads a line that labels a section: its text, and its level,
// 1 to 6 for a heading and boldLevel for a bold label. Level 0 is any other
// line. A bold label's text is the whole line unless the bold part ends
// like a label, so "**Rules** are hard" doesn't read as "Rules"; rest is
// then the prose that follows it on the line.
func sectionLabel(line string) (level int, text, rest string) {
	if m := headingLine.FindStringSubmatch(line); m != nil {
		return len(m[1]), strings.Trim(m[2], "* "), ""
	}
	m := boldLine.FindStringSubmatch(line)
	if m == nil {
		return 0, "", ""
	}
	if strings.HasSuffix(m[1], ".") || strings.HasSuffix(m[1], ":") {
		return boldLevel, m[1], m[2]
	}
	return boldLevel, m[1] + m[2], ""
}

// ruleReader collects the rules of a body's rules sections, line by line.
type ruleReader struct {
	level  int      // the open rules section's level; 0 outside one
	indent int      // the indent of the list item being read
	open   bool     // the last rule still takes continuation lines
	blank  bool     // the line before was blank
	fenced bool     // inside a code fence
	first  int      // how many rules came before the open section's
	prose  bool     // the open section has text and, so far, no rule
	bad    bool     // a rules section had text but no list
	rules  []string // one per top-level list item
}

// line reads one line of the body.
func (r *ruleReader) line(s string) {
	fence := fenceLine.MatchString(s)
	if !r.fenced && !fence {
		if level, text, rest := sectionLabel(s); level > 0 && r.label(level, text) {
			r.prose = r.level > 0 && rest != ""
			return
		}
	}
	if r.level > 0 {
		r.text(s, r.fenced || fence)
	}
	if fence {
		r.fenced = !r.fenced
	}
}

// label opens or ends a rules section at a label, and reports whether it
// did. A label deeper than the open section is part of it.
func (r *ruleReader) label(level int, text string) bool {
	if r.level > 0 && level > r.level {
		r.open = r.open && level == boldLevel // a heading ends a list item
		return false
	}
	r.end()
	if rulesLabel.MatchString(text) {
		r.level = level
	}
	return true
}

// end closes the open section, if any.
func (r *ruleReader) end() {
	r.bad = r.bad || r.prose
	r.level, r.first = 0, len(r.rules)
	r.open, r.blank, r.prose = false, false, false
}

// text reads a line inside a rules section: a new rule, more of the last
// one (its wrapped lines, nested items and code), or prose around the list.
func (r *ruleReader) text(s string, code bool) {
	s = strings.ReplaceAll(s, "\t", "    ")
	body := strings.TrimSpace(s)
	if body == "" {
		r.blank = true
		return
	}
	indent := len(s) - len(strings.TrimLeft(s, " "))
	nested := r.open && indent >= r.indent+2
	m := listItem.FindStringSubmatch(s)
	switch {
	case m != nil && !nested && !code:
		r.rules = append(r.rules, m[2])
		r.indent, r.open, r.prose = indent, true, false
	case r.open && (nested || code || !r.blank):
		r.rules[len(r.rules)-1] += " " + body
	default:
		r.open = false
		r.prose = len(r.rules) == r.first
	}
	r.blank = false
}

// WrittenRules reads the rules an epic's body states for its pieces: the
// top-level list items under a heading or bold line that says "Rules" or
// "Rules for every (each, all) …". HTML comments are not read. It refuses a
// rules section with text but no list, and rules over a plan's limits,
// rather than leave a rule out.
func WrittenRules(body string) ([]string, error) {
	var r ruleReader
	for _, line := range strings.Split(htmlComment.ReplaceAllString(body, ""), "\n") {
		r.line(strings.TrimRight(line, " \t\r"))
	}
	r.end()
	if r.bad {
		return nil, errors.New("the epic's rules section has no list: write each rule as a list item")
	}
	return checkRules(r.rules)
}

// checkRules puts each rule on one line, drops the empty ones and refuses
// what is over a plan's limits. The errors don't echo a rule: its text is
// data (constitution V).
func checkRules(rules []string) ([]string, error) {
	if len(rules) > maxRules {
		return nil, fmt.Errorf("the plan has %d rules, more than %d", len(rules), maxRules)
	}
	var out []string
	for i, r := range rules {
		r = strings.Join(strings.Fields(r), " ")
		if r == "" {
			continue
		}
		if len(r) > maxRuleLen {
			return nil, fmt.Errorf("a rule is over %d characters: rule %d", maxRuleLen, i+1)
		}
		out = append(out, r)
	}
	return out, nil
}

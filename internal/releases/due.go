package releases

// When a release is due (#550, slice 2 of #548). ship's repos.yaml says,
// per repo, how much unreleased work makes a release due (ship#71):
//
//	release:            # defaults
//	  max_ahead: 20     # unreleased commits that make a release due
//	  max_age: 14d      # age of the oldest unreleased commit that does
//	  min_changes: 1    # feat/fix/perf or breaking commits needed
//	repos:
//	  owner/repo:
//	    release: { max_age: 7d }
//	  owner/other:
//	    release: off    # never due
//
// A repo is due when it has at least min_changes user-facing commits and
// either more than max_ahead unreleased commits or an oldest unreleased
// commit older than max_age. Without a release block the defaults below
// hold. Due only says so: cutting stays a person's call.

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The defaults until repos.yaml sets its own (ship#71).
const (
	DefaultMaxAhead   = 20
	DefaultMaxAge     = 14 * 24 * time.Hour
	DefaultMinChanges = 1
)

// Rules are when a repo's release is due.
type Rules struct {
	Off        bool
	MaxAhead   int
	MaxAge     time.Duration
	MinChanges int
}

// DefaultRules are the rules with no release block anywhere.
func DefaultRules() Rules {
	return Rules{MaxAhead: DefaultMaxAhead, MaxAge: DefaultMaxAge, MinChanges: DefaultMinChanges}
}

// Pending is what the unreleased commits hold, by kind.
type Pending struct {
	Feats    int
	Fixes    int // fix and perf
	Breaking int
	Oldest   time.Time // the oldest unreleased commit's date; zero if unknown
}

// Changes are p's user-facing commits: breaking changes, features and
// fixes, each counted once.
func Changes(p Pending) int { return p.Feats + p.Fixes + p.Breaking }

// tally counts commits by kind.
func tally(commits []Commit) Pending {
	var p Pending
	for _, c := range commits {
		switch {
		case c.Breaking:
			p.Breaking++
		case c.Type == "feat":
			p.Feats++
		case c.Type == "fix" || c.Type == "perf":
			p.Fixes++
		}
	}
	return p
}

// Due reports whether r's release is due at now, and why in a few words
// ("23 commits (over 20); 4 user-facing"). A repo with no release yet, an
// unread compare or rules off is never due.
func Due(r Repo, now time.Time) (bool, string) {
	rules := r.Rules
	if rules.Off || r.Latest == "" || r.Ahead <= 0 {
		return false, ""
	}
	changes := Changes(r.Pending)
	if changes < max(rules.MinChanges, 1) {
		return false, ""
	}
	var why []string
	if rules.MaxAhead > 0 && r.Ahead > rules.MaxAhead {
		why = append(why, fmt.Sprintf("%d commits (over %d)", r.Ahead, rules.MaxAhead))
	}
	if age := now.Sub(r.Pending.Oldest); rules.MaxAge > 0 && !r.Pending.Oldest.IsZero() && age > rules.MaxAge {
		why = append(why, fmt.Sprintf("oldest %s (over %s)", Days(age), Days(rules.MaxAge)))
	}
	if len(why) == 0 {
		return false, ""
	}
	return true, fmt.Sprintf("%s; %d user-facing", strings.Join(why, ", "), changes)
}

// Days is a duration in whole days, or hours under a day: "16d", "5h".
func Days(d time.Duration) string {
	if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// ParseAge reads repos.yaml's durations: a whole number of weeks, days or
// hours ("2w", "14d", "36h").
func ParseAge(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if len(s) < 2 {
		return 0, fmt.Errorf("bad duration %q: want Nw, Nd or Nh", s)
	}
	n, err := strconv.Atoi(s[:len(s)-1])
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("bad duration %q: want Nw, Nd or Nh", s)
	}
	unit := map[byte]time.Duration{'w': 7 * 24 * time.Hour, 'd': 24 * time.Hour, 'h': time.Hour}[s[len(s)-1]]
	if unit == 0 {
		return 0, fmt.Errorf("bad duration %q: want Nw, Nd or Nh", s)
	}
	return time.Duration(n) * unit, nil
}

// rulesBlock is a release block: "off", or the keys that change base.
func rulesBlock(n *yaml.Node, base Rules) (Rules, error) {
	if n == nil || n.Kind == 0 {
		return base, nil
	}
	if n.Kind == yaml.ScalarNode {
		if n.Value == "off" || (n.Tag == "!!bool" && n.Value == "false") {
			base.Off = true
			return base, nil
		}
		return base, fmt.Errorf("release: %q isn't off or a map", n.Value)
	}
	var v struct {
		MaxAhead   *int    `yaml:"max_ahead"`
		MaxAge     *string `yaml:"max_age"`
		MinChanges *int    `yaml:"min_changes"`
	}
	if err := n.Decode(&v); err != nil {
		return base, fmt.Errorf("release: %w", err)
	}
	if v.MaxAhead != nil {
		base.MaxAhead = *v.MaxAhead
	}
	if v.MinChanges != nil {
		base.MinChanges = *v.MinChanges
	}
	if v.MaxAge != nil {
		age, err := ParseAge(*v.MaxAge)
		if err != nil {
			return base, fmt.Errorf("release: max_age: %w", err)
		}
		base.MaxAge = age
	}
	return base, nil
}

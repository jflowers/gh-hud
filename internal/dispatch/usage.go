package dispatch

// Run usage: what a finished opencode run spent, read from its session
// export and those of every subagent it started (the review councils,
// the work the ripwire workflow tells an agent to delegate), so a run that
// hands its work to subagents isn't counted as cheap. The ripwire trial
// (ripwire.go, #626) compares arms on it.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// RunUsage is what a run's sessions spent, summed over the run's own
// session and its subagents'.
type RunUsage struct {
	// Tokens, as the providers counted them. Input leaves out cache
	// reads, which CacheRead counts.
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	Reasoning  int64   `json:"reasoning,omitempty"`
	CacheRead  int64   `json:"cache_read,omitempty"`
	CacheWrite int64   `json:"cache_write,omitempty"`
	Cost       float64 `json:"cost,omitempty"` // as opencode priced it; 0 for unpriced models
	// Steps are assistant messages (model calls).
	Steps int `json:"steps"`
	// ToolCalls are every tool call; RipwireCalls the bash calls that
	// ran ripwire.
	ToolCalls    int `json:"tool_calls"`
	RipwireCalls int `json:"ripwire_calls,omitempty"`
	// Sessions is how many sessions were read (1 + subagents).
	Sessions int `json:"sessions"`
	// Partial: a subagent session couldn't be read, or there were more
	// than maxUsageSessions, so the sums are low.
	Partial bool `json:"partial,omitempty"`
}

// Total is every token the run's model calls counted.
func (u RunUsage) Total() int64 {
	return u.Input + u.Output + u.Reasoning + u.CacheRead + u.CacheWrite
}

// maxUsageSessions bounds the sessions read for one run's usage.
const maxUsageSessions = 50

// maxUsageBudget caps the usage walk's time inside the finish envelope.
// The walk's exports are sequential round-trips, and a subagent-heavy run
// (the ripwire trial's councils, #626) can spend the whole envelope before
// the phases after readOutcome — pane close, the posted-review check, the
// gate read, the after-run inspection — get any. Usage degrades to Partial
// when its budget fires; those phases degrade silently, so the walk gets
// its own slice and the metric gives way first.
const maxUsageBudget = 45 * time.Second

// usageContext is the walk's slice of the finish envelope: at most
// d.usageBudget (maxUsageBudget when unset), never past ctx's own deadline
// — WithTimeout keeps the earlier one. A field rather than the const
// alone so tests can shrink the budget instead of sleeping through it.
func (d *Dispatcher) usageContext(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := d.usageBudget
	if budget <= 0 {
		budget = maxUsageBudget
	}
	return context.WithTimeout(ctx, budget)
}

// usageSession is the slice of `opencode export` usage needs.
type usageSession struct {
	Messages []struct {
		Info struct {
			Role   string  `json:"role"`
			Cost   float64 `json:"cost"`
			Tokens *struct {
				Input     int64 `json:"input"`
				Output    int64 `json:"output"`
				Reasoning int64 `json:"reasoning"`
				Cache     struct {
					Read  int64 `json:"read"`
					Write int64 `json:"write"`
				} `json:"cache"`
			} `json:"tokens"`
		} `json:"info"`
		Parts []struct {
			Type  string `json:"type"`
			Tool  string `json:"tool"`
			State struct {
				Input struct {
					Command string `json:"command"`
				} `json:"input"`
				Metadata struct {
					SessionID string `json:"sessionId"`
				} `json:"metadata"`
			} `json:"state"`
		} `json:"parts"`
	} `json:"messages"`
}

// ripwireCommand matches a shell command that runs ripwire: the word
// ripwire (or a path ending in /ripwire) where a command starts.
var ripwireCommand = regexp.MustCompile(`(^|[;&|(]|\$\(|\b(?:exec|env|time|command)\s)\s*(?:[A-Za-z_][A-Za-z0-9_]*=\S*\s+)*(?:\S*/)?ripwire(?:\s|$|[;&|)])`)

// add sums one session's export into u and returns its subagent
// sessions, in order.
func (u *RunUsage) add(out string) ([]string, error) {
	if i := strings.Index(out, "{"); i > 0 {
		out = out[i:] // tolerate login-shell noise before the JSON
	}
	var s usageSession
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		return nil, fmt.Errorf("opencode export: %w", err)
	}
	u.Sessions++
	var children []string
	for _, m := range s.Messages {
		if m.Info.Role == "assistant" {
			u.Steps++
			u.Cost += m.Info.Cost
			if t := m.Info.Tokens; t != nil {
				u.Input += t.Input
				u.Output += t.Output
				u.Reasoning += t.Reasoning
				u.CacheRead += t.Cache.Read
				u.CacheWrite += t.Cache.Write
			}
		}
		for _, p := range m.Parts {
			if p.Type != "tool" {
				continue
			}
			u.ToolCalls++
			if p.Tool == "bash" && ripwireCommand.MatchString(p.State.Input.Command) {
				u.RipwireCalls++
			}
			// Background subagents spend tokens too, so unlike
			// childSessions this takes them.
			if id := p.State.Metadata.SessionID; p.Tool == "task" && id != "" && !slices.Contains(children, id) {
				children = append(children, id)
			}
		}
	}
	return children, nil
}

// readUsage sums the usage of a run whose session exported as out, and of
// every subagent session under it. Best effort: a subagent that can't be
// read marks the usage partial; nil when out itself doesn't parse.
func (d *Dispatcher) readUsage(ctx context.Context, m Machine, dir, out string) *RunUsage {
	u := &RunUsage{}
	queue, err := u.add(out)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		if seen[id] {
			continue
		}
		if len(seen)+1 >= maxUsageSessions || ctx.Err() != nil {
			u.Partial = true
			break
		}
		seen[id] = true
		raw, err := d.export(ctx, m, dir, id)
		if err != nil {
			u.Partial = true
			continue
		}
		kids, err := u.add(raw)
		if err != nil {
			u.Partial = true
			continue
		}
		queue = append(queue, kids...)
	}
	return u
}

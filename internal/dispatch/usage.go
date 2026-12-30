package dispatch

// Run usage: what a finished opencode run spent, read from its session
// export and those of every session under it (the task tool's subagents,
// and the ones a plugin creates, like uf's review councils), so a run that
// hands its work to subagents isn't counted as cheap. The ripwire trial
// (ripwire.go, #626) compares arms on it.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jflowers/gh-hud/internal/lean"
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
	// Partial: a subagent session couldn't be read, one's id was
	// refused at extraction, or there were more than maxUsageSessions,
	// so the sums are low.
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

// opencodeUsageInfo is the message shape opencode's stream and its
// session export share: an assistant message's info, carrying what it
// cost.
type opencodeUsageInfo struct {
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
}

// opencodeUsage sums what an `opencode run --format json` stream says
// the run spent: the assistant messages it carries, wherever they sit —
// a stream's message event or a bare message line — in the same shape a
// session export holds, so the seam needs no extra export walk. Streams
// that carry none, like the event-only ones the fixtures shape, yield
// nil: opencode's tokens stay recorded where they were (FR-010; "where
// available", design D9).
func opencodeUsage(out []byte) *RunUsage {
	var u RunUsage
	saw := false
	for _, line := range bytes.Split(out, []byte("\n")) {
		var ev struct {
			Message *struct {
				Info *opencodeUsageInfo `json:"info"`
			} `json:"message"`
			Info *opencodeUsageInfo `json:"info"`
		}
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		info := ev.Info
		if info == nil && ev.Message != nil {
			info = ev.Message.Info
		}
		if info == nil || info.Role != "assistant" {
			continue
		}
		saw = true
		u.Steps++
		u.Cost += info.Cost
		if t := info.Tokens; t != nil {
			u.Input += t.Input
			u.Output += t.Output
			u.Reasoning += t.Reasoning
			u.CacheRead += t.Cache.Read
			u.CacheWrite += t.Cache.Write
		}
	}
	if !saw {
		return nil
	}
	u.Sessions = 1
	return &u
}

// runUsageFromLean converts what a lean run's result event said it
// spent into dispatch's record (design D9): dispatch owns the usage
// type — shaped like the proto's RunUsage — so lean's internal shape
// never reaches persistence. Steps is the result event's turns,
// ToolCalls the stream's tool_use count; a supervisor run is one
// session, with no subagent walk beneath it.
func runUsageFromLean(u *lean.Usage) *RunUsage {
	if u == nil {
		return nil
	}
	return &RunUsage{
		Input:      u.Input,
		Output:     u.Output,
		CacheRead:  u.CacheRead,
		CacheWrite: u.CacheWrite,
		Cost:       u.Cost,
		Steps:      u.Turns,
		ToolCalls:  u.ToolCalls,
		Sessions:   1,
	}
}

// ripwireCommand matches a shell command that runs ripwire: the word
// ripwire (or a path ending in /ripwire) where a command starts.
var ripwireCommand = regexp.MustCompile(`(^|[;&|(]|\$\(|\b(?:exec|env|time|command)\s)\s*(?:[A-Za-z_][A-Za-z0-9_]*=\S*\s+)*(?:\S*/)?ripwire(?:\s|$|[;&|)])`)

// add sums one session's export into u and returns its subagent
// sessions, in order, and the ones it refused, with reasons (FR-007).
// It decodes through exportedSession — the same canonical view
// judgeSession reads — so both majors fold the same way (design D3),
// and an id only state.input carries never reaches a child export:
// normalizeV2 folds metadata alone, the same choice childSessions
// makes for the outcome. An id outside the ses_ shape is refused at
// extraction — reported in drops, never queued — so a broken child id
// can't ask the walk for an export (FR-007).
func (u *RunUsage) add(out string) (children, drops []string, err error) {
	s, err := parseExport(out)
	if err != nil {
		return nil, nil, err
	}
	u.Sessions++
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
			// childSessions this takes them. isTaskTool spans both majors'
			// tool names (design D4).
			if id := p.State.Metadata.SessionID; isTaskTool(p.Tool) && id != "" {
				if err := validateSessionID("subagent session", id); err != nil {
					drops = append(drops, err.Error())
					continue
				}
				if !slices.Contains(children, id) {
					children = append(children, id)
				}
			}
		}
	}
	return children, drops, nil
}

// sessionID is the shape of an opencode session id, checked before one
// reaches a command, a listing's match, or sessionTree's SQL.
var sessionID = regexp.MustCompile(`^ses_[A-Za-z0-9]+$`)

// validateSessionID refuses an id outside the ses_ shape before it
// reaches a command, path or query (FR-004, FR-007): what names the id —
// "session" or "subagent session" — is the caller's, so the refusal says
// which kind refused. One helper, so every path that checks an id says it
// the same way.
func validateSessionID(what, id string) error {
	if !sessionID.MatchString(id) {
		return fmt.Errorf("bad %s id %q", what, id)
	}
	return nil
}

// sessionTree lists every session under id, at any depth, oldest first,
// from opencode's own database (`opencode db`). The task tool's subagents
// show in an export as task calls, but sessions a plugin creates — uf's
// review councils, from dispatch_review_runs — show nowhere in it: only
// their parent_id ties them to the run.
func sessionTree(ctx context.Context, m Machine, dir, id string) ([]string, error) {
	if err := validateSessionID("session", id); err != nil {
		return nil, fmt.Errorf("session tree: %w", err)
	}
	bin := "opencode"
	if m.Local {
		bin = opencodeBinary()
	}
	q := "with recursive t(id) as (select id from session where parent_id = '" + id + "'" +
		" union select s.id from session s join t on s.parent_id = t.id)" +
		" select s.id from session s join t on s.id = t.id order by s.time_created"
	out, err := m.Run(ctx, dir, bin, "db", q, "--format", "json")
	if err != nil {
		return nil, fmt.Errorf("opencode db: %w", err)
	}
	return parseSessionTree(out)
}

// parseSessionTree reads sessionTree's `opencode db --format json` rows;
// no rows may print nothing at all.
func parseSessionTree(out string) ([]string, error) {
	i := strings.Index(out, "[")
	if i < 0 {
		if strings.TrimSpace(out) == "" {
			return nil, nil
		}
		return nil, fmt.Errorf("opencode db: no JSON rows in %q", firstLine(out))
	}
	var rows []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(out[i:]), &rows); err != nil {
		return nil, fmt.Errorf("opencode db: %w", err)
	}
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.ID != "" {
			ids = append(ids, r.ID)
		}
	}
	return ids, nil
}

// readUsage sums the usage of the run whose session id exported as out,
// and of every session under it: the ones sessionTree finds and the task
// tool's subagents (and theirs) the exports name, each read once. Best
// effort: a session that can't be read, or a tree that can't be listed,
// marks the usage partial; nil when out itself doesn't parse.
func (d *Dispatcher) readUsage(ctx context.Context, m Machine, dir, id, out string) *RunUsage {
	u := &RunUsage{}
	queue, rootDrops, err := u.add(out)
	if err != nil {
		return nil
	}
	if len(rootDrops) > 0 {
		u.Partial = true // a refused subagent's spend isn't in the sums
	}
	if d.sessionTree != nil {
		tree, err := d.sessionTree(ctx, m, dir, id)
		if err != nil {
			u.Partial = true
		}
		queue = append(queue, tree...)
	}
	seen := map[string]bool{id: true}
	for len(queue) > 0 {
		sid := queue[0]
		queue = queue[1:]
		if seen[sid] {
			continue
		}
		if u.Sessions >= maxUsageSessions || ctx.Err() != nil {
			u.Partial = true
			break
		}
		seen[sid] = true
		raw, err := d.export(ctx, m, dir, sid)
		if err != nil {
			u.Partial = true
			continue
		}
		kids, kidDrops, err := u.add(raw)
		if err != nil {
			u.Partial = true
			continue
		}
		if len(kidDrops) > 0 {
			u.Partial = true // a refused subagent's spend isn't in the sums
		}
		queue = append(queue, kids...)
	}
	return u
}

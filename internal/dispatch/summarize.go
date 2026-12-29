package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// rolloutSummaryMax caps a summary the agent writes.
const rolloutSummaryMax = 800

// Summarize asks the read-only supervisor agent (askAgent) for a short
// plain-text summary of a brief that ends asking for a fenced json block
// {"summary": "..."}: the fleet's "what this rollout rolls out". It runs
// whether or not [supervisor] is enabled, on its model and timeout.
func (d *Dispatcher) Summarize(ctx context.Context, title, brief string) (string, error) {
	timeout := time.Duration(d.o().Supervisor.TimeoutSecs) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var summary string
	// The summary brief is fleet-wide: it has no one repo to gate on, so
	// the FR-009 allowlist check sees "" and a claude-configured summary
	// kind fails closed to opencode — no repo, no Anthropic.
	_, err := d.askAgent(ctx, supKindSummary, "", title, brief, "summary-"+shortHash(title+"|"+brief), false, func(out []byte) error {
		var perr error
		summary, perr = parseSummary(out)
		return perr
	})
	return summary, err
}

// parseSummary reads {"summary": "..."} from the agent's answer.
func parseSummary(out []byte) (string, error) {
	block, err := agentJSON(out)
	if err != nil {
		return "", err
	}
	var v struct {
		Summary string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(block), &v); err != nil {
		return "", fmt.Errorf("the json block doesn't parse: %w", err)
	}
	s := strings.Join(strings.Fields(v.Summary), " ")
	switch {
	case s == "":
		return "", errors.New("the summary is empty")
	case len(s) > rolloutSummaryMax:
		return "", fmt.Errorf("the summary is %d bytes; keep it under %d", len(s), rolloutSummaryMax)
	}
	return s, nil
}

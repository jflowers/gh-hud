package dispatch

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseSummary(t *testing.T) {
	block := func(summary string) string {
		b, _ := json.Marshal(map[string]string{"summary": summary})
		return "Here.\n```json\n" + string(b) + "\n```"
	}
	if got, err := parseSummary(agentText(block("Moves  dewey\nto 3.16.4."))); err != nil || got != "Moves dewey to 3.16.4." {
		t.Errorf("got %q, %v", got, err)
	}
	for _, bad := range []string{"no block", block(" "), block(strings.Repeat("x", 900))} {
		if _, err := parseSummary(agentText(bad)); err == nil {
			t.Errorf("%.40q: no error", bad)
		}
	}
}

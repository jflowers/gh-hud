package dispatch

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/model"
)

// reviewBody is a fullsend review-agent comment on head with the findings
// marker JSON.
func reviewBody(head, marker string) string {
	return reviewAgentMarker + "\n\n<!-- **Head SHA:** " + head + " -->\n\n" +
		reviewFindingsMarker + base64.StdEncoding.EncodeToString([]byte(marker)) + " -->\n## Review\n"
}

const (
	settledMarker = `{"version":2,"action":"comment","findings":[{"id":"f_a"},{"id":"f_b"}],"dispositions":[{"id":"f_a","status":"resolved_by_change"},{"id":"f_b","status":"resolved_by_change"}]}`
	openMarker    = `{"version":2,"action":"comment","findings":[{"id":"f_a"},{"id":"f_b"}],"dispositions":[{"id":"f_a","status":"resolved_by_change"}]}`
)

func TestReviewSettled(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
	}{
		{"all resolved", reviewBody(coderHead, settledMarker), true},
		{"approve, no findings", reviewBody(coderHead, `{"version":2,"action":"approve","findings":[]}`), true},
		{"a finding open", reviewBody(coderHead, openMarker), false},
		{"changes requested", reviewBody(coderHead, `{"version":2,"action":"request-changes","findings":[]}`), false},
		{"no action", reviewBody(coderHead, `{"version":2,"findings":[]}`), false},
		{"no marker", reviewAgentMarker + "\n## Review\n", false},
		{"bad base64", reviewAgentMarker + "\n" + reviewFindingsMarker + "!!! -->", false},
	}
	for _, c := range cases {
		if got := reviewSettled(c.body); got != c.want {
			t.Errorf("%s: settled = %v", c.name, got)
		}
	}
	if h := reviewHead(reviewBody(coderHead, settledMarker)); h != coderHead {
		t.Errorf("head = %q", h)
	}
}

// commentQuery answers the review-comment read with the given comments,
// as author|body.
func commentQuery(comments ...string) func(context.Context, string, any) error {
	return func(_ context.Context, q string, out any) error {
		if !strings.Contains(q, "comments(last: 30)") {
			return errors.New("test: unexpected query")
		}
		var nodes []map[string]any
		for _, c := range comments {
			login, body, _ := strings.Cut(c, "|")
			nodes = append(nodes, map[string]any{"author": map[string]string{"login": login}, "body": body})
		}
		raw, _ := json.Marshal(map[string]any{"repository": map[string]any{"pullRequest": map[string]any{"comments": map[string]any{"nodes": nodes}}}})
		return json.Unmarshal(raw, out)
	}
}

func manualPR() model.Item {
	return coderPR(func(it *model.Item) { it.Labels = []string{"requires-manual-review", "ready-for-review"} })
}

// fullsend holds a protected-path PR for a maintainer once its review is
// settled: the gate reviews it as it would a ready-for-merge PR, and the
// supervisor gets no case.
func TestGateStartsWhenManualReviewSettled(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "propose")
	it := manualPR()
	d.ghQuery = commentQuery(
		"fullsend-ai-review|"+reviewBody("old", openMarker),
		"fullsend-ai-review|"+reviewBody(coderHead, settledMarker),
		"jflowers|looks good",
	)
	d.readFullsendReviews(context.Background(), []model.Item{it})
	st, act, ok := d.gateStage(it)
	if !ok || st.Kind != StageNext || act != gateStart || !strings.Contains(st.Reason, "requires-manual-review") {
		t.Fatalf("stage = %+v act %d ok %v", st, act, ok)
	}
	d.updateTrain([]model.Item{it})
	if cs := d.Cases(); len(cs) != 0 {
		t.Errorf("a settled PR opened a case: %+v", cs)
	}
	if st := d.Stage(it, nil); st.Kind != StageNext || st.Task != TaskReview {
		t.Errorf("Stage = %+v", st)
	}
	// A new head isn't settled until fullsend reviews it.
	moved := it
	moved.HeadOID = "d00d000000000000000000000000000000000000"
	if _, _, ok := d.gateStage(moved); ok {
		t.Error("gated a head fullsend hasn't reviewed")
	}
}

// A review with a finding still open, one of an older head, someone
// else's comment, or a failed read leaves the PR to the supervisor.
func TestManualReviewNotSettled(t *testing.T) {
	cases := map[string]func(context.Context, string, any) error{
		"finding open": commentQuery("fullsend-ai-review|" + reviewBody(coderHead, openMarker)),
		"older head":   commentQuery("fullsend-ai-review|" + reviewBody("old", settledMarker)),
		"not the bot":  commentQuery("mallory|" + reviewBody(coderHead, settledMarker)),
		"read fails":   func(context.Context, string, any) error { return errors.New("down") },
	}
	for name, q := range cases {
		t.Run(name, func(t *testing.T) {
			d, _ := fullsendCaseDispatcher(t, "propose")
			d.ghQuery = q
			it := manualPR()
			d.readFullsendReviews(context.Background(), []model.Item{it})
			if _, _, ok := d.gateStage(it); ok {
				t.Error("gated")
			}
			d.updateTrain([]model.Item{it})
			if cs := d.Cases(); len(cs) != 1 || cs[0].Check != labelManualReview {
				t.Errorf("cases = %+v", cs)
			}
		})
	}
}

// Only a piece's PR labelled requires-manual-review is read.
func TestFullsendReviewScope(t *testing.T) {
	d, _ := fullsendCaseDispatcher(t, "propose")
	reads := 0
	d.ghQuery = func(context.Context, string, any) error { reads++; return errors.New("test") }
	d.readFullsendReviews(context.Background(), []model.Item{
		coderPR(nil),
		coderPR(func(it *model.Item) { it.Num, it.Labels = 41, []string{"requires-manual-review"} }),
	})
	if reads != 0 {
		t.Errorf("read %d PRs", reads)
	}
}

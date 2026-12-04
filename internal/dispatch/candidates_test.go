package dispatch

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jflowers/gh-hud/internal/ghws"
)

func testPlacements(names ...string) []placement {
	out := make([]placement, len(names))
	for i, n := range names {
		out[i] = placement{machine: Machine{Local: true}, checkout: ghws.Checkout{Workspace: n}}
	}
	return out
}

// A candidate that stalls gives up after candidateTimeout, and the next one
// still gets its turn (lap1's opencode once held a dispatch for minutes).
func TestTryCandidatesStallDoesNotStarveTheRest(t *testing.T) {
	old := candidateTimeout
	candidateTimeout = 20 * time.Millisecond
	t.Cleanup(func() { candidateTimeout = old })

	var tried []string
	refusals, err := tryCandidates(context.Background(), testPlacements("slow", "fast"), func(ctx context.Context, c placement) (bool, error) {
		tried = append(tried, c.checkout.Workspace)
		if c.checkout.Workspace == "slow" {
			<-ctx.Done()
			return false, ctx.Err()
		}
		return false, nil
	})
	if err != nil || refusals != nil {
		t.Fatalf("refusals %v, err %v; want the second candidate to take it", refusals, err)
	}
	if got := strings.Join(tried, ","); got != "slow,fast" {
		t.Errorf("tried %s", got)
	}
}

// The last candidate isn't capped: it keeps the dispatch's remaining time.
func TestTryCandidatesLastKeepsTheBudget(t *testing.T) {
	old := candidateTimeout
	candidateTimeout = time.Millisecond
	t.Cleanup(func() { candidateTimeout = old })

	_, err := tryCandidates(context.Background(), testPlacements("only"), func(ctx context.Context, _ placement) (bool, error) {
		if _, ok := ctx.Deadline(); ok {
			return true, errors.New("the last candidate got a deadline of its own")
		}
		return false, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Past the dispatch's own deadline the rest aren't tried, and the report
// says so instead of listing each as unreachable.
func TestTryCandidatesOutOfTime(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	refusals, err := tryCandidates(ctx, testPlacements("a", "b", "c"), func(context.Context, placement) (bool, error) {
		calls++
		cancel()
		return false, errors.New("machine unreachable: ssh lap1: context canceled")
	})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("%d candidates tried after the deadline passed", calls-1)
	}
	got := strings.Join(refusals, " · ")
	if !strings.Contains(got, "a: out of time (") || !strings.Contains(got, "2 more not tried: out of time") {
		t.Errorf("refusals = %q", got)
	}
}

// A stop error ends the loop and comes back as is.
func TestTryCandidatesStop(t *testing.T) {
	want := errors.New("no command")
	calls := 0
	_, err := tryCandidates(context.Background(), testPlacements("a", "b"), func(context.Context, placement) (bool, error) {
		calls++
		return true, want
	})
	if !errors.Is(err, want) || calls != 1 {
		t.Errorf("err %v after %d calls", err, calls)
	}
}

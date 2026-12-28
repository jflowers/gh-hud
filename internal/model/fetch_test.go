package model

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jflowers/gh-hud/internal/config"
	"github.com/jflowers/gh-hud/internal/gh"
)

// TestFetchAll_NamesSkippedChecks pins when notification-states and
// base-checks are reported as skipped: exactly when the refresh had
// nothing to ask them about. One that ran, even if it failed, is not.
func TestFetchAll_NamesSkippedChecks(t *testing.T) {
	const (
		noPRs = `{"data":{"search":{"nodes":[]}}}`
		myPR  = `{"data":{"search":{"issueCount":1,"nodes":[{"number":1,"url":"https://github.com/acme/r/pull/1",` +
			`"repository":{"nameWithOwner":"acme/r"},"author":{"login":"me"}}]}}}`
		note = `[{"reason":"mention","subject":{"title":"t","type":"Issue","url":"https://api.github.com/repos/acme/r/issues/2"},` +
			`"repository":{"full_name":"acme/r","html_url":"https://github.com/acme/r"}}]`
	)
	limited := errors.New("rate limited")

	for _, tc := range []struct {
		name           string
		mine, notes    string
		searchErr      error
		checkErr       error
		skipped, fails []string
	}{
		{name: "nothing to check", mine: noPRs, notes: `[]`, skipped: []string{"notification-states", "base-checks"}},
		{name: "your PR searches failed", notes: note, searchErr: limited, skipped: []string{"base-checks"}, fails: []string{"my-prs"}},
		{name: "only your PRs to check", mine: myPR, notes: `[]`, skipped: []string{"notification-states"}},
		{name: "both ran", mine: myPR, notes: note},
		{name: "both ran and failed", mine: myPR, notes: note, checkErr: limited, fails: []string{"notification-states", "base-checks"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
				all := strings.Join(args, " ")
				switch {
				case all == "api user":
					return []byte(`{"login":"me"}`), nil
				case strings.HasPrefix(all, "api notifications"):
					return []byte(tc.notes), nil
				case strings.Contains(all, "searchQuery=author:@me is:pr"):
					return []byte(tc.mine), tc.searchErr
				case strings.Contains(all, "searchQuery="):
					return []byte(noPRs), nil
				default: // the two checks
					return []byte(`{"data":{}}`), tc.checkErr
				}
			})
			res := FetchAll(t.Context(), client, &config.Config{FetchTimeoutSecs: 60})
			for _, check := range []string{"notification-states", "base-checks"} {
				if got, want := res.Skipped(check), slices.Contains(tc.skipped, check); got != want {
					t.Errorf("Skipped(%q) = %v, want %v", check, got, want)
				}
			}
			var fails []string
			for _, e := range res.Errors {
				fails = append(fails, e.Section)
			}
			if !slices.Equal(fails, tc.fails) {
				t.Errorf("failed sections = %q, want %q (%v)", fails, tc.fails, res.Errors)
			}
		})
	}
}

// A request to a team I'm in isn't one for me, so Review searches for
// requests that name me.
func TestFetchAll_ReviewRequestsNameMe(t *testing.T) {
	const want = "org:acme user-review-requested:@me is:pr is:open sort:updated-desc"
	c := gh.NewWithRunner(func(_ context.Context, args ...string) ([]byte, error) {
		if args[1] == "user" {
			return []byte(`{"login":"me"}`), nil
		}
		if args[1] != "graphql" {
			return []byte(`[]`), nil
		}
		if slices.Equal(ghVars(args)["searchQuery"], []string{want}) {
			return []byte(`{"data":{"search":{"issueCount":1,"nodes":[{"number":7,"url":"https://github.com/acme/r/pull/7",
				"author":{"login":"alice"},"repository":{"nameWithOwner":"acme/r"}}]}}}`), nil
		}
		return []byte(`{"data":{}}`), nil
	})
	res := FetchAll(t.Context(), c, &config.Config{Orgs: []string{"acme"}, Limit: 15, FetchTimeoutSecs: 60})
	if len(res.Errors) != 0 {
		t.Fatalf("errors = %v; want none", res.Errors)
	}
	if len(res.Items) != 1 || res.Items[0].Num != 7 || res.Items[0].Cats&CatRQ == 0 {
		t.Fatalf("items = %+v; want only PR 7, in Review", res.Items)
	}
}

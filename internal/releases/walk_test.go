package releases

// Releasing the newest green commit, as ship v0.14.0's `gh ship release`
// does: the gate judges only the caller's ci_checks when it passes them,
// the plan walks back first-parent from HEAD to the newest commit whose CI
// passed, and an older commit than HEAD is dispatched from a
// ship/release/<tag> branch that Cut deletes afterwards.

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	mid    = "2222222bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" // HEAD's parent
	green  = "3333333ccccccccccccccccccccccccccccccccc" // its parent, whose CI passed
	tagSHA = "9999999fffffffffffffffffffffffffffffffff" // v1.10.0-rc.1's commit
)

// gatedYML is a release workflow on ship v0.14.0 that passes ci_checks.
const gatedYML = `name: Release
on:
  workflow_dispatch:
    inputs:
      tag: { required: true, type: string }
jobs:
  release:
    uses: jflowers/ship/.github/workflows/tag-release.yml@b75cdbd500b23b273160103997dee113492e6a96 # v0.14.0
    with:
      tag: ${{ inputs.tag }}
      ci_checks: '["Lint", "Test (ubuntu-latest)", "Vulnerabilities"]'
`

func runsPath(sha string) string {
	return "repos/acme/tool/commits/" + sha + "/check-runs?per_page=100"
}

// required is the three ci_checks, each with conclusion c (null for "").
func required(lint, test, vuln string) string {
	j := func(name, c string) string {
		if c == "" {
			return fmt.Sprintf(`{"name": %q, "status": "in_progress", "conclusion": null}`, name)
		}
		return fmt.Sprintf(`{"name": %q, "status": "completed", "conclusion": %q}`, name, c)
	}
	return j("Lint", lint) + "," + j("Test (ubuntu-latest)", test) + "," + j("Vulnerabilities", vuln)
}

// walkable is releasable() on a gated workflow, with history HEAD → mid →
// green → the latest tag's commit: HEAD's required checks still running,
// mid's Lint failed, green's all passed.
func walkable() *fakeGitHub {
	f := releasable()
	f.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` + b64(gatedYML) + `"}`
	f.resp["repos/acme/tool/commits/main"] = `{"sha": "` + head + `", "parents": [{"sha": "` + mid + `"}]}`
	f.resp["repos/acme/tool/commits/"+mid] = `{"sha": "` + mid + `", "parents": [{"sha": "` + green + `"}, {"sha": "side"}]}`
	f.resp["repos/acme/tool/commits/"+green] = `{"sha": "` + green + `", "parents": [{"sha": "` + tagSHA + `"}]}`
	f.resp["repos/acme/tool/commits/v1.10.0-rc.1"] = `{"sha": "` + tagSHA + `", "parents": []}`
	f.resp["repos/acme/tool/compare/v1.10.0-rc.1..."+head] = `{"ahead_by": 3, "commits": [
		{"sha": "` + green + `", "commit": {"message": "fix: green"}},
		{"sha": "` + mid + `", "commit": {"message": "feat: mid"}},
		{"sha": "` + head + `", "commit": {"message": "chore: head"}}]}`
	f.resp["repos/acme/tool/compare/v1.10.0-rc.1..."+green] = `{"ahead_by": 1, "commits": [
		{"sha": "` + green + `", "commit": {"message": "fix: green"}}]}`
	f.resp["repos/acme/tool/compare/main..."+green] = `{"status": "behind"}`
	f.resp[runsPath(head)] = `{"check_runs": [` + required("", "", "success") + `]}`
	f.resp[runsPath(mid)] = `{"check_runs": [` + required("failure", "success", "success") + `]}`
	f.resp[runsPath(green)] = `{"check_runs": [` + required("success", "success", "success") + `,
		{"name": "CI OK", "status": "in_progress", "conclusion": null}]}`
	return f
}

// TestCICheck_CIChecks: with ci_checks only those check runs count, each
// must have concluded success, and the rest, going or failed, don't block
// (2026-12-23: v0.3.67 at 5687b3f was refused for a running Gaze AI Report
// and CI OK though Lint, Test and Vulnerabilities had passed).
func TestCICheck_CIChecks(t *testing.T) {
	names := []string{"Lint", "Test (ubuntu-latest)", "Vulnerabilities"}
	cases := []struct {
		name, runs string
		ok         bool
		want       string
	}{
		{"others still going or failed", required("success", "success", "success") + `,
			{"name": "Gaze AI Report / Gaze AI Report", "status": "in_progress", "conclusion": null},
			{"name": "CI OK", "status": "queued", "conclusion": null},
			{"name": "Mac app", "status": "completed", "conclusion": "failure"}`,
			true, "ci_checks passed on 1111111: Lint, Test (ubuntu-latest), Vulnerabilities"},
		{"one still running", required("success", "", "success"), false,
			"1111111: ci_checks not passed: Test (ubuntu-latest) in_progress"},
		{"one failed, one skipped", required("failure", "success", "skipped"), false,
			"1111111: ci_checks not passed: Lint failure, Vulnerabilities skipped"},
		{"one never ran", `{"name": "Lint", "conclusion": "success"}, {"name": "Test (ubuntu-latest)", "conclusion": "success"}`, false,
			"1111111: ci_checks not passed: Vulnerabilities not run"},
		{"the newest run of a name decides", required("success", "success", "success") + `,
			{"name": "Lint", "status": "completed", "conclusion": "failure"}`,
			true, "ci_checks passed"},
		{"no check runs at all", ``, false, "Lint not run, Test (ubuntu-latest) not run, Vulnerabilities not run"},
		// GitHub has given completed runs a null conclusion: that is not
		// a pass, and must not read as one.
		{"completed with a null conclusion", `{"name": "Lint", "status": "completed", "conclusion": null},
			` + required("success", "success", "success"), false,
			"1111111: ci_checks not passed: Lint completed with no conclusion"},
		{"no status or conclusion", `{"name": "Lint", "conclusion": null}`, false,
			"1111111: ci_checks not passed: Lint not finished, Test (ubuntu-latest) not run, Vulnerabilities not run"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := releasable()
			f.resp[runsPath(head)] = `{"check_runs": [` + c.runs + `]}`
			got, err := ciCheck(t.Context(), f, "acme/tool", head, names)
			if err != nil {
				t.Fatal(err)
			}
			if got.OK != c.ok || !strings.Contains(got.Detail, c.want) {
				t.Errorf("ciCheck = %+v, want ok %v with %q", got, c.ok, c.want)
			}
		})
	}
}

// TestCICheck_WithoutCIChecks: no ci_checks keeps the old rule, where any
// check still going blocks.
func TestCICheck_WithoutCIChecks(t *testing.T) {
	f := releasable()
	f.resp[runsPath(head)] = `{"check_runs": [` + required("success", "success", "success") + `,
		{"name": "CI OK", "status": "in_progress", "conclusion": null}]}`
	got, err := ciCheck(t.Context(), f, "acme/tool", head, nil)
	if err != nil || got.OK || got.Detail != "1111111: check runs not finished: CI OK" {
		t.Errorf("ciCheck = %+v, %v; want CI OK to block", got, err)
	}
}

// TestReleaseWorkflow_ReadsCIChecksAndPin reads gh-hud's own release.yml
// as ship reads it, and the pins old_pin tells apart.
func TestReleaseWorkflow_ReadsCIChecksAndPin(t *testing.T) {
	raw, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	checks, why := ciChecksOf(raw)
	if want := []string{"Lint", "Test (ubuntu-latest)", "Vulnerabilities"}; !slices.Equal(checks, want) || why != "" {
		t.Errorf("ci_checks = %q (%s), want %q", checks, why, want)
	}
	w := releaseWorkflow{}
	w.Pin, w.PinUnreadable = pinOf(raw)
	if w.Pin == "" || w.OldPin() != "" || w.PinUnreadable {
		t.Errorf("pin %q, unreadable %v, old %q: want v0.14.0 or later, readable", w.Pin, w.PinUnreadable, w.OldPin())
	}

	// pin, unreadable and old pin: an unreadable pin — a bare SHA without
	// the comment, a prerelease or branch ref — is no pin, but flagged, so
	// the plan can say so instead of reading as new enough (#853).
	for _, c := range []struct {
		name       string
		src        string
		pin        string
		unreadable bool
		old        string
	}{
		{"a pin comment below an old ref", "uses: jflowers/ship/.github/workflows/tag-release.yml@abc # v0.13.0\n", "v0.13.0", false, "v0.13.0"},
		{"a version ref", "uses: jflowers/ship/.github/workflows/npm-release.yml@v0.12.1\n", "v0.12.1", false, "v0.12.1"},
		{"a new-enough pin comment", "uses: jflowers/ship/.github/workflows/cue-release.yml@abc #v0.14.0\n", "v0.14.0", false, ""},
		{"a newer pin comment", "uses: jflowers/ship/.github/workflows/tag-release.yml@abc # v1.0.0\n", "v1.0.0", false, ""},
		{"a bare SHA without the comment", "uses: jflowers/ship/.github/workflows/tag-release.yml@abc\n", "", true, ""},
		{"a prerelease ref", "uses: jflowers/ship/.github/workflows/tag-release.yml@v0.13.0-rc1\n", "", true, ""},
		{"a branch ref", "uses: jflowers/ship/.github/workflows/tag-release.yml@main\n", "", true, ""},
		{"a readable pin beside an unreadable one", "a: jflowers/ship/.github/workflows/tag-release.yml@x # v0.14.0\nb: jflowers/ship/.github/workflows/npm-release.yml@abc\n", "v0.14.0", true, ""},
		{"the lowest of two pins", "a: jflowers/ship/.github/workflows/tag-release.yml@x # v0.14.0\nb: jflowers/ship/.github/workflows/npm-release.yml@y # v0.9.0\n", "v0.9.0", false, "v0.9.0"},
		{"go-release takes any branch", "uses: jflowers/ship/.github/workflows/go-release.yml@abc # v0.10.0\n", "", false, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := releaseWorkflow{}
			w.Pin, w.PinUnreadable = pinOf([]byte(c.src))
			if w.Pin != c.pin || w.PinUnreadable != c.unreadable || w.OldPin() != c.old {
				t.Errorf("pinOf(%q): pin %q unreadable %v old %q, want %q %v %q",
					c.src, w.Pin, w.PinUnreadable, w.OldPin(), c.pin, c.unreadable, c.old)
			}
		})
	}

	for src, want := range map[string]string{
		"jobs:\n  r:\n    with:\n      ci_checks: 'Lint'\n": `ci_checks isn't a JSON array of check names: "invalid character 'L' looking for beginning of value"`,
		"jobs:\n  r:\n    with:\n      tag: x\n":            "",
	} {
		if checks, why := ciChecksOf([]byte(src)); checks != nil || why != want {
			t.Errorf("ciChecksOf(%q) = %q, %q; want none, %q", src, checks, why, want)
		}
	}
}

// TestCIChecksOf_ParseErrorIsOneLine: the ci_checks parse error text is
// repo-controlled — whatever the workflow file made json say — so it
// reaches a check detail quoted and bounded, never able to split or
// flood the CLI or Mac line it lands in (#851).
func TestCIChecksOf_ParseErrorIsOneLine(t *testing.T) {
	t.Run("a newline inside a ci_checks string", func(t *testing.T) {
		// The double-quoted YAML scalar turns \n into a real newline in
		// the value json sees; the error it raises still can't break the
		// line that carries it.
		src := "jobs:\n  r:\n    with:\n      ci_checks: \"[\\\"Li\\nnt\\\"]\"\n"
		want := `ci_checks isn't a JSON array of check names: "invalid character '\\n' in string"`
		if checks, why := ciChecksOf([]byte(src)); checks != nil || why != want {
			t.Errorf("ciChecksOf(%q) = %q, %q; want none, %q", src, checks, why, want)
		}
	})
	t.Run("a tab inside a ci_checks string", func(t *testing.T) {
		src := "jobs:\n  r:\n    with:\n      ci_checks: \"[\\\"a\\tb\\\"]\"\n"
		want := `ci_checks isn't a JSON array of check names: "invalid character '\\t' in string"`
		if checks, why := ciChecksOf([]byte(src)); checks != nil || why != want {
			t.Errorf("ciChecksOf(%q) = %q, %q; want none, %q", src, checks, why, want)
		}
	})
}

// TestOneLine_FoldsControlsAndBoundsWidth pins the folds and the cut,
// including the controls an ASCII-only predicate (r < 0x20 || r == 0x7f)
// misses — NEL and the line and paragraph separators — so the boundary
// can't silently narrow to that.
func TestOneLine_FoldsControlsAndBoundsWidth(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"newlines, returns, tabs", "two\nlines\r\tmore", `"two\nlines\r\tmore"`},
		{"NUL, DEL and an ANSI escape", "a\x00\x7f\x1b[2J", `"a\x00\x7f\x1b[2J"`},
		{"NEL", "a\u0085b", `"a\u0085b"`},
		{"line and paragraph separators", "a\u2028\u2029b", `"a\u2028\u2029b"`},
		{"clean text only gains its quotes", "plain text", `"plain text"`},
		{"at the bound it keeps its closing quote", strings.Repeat("x", 118), `"` + strings.Repeat("x", 118) + `"`},
		{"past the bound it is cut with an ellipsis", strings.Repeat("x", 130), `"` + strings.Repeat("x", 118) + `…`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := oneLine(c.in); got != c.want {
				t.Errorf("oneLine(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// TestNewPlan_GreenHeadWithOtherChecksGoing: with ci_checks passed, HEAD is
// released though checks outside them are still going.
func TestNewPlan_GreenHeadWithOtherChecksGoing(t *testing.T) {
	f := walkable()
	f.resp[runsPath(head)] = `{"check_runs": [` + required("success", "success", "success") + `,
		{"name": "Gaze AI Report / Gaze AI Report", "status": "in_progress", "conclusion": null},
		{"name": "CI OK", "status": "in_progress", "conclusion": null}]}`
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Ready() || p.SHA != head || len(p.PassedOver) != 0 {
		t.Errorf("ready %v sha %.7s passed over %q: %v", p.Ready(), p.SHA, p.PassedOver, p.Failed())
	}
	if f.calls["repos/acme/tool/commits/"+mid] != 0 {
		t.Error("walked past a green HEAD")
	}
}

// TestNewPlan_WalksBackToGreen: HEAD's required checks are going and its
// parent's failed, so the release is of the grandparent, with its own
// commits and tag, and the dialog says why the two newer ones weren't.
func TestNewPlan_WalksBackToGreen(t *testing.T) {
	f := walkable()
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Ready() {
		t.Fatalf("not ready: %v", p.Failed())
	}
	if p.SHA != green || p.Head != head {
		t.Errorf("sha %.7s head %.7s, want 3333333 from HEAD 1111111", p.SHA, p.Head)
	}
	want := []string{
		"1111111: ci_checks not passed: Lint in_progress, Test (ubuntu-latest) in_progress",
		"2222222: ci_checks not passed: Lint failure",
	}
	if !slices.Equal(p.PassedOver, want) {
		t.Errorf("passed over = %q, want %q", p.PassedOver, want)
	}
	// Only green's own commit is released: a fix, so a patch… after a
	// prerelease, the release itself.
	if p.Ahead != 1 || len(p.Commits) != 1 || p.Commits[0].SHA != green || p.Tag != "v1.10.0" {
		t.Errorf("ahead %d commits %+v tag %q", p.Ahead, p.Commits, p.Tag)
	}
	if c := checkOf(p, CheckCI); c.Detail != "ci_checks passed on 3333333: Lint, Test (ubuntu-latest), Vulnerabilities (2 newer passed over)" {
		t.Errorf("ci = %q", c.Detail)
	}
	if c := checkOf(p, CheckWorkflow); !c.OK || c.Detail != "release.yml" {
		t.Errorf("workflow = %+v", c)
	}
}

// TestNewPlan_WalkStops: never to the latest tag's commit, never past
// MaxWalk commits, never past a root commit.
func TestNewPlan_WalkStops(t *testing.T) {
	t.Run("at the latest tag's commit", func(t *testing.T) {
		f := walkable()
		f.resp[runsPath(green)] = `{"check_runs": [` + required("success", "timed_out", "success") + `]}`
		p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
		if err != nil {
			t.Fatal(err)
		}
		c := checkOf(p, CheckCI)
		if p.Ready() || p.SHA != "" || len(p.PassedOver) != 3 || c.OK ||
			c.Detail != "1111111: ci_checks not passed: Lint in_progress, Test (ubuntu-latest) in_progress; no commit on main since v1.10.0-rc.1 passed CI" {
			t.Errorf("sha %q passed over %q ci %+v", p.SHA, p.PassedOver, c)
		}
		if f.calls[runsPath(tagSHA)] != 0 || f.calls["repos/acme/tool/commits/"+tagSHA] != 0 {
			t.Error("read the tagged commit")
		}
		// Nothing to release: the plan still shows HEAD's commits.
		if p.Ahead != 3 {
			t.Errorf("ahead %d, want HEAD's 3", p.Ahead)
		}
	})
	t.Run("after MaxWalk commits", func(t *testing.T) {
		f := walkable()
		f.resp["repos/acme/tool/compare/v1.10.0-rc.1..."+head] = `{"ahead_by": 100, "commits": []}`
		sha := func(i int) string { return fmt.Sprintf("%040d", i) }
		f.resp["repos/acme/tool/commits/main"] = `{"sha": "` + head + `", "parents": [{"sha": "` + sha(1) + `"}]}`
		f.resp[runsPath(head)] = `{"check_runs": [{"name": "Lint", "conclusion": "failure"}]}`
		for i := 1; i < 40; i++ {
			f.resp["repos/acme/tool/commits/"+sha(i)] = `{"sha": "` + sha(i) + `", "parents": [{"sha": "` + sha(i+1) + `"}]}`
			f.resp[runsPath(sha(i))] = `{"check_runs": [{"name": "Lint", "conclusion": "failure"}]}`
		}
		p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
		if err != nil {
			t.Fatal(err)
		}
		c := checkOf(p, CheckCI)
		if len(p.PassedOver) != MaxWalk || p.SHA != "" || !strings.HasSuffix(c.Detail, "none of the newest 30 commits on main passed CI") {
			t.Errorf("%d passed over, sha %q, ci %q", len(p.PassedOver), p.SHA, c.Detail)
		}
		if f.calls[runsPath(sha(MaxWalk))] != 0 {
			t.Errorf("checked commit %d", MaxWalk+1)
		}
	})
	t.Run("at a root commit, before any tag", func(t *testing.T) {
		f := walkable()
		f.resp["repos/acme/tool/git/matching-refs/tags/v"] = `[]`
		f.resp["repos/acme/tool/commits?sha=main&per_page=100"] = `[{"sha": "` + head + `", "commit": {"message": "feat: x"}}]`
		f.resp["repos/acme/tool/commits/main"] = `{"sha": "` + head + `", "parents": []}`
		p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
		if err != nil {
			t.Fatal(err)
		}
		if c := checkOf(p, CheckCI); p.SHA != "" || !strings.HasSuffix(c.Detail, "no commit on main passed CI") {
			t.Errorf("sha %q ci %q", p.SHA, c.Detail)
		}
	})
	t.Run("a history read fails", func(t *testing.T) {
		f := walkable()
		f.errs = map[string]error{"repos/acme/tool/commits/" + mid: errors.New("HTTP 502")}
		if _, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"}); err == nil || !strings.Contains(err.Error(), "read acme/tool's main history: HTTP 502") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("the tag's commit can't be read", func(t *testing.T) {
		f := walkable()
		f.errs = map[string]error{"repos/acme/tool/commits/v1.10.0-rc.1": errors.New("HTTP 502")}
		if _, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"}); err == nil || !strings.Contains(err.Error(), "read acme/tool's v1.10.0-rc.1: HTTP 502") {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("ci_checks that don't parse", func(t *testing.T) {
		f := walkable()
		f.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` +
			b64(strings.Replace(gatedYML, `'["Lint", "Test (ubuntu-latest)", "Vulnerabilities"]'`, "Lint", 1)) + `"}`
		p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
		if err != nil {
			t.Fatal(err)
		}
		want := `release.yml: ci_checks isn't a JSON array of check names: "invalid character 'L' looking for beginning of value"`
		if c := checkOf(p, CheckCI); c.OK || c.Detail != want {
			t.Errorf("ci = %+v, want %q", c, want)
		}
	})
}

// TestNewPlan_OldPinRefusesAnOlderCommit: a caller on ship before v0.14.0
// can release only HEAD, so a plan for an older commit says so.
func TestNewPlan_OldPinRefusesAnOlderCommit(t *testing.T) {
	f := walkable()
	f.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` +
		b64(strings.Replace(gatedYML, "# v0.14.0", "# v0.13.0", 1)) + `"}`
	p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
	if err != nil {
		t.Fatal(err)
	}
	c := checkOf(p, CheckWorkflow)
	want := "release.yml pins ship v0.13.0, which releases only main's HEAD (1111111), not 3333333; ship v0.14.0 and later release an older commit"
	if p.Ready() || c.OK || c.Detail != want {
		t.Errorf("workflow = %+v, want %q", c, want)
	}
	// HEAD green: the old pin is fine.
	f.resp[runsPath(head)] = `{"check_runs": [` + required("success", "success", "success") + `]}`
	if p, err = NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"}); err != nil || !p.Ready() {
		t.Errorf("green HEAD on an old pin: %v, %v", err, p.Failed())
	}
}

// TestNewPlan_UnreadablePinPassesSayingSo: a pin gh-hud can't read a
// version from can be any age, so the plan passes an older commit instead
// of refusing it — ship's settings job decides in the run — but the check
// says the pin is unreadable, so that refusal isn't a surprise (#853).
func TestNewPlan_UnreadablePinPassesSayingSo(t *testing.T) {
	want := "release.yml; its ship pin is unreadable, so gh-hud can't tell how old it is: ship's settings job decides"
	for _, tc := range []struct{ name, yml string }{
		{"a bare SHA without the pin comment", strings.Replace(gatedYML, " # v0.14.0", "", 1)},
		{"a prerelease ref", strings.Replace(gatedYML, "b75cdbd500b23b273160103997dee113492e6a96 # v0.14.0", "v0.13.0-rc1", 1)},
		{"a branch ref", strings.Replace(gatedYML, "b75cdbd500b23b273160103997dee113492e6a96 # v0.14.0", "main", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := walkable()
			f.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` + b64(tc.yml) + `"}`
			p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
			if err != nil {
				t.Fatal(err)
			}
			c := checkOf(p, CheckWorkflow)
			if !p.Ready() || !c.OK || c.Detail != want {
				t.Errorf("workflow = %+v, ready %v: want ok with %q", c, p.Ready(), want)
			}
		})
	}
	// The note is the workflow's, not the commit's: a green HEAD, which no
	// pin refuses, shows it too.
	t.Run("a HEAD release", func(t *testing.T) {
		f := walkable()
		f.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` +
			b64(strings.Replace(gatedYML, " # v0.14.0", "", 1)) + `"}`
		f.resp[runsPath(head)] = `{"check_runs": [` + required("success", "success", "success") + `]}`
		p, err := NewPlan(t.Context(), f, PlanOptions{Repo: "acme/tool"})
		if err != nil {
			t.Fatal(err)
		}
		c := checkOf(p, CheckWorkflow)
		if !p.Ready() || !c.OK || c.Detail != want || p.SHA != head {
			t.Errorf("workflow = %+v, ready %v: want ok with %q", c, p.Ready(), want)
		}
	})
}

// cutGreen cuts v1.10.0 of walkable()'s green commit; the dispatch makes
// its run show up.
func cutGreen(t *testing.T, f *fakeGitHub, tries int) (*CutResult, error) {
	t.Helper()
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	f.resp[runs] = `{"workflow_runs": []}`
	f.onPost = func() {
		f.fakeAPI.mu.Lock()
		f.resp[runs] = `{"workflow_runs": [
			{"head_sha": "` + head + `", "html_url": "https://x/runs/head", "created_at": "2026-12-23T12:00:01Z"},
			{"head_sha": "` + green + `", "html_url": "https://x/runs/green", "created_at": "2026-12-23T12:00:01Z"}]}`
		f.fakeAPI.mu.Unlock()
	}
	return Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: green,
		Now: func() time.Time { return now }, Poll: time.Millisecond, Tries: tries})
}

const (
	createRef  = "POST repos/acme/tool/git/refs"
	dispatchWF = "POST repos/acme/tool/actions/workflows/release.yml/dispatches"
	// deleteRef is the path dropBranch sends: the ship/release/ prefix
	// literal, the tag url.PathEscape'd. A valid tag like v1.10.0 escapes
	// to itself, so the literal is the escaped form; the raw prefix fails
	// a dropBranch that escapes the whole branch. forceRef stays raw —
	// ForceRef interpolates the branch unescaped (design D4 of
	// escape-deferred-delete-ref).
	deleteRef   = "DELETE repos/acme/tool/git/refs/heads/ship/release/v1.10.0"
	forceRef    = "PATCH repos/acme/tool/git/refs/heads/ship/release/v1.10.0 sha=" + green
	wantCreate  = `repos/acme/tool/git/refs {"ref":"refs/heads/ship/release/v1.10.0","sha":"` + green + `"}`
	wantDispSRB = `repos/acme/tool/actions/workflows/release.yml/dispatches {"inputs[tag]":"v1.10.0","ref":"ship/release/v1.10.0"}`
)

// TestCut_OlderCommitFromAReleaseBranch: the branch is made at the commit,
// the workflow runs on it, the run on that commit is found, and the branch
// is deleted after.
func TestCut_OlderCommitFromAReleaseBranch(t *testing.T) {
	f := walkable()
	res, err := cutGreen(t, f, 3)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{createRef, dispatchWF, deleteRef}; !slices.Equal(f.writes, want) {
		t.Errorf("writes = %q, want %q", f.writes, want)
	}
	if want := []string{wantCreate, wantDispSRB}; !slices.Equal(f.posts, want) {
		t.Errorf("posts = %q, want %q", f.posts, want)
	}
	if res.RunURL != "https://x/runs/green" || res.Ref != "ship/release/v1.10.0" || res.CleanupErr != "" || res.Plan.SHA != green {
		t.Errorf("result = %+v", res)
	}
}

// TestCut_HeadOnTheBranch: HEAD green is dispatched on the default branch,
// with no release branch.
func TestCut_HeadOnTheBranch(t *testing.T) {
	f := walkable()
	f.resp[runsPath(head)] = `{"check_runs": [` + required("success", "success", "success") + `]}`
	res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: head, Poll: time.Millisecond, Tries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.writes, []string{dispatchWF}) || res.Ref != "main" {
		t.Errorf("writes %q ref %q, want only the dispatch on main", f.writes, res.Ref)
	}
}

// TestCut_HeadMovedSinceThePlan: the commit you approved is released even
// though the branch moved on, from a release branch.
func TestCut_HeadMovedSinceThePlan(t *testing.T) {
	f := walkable()
	f.resp[runsPath(green)] = `{"check_runs": [` + required("success", "success", "success") + `]}`
	res, err := cutGreen(t, f, 1)
	if err != nil || res.Plan.SHA != green || res.Ref != "ship/release/v1.10.0" {
		t.Fatalf("cut = %+v, %v", res, err)
	}
	if f.calls[runsPath(head)] != 0 {
		t.Error("judged HEAD's CI for a cut of an older commit")
	}
}

// TestCut_LegacyHeadRefusesARedHead: a request that sends no sha gets the
// pre-sha behavior — the plan's HEAD judged on its own CI, never a walk
// back — so a red HEAD with a green ancestor refuses the cut instead of
// releasing the ancestor.
func TestCut_LegacyHeadRefusesARedHead(t *testing.T) {
	f := walkable()
	_, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", PlanHead: head, Poll: time.Millisecond, Tries: 1})
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "ci: 1111111: ci_checks not passed: Lint in_progress, Test (ubuntu-latest) in_progress") {
		t.Errorf("err = %v, want ErrRefused naming 1111111's CI", err)
	}
	if len(f.writes) != 0 {
		t.Errorf("wrote %q despite refusing", f.writes)
	}
	// The green ancestor stays unreleased: the walk never read its CI.
	if f.calls[runsPath(green)] != 0 {
		t.Error("walked back to the green ancestor for a request that sent no sha")
	}
}

// TestCut_ReleaseBranchLeftOver: a branch from an earlier cut is moved to
// the commit with force.
func TestCut_ReleaseBranchLeftOver(t *testing.T) {
	f := walkable()
	f.writeErr = map[string]error{createRef: errors.New("HTTP 422: Reference already exists")}
	if _, err := cutGreen(t, f, 1); err != nil {
		t.Fatal(err)
	}
	if want := []string{createRef, forceRef, dispatchWF, deleteRef}; !slices.Equal(f.writes, want) {
		t.Errorf("writes = %q, want %q", f.writes, want)
	}
}

// TestCut_ReleaseBranchCleanup: the branch is deleted on every way out
// once it was made, and a delete that fails says so.
func TestCut_ReleaseBranchCleanup(t *testing.T) {
	t.Run("the dispatch fails", func(t *testing.T) {
		f := walkable()
		f.writeErr = map[string]error{dispatchWF: errors.New("HTTP 403")}
		_, err := cutGreen(t, f, 1)
		if err == nil || !strings.Contains(err.Error(), "run acme/tool's release.yml for v1.10.0: HTTP 403") {
			t.Errorf("err = %v", err)
		}
		if want := []string{createRef, dispatchWF, deleteRef}; !slices.Equal(f.writes, want) {
			t.Errorf("writes = %q, want %q", f.writes, want)
		}
	})
	t.Run("no run shows up", func(t *testing.T) {
		f := walkable()
		res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: "v1.10.0", Head: green, Poll: time.Millisecond, Tries: 2})
		if err != nil || res.RunURL != "" {
			t.Fatalf("cut = %+v, %v", res, err)
		}
		if f.writes[len(f.writes)-1] != deleteRef {
			t.Errorf("writes = %q, want the branch deleted last", f.writes)
		}
	})
	t.Run("the branch can't be made", func(t *testing.T) {
		f := walkable()
		f.writeErr = map[string]error{createRef: errors.New("HTTP 403"), forceRef: errors.New("HTTP 403")}
		_, err := cutGreen(t, f, 1)
		if err == nil || !strings.Contains(err.Error(), "push ship/release/v1.10.0 at 3333333 in acme/tool") {
			t.Errorf("err = %v", err)
		}
		if want := []string{createRef, forceRef}; !slices.Equal(f.writes, want) {
			t.Errorf("writes = %q, want no dispatch and nothing to delete", f.writes)
		}
	})
	t.Run("the delete fails", func(t *testing.T) {
		f := walkable()
		f.writeErr = map[string]error{deleteRef: errors.New("HTTP 502")}
		res, err := cutGreen(t, f, 1)
		if err != nil || res.CleanupErr != "couldn't delete ship/release/v1.10.0 in acme/tool (HTTP 502); delete it by hand" {
			t.Errorf("cut = %+v, %v", res, err)
		}
	})
	t.Run("the delete fails after the dispatch did", func(t *testing.T) {
		f := walkable()
		f.writeErr = map[string]error{dispatchWF: errors.New("HTTP 403"), deleteRef: errors.New("HTTP 502")}
		if _, err := cutGreen(t, f, 1); err == nil || !strings.Contains(err.Error(), "HTTP 403; couldn't delete ship/release/v1.10.0") {
			t.Errorf("err = %v", err)
		}
	})
}

// TestCut_TakesATagUpToTheRefLimit: a tag whose ship/release branch is
// GitHub's 255-byte ref-name limit exactly still cuts (#812): the branch
// is made, dispatched on and deleted as for any tag. The byte counts are
// literal on purpose — deriving them from maxRefName would move the
// boundary with the constant and hide an off-by-one.
func TestCut_TakesATagUpToTheRefLimit(t *testing.T) {
	f := walkable()
	// "v2.0.0-" is 7 bytes: 235 more make the tag 242, and with the
	// 13-byte ship/release/ prefix the branch 255, the limit exactly.
	tag := "v2.0.0-" + strings.Repeat("a", 235)
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	runs := "repos/acme/tool/actions/workflows/release.yml/runs?event=workflow_dispatch&per_page=5"
	f.resp[runs] = `{"workflow_runs": []}`
	f.onPost = func() {
		f.fakeAPI.mu.Lock()
		f.resp[runs] = `{"workflow_runs": [
			{"head_sha": "` + green + `", "html_url": "https://x/runs/green", "created_at": "2026-12-23T12:00:01Z"}]}`
		f.fakeAPI.mu.Unlock()
	}
	res, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: tag, Head: green,
		Now: func() time.Time { return now }, Poll: time.Millisecond, Tries: 1})
	if err != nil {
		t.Fatal(err)
	}
	branch := "ship/release/" + tag
	if res.Ref != branch || len(branch) != 255 || res.RunURL != "https://x/runs/green" || res.CleanupErr != "" {
		t.Errorf("ref %q (%d bytes), run %q, cleanup %q; want the 255-byte branch, the run, no cleanup error",
			res.Ref, len(res.Ref), res.RunURL, res.CleanupErr)
	}
	if want := []string{
		"POST repos/acme/tool/git/refs",
		"POST repos/acme/tool/actions/workflows/release.yml/dispatches",
		// The DELETE path carries the tag url.PathEscape'd (dropBranch);
		// this tag is digits, dots, hyphens and a's — nothing escaping
		// changes — so the recorded path is the branch itself.
		"DELETE repos/acme/tool/git/refs/heads/" + branch,
	}; !slices.Equal(f.writes, want) {
		t.Errorf("writes = %q, want %q", f.writes, want)
	}
	wantPosts := []string{
		`repos/acme/tool/git/refs {"ref":"refs/heads/` + branch + `","sha":"` + green + `"}`,
		`repos/acme/tool/actions/workflows/release.yml/dispatches {"inputs[tag]":"` + tag + `","ref":"` + branch + `"}`,
	}
	if !slices.Equal(f.posts, wantPosts) {
		t.Errorf("posts = %q, want %q", f.posts, wantPosts)
	}
}

// TestCut_RefusesATagPastTheRefLimit: a tag whose ship/release branch
// would run past GitHub's 255-byte ref-name limit is refused before any
// branch-creating call (#812) — pushBranch would otherwise surface
// GitHub's opaque rejection mid-cut.
func TestCut_RefusesATagPastTheRefLimit(t *testing.T) {
	f := walkable()
	// One byte past the fitting tag: 236 a's make the tag 243 and the
	// branch 256.
	tag := "v2.0.0-" + strings.Repeat("a", 236)
	_, err := Cut(t.Context(), f, CutOptions{Repo: "acme/tool", Tag: tag, Head: green, Poll: time.Millisecond, Tries: 1})
	want := "release refused: cut acme/tool " + tag + ": the ship/release branch would be 256 bytes, over GitHub's 255-byte ref-name limit"
	if !errors.Is(err, ErrRefused) || err.Error() != want {
		t.Errorf("err = %v, want ErrRefused with %q", err, want)
	}
	// The refusal came before any write: no branch was pushed, forced,
	// dispatched on or deleted.
	if len(f.writes) != 0 {
		t.Errorf("wrote %q despite refusing", f.writes)
	}
}

// TestCut_OldPinRefusesAnOlderCommit: no branch, no dispatch.
func TestCut_OldPinRefusesAnOlderCommit(t *testing.T) {
	f := walkable()
	f.resp["repos/acme/tool/contents/.github/workflows/release.yml"] = `{"content": "` +
		b64(strings.Replace(gatedYML, "# v0.14.0", "# v0.13.0", 1)) + `"}`
	_, err := cutGreen(t, f, 1)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "pins ship v0.13.0, which releases only main's HEAD") {
		t.Errorf("err = %v", err)
	}
	if len(f.writes) != 0 {
		t.Errorf("wrote %q despite refusing", f.writes)
	}
}

var _ Dispatcher = (*fakeGitHub)(nil)

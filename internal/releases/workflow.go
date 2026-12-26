package releases

// Ship-workflow discovery: finding the workflow a release runs, the
// way `gh ship` finds it.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/mod/semver"
	"gopkg.in/yaml.v3"
)

// releaseWorkflow is a repo's release workflow and what its call to ship
// says about the release.
type releaseWorkflow struct {
	File string // "" when no workflow calls ship with a tag input
	// CIChecks is the caller's ci_checks: the check runs ship's preflight
	// requires. Empty when it passes none, or when they don't parse
	// (CIChecksErr says why).
	CIChecks    []string
	CIChecksErr string
	// Pin is the lowest ship version (from the "# vX.Y.Z" pin comment, or
	// a version ref) the caller pins tag-release.yml, npm-release.yml or
	// cue-release.yml to; "" for none read.
	Pin string
	// PinUnreadable says the caller pins one of those workflows to a ref
	// no version reads out of: a bare SHA without the pin comment, a
	// prerelease or branch ref. Pin is "" then, so without this flag an
	// unreadable pin would read as new enough. The release still isn't
	// refused — ship re-checks the pin in its own preflight, which is why
	// gh-hud fails open — but the plan's workflow check says the pin is
	// unreadable. A bool, not a CIChecksErr-style message, because the
	// reason never varies; the wording lives in workflowCheck (#853).
	PinUnreadable bool
	// Nonce says the workflow declares a nonce workflow_dispatch input
	// (#829): a cut sends one, and the run name carries it.
	Nonce bool
}

// releaseBranchSince is the ship release whose tag-release.yml,
// npm-release.yml and cue-release.yml first take a ship/release/<tag>
// branch: an older pin releases only the default branch's HEAD.
// go-release.yml takes any branch.
const releaseBranchSince = "v0.14.0"

// OldPin is the pin when it's older than releaseBranchSince, "" when it
// isn't (or isn't known — PinUnreadable tells an unreadable pin from no
// pin at all).
func (w releaseWorkflow) OldPin() string {
	if w.Pin != "" && semver.Compare(w.Pin, releaseBranchSince) < 0 {
		return w.Pin
	}
	return ""
}

// shipPin is a call to a ship workflow whose settings job decides the
// branch, with its ref and an optional "# vX.Y.Z" comment.
var (
	shipPin     = regexp.MustCompile(`jflowers/ship/\.github/workflows/(?:tag|npm|cue)-release\.yml@\S+(?:[ \t]+#[ \t]*v[0-9][0-9.]*)?`)
	trailingVer = regexp.MustCompile(`v[0-9]+\.[0-9]+\.[0-9]+$`)
)

// pinOf is the lowest ship version raw pins those workflows to, as ship's
// old_pin reads it. unreadable says a pin is present that no version
// reads out of — a bare SHA without the comment, a prerelease or branch
// ref. It isn't refused: ship re-checks the pin in its own preflight, so
// gh-hud discloses it in the plan's check detail instead (#853).
func pinOf(raw []byte) (pin string, unreadable bool) {
	for _, m := range shipPin.FindAll(raw, -1) {
		v := string(trailingVer.Find(m))
		if v == "" {
			unreadable = true
			continue
		}
		if pin == "" || semver.Compare(v, pin) < 0 {
			pin = v
		}
	}
	return pin, unreadable
}

// shipWorkflow is the repo's release workflow the way `gh ship` finds it:
// the first .github/workflows file, by name, with a workflow_dispatch tag
// input and a job that uses jflowers/ship. File is "" when there's none.
func shipWorkflow(ctx context.Context, api API, repo string) (releaseWorkflow, error) {
	var files []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := api.REST(ctx, "repos/"+repo+"/contents/.github/workflows", &files); err != nil {
		if notFound(err) {
			return releaseWorkflow{}, nil
		}
		return releaseWorkflow{}, fmt.Errorf("list %s's workflows: %w", repo, err)
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	for _, f := range files {
		if f.Type != "file" || (!strings.HasSuffix(f.Name, ".yml") && !strings.HasSuffix(f.Name, ".yaml")) {
			continue
		}
		var file struct {
			Content string `json:"content"`
		}
		if err := api.REST(ctx, "repos/"+repo+"/contents/.github/workflows/"+url.PathEscape(f.Name), &file); err != nil {
			return releaseWorkflow{}, fmt.Errorf("read %s's %s: %w", repo, f.Name, err)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
		if err != nil {
			return releaseWorkflow{}, fmt.Errorf("decode %s's %s: %w", repo, f.Name, err)
		}
		if ok, nonce := callsShipWithTag(raw); ok {
			w := releaseWorkflow{File: f.Name, Nonce: nonce}
			w.Pin, w.PinUnreadable = pinOf(raw)
			w.CIChecks, w.CIChecksErr = ciChecksOf(raw)
			return w, nil
		}
	}
	return releaseWorkflow{}, nil
}

// ciChecksOf is the first ci_checks a job of the workflow passes ship,
// in the file's job order: a JSON array of check-run names.
func ciChecksOf(raw []byte) ([]string, string) {
	var wf struct {
		Jobs yaml.Node `yaml:"jobs"`
	}
	if yaml.Unmarshal(raw, &wf) != nil || wf.Jobs.Kind != yaml.MappingNode {
		return nil, ""
	}
	for i := 1; i < len(wf.Jobs.Content); i += 2 {
		var job struct {
			With struct {
				CIChecks string `yaml:"ci_checks"`
			} `yaml:"with"`
		}
		if wf.Jobs.Content[i].Decode(&job) != nil || strings.TrimSpace(job.With.CIChecks) == "" {
			continue
		}
		var names []string
		if err := json.Unmarshal([]byte(job.With.CIChecks), &names); err != nil {
			return nil, "ci_checks isn't a JSON array of check names: " + oneLine(err.Error())
		}
		return names, ""
	}
	return nil, ""
}

// oneLine makes untrusted text safe for one check detail line, the way
// shortSHA bounds a repo-controlled SHA (#851). Quote folds control
// characters — newlines, carriage returns, tabs, ANSI escapes, and the
// non-printable Unicode ones, NEL and the line and paragraph separators
// included — into backslash escapes, so a crafted workflow can't split
// or pad the CLI or Mac line the detail lands in, and the quotes mark
// where gh-hud's words end and the foreign error begins. Past 120 runes
// it cuts with an ellipsis, so the width stays bounded too.
func oneLine(s string) string {
	q := strconv.Quote(s)
	if r := []rune(q); len(r) > 120 {
		return string(r[:119]) + "…"
	}
	return q
}

// callsShipWithTag says a workflow has a workflow_dispatch tag input and
// a job that uses a jflowers/ship reusable workflow, and whether it also
// declares a nonce input.
func callsShipWithTag(raw []byte) (ok, nonce bool) {
	var wf struct {
		On struct {
			WorkflowDispatch struct {
				Inputs map[string]any `yaml:"inputs"`
			} `yaml:"workflow_dispatch"`
		} `yaml:"on"`
		Jobs map[string]struct {
			Uses string `yaml:"uses"`
		} `yaml:"jobs"`
	}
	if yaml.Unmarshal(raw, &wf) != nil {
		return false, false // `on: push` and the like don't decode into the struct
	}
	if _, ok := wf.On.WorkflowDispatch.Inputs["tag"]; !ok {
		return false, false
	}
	_, nonce = wf.On.WorkflowDispatch.Inputs[NonceInput]
	for _, j := range wf.Jobs {
		if strings.HasPrefix(j.Uses, "jflowers/ship/") {
			return true, nonce
		}
	}
	return false, false
}

package releases

// Ship-workflow discovery: finding the workflow a release runs, the
// way `gh ship` finds it.

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// shipWorkflow is the repo's release workflow the way `gh ship` finds it:
// the first .github/workflows file, by name, with a workflow_dispatch tag
// input and a job that uses jflowers/ship. "" when there's none.
func shipWorkflow(ctx context.Context, api API, repo string) (string, error) {
	var files []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if err := api.REST(ctx, "repos/"+repo+"/contents/.github/workflows", &files); err != nil {
		if notFound(err) {
			return "", nil
		}
		return "", fmt.Errorf("list %s's workflows: %w", repo, err)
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
			return "", fmt.Errorf("read %s's %s: %w", repo, f.Name, err)
		}
		raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(file.Content, "\n", ""))
		if err != nil {
			return "", fmt.Errorf("decode %s's %s: %w", repo, f.Name, err)
		}
		if callsShipWithTag(raw) {
			return f.Name, nil
		}
	}
	return "", nil
}

// callsShipWithTag says a workflow has a workflow_dispatch tag input and
// a job that uses a jflowers/ship reusable workflow.
func callsShipWithTag(raw []byte) bool {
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
		return false // `on: push` and the like don't decode into the struct
	}
	if _, ok := wf.On.WorkflowDispatch.Inputs["tag"]; !ok {
		return false
	}
	for _, j := range wf.Jobs {
		if strings.HasPrefix(j.Uses, "jflowers/ship/") {
			return true
		}
	}
	return false
}

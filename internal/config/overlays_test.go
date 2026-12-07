package config

import (
	"strings"
	"testing"
)

func TestLoadOverlays(t *testing.T) {
	c, err := loadString(t, `
[[overlays]]
repo = "jflowers/fullsend-ai-uf-agents"
linked_into = "fullsend-ai/agents"

[[overlays]]
repo = "jflowers/fullsend-ai-uf-fullsend"
linked_into = "fullsend-ai/fullsend"
`)
	if err != nil {
		t.Fatal(err)
	}
	hosts := c.OverlayHosts()
	if len(hosts) != 2 || hosts["jflowers/fullsend-ai-uf-agents"] != "fullsend-ai/agents" || hosts["jflowers/fullsend-ai-uf-fullsend"] != "fullsend-ai/fullsend" {
		t.Errorf("OverlayHosts = %v", hosts)
	}

	none, err := loadString(t, "")
	if err != nil {
		t.Fatal(err)
	}
	if none.OverlayHosts() != nil {
		t.Errorf("no [[overlays]]: OverlayHosts = %v, want nil", none.OverlayHosts())
	}
}

func TestLoadOverlaysRefusesBadEntries(t *testing.T) {
	for _, tc := range []struct{ name, toml, want string }{
		{"repo not owner/name", "[[overlays]]\nrepo = \"agents\"\nlinked_into = \"fullsend-ai/agents\"\n", `repo "agents"`},
		{"linked_into missing", "[[overlays]]\nrepo = \"jflowers/uf-agents\"\n", `linked_into ""`},
		{"linked_into too deep", "[[overlays]]\nrepo = \"jflowers/uf-agents\"\nlinked_into = \"a/b/c\"\n", `linked_into "a/b/c"`},
		{"same repo", "[[overlays]]\nrepo = \"a/b\"\nlinked_into = \"A/b\"\n", "both"},
		{"twice", "[[overlays]]\nrepo = \"a/b\"\nlinked_into = \"c/d\"\n[[overlays]]\nrepo = \"A/B\"\nlinked_into = \"e/f\"\n", "twice"},
	} {
		_, err := loadString(t, tc.toml)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to mention %q", tc.name, err, tc.want)
		}
	}
}

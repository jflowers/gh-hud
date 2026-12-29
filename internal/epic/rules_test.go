package epic

import (
	"slices"
	"strings"
	"testing"
)

func TestWrittenRules(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want []string
	}{
		"bold label between others": {
			"**Done when**\n- It ships.\n\n**Rules for every piece**\n- Keep `v1` working.\n- Pin v2 exactly.\n\n**Order.** The spike first:\n- not a rule",
			[]string{"Keep `v1` working.", "Pin v2 exactly."}},
		"heading, crlf": {
			"## Rules\r\n\r\n* One.\r\n* Two.\r\n\r\n## Notes\r\n* not a rule",
			[]string{"One.", "Two."}},
		"bold ends at a heading":         {"**Rules:**\n- One.\n# Notes\n- not a rule", []string{"One."}},
		"colon after the bold":           {"**Rules**:\n- One.", []string{"One."}},
		"bold inside a heading":          {"### **Rules for all pieces** ###\n1. One.\n2) Two.", []string{"One.", "Two."}},
		"heading keeps what is under it": {"## Rules\n**Code**\n- One.\n### Docs\n- Two.\n## Next\n- not a rule", []string{"One.", "Two."}},
		"a heading ends an item":         {"## Rules\n- One.\n### Docs\n- Two.", []string{"One.", "Two."}},
		"two sections":                   {"## Rules\n- One.\n## Other\n- not a rule\n## Rules for each piece\n- Two.", []string{"One.", "Two."}},
		"wrapped, nested and code": {
			"## Rules\n- Pin v2\nexactly:\n  - in CI\n\n  and in the image.\n- Run\n```sh\n# Rules\n- make ci\n```\n- Last.",
			[]string{"Pin v2 exactly: - in CI and in the image.", "Run ```sh # Rules - make ci ```", "Last."}},
		"prose around the list":        {"## Rules\nEach piece keeps these:\n\n- One.\n\nNo exceptions.\n- Two.", []string{"One.", "Two."}},
		"checkboxes dropped":           {"## Rules\n- [ ] One.\n- [x] Two.", []string{"One.", "Two."}},
		"comments unread":              {"## Rules\n- One.\n<!-- - Hidden. -->\n<!--\n- Hidden too.\n-->\n- Two.", []string{"One.", "Two."}},
		"label in a fence":             {"```\n## Rules\n- not a rule\n```\n- nor this", nil},
		"another heading about rules":  {"## Rules engine\n- not a rule\n\n**Rules** are hard.\n- nor this", nil},
		"an empty section is no rules": {"## Rules\n\n## Next\n- not a rule", nil},
		"no section":                   {"- a list\n- of things", nil},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := WrittenRules(tc.body)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

// A rule is never left out quietly: what can't be carried is refused.
func TestWrittenRules_Refuses(t *testing.T) {
	const noList = "the epic's rules section has no list: write each rule as a list item"
	for name, tc := range map[string]struct{ body, want string }{
		"too many":              {"## Rules\n" + strings.Repeat("- r\n", 25), "the plan has 25 rules, more than 24"},
		"too long":              {"## Rules\n- ok\n- " + strings.Repeat("x", 501), "a rule is over 500 characters: rule 2"},
		"prose only":            {"**Rules.** Keep v1 working.", noList},
		"paragraph only":        {"## Rules\nKeep v1 working.\n## Next\n- a", noList},
		"second section, prose": {"## Rules\n- One.\n## Rules for every piece\nTwo.", noList},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := WrittenRules(tc.body)
			if err == nil || got != nil || err.Error() != tc.want {
				t.Errorf("rules %q, err %v; want no rules and %q", got, err, tc.want)
			}
		})
	}
}

func TestWrittenRules_AtTheLimits(t *testing.T) {
	long := strings.Repeat("x", 500)
	got, err := WrittenRules("## Rules\n" + strings.Repeat("- r\n", 23) + "- " + long)
	if err != nil {
		t.Fatal(err)
	}
	if want := append(slices.Repeat([]string{"r"}, 23), long); !slices.Equal(got, want) {
		t.Errorf("rules = %q, want 23 short ones and the long one", got)
	}
}

func TestFromStructure_Rules(t *testing.T) {
	facts := map[string]Fact{"acme/app#2": {Kind: "Issue", Title: "two"}}
	t.Run("on the plan", func(t *testing.T) {
		p, err := FromStructure([]string{"acme/app#2"}, nil, "## Rules\n- One.\n- Two.", facts)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"One.", "Two."}; !slices.Equal(p.Rules, want) {
			t.Errorf("rules = %q, want %q", p.Rules, want)
		}
	})
	t.Run("refused", func(t *testing.T) {
		p, err := FromStructure([]string{"acme/app#2"}, nil, "## Rules\n"+strings.Repeat("- r\n", 25), facts)
		if p != nil || err == nil || err.Error() != "the plan has 25 rules, more than 24" {
			t.Errorf("plan %+v, err %v; want no plan and the count refused", p, err)
		}
	})
}

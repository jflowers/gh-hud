package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// [supervisor.council] configures the council gh-hud convenes after a
// delegable supervisor proposal (have-gh-hud-convene-the-council-itself,
// supervisor-council-FR-008): timeout_secs defaults to 30 and min_reviewers
// to 2 when the table is absent or leaves them unset, values in range load
// as written, and a reviewer without its own timeout runs with the
// council's. The warning paths — out-of-range numbers, an unparsable
// table — live in TestLoadSupervisorCouncilWarns.
func TestLoadSupervisorCouncil(t *testing.T) {
	load := func(body string) (*Config, error) {
		path := filepath.Join(t.TempDir(), "config.toml")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return Load(path)
	}
	// No [supervisor.council] at all: the defaults, no reviewers and no
	// warning — the council stays off, the owner decides.
	cfg, err := load("[supervisor]\nenabled = true\n")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Supervisor.Council; got.TimeoutSecs != DefaultCouncilTimeoutSecs || got.MinReviewers != DefaultCouncilMinReviewers || len(got.Reviewers) != 0 {
		t.Errorf("council defaults = %+v, want timeout %d, min %d and no reviewers", got, DefaultCouncilTimeoutSecs, DefaultCouncilMinReviewers)
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings = %v, want none", cfg.Warnings)
	}
	// The design D2 shape: two reviewers with their models and lenses, the
	// first running with the council's timeout, the second its own.
	cfg, err = load(`
[supervisor.council]
timeout_secs = 45
min_reviewers = 2

[[supervisor.council.reviewers]]
model = "anthropic/claude-sonnet-4"
lens = "evidence"

[[supervisor.council.reviewers]]
model = "openai/gpt-4o"
lens = "process"
timeout_secs = 60
`)
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.Supervisor.Council
	if c.TimeoutSecs != 45 || c.MinReviewers != 2 {
		t.Errorf("council = %+v, want timeout 45 and min 2 as written", c)
	}
	if len(c.Reviewers) != 2 {
		t.Fatalf("reviewers = %+v, want two", c.Reviewers)
	}
	if r := c.Reviewers[0]; r.Model != "anthropic/claude-sonnet-4" || r.Lens != "evidence" || r.TimeoutSecs != 45 {
		t.Errorf("reviewers[0] = %+v, want its model and lens with the council's timeout (45)", r)
	}
	if r := c.Reviewers[1]; r.Model != "openai/gpt-4o" || r.Lens != "process" || r.TimeoutSecs != 60 {
		t.Errorf("reviewers[1] = %+v, want its model and lens with its own timeout (60)", r)
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings = %v, want none — valid keys must not read as unknown", cfg.Warnings)
	}
	// Boundary values load as written: the timeout cap is usable, not
	// warned away, and min_reviewers above the configured reviewer count
	// is the documented way to leave every proposal with the owner.
	cfg, err = load("[supervisor.council]\ntimeout_secs = 600\nmin_reviewers = 5\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\n")
	if err != nil {
		t.Fatal(err)
	}
	c = cfg.Supervisor.Council
	if c.TimeoutSecs != MaxCouncilTimeoutSecs || c.MinReviewers != 5 {
		t.Errorf("council = %+v, want timeout %d and min 5 as written", c, MaxCouncilTimeoutSecs)
	}
	if len(c.Reviewers) != 1 || c.Reviewers[0].TimeoutSecs != MaxCouncilTimeoutSecs {
		t.Errorf("reviewers = %+v, want one running with the council's timeout", c.Reviewers)
	}
	if len(cfg.Warnings) != 0 {
		t.Errorf("warnings = %v, want none", cfg.Warnings)
	}
	// An empty table and an empty reviewers array are no reviewers, not
	// parse failures: the defaults, silently.
	for _, body := range []string{"[supervisor.council]\n", "[supervisor.council]\nreviewers = []\n"} {
		cfg, err = load(body)
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Supervisor.Council; got.TimeoutSecs != DefaultCouncilTimeoutSecs || got.MinReviewers != DefaultCouncilMinReviewers || len(got.Reviewers) != 0 {
			t.Errorf("council = %+v for %q, want the defaults and no reviewers", got, body)
		}
		if len(cfg.Warnings) != 0 {
			t.Errorf("warnings = %v for %q, want none", cfg.Warnings, body)
		}
	}
}

// supervisor-council-FR-008's warning path: an out-of-range timeout_secs or
// a min_reviewers below the floor draws a load warning naming the value and
// what loads instead — the council itself stays — while a table that cannot
// be parsed warns and runs the council as unset, never a failed load and
// never a partial one: one unparsable reviewer voids the whole table, the
// way one unparsable kind voids [supervisor.kinds]. Values a warning names
// are sanitized (control characters stripped, truncated) before they reach
// any log.
func TestLoadSupervisorCouncilWarns(t *testing.T) {
	outOfRange := fmt.Sprintf("config: [supervisor.council]: timeout_secs %%d: want 1 through %d; using the default %d", MaxCouncilTimeoutSecs, DefaultCouncilTimeoutSecs)
	clamped := fmt.Sprintf("config: [supervisor.council]: min_reviewers %%d: want %d or more; clamped to %d", DefaultCouncilMinReviewers, DefaultCouncilMinReviewers)
	sonnet := CouncilReviewerConfig{Model: "anthropic/claude-sonnet-4", Lens: "evidence", TimeoutSecs: DefaultCouncilTimeoutSecs}
	cases := []struct {
		name  string
		toml  string
		wants []string
		want  CouncilConfig
	}{
		{"timeout below 1", "[supervisor.council]\ntimeout_secs = 0\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\n", []string{
			fmt.Sprintf(outOfRange, 0),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{sonnet}}},
		{"timeout negative", "[supervisor.council]\ntimeout_secs = -5\n", []string{
			fmt.Sprintf(outOfRange, -5),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"timeout above the cap", "[supervisor.council]\ntimeout_secs = 601\n", []string{
			fmt.Sprintf(outOfRange, 601),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"min_reviewers below 2", "[supervisor.council]\nmin_reviewers = 1\n", []string{
			fmt.Sprintf(clamped, 1),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"min_reviewers negative", "[supervisor.council]\nmin_reviewers = -3\n", []string{
			fmt.Sprintf(clamped, -3),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		// Both numbers out of range: a warning each, the timeout first.
		{"both numbers out of range", "[supervisor.council]\ntimeout_secs = 0\nmin_reviewers = 1\n", []string{
			fmt.Sprintf(outOfRange, 0),
			fmt.Sprintf(clamped, 1),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"council is an integer", "[supervisor]\ncouncil = 3\n", []string{
			"config: [supervisor.council]: cannot be parsed (council = 3 is not a table); council runs as unset",
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"council is a string", "[supervisor]\ncouncil = \"text\"\n", []string{
			`config: [supervisor.council]: cannot be parsed (council = "text" is not a table); council runs as unset`,
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"timeout_secs is a string", "[supervisor.council]\ntimeout_secs = \"text\"\n", []string{
			`config: [supervisor.council]: cannot be parsed (toml: line 2 (last key "supervisor.council.timeout_secs"): incompatible types: TOML value has type string; destination has type integer); council runs as unset`,
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"reviewers is a string", "[supervisor.council]\nreviewers = \"text\"\n", []string{
			`config: [supervisor.council.reviewers]: cannot be parsed (reviewers = "text" is not an array of tables); council runs as unset`,
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"reviewers is an integer", "[supervisor.council]\nreviewers = 3\n", []string{
			"config: [supervisor.council.reviewers]: cannot be parsed (reviewers = 3 is not an array of tables); council runs as unset",
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"reviewers is a table", "[supervisor.council.reviewers]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\n", []string{
			"config: [supervisor.council.reviewers]: cannot be parsed (reviewers = map[lens:evidence model:anthropic/claude-sonnet-4] is not an array of tables); council runs as unset",
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"reviewer field is an integer", "[supervisor.council]\n[[supervisor.council.reviewers]]\nmodel = 3\n", []string{
			`config: [supervisor.council.reviewers[0]]: cannot be parsed (toml: line 3 (last key "supervisor.council.reviewers.model"): incompatible types: TOML value has type int64; destination has type string); council runs as unset`,
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		// Never a partial load: the parsable timeout and reviewer are
		// voided with the unparsable one, so nothing from the table
		// reaches a run.
		{"one unparsable reviewer voids the table", "[supervisor.council]\ntimeout_secs = 45\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\n[[supervisor.council.reviewers]]\nmodel = 3\n", []string{
			`config: [supervisor.council.reviewers[1]]: cannot be parsed (toml: line 7 (last key "supervisor.council.reviewers.model"): incompatible types: TOML value has type int64; destination has type string); council runs as unset`,
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"reviewer entry is a string", "[supervisor.council]\nreviewers = [\"a\"]\n", []string{
			`config: [supervisor.council.reviewers[0]]: cannot be parsed (toml: line 2 (last key "supervisor.council.reviewers"): type mismatch for config.councilReviewerTable: expected table but found string); council runs as unset`,
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		// A reviewer timeout out of range runs with the council's, which
		// may be the operator's own value, not the default.
		{"reviewer timeout above the cap", "[supervisor.council]\ntimeout_secs = 45\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\ntimeout_secs = 601\n", []string{
			fmt.Sprintf("config: [supervisor.council.reviewers[0]]: timeout_secs 601: want 1 through %d; using the council timeout 45", MaxCouncilTimeoutSecs),
		}, CouncilConfig{TimeoutSecs: 45, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{{Model: "anthropic/claude-sonnet-4", Lens: "evidence", TimeoutSecs: 45}}}},
		// A timeout the file set to 0 is out of range, not unset, so it
		// warns; an unset one (the case above) does not.
		{"reviewer timeout set to zero", "[supervisor.council]\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\ntimeout_secs = 0\n", []string{
			fmt.Sprintf("config: [supervisor.council.reviewers[0]]: timeout_secs 0: want 1 through %d; using the council timeout %d", MaxCouncilTimeoutSecs, DefaultCouncilTimeoutSecs),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{sonnet}}},
		{"council key typo", "[supervisor.council]\ntimeout_secs = 45\nbogus = \"x\"\n", []string{
			"config: unknown key supervisor.council.bogus",
		}, CouncilConfig{TimeoutSecs: 45, MinReviewers: DefaultCouncilMinReviewers}},
		{"reviewer key typo", "[supervisor.council]\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\nmodl = \"typo\"\n", []string{
			"config: unknown key supervisor.council.reviewers.modl",
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{sonnet}}},
		// A value longer than the warn cap is truncated to it, by runes.
		{"long value truncated", "[supervisor]\ncouncil = \"" + strings.Repeat("a", 600) + "\"\n", []string{
			fmt.Sprintf("config: [supervisor.council]: cannot be parsed (council = %q is not a table); council runs as unset", strings.Repeat("a", 500)),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(p, []byte(c.toml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(p)
			if err != nil {
				t.Fatalf("load: %v; FR-008 warns without failing", err)
			}
			if got, want := strings.Join(cfg.Warnings, "\n"), strings.Join(c.wants, "\n"); got != want {
				t.Errorf("warnings:\n got %q\nwant %q", got, want)
			}
			if got := cfg.Supervisor.Council; got.TimeoutSecs != c.want.TimeoutSecs || got.MinReviewers != c.want.MinReviewers || !slices.Equal(got.Reviewers, c.want.Reviewers) {
				t.Errorf("council = %+v, want %+v", got, c.want)
			}
		})
	}
}

// supervisor-council-FR-008's reviewer validation: a reviewer whose lens is
// neither evidence nor process, whose model misses the shared model-shape
// validator, or that sets no model warns naming the entry and is dropped —
// never a failed load, never a voided table — while the reviewers that
// remain keep their file order and the council keeps its own settings.
// Validation comes ahead of the timeout fallback, so a dropped reviewer
// never warns about the timeout of a run it will not make.
func TestSupervisorCouncilReviewerValidation(t *testing.T) {
	sonnet := CouncilReviewerConfig{Model: "anthropic/claude-sonnet-4", Lens: "evidence", TimeoutSecs: DefaultCouncilTimeoutSecs}
	gpt := CouncilReviewerConfig{Model: "openai/gpt-4o", Lens: "process", TimeoutSecs: DefaultCouncilTimeoutSecs}
	badLens := fmt.Sprintf("config: [supervisor.council.reviewers[%%d]]: lens %%q: want %q or %q; reviewer dropped", LensEvidence, LensProcess)
	badModel := fmt.Sprintf("config: [supervisor.council.reviewers[%%d]]: model %%q: %s; reviewer dropped", modelShapeHint)
	emptyModel := "config: [supervisor.council.reviewers[%d]]: model is empty; reviewer dropped"
	cases := []struct {
		name  string
		toml  string
		wants []string
		want  CouncilConfig
	}{
		{"valid reviewers load", "[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\n\n[[supervisor.council.reviewers]]\nmodel = \"openai/gpt-4o\"\nlens = \"process\"\n", nil,
			CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{sonnet, gpt}}},
		{"unknown lens drops the reviewer", "[supervisor.council]\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"gut\"\n", []string{
			fmt.Sprintf(badLens, 0, "gut"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"invalid model drops the reviewer", "[supervisor.council]\n[[supervisor.council.reviewers]]\nmodel = \"m/../../etc\"\nlens = \"evidence\"\n", []string{
			fmt.Sprintf(badModel, 0, "m/../../etc"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"missing model drops the reviewer", "[supervisor.council]\n[[supervisor.council.reviewers]]\nlens = \"process\"\n", []string{
			fmt.Sprintf(emptyModel, 0),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"whitespace model reads as empty", "[supervisor.council]\n[[supervisor.council.reviewers]]\nmodel = \"   \"\nlens = \"evidence\"\n", []string{
			fmt.Sprintf(emptyModel, 0),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		// A dropped reviewer keeps its siblings and the council's own
		// settings, and the warning still names the entry's file index.
		{"dropped reviewer keeps the rest", "[supervisor.council]\ntimeout_secs = 45\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"evidence\"\n\n[[supervisor.council.reviewers]]\nmodel = \"m/../../etc\"\nlens = \"process\"\ntimeout_secs = 60\n", []string{
			fmt.Sprintf(badModel, 1, "m/../../etc"),
		}, CouncilConfig{TimeoutSecs: 45, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{{Model: "anthropic/claude-sonnet-4", Lens: "evidence", TimeoutSecs: 45}}}},
		{"both fields invalid warn once each", "[supervisor.council]\n[[supervisor.council.reviewers]]\nmodel = \"m/../../etc\"\nlens = \"gut\"\n", []string{
			fmt.Sprintf(badLens, 0, "gut"),
			fmt.Sprintf(badModel, 0, "m/../../etc"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		{"dropped reviewer draws no timeout warning", "[supervisor.council]\ntimeout_secs = 45\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-sonnet-4\"\nlens = \"gut\"\ntimeout_secs = 601\n", []string{
			fmt.Sprintf(badLens, 0, "gut"),
		}, CouncilConfig{TimeoutSecs: 45, MinReviewers: DefaultCouncilMinReviewers}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(p, []byte(c.toml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(p)
			if err != nil {
				t.Fatalf("load: %v; FR-008 drops invalid reviewers without failing", err)
			}
			if got, want := strings.Join(cfg.Warnings, "\n"), strings.Join(c.wants, "\n"); got != want {
				t.Errorf("warnings:\n got %q\nwant %q", got, want)
			}
			if got := cfg.Supervisor.Council; got.TimeoutSecs != c.want.TimeoutSecs || got.MinReviewers != c.want.MinReviewers || !slices.Equal(got.Reviewers, c.want.Reviewers) {
				t.Errorf("council = %+v, want %+v", got, c.want)
			}
		})
	}
}

// supervisor-council-FR-001's vendor-diversity check, the half a convene
// enforces before any reviewer is called: the vendor of a model is the
// segment before the model's own name — the maker, never the gateway it is
// reached through (#1179) — so at least one
// configured reviewer MUST differ from the supervisor model's vendor for
// the kind — a council that cannot be proved diverse never convenes, it
// escalates to the owner as too few reviewers. A reviewer model without
// a "/" carries no vendor and does not count toward diversity, and a
// supervisor model that is missing or unparseable — empty, malformed, or
// without a "/" — fails the check outright: no reviewer can be proved
// independent of a model that carries no vendor.
func TestSupervisorCouncilVendorDiversity(t *testing.T) {
	reviewers := func(models ...string) []CouncilReviewerConfig {
		rs := make([]CouncilReviewerConfig, len(models))
		for i, m := range models {
			rs[i] = CouncilReviewerConfig{Model: m, Lens: LensEvidence, TimeoutSecs: DefaultCouncilTimeoutSecs}
		}
		return rs
	}
	cases := []struct {
		name       string
		supervisor string
		reviewers  []CouncilReviewerConfig
		want       bool
	}{
		{"a reviewer of another vendor", "anthropic/claude-sonnet-4", reviewers("anthropic/claude-opus-4", "openai/gpt-4o"), true},
		{"every reviewer shares the supervisor's vendor", "anthropic/claude-sonnet-4", reviewers("anthropic/claude-opus-4", "anthropic/claude-3-7-sonnet"), false},
		{"same vendor under a different model", "deepseek/deepseek-chat", reviewers("deepseek/deepseek-r1"), false},
		{"no reviewers configured", "anthropic/claude-sonnet-4", nil, false},
		{"missing supervisor model", "", reviewers("openai/gpt-4o", "deepseek/deepseek-chat"), false},
		{"supervisor model without a slash", "claude-sonnet-4", reviewers("openai/gpt-4o"), false},
		{"unparseable supervisor model", "anthropic//claude-sonnet-4", reviewers("openai/gpt-4o"), false},
		{"path-shaped supervisor model", "m/../../etc", reviewers("openai/gpt-4o"), false},
		{"a reviewer without a slash does not count", "anthropic/claude-sonnet-4", reviewers("claude-opus-4", "anthropic/claude-3-7-sonnet"), false},
		{"two makers behind one gateway", "gateway/team/maker-a/model", reviewers("gateway/team/maker-b/model"), true},
		{"one maker behind two gateways", "gateway/team/deepseek/model", reviewers("other/deepseek/model", "deepseek/model"), false},
		{"one maker spelled two ways", "gateway/DeepSeek/model", reviewers("deepseek/model"), false},
		{"a malformed reviewer does not count", "anthropic/claude-sonnet-4", reviewers("openai//gpt-4o"), false},
		{"a slashless reviewer beside a differing one", "anthropic/claude-sonnet-4", reviewers("claude-opus-4", "openai/gpt-4o"), true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			council := CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: c.reviewers}
			if got := council.VendorDiverse(c.supervisor); got != c.want {
				t.Errorf("VendorDiverse(%q) = %v, want %v", c.supervisor, got, c.want)
			}
		})
	}
}

// The load half of supervisor-council-FR-001's vendor-diversity check: a
// council whose every reviewer shares the supervisor model's vendor — or
// whose supervisor model cannot be parsed at all — warns at load naming
// the model, without dropping anything: config is advisory, because which
// kinds are delegable, and the model a kind left unset runs, only the run
// knows (VendorDiverse escalates there). The warning covers each distinct
// supervisor model the file sets — [supervisor]'s, and each
// [supervisor.kinds.<kind>] override on its own — and only the reviewers
// that loaded, so a dropped reviewer cannot diversify a council it is not
// in, and a warned-away kind cannot warn over a model no run would use.
// An unset supervisor model and a council with no reviewers stay quiet:
// the first is the runtime's to judge, the second is the council's off
// state.
func TestSupervisorCouncilDiversityWarns(t *testing.T) {
	anthropicEvidence := CouncilReviewerConfig{Model: "anthropic/claude-opus-4", Lens: LensEvidence, TimeoutSecs: DefaultCouncilTimeoutSecs}
	anthropicProcess := CouncilReviewerConfig{Model: "anthropic/claude-3-7-sonnet", Lens: LensProcess, TimeoutSecs: DefaultCouncilTimeoutSecs}
	openaiProcess := CouncilReviewerConfig{Model: "openai/gpt-4o", Lens: LensProcess, TimeoutSecs: DefaultCouncilTimeoutSecs}
	notDiverse := "config: [supervisor.council]: no reviewer model's vendor differs from %s model %q; the council escalates to the owner as too few reviewers"
	supervisorWarn := func(model string) string {
		return fmt.Sprintf(notDiverse, "[supervisor]", model)
	}
	kindWarn := func(kind, model string) string {
		return fmt.Sprintf(notDiverse, "[supervisor.kinds."+kind+"]", model)
	}
	badLens := fmt.Sprintf("config: [supervisor.council.reviewers[%%d]]: lens %%q: want %q or %q; reviewer dropped", LensEvidence, LensProcess)
	kindModelWarn := fmt.Sprintf("config: [supervisor.kinds.case]: model %%q: %s; kind runs as unset", modelShapeHint)
	cases := []struct {
		name  string
		toml  string
		wants []string
		want  CouncilConfig
	}{
		{"every reviewer shares the supervisor's vendor", "[supervisor]\nmodel = \"anthropic/claude-sonnet-4\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-opus-4\"\nlens = \"evidence\"\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-3-7-sonnet\"\nlens = \"process\"\n", []string{
			supervisorWarn("anthropic/claude-sonnet-4"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{anthropicEvidence, anthropicProcess}}},
		{"a reviewer of another vendor keeps it quiet", "[supervisor]\nmodel = \"anthropic/claude-sonnet-4\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-opus-4\"\nlens = \"evidence\"\n\n[[supervisor.council.reviewers]]\nmodel = \"openai/gpt-4o\"\nlens = \"process\"\n", nil,
			CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{anthropicEvidence, openaiProcess}}},
		{"an unset supervisor model is the runtime's to check", "[supervisor]\nenabled = true\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-opus-4\"\nlens = \"evidence\"\n", nil,
			CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{anthropicEvidence}}},
		{"supervisor model without a slash", "[supervisor]\nmodel = \"claude-sonnet-4\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"openai/gpt-4o\"\nlens = \"process\"\n", []string{
			supervisorWarn("claude-sonnet-4"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{openaiProcess}}},
		{"unparseable supervisor model", "[supervisor]\nmodel = \"m/../../etc\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"openai/gpt-4o\"\nlens = \"process\"\n", []string{
			supervisorWarn("m/../../etc"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{openaiProcess}}},
		{"slashless reviewers cannot diversify", "[supervisor]\nmodel = \"anthropic/claude-sonnet-4\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"claude-opus-4\"\nlens = \"evidence\"\n\n[[supervisor.council.reviewers]]\nmodel = \"gpt-4o\"\nlens = \"process\"\n", []string{
			supervisorWarn("anthropic/claude-sonnet-4"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{{Model: "claude-opus-4", Lens: LensEvidence, TimeoutSecs: DefaultCouncilTimeoutSecs}, {Model: "gpt-4o", Lens: LensProcess, TimeoutSecs: DefaultCouncilTimeoutSecs}}}},
		// A kind model is checked on its own: the diverse one stays quiet,
		// the same-vendor one warns naming its table.
		{"kind models checked each on their own", "[supervisor]\nmodel = \"anthropic/claude-sonnet-4\"\n\n[supervisor.kinds.case]\nmodel = \"openai/gpt-4o\"\n\n[supervisor.kinds.release]\nmodel = \"anthropic/claude-3-7-sonnet\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-opus-4\"\nlens = \"evidence\"\n", []string{
			supervisorWarn("anthropic/claude-sonnet-4"),
			kindWarn("release", "anthropic/claude-3-7-sonnet"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{anthropicEvidence}}},
		{"a kind model alone is checked alone", "[supervisor.kinds.case]\nmodel = \"anthropic/claude-3-7-sonnet\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-opus-4\"\nlens = \"evidence\"\n", []string{
			kindWarn("case", "anthropic/claude-3-7-sonnet"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{anthropicEvidence}}},
		// One distinct model, one warning: the kinds left unset all run
		// [supervisor]'s model, so it covers them, and a kind repeating
		// it draws no second.
		{"one distinct model draws one warning", "[supervisor]\nmodel = \"anthropic/claude-sonnet-4\"\n\n[supervisor.kinds.case]\nmodel = \"anthropic/claude-sonnet-4\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-opus-4\"\nlens = \"evidence\"\n", []string{
			supervisorWarn("anthropic/claude-sonnet-4"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{anthropicEvidence}}},
		{"claude's bare model name is anthropic's", "[supervisor.kinds.release]\nagent = \"claude\"\nmodel = \"opus\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"openai/gpt-4o\"\nlens = \"process\"\n", nil,
			CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{openaiProcess}}},
		{"claude's bare model name against its own vendor", "[supervisor.kinds.release]\nagent = \"claude\"\nmodel = \"opus\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-opus-4\"\nlens = \"evidence\"\n", []string{
			kindWarn("release", "anthropic/opus"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{anthropicEvidence}}},
		// A delegated kind with a model of its own isn't named: only the
		// kinds left to opencode's default can never be shown diverse.
		{"delegated kinds on an unset model", "[supervisor]\ndelegate = [\"link_fix\", \"wrap_up\", \"epic_plan\"]\nepic_plan_repos = [\"acme/r\"]\n\n[supervisor.kinds.release]\nagent = \"claude\"\nmodel = \"opus\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"openai/gpt-4o\"\nlens = \"process\"\n", []string{
			"config: [supervisor.council]: [supervisor] model is unset, so no reviewer can be shown to come from another vendor; the council escalates every link_fix, epic_plan to the owner as too few reviewers",
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{openaiProcess}}},
		{"no reviewers, nothing to check", "[supervisor]\nmodel = \"anthropic/claude-sonnet-4\"\n", nil,
			CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers}},
		// The check sees the reviewers that loaded: the dropped openai
		// reviewer cannot diversify the anthropic council that remains.
		{"a dropped reviewer is not there to diversify", "[supervisor]\nmodel = \"anthropic/claude-sonnet-4\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"openai/gpt-4o\"\nlens = \"gut\"\n\n[[supervisor.council.reviewers]]\nmodel = \"anthropic/claude-opus-4\"\nlens = \"evidence\"\n", []string{
			fmt.Sprintf(badLens, 0, "gut"),
			supervisorWarn("anthropic/claude-sonnet-4"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{anthropicEvidence}}},
		// checkCouncilVendorDiversity runs after checkSupervisorKinds, so
		// the kind it warned away is gone: its run falls back to
		// [supervisor]'s model, which the second warning already covers,
		// and no warning names the model the kind no longer runs.
		{"a warned-away kind does not diversity-warn", "[supervisor]\nmodel = \"openai/gpt-4o\"\n\n[supervisor.kinds.case]\nmodel = \"m/../../etc\"\n\n[supervisor.council]\n\n[[supervisor.council.reviewers]]\nmodel = \"openai/gpt-4o\"\nlens = \"evidence\"\n", []string{
			fmt.Sprintf(kindModelWarn, "m/../../etc"),
			supervisorWarn("openai/gpt-4o"),
		}, CouncilConfig{TimeoutSecs: DefaultCouncilTimeoutSecs, MinReviewers: DefaultCouncilMinReviewers, Reviewers: []CouncilReviewerConfig{{Model: "openai/gpt-4o", Lens: LensEvidence, TimeoutSecs: DefaultCouncilTimeoutSecs}}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(p, []byte(c.toml), 0o600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(p)
			if err != nil {
				t.Fatalf("load: %v; the diversity check warns without failing", err)
			}
			if got, want := strings.Join(cfg.Warnings, "\n"), strings.Join(c.wants, "\n"); got != want {
				t.Errorf("warnings:\n got %q\nwant %q", got, want)
			}
			if got := cfg.Supervisor.Council; got.TimeoutSecs != c.want.TimeoutSecs || got.MinReviewers != c.want.MinReviewers || !slices.Equal(got.Reviewers, c.want.Reviewers) {
				t.Errorf("council = %+v, want %+v", got, c.want)
			}
		})
	}
}

// Every delegable kind names a kind of supervisor run that exists, so the
// unset-model warning and dispatch's convene gate can't miss one.
func TestDelegateRunKind(t *testing.T) {
	for _, d := range delegableKinds {
		if run := DelegateRunKind(d); !slices.Contains(supervisorKinds, run) {
			t.Errorf("DelegateRunKind(%q) = %q, want one of %v", d, run, supervisorKinds)
		}
	}
	if run := DelegateRunKind("release"); run != "" {
		t.Errorf("DelegateRunKind(%q) = %q, want none: it can't be delegated", "release", run)
	}
}

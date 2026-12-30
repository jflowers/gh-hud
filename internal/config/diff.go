package config

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
)

// Changes lists the settings that differ between a and b, by TOML name:
// "max_concurrent 2→3" for a plain value, "supervisor.enabled false→true"
// inside a table, and "machines changed" for lists and maps. Warnings are
// not settings and are left out.
//
// The [dispatch] table's scalar settings (dispatchScalars) are decoded
// by hand into untagged fields, so the walk skips them: they're compared
// here, as "dispatch.dewey_reindex_timeout 2h0m0s→4h0m0s". The [supervisor]
// delegation keys are embedded in SupervisorConfig (so they read from
// directly under [supervisor]); the walk skips an embedded field the same
// way, so they're listed here too.
func Changes(a, b *Config) []string {
	var out []string
	diffStruct(reflect.ValueOf(a).Elem(), reflect.ValueOf(b).Elem(), "", &out)
	if a.DeweyReindex != b.DeweyReindex {
		out = append(out, fmt.Sprintf("dispatch.dewey_reindex %s→%s", show(reflect.ValueOf(a.DeweyReindex)), show(reflect.ValueOf(b.DeweyReindex))))
	}
	if a.DeweyReindexTimeout != b.DeweyReindexTimeout {
		out = append(out, fmt.Sprintf("dispatch.dewey_reindex_timeout %s→%s", a.DeweyReindexTimeout, b.DeweyReindexTimeout))
	}
	if a.LeanMaxRun != b.LeanMaxRun {
		out = append(out, fmt.Sprintf("dispatch.lean_max_run %s→%s", a.LeanMaxRun, b.LeanMaxRun))
	}
	if !slices.Equal(a.Supervisor.Delegate, b.Supervisor.Delegate) {
		out = append(out, "supervisor.delegate changed")
	}
	if !slices.Equal(a.Supervisor.EpicPlanRepos, b.Supervisor.EpicPlanRepos) {
		out = append(out, "supervisor.epic_plan_repos changed")
	}
	if a.Supervisor.ObjectionWindow != b.Supervisor.ObjectionWindow {
		out = append(out, fmt.Sprintf("supervisor.objection_window %s→%s", a.Supervisor.ObjectionWindow, b.Supervisor.ObjectionWindow))
	}
	return out
}

func diffStruct(a, b reflect.Value, prefix string, out *[]string) {
	t := a.Type()
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("toml"), ",")
		if name == "" || name == "-" || !f.IsExported() {
			continue
		}
		diffValue(a.Field(i), b.Field(i), prefix+name, out)
	}
}

func diffValue(a, b reflect.Value, key string, out *[]string) {
	if reflect.DeepEqual(a.Interface(), b.Interface()) {
		return
	}
	switch a.Kind() {
	case reflect.Struct:
		diffStruct(a, b, key+".", out)
	case reflect.Pointer:
		if a.IsNil() || b.IsNil() {
			*out = append(*out, key+" changed")
			return
		}
		diffValue(a.Elem(), b.Elem(), key, out)
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int64, reflect.Float64:
		*out = append(*out, fmt.Sprintf("%s %s→%s", key, show(a), show(b)))
	default:
		*out = append(*out, key+" changed")
	}
}

// show renders a value briefly: long strings (commands) are cut short.
func show(v reflect.Value) string {
	if v.Kind() == reflect.String {
		s := v.String()
		if s == "" {
			return `""`
		}
		if r := []rune(s); len(r) > 32 {
			return string(r[:31]) + "…"
		}
		return s
	}
	return fmt.Sprint(v.Interface())
}

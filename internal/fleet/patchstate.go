package fleet

// Patch state per machine (jflowers/gh-hud#259). Every machine exports its
// patch metrics through its own node_exporter: the textfile collector
// writes fleet_updates_pending, fleet_reboot_required,
// fleet_last_patched_timestamp_seconds and the rest
// (jflowers/dotfiles#156, ansible/patch.yml, patch-hub). The fleet monitor
// on mini1 scrapes them, but the hub can't reach VictoriaMetrics or the
// workers' port 9100 (both are firewalled to mini1), so the coordinator
// reads each machine's own endpoint, on 127.0.0.1, through the runner it
// already uses for fleet-apply. Every patchReadEvery, one machine at a
// time; a read never blocks a rollout step.
//
// A machine is past a threshold ("concerns") when the same condition the
// vmalert rules in dotfiles' dot_config/fleet-monitor/alerts.yml alert
// on has held as long as their "for": security updates pending for 7
// days, a reboot pending for 3, macOS updates for 7, versions held back
// by a rollback for 7, the last patch older than 14 days, a failed patch
// run or rollback. When each condition was first seen is kept in
// fleet.json, so a hub restart (every gh-hud release) doesn't start the
// clock again. The fleet view, hud_status and hud_attention show it.

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

const (
	// patchReadEvery is how often each machine's patch metrics are read:
	// the textfile collectors behind them refresh every few hours.
	patchReadEvery = 15 * time.Minute
	// patchReadTimeout bounds one machine's read.
	patchReadTimeout = 30 * time.Second
	// patchMetricsURL is node_exporter on the machine itself.
	patchMetricsURL = "http://127.0.0.1:9100/metrics"
)

// Patch conditions, the keys of machineState.PatchSince (fleet.json).
const (
	condSecurity = "security"
	condReboot   = "reboot"
	condMacOS    = "macos"
	condHeld     = "held"
)

// patchThresholds are how long a condition holds before it's a concern:
// the vmalert rules' "for".
var patchThresholds = map[string]time.Duration{
	condSecurity: 7 * 24 * time.Hour,
	condReboot:   3 * 24 * time.Hour,
	condMacOS:    7 * 24 * time.Hour,
	condHeld:     7 * 24 * time.Hour,
}

// patchStaleAfter is PatchStale's bound on the age of the last patch.
const patchStaleAfter = 14 * 24 * time.Hour

// PatchState is what a machine's patch metrics say. Counts are -1 when
// the machine doesn't export them (a Mac has no security count).
type PatchState struct {
	// OS is "Fedora Linux 44", "macOS 26.7.4"; "" when unknown.
	OS string
	// Pending counts the updates waiting, every source (dnf, brew,
	// softwareupdate) together; Security the security ones (dnf only).
	Pending  int
	Security int
	// MacOS counts softwareupdate's pending updates (-1 off a Mac).
	MacOS int
	// Reboot is a reboot pending: dnf needs-restarting, or a macOS
	// update that restarts.
	Reboot bool
	// LastPatched is the last successful patch run; zero when none was
	// recorded. Epoch is the patch_epoch it ran at ("" on a Mac).
	LastPatched time.Time
	Epoch       string
	// RunFailed is the last patch run failing its checks;
	// RollbackFailed the last rollback failing; Held the package
	// versions a rollback excludes.
	RunFailed      bool
	RollbackFailed bool
	Held           int
	// Read is when the metrics were last read, an attempt that may have
	// failed; Err why it did. A failed read keeps the counts before it,
	// if any — and the counts stay -1, unknown, until a read succeeds,
	// so a failed first read never looks healthy.
	Read time.Time
	Err  string
	// Concerns are the thresholds the machine is past, worst first
	// ("3 security updates pending for 9 days"); computed on read.
	Concerns []string
}

func (p PatchState) clone() PatchState {
	p.Concerns = append([]string(nil), p.Concerns...)
	return p
}

// Summary is the patch state in a few words for a table cell: "2
// pending (1 security) · reboot · patched 3d ago · unread: curl (7)";
// "" before the first read attempt.
func (p PatchState) Summary(now time.Time) string {
	if p.Read.IsZero() {
		return ""
	}
	var parts []string
	switch {
	case p.Pending < 0:
	case p.Pending == 0:
		parts = append(parts, "up to date")
	case p.Security > 0:
		parts = append(parts, fmt.Sprintf("%d pending (%d security)", p.Pending, p.Security))
	default:
		parts = append(parts, fmt.Sprintf("%d pending", p.Pending))
	}
	if p.Reboot {
		parts = append(parts, "reboot")
	}
	if p.RunFailed {
		parts = append(parts, "last run failed")
	}
	if !p.LastPatched.IsZero() {
		parts = append(parts, "patched "+ago(now.Sub(p.LastPatched)))
	}
	if p.Err != "" {
		parts = append(parts, "unread: "+clipLine(p.Err, 60))
	}
	return strings.Join(parts, " · ")
}

// ago is a duration as "3d ago", "5h ago", "just now".
func ago(d time.Duration) string {
	switch {
	case d < time.Hour:
		return "just now"
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// metric is one sample of a Prometheus text exposition.
type metric struct {
	name   string
	labels map[string]string
	value  float64
}

// parseMetrics reads the fleet_* samples, and node_os_info, of a
// Prometheus text exposition; other lines are skipped.
func parseMetrics(text string) []metric {
	var out []metric
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "fleet_") && !strings.HasPrefix(line, "node_os_info") {
			continue
		}
		m, ok := parseSample(line)
		if ok {
			out = append(out, m)
		}
	}
	return out
}

// parseSample reads `name{k="v",...} value [timestamp]`.
func parseSample(line string) (metric, bool) {
	m := metric{labels: map[string]string{}}
	i := strings.IndexAny(line, "{ ")
	if i < 0 {
		return m, false
	}
	m.name = line[:i]
	rest := line[i:]
	if strings.HasPrefix(rest, "{") {
		end := -1
		inQuote := false
		for i := 1; i < len(rest); i++ {
			switch {
			case rest[i] == '\\' && inQuote:
				i++
			case rest[i] == '"':
				inQuote = !inQuote
			case rest[i] == '}' && !inQuote:
				end = i
			}
			if end >= 0 {
				break
			}
		}
		if end < 0 {
			return m, false
		}
		parseLabels(rest[1:end], m.labels)
		rest = rest[end+1:]
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return m, false
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || math.IsNaN(v) {
		return m, false
	}
	m.value = v
	return m, true
}

// parseLabels reads `k="v",k2="v2"` into into.
func parseLabels(s string, into map[string]string) {
	for s != "" {
		eq := strings.Index(s, "=\"")
		if eq < 0 {
			return
		}
		key := strings.TrimSpace(strings.TrimPrefix(s[:eq], ","))
		s = s[eq+2:]
		var val strings.Builder
		i := 0
		for ; i < len(s); i++ {
			if s[i] == '\\' && i+1 < len(s) {
				i++
				switch s[i] {
				case 'n':
					val.WriteByte('\n')
				default:
					val.WriteByte(s[i])
				}
				continue
			}
			if s[i] == '"' {
				break
			}
			val.WriteByte(s[i])
		}
		into[key] = val.String()
		if i >= len(s) {
			return
		}
		s = strings.TrimPrefix(s[i+1:], ",")
	}
}

// patchStateOf builds a machine's patch state from its metrics, read at
// now. Concerns are left to concernsLocked, which needs the first-seen
// times.
func patchStateOf(ms []metric, now time.Time) PatchState {
	p := PatchState{Pending: -1, Security: -1, MacOS: -1, Read: now}
	var nodeOS string
	for _, m := range ms {
		switch m.name {
		case "fleet_os_info":
			p.OS = strings.TrimSpace(m.labels["name"] + " " + m.labels["version"])
		case "node_os_info":
			nodeOS = strings.TrimSpace(m.labels["name"] + " " + m.labels["version_id"])
		case "fleet_updates_pending":
			n := int(m.value)
			switch {
			case m.labels["kind"] == "security":
				p.Security = max(p.Security, 0) + n
				continue
			case m.labels["source"] == "softwareupdate":
				p.MacOS = max(p.MacOS, 0) + n
			}
			p.Pending = max(p.Pending, 0) + n
		case "fleet_reboot_required", "fleet_updates_restart_pending":
			if m.value > 0 {
				p.Reboot = true
			}
		case "fleet_last_patched_timestamp_seconds":
			if m.value > 0 {
				p.LastPatched = time.Unix(int64(m.value), 0)
			}
		case "fleet_patch_epoch_info":
			p.Epoch = m.labels["epoch"]
		case "fleet_patch_last_run_success":
			p.RunFailed = m.value == 0
		case "fleet_patch_last_rollback_success":
			p.RollbackFailed = m.value == 0
		case "fleet_patch_versionlock_entries":
			p.Held = int(m.value)
		}
	}
	if p.OS == "" {
		p.OS = nodeOS
	}
	return p
}

// patchConditions are the conditions that need a while to hold (keys of
// patchThresholds) the state shows now.
func patchConditions(p PatchState) map[string]bool {
	return map[string]bool{
		condSecurity: p.Security > 0,
		condReboot:   p.Reboot,
		condMacOS:    p.MacOS > 0,
		condHeld:     p.Held > 0,
	}
}

// concerns lists the thresholds p is past at now, given since (when each
// condition was first seen), worst first.
func concerns(p PatchState, since map[string]time.Time, now time.Time) []string {
	var out []string
	if p.RollbackFailed {
		out = append(out, "patch rollback failed")
	}
	if p.RunFailed {
		out = append(out, "last patch run failed")
	}
	held := func(cond string) (time.Duration, bool) {
		t, ok := since[cond]
		if !ok {
			return 0, false
		}
		d := now.Sub(t)
		return d, d >= patchThresholds[cond]
	}
	if d, ok := held(condSecurity); ok {
		out = append(out, plural(p.Security, "security update")+" pending for "+days(d))
	}
	if d, ok := held(condMacOS); ok {
		out = append(out, plural(p.MacOS, "macOS update")+" pending for "+days(d))
	}
	if d, ok := held(condReboot); ok {
		out = append(out, "reboot pending for "+days(d))
	}
	if !p.LastPatched.IsZero() && now.Sub(p.LastPatched) > patchStaleAfter {
		out = append(out, "last patched "+days(now.Sub(p.LastPatched))+" ago")
	}
	if d, ok := held(condHeld); ok {
		out = append(out, plural(p.Held, "package version")+" held back by a rollback for "+days(d))
	}
	return out
}

// days is a duration in whole days, "1 day", "9 days".
func days(d time.Duration) string {
	return plural(int(d.Hours()/24), "day")
}

// readPatchStates reads every machine's patch metrics, one at a time,
// and records them. It runs on its own goroutine (Run); it takes c.mu
// only to record.
func (c *Coordinator) readPatchStates(ctx context.Context) {
	c.mu.Lock()
	names := make([]string, 0, len(c.machines))
	for _, ms := range c.machines {
		names = append(names, ms.Name)
	}
	c.mu.Unlock()
	for _, name := range names {
		if ctx.Err() != nil {
			return
		}
		c.readPatchState(ctx, name)
	}
}

// readPatchState reads one machine's patch metrics and records them.
func (c *Coordinator) readPatchState(ctx context.Context, name string) {
	rctx, cancel := context.WithTimeout(ctx, patchReadTimeout)
	defer cancel()
	out, errOut, err := c.opts.Runner.Run(rctx, name, "curl", "-fsS", "-m", "10", patchMetricsURL)
	now := c.opts.Clock.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	ms := c.machineLocked(name)
	if ms == nil {
		return
	}
	if err != nil {
		why := lastNonEmptyLine(errOut)
		if why == "" {
			why = err.Error()
		}
		p := ms.Patch.clone()
		if !ms.patchReadOK {
			// No read has succeeded yet: unknown, not healthy. The
			// counts stay -1 until one does.
			p = PatchState{Pending: -1, Security: -1, MacOS: -1}
		}
		p.Err = clipLine(why, 200)
		p.Read = now
		concern := "patch metrics unread: " + clipLine(why, 60)
		kept := make([]string, 0, len(p.Concerns)+1)
		for _, c := range p.Concerns {
			if !strings.HasPrefix(c, "patch metrics unread: ") {
				kept = append(kept, c)
			}
		}
		kept = append(kept, concern)
		p.Concerns = kept
		ms.Patch = p
		return
	}
	p := patchStateOf(parseMetrics(out), now)
	if ms.PatchSince == nil {
		ms.PatchSince = map[string]time.Time{}
	}
	changed := false
	for cond, on := range patchConditions(p) {
		_, had := ms.PatchSince[cond]
		switch {
		case on && !had:
			ms.PatchSince[cond] = now
			changed = true
		case !on && had:
			delete(ms.PatchSince, cond)
			changed = true
		}
	}
	p.Concerns = concerns(p, ms.PatchSince, now)
	ms.Patch = p
	ms.patchReadOK = true
	if changed {
		c.persistLocked()
	}
}

// PatchConcern is a machine past a patch threshold, for hud_attention.
type PatchConcern struct {
	Machine  string
	Concerns []string
}

// PatchConcerns lists the machines past a patch threshold, in fleet
// order.
func (s Snapshot) PatchConcerns() []PatchConcern {
	var out []PatchConcern
	for _, m := range s.Machines {
		if len(m.Patch.Concerns) > 0 {
			out = append(out, PatchConcern{Machine: m.Name, Concerns: append([]string(nil), m.Patch.Concerns...)})
		}
	}
	return out
}

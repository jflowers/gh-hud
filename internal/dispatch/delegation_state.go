package dispatch

import (
	"path/filepath"
)

// Delegation state: the durable half of delegation (issue #1035,
// specs/259-delegate-decisions-by-kind) — the per-repo daily counters,
// the per-case last-applied stamps, the open objection windows and the
// pause flag, all kept in the hub's state directory so a restart loses
// none of them (FR-023, SC-012). The guard logic that decides with this
// state lives in delegation.go; this file owns its shape on disk. Every
// rewrite goes through atomicfile — temp file then rename, mode 0600 —
// under the dispatch mutex, so a crash never leaves a torn file behind,
// and a restart never clears a pause: pause holds until the owner
// explicitly resumes.

// The storage layout FR-023 gives delegation state: four files in the
// hub's state directory, one per kind of state, each rewritten whole
// through atomicfile.Write under d.mu when the hub owns dispatch.
// Splitting them from cases.json and decisions.json keeps the 258
// decision log append-only and lets each guard reload only its own
// ledger — and keeps each file's name stable, because renaming one
// would orphan every operator's existing state on upgrade (SC-012).
const (
	// delegationCountersName holds map[repo]DailyCounter — the applies
	// each repo has already spent on the current local day, the ledger
	// the five-per-day cap reads (FR-015, FR-017).
	delegationCountersName = "delegation_counters.json"

	// delegationCasesName holds map[caseID]Fingerprint — the facts each
	// case last applied under, so the same facts cannot apply twice
	// until they change (FR-016, FR-018).
	delegationCasesName = "delegation_cases.json"

	// delegationPauseName holds {paused, at} — the emergency brake and
	// the moment it was pulled; a restart must not clear it (FR-019,
	// FR-020).
	delegationPauseName = "delegation_pause.json"

	// delegationWindowsName holds []ObjectionWindow — every open hold a
	// delegated epic_plan waits behind before it may apply
	// (FR-010..013).
	delegationWindowsName = "delegation_windows.json"
)

// delegationCountersPath is where the daily-cap ledger lives:
// stateDir/delegation_counters.json. Like every path helper in this
// file it is a pure join of the state dir and the constant — the dir
// arrives as an argument, not off the Dispatcher, so a test can ask
// where the file is without building one — and it never creates the
// file: that is the first write's job, through atomicfile under d.mu
// (FR-023).
func delegationCountersPath(stateDir string) string {
	return filepath.Join(stateDir, delegationCountersName)
}

// delegationCasesPath is where the per-case last-applied facts live:
// stateDir/delegation_cases.json.
func delegationCasesPath(stateDir string) string {
	return filepath.Join(stateDir, delegationCasesName)
}

// delegationPausePath is where the emergency brake lives:
// stateDir/delegation_pause.json.
func delegationPausePath(stateDir string) string {
	return filepath.Join(stateDir, delegationPauseName)
}

// delegationWindowsPath is where the open objection windows live:
// stateDir/delegation_windows.json.
func delegationWindowsPath(stateDir string) string {
	return filepath.Join(stateDir, delegationWindowsName)
}

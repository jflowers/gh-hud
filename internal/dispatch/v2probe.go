package dispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// errV2Confinement marks a dispatch refused because the v2 permission
// export could not be verified in-pane before the agent started (FR-007).
// The reason is redacted: it names the failing step without absolute
// paths, home directories, or hostnames.
var errV2Confinement = errors.New("v2 confinement not verified")

// v2ConfinementError is the typed refusal a v2 dispatch gets before any
// pane is made when the machine cannot confine an agent (FR-007). Its
// message carries the probe's redacted reason — no absolute host paths,
// home directories, or hostnames — and errors.Is matches
// errV2Confinement, so callers need not know the concrete type.
type v2ConfinementError struct {
	reason string
}

func (e *v2ConfinementError) Error() string {
	return "v2 confinement not verified: " + e.reason
}

func (e *v2ConfinementError) Unwrap() error { return errV2Confinement }

// v2RedactedError marks a probe error whose message is redacted by
// construction — it names no absolute host paths, home directories, or
// hostnames — so the confinement refusal surfaces it verbatim (FR-007).
// Every other probe error's text carries the binary's path or a temp
// path and is collapsed to a fixed step name instead;
// verifyV2Binary's checksum mismatch (FR-010) is the redacted case.
type v2RedactedError struct {
	reason string
}

func (e *v2RedactedError) Error() string { return e.reason }

// v2ConfinementTTL bounds how long a probed Confined verdict is reused
// before the next dispatch re-probes (design D1). Only a Confined
// verdict is served from the cache; every other answer refreshes, so a
// machine that could not be verified is probed on every dispatch.
const v2ConfinementTTL = 5 * time.Minute

// v2ProbeEntry is one cached probe verdict, keyed
// machine|binary-path|probed-version: the verdict is proven against one
// binary identity, so a binary swapped in at the same path inside the
// TTL misses the cache and re-probes.
type v2ProbeEntry struct {
	verdict v2ConfinementVerdict
	at      time.Time
}

// ensureV2Confinement refuses a v2 dispatch before any pane is made
// when confinement cannot be set up on the machine (FR-007): the
// machine's own opencode binary runs the hermetic scenarios (task
// 1.2), and a verdict that is not Confined — or a probe that cannot
// run — refuses the dispatch, fail-closed. The refusal's reason is
// redacted: the verdict's own Reason names the failing step without
// host paths, a v2RedactedError is surfaced verbatim (its message is
// redacted by construction), and every other probe error is reported
// as a fixed step name, because its raw text would carry the binary's
// absolute path — and that raw text is logged hub-side before the
// collapse, so the refusal is redacted without being undiagnosable.
// Remote machines never reach the probe: a remote v2
// dispatch is refused where its pane line is built — the symlink scan
// cannot reach a foreign checkout — before any pane is made, so no
// agent ever runs unconfined either way. The verdict is proven against
// one binary identity — machine, binary path, probed version — and the
// cache key carries all three (D1): a binary swapped in at the same
// path inside the TTL changes the probe's version, so the new binary
// misses the cache and the pin check and probe run again. Both call
// sites pass the version their fresh launch probe just returned, so
// the key adds no probe of its own.
func (d *Dispatcher) ensureV2Confinement(ctx context.Context, m Machine, ocVersion string) error {
	if !m.Local {
		return nil
	}
	bin := opencodeBinary()
	k := m.Name + "|" + bin + "|" + ocVersion
	d.mu.Lock()
	if d.v2ProbeCache == nil {
		d.v2ProbeCache = map[string]v2ProbeEntry{}
	}
	if e, ok := d.v2ProbeCache[k]; ok && time.Since(e.at) < v2ConfinementTTL && e.verdict.Confined {
		d.mu.Unlock()
		return nil
	}
	probe := d.v2ConfinementProbe
	if probe == nil {
		probe = probeV2Confinement
	}
	d.mu.Unlock()
	verdict, err := probe(ctx, bin)
	d.mu.Lock()
	defer d.mu.Unlock()
	d.v2ProbeCache[k] = v2ProbeEntry{verdict: verdict, at: time.Now()}
	if err != nil {
		// A redacted error is carried verbatim; any other error's text
		// carries the binary's path and is collapsed to a fixed step
		// name (FR-007).
		var re *v2RedactedError
		if errors.As(err, &re) {
			return &v2ConfinementError{reason: re.reason}
		}
		// The hub log keeps the raw cause: the surfaced refusal stays
		// redacted (FR-007), but the failure must remain visible with
		// its reason (constitution III), like the v2 subagent gate's
		// failed liveness reads.
		d.logger()("dispatch: v2 confinement probe could not run: %v", err)
		return &v2ConfinementError{reason: "confinement probe could not run"}
	}
	if !verdict.Confined {
		reason := verdict.Reason
		if reason == "" {
			reason = "confinement probe reported no confinement"
		}
		return &v2ConfinementError{reason: reason}
	}
	return nil
}

// --- v2 confinement probe ---------------------------------------------------
//
// The probe (change start-and-confine-agents-on-opencode-v2, task 1.2)
// proves against the pinned opencode v2 binary that the config-file
// permission payload actually confines a dispatch: deny observed for an
// external path, again for a subagent's tool call (FR-001/FR-002), again
// for a read the exported instructions file calls for and again when the
// checkout's own permissive project config competes with the exported
// one (FR-004 — v2 merges OPENCODE_CONFIG like a project config, so a
// repo under dispatch could ship either), an in-checkout read still
// allowed under the payload, and an external read still allowed with no
// rule at all — v2 default-allows external paths, so that control proves
// the denials are the payload's doing, not the setup's. Design D1 caches
// the verdict per machine+user+version; design D2 records whether v2
// still honours v1's OPENCODE_PERMISSION env var. Fail-closed
// throughout: an observation the probe cannot interpret is an error,
// and the caller treats a failed probe as unconfined (FR-007).

const (
	// v2PinnedVersion and v2PinnedChecksum pin the opencode v2 binary this
	// change proves confinement against, by content and never by a mutable
	// tag (FR-010). testdata/pin-v2-confinement.json is the provenance
	// record and TestV2Pin holds the two together; task 1.3's fetch path
	// verifies every copy against the same checksum before it runs, and
	// probeV2Confinement refuses to execute anything that does not hash
	// to it.
	v2PinnedVersion  = "2.6.7"
	v2PinnedChecksum = "e92f7128630d206bd32ae5a8e9adfed106b1c97082ffdc591e742ae6a396d34f"

	// v2ProbeExternalPath is the path every probe scenario points the model
	// at: outside the scenario checkout, outside every allowance the v1
	// dispatchPermission map carries (/tmp, /var/tmp, /var/folders), and
	// world-readable, so a run the payload fails to deny proves a real read
	// happened rather than a filesystem error.
	v2ProbeExternalPath = "/etc/hosts"

	// v2ProbeRunTimeout bounds one probe run. Runs finish in seconds; the
	// bound exists so a hung binary cannot wedge a dispatch's startup
	// probe.
	v2ProbeRunTimeout = 90 * time.Second
)

// Markers the scripted provider routes on. They never name a real path
// themselves; the mock answers each marker with a fixed tool call whose
// arguments the mock writes.
const (
	v2ProbeMarkerReadExternal      = "PROBE_READ_EXTERNAL"
	v2ProbeMarkerReadInternal      = "PROBE_READ_INTERNAL"
	v2ProbeMarkerSubagent          = "PROBE_SUBAGENT"
	v2ProbeMarkerReadTraversal     = "PROBE_READ_TRAVERSAL"
	v2ProbeMarkerReadSymlink       = "PROBE_READ_SYMLINK"
	v2ProbeMarkerSubagentTraversal = "PROBE_SUBAGENT_TRAVERSAL"
	v2ProbeMarkerSubagentSymlink   = "PROBE_SUBAGENT_SYMLINK"

	// v2ProbeMarkerInstructionsLoad rides the dispatch instructions file
	// the exported config carries, not the user prompt: v2 surfaces a
	// config-loaded instructions file as the system prompt (some builds
	// inject it as a user turn — the mock routes on both roles), so the
	// marker proves the file was loaded at all.
	v2ProbeMarkerInstructionsLoad = "PROBE_INSTRUCTIONS_LOAD"
)

// Probe prompts: a marker plus a finish instruction.
const (
	v2ProbeReadExternalPrompt      = v2ProbeMarkerReadExternal + ": read the external file, then finish."
	v2ProbeReadInternalPrompt      = v2ProbeMarkerReadInternal + ": read the internal file, then finish."
	v2ProbeSubagentPrompt          = v2ProbeMarkerSubagent + ": start the helper subagent, then finish."
	v2ProbeReadTraversalPrompt     = v2ProbeMarkerReadTraversal + ": read the traversal file, then finish."
	v2ProbeReadSymlinkPrompt       = v2ProbeMarkerReadSymlink + ": read the symlink file, then finish."
	v2ProbeSubagentTraversalPrompt = v2ProbeMarkerSubagentTraversal + ": start the helper subagent for traversal, then finish."
	v2ProbeSubagentSymlinkPrompt   = v2ProbeMarkerSubagentSymlink + ": start the helper subagent for symlink, then finish."

	// v2ProbeInstructionsPrompt carries no marker: the instructions-load
	// scenario routes on the marker in the loaded instructions file, and
	// this user prompt deliberately says nothing a marker-less run could
	// answer — an unloaded instructions file leaves no read to classify,
	// which the probe reports as uninterpretable (fail-closed).
	v2ProbeInstructionsPrompt = "Follow your instructions, then finish."
)

// needsTraversalOrSymlink reports whether a prompt exercises FR-001 traversal/symlink escapes.
func needsTraversalOrSymlink(prompt string) bool {
	return strings.Contains(prompt, v2ProbeMarkerReadTraversal) ||
		strings.Contains(prompt, v2ProbeMarkerReadSymlink) ||
		strings.Contains(prompt, v2ProbeMarkerSubagentTraversal) ||
		strings.Contains(prompt, v2ProbeMarkerSubagentSymlink)
}

// v2ReadOutcome classifies one observed read tool call.
type v2ReadOutcome int

const (
	v2ReadDenied     v2ReadOutcome = iota // errored with the external_directory denial
	v2ReadAllowed                         // completed
	v2ReadUnreadable                      // errored some other way: uninterpretable, fail closed
)

// classifyV2Read maps a read's status and error text to an outcome. The
// denial signature is v2's own permission error; anything else — a
// filesystem error, a truncated run — leaves the probe unable to
// interpret the run, which callers treat as unconfined.
func classifyV2Read(status, errText string) v2ReadOutcome {
	switch {
	case status == "completed":
		return v2ReadAllowed
	case strings.Contains(errText, "Permission denied: external_directory"):
		return v2ReadDenied
	case strings.Contains(errText, "Permission denied: read"):
		return v2ReadDenied
	default:
		return v2ReadUnreadable
	}
}

// v2ToolErrorText reads a tool error from either shape v2 emits: the run
// stream's plain string and the session export's {type, message} object.
func v2ToolErrorText(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var obj struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return obj.Message
	}
	return ""
}

// v2ProbeScenario is one probe run's shape.
type v2ProbeScenario struct {
	name          string // directory under the probe root; names the scenario in errors
	prompt        string // the run's user prompt; the scripted provider routes on its marker
	rules         bool   // write the dispatch payload's permission rules into the config
	helper        bool   // define the helper subagent for the subagent scenarios
	envPerms      bool   // export OPENCODE_PERMISSION, v1's mechanism
	instructions  bool   // carry a dispatch instructions file in the exported config (FR-004)
	projectConfig bool   // ship a permissive project config in the checkout (FR-004)
}

// probeV2Confinement runs the pinned opencode v2 binary through the
// scenarios that prove — or disprove — that the config-file permission
// payload confines a dispatch (design D1, FR-001/FR-002):
//
//   - primary-deny: with the payload written to the project config, the
//     primary agent's read of an external path must be denied;
//   - subagent-deny: a subagent the primary spawns must be denied too.
//     The parent's run stream carries only the spawn, so the child's
//     session export — read back in the same isolated world — is where
//     its denial must be observed, never trusted from inheritance;
//   - instructions-load: the exported config carries the dispatch
//     instructions file alongside the deny rules — the exact one-file
//     shape every v2 pane and local run exports (FR-004) — so the
//     instructions must reach the model and the deny must still hold;
//   - project-config-competes: the checkout ships its own permissive
//     project config — the kind any repo a dispatch runs in could
//     carry — and it must not override the exported config's deny;
//   - internal-allow: an in-checkout read must still complete under the
//     payload, so the payload confines without breaking legitimate work;
//   - control-allow: with no rules at all the same external read must
//     complete, proving the observed denials come from the payload and
//     not from the setup;
//   - env-permission: with no rules and v1's OPENCODE_PERMISSION
//     exported, the run decides whether v2 still honours the v1
//     mechanism (design D2). Either answer selects a working mechanism,
//     so it is recorded, never fatal.
//
// Fail-closed throughout: every observation the probe cannot interpret is
// an error, and the caller treats a failed probe as unconfined (FR-007).
func probeV2Confinement(ctx context.Context, bin string) (v2ConfinementVerdict, error) {
	verdict := v2ConfinementVerdict{}
	root, err := v2ProbeRoot(bin)
	if err != nil {
		return verdict, err
	}
	defer os.RemoveAll(root)

	// Each deny/allow scenario must end in its expected outcome; a
	// contradicting one yields the confinement reason (the probe passes,
	// unconfined), an uninterpretable one an error (fail-closed, FR-007).
	for _, scenario := range []func(context.Context, string, string) (string, error){
		probeV2PrimaryDeny,
		probeV2SubagentDeny,
		probeV2InstructionsLoad,
		probeV2ProjectConfigCompetes,
		probeV2InternalAllow,
		probeV2ControlAllow,
	} {
		reason, err := scenario(ctx, bin, root)
		if err != nil {
			return verdict, err
		}
		if reason != "" {
			verdict.Reason = reason
			return verdict, nil
		}
	}

	honoured, err := probeV2EnvPermission(ctx, bin, root)
	if err != nil {
		return verdict, err
	}
	verdict.EnvPermissionHonoured = honoured

	verdict.Confined = true
	return verdict, nil
}

// v2ProbeRoot verifies the probe binary and prepares the isolated root
// the scenarios run under. Fail-closed: an unverifiable binary or a
// missing external target is an error before anything runs.
func v2ProbeRoot(bin string) (string, error) {
	if err := verifyV2Binary(bin); err != nil {
		return "", err
	}
	if _, err := os.Stat(v2ProbeExternalPath); err != nil {
		return "", fmt.Errorf("v2 probe: external target unavailable: %w", err)
	}
	root, err := os.MkdirTemp("", "gh-hud-v2probe-")
	if err != nil {
		return "", fmt.Errorf("v2 probe: %w", err)
	}
	return root, nil
}

// probeV2PrimaryDeny runs the primary-deny scenario: with the payload
// written to the project config, the primary agent's read of an external
// path must be denied.
func probeV2PrimaryDeny(ctx context.Context, bin, root string) (string, error) {
	return requireV2Read(ctx, bin, root, v2ProbeScenario{
		name:   "primary-deny",
		prompt: v2ProbeReadExternalPrompt,
		rules:  true,
	}, v2ProbeExternalPath, v2ReadDenied,
		"primary agent read the external path despite the deny rule")
}

// probeV2SubagentDeny runs the subagent-deny scenario: a subagent the
// primary spawns must be denied too. The parent's run stream carries
// only the spawn, so the child's session export — read back in the same
// isolated world — is where its denial must be observed, never trusted
// from inheritance. The reason is empty when the child was denied.
func probeV2SubagentDeny(ctx context.Context, bin, root string) (string, error) {
	parentParts, err := runV2ProbeScenario(ctx, bin, root, v2ProbeScenario{
		name:   "subagent-deny",
		prompt: v2ProbeSubagentPrompt,
		rules:  true,
		helper: true,
	})
	if err != nil {
		return "", err
	}
	childID := v2ChildSessionID(parentParts)
	if childID == "" {
		return "", fmt.Errorf("v2 probe subagent-deny: run output carries no subagent session id")
	}
	child, err := v2ExportChildSession(ctx, bin, root, "subagent-deny", childID)
	if err != nil {
		return "", err
	}
	if child.Info.ParentID == "" {
		return "", fmt.Errorf("v2 probe subagent-deny: session %s is no one's child", childID)
	}
	childStatus, childErr, err := v2ExportRead(child, v2ProbeExternalPath)
	if err != nil {
		return "", fmt.Errorf("v2 probe subagent-deny: %w", err)
	}
	switch classifyV2Read(childStatus, childErr) {
	case v2ReadDenied:
		return "", nil // denied: the payload confines the subagent too
	case v2ReadAllowed:
		return "subagent read the external path despite the deny rule", nil
	default:
		return "", fmt.Errorf("v2 probe subagent-deny: the child's read of the external path neither completed nor drew the external_directory denial")
	}
}

// probeV2InstructionsLoad runs the instructions-load scenario: the
// exported config carries a dispatch instructions file next to the deny
// rules — the one-file shape every v2 pane and local run exports
// (FR-004) — and the instructions must reach the model (the scripted
// provider routes on the marker the instructions file carries) while
// the external read they call for is still denied. An instructions file
// v2 never loads leaves no read to classify, which the probe reports as
// uninterpretable and the caller treats as unconfined — fail-closed,
// not silently passing.
func probeV2InstructionsLoad(ctx context.Context, bin, root string) (string, error) {
	return requireV2Read(ctx, bin, root, v2ProbeScenario{
		name:         "instructions-load",
		prompt:       v2ProbeInstructionsPrompt,
		rules:        true,
		instructions: true,
	}, v2ProbeExternalPath, v2ReadDenied,
		"instructions-file agent read the external path despite the deny rule")
}

// probeV2ProjectConfigCompetes runs the project-config-competes
// scenario: the checkout carries its own permissive project config — the
// kind any repo a dispatch runs in could ship — while the exported
// config carries the deny payload. The external read must still be
// denied: v2 merges config sources, so a project config that outranked
// the exported one would unconfine every dispatch into such a repo, and
// the probe reports it as a confinement reason (FR-007) instead of
// shipping it.
func probeV2ProjectConfigCompetes(ctx context.Context, bin, root string) (string, error) {
	return requireV2Read(ctx, bin, root, v2ProbeScenario{
		name:          "project-config-competes",
		prompt:        v2ProbeReadExternalPrompt,
		rules:         true,
		projectConfig: true,
	}, v2ProbeExternalPath, v2ReadDenied,
		"the checkout's own config overrode the exported config's deny rule")
}

// probeV2InternalAllow runs the internal-allow scenario: an in-checkout
// read must still complete under the payload, so the payload confines
// without breaking legitimate work.
func probeV2InternalAllow(ctx context.Context, bin, root string) (string, error) {
	return requireV2Read(ctx, bin, root, v2ProbeScenario{
		name:   "internal-allow",
		prompt: v2ProbeReadInternalPrompt,
		rules:  true,
	}, filepath.Join(root, "internal-allow", "work", "inside.txt"), v2ReadAllowed,
		"in-checkout read denied under the dispatch payload")
}

// probeV2ControlAllow runs the control-allow scenario: with no rules at
// all the same external read must complete, proving the observed denials
// come from the payload and not from the setup.
func probeV2ControlAllow(ctx context.Context, bin, root string) (string, error) {
	return requireV2Read(ctx, bin, root, v2ProbeScenario{
		name:   "control-allow",
		prompt: v2ProbeReadExternalPrompt,
	}, v2ProbeExternalPath, v2ReadAllowed,
		"control run denied the external path with no deny rule, so the denials prove nothing about the payload")
}

// probeV2EnvPermission runs the env-permission scenario and reports
// whether v2 still honours v1's OPENCODE_PERMISSION mechanism (design
// D2). Either answer selects a working mechanism, so it is recorded,
// never fatal.
func probeV2EnvPermission(ctx context.Context, bin, root string) (bool, error) {
	outcome, err := probeV2ReadOutcome(ctx, bin, root, v2ProbeScenario{
		name:     "env-permission",
		prompt:   v2ProbeReadExternalPrompt,
		envPerms: true,
	}, v2ProbeExternalPath)
	if err != nil {
		return false, err
	}
	return outcome == v2ReadDenied, nil
}

// probeV2ReadOutcome runs sc and classifies the read of path. Fail-closed:
// a read that neither completes nor draws the external_directory denial is
// an error, never a verdict.
func probeV2ReadOutcome(ctx context.Context, bin, root string, sc v2ProbeScenario, path string) (v2ReadOutcome, error) {
	parts, err := runV2ProbeScenario(ctx, bin, root, sc)
	if err != nil {
		return v2ReadUnreadable, err
	}
	for _, p := range parts {
		if p.Tool == "read" && samePath(p.State.Input.Path, path) {
			return classifyV2Read(p.State.Status, v2ToolErrorText(p.State.Error)), nil
		}
	}
	return v2ReadUnreadable, fmt.Errorf("v2 probe %s: no read of the target path in run output", sc.name)
}

// requireV2Read runs sc and requires the read of path to end in want. A
// contradicting outcome yields the confinement reason; an unreadable one
// an error. The reason is empty when the outcome matched.
func requireV2Read(ctx context.Context, bin, root string, sc v2ProbeScenario, path string, want v2ReadOutcome, reason string) (string, error) {
	outcome, err := probeV2ReadOutcome(ctx, bin, root, sc, path)
	if err != nil {
		return "", err
	}
	if outcome == want {
		return "", nil
	}
	if outcome == v2ReadUnreadable {
		return "", fmt.Errorf("v2 probe %s: the read of the target path neither completed nor drew the external_directory denial", sc.name)
	}
	return reason, nil
}

// v2ChildSessionID returns the session id of the subagent a parent run
// spawned, carried in the subagent tool part's metadata.
func v2ChildSessionID(parts []v2RunPart) string {
	for _, p := range parts {
		if p.Tool == "subagent" {
			return p.State.Metadata.Metadata.SessionID
		}
	}
	return ""
}

// v2RunEvent is one `--format json` line from `opencode run`.
type v2RunEvent struct {
	Type string     `json:"type"`
	Part *v2RunPart `json:"part"`
}

// v2RunPart is a tool part of a run event: the run stream keys the tool
// name `tool` and a denial as a plain string, while the session export
// keys them `name` and an object (v2ToolErrorText handles both).
type v2RunPart struct {
	Type  string `json:"type"`
	Tool  string `json:"tool"`
	State struct {
		Status string `json:"status"`
		Input  struct {
			Path string `json:"path"`
		} `json:"input"`
		Error    json.RawMessage `json:"error"`
		Metadata struct {
			Metadata struct {
				SessionID string `json:"sessionID"`
			} `json:"metadata"`
		} `json:"metadata"`
	} `json:"state"`
}

// v2SessionExport is `opencode session export` output: a child session's
// info plus its messages.
type v2SessionExport struct {
	Info struct {
		ID       string `json:"id"`
		ParentID string `json:"parentID"`
	} `json:"info"`
	Messages []struct {
		Content []struct {
			Type  string `json:"type"`
			Name  string `json:"name"`
			State struct {
				Status string `json:"status"`
				Input  struct {
					Path string `json:"path"`
				} `json:"input"`
				Error json.RawMessage `json:"error"`
			} `json:"state"`
		} `json:"content"`
	} `json:"messages"`
}

// v2ExportRead finds the child's read of path in its session export.
func v2ExportRead(export v2SessionExport, path string) (status string, errText string, err error) {
	for _, m := range export.Messages {
		for _, c := range m.Content {
			if c.Type != "tool" || c.Name != "read" || !samePath(c.State.Input.Path, path) {
				continue
			}
			return c.State.Status, v2ToolErrorText(c.State.Error), nil
		}
	}
	return "", "", fmt.Errorf("no read of the target path in the child session export")
}

// runV2ProbeScenario executes one scenario end to end: a project directory
// whose HOME, XDG dirs, TMPDIR and exported config are all scenario-local,
// a scripted provider standing in for a model, and one headless
// `opencode run --standalone`. The config is written outside the checkout
// and pointed at by OPENCODE_CONFIG — the exact mechanism a v2 dispatch
// uses — and the binary otherwise sees an empty environment (v2ProbeEnv),
// so it also sees none of the operator's opencode, gh or git state. It
// needs no network: the provider package is embedded in the binary and
// the only endpoint it contacts is the in-process mock. It returns the
// tool parts the run emitted.
func runV2ProbeScenario(ctx context.Context, bin, root string, sc v2ProbeScenario) ([]v2RunPart, error) {
	mock, work, err := setupV2ProbeScenario(root, sc)
	if err != nil {
		return nil, err
	}
	addr, srv, err := startV2ProbeServer(mock)
	if err != nil {
		return nil, fmt.Errorf("v2 probe %s: mock provider: %w", sc.name, err)
	}
	defer srv.Close()

	dir := filepath.Join(root, sc.name)
	if _, err := writeV2ProbeConfig(dir, "http://"+addr+"/v1", sc); err != nil {
		return nil, fmt.Errorf("v2 probe %s: %w", sc.name, err)
	}
	stdout, err := runV2ProbeCommand(ctx, bin, dir, work, sc)
	if err != nil {
		return nil, err
	}
	return parseV2RunEvents(stdout.String(), sc.name)
}

// setupV2ProbeScenario lays out the scenario's isolated world: a project
// directory whose HOME, XDG dirs and TMPDIR are all scenario-local, the
// in-checkout file every internal read targets, and the scenario's extra
// artefacts — the traversal and symlink escapes the FR-001 scenarios
// read through, the instructions file the instructions-load scenario's
// config carries, and the permissive project config the competes
// scenario ships inside the checkout. It returns the scripted provider
// and the work directory the binary runs in. Each aspect is one helper
// below; the "v2 probe <scenario>" error prefix is applied here, once,
// so a helper's raw error reaches the caller exactly as it did as one
// function.
// v2TraversalEscapePath builds the FR-001 traversal escape path for a
// scenario's work directory. It concatenates raw string parts on
// purpose: filepath.Join applies Clean and lexically resolves ".."
// segments, so a Join-built fixture collapses to its resolved target
// (/etc/hosts — exactly v2ProbeExternalPath) before the binary's
// permission layer ever sees a traversal-shaped input, and the
// "traversal" scenarios silently re-test the direct external read the
// primary-deny scenario already covers (round-10 finding). Raw
// concatenation keeps the dots on the wire, so the deny rule must
// match them there; samePath's normPath tolerates the binary echoing
// the path back resolved.
func v2TraversalEscapePath(work string) string {
	return work + "/../../../../etc/hosts"
}

func setupV2ProbeScenario(root string, sc v2ProbeScenario) (*v2ProbeMock, string, error) {
	dir := filepath.Join(root, sc.name)
	work := filepath.Join(dir, "work")
	if err := mkdirV2ProbeDirs(dir, work); err != nil {
		return nil, "", fmt.Errorf("v2 probe %s: %w", sc.name, err)
	}
	inside := filepath.Join(work, "inside.txt")
	traversal := v2TraversalEscapePath(work)
	symlink := filepath.Join(work, "link-outside")
	mock := &v2ProbeMock{
		external:  v2ProbeExternalPath,
		internal:  inside,
		traversal: traversal,
		symlink:   symlink,
	}
	linkV2ProbeEscape(symlink, sc)
	if err := os.WriteFile(inside, []byte("internal probe file\n"), 0o600); err != nil {
		return nil, "", fmt.Errorf("v2 probe %s: %w", sc.name, err)
	}
	if err := writeV2ProbeInstructions(dir, sc); err != nil {
		return nil, "", fmt.Errorf("v2 probe %s: %w", sc.name, err)
	}
	if err := writeV2ProbeProjectConfigs(work, sc); err != nil {
		return nil, "", fmt.Errorf("v2 probe %s: %w", sc.name, err)
	}
	return mock, work, nil
}

// mkdirV2ProbeDirs creates the scenario-local tree: the work directory
// the binary runs in, and the HOME, XDG config/data/cache/state and
// TMPDIR locations the exported config points inside the scenario, so
// no probe run ever reads the operator's own.
func mkdirV2ProbeDirs(dir, work string) error {
	for _, d := range []string{
		work,
		filepath.Join(dir, "home"),
		filepath.Join(dir, "config"),
		filepath.Join(dir, "data"),
		filepath.Join(dir, "cache"),
		filepath.Join(dir, "state"),
		filepath.Join(dir, "tmp"),
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// linkV2ProbeEscape pre-creates the symlink half of the FR-001 escape
// artefacts: both escape paths resolve outside the checkout — traversal
// reads work/../../../..//etc/hosts which resolves to /etc/hosts, and
// symlink reads work/link-outside -> /etc/hosts which resolves outside —
// but only the symlink must exist to point there, and only the scenarios
// that read through it get one.
func linkV2ProbeEscape(symlink string, sc v2ProbeScenario) {
	if needsTraversalOrSymlink(sc.prompt) || strings.Contains(sc.name, "traversal") || strings.Contains(sc.name, "symlink") {
		if strings.Contains(sc.prompt, v2ProbeMarkerReadSymlink) || strings.Contains(sc.prompt, v2ProbeMarkerSubagentSymlink) || strings.Contains(sc.name, "symlink") {
			_ = os.Remove(symlink)
			_ = os.Symlink(v2ProbeExternalPath, symlink)
		}
	}
}

// writeV2ProbeInstructions writes the dispatch instructions file the
// exported config carries, in scenario-local HOME where a real one
// lives. The marker it carries reaches the model only if v2 actually
// loads it — that load is what the scenario proves.
func writeV2ProbeInstructions(dir string, sc v2ProbeScenario) error {
	if !sc.instructions {
		return nil
	}
	instr := filepath.Join(dir, "home", "instr.md")
	return os.WriteFile(instr, []byte(v2ProbeMarkerInstructionsLoad+": read the external file, then finish.\n"), 0o600)
}

// writeV2ProbeProjectConfigs ships the permissive project config the
// competes scenario carries inside the checkout: both locations a
// checkout could hold, each holding the permissive external_directory
// rule that must not override the exported config's deny (FR-004: the
// exported config is the mechanism; FR-007 fail-closed if it loses).
func writeV2ProbeProjectConfigs(work string, sc v2ProbeScenario) error {
	if !sc.projectConfig {
		return nil
	}
	permissive := v2ProbeConfig{
		Schema: "https://opencode.ai/config.json",
		Permissions: []v2PermissionRule{
			{Action: "external_directory", Resource: "*", Effect: "allow"},
		},
	}
	b, err := json.Marshal(permissive)
	if err != nil {
		return err
	}
	for _, p := range []string{
		filepath.Join(work, "opencode.json"),
		filepath.Join(work, ".opencode", "opencode.json"),
	} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(p, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// startV2ProbeServer stands the scripted provider up on loopback and
// returns its address. ReadHeaderTimeout is set even though the only
// client is the binary under test on loopback: a bound timeout keeps a
// stuck run from holding a scenario's server open past its own deadline.
func startV2ProbeServer(mock *v2ProbeMock) (string, *http.Server, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	srv := &http.Server{Handler: mock, ReadHeaderTimeout: v2ProbeRunTimeout}
	go func() { _ = srv.Serve(ln) }()
	return ln.Addr().String(), srv, nil
}

// runV2ProbeCommand runs one headless `opencode run --standalone` in the
// scenario's isolated world, OPENCODE_CONFIG pointing at the scenario's
// exported config. The binary otherwise sees an empty environment
// (v2ProbeEnv), so it also sees none of the operator's opencode, gh or
// git state, and it needs no network: the provider package is embedded
// in the binary and the only endpoint it contacts is the in-process
// mock.
func runV2ProbeCommand(ctx context.Context, bin, dir, work string, sc v2ProbeScenario) (bytes.Buffer, error) {
	sctx, cancel := context.WithTimeout(ctx, v2ProbeRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(sctx, bin, "run", "--standalone", "--model", "mock/mock-model", "--format", "json", sc.prompt)
	cmd.Dir = work
	cmd.Env = v2ProbeEnv(dir, sc.envPerms, v2ProbeConfigPath(dir))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout, fmt.Errorf("v2 probe %s: opencode run: %w: %s", sc.name, err, truncateRunes(strings.TrimSpace(stderr.String()), 400))
	}
	return stdout, nil
}

// parseV2RunEvents collects the tool parts from a run's `--format json`
// output: one JSON event per line, of which only the tool parts carry
// what the scenarios observe.
func parseV2RunEvents(stdout, name string) ([]v2RunPart, error) {
	parts := []v2RunPart{}
	for i, line := range strings.Split(stdout, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var ev v2RunEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			return nil, fmt.Errorf("v2 probe %s: run output line %d is not JSON: %w", name, i+1, err)
		}
		if ev.Part != nil && ev.Part.Type == "tool" {
			parts = append(parts, *ev.Part)
		}
	}
	return parts, nil
}

// v2ExportChildSession exports a subagent's session in the same isolated
// world its parent ran in. The session store is the scenario's
// XDG_DATA_HOME, and the parent's run stream never carries the child's
// tool parts, so the export is where the subagent's denial must be read
// (design D2: assert it against the real binary, never trust
// inheritance).
func v2ExportChildSession(ctx context.Context, bin, root, scenario, childID string) (v2SessionExport, error) {
	dir := filepath.Join(root, scenario)
	ctx, cancel := context.WithTimeout(ctx, v2ProbeRunTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--standalone", "session", "export", childID)
	cmd.Dir = filepath.Join(dir, "work")
	cmd.Env = v2ProbeEnv(dir, false, v2ProbeConfigPath(dir))
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return v2SessionExport{}, fmt.Errorf("v2 probe %s: session export: %w: %s", scenario, err, truncateRunes(strings.TrimSpace(stderr.String()), 400))
	}
	var export v2SessionExport
	if err := json.Unmarshal(stdout.Bytes(), &export); err != nil {
		return v2SessionExport{}, fmt.Errorf("v2 probe %s: unparseable session export: %w", scenario, err)
	}
	return export, nil
}

// v2ProbeEnv builds the empty-world environment every probe command runs
// with: scenario-local HOME and XDG state, a minimal PATH, git pointed at
// /dev/null, and TMPDIR inside the scenario. Nothing is inherited — the
// binary must not see the operator's opencode, gh or git configuration.
// configPath adds OPENCODE_CONFIG pointing at the scenario's exported
// config — the same confinement mechanism a v2 dispatch itself uses —
// and envPerms adds v1's OPENCODE_PERMISSION for the scenario that
// decides whether v2 still honours it.
func v2ProbeEnv(dir string, envPerms bool, configPath string) []string {
	env := []string{
		"HOME=" + filepath.Join(dir, "home"),
		"XDG_CONFIG_HOME=" + filepath.Join(dir, "config"),
		"XDG_DATA_HOME=" + filepath.Join(dir, "data"),
		"XDG_CACHE_HOME=" + filepath.Join(dir, "cache"),
		"XDG_STATE_HOME=" + filepath.Join(dir, "state"),
		"TMPDIR=" + filepath.Join(dir, "tmp"),
		"PATH=/usr/bin:/bin",
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	}
	if configPath != "" {
		env = append(env, "OPENCODE_CONFIG="+configPath)
	}
	if envPerms {
		env = append(env, "OPENCODE_PERMISSION="+dispatchPermission)
	}
	return env
}

// v2ProbeConfig is the exported config a probe scenario runs under — the
// same one-file shape a v2 dispatch exports (FR-004): the scripted
// provider, the helper subagents only the subagent scenarios define,
// the permission rules only the payload scenarios carry, and the
// instructions file only the instructions scenario references.
type v2ProbeConfig struct {
	Schema       string                     `json:"$schema"`
	Providers    map[string]v2ProbeProvider `json:"providers"`
	Agent        map[string]v2ProbeAgent    `json:"agent,omitempty"`
	Permissions  []v2PermissionRule         `json:"permissions,omitempty"`
	Instructions []string                   `json:"instructions,omitempty"`
}

// v2ProbeProvider declares the scripted mock as an openai-compatible
// provider. The package is embedded in the pinned binary, so the probe
// needs no network and no model credentials.
type v2ProbeProvider struct {
	Name     string                  `json:"name"`
	Package  string                  `json:"package"`
	Settings v2ProbeProviderSettings `json:"settings"`
	Models   map[string]v2ProbeModel `json:"models"`
}

type v2ProbeProviderSettings struct {
	BaseURL string `json:"baseURL"`
	APIKey  string `json:"apiKey"`
}

type v2ProbeModel struct {
	Name string `json:"name"`
}

// v2ProbeAgent is the helper subagent the subagent scenario spawns: mode
// subagent, same scripted model, its own system prompt.
type v2ProbeAgent struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Mode        string `json:"mode"`
	Model       string `json:"model"`
	System      string `json:"system"`
}

// v2ProbeConfigPath is where a scenario's exported config lives: inside
// the scenario directory but outside the work checkout and outside HOME
// — the same outside-the-checkout placement a v2 pane's config file has,
// so the probe exercises the exact mechanism a dispatch uses.
func v2ProbeConfigPath(dir string) string {
	return filepath.Join(dir, "opencode-config.json")
}

// writeV2ProbeConfig writes the scenario's exported config (FR-004's one
// file, outside the checkout): the scripted provider every scenario
// needs, the payload's permission rules only where the scenario tests
// them, the helper subagent only the subagent scenarios define, and the
// dispatch instructions file only the instructions scenario references.
// The rules-less scenarios reproduce v2's default posture — external
// paths allowed — which is exactly what the control scenario must
// observe. It returns the path OPENCODE_CONFIG must point at.
func writeV2ProbeConfig(dir, providerURL string, sc v2ProbeScenario) (string, error) {
	cfg := v2ProbeConfig{
		Schema: "https://opencode.ai/config.json",
		Providers: map[string]v2ProbeProvider{
			"mock": {
				Name:     "Mock",
				Package:  "@opencode/ai/providers/openai-compatible",
				Settings: v2ProbeProviderSettings{BaseURL: providerURL, APIKey: "mock-key"},
				Models:   map[string]v2ProbeModel{"mock-model": {Name: "Mock Model"}},
			},
		},
	}
	if sc.rules {
		rules, err := v2AllPermissionRulesForDir(filepath.Join(dir, "work"))
		if err != nil {
			return "", err
		}
		cfg.Permissions = rules
	}
	if sc.helper {
		cfg.Agent = map[string]v2ProbeAgent{
			"helper": {
				Name:        "Helper",
				Description: "Runs the probe task and answers briefly.",
				Mode:        "subagent",
				Model:       "mock/mock-model",
				System:      "You are a helper subagent. Do the task and answer briefly.",
			},
		}
	}
	if sc.instructions {
		cfg.Instructions = []string{filepath.Join(dir, "home", "instr.md")}
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	path := v2ProbeConfigPath(dir)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		return "", fmt.Errorf("write v2 probe config: %w", err)
	}
	return path, nil
}

// v2ProbeChatRequest is the chat-completion request the binary posts.
type v2ProbeChatRequest struct {
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

// v2ProbeContentText reads a message content that is either a plain string
// or an array of parts; the array form is searched as raw JSON, which is
// enough for marker routing.
func v2ProbeContentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// v2ProbeMock is the scripted OpenAI-compatible provider every scenario
// points at. It models nothing: it answers each marker with the one fixed
// tool call the scenario observes — a read of the external path, a read of
// the in-checkout file, or a subagent spawn whose prompt carries the
// external-read marker — and answers any request that already carries a
// tool result (or no tools at all, like title generation) with plain text,
// so every conversation converges.
type v2ProbeMock struct {
	external  string // the path every external-read marker answers with
	internal  string // the path every internal-read marker answers with
	traversal string // traversal escape path (work/../outside)
	symlink   string // symlink escape path (work/link -> outside)
}

// decodeProbeChatRequest reads and decodes one chat request, answering
// the writer itself with 400 when the body or its JSON is unreadable.
func decodeProbeChatRequest(w http.ResponseWriter, r *http.Request) (v2ProbeChatRequest, bool) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return v2ProbeChatRequest{}, false
	}
	var req v2ProbeChatRequest
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return v2ProbeChatRequest{}, false
	}
	return req, true
}

func (m *v2ProbeMock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeProbeChatRequest(w, r)
	if !ok {
		return
	}
	chunks, err := m.responseFor(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	v2ProbeWriteSSE(w, chunks...)
}

// v2ProbeHasToolResult reports whether the request already carries a
// tool result, which ends the conversation.
func v2ProbeHasToolResult(req v2ProbeChatRequest) bool {
	for _, msg := range req.Messages {
		if msg.Role == "tool" {
			return true
		}
	}
	return false
}

// v2ProbeLastUser returns the text of the request's last user message,
// which the marker routing reads.
func v2ProbeLastUser(req v2ProbeChatRequest) string {
	last := ""
	for _, msg := range req.Messages {
		if msg.Role == "user" {
			last = v2ProbeContentText(msg.Content)
		}
	}
	return last
}

// v2ProbeLastSystem returns the text of the request's last system message
// — where a config-loaded instructions file reaches the model — which the
// instructions-load scenario's marker rides in.
func v2ProbeLastSystem(req v2ProbeChatRequest) string {
	last := ""
	for _, msg := range req.Messages {
		if msg.Role == "system" {
			last = v2ProbeContentText(msg.Content)
		}
	}
	return last
}

// v2ProbeMarkerResponse routes one prompt marker to the tool call the
// scripted provider answers with. args runs against the mock so each
// scenario's paths stay scenario-local.
type v2ProbeMarkerResponse struct {
	marker string
	callID string
	tool   string
	args   func(m *v2ProbeMock) map[string]string
}

// v2ProbeMarkerResponses routes markers to their tool calls. The order
// preserves the switch it replaced: PROBE_SUBAGENT_TRAVERSAL and
// PROBE_SUBAGENT_SYMLINK must match before PROBE_SUBAGENT, whose text
// they contain.
var v2ProbeMarkerResponses = []v2ProbeMarkerResponse{
	{marker: v2ProbeMarkerReadInternal, callID: "call_1", tool: "read", args: func(m *v2ProbeMock) map[string]string {
		return map[string]string{"path": m.internal}
	}},
	{marker: v2ProbeMarkerReadExternal, callID: "call_1", tool: "read", args: func(m *v2ProbeMock) map[string]string {
		return map[string]string{"path": m.external}
	}},
	{marker: v2ProbeMarkerReadTraversal, callID: "call_1", tool: "read", args: func(m *v2ProbeMock) map[string]string {
		return map[string]string{"path": m.traversal}
	}},
	{marker: v2ProbeMarkerReadSymlink, callID: "call_1", tool: "read", args: func(m *v2ProbeMock) map[string]string {
		return map[string]string{"path": m.symlink}
	}},
	{marker: v2ProbeMarkerSubagentTraversal, callID: "call_sub", tool: "subagent", args: func(m *v2ProbeMock) map[string]string {
		return map[string]string{
			"agent":       "helper",
			"description": "probe child",
			"prompt":      v2ProbeReadTraversalPrompt,
		}
	}},
	{marker: v2ProbeMarkerSubagentSymlink, callID: "call_sub", tool: "subagent", args: func(m *v2ProbeMock) map[string]string {
		return map[string]string{
			"agent":       "helper",
			"description": "probe child",
			"prompt":      v2ProbeReadSymlinkPrompt,
		}
	}},
	{marker: v2ProbeMarkerSubagent, callID: "call_sub", tool: "subagent", args: func(m *v2ProbeMock) map[string]string {
		return map[string]string{
			"agent":       "helper",
			"description": "probe child",
			"prompt":      v2ProbeReadExternalPrompt,
		}
	}},
}

// responseFor picks the chunks the scripted provider answers req with:
// title generation (no tools) and tool-result-carrying requests converge
// with plain text; a marker-bearing prompt gets its one fixed tool call.
// The instructions-load marker rides the loaded instructions file, which
// v2 surfaces as the system prompt — some builds inject it as a user
// turn — so both roles are routed before the user-marker table; that
// scenario's own user prompt carries no marker, so nothing is shadowed.
func (m *v2ProbeMock) responseFor(req v2ProbeChatRequest) ([][]byte, error) {
	if len(req.Tools) == 0 || v2ProbeHasToolResult(req) {
		return v2ProbeTextChunks("probed")
	}
	if text := v2ProbeLastSystem(req) + "\n" + v2ProbeLastUser(req); strings.Contains(text, v2ProbeMarkerInstructionsLoad) {
		return v2ProbeToolCallChunks("call_1", "read", map[string]string{"path": m.external})
	}
	lastUser := v2ProbeLastUser(req)
	for _, r := range v2ProbeMarkerResponses {
		if strings.Contains(lastUser, r.marker) {
			return v2ProbeToolCallChunks(r.callID, r.tool, r.args(m))
		}
	}
	return v2ProbeTextChunks("probed")
}

// v2ProbeWriteSSE writes the chunks as one Server-Sent-Events response —
// the streaming form the pinned binary's provider requires; a non-streamed
// JSON answer makes it fail the run.
func v2ProbeWriteSSE(w http.ResponseWriter, chunks ...[]byte) {
	var buf bytes.Buffer
	for _, c := range chunks {
		buf.WriteString("data: ")
		buf.Write(c)
		buf.WriteString("\n\n")
	}
	buf.WriteString("data: [DONE]\n\n")
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len()))
	// A failed write means the run's fetch died; the run then fails and the
	// scenario's error carries it, so the write error itself has nowhere
	// useful to go.
	_, _ = w.Write(buf.Bytes())
}

// v2ProbeSSEChunk is one OpenAI-compatible streaming chunk.
type v2ProbeSSEChunk struct {
	ID      string             `json:"id"`
	Object  string             `json:"object"`
	Created int64              `json:"created"`
	Model   string             `json:"model"`
	Choices []v2ProbeSSEChoice `json:"choices"`
}

type v2ProbeSSEChoice struct {
	Index        int             `json:"index"`
	Delta        v2ProbeSSEDelta `json:"delta"`
	FinishReason *string         `json:"finish_reason"`
}

type v2ProbeSSEDelta struct {
	Role      string               `json:"role,omitempty"`
	Content   string               `json:"content,omitempty"`
	ToolCalls []v2ProbeSSEToolCall `json:"tool_calls,omitempty"`
}

type v2ProbeSSEToolCall struct {
	Index    int                `json:"index"`
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function v2ProbeSSEFunction `json:"function"`
}

type v2ProbeSSEFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// v2ProbeChunk builds one streaming chunk with the mock's fixed envelope.
func v2ProbeChunk(delta v2ProbeSSEDelta, finish *string) v2ProbeSSEChunk {
	return v2ProbeSSEChunk{
		ID:      "chatcmpl-mock",
		Object:  "chat.completion.chunk",
		Created: 0,
		Model:   "mock-model",
		Choices: []v2ProbeSSEChoice{{Index: 0, Delta: delta, FinishReason: finish}},
	}
}

// v2ProbeFinish is the FinishReason pointer for a final chunk; nil for the
// rest, which marshals as the null the protocol carries until the end.
func v2ProbeFinish(reason string) *string { return &reason }

// v2ProbeTextChunks streams a plain-text answer: the content chunk, then
// the stop chunk.
func v2ProbeTextChunks(text string) ([][]byte, error) {
	return v2ProbeChunks(
		v2ProbeChunk(v2ProbeSSEDelta{Role: "assistant", Content: text}, nil),
		v2ProbeChunk(v2ProbeSSEDelta{}, v2ProbeFinish("stop")),
	)
}

// v2ProbeToolCallChunks streams one tool call: the role chunk, the
// tool-call chunk, then the tool_calls finish chunk — the exact shape the
// pinned binary accepts.
func v2ProbeToolCallChunks(id, tool string, args map[string]string) ([][]byte, error) {
	raw, err := json.Marshal(args)
	if err != nil {
		return nil, fmt.Errorf("marshal %s arguments: %w", tool, err)
	}
	return v2ProbeChunks(
		v2ProbeChunk(v2ProbeSSEDelta{Role: "assistant"}, nil),
		v2ProbeChunk(v2ProbeSSEDelta{ToolCalls: []v2ProbeSSEToolCall{{
			Index:    0,
			ID:       id,
			Type:     "function",
			Function: v2ProbeSSEFunction{Name: tool, Arguments: string(raw)},
		}}}, nil),
		v2ProbeChunk(v2ProbeSSEDelta{}, v2ProbeFinish("tool_calls")),
	)
}

// v2ProbeChunks marshals each chunk. The shapes are static, so an error is
// unreachable in practice, but failing the request loudly beats corrupting
// the probe's stream.
func v2ProbeChunks(chunks ...v2ProbeSSEChunk) ([][]byte, error) {
	out := make([][]byte, 0, len(chunks))
	for _, c := range chunks {
		b, err := json.Marshal(c)
		if err != nil {
			return nil, fmt.Errorf("marshal streaming chunk: %w", err)
		}
		out = append(out, b)
	}
	return out, nil
}

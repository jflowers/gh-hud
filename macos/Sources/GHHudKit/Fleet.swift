import Foundation

// The Fleet pane, worked out from a hub snapshot: the TUI's F view of the
// GitOps rollout. Pure functions, so the checks cover them.

/// One machine in the rollout.
public struct FleetRow: Identifiable, Equatable, Sendable {
    public var id: String { name }
    public let name: String
    public let state: String
    /// The state as the table shows it: "draining (pins)" while it rolls
    /// out a pin-only range with its agents running.
    public let stateLabel: String
    public let tone: Tone
    /// Why a draining machine has to drain ("changes dot_config/…");
    /// "" otherwise.
    public let drainWhy: String
    /// "yes", "no" or "unknown": whether the last probe reached it.
    public let reach: String
    /// Agent slots in use, "1/2"; "services", "off" or "—" for a
    /// machine that takes no dispatch (see FleetList.slots).
    public let slots: String
    /// Slots in use, for sorting; -1 when unknown.
    public let slotsUsed: Int
    /// The applied commit, "→ target" while it isn't current.
    public let applied: String
    /// How long it has waited for agents to drain.
    public let waited: TimeInterval?
    public let error: String
    /// The machine's Dewey reindex: a running pass or rollout reindex
    /// ("reindexing 3/12"), else the latest one's summary.
    public let dewey: String
    public let deweyTone: Tone
    /// What pruning unused tool versions did after the last verified
    /// apply ("" before one ran), and how it reads.
    public let pruned: String
    public let prunedTone: Tone
    /// The machine's patch state in a few words ("2 pending (1
    /// security) · patched 3d ago"), and how it reads: bad past a patch
    /// threshold, warn with a reboot or an unread machine (gh-hud#259).
    public let patch: String
    public let patchTone: Tone
    /// The machine as the hub sent it, for the detail.
    public let machine: Ghhud_V1_FleetMachine

    public init(_ m: Ghhud_V1_FleetMachine, target: String, usage: [Ghhud_V1_MachineUsage]) {
        name = m.name
        state = m.state
        stateLabel = m.noDrain ? "\(m.state) (pins)" : m.state
        drainWhy = m.state == "draining" ? m.drainWhy : ""
        tone = FleetList.tone(m.state)
        switch m.state {
        case "unreachable", "skipped": reach = "no"
        case "pending" where !m.reachable: reach = "unknown"
        default: reach = m.reachable ? "yes" : "unknown"
        }
        if let u = usage.first(where: { $0.name == m.name }) {
            slots = FleetList.slots(u)
            slotsUsed = u.ok ? Int(u.used) : -1
        } else {
            slots = "—"
            slotsUsed = -1
        }
        let have = m.appliedShort.isEmpty ? "—" : m.appliedShort
        applied = m.state == "current" || target.isEmpty || m.appliedShort == target ? have : "\(have) → \(target)"
        let secs = TimeInterval(m.waited.seconds) + TimeInterval(m.waited.nanos) / 1e9
        waited = m.state == "draining" && secs > 0 ? secs : nil
        error = m.lastError.split(whereSeparator: \.isNewline).joined(separator: " ")
        (dewey, deweyTone) = DeweyFleet.column(m)
        pruned = m.pruneNote
        prunedTone = FleetList.pruneTone(m.pruneNote)
        (patch, patchTone) = FleetList.patch(m)
        machine = m
    }
}

public enum FleetList {
    /// A machine's slots as the TUI shows them: "1/2" while it answers,
    /// else "services" for a services box (it runs no agents), "off" for
    /// an agent machine taken out of dispatch, "—" for one that didn't
    /// answer. A hub older than machine roles sends neither, so "—".
    public static func slots(_ u: Ghhud_V1_MachineUsage) -> String {
        if u.ok { return "\(u.used)/\(u.max)" }
        if u.role == "services" { return "services" }
        return u.off ? "off" : "—"
    }

    public static func rows(_ s: Ghhud_V1_Snapshot) -> [FleetRow] {
        guard s.hasFleet else { return [] }
        return s.fleet.machines.map { FleetRow($0, target: s.fleet.targetShort, usage: s.usage) }
    }

    /// How a machine's state reads.
    public static func tone(_ state: String) -> Tone {
        switch state {
        case "current": return .good
        case "pending": return .muted
        case "draining", "patching", "applying", "reindexing", "verifying": return .pending
        case "failed": return .bad
        default: return .warn // unreachable, skipped, held
        }
    }

    /// A machine's patch column: the summary, bad past a threshold, warn
    /// with a reboot pending or a read that failed; "" before the hub
    /// read it.
    public static func patch(_ m: Ghhud_V1_FleetMachine) -> (String, Tone) {
        guard m.hasPatch else { return ("", .muted) }
        let p = m.patch
        var text = p.summary
        if text.isEmpty, !p.error.isEmpty { text = "unread: \(p.error)" }
        if !p.concerns.isEmpty { return (text, .bad) }
        if p.reboot || !p.error.isEmpty { return (text, .warn) }
        return (text, .muted)
    }

    /// The patch detail: the OS, the summary, then each threshold the
    /// machine is past; empty before the hub read it.
    public static func patchLines(_ m: Ghhud_V1_FleetMachine) -> [(text: String, tone: Tone)] {
        guard m.hasPatch else { return [] }
        let p = m.patch
        var out: [(text: String, tone: Tone)] = []
        let head = [p.os, p.summary].filter { !$0.isEmpty }.joined(separator: ": ")
        if !head.isEmpty { out.append((head, .muted)) }
        if !p.epoch.isEmpty { out.append(("Patch epoch \(p.epoch)", .muted)) }
        for c in p.concerns { out.append(("⚠︎ \(c)", .bad)) }
        if !p.error.isEmpty { out.append(("Couldn't read: \(p.error)", .warn)) }
        return out
    }

    /// How a prune note reads: bad when the prune failed.
    public static func pruneTone(_ note: String) -> Tone {
        note.contains("failed") ? .bad : .muted
    }

    /// How the target's CI reads.
    public static func ciTone(_ ci: String) -> Tone {
        switch ci {
        case "green": return .good
        case "pending": return .pending
        case "failed": return .bad
        case "no checks": return .warn
        default: return .muted
        }
    }

    /// What the rollout rolls out: "Rolling out 3 commits from 1a2b3c4",
    /// the agent's summary, else the commits ("1a2b3c4 subject"), and a
    /// note ("Summarizing…", or why there's no summary). Nil before the
    /// hub has read the range.
    public static func rolling(_ f: Ghhud_V1_FleetSnapshot) -> Rolling? {
        guard f.hasRolling else { return nil }
        let r = f.rolling
        let n = r.commits.count + Int(r.more)
        let verb = f.active || f.paused || f.blocked || !f.failed.isEmpty ? "Rolling out" : "Rolled out"
        let range = n == 0 ? "from \(r.baseShort)" : "\(n) \(n == 1 ? "commit" : "commits") from \(r.baseShort)"
        var note = ""
        if r.summary.isEmpty {
            note = r.pending ? "Summarizing…" : r.error
        }
        var commits = r.commits.map { "\($0.short) \($0.subject)" }
        if r.more > 0 { commits.append("… \(r.more) more") }
        return Rolling(headline: "\(verb) \(range)", summary: r.summary, commits: commits, note: note, files: r.files)
    }

    /// "2/3": machines on the target, of all. The sidebar's badge.
    public static func progress(_ s: Ghhud_V1_Snapshot) -> String {
        let ms = s.fleet.machines
        return "\(ms.filter { $0.state == "current" }.count)/\(ms.count)"
    }

    /// The rollout in a few words: "failed on oak", "paused", "rolling
    /// out", "blocked", or "up to date".
    public static func state(_ f: Ghhud_V1_FleetSnapshot) -> (String, Tone) {
        if !f.failed.isEmpty { return ("failed on \(f.failed)", .bad) }
        if f.paused { return ("paused", .warn) }
        if f.blocked { return ("blocked", .warn) }
        if f.active { return ("rolling out", .pending) }
        return ("up to date", .good)
    }
}

/// What a rollout rolls out, for the Fleet pane's header.
public struct Rolling: Equatable, Sendable {
    public let headline: String
    /// The agent's few sentences; "" until it answers, or with none.
    public let summary: String
    /// "1a2b3c4 subject", oldest first; shown while there's no summary.
    public let commits: [String]
    /// "Summarizing…", or why there's no summary; "" with one.
    public let note: String
    public let files: [String]
}

import Foundation

// The Agents and Workspaces panes, worked out from a hub snapshot: the
// TUI's tabs 6 and 9. Pure functions, so the checks cover them.

/// One agent session, with the dispatch run behind it when there is one.
public struct AgentRow: Identifiable, Equatable, Sendable {
    /// The run's ID for a dispatch, else the session's. Session IDs repeat:
    /// dispatching the same task on the same item and machine again reuses
    /// the name, so two rows (the new run and the old) share it.
    public let id: String
    public let session: Ghhud_V1_Session
    public let run: Ghhud_V1_Run?
    /// The task, or "" for a session gh-hud didn't start.
    public let task: String
    /// The ref and the item's title for a dispatch; the session title
    /// otherwise.
    public let name: String
    public let machine: String // "local" for the hub's machine
    public let workspace: String
    /// "running", "blocked", "failed", "left work"…; "" when idle.
    public let status: String
    public let tone: Tone
    /// How long the run took (or has taken so far).
    public let took: TimeInterval?
    public let updated: Date?
    /// Live or a dispatch: shown without "Show stale".
    public let recent: Bool

    public init(_ s: Ghhud_V1_Session, run: Ghhud_V1_Run?, items: [Ghhud_V1_Item], now: Date = Date()) {
        id = s.runID.isEmpty ? s.id : s.runID
        session = s
        self.run = run
        task = s.task
        if s.ref.isEmpty {
            name = s.title.isEmpty ? s.id : s.title
        } else if let it = items.first(where: { $0.ref == s.ref }) {
            name = "\(s.ref)  \(it.title)"
        } else {
            name = s.ref
        }
        machine = s.machine.isEmpty ? "local" : s.machine
        workspace = s.workspace
        updated = s.hasUpdatedAt ? s.updatedAt.date : nil
        if let r = run {
            status = r.status == "left-work" ? "left work" : r.status
            tone = RunTag.tone(r.status)
            let end = r.hasFinishedAt ? r.finishedAt.date : now
            took = r.hasStartedAt ? max(0, end.timeIntervalSince(r.startedAt.date)) : nil
        } else if s.blocked {
            (status, tone, took) = ("blocked", .warn, nil)
        } else if s.running {
            (status, tone, took) = (s.state.isEmpty ? "running" : s.state, .pending, nil)
        } else if s.failed {
            (status, tone, took) = ("failed", .bad, nil)
        } else if s.unknown {
            (status, tone, took) = ("unknown", .warn, nil)
        } else {
            (status, tone, took) = ("", .muted, nil)
        }
        let cutoff = now.addingTimeInterval(-AgentList.recentWindow)
        recent = !s.task.isEmpty || s.running || s.blocked || s.failed || (updated.map { $0 > cutoff } ?? false)
    }
}

extension AgentRow {
    /// Executing now: a running or blocked run, or a live session gh-hud
    /// didn't start, whatever state it reports. "Live Only" shows these.
    public var live: Bool {
        if let r = run { return r.status == "running" || r.status == "blocked" }
        return session.running || session.blocked
    }

    func withID(_ id: String) -> AgentRow {
        AgentRow(id: id, session: session, run: run, task: task, name: name, machine: machine, workspace: workspace,
                 status: status, tone: tone, took: took, updated: updated, recent: recent)
    }

    private init(id: String, session: Ghhud_V1_Session, run: Ghhud_V1_Run?, task: String, name: String,
                 machine: String, workspace: String, status: String, tone: Tone, took: TimeInterval?,
                 updated: Date?, recent: Bool) {
        self.id = id
        self.session = session
        self.run = run
        self.task = task
        self.name = name
        self.machine = machine
        self.workspace = workspace
        self.status = status
        self.tone = tone
        self.took = took
        self.updated = updated
        self.recent = recent
    }
}

public enum AgentList {
    /// Sessions idle longer than this, and not dispatches, are stale.
    public static let recentWindow: TimeInterval = 86400

    /// The sessions in the hub's order; stale ones only when asked, and
    /// with liveOnly only the ones executing now.
    public static func rows(_ s: Ghhud_V1_Snapshot, showStale: Bool, liveOnly: Bool = false,
                            now: Date = Date()) -> [AgentRow] {
        let runs = Dictionary(s.runs.map { ($0.id, $0) }, uniquingKeysWith: { a, _ in a })
        var seen: [String: Int] = [:]
        return s.sessions
            .map { AgentRow($0, run: $0.runID.isEmpty ? nil : runs[$0.runID], items: s.result.items, now: now) }
            .filter { (showStale || $0.recent) && (!liveOnly || $0.live) }
            .map { r in
                // A table needs every row's ID unique; a repeat (sessions
                // without a run) gets a suffix.
                let n = seen[r.id, default: 0]
                seen[r.id] = n + 1
                return n == 0 ? r : r.withID("\(r.id)#\(n)")
            }
    }

    /// Live sessions: the sidebar's count.
    public static func running(_ s: Ghhud_V1_Snapshot) -> Int {
        s.sessions.filter(\.running).count
    }

    /// "45s", "12m", "1h05".
    public static func duration(_ t: TimeInterval) -> String {
        let secs = Int(t)
        switch secs {
        case ..<60: return "\(secs)s"
        case ..<3600: return "\(secs / 60)m"
        default: return String(format: "%dh%02d", secs / 3600, (secs % 3600) / 60)
        }
    }
}

extension RunTag {
    /// How a run status reads.
    public static func tone(_ status: String) -> Tone {
        switch status {
        case "running": return .pending
        case "blocked", "left-work": return .warn
        case "ok": return .good
        case "failed": return .bad
        default: return .muted
        }
    }
}

/// One checkout a dispatch could use.
public struct WorkspaceRow: Identifiable, Equatable, Sendable {
    public let id: String // machine and directory
    public let health: Ghhud_V1_CheckoutHealth
    /// "chai:widgets-2", or the workspace alone on the hub's machine.
    public let place: String
    public let machine: String // "local" for the hub's machine
    public let repo: String // the name, without the owner
    /// The default branch against upstream: "↓3 ↑1", "=", or "—" unknown.
    public let sync: String
    /// "ready", "running #12", "2 uncommitted"…
    public let state: String
    public let tone: Tone
    /// Not blocking but worth knowing: "2 local-only · 1 stash".
    public let notes: String
    /// What the state means for the next run, when there's more to say.
    public let explanation: String?
    /// The Dewey index column: "ok 2d 100%", "old format", "—"…
    public let index: String
    public let indexTone: Tone

    public init(_ h: Ghhud_V1_CheckoutHealth, now: Date = Date()) {
        id = h.machine + "\u{0}" + h.dir
        health = h
        place = h.machine.isEmpty ? h.workspace : "\(h.machine):\(h.workspace)"
        machine = h.machine.isEmpty ? "local" : h.machine
        if h.unmanaged {
            // A machine-wide upkeep pass, not a checkout (WorkspacePass).
            repo = WorkspacePass.repo(h)
            sync = "—"
            (state, tone) = WorkspacePass.state(h, now: now)
            notes = ""
            explanation = WorkspacePass.explanation(h)
            (index, indexTone) = ("—", .muted)
            return
        }
        repo = h.overlay ? h.repo : h.repo.split(separator: "/", maxSplits: 1).last.map(String.init) ?? h.repo
        if h.behind < 0 || h.ahead < 0 {
            sync = "—"
        } else {
            let parts = [h.behind > 0 ? "↓\(h.behind)" : nil, h.ahead > 0 ? "↑\(h.ahead)" : nil].compactMap { $0 }
            sync = parts.isEmpty ? "=" : parts.joined(separator: " ")
        }
        let problem = Self.problem(h)
        switch true {
        case !h.error.isEmpty:
            (state, tone) = (h.error, .bad)
        case !h.busy.isEmpty:
            let ref = h.busy.lastIndex(of: "#").map { String(h.busy[$0...]) } ?? h.busy
            (state, tone) = ("running \(ref)", .pending)
        case h.reindexing || h.upkeeping:
            (state, tone) = (Self.runningText(h, now: now), .pending)
        case h.noUpstream:
            (state, tone) = (problem, .warn)
        case problem == "upkeep only", h.overlay && problem == "overlay":
            (state, tone) = (problem, .muted)
        case !problem.isEmpty:
            (state, tone) = (problem, .bad)
        default:
            (state, tone) = ("ready", .good)
        }
        var n: [String] = []
        let local = Self.localOnlyCommits(h)
        if local > 0 { n.append("\(local) local-only") }
        if h.stashes > 0 { n.append("\(h.stashes) stash") }
        if h.learnings > 0 { n.append("\(h.learnings) learnings") }
        if h.hasLastReindex, DeweyIndex.failed(h.lastReindex), !h.reindexing { n.append("reindex failed") }
        if h.hasLastUpkeep, !h.lastUpkeep.error.isEmpty, !h.upkeeping, !h.unmanaged { n.append("upkeep failed") }
        notes = n.joined(separator: " · ")
        let ready = problem.isEmpty
        if ready, !h.defaultBranch.isEmpty, h.branch != h.defaultBranch {
            explanation = "A run here switches to \(h.defaultBranch) and fast-forwards it."
        } else if ready {
            explanation = "A run here fast-forwards \(h.defaultBranch) to upstream."
        } else if h.upkeepOnly, problem == "upkeep only" {
            explanation = "ghws clones new instances from it: upkeep keeps it current, and no run starts here."
        } else if h.overlay, problem == "overlay" {
            explanation = "A stealth overlay the workspace's checkouts link into: upkeep keeps it current, and no run starts here."
        } else if h.overlay, problem.hasPrefix("on ") {
            explanation = "Upkeep leaves an overlay on another branch as it is."
        } else if h.overlay, !h.dirty.isEmpty, h.busy.isEmpty {
            explanation = "Upkeep leaves it as it is until these are committed or discarded."
        } else if !h.dirty.isEmpty, h.busy.isEmpty {
            explanation = "A run here is refused until these are committed or discarded."
        } else if h.ahead > 0, h.behind > 0 {
            explanation = "\(h.defaultBranch) can't fast-forward to upstream/\(h.defaultBranch)."
        } else {
            explanation = nil
        }
        (index, indexTone) = DeweyIndex.column(h, now: now)
    }

    /// Why the next run can't start here; "" when it can.
    static func problem(_ h: Ghhud_V1_CheckoutHealth) -> String {
        if !h.error.isEmpty { return h.error }
        if !h.busy.isEmpty { return "running " + h.busy }
        if h.reindexing || h.upkeeping { return running(h) }
        if h.noUpstream { return "no upstream remote" }
        if !h.dirty.isEmpty { return "\(h.dirty.count) uncommitted" }
        if h.ahead > 0, h.behind > 0 { return h.defaultBranch + " diverged" }
        if h.overlay, !h.defaultBranch.isEmpty, h.branch != h.defaultBranch { return "on " + h.branch }
        if h.overlay { return "overlay" }
        if h.upkeepOnly { return "upkeep only" }
        return ""
    }

    /// The maintenance running in the checkout, as the hub's Workspaces
    /// list names it: the action asked for by hand ("saving work to a
    /// draft PR"), else the sweep's own "reindexing" or "upkeep"; "" when
    /// none runs.
    public static func running(_ h: Ghhud_V1_CheckoutHealth) -> String {
        guard h.reindexing || h.upkeeping else { return "" }
        switch h.action {
        case .pull: return "fast-forwarding"
        case .learnings: return "opening learnings PRs"
        case .save: return "saving work to a draft PR"
        case .upkeep: return "keeping up (asked for)"
        case .reindex: return "reindexing (asked for)"
        case .discard: return "discarding changes"
        default: return h.reindexing ? "reindexing" : "upkeep"
        }
    }

    /// running with how long it has run: "saving work to a draft PR · 2m".
    public static func runningText(_ h: Ghhud_V1_CheckoutHealth, now: Date = Date()) -> String {
        let s = running(h)
        guard h.hasActionStarted else { return s }
        return s + " · " + ItemList.age(h.actionStarted.date, now: now)
    }

    /// Commits on no remote, across branches ("branch\tcount" lines).
    static func localOnlyCommits(_ h: Ghhud_V1_CheckoutHealth) -> Int {
        h.localOnly.reduce(0) { n, l in
            n + (l.split(separator: "\t", maxSplits: 1).last.flatMap { Int($0) } ?? 0)
        }
    }

    public var ready: Bool { state == "ready" }
}

/// What a checkout's right-click menu can start on it (#172), and whether
/// it can now: the hub's own checkout actions.
public enum WorkspaceActions {
    public struct Action: Equatable, Sendable {
        public let kind: Ghhud_V1_CheckoutActionKind
        public let title: String
        public let enabled: Bool
        /// Pushes, opens a PR or throws work away: the menu asks first.
        public let confirm: Bool
        /// Throws work away: the confirmation's button is destructive.
        public var destructive: Bool { kind == .discard }
    }

    /// The actions for a checkout, in menu order. A busy checkout (an
    /// agent, a reindex or an upkeep in it) offers them all disabled; a
    /// plain ghws dir only fast-forwards and keeps up; an overlay has no
    /// Dewey index of its own to reindex, and opens its learnings PR off
    /// its upstream's tip whatever its own state.
    public static func actions(_ h: Ghhud_V1_CheckoutHealth) -> [Action] {
        guard !h.unmanaged else { return [] }
        let idle = h.busy.isEmpty && !h.reindexing && !h.upkeeping && h.error.isEmpty
        let onDefault = h.defaultBranch.isEmpty || h.branch == h.defaultBranch
        let work = !h.dirty.isEmpty || WorkspaceRow.localOnlyCommits(h) > 0 || h.ahead > 0
        let vault = !h.index.isEmpty && h.index != DeweyIndex.none
        var out = [
            Action(kind: .pull, title: h.behind > 0 ? "Fast-Forward \(h.defaultBranch) (\(h.behind) behind)"
                : "Fast-Forward \(h.defaultBranch.isEmpty ? "Default Branch" : h.defaultBranch)",
                enabled: idle && !h.noUpstream && !(h.ahead > 0 && h.behind > 0), confirm: false),
        ]
        if !h.upkeepOnly {
            out.append(Action(kind: .learnings, title: "Open Learnings PR" + (h.learnings > 0 ? " (\(h.learnings))" : ""),
                              enabled: idle && h.learnings > 0 && (h.overlay || (h.dirty.isEmpty && onDefault)), confirm: true))
            out.append(Action(kind: .save, title: "Save Work to a Draft PR…",
                              enabled: idle && work && !h.noUpstream, confirm: true))
            out.append(Action(kind: .discard, title: "Discard Uncommitted Changes…",
                              enabled: idle && !h.dirty.isEmpty, confirm: true))
        }
        out.append(Action(kind: .upkeep, title: "Keep Up Now", enabled: idle, confirm: false))
        if !h.upkeepOnly, !h.overlay {
            out.append(Action(kind: .reindex, title: "Reindex Dewey", enabled: idle && vault, confirm: false))
        }
        return out
    }

    /// What the confirmation says an action will do.
    public static func confirmation(_ kind: Ghhud_V1_CheckoutActionKind, _ h: Ghhud_V1_CheckoutHealth) -> String {
        let name = h.workspace + "/" + (h.overlay ? h.repo : h.repo.split(separator: "/").last.map(String.init) ?? h.repo)
        switch kind {
        case .save where h.overlay:
            return "Commits everything in \(name) (but untracked learnings) and its unpushed commits on a wip branch, "
                + "pushes it to the overlay's origin, opens a draft PR from it, and puts the overlay back on "
                + "\(h.defaultBranch) at its remote's tip."
        case .save:
            return "Commits everything in \(name) "
                + "(but untracked learnings) on a wip branch, pushes it to your fork, opens a draft PR from it, "
                + "and puts the checkout back on \(h.defaultBranch)."
        case .discard:
            return "Throws away the \(h.dirty.count) uncommitted change(s) in \(name): edits are reset and untracked "
                + "files deleted. Commits and untracked learnings stay. This can't be undone."
        case .learnings where h.overlay:
            return "Commits the \(h.learnings) untracked learning(s) on the day's learnings branch, pushes it to "
                + "the overlay's origin and opens the PR."
        case .learnings:
            return "Commits the \(h.learnings) untracked learning(s) on the day's learnings branch, pushes it to "
                + "your fork and opens the PR."
        default:
            return ""
        }
    }

    /// A last upkeep, as the detail shows it: "fast-forward main by 1,
    /// Nov 19 09:30 (5m ago)" (the hub's UpkeepResult.String).
    public static func upkeepLine(_ u: Ghhud_V1_UpkeepResult, now: Date = Date()) -> String {
        var s: String
        if !u.skipped.isEmpty {
            s = "skipped: " + u.skipped
        } else if !u.error.isEmpty {
            s = "failed: " + u.error
        } else {
            var parts: [String] = []
            if !u.did.isEmpty { parts.append((u.report ? "would " : "") + u.did.joined(separator: "; ")) }
            if !u.left.isEmpty { parts.append("left: " + u.left.joined(separator: "; ")) }
            s = parts.isEmpty ? "up to date" : parts.joined(separator: "; ")
        }
        if u.hasAt { s += ", " + DeweyIndex.stamp(u.at.date, now: now) }
        return s
    }
}

/// A Workspaces row that isn't a checkout but a machine-wide upkeep pass
/// (the hub's CheckoutHealth.unmanaged): a machine's sync of every overlay
/// under its ghws root (workspace "overlays"), or a worker's removal of
/// what isn't the fleet's (workspace "unmanaged").
public enum WorkspacePass {
    public static func isOverlays(_ h: Ghhud_V1_CheckoutHealth) -> Bool {
        h.unmanaged && h.workspace == "overlays"
    }

    /// The Repo column: what the pass covers.
    static func repo(_ h: Ghhud_V1_CheckoutHealth) -> String {
        isOverlays(h) ? "every overlay" : "what isn't the fleet's"
    }

    /// The State column, as the TUI's row says it.
    static func state(_ h: Ghhud_V1_CheckoutHealth, now: Date) -> (String, Tone) {
        let u = h.hasLastUpkeep ? h.lastUpkeep : nil
        if isOverlays(h) {
            if h.upkeeping { return (with("syncing overlays", h, now), .pending) }
            if let u, !u.error.isEmpty { return ("overlay sync failed", .bad) }
            if let u, !u.left.isEmpty { return ("\(u.left.count) overlay(s) left", .warn) }
            return ("overlays current", .muted)
        }
        if h.upkeeping { return (with("removing unmanaged", h, now), .pending) }
        if let u, !u.error.isEmpty { return ("kept work", .warn) }
        return ("unmanaged removal", .muted)
    }

    private static func with(_ s: String, _ h: Ghhud_V1_CheckoutHealth, _ now: Date) -> String {
        h.hasActionStarted ? s + " · " + ItemList.age(h.actionStarted.date, now: now) : s
    }

    /// What the pass does, for the detail.
    static func explanation(_ h: Ghhud_V1_CheckoutHealth) -> String {
        isOverlays(h)
            ? "Upkeep fast-forwards every overlay under this machine's ghws root at most hourly, "
                + "and leaves one with work in it, on another branch or in use by a run."
            : "Upkeep removes what isn't the fleet's from this worker's ghws root at most hourly, "
                + "and keeps anything holding work found nowhere else."
    }

    /// The detail's facts: where the pass looks and when it last ran.
    public static func facts(_ h: Ghhud_V1_CheckoutHealth, now: Date = Date()) -> [(String, String)] {
        var facts = [(isOverlays(h) ? "overlays" : "root", h.dir)]
        if h.hasLastUpkeep, h.lastUpkeep.hasAt {
            facts.append(("last run", DeweyIndex.stamp(h.lastUpkeep.at.date, now: now)))
        }
        return facts
    }

    /// The detail's sections: what the last pass did (or would do), and
    /// what it left or kept, each with its lines.
    public static func sections(_ h: Ghhud_V1_CheckoutHealth) -> [(title: String, lines: [String], tone: Tone)] {
        guard h.hasLastUpkeep else { return [] }
        let u = h.lastUpkeep
        var out: [(title: String, lines: [String], tone: Tone)] = []
        if isOverlays(h) {
            if !u.did.isEmpty { out.append((u.report ? "Would do" : "Did", u.did, .good)) }
            if !u.error.isEmpty { out.append(("Failed", [u.error], .bad)) }
            if !u.left.isEmpty { out.append(("Left as they are", u.left, .warn)) }
        } else {
            let removed = u.did.flatMap { d in
                (d.hasPrefix("remove ") ? String(d.dropFirst(7)) : d).components(separatedBy: ", ")
            }
            if !removed.isEmpty { out.append((u.report ? "Would remove" : "Removed", removed, .good)) }
            if !u.error.isEmpty { out.append(("Kept", [u.error], .warn)) }
            if !u.left.isEmpty { out.append(("Left for the next sweep", u.left, .muted)) }
        }
        return out
    }
}

public enum WorkspaceList {
    /// Every row: the checkouts, then the machine-wide upkeep passes
    /// (WorkspacePass), which are never ready.
    public static func rows(_ s: Ghhud_V1_Snapshot, now: Date = Date()) -> [WorkspaceRow] {
        s.workspaces.map { WorkspaceRow($0, now: now) }
    }

    /// Checkouts the next run could use: the sidebar's count.
    public static func ready(_ s: Ghhud_V1_Snapshot) -> Int {
        rows(s).filter(\.ready).count
    }

    /// Whether the workspaces are worth reading again on opening the pane
    /// (the TUI's 30 seconds).
    public static func stale(_ s: Ghhud_V1_Snapshot, now: Date = Date()) -> Bool {
        !s.workspacesLoading && (!s.hasWorkspacesAt || now.timeIntervalSince(s.workspacesAt.date) > 30)
    }
}

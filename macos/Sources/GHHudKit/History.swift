import Foundation

// The History pane, worked out from a hub snapshot: every dispatch (the
// runs), everything else gh-hud did to the fleet's checkouts (the
// checkout history: actions asked for by hand, and the upkeep and reindex
// sweeps that changed something or failed), and the comment commands it
// posted as you, newest first, as one list.
// Pure functions, so the checks cover them; the Android app's History.kt
// is a port.

/// Which part of the history to show.
public enum HistoryScope: String, CaseIterable, Identifiable, Sendable {
    case all, dispatches, checkouts, comments

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .all: return "All"
        case .dispatches: return "Dispatches"
        case .checkouts: return "Checkouts"
        case .comments: return "Comments"
        }
    }
}

/// One thing that happened: a dispatch, or something done to a checkout.
public struct HistoryRow: Identifiable, Equatable, Sendable {
    public let id: String
    /// "dispatch" for a run; "comment" for a comment command posted; else
    /// the checkout event's kind: "action" (asked for by hand), "upkeep",
    /// "reindex" or "launch" (a dispatch that never launched its agent).
    public let kind: String
    /// The run's task ("ci"), the action ("pull", "discard"), the sweep
    /// ("upkeep", "reindex"), or the comment command ("fs-review").
    public let what: String
    /// The run's ref ("acme/r#12"), or the checkout ("acme@oak/r").
    public let target: String
    public let machine: String // "hub" for the hub's machine
    /// "you" (a dispatch, action or comment you asked for) or "auto"
    /// (one gh-hud started, such as a comment it posted for an epic).
    public let by: String
    public let at: Date?
    /// How long it took (or has taken so far), in seconds.
    public let took: TimeInterval?
    /// A run's status ("running", "left work"…); "ok" or "failed" for a
    /// checkout event; "posted" or "failed" for a comment.
    public let status: String
    public let tone: Tone
    /// One line: why a run failed or what it said; a checkout event's
    /// outcome; the comment posted, or why it wasn't (or why its issue
    /// wasn't assigned to you).
    public let detail: String
    public let run: Ghhud_V1_Run?
    public let event: Ghhud_V1_CheckoutEvent?
    public let comment: Ghhud_V1_CommentEvent?

    public var isDispatch: Bool { run != nil }

    public init(run r: Ghhud_V1_Run, now: Date = Date()) {
        id = "run:" + r.id
        kind = "dispatch"
        what = r.task
        target = r.ref
        machine = r.machine.isEmpty ? "hub" : r.machine
        by = r.auto ? "auto" : "you"
        at = r.hasStartedAt ? r.startedAt.date : nil
        let end = r.hasFinishedAt ? r.finishedAt.date : now
        took = r.hasStartedAt ? max(0, end.timeIntervalSince(r.startedAt.date)) : nil
        status = r.status == "left-work" ? "left work" : r.status
        tone = RunTag.tone(r.status)
        detail = HistoryList.firstLine(r.reason.isEmpty ? r.summary : r.reason)
        run = r
        event = nil
        comment = nil
    }

    public init(event e: Ghhud_V1_CheckoutEvent) {
        let start = e.hasStarted ? e.started.date : (e.hasEnded ? e.ended.date : nil)
        id = "co:\(e.kind):\(e.machine):\(e.dir):\(Int(start?.timeIntervalSince1970 ?? 0))"
        kind = e.kind
        what = e.kind == "action" ? HistoryList.actionName(e.action) : e.kind
        target = HistoryList.checkout(e)
        machine = e.machine.isEmpty ? "hub" : e.machine
        by = e.kind == "action" ? "you" : "auto"
        at = start
        took = e.hasStarted && e.hasEnded ? max(0, e.ended.date.timeIntervalSince(e.started.date)) : nil
        status = e.error.isEmpty ? "ok" : "failed"
        tone = e.error.isEmpty ? .good : .bad
        detail = HistoryList.firstLine(e.outcome.isEmpty ? e.error : e.outcome)
        run = nil
        event = e
        comment = nil
    }

    public init(comment c: Ghhud_V1_CommentEvent) {
        let at = c.hasAt ? c.at.date : nil
        id = "cm:\(c.name):\(c.ref):\(Int(at?.timeIntervalSince1970 ?? 0))"
        kind = "comment"
        what = c.name
        target = c.ref
        machine = "hub" // posted through the hub's gh, as you
        // gh-hud posted it itself when it ran an epic's piece through fullsend.
        by = c.epic.isEmpty ? "you" : "auto"
        self.at = at
        took = nil
        status = c.error.isEmpty ? "posted" : "failed"
        // A posted /fs-code whose issue GitHub wouldn't assign to you.
        tone = !c.error.isEmpty ? .bad : c.assignError.isEmpty ? .good : .warn
        detail = HistoryList.firstLine(!c.error.isEmpty ? c.error : c.assignError.isEmpty ? c.text : "not assigned to you: " + c.assignError)
        run = nil
        event = nil
        comment = c
    }

    private init(id: String, from r: HistoryRow) {
        self.id = id
        kind = r.kind
        what = r.what
        target = r.target
        machine = r.machine
        by = r.by
        at = r.at
        took = r.took
        status = r.status
        tone = r.tone
        detail = r.detail
        run = r.run
        event = r.event
        comment = r.comment
    }

    func withID(_ id: String) -> HistoryRow { HistoryRow(id: id, from: self) }

    /// The table's sort keys: newest first, then longest first.
    public var atKey: Double { SortKey.age(at) }
    public var tookKey: Double { SortKey.duration(took) }
    public var statusRank: Int { tone.rank }
}

extension HistoryRow: ColumnFilterable {
    public static let filterColumns = ["kind", "what", "target", "where", "by", "status"]

    public func filterValues(_ column: String) -> [String] {
        switch column {
        case "kind": return [kind]
        case "what": return what.isEmpty ? [] : [what]
        case "target": return target.isEmpty ? [] : [target]
        case "where": return [machine]
        case "by": return [by]
        case "status": return status.isEmpty ? [] : [status]
        default: return []
        }
    }
}

public enum HistoryList {
    /// How far back the sidebar's failure count looks.
    public static let recentWindow: TimeInterval = 86400

    /// The runs, checkout events and comments in scope, newest first; ties
    /// (and rows without a time, last) keep the hub's order, runs first.
    public static func rows(_ s: Ghhud_V1_Snapshot, scope: HistoryScope = .all, now: Date = Date()) -> [HistoryRow] {
        var all: [HistoryRow] = []
        if scope == .all || scope == .dispatches { all += s.runs.map { HistoryRow(run: $0, now: now) } }
        if scope == .all || scope == .checkouts { all += s.checkoutHistory.map { HistoryRow(event: $0) } }
        if scope == .all || scope == .comments { all += s.commentHistory.map { HistoryRow(comment: $0) } }
        let sorted = all.enumerated().sorted { a, b in
            a.element.atKey != b.element.atKey ? a.element.atKey < b.element.atKey : a.offset < b.offset
        }.map(\.element)
        var seen: [String: Int] = [:]
        return sorted.map { r in
            // A table needs every row's ID unique.
            let n = seen[r.id, default: 0]
            seen[r.id] = n + 1
            return n == 0 ? r : r.withID("\(r.id)#\(n)")
        }
    }

    /// What failed in the last day: the sidebar's badge.
    public static func failedRecently(_ s: Ghhud_V1_Snapshot, now: Date = Date()) -> Int {
        let cutoff = now.addingTimeInterval(-recentWindow)
        return rows(s, now: now).filter { $0.tone == .bad && ($0.at.map { $0 > cutoff } ?? false) }.count
    }

    /// The checkout an event names: "acme@oak/r", its dir when it has no
    /// workspace.
    public static func checkout(_ e: Ghhud_V1_CheckoutEvent) -> String {
        if e.workspace.isEmpty { return e.dir }
        let repo = e.repo.split(separator: "/").last.map(String.init) ?? ""
        return repo.isEmpty ? e.workspace : "\(e.workspace)/\(repo)"
    }

    /// The action as the hub names it (dispatch.CheckoutAction).
    public static func actionName(_ k: Ghhud_V1_CheckoutActionKind) -> String {
        switch k {
        case .pull: return "pull"
        case .learnings: return "learnings"
        case .save: return "save"
        case .upkeep: return "upkeep"
        case .reindex: return "reindex"
        case .discard: return "discard"
        default: return "action"
        }
    }

    static func firstLine(_ s: String) -> String {
        s.split(separator: "\n").lazy.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.first { !$0.isEmpty } ?? ""
    }
}

import Foundation

// The dashboard's item list, worked out from a hub snapshot: the filters
// (the TUI's tabs 0-5, 7 and 8), search, and what each row shows. Pure
// functions, so the checks cover them without a hub or a UI.

/// How a status reads, for the UI to color.
public enum Tone: Equatable, Sendable {
    case good, bad, warn, pending, muted
}

/// A filter over the items: one of the dashboard's sections, or all.
public enum ItemFilter: String, CaseIterable, Identifiable, Hashable, Sendable {
    case all, review, mine, issues, ci, inbox, ready, queue

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .all: return "All items"
        case .review: return "Review requested"
        case .mine: return "Mine"
        case .issues: return "Issues"
        case .ci: return "CI"
        case .inbox: return "Inbox"
        case .ready: return "Ready for a maintainer"
        case .queue: return "Agent review queue"
        }
    }

    /// A short name, for the sidebar.
    public var shortTitle: String {
        switch self {
        case .all: return "All"
        case .review: return "Review"
        case .ready: return "Ready"
        case .queue: return "Agent queue"
        default: return title
        }
    }

    /// The section it shows; nil for all.
    public var category: Category? {
        switch self {
        case .all: return nil
        case .review: return .reviewRequested
        case .mine: return .mine
        case .issues: return .issues
        case .ci: return .ci
        case .inbox: return .notifications
        case .ready: return .readyForMaintainer
        case .queue: return .readyForAgentReview
        }
    }

    public func matches(_ it: Ghhud_V1_Item) -> Bool {
        guard let c = category else { return true }
        return it.isIn(c)
    }
}

/// One row of the item list.
public struct ItemRow: Identifiable, Equatable, Sendable {
    /// Why a row stands out, the TUI's ◆.
    public enum Marker: Equatable, Sendable {
        /// Your PR, waiting only on a maintainer (green).
        case ready
        /// The next move is yours (yellow).
        case yourMove
        /// An agent's next step waits on you (orange).
        case needsYou
    }

    public let id: String // the URL
    public let url: URL?
    public let kind: String // "mine", "review", "issue", "ci", "inbox"
    public let marker: Marker?
    public let isPR: Bool
    public let ci: Tone?
    public let review: Tone?
    /// What the CI and review icons mean, for their help bubbles.
    public let ciHelp: String
    public let reviewHelp: String
    public let conflict: Bool
    public let num: Int
    public let repo: String
    public let title: String
    public let draft: Bool
    public let author: String
    /// Unresolved threads opened by people, and by bots.
    public let threads: Int
    public let botThreads: Int
    /// Who acted last: "you" when it was you.
    public let lastActor: String
    public let updated: Date?
    public let labels: [String]
    /// The item's newest agent run, while it's worth showing.
    public let run: RunTag?
    /// What the agents do with it next, if anything.
    public let stage: StageTag?
    /// The newest run on the item, shown or not: Watch, Re-check and the
    /// transcript act on it.
    public let latestRun: RunRef?

    /// "owner/repo#N", or the URL when the item has no number.
    public var ref: String { num > 0 ? "\(repo)#\(num)" : id }

    public init(_ it: Ghhud_V1_Item, me: String, run r: Ghhud_V1_Run? = nil, stage st: Ghhud_V1_Stage? = nil,
                now: Date = Date()) {
        id = it.url
        url = URL(string: it.url)
        kind = Self.kind(it)
        if st?.kind == "you" {
            marker = .needsYou
        } else if it.isIn(.readyForMaintainer) {
            marker = .ready
        } else if it.waitingOn == "me" {
            marker = .yourMove
        } else {
            marker = nil
        }
        isPR = it.kind == .pr || it.kind == .run
        ci = Self.tone(it.ci)
        review = Self.reviewTone(it.review)
        ciHelp = StatusHelp.ci(it.ci)
        reviewHelp = StatusHelp.review(it.review)
        conflict = it.merge == "⚠️"
        num = Int(it.num)
        repo = it.repo
        title = it.title
        draft = it.draft
        author = it.author
        threads = Int(it.threads)
        botThreads = Int(it.botThreads)
        lastActor = !me.isEmpty && it.lastActor == me ? "you" : it.lastActor
        updated = it.hasUpdatedAt ? it.updatedAt.date : nil
        labels = it.labels
        run = r.flatMap { RunTag($0, now: now) }
        stage = st.flatMap(StageTag.init)
        latestRun = r.map(RunRef.init)
    }

    /// The kind badge, as the TUI picks it.
    static func kind(_ it: Ghhud_V1_Item) -> String {
        if it.kind == .run { return "ci" }
        if it.isIn(.mine) { return "mine" }
        if it.isIn(.reviewRequested) { return "review" }
        if it.isIn(.issues) { return "issue" }
        return "inbox"
    }

    static func tone(_ s: Ghhud_V1_CIState) -> Tone? {
        switch s {
        case .ok: return .good
        case .fail: return .bad
        case .pending: return .pending
        case .none: return .muted
        default: return nil
        }
    }

    /// The hub sends the review state as the TUI's emoji.
    static func reviewTone(_ r: String) -> Tone? {
        switch r {
        case "✅": return .good
        case "❌", "‼️": return .bad
        case "❗": return .warn
        case "🟡": return .pending
        default: return nil
        }
    }
}

/// An agent run on a row: "fix ● 5m", the TUI's run tag.
public struct RunTag: Equatable, Sendable {
    public let task: String
    public let status: String
    public let tone: Tone
    public let at: Date

    /// Shown while the run is live, for a day after it succeeded, and for
    /// a week after it failed or left work behind (until a newer run).
    public init?(_ r: Ghhud_V1_Run, now: Date = Date()) {
        let end = r.hasFinishedAt ? r.finishedAt.date : r.startedAt.date
        let age = now.timeIntervalSince(end)
        switch r.status {
        case "running", "blocked": break
        case "failed", "left-work": if age >= 7 * 86400 { return nil }
        default: if age >= 86400 { return nil }
        }
        task = r.task
        status = r.status
        at = end
        tone = Self.tone(r.status)
    }

    /// The status in words, as the TUI says it.
    public var words: String { Self.words(status) }

    public static func words(_ status: String) -> String {
        switch status {
        case "running": return "running"
        case "blocked": return "blocked, needs input"
        case "ok": return "succeeded"
        case "failed": return "failed"
        case "left-work": return "left work behind"
        case "superseded": return "superseded"
        default: return "outcome unknown"
        }
    }

    /// "fix ● 5m".
    public func text(now: Date = Date()) -> String {
        "\(task) \(Self.glyph(status)) \(ItemList.age(at, now: now))"
    }

    static func glyph(_ status: String) -> String {
        switch status {
        case "running": return "●"
        case "blocked": return "◆"
        case "ok": return "✓"
        case "failed": return "✗"
        case "left-work": return "!"
        case "superseded": return "⊘"
        default: return "?"
        }
    }
}

/// What the agents do with an item next: "▸review", "▸merge", "▸you: …".
public struct StageTag: Equatable, Sendable {
    public let text: String
    public let tone: Tone
    /// The stage in words, for its help bubble.
    public var help: String { ItemExplain.stageWords(stage) }
    private let stage: Ghhud_V1_Stage

    public init?(_ st: Ghhud_V1_Stage) {
        stage = st
        switch st.kind {
        case "next":
            text = "▸" + st.task
            tone = .muted
        case "wait":
            let why = st.reason.isEmpty || st.reason == "cooldown" ? "wait" : st.reason
            text = "▸\(st.task) \(why)"
            tone = .muted
        case "you":
            text = "▸you: \(st.task) \(st.reason)".trimmingCharacters(in: .whitespaces)
            tone = .warn
        case "merge":
            text = st.reason.isEmpty ? "▸merge" : "▸merge \(st.reason)"
            tone = .good
        default:
            return nil
        }
    }
}

/// The run the run commands act on.
public struct RunRef: Equatable, Sendable {
    public let id: String
    public let task: String
    /// Running or blocked: there is a pane to watch.
    public let live: Bool
    /// Finished: its outcome can be inspected again.
    public let finished: Bool
    /// It has an opencode session to open.
    public let hasTranscript: Bool

    public init(_ r: Ghhud_V1_Run) {
        id = r.id
        task = r.task
        live = r.status == "running" || r.status == "blocked"
        finished = r.hasFinishedAt
        hasTranscript = !r.sessionID.isEmpty
    }
}

public enum ItemList {
    /// The rows a filter and a search show, in the hub's order (most
    /// pressing first). The search's text matches repo, title and ref,
    /// ignoring case, like the TUI's /; its column terms (`kind:issue`) and
    /// the kept filters narrow it further.
    public static func rows(_ s: Ghhud_V1_Snapshot, filter: ItemFilter, query: String = "",
                            kept: [ColumnFilter] = [], now: Date = Date()) -> [ItemRow] {
        let parsed = TableQuery.parse(query, columns: ItemRow.filterColumns)
        let q = parsed.text.trimmingCharacters(in: .whitespaces).lowercased()
        let filters = kept + parsed.filters
        let runs = latestRuns(s)
        return s.result.items
            .filter { filter.matches($0) }
            .filter { it in
                q.isEmpty || "\(it.repo) \(it.title) \(it.ref)".lowercased().contains(q)
            }
            .map { it in
                ItemRow(it, me: s.result.user, run: runs[it.ref], stage: s.stages[it.url], now: now)
            }
            .filter { $0.passes(filters) }
    }

    /// Each ref's newest run (the hub sends runs newest first).
    public static func latestRuns(_ s: Ghhud_V1_Snapshot) -> [String: Ghhud_V1_Run] {
        var out: [String: Ghhud_V1_Run] = [:]
        for r in s.runs where out[r.ref] == nil {
            out[r.ref] = r
        }
        return out
    }

    /// Why commands are off, or nil when they work: the hub has no
    /// dispatcher, or another gh-hud owns dispatch.
    public static func commandsOff(_ s: Ghhud_V1_Snapshot) -> String? {
        if !s.dispatch { return "Dispatch is off on the hub" }
        if !s.follower.isEmpty { return "Read-only: gh-hud pid \(s.follower) owns dispatch" }
        return nil
    }

    /// How many items each filter shows (before searching).
    public static func counts(_ s: Ghhud_V1_Snapshot) -> [ItemFilter: Int] {
        var out: [ItemFilter: Int] = [:]
        for f in ItemFilter.allCases {
            out[f] = s.result.items.filter { f.matches($0) }.count
        }
        return out
    }

    /// "now", "5m", "3h", "2d", "1w", "4mo": the TUI's age column.
    public static func age(_ d: Date, now: Date = Date()) -> String {
        let mins = max(0, Int(now.timeIntervalSince(d) / 60))
        switch mins {
        case ..<1: return "now"
        case ..<60: return "\(mins)m"
        case ..<1440: return "\(mins / 60)h"
        case ..<10080: return "\(mins / 1440)d"
        case ..<43200: return "\(mins / 10080)w"
        default: return "\(mins / 43200)mo"
        }
    }
}

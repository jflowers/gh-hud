import Foundation

// Why an item's agent tasks are or aren't called for, as the hub explains
// it (ExplainItem), and what agents are doing about it now, from the
// snapshot. The item detail pane and the Start dialog show these; pure, so
// the checks cover them.

/// One condition a rule set checks, and whether the item meets it.
public struct RuleLine: Identifiable, Equatable, Sendable {
    public var id: String { text }
    public let text: String
    public let met: Bool
    /// What the item has, e.g. "last: wayne"; may be empty.
    public let detail: String

    public init(text: String, met: Bool, detail: String = "") {
        self.text = text
        self.met = met
        self.detail = detail
    }

    init(_ r: Ghhud_V1_Rule) {
        self.init(text: r.text, met: r.met, detail: r.detail)
    }
}

/// One task's rules for an item.
public struct TaskExplain: Identifiable, Equatable, Sendable {
    public var id: String { task }
    public let task: String
    /// The item's state calls for the task: every rule is met. A start by
    /// hand runs it either way.
    public let meets: Bool
    public let rules: [RuleLine]
    /// What auto-dispatch checks on top of the rules.
    public let auto: [RuleLine]
    public let cmd: String
    /// Where a start would run now; noTarget says why nowhere.
    public let target: String
    public let noTarget: String

    public init(task: String, meets: Bool, rules: [RuleLine] = [], auto: [RuleLine] = [],
                cmd: String = "", target: String = "", noTarget: String = "") {
        self.task = task
        self.meets = meets
        self.rules = rules
        self.auto = auto
        self.cmd = cmd
        self.target = target
        self.noTarget = noTarget
    }

    init(_ t: Ghhud_V1_TaskRules) {
        self.init(task: t.task, meets: t.meets, rules: t.rules.map(RuleLine.init), auto: t.auto.map(RuleLine.init),
                  cmd: t.cmd, target: t.target, noTarget: t.noTarget)
    }

    /// From an older hub's ItemChoices: no rules, only whether the item's
    /// state calls for the task.
    init(choice c: Ghhud_V1_MenuChoice) {
        self.init(task: c.task, meets: c.suggested, cmd: c.cmd, target: c.target)
    }

    public var unmet: [RuleLine] { rules.filter { !$0.met } }

    /// Auto-dispatch would take it: the rules and the auto rules all hold.
    /// The stage says whether it waits (cooldown, a failed run, ...).
    public var autoWants: Bool { meets && auto.allSatisfy(\.met) }

    /// The unmet rules in a line: "Its author acted last (last: wayne)".
    public var missing: String {
        unmet.map { $0.detail.isEmpty ? $0.text : "\($0.text) (\($0.detail))" }.joined(separator: "; ")
    }

    /// Where a start would run, in words.
    public var whereWords: String {
        if !target.isEmpty { return "Runs on \(target)" }
        if noTarget.isEmpty { return "" }
        return "Nowhere free now (\(noTarget)); the hub keeps trying for an hour"
    }
}

/// One comment command's rules for an item: its scope, the PR's head when
/// the comment names it, and its suggestion rule.
public struct CommentExplain: Identifiable, Equatable, Sendable {
    public var id: String { name }
    public let name: String
    /// The comment as it would post.
    public let text: String
    /// Every rule holds: the item's state calls for it.
    public let suggested: Bool
    public let rules: [RuleLine]

    public init(name: String, text: String, suggested: Bool, rules: [RuleLine] = []) {
        self.name = name
        self.text = text
        self.suggested = suggested
        self.rules = rules
    }

    init(_ c: Ghhud_V1_CommentRules) {
        self.init(name: c.name, text: c.text, suggested: c.suggested, rules: c.rules.map(RuleLine.init))
    }

    public var unmet: [RuleLine] { rules.filter { !$0.met } }

    /// Why it's suggested (its rule's detail), or what it misses, in a line.
    public var words: String {
        if suggested { return rules.last.map { $0.detail.isEmpty ? $0.text : $0.detail } ?? "" }
        return unmet.map { $0.detail.isEmpty ? $0.text : "\($0.text) (\($0.detail))" }.joined(separator: "; ")
    }
}

/// An item, explained task by task.
public struct ItemExplain: Equatable, Sendable {
    public let item: Ghhud_V1_Item
    public let tasks: [TaskExplain]
    public let stage: Ghhud_V1_Stage
    /// What stops any start: the human-gate label, a live agent on it.
    public let blockers: [String]
    /// The comment commands for the item's kind, by name (empty from a hub
    /// older than this list).
    public let comments: [CommentExplain]
    /// From a hub too old to explain: tasks carry no rules.
    public let fromOldHub: Bool

    public init(_ r: Ghhud_V1_ExplainItemResponse) {
        item = r.item
        tasks = r.tasks.map(TaskExplain.init)
        stage = r.stage
        blockers = r.blockers
        comments = r.comments.map(CommentExplain.init)
        fromOldHub = false
    }

    /// An older hub's ItemChoices, shaped the same: every task that fits
    /// the item's kind, those its state calls for marked as meeting the
    /// rules.
    public init(oldHub r: Ghhud_V1_ItemChoicesResponse) {
        item = r.item
        let offered = r.choices.map(TaskExplain.init(choice:))
        var tasks: [TaskExplain] = []
        for t in Self.kindTasks(r.item) {
            tasks.append(offered.first { $0.task == t } ?? TaskExplain(task: t, meets: false, noTarget: r.why))
        }
        self.tasks = tasks
        stage = Ghhud_V1_Stage()
        blockers = []
        comments = []
        fromOldHub = true
    }

    public init(item: Ghhud_V1_Item, tasks: [TaskExplain], stage: Ghhud_V1_Stage = .init(), blockers: [String] = [],
                comments: [CommentExplain] = []) {
        self.item = item
        self.tasks = tasks
        self.stage = stage
        self.blockers = blockers
        self.comments = comments
        fromOldHub = false
    }

    /// The tasks that fit an item's kind, in the hub's order.
    public static func kindTasks(_ it: Ghhud_V1_Item) -> [String] {
        it.kind == .issue ? ["issue"] : ["rebase", "ci", "feedback", "review"]
    }

    public func task(_ name: String) -> TaskExplain? { tasks.first { $0.task == name } }

    /// A task's verdict beside its name in the detail pane. A task the
    /// state doesn't call for isn't missing anything the PR needs, so it
    /// doesn't say "missing". One that meets its rules goes by the stage
    /// too: the auto rules can all hold while the pipeline has stopped the
    /// task (ran, nothing changed; its round limit) or waits on another
    /// step, and "auto-dispatch would take it" beside "auto-dispatch
    /// stopped it" can't both be true.
    public func verdict(_ t: TaskExplain) -> String {
        if fromOldHub { return t.meets ? "its state calls for it" : "its state doesn't call for it" }
        if !t.meets { return "isn't called for:" }
        let blocked = t.auto.filter { !$0.met }
        if !blocked.isEmpty { return "meets its rules; auto-dispatch won't: " + blocked.map(\.text).joined(separator: ", ") }
        let why = stage.reason.isEmpty ? "" : ": \(stage.reason)"
        if stage.task == t.task {
            switch stage.kind {
            case "running": return "meets its rules; an agent is running it"
            case "next": return "meets its rules; auto-dispatch starts it when a checkout is free"
            case "wait": return "meets its rules; auto-dispatch waits\(why)"
            case "you": return "meets its rules; auto-dispatch stopped it, it waits on you\(why)"
            default: break
            }
        } else if !stage.task.isEmpty, ["running", "next", "wait", "you"].contains(stage.kind) {
            return "meets its rules; auto-dispatch is on \(stage.task) first"
        } else if stage.kind == "you" {
            return "meets its rules; auto-dispatch won't: it waits on you\(why)"
        }
        return "meets its rules; auto-dispatch would take it"
    }

    /// Where the item stands in the auto pipeline, in words; "" when
    /// nothing automated applies.
    public var stageWords: String { Self.stageWords(stage) }

    public static func stageWords(_ st: Ghhud_V1_Stage) -> String {
        let why = st.reason.isEmpty ? "" : ": \(st.reason)"
        switch st.kind {
        case "running": return "An agent is running \(st.task)"
        case "next": return "Auto-dispatch starts \(st.task) when a checkout is free"
        case "wait": return "Auto-dispatch waits to run \(st.task)\(why)"
        case "you": return st.task.isEmpty ? "Waits on you\(why)" : "Auto-dispatch stopped \(st.task); it waits on you\(why)"
        case "merge": return "Merging\(why)"
        default: return ""
        }
    }

    /// The PR's state in short phrases, for the detail pane.
    public var condition: [String] { Self.condition(item) }

    public static func condition(_ it: Ghhud_V1_Item, now: Date = Date()) -> [String] {
        guard it.kind == .pr else { return [] }
        var out: [String] = []
        if it.draft { out.append("draft") }
        out.append(StatusHelp.ci(it.ci))
        let review = StatusHelp.review(it.review)
        if !review.isEmpty { out.append(review) }
        out.append(it.merge == "⚠️" ? "merge conflict" : it.merge == "?" ? "merge state unknown" : "merges cleanly")
        if it.threads > 0 { out.append("\(it.threads) open threads") }
        if it.botThreadsOpen > 0 { out.append("\(it.botThreadsOpen) open bot threads") }
        if !it.lastActor.isEmpty { out.append("last to act: \(it.lastActor)") }
        if it.hasUpdatedAt { out.append("updated \(ItemList.age(it.updatedAt.date, now: now)) ago") }
        return out
    }
}

/// What agents are doing about an item now, from the snapshot: its live
/// runs, and its entries in your queue.
public struct ItemActivity: Equatable, Sendable {
    public struct Live: Equatable, Sendable {
        public let task: String
        public let status: String
        /// Auto-dispatch started it; otherwise someone did by hand.
        public let auto: Bool
        public let target: String
        public let started: Date
    }

    public struct Queued: Equatable, Sendable {
        public let task: String
        /// 1 is first.
        public let position: Int
        /// A start by hand the hub keeps trying until expires; otherwise
        /// you added it to the queue.
        public let expires: Date?
        public let lastError: String
    }

    public let live: [Live]
    public let queued: [Queued]

    public var isEmpty: Bool { live.isEmpty && queued.isEmpty }

    public static func of(_ s: Ghhud_V1_Snapshot, ref: String) -> ItemActivity {
        let live = s.runs
            .filter { $0.ref == ref && ($0.status == "running" || $0.status == "blocked") }
            .map { r in
                Live(task: r.task, status: r.status, auto: r.auto,
                     target: r.machine.isEmpty ? r.workspace : "\(r.machine):\(r.workspace)",
                     started: r.startedAt.date)
            }
        var queued: [Queued] = []
        for (i, e) in s.queue.enumerated() where e.ref == ref {
            queued.append(Queued(task: e.task, position: i + 1, expires: e.hasExpires ? e.expires.date : nil,
                                 lastError: e.lastError))
        }
        return ItemActivity(live: live, queued: queued)
    }
}

/// What the status icons mean, for their help bubbles.
public enum StatusHelp {
    public static func ci(_ s: Ghhud_V1_CIState) -> String {
        switch s {
        case .ok: return "CI: every check passed"
        case .fail: return "CI: a check failed"
        case .pending: return "CI: checks are still running"
        case .none: return "CI: no checks ran"
        default: return "CI: unknown"
        }
    }

    /// The hub sends the review state as the TUI's emoji.
    public static func review(_ r: String) -> String {
        switch r {
        case "✅": return "Review: every reviewer approved"
        case "❌": return "Review: every reviewer asked for changes"
        case "‼️": return "Review: you asked for changes, but someone else approved"
        case "❗": return "Review: you asked for changes, and no one else has reviewed"
        case "🟡": return "Review: reviewers disagree (some approved, some asked for changes)"
        default: return ""
        }
    }
}

import Foundation

// The Plan pane, worked out from a hub snapshot: the TUI's tab p. What
// agents work on next in start order (your queue, then the auto steps
// due), what's running, waiting, stopped and merging; above them the open
// cases and the enrolled epics. Pure functions, so the checks cover them.

/// One row of the plan.
public struct PlanItem: Identifiable, Equatable, Sendable {
    public let id: String // task and ref, unique in a plan
    public let group: String // "your queue", "auto, next", "running"…
    /// Start order (1 first) for rows the next pass tries to start.
    public let position: Int?
    public let task: String
    public let ref: String
    public let title: String
    public let url: URL?
    public let status: String
    public let tone: Tone
    /// Waiting, merging or missing: drawn dimmed.
    public let quiet: Bool
    /// Your queue's place (1 first); nil for an auto row.
    public let queued: Int?
    /// Queued, but not in the latest refresh.
    public let missing: Bool
    /// The epic a piece comes from.
    public let epic: String
    /// A piece held by a gate only you can clear.
    public let gated: Bool
    /// An auto step due to start: you can skip it.
    public let autoNext: Bool
    /// An auto step you skipped: you can resume it.
    public let skipped: Bool
    public let item: Ghhud_V1_Item

    init(_ r: Ghhud_V1_PlanRow, position: Int?) {
        let it = r.item
        item = it
        task = r.task
        ref = it.num > 0 ? "\(it.repo)#\(it.num)" : it.url
        id = r.task + "|" + ref
        group = Self.group(r)
        self.position = position
        title = it.title
        url = URL(string: it.url).flatMap { $0.scheme == nil ? nil : $0 } ?? Links.forRef(ref)
        (status, tone) = Self.status(r)
        quiet = r.stage.kind == "wait" || r.stage.kind == "merge" || r.missing
        queued = r.queued > 0 ? Int(r.queued) : nil
        missing = r.missing
        epic = r.epic
        gated = !r.epic.isEmpty && r.stage.reason.hasPrefix("gate: ")
        autoNext = r.queued == 0 && r.epic.isEmpty && r.stage.kind == "next"
        skipped = r.queued == 0 && r.stage.kind == "you" && r.stage.reason == Self.skippedReason
    }

    /// The stage reason of an auto step you skipped (dispatch.SkippedReason).
    public static let skippedReason = "skipped by you"

    /// Whether the next pass tries to start it.
    static func starts(_ r: Ghhud_V1_PlanRow) -> Bool {
        r.queued > 0 ? !r.missing && r.stage.kind != "running" : r.stage.kind == "next"
    }

    static func group(_ r: Ghhud_V1_PlanRow) -> String {
        if r.queued > 0 { return "Your queue" }
        switch r.stage.kind {
        case "next": return "Auto, next"
        case "running": return "Running"
        case "wait": return "Waiting"
        case "you": return "Needs you"
        case "merge": return "Merging"
        default: return "Other"
        }
    }

    static func status(_ r: Ghhud_V1_PlanRow) -> (String, Tone) {
        let kind = r.stage.kind
        if r.queued > 0 {
            if r.missing || kind == "running" { return (r.note, .muted) }
            if r.note == "next free slot" || r.note == "starting" { return (r.note, .good) }
            return (r.note, .bad)
        }
        if !r.epic.isEmpty, kind == "next" { return ("next free slot · epic \(r.epic)", .good) }
        if !r.epic.isEmpty, kind == "running" { return ("running · epic \(r.epic)", .pending) }
        switch kind {
        case "next": return ("next free slot", .good)
        case "running": return ("running", .pending)
        case "wait": return (r.stage.reason, .muted)
        case "you": return (r.stage.reason, .warn)
        case "merge": return (r.stage.reason.isEmpty ? "auto-merge on" : r.stage.reason, .good)
        default: return ("", .muted)
        }
    }
}

/// A group of plan rows under a heading.
public struct PlanGroup: Identifiable, Equatable, Sendable {
    public var id: String { title }
    public let title: String
    public let rows: [PlanItem]
}

/// A check failing on several of your PRs, or a PR's review threads
/// waiting on you, and what the supervisor does about it.
public struct CaseRow: Identifiable, Equatable, Sendable {
    /// A drafted reply to a review thread: what Approve posts, as you.
    public struct Reply: Equatable, Sendable {
        public let place: String // "index/cache.go:42"
        public let author: String
        public let quote: String // the comment it answers, on one line
        public let body: String

        public init(place: String, author: String, quote: String, body: String) {
            self.place = place
            self.author = author
            self.quote = quote
            self.body = body
        }
    }

    public let id: String
    public let title: String // "acme/r lint", "acme/r#12 review threads"
    public let scope: String // "2 PRs, main too"; "" for review threads
    public let status: String
    public let tone: Tone
    /// The proposal's summary, on one line.
    public let summary: String
    /// Set when a proposal waits for you.
    public let proposal: String?
    /// The drafted replies a review_reply proposal posts.
    public let replies: [Reply]
    public var isReview: Bool { id.hasPrefix("review_reply|") }
    /// Why it stands as it does, on one line: an escalation's summary, or
    /// how the supervisor's last answer ended when the case is left to you.
    public let why: String
    /// What an escalation suggests you do, in prose.
    public let options: [String]
    /// The steps its decision can run for you (#322).
    public let actions: [Action]
    /// The PRs it's about, or the fix it was linked to.
    public let prs: [PR]
    /// Left to you with nothing prepared: no proposal, action or release.
    public let bare: Bool
    /// The status beside the title: short when `why` says the rest.
    public let headline: String

    /// A step a decision carries: what its button says, and its place in
    /// the decision, which is what the hub runs it by.
    public struct Action: Equatable, Sendable {
        public let caseID: String
        public let index: Int32
        public let label: String
        /// The comment it posts as you, exactly; "" for other kinds.
        public let comment: String
        /// The PRs it touches: "#2536, #2537".
        public let scope: String
        /// It waits out an undo window before it runs.
        public let undoable: Bool
    }

    public struct PR: Equatable, Sendable {
        public let repo: String
        public let num: Int64
        public var ref: String { "\(repo)#\(num)" }
        public var url: URL? { Links.pull(repo, num) }
    }

    /// PRs a double-click opens at once; with more, it opens the repo's
    /// list of them.
    static let openAtOnce = 5

    /// What opening the case shows on GitHub.
    public var urls: [URL] {
        if let release { return [URL(string: "https://github.com/\(release.repo)/releases")].compactMap(\.self) }
        if prs.count > Self.openAtOnce {
            return [URL(string: "https://github.com/\(prs[0].repo)/pulls")].compactMap(\.self)
        }
        return prs.compactMap(\.url)
    }

    /// A release_due case (#550): the repo, the tag its answer would cut,
    /// and what the supervisor said.
    public let release: Release?

    public struct Release: Equatable, Sendable {
        public let repo: String
        public let tag: String // "" until the supervisor answers
        public let why: String
        /// The issues a "wrap up first" answer names (#558): Wrap Up First…
        /// opens an epic of them that ends in the release.
        public let wrapUp: [Int64]
        /// A wrap-up epic is being opened for the repo (#630), so Wrap Up
        /// First… stays off until a snapshot without the repo arrives.
        public let wrapping: Bool

        public init(repo: String, tag: String, why: String, wrapUp: [Int64] = [], wrapping: Bool = false) {
            self.repo = repo
            self.tag = tag
            self.why = why
            self.wrapUp = wrapUp
            self.wrapping = wrapping
        }
    }

    /// `wrappingUp` is the snapshot's wrapping_up_repos: the repos a
    /// wrap-up epic is being opened for, whose Wrap Up First… waits.
    public init(_ c: Ghhud_V1_Case, wrappingUp: Set<String> = []) {
        id = c.id
        let review = c.kind == "review_reply"
        let fullsend = c.kind == "fullsend_pr"
        let due = c.kind == "release_due"
        title = review ? "\(c.repo)#\(c.pr) review threads"
            : fullsend ? "\(c.repo)#\(c.pr) \(c.check)"
            : due ? "\(c.repo): a release is due" : "\(c.repo) \(c.check)"
        scope = due ? "since \(c.check)" : review || fullsend ? "" : "\(c.facts.prs.count) PR\(c.facts.prs.count == 1 ? "" : "s")" + (c.facts.onBase ? ", main too" : "")
        if due {
            let cut = c.hasDecision ? c.decision.actions.first { $0.kind == .release } : nil
            let wrap = c.hasDecision ? c.decision.actions.first { $0.kind == .wrapUp } : nil
            release = Release(repo: c.repo, tag: cut?.tag ?? "",
                              why: c.hasDecision ? c.decision.summary.split(whereSeparator: \.isWhitespace).joined(separator: " ") : "",
                              wrapUp: wrap?.prNumbers ?? [],
                              wrapping: wrappingUp.contains(c.repo))
        } else {
            release = nil
        }
        let waiting = c.hasProposal && !c.proposal.id.isEmpty
            && (c.proposal.status.isEmpty || c.proposal.status == "pending")
        if waiting {
            (status, tone) = ((review ? "supervisor drafted " : "supervisor proposes ") + Self.reason(c.proposal.decision), .warn)
        } else if due && c.hasDecision {
            (status, tone) = (c.decision.summary.hasPrefix("Wrap up") ? "wrap up first" : "release \(release?.tag ?? "")", .warn)
        } else if due && !c.supervising {
            (status, tone) = ("release due", .warn)
        } else if c.hasDecision {
            (status, tone) = (Self.reason(c.decision) + (c.decision.by.isEmpty ? "" : " (\(c.decision.by))"), .muted)
        } else if c.supervising {
            (status, tone) = (review ? "supervisor drafting replies…" : "supervisor looking…", .pending)
        } else {
            (status, tone) = ("needs you", .warn)
        }
        let escalated = !waiting && !due && c.hasDecision && c.decision.kind == "escalate"
        why = escalated ? Self.oneLine(c.decision.summary) : waiting || c.hasDecision || c.supervising ? "" : Self.oneLine(c.note)
        headline = escalated && !why.isEmpty ? "escalated" + (c.decision.by.isEmpty ? "" : " (\(c.decision.by))") : status
        options = escalated ? c.decision.options.map(Self.oneLine) : []
        actions = waiting || !c.hasDecision ? [] : c.decision.actions.enumerated().compactMap { i, a in
            switch a.kind {
            case .rerunWorkflow, .rerunCheck, .reinspect, .postComment, .noopPush, .dispatch:
                return Action(caseID: c.id, index: Int32(i), label: a.label,
                              comment: a.kind == .postComment ? a.comment : "",
                              scope: a.prNumbers.map { "#\($0)" }.joined(separator: ", "),
                              undoable: a.kind == .noopPush || a.kind == .dispatch)
            default: // a release has its own buttons; a newer hub's kind has none here
                return nil
            }
        }
        let decision = waiting ? c.proposal.decision : c.decision
        var nums = c.pr > 0 ? [c.pr] : c.facts.prs
        if decision.fixPr > 0, !nums.contains(decision.fixPr) { nums.insert(decision.fixPr, at: 0) }
        prs = due ? [] : nums.map { PR(repo: c.repo, num: $0) }
        bare = !waiting && !due && !c.supervising && actions.isEmpty && (!c.hasDecision || escalated)
        summary = waiting ? c.proposal.decision.summary.split(whereSeparator: \.isWhitespace).joined(separator: " ") : ""
        proposal = waiting ? c.proposal.id : nil
        replies = waiting ? c.proposal.decision.replies.map { r in
            Reply(place: r.line > 0 ? "\(r.path):\(r.line)" : r.path, author: r.author,
                  quote: r.quote.split(whereSeparator: \.isWhitespace).joined(separator: " "), body: r.body)
        } : []
    }

    private static func oneLine(_ s: String) -> String {
        s.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    }

    static func reason(_ d: Ghhud_V1_Decision) -> String {
        if d.kind == "answer" {
            var r = d.replies.count == 1 ? "1 reply" : "\(d.replies.count) replies"
            if d.replies.first?.resolve == true { r += ", resolving their threads" }
            if !d.command.isEmpty { r += ", then /fs-fix for the rest" }
            return r
        }
        if d.kind == "link_fix" { return "fix in #\(d.fixPr)" }
        if d.kind == "command" { return "posting \(d.command.split(whereSeparator: \.isWhitespace).joined(separator: " ")) as you" }
        return "escalated: " + d.summary.split(whereSeparator: \.isWhitespace).joined(separator: " ")
    }
}

/// An enrolled epic: where its plan stands, and its pieces still to do.
public struct EpicRow: Identifiable, Equatable, Sendable {
    public struct Piece: Identifiable, Equatable, Sendable {
        /// Unique in the plan: an issue can be a piece of two epics, and
        /// have a row of its own.
        public var id: String { "piece|\(epic)|\(ref)" }
        public let epic: String
        public let ref: String // owner/repo#N
        /// The PR that closes it, when one is open.
        public let pr: URL?
        public let short: String // "#N", or shorter for the epic's owner
        public let title: String
        public let state: String
        public let note: String
        /// Ready, in progress or running: drawn bright.
        public let active: Bool
        /// Held by a gate only you can clear (on an approved epic).
        public let clearable: Bool
        /// A wrap-up epic's release piece, ready to cut (#558): the tag Cut
        /// Release… opens with.
        public var cut: String?
    }

    public var id: String { ref }
    public let ref: String
    public let title: String
    public let url: URL?
    public let status: String
    public let tone: Tone
    /// The plan to approve, when one waits for you.
    public let planToApprove: String?
    /// Set when the epic's run budget is spent: approving the plan again
    /// grants this many more runs.
    public let budgetToGrant: Int?
    /// What that plan changed since you last approved one, a line each:
    /// set only when it waits for you again.
    public let changes: [String]
    /// The plan whose pieces are all finished, when the epic can be
    /// finished (gh-hud#22), and the comment finishing it posts as you.
    public let planToFinish: String?
    /// A change the supervisor proposes to the plan, waiting for you:
    /// approving makes it on GitHub, as you.
    public struct Replan: Identifiable, Equatable, Sendable {
        public let id: String
        public let what: String // "drop #12 (close it as not planned)"
        public let why: String

        public init(id: String, what: String, why: String) {
            self.id = id
            self.what = what
            self.why = why
        }
    }
    public let replans: [Replan]
    public let summary: String
    /// A wrap-up epic's repo (#558), for its release piece's Cut Release….
    public let releaseRepo: String?
    /// Pieces still to do, running and ready first.
    public let open: [Piece]
    public let done: Int
    public let total: Int

    public init(_ e: Ghhud_V1_Epic) {
        ref = e.ref
        title = e.title
        releaseRepo = e.hasRelease ? e.release.repo : nil
        url = URL(string: e.url) ?? Links.forRef(e.ref)
        let nodes = e.hasPlan ? e.plan.nodes : []
        total = nodes.count
        done = nodes.filter { $0.state == "done" }.count
        func count(_ s: String) -> Int { nodes.filter { $0.state == s }.count }
        var counts = "\(done)/\(total) done, "
        if count("running") > 0 { counts += "\(count("running")) running, " }
        counts += "\(count("ready")) ready, \(count("in_progress")) in progress"
        switch e.state {
        case "reading":
            (status, tone) = ("reading the plan…", .pending)
        case "error":
            (status, tone) = ("can't read it: \(e.error)", .bad)
        case "closed":
            (status, tone) = (e.closedNote + (e.hasPlan ? " · " + counts : ""), .muted)
        default:
            if !e.hasPlan {
                (status, tone) = ("no plan yet", .muted)
            } else if e.plan.stale {
                (status, tone) = ("the epic changed: reread it · " + counts, .warn)
            } else if e.state == "planned" {
                (status, tone) = ("plan waits for you · " + counts, .warn)
            } else if e.hasComplete {
                (status, tone) = ("every piece finished · " + counts, .warn)
            } else if !e.held.isEmpty {
                (status, tone) = ("held by the \(e.held) label · " + counts, .warn)
            } else if Self.budgetSpent(e) {
                (status, tone) = ("run budget spent (\(e.runs)/\(e.runBudget) runs) · " + counts, .warn)
            } else {
                (status, tone) = ("approved · " + counts + (e.runBudget > 0 ? " · \(e.runs)/\(e.runBudget) runs" : ""), .good)
            }
        }
        let spent = Self.budgetSpent(e) && e.hasPlan && !e.plan.stale && !e.plan.id.isEmpty
        budgetToGrant = spent ? Int(e.runBudget) : nil
        planToApprove = (e.state == "planned" || spent) && e.hasPlan && !e.plan.stale && !e.plan.id.isEmpty ? e.plan.id : nil
        changes = planToApprove == nil ? [] : e.changes
        planToFinish = e.state == "approved" && e.hasComplete && e.hasPlan && !e.plan.stale && !e.summary.isEmpty ? e.plan.id : nil
        summary = planToFinish == nil ? "" : e.summary
        let epicRepo = e.ref.split(separator: "#", maxSplits: 1).first.map(String.init) ?? e.ref
        replans = e.replans.filter { $0.status == "pending" }.map { r in
            let what = r.kind == "drop"
                ? "drop \(Self.short(epicRepo, r.piece)) (close it as not planned)"
                : "new piece \u{201C}\(r.title)\u{201D}, from \(Self.short(epicRepo, r.piece))"
            return Replan(id: r.id, what: what, why: r.why)
        }
        let repo = e.ref.split(separator: "#", maxSplits: 1).first.map(String.init) ?? e.ref
        let rank = ["running": 0, "ready": 1, "in_progress": 2, "gated": 3, "blocked": 4, "waiting": 5, "unknown": 6]
        let approved = e.state == "approved"
        let rel = e.hasRelease && !e.release.released ? e.release : nil
        open = nodes.enumerated()
            .filter { $0.element.state != "done" && $0.element.state != "dropped" }
            .sorted { (rank[$0.element.state] ?? 7, $0.offset) < (rank[$1.element.state] ?? 7, $1.offset) }
            .map { _, n in
                Piece(epic: e.ref, ref: n.ref, pr: Links.pull(String(n.ref.prefix { $0 != "#" }), n.pr),
                      short: Self.short(repo, n.ref), title: n.title, state: n.state,
                      note: [n.note, n.area.isEmpty ? "" : "[" + n.area.joined(separator: ", ") + "]"].filter { !$0.isEmpty }.joined(separator: "  "),
                      active: ["ready", "in_progress", "running"].contains(n.state),
                      clearable: approved && n.state == "gated" && !n.gate.isEmpty && !n.cleared,
                      cut: approved && n.state == "ready" && rel?.piece == n.ref ? rel?.tag : nil)
            }
    }

    /// A piece's ref, shortened within the epic's repo and owner.
    static func short(_ epicRepo: String, _ ref: String) -> String {
        if ref.hasPrefix(epicRepo + "#") { return String(ref.dropFirst(epicRepo.count)) }
        let owner = epicRepo.split(separator: "/").first.map(String.init) ?? epicRepo
        if ref.hasPrefix(owner + "/") { return String(ref.dropFirst(owner.count + 1)) }
        return ref
    }

    /// The TUI's piece marks.
    /// The epic's pieces used its run budget: nothing starts until you
    /// approve the plan again.
    static func budgetSpent(_ e: Ghhud_V1_Epic) -> Bool {
        e.state == "approved" && e.runBudget > 0 && e.runs >= e.runBudget
    }

    public static func mark(_ state: String) -> String {
        switch state {
        case "done": return "✓"
        case "dropped": return "✗"
        case "in_progress": return "▸"
        case "running": return "▶"
        case "ready": return "●"
        case "waiting": return "◌"
        case "gated": return "⏸"
        case "blocked": return "!"
        default: return "?"
        }
    }

    /// What a piece mark means, for its tooltip.
    public static func markHelp(_ state: String) -> String {
        switch state {
        case "done": return "Done: closed as completed, or merged"
        case "dropped": return "Dropped: closed without being completed"
        case "in_progress": return "In progress: an open PR closes it"
        case "running": return "Running: an agent is on it, no PR yet"
        case "ready": return "Ready: nothing it waits on is left; the next pass can start it"
        case "waiting": return "Waiting: it waits on another piece"
        case "gated": return "Gated: it waits on a condition only you can clear"
        case "blocked": return "Blocked: it waits on a piece that was dropped"
        default: return "Unknown: GitHub didn't answer for it"
        }
    }
}

/// What a selected row of the Plan pane is.
public enum PlanTarget: Equatable, Sendable {
    case item(PlanItem)
    case openCase(CaseRow)
    case epic(EpicRow)
    case piece(EpicRow.Piece)

    /// What a double-click opens on GitHub.
    public var urls: [URL] {
        switch self {
        case .item(let r): return [r.url].compactMap(\.self)
        case .openCase(let c): return c.urls
        case .epic(let e): return [e.url].compactMap(\.self)
        case .piece(let p): return [p.pr ?? Links.forRef(p.ref)].compactMap(\.self)
        }
    }
}

public enum PlanList {
    /// The row with an id, whichever part of the pane it's in.
    public static func target(_ id: String?, in s: Ghhud_V1_Snapshot) -> PlanTarget? {
        guard let id else { return nil }
        if let r = groups(s).flatMap(\.rows).first(where: { $0.id == id }) { return .item(r) }
        if let c = cases(s).first(where: { $0.id == id }) { return .openCase(c) }
        for e in epics(s) {
            if e.id == id { return .epic(e) }
            if let p = e.open.first(where: { $0.id == id }) { return .piece(p) }
        }
        return nil
    }

    /// The item a ref names, for the item commands: the snapshot's own, or
    /// one made of the ref when the dashboard doesn't list it.
    public static func itemRow(ref: String, url: URL?, title: String, in s: Ghhud_V1_Snapshot) -> ItemRow {
        let known = s.result.items.first { $0.num > 0 && "\($0.repo)#\($0.num)" == ref }
            ?? s.plan.map(\.item).first { $0.num > 0 && "\($0.repo)#\($0.num)" == ref }
        var it = known ?? Ghhud_V1_Item()
        if known == nil {
            let parts = ref.split(separator: "#", maxSplits: 1)
            it.repo = parts.first.map(String.init) ?? ""
            it.num = parts.count > 1 ? Int64(parts[1]) ?? 0 : 0
            it.url = (url ?? Links.forRef(ref))?.absoluteString ?? ""
            it.title = title
        }
        return itemRow(it, ref: ref, in: s)
    }

    /// An item with the run its commands act on: the live one if there is
    /// one, else the newest.
    public static func itemRow(_ it: Ghhud_V1_Item, ref: String, in s: Ghhud_V1_Snapshot) -> ItemRow {
        let runs = s.runs.filter { $0.ref == ref }
        let run = runs.first { $0.status == "running" || $0.status == "blocked" } ?? runs.first
        return ItemRow(it, me: s.result.user, run: run, stage: s.stages[it.url])
    }

    /// The plan rows under their headings, in start order; the rows the
    /// next pass tries to start are numbered.
    public static func groups(_ s: Ghhud_V1_Snapshot) -> [PlanGroup] {
        var groups: [PlanGroup] = []
        var pos = 0
        var rows: [PlanItem] = []
        var title = ""
        for r in s.plan {
            let g = PlanItem.group(r)
            if g != title, !rows.isEmpty {
                groups.append(PlanGroup(title: title, rows: rows))
                rows = []
            }
            title = g
            var at: Int?
            if r.queued > 0 || r.stage.kind == "next" {
                pos += 1
                at = pos
            }
            rows.append(PlanItem(r, position: at))
        }
        if !rows.isEmpty { groups.append(PlanGroup(title: title, rows: rows)) }
        return groups
    }

    /// Rows the next pass tries to start: the sidebar's count.
    public static func starting(_ s: Ghhud_V1_Snapshot) -> Int {
        s.plan.filter(PlanItem.starts).count
    }

    /// "4 start next · slots chai 1/2, local 0/1 · read-only".
    public static func summary(_ s: Ghhud_V1_Snapshot) -> String {
        var parts = ["\(starting(s)) start next"]
        if !s.usage.isEmpty {
            parts.append("slots " + s.usage.map { "\($0.name) \(FleetList.slots($0))" }
                .joined(separator: ", "))
        }
        if !s.follower.isEmpty { parts.append("read-only") }
        return parts.joined(separator: " · ")
    }

    /// The snapshot's cases, with wrapping_up_repos decoded into the set
    /// their Wrap Up First… waits on; an older hub never sends the field.
    public static func cases(_ s: Ghhud_V1_Snapshot) -> [CaseRow] {
        let wrappingUp = Set(s.wrappingUpRepos)
        return s.cases.map { CaseRow($0, wrappingUp: wrappingUp) }
    }
    public static func epics(_ s: Ghhud_V1_Snapshot) -> [EpicRow] { s.epics.map(EpicRow.init) }
}

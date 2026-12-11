import GHHudKit
import SwiftUI

// The pane under the items table: for the selected item, what agents are
// doing about it (a live run, a queued or hand start, the auto pipeline's
// next step) and why; or, with none, the PR's state and what each task's
// rules still miss.

/// Loads the hub's explanation of one item.
@MainActor
final class ItemDetailModel: ObservableObject {
    @Published var explain: ItemExplain?
    @Published var error: String?
    @Published var loading = false

    func load(_ conn: HubConnection, ref: String) async {
        loading = true
        defer { loading = false }
        switch await conn.explainItem(ref: ref) {
        case .success(let ex):
            explain = ex
            error = nil
        case .failure(let why):
            error = "\(why)"
        }
    }
}

/// The selected item's detail, in the pane's scroll view.
struct ItemDetail: View {
    let conn: HubConnection
    let row: ItemRow
    @StateObject private var model = ItemDetailModel()

    var body: some View {
        let act = ItemActivity.of(conn.snapshot, ref: row.ref)
        VStack(alignment: .leading, spacing: 10) {
            header
            if let ex = model.explain {
                if !ex.blockers.isEmpty {
                    ForEach(ex.blockers, id: \.self) { b in
                        Label(b, systemImage: "hand.raised.fill").foregroundStyle(.orange)
                    }
                }
                if !act.isEmpty {
                    activity(act, ex)
                } else if ["next", "wait"].contains(ex.stage.kind), let t = ex.task(ex.stage.task) {
                    autoNext(ex, t)
                } else {
                    idle(ex)
                }
                if !ex.comments.isEmpty {
                    CommentRulesSummary(comments: ex.comments)
                }
                if ex.fromOldHub {
                    Text("This hub is too old to say which rules decide each task. Update the hub to see them.")
                        .font(.caption).foregroundStyle(.secondary)
                }
            } else if let err = model.error {
                Label("Can't explain \(row.ref): \(err)", systemImage: "exclamationmark.triangle.fill")
                    .foregroundStyle(.red)
            } else {
                HStack(spacing: 6) {
                    ProgressView().controlSize(.small)
                    Text("Asking the hub about it…").foregroundStyle(.secondary)
                }
            }
        }
        .textSelection(.enabled)
        // Asked again whenever the item, its runs or its queue entries change.
        .task(id: reloadKey(act)) { await model.load(conn, ref: row.id) }
    }

    private func reloadKey(_ act: ItemActivity) -> String {
        let run = row.latestRun.map { "\($0.id)|\($0.live)" } ?? ""
        let queued = act.queued.map { "\($0.task)\($0.position)\($0.lastError)" }.joined(separator: ",")
        return "\(row.id)|\(row.updated?.timeIntervalSince1970 ?? 0)|\(run)|\(queued)|\(row.stage?.text ?? "")"
    }

    private var header: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Text(row.ref).font(.headline)
            Text(row.title).foregroundStyle(.secondary).lineLimit(1)
            Spacer()
            if model.loading && model.explain != nil {
                ProgressView().controlSize(.mini)
            }
        }
    }

    // MARK: an agent is on it

    @ViewBuilder
    private func activity(_ act: ItemActivity, _ ex: ItemExplain) -> some View {
        ForEach(Array(act.live.enumerated()), id: \.offset) { _, r in
            VStack(alignment: .leading, spacing: 4) {
                Label("\(r.task) is \(RunTag.words(r.status)) on \(r.target), started \(ItemList.age(r.started)) ago",
                      systemImage: r.status == "blocked" ? "pause.circle.fill" : "play.circle.fill")
                    .font(.body.weight(.medium))
                    .foregroundStyle(r.status == "blocked" ? .orange : .green)
                if r.auto {
                    Text("Auto-dispatch started it. Its rules, as they stand now:")
                        .font(.callout).foregroundStyle(.secondary)
                    if let t = ex.task(r.task) { RuleList(rules: t.rules + t.auto) }
                } else {
                    Text("Started by hand.").font(.callout).foregroundStyle(.secondary)
                }
            }
        }
        ForEach(Array(act.queued.enumerated()), id: \.offset) { _, q in
            VStack(alignment: .leading, spacing: 4) {
                if let until = q.expires {
                    Label("Starting \(q.task) by hand: the hub keeps trying until \(until.formatted(date: .omitted, time: .shortened))",
                          systemImage: "hourglass")
                        .font(.body.weight(.medium))
                } else {
                    Label("\(q.task) is number \(q.position) in your queue (added by hand)", systemImage: "text.badge.plus")
                        .font(.body.weight(.medium))
                }
                if !q.lastError.isEmpty {
                    Text("Not started yet: \(q.lastError)").font(.callout).foregroundStyle(.orange)
                }
            }
        }
    }

    // MARK: auto-dispatch's next step

    private func autoNext(_ ex: ItemExplain, _ t: TaskExplain) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Label(ex.stageWords, systemImage: "clock")
                .font(.body.weight(.medium))
            Text("It meets \(t.task)'s rules and auto-dispatch's:").font(.callout).foregroundStyle(.secondary)
            RuleList(rules: t.rules + t.auto)
        }
    }

    // MARK: nothing on it

    private func idle(_ ex: ItemExplain) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text("No agent is running or queued on it.").font(.body.weight(.medium))
            if !ex.condition.isEmpty {
                Text(ex.condition.joined(separator: " · ")).font(.callout).foregroundStyle(.secondary)
            }
            if !ex.stageWords.isEmpty {
                Label(ex.stageWords, systemImage: "info.circle").font(.callout)
            }
            ForEach(ex.tasks) { t in
                TaskRulesSummary(task: t, oldHub: ex.fromOldHub)
            }
        }
    }
}

/// One task's verdict in the detail pane: meets its rules (and whether
/// auto-dispatch would take it), or what it misses.
struct TaskRulesSummary: View {
    let task: TaskExplain
    let oldHub: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 6) {
                Image(systemName: task.meets ? "checkmark.circle.fill" : "xmark.circle")
                    .foregroundStyle(task.meets ? .green : .secondary)
                Text(task.task).font(.body.weight(.medium))
                    .foregroundStyle(task.meets ? Color.green : Color.primary)
                Text(verdict).font(.callout).foregroundStyle(.secondary)
            }
            if !task.meets && !oldHub {
                RuleList(rules: task.unmet).padding(.leading, 22)
            }
        }
    }

    private var verdict: String {
        if oldHub { return task.meets ? "its state calls for it" : "its state doesn't call for it" }
        if !task.meets { return "is missing:" }
        let blocked = task.auto.filter { !$0.met }
        if blocked.isEmpty { return "meets its rules; auto-dispatch would take it" }
        return "meets its rules; auto-dispatch won't: " + blocked.map(\.text).joined(separator: ", ")
    }
}

/// The comment commands for the item: which its state calls for and why,
/// and what each of the others misses.
struct CommentRulesSummary: View {
    let comments: [CommentExplain]

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text("Comment commands").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            ForEach(comments) { c in
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: c.suggested ? "text.bubble.fill" : "text.bubble")
                        .foregroundStyle(c.suggested ? .green : .secondary)
                    Text(c.text).font(.body.monospaced())
                        .foregroundStyle(c.suggested ? Color.green : Color.primary)
                    Text(c.suggested ? "suggested: \(c.words)" : c.words).font(.callout).foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// Rules with a check or a cross, and what the item has.
struct RuleList: View {
    let rules: [RuleLine]

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            ForEach(rules) { r in
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: r.met ? "checkmark" : "xmark")
                        .foregroundStyle(r.met ? .green : .red)
                        .imageScale(.small)
                        .frame(width: 12)
                    Text(r.text)
                    if !r.detail.isEmpty {
                        Text(r.detail).foregroundStyle(.secondary)
                    }
                }
                .font(.callout)
            }
        }
    }
}

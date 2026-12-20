import AppKit
import GHHudKit
import SwiftUI

// The History pane: every dispatch and everything else gh-hud did to the
// fleet's checkouts (actions you asked for, upkeep and reindex sweeps that
// changed something or failed), newest first, with the selected row's
// detail below. Double-click opens a dispatch's item on GitHub, or shows a
// checkout's row in Workspaces.

struct HistoryPane: View {
    let conn: HubConnection
    @ObservedObject var ui: DashboardState

    var body: some View {
        let now = Date()
        let rows = TableFilter.rows(HistoryList.rows(conn.snapshot, scope: ui.historyScope, now: now),
                                    query: ui.historyQuery, kept: ui.historyFilters).sorted(using: ui.historySort)
        let picked = rows.first { ui.historySelection == $0.id }
        VSplitView {
            Table(rows, selection: $ui.historySelection, sortOrder: $ui.historySort) {
                TableColumn("", value: \.statusRank) { r in StatusGlyph(tone: r.tone, active: true) }
                    .width(12)
                TableColumn("When", value: \.atKey) { r in
                    Text(r.at.map { ItemList.age($0, now: now) } ?? "").foregroundStyle(.secondary).monospacedDigit()
                        .help(r.at.map { $0.formatted(date: .abbreviated, time: .standard) } ?? "")
                }
                .width(min: 36, ideal: 44, max: 64)
                TableColumn("Kind", value: \.kind) { r in
                    Label(r.kind, systemImage: Self.icon(r.kind)).labelStyle(.titleAndIcon).foregroundStyle(.secondary)
                }
                .width(min: 70, ideal: 90, max: 110)
                TableColumn("What", value: \.what) { r in Text(r.what) }
                    .width(min: 44, ideal: 70, max: 110)
                TableColumn("Target", value: \.target) { r in Text(r.target).lineLimit(1).help(r.event?.dir ?? r.run?.dir ?? "") }
                    .width(min: 120, ideal: 200)
                TableColumn("Where", value: \.machine) { r in Text(r.machine).foregroundStyle(.secondary) }
                    .width(min: 40, ideal: 60, max: 100)
                TableColumn("By", value: \.by) { r in Text(r.by).foregroundStyle(.secondary) }
                    .width(min: 30, ideal: 40, max: 56)
                TableColumn("Took", value: \.tookKey) { r in
                    Text(r.took.map(AgentList.duration) ?? "").foregroundStyle(.secondary).monospacedDigit()
                }
                .width(min: 36, ideal: 48, max: 64)
                TableColumn("Status", value: \.statusRank) { r in Text(r.status).foregroundStyle(r.tone.color) }
                    .width(min: 40, ideal: 66, max: 110)
                TableColumn("Detail", value: \.detail) { r in
                    Text(r.detail).lineLimit(1).foregroundStyle(.secondary).help(r.detail)
                }
                .width(min: 120, ideal: 320)
            }
            .contextMenu(forSelectionType: HistoryRow.ID.self) { ids in
                if let r = rows.first(where: { ids.contains($0.id) }) {
                    menu(r)
                    FilterMenu(row: r, filters: $ui.historyFilters, except: ["target"])
                }
                HubOrderButton(sort: $ui.historySort)
            } primaryAction: { ids in
                if let r = rows.first(where: { ids.contains($0.id) }) { open(r) }
            }
            .safeAreaInset(edge: .top, spacing: 0) { FilterBar(filters: $ui.historyFilters) }
            .tableSearch(text: $ui.historyQuery, kept: $ui.historyFilters, columns: HistoryRow.filterColumns,
                         prompt: "Search or status:failed")
            .frame(minHeight: 140)
            .overlay {
                if rows.isEmpty {
                    if !ui.historyQuery.isEmpty || !ui.historyFilters.isEmpty {
                        NoMatches(query: ui.historyQuery)
                    } else {
                        ContentUnavailableView("Nothing yet", systemImage: "clock",
                                               description: Text("Dispatches and checkout actions show here."))
                    }
                }
            }

            ScrollView {
                Group {
                    if let picked {
                        HistoryDetail(row: picked, now: now)
                    } else {
                        Text("Select a row to see what happened.").foregroundStyle(.secondary)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(14)
            }
            .frame(minHeight: 120, idealHeight: 220)
        }
    }

    static func icon(_ kind: String) -> String {
        switch kind {
        case "dispatch": return "person.2"
        case "action": return "hand.tap"
        case "upkeep": return "arrow.triangle.2.circlepath"
        case "reindex": return "books.vertical"
        case "launch": return "exclamationmark.triangle"
        default: return "circle"
        }
    }

    private var off: String? {
        conn.status == .connected ? ItemList.commandsOff(conn.snapshot) : "Not connected to the hub"
    }

    @ViewBuilder
    private func menu(_ r: HistoryRow) -> some View {
        if let run = r.run {
            if let url = Links.forRef(run.ref) {
                Button("Open \(run.ref) on GitHub") { NSWorkspace.shared.open(url) }
            }
            Button("Open Transcript") { transcript(run) }
                .disabled(off != nil || run.sessionID.isEmpty || conn.isRemote)
            Button("Show in Agents") { ui.pane = .agents; ui.agentSelection = run.id }
            if !run.dir.isEmpty { Button("Copy Directory") { copy(run.dir) } }
        } else if let e = r.event {
            Button("Show in Workspaces") { showWorkspace(e) }
            Button("Copy Directory") { copy(e.dir) }
        } else if let c = r.comment {
            if let url = URL(string: c.url), !c.url.isEmpty {
                Button("Open the Comment on GitHub") { NSWorkspace.shared.open(url) }
            }
            if let url = Links.forRef(c.ref) {
                Button("Open \(c.ref) on GitHub") { NSWorkspace.shared.open(url) }
            }
            if !c.epic.isEmpty, let url = Links.forRef(c.epic) {
                Button("Open Epic \(c.epic) on GitHub") { NSWorkspace.shared.open(url) }
            }
            Button("Copy Comment") { copy(c.text) }
        }
        Button("Copy Detail") { copy(r.detail) }
            .disabled(r.detail.isEmpty)
        Divider()
    }

    private func open(_ r: HistoryRow) {
        if let run = r.run, let url = Links.forRef(run.ref) {
            NSWorkspace.shared.open(url)
        } else if let e = r.event {
            showWorkspace(e)
        } else if let c = r.comment, let url = URL(string: c.url.isEmpty ? Links.forRef(c.ref)?.absoluteString ?? "" : c.url) {
            NSWorkspace.shared.open(url)
        }
    }

    /// The checkout's row in Workspaces (its place, as WorkspaceRow names
    /// it), when the last read still lists it.
    private func showWorkspace(_ e: Ghhud_V1_CheckoutEvent) {
        let row = WorkspaceList.rows(conn.snapshot).first { $0.health.machine == e.machine && $0.health.dir == e.dir }
        ui.pane = .workspaces
        ui.workspaceSelection = row?.id
        if row == nil { ui.say("\(HistoryList.checkout(e)) isn't in the last Workspaces read") }
    }

    private func transcript(_ run: Ghhud_V1_Run) {
        Task {
            if let why = await conn.openTranscript(id: run.id) {
                ui.say("Can't open the transcript of \(run.task) on \(run.ref): \(why)", bad: true)
            } else {
                ui.say("Opened the transcript of \(run.task) on \(run.ref) in a terminal")
            }
        }
    }

    private func copy(_ s: String) {
        NSPasteboard.general.clearContents()
        NSPasteboard.general.setString(s, forType: .string)
    }
}

/// Everything about one row: a run's outcome, or a checkout event's lines.
struct HistoryDetail: View {
    let row: HistoryRow
    let now: Date

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                StatusGlyph(tone: row.tone, active: true)
                Text("\(row.what) · \(row.target)").font(.headline).textSelection(.enabled)
                Text(row.status).foregroundStyle(row.tone.color)
            }
            Text(facts).foregroundStyle(.secondary).textSelection(.enabled)
            if let run = row.run {
                lines("Reason", run.reason.isEmpty ? [] : [run.reason], tone: .red)
                lines("Summary", run.summary.isEmpty ? [] : [run.summary])
                lines("Pushed", run.pushed)
                lines("Left", run.left, tone: .orange)
                if !run.branch.isEmpty { lines("Branch", [run.branch]) }
            } else if let e = row.event {
                lines("Outcome", e.outcome.isEmpty ? [] : [e.outcome])
                lines("Error", e.error.isEmpty ? [] : [e.error], tone: .red)
                lines("Did", e.did)
                lines("Left", e.left, tone: .orange)
                lines("Directory", [e.dir])
            } else if let c = row.comment {
                lines("Posted", [c.text])
                lines("Error", c.error.isEmpty ? [] : [c.error], tone: .red)
                lines("Not assigned to you", c.assignError.isEmpty ? [] : [c.assignError], tone: .orange)
                if !c.url.isEmpty { lines("Comment", [c.url]) }
                if !c.epic.isEmpty { lines("Epic", ["\(c.epic): gh-hud posted it, running a piece through fullsend"]) }
                if c.suggested { lines("Suggested", ["its rule held when it was posted"]) }
            }
        }
    }

    private var facts: String {
        var parts = ["\(row.kind) on \(row.machine)", "by \(row.by)"]
        if let at = row.at { parts.append("\(row.comment == nil ? "started" : "posted") \(at.formatted(date: .abbreviated, time: .standard))") }
        if let t = row.took { parts.append("took \(AgentList.duration(t))") }
        return parts.joined(separator: " · ")
    }

    @ViewBuilder
    private func lines(_ title: String, _ ls: [String], tone: Color = .primary) -> some View {
        if !ls.isEmpty {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                ForEach(Array(ls.enumerated()), id: \.offset) { _, l in
                    Text(l).foregroundStyle(tone).textSelection(.enabled)
                }
            }
        }
    }
}

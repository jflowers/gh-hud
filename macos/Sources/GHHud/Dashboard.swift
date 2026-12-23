import AppKit
import GHHudKit
import SwiftUI

/// What the window shows: a filter over the items, or one of the hub's
/// panes.
enum Pane: Hashable {
    case items(ItemFilter)
    case plan
    case agents
    case workspaces
    case history
    case fleet
    case toolkit
    case releases
}

/// The window's own state. Not @State (a macro only Xcode ships): see
/// GHHudApp.
@MainActor
final class DashboardState: ObservableObject {
    @Published var pane: Pane?
    @Published var query: String
    @Published var selection: Set<ItemRow.ID> = []
    @Published var refreshError: String?
    @Published var sheet: AgentRequest?
    @Published var notice: Notice?
    @Published var agentSelection: AgentRow.ID?
    @Published var workspaceSelection: WorkspaceRow.ID?
    /// A checkout action that pushes or opens a PR, waiting for its
    /// confirmation.
    @Published var confirmCheckout: (row: WorkspaceRow, action: WorkspaceActions.Action)?
    @Published var showStale = false
    @Published var liveOnly = false
    @Published var planSelection: PlanItem.ID?
    @Published var dropping: EpicRow?
    @Published var finishing: EpicRow?
    /// The due release waiting for you to confirm its wrap-up epic.
    @Published var wrapping: CaseRow?
    /// The case action waiting for you to confirm the comment it posts.
    @Published var posting: CaseRow.Action?
    /// The epics showing every open piece, by ref.
    @Published var wholeEpics: Set<EpicRow.ID> = []
    /// The live run waiting for you to confirm its cancel.
    @Published var cancelling: CancelAsk?
    /// The PR waiting for you to confirm a nudge of its maintainers.
    @Published var nudging: Nudge.Ask?
    @Published var enrolling = false
    @Published var confirmSkipWait = false
    @Published var toolSelection: ToolRow.ID?
    @Published var rolloutSelection: RolloutRow.ID?
    @Published var releaseSelection: ReleaseRow.ID?
    /// The repo the Cut Release sheet is for (#549).
    @Published var cutting: CutTarget?
    /// The tool whose waiting release the notes sheet shows.
    @Published var release: String?
    @Published var releaseBusy = false
    @Published var releaseError: String?
    @Published var confirmRollOut: ToolRow?
    @Published var driftSelection: DriftRow.ID?
    /// The drifted repo waiting for you to confirm its fix.
    @Published var confirmFix: DriftRow?
    @Published var fleetSelection: FleetRow.ID?
    @Published var historySelection: HistoryRow.ID?
    @Published var historyScope: HistoryScope = .all
    @Published var historySort: [KeyPathComparator<HistoryRow>] = []
    @Published var historyFilters: [ColumnFilter] = []
    @Published var historyQuery = ""
    /// The Dewey reindex pass waiting for you to confirm it.
    @Published var confirmDewey: DeweyFleet.Ask?
    /// Each table's sort, from its clicked headers; empty is the hub's order.
    @Published var itemSort: [KeyPathComparator<ItemRow>] = []
    @Published var agentSort: [KeyPathComparator<AgentRow>] = []
    @Published var workspaceSort: [KeyPathComparator<WorkspaceRow>] = []
    @Published var fleetSort: [KeyPathComparator<FleetRow>] = []
    /// Each table's kept column filters, the chips above it; the items'
    /// search is `query`, the other tables have their own.
    @Published var itemFilters: [ColumnFilter] = []
    @Published var agentFilters: [ColumnFilter] = []
    @Published var workspaceFilters: [ColumnFilter] = []
    @Published var fleetFilters: [ColumnFilter] = []
    @Published var agentQuery = ""
    @Published var workspaceQuery = ""
    @Published var fleetQuery = ""

    init(pane: Pane?, query: String) {
        self.pane = pane
        self.query = query
    }
}

/// The dashboard window: the TUI's tabs as a sidebar, the items as a table.
struct DashboardView: View {
    static let windowID = "dashboard"

    /// Opens (or brings forward) the window, and brings the app to the
    /// front: opened from the menu bar, it may not be.
    @MainActor
    static func open(_ openWindow: OpenWindowAction) {
        openWindow(id: windowID)
        NSApp.activate()
    }

    let conn: HubConnection
    let updater: AppUpdater
    @StateObject private var ui: DashboardState

    init(conn: HubConnection, updater: AppUpdater, state: DashboardState? = nil) {
        self.conn = conn
        self.updater = updater
        _ui = StateObject(wrappedValue: state ?? DashboardState(pane: .items(.all), query: ""))
    }

    var body: some View {
        NavigationSplitView {
            Sidebar(conn: conn, ui: ui)
                .safeAreaInset(edge: .bottom, spacing: 0) { UpdateButton(updater: updater) }
                .navigationSplitViewColumnWidth(min: 180, ideal: 210)
        } detail: {
            detail
        }
        .navigationTitle(title)
        .navigationSubtitle(subtitle)
        .toolbar {
            if case .items = ui.pane { itemTools }
            if ui.pane == .plan { PlanTools(conn: conn, ui: ui) }
            if ui.pane == .fleet { FleetTools(conn: conn, ui: ui) }
            if ui.pane == .toolkit { ToolkitTools(conn: conn, ui: ui) }
            if ui.pane == .history {
                ToolbarItem {
                    Picker("Show", selection: $ui.historyScope) {
                        ForEach(HistoryScope.allCases) { Text($0.title).tag($0) }
                    }
                    .pickerStyle(.segmented)
                    .help("Dispatches, actions on checkouts, or both")
                }
            }
            if ui.pane == .agents {
                ToolbarItem {
                    Toggle(isOn: $ui.liveOnly) {
                        Label("Live Only", systemImage: "bolt.fill")
                    }
                    .help(ui.liveOnly ? "Show every session" : "Show only running and blocked sessions")
                }
                ToolbarItem {
                    Toggle(isOn: $ui.showStale) {
                        Label("Show Stale", systemImage: "clock.arrow.circlepath")
                    }
                    .help(ui.showStale ? "Hide sessions idle for over a day" : "Show sessions idle for over a day")
                }
            }
            ToolbarItem {
                Button {
                    Task { ui.refreshError = await conn.refresh(refreshTarget) }
                } label: {
                    Label("Refresh", systemImage: "arrow.clockwise")
                }
                .help(ui.refreshError ?? refreshHelp)
                .keyboardShortcut("r", modifiers: .command)
                .disabled(conn.status != .connected || refreshing)
            }
        }
        .frame(minWidth: 760, minHeight: 360)
        .sheet(item: $ui.sheet) { req in
            AgentSheet(conn: conn, req: req, ui: ui)
        }
        .onReceive(DashboardOpener.shared.$pane) { p in
            if let p {
                ui.pane = p
                DashboardOpener.shared.pane = nil
            }
        }
    }

    @ToolbarContentBuilder
    private var itemTools: some ToolbarContent {
        ToolbarItemGroup {
            let cmds = ItemCommands(conn: conn, ui: ui)
            let one = selectedRow
            Button {
                if let one { cmds.startAgent(one) }
            } label: {
                Label("Start Agent", systemImage: "play.circle")
            }
            .help(cmds.off ?? (one == nil ? "Select an item to start an agent on" : "Start an agent on \(one!.ref)"))
            .keyboardShortcut("d", modifiers: .command)
            .disabled(one == nil || cmds.off != nil)
            Button {
                if let one { cmds.queue(one) }
            } label: {
                Label("Add to Queue", systemImage: "text.badge.plus")
            }
            .help(cmds.off ?? (one == nil ? "Select an item to queue" : "Add \(one!.ref) to your queue"))
            .keyboardShortcut("d", modifiers: [.command, .shift])
            .disabled(one == nil || cmds.off != nil)
            Button {
                cmds.startAgentOnURL()
            } label: {
                Label("Start Agent on URL", systemImage: "link.badge.plus")
            }
            .help(cmds.off ?? "Start an agent on any issue or PR, by its link")
            .keyboardShortcut("u", modifiers: [.command, .shift])
            .disabled(cmds.off != nil)
        }
    }

    private var refreshTarget: Ghhud_V1_RefreshTarget {
        switch ui.pane {
        case .agents, .history: return .agents
        case .workspaces: return .workspaces
        default: return .github
        }
    }

    private var refreshHelp: String {
        switch ui.pane {
        case .agents: return "Read the agent sessions and runs now"
        case .history: return "Read the runs and the checkout history now"
        case .workspaces: return "Read every checkout now"
        case .releases: return "Read ship's repos.yaml and each repo's releases now"
        default: return "Fetch GitHub now"
        }
    }

    private var refreshing: Bool {
        switch ui.pane {
        case .workspaces: return conn.snapshot.workspacesLoading
        case .agents, .history: return false
        case .releases: return conn.snapshot.releases.checking
        default: return conn.snapshot.fetching
        }
    }

    private var rows: [ItemRow] {
        ItemList.rows(conn.snapshot, filter: filter, query: ui.query, kept: ui.itemFilters)
    }

    /// The selected row, when exactly one is selected and shown.
    private var selectedRow: ItemRow? {
        guard ui.selection.count == 1 else { return nil }
        return rows.first { ui.selection.contains($0.id) }
    }

    private var filter: ItemFilter {
        if case .items(let f) = ui.pane { return f }
        return .all
    }

    private var title: String {
        switch ui.pane {
        case .plan: return "Plan"
        case .fleet: return "Fleet"
        case .toolkit: return "Toolkit"
        case .releases: return "Releases"
        case .agents: return "Agents"
        case .workspaces: return "Workspaces"
        case .history: return "History"
        default: return filter.title
        }
    }

    private var subtitle: String {
        switch conn.status {
        case .connecting: return "connecting to the hub…"
        case .connected: return HubSummary.line(conn.snapshot)
        case .noHub(let why), .lost(let why): return why
        }
    }

    @ViewBuilder
    private var detail: some View {
        if conn.status != .connected {
            ContentUnavailableView(subtitle, systemImage: "bolt.horizontal.circle")
        } else {
            pane
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    if let n = ui.notice {
                        NoticeBar(notice: n, undo: PlanCommands(conn: conn, ui: ui).undo) { ui.notice = nil }
                    }
                }
                .confirmationDialog(
                    "Cancel \(ui.cancelling?.label ?? "")?",
                    isPresented: Binding(get: { ui.cancelling != nil }, set: { if !$0 { ui.cancelling = nil } }),
                    presenting: ui.cancelling
                ) { a in
                    Button("Cancel Run", role: .destructive) { ItemCommands(conn: conn, ui: ui).cancel(a) }
                    Button("Keep Running", role: .cancel) {}
                } message: { _ in
                    Text("The agent is stopped and its checkout's uncommitted changes are thrown away. Commits it made stay on its branch. The run counts as failed, so auto-dispatch waits until the PR changes.")
                }
                .confirmationDialog(
                    ui.nudging?.title ?? "",
                    isPresented: Binding(get: { ui.nudging != nil }, set: { if !$0 { ui.nudging = nil } }),
                    presenting: ui.nudging
                ) { a in
                    if a.canSend {
                        Button("Nudge Maintainers") { ItemCommands(conn: conn, ui: ui).nudge(a) }
                        Button("Cancel", role: .cancel) {}
                    } else {
                        Button("OK", role: .cancel) {}
                    }
                } message: { a in
                    Text(a.message())
                }
        }
    }

    @ViewBuilder
    private var pane: some View {
        switch ui.pane {
        case .plan:
            PlanPane(conn: conn, ui: ui)
        case .fleet:
            FleetPane(conn: conn, ui: ui)
        case .toolkit:
            ToolkitPane(conn: conn, ui: ui)
        case .releases:
            ReleasesPane(conn: conn, ui: ui)
        case .agents:
            AgentsPane(conn: conn, ui: ui)
        case .workspaces:
            WorkspacesPane(conn: conn, ui: ui)
        case .history:
            HistoryPane(conn: conn, ui: ui)
        default:
            let rows = rows
            VSplitView {
                ItemTable(rows: rows, cmds: ItemCommands(conn: conn, ui: ui), ui: ui)
                    .safeAreaInset(edge: .top, spacing: 0) { FilterBar(filters: $ui.itemFilters) }
                    .tableSearch(text: $ui.query, kept: $ui.itemFilters, columns: ItemRow.filterColumns,
                                 prompt: "Repo, title, #N or kind:issue")
                    .overlay {
                        if rows.isEmpty {
                            if ui.query.isEmpty, ui.itemFilters.isEmpty {
                                ContentUnavailableView("Nothing here", systemImage: "tray")
                            } else {
                                NoMatches(query: ui.query)
                            }
                        }
                    }
                    .frame(minHeight: 160)
                // The selected item: what agents are doing about it, or
                // what each task's rules still miss.
                if conn.snapshot.dispatch {
                    ScrollView {
                        Group {
                            if let one = selectedRow {
                                ItemDetail(conn: conn, row: one).id(one.id)
                            } else {
                                Text("Select an item to see what agents are doing with it, or what each task's rules still miss.")
                                    .foregroundStyle(.secondary)
                            }
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .padding(14)
                    }
                    .frame(minHeight: 120, idealHeight: 240)
                }
            }
        }
    }
}

/// The filters, with how many items each holds, and the hub's panes.
struct Sidebar: View {
    let conn: HubConnection
    @ObservedObject var ui: DashboardState

    var body: some View {
        let counts = ItemList.counts(conn.snapshot)
        List(selection: $ui.pane) {
            Section("Items") {
                ForEach(ItemFilter.allCases) { f in
                    Label(f.shortTitle, systemImage: Self.icon(f))
                        .help(f.title)
                        .badge(counts[f] ?? 0)
                        .tag(Pane.items(f))
                }
            }
            if conn.snapshot.dispatch {
                Section("Hub") {
                    Label("Plan", systemImage: "list.number")
                        .help("What agents start next, your queue, cases and epics")
                        .badge(PlanList.starting(conn.snapshot))
                        .tag(Pane.plan)
                    Label("Agents", systemImage: "person.2")
                        .help("Agent sessions and runs")
                        .badge(AgentList.running(conn.snapshot))
                        .tag(Pane.agents)
                    Label("Workspaces", systemImage: "folder")
                        .help("Checkouts a dispatch could use")
                        .badge(WorkspaceList.ready(conn.snapshot))
                        .tag(Pane.workspaces)
                    Label("History", systemImage: "clock.arrow.circlepath")
                        .help("Dispatches, and what gh-hud did to the checkouts")
                        .badge(HistoryList.failedRecently(conn.snapshot))
                        .tag(Pane.history)
                }
            }
            if conn.snapshot.hasFleet {
                Section("Fleet") {
                    Label("Rollout", systemImage: "shippingbox")
                        .help("The GitOps rollout across your machines")
                        .badge(Text(FleetList.progress(conn.snapshot)))
                        .tag(Pane.fleet)
                }
            }
            if conn.snapshot.hasToolkit {
                Section("Toolkit") {
                    let waiting = ToolkitList.waiting(conn.snapshot)
                    Label("Tools", systemImage: "wrench.and.screwdriver")
                        .help("The tools the fleet pins, and their rollouts")
                        .badge(waiting)
                        .tag(Pane.toolkit)
                }
            }
            if conn.snapshot.hasReleases {
                Section("Ship") {
                    Label("Releases", systemImage: "shippingbox.and.arrow.backward")
                        .help("The repos jflowers/ship releases: latest release, unreleased commits, last run")
                        .badge(ReleaseList.failing(conn.snapshot))
                        .tag(Pane.releases)
                }
            }
        }
    }

    static func icon(_ f: ItemFilter) -> String {
        switch f {
        case .all: return "tray.full"
        case .review: return "eye"
        case .mine: return "person"
        case .issues: return "smallcircle.filled.circle"
        case .ci: return "gearshape.2"
        case .inbox: return "bell"
        case .ready: return "checkmark.seal"
        case .queue: return "sparkles"
        }
    }
}

/// The items: double-click (or Return) opens one on GitHub.
struct ItemTable: View {
    let rows: [ItemRow]
    let cmds: ItemCommands
    @ObservedObject var ui: DashboardState

    var body: some View {
        let rows = rows.sorted(using: ui.itemSort)
        Table(rows, selection: $ui.selection, sortOrder: $ui.itemSort) {
            TableColumn("", value: \.markerRank) { r in MarkerDot(marker: r.marker) }
                .width(10)
            TableColumn("Kind", value: \.kind) { r in KindBadge(kind: r.kind) }
                .width(min: 44, ideal: 52, max: 64)
            TableColumn("Status", value: \.statusRank) { r in StatusCluster(row: r) }
                .width(min: 46, ideal: 50, max: 60)
            TableColumn("#", value: \.numKey) { r in
                Text(r.num > 0 ? "#\(r.num)" : "")
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
            .width(min: 40, ideal: 56, max: 80)
            TableColumn("Repo", value: \.repo) { r in
                Text(r.repo).foregroundStyle(.secondary).lineLimit(1).truncationMode(.head)
            }
            .width(min: 80, ideal: 120, max: 280)
            TableColumn("Title", value: \.title) { r in TitleCell(row: r) }
                .width(min: 160, ideal: 250)
            TableColumn("Threads", value: \.threadsKey) { r in ThreadsCell(row: r) }
                .width(min: 52, ideal: 56, max: 70)
            TableColumn("Last", value: \.lastActor) { r in
                Text(r.lastActor).foregroundStyle(r.lastActor == "you" ? .secondary : .primary).lineLimit(1)
            }
            .width(min: 50, ideal: 80, max: 160)
            TableColumn("Age", value: \.ageKey) { r in
                Text(r.updated.map { ItemList.age($0) } ?? "")
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
            }
            .width(min: 36, ideal: 50, max: 70)
        }
        .contextMenu(forSelectionType: ItemRow.ID.self) { ids in
            let picked = rows.filter { ids.contains($0.id) }
            if picked.count == 1, let r = picked.first {
                cmds.menu(r)
                Divider()
            }
            Button(picked.count > 1 ? "Open \(picked.count) on GitHub" : "Open on GitHub") { open(picked) }
                .disabled(picked.isEmpty)
            Button(picked.count > 1 ? "Copy \(picked.count) Links" : "Copy Link") { copy(picked) }
                .disabled(picked.isEmpty)
            if picked.count == 1, let r = picked.first {
                FilterMenu(row: r, filters: $ui.itemFilters, except: ["title"])
            }
            HubOrderButton(sort: $ui.itemSort)
        } primaryAction: { ids in
            open(rows.filter { ids.contains($0.id) })
        }
    }

    private func open(_ picked: [ItemRow]) {
        for r in picked {
            if let u = r.url { NSWorkspace.shared.open(u) }
        }
    }

    private func copy(_ picked: [ItemRow]) {
        let pb = NSPasteboard.general
        pb.clearContents()
        pb.setString(picked.map(\.id).joined(separator: "\n"), forType: .string)
    }
}

extension Tone {
    var color: Color {
        switch self {
        case .good: return .green
        case .bad: return .red
        case .warn: return .orange
        case .pending: return .yellow
        case .muted: return .secondary
        }
    }
}

struct MarkerDot: View {
    let marker: ItemRow.Marker?

    var body: some View {
        switch marker {
        case .ready:
            Image(systemName: "diamond.fill").foregroundStyle(.green)
                .help("Ready for a maintainer: your PR waits only on a maintainer's approval")
        case .yourMove:
            Image(systemName: "diamond.fill").foregroundStyle(.yellow)
                .help("Your move: someone acted on your PR after you did")
        case .needsYou:
            Image(systemName: "diamond.fill").foregroundStyle(.orange).help("An agent's next step waits on you")
        case nil:
            Color.clear
        }
    }
}

struct KindBadge: View {
    let kind: String

    var body: some View {
        Text(kind)
            .font(.caption.weight(.medium))
            .foregroundStyle(color)
            .help(Self.help(kind))
    }

    static func help(_ kind: String) -> String {
        switch kind {
        case "mine": return "Your pull request"
        case "review": return "Someone asked you to review it"
        case "issue": return "An issue assigned to you or mentioning you"
        case "ci": return "A failing CI run"
        default: return "In your GitHub notifications"
        }
    }

    private var color: Color {
        switch kind {
        case "mine": return .blue
        case "review": return .yellow
        case "issue": return .green
        case "ci": return .red
        default: return .purple
        }
    }
}

/// CI, review and merge, as the TUI's state cluster.
struct StatusCluster: View {
    let row: ItemRow

    var body: some View {
        if row.isPR {
            HStack(spacing: 3) {
                glyph(ciSymbol, row.ci, help: row.ciHelp)
                glyph(reviewSymbol, row.review, help: row.reviewHelp)
                if row.conflict {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .foregroundStyle(.orange)
                        .help("Merge conflict: it can't merge until it's rebased (the rebase task)")
                }
            }
            .imageScale(.small)
        }
    }

    private var ciSymbol: String {
        switch row.ci {
        case .good: return "checkmark.circle.fill"
        case .bad: return "xmark.circle.fill"
        case .pending: return "circle.dotted.circle"
        default: return "circle"
        }
    }

    private var reviewSymbol: String {
        switch row.review {
        case .good: return "hand.thumbsup.fill"
        case .bad, .warn: return "exclamationmark.bubble.fill"
        case .pending: return "bubble.left.fill"
        default: return "bubble.left"
        }
    }

    @ViewBuilder
    private func glyph(_ symbol: String, _ tone: Tone?, help: String) -> some View {
        if let tone {
            Image(systemName: symbol).foregroundStyle(tone.color).help(help)
        } else {
            Image(systemName: symbol).hidden()
        }
    }
}

struct TitleCell: View {
    let row: ItemRow

    var body: some View {
        HStack(spacing: 4) {
            if let run = row.run {
                Text(run.text())
                    .font(.caption.weight(.medium))
                    .foregroundStyle(run.tone.color)
                    .help("The newest agent run: \(run.task) \(run.words), \(ItemList.age(run.at)) ago")
            }
            if let st = row.stage {
                Text(st.text).font(.caption).foregroundStyle(st.tone.color)
                    .help(st.help)
            }
            if row.draft {
                Text("draft").font(.caption).foregroundStyle(.secondary)
                    .help("A draft pull request")
            }
            Text(row.title).lineLimit(1)
            ForEach(row.labels.prefix(3), id: \.self) { l in
                Text(l)
                    .font(.caption2)
                    .padding(.horizontal, 4)
                    .background(.quaternary, in: Capsule())
                    .lineLimit(1)
            }
        }
        .help(row.author.isEmpty ? row.ref : "\(row.ref) by \(row.author)")
    }
}

/// Unresolved threads: people's in yellow, bots' dimmed.
struct ThreadsCell: View {
    let row: ItemRow

    var body: some View {
        if row.threads > 0 {
            Label("\(row.threads)", systemImage: "text.bubble")
                .foregroundStyle(.yellow)
                .labelStyle(.titleAndIcon)
                .help(row.botThreads > 0 ? "Unresolved review threads from people (and \(row.botThreads) from bots)"
                    : "Unresolved review threads from people")
        } else if row.botThreads > 0 {
            Label("\(row.botThreads)", systemImage: "text.bubble")
                .foregroundStyle(.secondary)
                .help("Unresolved review threads from bots")
        }
    }
}

/// Puts a sorted table back in the hub's order (clicking a header only
/// flips between ascending and descending). Shown only while sorted.
struct HubOrderButton<Row>: View {
    @Binding var sort: [KeyPathComparator<Row>]

    var body: some View {
        if !sort.isEmpty {
            Divider()
            Button("Sort in Hub Order") { sort = [] }
        }
    }
}

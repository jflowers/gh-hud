import GHHudKit
import SwiftUI

// The Fleet pane: the TUI's F view of the GitOps rollout. The target and
// its CI above, a machine each below, and the selected machine's Dewey
// reindexes under them.

struct FleetPane: View {
    let conn: HubConnection
    @ObservedObject var ui: DashboardState

    var body: some View {
        let f = conn.snapshot.fleet
        let rows = TableFilter.rows(FleetList.rows(conn.snapshot), query: ui.fleetQuery, kept: ui.fleetFilters)
            .sorted(using: ui.fleetSort)
        let picked = rows.first { ui.fleetSelection == $0.id }
        VStack(alignment: .leading, spacing: 0) {
            header(f)
                .padding(14)
                .frame(maxWidth: .infinity, alignment: .leading)
            Divider()
            VSplitView {
                table(rows)
                    .frame(minHeight: 120)
                ScrollView {
                    Group {
                        if let picked {
                            FleetDeweyDetail(row: picked)
                        } else {
                            Text("Select a machine to see its Dewey reindexes.").foregroundStyle(.secondary)
                        }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(14)
                }
                .frame(minHeight: 80, idealHeight: 160)
            }
        }
        .confirmationDialog("Skip the drain wait?", isPresented: $ui.confirmSkipWait) {
            Button("Skip Wait", role: .destructive) { control(.skipWait, "Applying without waiting for agents to finish") }
        } message: {
            Text("The machine being updated applies the new commit now, without waiting for its running agents to finish. They may be interrupted.")
        }
        .confirmationDialog(ui.confirmDewey?.title ?? "",
                            isPresented: Binding(get: { ui.confirmDewey != nil }, set: { if !$0 { ui.confirmDewey = nil } }),
                            presenting: ui.confirmDewey) { ask in
            Button(ask.button, role: ask.force ? .destructive : nil) {
                FleetTools.dewey(conn: conn, ui: ui, machine: ask.machine, force: ask.force)
            }
        } message: { ask in
            Text(ask.message)
        }
    }

    private func table(_ rows: [FleetRow]) -> some View {
        Table(rows, selection: $ui.fleetSelection, sortOrder: $ui.fleetSort) {
            TableColumn("", value: \.stateRank) { r in StatusGlyph(tone: r.tone, active: r.state != "pending") }
                .width(12)
            TableColumn("Machine", value: \.name) { r in Text(r.name) }
                .width(min: 60, ideal: 110, max: 200)
            TableColumn("Reached", value: \.reach) { r in
                Text(r.reach).foregroundStyle(r.reach == "no" ? Color.orange : .secondary)
            }
            .width(min: 50, ideal: 64, max: 90)
            TableColumn("Slots", value: \.slotsUsed) { r in Text(r.slots).foregroundStyle(.secondary).monospacedDigit() }
                .width(min: 36, ideal: 48, max: 70)
            TableColumn("Applied", value: \.applied) { r in Text(r.applied).font(.body.monospaced()).lineLimit(1) }
                .width(min: 80, ideal: 170, max: 260)
            TableColumn("State", value: \.stateRank) { r in
                Text(r.stateLabel).foregroundStyle(r.tone.color)
                    .help(r.drainWhy.isEmpty ? r.stateLabel : "Drains: \(r.drainWhy)")
            }
            .width(min: 60, ideal: 90, max: 130)
            TableColumn("Waited", value: \.waitedKey) { r in
                Text(r.waited.map(AgentList.duration) ?? "").foregroundStyle(.secondary).monospacedDigit()
            }
            .width(min: 40, ideal: 56, max: 80)
            TableColumn("Dewey", value: \.deweyRank) { r in
                Text(r.dewey)
                    .foregroundStyle(r.deweyTone == .good || r.deweyTone == .muted ? .secondary : r.deweyTone.color)
                    .monospacedDigit()
                    .lineLimit(1)
                    .help(r.dewey)
            }
            .width(min: 60, ideal: 170, max: 300)
            TableColumn("Patch", value: \.patchRank) { r in
                Text(r.patch)
                    .foregroundStyle(r.patchTone == .muted ? .secondary : r.patchTone.color)
                    .lineLimit(1)
                    .help(([r.patch] + r.machine.patch.concerns).filter { !$0.isEmpty }.joined(separator: "\n"))
            }
            .width(min: 60, ideal: 200, max: 320)
            TableColumn("Last error", value: \.error) { r in
                Text(r.error).foregroundStyle(.red).lineLimit(1).help(r.error)
            }
            .width(min: 100, ideal: 240)
        }
        .contextMenu(forSelectionType: FleetRow.ID.self) { ids in
            if let r = rows.first(where: { ids.contains($0.id) }) {
                FleetTools.deweyMenu(conn: conn, ui: ui, row: r)
                Divider()
                FilterMenu(row: r, filters: $ui.fleetFilters)
            }
            HubOrderButton(sort: $ui.fleetSort)
        }
        .safeAreaInset(edge: .top, spacing: 0) { FilterBar(filters: $ui.fleetFilters) }
        .tableSearch(text: $ui.fleetQuery, kept: $ui.fleetFilters, columns: FleetRow.filterColumns,
                     prompt: "Search or state:failed")
        .overlay {
            if rows.isEmpty, !ui.fleetQuery.isEmpty || !ui.fleetFilters.isEmpty {
                NoMatches(query: ui.fleetQuery)
            }
        }
    }

    @ViewBuilder
    private func header(_ f: Ghhud_V1_FleetSnapshot) -> some View {
        let (state, tone) = FleetList.state(f)
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .firstTextBaseline, spacing: 10) {
                Text(state).font(.title3.weight(.semibold)).foregroundStyle(tone.color)
                if f.targetShort.isEmpty {
                    Text("no target yet").foregroundStyle(.secondary)
                } else {
                    Text("target").foregroundStyle(.secondary)
                    Text(f.targetShort).font(.body.monospaced()).textSelection(.enabled).help(f.target)
                }
                Text("CI").foregroundStyle(.secondary)
                Text(f.ci.isEmpty ? "unknown" : f.ci).foregroundStyle(FleetList.ciTone(f.ci).color)
                if !f.ciDetail.isEmpty {
                    Text(f.ciDetail).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            if let r = FleetList.rolling(f) {
                rolling(r)
            }
            ForEach(f.machines.filter { $0.state == "draining" && !$0.drainWhy.isEmpty }, id: \.name) { m in
                Label("\(m.name) drains: \(m.drainWhy)", systemImage: "hourglass")
                    .foregroundStyle(.secondary)
                    .textSelection(.enabled)
            }
            if !f.banner.isEmpty {
                Label(f.banner, systemImage: "exclamationmark.triangle.fill").foregroundStyle(.yellow)
            }
            if !f.lastError.isEmpty {
                Label(f.lastError, systemImage: "xmark.octagon.fill").foregroundStyle(.red).textSelection(.enabled)
            }
        }
    }

    /// What the rollout rolls out: the agent's summary, else the commits
    /// (the first few; the rest in the tooltip).
    @ViewBuilder
    private func rolling(_ r: Rolling) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(r.headline).foregroundStyle(.secondary)
                    .help(r.files.isEmpty ? "" : "Changes:\n" + r.files.joined(separator: "\n"))
                if !r.note.isEmpty {
                    Text(r.note).foregroundStyle(.tertiary).lineLimit(1).help(r.note)
                }
            }
            if !r.summary.isEmpty {
                // It wraps by itself. No .fixedSize(horizontal: false,
                // vertical: true): above the VSplitView, the header's
                // height would then hang on the window's width, and
                // AppKit's layout of the split view and table stalls, so
                // the whole window (the sidebar too) draws blank.
                Text(r.summary)
                    .textSelection(.enabled)
                    .help(r.commits.joined(separator: "\n"))
            } else {
                ForEach(Array(r.commits.prefix(Self.rollingCommits).enumerated()), id: \.offset) { _, c in
                    Text(c).font(.callout.monospaced()).lineLimit(1).textSelection(.enabled)
                }
                if r.commits.count > Self.rollingCommits {
                    Text("… \(r.commits.count - Self.rollingCommits) more")
                        .font(.callout).foregroundStyle(.secondary)
                        .help(r.commits.dropFirst(Self.rollingCommits).joined(separator: "\n"))
                }
            }
        }
    }

    /// The commits listed when there's no summary.
    private static let rollingCommits = 5

    func control(_ a: Ghhud_V1_FleetAction, _ said: String) {
        FleetTools.run(conn: conn, ui: ui, a, said)
    }
}

/// The selected machine's Dewey reindexes: the rollout's, then the pass
/// you asked for, each failed (✗) and skipped (–) vault on its own line.
struct FleetDeweyDetail: View {
    let row: FleetRow

    var body: some View {
        let lines = DeweyFleet.lines(row.machine)
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(row.name).font(.headline)
                Text("Dewey").foregroundStyle(.secondary)
            }
            if !row.drainWhy.isEmpty {
                Label("Drains: \(row.drainWhy)", systemImage: "hourglass").font(.callout).textSelection(.enabled)
            }
            if lines.isEmpty {
                Text("No Dewey reindex on this machine since the hub started.").foregroundStyle(.secondary)
            }
            ForEach(Array(lines.enumerated()), id: \.offset) { i, l in
                Text(l.text)
                    .font(i == 0 || !(l.text.hasPrefix("✗") || l.text.hasPrefix("–")) ? .callout : .callout.monospaced())
                    .foregroundStyle(l.tone == .muted ? .primary : l.tone.color)
                    .padding(.leading, l.text.hasPrefix("✗") || l.text.hasPrefix("–") ? 12 : 0)
                    .textSelection(.enabled)
            }
            let patch = FleetList.patchLines(row.machine)
            if !patch.isEmpty {
                Text("Patch").font(.subheadline).foregroundStyle(.secondary).padding(.top, 4)
                ForEach(Array(patch.enumerated()), id: \.offset) { _, l in
                    Text(l.text)
                        .font(.callout)
                        .foregroundStyle(l.tone == .muted ? .primary : l.tone.color)
                        .textSelection(.enabled)
                }
            }
            if !row.pruned.isEmpty {
                Text(row.pruned)
                    .font(.callout)
                    .foregroundStyle(row.prunedTone == .muted ? .secondary : row.prunedTone.color)
                    .padding(.top, 4)
                    .textSelection(.enabled)
            }
        }
    }
}

/// The fleet's toolbar: the TUI's p, a, s and r, and its Dewey d, D, f
/// and x.
struct FleetTools: ToolbarContent {
    let conn: HubConnection
    @ObservedObject var ui: DashboardState

    var body: some ToolbarContent {
        let f = conn.snapshot.fleet
        let off = conn.status != .connected || !conn.snapshot.hasFleet
        ToolbarItemGroup {
            Button {
                Self.run(conn: conn, ui: ui, f.paused ? .resume : .pause, f.paused ? "Resumed the rollout" : "Paused the rollout")
            } label: {
                Label(f.paused ? "Resume" : "Pause", systemImage: f.paused ? "play.fill" : "pause.fill")
            }
            .help(f.paused ? "Resume the rollout" : "Pause the rollout: no machine starts applying")
            .disabled(off)
            Button {
                Self.run(conn: conn, ui: ui, .applyNow, "Checking the target now")
            } label: {
                Label("Apply Now", systemImage: "arrow.down.circle")
            }
            .help("Check the target now instead of at the next poll")
            .disabled(off)
            Button {
                ui.confirmSkipWait = true
            } label: {
                Label("Skip Wait", systemImage: "forward.fill")
            }
            .help("Apply without waiting for agents to drain")
            .disabled(off || !f.machines.contains { $0.state == "draining" })
            Button {
                Self.run(conn: conn, ui: ui, .retry, "Retrying \(f.failed)")
            } label: {
                Label("Retry", systemImage: "arrow.counterclockwise")
            }
            .help(f.failed.isEmpty ? "Nothing failed" : "Retry \(f.failed)")
            .disabled(off || f.failed.isEmpty)
            Menu {
                let row = FleetList.rows(conn.snapshot).first { $0.id == ui.fleetSelection }
                if let row {
                    Self.deweyMenu(conn: conn, ui: ui, row: row)
                } else {
                    Text("Select a machine for its own pass")
                }
                Divider()
                Button("Reindex Vaults on Every Machine…") { ui.confirmDewey = .init(machine: nil, force: false) }
                Button("Force: Reindex Every Vault on Every Machine…") { ui.confirmDewey = .init(machine: nil, force: true) }
                Button("Cancel Every Machine's Pass") { Self.dewey(conn: conn, ui: ui, machine: nil, cancel: true) }
                    .disabled(!f.machines.contains(where: DeweyFleet.running))
            } label: {
                Label("Reindex Dewey", systemImage: "arrow.triangle.2.circlepath.circle")
            }
            .help("Reindex the fleet's Dewey vaults now, or cancel a pass")
            .disabled(off)
        }
    }

    /// A machine's Dewey pass: start (behind a confirmation), forced or
    /// not, or cancel.
    @MainActor @ViewBuilder
    static func deweyMenu(conn: HubConnection, ui: DashboardState, row: FleetRow) -> some View {
        let running = DeweyFleet.running(row.machine)
        Button("Reindex Vaults on \(row.name)…") { ui.confirmDewey = .init(machine: row.name, force: false) }
            .disabled(running)
        Button("Force: Reindex Every Vault on \(row.name)…") { ui.confirmDewey = .init(machine: row.name, force: true) }
            .disabled(running)
        Button("Cancel Pass on \(row.name)") { dewey(conn: conn, ui: ui, machine: row.name, cancel: true) }
            .disabled(!running)
    }

    @MainActor
    static func run(conn: HubConnection, ui: DashboardState, _ a: Ghhud_V1_FleetAction, _ said: String) {
        Task {
            if let why = await conn.fleet(a) {
                ui.say("Fleet: \(why)", bad: true)
            } else {
                ui.say(said)
            }
        }
    }

    /// Asks the hub for a Dewey pass (or to cancel one), and says what it
    /// did, its refusal as it said it.
    @MainActor
    static func dewey(conn: HubConnection, ui: DashboardState, machine: String?, cancel: Bool = false, force: Bool = false) {
        Task {
            switch await conn.deweyReindex(machine: machine, cancel: cancel, force: force) {
            case .success(let r):
                let (text, bad) = DeweyFleet.said(r, cancel: cancel, force: force)
                ui.say(text, bad: bad)
            case .failure(let why):
                ui.say("Dewey reindex: \(why)", bad: true)
            }
        }
    }
}

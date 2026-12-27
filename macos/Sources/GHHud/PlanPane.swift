import AppKit
import GHHudKit
import SwiftUI

// The Plan pane: the TUI's tab p. Open cases and enrolled epics, then what
// agents work on next in start order and what's running, waiting, stopped
// and merging. Every row works like the other panes' rows: double-click
// opens it on GitHub, and the right-click menu has its commands.

struct PlanPane: View {
    let conn: HubConnection
    @ObservedObject var ui: DashboardState

    var body: some View {
        let s = conn.snapshot
        let cases = PlanList.cases(s)
        let epics = PlanList.epics(s)
        let groups = PlanList.groups(s)
        let rows = groups.flatMap(\.rows)
        let cmds = PlanCommands(conn: conn, ui: ui)
        List(selection: $ui.planSelection) {
            Text(PlanList.summary(s)).font(.callout).foregroundStyle(.secondary)
            if !cases.isEmpty {
                Section("Cases") {
                    ForEach(cases) { c in CaseView(row: c, cmds: cmds).tag(c.id) }
                }
            }
            if !epics.isEmpty {
                Section("Epics") {
                    ForEach(epics) { e in
                        EpicView(row: e, cmds: cmds).tag(e.id).listRowSeparator(.hidden, edges: .bottom)
                        EpicPieces(row: e, cmds: cmds, ui: ui)
                    }
                }
            }
            ForEach(groups) { g in
                Section(g.title) {
                    ForEach(g.rows) { r in
                        PlanRowView(row: r).tag(r.id)
                    }
                }
            }
            if rows.isEmpty {
                Text("Nothing queued, due, running or waiting.").foregroundStyle(.secondary)
            }
        }
        .contextMenu(forSelectionType: PlanItem.ID.self) { ids in
            if let t = PlanList.target(ids.first, in: conn.snapshot) { cmds.menu(t) }
        } primaryAction: { ids in
            if let t = PlanList.target(ids.first, in: conn.snapshot) { cmds.open(t.urls) }
        }
        .onDeleteCommand {
            if let r = selected(rows), r.queued != nil { cmds.unqueue(r) }
        }
        .sheet(item: $ui.cutting) { t in
            CutReleaseSheet(conn: conn, repo: t.id, initialTag: t.tag)
        }
        .confirmationDialog(
            "Stop following \(ui.dropping?.ref ?? "")?",
            isPresented: Binding(get: { ui.dropping != nil }, set: { if !$0 { ui.dropping = nil } }),
            presenting: ui.dropping
        ) { e in
            Button("Drop Epic", role: .destructive) { cmds.drop(e) }
        } message: { e in
            Text("gh-hud stops reading \(e.ref) and starts none of its pieces. Pieces already running carry on; you can enroll it again later.")
        }
        .confirmationDialog(
            "Finish \(ui.finishing?.ref ?? "")?",
            isPresented: Binding(get: { ui.finishing != nil }, set: { if !$0 { ui.finishing = nil } }),
            presenting: ui.finishing
        ) { e in
            Button("Post Summary and Close") { cmds.finish(e) }
        } message: { e in
            Text("gh-hud posts the summary shown under \(e.ref) as you, then closes the epic as completed.")
        }
        .confirmationDialog(
            "Open a wrap-up epic for \(ui.wrapping?.release?.name ?? "")?",
            isPresented: Binding(get: { ui.wrapping != nil }, set: { if !$0 { ui.wrapping = nil } }),
            presenting: ui.wrapping
        ) { c in
            Button("Open Epic") { cmds.wrapUp(c) }
        } message: { c in
            Text("gh-hud opens \u{201C}Release \(c.release?.name ?? "")\u{201D} with \(c.release?.issues ?? "") and a release piece as sub-issues, as you, and enrolls it. Its plan waits for your approval; the release is still yours to cut.")
        }
        .confirmationDialog(
            "\(ui.posting?.label ?? "")?",
            isPresented: Binding(get: { ui.posting != nil }, set: { if !$0 { ui.posting = nil } }),
            presenting: ui.posting
        ) { a in
            Button("Post as You") { cmds.run(a) }
        } message: { a in
            Text("gh-hud posts this comment on \(a.scope.isEmpty ? "the case's PR" : a.scope), as you:\n\n\(a.comment)")
        }
        .sheet(isPresented: $ui.enrolling) {
            EnrollSheet(conn: conn, ui: ui)
        }
    }

    private func selected(_ rows: [PlanItem]) -> PlanItem? {
        rows.first { $0.id == ui.planSelection }
    }
}

/// The plan's toolbar: move and remove queued tasks, enroll an epic.
struct PlanTools: ToolbarContent {
    let conn: HubConnection
    @ObservedObject var ui: DashboardState

    var body: some ToolbarContent {
        let cmds = PlanCommands(conn: conn, ui: ui)
        let rows = PlanList.groups(conn.snapshot).flatMap(\.rows)
        let picked = rows.first { $0.id == ui.planSelection }
        let queued = picked?.queued != nil && cmds.off == nil
        let agentRow = PlanList.target(ui.planSelection, in: conn.snapshot).flatMap(cmds.agentRow)
        ToolbarItemGroup {
            Button {
                if let agentRow { ItemCommands(conn: conn, ui: ui).startAgent(agentRow) }
            } label: {
                Label("Start Agent", systemImage: "play.circle")
            }
            .help(cmds.off ?? agentRow.map { "Start an agent on \($0.ref)" } ?? "Select an issue or PR to start an agent on")
            .keyboardShortcut("d", modifiers: .command)
            .disabled(agentRow == nil || cmds.off != nil)
            Button {
                if let picked { cmds.move(picked, by: -1) }
            } label: {
                Label("Move Earlier", systemImage: "arrow.up")
            }
            .help("Start this queued task earlier")
            .keyboardShortcut(.upArrow, modifiers: [.command, .option])
            .disabled(!queued)
            Button {
                if let picked { cmds.move(picked, by: 1) }
            } label: {
                Label("Move Later", systemImage: "arrow.down")
            }
            .help("Start this queued task later")
            .keyboardShortcut(.downArrow, modifiers: [.command, .option])
            .disabled(!queued)
            Button {
                if let picked { cmds.unqueue(picked) }
            } label: {
                Label("Remove from Queue", systemImage: "minus.circle")
            }
            .help("Take this task off your queue (⌫)")
            .disabled(!queued)
        }
        ToolbarItem {
            Button {
                ui.enrolling = true
            } label: {
                Label("Enroll Epic", systemImage: "square.stack.3d.up.badge.automatic")
            }
            .help(cmds.off ?? "Have gh-hud read an epic issue and run its pieces once you approve the plan")
            .disabled(cmds.off != nil)
        }
    }
}

/// The plan's commands, shared by the toolbar, the menus and the buttons.
@MainActor
struct PlanCommands {
    let conn: HubConnection
    let ui: DashboardState

    var off: String? {
        conn.status == .connected ? ItemList.commandsOff(conn.snapshot) : "Not connected to the hub"
    }

    private var items: ItemCommands { ItemCommands(conn: conn, ui: ui) }

    private func row(_ r: PlanItem) -> ItemRow { PlanList.itemRow(r.item, ref: r.ref, in: conn.snapshot) }

    private func row(_ p: CaseRow.PR) -> ItemRow {
        PlanList.itemRow(ref: p.ref, url: p.url, title: "", in: conn.snapshot)
    }

    private func row(_ p: EpicRow.Piece) -> ItemRow {
        PlanList.itemRow(ref: p.ref, url: nil, title: p.title, in: conn.snapshot)
    }

    /// The issue or PR Start Agent acts on, when the row is about one.
    func agentRow(_ t: PlanTarget) -> ItemRow? {
        switch t {
        case .item(let r): return r.missing ? nil : row(r)
        case .openCase(let c): return c.prs.count == 1 ? row(c.prs[0]) : nil
        case .epic: return nil
        case .piece(let p): return row(p)
        }
    }

    func open(_ urls: [URL]) {
        for u in urls { NSWorkspace.shared.open(u) }
    }

    /// The right-click menu of any row: its own commands, the item
    /// commands the other panes have, then the links.
    @ViewBuilder
    func menu(_ t: PlanTarget) -> some View {
        switch t {
        case .item(let r): menu(r)
        case .openCase(let c): menu(c)
        case .epic(let e): menu(e)
        case .piece(let p): menu(p)
        }
        if !t.urls.isEmpty {
            Divider()
            Button(t.urls.count > 1 ? "Open \(t.urls.count) on GitHub" : "Open on GitHub") { open(t.urls) }
            Button(t.urls.count > 1 ? "Copy \(t.urls.count) Links" : "Copy Link") {
                copy(t.urls.map(\.absoluteString).joined(separator: "\n"))
            }
        }
    }

    @ViewBuilder
    private func menu(_ r: PlanItem) -> some View {
        let off = off
        let one = row(r)
        Button("Start Agent…") { items.startAgent(one) }
            .disabled(off != nil || r.missing)
        if r.queued != nil {
            Button("Move Earlier") { move(r, by: -1) }.disabled(off != nil)
            Button("Move Later") { move(r, by: 1) }.disabled(off != nil)
            Button("Remove from Queue") { unqueue(r) }.disabled(off != nil)
        } else if r.autoNext {
            Button("Queue \(r.task)") { enqueue(r) }.disabled(off != nil)
            Button("Skip \(r.task)") { skip(r, undo: false) }.disabled(off != nil)
        } else if r.skipped {
            Button("Resume \(r.task)") { skip(r, undo: true) }.disabled(off != nil)
        } else if !r.task.isEmpty {
            Button("Queue \(r.task)") { enqueue(r) }.disabled(off != nil)
        } else {
            Button("Add to Queue…") { items.queue(one) }.disabled(off != nil)
        }
        if r.gated {
            Button("Clear Gate") { clearGate(epic: r.epic, piece: r.ref) }.disabled(off != nil)
        }
        if Nudge.ref(url: r.item.url) != nil {
            Button("Nudge Maintainers…") { items.askNudge(url: r.item.url) }
                .disabled(items.nudgeOff(url: r.item.url) != nil)
        }
        items.runMenu(one)
    }

    @ViewBuilder
    private func menu(_ c: CaseRow) -> some View {
        let off = off
        if c.proposal != nil {
            Button(c.isReview ? "Post as You" : "Approve") { approve(c) }.disabled(off != nil)
            Button("Reject") { reject(c) }.disabled(off != nil)
            Divider()
        }
        if !c.actions.isEmpty {
            ForEach(c.actions, id: \.index) { a in
                Button(a.title) { ask(a) }.disabled(off != nil)
            }
            Divider()
        }
        if let r = c.release {
            releaseMenu(c, r).disabled(off != nil)
        }
        if c.prs.count == 1 {
            items.menu(row(c.prs[0]))
        } else {
            ForEach(c.prs, id: \.ref) { p in
                Menu("#\(p.num)") {
                    items.menu(row(p))
                    if let u = p.url {
                        Divider()
                        Button("Open on GitHub") { open([u]) }
                        Button("Copy Link") { copy(u.absoluteString) }
                    }
                }
            }
        }
    }

    /// A due release's commands, as buttons under the case or in its menu.
    @ViewBuilder
    func releaseMenu(_ c: CaseRow, _ r: CaseRow.Release) -> some View {
        if !r.wrapUp.isEmpty {
            Button("Wrap Up First…") { ui.wrapping = c }
                .help(r.wrapping
                      ? "\(r.repo)'s wrap-up epic is being opened"
                      : "Open an epic of \(r.issues) that ends in releasing \(r.tag); you approve its plan, and cut the release yourself")
                .disabled(r.wrapping)
        }
        Button(r.tag.isEmpty ? "Cut Release…" : "Cut Release \(r.tag)…") {
            ui.cutting = CutTarget(id: r.repo, tag: r.tag)
        }
        .help("Plan the release, check it, then run its release workflow")
        Menu("Snooze") {
            Button("For a Day") { snooze(r.repo, days: 1) }
            Button("For a Week") { snooze(r.repo, days: 7) }
            Button("Until the Next Release") { snooze(r.repo, days: 0) }
        }
        .fixedSize()
    }

    /// An epic's commands: its right-click menu and its … button.
    @ViewBuilder
    func menu(_ e: EpicRow) -> some View {
        let off = off
        if e.planToApprove != nil {
            Button(e.approveTitle) { approve(e) }.disabled(off != nil)
        }
        if e.planToFinish != nil {
            Button("Finish Epic…") { ui.finishing = e }.disabled(off != nil)
        }
        Button("Reread") { reread(e) }.disabled(off != nil)
        Button("Drop…", role: .destructive) { ui.dropping = e }.disabled(off != nil)
    }

    @ViewBuilder
    private func menu(_ p: EpicRow.Piece) -> some View {
        let off = off
        if p.clearable {
            Button("Clear Gate") { clearGate(epic: p.epic, piece: p.ref) }.disabled(off != nil)
            Divider()
        }
        items.menu(row(p))
        if p.pr != nil, let u = Links.forRef(p.ref) {
            Divider()
            Button("Open Issue \(p.short)") { open([u]) }
        }
    }

    /// Runs a case action, or asks first when it posts a comment as you.
    func ask(_ a: CaseRow.Action) {
        if a.comment.isEmpty { run(a) } else { ui.posting = a }
    }

    func run(_ a: CaseRow.Action) {
        // The hub runs an action by its place in the decision, so one you
        // looked at must still be the one there.
        guard PlanList.cases(conn.snapshot).contains(where: { $0.actions.contains(a) }) else {
            ui.say("\(a.label): the case changed, so nothing ran", bad: true)
            return
        }
        ui.say("\(a.label)…")
        Task {
            switch await conn.executeCaseAction(caseID: a.caseID, index: a.index) {
            case .success(let r) where r.status == "pending_undo": ui.say(r.result, undo: a)
            case .success(let r): ui.say(r.result, bad: r.status != "ok")
            case .failure(let why): ui.say("\(a.label): \(why)", bad: true)
            }
        }
    }

    func undo(_ a: CaseRow.Action) {
        Task {
            switch await conn.cancelPendingAction(caseID: a.caseID, index: a.index) {
            case .success(let r): ui.say(r.result, bad: r.status != "cancelled")
            case .failure(let why): ui.say("Can't undo \(a.label): \(why)", bad: true)
            }
        }
    }

    func enqueue(_ r: PlanItem) {
        Task {
            switch await conn.enqueue(task: r.task, url: r.item.url) {
            case .success(let pos): ui.say("Queued \(r.task) for \(r.ref), number \(pos) in your queue")
            case .failure(let why): ui.say("Can't queue \(r.task) for \(r.ref): \(why)", bad: true)
            }
        }
    }

    func move(_ r: PlanItem, by delta: Int64) {
        Task {
            if case .failure(let why) = await conn.moveQueued(task: r.task, ref: r.ref, by: delta) {
                ui.say("Can't move \(r.task) \(r.ref): \(why)", bad: true)
            }
        }
    }

    func skip(_ r: PlanItem, undo: Bool) {
        Task {
            if let why = await conn.skipAuto(task: r.task, url: r.item.url, undo: undo) {
                ui.say("Can't \(undo ? "resume" : "skip") \(r.task) \(r.ref): \(why)", bad: true)
            } else if undo {
                ui.say("Resumed \(r.task) on \(r.ref): auto-dispatch may start it again")
            } else {
                ui.say("Skipped \(r.task) on \(r.ref) until it changes")
            }
        }
    }

    func unqueue(_ r: PlanItem) {
        Task {
            if let why = await conn.unqueue(task: r.task, ref: r.ref) {
                ui.say("Can't unqueue \(r.task) \(r.ref): \(why)", bad: true)
            } else {
                ui.say("Took \(r.task) \(r.ref) off your queue")
            }
        }
    }

    func approve(_ c: CaseRow) {
        guard let id = c.proposal else { return }
        Task {
            if let why = await conn.approve(.proposal(id: id)) {
                ui.say("Can't approve the proposal for \(c.title): \(why)", bad: true)
            } else if c.isReview {
                ui.say("Posted \(c.replies.count == 1 ? "1 reply" : "\(c.replies.count) replies") to \(c.title) as you")
            } else {
                ui.say("Approved: \(c.summary)")
            }
        }
    }

    func wrapUp(_ c: CaseRow) {
        Task {
            switch await conn.wrapUpRelease(caseID: c.id) {
            case .failure(let e):
                ui.say("Can't wrap up \(c.release?.repo ?? c.id): \(e)", bad: true)
            case .success(let r) where !r.note.isEmpty:
                ui.say("Opened \(r.epic), but: \(r.note)", bad: true)
            case .success(let r):
                ui.say("Opened \(r.epic): approve its plan to start the wrap-up")
            }
        }
    }

    func snooze(_ repo: String, days: Int32) {
        Task {
            if let why = await conn.snoozeRelease(repo: repo, days: days) {
                ui.say("Can't snooze \(repo)'s release: \(why)", bad: true)
            } else {
                ui.say(days == 0 ? "Snoozed \(repo)'s release until its next one" : "Snoozed \(repo)'s release for \(days == 1 ? "a day" : "\(days) days")")
            }
        }
    }

    func reject(_ c: CaseRow) {
        guard let id = c.proposal else { return }
        Task {
            if let why = await conn.reject(.proposal(id: id)) {
                ui.say("Can't reject the proposal for \(c.title): \(why)", bad: true)
            } else {
                ui.say("Rejected; \(c.title) stays with you")
            }
        }
    }

    func approve(_ e: EpicRow) {
        guard let plan = e.planToApprove else { return }
        Task {
            if let why = await conn.approve(.epic(ref: e.ref, planID: plan)) {
                ui.say("Can't approve the plan for \(e.ref): \(why)", bad: true)
            } else {
                ui.say(e.budgetToGrant.map { "Approved \(e.ref) again: \($0) more runs" } ?? "Approved the plan for \(e.ref)")
            }
        }
    }

    func settle(_ r: EpicRow.Replan, on e: EpicRow, approve: Bool) {
        Task {
            let why = approve ? await conn.approve(.proposal(id: r.id)) : await conn.reject(.proposal(id: r.id))
            if let why {
                ui.say("Can't \(approve ? "approve" : "reject") the change to \(e.ref): \(why)", bad: true)
            } else {
                ui.say(approve ? "Done on GitHub: \(r.what)" : "Rejected: \(r.what)")
            }
        }
    }

    func finish(_ e: EpicRow) {
        guard let plan = e.planToFinish else { return }
        Task {
            if let why = await conn.finishEpic(e.ref, planID: plan) {
                ui.say("Can't finish \(e.ref): \(why)", bad: true)
            } else {
                ui.say("Posted the summary and closed \(e.ref)")
            }
        }
    }

    func reread(_ e: EpicRow) {
        Task {
            if let why = await conn.rereadEpic(e.ref) {
                ui.say("Can't reread \(e.ref): \(why)", bad: true)
            } else {
                ui.say("Reading \(e.ref) again")
            }
        }
    }

    func drop(_ e: EpicRow) {
        Task {
            if let why = await conn.dropEpic(e.ref) {
                ui.say("Can't drop \(e.ref): \(why)", bad: true)
            } else {
                ui.say("Dropped \(e.ref)")
            }
        }
    }

    func clearGate(epic: String, piece: String) {
        Task {
            if let why = await conn.approve(.gate(ref: epic, piece: piece)) {
                ui.say("Can't clear the gate on \(piece): \(why)", bad: true)
            } else {
                ui.say("Cleared the gate on \(piece)")
            }
        }
    }
}

struct PlanRowView: View {
    let row: PlanItem

    var body: some View {
        HStack(spacing: 10) {
            Text(row.position.map(String.init) ?? "")
                .monospacedDigit()
                .foregroundStyle(.secondary)
                .frame(width: 22, alignment: .trailing)
            Text(row.task.isEmpty ? "—" : row.task)
                .frame(width: 64, alignment: .leading)
            Text(row.ref)
                .foregroundStyle(.secondary)
                .lineLimit(1)
                .truncationMode(.head)
                .frame(width: 190, alignment: .leading)
            Text(row.title).lineLimit(1)
            Spacer(minLength: 12)
            Text(row.status)
                .foregroundStyle(row.tone.color)
                .lineLimit(1)
        }
        .opacity(row.quiet ? 0.6 : 1)
        .help(row.missing ? "Queued, but not in the latest refresh" : row.ref)
    }
}

struct CaseView: View {
    let row: CaseRow
    let cmds: PlanCommands

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(systemName: row.isReview ? "text.bubble.fill" : "flag.fill").foregroundStyle(.orange)
                Text(row.title).fontWeight(.medium)
                Text(row.scope).foregroundStyle(.secondary)
                Spacer()
                Text(row.headline).foregroundStyle(row.tone.color).lineLimit(1)
            }
            if !row.why.isEmpty {
                Text(row.why).foregroundStyle(.secondary).lineLimit(4).padding(.leading, 22)
            }
            ForEach(Array(row.options.enumerated()), id: \.offset) { _, o in
                Text("• \(o)").font(.callout).foregroundStyle(.secondary).lineLimit(2).padding(.leading, 22)
            }
            if !row.actions.isEmpty {
                ViewThatFits(in: .horizontal) {
                    HStack { actionButtons }
                    VStack(alignment: .leading) { actionButtons }
                }
                .controlSize(.small)
                .disabled(cmds.off != nil)
                .padding(.leading, 22)
            }
            if row.bare, !row.urls.isEmpty {
                HStack {
                    Button(row.isReview ? "Open Review Threads" : row.urls.count > 1 ? "Open \(row.urls.count) PRs" : "Open on GitHub") {
                        cmds.open(row.urls)
                    }
                    if let one = cmds.agentRow(.openCase(row)) {
                        Button("Start Agent…") { cmds.ui.sheet = AgentRequest(row: one, queue: false) }
                            .disabled(cmds.off != nil)
                    }
                }
                .controlSize(.small)
                .padding(.leading, 22)
            }
            if row.proposal != nil {
                if !row.summary.isEmpty {
                    Text(row.summary).foregroundStyle(.secondary).lineLimit(2)
                }
                ForEach(Array(row.replies.enumerated()), id: \.offset) { _, r in
                    VStack(alignment: .leading, spacing: 2) {
                        Text("\(r.place)  @\(r.author): \(r.quote)").font(.caption).foregroundStyle(.secondary).lineLimit(2)
                        Text(r.body).font(.callout).textSelection(.enabled)
                    }
                    .padding(.leading, 22)
                }
                HStack {
                    Button(row.isReview ? "Post as You" : "Approve") { cmds.approve(row) }
                    Button("Reject") { cmds.reject(row) }
                }
                .controlSize(.small)
                .disabled(cmds.off != nil)
            }
            if let r = row.release {
                if !r.why.isEmpty {
                    Text(r.why).foregroundStyle(.secondary).lineLimit(3).textSelection(.enabled)
                }
                HStack { cmds.releaseMenu(row, r) }
                .controlSize(.small)
                .disabled(cmds.off != nil)
            }
        }
        .padding(.vertical, 2)
    }

    private var actionButtons: some View {
        ForEach(row.actions, id: \.index) { a in
            Button(a.title) { cmds.ask(a) }.help(a.help)
        }
    }
}

extension CaseRow.Action {
    /// A button that asks first ends in …, as elsewhere.
    var title: String { comment.isEmpty ? label : label + "…" }

    var help: String {
        let on = scope.isEmpty ? "" : " on \(scope)"
        if !comment.isEmpty { return "Posts \u{201C}\(comment)\u{201D}\(on), as you; asks first" }
        return undoable ? "Runs\(on) after a few seconds, while you can undo it" : "Runs\(on) at once"
    }
}

extension CaseRow.Release {
    /// "acme/tool v1.2.0"
    var name: String { "\(repo) \(tag)" }
    var issues: String { wrapUp.map { "#\($0)" }.joined(separator: ", ") }
}

extension EpicRow {
    var approveTitle: String { budgetToGrant.map { "Approve Again (\($0) More Runs)" } ?? "Approve Plan" }
}

struct EpicView: View {
    let row: EpicRow
    let cmds: PlanCommands

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Image(systemName: "square.stack.3d.up.fill").foregroundStyle(.purple)
                Text(row.ref).foregroundStyle(.secondary)
                Text(row.title).fontWeight(.medium).lineLimit(1)
                Spacer()
                Text(row.status).foregroundStyle(row.tone.color).lineLimit(1)
                Menu {
                    cmds.menu(.epic(row))
                } label: {
                    Image(systemName: "ellipsis.circle")
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
            }
            if !row.changes.isEmpty {
                VStack(alignment: .leading, spacing: 1) {
                    Text("Changed since you approved it:").font(.caption).foregroundStyle(.secondary)
                    ForEach(Array(row.changes.enumerated()), id: \.offset) { _, c in
                        Text("± \(c)").font(.caption).foregroundStyle(Tone.warn.color)
                    }
                }
                .padding(.leading, 22)
            }
            ForEach(row.replans) { r in
                VStack(alignment: .leading, spacing: 2) {
                    Text("Supervisor proposes: \(r.what)").foregroundStyle(Tone.warn.color)
                    Text(r.why).font(.caption).foregroundStyle(.secondary)
                    HStack {
                        Button("Approve") { cmds.settle(r, on: row, approve: true) }
                        Button("Reject") { cmds.settle(r, on: row, approve: false) }
                    }
                    .controlSize(.small)
                    .disabled(cmds.off != nil)
                }
                .padding(.leading, 22)
            }
            if row.planToApprove != nil {
                Button(row.approveTitle) { cmds.approve(row) }
                    .controlSize(.small)
                    .disabled(cmds.off != nil)
            }
            if row.planToFinish != nil {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Closes with this comment, posted as you:").font(.caption).foregroundStyle(.secondary)
                    Text(row.summary.trimmingCharacters(in: .whitespacesAndNewlines))
                        .font(.caption.monospaced())
                        .textSelection(.enabled)
                    Button("Finish Epic…") { cmds.ui.finishing = row }
                        .controlSize(.small)
                        .disabled(cmds.off != nil)
                }
                .padding(.leading, 22)
            }
        }
        .padding(.vertical, 2)
    }
}

/// An epic's open pieces, a list row each, so each can be selected, opened
/// and right-clicked like any other row.
struct EpicPieces: View {
    let row: EpicRow
    let cmds: PlanCommands
    @ObservedObject var ui: DashboardState
    /// Open pieces listed before "Show N More".
    private let shown = 8

    var body: some View {
        let whole = ui.wholeEpics.contains(row.id)
        ForEach(whole ? row.open : Array(row.open.prefix(shown))) { p in
            PieceView(piece: p, releaseRepo: row.releaseRepo, cmds: cmds)
                .tag(p.id)
                .listRowSeparator(.hidden)
        }
        if row.open.count > shown {
            Button(whole ? "Show Fewer" : "Show \(row.open.count - shown) More") {
                if whole { ui.wholeEpics.remove(row.id) } else { ui.wholeEpics.insert(row.id) }
            }
            .buttonStyle(.link)
            .font(.caption)
            .padding(.leading, 22)
            .selectionDisabled()
        }
    }
}

struct PieceView: View {
    let piece: EpicRow.Piece
    let releaseRepo: String?
    let cmds: PlanCommands

    var body: some View {
        HStack(spacing: 6) {
            Text(EpicRow.mark(piece.state)).frame(width: 14)
                .help(EpicRow.markHelp(piece.state))
            Text(piece.short).foregroundStyle(.secondary)
            Text(piece.title).lineLimit(1)
            if !piece.note.isEmpty {
                Text("· \(piece.note)").foregroundStyle(.secondary).lineLimit(1)
            }
            if piece.clearable {
                Button("Clear Gate") { cmds.clearGate(epic: piece.epic, piece: piece.ref) }
                    .controlSize(.small)
                    .disabled(cmds.off != nil)
            }
            if let tag = piece.cut, let releaseRepo {
                Button("Cut Release \(tag)…") { cmds.ui.cutting = CutTarget(id: releaseRepo, tag: tag) }
                    .controlSize(.small)
                    .help("Plan the release, check it, then run its release workflow; this piece closes once it's out")
                    .disabled(cmds.off != nil)
            }
        }
        .padding(.leading, 22)
        .opacity(piece.active ? 1 : 0.65)
    }
}

/// Asks for an epic to enroll.
@MainActor
final class EnrollModel: ObservableObject {
    @Published var target = ""
    @Published var busy = false
    @Published var error: String?
}

struct EnrollSheet: View {
    let conn: HubConnection
    @ObservedObject var ui: DashboardState
    @StateObject private var model = EnrollModel()

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Enroll an epic").font(.headline)
            Text("gh-hud reads the issue as a plan of pieces. Nothing starts until you approve the plan.")
                .foregroundStyle(.secondary)
            TextField("Issue URL or owner/repo#N", text: $model.target)
                .textFieldStyle(.roundedBorder)
                .onSubmit(enroll)
            if let err = model.error {
                Label(err, systemImage: "exclamationmark.triangle.fill").foregroundStyle(.red)
            }
            HStack {
                if model.busy { ProgressView().controlSize(.small) }
                Spacer()
                Button("Cancel") { ui.enrolling = false }
                    .keyboardShortcut(.cancelAction)
                Button("Enroll", action: enroll)
                    .keyboardShortcut(.defaultAction)
                    .disabled(model.target.trimmingCharacters(in: .whitespaces).isEmpty || model.busy)
            }
        }
        .padding(16)
        .frame(width: 440)
    }

    private func enroll() {
        let target = model.target.trimmingCharacters(in: .whitespaces)
        guard !target.isEmpty else { return }
        model.busy = true
        model.error = nil
        Task {
            switch await conn.enrollEpic(target) {
            case .success(let ref):
                ui.enrolling = false
                ui.say("Enrolled \(ref); its plan shows here once it's read")
            case .failure(let why):
                model.error = "\(why)"
            }
            model.busy = false
        }
    }
}

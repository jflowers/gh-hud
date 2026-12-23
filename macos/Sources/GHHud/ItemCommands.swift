import AppKit
import GHHudKit
import SwiftUI

// Commands on items: start an agent, queue one, and the run commands
// (watch, re-check, transcript). The hub does the work; the window shows
// how it went in the notice bar.

/// A request to pick an agent task for an item: to start now, or to queue.
/// With no row, you name the item (a URL or owner/repo#N) in the sheet,
/// and it may be anywhere on GitHub; named is what the field starts with.
struct AgentRequest: Identifiable {
    let id = UUID()
    let row: ItemRow?
    let queue: Bool
    var named = ""
    /// The task the Start sheet picks once it loads, instead of the first
    /// whose rules are met (for snapshots).
    var pick: String?

    init(row: ItemRow, queue: Bool) {
        self.row = row
        self.queue = queue
    }

    init(named: String) {
        row = nil
        queue = false
        self.named = named
    }
}

/// The window's last command result.
struct Notice: Equatable {
    let text: String
    let bad: Bool
    /// A case action still in its undo window: the notice offers Undo.
    var undo: CaseRow.Action?
}

extension DashboardState {
    /// Shows a result. Good news clears itself; a failure stays until
    /// dismissed or replaced.
    func say(_ text: String, bad: Bool = false, undo: CaseRow.Action? = nil) {
        let n = Notice(text: text, bad: bad, undo: undo)
        notice = n
        guard !bad else { return }
        Task { @MainActor [weak self] in
            // The hub's undo window is about 5 seconds.
            try? await Task.sleep(for: .seconds(undo == nil ? 8 : 5))
            if self?.notice == n { self?.notice = nil }
        }
    }
}

/// The commands, shared by the toolbar and the context menu.
@MainActor
struct ItemCommands {
    let conn: HubConnection
    let ui: DashboardState

    /// Why commands are off, if they are.
    var off: String? {
        conn.status == .connected ? ItemList.commandsOff(conn.snapshot) : "Not connected to the hub"
    }

    func startAgent(_ r: ItemRow) { ui.sheet = AgentRequest(row: r, queue: false) }
    /// Start Agent on URL…: the field starts with a GitHub link on the
    /// clipboard, if there is one.
    func startAgentOnURL() { ui.sheet = AgentRequest(named: Self.clipboardLink()) }

    static func clipboardLink() -> String {
        let s = NSPasteboard.general.string(forType: .string)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        return Links.isItemLink(s) ? s : ""
    }
    func queue(_ r: ItemRow) { ui.sheet = AgentRequest(row: r, queue: true) }

    func watch(_ r: ItemRow) {
        guard let run = r.latestRun else { return }
        Task {
            if let why = await conn.watchRun(id: run.id) {
                ui.say("Can't watch \(run.task) on \(r.ref): \(why)", bad: true)
            } else {
                ui.say("Watching \(run.task) on \(r.ref) in a terminal on the hub's machine")
            }
        }
    }

    func recheck(_ r: ItemRow) {
        guard let run = r.latestRun else { return }
        ui.say("Re-checking \(run.task) on \(r.ref)…")
        Task {
            switch await conn.reinspect(id: run.id) {
            case .success(let now):
                ui.say("Re-checked \(run.task) on \(r.ref): \(Self.outcome(now))")
            case .failure(let why):
                ui.say("Can't re-check \(run.task) on \(r.ref): \(why)", bad: true)
            }
        }
    }

    func transcript(_ r: ItemRow) {
        guard let run = r.latestRun else { return }
        Task {
            if let why = await conn.openTranscript(id: run.id) {
                ui.say("Can't open the transcript of \(run.task) on \(r.ref): \(why)", bad: true)
            } else {
                ui.say("Opened the transcript of \(run.task) on \(r.ref) on its machine")
            }
        }
    }

    /// Asks to cancel a live run (the window confirms it).
    func askCancel(id: String, label: String) {
        ui.cancelling = CancelAsk(id: id, label: label)
    }

    func cancel(_ a: CancelAsk) {
        ui.say("Cancelling \(a.label)…")
        Task {
            if let why = await conn.cancelRun(id: a.id) {
                ui.say("Can't cancel \(a.label): \(why)", bad: true)
            } else {
                ui.say("Cancelled \(a.label); its checkout is being cleaned up")
            }
        }
    }

    /// Why Nudge Maintainers… is off for a URL, if it is: nil when it's on.
    func nudgeOff(url: String) -> String? {
        if let off { return off }
        if Nudge.ref(url: url) == nil { return "Only a pull request can be nudged" }
        return conn.snapshot.nudge ? nil : "The hub has no [slack_notify] machine"
    }

    /// Asks gh-slack-notify when the PR was last nudged, then asks you to
    /// confirm the nudge (the window's dialog says when).
    func askNudge(url: String) {
        guard let ref = Nudge.ref(url: url) else { return }
        ui.say("Asking gh-slack-notify when \(ref) was last nudged…")
        Task {
            let ask: Nudge.Ask
            switch await conn.nudgeStatus(ref: ref) {
            case .success(let st): ask = Nudge.Ask(ref: ref, status: st, error: nil)
            case .failure(let why): ask = Nudge.Ask(ref: ref, status: nil, error: why.description)
            }
            ui.notice = nil
            ui.nudging = ask
        }
    }

    func nudge(_ a: Nudge.Ask) {
        ui.say("Nudging the maintainers about \(a.ref)…")
        Task {
            switch await conn.nudge(ref: a.ref) {
            case .success(let r):
                let (text, bad) = Nudge.outcome(r, ref: a.ref)
                ui.say(text, bad: bad)
            case .failure(let why):
                ui.say("Can't nudge the maintainers about \(a.ref): \(why)", bad: true)
            }
        }
    }

    static func outcome(_ r: Ghhud_V1_Run) -> String {
        let words = RunTag.words(r.status)
        return r.summary.isEmpty ? words : "\(words) — \(r.summary)"
    }

    /// The agent commands for the context menu.
    @ViewBuilder
    func menu(_ r: ItemRow) -> some View {
        let off = off
        Button("Start Agent…") { startAgent(r) }
            .disabled(off != nil)
        Button("Add to Queue…") { queue(r) }
            .disabled(off != nil)
        if Nudge.ref(url: r.id) != nil {
            Button("Nudge Maintainers…") { askNudge(url: r.id) }
                .disabled(nudgeOff(url: r.id) != nil)
        }
        runMenu(r)
    }

    /// The commands on the item's run, for the context menu.
    @ViewBuilder
    func runMenu(_ r: ItemRow) -> some View {
        let off = off
        if let run = r.latestRun {
            Divider()
            Button("Watch \(run.task) Run") { watch(r) }
                .disabled(off != nil || !run.live || conn.isRemote)
            Button("Re-check \(run.task) Run") { recheck(r) }
                .disabled(off != nil || !run.finished)
            Button("Open \(run.task) Transcript") { transcript(r) }
                .disabled(off != nil || !run.hasTranscript || conn.isRemote)
            if run.live {
                Button("Cancel \(run.task) Run…") { askCancel(id: run.id, label: "\(run.task) on \(r.ref)") }
                    .disabled(off != nil)
            }
        }
    }
}

/// A live run you asked to cancel, waiting for you to confirm.
struct CancelAsk: Identifiable, Equatable {
    let id: String // the run's
    let label: String // "feedback on acme/r#5"
}

/// Loads the choices for an item and runs the one you pick. Starting
/// offers every task that fits the item, whether its rules are met or not
/// (the hub says which, and why); queueing offers what can be queued.
@MainActor
final class AgentSheetModel: ObservableObject {
    struct Choice: Identifiable, Equatable {
        var id: String { task + "|" + target }
        let task: String
        let target: String
        let cmd: String
    }

    enum Phase: Equatable {
        /// Waiting for you to name the item.
        case asking
        case loading
        /// What can be queued.
        case choices([Choice])
        /// Every task that fits the item, explained.
        case explained(ItemExplain)
        case failed(String)
    }

    @Published var phase: Phase = .loading
    /// The task you picked to start.
    @Published var selected: String?
    @Published var running: String?
    @Published var error: String?
    /// The item you named, and what the hub found for it.
    @Published var named = ""
    @Published var found: Ghhud_V1_Item?
    /// The comment commands that apply to the item, suggested first, and
    /// the one waiting for you to confirm it.
    @Published var comments: [Ghhud_V1_CommentChoice] = []
    @Published var confirming: Ghhud_V1_CommentChoice?

    /// The item's URL for the hub, and its ref for messages.
    func target(_ req: AgentRequest) -> (url: String, ref: String)? {
        if let row = req.row { return (row.id, row.ref) }
        guard let it = found else { return nil }
        return (it.url, "\(it.repo)#\(it.num)")
    }

    /// The picked task's explanation, while one is picked.
    var picked: TaskExplain? {
        guard case .explained(let ex) = phase, let selected else { return nil }
        return ex.task(selected)
    }

    func load(_ conn: HubConnection, _ req: AgentRequest) async {
        guard let row = req.row else {
            named = req.named
            if named.isEmpty {
                phase = .asking
            } else {
                await lookUp(conn)
            }
            return
        }
        if req.queue {
            switch await conn.queueChoices(url: row.id) {
            case .success(let tasks):
                phase = tasks.isEmpty
                    ? .failed("No agent tasks to queue for this item.")
                    : .choices(tasks.map { Choice(task: $0, target: "your queue", cmd: "") })
            case .failure(let why):
                phase = .failed("Can't queue: \(why)")
            }
            return
        }
        await explain(conn, ref: row.id)
        if let pick = req.pick { selected = pick }
    }

    /// Asks the hub about the item you named.
    func lookUp(_ conn: HubConnection) async {
        let ref = named.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !ref.isEmpty else { return }
        found = nil
        await explain(conn, ref: ref)
    }

    private func explain(_ conn: HubConnection, ref: String) async {
        error = nil
        selected = nil
        comments = []
        phase = .loading
        switch await conn.explainItem(ref: ref) {
        case .success(let ex):
            found = ex.item
            phase = ex.tasks.isEmpty ? .failed("No agent task fits \(ex.item.repo)#\(ex.item.num).") : .explained(ex)
            // The first task its rules call for starts picked.
            selected = ex.tasks.first(where: \.meets)?.task
            if case .success(let cs) = await conn.commentChoices(ref: ex.item.url) { comments = cs }
        case .failure(let why):
            phase = .failed("\(why)")
        }
    }

    /// Posts a comment command as you; returns what to say when it worked.
    func post(_ c: Ghhud_V1_CommentChoice, _ conn: HubConnection, _ req: AgentRequest) async -> String? {
        guard let (url, ref) = target(req) else { return nil }
        running = "comment:" + c.name
        error = nil
        defer { running = nil }
        switch await conn.postComment(name: c.name, url: url) {
        case .success(let ev):
            return "Posted \(ev.text) on \(ref)"
        case .failure(let why):
            error = "\(why)"
            return nil
        }
    }

    /// Queues a choice, or starts the picked task (whatever its rules
    /// say); returns what to say when it worked.
    func run(task: String, _ conn: HubConnection, _ req: AgentRequest) async -> String? {
        guard let (url, ref) = target(req) else { return nil }
        running = task
        error = nil
        defer { running = nil }
        if req.queue {
            switch await conn.enqueue(task: task, url: url) {
            case .success(let pos):
                return "Queued \(task) for \(ref), number \(pos) in your queue"
            case .failure(let why):
                error = "\(why)"
                return nil
            }
        }
        switch await conn.start(task: task, url: url) {
        case .success(let until):
            return "Starting \(task) on \(ref). The hub keeps trying until "
                + "\(until.formatted(date: .omitted, time: .shortened)); Agents shows it once it starts."
        case .failure(let why):
            error = "\(why)"
            return nil
        }
    }
}

/// The sheet that offers the agent tasks for an item: to queue, one click
/// each; to start, every task that fits, picked and then executed.
struct AgentSheet: View {
    let conn: HubConnection
    let req: AgentRequest
    @ObservedObject var ui: DashboardState
    @StateObject private var model = AgentSheetModel()

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 2) {
                Text(req.queue ? "Add to your queue" : "Start an agent").font(.headline)
                if let row = req.row {
                    Text("\(row.ref) · \(row.title)")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                }
            }
            if req.row == nil { nameField }
            content
            if !req.queue, !model.comments.isEmpty { commentsArea }
            if let err = model.error {
                Label(err, systemImage: "exclamationmark.triangle.fill")
                    .foregroundStyle(.red)
                    .font(.callout)
            }
            HStack {
                Spacer()
                Button("Cancel") { ui.sheet = nil }
                    .keyboardShortcut(.cancelAction)
                if !req.queue { executeButton }
            }
            // Below everything: what the picked task's rules miss.
            if !req.queue, let t = model.picked, !t.meets {
                rulesArea(t)
            }
        }
        .padding(16)
        .frame(width: 520)
        .task { await model.load(conn, req) }
        .confirmationDialog(model.confirming.map { "Post \($0.text) as you?" } ?? "",
                            isPresented: Binding(get: { model.confirming != nil }, set: { if !$0 { model.confirming = nil } }),
                            presenting: model.confirming) { c in
            Button("Post as You") {
                Task {
                    if let said = await model.post(c, conn, req) {
                        ui.sheet = nil
                        ui.say(said)
                    }
                }
            }
            Button("Cancel", role: .cancel) {}
        } message: { c in
            Text(c.confirm == c.text ? "It posts on GitHub under your name." : c.confirm)
        }
    }

    /// The comment commands: slash commands posted as you (fullsend's
    /// /fs-*, /ok-to-test). Each asks once more before it posts.
    private var commentsArea: some View {
        VStack(alignment: .leading, spacing: 6) {
            Divider()
            Text("Post as you").font(.callout.weight(.medium))
            ForEach(model.comments, id: \.name) { c in commentRow(c) }
            Text("Starred ones are what the item's state calls for. Each posts a comment under your name, after you confirm it.")
                .font(.caption)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    private func commentRow(_ c: Ghhud_V1_CommentChoice) -> some View {
        Button {
            model.confirming = c
        } label: {
            HStack(alignment: .firstTextBaseline) {
                Image(systemName: c.suggested ? "star.fill" : "text.bubble")
                    .foregroundStyle(c.suggested ? Color.yellow : Color.secondary)
                VStack(alignment: .leading, spacing: 2) {
                    Text(c.text).font(.body.monospaced()).lineLimit(1)
                    if c.suggested, !c.reason.isEmpty {
                        Text(c.reason).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                    }
                }
                Spacer()
                if model.running == "comment:" + c.name {
                    ProgressView().controlSize(.small)
                } else {
                    Text(c.name).foregroundStyle(.secondary)
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 4)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(model.running != nil)
        .help(c.suggested ? "\(c.name): \(c.reason)" : c.name)
    }

    /// Where you name the item, and what the hub found.
    @ViewBuilder
    private var nameField: some View {
        HStack {
            TextField("Issue or PR URL, or owner/repo#N", text: $model.named)
                .textFieldStyle(.roundedBorder)
                .onSubmit { Task { await model.lookUp(conn) } }
            Button("Look Up") { Task { await model.lookUp(conn) } }
                .disabled(model.named.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    || model.phase == .loading || model.running != nil)
        }
        if let it = model.found {
            Text(verbatim: "\(it.kind == .issue ? "Issue" : "PR") \(it.repo)#\(it.num) · \(it.title)")
                .font(.callout)
                .foregroundStyle(.secondary)
                .lineLimit(2)
        }
    }

    @ViewBuilder
    private var content: some View {
        switch model.phase {
        case .asking:
            Text("Paste a link to any open issue or pull request. Every task that fits it is offered; those its rules call for are in green.")
                .font(.callout)
                .foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        case .loading:
            HStack(spacing: 8) {
                ProgressView().controlSize(.small)
                Text(req.row == nil ? "Asking the hub about it…"
                    : req.queue ? "Asking the hub what can be queued…" : "Asking the hub about its tasks…")
                    .foregroundStyle(.secondary)
            }
        case .failed(let why):
            Text(why).foregroundStyle(.secondary)
        case .choices(let cs):
            VStack(alignment: .leading, spacing: 6) {
                ForEach(cs) { c in queueChoice(c) }
            }
        case .explained(let ex):
            VStack(alignment: .leading, spacing: 6) {
                ForEach(ex.blockers, id: \.self) { b in
                    Label(b, systemImage: "hand.raised.fill")
                        .font(.callout)
                        .foregroundStyle(.orange)
                        .fixedSize(horizontal: false, vertical: true)
                }
                ForEach(ex.tasks) { t in taskRow(t) }
                Text("Green tasks meet their rules. Any task can be executed; one that doesn't meet them turns the button red.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    /// One task to start: green when its rules are met; picked, it's
    /// outlined in the accent color.
    private func taskRow(_ t: TaskExplain) -> some View {
        let picked = model.selected == t.task
        let tint: Color = t.meets ? .green : .secondary
        return Button {
            model.selected = t.task
        } label: {
            HStack(alignment: .firstTextBaseline) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Image(systemName: t.meets ? "checkmark.circle.fill" : "circle.dashed")
                            .foregroundStyle(tint)
                        Text(t.task).font(.body.weight(.medium))
                            .foregroundStyle(t.meets ? Color.green : Color.primary)
                        if !t.meets {
                            Text("doesn't meet its rules").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    if !t.cmd.isEmpty {
                        Text(t.cmd).font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1)
                    } else {
                        Text("No command is set for \(t.task) (config [tasks])").font(.caption).foregroundStyle(.orange)
                    }
                }
                Spacer()
                if model.running == t.task {
                    ProgressView().controlSize(.small)
                } else {
                    Text(t.target.isEmpty ? "nowhere free now" : t.target)
                        .foregroundStyle(.secondary)
                        .help(t.whereWords)
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: 6).fill(picked ? Color.accentColor.opacity(0.18)
                : t.meets ? Color.green.opacity(0.08) : Color.secondary.opacity(0.08)))
            .overlay(RoundedRectangle(cornerRadius: 6).strokeBorder(picked ? Color.accentColor : .clear, lineWidth: 2))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(model.running != nil)
        .help(t.meets ? "\(t.task) meets its rules" : "\(t.task) doesn't meet its rules: \(t.missing)")
    }

    /// Runs the picked task, whatever its rules say: red when they aren't
    /// met.
    private var executeButton: some View {
        let t = model.picked
        let against = t.map { !$0.meets } ?? false
        return Button {
            guard let task = model.selected else { return }
            Task {
                if let said = await model.run(task: task, conn, req) {
                    ui.sheet = nil
                    ui.say(said)
                }
            }
        } label: {
            Text(against ? "Execute Anyway" : "Execute")
        }
        .buttonStyle(ExecuteStyle(color: against ? .red : .accentColor))
        .keyboardShortcut(.defaultAction)
        .disabled(t == nil || model.running != nil)
        .help(t.map { against ? "Start \($0.task) though its rules aren't met" : "Start \($0.task)" } ?? "Pick a task to start")
    }

    /// What the picked task meets and misses of its rules.
    private func rulesArea(_ t: TaskExplain) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Divider()
            if case .explained(let ex) = model.phase, ex.fromOldHub {
                Text("\(t.task) isn't what this item's state calls for. This hub is too old to say which rules it misses.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            } else {
                Text("\(t.task)'s rules").font(.callout.weight(.medium))
                RuleList(rules: t.rules)
            }
            if !t.whereWords.isEmpty {
                Text(t.whereWords).font(.caption).foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func queueChoice(_ c: AgentSheetModel.Choice) -> some View {
        Button {
            Task {
                if let said = await model.run(task: c.task, conn, req) {
                    ui.sheet = nil
                    ui.say(said)
                }
            }
        } label: {
            HStack(alignment: .firstTextBaseline) {
                Text(c.task).font(.body.weight(.medium))
                Spacer()
                if model.running == c.task {
                    ProgressView().controlSize(.small)
                } else {
                    Text(c.target).foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.bordered)
        .disabled(model.running != nil)
    }
}

/// Execute's look: filled with its color (red to run against the rules)
/// whether or not the window is key, where a tinted prominent button
/// turns gray.
struct ExecuteStyle: ButtonStyle {
    let color: Color
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.body.weight(.medium))
            .foregroundStyle(.white)
            .padding(.horizontal, 12)
            .padding(.vertical, 4)
            .background(RoundedRectangle(cornerRadius: 6)
                .fill(enabled ? color : Color.secondary.opacity(0.4))
                .opacity(configuration.isPressed ? 0.75 : 1))
    }
}

/// The last result, along the bottom of the window.
struct NoticeBar: View {
    let notice: Notice
    let undo: (CaseRow.Action) -> Void
    let dismiss: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: notice.bad ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
                .foregroundStyle(notice.bad ? .red : .green)
            Text(notice.text).lineLimit(2).textSelection(.enabled)
            Spacer()
            if let a = notice.undo {
                Button("Undo") { undo(a) }
                    .controlSize(.small)
            }
            Button(action: dismiss) {
                Image(systemName: "xmark")
            }
            .buttonStyle(.borderless)
            .help("Dismiss")
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 8)
        .background(.bar)
    }
}

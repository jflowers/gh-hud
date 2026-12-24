import Connect
import Foundation
import Observation

/// A live connection to the hub: it finds the hub (through hub.json for
/// this Mac's, or at the address you entered for another Mac's),
/// subscribes, and keeps the latest snapshot. When the hub goes away it
/// says so and reconnects with backoff, reading hub.json again each time
/// (a restarted hub has a new port and token).
@MainActor
@Observable
public final class HubConnection {
    public enum Status: Equatable, Sendable {
        case connecting
        case connected
        /// No hub.json, or it can't be read: no hub is running. For another
        /// Mac's hub: its address or token is missing, or it can't be
        /// reached.
        case noHub(String)
        /// We had a hub and lost it; reconnecting.
        case lost(String)
    }

    public private(set) var status: Status = .connecting
    public private(set) var snapshot = Ghhud_V1_Snapshot()
    public private(set) var attention: Attention = .empty

    /// Called for each alert the hub sends (on the main actor).
    @ObservationIgnored public var onAlert: (@MainActor (Ghhud_V1_Alert) -> Void)?

    /// Where the hub is; setSource changes it.
    public private(set) var source: HubSource
    @ObservationIgnored private var task: Task<Void, Never>?
    @ObservationIgnored private var nativeNotifications = false
    @ObservationIgnored private var hub: HubDiscovery?
    /// The client for commands, made once per hub (a URLSession each).
    @ObservationIgnored private var commands: Ghhud_V1_HubServiceClient?
    /// The client for the nudge calls, which wait on gh-slack-notify over
    /// ssh, and on a nudge's AI summary, longer than commandTimeout, and
    /// for the release calls, which read a repo and run its workflow.
    @ObservationIgnored private var slowCommands: Ghhud_V1_HubServiceClient?

    private static let firstRetry: Duration = .milliseconds(250)
    private static let longestRetry: Duration = .seconds(5)

    public init(source: HubSource) {
        self.source = source
    }

    public convenience init(stateDir: URL = HubDiscovery.defaultStateDir) {
        self.init(source: .local(stateDir: stateDir))
    }

    /// Connected (or connecting) to a hub on another Mac.
    public var isRemote: Bool { source.isRemote }

    /// Why Watch and Open Transcript are off with a hub on another Mac:
    /// they open a terminal on the hub's machine.
    public static let remoteTerminalWhy = "Watch and Open Transcript open a terminal on the hub's Mac; use them there"

    /// Switches to another hub, reconnecting if running.
    public func setSource(_ s: HubSource) {
        guard s != source else { return }
        source = s
        hub = nil
        commands = nil
        slowCommands = nil
        snapshot = Ghhud_V1_Snapshot()
        attention = .empty
        status = .connecting
        if task != nil {
            stop()
            start()
        }
    }

    /// Starts connecting (again, after stop).
    public func start() {
        guard task == nil else { return }
        task = Task { await self.run() }
    }

    public func stop() {
        task?.cancel()
        task = nil
    }

    /// Whether this app shows the hub's alerts as notifications. While it
    /// does, the hub mutes its own; changing it resubscribes.
    public func setNativeNotifications(_ on: Bool) {
        guard on != nativeNotifications else { return }
        nativeNotifications = on
        if task != nil {
            stop()
            start()
        }
    }

    /// Asks the hub to refresh GitHub now. Returns why it failed, if it did.
    public func refresh(_ target: Ghhud_V1_RefreshTarget = .github) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_RefreshRequest()
        req.target = target
        return Self.why(await client.refresh(request: req, headers: hub.authHeaders))
    }

    /// Approves something waiting on you. Returns why it failed, if it did.
    public func approve(_ a: Approval) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        switch a {
        case .proposal(let id):
            var req = Ghhud_V1_ApproveProposalRequest()
            req.id = id
            return Self.why(await client.approveProposal(request: req, headers: hub.authHeaders))
        case .epic(let ref, let planID):
            var req = Ghhud_V1_ApproveEpicRequest()
            req.ref = ref
            req.planID = planID
            return Self.why(await client.approveEpic(request: req, headers: hub.authHeaders))
        case .gate(let ref, let piece):
            var req = Ghhud_V1_ClearEpicGateRequest()
            req.ref = ref
            req.piece = piece
            return Self.why(await client.clearEpicGate(request: req, headers: hub.authHeaders))
        case .release(_, let tool, let version):
            var req = Ghhud_V1_ToolkitRolloutRequest()
            req.tool = tool
            req.version = version
            return Self.why(await client.toolkitRollout(request: req, headers: hub.authHeaders))
        case .deployment(let repo, let runID):
            var req = Ghhud_V1_ApproveReleaseRunRequest()
            req.repo = repo
            req.runID = runID
            return Self.why(await client.approveReleaseRun(request: req, headers: hub.authHeaders))
        }
    }

    /// Rejects a supervisor proposal or a release run's review, or declines
    /// a tool release. Returns why it failed, if it did.
    public func reject(_ a: Approval) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        switch a {
        case .proposal(let id):
            var req = Ghhud_V1_RejectProposalRequest()
            req.id = id
            return Self.why(await client.rejectProposal(request: req, headers: hub.authHeaders))
        case .release(let id, _, _):
            var req = Ghhud_V1_ToolkitControlRequest()
            req.action = .dismiss
            req.id = id
            return Self.why(await client.toolkitControl(request: req, headers: hub.authHeaders))
        case .deployment(let repo, let runID):
            var req = Ghhud_V1_RejectReleaseRunRequest()
            req.repo = repo
            req.runID = runID
            return Self.why(await client.rejectReleaseRun(request: req, headers: hub.authHeaders))
        default:
            return "only a proposal, a release or a release run's review can be turned down"
        }
    }

    /// Where an agent can start on an item now, or why none can.
    public func menuChoices(url: String) async -> Result<Ghhud_V1_MenuChoicesResponse, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_MenuChoicesRequest()
        req.url = url
        return Self.result(await client.menuChoices(request: req, headers: hub.authHeaders))
    }

    /// Says why nothing can start on ref: the hub's reason, or, from a hub
    /// too old to give one, the likely causes.
    public static func nothingCanStart(on ref: String, why: String, guess: String) -> String {
        "Nothing can start on \(ref) now: \(why.isEmpty ? guess : why)."
    }

    /// Looks up an issue or PR you name (a GitHub URL or owner/repo#N), on
    /// the dashboard or else on GitHub, and every task that can start on it.
    public func itemChoices(ref: String) async -> Result<Ghhud_V1_ItemChoicesResponse, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_ItemChoicesRequest()
        req.ref = ref
        return Self.result(await client.itemChoices(request: req, headers: hub.authHeaders))
    }

    /// Explains an issue or PR you name (a URL or owner/repo#N), task by
    /// task: whether its state calls for each task and which rules decide
    /// that. A hub too old to explain answers with ItemChoices instead,
    /// without rules.
    public func explainItem(ref: String) async -> Result<ItemExplain, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_ExplainItemRequest()
        req.ref = ref
        let resp = await client.explainItem(request: req, headers: hub.authHeaders)
        if resp.error?.code == .unimplemented {
            return await itemChoices(ref: ref).map(ItemExplain.init(oldHub:))
        }
        return Self.result(resp).map(ItemExplain.init)
    }

    /// The comment commands ([comments.<name>] in the hub's config) that
    /// apply to an issue or PR you name, the ones its state calls for
    /// first. A hub too old to have them answers with none.
    public func commentChoices(ref: String) async -> Result<[Ghhud_V1_CommentChoice], CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_CommentChoicesRequest()
        req.ref = ref
        let resp = await client.commentChoices(request: req, headers: hub.authHeaders)
        if resp.error?.code == .unimplemented { return .success([]) }
        return Self.result(resp).map(\.choices)
    }

    /// Posts a comment command on an item, as you; the hub records it in
    /// its History either way.
    public func postComment(name: String, url: String) async -> Result<Ghhud_V1_CommentEvent, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_PostCommentRequest()
        req.name = name
        req.url = url
        return Self.result(await client.postComment(request: req, headers: hub.authHeaders)).map(\.event)
    }

    /// Asks the hub to start an agent task on an item. It answers once it
    /// has the request, then does the starting: it tries at once, then
    /// every minute, until the task starts or the answer's time passes.
    public func start(task: String, url: String) async -> Result<Date, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_StartRequest()
        req.task = task
        req.url = url
        return Self.result(await client.start(request: req, headers: hub.authHeaders)).map(\.expires.date)
    }

    /// The tasks that can join your queue for an item.
    public func queueChoices(url: String) async -> Result<[String], CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_QueueChoicesRequest()
        req.url = url
        return Self.result(await client.queueChoices(request: req, headers: hub.authHeaders)).map(\.tasks)
    }

    /// Adds a task to your queue; the result is its place (1 is first).
    public func enqueue(task: String, url: String) async -> Result<Int64, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_EnqueueRequest()
        req.task = task
        req.url = url
        return Self.result(await client.enqueue(request: req, headers: hub.authHeaders)).map(\.position)
    }

    /// Takes a task off your queue.
    /// Holds a repo's release_due case (#550): for days, until its next
    /// release (0), or not any more (-1).
    public func snoozeRelease(repo: String, days: Int32) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_SnoozeReleaseRequest()
        req.repo = repo
        req.days = days
        return Self.why(await client.snoozeRelease(request: req, headers: hub.authHeaders))
    }

    public func unqueue(task: String, ref: String) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_UnqueueRequest()
        req.task = task
        req.ref = ref
        return Self.why(await client.unqueue(request: req, headers: hub.authHeaders))
    }

    /// Skips a due auto step on an item until it changes; undo resumes it.
    public func skipAuto(task: String, url: String, undo: Bool = false) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_SkipAutoRequest()
        req.task = task
        req.url = url
        req.undo = undo
        return Self.why(await client.skipAuto(request: req, headers: hub.authHeaders))
    }

    /// Moves a queued task later (positive) or earlier; the result is its
    /// new index (0 first).
    public func moveQueued(task: String, ref: String, by delta: Int64) async -> Result<Int64, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_MoveQueuedRequest()
        req.task = task
        req.ref = ref
        req.delta = delta
        return Self.result(await client.moveQueued(request: req, headers: hub.authHeaders)).map(\.index)
    }

    /// Enrolls an epic (an issue URL or owner/repo#N); the result is its ref.
    public func enrollEpic(_ target: String) async -> Result<String, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_EnrollEpicRequest()
        req.target = target
        return Self.result(await client.enrollEpic(request: req, headers: hub.authHeaders)).map(\.ref)
    }

    /// Stops following an epic.
    public func dropEpic(_ ref: String) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_DropEpicRequest()
        req.ref = ref
        return Self.why(await client.dropEpic(request: req, headers: hub.authHeaders))
    }

    /// Reads an epic again.
    public func rereadEpic(_ ref: String) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_RereadEpicRequest()
        req.ref = ref
        return Self.why(await client.rereadEpic(request: req, headers: hub.authHeaders))
    }

    /// Posts a finished epic's summary, as you, and closes it: the plan
    /// you saw finished, nothing newer.
    public func finishEpic(_ ref: String, planID: String) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_FinishEpicRequest()
        req.ref = ref
        req.planID = planID
        return Self.why(await client.finishEpic(request: req, headers: hub.authHeaders))
    }

    /// Drives the fleet rollout: pause, resume, apply now, skip the drain
    /// wait, or retry the failed machine.
    public func fleet(_ action: Ghhud_V1_FleetAction) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_FleetControlRequest()
        req.action = action
        return Self.why(await client.fleetControl(request: req, headers: hub.authHeaders))
    }

    /// Starts (or with cancel, cancels) a pass that reindexes the Dewey
    /// vaults on a fleet machine, or with machine nil on every one; force
    /// reindexes every vault, not just the ones that need it. The hub's
    /// refusal comes back as it said it.
    public func deweyReindex(machine: String?, cancel: Bool = false, force: Bool = false)
        async -> Result<Ghhud_V1_DeweyReindexResponse, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_DeweyReindexRequest()
        if let machine { req.machine = machine } else { req.all = true }
        req.cancel = cancel
        req.force = force
        return Self.result(await client.deweyReindex(request: req, headers: hub.authHeaders))
    }

    /// Starts an action on one checkout of the Workspaces list (#172). It
    /// runs on the hub in the background; what started comes back, and its
    /// outcome is the checkout's last upkeep or reindex.
    public func checkoutAction(_ h: Ghhud_V1_CheckoutHealth, _ kind: Ghhud_V1_CheckoutActionKind)
        async -> Result<String, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_CheckoutActionRequest()
        req.machine = h.machine
        req.dir = h.dir
        req.action = kind
        return Self.result(await client.checkoutAction(request: req, headers: hub.authHeaders)).map(\.started)
    }

    /// Starts rolling a tool out at version ("" for its latest release).
    /// Returns why it failed, if it did.
    public func rollOut(tool: String, version: String = "") async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_ToolkitRolloutRequest()
        req.tool = tool
        req.version = version
        return Self.why(await client.toolkitRollout(request: req, headers: hub.authHeaders))
    }

    /// Cancels, retries or dismisses a rollout, or checks the tools' releases
    /// now (id ""). Returns why it failed, if it did.
    public func toolkit(_ action: Ghhud_V1_ToolkitAction, id: String = "") async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_ToolkitControlRequest()
        req.action = action
        req.id = id
        return Self.why(await client.toolkitControl(request: req, headers: hub.authHeaders))
    }

    /// Opens the scaffold PR that brings a drifted repo back to the pins.
    /// Returns why it failed, if it did.
    public func fixDrift(target: String) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_ToolkitFixDriftRequest()
        req.target = target
        return Self.why(await client.toolkitFixDrift(request: req, headers: hub.authHeaders))
    }

    /// Opens a terminal attached to an agent session's pane.
    public func watch(sessionID: String) async -> String? {
        if isRemote { return Self.remoteTerminalWhy }
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_WatchRequest()
        req.sessionID = sessionID
        return Self.why(await client.watch(request: req, headers: hub.authHeaders))
    }

    /// Opens a terminal on the hub's machine attached to a live run.
    public func watchRun(id: String) async -> String? {
        if isRemote { return Self.remoteTerminalWhy }
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_WatchRunRequest()
        req.runID = id
        return Self.why(await client.watchRun(request: req, headers: hub.authHeaders))
    }

    /// Inspects a finished run's outcome again; returns the run as it is now.
    public func reinspect(id: String) async -> Result<Ghhud_V1_Run, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_ReinspectRequest()
        req.runID = id
        return Self.result(await client.reinspect(request: req, headers: hub.authHeaders)).map(\.run)
    }

    /// Stops a live run; the hub finishes it as cancelled in the background,
    /// discarding its checkout's uncommitted changes.
    public func cancelRun(id: String) async -> String? {
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_CancelRunRequest()
        req.runID = id
        return Self.why(await client.cancelRun(request: req, headers: hub.authHeaders))
    }

    /// When gh-slack-notify last nudged a PR's maintainers, and where a
    /// nudge would go (the hub's [slack_notify]).
    public func nudgeStatus(ref: String) async -> Result<Ghhud_V1_NudgeStatusResponse, CommandError> {
        guard let hub, let client = slowCommands else { return .failure(.notConnected) }
        var req = Ghhud_V1_NudgeStatusRequest()
        req.ref = ref
        return Self.result(await client.nudgeStatus(request: req, headers: hub.authHeaders))
    }

    /// Has gh-slack-notify nudge a PR's maintainers now. It answers once
    /// Slack took the nudge, or after waiting a minute and a half.
    public func nudge(ref: String) async -> Result<Ghhud_V1_NudgeResponse, CommandError> {
        guard let hub, let client = slowCommands else { return .failure(.notConnected) }
        var req = Ghhud_V1_NudgeRequest()
        req.ref = ref
        return Self.result(await client.nudge(request: req, headers: hub.authHeaders))
    }

    /// What releasing a repo in ship's repos.yaml as tag ("" for the
    /// suggested tag) would be, and the checks it needs (#549). It only
    /// reads.
    public func releasePlan(repo: String, tag: String) async -> Result<Ghhud_V1_ReleasePlanResponse, CommandError> {
        guard let hub, let client = slowCommands else { return .failure(.notConnected) }
        var req = Ghhud_V1_ReleasePlanRequest()
        req.repo = repo
        req.tag = tag
        return Self.result(await client.releasePlan(request: req, headers: hub.authHeaders))
    }

    /// Runs one of a case's actions, by its place in the decision. The
    /// answer's status says whether it ran ("ok"), waits out its undo
    /// window ("pending_undo"), or didn't run ("superseded", "error").
    public func executeCaseAction(caseID: String, index: Int32) async -> Result<Ghhud_V1_ExecuteCaseActionResponse, CommandError> {
        guard let hub, let client = slowCommands else { return .failure(.notConnected) }
        var req = Ghhud_V1_ExecuteCaseActionRequest()
        req.caseID = caseID
        req.actionIndex = index
        return Self.result(await client.executeCaseAction(request: req, headers: hub.authHeaders))
    }

    /// Stops a case action while its undo window is open.
    public func cancelPendingAction(caseID: String, index: Int32) async -> Result<Ghhud_V1_CancelPendingActionResponse, CommandError> {
        guard let hub, let client = commands else { return .failure(.notConnected) }
        var req = Ghhud_V1_CancelPendingActionRequest()
        req.caseID = caseID
        req.actionIndex = index
        return Self.result(await client.cancelPendingAction(request: req, headers: hub.authHeaders))
    }

    /// Opens and enrolls the wrap-up epic a release_due case's answer
    /// proposes (#558); the epic's ref, and a note when something must be
    /// fixed by hand.
    public func wrapUpRelease(caseID: String) async -> Result<Ghhud_V1_WrapUpReleaseResponse, CommandError> {
        guard let hub, let client = slowCommands else { return .failure(.notConnected) }
        var req = Ghhud_V1_WrapUpReleaseRequest()
        req.caseID = caseID
        return Self.result(await client.wrapUpRelease(request: req, headers: hub.authHeaders))
    }

    /// Releases a repo as tag, from the plan you saw for sha (the commit it
    /// releases), with head (the branch HEAD then) alongside for hubs built
    /// before sha: the hub plans again and refuses unless every check
    /// passes, then runs the repo's release workflow.
    public func cutRelease(repo: String, tag: String, head: String, sha: String) async -> Result<Ghhud_V1_CutReleaseResponse, CommandError> {
        guard let hub, let client = slowCommands else { return .failure(.notConnected) }
        var req = Ghhud_V1_CutReleaseRequest()
        req.repo = repo
        req.tag = tag
        req.head = head
        req.sha = sha
        let resp = await client.cutRelease(request: req, headers: hub.authHeaders)
        if let err = resp.error { return .failure(Self.cutError(code: err.code, why: err.message ?? String(describing: err.code))) }
        return Self.result(resp)
    }

    /// A failed cut, as the sheet must read it (#691). Only these codes are
    /// the hub saying no: the release didn't happen. Any other is no answer
    /// (a timeout, a lost connection, the hub failing midway), and the hub
    /// keeps a cut going when its client goes away, so it may be running.
    public static func cutError(code: Code, why: String) -> CommandError {
        switch code {
        case .failedPrecondition, .permissionDenied, .invalidArgument, .notFound, .alreadyExists,
             .unauthenticated, .unimplemented:
            return .hub(why)
        default:
            return .noAnswer(why)
        }
    }

    /// Opens a run's opencode session in a terminal on its machine.
    public func openTranscript(id: String) async -> String? {
        if isRemote { return Self.remoteTerminalWhy }
        guard let hub, let client = commands else { return "not connected" }
        var req = Ghhud_V1_OpenTranscriptRequest()
        req.runID = id
        return Self.why(await client.openTranscript(request: req, headers: hub.authHeaders))
    }

    /// Why a command failed, in words.
    public enum CommandError: Error, Equatable, CustomStringConvertible {
        case notConnected
        case hub(String)
        /// The call went out and no answer said what came of it: what it
        /// asked for may have happened.
        case noAnswer(String)

        public var description: String {
            switch self {
            case .notConnected: return "not connected"
            case .hub(let why), .noAnswer(let why): return why
            }
        }
    }

    private static func result<T>(_ resp: ResponseMessage<T>) -> Result<T, CommandError> {
        if let why = why(resp) { return .failure(.hub(why)) }
        guard let m = resp.message else { return .failure(.hub("empty answer")) }
        return .success(m)
    }

    private static func why<T>(_ resp: ResponseMessage<T>) -> String? {
        resp.error.map { $0.message ?? String(describing: $0.code) }
    }

    private func run() async {
        var wait = Self.firstRetry
        var hadHub = false
        while !Task.isCancelled {
            let d: HubDiscovery
            do {
                d = try source.discover()
            } catch {
                hub = nil
                commands = nil
                slowCommands = nil
                        status = .noHub(error.description)
                try? await Task.sleep(for: Self.longestRetry)
                continue
            }
            if hub != d {
                hub = d
                commands = Self.client(for: d, streaming: false)
                slowCommands = Self.client(for: d, streaming: false, timeout: Self.nudgeTimeout)
            }
            let (got, why) = await stream(d)
            if got {
                hadHub = true
                wait = Self.firstRetry
            }
            if Task.isCancelled { return }
            if hadHub {
                status = .lost("lost the hub; reconnecting…")
            } else if source.isRemote, let why {
                // A hub on another Mac: say why it can't be reached (wrong
                // address or token, the hub's lan off, the network).
                status = .noHub("can't reach the hub at \(d.url): \(why)")
            } else {
                status = .connecting
            }
            try? await Task.sleep(for: wait)
            wait = min(wait * 2, Self.longestRetry)
        }
    }

    /// Runs one subscription; reports whether it delivered anything, and
    /// why it ended when the hub said. Once the hub has sent a heartbeat,
    /// a subscription that then goes quiet for FeedLiveness.quietHeartbeats
    /// of its intervals is taken for dead and ended here: a connection
    /// that dies without closing (the network losing power) otherwise
    /// leaves the read waiting, and the app showing an old snapshot as
    /// current, for up to the stream's 24-hour timeout.
    private func stream(_ d: HubDiscovery) async -> (Bool, String?) {
        let client = Self.client(for: d, streaming: true)
        let st = client.subscribe(headers: d.authHeaders)
        defer { st.cancel() }
        var req = Ghhud_V1_SubscribeRequest()
        // Only this Mac's hub stops its own notifications for the app: a hub
        // on another Mac keeps notifying there.
        req.nativeNotifications = nativeNotifications && !source.isRemote
        do {
            try st.send(req)
        } catch {
            return (false, String(describing: error))
        }
        let live = FeedWatch()
        let reader = Task { @MainActor in
            var got = false
            var why: String?
            for await result in st.results() {
                if Task.isCancelled { break }
                if case .complete(_, let error, _) = result, let error {
                    why = (error as? ConnectError)?.message ?? String(describing: error)
                }
                guard case .message(let m) = result else { continue }
                live.state.heard(m, at: .now)
                switch m.msg {
                case .snapshot(let s):
                    self.apply(s)
                    got = true
                    self.status = .connected
                case .event(let e):
                    if e.kind == .alert {
                        self.onAlert?(e.alert)
                    }
                case .heartbeat, nil:
                    break
                }
            }
            return (got, why)
        }
        // Cancelling the stream alone may not end a read stuck on a dead
        // connection; cancelling the reader ends its iteration.
        let watch = Task { @MainActor in
            while !Task.isCancelled {
                try? await Task.sleep(for: live.state.nextCheck)
                if live.state.dead(at: .now) {
                    st.cancel()
                    reader.cancel()
                    return
                }
            }
        }
        defer { watch.cancel() }
        let (got, why) = await withTaskCancellationHandler {
            await reader.value
        } onCancel: {
            reader.cancel()
        }
        if live.state.dead(at: .now) {
            return (got, why ?? "the hub went quiet")
        }
        return (got, why)
    }

    /// Applies a snapshot as if it came from the hub (also for previews
    /// and checks).
    public func apply(_ s: Ghhud_V1_Snapshot) {
        snapshot = s
        attention = Attention(s)
    }

    /// How long a command may go without an answer. URLSession's request
    /// timeout counts quiet, and a unary call is quiet until the hub answers.
    static let commandTimeout: TimeInterval = 15
    /// How long a nudge call may wait: gh-slack-notify waits 90 s for its
    /// daemon, after the ssh.
    static let nudgeTimeout: TimeInterval = 180

    /// A client for the hub. The subscription gets its own session with a
    /// long timeout: an idle hub sends nothing, and URLSession would
    /// otherwise give up on the stream after a minute of quiet.
    private static func client(
        for d: HubDiscovery, streaming: Bool, timeout: TimeInterval = commandTimeout
    ) -> Ghhud_V1_HubServiceClient {
        let conf = URLSessionConfiguration.ephemeral
        if streaming {
            conf.timeoutIntervalForRequest = 24 * 3600
            conf.timeoutIntervalForResource = .infinity
        } else {
            conf.timeoutIntervalForRequest = timeout
        }
        let pc = ProtocolClient(
            httpClient: URLSessionHTTPClient(configuration: conf),
            config: ProtocolClientConfig(host: d.url, networkProtocol: .connect, codec: ProtoCodec()))
        return Ghhud_V1_HubServiceClient(client: pc)
    }
}

/// Whether a subscription is still alive, from the messages it delivers.
/// A hub that sends heartbeats says how often; once one has come, hearing
/// nothing for quietHeartbeats of those intervals means the connection
/// is dead. A hub that has sent none (an older one) is never judged.
public struct FeedLiveness: Sendable {
    public static let quietHeartbeats = 3
    /// How long the subscription may stay silent; nil until a heartbeat.
    public private(set) var quiet: Duration?
    public private(set) var heard: ContinuousClock.Instant

    public init(now: ContinuousClock.Instant = .now) {
        heard = now
    }

    public mutating func heard(_ m: Ghhud_V1_SubscribeResponse, at now: ContinuousClock.Instant) {
        heard = now
        if case .heartbeat(let hb) = m.msg, hb.intervalMs > 0 {
            quiet = .milliseconds(Int64(hb.intervalMs) * Int64(Self.quietHeartbeats))
        }
    }

    public func dead(at now: ContinuousClock.Instant) -> Bool {
        guard let quiet else { return false }
        return now - heard >= quiet
    }

    /// How long to wait before checking again.
    public var nextCheck: Duration {
        guard let quiet else { return .seconds(5) }
        return max(quiet / 3, .milliseconds(10))
    }
}

/// A subscription's liveness, shared by its reader and its watch (both on
/// the main actor).
@MainActor
private final class FeedWatch {
    var state = FeedLiveness()
}

import Foundation

// The Releases pane (#218), worked out from a hub snapshot: every repo
// jflowers/ship releases, from its repos.yaml, with the latest release, the
// commits since it, the ship version it's on and its last release run. Pure
// functions, so the checks cover them.

/// One repo ship releases.
public struct ReleaseRow: Identifiable, Equatable, Sendable {
    public var id: String { repo }
    public let repo: String
    /// "go-cli, cask".
    public let kinds: String
    /// The latest release's tag, "—" for none.
    public let latest: String
    /// How long ago it was released ("3d"), "" for none.
    public let released: String
    /// The commits since it: "12", "0", or "—" when unknown.
    public let unreleased: String
    public let unreleasedTone: Tone
    /// The ship version repos.yaml records ("v0.10.0"), "—" for none.
    /// Dependabot moves the pins themselves, so it can lag; the sync check
    /// in ship reports the real pins.
    public let ship: String
    /// The last release run: "success · 2h ago", "running", "failure · 3d
    /// ago", or "" when it never ran.
    public let run: String
    public let runTone: Tone
    public let error: String

    public let releaseURL: URL?
    public let compareURL: URL?
    public let runURL: URL?
    public let repoURL: URL?

    /// Releases it would make sense to cut: commits since the last one.
    public var hasUnreleased: Bool { unreleasedTone == .pending }

    /// What `gh ship release` takes, for the Copy menu.
    public var releaseCommand: String { "gh ship release \(repo) " }

    public init(_ r: Ghhud_V1_ReleaseRepo, now: Date) {
        repo = r.repo
        kinds = r.kinds.joined(separator: ", ")
        latest = r.latest.isEmpty ? "—" : r.latest
        released = r.latest.isEmpty || !r.hasReleasedAt ? "" : ItemList.age(r.releasedAt.date, now: now)
        switch r.ahead {
        case ..<0:
            unreleased = "—"
            unreleasedTone = .muted
        case 0:
            unreleased = "0"
            unreleasedTone = .good
        default:
            unreleased = "\(r.ahead)"
            unreleasedTone = .pending
        }
        ship = r.ship.isEmpty ? "—" : r.ship
        if r.hasLastRun {
            let x = r.lastRun
            let when = x.hasAt ? " · \(ItemList.age(x.at.date, now: now))" : ""
            if x.status != "completed" {
                run = x.status == "queued" ? "queued" : "running"
                runTone = .pending
            } else {
                run = (x.conclusion.isEmpty ? "done" : x.conclusion) + when
                switch x.conclusion {
                case "success": runTone = .good
                case "failure", "timed_out", "startup_failure": runTone = .bad
                default: runTone = .muted
                }
            }
        } else {
            run = ""
            runTone = .muted
        }
        error = r.error
        releaseURL = URL(string: r.releaseURL).flatMap { $0.scheme == nil ? nil : $0 }
        compareURL = r.ahead > 0 ? URL(string: r.compareURL).flatMap { $0.scheme == nil ? nil : $0 } : nil
        runURL = r.hasLastRun ? URL(string: r.lastRun.url).flatMap { $0.scheme == nil ? nil : $0 } : nil
        repoURL = URL(string: "https://github.com/\(r.repo)")
    }
}

public enum ReleaseList {
    /// The repos in repos.yaml's order.
    public static func rows(_ s: Ghhud_V1_Snapshot, now: Date = Date()) -> [ReleaseRow] {
        guard s.hasReleases else { return [] }
        return s.releases.repos.map { ReleaseRow($0, now: now) }
    }

    /// The release runs waiting on your review (#829), oldest first.
    public static func waiting(_ s: Ghhud_V1_Snapshot) -> [Ghhud_V1_ReleaseWaiting] {
        guard s.hasReleases else { return [] }
        return s.releases.repos.flatMap(\.waiting).sorted { $0.createdAt.date < $1.createdAt.date }
    }

    /// "acme/tool v1.3.0 waits on release".
    public static func waitingTitle(_ w: Ghhud_V1_ReleaseWaiting) -> String {
        let envs = w.environments.map(\.name).joined(separator: ", ")
        return [w.repo, w.tag].filter { !$0.isEmpty }.joined(separator: " ")
            + (envs.isEmpty ? " waits on your review" : " waits on \(envs)")
    }

    /// "started by mallory · not cut by gh-hud"; a re-run names who re-ran it.
    public static func waitingDetail(_ w: Ghhud_V1_ReleaseWaiting) -> String {
        var by = "started by \(w.actor.isEmpty ? "?" : w.actor)"
        if !w.triggeredBy.isEmpty && w.triggeredBy != w.actor {
            by += ", re-run by \(w.triggeredBy)"
        }
        return [by, w.reason].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// The sidebar's badge: repos whose last release run failed.
    public static func failing(_ s: Ghhud_V1_Snapshot) -> Int {
        s.releases.repos.filter { $0.hasLastRun && $0.lastRun.status == "completed" && $0.lastRun.conclusion == "failure" }.count
    }

    /// The pane's header: "15 repos · 9 with unreleased commits · checked
    /// 3m ago", or why repos.yaml couldn't be read.
    public static func state(_ s: Ghhud_V1_Snapshot, now: Date = Date()) -> String {
        let r = s.releases
        if !r.error.isEmpty { return r.error }
        var parts: [String] = []
        if !r.repos.isEmpty {
            parts.append("\(r.repos.count) repos")
            let ahead = r.repos.filter { $0.ahead > 0 }.count
            if ahead > 0 { parts.append("\(ahead) with unreleased commits") }
        }
        if r.checking {
            parts.append("checking…")
        } else if r.hasCheckedAt {
            parts.append("checked \(HubSummary.ago(r.checkedAt.date, now: now))")
        }
        return parts.joined(separator: " · ")
    }
}

/// A release plan (#549) as the Cut Release sheet shows it.
public struct CutPlan: Equatable, Sendable {
    /// A group of unreleased commits: "Breaking", "Features", "Fixes",
    /// "Other".
    public struct Group: Equatable, Sendable, Identifiable {
        public var id: String { title }
        public let title: String
        public let commits: [String]
    }

    /// A check, marked.
    public struct Check: Equatable, Sendable, Identifiable {
        public var id: String { name }
        public let name: String
        public let ok: Bool
        public let detail: String
    }

    public let repo: String
    public let tag: String
    public let suggested: String
    /// The default branch's HEAD.
    public let head: String
    /// The commit the release is of, what Release… cuts: the newest on the
    /// branch, walking back from HEAD, whose CI passed; "" when none did,
    /// or from a hub built before sha, which cuts head.
    public let sha: String
    /// The newer commits passed over, newest first: "<short sha>: <why>".
    public let passedOver: [String]
    /// The release workflow's file ("release.yml"), or "" when there's none.
    public let workflow: String
    /// "v1.2.3 → v1.3.0 · 12 commits · release.yml on main @ 1111111", with
    /// ", 2 behind HEAD 2222222" when the release is of an older commit.
    public let summary: String
    public let groups: [Group]
    /// How many commits the plan didn't list.
    public let more: Int
    public let checks: [Check]
    public let ready: Bool

    public init(_ p: Ghhud_V1_ReleasePlanResponse) {
        repo = p.repo
        tag = p.tag
        suggested = p.suggested
        head = p.head
        sha = p.sha
        passedOver = p.passedOver
        workflow = p.workflow
        let latest = p.latest.isEmpty ? "first release" : p.latest
        let wf = p.workflow.isEmpty ? "no release workflow" : p.workflow
        let commits = p.ahead == 1 ? "1 commit" : "\(max(p.ahead, 0)) commits"
        let at = p.sha.isEmpty ? p.head : p.sha
        var line = "\(latest) → \(p.tag) · \(commits) · \(wf) on \(p.branch) @ \(String(at.prefix(7)))"
        if !p.sha.isEmpty, p.sha != p.head {
            line += ", \(p.passedOver.count) behind HEAD \(String(p.head.prefix(7)))"
        }
        summary = line
        groups = Self.groups(p.commits)
        more = max(Int(p.ahead) - p.commits.count, 0)
        checks = p.checks.map { Check(name: $0.name, ok: $0.ok, detail: $0.detail) }
        ready = p.ready
    }

    /// Where the release's runs are: the release workflow's runs, or the
    /// repo's Actions when it has none.
    public var runsURL: URL? {
        let base = "https://github.com/\(repo)/actions"
        return URL(string: workflow.isEmpty ? base : "\(base)/workflows/\(workflow)")
    }

    /// What the sheet says when a cut got no answer (#691): it may be
    /// going, so look before trying again.
    public func noAnswer(_ why: String) -> String {
        "No answer from the hub (\(why)), so \(repo) \(tag) may still be releasing. Look at its release runs before you try again; Check plans it afresh."
    }

    /// The commits by what they change, newest first in each: breaking
    /// changes, then features, fixes and the rest; empty groups left out.
    public static func groups(_ commits: [Ghhud_V1_ReleaseCommit]) -> [Group] {
        var breaking: [String] = [], feat: [String] = [], fix: [String] = [], other: [String] = []
        for c in commits {
            let line = "\(String(c.sha.prefix(7))) \(c.subject)"
            if c.breaking {
                breaking.append(line)
            } else if c.type == "feat" {
                feat.append(line)
            } else if c.type == "fix" || c.type == "perf" {
                fix.append(line)
            } else {
                other.append(line)
            }
        }
        return [("Breaking", breaking), ("Features", feat), ("Fixes", fix), ("Other", other)]
            .filter { !$0.1.isEmpty }
            .map { Group(title: $0.0, commits: $0.1) }
    }

    /// Whether the sheet may release tag: the plan is for exactly that tag
    /// and every check passed. An edited tag needs checking again first.
    /// A ready plan with no sha is from a hub built before it, which
    /// releases head, so sha doesn't count here.
    public func canCut(_ typed: String) -> Bool {
        ready && typed.trimmingCharacters(in: .whitespaces) == tag
    }
}

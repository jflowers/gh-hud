import Foundation

/// Nudging a PR's maintainers through gh-slack-notify (the hub's
/// [slack_notify]): which rows can be nudged, and the words of the
/// confirmation, which says when the PR was last nudged.
public enum Nudge {
    /// "owner/repo#N" for a pull request's GitHub URL; nil for anything
    /// else (an issue, an Actions run, a notification about one).
    public static func ref(url: String) -> String? {
        guard let u = URL(string: url), u.host == "github.com" else { return nil }
        let p = u.path.split(separator: "/")
        guard p.count >= 4, p[2] == "pull", let n = Int(p[3]), n > 0 else { return nil }
        return "\(p[0])/\(p[1])#\(n)"
    }

    /// What the dialog asks about one PR.
    public struct Ask: Identifiable, Equatable, Sendable {
        public var id: String { ref }
        public let ref: String
        /// What gh-slack-notify knows, or why it couldn't say.
        public let status: Ghhud_V1_NudgeStatusResponse?
        public let error: String?

        public init(ref: String, status: Ghhud_V1_NudgeStatusResponse?, error: String?) {
            self.ref = ref
            self.status = status
            self.error = error
        }

        /// False when the notifier says no rule routes a nudge for the
        /// repo: sending would only fail.
        public var canSend: Bool { status?.routes.isEmpty != true || status?.hasConfigError == true }

        public var title: String {
            canSend ? "Nudge the maintainers about \(ref)?" : "Can't nudge the maintainers about \(ref)"
        }

        /// The dialog's message: when it was last nudged first.
        public func message(now: Date = Date(), timeZone: TimeZone = .current) -> String {
            guard let s = status else {
                return "Can't tell when it was last nudged: \(error ?? "no answer").\n\nNudge anyway?"
            }
            var lines: [String] = []
            if s.hasLastNudged {
                let at = s.lastNudged.date
                var line = "Last nudged \(Nudge.ago(at, now: now)) (\(Nudge.when(at, timeZone: timeZone)))"
                if !s.lastRoutes.isEmpty { line += " in \(s.lastRoutes.joined(separator: ", "))" }
                line += s.lastByHand ? ", by you." : ", automatically."
                if s.nudges > 1 { line += " \(s.nudges) nudges in the last \(s.historyDays) days." }
                lines.append(line)
            } else {
                lines.append("Not nudged in the last \(s.historyDays) days.")
            }
            if s.requested { lines.append("A nudge you asked for is still waiting for gh-slack-notify.") }
            if s.queued {
                lines.append("A nudge is queued: Slack is failing" + (s.queuedError.isEmpty ? "." : " (\(s.queuedError))."))
            }
            if s.hasConfigError {
                lines.append("gh-slack-notify can't read its config: \(s.configError)")
            } else if s.routes.isEmpty {
                lines.append(s.unrouted.isEmpty ? "No rule routes nudges for this repo." : "Can't: \(s.unrouted).")
                return lines.joined(separator: "\n\n")
            } else {
                var line = "It goes to \(s.routes.joined(separator: ", ")), pinging the maintainers"
                if s.hasNextReminder {
                    line += ". The next automatic reminder could come \(Nudge.when(s.nextReminder.date, timeZone: timeZone))"
                    line += " if it still waits only on an approval; nudging now moves that to"
                    line += s.remindAfter.isEmpty ? " later." : " \(Nudge.duration(s.remindAfter)) from now."
                } else {
                    line += "."
                }
                lines.append(line)
            }
            return lines.joined(separator: "\n\n")
        }
    }

    /// How a nudge went, for the notice bar.
    public static func outcome(_ r: Ghhud_V1_NudgeResponse, ref: String) -> (text: String, bad: Bool) {
        switch r.state {
        case "sent":
            let to = r.routes.isEmpty ? "" : " in \(r.routes.joined(separator: ", "))"
            return ("Nudged the maintainers about \(ref)\(to)", false)
        case "queued":
            return ("The nudge about \(ref) is queued: Slack is failing" + (r.error.isEmpty ? "" : " (\(r.error))") +
                "; gh-slack-notify keeps trying", true)
        case "open":
            return ("Asked gh-slack-notify to nudge the maintainers about \(ref), but it hasn't picked it up yet: is it running?", true)
        default:
            return ("Can't nudge the maintainers about \(ref): \(r.error.isEmpty ? r.state : r.error)", true)
        }
    }

    /// "5 minutes ago", "3 hours ago", "2 days ago".
    public static func ago(_ d: Date, now: Date) -> String {
        let mins = max(0, Int(now.timeIntervalSince(d) / 60))
        func n(_ v: Int, _ unit: String) -> String { "\(v) \(unit)\(v == 1 ? "" : "s") ago" }
        switch mins {
        case ..<1: return "just now"
        case ..<60: return n(mins, "minute")
        case ..<1440: return n(mins / 60, "hour")
        default: return n(mins / 1440, "day")
        }
    }

    /// "Thu Dec 10 at 2:04 PM".
    public static func when(_ d: Date, timeZone: TimeZone) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = timeZone
        f.dateFormat = "EEE MMM d 'at' h:mm a"
        return f.string(from: d)
    }

    /// Go's "24h0m0s" as "24h", "1h30m0s" as "1h30m".
    static func duration(_ go: String) -> String {
        var s = go
        if s.hasSuffix("m0s") { s.removeLast(2) }
        if s.hasSuffix("h0m") { s.removeLast(2) }
        return s
    }
}

extension Ghhud_V1_NudgeStatusResponse {
    var hasConfigError: Bool { !configError.isEmpty }
}

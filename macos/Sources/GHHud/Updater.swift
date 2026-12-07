import AppKit
import GHHudKit
import Observation
import SwiftUI

/// Keeps the app current. With Check Automatically on (the default) it
/// reads the tap's cask an hour apart; when it names a newer release, the
/// dashboard's sidebar shows an Update button. Update runs `brew upgrade`
/// on the cask and, once the new app is in place, quits and opens it.
@MainActor
@Observable
final class AppUpdater {
    enum Phase: Equatable {
        case idle
        case checking
        case updating
        /// The last update didn't install; why, from brew's output.
        case failed(String)
    }

    private static let autoCheckKey = "update.autoCheck"
    private static let every: Duration = .seconds(3600)

    /// This app's version, from its Info.plist.
    let current: String
    /// A newer release to update to, nil when current (or not checked).
    private(set) var latest: String?
    private(set) var phase: Phase = .idle
    private(set) var checkedAt: Date?
    /// Why the last check couldn't read the cask, nil when it could.
    private(set) var checkError: String?

    /// Check Automatically, kept across launches; on unless turned off.
    var autoCheck: Bool {
        didSet {
            UserDefaults.standard.set(autoCheck, forKey: Self.autoCheckKey)
            schedule()
        }
    }

    @ObservationIgnored private var loop: Task<Void, Never>?

    init(start: Bool = true) {
        current = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? "dev"
        autoCheck = UserDefaults.standard.object(forKey: Self.autoCheckKey) as? Bool ?? true
        if start { schedule() }
    }

    /// For --snapshot-window: shows the button for a version.
    func pretend(_ version: String) { latest = version }

    /// A release build, which has something to compare with.
    var isRelease: Bool { AppUpdate.version(current) != nil }

    /// Where brew is, when brew installed this app; nil otherwise, and
    /// Update then opens the release's page instead.
    var brew: URL? {
        for prefix in ["/opt/homebrew", "/usr/local"] {
            let brew = URL(fileURLWithPath: prefix + "/bin/brew")
            let caskroom = prefix + "/Caskroom/gh-hud"
            if FileManager.default.isExecutableFile(atPath: brew.path),
               FileManager.default.fileExists(atPath: caskroom) {
                return brew
            }
        }
        return nil
    }

    /// Checks now, an hour from now, and so on, while autoCheck is on.
    private func schedule() {
        loop?.cancel()
        guard autoCheck else { loop = nil; return }
        loop = Task { [weak self] in
            // Let the launch (and the hub's first snapshot) settle first.
            try? await Task.sleep(for: .seconds(5))
            while !Task.isCancelled {
                await self?.check()
                try? await Task.sleep(for: Self.every)
            }
        }
    }

    /// Reads the cask's version and compares it with this app's.
    func check() async {
        guard phase != .checking, phase != .updating else { return }
        guard isRelease else {
            checkError = "This build (\(current)) isn't a release, so it isn't checked"
            return
        }
        phase = .checking
        defer { if phase == .checking { phase = .idle } }
        var req = URLRequest(url: AppUpdate.caskURL, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 20)
        req.setValue("gh-hud-app", forHTTPHeaderField: "User-Agent")
        do {
            let (data, resp) = try await URLSession.shared.data(for: req)
            if let http = resp as? HTTPURLResponse, http.statusCode != 200 {
                checkError = "The cask answered HTTP \(http.statusCode)"
                return
            }
            guard let v = AppUpdate.caskVersion(String(decoding: data, as: UTF8.self)) else {
                checkError = "The cask names no version"
                return
            }
            latest = AppUpdate.isNewer(v, than: current) ? v : nil
            checkError = nil
            checkedAt = Date()
        } catch {
            checkError = error.localizedDescription
        }
    }

    /// Installs latest and restarts into it.
    func update() {
        guard let version = latest, phase != .updating else { return }
        guard let brew else {
            NSWorkspace.shared.open(AppUpdate.releaseURL(version))
            return
        }
        phase = .updating
        Task {
            let out = await Self.run(brew: brew)
            // brew can exit 0 without installing (its tap not yet
            // updated), so the version on disk decides.
            let app = Bundle.main.bundleURL
            let plist = NSDictionary(contentsOf: app.appendingPathComponent("Contents/Info.plist"))
            let installed = plist?["CFBundleShortVersionString"] as? String ?? ""
            if AppUpdate.isNewer(installed, than: current) {
                Self.relaunch(app)
            } else {
                phase = .failed(out.status == 0
                    ? "brew didn't install \(version); see \(Self.log.path)"
                    : AppUpdate.failure(out.text))
            }
        }
    }

    /// brew's output goes here too, for when an update fails.
    nonisolated static let log = FileManager.default.homeDirectoryForCurrentUser
        .appendingPathComponent("Library/Logs/gh-hud-update.log")

    /// Updates the tap (a failure there doesn't stop the upgrade), then
    /// upgrades the cask.
    private nonisolated static func run(brew: URL) async -> (status: Int32, text: String) {
        await withCheckedContinuation { cont in
            // brew takes a while; wait on a thread of its own, not the pool.
            DispatchQueue.global(qos: .userInitiated).async {
                let p = Process()
                p.executableURL = URL(fileURLWithPath: "/bin/sh")
                p.arguments = ["-c", "\"$0\" update --quiet; \"$0\" upgrade --cask \(AppUpdate.cask)", brew.path]
                var env = ProcessInfo.processInfo.environment
                env["PATH"] = brew.deletingLastPathComponent().path + ":/usr/bin:/bin:/usr/sbin:/sbin"
                env["HOMEBREW_NO_ENV_HINTS"] = "1"
                env["HOMEBREW_NO_AUTO_UPDATE"] = "1" // it just updated
                p.environment = env
                let pipe = Pipe()
                p.standardOutput = pipe
                p.standardError = pipe
                p.standardInput = FileHandle.nullDevice
                do {
                    try p.run()
                } catch {
                    cont.resume(returning: (-1, "Error: couldn't run brew: \(error.localizedDescription)"))
                    return
                }
                // Read to the end before waiting, so a full pipe can't stall brew.
                let data = pipe.fileHandleForReading.readDataToEndOfFile()
                p.waitUntilExit()
                let text = String(decoding: data, as: UTF8.self)
                let entry = "== \(Date()) brew upgrade --cask \(AppUpdate.cask): exit \(p.terminationStatus)\n\(text)\n"
                if let h = try? FileHandle(forWritingTo: log) {
                    h.seekToEndOfFile()
                    h.write(Data(entry.utf8))
                    try? h.close()
                } else {
                    try? Data(entry.utf8).write(to: log)
                }
                cont.resume(returning: (p.terminationStatus, text))
            }
        }
    }

    /// Opens the app at path once this one has quit, then quits.
    private static func relaunch(_ app: URL) {
        let p = Process()
        p.executableURL = URL(fileURLWithPath: "/bin/sh")
        p.arguments = [
            "-c", "while /bin/kill -0 \"$1\" 2>/dev/null; do /bin/sleep 0.2; done; /usr/bin/open \"$2\"",
            "sh", "\(ProcessInfo.processInfo.processIdentifier)", app.path,
        ]
        p.standardInput = FileHandle.nullDevice
        p.standardOutput = FileHandle.nullDevice
        p.standardError = FileHandle.nullDevice
        try? p.run()
        NSApp.terminate(nil)
    }

    /// The settings' status line.
    var status: String {
        if !isRelease { return "This build (\(current)) isn't a release, so it isn't checked" }
        switch phase {
        case .checking: return "Checking…"
        case .updating: return "Updating to \(latest ?? "")…"
        case .failed(let why): return "Update failed: \(why)"
        case .idle: break
        }
        if let checkError { return "Couldn't check: \(checkError)" }
        if let latest { return "gh-hud \(latest) is available (this is \(current))" }
        if let checkedAt {
            return "gh-hud \(current) is the latest · checked \(HubSummary.ago(checkedAt, now: Date()))"
        }
        return "gh-hud \(current)"
    }
}

/// The sidebar's foot: Update, when there's a newer release.
struct UpdateButton: View {
    let updater: AppUpdater

    var body: some View {
        if let latest = updater.latest {
            VStack(alignment: .leading, spacing: 4) {
                Button(action: updater.update) {
                    HStack(spacing: 6) {
                        if updater.phase == .updating {
                            ProgressView().controlSize(.small)
                            Text("Updating…")
                        } else {
                            Image(systemName: "arrow.down.circle.fill")
                            Text("Update to \(latest)")
                        }
                    }
                    .frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
                .disabled(updater.phase == .updating)
                .help(updater.brew == nil
                    ? "Opens gh-hud \(latest)'s release page"
                    : "Installs gh-hud \(latest) with Homebrew and restarts the app")
                if case .failed(let why) = updater.phase {
                    Text(why)
                        .font(.caption)
                        .foregroundStyle(.red)
                        .lineLimit(3)
                        .help(why)
                }
            }
            .padding(10)
        }
    }
}

/// Settings' Updates rows.
struct UpdateSettings: View {
    let updater: AppUpdater

    var body: some View {
        Toggle("Check for updates automatically", isOn: Binding(
            get: { updater.autoCheck },
            set: { updater.autoCheck = $0 }
        ))
        .disabled(!updater.isRelease)
        HStack(alignment: .firstTextBaseline) {
            Text(updater.status)
                .font(.caption)
                .foregroundStyle(updater.checkError == nil ? Color.secondary : Color.red)
                .fixedSize(horizontal: false, vertical: true)
            Spacer()
            Button("Check Now") { Task { await updater.check() } }
                .disabled(!updater.isRelease || updater.phase == .checking || updater.phase == .updating)
        }
    }
}

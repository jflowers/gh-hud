import Foundation

// Updating the app itself. A release publishes it to the Homebrew tap
// (jflowers/homebrew-tools), and that cask is what `brew upgrade` installs,
// so the app checks the cask's version, not the GitHub release: the cask
// is written after notarization, and never for a prerelease. Pure
// functions, so the checks cover them.
public enum AppUpdate {
    /// The cask brew installs the app from.
    public static let cask = "jflowers/tools/gh-hud"
    /// The cask's file on GitHub, read for its version.
    public static let caskURL = URL(string: "https://raw.githubusercontent.com/jflowers/homebrew-tools/main/Casks/gh-hud.rb")!

    /// A release's page, for a copy of the app brew didn't install.
    public static func releaseURL(_ version: String) -> URL {
        URL(string: "https://github.com/jflowers/gh-hud/releases/tag/v\(version)")!
    }

    /// A release version, "0.3.49" (a leading "v" is dropped), as its
    /// numbers; nil for anything else, such as a build of a commit after a
    /// release ("0.3.49-4-gabc1234-dirty") or "dev".
    public static func version(_ s: String) -> [Int]? {
        var s = s.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("v") { s.removeFirst() }
        let parts = s.split(separator: ".", omittingEmptySubsequences: false)
        guard parts.count == 3 else { return nil }
        let nums = parts.compactMap { p in p.allSatisfy(\.isASCII) ? Int(p) : nil }
        return nums.count == 3 ? nums : nil
    }

    /// Whether latest is a newer release than current. False when either
    /// isn't a release version: a build of your own is never "behind".
    public static func isNewer(_ latest: String, than current: String) -> Bool {
        guard let l = version(latest), let c = version(current) else { return false }
        return c.lexicographicallyPrecedes(l)
    }

    /// The version a cask file declares (`version "0.3.49"`), nil without
    /// one.
    public static func caskVersion(_ rb: String) -> String? {
        for line in rb.split(separator: "\n") {
            let t = line.trimmingCharacters(in: .whitespaces)
            guard t.hasPrefix("version ") else { continue }
            let quoted = t.dropFirst("version ".count).trimmingCharacters(in: .whitespaces)
            guard quoted.count >= 2, quoted.first == "\"", quoted.last == "\"" else { return nil }
            let v = String(quoted.dropFirst().dropLast())
            return version(v) == nil ? nil : v
        }
        return nil
    }

    /// The last line of brew's output worth showing when it fails: its
    /// last "Error:" line, else its last non-empty one.
    public static func failure(_ output: String) -> String {
        let lines = output.split(separator: "\n").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
        if let e = lines.last(where: { $0.hasPrefix("Error:") }) { return e }
        return lines.last ?? "brew failed with no output"
    }
}

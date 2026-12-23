import AppKit
import GHHudKit
import SwiftUI

// The Cut Release sheet (#549): what releasing a repo would be (the tag,
// the unreleased commits by kind and the checks `gh ship release` makes),
// then, once every check passes and you confirm, the hub runs the repo's
// release workflow. An edited tag is checked again before it can be
// released.

/// The repo a Cut Release sheet is for, as the sheet's item, and the tag
/// to start from ("" for the one the commits call for).
struct CutTarget: Identifiable {
    let id: String
    var tag = ""
}

/// The sheet's state. Not @State (a macro only Xcode ships): see GHHudApp.
@MainActor
final class CutReleaseModel: ObservableObject {
    @Published var plan: CutPlan?
    @Published var tag = ""
    @Published var busy = false
    @Published var error: String?
    @Published var confirming = false
    @Published var run: URL?
    @Published var runError = ""
    /// The ship/release/<tag> branch the cut couldn't delete, if any.
    @Published var cleanupError = ""
    @Published var dispatched = false
    /// A cut got no answer (#691): it may be running, so Release… waits
    /// for Check to plan again.
    @Published var unsure = false
}

struct CutReleaseSheet: View {
    let conn: HubConnection
    let repo: String
    var initialTag = ""
    @Environment(\.dismiss) private var dismiss

    @StateObject private var model = CutReleaseModel()

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Release \(repo)").font(.title2.weight(.semibold))
            HStack {
                Text("Tag")
                TextField("vX.Y.Z", text: $model.tag)
                    .font(.body.monospaced())
                    .frame(width: 140)
                    .onSubmit { check() }
                    .disabled(model.busy || model.dispatched)
                Button("Check") { check() }
                    .disabled(model.busy || model.dispatched || model.tag.trimmingCharacters(in: .whitespaces).isEmpty)
                    .help("Plan the release for this tag and run the checks")
                if let p = model.plan, !p.suggested.isEmpty, model.tag != p.suggested, !model.dispatched {
                    Button("Use \(p.suggested)") { model.tag = p.suggested; check() }
                        .buttonStyle(.link)
                        .help("The tag the commits call for")
                }
            }
            if let p = model.plan {
                Text(p.summary).foregroundStyle(.secondary).textSelection(.enabled)
                passedOver(p)
                commits(p)
                checks(p)
            } else if model.busy {
                Text("Reading \(repo)…").foregroundStyle(.secondary)
            }
            if let error = model.error { Text(error).foregroundStyle(.red).font(.caption).textSelection(.enabled) }
            if model.unsure, let runs = model.plan?.runsURL {
                Link("Open \(repo)'s release runs", destination: runs)
            }
            if model.dispatched {
                if let run = model.run {
                    Link("Releasing \(model.plan?.tag ?? model.tag): open the run", destination: run)
                } else {
                    Text(model.runError.isEmpty
                        ? "Dispatched; no run showed up yet. The Releases pane shows it when it does."
                        : "Dispatched; couldn't read its runs (\(model.runError)). The Releases pane shows the run when it can.")
                        .foregroundStyle(.secondary)
                }
                if !model.cleanupError.isEmpty {
                    Text(model.cleanupError).foregroundStyle(.orange).font(.caption).textSelection(.enabled)
                }
            }
            HStack {
                Spacer()
                if model.busy { ProgressView().controlSize(.small) }
                Button(model.dispatched ? "Done" : "Cancel") { dismiss() }
                    .keyboardShortcut(.cancelAction)
                if !model.dispatched {
                    Button("Release…") { model.confirming = true }
                        .keyboardShortcut(.defaultAction)
                        .disabled(model.busy || model.unsure || !(model.plan?.canCut(model.tag) ?? false))
                        .help(model.unsure ? "The last release may still be going: Check plans it again"
                            : model.plan?.canCut(model.tag) == true ? "Run the release workflow" : "Every check must pass for this tag (Check runs them)")
                }
            }
        }
        .padding(20)
        .frame(width: 560)
        .task { await load(tag: initialTag) }
        .confirmationDialog("Release \(repo) \(model.plan?.tag ?? "")?", isPresented: $model.confirming) {
            Button("Release") { cut() }
        } message: {
            Text("Runs \(repo)'s release workflow with \(model.plan?.tag ?? ""). A release can't be undone: the tag and what it publishes stay.")
        }
    }

    /// Why the newer commits weren't picked: their CI hadn't passed.
    @ViewBuilder
    private func passedOver(_ p: CutPlan) -> some View {
        if !p.passedOver.isEmpty {
            VStack(alignment: .leading, spacing: 2) {
                Text(p.sha.isEmpty ? "No commit's CI passed:" : "Newer commits passed over:").font(.callout)
                ForEach(p.passedOver.prefix(5), id: \.self) { why in
                    Text(why).font(.caption.monospaced()).foregroundStyle(.secondary).lineLimit(1).help(why)
                }
                if p.passedOver.count > 5 {
                    Text("… and \(p.passedOver.count - 5) more").font(.caption).foregroundStyle(.secondary)
                }
            }
            .textSelection(.enabled)
        }
    }

    @ViewBuilder
    private func commits(_ p: CutPlan) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 8) {
                ForEach(p.groups) { g in
                    VStack(alignment: .leading, spacing: 2) {
                        Text(g.title).font(.headline)
                        ForEach(g.commits, id: \.self) { c in
                            Text(c).font(.callout.monospaced()).lineLimit(1).help(c)
                        }
                    }
                }
                if p.more > 0 {
                    Text("… and \(p.more) more").foregroundStyle(.secondary)
                }
                if p.groups.isEmpty {
                    Text("No unreleased commits.").foregroundStyle(.secondary)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .textSelection(.enabled)
        }
        .frame(minHeight: 120, maxHeight: 280)
        .padding(8)
        .background(.quaternary.opacity(0.5), in: RoundedRectangle(cornerRadius: 6))
    }

    @ViewBuilder
    private func checks(_ p: CutPlan) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(p.checks) { c in
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Image(systemName: c.ok ? "checkmark.circle.fill" : "xmark.circle.fill")
                        .foregroundStyle(c.ok ? .green : .red)
                    Text(c.name).bold()
                    Text(c.detail).foregroundStyle(.secondary).lineLimit(2).textSelection(.enabled)
                }
            }
        }
    }

    private func check() {
        Task { await load(tag: model.tag.trimmingCharacters(in: .whitespaces)) }
    }

    private func load(tag want: String) async {
        model.busy = true
        model.error = nil
        switch await conn.releasePlan(repo: repo, tag: want) {
        case .success(let p):
            let cp = CutPlan(p)
            model.plan = cp
            model.tag = cp.tag
            model.unsure = false
        case .failure(let why):
            model.error = "Can't plan the release: \(why)"
        }
        model.busy = false
    }

    private func cut() {
        guard let p = model.plan, p.canCut(model.tag) else { return }
        model.busy = true
        model.error = nil
        Task {
            switch await conn.cutRelease(repo: p.repo, tag: p.tag, head: p.head, sha: p.sha) {
            case .success(let r):
                model.dispatched = true
                model.cleanupError = r.cleanupError
                model.run = URL(string: r.runURL).flatMap { $0.scheme == nil ? nil : $0 }
                model.runError = r.runError
            case .failure(.noAnswer(let why)):
                model.unsure = true
                model.error = p.noAnswer(why)
            case .failure(let why):
                model.error = "Not released: \(why)"
            }
            model.busy = false
        }
    }
}

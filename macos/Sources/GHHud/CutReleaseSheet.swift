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

struct CutReleaseSheet: View {
    let conn: HubConnection
    let repo: String
    var initialTag = ""
    @Environment(\.dismiss) private var dismiss

    @State private var plan: CutPlan?
    @State private var tag = ""
    @State private var busy = false
    @State private var error: String?
    @State private var confirming = false
    @State private var run: URL?
    @State private var runError = ""
    @State private var dispatched = false
    /// A cut got no answer (#691): it may be running, so Release… waits
    /// for Check to plan again.
    @State private var unsure = false

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Release \(repo)").font(.title2.weight(.semibold))
            HStack {
                Text("Tag")
                TextField("vX.Y.Z", text: $tag)
                    .font(.body.monospaced())
                    .frame(width: 140)
                    .onSubmit { check() }
                    .disabled(busy || dispatched)
                Button("Check") { check() }
                    .disabled(busy || dispatched || tag.trimmingCharacters(in: .whitespaces).isEmpty)
                    .help("Plan the release for this tag and run the checks")
                if let p = plan, !p.suggested.isEmpty, tag != p.suggested, !dispatched {
                    Button("Use \(p.suggested)") { tag = p.suggested; check() }
                        .buttonStyle(.link)
                        .help("The tag the commits call for")
                }
            }
            if let p = plan {
                Text(p.summary).foregroundStyle(.secondary).textSelection(.enabled)
                commits(p)
                checks(p)
            } else if busy {
                Text("Reading \(repo)…").foregroundStyle(.secondary)
            }
            if let error { Text(error).foregroundStyle(.red).font(.caption).textSelection(.enabled) }
            if unsure, let runs = plan?.runsURL {
                Link("Open \(repo)'s release runs", destination: runs)
            }
            if dispatched {
                if let run {
                    Link("Releasing \(plan?.tag ?? tag): open the run", destination: run)
                } else {
                    Text(runError.isEmpty
                        ? "Dispatched; no run showed up yet. The Releases pane shows it when it does."
                        : "Dispatched; couldn't read its runs (\(runError)). The Releases pane shows the run when it can.")
                        .foregroundStyle(.secondary)
                }
            }
            HStack {
                Spacer()
                if busy { ProgressView().controlSize(.small) }
                Button(dispatched ? "Done" : "Cancel") { dismiss() }
                    .keyboardShortcut(.cancelAction)
                if !dispatched {
                    Button("Release…") { confirming = true }
                        .keyboardShortcut(.defaultAction)
                        .disabled(busy || unsure || !(plan?.canCut(tag) ?? false))
                        .help(unsure ? "The last release may still be going: Check plans it again"
                            : plan?.canCut(tag) == true ? "Run the release workflow" : "Every check must pass for this tag (Check runs them)")
                }
            }
        }
        .padding(20)
        .frame(width: 560)
        .task { await load(tag: initialTag) }
        .confirmationDialog("Release \(repo) \(plan?.tag ?? "")?", isPresented: $confirming) {
            Button("Release") { cut() }
        } message: {
            Text("Runs \(repo)'s release workflow with \(plan?.tag ?? ""). A release can't be undone: the tag and what it publishes stay.")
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
        Task { await load(tag: tag.trimmingCharacters(in: .whitespaces)) }
    }

    private func load(tag want: String) async {
        busy = true
        error = nil
        switch await conn.releasePlan(repo: repo, tag: want) {
        case .success(let p):
            let cp = CutPlan(p)
            plan = cp
            tag = cp.tag
            unsure = false
        case .failure(let why):
            error = "Can't plan the release: \(why)"
        }
        busy = false
    }

    private func cut() {
        guard let p = plan, p.canCut(tag) else { return }
        busy = true
        error = nil
        Task {
            switch await conn.cutRelease(repo: p.repo, tag: p.tag, head: p.head) {
            case .success(let r):
                dispatched = true
                run = URL(string: r.runURL).flatMap { $0.scheme == nil ? nil : $0 }
                runError = r.runError
            case .failure(.noAnswer(let why)):
                unsure = true
                error = p.noAnswer(why)
            case .failure(let why):
                error = "Not released: \(why)"
            }
            busy = false
        }
    }
}

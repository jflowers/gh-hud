import { WriteFeedbackTriageArtifactInputSchema, renderFeedbackTriageArtifact, FeedbackTriagePayloadSchema } from "../../../.opencode/lib/feedback-replies.ts"
const sha = "a".repeat(40)
const input = WriteFeedbackTriageArtifactInputSchema.parse({
  pr_number: 12,
  pr_url: "https://github.com/acme/r/pull/12",
  branch: "feat/x",
  commit: "b".repeat(40),
  backlog_item_id: "PR-12",
  items: [
    { comment_kind: "review", comment_id: 901, thread_id: "PRRT_one", reviewer: "rev", reviewer_role: "maintainer",
      file: "a/b.go", line: 40, classification: "data-driven", tier: 1, evidence: [], recommendation: "accept",
      decision: "accept", decision_reasoning: "It was <wrong> & fixed", commit_sha: sha, divisor_agents_used: [] },
    { comment_kind: "review", comment_id: 902, thread_id: "PRRT_two", reviewer: "bot[bot]", reviewer_role: "bot",
      file: null, line: null, classification: "subjective", tier: 1, evidence: [], recommendation: "author-decides",
      decision: "file", decision_reasoning: null, commit_sha: null, divisor_agents_used: [] },
  ],
  replies_result: { items: [
    { key: "review:902", comment_kind: "review", comment_id: 902, decision: "file", issue_number: 44, issue_url: "https://github.com/acme/r/issues/44" },
  ] },
})
const env = renderFeedbackTriageArtifact(input, 3, "2026-12-28T10:11:12.345Z")
FeedbackTriagePayloadSchema.parse(env.payload)
process.stdout.write(JSON.stringify(env, null, 2) + "\n")

// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

const a = "a".repeat(40);
const b = "b".repeat(40);
const actor = { id: 7, login: "fixture-operator", username: "fixture-operator" };
export const observedAt = "2026-12-26T18:00:00Z";

export function hostFixture(provider, timestamp = observedAt) {
  const github = provider === "github";
  const scope = {
    workspace: "fixture", provider, repositoryId: "42", changeNumber: 9,
    sourceSha: a, targetSha: b,
    requiredChecks: [{ name: "unit", issuer: github ? "51" : "pipeline" }],
  };
  const common = {
    workspace: scope.workspace, observedAt: timestamp,
    repository: { id: 42 }, target: { ref: "main", sha: b },
  };
  const snapshot = github ? {
    ...common,
    issue: { number: 4, state: "open", title: "Synthetic bug", assignees: [actor] },
    change: { number: 9, html_url: "https://github.com/fixture/project/pull/9",
      head: { sha: a }, base: { ref: "main", repo: { id: 42 } }, user: actor, state: "open" },
    reviews: [{ user: actor, state: "APPROVED", commit_id: a }],
    checks: [{ name: "unit", head_sha: a, app: { id: 51 }, status: "completed", conclusion: "failure" }],
  } : {
    ...common,
    issue: { iid: 4, state: "opened", title: "Synthetic bug", assignees: [actor] },
    change: { iid: 9, web_url: "https://gitlab.com/fixture/project/-/merge_requests/9",
      sha: a, target_branch: "main", target_project_id: 42, author: actor, state: "opened" },
    approvals: [{ user: actor, sha: a }],
    pipeline: { id: 33, sha: a },
    jobs: [{ name: "unit", status: "failed", pipeline: { id: 33 }, commit: { id: a } }],
  };
  return { scope, snapshot };
}

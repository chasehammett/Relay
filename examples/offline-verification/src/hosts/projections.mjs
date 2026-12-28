// Copyright 2026 Chase Hammett
// SPDX-License-Identifier: Apache-2.0

function actor(user) {
  return user?.id == null ? null : {
    id: String(user.id),
    name: user.login ?? user.username ?? null,
  };
}

function issue(record, number) {
  return record ? { number: record[number], state: record.state,
    title: record.title, assignees: (record.assignees ?? []).map(actor).filter(Boolean) } : null;
}

export const hosts = {
  github: {
    domain: "github.com",
    project(snapshot) {
      const { repository, target, change } = snapshot;
      return {
        repositoryId: repository.id, targetRepositoryId: change.base.repo.id, target,
        issue: issue(snapshot.issue, "number"),
        change: { number: change.number, url: change.html_url, state: change.state,
          source: change.head.sha, targetRef: change.base.ref, author: actor(change.user) },
        reviews: (snapshot.reviews ?? []).map((review) => ({
          actor: actor(review.user), state: review.state, revision: review.commit_id ?? null,
        })),
        checks: (snapshot.checks ?? []).map((check) => ({
          name: check.name, revision: check.head_sha, issuer: String(check.app?.id ?? ""),
          native: { status: check.status, conclusion: check.conclusion ?? null },
          state: check.status !== "completed" ? "pending" :
            check.conclusion === "success" ? "passed" :
              ["failure", "timed_out", "startup_failure"].includes(check.conclusion) ? "failed" : "unknown",
        })),
        merge: change.merged === true ? {
          revision: change.merge_commit_sha ?? null, actor: actor(change.merged_by),
          at: change.merged_at ?? null,
        } : null,
      };
    },
  },
  gitlab: {
    domain: "gitlab.com",
    project(snapshot) {
      const { repository, target, change, pipeline } = snapshot;
      // Exact target head comes from the separately observed target ref in the export.
      return {
        repositoryId: repository.id, targetRepositoryId: change.target_project_id, target,
        issue: issue(snapshot.issue, "iid"),
        change: { number: change.iid, url: change.web_url, state: change.state,
          source: change.sha, targetRef: change.target_branch, author: actor(change.author) },
        reviews: (snapshot.approvals ?? []).map((approval) => ({
          actor: actor(approval.user), state: "approved", revision: approval.sha ?? null,
        })),
        checks: pipeline ? (snapshot.jobs ?? []).filter((job) =>
          job.pipeline?.id === pipeline.id && job.commit?.id === pipeline.sha).map((job) => ({
          name: job.name, revision: pipeline.sha, issuer: "pipeline",
          native: { status: job.status, pipelineId: pipeline.id },
          state: job.status === "success" ? "passed" : job.status === "failed" ? "failed" :
            ["created", "pending", "running", "preparing", "waiting_for_resource", "scheduled"].includes(job.status) ?
              "pending" : "unknown",
        })) : [],
        merge: change.state === "merged" ? {
          revision: change.merge_commit_sha ?? change.squash_commit_sha ?? null,
          actor: actor(change.merge_user ?? change.merged_by), at: change.merged_at ?? null,
        } : null,
      };
    },
  },
};

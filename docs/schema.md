# Lumberjack Database Schema

## Design assumptions

- Lumberjack shells out to the `gh` CLI for all GitHub API access (`gh pr list --json ...`, `gh api ...`). As a result **the database stores no credentials** — no tokens, refresh tokens, or OAuth secrets. Auth (and its refresh) is inherited from `gh`.
- Slug/directory mappings are **stored, not recomputed**, so that changes to the slug rules or ambiguous branch names never orphan an existing worktree.
- **Only state that can't be recovered from git or `gh` is persisted.** PR details (title, state, head SHA, merge commit, fork status) are fetched live from `gh` each sync, and local worktree state (dirty status, tip SHA, whether it's orphaned or needs reconciliation) is read live from git at display time. Neither is cached, so the database can never disagree with reality.

---

## Tables

### `repositories`

One row per tracked repo. This is the identity Lumberjack syncs against.

| Column                | Type      | Notes                                                                                                                    |
| --------------------- | --------- | ------------------------------------------------------------------------------------------------------------------------ |
| `id`                  | integer   | Primary key                                                                                                              |
| `local_path`          | text      | Absolute path to the main checkout; the repo's identity from the user's POV                                              |
| `worktree_parent_dir` | text      | Where sibling worktrees are created. Derived by default, stored so it can be overridden                                  |
| `dir_prefix`          | text      | The `my_repo` component used when building slugs; decoupled from folder name so renaming the folder doesn't break naming |
| `github_owner`        | text      | Parsed from the remote; the API identity                                                                                 |
| `github_name`         | text      | Parsed from the remote                                                                                                   |
| `default_remote`      | text      | Usually `origin`, but not assumed                                                                                        |
| `host`                | text      | `github.com` vs. GitHub Enterprise; needed for the API base URL                                                          |
| `login`               | text      | The `gh` account the repo was registered under (`gh auth status --active`). The daemon switches to it (`gh auth switch`) before any operation and restores the prior account after. Empty for repos tracked before this column existed — no switching |
| `last_synced_at`      | timestamp | For `lumberjack status`                                                                                                  |
| `last_sync_status`    | text      | `ok` / `error`                                                                                                           |
| `last_sync_error`     | text      | Nullable; last error message                                                                                             |
| `etag_pulls`          | text      | ETag from the last PR-list request, for conditional (304) fetches                                                        |
| `created_at`          | timestamp |                                                                                                                          |

### `trusted_setup_steps`

The `.lumberjack.yml` versions the local user has agreed to run for a repo, one row per distinct content checksum. Trust is additive and never expires: a checksum trusted once stays trusted, so moving between branches whose setup differs only asks once per version. Consent is local to the machine — nothing about it is pushed or shared.

| Column          | Type      | Notes                                                                    |
| --------------- | --------- | ------------------------------------------------------------------------ |
| `id`            | integer   | Primary key                                                              |
| `repository_id` | integer   | FK → `repositories.id`, `ON DELETE CASCADE`                              |
| `checksum`      | text      | Content checksum (sha256) of the `.lumberjack.yml` that was trusted      |
| `trusted_at`    | timestamp | When it was trusted; re-trusting the same checksum keeps the original    |

Unique on (`repository_id`, `checksum`). A row is only needed for a command that differs from the default branch's and, for `local`, from the main checkout's too ([Worktree setup](prd.md#worktree-setup)).

### `pull_requests`

The PRs the daemon is tracking for a repo. Deliberately minimal — just enough to know which branch each PR maps to and when it was last seen.

| Column           | Type      | Notes                                                             |
| ---------------- | --------- | ----------------------------------------------------------------- |
| `id`             | integer   | Primary key                                                       |
| `repository_id`  | integer   | FK → `repositories.id`                                            |
| `branch_name`    | text      | The PR's head branch, exact/unslugged (e.g. `feature/my-feature`) |
| `last_synced_at` | timestamp | When this sync last observed the PR                               |
| `author_login`   | text      | The PR's author; immutable for the life of the PR. Drives authorship (`docs/ownership.md`) |
| `deleted_at`     | timestamp | Nullable; set when the PR leaves the open set, cleared if it reopens. Rows are soft-deleted, never removed |
| `first_seen_at`  | timestamp | When the daemon first saw the PR; never updated, so a reopened PR is not new again |
| `conflicted_since` | timestamp | Nullable; when a sync first saw `mergeStateStatus == DIRTY`, cleared once it is not (an `UNKNOWN` status leaves it alone) |
| `checks_failing_since` | timestamp | Nullable; when a sync first saw a failing required check, cleared once none fail |

Unique constraint on (`repository_id`, `github_pr_number`). Everything else about a PR (title, state, head SHA, merge commit, fork status) is fetched live from `gh` when needed.

### `worktrees`

The local side, and the crucial branch ↔ directory mapping. Holds only what git and `gh` can't reconstruct on their own.

| Column             | Type      | Notes                                                                                                                  |
| ------------------ | --------- | ---------------------------------------------------------------------------------------------------------------------- |
| `id`               | integer   | Primary key                                                                                                            |
| `repository_id`    | integer   | FK → `repositories.id`                                                                                                 |
| `github_pr_number` | integer   | The PR this worktree came from; immutable, so it's safe to persist. Nullable — an orphaned worktree may outlive its PR |
| `branch_name`      | text      | Exact, unslugged                                                                                                       |
| `directory_path`   | text      | The actual resolved path — stored, never recomputed                                                                    |
| `last_synced_at`   | timestamp | When Lumberjack last reconciled this worktree                                                                          |
| `created_at`       | timestamp |                                                                                                                        |
| `setup_state`      | text      | `pending` (not run, or interrupted), `untrusted` (the command differs from the main branch's and is not trusted), `failed` or `succeeded` (completed, or no command applies). Defaults to `pending`. `pending` and `untrusted` do not affect reconciliation status |
| `setup_error`      | text      | Nullable; why setup is `failed`, or why a `pending` one could not start. A failure is also folded into the live reconciliation note/status |
| `origin`           | text      | `local` (`worktree add`), `synced` (created for an open PR) or `adopted` (found on disk) |
| `authorship_override` | text   | Nullable; `mine` or `theirs`, set by `lumberjack set-authorship`. Null means authorship is derived (`docs/ownership.md`) |

Unique constraint on (`repository_id`, `directory_path`).

`lumberjack worktrees` displays just **directory**, **branch**, and **last synced at** from this table. Reconciliation status (dirty tree, local-only commits, orphaned) is computed live from git when needed, not stored.

### `list_views`

When the user last looked at each tab of a repository in the macOS app — the one fact behind "new" that GitHub cannot reconstruct (`docs/ownership.md`).

| Column          | Type      | Notes                                                                 |
| --------------- | --------- | --------------------------------------------------------------------- |
| `repository_id` | integer   | FK → `repositories.id`                                                |
| `authorship`    | text      | `mine` or `theirs` (`CHECK`)                                          |
| `viewed_at`     | timestamp | The sync time of the data the user saw; never moves backwards         |

Primary key (`repository_id`, `authorship`). No row means the tab has never been viewed, so nothing in it counts as new.

### `sync_runs`

Optional but recommended — audit log for `lumberjack status` detail and daemon debugging.

| Column              | Type      | Notes                      |
| ------------------- | --------- | -------------------------- |
| `id`                | integer   | Primary key                |
| `repository_id`     | integer   | FK → `repositories.id`     |
| `started_at`        | timestamp |                            |
| `finished_at`       | timestamp | Nullable while in progress |
| `status`            | text      | `ok` / `error`             |
| `worktrees_created` | integer   |                            |
| `worktrees_removed` | integer   |                            |
| `error`             | text      | Nullable                   |

---

## Why these fields matter for the GitHub sync loop

- **`etag_pulls`** — the "hourly, cheap, incremental" polling story depends on conditional requests to stay under rate limits.
- **`github_pr_number`** — immutable link back to the source PR; lets a worktree be re-associated even after slug rules change, without caching mutable PR state.
- **`directory_path` stored, not computed** — makes the reverse (directory → branch) lookup reliable and immune to slug-rule changes.

The daemon manages every tracked worktree uniformly, regardless of whether it created the worktree or adopted one already on disk. Adoption is not limited to branches an open PR claims: each sync also adopts any worktree git has checked out that Lumberjack is not yet tracking, recording it with a null `github_pr_number` so it becomes visible to `lumberjack worktrees` without becoming a cleanup candidate. Should a PR later open on such a branch, the next sync links it to the existing row rather than recreating the worktree.

A PR can also open and merge entirely between two hourly syncs, so it is never seen in the open snapshot at all. Each sync therefore resolves any worktree still carrying a null `github_pr_number` against `gh pr list --state all --head <branch>`, preferring an open PR and otherwise the most recently updated one, and records what it finds — after which the ordinary merged-PR removal path applies, with all its safety rules intact. A branch with no PR in any state stays tracked-not-managed, and that negative answer is cached for a day so a repository full of hand-made worktrees costs no lookups per tick.

A worktree whose PR has merged or closed is removed only when it is provably safe to do so — a clean tree with no local-only commits; anything dirty or holding un-pushed work is retained (see "Derived live, not stored").

## Derived live, not stored

Fetched fresh each sync rather than cached, so the database can't go stale:

- **PR state** (title, `open`/`closed`/`merged`, head SHA, merge commit SHA, base ref, fork owner) — from `gh pr list --json ...` / `gh pr view`. Merged-vs-closed and squash-merge content checks are done against this live data.
- **Local worktree state** (uncommitted changes, local tip SHA, whether a branch is orphaned or needs reconciliation) — from `git status` / `git rev-parse` at the moment it's needed.

## Not stored

Because Lumberjack shells out to `gh`, there is **no `credentials` table**. If Lumberjack ever moves to direct GitHub API calls, credentials should live in the OS keychain with only a reference stored here — not in the database directly.

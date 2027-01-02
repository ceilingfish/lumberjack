// Package schema defines the Bun models for Lumberjack's tracked state.
//
// These structs mirror the tables created by the goose migrations under
// internal/database/migrations. Only state that cannot be recovered from git
// or the gh CLI is persisted here; live PR and worktree status is fetched
// fresh when needed rather than cached (see docs/schema.md).
package schema

import (
	"path/filepath"
	"time"

	"github.com/uptrace/bun"
)

// Repository is one tracked repo: the identity Lumberjack syncs against.
type Repository struct {
	bun.BaseModel `bun:"table:repositories,alias:r"`

	ID                int64  `bun:"id,pk,autoincrement"`
	LocalPath         string `bun:"local_path,notnull"`
	WorktreeParentDir string `bun:"worktree_parent_dir,notnull"`
	DirPrefix         string `bun:"dir_prefix,notnull"`
	GithubOwner       string `bun:"github_owner,notnull"`
	GithubName        string `bun:"github_name,notnull"`
	DefaultRemote     string `bun:"default_remote,notnull"`
	Host              string `bun:"host,notnull"`
	// Login is the gh account this repo was registered under. The daemon
	// switches to it before any git/gh operation and restores the prior account
	// afterwards. Empty for repos tracked before login capture — no switching.
	Login          string     `bun:"login,notnull"`
	LastSyncedAt   *time.Time `bun:"last_synced_at"`
	LastSyncStatus *string    `bun:"last_sync_status"`
	LastSyncError  *string    `bun:"last_sync_error"`
	CreatedAt      time.Time  `bun:"created_at,notnull,default:current_timestamp"`
}

type TrustedSetupStep struct {
	bun.BaseModel `bun:"table:trusted_setup_steps,alias:tss"`

	ID           int64     `bun:"id,pk,autoincrement"`
	RepositoryID int64     `bun:"repository_id,notnull"`
	Checksum     string    `bun:"checksum,notnull"`
	TrustedAt    time.Time `bun:"trusted_at,notnull,default:current_timestamp"`
}

// PullRequest is a PR the daemon is tracking, mapped to its head branch.
// Everything mutable about a PR (title, state, head SHA, ...) is fetched live
// from gh; only the branch mapping and last-seen time are stored.
type PullRequest struct {
	bun.BaseModel `bun:"table:pull_requests,alias:pr"`

	ID             int64      `bun:"id,pk,autoincrement"`
	RepositoryID   int64      `bun:"repository_id,notnull"`
	GithubPRNumber int64      `bun:"github_pr_number,notnull"`
	BranchName     string     `bun:"branch_name,notnull"`
	LastSyncedAt   *time.Time `bun:"last_synced_at"`
	AuthorLogin    string     `bun:"author_login,notnull"`
	DeletedAt      *time.Time `bun:"deleted_at"`

	FirstSeenAt        *time.Time `bun:"first_seen_at"`
	ConflictedSince    *time.Time `bun:"conflicted_since"`
	ChecksFailingSince *time.Time `bun:"checks_failing_since"`
}

type ListView struct {
	bun.BaseModel `bun:"table:list_views,alias:lv"`

	RepositoryID int64      `bun:"repository_id,pk"`
	Authorship   Authorship `bun:"authorship,pk"`
	ViewedAt     time.Time  `bun:"viewed_at,notnull"`
}

type Origin string

const (
	OriginLocal   Origin = "local"
	OriginSynced  Origin = "synced"
	OriginAdopted Origin = "adopted"
)

type SetupState string

const (
	SetupPending   SetupState = "pending"
	SetupUntrusted SetupState = "untrusted"
	SetupFailed    SetupState = "failed"
	SetupSucceeded SetupState = "succeeded"
)

type Authorship string

const (
	AuthorshipMine   Authorship = "mine"
	AuthorshipTheirs Authorship = "theirs"
)

// Worktree is the local branch ↔ directory mapping. Stored, never recomputed,
// so slug-rule changes can't orphan an existing worktree.
type Worktree struct {
	bun.BaseModel `bun:"table:worktrees,alias:w"`

	ID                 int64       `bun:"id,pk,autoincrement"`
	RepositoryID       int64       `bun:"repository_id,notnull"`
	GithubPRNumber     *int64      `bun:"github_pr_number"`
	BranchName         string      `bun:"branch_name,notnull"`
	DirectoryPath      string      `bun:"directory_path,notnull"`
	LastSyncedAt       *time.Time  `bun:"last_synced_at"`
	CreatedAt          time.Time   `bun:"created_at,notnull,default:current_timestamp"`
	SetupState         SetupState  `bun:"setup_state,notnull"`
	SetupError         *string     `bun:"setup_error"`
	Origin             Origin      `bun:"origin,notnull"`
	AuthorshipOverride *Authorship `bun:"authorship_override"`
}

// Matches reports whether ref identifies this worktree. It is the one place
// the user-facing worktree reference is defined — a branch name, a full
// directory path, or the directory's base name — so every command that takes
// one (`worktree delete`, `tidy --worktree`) resolves it identically.
func (w *Worktree) Matches(ref string) bool {
	return w.BranchName == ref || w.DirectoryPath == ref || filepath.Base(w.DirectoryPath) == ref
}

// SyncRun is an audit-log entry for a single reconciliation of a repository.
type SyncRun struct {
	bun.BaseModel `bun:"table:sync_runs,alias:sr"`

	ID               int64      `bun:"id,pk,autoincrement"`
	RepositoryID     int64      `bun:"repository_id,notnull"`
	StartedAt        time.Time  `bun:"started_at,notnull"`
	FinishedAt       *time.Time `bun:"finished_at"`
	Status           string     `bun:"status,notnull"`
	WorktreesCreated int        `bun:"worktrees_created,notnull"`
	WorktreesRemoved int        `bun:"worktrees_removed,notnull"`
	Error            *string    `bun:"error"`
}

// Sync status values for Repository.LastSyncStatus and SyncRun.Status.
const (
	SyncStatusOK    = "ok"
	SyncStatusError = "error"
)

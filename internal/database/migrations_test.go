package database

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/ceilingfish/lumberjack/internal/database/schema"
	"github.com/pressly/goose/v3"
)

func TestSetupStateMigrationMarksExistingWorktreesPending(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "db.sqlite")
	c, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	repo := newRepo("/a", "a", "A")
	if err := c.CreateRepository(ctx, repo); err != nil {
		t.Fatalf("CreateRepository: %v", err)
	}
	wt := &schema.Worktree{RepositoryID: repo.ID, BranchName: "feature/x", DirectoryPath: "/parent/a-x"}
	if err := c.CreateWorktree(ctx, wt); err != nil {
		t.Fatalf("CreateWorktree: %v", err)
	}
	old := "step 1 (copy-file) failed"
	if err := c.SetWorktreeSetup(ctx, wt.ID, schema.SetupFailed, &old); err != nil {
		t.Fatalf("SetWorktreeSetup: %v", err)
	}
	if err := goose.DownToContext(ctx, c.DB.DB, ".", 7); err != nil {
		t.Fatalf("migrating down: %v", err)
	}
	var columns int
	query := "SELECT count(*) FROM pragma_table_info('worktrees') WHERE name = 'setup_state'"
	if err := c.NewRaw(query).Scan(ctx, &columns); err != nil || columns != 0 {
		t.Fatalf("setup_state columns = %d, %v, want it dropped", columns, err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	c, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("reopening: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	list, err := c.ListWorktrees(ctx, repo.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListWorktrees = %v, %v", list, err)
	}
	if list[0].SetupState != schema.SetupPending || list[0].SetupError != nil {
		t.Errorf("state = %q, error = %v, want pending with the old error cleared", list[0].SetupState, list[0].SetupError)
	}
}

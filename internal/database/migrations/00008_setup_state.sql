-- +goose Up
ALTER TABLE worktrees ADD COLUMN setup_state TEXT NOT NULL DEFAULT 'pending'
CHECK (setup_state IN ('pending', 'untrusted', 'failed', 'succeeded'));

UPDATE worktrees SET setup_error = NULL;

-- +goose Down
ALTER TABLE worktrees DROP COLUMN setup_state;

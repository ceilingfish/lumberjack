package setup

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunInjectsPathsAndKeepsTheEnvironment(t *testing.T) {
	root := t.TempDir()
	repository, worktree := filepath.Join(root, "main checkout"), filepath.Join(root, "work tree")
	for _, dir := range []string{repository, worktree} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repository, ".env"), []byte("SECRET=1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("INHERITED", "kept")

	command := "cp \"$LUMBERJACK_REPOSITORY_PATH/.env\" .\n" +
		"printf '%s' \"$LUMBERJACK_WORKTREE_PATH|$INHERITED\" > \"$LUMBERJACK_WORKTREE_PATH/out\""
	if err := Run(context.Background(), command, Options{RepositoryPath: repository, WorktreePath: worktree}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if _, err := os.Stat(filepath.Join(worktree, ".env")); err != nil {
		t.Errorf("expected .env copied from the main checkout: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(worktree, "out"))
	if err != nil {
		t.Fatal(err)
	}
	if want := worktree + "|kept"; string(got) != want {
		t.Errorf("out = %q, want %q", got, want)
	}
}

func TestRunStopsAtTheFirstFailingLine(t *testing.T) {
	dir := t.TempDir()
	err := Run(context.Background(), "echo broken >&2; false\ntouch later", Options{WorktreePath: dir})
	if err == nil || !strings.Contains(err.Error(), "broken") {
		t.Errorf("err = %v, want the failing line's output", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "later")); !os.IsNotExist(err) {
		t.Errorf("a later line ran (stat err = %v)", err)
	}
	if err := Run(context.Background(), "exit 3", Options{WorktreePath: dir}); err == nil || err.Error() != "exit status 3" {
		t.Errorf("err = %v, want the bare exit status", err)
	}
}

func TestRunStreamsOutput(t *testing.T) {
	var out bytes.Buffer
	if err := Run(context.Background(), "echo hello", Options{WorktreePath: t.TempDir(), Output: &out}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if out.String() != "hello\n" {
		t.Errorf("out = %q", out.String())
	}
}

func TestRunTimesOut(t *testing.T) {
	start := time.Now()
	err := Run(context.Background(), "exec sleep 30", Options{WorktreePath: t.TempDir(), CommandTimeout: 50 * time.Millisecond})
	if err == nil {
		t.Error("expected a timeout error")
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("Run took %v", elapsed)
	}
}

func TestRunDoesNotWaitForABackgroundProcess(t *testing.T) {
	t.Parallel()
	start := time.Now()
	if err := Run(context.Background(), "sleep 20 &", Options{WorktreePath: t.TempDir()}); err != nil {
		t.Errorf("Run: %v", err)
	}
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Errorf("Run took %v", elapsed)
	}
}

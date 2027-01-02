package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeWorktree builds a main checkout (a `.git` directory) plus a linked
// worktree pointing at it the way `git worktree add` does (a `.git` file
// holding a gitdir pointer), which is all the locating code reads.
func fakeWorktree(t *testing.T) (main, worktree string) {
	t.Helper()
	root := t.TempDir()
	main, worktree = filepath.Join(root, "main"), filepath.Join(root, "wt")
	if err := os.MkdirAll(filepath.Join(main, ".git", "worktrees", "wt"), 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatalf("Mkdir: %v", err)
	}
	pointer := "gitdir: " + filepath.Join(main, ".git", "worktrees", "wt") + "\n"
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte(pointer), 0o644); err != nil {
		t.Fatalf("WriteFile .git: %v", err)
	}
	return main, worktree
}

func TestMainCheckoutOfMainCheckout(t *testing.T) {
	main, _ := fakeWorktree(t)
	got, err := MainCheckout(main)
	if err != nil {
		t.Fatalf("MainCheckout: %v", err)
	}
	if got != main {
		t.Fatalf("MainCheckout(%q) = %q, want itself", main, got)
	}
}

func TestMainCheckoutOfLinkedWorktree(t *testing.T) {
	main, worktree := fakeWorktree(t)
	got, err := MainCheckout(worktree)
	if err != nil {
		t.Fatalf("MainCheckout: %v", err)
	}
	if got != main {
		t.Fatalf("MainCheckout(%q) = %q, want %q", worktree, got, main)
	}
}

func TestMainCheckoutErrorsWithoutGitEntry(t *testing.T) {
	if _, err := MainCheckout(t.TempDir()); err == nil {
		t.Fatal("MainCheckout: want an error when there is no .git entry")
	}
}

func TestMainCheckoutResolvesRelativeGitdirPointer(t *testing.T) {
	root := t.TempDir()
	main, worktree := filepath.Join(root, "main"), filepath.Join(root, "wt")
	if err := os.MkdirAll(filepath.Join(main, ".git", "worktrees", "wt"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(worktree, 0o755); err != nil {
		t.Fatal(err)
	}
	pointer := "gitdir: ../main/.git/worktrees/wt\n"
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte(pointer), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := MainCheckout(worktree)
	if err != nil {
		t.Fatalf("MainCheckout: %v", err)
	}
	if got != main {
		t.Fatalf("MainCheckout(%q) = %q, want %q", worktree, got, main)
	}
}

func TestMainCheckoutRejectsEmptyGitdirPointer(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir:\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := MainCheckout(root)
	if err == nil {
		t.Fatal("MainCheckout: want an error for an empty gitdir pointer")
	}
	if !strings.Contains(err.Error(), "no gitdir pointer") {
		t.Fatalf("error = %q, want it to name the missing pointer", err)
	}
}

func TestMainCheckoutRejectsPointerOutsideRepository(t *testing.T) {
	root := t.TempDir()
	elsewhere := filepath.Join(t.TempDir(), "not-a-git-dir")
	if err := os.WriteFile(filepath.Join(root, ".git"), []byte("gitdir: "+elsewhere+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := MainCheckout(root)
	if err == nil {
		t.Fatal("MainCheckout: want an error for a pointer with no .git ancestor")
	}
	if !strings.Contains(err.Error(), "points outside a repository") {
		t.Fatalf("error = %q, want it to say the pointer leaves the repository", err)
	}
}

func TestMainCheckoutUnreadableGitFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	root := t.TempDir()
	gitPath := filepath.Join(root, ".git")
	if err := os.WriteFile(gitPath, []byte("gitdir: whatever\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	_, err := MainCheckout(root)
	if err == nil {
		t.Fatal("MainCheckout: want an error when .git cannot be read")
	}
	if !strings.Contains(err.Error(), "reading "+gitPath) {
		t.Fatalf("error = %q, want it to name the unreadable file", err)
	}
}

func TestRepoRoot(t *testing.T) {
	_, worktree := fakeWorktree(t)
	sub := filepath.Join(worktree, "a", "b")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, start := range []string{worktree, sub} {
		if got, err := RepoRoot(start); err != nil || got != worktree {
			t.Errorf("RepoRoot(%q) = %q, %v, want %q", start, got, err, worktree)
		}
	}
	if _, err := RepoRoot(t.TempDir()); err == nil {
		t.Error("RepoRoot: want an error outside a repository")
	}
}

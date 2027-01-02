package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RepoRoot returns the root of the git working tree containing start, i.e. the
// nearest ancestor holding a `.git` entry. `.git` is a directory in a normal
// checkout and a file in a linked worktree, so both the main checkout and any
// `git worktree` land on their own root — which is where `.lumberjack.yml`
// lives for that worktree. It errors when start is not inside a git working
// tree, since there is no worktree config to author there.
func RepoRoot(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("%s is not inside a git repository", start)
		}
		dir = parent
	}
}

// MainCheckout returns the main working tree of the repository whose worktree
// root is root. A normal checkout holds a `.git` directory and is its own main
// checkout; a linked worktree holds a `.git` file pointing at
// `<main>/.git/worktrees/<name>`, which names the main checkout.
func MainCheckout(root string) (string, error) {
	gitPath := filepath.Join(root, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return root, nil
	}
	data, err := os.ReadFile(gitPath)
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", gitPath, err)
	}
	gitDir := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir:"))
	if gitDir == "" {
		return "", fmt.Errorf("%s has no gitdir pointer", gitPath)
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(root, gitDir)
	}
	// Walk up from <main>/.git/worktrees/<name> to the `.git` directory; its
	// parent is the main checkout.
	for dir := filepath.Clean(gitDir); ; {
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("%s points outside a repository: %s", gitPath, gitDir)
		}
		if filepath.Base(dir) == ".git" {
			return parent, nil
		}
		dir = parent
	}
}

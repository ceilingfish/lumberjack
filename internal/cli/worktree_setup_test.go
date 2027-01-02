package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type worktreeSetupStub struct {
	stub
	tracked string
	asked   []string
}

func (s *worktreeSetupStub) GetWorktreeSetup(_ context.Context, req *lumberjackv1.GetWorktreeSetupRequest) (*lumberjackv1.GetWorktreeSetupResponse, error) {
	s.asked = append(s.asked, req.GetRepository())
	if req.GetRepository() != s.tracked {
		return nil, status.Error(codes.NotFound, "not tracked")
	}
	return &lumberjackv1.GetWorktreeSetupResponse{
		Setup: &lumberjackv1.WorktreeSetup{DirectoryPath: req.GetDirectoryPath()},
	}, nil
}

func linkedWorktree(t *testing.T) (repository, worktree string) {
	t.Helper()
	repository = gitRepo(t)
	worktree = filepath.Join(t.TempDir(), "wt")
	for _, args := range [][]string{
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "--quiet", "--allow-empty", "-m", "x"},
		{"worktree", "add", "--quiet", "-b", "feature", worktree},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return repository, worktree
}

func TestCurrentWorktreeSetup(t *testing.T) {
	repository, worktree := linkedWorktree(t)
	sub := filepath.Join(worktree, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(sub)
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(wd)
	resolved, err := filepath.EvalSymlinks(repository)
	if err != nil {
		t.Fatal(err)
	}

	for name, tracked := range map[string]string{"worktree": root, "main checkout": resolved} {
		t.Run(name, func(t *testing.T) {
			s := &worktreeSetupStub{tracked: tracked}
			serve(t, s)
			ws, err := CurrentWorktreeSetup(context.Background(), dial(t))
			if err != nil {
				t.Fatalf("CurrentWorktreeSetup: %v (asked for %v)", err, s.asked)
			}
			if ws.GetDirectoryPath() != root {
				t.Errorf("directory = %q, want the worktree root %q", ws.GetDirectoryPath(), root)
			}
		})
	}
}

func TestCurrentWorktreeSetupFailures(t *testing.T) {
	s := &worktreeSetupStub{}
	serve(t, s)
	cl := dial(t)

	t.Chdir(t.TempDir())
	if _, err := CurrentWorktreeSetup(context.Background(), cl); err == nil || len(s.asked) != 0 {
		t.Errorf("err = %v, asked = %v, want a failure before calling the daemon", err, s.asked)
	}
	if err := os.WriteFile(".git", []byte("gitdir:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CurrentWorktreeSetup(context.Background(), cl); err == nil {
		t.Error("expected a broken .git pointer to surface")
	}
}

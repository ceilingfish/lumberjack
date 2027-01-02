package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	EnvRepositoryPath = "LUMBERJACK_REPOSITORY_PATH"
	EnvWorktreePath   = "LUMBERJACK_WORKTREE_PATH"
)

const DefaultCommandTimeout = 2 * time.Minute

const ManualCommandTimeout = 30 * time.Minute

const outputGracePeriod = 5 * time.Second

type Options struct {
	RepositoryPath string
	WorktreePath   string
	CommandTimeout time.Duration
	Output         io.Writer
}

func Run(ctx context.Context, command string, opts Options) error {
	timeout := opts.CommandTimeout
	if timeout <= 0 {
		timeout = DefaultCommandTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "sh", "-e", "-c", command)
	cmd.Dir = opts.WorktreePath
	cmd.Env = append(os.Environ(),
		EnvRepositoryPath+"="+opts.RepositoryPath,
		EnvWorktreePath+"="+opts.WorktreePath,
	)
	cmd.WaitDelay = outputGracePeriod
	if opts.Output != nil {
		cmd.Stdout, cmd.Stderr = opts.Output, opts.Output
		return ignoreLingeringOutput(cmd.Run())
	}
	out, err := cmd.CombinedOutput()
	if err = ignoreLingeringOutput(err); err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
		return err
	}
	return nil
}

func ignoreLingeringOutput(err error) error {
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	return err
}

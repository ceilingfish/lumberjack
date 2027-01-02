package cli

import (
	"context"
	"errors"
	"os"

	"github.com/ceilingfish/lumberjack/internal/setup"
	"github.com/ceilingfish/lumberjack/pkg/client"
	lumberjackv1 "github.com/ceilingfish/lumberjack/pkg/client/lumberjack/v1"
)

func CurrentWorktreeSetup(ctx context.Context, cl *client.Client) (*lumberjackv1.WorktreeSetup, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	root, err := setup.RepoRoot(wd)
	if err != nil {
		return nil, err
	}
	ws, err := cl.GetWorktreeSetup(ctx, root, root)
	if !errors.Is(err, client.ErrNotFound) {
		return ws, err
	}
	checkout, cerr := setup.MainCheckout(root)
	if cerr != nil {
		return nil, cerr
	}
	return cl.GetWorktreeSetup(ctx, checkout, root)
}
